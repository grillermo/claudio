package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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

func TestHandleLoopEventAllFiveRulesAndDrainOrder(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name:    "Sentry investigations",
		Trigger: model.LoopTriggerEvent,
		App:     "daisolar-chat",
		Prompt:  "Investigate Sentry issue {{issue_id}}.",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Missing variable -> ErrInvalidLoop.
	if _, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{Key: "k0", Subject: "1"}); !errors.Is(err, ErrInvalidLoop) {
		t.Fatalf("missing var err = %v, want ErrInvalidLoop", err)
	}

	// Rule 5: starts when idle.
	t1 := now.Add(-2 * time.Minute)
	r1, task1, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k1", Subject: "100", OccurredAt: &t1, Vars: map[string]string{"issue_id": "100"},
	})
	if err != nil || r1.Result != model.LoopEventResultStarted || task1 == nil || r1.TaskID == nil || *r1.TaskID != task1.ID {
		t.Fatalf("r1 = %+v, task1 = %+v, err = %v", r1, task1, err)
	}
	if task1.Prompt != "Investigate Sentry issue 100." || task1.Title != "Sentry investigations (100)" {
		t.Fatalf("unexpected task1: %+v", task1)
	}

	// Rule 1: known key returns duplicate with same run_id and task_id.
	dup, dupTask, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k1", Subject: "100", OccurredAt: &t1, Vars: map[string]string{"issue_id": "100"},
	})
	if err != nil || dup.Result != model.LoopEventResultDuplicate || dup.RunID != r1.RunID || dupTask != nil {
		t.Fatalf("dup = %+v, task = %+v, err = %v", dup, dupTask, err)
	}

	// Rule 3: covered when a run for same subject started at or after occurred_at.
	tCovered := *now // equals r1 started_at
	rcov, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k-cov", Subject: "100", OccurredAt: &tCovered, Vars: map[string]string{"issue_id": "100"},
	})
	if err != nil || rcov.Result != model.LoopEventResultSkipped || rcov.Reason != model.LoopSkipCovered {
		t.Fatalf("rcov = %+v, err = %v", rcov, err)
	}

	// Rule 4: another run is open -> waiting; second event for same waiting subject joins it.
	*now = now.Add(time.Minute)
	t2 := *now
	rw1, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k2", Subject: "200", OccurredAt: &t2, Vars: map[string]string{"issue_id": "200"},
	})
	if err != nil || rw1.Result != model.LoopEventResultWaiting {
		t.Fatalf("rw1 = %+v, err = %v", rw1, err)
	}
	*now = now.Add(time.Minute)
	t2b := *now
	rw1Join, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k2b", Subject: "200", OccurredAt: &t2b, Vars: map[string]string{"issue_id": "200"},
	})
	if err != nil || rw1Join.Result != model.LoopEventResultWaiting || rw1Join.RunID != rw1.RunID {
		t.Fatalf("join waiting = %+v (want run_id %d), err = %v", rw1Join, rw1.RunID, err)
	}
	// Re-sending the joined key hits Rule 1 (duplicate).
	rw1JoinDup, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k2b", Subject: "200", OccurredAt: &t2b, Vars: map[string]string{"issue_id": "200"},
	})
	if err != nil || rw1JoinDup.Result != model.LoopEventResultDuplicate || rw1JoinDup.RunID != rw1.RunID {
		t.Fatalf("joined key duplicate = %+v, err = %v", rw1JoinDup, err)
	}

	// Queue a third subject "300" behind "200".
	*now = now.Add(time.Minute)
	t3 := *now
	rw2, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k3", Subject: "300", OccurredAt: &t3, Vars: map[string]string{"issue_id": "300"},
	})
	if err != nil || rw2.Result != model.LoopEventResultWaiting || rw2.RunID == rw1.RunID {
		t.Fatalf("rw2 = %+v, err = %v", rw2, err)
	}

	// Finish task1 -> oldest waiting ("200") starts, AND task1 (created 0 loop_tasks) is marked seen!
	if _, err := s.ClaimTask(task1.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteTask(task1.ID, "No issues found"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkMerged(task1.ID, model.MergedRequest{OK: true}); err != nil {
		t.Fatal(err)
	}
	fin, err := s.OnLoopTaskChanged(task1.ID, model.TaskStatusDone)
	if err != nil {
		t.Fatal(err)
	}
	if !fin.MarkedSeen || fin.StartedTask == nil || fin.StartedTask.Prompt != "Investigate Sentry issue 200." {
		t.Fatalf("OnLoopTaskChanged = %+v", fin)
	}
	views, err := s.TaskViews()
	if err != nil || len(views.Viewed) != 1 || views.Viewed[0] != task1.ID {
		t.Fatalf("TaskViews = %+v, %v; want task1 marked viewed", views, err)
	}

	// 24-hour blocking expiry: after > 24h, open task for "200" stops blocking and TickLoops starts "300".
	*now = now.Add(model.LoopEventBlockWindow + time.Minute)
	tick, err := s.TickLoops()
	if err != nil || len(tick.CreatedTasks) != 1 || tick.CreatedTasks[0].Prompt != "Investigate Sentry issue 300." {
		t.Fatalf("24h drain tick = %+v, %v", tick, err)
	}

	// Rule 2: paused loop records skipped: paused.
	if _, err := s.UpdateLoop(lp.Slug, model.UpdateLoopRequest{Enabled: boolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	rp, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k-paused", Subject: "400", Vars: map[string]string{"issue_id": "400"},
	})
	if err != nil || rp.Result != model.LoopEventResultSkipped || rp.Reason != model.LoopSkipPaused {
		t.Fatalf("paused = %+v, err = %v", rp, err)
	}
}

func TestDrainWaitingRechecksCoveredRule(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "daisolar-chat", Prompt: "Issue {{issue_id}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Run 1 starts for issue 100 at 10:00.
	t0 := *now
	_, task1, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "a", Subject: "100", OccurredAt: &t0, Vars: map[string]string{"issue_id": "100"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Event for 200 at 10:01 waits. Event for 300 at 10:02 waits.
	t1 := now.Add(time.Minute)
	w200, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "b", Subject: "200", OccurredAt: &t1, Vars: map[string]string{"issue_id": "200"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t2 := now.Add(2 * time.Minute)
	_, _, err = s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "c", Subject: "300", OccurredAt: &t2, Vars: map[string]string{"issue_id": "300"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate another run for 200 having started at 10:05 (after w200.occurred_at=10:01).
	*now = now.Add(5 * time.Minute)
	if _, err := s.db.Exec(`INSERT INTO loop_runs(loop_id, cause, subject, status, created_at, started_at) VALUES(?,?,?,?,?,?)`,
		lp.ID, model.LoopCauseManual, "200", model.LoopRunStarted, now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	// Cancel task1 -> drain re-checks rule 3 on w200 (now covered -> skipped: covered) and starts 300!
	if _, err := s.Fire(task1.ID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	fin, err := s.OnLoopTaskChanged(task1.ID, model.TaskStatusCancelled)
	if err != nil {
		t.Fatal(err)
	}
	if fin.MarkedSeen {
		t.Fatal("cancelled run must not be marked seen")
	}
	if fin.StartedTask == nil || fin.StartedTask.Prompt != "Issue 300" {
		t.Fatalf("expected 300 to start after 200 skipped as covered, got %+v", fin)
	}
	got200, err := s.getLoopRunByID(w200.RunID)
	if err != nil || got200.Status != model.LoopRunSkipped || got200.Reason != model.LoopSkipCovered {
		t.Fatalf("w200 = %+v, %v; want skipped: covered", got200, err)
	}
}

func newEventLoop(t *testing.T, s *Store) model.Loop {
	t.Helper()
	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "server", Prompt: "Issue {{issue_id}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	return lp
}

func issueEvent(key, id string) model.LoopEventRequest {
	return model.LoopEventRequest{Key: key, Subject: id, Vars: map[string]string{"issue_id": id}}
}

func countRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestHandleLoopEventRejectsBadRequests(t *testing.T) {
	s, _ := newStore(t)
	lp := newEventLoop(t, s)
	daily := newDailyLoop(t, s, "Daily")
	long := strings.Repeat("x", model.MaxLoopVarLength+1)
	for name, req := range map[string]model.LoopEventRequest{
		"blank key":          {Key: " ", Vars: map[string]string{"issue_id": "1"}},
		"multi-line var":     {Key: "k", Vars: map[string]string{"issue_id": "1\n2"}},
		"blank var":          {Key: "k", Vars: map[string]string{"issue_id": " "}},
		"multi-line subject": {Key: "k", Subject: "a\nb", Vars: map[string]string{"issue_id": "1"}},
		"long subject":       {Key: "k", Subject: long, Vars: map[string]string{"issue_id": "1"}},
	} {
		if _, _, err := s.HandleLoopEvent(lp.Slug, req); !errors.Is(err, ErrInvalidLoop) {
			t.Errorf("%s: err = %v, want ErrInvalidLoop", name, err)
		}
	}
	if _, _, err := s.HandleLoopEvent(daily.Slug, issueEvent("k", "1")); !errors.Is(err, ErrInvalidLoop) {
		t.Errorf("schedule loop err = %v", err)
	}
	if _, _, err := s.HandleLoopEvent("nope", issueEvent("k", "1")); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown slug err = %v", err)
	}
	if n := countRows(t, s, "loop_runs"); n != 0 {
		t.Fatalf("rejected events left %d runs", n)
	}
}

func TestHandleLoopEventsAtOnce(t *testing.T) {
	s, _ := newStore(t)
	lp := newEventLoop(t, s)
	const n = 8
	results := make(chan string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, _, err := s.HandleLoopEvent(lp.Slug, issueEvent(fmt.Sprint("k", i), fmt.Sprint(i)))
			if err != nil {
				t.Error(err)
			}
			results <- r.Result
		}()
	}
	wg.Wait()
	close(results)
	got := map[string]int{}
	for r := range results {
		got[r]++
	}
	if got[model.LoopEventResultStarted] != 1 || got[model.LoopEventResultWaiting] != n-1 {
		t.Fatalf("results = %v", got)
	}
}

func TestDeletedLoopIsNeverDrained(t *testing.T) {
	s, now := newStore(t)
	lp := newEventLoop(t, s)
	_, task, err := s.HandleLoopEvent(lp.Slug, issueEvent("a", "1"))
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := s.HandleLoopEvent(lp.Slug, issueEvent("b", "2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteLoop(lp.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, model.TaskStatusDone, task.ID); err != nil {
		t.Fatal(err)
	}
	// The run's own task is still marked seen; nothing new starts.
	fx, err := s.OnLoopTaskChanged(task.ID, model.TaskStatusDone)
	if err != nil || !fx.MarkedSeen || fx.StartedTask != nil {
		t.Fatalf("fx = %+v, %v", fx, err)
	}
	*now = now.Add(model.LoopEventBlockWindow + time.Minute)
	tick, err := s.TickLoops()
	if err != nil || len(tick.CreatedTasks) != 0 || len(tick.UpdatedLoopIDs) != 0 {
		t.Fatalf("tick = %+v, %v", tick, err)
	}
	if started, changed, err := s.DrainWaitingRuns(lp.ID); started != nil || changed || err != nil {
		t.Fatalf("drain = %v, %v, %v", started, changed, err)
	}
	if run, err := s.getLoopRunByID(w.RunID); err != nil || run.Status != model.LoopRunWaiting {
		t.Fatalf("waiting run = %+v, %v", run, err)
	}
}

func TestDrainWaitingReportsLoadErrors(t *testing.T) {
	s, _ := newStore(t)
	lp := newEventLoop(t, s)
	if _, err := s.db.Exec(`UPDATE loops SET schedule_json='{' WHERE id=?`, lp.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.DrainWaitingRuns(lp.ID); err == nil {
		t.Fatal("drain swallowed a load error")
	}
}

func TestOnLoopTaskChangedSeenOnlyForEmptyDoneRuns(t *testing.T) {
	s, _ := newStore(t)
	lp := newEventLoop(t, s)
	if fx, err := s.OnLoopTaskChanged(9999, model.TaskStatusDone); err != nil || fx != (LoopTaskChangeEffects{}) {
		t.Fatalf("non-loop task fx = %+v, %v", fx, err)
	}
	r, task, err := s.HandleLoopEvent(lp.Slug, issueEvent("a", "1"))
	if err != nil {
		t.Fatal(err)
	}
	if id, err := s.LoopIDForTask(task.ID); err != nil || id != lp.ID {
		t.Fatalf("LoopIDForTask = %d, %v", id, err)
	}
	if id, err := s.LoopIDForTask(9999); err != nil || id != 0 {
		t.Fatalf("LoopIDForTask(unknown) = %d, %v", id, err)
	}
	if fx, err := s.OnLoopTaskChanged(task.ID, model.TaskStatusNeedsReview); err != nil || fx.MarkedSeen || fx.LoopID != lp.ID {
		t.Fatalf("needs_review fx = %+v, %v", fx, err)
	}
	if _, err := s.db.Exec(`INSERT INTO loop_tasks(loop_id, loop_run_id, task_id, subject, fingerprint, created_at) VALUES(?,?,?,?,?,?)`,
		lp.ID, r.RunID, task.ID, "x", "y", 1); err != nil {
		t.Fatal(err)
	}
	if fx, err := s.OnLoopTaskChanged(task.ID, model.TaskStatusDone); err != nil || fx.MarkedSeen {
		t.Fatalf("run that created a task: fx = %+v, %v", fx, err)
	}
}

func TestFailedFiringLeavesNothingBehind(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	daily := newDailyLoop(t, s, "Daily")
	ev := newEventLoop(t, s)
	if _, _, err := s.HandleLoopEvent(ev.Slug, issueEvent("a", "1")); err != nil {
		t.Fatal(err)
	}
	waiting, _, err := s.HandleLoopEvent(ev.Slug, issueEvent("b", "2"))
	if err != nil {
		t.Fatal(err)
	}
	// The model is only checked when the task is inserted, after the run's project.
	if _, err := s.db.Exec(`UPDATE loops SET model='--bad'`); err != nil {
		t.Fatal(err)
	}
	*now = time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC) // daily is due, the blocker is past 24h
	before, err := s.GetLoop(daily.Slug)
	if err != nil {
		t.Fatal(err)
	}
	projects, tasks, runs := countRows(t, s, "projects"), countRows(t, s, "tasks"), countRows(t, s, "loop_runs")

	tick, err := s.TickLoops()
	if !errors.Is(err, ErrInvalidTask) || len(tick.CreatedTasks) != 0 || len(tick.UpdatedLoopIDs) != 0 {
		t.Fatalf("tick = %+v, %v", tick, err)
	}
	if r, task, err := s.HandleLoopEvent(ev.Slug, issueEvent("c", "3")); err == nil {
		// A waiting run does not block an event; the loop is idle, so this one starts and fails.
		t.Fatalf("event = %+v, %v; want an error", r, task)
	}
	if _, err := s.RunLoopNow(daily.Slug, model.RunLoopRequest{}); err == nil {
		t.Fatal("RunLoopNow: want an error")
	}
	if p, tk, r := countRows(t, s, "projects"), countRows(t, s, "tasks"), countRows(t, s, "loop_runs"); p != projects || tk != tasks || r != runs {
		t.Fatalf("projects %d->%d, tasks %d->%d, runs %d->%d", projects, p, tasks, tk, runs, r)
	}
	after, err := s.GetLoop(daily.Slug)
	if err != nil || after.NextRunAt == nil || !after.NextRunAt.Equal(*before.NextRunAt) {
		t.Fatalf("next_run_at = %v, want %v (%v)", after.NextRunAt, before.NextRunAt, err)
	}
	if run, err := s.getLoopRunByID(waiting.RunID); err != nil || run.Status != model.LoopRunWaiting {
		t.Fatalf("waiting run = %+v, %v", run, err)
	}
}

func TestAddLoopTaskAllResultsAndAuth(t *testing.T) {
	s, _ := newStore(t)
	lp, err := s.CreateLoop(model.CreateLoopRequest{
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
	// Non-loop task is rejected with ErrNotLoopRunTask.
	normalTask, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "normal"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: normalTask.ID, App: "readitsoon", Title: "Update", Prompt: "p", Subject: "readitsoon", Fingerprint: "rails@8.1.1",
	}); !errors.Is(err, ErrNotLoopRunTask) {
		t.Fatalf("non-loop caller err = %v, want ErrNotLoopRunTask", err)
	}

	// Start a loop run and move its task to running.
	runRes, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(runRes.Task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "r1"}); err != nil {
		t.Fatal(err)
	}

	// 1. created (with deploy_prompt and needs_approval=true).
	res, effects, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID:   runRes.Task.ID,
		App:            "readitsoon",
		Title:          "Update readitsoon",
		Prompt:         "Update rails to 8.1.1",
		DeployPrompt:   "Deploy readitsoon",
		Subject:        "readitsoon",
		Fingerprint:    "rails@8.1.1",
		NeedsApproval:  true,
		ApprovalReason: "App has no tests",
	})
	if err != nil || res.Result != model.AddLoopTaskCreated || res.TaskID == nil || res.DeployTaskID == nil || res.ProjectID == nil {
		t.Fatalf("created = %+v, err = %v", res, err)
	}
	if len(effects.CreatedTasks) != 2 {
		t.Fatalf("expected main + deploy task created, got %d", len(effects.CreatedTasks))
	}
	mainTask, _ := s.GetTask(*res.TaskID)
	deployTask, _ := s.GetTask(*res.DeployTaskID)
	if mainTask.Status != model.TaskStatusDraft || mainTask.Model != "sonnet" || deployTask.Model != "sonnet" {
		t.Fatalf("main=%+v deploy=%+v", mainTask, deployTask)
	}
	if mainTask.Prompt != "App has no tests\n\nUpdate rails to 8.1.1" {
		t.Fatalf("approval reason not prepended: %q", mainTask.Prompt)
	}

	// 2. same subject + same fingerprint while open -> exists.
	sameRes, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID:   runRes.Task.ID,
		App:            "readitsoon",
		Title:          "Update readitsoon",
		Prompt:         "Update rails to 8.1.1",
		Subject:        "readitsoon",
		Fingerprint:    "rails@8.1.1",
		NeedsApproval:  true,
		ApprovalReason: "App has no tests",
	})
	if err != nil || sameRes.Result != model.AddLoopTaskExists || *sameRes.TaskID != *res.TaskID {
		t.Fatalf("same fingerprint = %+v, err = %v", sameRes, err)
	}

	// 3. open & unstarted + different fingerprint -> updated (prompt replaced).
	updRes, updEffects, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID:   runRes.Task.ID,
		App:            "readitsoon",
		Title:          "Update readitsoon",
		Prompt:         "Update rails to 8.1.2",
		DeployPrompt:   "Deploy readitsoon 8.1.2",
		Subject:        "readitsoon",
		Fingerprint:    "rails@8.1.2",
		NeedsApproval:  true,
		ApprovalReason: "App has no tests",
	})
	if err != nil || updRes.Result != model.AddLoopTaskUpdated || *updRes.TaskID != *res.TaskID || len(updEffects.UpdatedTasks) == 0 {
		t.Fatalf("updated = %+v, effects = %+v, err = %v", updRes, updEffects, err)
	}
	mainTask, _ = s.GetTask(*res.TaskID)
	if mainTask.Prompt != "App has no tests\n\nUpdate rails to 8.1.2" {
		t.Fatalf("updated prompt = %q", mainTask.Prompt)
	}

	// 4. started + different fingerprint -> exists (does not clobber started task).
	if _, err := s.Fire(mainTask.ID, lifecycle.Approve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(mainTask.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "u1"}); err != nil {
		t.Fatal(err)
	}
	startedRes, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Update readitsoon",
		Prompt: "Update rails to 8.1.3", Subject: "readitsoon", Fingerprint: "rails@8.1.3",
	})
	if err != nil || startedRes.Result != model.AddLoopTaskExists {
		t.Fatalf("started different fp = %+v, err = %v", startedRes, err)
	}

	// 4b. needs_review also counts as open for add_loop_task -> exists.
	if _, err := s.Fire(mainTask.ID, lifecycle.SessionLost, FireOpts{Actor: lifecycle.ActorRunner, Args: lifecycle.Args{Error: "lost"}}); err != nil {
		t.Fatal(err)
	}
	nrRes, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Update readitsoon",
		Prompt: "Update rails to 8.1.3", Subject: "readitsoon", Fingerprint: "rails@8.1.3",
	})
	if err != nil || nrRes.Result != model.AddLoopTaskExists {
		t.Fatalf("needs_review should block duplicate: %+v, err = %v", nrRes, err)
	}

	// 5. closed task (needs_review cannot be cancelled, so resolve it) + same fingerprint ->
	// already_tried, then CreateLoopTaskAnyway creates it!
	if _, err := s.Fire(mainTask.ID, lifecycle.Resolve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fire(deployTask.ID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	triedRes, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Update readitsoon",
		Prompt: "Update rails to 8.1.2", Subject: "readitsoon", Fingerprint: "rails@8.1.2",
	})
	if err != nil || triedRes.Result != model.AddLoopTaskAlreadyTried {
		t.Fatalf("already_tried = %+v, err = %v", triedRes, err)
	}
	detail, err := s.GetLoopDetail(lp.Slug, 10)
	if err != nil || len(detail.Runs[0].Skipped) != 1 {
		t.Fatalf("expected 1 skipped_task on run for Create anyway, got %+v, %v", detail.Runs[0].Skipped, err)
	}
	anywayRes, _, err := s.CreateLoopTaskAnyway(lp.Slug, detail.Runs[0].Skipped[0].ID)
	if err != nil || anywayRes.Result != model.AddLoopTaskCreated || anywayRes.TaskID == nil {
		t.Fatalf("CreateLoopTaskAnyway = %+v, err = %v", anywayRes, err)
	}

	// Run that created tasks is NOT marked seen when finished.
	if _, err := s.CompleteTask(runRes.Task.ID, "Created 1 task"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkMerged(runRes.Task.ID, model.MergedRequest{OK: true}); err != nil {
		t.Fatal(err)
	}
	fin, err := s.OnLoopTaskChanged(runRes.Task.ID, model.TaskStatusDone)
	if err != nil || fin.MarkedSeen {
		t.Fatalf("run that created tasks must not be marked seen: %+v, %v", fin, err)
	}
}

