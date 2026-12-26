package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

func TestLaunchTaskInfoReportsClaudeModelAndEffort(t *testing.T) {
	bin := t.TempDir()
	clauton := writeScript(t, filepath.Join(bin, "clauton"), "echo claude-task-7\n")
	r := &Runner{
		AgentCmd:   AgentCmdClauto,
		ClautonBin: clauton,
		TmuxBin:    fakeAgyTmux(t, bin, "none"),
		TaskModels: TaskModels{Plan: "opus", PlanEffort: "high", Execute: "sonnet"},
	}
	r.init()
	got, err := r.launchTaskInfo(context.Background(), t.TempDir(), "claudio/task-7", 7, model.TaskKindPlan, "plan it")
	if err != nil {
		t.Fatal(err)
	}
	want := launched{Session: "claude-task-7", Agent: model.AgentClaude, Model: "opus", Effort: "high"}
	if got != want {
		t.Fatalf("launched = %+v, want %+v", got, want)
	}
	// A kind with no override reports the agent's default as empty strings.
	got, err = r.launchTaskInfo(context.Background(), t.TempDir(), "claudio/task-8", 8, model.TaskKindTask, "do it")
	if err != nil || got.Model != "" || got.Effort != "" || got.Agent != model.AgentClaude {
		t.Fatalf("task kind launched = %+v, %v; want claude with no model or effort", got, err)
	}
}

func TestLaunchTaskInfoReportsAgyModelAndEffort(t *testing.T) {
	bin := t.TempDir()
	wt := filepath.Join(t.TempDir(), "task-7")
	os.MkdirAll(wt, 0o755)
	agy := writeScript(t, filepath.Join(bin, "agy"), "exit 0\n")
	r := &Runner{
		AgentCmd:      AgentCmdAgy,
		AgyBin:        agy,
		AgyTaskModel:  "gemini-4-neon-low",
		AgyTaskModels: AgyTaskModels{PlanModel: "gemini-4-neon", PlanEffort: "medium"},
		TmuxBin:       fakeAgyTmux(t, bin, "none"),
	}
	r.init()
	got, err := r.launchTaskInfo(context.Background(), wt, "claudio/task-7", 7, model.TaskKindPlan, "plan")
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent != model.AgentAgy || got.Model != "gemini-4-neon" || got.Effort != "medium" || got.Session == "" {
		t.Fatalf("launched = %+v", got)
	}
}

// recordingProxy forwards to the real test API and keeps the request bodies it saw.
type recordingProxy struct {
	*httptest.Server
	mu     sync.Mutex
	bodies map[string][]byte // "METHOD path" -> last body
}

func newRecordingProxy(t *testing.T, upstream string) *recordingProxy {
	t.Helper()
	u, _ := url.Parse(upstream)
	rp := &recordingProxy{bodies: map[string][]byte{}}
	proxy := httputil.NewSingleHostReverseProxy(u)
	rp.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		rp.mu.Lock()
		rp.bodies[r.Method+" "+r.URL.Path] = body
		rp.mu.Unlock()
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(rp.Close)
	return rp
}

func (rp *recordingProxy) body(key string) []byte {
	rp.mu.Lock()
	defer rp.mu.Unlock()
	return rp.bodies[key]
}

