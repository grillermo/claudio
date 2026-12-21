# M8 Plan 9: Runner Test Gate and Stuck-Session Detection Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `claudio-runner` runs an app's own tests before it merges a task into `main`, and notices task sessions that died or went quiet instead of holding their slot forever.

**Architecture:** An app opts in to the gate with an executable `.claudio/check`. Before merging, the runner merges `main` into the task branch inside the task's worktree and runs that file there; a failure becomes `needs_review` with the end of the output. Separately, a goroutine started by `Runner.Run` asks tmux about every running task on a timer and flags the ones whose session is gone or idle. Both report through the existing `POST /api/tasks/{id}/merged` with `ok:false`, so the server, the store and the API don't change.

**Tech Stack:** Go 1.27 standard library, git, tmux 3.x, bash.

**Spec:** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`, gap 4, the last two bullets. The skill edits in that gap are plan 10.

---

## Rules for the executor

- **Files you may touch:** only the ones in the table below. Don't touch `handleOrchestrate`, `orchestrator.go` or `client.go` (plans 4 and 5), `internal/store` or `internal/api` (plans 3, 5 and 7), or the M8 list in `docs/ROADMAP.md` (other tasks add lines there in parallel).
- **When this takes effect:** the running `claudio-runner` is the old binary until M8's deploy task restarts it. Don't restart it and don't run `./activate`.
- **Code in this plan was run.** All of it was applied to a scratch clone of `8eeed71` on the PC: `go vet`, `go test -race ./...`, 15 repeats of the runner package, and `.claudio/check` itself all pass. If `main` has moved and a diff doesn't apply, make the same change by hand.
- **Diffs:** save a `diff` block to a file and run `git apply <file>` from the repo root, or make the edit by hand.

## The gate's contract: `.claudio/check`

| | |
|---|---|
| What | An executable file at `.claudio/check` in the app's repo, committed. Any language with a shebang. |
| When | After `complete_task`, before the merge, once the worktree and the main checkout are known to be clean. |
| Where | Working directory is the task's worktree, on the task branch, with `main` already merged in. So it tests what `main` is about to become. |
| Pass | Exit 0. The branch is merged with `--no-ff`, and the worktree, branch and tmux session are removed, as today. |
| Fail | Any other exit, not being executable, or running past `-check-timeout` (its whole process group is killed). `main` is untouched, the task goes to `needs_review` with the last 4000 bytes of output, its slot is freed, and its session and worktree are kept. Fix, commit, and call `complete_task` again to retry. |
| Absent | From both `main` and the task branch: merges exactly as today. |
| Added by the task | It gates that same task. |
| Deleted by the task | `needs_review`, so a task can't switch its own gate off. |
| `main` conflicts with the branch | `needs_review`, merge aborted, worktree kept clean. |
| `main` moves during the check | Merged in and checked again, up to 3 runs, then `needs_review`. |

## The reaper's rules

Every `-reap-interval`, for each task the server lists as `running` on this machine:

1. **Gone:** tmux has no such session. Flag it.
2. **Idle:** no input or output for `-idle-timeout`. Flag it, unless the task is `waiting_for_answer`: a session blocked on an inbox question may wait as long as the user takes.
3. **tmux can't be asked** (binary missing, killed, unexpected output): flag nothing, log it, try again next time.
4. **Just completed:** the task list is read again right before flagging, so a `complete_task` that landed meanwhile isn't overwritten.

Flagging means `needs_review` with the reason, and freeing the slot. The session is never killed: an idle one can still be read or continued, and `complete_task` works from `needs_review`.

**Activity is not `#{session_activity}` alone.** The spec's scope suggested that variable, but tmux only updates it for a client's input. Task sessions are detached, so theirs stays at the start time however busy they are, and every task older than the timeout would be flagged. Measured with tmux 3.7c on a detached session printing once a second for 5 s: `session_activity` stayed at 1797884108 while `window_activity` reached 1797884113. So the reaper takes the newest of `session_activity` and every window's `window_activity`.

**A Claude that exits with an error** leaves its pane open ("press any key to close", from `clauto`), so it is caught as idle, not as gone.

## Flags

| Flag | Default | Meaning |
|---|---|---|
| `-check-timeout` | `10m` | Limit for one run of `.claudio/check`. |
| `-reap-interval` | `5m` | How often to look for stuck sessions. `0` turns the reaper off. |
| `-idle-timeout` | `45m` | How long a session may be idle. `0` flags only sessions that are gone. |

## Known limits

- **The check runs in the runner's loop**, so no other merge, orchestrator pass or launch starts until it ends. Merges have to be serial anyway, and claudio's own check takes about 17 s with cold build directories. The reaper keeps running meanwhile.
- **The re-read in rule 4 narrows the race, it doesn't close it.** One HTTP round trip is left. If `complete_task` lands inside it, the task shows `needs_review` with its summary intact, and completing it again merges it. Closing it needs a conditional update in `internal/store/tasks.go`, which this plan doesn't own.
- **A task cancelled or deleted while running** still holds its local slot until the runner restarts, as today. Plan 5 moves the count to the server.

## File structure

| File | Change | Responsibility |
|---|---|---|
| `internal/runner/check.go` | create | Find and run `.claudio/check`; decide whether a branch may merge |
| `internal/runner/check_test.go` | create | The gate, on real temporary git repos |
| `internal/runner/git.go` | modify | `MergeAndCleanup` calls the gate |
| `internal/runner/git_test.go` | modify | New argument in three calls |
| `internal/runner/reaper.go` | create | Find stuck sessions, flag them, free their slots |
| `internal/runner/reaper_test.go` | create | The reaper, with fake tmux scripts |
| `internal/runner/runner.go` | modify | Three fields, one argument in `handleMerge`, start the reaper in `Run` |
| `internal/runner/runner_test.go` | modify | Failing check, then a fix, through `Runner.Step` |
| `cmd/claudio-runner/main.go` | modify | Three flags |
| `.claudio/check` | create | claudio's own gate |
| `docs/ROADMAP.md` | modify | Two lines in the M6 section |