func TestLoopMajorTaskWaitsForStartedSiblingOnApprove(t *testing.T) {
	s, _ := newStore(t)
	lp, _ := s.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:      "server", Prompt: "Check",
	})
	runRes, _ := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	_, _ = s.ClaimTask(runRes.Task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "r1"})

	// Create auto-approved readitsoon (with deploy) and start it.
	minor, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Minor update",
		Prompt: "minor", DeployPrompt: "deploy minor", Subject: "readitsoon", Fingerprint: "a@1.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(*minor.TaskID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "m1"}); err != nil {
		t.Fatal(err)
	}

	// Create draft readitsoon/major.
	major, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Major update",
		Prompt: "major", Subject: "readitsoon/major", Fingerprint: "a@2.0",
		NeedsApproval: true, ApprovalReason: "Major version",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Approve readitsoon/major while readitsoon is running -> major must wait for readitsoon's deploy task.
	if _, err := s.Fire(*major.TaskID, lifecycle.Approve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	next, err := s.NextReadyTask()
	if err != nil {
		t.Fatal(err)
	}
	if next != nil && next.ID == *major.TaskID {
		t.Fatalf("readitsoon/major must wait while started readitsoon is open")
	}

	// Cancelling readitsoon (which cancels its deploy task too) removes the cross-project wait edge so major becomes ready.
	if _, err := s.Fire(*minor.TaskID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	next, err = s.NextReadyTask()
	if err != nil || next == nil || next.ID != *major.TaskID {
		t.Fatalf("expected major (%d) to be ready after sibling cancelled, got %+v, %v", *major.TaskID, next, err)
	}
}

// loopRunFixture starts a loop run and claims its task, so it may call add_loop_task.
func loopRunFixture(t *testing.T) (*Store, model.Loop, int64) {
	t.Helper()
	s, _ := newStore(t)
	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9},
		App:      "server", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(run.Task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "r1"}); err != nil {
		t.Fatal(err)
	}
	return s, lp, run.Task.ID
}

