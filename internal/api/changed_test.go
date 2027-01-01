package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"claudio/internal/apppicker"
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
	if code := e.call(t, "POST", "/api/reviews", newReviewBody("# Plan, again"), nil); code != 201 {
		t.Fatalf("second version: %d", code)
	}
	if got := updateCounts(events); len(got) != 0 {
		t.Fatalf("an unchanged task was announced: %v", got)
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
	post(t, srv.URL+"/api/tasks/"+itoa(task.ID)+"/transitions/cancel", nil).Body.Close()
	if got := updateCounts(events); got[task.ID] != 1 || got[deploy.ID] != 1 || len(got) != 2 {
		t.Fatalf("after the cancel transition: %v", got)
	}
	task = create()
	updateCounts(events)
	doReq(t, http.MethodDelete, srv.URL+"/api/tasks/"+itoa(task.ID), nil).Body.Close()
	if got := updateCounts(events); got[deploy.ID] != 1 || len(got) != 1 {
		t.Fatalf("after deleting: %v", got)
	}
}

// Deleting an answered question removes the edges to it, which changes the waiting tasks.
func TestDeletingAQuestionAnnouncesTheTasksThatWaitedForIt(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	task := readyTask(t, st, "other")
	_, asked, err := st.Ask(askBody)
	if err != nil {
		t.Fatal(err)
	}
	q := asked[0]
	if _, err := st.Answer(q.ID, model.Answer{Text: "yes", Source: "app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDependency(task.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: q.ID}); err != nil {
		t.Fatal(err)
	}
	events, stop := h.Subscribe()
	defer stop()
	doReq(t, http.MethodDelete, srv.URL+"/api/questions/"+itoa(q.ID), nil).Body.Close()
	if got := updateCounts(events); got[task.ID] != 1 || len(got) != 1 {
		t.Fatalf("after deleting: %v", got)
	}
}

// "new-app" is stored as "New App": the deploy task of its project is announced all the same.
func TestCreatingInANewAppProjectAnnouncesTheDeployTask(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	p, err := st.CreateProject(model.CreateProjectRequest{App: apppicker.NewAppName, Title: "p"})
	if err != nil {
		t.Fatal(err)
	}
	deploy, err := st.CreateTask(model.CreateTaskRequest{App: apppicker.NewAppName, Prompt: "ship",
		Kind: model.TaskKindDeploy, ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	events, stop := h.Subscribe()
	defer stop()
	post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: apppicker.NewAppFolder, Prompt: "go", ProjectID: &p.ID}).Body.Close()
	if got := updateCounts(events); got[deploy.ID] != 1 || len(got) != 1 {
		t.Fatalf("after creating: %v", got)
	}
}

// An edge may cross apps, so deleting a task changes tasks of other apps too.
func TestDeletingATaskAnnouncesTheTaskOfAnotherAppThatWaited(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	first := readyTask(t, st, "claudio")
	waiting, err := st.CreateTask(model.CreateTaskRequest{App: "other", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDependency(waiting.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: first.ID}); err != nil {
		t.Fatal(err)
	}
	events, stop := h.Subscribe()
	defer stop()
	doReq(t, http.MethodDelete, srv.URL+"/api/tasks/"+itoa(first.ID), nil).Body.Close()
	if got := updateCounts(events); got[waiting.ID] != 1 || len(got) != 1 {
		t.Fatalf("after deleting: %v", got)
	}
}

// Moving an edge to another waiting task announces both edges and each changed task once; a
// refusal or a move to the same task announces nothing.
func TestRepointingADependencyAnnouncesBothEnds(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	up, from, to := readyTask(t, st, "claudio"), readyTask(t, st, "claudio"), readyTask(t, st, "claudio")
	edge, err := st.AddDependency(from.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: up.ID})
	if err != nil {
		t.Fatal(err)
	}
	events, stop := h.Subscribe()
	defer stop()
	repoint := func(id, taskID int64) (int, model.Dependency) {
		t.Helper()
		resp := doReq(t, http.MethodPatch, srv.URL+"/api/dependencies/"+itoa(id), model.RepointDependencyRequest{TaskID: taskID})
		defer resp.Body.Close()
		var dep model.Dependency
		if resp.StatusCode == 200 {
			if err := json.NewDecoder(resp.Body).Decode(&dep); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode, dep
	}
	drain := func() (types map[string]int64, updated map[int64]int) {
		types, updated = map[string]int64{}, map[int64]int{}
		for {
			select {
			case e := <-events:
				if e.Dependency != nil {
					types[e.Type] = e.Dependency.TaskID
				} else if e.Type == "task.updated" {
					updated[e.Task.ID]++
				}
			case <-time.After(50 * time.Millisecond):
				return types, updated
			}
		}
	}

	for name, c := range map[string]struct {
		id, task int64
		code     int
	}{
		"same task":    {edge.ID, from.ID, 200},
		"itself":       {edge.ID, up.ID, 422},
		"missing task": {edge.ID, 9999, 404},
		"missing edge": {9999, to.ID, 404},
	} {
		if code, _ := repoint(c.id, c.task); code != c.code {
			t.Fatalf("%s: want %d, got %d", name, c.code, code)
		}
		if types, updated := drain(); len(types) != 0 || len(updated) != 0 {
			t.Fatalf("%s announced %v, %v", name, types, updated)
		}
	}

	code, dep := repoint(edge.ID, to.ID)
	if code != 200 || dep.TaskID != to.ID || dep.DepID != up.ID || dep.ID == edge.ID {
		t.Fatalf("%d, %+v", code, dep)
	}
	types, updated := drain()
	if len(types) != 2 || types["dependency.deleted"] != from.ID || types["dependency.created"] != to.ID {
		t.Fatalf("edge events: %v", types)
	}
	if len(updated) != 2 || updated[from.ID] != 1 || updated[to.ID] != 1 {
		t.Fatalf("task events: %v", updated)
	}
}
