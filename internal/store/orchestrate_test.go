package store

import (
	"errors"
	"path/filepath"
	"testing"

	"claudio/internal/model"
)

func TestCreateTaskJoinsTheAppsQueuedJob(t *testing.T) {
	s, _ := newStore(t)
	for _, app := range []string{"claudio", "claudio", "mema"} {
		if _, err := s.CreateTask(model.CreateTaskRequest{App: app, Prompt: "go"}); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.ListOrchestrateJobs()
	if err != nil || len(jobs) != 2 {
		t.Fatalf("want one job per app, got %+v, %v", jobs, err)
	}
	for i, app := range []string{"claudio", "mema"} {
		if jobs[i].App != app || jobs[i].Status != model.OrchestrateQueued || jobs[i].Summary != placeTasksSummary {
			t.Fatalf("job %d: %+v", i, jobs[i])
		}
	}
}

func TestQueueOrchestrateJoinsOnlyWhenEmpty(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.QueueOrchestrate(" ", model.OrchestrateRequest{}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask without an app, got %v", err)
	}
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	placed, _ := s.NextOrchestrateJob()
	rerun, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{})
	if err != nil || rerun.ID != placed.ID {
		t.Fatalf("an empty request should join job %d, got %+v, %v", placed.ID, rerun, err)
	}
	spec, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: " docs/spec.md ", Summary: "approved"})
	if err != nil || spec.ID == placed.ID || spec.DocumentPath != "docs/spec.md" || spec.Status != model.OrchestrateQueued {
		t.Fatalf("a spec should get its own job, got %+v, %v", spec, err)
	}
}

func TestNextSkipsJobsWithNothingToPlace(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}) // approved without the orchestrator
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("nothing left to place, got %+v", next)
	}
}

func TestApplySuggestionsFinishesTheJob(t *testing.T) {
	s, _ := newStore(t)
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	job, _ := s.NextOrchestrateJob()
	_, _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID:    job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	done, _ := s.GetOrchestrateJob(job.ID)
	if done.Status != model.OrchestrateDone || done.FinishedAt == nil {
		t.Fatalf("want done, got %+v", done)
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("want nothing queued, got %+v", next)
	}

	failing, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "spec"})
	s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: failing.ID, Error: "clauto failed"})
	failed, _ := s.GetOrchestrateJob(failing.ID)
	if failed.Status != model.OrchestrateFailed || failed.Error != "clauto failed" {
		t.Fatalf("want failed, got %+v", failed)
	}
	if again, _ := s.FinishOrchestrateJob(failing.ID, ""); again.Status != model.OrchestrateFailed {
		t.Fatalf("a finished job must not change: %+v", again)
	}
	if _, err := s.FinishOrchestrateJob(999, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestOpenQueuesJobsForDraftsThatHaveNone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	// A database from before the queue: a waiting draft and no job.
	if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for i := 0; i < 2; i++ { // and again: no duplicate
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		jobs, _ := s.ListOrchestrateJobs()
		if len(jobs) != 1 || jobs[0].App != "claudio" || jobs[0].Status != model.OrchestrateQueued {
			t.Fatalf("open %d: %+v", i, jobs)
		}
		s.Close()
	}
}
