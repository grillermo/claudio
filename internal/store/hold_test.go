package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/model"
)

func holdFixture(t *testing.T, s *Store, status string) model.Task {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "edit me"})
	if err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, task.ID, status)
	task, _ = s.GetTask(task.ID)
	return task
}

func TestHoldAndReleaseRestoreDraftAndQueued(t *testing.T) {
	for _, status := range []string{model.TaskStatusDraft, model.TaskStatusQueued} {
		t.Run(status, func(t *testing.T) {
			s, now := newStore(t)
			task := holdFixture(t, s, status)
			held, err := s.HoldTask(task.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			if held.Status != model.TaskStatusOnHold || held.PrevStatus != status ||
				held.HoldUntil == nil || !held.HoldUntil.Equal(now.Add(model.DefaultHoldLease)) {
				t.Fatalf("held: %+v", held)
			}
			if next, err := s.NextReadyTask(); err != nil || next != nil {
				t.Fatalf("a held task is never ready, got %+v, %v", next, err)
			}
			out, err := s.ReleaseTask(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if out.Status != status || out.PrevStatus != "" || out.HoldUntil != nil {
				t.Fatalf("released: %+v", out)
			}
			// Releasing again is a no-op.
			if again, err := s.ReleaseTask(task.ID); err != nil || again.Status != status {
				t.Fatalf("release again: %+v, %v", again, err)
			}
		})
	}
}

func TestHoldRefreshesTheLease(t *testing.T) {
	s, now := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	if _, err := s.HoldTask(task.ID, time.Minute); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(30 * time.Second)
	held, err := s.HoldTask(task.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if held.Status != model.TaskStatusOnHold || held.PrevStatus != model.TaskStatusDraft || !held.HoldUntil.Equal(now.Add(time.Minute)) {
		t.Fatalf("refresh: %+v", held)
	}
}

func TestHoldRefusesStartedTasks(t *testing.T) {
	for _, status := range []string{model.TaskStatusRunning, model.TaskStatusCompleting, model.TaskStatusNeedsReview,
		model.TaskStatusDone, model.TaskStatusCancelled} {
		t.Run(status, func(t *testing.T) {
			s, _ := newStore(t)
			task := holdFixture(t, s, status)
			if _, err := s.HoldTask(task.ID, 0); !errors.Is(err, ErrTaskStarted) {
				t.Fatalf("want ErrTaskStarted, got %v", err)
			}
			if after, _ := s.GetTask(task.ID); after.Status != status || after.PrevStatus != "" {
				t.Fatalf("task changed: %+v", after)
			}
		})
	}
	s, _ := newStore(t)
	if _, err := s.HoldTask(999, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing task: %v", err)
	}
	if _, err := s.ReleaseTask(999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing task: %v", err)
	}
}

func TestExpiredHoldsAreReleased(t *testing.T) {
	s, now := newStore(t)
	draft := holdFixture(t, s, model.TaskStatusDraft)
	queued := holdFixture(t, s, model.TaskStatusQueued)
	long := holdFixture(t, s, model.TaskStatusQueued)
	s.HoldTask(draft.ID, time.Minute)
	s.HoldTask(queued.ID, time.Minute)
	s.HoldTask(long.ID, time.Hour)

	if out, err := s.ReleaseExpiredHolds(); err != nil || len(out) != 0 {
		t.Fatalf("nothing expired yet: %+v, %v", out, err)
	}
	*now = now.Add(time.Minute)
	out, err := s.ReleaseExpiredHolds()
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].ID != draft.ID || out[0].Status != model.TaskStatusDraft ||
		out[1].ID != queued.ID || out[1].Status != model.TaskStatusQueued {
		t.Fatalf("released: %+v", out)
	}
	if l, _ := s.GetTask(long.ID); l.Status != model.TaskStatusOnHold {
		t.Fatalf("an unexpired hold stays: %+v", l)
	}
	if next, _ := s.NextReadyTask(); next == nil || next.ID != queued.ID {
		t.Fatalf("the released queued task is ready again, got %+v", next)
	}
}

func TestUpdateTaskStatusEndsAHold(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	s.HoldTask(task.ID, 0)
	title := "edited while held"
	if got, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Title: &title}); err != nil ||
		got.Status != model.TaskStatusOnHold || got.Title != title || got.PrevStatus != model.TaskStatusDraft {
		t.Fatalf("edit keeps the hold: %+v, %v", got, err)
	}
	queued := model.TaskStatusQueued
	got, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	if err != nil || got.Status != queued || got.PrevStatus != "" || got.HoldUntil != nil {
		t.Fatalf("status by hand: %+v, %v", got, err)
	}
	onHold := model.TaskStatusOnHold
	if _, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &onHold}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("on_hold is set through HoldTask only: %v", err)
	}
}

