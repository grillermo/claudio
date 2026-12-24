package api

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestPatchMovesAnUnplacedDraft(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	draft, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	waiting := readyTask(t, st, "claudio")
	dep, err := st.AddDependency(waiting.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: draft.ID})
	if err != nil {
		t.Fatal(err)
	}
	events, stop := h.Subscribe()
	defer stop()

	code, raw := patch(t, srv.URL, draft.ID, map[string]any{"app": "mema", "base_revision": draft.Revision})
	var got model.Task
	if err := json.Unmarshal(raw, &got); err != nil || code != 200 || got.App != "mema" || got.Revision <= draft.Revision {
		t.Fatalf("move: %d %s", code, raw)
	}
	updates, removed := map[int64]model.Task{}, []int64{}
	for done := false; !done; {
		select {
		case e := <-events:
			switch e.Type {
			case "task.updated":
				if _, twice := updates[e.Task.ID]; twice {
					t.Errorf("task %d announced twice", e.Task.ID)
				}
				updates[e.Task.ID] = *e.Task
			case "dependency.deleted":
				removed = append(removed, e.Dependency.ID)
			}
		case <-time.After(50 * time.Millisecond):
			done = true
		}
	}
	if len(updates) != 2 || updates[draft.ID].App != "mema" || updates[waiting.ID].Status != model.TaskStatusDraft {
		t.Fatalf("task.updated: %+v", updates)
	}
	if !slices.Equal(removed, []int64{dep.ID}) {
		t.Fatalf("dependency.deleted: %v", removed)
	}

	code, raw = patch(t, srv.URL, draft.ID, map[string]any{"app": "words", "base_revision": draft.Revision})
	if c := conflictOf(t, raw); code != 409 || c.Code != model.ConflictStale || !slices.Equal(c.Fields, []string{"app"}) ||
		c.Task == nil || c.Task.App != "mema" {
		t.Fatalf("stale move: %d %s", code, raw)
	}
	if code, raw := patch(t, srv.URL, draft.ID, map[string]any{"app": " "}); code != 422 {
		t.Fatalf("blank app: %d %s", code, raw)
	}
}

func TestPatchRefusesToMoveAPlacedTask(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	events, stop := h.Subscribe()
	defer stop()
	code, raw := patch(t, srv.URL, task.ID, map[string]any{"app": "mema", "title": "not saved"})
	c := conflictOf(t, raw)
	if code != 409 || c.Code != model.ConflictAppLocked || c.Error == "" || c.Status != model.TaskStatusQueued ||
		c.Task == nil || c.Task.App != "claudio" || c.Task.Title != task.Title {
		t.Fatalf("%d %s", code, raw)
	}
	if got := updateCounts(events); len(got) != 0 {
		t.Fatalf("a refused move was announced: %v", got)
	}
	if code, _ := patch(t, srv.URL, 999, map[string]any{"app": "mema"}); code != 404 {
		t.Fatalf("missing task: %d", code)
	}
}
