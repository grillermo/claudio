package store

import (
	"errors"
	"testing"

	"claudio/internal/apppicker"
	"claudio/internal/model"
)

func TestCreateTaskNormalizesTheNewAppEntry(t *testing.T) {
	s, _ := newStore(t)
	for _, app := range []string{"new-app", "new app", "New App"} {
		task, err := s.CreateTask(model.CreateTaskRequest{App: app, Prompt: "a new app"})
		if err != nil || task.App != apppicker.NewAppName {
			t.Fatalf("CreateTask(%q) = %q, %v", app, task.App, err)
		}
	}
}

func TestRenameTaskAppMovesTheTaskAndItsProject(t *testing.T) {
	s, _ := newStore(t)
	p, err := s.CreateProject(model.CreateProjectRequest{App: apppicker.NewAppName, Title: "Recipes"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.CreateTask(model.CreateTaskRequest{App: apppicker.NewAppName, Prompt: "an app called recipes", ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	second, _ := s.CreateTask(model.CreateTaskRequest{App: apppicker.NewAppName, Prompt: "add a list", ProjectID: &p.ID})
	other, _ := s.CreateTask(model.CreateTaskRequest{App: apppicker.NewAppName, Prompt: "an unrelated new app"})
	q := model.TaskStatusQueued
	if _, err := s.UpdateTask(first.ID, model.UpdateTaskRequest{Status: &q}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.GetTask(first.ID)

	moved, err := s.RenameTaskApp(first.ID, "recipes")
	if err != nil {
		t.Fatalf("RenameTaskApp: %v", err)
	}
	if len(moved) != 2 || moved[0].ID != first.ID || moved[1].ID != second.ID {
		t.Fatalf("moved = %+v", moved)
	}
	for _, m := range moved {
		if m.App != "recipes" {
			t.Fatalf("task %d app = %q", m.ID, m.App)
		}
	}
	if got, _ := s.GetTask(first.ID); got.Status != before.Status {
		t.Fatalf("status changed: %s -> %s", before.Status, got.Status)
	}
	if got, _ := s.GetProject(p.ID); got.App != "recipes" {
		t.Fatalf("project app = %q", got.App)
	}
	if got, _ := s.GetTask(other.ID); got.App != apppicker.NewAppName {
		t.Fatalf("an unrelated New App task moved: %q", got.App)
	}

	// Renaming again to the same app is a no-op; to another app it is refused.
	if moved, err := s.RenameTaskApp(first.ID, "recipes"); err != nil || len(moved) != 1 {
		t.Fatalf("repeat rename = %+v, %v", moved, err)
	}
	if _, err := s.RenameTaskApp(first.ID, "other"); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("rename an existing app's task: err = %v", err)
	}
}

func TestRenameTaskAppRejectsBadNamesAndFinishedTasks(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: apppicker.NewAppName, Prompt: "x"})
	for _, bad := range []string{"../etc", "My App", "new-app", ""} {
		if _, err := s.RenameTaskApp(task.ID, bad); !errors.Is(err, ErrInvalidTask) {
			t.Errorf("RenameTaskApp(%q) err = %v", bad, err)
		}
	}
	if _, err := s.RenameTaskApp(9999, "recipes"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing task: err = %v", err)
	}
	c := model.TaskStatusCancelled
	if _, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &c}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameTaskApp(task.ID, "recipes"); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("cancelled task: err = %v", err)
	}
}
