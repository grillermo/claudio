package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	if out, err := gitCmd(ctx, repoDir, "worktree", "add", worktreePath, "-b", branch, "main"); err != nil {
		return "", "", fmt.Errorf("git worktree add: %v (%s)", err, strings.TrimSpace(out))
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

// MergeAndCleanup verifies the worktree is clean, merges branch into main,
// and removes the worktree and branch on success. On conflict, it aborts the merge
// and preserves the worktree and branch for manual review.
func MergeAndCleanup(ctx context.Context, repoDir, worktreePath, branch string) error {
	if worktreePath != "" {
		status, err := gitCmd(ctx, worktreePath, "status", "--porcelain")
		if err != nil {
			return fmt.Errorf("check worktree status: %v (%s)", err, strings.TrimSpace(status))
		}
		if strings.TrimSpace(status) != "" {
			return fmt.Errorf("worktree has uncommitted changes:\n%s", strings.TrimSpace(status))
		}
	}
	mainStatus, err := gitCmd(ctx, repoDir, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("check main status: %v (%s)", err, strings.TrimSpace(mainStatus))
	}
	if strings.TrimSpace(mainStatus) != "" {
		return fmt.Errorf("main repo has uncommitted changes:\n%s", strings.TrimSpace(mainStatus))
	}
	if cur, err := gitCmd(ctx, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && strings.TrimSpace(cur) != "main" {
		if out, err := gitCmd(ctx, repoDir, "checkout", "main"); err != nil {
			return fmt.Errorf("checkout main: %v (%s)", err, strings.TrimSpace(out))
		}
	}
	if out, err := gitCmd(ctx, repoDir, "merge", "--no-edit", branch); err != nil {
		_, _ = gitCmd(ctx, repoDir, "merge", "--abort")
		return fmt.Errorf("merge conflict merging %s into main: %s", branch, strings.TrimSpace(out))
	}
	if worktreePath != "" {
		_, _ = gitCmd(ctx, repoDir, "worktree", "remove", worktreePath)
	}
	if branch != "" {
		_, _ = gitCmd(ctx, repoDir, "branch", "-d", branch)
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
