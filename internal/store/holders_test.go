package store

import (
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func fireAs(t *testing.T, s *Store, id int64, trig lifecycle.Trigger, holder string) model.Task {
	t.Helper()
	out, err := s.Fire(id, trig, FireOpts{Holder: holder})
	if err != nil {
		t.Fatalf("%s by %q: %v", trig, holder, err)
	}
	return out
}

func wantNotReady(t *testing.T, s *Store, why string) {
	t.Helper()
	if next, err := s.NextReadyTask(); err != nil || next != nil {
		t.Fatalf("%s: handed out %+v, %v", why, next, err)
	}
}

// T2: one editor leaving must not end the other's hold.
func TestReleaseOnlyEndsTheCallersHold(t *testing.T) {
	s, now := newStore(t)
	task := holdFixture(t, s, model.TaskStatusQueued)
	fireAs(t, s, task.ID, lifecycle.Hold, "mac")
	*now = now.Add(time.Minute)
	held := fireAs(t, s, task.ID, lifecycle.Hold, "phone")
	if want := now.Add(model.DefaultHoldLease); !held.HoldUntil.Equal(want) {
		t.Fatalf("hold_until %v, want the later lease %v", held.HoldUntil, want)
	}
	out := fireAs(t, s, task.ID, lifecycle.Release, "phone")
	if out.Status != model.TaskStatusOnHold || !out.HoldUntil.Equal(now.Add(model.DefaultHoldLease-time.Minute)) {
		t.Fatalf("after the phone left: %+v", out)
	}
	wantNotReady(t, s, "the Mac still edits")
	if out = fireAs(t, s, task.ID, lifecycle.Release, "mac"); out.Status != model.TaskStatusQueued {
		t.Fatalf("after both left: %s", out.Status)
	}
}

// N4: approving elsewhere is remembered, and takes effect when the last editor leaves.
func TestApproveWaitsForTheOtherEditor(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	fireAs(t, s, task.ID, lifecycle.Hold, "phone")
	out := fireAs(t, s, task.ID, lifecycle.Approve, "mac")
	if out.Status != model.TaskStatusOnHold || out.DisplayStatus != model.TaskStatusQueued || out.Revision <= task.Revision {
		t.Fatalf("approve during an edit: %+v", out)
	}
	wantNotReady(t, s, "the phone still edits")
	if out = fireAs(t, s, task.ID, lifecycle.Release, "phone"); out.Status != model.TaskStatusQueued {
		t.Fatalf("released to %s", out.Status)
	}
}

func TestApproveFromTheOnlyEditorIsImmediate(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	fireAs(t, s, task.ID, lifecycle.Hold, "phone")
	if out := fireAs(t, s, task.ID, lifecycle.Approve, "phone"); out.Status != model.TaskStatusQueued {
		t.Fatalf("got %s", out.Status)
	}
}

func TestAnExpiredHolderNoLongerCounts(t *testing.T) {
	s, now := newStore(t)
	task := holdFixture(t, s, model.TaskStatusQueued)
	fireAs(t, s, task.ID, lifecycle.Hold, "crashed")
	*now = now.Add(model.DefaultHoldLease - time.Second)
	fireAs(t, s, task.ID, lifecycle.Hold, "phone")
	*now = now.Add(time.Minute)
	if out := fireAs(t, s, task.ID, lifecycle.Release, "phone"); out.Status != model.TaskStatusQueued {
		t.Fatalf("got %s", out.Status)
	}
	var rows int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM task_holds`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("%d holds left, %v", rows, err)
	}
}
