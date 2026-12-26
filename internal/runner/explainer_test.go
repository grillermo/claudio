package runner

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"claudio/internal/model"
	"claudio/internal/store"
)

const agyUsageOK = "Gemini Models\tWeekly Limit Remaining\t66%\t2027-01-01T18:23:43Z\n" +
	"Gemini Models\tFive Hour Limit Remaining\t57%\t2026-12-26T08:14:54Z\n" +
	"Claude and GPT models\tWeekly Limit Remaining\t50%\t2026-12-29T20:02:44Z\n" +
	"Claude and GPT models\tFive Hour Limit Remaining\t100%\t\n"

func TestExplainerPrompt(t *testing.T) {
	p := explainerPrompt(7, "Explain the reaper.", " Knows Rails. ")
	for _, want := range []string{
		"## About the person you're explaining this to\nKnows Rails.\n",
		"## What to explain\nExplain the reaper.\n",
		"upload_file", "explainer-7-", "ensure_unique_name",
		"~/.local/bin/claudio notify --title", "--link", "complete_task",
		"If the upload fails, put the whole explanation in the complete_task summary",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if p := explainerPrompt(7, "Explain it.", " "); strings.Contains(p, "About the person") {
		t.Errorf("an empty profile left its section:\n%s", p)
	}
}

func TestAgyQuotaSpent(t *testing.T) {
	claudeSpent := strings.Replace(agyUsageOK, "\t100%", "\t0%", 1)
	allSpent := strings.Replace(claudeSpent, "\t57%", "\t0%", 1)
	for _, c := range []struct {
		name, usage, mdl string
		spent            bool
	}{
		{"room", agyUsageOK, "claude-sonnet-5-5-medium", false},
		{"claude spent", claudeSpent, "claude-sonnet-5-5-medium", true},
		{"display name", claudeSpent, "Claude Sonnet 5.5 (Medium)", true},
		{"other group spent", claudeSpent, "gemini-4-neon-low", false},
		{"unknown model, one group left", claudeSpent, "", false},
		{"unknown model, all spent", allSpent, "", true},
		{"unreadable", "surprise", "gemini-4-neon-low", false},
	} {
		if got := agyQuotaSpent(c.usage, c.mdl); (got != "") != c.spent {
			t.Errorf("%s: agyQuotaSpent = %q, want spent=%v", c.name, got, c.spent)
		}
	}
}

func TestAgyPaneFailure(t *testing.T) {
	for _, c := range []struct{ name, pane, want string }{
		{"healthy", "> Explain why the quota reached zero\n● Explored 2 files", ""},
		{"signed out", "Welcome to the Antigravity CLI. You are currently not signed in.\n Select login method:\n > 1. Continue with Google", "not signed in"},
		{"exited", "error: bad flag\n\n[agy exited with status 2 - press any key to close]", "error: bad flag"},
		{"third-party limit, wrapped", "5-hour third-party usage limit\n  reached. Switch to Gemini models or wait for your limit to reset. Resets in\n  4h50m10s.", "out of quota: 5-hour third-party usage limit reached."},
		{"individual quota", "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 28h32m35s.", "out of quota: Individual quota reached."},
	} {
		got := agyPaneFailure(c.pane)
		if (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: agyPaneFailure = %q, want %q", c.name, got, c.want)
		}
	}
}

// explainerRunner is a clauto-only runner with a server that holds a profile, a fake clauton that
// records its arguments in <bin>/args, a fake agy whose `usage` runs usage, and a fake tmux that
// shows pane. Only a kill-session leaves <bin>/killed.
func explainerRunner(t *testing.T, usage, pane string) (r *Runner, st *store.Store, bin, wt string) {
	t.Helper()
	st, ts := newTestAPI(t)
	if _, err := st.SetExplainerProfile("Knows Rails."); err != nil {
		t.Fatal(err)
	}
	mdl, effort := "gemini-4-neon-high", "high"
	if _, err := st.SetSettings(model.UpdateModelSettingsRequest{AgyExplainerModel: &mdl, AgyExplainerEffort: &effort}); err != nil {
		t.Fatal(err)
	}
	bin = t.TempDir()
	wt = filepath.Join(t.TempDir(), "task-7")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"usage-ok": agyUsageOK, "pane": pane, "mcp_config.json": `{"mcpServers":{"claudio":{"command":"claudio-proxy"}}}`} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r = &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		AgentCmd:     AgentCmdClauto,
		ClautonBin:   writeScript(t, filepath.Join(bin, "clauton"), `printf '%s\0' "$@" > "$(dirname "$0")/args"; echo claude-task-7`+"\n"),
		AgyBin:       writeScript(t, filepath.Join(bin, "agy"), `dir=$(dirname "$0"); [ "$1" = usage ] || exit 0; `+usage+"\n"),
		AgyConfigDir: bin,
		AgyStartWait: -1,
		TmuxBin: writeScript(t, filepath.Join(bin, "tmux"), `dir=$(dirname "$0")
case "$1" in
has-session) exit 1 ;;
new-session) printf '%s\0' "$@" > "$dir/new-session" ;;
capture-pane) cat "$dir/pane" ;;
kill-session) touch "$dir/killed" ;;
esac
`),
	}
	r.init()
	return r, st, bin, wt
}

