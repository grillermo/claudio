package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

// T8: Retry after a lost reply must find the first task.
func TestCreateTaskOnceIsIdempotentPerKey(t *testing.T) {
	s, _ := newStore(t)
	req := model.CreateTaskRequest{App: "claudio", Prompt: "do it", ClientKey: "k1"}
	first, created, err := s.CreateTaskOnce(req)
	if err != nil || !created {
		t.Fatalf("%+v, %v, %v", first, created, err)
	}
	// Still the same request after the task itself was edited.
	if _, err := s.EditTask(first.ID, model.UpdateTaskRequest{Prompt: ptr("edited")}); err != nil {
		t.Fatal(err)
	}
	again, created, err := s.CreateTaskOnce(req)
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("retry: %+v, %v, %v", again, created, err)
	}
	other := req
	other.App = "mema"
	if got, _, err := s.CreateTaskOnce(other); !errors.Is(err, ErrKeyReused) || got.ID != first.ID {
		t.Fatalf("same key, other app: %+v, %v", got, err)
	}
	req.ClientKey = "" // an older client: every request is a task
	if got, created, err := s.CreateTaskOnce(req); err != nil || !created || got.ID == first.ID {
		t.Fatalf("no key: %+v, %v, %v", got, created, err)
	}
	if ts, _ := s.ListTasks("", ""); len(ts) != 2 {
		t.Fatalf("%d tasks, want 2", len(ts))
	}
}

// T14: the server already queued a fix for the merge conflict; a stale sheet asks for another.
func TestASecondFixTaskIsRefused(t *testing.T) {
	s, _ := newStore(t)
	orig := completingTask(t, s, "feature")
	fixes := mergeFailed(t, s, orig.ID, "merge conflict: CONFLICT (content): a.go")
	if len(fixes) != 1 {
		t.Fatalf("setup: %+v", fixes)
	}
	req := model.CreateTaskRequest{App: "claudio", Prompt: "Fix it", FixesTaskID: orig.ID}
	if got, _, err := s.CreateTaskOnce(req); !errors.Is(err, ErrFixExists) || got.ID != fixes[0].ID {
		t.Fatalf("got %+v, %v", got, err)
	}
	// Once that fix is over, another may be made; it then counts as the open one itself.
	setStatus(t, s, fixes[0].ID, model.TaskStatusCancelled)
	req.Prompt = "Try again\n\nFix a problem in task #1 \"feature\" (app claudio)"
	manual, created, err := s.CreateTaskOnce(req)
	if err != nil || !created {
		t.Fatalf("%+v, %v", manual, err)
	}
	if got, _, err := s.CreateTaskOnce(req); !errors.Is(err, ErrFixExists) || got.ID != manual.ID {
		t.Fatalf("second manual fix: %+v, %v", got, err)
	}
}

// N7: the problem was resolved on another device while the sheet was open.
func TestAFixForAResolvedTaskIsRefused(t *testing.T) {
	s, _ := newStore(t)
	orig := holdFixture(t, s, model.TaskStatusDone)
	got, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "Fix it", FixesTaskID: orig.ID})
	if !errors.Is(err, ErrNothingToFix) || got.ID != orig.ID {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// T17
func TestTheSameSummaryIsQueuedOnce(t *testing.T) {
	s, _ := newStore(t)
	a, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "plan the release"})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "plan the release"}); err != nil || b.ID != a.ID {
		t.Fatalf("repeat: job %d, want %d (%v)", b.ID, a.ID, err)
	}
	if c, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "something else"}); err != nil || c.ID == a.ID {
		t.Fatalf("another summary joined job %d (%v)", c.ID, err)
	}
}
