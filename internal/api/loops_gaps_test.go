package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

type loopEnv struct {
	s      *Server
	url    string
	now    *time.Time
	db     *sql.DB // a second connection, to break rows the store cannot be asked to break
	events <-chan model.Event
}

func newLoopEnv(t *testing.T) *loopEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "loops.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	t.Cleanup(func() { st.Close() })
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	events, cancel := s.Hub.Subscribe()
	t.Cleanup(cancel)
	return &loopEnv{s: s, url: srv.URL, now: &now, db: db, events: events}
}

// drain returns everything published so far.
func (e *loopEnv) drain() []model.Event {
	var out []model.Event
	for {
		select {
		case ev := <-e.events:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func hasTaskEvent(evs []model.Event, typ string, id int64) bool {
	return slices.ContainsFunc(evs, func(e model.Event) bool { return e.Type == typ && e.Task != nil && e.Task.ID == id })
}

func hasDepEvent(evs []model.Event, typ string, task, dep int64) bool {
	return slices.ContainsFunc(evs, func(e model.Event) bool {
		return e.Type == typ && e.Dependency != nil && e.Dependency.TaskID == task && e.Dependency.DepID == dep
	})
}

func (e *loopEnv) call(t *testing.T, method, path string, body any, want int) {
	t.Helper()
	r := doReq(t, method, e.url+path, body)
	r.Body.Close()
	if r.StatusCode != want {
		t.Fatalf("%s %s = %d, want %d", method, path, r.StatusCode, want)
	}
}

func (e *loopEnv) fire(t *testing.T, id int64, trigger string) {
	t.Helper()
	req := model.TransitionRequest{Actor: "user"}
	switch trigger {
	case "claim":
		req = model.TransitionRequest{Actor: "runner", RunnerMachine: "pc", TmuxSession: fmt.Sprintf("s%d", id)}
	case "complete":
		req.Actor = "agent"
	case "merged":
		req.Actor = "runner"
	}
	e.call(t, "POST", fmt.Sprintf("/api/tasks/%d/transitions/%s", id, trigger), req, 200)
}

func (e *loopEnv) eventLoop(t *testing.T) model.Loop {
	t.Helper()
	lp, err := e.s.Store.CreateLoop(model.CreateLoopRequest{Name: "Sentry", Trigger: model.LoopTriggerEvent,
		App: "chat", Prompt: "Issue {{issue_id}}"})
	if err != nil {
		t.Fatal(err)
	}
	return lp
}

func (e *loopEnv) event(t *testing.T, id string) model.LoopEventResponse {
	t.Helper()
	res, _, err := e.s.Store.HandleLoopEvent("sentry", model.LoopEventRequest{
		Key: id, Subject: id, Vars: map[string]string{"issue_id": id}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// runningRun is a loop run whose task is claimed, so it may call add_loop_task.
func (e *loopEnv) runningRun(t *testing.T) int64 {
	t.Helper()
	e.eventLoop(t)
	id := *e.event(t, "1").TaskID
	e.fire(t, id, "claim")
	return id
}

func (e *loopEnv) addTask(t *testing.T, run int64, subject, deploy string, approval bool) model.AddLoopTaskResponse {
	t.Helper()
	res, _, err := e.s.Store.AddLoopTask(model.AddLoopTaskRequest{CallerTaskID: run, App: "reader", Title: subject,
		Prompt: "p", DeployPrompt: deploy, Subject: subject, Fingerprint: "v1",
		NeedsApproval: approval, ApprovalReason: "major"})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestTickLoopsPublishesCommittedResultsWithError(t *testing.T) {
	e := newLoopEnv(t)
	mk := func(name string) model.Loop {
		lp, err := e.s.Store.CreateLoop(model.CreateLoopRequest{Name: name, Trigger: model.LoopTriggerSchedule,
			Schedule: &model.LoopSchedule{Kind: "daily", Hour: 9}, App: "chat", Prompt: "p"})
		if err != nil {
			t.Fatal(err)
		}
		return lp
	}
	bad, good := mk("bad"), mk("good")
	if _, err := e.db.Exec(`UPDATE loops SET schedule_json='{' WHERE id=?`, bad.ID); err != nil {
		t.Fatal(err)
	}
	*e.now = *good.NextRunAt
	e.drain()
	if err := e.s.TickLoops(); err == nil {
		t.Fatal("want the broken loop's error")
	}
	evs := e.drain()
	if !slices.ContainsFunc(evs, func(ev model.Event) bool { return ev.Type == "task.created" }) {
		t.Fatalf("no task.created in %+v", evs)
	}
	if !slices.ContainsFunc(evs, func(ev model.Event) bool { return ev.Type == "loop.updated" && ev.Loop.ID == good.ID }) {
		t.Fatalf("no loop.updated in %+v", evs)
	}
}

func TestLoopHookPublishesSeenWhenDrainFails(t *testing.T) {
	e := newLoopEnv(t)
	run := e.runningRun(t)
	e.event(t, "2") // waits
	if _, err := e.db.Exec(`UPDATE loops SET model='not a model!'`); err != nil {
		t.Fatal(err)
	}
	e.fire(t, run, "complete")
	e.drain()
	e.fire(t, run, "merged")
	evs := e.drain()
	if !slices.ContainsFunc(evs, func(ev model.Event) bool {
		return ev.Type == "task_views.updated" && slices.Contains(ev.TaskViews.Viewed, run)
	}) {
		t.Fatalf("no task_views.updated in %+v", evs)
	}
	if !slices.ContainsFunc(evs, func(ev model.Event) bool { return ev.Type == "loop.updated" }) {
		t.Fatalf("no loop.updated in %+v", evs)
	}
}

func TestApprovingLoopTaskPublishesSiblingDependency(t *testing.T) {
	for _, via := range []string{"transition", "project"} {
		t.Run(via, func(t *testing.T) {
			e := newLoopEnv(t)
			run := e.runningRun(t)
			first := e.addTask(t, run, "reader", "", false)
			e.fire(t, *first.TaskID, "claim")
			major := e.addTask(t, run, "reader/major", "", true)
			e.drain()
			if via == "transition" {
				e.fire(t, *major.TaskID, "approve")
			} else {
				e.call(t, "POST", fmt.Sprintf("/api/projects/%d/approve", *major.ProjectID), nil, 200)
			}
			evs := e.drain()
			if !hasDepEvent(evs, "dependency.created", *major.TaskID, *first.TaskID) {
				t.Fatalf("no dependency.created in %+v", evs)
			}
			if !hasTaskEvent(evs, "task.updated", *major.TaskID) {
				t.Fatalf("no task.updated in %+v", evs)
			}
		})
	}
}

func TestCancelLoopUpdatePublishesDeployAndDependencyChanges(t *testing.T) {
	setup := func(t *testing.T) (*loopEnv, model.AddLoopTaskResponse, int64) {
		e := newLoopEnv(t)
		run := e.runningRun(t)
		first := e.addTask(t, run, "reader", "ship it", false)
		e.fire(t, *first.TaskID, "claim")
		major := e.addTask(t, run, "reader/major", "", false)
		e.drain()
		return e, first, *major.TaskID
	}
	t.Run("update", func(t *testing.T) {
		e, first, major := setup(t)
		e.fire(t, *first.TaskID, "cancel")
		evs := e.drain()
		for _, id := range []int64{*first.TaskID, *first.DeployTaskID, major} {
			if !hasTaskEvent(evs, "task.updated", id) {
				t.Errorf("no task.updated for %d", id)
			}
		}
		if !hasDepEvent(evs, "dependency.deleted", major, *first.DeployTaskID) {
			t.Errorf("no dependency.deleted in %+v", evs)
		}
	})
	t.Run("deploy only", func(t *testing.T) {
		e, first, major := setup(t)
		e.fire(t, *first.DeployTaskID, "cancel")
		evs := e.drain()
		if !hasDepEvent(evs, "dependency.deleted", major, *first.DeployTaskID) ||
			!hasDepEvent(evs, "dependency.created", major, *first.TaskID) {
			t.Errorf("edge did not move: %+v", evs)
		}
	})
}

func TestDeletingLoopRunTaskStartsWaitingRun(t *testing.T) {
	e := newLoopEnv(t)
	run := e.runningRun(t)
	e.event(t, "2")
	e.drain()
	e.call(t, "DELETE", fmt.Sprintf("/api/tasks/%d", run), nil, http.StatusNoContent)
	evs := e.drain()
	if !slices.ContainsFunc(evs, func(ev model.Event) bool { return ev.Type == "task.created" }) {
		t.Fatalf("no task.created in %+v", evs)
	}
}

func TestLegacyStatusPatchRunsLoopHook(t *testing.T) {
	e := newLoopEnv(t)
	e.eventLoop(t)
	run := *e.event(t, "1").TaskID
	e.event(t, "2")
	e.drain()
	status := model.TaskStatusCancelled
	e.call(t, "PATCH", fmt.Sprintf("/api/tasks/%d", run), model.UpdateTaskRequest{Status: &status}, 200)
	evs := e.drain()
	if !slices.ContainsFunc(evs, func(ev model.Event) bool { return ev.Type == "task.created" }) {
		t.Fatalf("no task.created in %+v", evs)
	}
}