func addLoop(t *testing.T, s *Store, req model.AddLoopTaskRequest) (model.AddLoopTaskResponse, AddLoopTaskEffects) {
	t.Helper()
	resp, fx, err := s.AddLoopTask(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp, fx
}

func loopReq(caller int64, fingerprint string) model.AddLoopTaskRequest {
	return model.AddLoopTaskRequest{
		CallerTaskID: caller, App: "readitsoon", Title: "Update readitsoon", Prompt: "update " + fingerprint,
		DeployPrompt: "deploy " + fingerprint, Subject: "readitsoon", Fingerprint: fingerprint,
	}
}

func mustTask(t *testing.T, s *Store, id int64) model.Task {
	t.Helper()
	task, err := s.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func mustFire(t *testing.T, s *Store, id int64, trig lifecycle.Trigger) {
	t.Helper()
	if _, err := s.Fire(id, trig, FireOpts{}); err != nil {
		t.Fatal(err)
	}
}

func TestAddLoopTaskCancelledUpdateDoesNotBlockNextVersion(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	first, _ := addLoop(t, s, loopReq(caller, "a@1"))
	mustFire(t, s, *first.TaskID, lifecycle.Cancel)

	same, _ := addLoop(t, s, loopReq(caller, "a@1"))
	if same.Result != model.AddLoopTaskAlreadyTried {
		t.Fatalf("same version = %+v", same)
	}
	next, _ := addLoop(t, s, loopReq(caller, "a@2"))
	if next.Result != model.AddLoopTaskCreated {
		t.Fatalf("next version = %+v", next)
	}
}

func TestAddLoopTaskUpdateKeepsUserDraftAndBumpsRevision(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	first, fx := addLoop(t, s, loopReq(caller, "a@1"))
	for _, c := range fx.CreatedTasks {
		if cur := mustTask(t, s, c.ID); cur.Revision != c.Revision || cur.Status != c.Status {
			t.Fatalf("stale effect for task %d: %d/%s, now %d/%s", c.ID, c.Revision, c.Status, cur.Revision, cur.Status)
		}
	}
	mustFire(t, s, *first.TaskID, lifecycle.MoveToDraft) // the user parks it
	before := mustTask(t, s, *first.TaskID)
	beforeDeploy := mustTask(t, s, *first.DeployTaskID)

	upd, _ := addLoop(t, s, loopReq(caller, "a@2"))
	if upd.Result != model.AddLoopTaskUpdated {
		t.Fatalf("update = %+v", upd)
	}
	after := mustTask(t, s, *first.TaskID)
	if after.Status != model.TaskStatusDraft {
		t.Fatalf("an update must not approve a task the user moved to draft: %s", after.Status)
	}
	if after.Revision <= before.Revision || mustTask(t, s, *first.DeployTaskID).Revision <= beforeDeploy.Revision {
		t.Fatalf("a replaced prompt must bump the revision")
	}
}

func TestAddLoopTaskUpdateChangesApprovalAndDeploy(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	req := loopReq(caller, "a@1")
	req.DeployPrompt = ""
	req.NeedsApproval, req.ApprovalReason = true, "No tests"
	first, _ := addLoop(t, s, req)

	// No longer needs approval, and now has a deploy task.
	upd, fx := addLoop(t, s, loopReq(caller, "a@2"))
	if upd.Result != model.AddLoopTaskUpdated || upd.DeployTaskID == nil || len(fx.CreatedTasks) != 1 {
		t.Fatalf("update = %+v, fx = %+v", upd, fx)
	}
	main, dt := mustTask(t, s, *first.TaskID), mustTask(t, s, *upd.DeployTaskID)
	if main.Status != model.TaskStatusQueued || dt.Status != model.TaskStatusQueued {
		t.Fatalf("main=%s deploy=%s, want queued", main.Status, dt.Status)
	}

	// Needs approval again, without a deploy task.
	req.Fingerprint = "a@3"
	upd, _ = addLoop(t, s, req)
	if upd.DeployTaskID != nil {
		t.Fatalf("deploy not dropped: %+v", upd)
	}
	if got := mustTask(t, s, *first.TaskID).Status; got != model.TaskStatusDraft {
		t.Fatalf("main = %s, want draft", got)
	}
	if got := mustTask(t, s, dt.ID).Status; got != model.TaskStatusCancelled {
		t.Fatalf("old deploy = %s, want cancelled", got)
	}
}

func TestCreateLoopTaskAnywayRefusesWhenSubjectReopened(t *testing.T) {
	s, lp, caller := loopRunFixture(t)
	first, _ := addLoop(t, s, loopReq(caller, "a@1"))
	mustFire(t, s, *first.TaskID, lifecycle.Cancel)
	addLoop(t, s, loopReq(caller, "a@1")) // already_tried
	next, _ := addLoop(t, s, loopReq(caller, "a@2"))
	detail, err := s.GetLoopDetail(lp.Slug, 10)
	if err != nil || len(detail.Runs[0].Skipped) != 1 {
		t.Fatalf("skipped = %+v, %v", detail.Runs, err)
	}
	if _, _, err := s.CreateLoopTaskAnyway(lp.Slug, detail.Runs[0].Skipped[0].ID); !errors.Is(err, ErrAlreadyCreated) {
		t.Fatalf("err = %v, want ErrAlreadyCreated", err)
	}
	if got := mustTask(t, s, *next.TaskID).Prompt; got != "update a@2" {
		t.Fatalf("refused create-anyway changed the open task: %q", got)
	}
}

func TestCancelLoopTaskKeepsUserEdges(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	a, _ := addLoop(t, s, loopReq(caller, "a@1"))
	other := loopReq(caller, "b@1")
	other.App, other.Subject = "mema", "mema"
	b, _ := addLoop(t, s, other)
	if _, err := s.AddDependency(*b.TaskID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: *a.TaskID}); err != nil {
		t.Fatal(err)
	}
	mustFire(t, s, *a.TaskID, lifecycle.Cancel)
	waiting, err := s.Waiting(model.DepKindTask, *a.TaskID)
	if err != nil || !slices.Contains(waiting, *b.TaskID) {
		t.Fatalf("the user's edge was removed: %v, %v", waiting, err)
	}
}

func TestCancelLoopUpdateCancelsUnstartedDeploy(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(fmt.Sprintf("running=%v", running), func(t *testing.T) {
			s, _, caller := loopRunFixture(t)
			first, _ := addLoop(t, s, loopReq(caller, "a@1"))
			if running {
				if _, err := s.ClaimTask(*first.TaskID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "u1"}); err != nil {
					t.Fatal(err)
				}
			}
			mustFire(t, s, *first.TaskID, lifecycle.Cancel)
			if got := mustTask(t, s, *first.DeployTaskID).Status; got != model.TaskStatusCancelled {
				t.Fatalf("deploy = %s, want cancelled", got)
			}
		})
	}
}

