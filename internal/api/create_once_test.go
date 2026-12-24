package api

import (
	"encoding/json"
	"testing"

	"claudio/internal/model"
)

// T8 over HTTP: one task, one task.created event, and a clear answer when the key was used.
func TestRetryingACreateDoesNotDuplicateIt(t *testing.T) {
	srv, _, h := newCappedServer(t, 4)
	events, stop := h.Subscribe()
	defer stop()
	send := func(app string) (int, []byte) {
		resp := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: app, Prompt: "go", ClientKey: "k"})
		defer resp.Body.Close()
		var raw json.RawMessage
		_ = json.NewDecoder(resp.Body).Decode(&raw)
		return resp.StatusCode, raw
	}
	var first, second model.Task
	code, raw := send("alpha")
	if json.Unmarshal(raw, &first); code != 200 || first.ID == 0 {
		t.Fatalf("%d %s", code, raw)
	}
	code, raw = send("alpha")
	if json.Unmarshal(raw, &second); code != 200 || second.ID != first.ID {
		t.Fatalf("retry: %d %s", code, raw)
	}
	code, raw = send("beta")
	if c := conflictOf(t, raw); code != 409 || c.Code != model.ConflictKeyReused || c.Task.ID != first.ID {
		t.Fatalf("same key for another app: %d %s", code, raw)
	}
	if e := <-events; e.Type != "task.created" {
		t.Fatalf("event %+v", e)
	}
	select {
	case e := <-events:
		t.Fatalf("a repeat was announced: %+v", e)
	default:
	}
}