---

### Task 1: Run `.claudio/check` before merging

**Files:**
- Create: `internal/runner/check.go`, `internal/runner/check_test.go`
- Modify: `internal/runner/git.go` (`MergeAndCleanup`), `internal/runner/git_test.go`, `internal/runner/runner.go` (`Runner`, `handleMerge`), `internal/runner/runner_test.go`

- [ ] **Step 1: Write the failing gate tests**

Create `internal/runner/check_test.go`:

```go
package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// commitFile writes, stages and commits one file, executable if it is the check.
func commitFile(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	mode := os.FileMode(0644)
	if name == checkPath {
		mode = 0755
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", name)
	runGit(t, dir, "commit", "-m", "add "+name)
}

// gatedWorktree returns a repo whose main has the given check, and a task worktree with one commit.
func gatedWorktree(t *testing.T, check string) (repo, wtPath, branch string) {
	t.Helper()
	repo = initTestRepo(t)
	commitFile(t, repo, checkPath, check)
	wtPath, branch, err := PrepareWorktree(context.Background(), repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	commitFile(t, wtPath, "feature.txt", "v1\n")
	return repo, wtPath, branch
}

// wantUnmerged checks that err mentions want, main lacks the feature, and the worktree survives clean.
func wantUnmerged(t *testing.T, err error, want, repo, wtPath string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want an error with %q, got %v", want, err)
	}
	if _, statErr := os.Stat(filepath.Join(repo, "feature.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("feature.txt must not reach main, stat err=%v", statErr)
	}
	if status := runGit(t, wtPath, "status", "--porcelain"); status != "" {
		t.Fatalf("worktree must be kept clean, got %q", status)
	}
}

func TestCheckRunsOnTheMergedTreeThenMerges(t *testing.T) {
	// Passes only in the worktree root, with both main's later commit and the task's commit there.
	repo, wtPath, branch := gatedWorktree(t, "#!/bin/sh\ntest -f main.txt && test -f feature.txt && touch litter\n")
	commitFile(t, repo, "main.txt", "later work on main\n")

	if err := MergeAndCleanup(context.Background(), repo, wtPath, branch, time.Minute); err != nil {
		t.Fatalf("MergeAndCleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "feature.txt")); err != nil {
		t.Fatalf("merged file missing on main: %v", err)
	}
	if subject := runGit(t, repo, "log", "-1", "--format=%s"); subject != "Merge branch 'claudio/task-7'" {
		t.Fatalf("main should end in the task's merge commit, got %q", subject)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("worktree should be removed despite the check's litter, stat err=%v", err)
	}
	if out := runGit(t, repo, "branch", "--list", branch); out != "" {
		t.Fatalf("task branch should be deleted, got %q", out)
	}
}

func TestFailingCheckBlocksTheMergeWithTheOutputTail(t *testing.T) {
	repo, wtPath, branch := gatedWorktree(t, "#!/bin/sh\necho FIRST\nseq 1 5000\necho 'FAIL: TestThing' >&2\nexit 3\n")
	err := MergeAndCleanup(context.Background(), repo, wtPath, branch, time.Minute)
	wantUnmerged(t, err, ".claudio/check failed (exit status 3)", repo, wtPath)
	if !strings.HasSuffix(err.Error(), "FAIL: TestThing") {
		t.Fatalf("want the end of the output, got %q", err)
	}
	if strings.Contains(err.Error(), "FIRST") || len(err.Error()) > checkTailBytes+200 {
		t.Fatalf("output should be cut to its tail, got %d bytes", len(err.Error()))
	}
}

func TestCheckTimeoutKillsItsChildren(t *testing.T) {
	// The background sleep holds the output pipe, so only a process-group kill returns promptly.
	repo, wtPath, branch := gatedWorktree(t, "#!/bin/sh\necho started\nsleep 60 &\nwait\n")
	start := time.Now()
	err := MergeAndCleanup(context.Background(), repo, wtPath, branch, 300*time.Millisecond)
	wantUnmerged(t, err, ".claudio/check timed out after 300ms", repo, wtPath)
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("timeout took %s; a child kept running", took)
	}
}

func TestCheckConflictWithMainKeepsTheWorktree(t *testing.T) {
	repo, wtPath, branch := gatedWorktree(t, "#!/bin/sh\nexit 0\n")
	commitFile(t, wtPath, "README.md", "task change\n")
	commitFile(t, repo, "README.md", "main change\n")
	err := MergeAndCleanup(context.Background(), repo, wtPath, branch, time.Minute)
	wantUnmerged(t, err, "merge conflict merging main into claudio/task-7", repo, wtPath)
}

func TestCheckRunsAgainWhenMainMoves(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	// The first run commits to main, as git-sync or a person could while the check runs.
	repo, wtPath, branch := gatedWorktree(t, `#!/bin/sh
echo run >> "`+runs+`"
[ "$(wc -l < "`+runs+`")" -gt 1 ] && exit 0
cd ../.. && git commit --allow-empty -m "main moved"
`)
	if err := MergeAndCleanup(context.Background(), repo, wtPath, branch, time.Minute); err != nil {
		t.Fatalf("MergeAndCleanup: %v", err)
	}
	if b, _ := os.ReadFile(runs); strings.Count(string(b), "run") != 2 {
		t.Fatalf("want 2 runs, got %q", b)
	}
}

func TestTaskCannotDeleteTheCheck(t *testing.T) {
	repo, wtPath, branch := gatedWorktree(t, "#!/bin/sh\nexit 1\n")
	runGit(t, wtPath, "rm", checkPath)
	runGit(t, wtPath, "commit", "-m", "drop the check")
	err := MergeAndCleanup(context.Background(), repo, wtPath, branch, time.Minute)
	wantUnmerged(t, err, "deletes .claudio/check", repo, wtPath)
}
```

