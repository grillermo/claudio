package store

import (
	"errors"
	"sync"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// taskIn creates a task and forces it into status (and prev for on_hold) the way tests do.
func taskIn(t *testing.T, s *Store, status, prev string) model.Task {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, task.ID, status)
	if prev != "" {
		if _, err := s.db.Exec(`UPDATE tasks SET prev_status=? WHERE id=?`, prev, task.ID); err != nil {
			t.Fatal(err)
		}
	}
	out, err := s.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFireApproveDraft(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	out, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorUser})
	if err != nil || out.Status != model.TaskStatusQueued {
		t.Fatalf("%+v, %v", out, err)
	}
}

func TestFireUnknownTrigger(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, "explode", FireOpts{}); !errors.Is(err, ErrUnknownTrigger) {
		t.Fatalf("got %v", err)
	}
}

func TestFireMissingTask(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Fire(999, lifecycle.Approve, FireOpts{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestFireRefusedChangesNothingAndCarriesPermitted(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	_, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{})
	var refused *RefusedError
	if !errors.Is(err, ErrTransitionRefused) || !errors.As(err, &refused) {
		t.Fatalf("got %v", err)
	}
	if refused.Status != "running" || refused.Trigger != lifecycle.Approve ||
		len(refused.Permitted) != 2 || refused.Permitted[0] != lifecycle.Complete || refused.Permitted[1] != lifecycle.Cancel {
		t.Fatalf("%+v", refused)
	}
	if refused.Error() != "cannot approve a running task" {
		t.Fatalf("message %q", refused.Error())
	}
	if got, _ := s.GetTask(task.ID); got.Status != "running" {
		t.Fatalf("status changed to %s", got.Status)
	}
}

func TestFireClaimWritesSideColumns(t *testing.T) {
	s, now := newStore(t)
	task := taskIn(t, s, "queued", "")
	out, err := s.Fire(task.ID, lifecycle.Claim, FireOpts{Actor: lifecycle.ActorRunner, Args: lifecycle.Args{
		Claim: lifecycle.ClaimArgs{RunnerMachine: "pc", WorktreePath: "/wt", Branch: "b", TmuxSession: "claude-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != "running" || out.RunnerMachine != "pc" || out.WorktreePath != "/wt" || out.Branch != "b" ||
		out.TmuxSession != "claude-1" || out.StartedAt == nil || !out.StartedAt.Equal(*now) {
		t.Fatalf("%+v", out)
	}
}

func TestFireCompleteAndRetryKeepSummary(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	out, _ := s.Fire(task.ID, lifecycle.Complete, FireOpts{Args: lifecycle.Args{Summary: " done it "}})
	if out.Status != "completing" || out.Summary != "done it" {
		t.Fatalf("%+v", out)
	}
	out, _ = s.Fire(task.ID, lifecycle.MergeFailed, FireOpts{Args: lifecycle.Args{Error: "conflict"}})
	if out.Status != "needs_review" || out.Error != "conflict" {
		t.Fatalf("%+v", out)
	}
	out, err := s.Fire(task.ID, lifecycle.RetryMerge, FireOpts{})
	if err != nil || out.Status != "completing" || out.Summary != "done it" || out.Error != "" {
		t.Fatalf("an empty summary keeps the stored one and leaving needs_review clears the error: %+v, %v", out, err)
	}
	out, _ = s.Fire(task.ID, lifecycle.Merged, FireOpts{})
	if out.Status != "done" || out.CompletedAt == nil {
		t.Fatalf("%+v", out)
	}
}

func TestFireCancelRunningQueuesSessionKill(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	if _, err := s.db.Exec(`UPDATE tasks SET runner_machine='pc', tmux_session='claude-9' WHERE id=?`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fire(task.ID, lifecycle.Cancel, FireOpts{Actor: lifecycle.ActorUser}); err != nil {
		t.Fatal(err)
	}
	kill, err := s.NextSessionKill("pc")
	if err != nil || kill == nil || kill.TmuxSession != "claude-9" || kill.TaskID != task.ID {
		t.Fatalf("%+v, %v", kill, err)
	}
}

func TestFireCancelDraftQueuesNoKill(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if kill, _ := s.NextSessionKill("pc"); kill != nil {
		t.Fatalf("unexpected kill %+v", kill)
	}
}

func TestFireHoldReleaseAndHeldApprove(t *testing.T) {
	s, now := newStore(t)
	task := taskIn(t, s, "draft", "")
	held, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{Args: lifecycle.Args{Lease: time.Minute}})
	if err != nil || held.Status != "on_hold" || held.PrevStatus != "draft" || !held.HoldUntil.Equal(now.Add(time.Minute)) {
		t.Fatalf("%+v, %v", held, err)
	}
	*now = now.Add(30 * time.Second)
	refreshed, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{Args: lifecycle.Args{Lease: time.Minute}})
	if err != nil || refreshed.PrevStatus != "draft" || !refreshed.HoldUntil.Equal(now.Add(time.Minute)) {
		t.Fatalf("refresh must keep prev_status and move the lease: %+v, %v", refreshed, err)
	}
	out, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{})
	if err != nil || out.Status != "queued" || out.PrevStatus != "" || out.HoldUntil != nil {
		t.Fatalf("approving a held draft ends the hold: %+v, %v", out, err)
	}
}

func TestFireReleaseOfHeldDraftQueuesOrchestratorPass(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs`); err != nil {
		t.Fatal(err)
	}
	out, err := s.Fire(task.ID, lifecycle.Release, FireOpts{Actor: lifecycle.ActorSystem})
	if err != nil || out.Status != "draft" || !out.OrchestratorNeeded {
		t.Fatalf("%+v, %v", out, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM orchestrate_jobs WHERE app='claudio'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("jobs=%d err=%v", n, err)
	}
}

func TestSetStatusOnMovedRowReturnsErrConflictAndSetsFlag(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "queued", "")
	// The row moves under the compare-and-set: the status UPDATE then matches nothing, so
	// SetStatus returns ErrConflict and records conflict=true for fire to read.
	h := &fireHooks{tx: s, before: task, trigger: lifecycle.Claim}
	if _, err := s.db.Exec(`UPDATE tasks SET status='cancelled' WHERE id=?`, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.SetStatus(nil, lifecycle.Queued, lifecycle.Running); !errors.Is(err, ErrConflict) || !h.conflict {
		t.Fatalf("got %v conflict=%v", err, h.conflict)
	}
}

func TestFireRaceExactlyOneWins(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i, trig := range []lifecycle.Trigger{lifecycle.SessionLost, lifecycle.Complete} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = s.Fire(task.ID, trig, FireOpts{})
		}()
	}
	wg.Wait()
	wins := 0
	for _, err := range results {
		switch {
		case err == nil:
			wins++
		case !errors.Is(err, ErrTransitionRefused):
			t.Fatalf("a loser gets ErrTransitionRefused, got %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("wins=%d results=%v", wins, results)
	}
}

func TestHoldOfStartedTaskStillReturnsErrTaskStarted(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	if _, err := s.HoldTask(task.ID, 0); !errors.Is(err, ErrTaskStarted) {
		t.Fatalf("got %v", err)
	}
}

func TestReleaseOfTaskNotOnHoldIsUnchanged(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	out, err := s.ReleaseTask(task.ID)
	if err != nil || out.Status != "running" {
		t.Fatalf("%+v, %v", out, err)
	}
}

func TestClaimTaskLosesToRefusedAndReturnsCurrentTask(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "queued", "")
	req := model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-1"}
	if _, err := s.ClaimTask(task.ID, req); err != nil {
		t.Fatal(err)
	}
	got, err := s.ClaimTask(task.ID, req)
	if !errors.Is(err, ErrAlreadyClaimed) || got.Status != "running" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestCompleteTaskPicksTriggerFromStatusAndRefusesTheRest(t *testing.T) {
	s, _ := newStore(t)
	running := taskIn(t, s, "running", "")
	if out, err := s.CompleteTask(running.ID, "ok"); err != nil || out.Status != "completing" {
		t.Fatalf("%+v, %v", out, err)
	}
	review := taskIn(t, s, "needs_review", "")
	if out, err := s.CompleteTask(review.ID, ""); err != nil || out.Status != "completing" {
		t.Fatalf("%+v, %v", out, err)
	}
	draft := taskIn(t, s, "draft", "")
	if _, err := s.CompleteTask(draft.ID, ""); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("completing a draft must be refused, got %v", err)
	}
}

func TestMarkMergedPicksTriggerFromStatus(t *testing.T) {
	s, _ := newStore(t)
	cases := []struct {
		from string
		req  model.MergedRequest
		want string
	}{
		{"completing", model.MergedRequest{OK: true}, "done"},
		{"completing", model.MergedRequest{Error: "conflict"}, "needs_review"},
		{"running", model.MergedRequest{Error: "session gone"}, "needs_review"},
		{"queued", model.MergedRequest{Error: "no worktree"}, "needs_review"},
	}
	for _, c := range cases {
		task := taskIn(t, s, c.from, "")
		out, err := s.MarkMerged(task.ID, c.req)
		if err != nil || out.Status != c.want || (!c.req.OK && out.Error != c.req.Error) {
			t.Fatalf("%s %+v: %+v, %v", c.from, c.req, out, err)
		}
	}
	draft := taskIn(t, s, "draft", "")
	if _, err := s.MarkMerged(draft.ID, model.MergedRequest{OK: true}); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("merging a draft must be refused, got %v", err)
	}
	done := taskIn(t, s, "done", "")
	if _, err := s.MarkMerged(done.ID, model.MergedRequest{Error: "late"}); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("a late failure on a done task must be refused, got %v", err)
	}
}
