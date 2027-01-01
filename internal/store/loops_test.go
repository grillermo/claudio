package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func boolPtr(b bool) *bool { return &b }

func TestLoopCRUDSoftDeleteAndSlugReuse(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)

	created, err := s.CreateLoop(model.CreateLoopRequest{
		Name:      "App updates",
		Trigger:   model.LoopTriggerSchedule,
		Schedule:  &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:       "server",
		Prompt:    "Check apps",
		Model:     "sonnet",
		TaskModel: "sonnet",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Slug != "app-updates" || !created.Enabled || created.NextRunAt == nil {
		t.Fatalf("unexpected created loop: %+v", created)
	}
	wantNext := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	if !created.NextRunAt.Equal(wantNext) {
		t.Fatalf("next_run_at = %s, want %s", created.NextRunAt, wantNext)
	}

	// Editing changes fields, keeps slug, and pausing clears next_run_at.
	updated, err := s.UpdateLoop(created.Slug, model.UpdateLoopRequest{
		Name:    strPtr("Daily App Updates"),
		Enabled: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Slug != "app-updates" || updated.Name != "Daily App Updates" || updated.Enabled || updated.NextRunAt != nil {
		t.Fatalf("unexpected updated loop: %+v", updated)
	}

	// Re-enabling recomputes next_run_at from now.
	*now = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	updated, err = s.UpdateLoop(created.Slug, model.UpdateLoopRequest{Enabled: boolPtr(true)})
	if err != nil {
		t.Fatal(err)
	}
	wantTomorrow := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	if updated.NextRunAt == nil || !updated.NextRunAt.Equal(wantTomorrow) {
		t.Fatalf("re-enabled next_run_at = %v, want %s", updated.NextRunAt, wantTomorrow)
	}

	// Soft delete hides loop from ListLoops and GetLoop, keeps DB row, and frees the slug.
	deleted, err := s.DeleteLoop(created.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if deleted.DeletedAt == nil {
		t.Fatalf("expected deleted_at to be set: %+v", deleted)
	}
	if _, err := s.GetLoop(created.Slug); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetLoop after delete = %v, want ErrNotFound", err)
	}
	list, err := s.ListLoops()
	if err != nil || len(list) != 0 {
		t.Fatalf("ListLoops after delete = %+v, %v", list, err)
	}

	// Reusing the same name/slug creates a new row with a new id.
	recreated, err := s.CreateLoop(model.CreateLoopRequest{
		Name:    "App updates",
		Trigger: model.LoopTriggerEvent,
		App:     "server",
		Prompt:  "Check {{app}}",
	})
	if err != nil {
		t.Fatalf("recreate with freed slug failed: %v", err)
	}
	if recreated.ID == created.ID || recreated.Slug != "app-updates" {
		t.Fatalf("recreated = %+v, old id = %d", recreated, created.ID)
	}
	if len(recreated.Placeholders) != 1 || recreated.Placeholders[0] != "app" {
		t.Fatalf("placeholders = %v, want [app]", recreated.Placeholders)
	}

	// Explicit duplicate slug among active loops returns ErrSlugExists.
	if _, err := s.CreateLoop(model.CreateLoopRequest{
		Name:    "Other",
		Slug:    "app-updates",
		Trigger: model.LoopTriggerEvent,
		App:     "server",
		Prompt:  "hi",
	}); !errors.Is(err, ErrSlugExists) {
		t.Fatalf("duplicate explicit slug err = %v, want ErrSlugExists", err)
	}
}

func newDailyLoop(t *testing.T, s *Store, name string) model.Loop {
	t.Helper()
	l, err := s.CreateLoop(model.CreateLoopRequest{
		Name:     name,
		Trigger:  model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9},
		App:      "server",
		Prompt:   "Check apps",
	})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestLoopGeneratedSlugs(t *testing.T) {
	s, _ := newStore(t)
	for _, want := range []string{"app-updates", "app-updates-2", "app-updates-3"} {
		if got := newDailyLoop(t, s, "App updates").Slug; got != want {
			t.Fatalf("slug = %q, want %q", got, want)
		}
	}
	// "tasks" is a reserved path, and a name without letters or digits gives no slug.
	for _, name := range []string{"Tasks", "!!!"} {
		_, err := s.CreateLoop(model.CreateLoopRequest{Name: name, Trigger: model.LoopTriggerEvent, App: "server", Prompt: "hi"})
		if !errors.Is(err, ErrInvalidLoop) {
			t.Fatalf("CreateLoop(%q) err = %v, want ErrInvalidLoop", name, err)
		}
	}
}

// An edit that resends the same schedule must not drop a run that is due but not ticked yet.
func TestUpdateLoopSameScheduleKeepsDueRun(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	l := newDailyLoop(t, s, "Daily")
	*now = time.Date(2027, 1, 1, 9, 0, 30, 0, time.UTC)

	same, err := s.UpdateLoop(l.Slug, model.UpdateLoopRequest{Name: strPtr("Renamed"), Schedule: l.Schedule})
	if err != nil {
		t.Fatal(err)
	}
	if same.NextRunAt == nil || !same.NextRunAt.Equal(*l.NextRunAt) {
		t.Fatalf("next_run_at = %v, want %s", same.NextRunAt, l.NextRunAt)
	}

	changed, err := s.UpdateLoop(l.Slug, model.UpdateLoopRequest{Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC); changed.NextRunAt == nil || !changed.NextRunAt.Equal(want) {
		t.Fatalf("next_run_at = %v, want %s", changed.NextRunAt, want)
	}
}

func TestLoopRunLinksAndTaskDelete(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	l := newDailyLoop(t, s, "Daily")
	project, err := s.CreateProject(model.CreateProjectRequest{App: "server", Title: "Daily"})
	if err != nil {
		t.Fatal(err)
	}
	task := func(title string) model.Task {
		t.Helper()
		tk, err := s.CreateTask(model.CreateTaskRequest{App: "server", Title: title, Prompt: "p", ProjectID: &project.ID})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	run, made, deploy := task("run"), task("made"), task("deploy")
	exec := func(query string, args ...any) int64 {
		t.Helper()
		res, err := s.db.Exec(query, args...)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	ms := now.UnixMilli()
	runID := exec(`INSERT INTO loop_runs(loop_id, cause, status, task_id, created_at, started_at) VALUES(?,'schedule','started',?,?,?)`, l.ID, run.ID, ms, ms)
	exec(`INSERT INTO loop_tasks(loop_id, loop_run_id, task_id, deploy_task_id, subject, fingerprint, created_at) VALUES(?,?,?,?,'a','v1',?)`,
		l.ID, runID, made.ID, deploy.ID, ms)
	exec(`INSERT INTO loop_tasks(loop_id, loop_run_id, prior_task_id, subject, fingerprint, outcome, request_json, created_at)
		VALUES(?,?,?,'b','v1','already_tried','{"app":"mema","title":"Update mema"}',?)`, l.ID, runID, made.ID, ms)

	got, err := s.GetTask(run.ID)
	if err != nil || got.LoopID == nil || *got.LoopID != l.ID || got.LoopSlug != l.Slug {
		t.Fatalf("run task loop link = %v %q, %v", got.LoopID, got.LoopSlug, err)
	}
	if got, err = s.GetTask(made.ID); err != nil || got.LoopID != nil || got.LoopSlug != "" {
		t.Fatalf("created task has a loop link: %v %q, %v", got.LoopID, got.LoopSlug, err)
	}
	p, err := s.GetProject(project.ID)
	if err != nil || p.LoopID == nil || *p.LoopID != l.ID {
		t.Fatalf("project loop_id = %v, %v", p.LoopID, err)
	}

	detail, err := s.GetLoopDetail(l.Slug, 0)
	if err != nil {
		t.Fatal(err)
	}
	if o := detail.OpenRun; o == nil || o.ID != runID || detail.LastRun == nil {
		t.Fatalf("open_run = %+v, last_run = %+v", o, detail.LastRun)
	}
	if len(detail.Runs) != 1 || len(detail.Runs[0].Tasks) != 1 || len(detail.Runs[0].Skipped) != 1 {
		t.Fatalf("runs = %+v", detail.Runs)
	}
	if m := detail.Runs[0].Tasks[0]; m.TaskID != made.ID || m.Title != "made" || m.DeployTaskID == nil || *m.DeployTaskID != deploy.ID {
		t.Fatalf("created entry = %+v", m)
	}
	if sk := detail.Runs[0].Skipped[0]; sk.App != "mema" || sk.PriorTaskID == nil || *sk.PriorTaskID != made.ID {
		t.Fatalf("skipped entry = %+v", sk)
	}

	// Deleting the tasks keeps the run and drops every reference to them.
	for _, id := range []int64{deploy.ID, made.ID, run.ID} {
		if _, err := s.DeleteTask(id); err != nil {
			t.Fatalf("delete task %d: %v", id, err)
		}
	}
	if detail, err = s.GetLoopDetail(l.Slug, 0); err != nil {
		t.Fatal(err)
	}
	if r := detail.Runs; len(r) != 1 || r[0].TaskID != nil || len(r[0].Tasks) != 0 ||
		len(r[0].Skipped) != 1 || r[0].Skipped[0].PriorTaskID != nil {
		t.Fatalf("runs after delete = %+v", r)
	}
}

func TestRunLoopNowCreatesApprovedProjectAndQueuedTask(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)

	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name:     "App updates",
		Enabled:  boolPtr(false), // paused: Run now must still work
		Trigger:  model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:      "server",
		Prompt:   "Update apps",
		Model:    "sonnet",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Run.Cause != model.LoopCauseManual || res.Run.Status != model.LoopRunStarted {
		t.Fatalf("run = %+v", res.Run)
	}
	if res.Task.Status != model.TaskStatusQueued || res.Task.OrchestratorNeeded || res.Task.Model != "sonnet" {
		t.Fatalf("task = %+v, want queued, no orchestrator, model sonnet", res.Task)
	}
	if res.Task.ProjectID == nil || res.Task.LoopID == nil || *res.Task.LoopID != lp.ID || res.Task.LoopSlug != lp.Slug {
		t.Fatalf("task loop/project links = %+v", res.Task)
	}
	proj, err := s.GetProject(*res.Task.ProjectID)
	if err != nil || !proj.Approved || proj.Title != lp.Name || proj.LoopID == nil || *proj.LoopID != lp.ID {
		t.Fatalf("project = %+v, %v", proj, err)
	}
	// No deploy task is created for the run itself.
	if final, err := s.finalTask(proj.ID); err != nil || final != nil {
		t.Fatalf("expected no deploy task, got %+v, %v", final, err)
	}
	// Second RunLoopNow while first is open returns ErrLoopOpen.
	if _, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{}); !errors.Is(err, ErrLoopOpen) {
		t.Fatalf("second run err = %v, want ErrLoopOpen", err)
	}
}

func TestTickLoopsScheduleGraceMissedSkippedAndRestart(t *testing.T) {
	s, now := newStore(t)
	loc := time.FixedZone("CST", -6*3600)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, loc)

	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name:     "App updates",
		Trigger:  model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:      "server",
		Prompt:   "Check apps",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Within 10-minute grace window (09:08): counts as on time and starts a task.
	*now = time.Date(2027, 1, 1, 9, 8, 0, 0, loc)
	tick1, err := s.TickLoops()
	if err != nil {
		t.Fatal(err)
	}
	if len(tick1.CreatedTasks) != 1 || len(tick1.UpdatedLoopIDs) != 1 {
		t.Fatalf("tick1 = %+v", tick1)
	}
	// Restart / second tick at 09:09 does NOT fire twice.
	*now = time.Date(2027, 1, 1, 9, 9, 0, 0, loc)
	tickDup, err := s.TickLoops()
	if err != nil || len(tickDup.CreatedTasks) != 0 || len(tickDup.UpdatedLoopIDs) != 0 {
		t.Fatalf("restart tick should be no-op, got %+v, %v", tickDup, err)
	}

	// 2. Day 2 at 09:00: Day 1's task is still queued (runner down) -> skipped: still_open.
	*now = time.Date(2027, 1, 2, 9, 0, 0, 0, loc)
	tick2, err := s.TickLoops()
	if err != nil {
		t.Fatal(err)
	}
	if len(tick2.CreatedTasks) != 0 {
		t.Fatalf("expected still_open skip, got created=%+v", tick2.CreatedTasks)
	}
	detail, err := s.GetLoopDetail(lp.Slug, 10)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Runs[0].Status != model.LoopRunSkipped || detail.Runs[0].Reason != model.LoopSkipStillOpen {
		t.Fatalf("day 2 run = %+v, want skipped: still_open", detail.Runs[0])
	}

	// 3. Day 1's task moves to needs_review: does NOT block Day 3.
	if _, err := s.Fire(tick1.CreatedTasks[0].ID, lifecycle.LaunchFailed, FireOpts{Actor: lifecycle.ActorRunner, Args: lifecycle.Args{Error: "folder gone"}}); err != nil {
		t.Fatal(err)
	}
	*now = time.Date(2027, 1, 3, 9, 0, 0, 0, loc)
	tick3, err := s.TickLoops()
	if err != nil || len(tick3.CreatedTasks) != 1 {
		t.Fatalf("needs_review should not block day 3: %+v, %v", tick3, err)
	}

	// 4. Server off past 10-minute grace window on Day 4 (09:11): recorded as missed, waits for Day 5.
	*now = time.Date(2027, 1, 4, 9, 11, 0, 0, loc)
	tick4, err := s.TickLoops()
	if err != nil || len(tick4.CreatedTasks) != 0 {
		t.Fatalf("expected missed run, got %+v, %v", tick4, err)
	}
	detail, err = s.GetLoopDetail(lp.Slug, 10)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Runs[0].Status != model.LoopRunMissed {
		t.Fatalf("day 4 run = %+v, want missed", detail.Runs[0])
	}
	wantDay5 := time.Date(2027, 1, 5, 9, 0, 0, 0, loc)
	if detail.NextRunAt == nil || !detail.NextRunAt.Equal(wantDay5) {
		t.Fatalf("next_run_at after miss = %v, want %s", detail.NextRunAt, wantDay5)
	}
}

// Back after days off, just after today's time: the stale run is missed and today's still fires.
func TestTickLoopsAfterDaysOffRunsTodaysOccurrence(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	l := newDailyLoop(t, s, "Daily")

	*now = time.Date(2027, 1, 4, 9, 5, 0, 0, time.UTC)
	res, err := s.TickLoops()
	if err != nil || len(res.CreatedTasks) != 1 || len(res.UpdatedLoopIDs) != 1 {
		t.Fatalf("tick = %+v, %v", res, err)
	}
	detail, err := s.GetLoopDetail(l.Slug, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Runs) != 2 || detail.Runs[0].Status != model.LoopRunStarted || detail.Runs[1].Status != model.LoopRunMissed {
		t.Fatalf("runs = %+v", detail.Runs)
	}
	if got, want := *detail.Runs[0].ScheduledAt, time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("scheduled_at = %s, want %s", got, want)
	}
	if want := time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC); !detail.NextRunAt.Equal(want) {
		t.Fatalf("next_run_at = %s, want %s", detail.NextRunAt, want)
	}
}

func TestTickLoopsGraceBoundary(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	newDailyLoop(t, s, "Daily")
	*now = time.Date(2027, 1, 3, 9, 10, 0, 0, time.UTC) // exactly 10 minutes late is on time
	res, err := s.TickLoops()
	if err != nil || len(res.CreatedTasks) != 1 {
		t.Fatalf("tick = %+v, %v", res, err)
	}
}

// One broken loop must not keep the others from running.
func TestTickLoopsContinuesPastFailingLoop(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	broken := newDailyLoop(t, s, "Broken")
	good := newDailyLoop(t, s, "Good")
	if _, err := s.db.Exec(`UPDATE loops SET schedule_json='nope' WHERE id=?`, broken.ID); err != nil {
		t.Fatal(err)
	}
	*now = time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	res, err := s.TickLoops()
	if err == nil {
		t.Fatal("expected the broken loop's error")
	}
	if len(res.CreatedTasks) != 1 || res.CreatedTasks[0].LoopSlug != good.Slug {
		t.Fatalf("created = %+v", res.CreatedTasks)
	}
}

func TestRunLoopNowEventLoop(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	l, err := s.CreateLoop(model.CreateLoopRequest{Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "server", Prompt: "Issue {{issue_id}}"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunLoopNow("nope", model.RunLoopRequest{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown slug err = %v", err)
	}
	for _, bad := range []model.RunLoopRequest{
		{},
		{Vars: map[string]string{"issue_id": "1\n2"}},
		{Vars: map[string]string{"issue_id": "1"}, Subject: "a\nb"},
	} {
		if _, err := s.RunLoopNow(l.Slug, bad); !errors.Is(err, ErrInvalidLoop) {
			t.Fatalf("RunLoopNow(%+v) err = %v, want ErrInvalidLoop", bad, err)
		}
	}
	req := model.RunLoopRequest{Vars: map[string]string{"issue_id": "42"}, Subject: " 42 "}
	first, err := s.RunLoopNow(l.Slug, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Task.Prompt != "Issue 42" || first.Task.Title != "Sentry (42)" || first.Run.Subject != "42" ||
		first.Run.Vars["issue_id"] != "42" || first.Run.StartedAt == nil {
		t.Fatalf("response = %+v", first)
	}
	var open *LoopOpenError
	if _, err := s.RunLoopNow(l.Slug, req); !errors.As(err, &open) || open.OpenRunID != first.Run.ID ||
		open.OpenTaskID == nil || *open.OpenTaskID != first.Task.ID {
		t.Fatalf("open err = %v (%+v)", err, open)
	}
	// After 24 hours an event loop's open run stops blocking.
	*now = now.Add(model.LoopEventBlockWindow + time.Minute)
	if _, err := s.RunLoopNow(l.Slug, req); err != nil {
		t.Fatal(err)
	}
}
