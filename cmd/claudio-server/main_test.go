package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/store"
)

func TestMaxAgentsFromEnv(t *testing.T) {
	for _, tc := range []struct {
		env     string
		want    int
		wantErr bool
	}{
		{"", 0, false},
		{"6", 6, false},
		{" 2 ", 2, false},
		{"1", 1, false},
		{"0", 0, true},
		{"-3", 0, true},
		{"four", 0, true},
	} {
		got, err := maxAgentsFromEnv(func(k string) string {
			if k == "CLAUDIO_MAX_AGENTS" {
				return tc.env
			}
			return ""
		})
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("CLAUDIO_MAX_AGENTS=%q: got %d, %v; want %d, error %v", tc.env, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestPruneLoopRunsImmediatelyAndStops(t *testing.T) {
	calls := make(chan struct{}, 4)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		pruneEvery(time.Hour, stop, func() (int, error) { calls <- struct{}{}; return 0, nil })
		close(done)
	}()
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("prune did not run at start")
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("loop did not stop")
	}
}

func TestBackfillConflictFixesAtStartIsIdempotent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	task, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []lifecycle.Trigger{lifecycle.Approve, lifecycle.Claim, lifecycle.Complete} {
		if _, err := st.Fire(task.ID, step, store.FireOpts{Args: lifecycle.Args{Claim: lifecycle.ClaimArgs{RunnerMachine: "pc", TmuxSession: "s"}}}); err != nil {
			t.Fatal(err)
		}
	}
	// merge_failed queues the fix itself; the backfill at each start must not add another.
	if _, err := st.Fire(task.ID, lifecycle.MergeFailed, store.FireOpts{Args: lifecycle.Args{Error: "CONFLICT (content): Merge conflict in a.go"}}); err != nil {
		t.Fatal(err)
	}
	fixes, _ := st.ListTaskFixes(task.ID)
	if len(fixes) != 1 {
		t.Fatalf("fixes %+v", fixes)
	}
	backfillConflictFixes(st)
	backfillConflictFixes(st)
	if fixes, _ = st.ListTaskFixes(task.ID); len(fixes) != 1 {
		t.Fatalf("backfill duplicated the fix: %+v", fixes)
	}
}

func TestDailyPruneSweepsReviewImages(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hash := strings.Repeat("a", 64)
	if err := st.PutImage(hash, []byte("unused")); err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if n, err := pruneReviews(st)(); err != nil || n != 0 {
		t.Fatalf("prune = %d %v", n, err)
	}
	if st.HasImage(hash) {
		t.Fatal("the unused file was not swept")
	}
}
