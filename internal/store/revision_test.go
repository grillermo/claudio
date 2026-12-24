package store

import (
	"errors"
	"slices"
	"testing"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func revisionOf(t *testing.T, s *Store, id int64) int64 {
	t.Helper()
	task, err := s.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return task.Revision
}

func TestRevisionCountsWhatAUserSees(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	up, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "upstream"})
	step := func(name string, bumps bool, f func() error) {
		t.Helper()
		before := revisionOf(t, s, task.ID)
		if err := f(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if after := revisionOf(t, s, task.ID); (after > before) != bumps {
			t.Errorf("%s: revision %d -> %d, want bumped=%v", name, before, after, bumps)
		}
	}
	step("same title", false, func() error {
		_, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Title: &task.Title})
		return err
	})
	step("title", true, func() error {
		_, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Title: ptr("new")})
		return err
	})
	step("prompt", true, func() error {
		_, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("new")})
		return err
	})
	step("hold", false, func() error { _, err := s.HoldTask(task.ID, 0); return err })
	step("release", false, func() error { _, err := s.ReleaseTask(task.ID); return err })
	step("approve", true, func() error { _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{}); return err })
	var dep model.Dependency
	step("add edge", true, func() (err error) {
		dep, err = s.AddDependency(task.ID, model.AddDependencyRequest{DepKind: "task", DepID: up.ID})
		return err
	})
	step("remove edge", true, func() error { _, err := s.DeleteDependency(dep.ID); return err })
}

// T1: a save from an older screen must not undo the other device's edit of the same text.
func TestEditTaskRefusesAStaleText(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	base := task.Revision
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("A's prompt"), BaseRevision: base}); err != nil {
		t.Fatal(err)
	}
	_, err := s.EditTask(task.ID, model.UpdateTaskRequest{Title: ptr("B's title"), Prompt: ptr("B's prompt"), BaseRevision: base})
	var stale *StaleError
	if !errors.As(err, &stale) || !slices.Equal(stale.Fields, []string{"prompt"}) {
		t.Fatalf("want a stale prompt, got %v", err)
	}
	if got, _ := s.GetTask(task.ID); got.Prompt != "A's prompt" || got.Title == "B's title" {
		t.Fatalf("a refused edit changed the task: %+v", got)
	}
	// Different fields do not conflict: both edits survive.
	got, err := s.EditTask(task.ID, model.UpdateTaskRequest{Title: ptr("B's title"), BaseRevision: base})
	if err != nil || got.Title != "B's title" || got.Prompt != "A's prompt" {
		t.Fatalf("title-only edit: %+v, %v", got, err)
	}
	// Repeating a save whose reply was lost is not a conflict.
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Title: ptr("B's title"), BaseRevision: base}); err != nil {
		t.Fatalf("repeated save: %v", err)
	}
	// An older client sends no base revision and keeps last write wins.
	if got, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("old client")}); err != nil || got.Prompt != "old client" {
		t.Fatalf("old client: %+v, %v", got, err)
	}
}

// T16: the editable check and the write share a transaction.
func TestEditTaskRefusesAStartedTask(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusRunning)
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("late")}); !errors.Is(err, ErrNotEditable) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: &task.Prompt}); err != nil {
		t.Fatalf("an unchanged text is not an edit: %v", err)
	}
}
