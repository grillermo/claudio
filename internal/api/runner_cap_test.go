package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

func TestAgentLoadCapMath(t *testing.T) {
	for _, tc := range []struct {
		load             model.AgentLoad
		used             int
		orchestrate, run bool
	}{
		{model.AgentLoad{Running: 0, Max: 4}, 0, true, true},
		{model.AgentLoad{Running: 3, Max: 4}, 3, true, true},
		{model.AgentLoad{Running: 3, Orchestrating: true, Max: 4}, 4, false, false},
		{model.AgentLoad{Running: 2, Orchestrating: true, Max: 4}, 3, false, true},
		{model.AgentLoad{Running: 4, Max: 4}, 4, false, false},
		{model.AgentLoad{Running: 6, Max: 4}, 6, false, false},          // the cap was lowered under running tasks
		{model.AgentLoad{Running: 3, Forced: 5, Max: 4}, 3, true, true}, // forced tasks take no slot
		{model.AgentLoad{Running: 0, Max: 1}, 0, true, true},
		{model.AgentLoad{Running: 0, Orchestrating: true, Max: 1}, 1, false, false},
	} {
		if got := tc.load.Used(); got != tc.used {
			t.Errorf("%+v: Used() = %d, want %d", tc.load, got, tc.used)
		}
		if got := tc.load.CanOrchestrate(); got != tc.orchestrate {
			t.Errorf("%+v: CanOrchestrate() = %v, want %v", tc.load, got, tc.orchestrate)
		}
		if got := tc.load.CanRun(); got != tc.run {
			t.Errorf("%+v: CanRun() = %v, want %v", tc.load, got, tc.run)
		}
	}
}

// newCappedServer is newServer with a cap of max agents, and its store and hub.
func newCappedServer(t *testing.T, max int) (*httptest.Server, *store.Store, *hub.Hub) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0 // tests act on a new task at once; newtask_hold_test.go covers the window
	t.Cleanup(func() { st.Close() })
	h := hub.New()
	srv := httptest.NewServer((&Server{Store: st, Hub: h, MaxWait: 5 * time.Second, MaxAgents: max}).Handler())
	t.Cleanup(srv.Close)
	return srv, st, h
}

// readyTask creates a task in app that is queued and needs no orchestrator.
func readyTask(t *testing.T, st *store.Store, app string) model.Task {
	t.Helper()
	task, err := st.CreateTask(model.CreateTaskRequest{App: app, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	if task, err = st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	return task
}

func nextWork(t *testing.T, srv *httptest.Server, query string) model.RunnerWork {
	t.Helper()
	var w model.RunnerWork
	getJSON(t, srv.URL+"/api/runner/next?timeout=1&"+query, &w)
	return w
}

// claimJob has a runner claim the queued orchestrate job: a pass can only be posted for a running job.
func claimJob(t *testing.T, srv *httptest.Server, id int64) {
	t.Helper()
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "orchestrate" || w.OrchestrateJob.ID != id {
		t.Fatalf("want orchestrate %d claimed, got %+v", id, w)
	}
}

func TestRunnerNextCountsTheOrchestratorAgainstTheCap(t *testing.T) {
	srv, st, _ := newCappedServer(t, 2)
	t1 := readyTask(t, st, "claudio")
	t2 := readyTask(t, st, "claudio")

	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" || w.Task.ID != t1.ID {
		t.Fatalf("want run %d, got %+v", t1.ID, w)
	}
	st.ClaimTask(t1.ID, model.ClaimRequest{RunnerMachine: "pc"}) // 1 of 2

	job, err := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "spec approved"})
	if err != nil {
		t.Fatal(err)
	}
	// Orchestrate comes before run, and takes the last slot.
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "orchestrate" || w.OrchestrateJob.ID != job.ID || w.OrchestrateJob.ClaimedBy != "pc" {
		t.Fatalf("want orchestrate %d claimed by pc, got %+v", job.ID, w)
	}
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("1 task + the orchestrator fill a cap of 2, got %+v", w)
	}

	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID}).Body.Close()
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" || w.Task.ID != t2.ID {
		t.Fatalf("the finished pass frees its slot: want run %d, got %+v", t2.ID, w)
	}
	st.ClaimTask(t2.ID, model.ClaimRequest{RunnerMachine: "pc"}) // 2 of 2

	next, _ := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "another"})
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("a full cap holds back the orchestrator too, got %+v", w)
	}
	st.CompleteTask(t1.ID, "done")
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "merge" {
		t.Fatalf("merges are never capped, got %+v", w)
	}
	st.MarkMerged(t1.ID, model.MergedRequest{OK: true})
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "orchestrate" || w.OrchestrateJob.ID != next.ID {
		t.Fatalf("want orchestrate %d once a slot frees, got %+v", next.ID, w)
	}
}

