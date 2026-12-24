package store

import (
	"fmt"
	"strings"
	"testing"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

const conflictErr = "merge conflict merging claudio/task-7 into main: Auto-merging a.go\nCONFLICT (content): Merge conflict in a.go\nAutomatic merge failed; fix conflicts and then commit the result."

func TestMergeConflictError(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{
		{conflictErr, true},
		{"merge conflict merging main into claudio/task-523: CONFLICT (content): Merge conflict in x.swift", true},
		{"Auto-merging go.sum\nCONFLICT (modify/delete): x deleted in HEAD", true},
		{"Automatic merge failed; fix conflicts and then commit the result.", true},
		{"Failed to merge submodule bot (commits don't follow merge-base)\nCONFLICT (submodule): Merge conflict in bot", true},
		{".claudio/check failed (exit status 1):\n--- FAIL: TestX", false},
		{".claudio/check failed (exit status 1):\nCONFLICT (content): in a fixture", false},
		{".claudio/check timed out after 10m0s:\n...", false},
		{"worktree has uncommitted changes:\n M a.go", false},
		{"main repo has uncommitted changes:\n M b.go", false},
		{"session lost", false},
		{"", false},
	} {
		if got := mergeConflictError(c.text); got != c.want {
			t.Errorf("mergeConflictError(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

// completingTask is a claimed task in completing, with its branch, worktree and summary.
func completingTask(t *testing.T, s *Store, title string) model.Task {
	t.Helper()
	task := taskIn(t, s, model.TaskStatusCompleting, "")
	if _, err := s.db.Exec(`UPDATE tasks SET title=?, branch=?, worktree_path=?, runner_machine='pc', summary='Did the work.' WHERE id=?`,
		title, fmt.Sprintf("claudio/task-%d", task.ID), fmt.Sprintf("/c/claudio/.worktrees/task-%d", task.ID), task.ID); err != nil {
		t.Fatal(err)
	}
	out, err := s.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mergeFailed(t *testing.T, s *Store, id int64, errText string) []model.Task {
	t.Helper()
	out, created, err := s.FireCreated(id, lifecycle.MergeFailed, FireOpts{Actor: lifecycle.ActorRunner, Args: lifecycle.Args{Error: errText}})
	if err != nil || out.Status != model.TaskStatusNeedsReview {
		t.Fatalf("merge_failed: %+v %v", out, err)
	}
	return created
}

// retry moves a needs_review task back to completing, as `claudio done` does.
func retry(t *testing.T, s *Store, id int64) {
	t.Helper()
	if _, err := s.CompleteTask(id, ""); err != nil {
		t.Fatal(err)
	}
}

func TestMergeConflictCreatesQueuedFixTask(t *testing.T) {
	s, _ := newStore(t)
	orig := completingTask(t, s, "Add widgets")
	created := mergeFailed(t, s, orig.ID, conflictErr)
	if len(created) != 1 {
		t.Fatalf("created %d tasks", len(created))
	}
	fix := created[0]
	if fix.Status != model.TaskStatusQueued || fix.App != orig.App || fix.ProjectID != nil || fix.OrchestratorNeeded {
		t.Fatalf("fix: %+v", fix)
	}
	if want := fmt.Sprintf("Fix merge conflict blocking task #%d", orig.ID); fix.Title != want {
		t.Fatalf("title %q", fix.Title)
	}
	// It does not wait on the original: that one cannot finish before the fix lands.
	if deps := waitsOn(t, s, fix.ID); len(deps) != 0 {
		t.Fatalf("deps %v", deps)
	}
	if ready, err := s.NextReadyTask(); err != nil || ready == nil || ready.ID != fix.ID {
		t.Fatalf("ready %+v %v", ready, err)
	}
	fixes, err := s.ListTaskFixes(orig.ID)
	if err != nil || len(fixes) != 1 || fixes[0].FixTaskID != fix.ID || fixes[0].Depth != 1 || fixes[0].Kind != FixKindMergeConflict {
		t.Fatalf("fixes %+v %v", fixes, err)
	}
	hist, err := s.ListTransitions(fix.ID)
	if err != nil || len(hist) != 1 || hist[0].Trigger != fixTrigger || hist[0].Actor != lifecycle.ActorSystem ||
		!strings.Contains(hist[0].Detail, fmt.Sprintf("task #%d", orig.ID)) {
		t.Fatalf("history %+v %v", hist, err)
	}
	// The original still records its error as before.
	if got, _ := s.GetTask(orig.ID); got.Error != conflictErr {
		t.Fatalf("orig error %q", got.Error)
	}
}

func TestFixPromptFollowsFixProblemLayout(t *testing.T) {
	s, _ := newStore(t)
	orig := completingTask(t, s, "Add widgets")
	long := conflictErr + strings.Repeat("x", 4000)
	fix := mergeFailed(t, s, orig.ID, long)[0]
	id := orig.ID
	p := fix.Prompt
	wantStart := fmt.Sprintf("Fix the problem in task #%d.\n\nFix a problem in task #%d \"Add widgets\" (app claudio, branch claudio/task-%d, worktree /c/claudio/.worktrees/task-%d)\n\nStatus: needs_review\n\nError:\nmerge conflict merging", id, id, id, id)
	if !strings.HasPrefix(p, wantStart) {
		t.Fatalf("prompt start:\n%s", p)
	}
	for _, want := range []string{
		"… [truncated]\n\nTask summary:\nDid the work.\n\nWhat to do:\n",
		fmt.Sprintf("Inspect the branch claudio/task-%d and its worktree /c/claudio/.worktrees/task-%d (on pc)", id, id),
		"Merge main into the branch and resolve the merge conflicts, keeping the intent of both sides.",
		"./.claudio/check",
		"commit the resolution",
		fmt.Sprintf("`claudio done %d`", id),
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt misses %q:\n%s", want, p)
		}
	}
	errSection := p[strings.Index(p, "Error:\n")+len("Error:\n") : strings.Index(p, "… [truncated]")]
	if n := len([]rune(errSection)); n != fixMaxError {
		t.Fatalf("error cut at %d runes", n)
	}
}

func TestNoFixForCheckFailuresOrOtherTriggers(t *testing.T) {
	s, _ := newStore(t)
	check := completingTask(t, s, "c")
	if got := mergeFailed(t, s, check.ID, ".claudio/check failed (exit status 1):\n--- FAIL"); len(got) != 0 {
		t.Fatalf("check failure created %+v", got)
	}
	running := taskIn(t, s, model.TaskStatusRunning, "")
	if _, created, err := s.FireCreated(running.ID, lifecycle.SessionLost, FireOpts{Args: lifecycle.Args{Error: conflictErr}}); err != nil || len(created) != 0 {
		t.Fatalf("session_lost: %+v %v", created, err)
	}
	queued := taskIn(t, s, model.TaskStatusQueued, "")
	if _, created, err := s.FireCreated(queued.ID, lifecycle.LaunchFailed, FireOpts{Args: lifecycle.Args{Error: conflictErr}}); err != nil || len(created) != 0 {
		t.Fatalf("launch_failed: %+v %v", created, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM task_fixes`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("fixes %d %v", n, err)
	}
}

func TestFixDedupeWhileOpen(t *testing.T) {
	s, _ := newStore(t)
	orig := completingTask(t, s, "o")
	first := mergeFailed(t, s, orig.ID, conflictErr)
	retry(t, s, orig.ID)
	if again := mergeFailed(t, s, orig.ID, conflictErr); len(again) != 0 {
		t.Fatalf("second fix while the first is queued: %+v", again)
	}
	// Once the first fix is cancelled, a new conflict gets a new fix.
	if _, err := s.Fire(first[0].ID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	retry(t, s, orig.ID)
	if again := mergeFailed(t, s, orig.ID, conflictErr); len(again) != 1 {
		t.Fatalf("after cancel: %+v", again)
	}
}

func TestFixDedupeHonoursAHandMadeFix(t *testing.T) {
	s, _ := newStore(t)
	orig := completingTask(t, s, "o")
	hand, err := s.CreateTask(model.CreateTaskRequest{App: "claudio",
		Prompt: fmt.Sprintf("Please fix it.\n\nFix a problem in task #%d \"o\" (app claudio)", orig.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if got := mergeFailed(t, s, orig.ID, conflictErr); len(got) != 0 {
		t.Fatalf("created despite hand-made fix %d: %+v", hand.ID, got)
	}
}

func TestFixAttemptsAreCapped(t *testing.T) {
	s, _ := newStore(t)
	orig := completingTask(t, s, "o")
	for i := 0; i < MaxFixAttempts; i++ {
		got := mergeFailed(t, s, orig.ID, conflictErr)
		if len(got) != 1 {
			t.Fatalf("attempt %d: %+v", i+1, got)
		}
		setStatus(t, s, got[0].ID, model.TaskStatusDone) // the fix ran, the conflict came back
		retry(t, s, orig.ID)
	}
	if got := mergeFailed(t, s, orig.ID, conflictErr); len(got) != 0 {
		t.Fatalf("attempt %d: %+v", MaxFixAttempts+1, got)
	}
	if fixes, _ := s.ListTaskFixes(orig.ID); len(fixes) != MaxFixAttempts {
		t.Fatalf("fixes %d", len(fixes))
	}
}

func TestFixesOfFixesStopAtMaxDepth(t *testing.T) {
	s, _ := newStore(t)
	orig := completingTask(t, s, "o")
	cur := orig
	for depth := 1; depth <= MaxFixDepth; depth++ {
		got := mergeFailed(t, s, cur.ID, conflictErr)
		if len(got) != 1 {
			t.Fatalf("depth %d: %+v", depth, got)
		}
		// The fix task's own branch then fails to merge on a conflict.
		setStatus(t, s, got[0].ID, model.TaskStatusCompleting)
		cur = got[0]
	}
	if got := mergeFailed(t, s, cur.ID, conflictErr); len(got) != 0 {
		t.Fatalf("depth %d: %+v", MaxFixDepth+1, got)
	}
}

func TestBackfillConflictFixesIsIdempotent(t *testing.T) {
	s, _ := newStore(t)
	// A task stuck before the solver existed: needs_review, conflict error, no fix, no history.
	stuck := taskIn(t, s, model.TaskStatusNeedsReview, "")
	if _, err := s.db.Exec(`UPDATE tasks SET error=? WHERE id=?`, conflictErr, stuck.ID); err != nil {
		t.Fatal(err)
	}
	checkFail := taskIn(t, s, model.TaskStatusNeedsReview, "")
	if _, err := s.db.Exec(`UPDATE tasks SET error='.claudio/check failed (exit status 1):' WHERE id=?`, checkFail.ID); err != nil {
		t.Fatal(err)
	}
	// A session_lost whose error happens to read like a conflict is not one.
	lost := taskIn(t, s, model.TaskStatusRunning, "")
	if _, err := s.Fire(lost.ID, lifecycle.SessionLost, FireOpts{Args: lifecycle.Args{Error: conflictErr}}); err != nil {
		t.Fatal(err)
	}

	res, err := s.BackfillConflictFixes()
	if err != nil || len(res) != 1 || res[0].TaskID != stuck.ID || res[0].Fix == nil || res[0].Fix.Status != model.TaskStatusQueued {
		t.Fatalf("first: %+v %v", res, err)
	}
	if !strings.HasPrefix(res[0].Fix.Prompt, fmt.Sprintf("Fix the problem in task #%d.", stuck.ID)) {
		t.Fatalf("prompt %q", res[0].Fix.Prompt)
	}
	// A second start creates nothing, even after the fix finished.
	setStatus(t, s, res[0].Fix.ID, model.TaskStatusDone)
	res, err = s.BackfillConflictFixes()
	if err != nil || len(res) != 1 || res[0].Fix != nil || res[0].Skipped == "" {
		t.Fatalf("second: %+v %v", res, err)
	}
	if fixes, _ := s.ListTaskFixes(stuck.ID); len(fixes) != 1 {
		t.Fatalf("fixes %+v", fixes)
	}
}

func TestFixSchemaMigrationIsIdempotent(t *testing.T) {
	s, _ := newStore(t)
	for i := 0; i < 2; i++ {
		if err := s.migrateTasks(); err != nil {
			t.Fatal(err)
		}
	}
}
