package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"claudio/internal/model"
)

func transition(t *testing.T, srvURL string, id int64, trigger string, body any) (int, []byte) {
	t.Helper()
	resp := post(t, fmt.Sprintf("%s/api/tasks/%d/transitions/%s", srvURL, id, trigger), body)
	defer resp.Body.Close()
	var raw json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	return resp.StatusCode, raw
}

func TestTransitionFiresAndPublishes(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	events, stop := h.Subscribe()
	defer stop()
	task := readyTask(t, st, "claudio")

	code, raw := transition(t, srv.URL, task.ID, "move_to_draft", nil)
	if code != 200 {
		t.Fatalf("code %d: %s", code, raw)
	}
	var got model.Task
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != model.TaskStatusDraft || got.DisplayStatus != "draft" {
		t.Fatalf("task: %+v", got)
	}
	select {
	case e := <-events:
		if e.Type != "task.updated" || e.Task.Status != model.TaskStatusDraft {
			t.Fatalf("event: %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no task.updated")
	}
}

func TestTransitionErrors(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")

	cases := []struct {
		name    string
		id      string
		trigger string
		body    any
		want    int
	}{
		{"bad id", "x", "approve", nil, 400},
		{"unknown trigger", fmt.Sprint(task.ID), "explode", nil, 400},
		{"bad actor", fmt.Sprint(task.ID), "move_to_draft", map[string]any{"actor": "root"}, 400},
		{"negative lease", fmt.Sprint(task.ID), "hold", map[string]any{"lease_seconds": -1}, 400},
		{"no such task", "99999", "cancel", nil, 404},
		{"not permitted", fmt.Sprint(task.ID), "approve", nil, 409}, // queued tasks cannot be approved
		{"claim without args", fmt.Sprint(task.ID), "claim", map[string]any{"actor": "runner"}, 422},
	}
	for _, c := range cases {
		resp := post(t, fmt.Sprintf("%s/api/tasks/%s/transitions/%s", srv.URL, c.id, c.trigger), c.body)
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s: code %d, want %d", c.name, resp.StatusCode, c.want)
		}
	}
}

func TestTransitionConflictBody(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	code, raw := transition(t, srv.URL, task.ID, "approve", nil)
	if code != 409 {
		t.Fatalf("code %d: %s", code, raw)
	}
	var c model.TransitionConflict
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c.Status != "queued" || c.Error != "cannot approve a queued task" ||
		len(c.Permitted) != 2 || c.Permitted[0] != "move_to_draft" || c.Permitted[1] != "cancel" ||
		c.Task == nil || c.Task.ID != task.ID {
		t.Fatalf("conflict: %+v", c)
	}
}

func TestTransitionHoldAndRelease(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")

	code, raw := transition(t, srv.URL, task.ID, "hold", model.TransitionRequest{LeaseSeconds: 60})
	var held model.Task
	_ = json.Unmarshal(raw, &held)
	if code != 200 || held.Status != model.TaskStatusOnHold || held.PrevStatus != model.TaskStatusQueued || held.HoldUntil == nil {
		t.Fatalf("hold: %d %s", code, raw)
	}
	// A second hold is the heartbeat: it only moves the lease.
	code, raw = transition(t, srv.URL, task.ID, "hold", model.TransitionRequest{LeaseSeconds: 3600})
	var again model.Task
	_ = json.Unmarshal(raw, &again)
	if code != 200 || !again.HoldUntil.After(*held.HoldUntil) {
		t.Fatalf("refresh: %d %s", code, raw)
	}
	code, raw = transition(t, srv.URL, task.ID, "release", nil)
	var rel model.Task
	_ = json.Unmarshal(raw, &rel)
	if code != 200 || rel.Status != model.TaskStatusQueued || rel.HoldUntil != nil {
		t.Fatalf("release: %d %s", code, raw)
	}
	// Release of a task that is not on hold is a 409 on the new route.
	if code, _ = transition(t, srv.URL, task.ID, "release", nil); code != http.StatusConflict {
		t.Fatalf("release of a queued task: %d", code)
	}
}

func TestTransitionClaimThenComplete(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	claim := model.TransitionRequest{Actor: "runner", RunnerMachine: "pc", WorktreePath: "/w", Branch: "b", TmuxSession: "s"}
	if code, raw := transition(t, srv.URL, task.ID, "claim", claim); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	code, raw := transition(t, srv.URL, task.ID, "complete", model.TransitionRequest{Actor: "agent", Summary: "did it"})
	var got model.Task
	_ = json.Unmarshal(raw, &got)
	if code != 200 || got.Status != model.TaskStatusCompleting || got.Summary != "did it" {
		t.Fatalf("complete: %d %s", code, raw)
	}
}

func TestTransitionRaceHasOneWinner(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	claim := model.TransitionRequest{Actor: "runner", RunnerMachine: "pc", WorktreePath: "/w", Branch: "b", TmuxSession: "s"}
	if code, raw := transition(t, srv.URL, task.ID, "claim", claim); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	codes := make(chan int, 2)
	for _, trig := range []string{"complete", "cancel"} {
		go func() { c, _ := transition(t, srv.URL, task.ID, trig, nil); codes <- c }()
	}
	a, b := <-codes, <-codes
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("codes %d and %d: want one 200 and one 409", a, b)
	}
}