func TestRunnerNextHandsOutOneOrchestratorAtATime(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	a, _ := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "a"})
	b, _ := st.QueueOrchestrate("mema", model.OrchestrateRequest{Summary: "b"})

	if w := nextWork(t, srv, "runner=pc"); w.Kind != "orchestrate" || w.OrchestrateJob.ID != a.ID {
		t.Fatalf("want job %d, got %+v", a.ID, w)
	}
	if w := nextWork(t, srv, "runner=mac"); w.Kind != "none" {
		t.Fatalf("a second runner must not get job %d while %d runs, got %+v", b.ID, a.ID, w)
	}
}

func TestRunnerNextNamesARunnerWithoutAnID(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "a"})
	w := nextWork(t, srv, "")
	if w.Kind != "orchestrate" || w.OrchestrateJob.ClaimedBy != "runner at 127.0.0.1" {
		t.Fatalf("want the old runner named by its address, got %+v", w.OrchestrateJob)
	}
}

// A forced task passes the server's cap and the runner's own, and takes no slot of either.
func TestRunnerNextHandsOutForcedTasksPastBothCaps(t *testing.T) {
	srv, st, _ := newCappedServer(t, 1)
	first, normal, forced := readyTask(t, st, "claudio"), readyTask(t, st, "claudio"), readyTask(t, st, "claudio")
	st.ClaimTask(first.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "a"}) // 1 of 1

	// Forcing it wakes a poll that is already waiting, also one with can_run=0.
	got := make(chan model.RunnerWork, 1)
	go func() {
		var w model.RunnerWork
		if resp, err := http.Get(srv.URL + "/api/runner/next?timeout=5&runner=pc&can_run=0"); err == nil {
			json.NewDecoder(resp.Body).Decode(&w)
			resp.Body.Close()
		}
		got <- w
	}()
	select {
	case w := <-got:
		t.Fatalf("the cap is full, got %+v", w)
	case <-time.After(200 * time.Millisecond):
	}
	if code, raw := transition(t, srv.URL, forced.ID, "force_run", nil); code != 200 {
		t.Fatalf("force_run: %d %s", code, raw)
	}
	if w := <-got; w.Kind != "run" || w.Task.ID != forced.ID || !w.Task.Forced {
		t.Fatalf("want forced task %d, got %+v", forced.ID, w)
	}
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" || w.Task.ID != forced.ID {
		t.Fatalf("want forced task %d at the server's cap, got %+v", forced.ID, w)
	}
	if code, raw := transition(t, srv.URL, forced.ID, "force_run", nil); code != 409 || !strings.Contains(string(raw), "already forced") {
		t.Fatalf("a second force_run: %d %s", code, raw)
	}

	st.ClaimTask(forced.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "b"})
	var q model.OrchestrateQueue
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	if q.Load != (model.AgentLoad{Running: 1, Forced: 1, Max: 1}) {
		t.Fatalf("load = %+v", q.Load)
	}
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("the cap still holds back a normal task, got %+v", w)
	}
	st.CompleteTask(first.ID, "")
	st.MarkMerged(first.ID, model.MergedRequest{OK: true})
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" || w.Task.ID != normal.ID {
		t.Fatalf("the running forced task takes no slot: want run %d, got %+v", normal.ID, w)
	}
	job, _ := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "x"})
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "orchestrate" || w.OrchestrateJob.ID != job.ID {
		t.Fatalf("nor the orchestrator's: want job %d, got %+v", job.ID, w)
	}
}