- [ ] **Step 2: Pass the timeout in the existing merge tests**

`MergeAndCleanup` gains a `checkTimeout` argument. Apply to `internal/runner/git_test.go`:

```diff
diff --git a/internal/runner/git_test.go b/internal/runner/git_test.go
index fe41f8f..13e8134 100644
--- a/internal/runner/git_test.go
+++ b/internal/runner/git_test.go
@@ -7,6 +7,7 @@ import (
 	"path/filepath"
 	"strings"
 	"testing"
+	"time"
 )
 
 func initTestRepo(t *testing.T) string {
@@ -48,7 +49,7 @@ func TestPrepareWorktreeAndCleanMerge(t *testing.T) {
 	runGit(t, wtPath, "add", "feature.txt")
 	runGit(t, wtPath, "commit", "-m", "add feature")
 
-	if err := MergeAndCleanup(ctx, repo, wtPath, branch); err != nil {
+	if err := MergeAndCleanup(ctx, repo, wtPath, branch, time.Minute); err != nil {
 		t.Fatalf("MergeAndCleanup: %v", err)
 	}
 	if _, err := os.Stat(filepath.Join(repo, "feature.txt")); err != nil {
@@ -67,7 +68,7 @@ func TestMergeRejectsDirtyWorktree(t *testing.T) {
 		t.Fatal(err)
 	}
 	os.WriteFile(filepath.Join(wtPath, "uncommitted.txt"), []byte("wip"), 0644)
-	err = MergeAndCleanup(ctx, repo, wtPath, branch)
+	err = MergeAndCleanup(ctx, repo, wtPath, branch, time.Minute)
 	if err == nil || !strings.Contains(err.Error(), "uncommitted") {
 		t.Fatalf("want dirty worktree error, got %v", err)
 	}
@@ -91,7 +92,7 @@ func TestMergeAbortsOnConflictAndPreservesWorktree(t *testing.T) {
 	runGit(t, repo, "add", "README.md")
 	runGit(t, repo, "commit", "-m", "main edit")
 
-	err = MergeAndCleanup(ctx, repo, wtPath, branch)
+	err = MergeAndCleanup(ctx, repo, wtPath, branch, time.Minute)
 	if err == nil || !strings.Contains(err.Error(), "merge conflict") {
 		t.Fatalf("want merge conflict error, got %v", err)
 	}
```

- [ ] **Step 3: Write the failing end-to-end test**

Append to `internal/runner/runner_test.go` (its imports already cover it):

```go
func TestFailingCheckFlagsNeedsReviewAndAFixMerges(t *testing.T) {
	st, ts := newTestAPI(t)
	repo, wtPath, branch := gatedWorktree(t, "#!/bin/sh\ngrep -q fixed feature.txt || { echo 'FAIL: TestThing'; exit 1; }\n")
	task, _ := st.CreateTask(model.CreateTaskRequest{App: filepath.Base(repo), Title: "Work", Prompt: "do work"})
	st.ApplySuggestions(task.App, model.SuggestionsRequest{}) // clears orchestrator_needed
	q := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q})
	st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: wtPath, Branch: branch, TmuxSession: "claude-work"})

	binDir := t.TempDir()
	tmuxLog := filepath.Join(binDir, "log")
	fakeTmux := filepath.Join(binDir, "tmux")
	os.WriteFile(fakeTmux, []byte("#!/bin/sh\necho \"$@\" >> '"+tmuxLog+"'\n"), 0755)
	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		AppsDir:      filepath.Dir(repo),
		Machine:      "pc",
		TmuxBin:      fakeTmux,
		PollTimeoutS: 1,
		active:       map[int64]string{task.ID: "claude-work"},
	}

	st.CompleteTask(task.ID, "finished")
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step (failing check): %v", err)
	}
	got, _ := st.GetTask(task.ID)
	if got.Status != model.TaskStatusNeedsReview || !strings.Contains(got.Error, "FAIL: TestThing") {
		t.Fatalf("want needs_review with the check's output, got %s %q", got.Status, got.Error)
	}
	if r.ActiveSlots() != 0 {
		t.Fatalf("want the slot freed, got %d", r.ActiveSlots())
	}
	if b, _ := os.ReadFile(tmuxLog); len(b) != 0 {
		t.Fatalf("the session must stay open for a fix, tmux got %q", b)
	}

	commitFile(t, wtPath, "feature.txt", "fixed\n")
	st.CompleteTask(task.ID, "fixed it")
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step (fixed): %v", err)
	}
	got, _ = st.GetTask(task.ID)
	if got.Status != model.TaskStatusDone || got.Error != "" {
		t.Fatalf("want done, got %s %q", got.Status, got.Error)
	}
}
```

- [ ] **Step 4: Run the tests and see them fail**

Run: `go test ./internal/runner/`
Expected: a build failure that includes `undefined: checkPath` and `too many arguments in call to MergeAndCleanup`.

- [ ] **Step 5: Write the gate**

Create `internal/runner/check.go`:

