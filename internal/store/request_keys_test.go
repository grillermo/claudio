package store

import (
	"errors"
	"fmt"
	"strings"
	"sync"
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

// A double tap or a retry can arrive while the first request is still being handled.
func TestConcurrentSameSummariesQueueOneJob(t *testing.T) {
	s, _ := newStore(t)
	for round := range 20 {
		req := model.OrchestrateRequest{Summary: fmt.Sprintf("plan %d", round)}
		app := fmt.Sprintf("app%d", round)
		ids := make([]int64, 8)
		var wg sync.WaitGroup
		for i := range ids {
			wg.Go(func() {
				job, err := s.QueueOrchestrate(app, req)
				if err != nil {
					t.Error(err)
				}
				ids[i] = job.ID
			})
		}
		wg.Wait()
		for _, id := range ids {
			if id != ids[0] {
				t.Fatalf("round %d: several jobs for one request: %v", round, ids)
			}
		}
	}
}

// The link is stored, so a fix whose prompt lacks the app's marker line still counts as open,
// for people and for the server, and none of them uses up an automatic attempt.
func TestAFixLinkedWithoutTheMarkerLine(t *testing.T) {
	s, _ := newStore(t)
	orig := completingTask(t, s, "feature")
	setStatus(t, s, orig.ID, model.TaskStatusNeedsReview)
	req := model.CreateTaskRequest{App: "claudio", Prompt: "Fix it", FixesTaskID: orig.ID}
	var manual model.Task
	for i := range MaxFixAttempts {
		var err error
		if manual, _, err = s.CreateTaskOnce(req); err != nil {
			t.Fatalf("manual fix %d: %v", i, err)
		}
		if got, _, err := s.CreateTaskOnce(req); !errors.Is(err, ErrFixExists) || got.ID != manual.ID {
			t.Fatalf("second fix: %+v, %v", got, err)
		}
		if i < MaxFixAttempts-1 {
			setStatus(t, s, manual.ID, model.TaskStatusCancelled)
		}
	}

	// While the last one is open, the server adds none of its own.
	retry(t, s, orig.ID)
	if fixes := mergeFailed(t, s, orig.ID, "merge conflict: a.go"); len(fixes) != 0 {
		t.Fatalf("a second open fix: %+v", fixes)
	}
	setStatus(t, s, manual.ID, model.TaskStatusCancelled)
	retry(t, s, orig.ID)
	fixes := mergeFailed(t, s, orig.ID, "merge conflict: a.go")
	if len(fixes) != 1 {
		t.Fatalf("manual fixes used up the automatic attempts: %+v", fixes)
	}
	var detail string
	if err := s.db.QueryRow(`SELECT detail FROM task_transitions WHERE task_id=? AND "trigger"=?`, fixes[0].ID, fixTrigger).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("(attempt 1 of %d)", MaxFixAttempts); !strings.Contains(detail, want) {
		t.Fatalf("detail %q, want %s", detail, want)
	}
}
