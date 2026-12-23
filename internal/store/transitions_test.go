package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/lifecycle"
)

type historyRow struct {
	trigger, from, to, actor, detail string
}

func history(t *testing.T, s *Store, id int64) []historyRow {
	t.Helper()
	rows, err := s.db.Query(`SELECT "trigger", from_status, to_status, actor, detail FROM task_transitions WHERE task_id=? ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []historyRow
	for rows.Next() {
		var r historyRow
		if err := rows.Scan(&r.trigger, &r.from, &r.to, &r.actor, &r.detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestEveryStatusChangeWritesOneHistoryRow(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "queued", "")
	steps := []struct {
		trig  lifecycle.Trigger
		actor string
		args  lifecycle.Args
		want  historyRow
	}{
		{lifecycle.Claim, "runner", lifecycle.Args{Claim: lifecycle.ClaimArgs{RunnerMachine: "pc", TmuxSession: "c"}}, historyRow{"claim", "queued", "running", "runner", ""}},
		{lifecycle.SessionLost, "reaper", lifecycle.Args{Error: "tmux gone"}, historyRow{"session_lost", "running", "needs_review", "reaper", "tmux gone"}},
		{lifecycle.RetryMerge, "user", lifecycle.Args{}, historyRow{"retry_merge", "needs_review", "completing", "user", ""}},
		{lifecycle.MergeFailed, "runner", lifecycle.Args{Error: "conflict"}, historyRow{"merge_failed", "completing", "needs_review", "runner", "conflict"}},
		{lifecycle.Resolve, "user", lifecycle.Args{}, historyRow{"resolve", "needs_review", "done", "user", ""}},
	}
	for i, st := range steps {
		if _, err := s.Fire(task.ID, st.trig, FireOpts{Actor: st.actor, Args: st.args}); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		got := history(t, s, task.ID)
		if len(got) != i+1 || got[i] != st.want {
			t.Fatalf("step %d: history = %+v, want last %+v", i, got, st.want)
		}
	}
}

func TestRefusedAndRolledBackFiringsWriteNoRow(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	if _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{}); err == nil {
		t.Fatal("expected a refusal")
	}
	if h := history(t, s, task.ID); len(h) != 0 {
		t.Fatalf("a refused trigger wrote %+v", h)
	}
}

func TestHoldRefreshApproveProjectRewriteAndCreationWriteNoRow(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if h := history(t, s, task.ID); len(h) != 0 {
		t.Fatalf("creation wrote %+v", h)
	}
	if _, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{Args: lifecycle.Args{Lease: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{Args: lifecycle.Args{Lease: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	if h := history(t, s, task.ID); len(h) != 1 || h[0].trigger != "hold" {
		t.Fatalf("one row for the hold, none for the lease refresh: %+v", h)
	}
}

func TestExpiredHoldWritesAReleaseRowBySystem(t *testing.T) {
	s, now := newStore(t)
	task := taskIn(t, s, "queued", "")
	if _, err := s.HoldTask(task.ID, time.Minute); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Minute)
	if out, err := s.ReleaseExpiredHolds(); err != nil || len(out) != 1 {
		t.Fatalf("%+v, %v", out, err)
	}
	h := history(t, s, task.ID)
	if len(h) != 2 || h[1] != (historyRow{"release", "on_hold", "queued", "system", ""}) {
		t.Fatalf("%+v", h)
	}
}

func TestDeleteTaskRemovesItsHistory(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTask(task.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM task_transitions WHERE task_id=?`, task.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestListTransitionsOldestFirst(t *testing.T) {
	s, now := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{Actor: "user"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	if _, err := s.Fire(task.ID, lifecycle.Cancel, FireOpts{Actor: "user"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTransitions(task.ID)
	if err != nil || len(got) != 2 || got[0].Trigger != "approve" || got[1].Trigger != "cancel" ||
		got[0].TaskID != task.ID || !got[1].CreatedAt.After(got[0].CreatedAt) {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := s.ListTransitions(999); err == nil {
		t.Fatal("an unknown task must be ErrNotFound")
	}
}

// An existing database with tasks gains an empty history on its first open, keeps it on every
// reopen, and records the first status change after that.
func TestOpenAddsTaskTransitionsToAnExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(preRenameSchema); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM task_transitions`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("open %d: rows=%d err=%v", i, n, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Fire(5, lifecycle.Approve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTransitions(5)
	if err != nil || len(got) != 1 || got[0].Trigger != "approve" || got[0].FromStatus != "draft" || got[0].ToStatus != "queued" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestListTransitionsWithoutHistoryIsEmptyNotNil(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	got, err := s.ListTransitions(task.ID)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := s.ListTransitions(999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
}