```go
package runner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// checkPath is the app's pre-merge test gate, relative to the repo root. See runCheck.
const checkPath = ".claudio/check"

const (
	defaultCheckTimeout = 10 * time.Minute
	maxCheckRuns        = 3    // reruns when main moves while the check runs
	checkTailBytes      = 4000 // how much check output a failure reports
)

func hasCheck(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, checkPath))
	return err == nil
}

// gateBranch merges main into the task branch and runs the app's check on the result, in the
// task worktree. It returns false, nil when the app has no check, and true, nil when the check
// passed on a branch that contains the current main. Any error means "do not merge".
func gateBranch(ctx context.Context, repoDir, worktreePath, branch string, timeout time.Duration) (bool, error) {
	if worktreePath == "" || (!hasCheck(repoDir) && !hasCheck(worktreePath)) {
		return false, nil
	}
	cur, err := gitCmd(ctx, worktreePath, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return false, fmt.Errorf("check worktree branch: %v (%s)", err, strings.TrimSpace(cur))
	}
	if strings.TrimSpace(cur) != branch {
		return false, fmt.Errorf("worktree is on %s, not %s", strings.TrimSpace(cur), branch)
	}
	for range maxCheckRuns {
		if out, err := gitCmd(ctx, worktreePath, "merge", "--no-edit", "main"); err != nil {
			_, _ = gitCmd(ctx, worktreePath, "merge", "--abort")
			return false, fmt.Errorf("merge conflict merging main into %s: %s", branch, strings.TrimSpace(out))
		}
		if !hasCheck(worktreePath) {
			return false, fmt.Errorf("%s deletes %s; merge it by hand if that is intended", branch, checkPath)
		}
		if err := runCheck(ctx, worktreePath, timeout); err != nil {
			return false, err
		}
		if _, err := gitCmd(ctx, repoDir, "merge-base", "--is-ancestor", "main", branch); err == nil {
			return true, nil
		}
	}
	return false, fmt.Errorf("main moved during each of %d runs of %s", maxCheckRuns, checkPath)
}

// runCheck runs <worktree>/.claudio/check with the worktree as its working directory.
// Exit 0 passes. Anything else, or running past timeout, fails with the output's tail.
func runCheck(ctx context.Context, worktreePath string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = defaultCheckTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(worktreePath, checkPath))
	cmd.Dir = worktreePath
	// Its own process group, so a timeout also kills the test binaries it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second

	start := time.Now()
	out, err := cmd.CombinedOutput()
	log.Printf("%s in %s: err=%v after %s", checkPath, worktreePath, err, time.Since(start).Round(time.Second))
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("%s timed out after %s:\n%s", checkPath, timeout, tail(out, checkTailBytes))
	case errors.Is(err, exec.ErrWaitDelay):
		return nil // exited 0, but left a background process holding its output open
	case err != nil:
		return fmt.Errorf("%s failed (%v):\n%s", checkPath, err, tail(out, checkTailBytes))
	}
	return nil
}

// tail returns at most the last n bytes of out, trimmed and valid UTF-8.
func tail(out []byte, n int) string {
	s := strings.TrimSpace(string(out))
	if len(s) > n {
		s = "..." + s[len(s)-n:]
	}
	return strings.ToValidUTF8(s, "")
}
```

- [ ] **Step 6: Call it from `MergeAndCleanup`**

The checks on the main checkout move into `checkoutCleanMain`, because they run again after the check. Apply to `internal/runner/git.go`:

```diff
diff --git a/internal/runner/git.go b/internal/runner/git.go
index 4ba594a..f702e05 100644
--- a/internal/runner/git.go
+++ b/internal/runner/git.go
@@ -7,6 +7,7 @@ import (
 	"os/exec"
 	"path/filepath"
 	"strings"
+	"time"
 )
 
 // PrepareWorktree creates `<repoDir>/.worktrees/task-<id>` on branch `claudio/task-<id>`
@@ -46,10 +47,11 @@ func PrepareWorktree(ctx context.Context, repoDir string, taskID int64) (worktre
 	return worktreePath, branch, nil
 }
 
-// MergeAndCleanup verifies the worktree is clean, merges branch into main,
-// and removes the worktree and branch on success. On conflict, it aborts the merge
-// and preserves the worktree and branch for manual review.
-func MergeAndCleanup(ctx context.Context, repoDir, worktreePath, branch string) error {
+// MergeAndCleanup verifies the worktree is clean, runs the app's .claudio/check if it has one
+// (see gateBranch), merges branch into main, and removes the worktree and branch on success.
+// On a conflict or a failing check, main is untouched and the worktree and branch are kept
+// for manual review.
+func MergeAndCleanup(ctx context.Context, repoDir, worktreePath, branch string, checkTimeout time.Duration) error {
 	if worktreePath != "" {
 		status, err := gitCmd(ctx, worktreePath, "status", "--porcelain")
 		if err != nil {
@@ -59,24 +61,31 @@ func MergeAndCleanup(ctx context.Context, repoDir, worktreePath, branch string)
 			return fmt.Errorf("worktree has uncommitted changes:\n%s", strings.TrimSpace(status))
 		}
 	}
-	mainStatus, err := gitCmd(ctx, repoDir, "status", "--porcelain")
+	if err := checkoutCleanMain(ctx, repoDir); err != nil {
+		return err
+	}
+	gated, err := gateBranch(ctx, repoDir, worktreePath, branch, checkTimeout)
 	if err != nil {
-		return fmt.Errorf("check main status: %v (%s)", err, strings.TrimSpace(mainStatus))
+		return err
 	}
-	if strings.TrimSpace(mainStatus) != "" {
-		return fmt.Errorf("main repo has uncommitted changes:\n%s", strings.TrimSpace(mainStatus))
-	}
-	if cur, err := gitCmd(ctx, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && strings.TrimSpace(cur) != "main" {
-		if out, err := gitCmd(ctx, repoDir, "checkout", "main"); err != nil {
-			return fmt.Errorf("checkout main: %v (%s)", err, strings.TrimSpace(out))
+	mergeArgs := []string{"merge", "--no-edit"}
+	removeArgs := []string{"worktree", "remove"}
+	if gated {
+		// The check can take minutes, and the main checkout may have changed meanwhile.
+		if err := checkoutCleanMain(ctx, repoDir); err != nil {
+			return err
 		}
+		// The branch now contains main, so keep a merge commit instead of fast-forwarding.
+		mergeArgs = append(mergeArgs, "--no-ff")
+		// The worktree was clean before the check, so whatever is there now is the check's litter.
+		removeArgs = append(removeArgs, "--force")
 	}
-	if out, err := gitCmd(ctx, repoDir, "merge", "--no-edit", branch); err != nil {
+	if out, err := gitCmd(ctx, repoDir, append(mergeArgs, branch)...); err != nil {
 		_, _ = gitCmd(ctx, repoDir, "merge", "--abort")
 		return fmt.Errorf("merge conflict merging %s into main: %s", branch, strings.TrimSpace(out))
 	}
 	if worktreePath != "" {
-		_, _ = gitCmd(ctx, repoDir, "worktree", "remove", worktreePath)
+		_, _ = gitCmd(ctx, repoDir, append(removeArgs, worktreePath)...)
 	}
 	if branch != "" {
 		_, _ = gitCmd(ctx, repoDir, "branch", "-d", branch)
@@ -84,6 +93,23 @@ func MergeAndCleanup(ctx context.Context, repoDir, worktreePath, branch string)
 	return nil
 }
 
+// checkoutCleanMain fails if repoDir has uncommitted changes, and switches it to main if needed.
+func checkoutCleanMain(ctx context.Context, repoDir string) error {
+	status, err := gitCmd(ctx, repoDir, "status", "--porcelain")
+	if err != nil {
+		return fmt.Errorf("check main status: %v (%s)", err, strings.TrimSpace(status))
+	}
+	if strings.TrimSpace(status) != "" {
+		return fmt.Errorf("main repo has uncommitted changes:\n%s", strings.TrimSpace(status))
+	}
+	if cur, err := gitCmd(ctx, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && strings.TrimSpace(cur) != "main" {
+		if out, err := gitCmd(ctx, repoDir, "checkout", "main"); err != nil {
+			return fmt.Errorf("checkout main: %v (%s)", err, strings.TrimSpace(out))
+		}
+	}
+	return nil
+}
+
 func isRailsSQLite(repoDir string) bool {
 	if _, err := os.Stat(filepath.Join(repoDir, "Gemfile")); err != nil {
 		return false
```

