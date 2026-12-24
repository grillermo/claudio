package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"claudio/internal/model"
)

func conflictOf(t *testing.T, raw []byte) model.TransitionConflict {
	t.Helper()
	var c model.TransitionConflict
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return c
}

// T1 over HTTP: two apps open one task, both save the prompt.
func TestPatchWithAStaleBaseAnswers409WithBothVersions(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "from the phone", "base_revision": task.Revision}); code != 200 {
		t.Fatalf("first save: %d %s", code, raw)
	}
	code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "from the Mac", "base_revision": task.Revision})
	c := conflictOf(t, raw)
	if code != 409 || c.Code != model.ConflictStale || !slices.Equal(c.Fields, []string{"prompt"}) ||
		c.Task == nil || c.Task.Prompt != "from the phone" || c.Task.Revision <= task.Revision {
		t.Fatalf("second save: %d %s", code, raw)
	}
	// Keeping the Mac's text on purpose: save again from the revision just seen.
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "from the Mac", "base_revision": c.Task.Revision}); code != 200 {
		t.Fatalf("save over it: %d %s", code, raw)
	}
}

// T5 and T11: a tap on a screen that shows an older state changes nothing.
func TestAStaleTriggerIsRefused(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := transition(t, srv.URL, task.ID, "claim", legacyClaim); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	code, raw := transition(t, srv.URL, task.ID, "cancel", model.TransitionRequest{ExpectedRevision: task.Revision})
	c := conflictOf(t, raw)
	if code != 409 || c.Code != model.ConflictStale || c.Status != model.TaskStatusRunning {
		t.Fatalf("stale cancel: %d %s", code, raw)
	}
	if code, raw := transition(t, srv.URL, task.ID, "cancel", model.TransitionRequest{ExpectedRevision: c.Task.Revision}); code != 200 {
		t.Fatalf("cancel after seeing it run: %d %s", code, raw)
	}
}

func TestAStaleDeleteIsRefused(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	transition(t, srv.URL, task.ID, "claim", legacyClaim)
	del := func(query string) int {
		resp := doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d%s", srv.URL, task.ID, query), nil)
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := del("?expected_revision=x"); code != 400 {
		t.Fatalf("bad revision: %d", code)
	}
	if code := del(fmt.Sprintf("?expected_revision=%d", task.Revision)); code != 409 {
		t.Fatalf("stale delete: %d", code)
	}
	if code := del(""); code != 204 { // an older client
		t.Fatalf("delete without a revision: %d", code)
	}
}

// A trigger the task's status forbids is an ordinary refusal even from an old revision, and a
// stale one changes nothing.
func TestARefusedTriggerFromAnOldRevisionIsNotStale(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := transition(t, srv.URL, task.ID, "claim", legacyClaim); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	before, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	old := model.TransitionRequest{ExpectedRevision: task.Revision}
	code, raw := transition(t, srv.URL, task.ID, "approve", old)
	if c := conflictOf(t, raw); code != 409 || c.Code != "" || c.Status != model.TaskStatusRunning {
		t.Fatalf("forbidden approve: %d %s", code, raw)
	}
	code, raw = transition(t, srv.URL, task.ID, "cancel", old)
	if c := conflictOf(t, raw); code != 409 || c.Code != model.ConflictStale {
		t.Fatalf("stale cancel: %d %s", code, raw)
	}
	after, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != before.Status || after.Revision != before.Revision {
		t.Fatalf("task changed: before %+v, after %+v", before, after)
	}
}
