package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

const checksTranscript = `{"type":"custom-title","customTitle":"claude-task-9-demo","sessionId":"s"}
{"type":"assistant","timestamp":"2026-12-22T10:00:00.000Z","message":{"model":"claude-opus-5-5","id":"m1","usage":{"input_tokens":1,"output_tokens":1},"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"SECRET=hunter2 go test ./..."}}]}}
{"type":"user","timestamp":"2026-12-22T10:00:09.000Z","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok  \tdemo\t0.1s","is_error":false}]}}
`

func saveTranscript(t *testing.T, cfg, worktree, body string) {
	t.Helper()
	dir := filepath.Join(cfg, "projects", usage.ClaudeProjectKey(worktree))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHandleMergeStoresTheChecks(t *testing.T) {
	st, ts := newTestAPI(t)
	rp := newRecordingProxy(t, ts.URL)
	task, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Title: "Work", Prompt: "do work"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := t.TempDir()
	saveTranscript(t, cfg, "/w/task-9", checksTranscript)
	r := &Runner{Client: NewClient(rp.URL, rp.Client()), ClaudeConfigDirs: []string{cfg}, UsageWait: -1}
	task.WorktreePath, task.TmuxSession = "/w/task-9", "claude-task-9-demo"
	r.postRunsForMerge(context.Background(), task)

	got, err := st.ListTaskChecks(task.ID)
	want := model.TaskCheck{Kind: "test", Command: "go test ./...", Runs: 1, LastResult: "passed",
		LastRunAt: time.Date(2026, 12, 22, 10, 0, 9, 0, time.UTC)}
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("checks = %+v, %v; want %+v", got, err, want)
	}
	var body model.PutChecksRequest
	if err := json.Unmarshal(rp.body("PUT /api/tasks/"+itoa(task.ID)+"/checks"), &body); err != nil || len(body.Checks) != 1 {
		t.Fatalf("PUT body: %+v, %v", body, err)
	}
	if runs, _ := st.ListTaskRuns(task.ID); len(runs) != 1 {
		t.Fatalf("the runs are still stored: %+v", runs)
	}
}

func TestHandleMergeStillMergesWhenTheServerRejectsTheChecks(t *testing.T) {
	srv := mergeWith(t, func(wt string) []string {
		cfg := t.TempDir()
		saveTranscript(t, cfg, wt, checksTranscript)
		return []string{cfg}
	}, 500)
	if last := srv.paths[len(srv.paths)-1]; last != "POST /api/tasks/9/transitions/merged" || !slices.Contains(srv.paths, "PUT /api/tasks/9/checks") {
		t.Fatalf("requests = %q, want the checks attempted and the merge still reported last", srv.paths)
	}
}

func TestSlowChecksDoNotDelayAMergeBeyondUsageWait(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if filepath.Base(r.URL.Path) == "checks" {
			<-release
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	defer close(release)
	cfg := t.TempDir()
	saveTranscript(t, cfg, "/w/task-9", checksTranscript+`{"type":"cost-state","totalCostUSD":1,"modelUsage":{}}`+"\n")
	r := &Runner{Client: NewClient(srv.URL, srv.Client()), ClaudeConfigDirs: []string{cfg}, UsageWait: 100 * time.Millisecond}
	start := time.Now()
	r.postRunsForMerge(context.Background(), model.Task{ID: 9, WorktreePath: "/w/task-9", TmuxSession: "claude-task-9-demo"})
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the merge waited %s for the checks", took)
	}
}

func TestSweepPostsClaudeChecks(t *testing.T) {
	cfg := t.TempDir()
	saveTranscript(t, cfg, "/w/task-9", checksTranscript)
	task := model.Task{ID: 9, WorktreePath: "/w/task-9", TmuxSession: "claude-task-9-demo"}
	var posted model.PutChecksRequest
	asked := false
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/runner/stats-pending", func(w http.ResponseWriter, r *http.Request) {
		batch := []model.Task{}
		if !asked {
			batch, asked = append(batch, task), true
		}
		json.NewEncoder(w).Encode(batch)
	})
	mux.HandleFunc("PUT /api/tasks/9/runs", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("PUT /api/tasks/9/checks", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&posted)
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := &Runner{Client: NewClient(srv.URL, nil), Machine: "PC", ClaudeConfigDirs: []string{cfg}}
	if done, err := r.Sweep(context.Background()); err != nil || done != 1 {
		t.Fatalf("done %d err %v", done, err)
	}
	if len(posted.Checks) != 1 || posted.Checks[0].Command != "go test ./..." {
		t.Fatalf("posted checks = %+v", posted.Checks)
	}
}