- [ ] **Step 7: Pass the timeout from the runner**

Apply to `internal/runner/runner.go`:

```diff
diff --git a/internal/runner/runner.go b/internal/runner/runner.go
index e6426bd..168af3a 100644
--- a/internal/runner/runner.go
+++ b/internal/runner/runner.go
@@ -25,6 +25,7 @@ type Runner struct {
 	ClautonBin   string
 	TmuxBin      string
 	PollTimeoutS int
+	CheckTimeout time.Duration // limit for an app's .claudio/check; <= 0 means defaultCheckTimeout
 
 	mu     sync.Mutex
 	active map[int64]string // taskID -> tmux_session
@@ -183,7 +184,7 @@ func (r *Runner) handleRun(ctx context.Context, task model.Task, upTasks []model
 
 func (r *Runner) handleMerge(ctx context.Context, task model.Task) error {
 	repoDir := filepath.Join(r.AppsDir, task.App)
-	err := MergeAndCleanup(ctx, repoDir, task.WorktreePath, task.Branch)
+	err := MergeAndCleanup(ctx, repoDir, task.WorktreePath, task.Branch, r.CheckTimeout)
 	if err != nil {
 		_, merr := r.Client.MarkMerged(ctx, task.ID, model.MergedRequest{OK: false, Error: err.Error()})
 		r.freeSlot(task.ID)
```

- [ ] **Step 8: Run the tests and see them pass**

Run: `gofmt -l internal cmd; go vet ./... && go test -race -count=1 ./internal/runner/`
Expected: nothing from `gofmt`, then `ok  	claudio/internal/runner`.

- [ ] **Step 9: Commit**

```bash
git add internal/runner/check.go internal/runner/check_test.go internal/runner/git.go internal/runner/git_test.go internal/runner/runner.go internal/runner/runner_test.go
git commit -m "Run an app's .claudio/check before merging a task

\"Leave main green\" was only an instruction in the prompt. The runner now
merges main into the task branch, runs the check on the result, and leaves
the task in needs_review with the output's tail when it fails. Apps without
the file merge as before.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Flag sessions that died or went idle

**Files:**
- Create: `internal/runner/reaper.go`, `internal/runner/reaper_test.go`
- Modify: `internal/runner/runner.go` (`Runner`, `Run`)

- [ ] **Step 1: Write the failing tests**

Create `internal/runner/reaper_test.go`:

```go
package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

// runningTask creates a task on machine "pc" that is running in the given tmux session.
func runningTask(t *testing.T, st *store.Store, session string) model.Task {
	t.Helper()
	task, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Title: session, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	q := model.TaskStatusQueued
	if _, err := st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q}); err != nil {
		t.Fatal(err)
	}
	task, err = st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: session})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// fakeActivityTmux answers list-windows with the given lines per session, and exits 1 for others.
