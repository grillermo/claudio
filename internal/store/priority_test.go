package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

// A higher priority runs first, equal ones by age, and dependencies still come before it.
func TestNextReadyTaskByPriority(t *testing.T) {
	s, _ := newStore(t)
	queued := model.TaskStatusQueued
	var ids []int64
	for _, title := range []string{"T1", "T2", "T3"} {
		task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: title, Prompt: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	next := func(want int64) {
		t.Helper()
		if got, err := s.NextReadyTask(); err != nil || got == nil || got.ID != want {
			t.Fatalf("want task %d next, got %+v, %v", want, got, err)
		}
	}
	set := func(id int64, p int) model.Task {
		t.Helper()
		task, _, err := s.SetTaskPriority(id, p)
		if err != nil || task.Priority != p {
			t.Fatalf("set priority: %+v, %v", task, err)
		}
		return task
	}
	next(ids[0])
	before, _ := s.GetTask(ids[2])
	if after := set(ids[2], 5); after.Revision != before.Revision {
		t.Fatalf("priority changed the revision: %d to %d", before.Revision, after.Revision)
	}
	next(ids[2])
	set(ids[1], 5)
	next(ids[1])
	set(ids[1], -1)
	next(ids[2])
	if _, err := s.AddDependency(ids[2], model.AddDependencyRequest{DepKind: "task", DepID: ids[1]}); err != nil {
		t.Fatal(err)
	}
	next(ids[0])

	if _, changed, err := s.SetTaskPriority(ids[2], 5); err != nil || changed {
		t.Fatalf("same priority: changed=%v, %v", changed, err)
	}
	if _, _, err := s.SetTaskPriority(9999, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
}
