package store

import (
	"testing"
	"time"

	"claudio/internal/model"
)

// startLoopRun creates an enabled schedule loop called name and starts a run of it by hand. The
// run's task is running.
func startLoopRun(t *testing.T, s *Store, name string) (model.Loop, model.Task) {
	t.Helper()
	lp, err := s.CreateLoop(model.CreateLoopRequest{Name: name, Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check the apps"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatalf("run now: %+v, %v", res, err)
	}
	setStatus(t, s, res.Task.ID, model.TaskStatusRunning)
	return lp, res.Task
}

// wantLoop checks the loop run and part a task is stored with; run 0 means none.
func wantLoop(t *testing.T, s *Store, taskID, run int64, part string) {
	t.Helper()
	got, err := s.GetTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	var have int64
	if got.LoopRunID != nil {
		have = *got.LoopRunID
	}
	if have != run || got.LoopPart != part {
		t.Errorf("task %d %q: loop run %d part %q, want %d %q", taskID, got.Title, have, got.LoopPart, run, part)
	}
}

func TestRunTasksAndCreatedTasksCarryTheirLoopRun(t *testing.T) {
	s, now := newStore(t)
	lp, task := startLoopRun(t, s, "App updates")
	if task.LoopRunID == nil || task.LoopPart != model.LoopPartRun || task.LoopID == nil {
		t.Fatalf("run now returned %+v", task)
	}
	run1 := *task.LoopRunID
	wantLoop(t, s, task.ID, run1, model.LoopPartRun)

	add := func(caller int64, fingerprint string) model.AddLoopTaskResponse {
		t.Helper()
		res, _, err := s.AddLoopTask(model.AddLoopTaskRequest{CallerTaskID: caller, App: "readitsoon", Title: "Update readitsoon",
			Prompt: "Update it", DeployPrompt: "Deploy it", Subject: "readitsoon", Fingerprint: fingerprint})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	first := add(task.ID, "rails@8.1.1")
	wantLoop(t, s, *first.TaskID, run1, model.LoopPartCreated)
	wantLoop(t, s, *first.DeployTaskID, run1, model.LoopPartCreated)

	// A later run that updates the open task takes it over.
	setStatus(t, s, task.ID, model.TaskStatusDone)
	*now = now.Add(time.Hour)
	second, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatalf("second run: %+v, %v", second, err)
	}
	setStatus(t, s, second.Task.ID, model.TaskStatusRunning)
	updated := add(second.Task.ID, "rails@8.1.2")
	if updated.Result != model.AddLoopTaskUpdated || *updated.TaskID != *first.TaskID {
		t.Fatalf("updated: %+v", updated)
	}
	run2 := *second.Task.LoopRunID
	wantLoop(t, s, *first.TaskID, run2, model.LoopPartCreated)
	wantLoop(t, s, *first.DeployTaskID, run2, model.LoopPartCreated)
	wantLoop(t, s, task.ID, run1, model.LoopPartRun)
}

// An update leaves a deploy task that is not an unstarted draft or queued task alone, so it stays
// with the run that made it.
func TestUpdateKeepsTheLoopRunOfADeployTaskItLeavesAlone(t *testing.T) {
	for _, status := range []string{model.TaskStatusRunning, model.TaskStatusDone, model.TaskStatusCancelled, model.TaskStatusOnHold} {
		t.Run(status, func(t *testing.T) {
			s, now := newStore(t)
			lp, task := startLoopRun(t, s, "App updates")
			req := model.AddLoopTaskRequest{CallerTaskID: task.ID, App: "readitsoon", Title: "Update readitsoon",
				Prompt: "Update it", DeployPrompt: "Deploy it", Subject: "readitsoon", Fingerprint: "rails@8.1.1"}
			first, _, err := s.AddLoopTask(req)
			if err != nil {
				t.Fatal(err)
			}
			setStatus(t, s, *first.DeployTaskID, status)
			setStatus(t, s, task.ID, model.TaskStatusDone)
			*now = now.Add(time.Hour)
			second, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
			if err != nil {
				t.Fatalf("second run: %+v, %v", second, err)
			}
			setStatus(t, s, second.Task.ID, model.TaskStatusRunning)
			req.CallerTaskID, req.Fingerprint = second.Task.ID, "rails@8.1.2"
			res, _, err := s.AddLoopTask(req)
			if err != nil || res.Result != model.AddLoopTaskUpdated {
				t.Fatalf("updated: %+v, %v", res, err)
			}
			wantLoop(t, s, *res.TaskID, *second.Task.LoopRunID, model.LoopPartCreated)
			wantLoop(t, s, *first.DeployTaskID, *task.LoopRunID, model.LoopPartCreated)
		})
	}
}

// A deploy task that a later run's update adds to the open task is that run's too.
func TestDeployTaskAddedByAnUpdateCarriesItsLoopRun(t *testing.T) {
	s, now := newStore(t)
	lp, task := startLoopRun(t, s, "App updates")
	req := model.AddLoopTaskRequest{CallerTaskID: task.ID, App: "readitsoon", Title: "Update readitsoon",
		Prompt: "Update it", Subject: "readitsoon", Fingerprint: "rails@8.1.1"}
	if _, _, err := s.AddLoopTask(req); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, task.ID, model.TaskStatusDone)
	*now = now.Add(time.Hour)
	second, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatalf("second run: %+v, %v", second, err)
	}
	setStatus(t, s, second.Task.ID, model.TaskStatusRunning)
	req.CallerTaskID, req.Fingerprint, req.DeployPrompt = second.Task.ID, "rails@8.1.2", "Deploy it"
	res, _, err := s.AddLoopTask(req)
	if err != nil || res.Result != model.AddLoopTaskUpdated || res.DeployTaskID == nil {
		t.Fatalf("updated: %+v, %v", res, err)
	}
	wantLoop(t, s, *res.TaskID, *second.Task.LoopRunID, model.LoopPartCreated)
	wantLoop(t, s, *res.DeployTaskID, *second.Task.LoopRunID, model.LoopPartCreated)
}