func TestExplainerRunsOnAgyWhateverAgentCmdSays(t *testing.T) {
	for _, agentCmd := range []string{AgentCmdClauto, AgentCmdAgent, AgentCmdAgy} {
		r, _, bin, wt := explainerRunner(t, `cat "$dir/usage-ok"`, "● Explored 2 files")
		r.AgentCmd = agentCmd
		r.PickerBin = writeScript(t, filepath.Join(bin, "picker"), "echo someone@example.com\n")
		l, err := r.launchTaskInfo(context.Background(), wt, "claudio/task-7", 7, model.TaskKindExplainer, "p")
		if err != nil {
			t.Fatal(err)
		}
		if l.Agent != model.AgentAgy || l.Model != "gemini-4-neon-high" || l.Effort != "high" {
			t.Errorf("%s: launched %+v, want agy with the explainer model and effort", agentCmd, l)
		}
		if _, err := os.Stat(filepath.Join(bin, "args")); err == nil {
			t.Errorf("%s: clauton ran too", agentCmd)
		}
	}
}

func TestExplainerFallsBackToClaudeWithAWarning(t *testing.T) {
	const ok = `cat "$dir/usage-ok"`
	for _, c := range []struct {
		name, usage, pane string
		breakIt           func(r *Runner, bin string)
		want              string
		started           bool // agy's session was started, so it must be killed
	}{
		{name: "missing binary", usage: ok, breakIt: func(r *Runner, bin string) { r.AgyBin = filepath.Join(bin, "nope") }, want: "agy not found"},
		{name: "no claudio MCP server", usage: ok, breakIt: func(r *Runner, bin string) {
			os.WriteFile(filepath.Join(bin, "mcp_config.json"), []byte(`{"mcpServers":{}}`), 0o644)
		}, want: "agy mcp add claudio"},
		{name: "signed out", usage: `echo "Error: Please sign in to view account usage."; exit 1`, want: "not signed in"},
		{name: "quota spent", usage: `sed 's/57%/0%/' "$dir/usage-ok"`, want: "Five Hour Limit Remaining: 0%"},
		{name: "quota error in the session", usage: ok, pane: "Individual quota reached. Please upgrade. Resets in 28h32m35s.", want: "Individual quota reached", started: true},
		{name: "tmux cannot start the session", usage: ok, breakIt: func(r *Runner, bin string) {
			r.TmuxBin = writeScript(t, filepath.Join(bin, "tmux-broken"), `case "$1" in
new-session) echo "server exited unexpectedly" >&2; exit 1 ;;
kill-session) touch "$(dirname "$0")/killed" ;;
*) exit 1 ;;
esac
`)
		}, want: "server exited unexpectedly"},
		{name: "exits at start", usage: ok, pane: "error: boom\n[agy exited with status 1 - press any key to close]", want: "error: boom", started: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, st, bin, wt := explainerRunner(t, c.usage, c.pane)
			if c.breakIt != nil {
				c.breakIt(r, bin)
			}
			ctx := context.Background()
			prompt := r.composeExplainer(ctx, 7, "Explain the reaper.")
			l, err := r.launchTaskInfo(ctx, wt, "claudio/task-7", 7, model.TaskKindExplainer, prompt)
			if err != nil {
				t.Fatal(err)
			}
			if l.Agent != model.AgentClaude || l.Session != "claude-task-7" {
				t.Errorf("launched %+v, want Claude", l)
			}
			args := readNUL(t, filepath.Join(bin, "args"))
			if got := args[len(args)-1]; got != prompt || !strings.Contains(got, "Knows Rails.") || !strings.Contains(got, "upload_file") {
				t.Errorf("Claude's prompt = %q", got)
			}
			if slices.Contains(args, "gemini-4-neon-high") {
				t.Errorf("Claude got agy's model: %q", args)
			}
			if _, err := os.Stat(filepath.Join(bin, "killed")); (err == nil) != c.started {
				t.Errorf("agy session killed = %v, want %v", err == nil, c.started)
			}
			av, err := st.GetAvailableModels()
			if err != nil {
				t.Fatal(err)
			}
			if w := av.ModelWarning; w == nil || w.Agent != "agy" || w.TaskID != 7 || !strings.Contains(w.Message, "ran on Claude") || !strings.Contains(w.Message, c.want) {
				t.Errorf("model warning = %+v, want one about %q", w, c.want)
			}
		})
	}
}

