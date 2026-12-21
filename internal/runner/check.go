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
