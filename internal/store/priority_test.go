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

// SetTaskOrder changes as few priorities as the order needs, and skips tasks that are not queued.
func TestSetTaskOrder(t *testing.T) {
	s, _ := newStore(t)
	add := func(title string) int64 {
		t.Helper()
		queued := model.TaskStatusQueued
		task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: title, Prompt: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	a, b, c, d := add("A"), add("B"), add("C"), add("D")
	// order sets it, checks the answer and how many tasks changed, and that sorting the queue as
	// the runner does gives the same order.
	order := func(wantChanged int, ids ...int64) {
		t.Helper()
		got, changed, err := s.SetTaskOrder(ids)
		if err != nil {
			t.Fatal(err)
		}
		if len(changed) != wantChanged {
			t.Fatalf("order %v changed %d tasks, want %d", ids, len(changed), wantChanged)
		}
		run, err := s.queryTasks(`WHERE t.status IN ('queued','on_hold') ORDER BY t.priority DESC, t.id ASC`)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(ids) || len(run) < len(ids) {
			t.Fatalf("order %v: answered %d tasks, %d queued", ids, len(got), len(run))
		}
		for i, id := range ids {
			if got[i].ID != id || run[i].ID != id || got[i].Priority != run[i].Priority {
				t.Fatalf("order %v: place %d answered %d (%d), runs %d (%d)", ids, i, got[i].ID, got[i].Priority, run[i].ID, run[i].Priority)
			}
		}
	}
	order(0, a, b, c, d)
	order(1, d, a, b, c)
	order(0, d, a, b, c)
	order(3, d, b, c, a) // a stays at 0, so b and c go above it, and d above them
	e := add("E")        // queued later: runs last
	order(0, d, b, c, a, e)

	// Priorities set by hand, and a task held while it is edited.
	if _, _, err := s.SetTaskPriority(c, 100); err != nil {
		t.Fatal(err)
	}
	before, err := s.GetTask(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.HoldTask(b, 0); err != nil {
		t.Fatal(err)
	}
	order(1, b, c, d, a, e)
	if after, _ := s.GetTask(b); after.Revision != before.Revision {
		t.Fatalf("order changed the revision: %d to %d", before.Revision, after.Revision)
	}

	// A task that is a draft again, and an unknown one, are left out and not touched.
	draft := model.TaskStatusDraft
	if _, err := s.UpdateTask(d, model.UpdateTaskRequest{Status: &draft}); err != nil {
		t.Fatal(err)
	}
	was, _ := s.GetTask(d)
	got, _, err := s.SetTaskOrder([]int64{9999, a, d, c})
	if err != nil || len(got) != 2 || got[0].ID != a || got[1].ID != c {
		t.Fatalf("got %+v, %v", got, err)
	}
	if now, _ := s.GetTask(d); now.Priority != was.Priority {
		t.Fatalf("a draft's priority changed from %d to %d", was.Priority, now.Priority)
	}
}
