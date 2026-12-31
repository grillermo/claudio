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
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"
)

// editsTimeout bounds writing and committing the edits of one review.
const editsTimeout = time.Minute

// writeReviewEdits puts the user's edits of the job's review into the document's file in the app's
// main checkout, so that the pass and the work after it start from the text the user approved. It
// returns that file's path in the checkout, which the pass must read: the job's own path may start
// at the subfolder the document was published from. A job without edits, or whose review has no
// file, needs nothing and keeps its path.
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
	if err := CommitReviewEdits(ctx, filepath.Join(r.AppsDir, job.App), docPath, rv); err != nil {
		return "", fmt.Errorf("the edits of review #%d are not in %s: %w", rv.ID, docPath, err)
	}
	return docPath, nil
}

// CommitReviewEdits merges the user's edits of rv into docPath (relative to repoDir) and commits
// only that file. It needs the checkout on main, the file committed there, and no uncommitted
// changes in it. Anything else uncommitted is left alone. When the edits are already there it does
// nothing, and when it fails the file is as it was. A document in a nested repo is committed there.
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

	branch, err := gitOutput(ctx, root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return err
	}
	if branch = strings.TrimSpace(branch); branch != "main" {
		return fmt.Errorf("the checkout %s is on %s, not on main: switch it to main, then retry", root, branch)
	}
	committed, err := gitOutput(ctx, root, "cat-file", "--filters", "HEAD:"+rel)
	if err != nil {
		return errors.New(notMerged)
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
	if _, err := gitOutput(ctx, root, "--literal-pathspecs", "commit", "--quiet", "--only", "-m", msg, "--", rel); err != nil {
		return errors.Join(err, reviewfile.ReplaceFile(file, string(onDisk)))
	}
	return nil
}

// gitOutput runs git in dir and returns its standard output alone; the error carries the rest.
func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String() + stdout.String())
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, detail)
	}
	return stdout.String(), nil
}
