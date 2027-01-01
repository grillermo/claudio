package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
	"claudio/internal/usage/usagetest"
)

// resultUsage is the usage part of a real claude -p result (Claude Code 2.1.357), rounded.
const resultUsage = `"session_id":"sess-1","total_cost_usd":0.25,"duration_api_ms":4200,"num_turns":6,"subagent_stats":{"spawned":1},` +
	`"modelUsage":{"claude-haiku-5-5":{"inputTokens":30,"outputTokens":4,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":0.01,"contextWindow":200000},` +
	`"claude-sonnet-5-6":{"inputTokens":12,"outputTokens":900,"thinkingTokens":300,"cacheReadInputTokens":5000,"cacheCreationInputTokens":700,"costUSD":0.24,"contextWindow":1000000}}`

// runPass runs one pass and returns the sessions it saved and its error.
func runPass(t *testing.T, ctx context.Context, o *Orchestrator, repo string) ([]model.TaskRun, error) {
	t.Helper()
	var saved []model.TaskRun
	o.SavePassRuns = func(_ context.Context, jobID int64, runs []model.TaskRun) {
		if jobID != 9 {
			t.Errorf("saved for job %d", jobID)
		}
		saved = append(saved, runs...)
	}
	_, err := o.Run(ctx, repo, model.AppGraph{App: "claudio"}, model.OrchestrateJob{ID: 9, App: "claudio"})
	return saved, err
}

func TestAPassSavesTheUsageClaudePrints(t *testing.T) {
	for name, c := range map[string]struct {
		script  string
		wantErr string
	}{
		"good":             {`echo '{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]},` + resultUsage + `}'`, ""},
		"claude failed":    {`echo 'picked account 2'; echo '{"is_error":true,"result":"limit reached",` + resultUsage + `}'; exit 1`, "clauto -p failed"},
		"unusable answer":  {`echo '{"structured_output":"no JSON here",` + resultUsage + `}'`, "decode orchestrator payload"},
		"breaks the rules": {`echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"A","prompt":"p","kind":"task"}],"edges":[]},` + resultUsage + `}'`, "no placement"},
	} {
		t.Run(name, func(t *testing.T) {
			bin := writeScript(t, filepath.Join(t.TempDir(), "clauto"), "cat >/dev/null\n"+c.script+"\n")
			saved, err := runPass(t, context.Background(), &Orchestrator{ClautoBin: bin, Model: "sonnet"}, t.TempDir())
			if (err == nil) != (c.wantErr == "") || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
				t.Errorf("err = %v, want %q", err, c.wantErr)
			}
			if len(saved) != 1 {
				t.Fatalf("saved %+v", saved)
			}
			r := saved[0]
			if r.Agent != model.AgentClaude || r.Source != model.RunSourceClaudeResult || r.SourceRef != "sess-1" || r.ModelRequested != "sonnet" ||
				r.Model != "claude-sonnet-5-6" || r.ContextWindow != 1000000 || r.APICalls != 6 || r.Subagents != 1 || r.ThinkingTokens != 300 ||
				r.CostUSD == nil || *r.CostUSD != 0.25 || r.CostSource != model.CostSourceClaudeCode || *r.APIDurationMS != 4200 ||
				!r.Complete || r.StartedAt.IsZero() || r.EndedAt.Before(r.StartedAt) {
				t.Errorf("run: %+v", r)
			}
			if len(r.Usage) != 2 || r.Usage[1].OutputTokens != 900 || r.Usage[1].CacheReadTokens != 5000 || r.Usage[1].CacheWriteTokens != 700 || *r.Usage[1].CostUSD != 0.24 {
				t.Errorf("usage: %+v", r.Usage)
			}
		})
	}
}