// `agy usage` failing for a reason that says nothing about the account must not cost agy the task.
func TestExplainerTriesAgyWhenUsageCannotBeRead(t *testing.T) {
	r, _, _, wt := explainerRunner(t, "echo 'network is unreachable' >&2; exit 1", "")
	l, err := r.launchTaskInfo(context.Background(), wt, "b", 7, model.TaskKindExplainer, "p")
	if err != nil || l.Agent != model.AgentAgy {
		t.Fatalf("launched %+v, %v; want agy", l, err)
	}
}

func TestHandleRunGivesOnlyExplainersTheProfile(t *testing.T) {
	for kind, want := range map[string]bool{model.TaskKindExplainer: true, model.TaskKindTask: false} {
		r, st, bin, _ := explainerRunner(t, "exit 1", "")
		r.AgyBin = filepath.Join(bin, "nope") // both kinds run on Claude, so both prompts are in args
		repo := initTestRepo(t)
		r.AppsDir, r.Machine = filepath.Dir(repo), "pc"
		task, err := st.CreateTask(model.CreateTaskRequest{App: filepath.Base(repo), Prompt: "Explain the reaper.", Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.handleRun(context.Background(), task, nil, nil); err != nil {
			t.Logf("claim: %v", err)
		}
		args := readNUL(t, filepath.Join(bin, "args"))
		if got := strings.Contains(args[len(args)-1], "Knows Rails."); got != want {
			t.Errorf("kind %s: profile in the prompt = %v, want %v", kind, got, want)
		}
		stored, err := r.Client.Task(context.Background(), task.ID)
		if err != nil || strings.Contains(stored.Prompt, "Knows Rails.") {
			t.Errorf("kind %s: stored prompt = %q, %v", kind, stored.Prompt, err)
		}
	}
}

func TestExplainerNeedsReviewWhenAgyAndClaudeBothFail(t *testing.T) {
	r, st, bin, _ := explainerRunner(t, "exit 1", "")
	r.AgyBin = filepath.Join(bin, "nope")
	r.ClautonBin = writeScript(t, filepath.Join(bin, "clauton-broken"), "echo 'no account has headroom' >&2; exit 1\n")
	repo := initTestRepo(t)
	r.AppsDir, r.Machine = filepath.Dir(repo), "pc"
	task, err := st.CreateTask(model.CreateTaskRequest{App: filepath.Base(repo), Prompt: "Explain the reaper.", Kind: model.TaskKindExplainer})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	if task, err = st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	if err := r.handleRun(context.Background(), task, nil, nil); err == nil {
		t.Fatal("handleRun succeeded with no agent to run")
	}
	got, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.TaskStatusNeedsReview || !strings.Contains(got.Error, "no account has headroom") {
		t.Errorf("task = %s %q, want needs_review with Claude's error", got.Status, got.Error)
	}
}
