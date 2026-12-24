package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"claudio/internal/model"
)

// updatedTasks drains the events published so far and returns the tasks announced as updated.
func updatedTasks(events <-chan model.Event) map[int64]model.Task {
	out := map[int64]model.Task{}
	for {
		select {
		case e := <-events:
			if e.Type == "task.updated" {
				out[e.Task.ID] = *e.Task
			}
		case <-time.After(50 * time.Millisecond):
			return out
		}
	}
}

// S6: a pass that fails, and the retry of its job, change drafts. Open apps must hear of it.
func TestAPassAnnouncesTheDraftsItChanged(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	draft, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	job := claimedJob(t, srv.URL)
	events, stop := h.Subscribe()
	defer stop()

	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID, Error: "agent failed"}).Body.Close()
	if got := updatedTasks(events)[draft.ID]; got.OrchestratorError != "agent failed" {
		t.Fatalf("after the failure: %+v", got)
	}
	post(t, srv.URL+"/api/orchestrate/jobs/"+itoa(job.ID)+"/retry", nil).Body.Close()
	if got, ok := updatedTasks(events)[draft.ID]; !ok || got.OrchestratorError != "" || !got.OrchestratorNeeded {
		t.Fatalf("after the retry: %+v", got)
	}
	job = claimedJob(t, srv.URL)
	updatedTasks(events)
	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID,
		Titles: map[int64]string{draft.ID: "A better title"}}).Body.Close()
	if got := updatedTasks(events)[draft.ID]; got.Title != "A better title" {
		t.Fatalf("after a pass that only renames: %+v", got)
	}
}

// S9: a review for a task changes the task's approval state.
func TestCreatingAReviewAnnouncesItsTask(t *testing.T) {
	e := newReviewEnv(t)
	task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "write the plan"})
	if err != nil {
		t.Fatal(err)
	}
	events, stop := e.hub.Subscribe()
	defer stop()
	body := newReviewBody("# Plan")
	body["task_id"] = task.ID
	if code := e.call(t, "POST", "/api/reviews", body, nil); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if got := updatedTasks(events)[task.ID]; got.ApprovalStatus != "pending" {
		t.Fatalf("task: %+v", got)
	}
}

// updateCounts drains the events published so far and counts the task.updated events per task.
func updateCounts(events <-chan model.Event) map[int64]int {
	out := map[int64]int{}
	for {
		select {
		case e := <-events:
			if e.Type == "task.updated" {
				out[e.Task.ID]++
			}
		case <-time.After(50 * time.Millisecond):
			return out
		}
	}
}

// Adding or removing an edge raises the waiting task's revision: a client that is not told
// would have its next write refused as stale.
func TestDependencyEditsAnnounceTheWaitingTask(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	first, second := readyTask(t, st, "claudio"), readyTask(t, st, "claudio")
	events, stop := h.Subscribe()
	defer stop()

	resp := post(t, srv.URL+"/api/tasks/"+itoa(second.ID)+"/dependencies",
		model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: first.ID})
	var dep model.Dependency
	if err := json.NewDecoder(resp.Body).Decode(&dep); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := updateCounts(events); got[second.ID] != 1 || len(got) != 1 {
		t.Fatalf("after adding: %v", got)
	}
	doReq(t, http.MethodDelete, srv.URL+"/api/dependencies/"+itoa(dep.ID), nil).Body.Close()
	if got := updateCounts(events); got[second.ID] != 1 || len(got) != 1 {
		t.Fatalf("after removing: %v", got)
	}
}

// A project's deploy task waits for its other tasks, so adding, cancelling or deleting one
// changes the deploy task too.
func TestProjectTaskChangesAnnounceTheDeployTask(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	p, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "p"})
	if err != nil {
		t.Fatal(err)
	}
	deploy, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "ship",
		Kind: model.TaskKindDeploy, ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	events, stop := h.Subscribe()
	defer stop()
	create := func() model.Task {
		resp := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
		defer resp.Body.Close()
		var task model.Task
		if err := json.NewDecoder(resp.Body).Decode(&task); err != nil {
			t.Fatal(err)
		}
		return task
	}

	task := create()
	if got := updateCounts(events); got[deploy.ID] != 1 || len(got) != 1 {
		t.Fatalf("after creating: %v", got)
	}
	cancelled := model.TaskStatusCancelled
	if code, body := patch(t, srv.URL, task.ID, model.UpdateTaskRequest{Status: &cancelled}); code != 200 {
		t.Fatalf("cancel: %d %s", code, body)
	}
	if got := updateCounts(events); got[task.ID] != 1 || got[deploy.ID] != 1 || len(got) != 2 {
		t.Fatalf("after cancelling: %v", got)
	}
	task = create()
	updateCounts(events)
	doReq(t, http.MethodDelete, srv.URL+"/api/tasks/"+itoa(task.ID), nil).Body.Close()
	if got := updateCounts(events); got[deploy.ID] != 1 || len(got) != 1 {
		t.Fatalf("after deleting: %v", got)
	}
}
