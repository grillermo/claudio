package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

func holdReq(t *testing.T, url string, body any) (int, model.Task) {
	t.Helper()
	resp := post(t, url, body)
	defer resp.Body.Close()
	var task model.Task
	if resp.StatusCode == 200 {
		if err := json.NewDecoder(resp.Body).Decode(&task); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, task
}

func TestHoldAndReleaseHandlers(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	events, stop := h.Subscribe()
	defer stop()
	task := readyTask(t, st, "claudio")
	base := fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID)

	code, held := holdReq(t, base+"/hold", nil)
	if code != 200 || held.Status != model.TaskStatusOnHold || held.PrevStatus != model.TaskStatusQueued || held.HoldUntil == nil {
		t.Fatalf("hold: %d %+v", code, held)
	}
	select {
	case e := <-events:
		if e.Type != "task.updated" || e.Task.Status != model.TaskStatusOnHold {
			t.Fatalf("event: %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no task.updated on hold")
	}
	// The JSON carries the hold fields.
	var raw []map[string]any
	getJSON(t, srv.URL+"/api/tasks", &raw)
	if len(raw) != 1 || raw[0]["status"] != "on_hold" || raw[0]["prev_status"] != "queued" || raw[0]["hold_until"] == nil {
		t.Fatalf("list: %+v", raw)
	}
	// A heartbeat with a lease of its own refreshes it.
	code, again := holdReq(t, base+"/hold", model.HoldRequest{LeaseSeconds: 3600})
	if code != 200 || again.Status != model.TaskStatusOnHold || !again.HoldUntil.After(*held.HoldUntil) {
		t.Fatalf("refresh: %d %+v", code, again)
	}
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("a held task is never handed out, got %+v", w)
	}

	code, released := holdReq(t, base+"/release", nil)
	if code != 200 || released.Status != model.TaskStatusQueued || released.PrevStatus != "" || released.HoldUntil != nil {
		t.Fatalf("release: %d %+v", code, released)
	}
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" || w.Task.ID != task.ID {
		t.Fatalf("released task runs, got %+v", w)
	}
	// Once claimed it has started: 409.
	if _, err := st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"}); err != nil {
		t.Fatal(err)
	}
	if code, _ := holdReq(t, base+"/hold", nil); code != http.StatusConflict {
		t.Fatalf("hold a running task: %d", code)
	}
	if code, _ := holdReq(t, srv.URL+"/api/tasks/999/hold", nil); code != 404 {
		t.Fatalf("hold a missing task: %d", code)
	}
	if code, _ := holdReq(t, srv.URL+"/api/tasks/999/release", nil); code != 404 {
		t.Fatalf("release a missing task: %d", code)
	}
	if code, _ := holdReq(t, base+"/hold", model.HoldRequest{LeaseSeconds: -1}); code != 400 {
		t.Fatalf("negative lease: %d", code)
	}
}

func TestRunnerNextReleasesAnExpiredHold(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st.Now = clock
	task := readyTask(t, st, "claudio")
	if _, err := st.HoldTask(task.ID, time.Minute); err != nil {
		t.Fatal(err)
	}
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("held: got %+v", w)
	}
	setClock(st, now.Add(time.Minute))
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" || w.Task.ID != task.ID || w.Task.Status != model.TaskStatusQueued {
		t.Fatalf("expired hold: got %+v", w)
	}
}

// setClock moves the store's clock. Requests are not in flight, so no handler reads Now meanwhile.
func setClock(st *store.Store, t time.Time) { st.Now = func() time.Time { return t } }

// T2 over HTTP: an older app (no holder) leaving does not end a newer app's hold.
func TestHoldersAreSeparateOverHTTP(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	transition(t, srv.URL, task.ID, "hold", model.TransitionRequest{Holder: "mac-1"})
	transition(t, srv.URL, task.ID, "hold", nil)
	if code, raw := transition(t, srv.URL, task.ID, "release", nil); code != 200 {
		t.Fatalf("release: %d %s", code, raw)
	}
	if w := nextWork(t, srv, "runner=pc&timeout=1"); w.Kind != "none" {
		t.Fatalf("handed out while the Mac edits: %+v", w)
	}
	transition(t, srv.URL, task.ID, "release", model.TransitionRequest{Holder: "mac-1"})
	if w := nextWork(t, srv, "runner=pc&timeout=1"); w.Kind != "run" {
		t.Fatalf("not handed out after both left: %+v", w)
	}
}