func TestApproveProjectLeavesAHeldDraftUntilRelease(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Feature")
	a, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &p.ID, Prompt: "a"})
	b, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &p.ID, Prompt: "b"})
	if _, err := s.HoldTask(a.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetProject(p.ID); got.Status != model.ProjectStatusDraft {
		t.Fatalf("a held draft counts as a draft: %+v", got)
	}
	res, err := s.ApproveProject(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range res.Tasks {
		if task.ID == a.ID {
			t.Fatalf("held draft approved: %+v", res.Tasks)
		}
	}
	if got, _ := s.GetTask(a.ID); got.Status != model.TaskStatusOnHold {
		t.Fatalf("held draft: %+v", got)
	}
	if got, _ := s.GetTask(b.ID); got.Status != model.TaskStatusQueued {
		t.Fatalf("other draft: %+v", got)
	}
	if got, _ := s.ReleaseTask(a.ID); got.Status != model.TaskStatusQueued {
		t.Fatalf("release queues a draft whose project was approved meanwhile: %+v", got)
	}
}

func TestProjectStatusIgnoresHolds(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Feature")
	done, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &p.ID, Prompt: "a"})
	held, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &p.ID, Prompt: "b"})
	setStatus(t, s, done.ID, model.TaskStatusDone)
	setStatus(t, s, held.ID, model.TaskStatusQueued)
	if got, _ := s.GetProject(p.ID); got.Status != model.ProjectStatusActive {
		t.Fatalf("before: %+v", got)
	}
	s.HoldTask(held.ID, 0)
	if got, _ := s.GetProject(p.ID); got.Status != model.ProjectStatusActive {
		t.Fatalf("a held task is still work left: %+v", got)
	}
	apps, _ := s.ListApps()
	if len(apps) != 1 || apps[0].Queued != 1 {
		t.Fatalf("a held task counts under its previous status: %+v", apps)
	}
}

func TestOrchestratorPassSkipsAHeldDraft(t *testing.T) {
	s, now := newStore(t)
	draft, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "split me"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || job == nil {
		t.Fatalf("claim: %+v, %v", job, err)
	}
	*now = now.Add(time.Second)
	if _, err := s.HoldTask(draft.ID, 0); err != nil {
		t.Fatal(err)
	}
	title := "Orchestrator title"
	// The pass read the graph before the hold and asks to replace the draft.
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID:         job.ID,
		ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "part a",
			Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "P", Reason: "r"}}},
		Titles: map[int64]string{draft.ID: title},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 0 {
		t.Fatalf("no replacement is placed: %+v", res.Tasks)
	}
	got, _ := s.GetTask(draft.ID)
	if got.Status != model.TaskStatusOnHold || !got.OrchestratorNeeded || got.Title == title {
		t.Fatalf("held draft touched: %+v", got)
	}
	if j, _ := s.GetOrchestrateJob(job.ID); j.Status != model.OrchestrateDone {
		t.Fatalf("job: %+v", j)
	}
	// Release puts it back in line for a pass.
	if got, _ := s.ReleaseTask(draft.ID); got.Status != model.TaskStatusDraft || !got.OrchestratorNeeded {
		t.Fatalf("released: %+v", got)
	}
	if next, _ := s.NextOrchestrateJob(); next == nil {
		t.Fatal("release queues a pass for the draft")
	}
}
