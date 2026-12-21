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
