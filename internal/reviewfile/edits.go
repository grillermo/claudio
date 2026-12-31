package reviewfile

import (
	"bytes"
	"cmp"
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
// A returned range starts and ends on a line with text, when there is one for it.
func EditedLines(r model.Review) (func(start, end int) (int, int), error) {
	edits := Edits(r)
	text, err := EditedText(r)
	if err != nil {
		return nil, err
	}
	// ApplyEdits adds and removes only blank lines outside the new text, so the lines are found
	// by counting those with text. through[i] is how many of the first i reviewed lines have
	// text, and after holds the numbers of the edited lines that have it.
	through := []int{0}
	for line := range strings.Lines(r.Content) {
		through = append(through, through[len(through)-1]+nonBlank(line))
	}
	var after []int
	n := 0
	for line := range strings.Lines(text) {
		n++
		if nonBlank(line) > 0 {
			after = append(after, n)
		}
	}
	// at returns the edited line of a reviewed line; last is for the end of a range.
	at := func(line int, last bool) int {
		upTo := line - 1 // count the lines with text before this one
		if last {
			upTo = line // and this one
		}
		by := 0
		for _, e := range edits {
			if e.LineStart > line {
				break
			}
			if line <= e.LineEnd { // the first or the last line of the new text
				if !last {
					upTo = e.LineStart - 1
					break
				}
				upTo = e.LineEnd
			}
			by += nonBlank(e.Body) - nonBlank(e.Quote)
		}
		i := through[max(0, min(upTo, len(through)-1))] + by
		if last {
			i--
		}
		if len(after) == 0 {
			return 1
		}
		return after[max(0, min(i, len(after)-1))] // a deleted block has no line of its own
	}
	if len(edits) == 0 {
		return func(start, end int) (int, int) { return start, end }, nil
	}
	return func(start, end int) (int, int) {
		s := at(start, false)
		return s, max(s, at(end, true))
	}, nil
}

// nonBlank is the number of lines of s that have text.
func nonBlank(s string) int {
	n := 0
	for line := range strings.Lines(s) {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

// EditConflict says that the file and the user's edits changed the same text.
type EditConflict struct {
	// The first line with text of each, as the user left it, or as the file has it when the user
	// deleted it, or else the one before it. Empty when there is no text to name.
	Passages []string
	// LineEndings says that one of the file and the reviewed text has Windows line endings and
	// the other does not.
	LineEndings bool
}

func (e *EditConflict) Error() string {
	quoted := make([]string, len(e.Passages))
	for i, p := range e.Passages {
		quoted[i] = fmt.Sprintf("%q", p)
	}
	msg := "the file changed where the user edited it"
	if len(quoted) > 0 {
		msg += ", at " + strings.Join(quoted, ", ")
	}
	if e.LineEndings {
		msg += " (the line endings differ: one of the file and the reviewed text uses CRLF, the other LF)"
	}
	return msg
}

// Labels and length of the conflict markers: long enough that no document has them.
const (
	markerSize  = 40
	fileLabel   = "file"
	editedLabel = "edited"
)

// MergeEdits puts the user's edits into file, the current text of the reviewed document, which may
// have changed since the review. reviewed is the text the user saw and edited the same text with
// the edits (EditedText). The result is stable: merging the edits into it again gives it back, so a
// file that already has them comes back unchanged. When both changed the same text, or a second
// merge would change the result (it would add some of the edited text twice), the error is an
// *EditConflict.
func MergeEdits(ctx context.Context, file, reviewed, edited string) (string, error) {
	conflict := func(passages []string) error {
		crlf := func(s string) bool { return strings.Contains(s, "\r\n") }
		return &EditConflict{Passages: passages, LineEndings: crlf(file) != crlf(reviewed)}
	}
	merged, passages, clean, err := mergeFile(ctx, file, reviewed, edited)
	switch {
	case err != nil:
		return "", err
	case !clean:
		return "", conflict(passages)
	}
	again, passages, clean, err := mergeFile(ctx, merged, reviewed, edited)
	switch {
	case err != nil:
		return "", err
	case !clean:
		return "", conflict(passages)
	case again != merged:
		return "", conflict(firstAdded(merged, again))
	}
	return merged, nil
}

// mergeFile runs git merge-file once. When it is not clean, passages names the conflicts.
func mergeFile(ctx context.Context, file, reviewed, edited string) (merged string, passages []string, clean bool, err error) {
	dir, err := os.MkdirTemp("", "claudio-review-")
	if err != nil {
		return "", nil, false, err
	}
	defer os.RemoveAll(dir)
	for name, text := range map[string]string{fileLabel: file, "reviewed": reviewed, editedLabel: edited} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			return "", nil, false, err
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
		return stdout.String(), nil, true, nil
	case errors.As(err, &exit) && exit.ExitCode() > 0 && exit.ExitCode() < 128: // the number of conflicts
		return "", conflictPassages(stdout.String()), false, nil
	}
	return "", nil, false, fmt.Errorf("git merge-file: %w (%s)", err, strings.TrimSpace(stderr.String()))
}

// firstAdded names what again has that merged does not: its first line with text from where the
// two differ.
func firstAdded(merged, again string) []string {
	a, b := slices.Collect(strings.Lines(merged)), slices.Collect(strings.Lines(again))
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	for _, line := range b[i:] {
		if line = strings.TrimSpace(line); line != "" {
			return []string{line}
		}
	}
	return nil
}

// conflictPassages returns the first line with text of every conflict in merged: of the user's
// side, or of the file's side when the user deleted the text, or the last one before the conflict
// when neither side has text.
func conflictPassages(merged string) []string {
	open, middle, end := strings.Repeat("<", markerSize)+" ", strings.Repeat("=", markerSize), strings.Repeat(">", markerSize)+" "
	var out []string
	var ours, theirs, before string
	var side *string // nil outside a conflict
	for line := range strings.Lines(merged) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, open):
			ours, theirs, side = "", "", &ours
		case side != nil && line == middle:
			side = &theirs
		case side != nil && strings.HasPrefix(line, strings.TrimSpace(end)):
			if name := cmp.Or(theirs, ours, before); name != "" {
				out = append(out, name)
			}
			side = nil
		case side != nil && *side == "":
			*side = line
		case side == nil && line != "":
			before = line
		}
	}
	return out
}

