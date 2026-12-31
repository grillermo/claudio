package reviewfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"claudio/internal/model"
	"claudio/internal/review"
)

// Edits are the user's edits of a review, in document order.
func Edits(r model.Review) []review.Edit {
	var out []review.Edit
	for _, a := range r.Annotations {
		if a.Kind == model.AnnotationKindEdit {
			out = append(out, review.Edit{LineStart: a.LineStart, LineEnd: a.LineEnd, Quote: a.Quote, Body: a.Body})
		}
	}
	slices.SortStableFunc(out, func(a, b review.Edit) int { return a.LineStart - b.LineStart })
	return out
}

// EditedText is the reviewed text with the user's edits in it: Content itself when there are none.
func EditedText(r model.Review) (string, error) {
	edits := Edits(r)
	if len(edits) == 0 {
		return r.Content, nil
	}
	out, err := review.ApplyEdits(r.Content, edits)
	if err != nil {
		return "", fmt.Errorf("apply the edits of review #%d: %w", r.ID, err)
	}
	return out, nil
}

// EditedLines returns a function that turns lines of the reviewed text into the lines where the
// same blocks stand in the edited text. A range inside an edited block becomes that whole block.
func EditedLines(r model.Review) (func(start, end int) (int, int), error) {
	edits := Edits(r)
	// moved[i] is how many lines the text after edit i moved down, with edits 0 to i applied.
	moved := make([]int, len(edits))
	lines := strings.Count(r.Content, "\n")
	for i := range edits {
		text, err := review.ApplyEdits(r.Content, edits[:i+1])
		if err != nil {
			return nil, fmt.Errorf("apply the edits of review #%d: %w", r.ID, err)
		}
		moved[i] = strings.Count(text, "\n") - lines
	}
	at := func(line int, last bool) int {
		by := 0
		for i, e := range edits {
			switch {
			case e.LineEnd < line:
				by = moved[i]
				continue
			case e.LineStart <= line && last:
				return e.LineEnd + moved[i]
			case e.LineStart <= line:
				return e.LineStart + by
			}
			break
		}
		return line + by
	}
	return func(start, end int) (int, int) {
		s := at(start, false)
		return s, max(s, at(end, true)) // a deleted block has no last line
	}, nil
}

// EditConflict says that the file and the user's edits changed the same text.
type EditConflict struct {
	Passages []string // the first line of each, as the user left it, or as the file has it when the user deleted it
}

func (e *EditConflict) Error() string {
	quoted := make([]string, len(e.Passages))
	for i, p := range e.Passages {
		quoted[i] = fmt.Sprintf("%q", p)
	}
	return "the file changed where the user edited it, at " + strings.Join(quoted, ", ")
}

// Labels and length of the conflict markers: long enough that no document has them.
const (
	markerSize  = 40
	fileLabel   = "file"
	editedLabel = "edited"
)

// MergeEdits puts the user's edits into file, the current text of the reviewed document, which may
// have changed since the review. reviewed is the text the user saw and edited the same text with
// the edits (EditedText). A file that already has the edits comes back unchanged. When both
// changed the same text the error is an *EditConflict.
func MergeEdits(ctx context.Context, file, reviewed, edited string) (string, error) {
	dir, err := os.MkdirTemp("", "claudio-review-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	for name, text := range map[string]string{fileLabel: file, "reviewed": reviewed, editedLabel: edited} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			return "", err
		}
	}
	// The style is named so that the user's merge.conflictStyle does not change the output.
	cmd := exec.CommandContext(ctx, "git", "-c", "merge.conflictStyle=merge", "merge-file", "-p",
		fmt.Sprintf("--marker-size=%d", markerSize), "-L", fileLabel, "-L", "reviewed", "-L", editedLabel,
		fileLabel, "reviewed", editedLabel)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return stdout.String(), nil
	case errors.As(err, &exit) && exit.ExitCode() > 0 && exit.ExitCode() < 128: // the number of conflicts
		return "", &EditConflict{Passages: conflictPassages(stdout.String())}
	}
	return "", fmt.Errorf("git merge-file: %w (%s)", err, strings.TrimSpace(stderr.String()))
}

// conflictPassages returns the first line with text of every conflict in merged: of the user's
// side, or of the file's side when the user deleted the text.
func conflictPassages(merged string) []string {
	open, middle, end := strings.Repeat("<", markerSize)+" ", strings.Repeat("=", markerSize), strings.Repeat(">", markerSize)+" "
	var out []string
	var ours, theirs string
	var side *string // nil outside a conflict
	for line := range strings.Lines(merged) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, open):
			ours, theirs, side = "", "", &ours
		case side != nil && line == middle:
			side = &theirs
		case side != nil && strings.HasPrefix(line, strings.TrimSpace(end)):
			if theirs == "" {
				theirs = ours
			}
			out, side = append(out, theirs), nil
		case side != nil && *side == "":
			*side = line
		}
	}
	return out
}

// RepoPath returns the path a review stores relative to the root of its app's repo. A file outside
// the session's directory is stored absolute, often inside a task's worktree, which is deleted
// after the merge, or under another machine's home. The path of a file outside ~/c/<app> is
// returned as it is.
func RepoPath(app, p string) string {
	p = path.Clean(filepath.ToSlash(strings.TrimSpace(p)))
	const worktrees = "/.worktrees/"
	if i := strings.LastIndex("/"+p, worktrees); i >= 0 {
		if _, rest, ok := strings.Cut(("/" + p)[i+len(worktrees):], "/"); ok {
			return rest
		}
	}
	if path.IsAbs(p) && app != "" {
		if _, rest, ok := strings.Cut(p, "/c/"+app+"/"); ok {
			return rest
		}
	}
	return p
}