func fakeActivityTmux(t *testing.T, sessions map[string]string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("#!/bin/sh\n[ \"$1\" = list-windows ] || exit 2\ncase \"$3\" in\n")
	for name, lines := range sessions {
		fmt.Fprintf(&b, "'=%s') echo '%s' ;;\n", name, lines)
	}
	b.WriteString("*) echo \"can't find session: $3\" >&2; exit 1 ;;\nesac\n")
	path := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(path, []byte(b.String()), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReapFlagsGoneAndIdleSessions(t *testing.T) {
	st, ts := newTestAPI(t)
	busy := runningTask(t, st, "claude-busy")
	idle := runningTask(t, st, "claude-idle")
	gone := runningTask(t, st, "claude-gone")
	asking := runningTask(t, st, "claude-asking")
	if _, _, err := st.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/demo"},
		TaskID:    &asking.ID,
		Questions: []model.QuestionInput{{Question: "A or B?", Header: "Pick", Options: []model.Option{{Label: "A"}, {Label: "B"}}}},
	}); err != nil {
		t.Fatal(err)
	}

	now, old := time.Now().Unix(), time.Now().Add(-2*time.Hour).Unix()
	r := &Runner{
		Client:      NewClient(ts.URL, ts.Client()),
		Machine:     "pc",
		IdleTimeout: time.Hour,
		TmuxBin: fakeActivityTmux(t, map[string]string{
			// Detached: session_activity is stuck at the start; one of two windows had output just now.
			"claude-busy":   fmt.Sprintf("%d %d\n%d %d", old, old, old, now),
			"claude-idle":   fmt.Sprintf("%d %d", old, old),
			"claude-asking": fmt.Sprintf("%d %d", old, old),
		}),
		active: map[int64]string{busy.ID: "claude-busy", idle.ID: "claude-idle", gone.ID: "claude-gone", asking.ID: "claude-asking"},
	}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}

	for _, tc := range []struct {
		task              model.Task
		status, errSubstr string
	}{
		{busy, model.TaskStatusRunning, ""},
		{asking, model.TaskStatusRunning, ""},
		{idle, model.TaskStatusNeedsReview, "idle for 2h0m0s"},
		{gone, model.TaskStatusNeedsReview, "ended without calling complete_task"},
	} {
		got, _ := st.GetTask(tc.task.ID)
		if got.Status != tc.status || !strings.Contains(got.Error, tc.errSubstr) {
			t.Errorf("%s: want %s %q, got %s %q", tc.task.Title, tc.status, tc.errSubstr, got.Status, got.Error)
		}
	}
	if r.ActiveSlots() != 2 {
		t.Fatalf("want the idle and gone slots freed (2 left), got %d", r.ActiveSlots())
	}
}

func TestReapIdleTimeoutZeroOnlyFlagsGoneSessions(t *testing.T) {
	st, ts := newTestAPI(t)
	idle := runningTask(t, st, "claude-idle")
	gone := runningTask(t, st, "claude-gone")
	r := &Runner{
		Client:  NewClient(ts.URL, ts.Client()),
		Machine: "pc",
		TmuxBin: fakeActivityTmux(t, map[string]string{"claude-idle": "1000 1000"}),
	}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}
	if got, _ := st.GetTask(idle.ID); got.Status != model.TaskStatusRunning {
		t.Fatalf("idle check is off, want running, got %s", got.Status)
	}
	if got, _ := st.GetTask(gone.ID); got.Status != model.TaskStatusNeedsReview {
		t.Fatalf("want needs_review, got %s", got.Status)
	}
}

func TestReapFlagsNothingWhenTmuxCannotBeAsked(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "claude-work")
	r := &Runner{
		Client:      NewClient(ts.URL, ts.Client()),
		Machine:     "pc",
		IdleTimeout: time.Hour,
		TmuxBin:     filepath.Join(t.TempDir(), "missing-tmux"),
	}
	if err := r.Reap(context.Background()); err == nil {
		t.Fatal("want an error when tmux cannot run")
	}
	if got, _ := st.GetTask(task.ID); got.Status != model.TaskStatusRunning {
		t.Fatalf("want running, got %s", got.Status)
	}
}

func TestReapLeavesATaskThatJustCompleted(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "claude-work")
	// The fake tmux completes the task over HTTP, then reports the session gone: complete_task
	// landing between the reaper's list and its flag.
	fakeTmux := filepath.Join(t.TempDir(), "tmux")
	script := fmt.Sprintf("#!/bin/sh\ncurl -sf -X POST -d '{}' '%s/api/tasks/%d/complete' >/dev/null || exit 2\nexit 1\n", ts.URL, task.ID)
	os.WriteFile(fakeTmux, []byte(script), 0755)
	r := &Runner{Client: NewClient(ts.URL, ts.Client()), Machine: "pc", TmuxBin: fakeTmux}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}
	if got, _ := st.GetTask(task.ID); got.Status != model.TaskStatusCompleting {
		t.Fatalf("want completing, got %s", got.Status)
	}
}

func TestRunStartsTheReaper(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "claude-work")
	// Alive for Reconcile (has-session), gone for the reaper (list-windows).
	fakeTmux := filepath.Join(t.TempDir(), "tmux")
	os.WriteFile(fakeTmux, []byte("#!/bin/sh\n[ \"$1\" = has-session ]\n"), 0755)
	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		Machine:      "pc",
		TmuxBin:      fakeTmux,
		PollTimeoutS: 1,
		ReapInterval: 20 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if got, _ := st.GetTask(task.ID); got.Status == model.TaskStatusNeedsReview {
			return
		}
	}
	t.Fatal("the reaper never flagged the gone session")
}
```

- [ ] **Step 2: Run the tests and see them fail**

Run: `go test ./internal/runner/`
Expected: a build failure that includes `unknown field IdleTimeout in struct literal` and `r.Reap undefined`.

- [ ] **Step 3: Write the reaper**

Create `internal/runner/reaper.go`:

```go
package runner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
)

// reapLoop calls Reap every ReapInterval until ctx is cancelled.
func (r *Runner) reapLoop(ctx context.Context) {
	tick := time.NewTicker(r.ReapInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := r.Reap(ctx); err != nil {
				log.Printf("reaper: %v", err)
			}
		}
	}
}

// Reap flags needs_review, and frees the slot of, every running task on this machine whose tmux
// session is gone or has been idle for IdleTimeout. It never kills a session: an idle one stays
// open to be read or continued, and complete_task still works from needs_review.
func (r *Runner) Reap(ctx context.Context) error {
	r.init()
	tasks, err := r.Client.ListRunningTasks(ctx, r.Machine)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		reason, err := r.stuckReason(ctx, t)
		if err != nil {
			return err
		}
		if reason == "" {
			continue
		}
		// complete_task may have landed since the list. MarkMerged would overwrite that
		// status and lose the merge, so look again right before flagging.
		running, err := r.stillRunning(ctx, t.ID)
		if err != nil {
			return err
		}
		if !running {
			continue
		}
		log.Printf("reaper: task #%d (%s) %s -> needs_review", t.ID, t.Title, reason)
		if _, err := r.Client.MarkMerged(ctx, t.ID, model.MergedRequest{OK: false, Error: reason}); err != nil {
			return err
		}
		r.freeSlot(t.ID)
	}
	return nil
}