// RepoPath returns the path a review stores relative to the root of its app's repo. A file outside
// the session's directory is stored absolute, often inside a task's worktree, which is deleted
// after the merge, or under another machine's home. An absolute path outside ~/c/<app> is returned
// as it is.
func RepoPath(app, p string) string {
	p = path.Clean(filepath.ToSlash(strings.TrimSpace(p)))
	rel := p
	if path.IsAbs(p) {
		_, rest, ok := strings.Cut(p, "/c/"+app+"/")
		if app == "" || !ok {
			return p
		}
		rel = rest
	}
	const worktrees = "/.worktrees/"
	if i := strings.LastIndex("/"+rel, worktrees); i >= 0 {
		if _, rest, ok := strings.Cut(("/" + rel)[i+len(worktrees):], "/"); ok {
			return rest
		}
	}
	return rel
}

// DocumentPath is the path of a review's file relative to the root of its app's repo (see
// RepoPath). A relative stored path starts at the folder it was published from, r.Cwd, which may
// be a subfolder of the checkout.
func DocumentPath(r model.Review) string {
	p := strings.TrimSpace(r.Path)
	cwd := path.Clean(filepath.ToSlash(r.Cwd))
	if !path.IsAbs(p) && r.App != "" && strings.Contains(cwd+"/", "/c/"+r.App+"/") {
		p = path.Join(cwd, p)
	}
	return RepoPath(r.App, p)
}