func TestHandleRunClaimCarriesAgentModelEffort(t *testing.T) {
	st, ts := newTestAPI(t)
	rp := newRecordingProxy(t, ts.URL)
	appsDir := t.TempDir()
	repo := filepath.Join(appsDir, "demo")
	os.MkdirAll(repo, 0o755)
	runGit(t, repo, "init", "-b", "main")
	runGit(t, repo, "config", "user.email", "test@example.com")
	runGit(t, repo, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o644)
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "init")

	bin := t.TempDir()
	clauton := writeScript(t, filepath.Join(bin, "clauton"), "echo claude-demo-task-1\n")
	task, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Title: "Work", Prompt: "do work"})
	st.ApplySuggestions("demo", model.SuggestionsRequest{})
	q := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q})

	r := &Runner{
		Client:     NewClient(rp.URL, rp.Client()),
		AppsDir:    appsDir,
		Machine:    "pc",
		ClautonBin: clauton,
		TmuxBin:    fakeAgyTmux(t, bin, "none"),
		TaskModels: TaskModels{Execute: "sonnet", ExecuteEffort: "low"},
	}
	r.init()
	if err := r.handleRun(context.Background(), model.Task{ID: task.ID, App: "demo", Kind: model.TaskKindExecute, Prompt: "do work"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	var claim model.TransitionRequest
	raw := rp.body("POST /api/tasks/" + itoa(task.ID) + "/transitions/claim")
	if err := json.Unmarshal(raw, &claim); err != nil {
		t.Fatalf("claim body %q: %v", raw, err)
	}
	if claim.Agent != "claude" || claim.Model != "sonnet" || claim.Effort != "low" || !strings.HasPrefix(claim.TmuxSession, "claude-") {
		t.Fatalf("claim = %+v, want agent claude, model sonnet, effort low", claim)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestPutTaskRunsSendsTheRunsBody(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody struct {
		Runs []model.TaskRun `json:"runs"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	err := c.PutTaskRuns(context.Background(), 12, []model.TaskRun{{Agent: "claude", SourceRef: "abc", Model: "claude-opus-5-5"}})
	if err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPut || gotPath != "/api/tasks/12/runs" || len(gotBody.Runs) != 1 || gotBody.Runs[0].SourceRef != "abc" {
		t.Fatalf("got %s %s %+v", gotMethod, gotPath, gotBody)
	}
}

// copyFixture puts a usage testdata transcript where Claude Code would have written it for the worktree.
func copyFixture(t *testing.T, cfg, worktree, name, id string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "usage", "testdata", "claude", name))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg, "projects", usage.ClaudeProjectKey(worktree))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// mergeStub answers every request with 200 and records them; PUT bodies and the merged
// transition's request are kept.
type mergeStub struct {
	*httptest.Server
	mu    sync.Mutex
	paths []string
	puts  []struct {
		Runs []model.TaskRun `json:"runs"`
	}
	merged  model.TransitionRequest // the body posted to /transitions/merged
	putCode int                     // status for PUT /runs; 0 means 200
}

func newMergeStub(t *testing.T, putCode int) *mergeStub {
	t.Helper()
	s := &mergeStub{putCode: putCode}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		code := 200
		if r.Method == http.MethodPut {
			var b struct {
				Runs []model.TaskRun `json:"runs"`
			}
			json.NewDecoder(r.Body).Decode(&b)
			s.puts = append(s.puts, b)
			if s.putCode != 0 {
				code = s.putCode
			}
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/tasks/9/transitions/merged" {
			json.NewDecoder(r.Body).Decode(&s.merged)
		}
		s.mu.Unlock()
		w.WriteHeader(code)
		if code == 200 {
			json.NewEncoder(w).Encode(model.Task{ID: 1, Status: "done"})
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// mergeReadyRepo makes an app repo with a clean worktree branch so MergeAndCleanup succeeds.
func mergeReadyRepo(t *testing.T, taskID int64) (appsDir, wtPath, branch string) {
	t.Helper()
	appsDir = t.TempDir()
	repo := filepath.Join(appsDir, "demo")
	os.MkdirAll(repo, 0o755)
	runGit(t, repo, "init", "-b", "main")
	runGit(t, repo, "config", "user.email", "test@example.com")
	runGit(t, repo, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o644)
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "init")
	wtPath, branch, err := PrepareWorktree(context.Background(), repo, taskID)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wtPath, "result.txt"), []byte("done\n"), 0o644)
	runGit(t, wtPath, "add", "result.txt")
	runGit(t, wtPath, "commit", "-m", "task work")
	return appsDir, wtPath, branch
}

func TestHandleMergePostsClaudeRunsThenMerges(t *testing.T) {
	appsDir, wt, branch := mergeReadyRepo(t, 9)
	wantCommit := runGit(t, wt, "rev-parse", "HEAD")
	cfg := t.TempDir()
	copyFixture(t, cfg, wt, "costed.jsonl", "sess-1")
	srv := newMergeStub(t, 0)
	r := &Runner{
		Client: NewClient(srv.URL, srv.Client()), Machine: "pc", AppsDir: appsDir,
		TmuxBin: fakeAgyTmux(t, t.TempDir(), "none"), ClaudeConfigDirs: []string{cfg}, UsageWait: -1,
		active: map[int64]string{9: "claude-task-9-demo"},
	}
	task := model.Task{ID: 9, App: "demo", Branch: branch, WorktreePath: wt, TmuxSession: "claude-task-9-demo"}
	// costed.jsonl is titled claude-task-9-demo, matching the session name above.
	if err := r.handleMerge(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if len(srv.puts) != 1 || len(srv.puts[0].Runs) != 1 {
		t.Fatalf("PUTs = %+v, want one with one run", srv.puts)
	}
	run := srv.puts[0].Runs[0]
	if run.Agent != "claude" || run.SourceRef != "sess-1" || run.CostUSD == nil || *run.CostUSD != 0.75 {
		t.Fatalf("posted run = %+v", run)
	}
	if !slices.Equal(srv.merged.Commits, []string{wantCommit}) {
		t.Fatalf("merged transition commits = %v, want [%s]", srv.merged.Commits, wantCommit)
	}
	// The runs are posted before the task is marked merged.
	want := []string{"PUT /api/tasks/9/runs", "POST /api/tasks/9/transitions/merged"}
	if len(srv.paths) != 2 || srv.paths[0] != want[0] || srv.paths[1] != want[1] {
		t.Fatalf("requests = %q, want %q", srv.paths, want)
	}
}

// mergeWith runs handleMerge for task 9 and returns the stub's request log.
func mergeWith(t *testing.T, cfgDirs func(wt string) []string, putCode int) *mergeStub {
	t.Helper()
	appsDir, wt, branch := mergeReadyRepo(t, 9)
	srv := newMergeStub(t, putCode)
	r := &Runner{
		Client: NewClient(srv.URL, srv.Client()), Machine: "pc", AppsDir: appsDir,
		TmuxBin: fakeAgyTmux(t, t.TempDir(), "none"), ClaudeConfigDirs: cfgDirs(wt), UsageWait: -1,
		active: map[int64]string{9: "claude-task-9-demo"},
	}
	task := model.Task{ID: 9, App: "demo", Branch: branch, WorktreePath: wt, TmuxSession: "claude-task-9-demo"}
	if err := r.handleMerge(context.Background(), task); err != nil {
		t.Fatalf("collection trouble must not fail the merge: %v", err)
	}
	return srv
}

func TestHandleMergeStillMergesWhenTheServerRejectsTheRuns(t *testing.T) {
	srv := mergeWith(t, func(wt string) []string {
		cfg := t.TempDir()
		copyFixture(t, cfg, wt, "costed.jsonl", "sess-1")
		return []string{cfg}
	}, 500)
	if last := srv.paths[len(srv.paths)-1]; last != "POST /api/tasks/9/transitions/merged" || len(srv.puts) != 1 {
		t.Fatalf("requests = %q, want the PUT attempted and the merge still reported last", srv.paths)
	}
}

func TestHandleMergeStillMergesWhenNoTranscriptExists(t *testing.T) {
	srv := mergeWith(t, func(string) []string { return []string{t.TempDir()} }, 0)
	if len(srv.puts) != 0 || srv.paths[len(srv.paths)-1] != "POST /api/tasks/9/transitions/merged" {
		t.Fatalf("requests = %q, want no PUT and the merge reported", srv.paths)
	}
}

func TestHandleMergeSkipsAgyTasks(t *testing.T) {
	appsDir, wt, branch := mergeReadyRepo(t, 9)
	srv := newMergeStub(t, 0)
	r := &Runner{
		Client: NewClient(srv.URL, srv.Client()), Machine: "pc", AppsDir: appsDir,
		TmuxBin: fakeAgyTmux(t, t.TempDir(), "none"), ClaudeConfigDirs: []string{t.TempDir()}, UsageWait: -1,
		active: map[int64]string{9: "agy-task-9"},
	}
	task := model.Task{ID: 9, App: "demo", Branch: branch, WorktreePath: wt, TmuxSession: "agy-task-9-demo"}
	if err := r.handleMerge(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if len(srv.puts) != 0 {
		t.Fatalf("an agy task must not post Claude runs, got %+v", srv.puts)
	}
}

func TestCollectClaudeRunsWaitsForTheCostState(t *testing.T) {
	cfg := t.TempDir()
	const wt = "/w/c/demo/.worktrees/task-9"
	copyFixture(t, cfg, wt, "nocost.jsonl", "sess-1") // no cost-state yet: Complete=false
	r := &Runner{ClaudeConfigDirs: []string{cfg}, UsageWait: 2 * time.Second}
	go func() {
		time.Sleep(700 * time.Millisecond) // Claude exits and writes its totals
		copyFixture(t, cfg, wt, "costed.jsonl", "sess-1")
	}()
	start := time.Now()
	runs := r.collectClaudeRuns(context.Background(), model.Task{ID: 9, WorktreePath: wt, TmuxSession: "claude-task-9-demo"}, time.Now())
	if len(runs) != 1 || !runs[0].Complete || runs[0].Source != "claude-cost-state" {
		t.Fatalf("runs = %+v, want the completed run", runs)
	}
	if time.Since(start) > 1900*time.Millisecond {
		t.Fatalf("took %v: it should stop waiting as soon as the run is complete", time.Since(start))
	}
}

func TestCollectClaudeRunsGivesUpAfterTheWait(t *testing.T) {
	cfg := t.TempDir()
	const wt = "/w/c/demo/.worktrees/task-9"
	copyFixture(t, cfg, wt, "nocost.jsonl", "sess-1")
	r := &Runner{ClaudeConfigDirs: []string{cfg}, UsageWait: 600 * time.Millisecond}
	runs := r.collectClaudeRuns(context.Background(), model.Task{ID: 9, WorktreePath: wt, TmuxSession: "claude-task-9-demo"}, time.Now())
	if len(runs) != 1 || runs[0].Complete {
		t.Fatalf("runs = %+v, want the incomplete run posted anyway", runs)
	}
}
