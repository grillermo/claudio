package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/model"
)

func sentryLoop(t *testing.T, s *Store) model.Loop {
	t.Helper()
	lp, err := s.CreateLoop(model.CreateLoopRequest{Name: "Sentry investigations", Trigger: model.LoopTriggerEvent,
		App: "claudio", Prompt: "Investigate {{issue_id}}"})
	if err != nil {
		t.Fatal(err)
	}
	return lp
}

func TestAttachLoopTasks(t *testing.T) {
	s, now := newStore(t)
	// The alert made a draft, and the pass that placed it made the task that ran.
	draft, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "Investigate", ClientKey: "sentry-investigation:m1:77"})
	if err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, draft.ID, model.TaskStatusCancelled)
	placed := addTask(t, s, model.CreateTaskRequest{Title: "Investigate Sentry issue 77"})
	direct, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "Investigate", ClientKey: "sentry-investigation:m2:88"})
	if err != nil {
		t.Fatal(err)
	}
	started := now.Add(5 * time.Minute)
	if _, err := s.db.Exec(`UPDATE tasks SET status='done', started_at=? WHERE id=?`, started.UnixMilli(), placed.ID); err != nil {
		t.Fatal(err)
	}
	created := placed.CreatedAt
	*now = now.Add(48 * time.Hour)
	lp := sentryLoop(t, s)

	req := model.AttachLoopTasksRequest{Tasks: []model.AttachLoopTask{
		{TaskID: placed.ID, Subject: "77"}, {TaskID: direct.ID, Subject: "88", EventKey: "given"}}}
	res, err := s.AttachLoopTasks(lp.Slug, req)
	if err != nil || res.Attached != 2 || len(res.Runs) != 2 {
		t.Fatalf("attach: %+v, %v", res, err)
	}
	run := res.Runs[0]
	if run.Cause != model.LoopCauseEvent || run.Subject != "77" || run.Status != model.LoopRunStarted || run.EventKey != "sentry-investigation:m1:77" ||
		run.TaskID == nil || *run.TaskID != placed.ID || !run.CreatedAt.Equal(created) || run.StartedAt == nil || !run.StartedAt.Equal(started) {
		t.Errorf("run: %+v", run)
	}
	if res.Runs[1].EventKey != "given" {
		t.Errorf("a given key wins: %+v", res.Runs[1])
	}
	wantLoop(t, s, placed.ID, run.ID, model.LoopPartRun)

	// Again: nothing new. And the alert that made the task is a duplicate now.
	if res, err = s.AttachLoopTasks(lp.Slug, req); err != nil || res.Attached != 0 || len(res.Runs) != 2 || res.Runs[0].ID != run.ID {
		t.Fatalf("second attach: %+v, %v", res, err)
	}
	ev, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{Key: "sentry-investigation:m1:77", Subject: "77", Vars: map[string]string{"issue_id": "77"}})
	if err != nil || ev.Result != model.LoopEventResultDuplicate {
		t.Errorf("repeated alert: %+v, %v", ev, err)
	}
}

func TestAttachLoopTasksRefuses(t *testing.T) {
	s, _ := newStore(t)
	lp := sentryLoop(t, s)
	_, task := startLoopRun(t, s, "App updates")
	free := addTask(t, s, model.CreateTaskRequest{})
	for name, c := range map[string]struct {
		slug  string
		tasks []model.AttachLoopTask
		want  error
	}{
		"unknown loop":       {"nope", []model.AttachLoopTask{{TaskID: free.ID}}, ErrNotFound},
		"unknown task":       {lp.Slug, []model.AttachLoopTask{{TaskID: free.ID}, {TaskID: 9999}}, ErrNotFound},
		"another loop's run": {lp.Slug, []model.AttachLoopTask{{TaskID: free.ID}, {TaskID: task.ID}}, ErrTaskInLoop},
		"no tasks":           {lp.Slug, nil, ErrInvalidLoop},
		"listed twice":       {lp.Slug, []model.AttachLoopTask{{TaskID: free.ID}, {TaskID: free.ID}}, ErrInvalidLoop},
	} {
		if _, err := s.AttachLoopTasks(c.slug, model.AttachLoopTasksRequest{Tasks: c.tasks}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	wantLoop(t, s, free.ID, 0, "") // every refusal left the other task alone
}

// Keys are unique in a loop: a task whose key a run already holds is attached without one.
func TestAttachLoopTasksWithAHeldKey(t *testing.T) {
	s, _ := newStore(t)
	lp := sentryLoop(t, s)
	attach := func(tasks ...model.AttachLoopTask) []model.LoopRun {
		t.Helper()
		res, err := s.AttachLoopTasks(lp.Slug, model.AttachLoopTasksRequest{Tasks: tasks})
		if err != nil || res.Attached != len(tasks) {
			t.Fatalf("attach: %+v, %v", res, err)
		}
		return res.Runs
	}
	task := func() int64 { return addTask(t, s, model.CreateTaskRequest{}).ID }

	first := attach(model.AttachLoopTask{TaskID: task(), EventKey: "own"})[0]
	if _, err := s.db.Exec(`UPDATE loop_runs SET joined_keys_json='["joined"]' WHERE id=?`, first.ID); err != nil {
		t.Fatal(err)
	}
	runs := attach(
		model.AttachLoopTask{TaskID: task(), EventKey: "own"},
		model.AttachLoopTask{TaskID: task(), EventKey: "joined"},
		model.AttachLoopTask{TaskID: task(), EventKey: "twice"},
		model.AttachLoopTask{TaskID: task(), EventKey: "twice"})
	for i, want := range []string{"", "", "twice", ""} {
		if runs[i].EventKey != want || runs[i].Cause != model.LoopCauseEvent {
			t.Errorf("run %d: %+v, want key %q", i, runs[i], want)
		}
	}
}

// Only an event loop has causes and keys of events.
func TestAttachLoopTasksToAScheduleLoop(t *testing.T) {
	s, _ := newStore(t)
	lp := newDailyLoop(t, s, "Daily")
	given := addTask(t, s, model.CreateTaskRequest{})
	keyed, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "p", ClientKey: "k:1"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.AttachLoopTasks(lp.Slug, model.AttachLoopTasksRequest{Tasks: []model.AttachLoopTask{
		{TaskID: given.ID, EventKey: "given"}, {TaskID: keyed.ID}}})
	if err != nil || res.Attached != 2 {
		t.Fatalf("attach: %+v, %v", res, err)
	}
	for _, run := range res.Runs {
		if run.Cause != model.LoopCauseManual || run.EventKey != "" {
			t.Errorf("%+v, want a manual run without a key", run)
		}
	}
}
