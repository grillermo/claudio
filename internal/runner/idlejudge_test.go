package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
	"claudio/internal/usage"
)

const (
	rule      = "\x1b[38;5;244m────────────────\x1b[39m"
	emptyBox  = "⏺ Red or blue?\n" + rule + "\n❯ \x1b[2mgo with red\x1b[0m\n" + rule + "\n  footer"
	draftBox  = rule + "\n❯ half a thought\n" + rule
	dialogBox = rule + "\n Do you want to proceed?\n ❯ 1. Yes\n   2. No\n Esc to cancel"
)

// fakePane is a tmux with one session whose screen and last activity are files. Typing puts the
// text in the input box, and Enter empties it, unless the file stuck exists.
type fakePane struct{ dir, bin string }

func newFakePane(t *testing.T, screen string, last time.Time) fakePane {
	t.Helper()
	p := fakePane{dir: t.TempDir()}
	p.write(t, "screen", screen)
	p.idleSince(t, last)
	p.bin = writeScript(t, filepath.Join(p.dir, "tmux"), `cd "$(dirname "$0")"
case "$1" in
list-windows) cat activity ;;
capture-pane) cat screen ;;
display-message) case "$5" in *pane_pid*) echo 999999999 ;; *) echo "%7 0" ;; esac ;;
send-keys)
	echo "$@" >> keys
	if [ "$4" = -l ]; then printf '`+rule+`\n❯ %s\n`+rule+`\n' "$6" > screen
	elif [ "$4" = Enter ] && [ ! -e stuck ]; then printf '`+rule+`\n❯ \n`+rule+`\n' > screen; fi ;;
*) exit 2 ;;
esac
`)
	return p
}

func (p fakePane) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(p.dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (p fakePane) idleSince(t *testing.T, at time.Time) {
	p.write(t, "activity", fmt.Sprintf("%d %d\n", at.Unix(), at.Unix()))
}

func (p fakePane) keys() string {
	b, _ := os.ReadFile(filepath.Join(p.dir, "keys"))
	return string(b)
}

// judgedRunner has one task, idle for two hours, and a judge that always answers v, err.
func judgedRunner(t *testing.T, session, screen string, v IdleVerdict, err error) (*Runner, *store.Store, model.Task, fakePane, *atomic.Int32) {
	t.Helper()
	st, ts := newTestAPI(t)
	task := runningTask(t, st, session)
	pane := newFakePane(t, screen, time.Now().Add(-2*time.Hour))
	calls := &atomic.Int32{}
	r := &Runner{
		Client: NewClient(ts.URL, ts.Client()), Machine: "pc", TmuxBin: pane.bin,
		IdleTimeout: time.Hour, NudgePause: time.Millisecond,
		active: map[int64]string{task.ID: session},
		IdleJudge: func(context.Context, IdleEvidence) (IdleVerdict, error) {
			calls.Add(1)
			return v, err
		},
	}
	return r, st, task, pane, calls
}

func reap(t *testing.T, r *Runner) {
	t.Helper()
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}
}

func wantTask(t *testing.T, st *store.Store, id int64, status string, inError ...string) {
	t.Helper()
	got, err := st.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != status {
		t.Fatalf("status = %s (%q), want %s", got.Status, got.Error, status)
	}
	for _, s := range inError {
		if !strings.Contains(got.Error, s) {
			t.Errorf("error %q does not contain %q", got.Error, s)
		}
	}
}

var asks = IdleVerdict{Verdict: VerdictQuestion, Question: "Red or blue?", Reason: "it asks for a color"}

