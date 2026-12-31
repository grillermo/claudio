package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"
)

// editsTimeout bounds reading, merging and writing the edits of one review.
const editsTimeout = time.Minute

var (
	// commitTimeout bounds the commit, hooks included, and the check after a failed one.
	commitTimeout = 5 * time.Minute
	// gitWaitDelay is how long git has to stop once asked, and how long a process it left behind
	// may hold its output open.
	gitWaitDelay = 5 * time.Second
)

// writeReviewEdits puts the user's edits of the job's review into the document's file in the app's
// main checkout, so that the pass and the work after it start from the text the user approved. It
// returns that file's path in the checkout, which the pass must read: the job's own path may start
// at the subfolder the document was published from. A job without edits, or whose review has no
// file, needs nothing and keeps its path. So does a document that is neither a spec nor a plan
// whose file can never reach main (neverOnMain): its pass reads the edited text from the review.
func (r *Runner) writeReviewEdits(ctx context.Context, job model.OrchestrateJob) (string, error) {
	if !job.HasEdits || job.ReviewID == nil || job.DocumentPath == "" {
		return job.DocumentPath, nil
	}
	ctx, cancel := context.WithTimeout(ctx, editsTimeout)
	defer cancel()
	rv, err := r.Client.Review(ctx, *job.ReviewID)
	if err != nil {
		return "", fmt.Errorf("read the edits of review #%d: %w", *job.ReviewID, err)
	}
	if strings.TrimSpace(rv.Path) == "" {
		return job.DocumentPath, nil
	}
	docPath := reviewfile.DocumentPath(rv)
	appDir := filepath.Join(r.AppsDir, job.App)
	if job.DocumentKind == model.DocumentKindOther {
		never, err := neverOnMain(ctx, appDir, docPath)
		if err != nil {
			return "", fmt.Errorf("look for %s of review #%d: %w", docPath, rv.ID, err)
		}
		if never {
			return job.DocumentPath, nil
		}
	}
	if err := CommitReviewEdits(ctx, appDir, docPath, rv); err != nil {
		return "", fmt.Errorf("the edits of review #%d are not in %s: %w", rv.ID, docPath, err)
	}
	return docPath, nil
}

// neverOnMain reports whether docPath is outside the app's checkout, or in it but in no commit on
// any ref, so that no merge can bring it to main.
func neverOnMain(ctx context.Context, repoDir, docPath string) (bool, error) {
	repoDir, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return false, err
	}
	file := filepath.FromSlash(docPath)
	if !filepath.IsAbs(file) {
		file = filepath.Join(repoDir, file)
	}
	// Resolve the links of the part that exists: the file or its folders may not.
	dir, missing := file, ""
	for {
		real, err := filepath.EvalSymlinks(dir)
		if err == nil {
			dir = real
			break
		}
		if !errors.Is(err, os.ErrNotExist) || dir == filepath.Dir(dir) {
			return false, err
		}
		dir, missing = filepath.Dir(dir), filepath.Join(filepath.Base(dir), missing)
	}
	file = filepath.Join(dir, missing)
	if in, err := filepath.Rel(repoDir, file); err != nil || !filepath.IsLocal(in) {
		return true, nil
	}
	if missing == "" {
		dir = filepath.Dir(file)
	}
	root, err := gitOutput(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, err
	}
	root = strings.TrimSpace(root)
	if in, err := filepath.Rel(repoDir, root); err != nil || !filepath.IsLocal(in) {
		return false, nil // the app's folder is not a git checkout: CommitReviewEdits says so
	}
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return false, err
	}
	commit, err := gitOutput(ctx, root, "--literal-pathspecs", "log", "--all", "--full-history", "-1", "--format=%H",
		"--", filepath.ToSlash(rel))
	return err == nil && commit == "", err
}

