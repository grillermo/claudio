package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

// windowServer is a server on the database at path whose new tasks are held for window, with its
// hold timer running until the returned stop.
func windowServer(t *testing.T, path string, window time.Duration) (srv *httptest.Server, st *store.Store, h *hub.Hub, stop func()) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = window
	h = hub.New()
	s := &Server{Store: st, Hub: h, MaxWait: 20 * time.Second}
	srv = httptest.NewServer(s.Handler())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.ReleaseHolds(ctx); close(done) }()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		<-done
		srv.Close()
		st.Close()
	}
	t.Cleanup(stop)
	return srv, st, h, stop
}

func createHeld(t *testing.T, srv *httptest.Server) model.Task {
	t.Helper()
	resp := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	defer resp.Body.Close()
	var task model.Task
	if err := json.NewDecoder(resp.Body).Decode(&task); err != nil || resp.StatusCode != 200 || task.Status != model.TaskStatusOnHold {
		t.Fatalf("create: %d %+v, %v", resp.StatusCode, task, err)
	}
	return task
}

// One long poll, no other request: the timer alone releases the task and wakes the runner.
func TestTheRunnerGetsThePassAsSoonAsTheWindowEnds(t *testing.T) {
	srv, _, h, _ := windowServer(t, filepath.Join(t.TempDir(), "api.db"), 500*time.Millisecond)
	events, stop := h.Subscribe()
	defer stop()
	task := createHeld(t, srv)
	var w model.RunnerWork
	getJSON(t, srv.URL+"/api/runner/next?timeout=20&runner=pc", &w)
	late := time.Since(*task.HoldUntil)
	if w.Kind != "orchestrate" || w.OrchestrateJob.App != "claudio" {
		t.Fatalf("got %+v", w)
	}
	if late < 0 || late > 2*time.Second {
		t.Fatalf("handed out %v after the window", late)
	}
	if e := <-events; e.Type != "task.created" || e.Task.Status != model.TaskStatusOnHold {
		t.Fatalf("event %+v", e)
	}
	if e := <-events; e.Type != "task.updated" || e.Task.ID != task.ID || e.Task.Status != model.TaskStatusDraft {
		t.Fatalf("event %+v", e)
	}
}

func TestTheTimerSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api.db")
	srv, _, _, stop := windowServer(t, path, 700*time.Millisecond)
	task := createHeld(t, srv)
	stop()
	srv, _, _, _ = windowServer(t, path, 0)
	var w model.RunnerWork
	getJSON(t, srv.URL+"/api/runner/next?timeout=20&runner=pc", &w)
	if late := time.Since(*task.HoldUntil); w.Kind != "orchestrate" || late < 0 || late > 2*time.Second {
		t.Fatalf("got %+v, %v after the window", w, late)
	}
}

// A lease shorter than what the timer waits for must wake it: the editor leaves after the window.
func TestAnEditorKeepsANewTaskPastItsWindow(t *testing.T) {
	srv, st, _, _ := windowServer(t, filepath.Join(t.TempDir(), "api.db"), 200*time.Millisecond)
	task := createHeld(t, srv)
	transition(t, srv.URL, task.ID, "hold", model.TransitionRequest{Holder: "phone"})
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("handed out while it is open: %+v", w)
	}
	if got, _ := st.GetTask(task.ID); got.Status != model.TaskStatusOnHold {
		t.Fatalf("not held: %+v", got)
	}
	transition(t, srv.URL, task.ID, "release", model.TransitionRequest{Holder: "phone"})
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "orchestrate" {
		t.Fatalf("after the editor left: %+v", w)
	}
}

func TestClientsCannotUseTheWindowsHolder(t *testing.T) {
	srv, _, _, _ := windowServer(t, filepath.Join(t.TempDir(), "api.db"), time.Minute)
	task := createHeld(t, srv)
	for _, trigger := range []string{"hold", "release"} {
		if code, raw := transition(t, srv.URL, task.ID, trigger, model.TransitionRequest{Holder: model.NewTaskHolder}); code != 400 {
			t.Fatalf("%s: %d %s", trigger, code, raw)
		}
	}
	var got model.Task
	getJSON(t, fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), &got)
	if got.Status != model.TaskStatusOnHold {
		t.Fatalf("got %+v", got)
	}
}