func TestReapLeavesALongJobAndChecksItAgainAfterAnotherTimeout(t *testing.T) {
	r, st, task, pane, calls := judgedRunner(t, "claude-slow", emptyBox, IdleVerdict{Verdict: VerdictLongJob, Reason: "tests run"}, nil)
	reap(t, r)
	reap(t, r)
	if calls.Load() != 1 {
		t.Fatalf("judged %d times within one idle timeout, want 1", calls.Load())
	}
	later := func() { r.setIdle(task, func(c *idleCheck) { c.judgedAt = c.judgedAt.Add(-time.Hour) }) }
	for range 5 { // there is no limit
		later()
		reap(t, r)
	}
	if calls.Load() != 6 {
		t.Fatalf("judged %d times over six idle timeouts, want 6", calls.Load())
	}
	later()
	pane.idleSince(t, time.Now())
	reap(t, r)
	if calls.Load() != 6 {
		t.Fatal("new pane activity did not restart the clock")
	}
	wantTask(t, st, task.ID, model.TaskStatusRunning)
	if r.ActiveSlots() != 1 || pane.keys() != "" {
		t.Fatalf("want the slot kept and nothing typed, got %d slots, keys %q", r.ActiveSlots(), pane.keys())
	}
}

func TestReapFlagsAStuckSessionWithTheReason(t *testing.T) {
	r, st, task, pane, _ := judgedRunner(t, "claude-stuck", emptyBox, IdleVerdict{Verdict: VerdictStuck, Reason: "its build\nfailed"}, nil)
	reap(t, r)
	wantTask(t, st, task.ID, model.TaskStatusNeedsReview, "idle for 2h0m0s without calling complete_task: its build failed")
	if r.ActiveSlots() != 0 || pane.keys() != "" {
		t.Fatalf("want the slot freed and nothing typed, got %d slots, keys %q", r.ActiveSlots(), pane.keys())
	}
}

func TestReapNudgesAQuestionOnceThenFlagsIt(t *testing.T) {
	r, st, task, pane, _ := judgedRunner(t, "claude-asks", emptyBox, asks, nil)
	reap(t, r)
	wantTask(t, st, task.ID, model.TaskStatusRunning)
	want := "send-keys -t %7 -l -- " + nudgeText + "\nsend-keys -t %7 Enter\n"
	if pane.keys() != want {
		t.Fatalf("typed %q, want %q", pane.keys(), want)
	}
	reap(t, r) // the next pass is too early to judge what came of it
	wantTask(t, st, task.ID, model.TaskStatusRunning)

	r.setIdle(task, func(c *idleCheck) { c.judgedAt = c.judgedAt.Add(-time.Hour) })
	reap(t, r)
	wantTask(t, st, task.ID, model.TaskStatusNeedsReview, `"Red or blue?"`, "already told")
	if pane.keys() != want {
		t.Fatalf("typed again: %q", pane.keys())
	}
}

func TestReapFlagsAQuestionItCannotNudge(t *testing.T) {
	for _, c := range []struct{ name, session, screen, why string }{
		{"a dialog", "claude-asks", dialogBox, "no input box"},
		{"a draft", "claude-asks", draftBox, "unsent text"},
		{"agy without the claudio server", "agy-asks", emptyBox, "no MCP config"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, st, task, pane, _ := judgedRunner(t, c.session, c.screen, asks, nil)
			r.AgyConfigDir = t.TempDir()
			reap(t, r)
			wantTask(t, st, task.ID, model.TaskStatusNeedsReview, `"Red or blue?"`, c.why)
			if pane.keys() != "" {
				t.Fatalf("typed %q", pane.keys())
			}
		})
	}
	t.Run("not submitted", func(t *testing.T) {
		r, st, task, pane, _ := judgedRunner(t, "claude-asks", emptyBox, asks, nil)
		pane.write(t, "stuck", "")
		reap(t, r)
		wantTask(t, st, task.ID, model.TaskStatusNeedsReview, `"Red or blue?"`, "not submitted")
	})
}