// CommitReviewEdits merges the user's edits of rv into docPath (relative to repoDir) and commits
// only that file. It needs the checkout on main, the file committed there, and no uncommitted
// changes in it. Anything else uncommitted is left alone. When the edits are already there it does
// nothing, and when it fails the file is as it was. It refuses a checkout with a merge, rebase,
// revert or cherry-pick in progress. A document in a nested repo is committed there.
func CommitReviewEdits(ctx context.Context, repoDir, docPath string, rv model.Review) error {
	edited, err := reviewfile.EditedText(rv)
	if err != nil {
		return err
	}
	const notMerged = "the document is not on main yet: merge the branch that adds it, then retry"
	file, err := reviewfile.Resolve(repoDir, docPath)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New(notMerged)
	} else if err != nil {
		return err
	}
	if repoDir, err = filepath.EvalSymlinks(repoDir); err != nil {
		return err
	}
	root, err := gitOutput(ctx, filepath.Dir(file), "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	root = strings.TrimSpace(root)
	// The git checkout of the file may be nested in the app's, never around it.
	if in, err := filepath.Rel(repoDir, root); err != nil || !filepath.IsLocal(in) {
		return fmt.Errorf("the app's folder %s is not a git checkout", repoDir)
	}
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)

	if err := checkNothingInProgress(ctx, root); err != nil {
		return err
	}
	branch, err := gitOutput(ctx, root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return err
	}
	switch branch = strings.TrimSpace(branch); branch {
	case "main":
	case "HEAD":
		return fmt.Errorf("the checkout %s has a detached HEAD, not main: switch it to main, then retry", root)
	default:
		return fmt.Errorf("the checkout %s is on %s, not on main: switch it to main, then retry", root, branch)
	}
	listed, err := gitOutput(ctx, root, "--literal-pathspecs", "ls-tree", "HEAD", "--", rel)
	if err != nil {
		return err
	}
	if listed == "" {
		return errors.New(notMerged)
	}
	committed, err := committedText(ctx, root, rel)
	if err != nil {
		return err
	}
	staged, err := gitOutput(ctx, root, "--literal-pathspecs", "diff", "--cached", "--name-only", "--", rel)
	if err != nil {
		return err
	}
	onDisk, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	want, err := reviewfile.MergeEdits(ctx, committed, rv.Content, edited)
	if err != nil {
		return err
	}
	// The file may hold the edits uncommitted, from a runner that stopped between the two steps.
	if s := string(onDisk); staged != "" || s != committed && s != want {
		return errors.New("the file has uncommitted changes in the main checkout: commit or discard them, then retry")
	}
	if want == committed {
		return nil
	}
	if err := reviewfile.ReplaceFile(file, want); err != nil {
		return err
	}
	msg := fmt.Sprintf("Apply the user's edits from review #%d\n\nDocument: %s", rv.ID, rel)
	return commitEdit(ctx, root, rel, file, msg, want, string(onDisk))
}

// commitEdit commits file, which now holds want. It does not stop with ctx: a git killed in the
// middle of a commit leaves .git/index.lock, which blocks the user's repo. When the commit fails
// the file gets before back.
func commitEdit(ctx context.Context, root, rel, file, msg, want, before string) error {
	ctx = context.WithoutCancel(ctx)
	commitCtx, cancel := context.WithTimeout(ctx, commitTimeout)
	defer cancel()
	_, err := gitOutput(commitCtx, root, "--literal-pathspecs", "commit", "--quiet", "--only", "-m", msg, "--", rel)
	if err == nil {
		return nil
	}
	// git may report a failure after the commit landed, as when a post-commit hook is stopped.
	checkCtx, cancelCheck := context.WithTimeout(ctx, commitTimeout)
	defer cancelCheck()
	head, headErr := committedText(checkCtx, root, rel)
	switch {
	case headErr != nil: // unknown whether it landed: the file stays as written
		return errors.Join(err, headErr)
	case head == want:
		return nil
	}
	if now, readErr := os.ReadFile(file); readErr != nil || string(now) != want {
		return errors.Join(err, readErr) // somebody else's text by now
	}
	return errors.Join(err, reviewfile.ReplaceFile(file, before))
}

// committedText is rel as HEAD has it, the way a checkout would write it.
func committedText(ctx context.Context, root, rel string) (string, error) {
	return gitOutput(ctx, root, "cat-file", "--filters", "HEAD:"+rel)
}

// checkNothingInProgress refuses a checkout where a commit would end, or join, somebody's merge,
// rebase, revert or cherry-pick.
func checkNothingInProgress(ctx context.Context, root string) error {
	names := []string{"MERGE_HEAD", "REVERT_HEAD", "CHERRY_PICK_HEAD", "rebase-merge", "rebase-apply"}
	args := []string{"rev-parse"}
	for _, name := range names {
		args = append(args, "--git-path", name)
	}
	out, err := gitOutput(ctx, root, args...)
	if err != nil {
		return err
	}
	paths := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(paths) != len(names) {
		return fmt.Errorf("git rev-parse --git-path: unexpected output %q", out)
	}
	for i, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("the checkout %s has an unfinished merge, rebase, revert or cherry-pick (%s): finish or abort it, then retry", root, names[i])
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// gitOutput runs git in dir and returns its standard output alone; the error carries the rest.
// When ctx ends, git and its hooks are asked to stop, so that git removes its lock files.
func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = gitWaitDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// ErrWaitDelay: git succeeded, but a process a hook left behind still held its output.
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		detail := strings.TrimSpace(stderr.String() + stdout.String())
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, detail)
	}
	return stdout.String(), nil
}