func TestScheduledEventAndDrainedRunsMarkTheirTask(t *testing.T) {
	s, now := newStore(t)
	sched, err := s.CreateLoop(model.CreateLoopRequest{Name: "Nightly", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check"})
	if err != nil {
		t.Fatal(err)
	}
	*now = sched.NextRunAt.Add(time.Minute)
	if _, err := s.TickLoops(); err != nil {
		t.Fatal(err)
	}
	ev, err := s.CreateLoop(model.CreateLoopRequest{Name: "Sentry", Trigger: model.LoopTriggerEvent,
		App: "chat", Prompt: "Investigate {{issue_id}}"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1", "2"} {
		if _, _, err := s.HandleLoopEvent(ev.Slug, model.LoopEventRequest{Key: "k" + id, Subject: id, Vars: map[string]string{"issue_id": id}}); err != nil {
			t.Fatal(err)
		}
	}
	tasks, err := s.ListTasks("", "")
	if err != nil || len(tasks) != 2 {
		t.Fatalf("want the scheduled and the first event task, got %+v, %v", tasks, err)
	}
	// The second event waits; it starts once the first one's task is done.
	setStatus(t, s, tasks[1].ID, model.TaskStatusDone)
	if _, _, err := s.DrainWaitingRuns(ev.ID); err != nil {
		t.Fatal(err)
	}
	if tasks, err = s.ListTasks("", ""); err != nil || len(tasks) != 3 {
		t.Fatalf("after the drain: %+v, %v", tasks, err)
	}
	for i, want := range []int64{sched.ID, ev.ID, ev.ID} {
		var run int64
		if err := s.db.QueryRow(`SELECT id FROM loop_runs WHERE task_id=?`, tasks[i].ID).Scan(&run); err != nil {
			t.Fatal(err)
		}
		wantLoop(t, s, tasks[i].ID, run, model.LoopPartRun)
		if tasks[i].LoopID == nil || *tasks[i].LoopID != want {
			t.Errorf("task %d: loop %v, want %d", tasks[i].ID, tasks[i].LoopID, want)
		}
	}
}

func TestBackfillMarksTheTasksOfOldRuns(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	res, _, err := s.AddLoopTask(model.AddLoopTaskRequest{CallerTaskID: task.ID, App: "readitsoon", Title: "Update", Prompt: "p",
		DeployPrompt: "d", Subject: "readitsoon", Fingerprint: "a"})
	if err != nil {
		t.Fatal(err)
	}
	other := addTask(t, s, model.CreateTaskRequest{})
	if _, err := s.db.Exec(`UPDATE tasks SET loop_run_id=NULL, loop_part=''`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time changes nothing
		if err := s.backfillLoopRuns(); err != nil {
			t.Fatal(err)
		}
		wantLoop(t, s, task.ID, *task.LoopRunID, model.LoopPartRun)
		wantLoop(t, s, *res.TaskID, *task.LoopRunID, model.LoopPartCreated)
		wantLoop(t, s, *res.DeployTaskID, *task.LoopRunID, model.LoopPartCreated)
		wantLoop(t, s, other.ID, 0, "")
	}
}

func TestASourceTaskPassesItsLoopRunOn(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	run := *task.LoopRunID
	plain := addTask(t, s, model.CreateTaskRequest{})

	// Another app's task belongs to the run too.
	follow := addTask(t, s, model.CreateTaskRequest{App: "claudio", SourceTaskID: task.ID})
	wantLoop(t, s, follow.ID, run, model.LoopPartFollowUp)
	wantLoop(t, s, addTask(t, s, model.CreateTaskRequest{SourceTaskID: follow.ID}).ID, run, model.LoopPartFollowUp)
	wantLoop(t, s, addTask(t, s, model.CreateTaskRequest{SourceTaskID: plain.ID}).ID, 0, "")
	wantLoop(t, s, addTask(t, s, model.CreateTaskRequest{SourceTaskID: 9999}).ID, 0, "")

	// Waiting for a loop task is not coming from it.
	waiting := addTask(t, s, model.CreateTaskRequest{})
	if _, _, err := s.AddUserDependency(waiting.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: task.ID}); err != nil {
		t.Fatal(err)
	}
	wantLoop(t, s, waiting.ID, 0, "")
}

func TestFixTasksJoinTheLoopRunOfWhatTheyFix(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	run := *task.LoopRunID

	// By hand, from an app that does not send source_task_id yet.
	failed := addTask(t, s, model.CreateTaskRequest{SourceTaskID: task.ID})
	setStatus(t, s, failed.ID, model.TaskStatusNeedsReview)
	if _, err := s.db.Exec(`UPDATE tasks SET error='boom' WHERE id=?`, failed.ID); err != nil {
		t.Fatal(err)
	}
	fix, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "fix", FixesTaskID: failed.ID})
	if err != nil {
		t.Fatal(err)
	}
	wantLoop(t, s, fix.ID, run, model.LoopPartFollowUp)

	// By the server, after a merge conflict.
	orig := completingTask(t, s, "Add widgets")
	if _, err := s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, run, model.LoopPartCreated, orig.ID); err != nil {
		t.Fatal(err)
	}
	created := mergeFailed(t, s, orig.ID, conflictErr)
	if len(created) != 1 {
		t.Fatalf("created %d tasks", len(created))
	}
	wantLoop(t, s, created[0].ID, run, model.LoopPartFollowUp)
}

func TestReviewRevisionTasksJoinTheLoopRunOfThePublisher(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	r, publisher := reviewWithTask(t, s, model.TaskStatusDone)
	if _, err := s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, *task.LoopRunID, model.LoopPartCreated, publisher.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "shorter"), func(model.Review) (model.CreateTaskRequest, error) {
		return model.CreateTaskRequest{App: "claudio", Title: "Revise a.md", Prompt: "Revise it"}, nil
	})
	if err != nil || got.RevisionTaskID == nil {
		t.Fatalf("decide: %+v, %v", got, err)
	}
	wantLoop(t, s, *got.RevisionTaskID, *task.LoopRunID, model.LoopPartFollowUp)
}
