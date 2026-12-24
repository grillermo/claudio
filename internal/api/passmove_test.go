package api

import (
	"slices"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestSuggestionsAnnounceAMove(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	st.AppFolders = func() ([]string, error) { return []string{"claudio", "mema"}, nil }
	draft, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	waiting := readyTask(t, st, "claudio")
	dep, err := st.AddDependency(waiting.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: draft.ID})
	if err != nil {
		t.Fatal(err)
	}
	job, err := st.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || job == nil {
		t.Fatalf("%+v, %v", job, err)
	}
	events, stop := h.Subscribe()
	defer stop()
	body := model.SuggestionsRequest{JobID: job.ID, MoveTasks: []model.SuggestedMove{{TaskID: draft.ID, App: "mema", Reason: "r", Revision: draft.Revision}}}
	resp := post(t, srv.URL+"/api/apps/claudio/suggestions", body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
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
}

func TestSuggestionsRefuseABadMove(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	st.AppFolders = func() ([]string, error) { return []string{"claudio"}, nil }
	draft, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	job, _ := st.ClaimOrchestrateJob("pc", time.Hour)
	resp := post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID,
		MoveTasks: []model.SuggestedMove{{TaskID: draft.ID, App: "nope", Reason: "r", Revision: draft.Revision}}})
	resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Fatalf("status %d, want 422", resp.StatusCode)
	}
}
