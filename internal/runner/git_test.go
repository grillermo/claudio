package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0644)
	runGit(t, dir, "add", "README.md")
	runGit(t, dir, "commit", "-m", "initial")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestPrepareWorktreeAndCleanMerge(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()

	wtPath, branch, err := PrepareWorktree(ctx, repo, 7)
	if err != nil {
		t.Fatalf("PrepareWorktree: %v", err)
	}
	if branch != "claudio/task-7" || wtPath != filepath.Join(repo, ".worktrees", "task-7") {
		t.Fatalf("got wt=%q branch=%q", wtPath, branch)
	}

	// Commit a change in the worktree.
	os.WriteFile(filepath.Join(wtPath, "feature.txt"), []byte("v1\n"), 0644)
	runGit(t, wtPath, "add", "feature.txt")
	runGit(t, wtPath, "commit", "-m", "add feature")

	if err := MergeAndCleanup(ctx, repo, wtPath, branch, time.Minute); err != nil {
		t.Fatalf("MergeAndCleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "feature.txt")); err != nil {
		t.Fatalf("merged file missing on main: %v", err)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("worktree should be removed, stat err=%v", err)
	}
}

func TestMergeRejectsDirtyWorktree(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	wtPath, branch, err := PrepareWorktree(ctx, repo, 8)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wtPath, "uncommitted.txt"), []byte("wip"), 0644)
	err = MergeAndCleanup(ctx, repo, wtPath, branch, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("want dirty worktree error, got %v", err)
	}
	if _, statErr := os.Stat(wtPath); statErr != nil {
		t.Fatalf("dirty worktree must be preserved: %v", statErr)
	}
}

func TestMergeAbortsOnConflictAndPreservesWorktree(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	wtPath, branch, err := PrepareWorktree(ctx, repo, 9)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wtPath, "README.md"), []byte("task change\n"), 0644)
	runGit(t, wtPath, "add", "README.md")
	runGit(t, wtPath, "commit", "-m", "task edit")

	os.WriteFile(filepath.Join(repo, "README.md"), []byte("main change\n"), 0644)
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "main edit")

	err = MergeAndCleanup(ctx, repo, wtPath, branch, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "merge conflict") {
		t.Fatalf("want merge conflict error, got %v", err)
	}
	if status := runGit(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("main repo must be clean after merge --abort, got %q", status)
	}
	if _, statErr := os.Stat(wtPath); statErr != nil {
		t.Fatalf("conflicted worktree must be preserved: %v", statErr)
	}
}

func TestPrepareWorktreeReusesALeftoverWorktreeOrBranch(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtPath, branch, err := PrepareWorktree(ctx, repo, 23)
	if err != nil {
		t.Fatalf("first PrepareWorktree: %v", err)
	}
	// A failed launch leaves the worktree behind: preparing again reuses it.
	again, againBranch, err := PrepareWorktree(ctx, repo, 23)
	if err != nil || again != wtPath || againBranch != branch {
		t.Fatalf("reuse worktree: path=%q branch=%q err=%v", again, againBranch, err)
	}
	// The worktree is gone but the branch survived: preparing again checks it out.
	runGit(t, repo, "worktree", "remove", wtPath)
	again, _, err = PrepareWorktree(ctx, repo, 23)
	if err != nil || again != wtPath {
		t.Fatalf("re-add from branch: path=%q err=%v", again, err)
	}
	if _, err := os.Stat(filepath.Join(wtPath, ".git")); err != nil {
		t.Fatalf("worktree not checked out again: %v", err)
	}
}
