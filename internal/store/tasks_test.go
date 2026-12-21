package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestCreateUpdateTaskAndQuestionTaskID(t *testing.T) {
	s, _ := newStore(t)
	task, err := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Prompt: "Build the graph"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != model.TaskStatusDraft || !task.OrchestratorNeeded || task.Title != "Build the graph" {
		t.Fatalf("unexpected draft task: %+v", task)
	}
	queued := model.TaskStatusQueued
	updated, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	if err != nil || updated.Status != model.TaskStatusQueued {
		t.Fatalf("update failed: %+v, %v", updated, err)
	}
	qs, _, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		TaskID:    &task.ID,
		Summary:   "test link",
		Questions: []model.QuestionInput{{Question: "Proceed?", Header: "Go", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}}},
	})
	if err != nil || qs[0].TaskID == nil || *qs[0].TaskID != task.ID {
		t.Fatalf("expected task_id=%d on question, got %+v, %v", task.ID, qs, err)
	}
}

func TestCycleDetection(t *testing.T) {
	s, _ := newStore(t)
	a, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "A", Prompt: "a"})
	b, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "B", Prompt: "b"})
	c, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "C", Prompt: "c"})
	if _, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(c.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: b.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: c.ID}); !errors.Is(err, ErrCycle) {
		t.Fatalf("want ErrCycle, got %v", err)
	}
	// Self-cycle should also be rejected.
	if _, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID}); !errors.Is(err, ErrCycle) {
		t.Fatalf("want ErrCycle for self-dependency, got %v", err)
	}
}

func TestDeleteDependencyAndValidation(t *testing.T) {
	s, _ := newStore(t)

	// Invalid CreateTask inputs.
	if _, err := s.CreateTask(model.CreateTaskRequest{Project: " ", Prompt: "x"}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for empty project, got %v", err)
	}
	if _, err := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Prompt: ""}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for empty prompt, got %v", err)
	}

	// Long prompt default title truncation.
	longPrompt := strings.Repeat("a", 80) + "\nsecond line"
	longTask, err := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Prompt: longPrompt})
	if err != nil {
		t.Fatal(err)
	}
	if len(longTask.Title) != 60 || !strings.HasSuffix(longTask.Title, "...") {
		t.Fatalf("unexpected truncated title: %q", longTask.Title)
	}

	// Invalid status update.
	badStatus := model.TaskStatusRunning
	if _, err := s.UpdateTask(longTask.ID, model.UpdateTaskRequest{Status: &badStatus}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for status=running, got %v", err)
	}

	// Marking done sets CompletedAt.
	doneStatus := model.TaskStatusDone
	doneTask, err := s.UpdateTask(longTask.ID, model.UpdateTaskRequest{Status: &doneStatus})
	if err != nil || doneTask.CompletedAt == nil {
		t.Fatalf("expected CompletedAt to be set, got %+v, %v", doneTask, err)
	}

	// Dependencies: invalid dep_kind, question dependency, delete dependency.
	a, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "A", Prompt: "a"})
	b, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "B", Prompt: "b"})
	if _, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: "other", DepID: a.ID}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for invalid dep_kind, got %v", err)
	}

	dep, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID, Reason: "needs A"})
	if err != nil || dep.ID == 0 || dep.Source != model.DepSourceUser {
		t.Fatalf("unexpected dep: %+v, %v", dep, err)
	}
	// Duplicate insert returns existing ID.
	dup, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID})
	if err != nil || dup.ID != dep.ID {
		t.Fatalf("want existing dep id %d, got %+v, %v", dep.ID, dup, err)
	}

	deleted, err := s.DeleteDependency(dep.ID)
	if err != nil || deleted.ID != dep.ID || deleted.TaskID != b.ID || deleted.DepID != a.ID {
		t.Fatalf("unexpected deleted dep: %+v, %v", deleted, err)
	}
	if _, err := s.DeleteDependency(dep.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound on second delete, got %v", err)
	}
	// Now a -> b (b as dep of a) should succeed since the edge was removed.
	if _, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: b.ID}); err != nil {
		t.Fatalf("expected reverse dependency to succeed after deletion, got %v", err)
	}

	// Question dependency.
	qs, _, err := s.Ask(ask("s1", "Which DB?"))
	if err != nil {
		t.Fatal(err)
	}
	qDep, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: qs[0].ID, Source: model.DepSourceOrchestrator})
	if err != nil || qDep.Source != model.DepSourceOrchestrator {
		t.Fatalf("unexpected question dep: %+v, %v", qDep, err)
	}
	if _, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: 99999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound for unknown question dep, got %v", err)
	}
}

func TestMigrateTasksIdempotent(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "reopen.db")
	s1, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer s2.Close()
}