func TestCancelLoopUpdateKeepsDeployWithOtherWork(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	first, _ := addLoop(t, s, loopReq(caller, "a@1"))
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "readitsoon", ProjectID: first.ProjectID, Prompt: "more"}); err != nil {
		t.Fatal(err)
	}
	mustFire(t, s, *first.TaskID, lifecycle.Cancel)
	if got := mustTask(t, s, *first.DeployTaskID).Status; got == model.TaskStatusCancelled {
		t.Fatal("the deploy task still has other work to ship")
	}
}

// siblingWaiting starts readitsoon's update and returns it with a queued readitsoon/major
// that waits on it.
func siblingWaiting(t *testing.T) (*Store, model.AddLoopTaskResponse, int64) {
	t.Helper()
	s, _, caller := loopRunFixture(t)
	minor, _ := addLoop(t, s, loopReq(caller, "a@1"))
	if _, err := s.ClaimTask(*minor.TaskID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "u1"}); err != nil {
		t.Fatal(err)
	}
	req := loopReq(caller, "a@2")
	req.Subject = "readitsoon/major"
	major, _ := addLoop(t, s, req)
	return s, minor, *major.TaskID
}

func hasWait(t *testing.T, s *Store, task, dep int64) bool {
	t.Helper()
	waiting, err := s.Waiting(model.DepKindTask, dep)
	if err != nil {
		t.Fatal(err)
	}
	return slices.Contains(waiting, task)
}