// A pass that runs out of time is killed before claude prints anything: its transcript has the usage.
func TestAKilledPassSavesTheUsageOfItsTranscript(t *testing.T) {
	repo, cfg, bin := t.TempDir(), t.TempDir(), t.TempDir()
	dir := filepath.Join(cfg, "projects", usage.ClaudeProjectKey(repo))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Another session of the same folder, at the same time.
	line := func(prompt string) string {
		b, _ := json.Marshal(map[string]any{"type": "user", "timestamp": "2027-01-01T10:00:00Z", "message": map[string]any{"role": "user", "content": prompt}})
		return string(b) + "\n"
	}
	const answer = `{"type":"assistant","timestamp":"2027-01-01T10:00:05Z","message":{"id":"m1","model":"claude-sonnet-5-6","usage":{"input_tokens":10,"output_tokens":20,"cache_read_input_tokens":30,"cache_creation_input_tokens":40}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "other.jsonl"), []byte(line("mine")+answer), 0o644); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{Model: "sonnet", ClaudeConfigDirs: []string{cfg}}
	o.ClautoBin = writeScript(t, filepath.Join(bin, "clauto"), `cat > "`+bin+`/prompt"; touch "`+bin+`/read"; exec sleep 30`+"\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { // claude writes its transcript as it goes, then the time runs out
		for range 200 {
			if _, err := os.Stat(filepath.Join(bin, "read")); err == nil {
				prompt, _ := os.ReadFile(filepath.Join(bin, "prompt"))
				_ = os.WriteFile(filepath.Join(dir, "pass.jsonl"), []byte(line(string(prompt))+answer), 0o644)
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
	}()
	saved, err := runPass(t, ctx, o, repo)
	if err == nil {
		t.Error("a killed pass must fail")
	}
	if len(saved) != 1 || saved[0].SourceRef != "pass" || saved[0].Source != model.RunSourceClaudeTranscript || saved[0].OutputTokens != 20 || saved[0].ModelRequested != "sonnet" {
		t.Fatalf("saved %+v", saved)
	}
}

func TestAnAgyPassSavesTheUsageOfItsConversation(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "conv-1", "", "/repo", "2027-01-01 10:00:00.000000000+00:00",
		usagetest.Blob(usagetest.Call{Model: "gemini-4-neon", In: 100, Out: 20, CacheRead: 5, Peak: 120, Window: 512000}))
	agyDir := filepath.Dir(filepath.Dir(d.ConversationPath("conv-1")))
	const initEvent = `echo '{"event":"init","conversation_id":"conv-1","init":{"model":"gemini-4-neon"}}'` + "\n"
	for name, c := range map[string]struct {
		script string
		saved  int
	}{
		"good":            {initEvent + `echo '{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}}'`, 1},
		"stopped early":   {initEvent + "exit 1", 1},
		"no conversation": {"exit 1", 0},
		"not an id":       {`echo '{"event":"init","conversation_id":"../conv-1"}'; exit 1`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			bin := writeScript(t, filepath.Join(t.TempDir(), "agy"), "cat >/dev/null\n"+c.script+"\n")
			saved, _ := runPass(t, context.Background(), &Orchestrator{AgentCmd: AgentCmdAgy, AgyBin: bin, AgyDir: agyDir}, t.TempDir())
			if len(saved) != c.saved {
				t.Fatalf("saved %+v, want %d", saved, c.saved)
			}
			if c.saved == 1 && (saved[0].Source != model.RunSourceAgyGenMetadata || saved[0].SourceRef != "conv-1" || saved[0].OutputTokens != 20 ||
				saved[0].StartedAt.IsZero() || !saved[0].Complete || saved[0].ModelRequested == "") {
				t.Errorf("run: %+v", saved[0])
			}
		})
	}
}

// The whole way: the runner hands a failing pass out and the server has its usage.
func TestAFailedPassIsCountedOnTheServer(t *testing.T) {
	st, ts := newTestAPI(t)
	apps := t.TempDir()
	if err := os.Mkdir(filepath.Join(apps, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	job, err := st.QueueOrchestrate("demo", model.OrchestrateRequest{Summary: "Plan it"})
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{
		Client:  NewClient(ts.URL, ts.Client()),
		AppsDir: apps, Machine: "pc", PollTimeoutS: 1,
		Orchestrator: &Orchestrator{ClautoBin: writeScript(t, filepath.Join(t.TempDir(), "clauto"), `cat >/dev/null; echo '{"is_error":true,`+resultUsage+`}'; exit 1`+"\n")},
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if got, _ := st.GetOrchestrateJob(job.ID); got.Status != model.OrchestrateFailed {
		t.Errorf("job: %+v", got)
	}
	runs, err := st.ListOrchestratorRuns(job.ID)
	if err != nil || len(runs) != 1 || runs[0].SourceRef != "sess-1" || runs[0].OutputTokens != 904 {
		t.Fatalf("runs: %+v, %v", runs, err)
	}
}

func TestSavePassRunsTriesAgainButNotForAMissingJob(t *testing.T) {
	for name, c := range map[string]struct{ status, want int }{
		"server down": {http.StatusInternalServerError, 3}, "job gone": {http.StatusNotFound, 1}, "saved": {http.StatusOK, 1},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != http.MethodPut || r.URL.Path != "/api/orchestrate/jobs/7/runs" {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(c.status)
				fmt.Fprint(w, "[]")
			}))
			defer srv.Close()
			r := &Runner{Client: NewClient(srv.URL, srv.Client()), ClaimRetry: []time.Duration{time.Millisecond, time.Millisecond}}
			ctx, cancel := context.WithCancel(context.Background())
			cancel() // the runner is stopping: the usage is still sent
			r.savePassRuns(ctx, 7, []model.TaskRun{{SourceRef: "s"}})
			if calls != c.want {
				t.Errorf("%d calls, want %d", calls, c.want)
			}
		})
	}
}

// A server that hangs or keeps failing holds the pass only until the deadline of the whole save.
func TestSavePassRunsGivesUpAtItsDeadline(t *testing.T) {
	old := passSaveTimeout
	passSaveTimeout = 200 * time.Millisecond
	defer func() { passSaveTimeout = old }()
	for name, hang := range map[string]bool{"hung server": true, "long wait between tries": false} {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hang {
					<-release
				}
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer srv.Close()
			defer close(release)
			r := &Runner{Client: NewClient(srv.URL, srv.Client()), ClaimRetry: []time.Duration{3 * time.Second}}
			start := time.Now()
			r.savePassRuns(context.Background(), 7, []model.TaskRun{{SourceRef: "s"}})
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("took %v", took)
			}
		})
	}
}

// claude files a transcript under the resolved path of its folder, as /private/var for /var on macOS.
func TestAKilledPassIsFoundThroughASymlink(t *testing.T) {
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	cfg := t.TempDir()
	dir := filepath.Join(cfg, "projects", usage.ClaudeProjectKey(real))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const transcript = `{"type":"user","message":{"role":"user","content":"mine"}}` + "\n" +
		`{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-5-6","usage":{"input_tokens":10,"output_tokens":20}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "pass.jsonl"), []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{ClaudeConfigDirs: []string{cfg}}
	runs := o.claudePassRuns("", link, "mine", "sonnet", time.Now().Add(-time.Minute), time.Now())
	if len(runs) != 1 || runs[0].SourceRef != "pass" {
		t.Fatalf("runs: %+v", runs)
	}
}