// stuckReason says why a running task needs review, or returns "" when it looks healthy.
// An error means tmux could not be asked, which says nothing about the task.
func (r *Runner) stuckReason(ctx context.Context, t model.Task) (string, error) {
	last, alive, err := r.sessionActivity(ctx, t.TmuxSession)
	if err != nil {
		return "", err
	}
	if !alive {
		return fmt.Sprintf("tmux session %q ended without calling complete_task", t.TmuxSession), nil
	}
	// A session blocked on an inbox question is waiting for the user, however long that takes.
	if r.IdleTimeout <= 0 || t.WaitingForAnswer {
		return "", nil
	}
	if idle := time.Since(last); idle >= r.IdleTimeout {
		return fmt.Sprintf("tmux session %q idle for %s without calling complete_task",
			t.TmuxSession, idle.Round(time.Minute)), nil
	}
	return "", nil
}

func (r *Runner) stillRunning(ctx context.Context, taskID int64) (bool, error) {
	tasks, err := r.Client.ListRunningTasks(ctx, r.Machine)
	if err != nil {
		return false, err
	}
	for _, t := range tasks {
		if t.ID == taskID {
			return true, nil
		}
	}
	return false, nil
}

// sessionActivity returns when the session last had input or output, and whether it exists.
// It takes the newest of session_activity and every window's window_activity, because
// session_activity alone never moves while the session is detached, as task sessions are:
// tmux updates it for a client's input, and window_activity for a pane's output.
func (r *Runner) sessionActivity(ctx context.Context, session string) (last time.Time, alive bool, err error) {
	if session == "" {
		return time.Time{}, false, nil
	}
	out, err := exec.CommandContext(ctx, r.TmuxBin, "list-windows", "-t", "="+session,
		"-F", "#{session_activity} #{window_activity}").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return time.Time{}, false, nil // no such session, or no tmux server
		}
		return time.Time{}, false, fmt.Errorf("tmux list-windows %s: %w", session, err)
	}
	var newest int64
	for _, f := range strings.Fields(string(out)) {
		if n, perr := strconv.ParseInt(f, 10, 64); perr == nil {
			newest = max(newest, n)
		}
	}
	if newest == 0 {
		return time.Time{}, false, fmt.Errorf("tmux list-windows %s: no activity times in %q", session, out)
	}
	return time.Unix(newest, 0), true, nil
}
```

- [ ] **Step 4: Start it from `Run`**

It starts after `Reconcile`, which has already filled in the runner's defaults, so the goroutine only reads them. Apply to `internal/runner/runner.go`:

```diff
diff --git a/internal/runner/runner.go b/internal/runner/runner.go
index 168af3a..bd14cfb 100644
--- a/internal/runner/runner.go
+++ b/internal/runner/runner.go
@@ -26,6 +26,8 @@ type Runner struct {
 	TmuxBin      string
 	PollTimeoutS int
 	CheckTimeout time.Duration // limit for an app's .claudio/check; <= 0 means defaultCheckTimeout
+	ReapInterval time.Duration // how often Run looks for stuck sessions; <= 0 never does
+	IdleTimeout  time.Duration // idle time after which a session is stuck; <= 0 only flags gone sessions
 
 	mu     sync.Mutex
 	active map[int64]string // taskID -> tmux_session
@@ -91,6 +93,9 @@ func (r *Runner) Run(ctx context.Context) error {
 	if err := r.Reconcile(ctx); err != nil {
 		log.Printf("reconcile warning: %v", err)
 	}
+	if r.ReapInterval > 0 {
+		go r.reapLoop(ctx)
+	}
 	for {
 		if err := ctx.Err(); err != nil {
 			return err
```

- [ ] **Step 5: Run the tests and see them pass**

Run: `gofmt -l internal cmd; go vet ./... && go test -race -count=5 ./internal/runner/`
Expected: nothing from `gofmt`, then `ok  	claudio/internal/runner`, with no `DATA RACE` report.

- [ ] **Step 6: Commit**

```bash
git add internal/runner/reaper.go internal/runner/reaper_test.go internal/runner/runner.go
git commit -m "Flag task sessions that died or went idle

Dead sessions were noticed only when the runner started, and idle ones
never, so each held its slot forever. A reaper now moves them to
needs_review on a timer. It reads window_activity too, because tmux leaves
session_activity alone while a session is detached.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: Runner flags

**Files:**
- Modify: `cmd/claudio-runner/main.go`

- [ ] **Step 1: Add the flags**

Until this step the binary has the gate (with its 10-minute default) but no reaper, since `ReapInterval` is 0. Apply to `cmd/claudio-runner/main.go`:

```diff
diff --git a/cmd/claudio-runner/main.go b/cmd/claudio-runner/main.go
index f202401..c544a12 100644
--- a/cmd/claudio-runner/main.go
+++ b/cmd/claudio-runner/main.go
@@ -11,6 +11,7 @@ import (
 	"path/filepath"
 	"strconv"
 	"syscall"
+	"time"
 
 	"claudio/internal/runner"
 )
@@ -36,6 +37,9 @@ func main() {
 	clautoBin := flag.String("clauto", "clauto", "path to clauto executable")
 	clautonBin := flag.String("clauton", "clauton", "path to clauton executable")
 	modelName := flag.String("orchestrator-model", "sonnet", "model passed to clauto -p")
+	checkTimeout := flag.Duration("check-timeout", 10*time.Minute, "limit for an app's .claudio/check before a merge")
+	reapInterval := flag.Duration("reap-interval", 5*time.Minute, "how often to look for stuck task sessions (0 = never)")
+	idleTimeout := flag.Duration("idle-timeout", 45*time.Minute, "flag a task needs_review after its tmux session is idle this long (0 = only when it is gone)")
 	flag.Parse()
 
 	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
@@ -48,8 +52,12 @@ func main() {
 		Machine:      *machine,
 		Slots:        *slots,
 		ClautonBin:   *clautonBin,
+		CheckTimeout: *checkTimeout,
+		ReapInterval: *reapInterval,
+		IdleTimeout:  *idleTimeout,
 	}
-	log.Printf("claudio-runner starting: machine=%s slots=%d apps=%s server=%s", *machine, *slots, *appsDir, *serverURL)
+	log.Printf("claudio-runner starting: machine=%s slots=%d apps=%s server=%s check-timeout=%s reap-interval=%s idle-timeout=%s",
+		*machine, *slots, *appsDir, *serverURL, *checkTimeout, *reapInterval, *idleTimeout)
 	if err := r.Run(ctx); err != nil && ctx.Err() == nil {
 		log.Fatalf("claudio-runner exited: %v", err)
 	}
```

- [ ] **Step 2: Check them**

Run: `go vet ./... && go test ./cmd/claudio-runner/ && go run ./cmd/claudio-runner -h 2>&1 | grep -A1 -E 'timeout|reap'`
Expected: `ok`, then the three flags with `(default 10m0s)`, `(default 45m0s)` and `(default 5m0s)`. `-h` exits before connecting to anything.

- [ ] **Step 3: Commit**

```bash
git add cmd/claudio-runner/main.go
git commit -m "Add -check-timeout, -reap-interval and -idle-timeout to claudio-runner

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: claudio's own check, and the roadmap

**Files:**
- Create: `.claudio/check`
- Modify: `docs/ROADMAP.md` (M6 section only)

- [ ] **Step 1: Write the check**

Create `.claudio/check`:

```bash
#!/usr/bin/env bash
# Pre-merge test gate for this app, run by claudio-runner (internal/runner/check.go).
#
# When a task calls complete_task, the runner merges main into the task branch and runs this
# file in the task's worktree. Exit 0 merges the branch into main. Anything else, or running
# past the runner's -check-timeout, leaves the task in needs_review with the last 4000 bytes
# of output. Any app can have one: an executable .claudio/check. Without it, tasks merge untested.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

go vet ./...
go test ./...

# The core Swift tests, where swiftly's toolchain is installed (the PC).
swiftly_env="$HOME/.local/share/swiftly/env.sh"
if [ -f "$swiftly_env" ]; then
  # shellcheck source=/dev/null
  . "$swiftly_env"
  cd ios
  CLAUDIO_CORE_ONLY=1 swift test
fi
```

- [ ] **Step 2: Make it executable and run it**

```bash
chmod +x .claudio/check
shellcheck .claudio/check
./.claudio/check
echo "exit $?"
git status --short
```

Expected: nothing from `shellcheck`; `ok` for every Go package that has tests; on the PC, the Swift run ending in `Test run with N tests in 2 suites passed` (N was 26 before plan 2 merged; the suite count may have grown too); `exit 0`; and `git status` listing only `.claudio/`, since the build directories are ignored.

- [ ] **Step 3: See it fail when a test fails**

```bash
printf '%s\n' 'package hub' '' 'import "testing"' '' 'func TestGateProbe(t *testing.T) { t.Fatal("probe") }' > internal/hub/probe_test.go
./.claudio/check > /tmp/check.log 2>&1; echo "exit $?"
rm internal/hub/probe_test.go
grep -cE 'FAIL: TestGateProbe' /tmp/check.log
grep -c 'Test run with' /tmp/check.log
```

Expected: `exit 1`, then `1` (the failure is in the output), then `0` (it stopped before the Swift tests).

- [ ] **Step 4: Update the roadmap**

In `docs/ROADMAP.md`, insert this line right after the one that starts with `    - Startup reconciliation:`:

```markdown
    - **Stuck sessions (M8 plan 9, `reaper.go`):** every `-reap-interval` (5m), a running task whose tmux session is gone, or idle for `-idle-timeout` (45m) and not waiting for an answer, goes to `needs_review` and frees its slot. The session is not killed.
```

And this one right after the one that starts with ``    - **Auto-merge on `completing`:**``:

```markdown
    - **Test gate (M8 plan 9, `check.go`):** if the app has an executable `.claudio/check`, the runner merges `main` into the task branch and runs it in the worktree before merging (limit `-check-timeout`, 10m). A failure is `needs_review` with the output's tail; without the file, tasks merge untested.
```

- [ ] **Step 5: Commit, keeping the executable bit**

```bash
git add .claudio/check docs/ROADMAP.md
git ls-files -s .claudio/check
git commit -m "Add claudio's own .claudio/check

The runner gates claudio's tasks on go vet, the Go tests and, on the PC,
the core Swift tests.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

Expected: `git ls-files` shows mode `100755`.

---

### Task 5: Final check and handoff

**Files:** none.

- [ ] **Step 1: Run everything once more**

```bash
go vet ./... && go test -race -count=1 ./... && ./.claudio/check
git diff main --stat -- internal/runner/orchestrator.go internal/runner/client.go internal/store internal/api
git status --short
```

Expected: all tests pass; the other two commands print nothing. If `main` has moved, compare with `git merge-base main HEAD` instead of `main`.

- [ ] **Step 2: Call `complete_task`**

The summary must include:

- the gate's contract: `.claudio/check`, where it runs, what a failure does, and that apps without it merge untested;
- the reaper's rules and the three flags with their defaults;
- for plan 5: `MergeAndCleanup` takes a `checkTimeout`, the gate still blocks the runner's loop, `Reap` runs in its own goroutine and frees slots with `freeSlot`, and `handleOrchestrate` is unchanged;
- for the deploy task: this only takes effect once `claudio-runner` is restarted on the new binary, and the defaults need no new arguments.