func TestCancelSiblingDeployMovesWaitToRunningUpdate(t *testing.T) {
	s, minor, major := siblingWaiting(t)
	mustFire(t, s, *minor.DeployTaskID, lifecycle.Cancel)
	if !hasWait(t, s, major, *minor.TaskID) || hasWait(t, s, major, *minor.DeployTaskID) {
		t.Fatal("the wait must move to the running update task")
	}
	if next, err := s.NextReadyTask(); err != nil || (next != nil && next.ID == major) {
		t.Fatalf("major must still wait: %+v, %v", next, err)
	}
}

func TestCancelRunningSiblingUpdateUnblocksWaiter(t *testing.T) {
	s, minor, major := siblingWaiting(t)
	mustFire(t, s, *minor.TaskID, lifecycle.Cancel)
	if next, err := s.NextReadyTask(); err != nil || next == nil || next.ID != major {
		t.Fatalf("major must be ready: %+v, %v", next, err)
	}
}

func TestAddLoopTaskUpdateRespectsAlreadyTried(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	first, _ := addLoop(t, s, loopReq(caller, "a@1"))
	mustFire(t, s, *first.TaskID, lifecycle.Cancel)
	open, _ := addLoop(t, s, loopReq(caller, "a@2"))

	resp, _ := addLoop(t, s, loopReq(caller, "a@1"))
	if resp.Result != model.AddLoopTaskAlreadyTried || resp.TaskID == nil || *resp.TaskID != *first.TaskID {
		t.Fatalf("resp = %+v", resp)
	}
	if got := mustTask(t, s, *open.TaskID).Prompt; got != "update a@2" {
		t.Fatalf("open task was changed to a cancelled version: %q", got)
	}
}
