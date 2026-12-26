package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// PrepareWorktree creates `<repoDir>/.worktrees/task-<id>` on branch `claudio/task-<id>`
// branched off `main` (fast-forwarding `main` first if clean and tracking a remote).
// For Rails+SQLite repos, it invokes the WAL-checkpoint copy helper when installed.
func PrepareWorktree(ctx context.Context, repoDir string, taskID int64) (worktreePath, branch string, err error) {
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
		return "", "", fmt.Errorf("repo %s not found: %w", repoDir, err)
	}
	// Best-effort fast-forward main if working tree is clean and on main with upstream.
	if out, gerr := gitCmd(ctx, repoDir, "status", "--porcelain"); gerr == nil && strings.TrimSpace(out) == "" {
		if cur, berr := gitCmd(ctx, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); berr == nil && strings.TrimSpace(cur) == "main" {
			_, _ = gitCmd(ctx, repoDir, "pull", "--ff-only")
		}
	}

	worktreePath = filepath.Join(repoDir, ".worktrees", fmt.Sprintf("task-%d", taskID))
	branch = fmt.Sprintf("claudio/task-%d", taskID)
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0755); err != nil {
		return "", "", err
	}
	switch {
	case isDir(worktreePath) && fileExists(filepath.Join(worktreePath, ".git")):
		// A previous launch of this task got as far as the worktree (for example, clauton
		// failed afterwards). Reuse it, with whatever it already holds.
	case branchExists(ctx, repoDir, branch):
		// The branch survived but its worktree did not: check it out again.
		if out, err := gitCmd(ctx, repoDir, "worktree", "add", worktreePath, branch); err != nil {
			return "", "", fmt.Errorf("git worktree add: %v (%s)", err, strings.TrimSpace(out))
		}
	default:
		if out, err := gitCmd(ctx, repoDir, "worktree", "add", worktreePath, "-b", branch, "main"); err != nil {
			return "", "", fmt.Errorf("git worktree add: %v (%s)", err, strings.TrimSpace(out))
		}
	}

	// Copy WAL-checkpointed SQLite dev DBs for Rails+SQLite repos when helper is present.
	if isRailsSQLite(repoDir) {
		helper := filepath.Join(os.Getenv("HOME"), ".claude", "skills", "using-sqlite-worktrees", "scripts", "create_sqlite_worktree.rb")
		if _, statErr := os.Stat(helper); statErr == nil {
			cmd := exec.CommandContext(ctx, "ruby", helper, worktreePath)
			cmd.Dir = repoDir
			if out, rerr := cmd.CombinedOutput(); rerr != nil {
				return worktreePath, branch, fmt.Errorf("sqlite worktree setup: %v (%s)", rerr, strings.TrimSpace(string(out)))
			}
		}
	}
	return worktreePath, branch, nil
}

// BranchCommits lists the commits unique to branch that a merge into main will add to it
// (oldest first): what MergeAndCleanup, called right after, is about to bring in. Call it
// before that merge runs: main..branch is empty once branch is an ancestor of main.
func BranchCommits(ctx context.Context, repoDir, branch string) ([]string, error) {
	out, err := gitCmd(ctx, repoDir, "log", "--reverse", "--format=%H", "main.."+branch)
	if err != nil {
		return nil, fmt.Errorf("git log main..%s: %v (%s)", branch, err, strings.TrimSpace(out))
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// MergeAndCleanup verifies the worktree is clean, runs the app's .claudio/check if it has one
// (see gateBranch), merges branch into main, and removes the worktree and branch on success.
// On a conflict or a failing check, main is untouched and the worktree and branch are kept
// for manual review.
func MergeAndCleanup(ctx context.Context, repoDir, worktreePath, branch string, checkTimeout time.Duration) error {
	if worktreePath != "" {
		status, err := gitCmd(ctx, worktreePath, "status", "--porcelain")
		if err != nil {
			return fmt.Errorf("check worktree status: %v (%s)", err, strings.TrimSpace(status))
		}
		if strings.TrimSpace(status) != "" {
			return fmt.Errorf("worktree has uncommitted changes:\n%s", strings.TrimSpace(status))
		}
	}
	if err := checkoutCleanMain(ctx, repoDir); err != nil {
		return err
	}
	gated, err := gateBranch(ctx, repoDir, worktreePath, branch, checkTimeout)
	if err != nil {
		return err
	}
	mergeArgs := []string{"-c", "submodule.recurse=false", "merge", "--no-edit"}
	removeArgs := []string{"worktree", "remove"}
	if gated {
		// The check can take minutes, and the main checkout may have changed meanwhile.
		if err := checkoutCleanMain(ctx, repoDir); err != nil {
			return err
		}
		// The branch now contains main, so keep a merge commit instead of fast-forwarding.
		mergeArgs = append(mergeArgs, "--no-ff")
		// The worktree was clean before the check, so whatever is there now is the check's litter.
		removeArgs = append(removeArgs, "--force")
	}
	if out, err := gitCmd(ctx, repoDir, append(mergeArgs, branch)...); err != nil {
		_, _ = gitCmd(ctx, repoDir, "merge", "--abort")
		return fmt.Errorf("merge conflict merging %s into main: %s", branch, strings.TrimSpace(out))
	}
	if worktreePath != "" {
		_, _ = gitCmd(ctx, repoDir, append(removeArgs, worktreePath)...)
	}
	if branch != "" {
		_, _ = gitCmd(ctx, repoDir, "branch", "-d", branch)
	}
	return nil
}

// checkoutCleanMain fails if repoDir has uncommitted changes, and switches it to main if needed.
// Nested repos (submodules or bare gitlinks like daisolar's bot/) are ignored: one that moved
// ahead of the commit main records is the user's work in that other repo. The merge runs with
// submodule.recurse=false, so it only ever updates the recorded pointer, never the nested checkout.
func checkoutCleanMain(ctx context.Context, repoDir string) error {
	status, err := gitCmd(ctx, repoDir, "status", "--porcelain", "--ignore-submodules=all")
	if err != nil {
		return fmt.Errorf("check main status: %v (%s)", err, strings.TrimSpace(status))
	}
	if strings.TrimSpace(status) != "" {
		return fmt.Errorf("main repo has uncommitted changes:\n%s", strings.TrimSpace(status))
	}
	if cur, err := gitCmd(ctx, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && strings.TrimSpace(cur) != "main" {
		if out, err := gitCmd(ctx, repoDir, "checkout", "main"); err != nil {
			return fmt.Errorf("checkout main: %v (%s)", err, strings.TrimSpace(out))
		}
	}
	return nil
}

func isRailsSQLite(repoDir string) bool {
	if _, err := os.Stat(filepath.Join(repoDir, "Gemfile")); err != nil {
		return false
	}
	b, err := os.ReadFile(filepath.Join(repoDir, "config", "database.yml"))
	if err != nil {
		return false
	}
	return strings.Contains(string(b), "adapter: sqlite3")
}

func gitCmd(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func branchExists(ctx context.Context, repoDir, branch string) bool {
	_, err := gitCmd(ctx, repoDir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}