func TestReapFlagsWhenTheJudgeFails(t *testing.T) {
	for _, c := range []struct {
		name string
		v    IdleVerdict
		err  error
		want string
	}{
		{"error", IdleVerdict{}, errors.New("no account"), "the idle check failed: no account"},
		{"unknown verdict", IdleVerdict{Verdict: "fine"}, nil, `unknown verdict "fine"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, st, task, _, _ := judgedRunner(t, "claude-idle", emptyBox, c.v, c.err)
			reap(t, r)
			wantTask(t, st, task.ID, model.TaskStatusNeedsReview, "idle for 2h0m0s", c.want)
		})
	}
}

func TestReapHangingJudgeTimesOutWithoutHoldingUpOthers(t *testing.T) {
	r, st, task, _, _ := judgedRunner(t, "claude-idle", emptyBox, IdleVerdict{}, nil)
	gone := runningTask(t, st, "") // listed after the idle one
	r.JudgeTimeout = 300 * time.Millisecond
	r.IdleJudge = func(ctx context.Context, _ IdleEvidence) (IdleVerdict, error) {
		for ctx.Err() == nil { // the other task is flagged while this one waits
			if got, _ := st.GetTask(gone.ID); got.Status == model.TaskStatusNeedsReview {
				<-ctx.Done()
				return IdleVerdict{}, ctx.Err()
			}
			time.Sleep(5 * time.Millisecond)
		}
		return IdleVerdict{}, errors.New("the gone task was held up")
	}
	reap(t, r)
	wantTask(t, st, gone.ID, model.TaskStatusNeedsReview, "ended without calling")
	wantTask(t, st, task.ID, model.TaskStatusNeedsReview, "the idle check failed: no answer within 300ms")
}

func TestReapDropsAVerdictOnASessionThatMoved(t *testing.T) {
	r, st, task, pane, _ := judgedRunner(t, "claude-back", emptyBox, IdleVerdict{}, nil)
	r.IdleJudge = func(context.Context, IdleEvidence) (IdleVerdict, error) {
		pane.idleSince(t, time.Now())
		return IdleVerdict{Verdict: VerdictStuck}, nil
	}
	reap(t, r)
	wantTask(t, st, task.ID, model.TaskStatusRunning)
}

func TestReapDoesNotJudgeAModelRejectionOrAStoppingRunner(t *testing.T) {
	r, st, task, _, calls := judgedRunner(t, "claude-model", "There's an issue with the selected model (x).", IdleVerdict{Verdict: VerdictLongJob}, nil)
	reap(t, r)
	wantTask(t, st, task.ID, model.TaskStatusNeedsReview, "rejected its model")
	if calls.Load() != 0 {
		t.Fatal("a model rejection was judged")
	}

	r, st, task, _, _ = judgedRunner(t, "claude-idle", emptyBox, IdleVerdict{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	r.IdleJudge = func(ctx context.Context, _ IdleEvidence) (IdleVerdict, error) {
		cancel()
		return IdleVerdict{}, ctx.Err()
	}
	_ = r.Reap(ctx)
	wantTask(t, st, task.ID, model.TaskStatusRunning)
}

func TestIdleEvidenceAndNudgeMemoryComeFromTheTranscript(t *testing.T) {
	cfg := t.TempDir()
	dir := filepath.Join(cfg, "projects", usage.ClaudeProjectKey("/w/task-1"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pane := newFakePane(t, emptyBox, time.Now())
	r := &Runner{TmuxBin: pane.bin, ClaudeConfigDirs: []string{cfg}}
	task := model.Task{ID: 1, Title: "Paint", TmuxSession: "claude-task-1", WorktreePath: "/w/task-1"}
	transcript := `{"type":"custom-title","customTitle":"claude-task-1"}
{"type":"user","message":{"content":"` + nudgePrefix + ` …"}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Which color?"}]}}
`
	path := filepath.Join(dir, "s.jsonl")
	if err := os.WriteFile(path, []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}
	prompt := r.idleEvidence(context.Background(), task, time.Hour).prompt()
	for _, want := range []string{"Task #1: Paint", "agent] Which color?", "⏺ Red or blue?", "(none besides the agent)"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the judge's prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "go with red") {
		t.Error("the judge sees the input box's suggestion")
	}
	if !r.wasNudged(task) {
		t.Error("a nudge from before a restart was forgotten")
	}
	card := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__claudio__ask_question","input":{}}]}}`
	if err := os.WriteFile(path, []byte(transcript+card), 0o644); err != nil {
		t.Fatal(err)
	}
	if r.wasNudged(task) {
		t.Error("a question after a card counts as already nudged")
	}
}

func TestInputBox(t *testing.T) {
	agyRule := "\x1b[90m────────────────"
	for _, c := range []struct {
		name, screen, text string
		shown              bool
	}{
		{"claude, suggestion", emptyBox, "", true},
		{"claude, two line draft", rule + "\n❯ one\n  two\n" + rule, "one two", true},
		{"claude, 256 colors are not dim", rule + "\n❯ \x1b[38;5;2mred\n" + rule, "red", true},
		{"agy, placeholder", agyRule + "\n\x1b[94m>\x1b[39m \x1b[90mAuto mode: …\n" + agyRule + "\x1b[2m ctx 0%", "", true},
		{"agy, draft", agyRule + "\n\x1b[94m>\x1b[39m yes\n" + agyRule, "yes", true},
		{"dialog", dialogBox, "", false},
		{"agy's trust dialog", "Do you trust it?\n\n\x1b[94m> Yes, I trust this folder\n\x1b[39m  No, exit", "", false},
		{"a shell", " PC  ~ ❯ ls", "", false},
	} {
		if text, shown := inputBox(c.screen); text != c.text || shown != c.shown {
			t.Errorf("%s: got %q %v, want %q %v", c.name, text, shown, c.text, c.shown)
		}
	}
}

func TestFormatProcesses(t *testing.T) {
	got := formatProcesses(`
    1     0 10-00:00:00 /sbin/init
   10     1    01:00:05 zsh -c launch
   11    10    01:00:05 claude --name x
   12    11    01:00:03 claudio-proxy
   13    11       50:00 zsh -c source /h/shell-snapshots/s.sh && eval 'make test'
   14    13       00:20 sleep 30
   99     1       00:01 other`, 10)
	want := `running for 1h0m5s: claude --name x  (the agent)
  running for 1h0m3s: claudio-proxy  (started with the session)
  running for 50m0s: zsh -c source /h/shell-snapshots/s.sh && eval 'make test'
    running for 20s: sleep 30`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestClaudeIdleJudge(t *testing.T) {
	answer := `{"is_error":false,"structured_output":{"verdict":"question","question":"A?","reason":"asks"}}`
	dir := t.TempDir()
	judge := func(body string) (IdleVerdict, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		return ClaudeIdleJudge(writeScript(t, filepath.Join(dir, "clauto"), "cd "+dir+"\n"+body), "haiku")(ctx, IdleEvidence{Title: "T"})
	}
	// The first account fails; the next pick works.
	v, err := judge(`echo "$@" > args; cat > stdin
[ -e tried ] || { touch tried; echo '{"result":"needs login"}'; exit 1; }
echo 'Launching as a@b (5% 5h)'; echo '` + answer + `'`)
	if err != nil || v != (IdleVerdict{Verdict: VerdictQuestion, Question: "A?", Reason: "asks"}) {
		t.Fatalf("got %+v, %v", v, err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	if !strings.Contains(string(args), "--model haiku") || !strings.Contains(string(stdin), ": T\n") {
		t.Errorf("args %q, stdin %q", args, stdin)
	}
	if _, err := judge(`echo '{"result":"needs login"}'; exit 1`); err == nil || !strings.Contains(err.Error(), "needs login") {
		t.Errorf("a failed run: %v", err)
	}
	if _, err := judge(`echo sorry`); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Errorf("an unreadable answer: %v", err)
	}
	start := time.Now()
	if _, err := judge(`sleep 20 & wait`); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Errorf("a hanging run: %v after %s", err, time.Since(start))
	}
}
