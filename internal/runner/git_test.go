package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

func TestBranchCommitsListsOnlyTheBranchsOwnCommits(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	wtPath, branch, err := PrepareWorktree(ctx, repo, 9)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wtPath, "a.txt"), []byte("1\n"), 0644)
	runGit(t, wtPath, "add", "a.txt")
	runGit(t, wtPath, "commit", "-m", "first")
	sha1 := runGit(t, wtPath, "rev-parse", "HEAD")
	os.WriteFile(filepath.Join(wtPath, "b.txt"), []byte("2\n"), 0644)
	runGit(t, wtPath, "add", "b.txt")
	runGit(t, wtPath, "commit", "-m", "second")
	sha2 := runGit(t, wtPath, "rev-parse", "HEAD")

	got, err := BranchCommits(ctx, repo, branch)
	if err != nil {
		t.Fatalf("BranchCommits: %v", err)
	}
	if want := []string{sha1, sha2}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v (oldest first)", got, want)
	}

	if err := MergeAndCleanup(ctx, repo, wtPath, branch, time.Minute); err != nil {
		t.Fatalf("MergeAndCleanup: %v", err)
	}
	// Once branch is merged and gone, main..branch no longer resolves; callers must ask
	// before the merge, which is what handleMerge does.
	if _, err := BranchCommits(ctx, repo, branch); err == nil {
		t.Fatal("want an error once the branch is gone")
	}
}

func TestBranchCommitsEmptyWhenBranchAddedNothing(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	_, branch, err := PrepareWorktree(ctx, repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	got, err := BranchCommits(ctx, repo, branch)
	if err != nil {
		t.Fatalf("BranchCommits: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %v, want none", got)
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

// addGitlink makes dir/<name> a nested repo recorded in dir as a gitlink, the way daisolar
// tracks bot/ (no .gitmodules entry), and returns the nested repo's path.
func addGitlink(t *testing.T, dir, name string) string {
	t.Helper()
	sub := filepath.Join(dir, name)
	os.MkdirAll(sub, 0755)
	runGit(t, sub, "init", "-b", "main")
	runGit(t, sub, "config", "user.email", "test@example.com")
	runGit(t, sub, "config", "user.name", "Test")
	runGit(t, sub, "commit", "--allow-empty", "-m", "sub initial")
	runGit(t, dir, "add", name)
	runGit(t, dir, "commit", "-m", "add "+name)
	return sub
}

// A nested repo that moved ahead of the commit main records ("M bot (new commits)") is the
// user's own work in another repo, not uncommitted work in main: it must not block a merge
// that does not touch it, and must be left exactly as it was.
func TestMergeIgnoresSubmoduleWithNewCommits(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	sub := addGitlink(t, repo, "bot")

	wtPath, branch, err := PrepareWorktree(ctx, repo, 9)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wtPath, "spec.md"), []byte("spec\n"), 0644)
	runGit(t, wtPath, "add", "spec.md")
	runGit(t, wtPath, "commit", "-m", "spec")

	runGit(t, sub, "commit", "--allow-empty", "-m", "sub moved on")
	subHead := runGit(t, sub, "rev-parse", "HEAD")

	if err := MergeAndCleanup(ctx, repo, wtPath, branch, time.Minute); err != nil {
		t.Fatalf("MergeAndCleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "spec.md")); err != nil {
		t.Fatalf("merged file missing on main: %v", err)
	}
	if got := runGit(t, sub, "rev-parse", "HEAD"); got != subHead {
		t.Fatalf("nested repo HEAD changed: %s -> %s", subHead, got)
	}
	if st := runGit(t, repo, "status", "--porcelain"); st != "M bot" {
		t.Fatalf("main status = %q, want the untouched bot pointer", st)
	}
}

// Real uncommitted files in main still block the merge.
func TestMergeRejectsDirtyMainEvenWithSubmodule(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	addGitlink(t, repo, "bot")
	wtPath, branch, err := PrepareWorktree(ctx, repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("edited\n"), 0644)
	err = MergeAndCleanup(ctx, repo, wtPath, branch, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "main repo has uncommitted changes") {
		t.Fatalf("want dirty main error, got %v", err)
	}
}
