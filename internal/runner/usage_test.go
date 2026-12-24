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
	"strconv"
	"strings"
	"sync"
	"testing"

	"claudio/internal/model"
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
