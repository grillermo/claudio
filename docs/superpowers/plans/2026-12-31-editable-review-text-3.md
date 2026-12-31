# Editable Review Text, Plan 3 of 4: Edits Reach the File Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The user's in-place edits of a review end up, word for word, in the reviewed file: before an orchestrator pass when they approve, and as the first step of the revision task when they send feedback.

**Architecture:** `internal/reviewfile/edits.go` holds the shared logic: the edited text of a review and a `git merge-file` merge of it into the current file. The `claudio review-apply` command writes the result in the current checkout. The runner uses the same functions to write and commit the file in the app's main checkout before it starts a pass. The store marks the jobs that need this (`has_edits`) and queues a write-only job for a plan that already has its tasks.

**Tech Stack:** Go 1.27 standard library, SQLite through the existing store, git (`merge-file`, `commit --only`).

**Spec:** `docs/superpowers/specs/2026-12-31-editable-review-text-design.md`, section 6 and the `internal/reviewfile`, `cmd/claudio`, `internal/runner` row of section 7.

---

## Before you start

Plans 1 and 2 must be merged into this branch. This plan uses:

| From | Name |
|---|---|
| Plan 1, `internal/review` | `type Edit struct { LineStart, LineEnd int; Quote, Body string }`, `ApplyEdits(content string, edits []Edit) (string, error)`, and `Feedback` listing annotations of kind `edit` with their text before and after |
| Plan 2, `internal/model` | `AnnotationKindEdit = "edit"`; an edit is a `ReviewAnnotation` with `Quote` = original markdown, `Body` = new markdown |
| Plan 2, `internal/api` | `PUT /api/reviews/{id}/edits/{block}` (the tests save edits with it) |

Check:

```bash
grep -n "func ApplyEdits" internal/review/*.go
grep -n "AnnotationKindEdit" internal/model/review.go
grep -n "edits/{block}" internal/api/reviews.go
```

Expected: one match or more for each. If one is missing, stop: this plan cannot run yet.

Not in this plan: HTML to markdown and `Feedback` (plan 1); storing edits, `edited_content`, `get_review`, the diff base, and what a publishing agent receives when it replaces an open review (plan 2); the web page (plan 4).

The code below was run against the repo at `11a2a22` with small stand-ins for plans 1 and 2. In `diff` blocks, `-` lines are removed and `+` lines added; find the place by its content, because plans 1 and 2 may have moved the line numbers.

## Decisions

- **The edited text is always computed** from `Content` and the `edit` annotations (`reviewfile.EditedText`), not read from `edited_content`. The store, the server, the runner and the command then share one source, and an empty result (everything deleted) is not mistaken for "no edits".
- **`has_edits` on a job is derived**, not a new column: it is true while the job's review has an annotation of kind `edit`.
- **An older runner never gets such a job.** The runner sends `review_edits=1` when it polls, as it does with `documents=1`. Without this it would go on with the old text.
- **The file is written in `Runner.Step`, before the pass goes to the background.** Merges and worktree launches also run in `Step`, so nothing else of the runner uses the main checkout at that moment.
- **A plan that has its tasks** gets a job of the new kind `model.DocumentKindEdits` (`"edits"`): the runner writes the file and ends the job without starting an agent. It takes and settles no drafts.
- **A review with a file outside the app's checkout** fails the pass with that reason.
- **Line numbers** in the approval note and the revision prompt are those of the edited document.

## File structure

| File | Responsibility |
|---|---|
| Create `internal/reviewfile/edits.go` | `Edits`, `EditedText`, `EditedLines`, `MergeEdits`, `EditConflict`, `RepoPath` |
| Create `cmd/claudio/reviewapply.go` | The `review-apply` command |
| Create `internal/runner/reviewedits.go` | Write and commit the edits in the main checkout |
| Modify `internal/model/model.go` | `OrchestrateJob.HasEdits`, `DocumentKindEdits` |
| Modify `internal/store/{orchestrate,placement_order,review_plan,review_decide,tasks}.go` | Queueing, `JobSupport`, the write-only job |
| Modify `internal/api/runner.go` | Reads `review_edits=1` |
| Modify `internal/runner/{runner,client,orchestrator}.go` | Call the write before a pass; edited text for documents read from the review |
| Modify `internal/api/{review_prompt,review_decide}.go` | Approval note and revision prompt |

---

### Task 1: The edited text and the merge

**Files:**
- Create: `internal/reviewfile/edits.go`
- Test: `internal/reviewfile/edits_test.go`

`git merge-file` merges the file, the reviewed text (base) and the edited text. Identical changes on both sides are not a conflict, which is what makes a second run harmless.


- [ ] **Step 1: Write the failing tests**

Create `internal/reviewfile/edits_test.go`:

```go
package reviewfile

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"claudio/internal/model"
)

const reviewed = "# Upload\n\nIt retries twice.\n\n- one\n- two\n\nThe end.\n"

func editOf(line, end int, quote, body string) model.ReviewAnnotation {
	return model.ReviewAnnotation{Kind: model.AnnotationKindEdit, LineStart: line, LineEnd: end, Quote: quote, Body: body}
}

// editedReview has two edits, stored out of order, and a comment.
func editedReview() model.Review {
	return model.Review{ID: 7, Content: reviewed, Annotations: []model.ReviewAnnotation{
		editOf(8, 8, "The end.", "The very end."),
		{Kind: model.AnnotationKindComment, LineStart: 1, LineEnd: 1, Quote: "Upload", Body: "Rename."},
		editOf(3, 3, "It retries twice.", "It retries three times.\n\nThen it stops."),
	}}
}

const edited = "# Upload\n\nIt retries three times.\n\nThen it stops.\n\n- one\n- two\n\nThe very end.\n"

func TestEditedText(t *testing.T) {
	if got, err := EditedText(editedReview()); err != nil || got != edited {
		t.Fatalf("EditedText = %q, %v", got, err)
	}
	plain := model.Review{Content: reviewed, Annotations: []model.ReviewAnnotation{{Kind: model.AnnotationKindComment, Quote: "Upload"}}}
	if got, err := EditedText(plain); err != nil || got != reviewed {
		t.Fatalf("without edits: %q, %v", got, err)
	}
}

func TestEditedLines(t *testing.T) {
	at, err := EditedLines(editedReview())
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string][4]int{
		"before every edit":   {1, 1, 1, 1},
		"the edit that grew":  {3, 3, 3, 5},
		"after it":            {5, 6, 7, 8},
		"the last edit":       {8, 8, 10, 10},
		"across an edit":      {1, 5, 1, 7},
		"starting at an edit": {3, 6, 3, 8},
	} {
		if s, e := at(c[0], c[1]); s != c[2] || e != c[3] {
			t.Errorf("%s: lines %d-%d became %d-%d, want %d-%d", name, c[0], c[1], s, e, c[2], c[3])
		}
	}
	plain, err := EditedLines(model.Review{Content: reviewed})
	if err != nil {
		t.Fatal(err)
	}
	if s, e := plain(5, 6); s != 5 || e != 6 {
		t.Errorf("without edits: %d-%d", s, e)
	}
}

func TestMergeEdits(t *testing.T) {
	ctx := context.Background()
	elsewhere := strings.Replace(reviewed, "- two\n", "- two\n- three\n", 1)
	for name, c := range map[string]struct{ file, want string }{
		"unchanged file":            {reviewed, edited},
		"file changed elsewhere":    {elsewhere, strings.Replace(edited, "- two\n", "- two\n- three\n", 1)},
		"already has the edits":     {edited, edited},
		"already has one of them":   {strings.Replace(reviewed, "The end.", "The very end.", 1), edited},
		"has text like git markers": {"<<<<<<< a\n=======\n>>>>>>> b\n\n" + reviewed, "<<<<<<< a\n=======\n>>>>>>> b\n\n" + edited},
	} {
		got, err := MergeEdits(ctx, c.file, reviewed, edited)
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", name, got, err, c.want)
			continue
		}
		if again, err := MergeEdits(ctx, got, reviewed, edited); err != nil || again != got {
			t.Errorf("%s, twice: %q, %v", name, again, err)
		}
	}
}

func TestMergeEditsNamesConflicts(t *testing.T) {
	file := strings.NewReplacer("It retries twice.", "It never retries.", "The end.", "Fin.").Replace(reviewed)
	_, err := MergeEdits(context.Background(), file, reviewed, edited)
	var conflict *EditConflict
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Passages, []string{"It retries three times.", "The very end."}) {
		t.Fatalf("err = %v", err)
	}
	if msg := err.Error(); !strings.Contains(msg, `"It retries three times.", "The very end."`) {
		t.Errorf("message: %s", msg)
	}
	// The user deleted a paragraph that the file has reworded: the file's text names it.
	_, err = MergeEdits(context.Background(), file, reviewed, strings.Replace(reviewed, "It retries twice.\n\n", "", 1))
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Passages, []string{"It never retries."}) {
		t.Fatalf("deleted text: err = %v", err)
	}
}

func TestMergeEditsIgnoresTheUsersConflictStyle(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "merge.conflictStyle")
	t.Setenv("GIT_CONFIG_VALUE_0", "zdiff3")
	_, err := MergeEdits(context.Background(), "a\nfile\nb\n", "a\nbase\nb\n", "a\nmine\nb\n")
	var conflict *EditConflict
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Passages, []string{"mine"}) {
		t.Fatalf("err = %v", err)
	}
}

func TestRepoPath(t *testing.T) {
	for p, want := range map[string]string{
		"docs/a.md":                   "docs/a.md",
		"./docs/a.md":                 "docs/a.md",
		"/home/u/c/claudio/docs/a.md": "docs/a.md",
		"/Users/u/c/claudio/.worktrees/task-9/docs/a.md":    "docs/a.md",
		".worktrees/task-9/docs/a.md":                       "docs/a.md",
		"/home/u/c/other/docs/a.md":                         "/home/u/c/other/docs/a.md",
		"/home/u/c/claudio-old/docs/superpowers/plans/a.md": "/home/u/c/claudio-old/docs/superpowers/plans/a.md",
	} {
		if got := RepoPath("claudio", p); got != want {
			t.Errorf("RepoPath(%q) = %q, want %q", p, got, want)
		}
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/reviewfile`
Expected: FAIL to build, `undefined: EditedText`, `undefined: MergeEdits`

- [ ] **Step 3: Write the implementation**

Create `internal/reviewfile/edits.go`:

```go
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
```

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/reviewfile && go vet ./internal/reviewfile && go test ./internal/reviewfile`
Expected: `ok  	claudio/internal/reviewfile`, and nothing from `gofmt`

- [ ] **Step 5: Commit**

```bash
git add internal/reviewfile/edits.go internal/reviewfile/edits_test.go
git commit -m "reviewfile: merge a review's edits into its file"
```

### Task 2: `claudio review-apply <review-id>`

**Files:**
- Create: `cmd/claudio/reviewapply.go`
- Modify: `cmd/claudio/main.go`, `README.md`
- Test: `cmd/claudio/reviewapply_test.go`

The command follows the path rules of `reviewfile.Read` (inside the current directory or `~/c`), writes the file and commits nothing.


- [ ] **Step 1: Write the failing tests**

Create `cmd/claudio/reviewapply_test.go`:

```go
package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/model"
)

const applyDoc = "# Alpha\n\nIt retries twice.\n\nThe end.\n"

// applyFixture serves r as review 9 and chdirs into a git checkout, under a fake ~/c/claudio,
// whose docs/a.md holds file. It returns that file's path and the command's output.
func applyFixture(t *testing.T, r model.Review, file string) (srv *httptest.Server, path string, out *bytes.Buffer) {
	t.Helper()
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "GET" || req.URL.Path != "/api/reviews/9" {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(r)
	}))
	t.Cleanup(srv.Close)
	base := t.TempDir()
	cwd := filepath.Join(base, "c", "claudio")
	path = filepath.Join(cwd, "docs", "a.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command("git", "init", "-q", cwd).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, msg)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Chdir(cwd)
	out = &bytes.Buffer{}
	stdout = out
	t.Cleanup(func() { stdout = os.Stdout })
	return srv, path, out
}

func applyReview(path string) model.Review {
	return model.Review{ID: 9, App: "claudio", Path: path, Content: applyDoc, Annotations: []model.ReviewAnnotation{
		{Kind: model.AnnotationKindEdit, StartBlock: "b1", EndBlock: "b1", LineStart: 3, LineEnd: 3,
			Quote: "It retries twice.", Body: "It retries three times."},
	}}
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("file = %q, %v; want %q", got, err, want)
	}
}

func TestReviewApplyWritesTheEditsOnce(t *testing.T) {
	want := strings.Replace(applyDoc, "twice", "three times", 1)
	for name, stored := range map[string]string{
		"relative path":    "docs/a.md",
		"path in worktree": "/Users/u/c/claudio/.worktrees/task-3/docs/a.md",
	} {
		t.Run(name, func(t *testing.T) {
			srv, path, out := applyFixture(t, applyReview(stored), applyDoc)
			if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
				t.Fatal(err)
			}
			wantFile(t, path, want)
			if got := out.String(); got != "wrote the edits of review #9 (1) to docs/a.md\n" {
				t.Errorf("output = %q", got)
			}
			out.Reset()
			if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
				t.Fatal(err)
			}
			wantFile(t, path, want)
			if got := out.String(); got != "docs/a.md already has the edits of review #9\n" {
				t.Errorf("second output = %q", got)
			}
		})
	}
}

func TestReviewApplyFromASubfolder(t *testing.T) {
	srv, path, _ := applyFixture(t, applyReview("docs/a.md"), applyDoc)
	t.Chdir(filepath.Dir(path))
	t.Setenv("HOME", filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(path))))) // the file is above the cwd, in ~/c
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
		t.Fatal(err)
	}
	wantFile(t, path, strings.Replace(applyDoc, "twice", "three times", 1))
}

func TestReviewApplyConflictLeavesTheFileAlone(t *testing.T) {
	file := strings.Replace(applyDoc, "It retries twice.", "It never retries.", 1)
	srv, path, _ := applyFixture(t, applyReview("docs/a.md"), file)
	err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, "")
	if err == nil || !strings.Contains(err.Error(), `docs/a.md was not changed`) || !strings.Contains(err.Error(), `"It retries three times."`) {
		t.Fatalf("err = %v", err)
	}
	wantFile(t, path, file)
}

func TestReviewApplyWithNothingToWrite(t *testing.T) {
	none := applyReview("docs/a.md")
	none.Annotations = nil
	srv, path, out := applyFixture(t, none, applyDoc)
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil || out.String() != "review #9 has no edits\n" {
		t.Fatalf("%q, %v", out.String(), err)
	}
	wantFile(t, path, applyDoc)
}

func TestReviewApplyErrors(t *testing.T) {
	srv, path, _ := applyFixture(t, applyReview(""), applyDoc)
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no id":          {[]string{"review-apply"}, "usage"},
		"bad id":         {[]string{"review-apply", "x"}, "not a review id"},
		"unknown review": {[]string{"review-apply", "8"}, "HTTP 404"},
		"no file":        {[]string{"review-apply", "9"}, "has no file"},
	} {
		if err := run(srv.URL, srv.Client(), c.args, ""); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
	wantFile(t, path, applyDoc)
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./cmd/claudio -run ReviewApply`
Expected: FAIL, `unknown subcommand "review-apply"`

- [ ] **Step 3: Write the command**

Create `cmd/claudio/reviewapply.go`:

```go
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"
)

// runReviewApply writes the user's edits of a review into the review's file in the current
// checkout. It commits nothing. On a conflict the file is left alone and the error names the
// passages; a file that already has the edits is left alone too.
func runReviewApply(baseURL string, client *http.Client, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: claudio review-apply <review-id>")
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("claudio review-apply: %q is not a review id", args[0])
	}
	var rv model.Review
	if err := getJSON(client, fmt.Sprintf("%s/api/reviews/%d", baseURL, id), &rv); err != nil {
		return err
	}
	edits := len(reviewfile.Edits(rv))
	if edits == 0 {
		fmt.Fprintf(stdout, "review #%d has no edits\n", id)
		return nil
	}
	if rv.Path == "" {
		return fmt.Errorf("claudio review-apply: review #%d has no file; get_review returns its edited text", id)
	}
	edited, err := reviewfile.EditedText(rv)
	if err != nil {
		return fmt.Errorf("claudio review-apply: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("claudio review-apply: %w", err)
	}
	file := documentHere(cwd, reviewfile.RepoPath(rv.App, rv.Path))
	home, _ := os.UserHomeDir()
	doc, err := reviewfile.Read(cwd, file, home) // the same path rules as publishing it
	if err != nil {
		return fmt.Errorf("claudio review-apply: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	merged, err := reviewfile.MergeEdits(ctx, doc.Content, rv.Content, edited)
	if err != nil {
		return fmt.Errorf("claudio review-apply: %s was not changed: %w", doc.Path, err)
	}
	if merged == doc.Content {
		fmt.Fprintf(stdout, "%s already has the edits of review #%d\n", doc.Path, id)
		return nil
	}
	if err := os.WriteFile(file, []byte(merged), 0o644); err != nil {
		return fmt.Errorf("claudio review-apply: %w", err)
	}
	fmt.Fprintf(stdout, "wrote the edits of review #%d (%d) to %s\n", id, edits, doc.Path)
	return nil
}

// documentHere finds a review's document in the checkout around cwd: a relative path starts at
// the folder it was published from, which is cwd or the checkout's root.
func documentHere(cwd, docPath string) string {
	if filepath.IsAbs(docPath) {
		return docPath
	}
	here := filepath.Join(cwd, docPath)
	if _, err := os.Stat(here); err == nil {
		return here
	}
	if out, err := exec.Command("git", "-C", cwd, "rev-parse", "--show-toplevel").Output(); err == nil {
		return filepath.Join(strings.TrimSpace(string(out)), docPath)
	}
	return here
}

func getJSON(c *http.Client, url string, out any) error {
	resp, err := c.Get(url)
	if err != nil {
		return fmt.Errorf("claudio: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("claudio: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("claudio: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return json.Unmarshal(data, out)
}
```

- [ ] **Step 4: Add it to the command line**

In `cmd/claudio/main.go`:

```diff
@@ -4,6 +4,7 @@
 //	claudio done [--summary "..."] [task-id]
 //	claudio add [--title "..."] <app> "<prompt>"
 //	claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C] [--json]
+//	claudio review-apply <review-id>
 //	claudio notify --title T [--link URL [--label L]]... [--failed] [--task N] <message>
 //	claudio stop-hook
 package main
@@ -50,7 +51,7 @@ func main() {
 
 func run(baseURL string, client *http.Client, args []string, envTaskID string) error {
 	if len(args) < 1 {
-		return fmt.Errorf("usage: claudio <done|add|review|notify|stop-hook> [args...]")
+		return fmt.Errorf("usage: claudio <done|add|review|review-apply|notify|stop-hook> [args...]")
 	}
 	switch args[0] {
 	case "done":
@@ -94,6 +95,8 @@ func run(baseURL string, client *http.Client, args []string, envTaskID string) e
 
 	case "review":
 		return runReview(baseURL, client, args[1:], envTaskID)
+	case "review-apply":
+		return runReviewApply(baseURL, client, args[1:])
 	case "notify":
 		return runNotify(baseURL, client, args[1:], envTaskID)
 	case "stop-hook":
```

- [ ] **Step 5: Document it**

In `README.md`, section "Agent tools":

```diff
@@ -212,7 +212,8 @@ any Mac (`--download` installs the published release instead). See the
 
 `ask_question`, `record_answer`, `open_questions`, `complete_task`, `add_to_queue`,
 `orchestrate_app`, `create_review` and `get_review`. There is also a small `claudio` CLI: `claudio done`,
-`claudio add <app> "<prompt>"`, `claudio review <file>` and `claudio notify`.
+`claudio add <app> "<prompt>"`, `claudio review <file>`, `claudio review-apply <review-id>` (writes the
+edits you made in a review into its file; safe to repeat) and `claudio notify`.
 
 ### Agent notifications (`claudio notify`)
 
```

- [ ] **Step 6: Run the tests**

Run: `go vet ./cmd/claudio && go test ./cmd/claudio`
Expected: `ok  	claudio/cmd/claudio`

- [ ] **Step 7: Commit**

```bash
git add cmd/claudio README.md
git commit -m "claudio review-apply: write a review's edits into its file"
```

### Task 3: Queue a pass whenever there are edits

**Files:**
- Modify: `internal/model/model.go`, `internal/store/orchestrate.go`, `internal/store/placement_order.go`, `internal/store/review_plan.go`, `internal/store/review_decide.go`, `internal/store/tasks.go`, `internal/api/runner.go`
- Modify: `internal/store/project_feedback_test.go` (new signature)
- Test: `internal/store/review_edits_decide_test.go`

Specs and other documents already queue a job on every approval. What is new: the job says `has_edits`, a plan with all its tasks queues a write-only job when there are edits, and a plan index is read with its edits.

`ClaimOrchestrateJobFor` takes a `JobSupport` instead of a row of booleans. After this task and until Task 4, jobs with edits stay queued, because no runner asks for them yet.


- [ ] **Step 1: Write the failing tests**

Create `internal/store/review_edits_decide_test.go`:

```go
package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// editLine stores an edit of a one-line block the way a save does.
func editLine(t *testing.T, s *Store, reviewID int64, block string, line int, quote, body string) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO review_annotations(review_id, kind, start_block, end_block, start_offset, end_offset,
		quote, line_start, line_end, body, source, created_at, updated_at) VALUES(?,?,?,?,-1,-1,?,?,?,?,?,?,?)`,
		reviewID, model.AnnotationKindEdit, block, block, quote, line, line, body, model.ReviewSourceIOS,
		s.Now().UnixMilli(), s.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
}

const editedDoc = "# Title\n\nOld words.\n"

func reviewWithEdit(t *testing.T, s *Store, path string) model.Review {
	t.Helper()
	r := mustCreate(t, s, reviewReq(path, editedDoc))
	editLine(t, s, r.ID, "b1", 3, "Old words.", "New words.")
	return r
}

func TestEveryDecisionWorksWithOnlyAnEdit(t *testing.T) {
	for _, c := range []struct{ decision, stored, status string }{
		{model.ReviewDecisionApproved, model.ReviewDecisionApprovedWithNote, model.ReviewStatusDecided},
		{model.ReviewDecisionApprovedWithNote, model.ReviewDecisionApprovedWithNote, model.ReviewStatusDecided},
		{model.ReviewDecisionRejected, model.ReviewDecisionRejected, model.ReviewStatusDecided},
		{model.ReviewDecisionChangesRequested, model.ReviewDecisionChangesRequested, model.ReviewStatusRevising},
	} {
		s, _ := newStore(t)
		r := reviewWithEdit(t, s, "docs/a.md")
		got, err := s.DecideReview(r.ID, decide(c.decision, ""), nopRevision)
		if err != nil || got.Decision != c.stored || got.Status != c.status {
			t.Errorf("%s: %+v, %v", c.decision, got, err)
			continue
		}
		job, err := s.OrchestrateJobForReview(r.ID)
		if c.stored == model.ReviewDecisionApprovedWithNote {
			if err != nil || !job.HasEdits {
				t.Errorf("%s: job %+v, %v", c.decision, job, err)
			}
		} else if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s queued %+v, %v", c.decision, job, err)
		}
	}
}

func TestJobsSayWhetherTheReviewHasEdits(t *testing.T) {
	for path, kind := range map[string]string{
		"docs/superpowers/specs/a-design.md": model.DocumentKindSpec,
		planA:                                model.DocumentKindPlan,
		"docs/notes.md":                      model.DocumentKindOther,
		"":                                   model.DocumentKindOther,
	} {
		s, _ := newStore(t)
		plain := approve(t, s, path, "# Other text", "")
		if job, err := s.OrchestrateJobForReview(plain.ID); err != nil || job.HasEdits {
			t.Errorf("%q without edits: %+v, %v", path, job, err)
		}
		r := reviewWithEdit(t, s, path)
		if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
			t.Fatal(err)
		}
		if job, err := s.OrchestrateJobForReview(r.ID); err != nil || !job.HasEdits || job.DocumentKind != kind {
			t.Errorf("%q with an edit: %+v, %v", path, job, err)
		}
	}
}

// A plan that has its tasks gets a pass that only writes the file. It takes no draft, settles
// none when it ends either way, and does not stand in for a later request for the plan.
func TestEditedPlanWithTasksQueuesAPassThatOnlyWrites(t *testing.T) {
	for _, failure := range []string{"", "conflict"} {
		s, now := newStore(t)
		addPlanTask(t, s, "claudio", model.TaskKindExecute, planA, model.TaskStatusDone)
		r := reviewWithEdit(t, s, planA)
		if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
			t.Fatal(err)
		}
		draft, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "place me"})
		if err != nil {
			t.Fatal(err)
		}
		job, err := s.OrchestrateJobForReview(r.ID)
		if err != nil || job.DocumentKind != model.DocumentKindEdits || job.DocumentPath != planA || !job.HasEdits ||
			!strings.Contains(job.Summary, "approved with edits") {
			t.Fatalf("job: %+v, %v", job, err)
		}
		// Its first turn may belong to the draft's own job; finish whatever comes before it.
		*now = now.Add(time.Second)
		var claimed *model.OrchestrateJob
		for range 3 {
			if claimed, err = s.ClaimOrchestrateJob("pc", time.Hour); err != nil || claimed == nil {
				t.Fatalf("claim: %+v, %v", claimed, err)
			}
			if claimed.ID == job.ID {
				break
			}
			if err := s.requeueJob(claimed.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET turn=id+1000 WHERE id=?`, claimed.ID); err != nil {
				t.Fatal(err)
			}
		}
		if claimed.ID != job.ID || claimed.PlaceTaskID != 0 {
			t.Fatalf("claimed: %+v", claimed)
		}
		if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Error: failure}); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetTask(draft.ID); !got.OrchestratorNeeded || got.OrchestratorError != "" {
			t.Errorf("failure %q: the draft was settled: %+v", failure, got)
		}
		done, _ := s.GetOrchestrateJob(job.ID)
		if want := map[string]string{"": model.OrchestrateDone, "conflict": model.OrchestrateFailed}[failure]; done.Status != want {
			t.Errorf("failure %q: job is %s", failure, done.Status)
		}
		if asked, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: planA}); err != nil || asked.ID == job.ID {
			t.Errorf("failure %q: asking for the plan returned %+v, %v", failure, asked, err)
		}
		if failure != "" {
			if again, err := s.RetryOrchestrateJob(job.ID); err != nil || again.Status != model.OrchestrateQueued || !again.HasEdits {
				t.Errorf("retry: %+v, %v", again, err)
			}
		}
	}
}

// The user removed the link to plan 2 from the index, so only plan 1 is implemented.
func TestApprovedIndexIsReadWithItsEdits(t *testing.T) {
	s, _ := newStore(t)
	const two = "[two](../superpowers/plans/2026-12-24-x-2.md)"
	r := mustCreate(t, s, reviewReq("docs/x/README.md", "[one](../superpowers/plans/2026-12-24-x-1.md)\n\n"+two+"\n"))
	editLine(t, s, r.ID, "b1", 3, two, "Plan 2 is dropped.")
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	job, err := s.OrchestrateJobForReview(r.ID)
	if err != nil || !strings.Contains(job.Summary, planA) || strings.Contains(job.Summary, planB) {
		t.Fatalf("job: %+v, %v", job, err)
	}
}

// An older runner would start from the text before the edits, so it is never handed such a job.
func TestJobWithEditsWaitsForARunnerThatWritesThem(t *testing.T) {
	s, _ := newStore(t)
	r := reviewWithEdit(t, s, "docs/superpowers/specs/a-design.md")
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	old := JobSupport{Documents: true, ProjectFeedback: true}
	if j, err := s.ClaimOrchestrateJobFor("old", time.Minute, old); err != nil || j != nil {
		t.Fatalf("old runner got %+v, %v", j, err)
	}
	if j, err := s.ClaimOrchestrateJobFor("new", time.Minute, supportsAll); err != nil || j == nil || *j.ReviewID != r.ID {
		t.Fatalf("new runner got %+v, %v", j, err)
	}
}
```

In `internal/store/project_feedback_test.go`, use the new signature:

```diff
@@ -100,12 +100,12 @@ func TestProjectFeedbackClaimCompatibilityAndNoPlaceTask(t *testing.T) {
 	}
 
 	// An older runner (projectFeedback=false) must not claim the project feedback job.
-	if old, err := s.ClaimOrchestrateJobFor("old-runner", time.Hour, true, false); err != nil || old != nil {
+	if old, err := s.ClaimOrchestrateJobFor("old-runner", time.Hour, JobSupport{Documents: true}); err != nil || old != nil {
 		t.Fatalf("old runner claimed project feedback: %+v err=%v", old, err)
 	}
 
 	// A new runner claims it with PlaceTaskID == 0 (leaving the unrelated draft alone).
-	got, err := s.ClaimOrchestrateJobFor("new-runner", time.Hour, true, true)
+	got, err := s.ClaimOrchestrateJobFor("new-runner", time.Hour, supportsAll)
 	if err != nil || got == nil || got.ID != fb.ID {
 		t.Fatalf("new runner claim: %+v err=%v", got, err)
 	}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store`
Expected: FAIL to build, `undefined: JobSupport`, `job.HasEdits undefined`

- [ ] **Step 3: Add the model fields**

In `internal/model/model.go`:

```diff
@@ -768,6 +768,7 @@ const (
 	DocumentKindSpec  = "spec"     // turn it into plans
 	DocumentKindPlan  = "plan"     // a plan or plan index: implement it
 	DocumentKindOther = "document" // anything else: decide what comes next, if anything
+	DocumentKindEdits = "edits"    // a plan that has its tasks: only write the user's edits to its file
 )
 
 // PlaceTasksSummary is the summary of a job that the server queued only because drafts wait for
@@ -794,6 +795,9 @@ type OrchestrateJob struct {
 	FinishedAt    *time.Time    `json:"finished_at,omitempty"`
 	SkippedEdges  []SkippedEdge `json:"skipped_edges,omitempty"` // suggested edges the server left out
 	ReviewID      *int64        `json:"review_id,omitempty"`     // the approved review that queued it
+	// HasEdits says that the user edited the review's text: before the pass, the runner writes the
+	// edits to the document's file in the app's main checkout and commits it.
+	HasEdits bool `json:"has_edits,omitempty"`
 	// InfoTaskID is set on the job that carries the user's feedback on a project revision: the
 	// information task of that revision. The feedback and the proposal are in Summary.
 	InfoTaskID int64 `json:"info_task_id,omitempty"`
```

- [ ] **Step 4: Mark and filter the jobs**

In `internal/store/orchestrate.go`:

```diff
@@ -26,12 +26,15 @@ const placeTasksSummary = model.PlaceTasksSummary
 const hasWork = `NOT (j.document_path='' AND j.project_id IS NULL AND j.summary=? AND NOT EXISTS (
 	SELECT 1 FROM tasks t WHERE t.app=j.app AND t.status='draft' AND t.orchestrator_needed=1))`
 
+// hasEdits is true for an orchestrate_jobs row j whose review the user edited.
+const hasEdits = `EXISTS(SELECT 1 FROM review_annotations ra WHERE ra.review_id=j.review_id AND ra.kind='` + model.AnnotationKindEdit + `')`
+
 const jobColumns = `j.id, j.app, j.document_path, j.summary, j.status, j.claimed_by, j.claimed_at,
 	j.lease_until, j.error, j.finished_at, j.skipped_edges, j.review_id, j.document_kind, j.created_at,
 	COALESCE(j.place_task_id, 0),
 	COALESCE((SELECT pr.info_task_id FROM project_revisions pr WHERE pr.job_id=j.id), 0),
 	COALESCE(j.project_id, 0),
-	COALESCE((SELECT pr.review_id FROM project_revisions pr WHERE pr.job_id=j.id), 0)`
+	COALESCE((SELECT pr.review_id FROM project_revisions pr WHERE pr.job_id=j.id), 0), ` + hasEdits
 
 // addOrchestrateColumns gives orchestrate_jobs its status and lease. It runs at every Open and
 // changes nothing the second time.
@@ -90,7 +93,8 @@ func (s *Store) addOrchestrateColumns() error {
 // for the same app and path, or the job its review's approval queued (unless it failed),
 // so a session that calls orchestrate_app after approving does not get the plans twice. A done
 // job of a DocumentKindOther document does not count: its pass may have created nothing, and
-// asking for the document by name then asks for more.
+// asking for the document by name then asks for more. Nor does any DocumentKindEdits job, which
+// creates nothing.
 func (s *Store) QueueOrchestrate(app string, req model.OrchestrateRequest) (model.OrchestrateJob, error) {
 	app = strings.TrimSpace(app)
 	if app == "" {
@@ -115,9 +119,9 @@ func (s *Store) QueueOrchestrate(app string, req model.OrchestrateRequest) (mode
 // findOrAddJob is QueueOrchestrate's lookups and insert. It must run inside inTx.
 func (s *Store) findOrAddJob(app string, req model.OrchestrateRequest) (model.OrchestrateJob, error) {
 	if req.DocumentPath != "" {
-		jobs, err := s.queryJobs(`WHERE j.app=? AND j.document_path=? AND (j.status IN ('queued','running')
+		jobs, err := s.queryJobs(`WHERE j.app=? AND j.document_path=? AND j.document_kind != ? AND (j.status IN ('queued','running')
 			OR (j.review_id IS NOT NULL AND j.status != 'failed' AND j.document_kind != ?)) ORDER BY j.id ASC LIMIT 1`,
-			app, req.DocumentPath, model.DocumentKindOther)
+			app, req.DocumentPath, model.DocumentKindEdits, model.DocumentKindOther)
 		if err != nil {
 			return model.OrchestrateJob{}, err
 		}
@@ -270,7 +274,7 @@ func (s *Store) OrchestrateJobForReview(reviewID int64) (model.OrchestrateJob, e
 // NextOrchestrateJob returns the queued job that ClaimOrchestrateJob would hand out next, or
 // nil. It changes nothing.
 func (s *Store) NextOrchestrateJob() (*model.OrchestrateJob, error) {
-	queue, err := queueOrder(s.db, true, true)
+	queue, err := queueOrder(s.db, supportsAll)
 	if err != nil {
 		return nil, err
 	}
@@ -289,22 +293,31 @@ func (s *Store) NextOrchestrateJob() (*model.OrchestrateJob, error) {
 // every app) or when nothing is queued. A running job whose lease has run out goes back to
 // queued first, so a runner that died mid-pass does not block the queue.
 func (s *Store) ClaimOrchestrateJob(runner string, lease time.Duration) (*model.OrchestrateJob, error) {
-	return s.claimJob(runner, lease, true, true)
+	return s.claimJob(runner, lease, supportsAll)
 }
 
-// ClaimOrchestrateJobFor is ClaimOrchestrateJob filtered by what the polling runner supports:
-// otherDocuments for DocumentKindOther jobs, projectFeedback for jobs with ProjectID.
-func (s *Store) ClaimOrchestrateJobFor(runner string, lease time.Duration, otherDocuments, projectFeedback bool) (*model.OrchestrateJob, error) {
-	return s.claimJob(runner, lease, otherDocuments, projectFeedback)
+// JobSupport is what the polling runner knows how to do. A job that needs something else stays
+// queued for a newer runner.
+type JobSupport struct {
+	Documents       bool // DocumentKindOther jobs
+	ProjectFeedback bool // jobs with ProjectID
+	ReviewEdits     bool // jobs with HasEdits: an older runner would go on with the text before the edits
+}
+
+var supportsAll = JobSupport{Documents: true, ProjectFeedback: true, ReviewEdits: true}
+
+// ClaimOrchestrateJobFor is ClaimOrchestrateJob filtered by what the polling runner supports.
+func (s *Store) ClaimOrchestrateJobFor(runner string, lease time.Duration, supports JobSupport) (*model.OrchestrateJob, error) {
+	return s.claimJob(runner, lease, supports)
 }
 
 // ClaimSpecOrPlanJob is ClaimOrchestrateJob for a runner from before DocumentKindOther, which
 // would implement such a document as if it were a plan. Those jobs stay queued.
 func (s *Store) ClaimSpecOrPlanJob(runner string, lease time.Duration) (*model.OrchestrateJob, error) {
-	return s.claimJob(runner, lease, false, false)
+	return s.claimJob(runner, lease, JobSupport{})
 }
 
-func (s *Store) claimJob(runner string, lease time.Duration, otherDocuments, projectFeedback bool) (*model.OrchestrateJob, error) {
+func (s *Store) claimJob(runner string, lease time.Duration, supports JobSupport) (*model.OrchestrateJob, error) {
 	now := s.Now().UnixMilli()
 	tx, err := s.begin()
 	if err != nil {
@@ -325,7 +338,7 @@ func (s *Store) claimJob(runner string, lease time.Duration, otherDocuments, pro
 		SELECT j.id FROM orchestrate_jobs j WHERE j.status='queued' AND NOT `+hasWork+`)`, placeTasksSummary); err != nil {
 		return nil, err
 	}
-	queue, err := queueOrder(tx, otherDocuments, projectFeedback)
+	queue, err := queueOrder(tx, supports)
 	if err != nil {
 		return nil, err
 	}
@@ -336,13 +349,14 @@ func (s *Store) claimJob(runner string, lease time.Duration, otherDocuments, pro
 	if err := takeTurn(tx, queue); err != nil {
 		return nil, err
 	}
-	// The pass that carries feedback on a revision or a whole project leaves every draft alone.
+	// The pass that carries feedback on a revision or a whole project leaves every draft alone, and
+	// so does the one that only writes edits.
 	if _, err := tx.Exec(`UPDATE orchestrate_jobs SET status='running', claimed_by=?, claimed_at=?, lease_until=?,
-		place_task_id=CASE WHEN orchestrate_jobs.project_id IS NOT NULL
+		place_task_id=CASE WHEN orchestrate_jobs.project_id IS NOT NULL OR orchestrate_jobs.document_kind=?
 			OR EXISTS(SELECT 1 FROM project_revisions pr WHERE pr.job_id=orchestrate_jobs.id) THEN NULL
 			ELSE (SELECT t.id FROM tasks t WHERE t.app=orchestrate_jobs.app AND `+awaitsPlacement+`
 				ORDER BY `+placementOrder+` LIMIT 1) END
-		WHERE id=?`, runner, now, now+lease.Milliseconds(), id); err != nil {
+		WHERE id=?`, runner, now, now+lease.Milliseconds(), model.DocumentKindEdits, id); err != nil {
 		return nil, err
 	}
 	if err := tx.Commit(); err != nil {
@@ -495,7 +509,7 @@ func (s *Store) ListOrchestrateJobs() ([]model.OrchestrateJob, error) {
 	if err != nil {
 		return nil, err
 	}
-	queue, err := queueOrder(s.db, true, true)
+	queue, err := queueOrder(s.db, supportsAll)
 	if err != nil {
 		return nil, err
 	}
@@ -537,7 +551,7 @@ func (s *Store) queryJobs(where string, args ...any) ([]model.OrchestrateJob, er
 		var created int64
 		if err := rows.Scan(&j.ID, &j.App, &j.DocumentPath, &j.Summary, &j.Status, &j.ClaimedBy, &claimed,
 			&lease, &j.Error, &finished, &skipped, &review, &j.DocumentKind, &created, &j.PlaceTaskID, &j.InfoTaskID,
-			&j.ProjectID, &j.RevisionReviewID); err != nil {
+			&j.ProjectID, &j.RevisionReviewID, &j.HasEdits); err != nil {
 			return nil, err
 		}
 		if skipped != "" {
```

In `internal/store/placement_order.go`:

```diff
@@ -83,15 +83,15 @@ type queuedJob struct {
 // queueOrder returns the queued jobs in the order they are claimed. Each job has a turn. The jobs that
 // only place drafts share theirs: the one for the app of the user's top draft takes the first of
 // those turns, and so on. Every other job (an approved document, feedback, somebody's
-// instructions) keeps its own. Without otherDocuments the jobs of model.DocumentKindOther are left out,
-// and without projectFeedback the jobs with project_id are left out.
+// instructions) keeps its own. The jobs that need something supports does not have are left out.
 func queueOrder(db interface {
 	Query(string, ...any) (*sql.Rows, error)
-}, otherDocuments, projectFeedback bool) ([]queuedJob, error) {
+}, supports JobSupport) ([]queuedJob, error) {
 	rows, err := db.Query(`SELECT j.id, `+jobTurn+`, `+hasWork+`,
 		CASE WHEN `+onlyPlaces+` THEN (SELECT MIN(`+placementOrder+`) FROM tasks t WHERE t.app=j.app AND `+awaitsPlacement+`) END
-		FROM orchestrate_jobs j WHERE j.status='queued' AND (? OR j.document_kind!=?) AND (? OR j.project_id IS NULL) ORDER BY `+jobTurn+` ASC`,
-		placeTasksSummary, placeTasksSummary, otherDocuments, model.DocumentKindOther, projectFeedback)
+		FROM orchestrate_jobs j WHERE j.status='queued' AND (? OR j.document_kind!=?) AND (? OR j.project_id IS NULL)
+		AND (? OR NOT `+hasEdits+`) ORDER BY `+jobTurn+` ASC`,
+		placeTasksSummary, placeTasksSummary, supports.Documents, model.DocumentKindOther, supports.ProjectFeedback, supports.ReviewEdits)
 	if err != nil {
 		return nil, err
 	}
```

- [ ] **Step 5: Queue the write-only job**

In `internal/store/review_plan.go`:

```diff
@@ -9,6 +9,7 @@ import (
 
 	"claudio/internal/model"
 	"claudio/internal/review"
+	"claudio/internal/reviewfile"
 )
 
 const plansDir = "docs/superpowers/plans/"
@@ -84,8 +85,9 @@ func outsideWorktree(p string) string {
 }
 
 // queuePlanReview queues the orchestrator pass that creates the tasks implementing the approved
-// plans, once per review. It queues nothing when every plan already has a live task. The
-// approval note, if any, is guidance for the work and travels in the job's summary.
+// plans, once per review. When every plan already has a live task it queues nothing, or, if the
+// user edited the text, a pass that only writes the edits to the file. The approval note, if any,
+// is guidance for the work and travels in the job's summary.
 func (s *Store) queuePlanReview(r model.Review, docPath string, plans []string, note string) error {
 	var todo []string
 	for _, p := range plans {
@@ -98,7 +100,11 @@ func (s *Store) queuePlanReview(r model.Review, docPath string, plans []string,
 		}
 	}
 	if len(todo) == 0 {
-		return nil
+		if len(reviewfile.Edits(r)) == 0 {
+			return nil
+		}
+		return s.queueReviewJob(r, model.DocumentKindEdits, docPath,
+			fmt.Sprintf("Plan review #%d (%s) approved with edits: write them to %s. Its tasks already exist", r.ID, r.Title, docPath))
 	}
 	summary := fmt.Sprintf("Plan review #%d (%s) approved: implement %s", r.ID, r.Title, strings.Join(todo, ", "))
 	if note = strings.TrimSpace(note); note != "" {
```

In `internal/store/review_decide.go`:

```diff
@@ -7,6 +7,7 @@ import (
 
 	"claudio/internal/lifecycle"
 	"claudio/internal/model"
+	"claudio/internal/reviewfile"
 )
 
 // DecideReview records the user's decision on an open review. First decision wins: on a review
@@ -18,7 +19,8 @@ import (
 //     When the review's path is a spec (docs/superpowers/specs/*-design.md), an orchestrator job
 //     with that document_path is queued for the review's app, once per review. So is one for an
 //     approved plan or plan index (PlanDocuments), unless live tasks implement its plans, and for
-//     any other approved document, whose pass decides what comes next.
+//     any other approved document, whose pass decides what comes next. When the user edited the
+//     text a job is always queued: the runner writes the edits to the file before the pass.
 //     A project revision (see project_revision.go) is instead applied, and neither its
 //     information task nor an orchestrator job is queued. Rejecting one leaves that task an
 //     ordinary draft, and changes_requested queues an orchestrator pass, not a revision task.
@@ -104,12 +106,18 @@ func (s *Store) DecideReview(id int64, d model.ReviewDecision, revision func(mod
 			return err
 		}
 		if d.Decision == model.ReviewDecisionApproved || d.Decision == model.ReviewDecisionApprovedWithNote {
+			// What was approved is the text with the user's edits. An index whose links the user
+			// edited names the plans that are left.
+			approved, err := reviewfile.EditedText(r)
+			if err != nil {
+				return err
+			}
 			// An approved document goes straight to the orchestrator: nobody has to hand it on.
 			if doc, ok := SpecDocumentPath(r.Path); ok {
 				if err := tx.queueSpecReview(r, doc, taskNote); err != nil {
 					return err
 				}
-			} else if doc, plans := PlanDocuments(r.Path, r.Content); doc != "" {
+			} else if doc, plans := PlanDocuments(r.Path, approved); doc != "" {
 				if err := tx.queuePlanReview(r, doc, plans, taskNote); err != nil {
 					return err
 				}
```

- [ ] **Step 6: Leave the drafts alone when it ends**

In `internal/store/tasks.go`:

```diff
@@ -1313,7 +1313,7 @@ func (s *Store) failPass(app string, jobID int64, errText string) error {
 		if err != nil {
 			return err
 		}
-		if job.ProjectID == 0 {
+		if job.ProjectID == 0 && job.DocumentKind != model.DocumentKindEdits {
 			if err := tx.settleDrafts(app, job, errText, false, nil); err != nil {
 				return err
 			}
@@ -1557,8 +1557,9 @@ func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.Sugge
 	if err := p.loadProjects(); err != nil {
 		return p.res, err
 	}
-	// A project feedback pass places no unrelated drafts, so it never settles them.
-	if job.ProjectID == 0 {
+	// A project feedback pass places no unrelated drafts, so it never settles them. Nor does one
+	// that only writes edits.
+	if job.ProjectID == 0 && job.DocumentKind != model.DocumentKindEdits {
 		// The orchestrator places one draft per pass, and a spec's pass may place none. The app's
 		// other drafts without a project then wait for the next pass. Only a pass that placed a
 		// draft that had no project (placedOne) keeps the others waiting: replacing a draft that
```

- [ ] **Step 7: Read what the runner supports**

In `internal/api/runner.go`:

```diff
@@ -10,6 +10,7 @@ import (
 	"time"
 
 	"claudio/internal/model"
+	"claudio/internal/store"
 )
 
 // DefaultMaxAgents is the cap on running agents when neither the max_agents setting nor
@@ -63,7 +64,8 @@ func (s *Server) orchestrateLease() time.Duration {
 // cap). ?can_run=0 says the runner is at a cap of its own (-slots). Neither cap holds back a task
 // the user forced.
 // ?runner= names the runner that claims an orchestrate job, and ?documents=1 says it knows the
-// jobs of approved documents that are neither a spec nor a plan. ?started=1 says the runner has
+// jobs of approved documents that are neither a spec nor a plan. ?review_edits=1 says it writes the
+// user's edits of a review to the file before the pass. ?started=1 says the runner has
 // just started and has no pass in flight, so a job it still holds is queued again first.
 func (s *Server) runnerNext(w http.ResponseWriter, r *http.Request) {
 	canRun := r.URL.Query().Get("can_run") != "0"
@@ -84,10 +86,13 @@ func (s *Server) runnerNext(w http.ResponseWriter, r *http.Request) {
 			s.publishPass(job)
 		}
 	}
-	otherDocuments := r.URL.Query().Get("documents") == "1"
-	projectFeedback := r.URL.Query().Get("project_feedback") == "1"
+	supports := store.JobSupport{
+		Documents:       r.URL.Query().Get("documents") == "1",
+		ProjectFeedback: r.URL.Query().Get("project_feedback") == "1",
+		ReviewEdits:     r.URL.Query().Get("review_edits") == "1",
+	}
 	claimJob := func(runner string, lease time.Duration) (*model.OrchestrateJob, error) {
-		return s.Store.ClaimOrchestrateJobFor(runner, lease, otherDocuments, projectFeedback)
+		return s.Store.ClaimOrchestrateJobFor(runner, lease, supports)
 	}
 	timeout := s.MaxWait
 	if secs, err := strconv.Atoi(r.URL.Query().Get("timeout")); err == nil && secs > 0 && time.Duration(secs)*time.Second < timeout {
```

- [ ] **Step 8: Run the tests**

Run: `go vet ./internal/store ./internal/api && go test ./internal/model ./internal/store ./internal/api`
Expected: `ok` for the three packages (about 30 s; they run at the same time)

- [ ] **Step 9: Commit**

```bash
git add internal/model internal/store internal/api/runner.go
git commit -m "store: queue a pass for every approval with edits"
```

### Task 4: The runner writes the file before the pass

**Files:**
- Create: `internal/runner/reviewedits.go`
- Modify: `internal/runner/runner.go`, `internal/runner/client.go`, `internal/runner/orchestrator.go`
- Modify: `internal/runner/client_test.go` (the poll's query)
- Test: `internal/runner/reviewedits_test.go`

`CommitReviewEdits` needs the checkout on `main`, the file committed there and no uncommitted or staged change in it. It commits with `git commit --only`, so other files keep their state, staged ones included. If the commit fails it puts the file back. If a runner stopped between writing and committing, the retry finds exactly the merged text and commits it.

A failure ends the job as failed with the reason, and the existing Retry queues it again.


- [ ] **Step 1: Write the failing tests**

Create `internal/runner/reviewedits_test.go`:

```go
package runner

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"claudio/internal/model"
	"claudio/internal/store"
)

const (
	planPath   = "docs/superpowers/plans/a-1.md"
	planText   = "# Plan\n\nIt retries twice.\n\n## More\n\nThe end.\n"
	planEdited = "# Plan\n\nIt retries three times.\n\n## More\n\nThe end.\n"
)

func planReview() model.Review {
	return model.Review{ID: 12, App: "demo", Path: planPath, Content: planText, Annotations: []model.ReviewAnnotation{
		{Kind: model.AnnotationKindEdit, StartBlock: "b1", EndBlock: "b1", LineStart: 3, LineEnd: 3,
			Quote: "It retries twice.", Body: "It retries three times."},
	}}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// planRepo is a repo on main with the plan committed.
func planRepo(t *testing.T) (repo, file string) {
	t.Helper()
	repo = initTestRepo(t)
	file = filepath.Join(repo, planPath)
	writeFile(t, file, planText)
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "plan")
	return repo, file
}

func commits(t *testing.T, repo string) string { return runGit(t, repo, "rev-list", "--count", "HEAD") }

func TestCommitReviewEditsCommitsOnlyTheFile(t *testing.T) {
	repo, file := planRepo(t)
	writeFile(t, filepath.Join(repo, "README.md"), "changed\n") // uncommitted
	writeFile(t, filepath.Join(repo, "staged.txt"), "new\n")
	runGit(t, repo, "add", "staged.txt")
	before := runGit(t, repo, "status", "--porcelain")
	ctx := context.Background()
	for range 2 { // the second time there is nothing to do
		if err := CommitReviewEdits(ctx, repo, planPath, planReview()); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, file); got != planEdited {
			t.Fatalf("file = %q", got)
		}
		if n := commits(t, repo); n != "3" {
			t.Fatalf("%s commits, want 3", n)
		}
	}
	if got := runGit(t, repo, "show", "--name-only", "--format=%s", "HEAD"); got != "Apply the user's edits from review #12\n\n"+planPath {
		t.Errorf("commit = %q", got)
	}
	if after := runGit(t, repo, "status", "--porcelain"); after != before {
		t.Errorf("other files: %q, were %q", after, before)
	}
}

func TestCommitReviewEditsKeepsNewerChanges(t *testing.T) {
	repo, file := planRepo(t)
	writeFile(t, file, strings.Replace(planText, "The end.", "Fin.", 1))
	runGit(t, repo, "commit", "-am", "newer")
	if err := CommitReviewEdits(context.Background(), repo, file, planReview()); err != nil { // absolute path
		t.Fatal(err)
	}
	if got := readFile(t, file); got != strings.Replace(planEdited, "The end.", "Fin.", 1) {
		t.Fatalf("file = %q", got)
	}
}

// A runner that stopped between writing and committing left the edits uncommitted.
func TestCommitReviewEditsFinishesAnInterruptedTry(t *testing.T) {
	repo, file := planRepo(t)
	writeFile(t, file, planEdited)
	if err := CommitReviewEdits(context.Background(), repo, planPath, planReview()); err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "" || commits(t, repo) != "3" {
		t.Fatalf("status %q, %s commits", got, commits(t, repo))
	}
}

func TestCommitReviewEditsRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		path string
		set  func(t *testing.T, repo, file string)
		want string
	}{
		"another branch": {planPath, func(t *testing.T, repo, _ string) { runGit(t, repo, "checkout", "-q", "-b", "topic") }, "is on topic, not on main"},
		"missing file":   {"docs/other.md", func(*testing.T, string, string) {}, "not on main yet"},
		"untracked file": {"docs/new.md", func(t *testing.T, repo, _ string) { writeFile(t, filepath.Join(repo, "docs/new.md"), planText) }, "not on main yet"},
		"uncommitted changes": {planPath, func(t *testing.T, _, file string) {
			writeFile(t, file, planText+"\nMine.\n")
		}, "uncommitted changes"},
		"staged changes": {planPath, func(t *testing.T, repo, file string) {
			writeFile(t, file, planText+"\nMine.\n")
			runGit(t, repo, "add", ".")
			writeFile(t, file, planText)
		}, "uncommitted changes"},
		"conflict": {planPath, func(t *testing.T, repo, file string) {
			writeFile(t, file, strings.Replace(planText, "It retries twice.", "It never retries.", 1))
			runGit(t, repo, "commit", "-am", "newer")
		}, `"It retries three times."`},
		"failing commit": {planPath, func(t *testing.T, repo, _ string) {
			runGit(t, repo, "config", "core.hooksPath", filepath.Join(repo, ".git", "hooks")) // over a global setting
			hook := filepath.Join(repo, ".git", "hooks", "pre-commit")
			writeFile(t, hook, "#!/bin/sh\necho no commits today >&2\nexit 1\n")
			if err := os.Chmod(hook, 0o755); err != nil {
				t.Fatal(err)
			}
		}, "no commits today"},
	} {
		t.Run(name, func(t *testing.T) {
			repo, file := planRepo(t)
			c.set(t, repo, file)
			text, status, n := readFile(t, file), runGit(t, repo, "status", "--porcelain"), commits(t, repo)
			err := CommitReviewEdits(context.Background(), repo, c.path, planReview())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if readFile(t, file) != text || runGit(t, repo, "status", "--porcelain") != status || commits(t, repo) != n {
				t.Error("the checkout changed")
			}
		})
	}
}

func TestCommitReviewEditsOutsideTheApp(t *testing.T) {
	repo, _ := planRepo(t)
	_, other := planRepo(t)
	if err := CommitReviewEdits(context.Background(), repo, other, planReview()); err == nil || !strings.Contains(err.Error(), "outside the app's checkout") {
		t.Fatalf("err = %v", err)
	}
	if readFile(t, other) != planText {
		t.Error("the other repo changed")
	}
}

// putEdit saves an edit of block b1 through the API, as the page does.
func putEdit(t *testing.T, base string, reviewID int64, html string) {
	t.Helper()
	body := `{"cell":null,"html":` + strconv.Quote(html) + `,"expected_updated_at":null,"source":"ios"}`
	req, err := http.NewRequest("PUT", base+"/api/reviews/"+strconv.FormatInt(reviewID, 10)+"/edits/b1", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("PUT edit: %d", resp.StatusCode)
	}
}

// editsRunner is a server, a runner whose fake clauto keeps its prompt in the file prompt and
// creates nothing, and the app demo with the plan on main.
func editsRunner(t *testing.T) (st *store.Store, ts *httptest.Server, r *Runner, file, prompt string) {
	t.Helper()
	st, ts = newTestAPI(t)
	repo, _ := planRepo(t)
	apps := t.TempDir()
	if err := os.Rename(repo, filepath.Join(apps, "demo")); err != nil {
		t.Fatal(err)
	}
	prompt = filepath.Join(apps, "prompt")
	fake := filepath.Join(apps, "clauto")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ncat > "+prompt+"\necho '{\"structured_output\":{\"summary\":\"ok\","+nothing+"}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r = &Runner{Client: NewClient(ts.URL, ts.Client()), Orchestrator: &Orchestrator{ClautoBin: fake}, AppsDir: apps, Machine: "pc", PollTimeoutS: 1}
	return st, ts, r, filepath.Join(apps, "demo", planPath), prompt
}

func approveEdited(t *testing.T, st *store.Store, base, path string) model.Review {
	t.Helper()
	rv, _, err := st.CreateReview(model.CreateReviewRequest{App: "demo", Path: path, Title: "Plan", Summary: "s", Content: planText})
	if err != nil {
		t.Fatal(err)
	}
	putEdit(t, base, rv.ID, "<p>It retries three times.</p>")
	if _, err := st.DecideReview(rv.ID, model.ReviewDecision{Decision: model.ReviewDecisionApproved, Source: model.ReviewSourceIOS}, nil); err != nil {
		t.Fatal(err)
	}
	return rv
}

func TestStepWritesTheEditsBeforeThePass(t *testing.T) {
	st, ts, r, file, prompt := editsRunner(t)
	rv := approveEdited(t, st, ts.URL, planPath)
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if got := readFile(t, file); got != planEdited {
		t.Fatalf("file = %q", got)
	}
	if got := readFile(t, prompt); !strings.Contains(got, planEdited) || strings.Contains(got, planText) {
		t.Error("the pass did not read the edited plan")
	}
	if job, err := st.OrchestrateJobForReview(rv.ID); err != nil || job.Status != model.OrchestrateDone {
		t.Fatalf("job: %+v, %v", job, err)
	}
}

func TestStepFailsThePassWhenTheEditsCannotBeWritten(t *testing.T) {
	st, ts, r, file, prompt := editsRunner(t)
	rv := approveEdited(t, st, ts.URL, planPath)
	writeFile(t, file, planText+"\nMine.\n")
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	job, err := st.OrchestrateJobForReview(rv.ID)
	if err != nil || job.Status != model.OrchestrateFailed || !strings.Contains(job.Error, "uncommitted changes") {
		t.Fatalf("job: %+v, %v", job, err)
	}
	if fileExists(prompt) {
		t.Fatal("the pass ran with the old text")
	}
	// The user discards the change and retries.
	writeFile(t, file, planText)
	if _, err := st.RetryOrchestrateJob(job.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if readFile(t, file) != planEdited || !fileExists(prompt) {
		t.Fatal("the retry did not write the edits and run the pass")
	}
}

func TestStepOnlyWritesTheFileOfAPlanWithTasks(t *testing.T) {
	st, ts, r, file, prompt := editsRunner(t)
	if _, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Kind: model.TaskKindExecute, PlanPath: planPath, Title: "Execute", Prompt: "go"}); err != nil {
		t.Fatal(err)
	}
	rv := approveEdited(t, st, ts.URL, planPath)
	// Creating the task queued a pass that places it; end that one so the edits come next.
	jobs, err := st.ListOrchestrateJobs()
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.ReviewID == nil {
			if _, err := st.FinishOrchestrateJob(j.ID, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if got := readFile(t, file); got != planEdited {
		t.Fatalf("plan = %q", got)
	}
	if fileExists(prompt) {
		t.Error("an agent ran")
	}
	if job, err := st.OrchestrateJobForReview(rv.ID); err != nil || job.Status != model.OrchestrateDone {
		t.Fatalf("job: %+v, %v", job, err)
	}
}

// Without a file there is nothing to write: the pass reads the edited text from the review.
func TestPassOfAReviewWithoutAFileReadsTheEditedText(t *testing.T) {
	st, ts, r, _, prompt := editsRunner(t)
	rv := approveEdited(t, st, ts.URL, "")
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if job, err := st.OrchestrateJobForReview(rv.ID); err != nil || job.Status != model.OrchestrateDone {
		t.Fatalf("job: %+v, %v", job, err)
	}
	if got := readFile(t, prompt); !strings.Contains(got, "\n"+planEdited) {
		t.Error("the pass did not read the edited text")
	}
}
```

In `internal/runner/client_test.go`:

```diff
@@ -53,7 +53,7 @@ func TestClientEndpoints(t *testing.T) {
 	ctx := context.Background()
 
 	w, err := c.NextWork(ctx, "pc", false, false, 10)
-	if err != nil || w.Kind != "none" || lastQuery != "can_run=0&documents=1&kills=1&project_feedback=1&runner=pc&timeout=10" {
+	if err != nil || w.Kind != "none" || lastQuery != "can_run=0&documents=1&kills=1&project_feedback=1&review_edits=1&runner=pc&timeout=10" {
 		t.Fatalf("NextWork: %+v %v query=%q", w, err, lastQuery)
 	}
 	running, err := c.ListRunningTasks(ctx, "pc")
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/runner -run "ReviewEdits|TestStep|NextWork|WithoutAFile"`
Expected: FAIL to build, `undefined: CommitReviewEdits`

- [ ] **Step 3: Write and commit the edits**

Create `internal/runner/reviewedits.go`:

```go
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
// main checkout, so that the pass and the work after it start from the text the user approved. A
// job without edits, or whose review has no file, needs nothing.
func (r *Runner) writeReviewEdits(ctx context.Context, job model.OrchestrateJob) error {
	if !job.HasEdits || job.ReviewID == nil || job.DocumentPath == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, editsTimeout)
	defer cancel()
	rv, err := r.Client.Review(ctx, *job.ReviewID)
	if err != nil {
		return fmt.Errorf("read the edits of review #%d: %w", *job.ReviewID, err)
	}
	docPath := reviewfile.RepoPath(job.App, job.DocumentPath)
	if err := CommitReviewEdits(ctx, filepath.Join(r.AppsDir, job.App), docPath, rv); err != nil {
		return fmt.Errorf("the edits of review #%d are not in %s: %w", rv.ID, docPath, err)
	}
	return nil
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
	file := docPath
	if !filepath.IsAbs(file) {
		file = filepath.Join(repoDir, file)
	}
	const notMerged = "the document is not on main yet: merge the branch that adds it, then retry"
	file, err = filepath.EvalSymlinks(file)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New(notMerged)
	} else if err != nil {
		return err
	}
	if repoDir, err = filepath.EvalSymlinks(repoDir); err != nil {
		return err
	}
	if !strings.HasPrefix(file, repoDir+string(filepath.Separator)) {
		return fmt.Errorf("the document is outside the app's checkout %s", repoDir)
	}
	root, err := gitOutput(ctx, filepath.Dir(file), "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	root = strings.TrimSpace(root)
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
	if err := os.WriteFile(file, []byte(want), 0o644); err != nil {
		return err
	}
	msg := fmt.Sprintf("Apply the user's edits from review #%d\n\nDocument: %s", rv.ID, rel)
	if _, err := gitOutput(ctx, root, "--literal-pathspecs", "commit", "--quiet", "--only", "-m", msg, "--", rel); err != nil {
		return errors.Join(err, os.WriteFile(file, []byte(committed), 0o644))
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
```

- [ ] **Step 4: Call it before the pass**

In `internal/runner/runner.go`:

```diff
@@ -244,7 +244,7 @@ func (r *Runner) Run(ctx context.Context) error {
 
 // Step fetches one work item from /api/runner/next and handles it. An orchestrate job runs in
 // the background, so merges and launches keep flowing during a pass; the server hands out
-// one job at a time.
+// one job at a time. The user's edits of the job's review are written first, in this call.
 func (r *Runner) Step(ctx context.Context) error {
 	r.init()
 	// At its own cap the runner still gets merges, orchestrate jobs and forced tasks.
@@ -270,6 +270,14 @@ func (r *Runner) Step(ctx context.Context) error {
 	case "orchestrate":
 		if work.OrchestrateJob != nil {
 			job := *work.OrchestrateJob
+			// Here and not in the background, so that no merge or launch uses the checkout meanwhile.
+			if err := r.writeReviewEdits(ctx, job); err != nil {
+				log.Printf("orchestrate job #%d (%s): %v", job.ID, job.App, err)
+				return r.Client.PostSuggestions(ctx, job.App, model.SuggestionsRequest{JobID: job.ID, Error: err.Error()})
+			}
+			if job.DocumentKind == model.DocumentKindEdits { // that was all of it
+				return r.Client.PostSuggestions(ctx, job.App, model.SuggestionsRequest{JobID: job.ID})
+			}
 			r.orch.Add(1)
 			r.orchN.Add(1)
 			go func() {
```

In `internal/runner/client.go`:

```diff
@@ -56,6 +56,7 @@ func (c *Client) NextWork(ctx context.Context, runner string, canRun, started bo
 		q.Set("kills", "1")            // this runner handles "kill" work
 		q.Set("documents", "1")        // and jobs with a model.DocumentKindOther document
 		q.Set("project_feedback", "1") // and jobs with model.OrchestrateJob.ProjectID
+		q.Set("review_edits", "1")     // and jobs with model.OrchestrateJob.HasEdits
 		if started {
 			q.Set("started", "1") // a job it still holds died with its last process
 		}
```

- [ ] **Step 5: Read other documents with their edits**

In `internal/runner/orchestrator.go`, `readDocument` takes a document that is neither a spec nor a plan from its review:

```diff
@@ -559,8 +559,8 @@ func documentKind(job model.OrchestrateJob) string {
 
 // readDocument returns the text of the job's document, or "" when it attaches none. A spec or a
 // plan is read from the repo, where its tasks will read it. Any other document comes from its
-// review: that is the text the user approved, and it may have no file here (published as content,
-// or committed only on a branch or in a worktree that is gone).
+// review: that is the text the user approved, with their edits, and it may have no file here
+// (published as content, or committed only on a branch or in a worktree that is gone).
 func (o *Orchestrator) readDocument(ctx context.Context, repoDir string, job model.OrchestrateJob) (string, error) {
 	switch documentKind(job) {
 	case "":
@@ -573,11 +573,15 @@ func (o *Orchestrator) readDocument(ctx context.Context, repoDir string, job mod
 		if err != nil {
 			return "", fmt.Errorf("read the approved document from review #%d: %w", *job.ReviewID, err)
 		}
+		text, err := reviewfile.EditedText(r)
+		if err != nil {
+			return "", err
+		}
 		if r.Path == "" && len(r.Images) > 0 { // published as content: its images have no files
-			return r.Content + "\n\n## Images of the Approved Document\nThe document's references are served at these addresses; a task that needs one downloads it from there.\n" +
+			return text + "\n\n## Images of the Approved Document\nThe document's references are served at these addresses; a task that needs one downloads it from there.\n" +
 				reviewfile.ImageList(r.Images), nil
 		}
-		return r.Content, nil
+		return text, nil
 	}
 	docPath := job.DocumentPath
 	if !filepath.IsAbs(docPath) && repoDir != "" {
```

- [ ] **Step 6: Run the tests**

Run: `go vet ./internal/runner && go test ./internal/runner`
Expected: `ok  	claudio/internal/runner` (about 10 s)

- [ ] **Step 7: Commit**

```bash
git add internal/runner
git commit -m "runner: write a review's edits to main before its pass"
```

### Task 5: The approval note and the revision prompt

**Files:**
- Modify: `internal/api/review_prompt.go`, `internal/api/review_decide.go`
- Test: `internal/api/review_edits_decide_test.go`

`review.Feedback` (plan 1) lists each edit with its text before and after. This task gives it the line numbers of the edited document, says who writes the edits, and makes `review-apply` the revision task's first step.

`feedbackFor` stays as it is: plan 2 uses it for the agent that replaces an open review.


- [ ] **Step 1: Write the failing tests**

Create `internal/api/review_edits_decide_test.go`:

```go
package api

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

const introEdited = "A new intro."

// editIntro replaces the paragraph "Intro paragraph." of specV1 as the page does.
func editIntro(t *testing.T, e *reviewEnv, r model.Review) {
	t.Helper()
	body := map[string]any{"cell": nil, "html": "<p>" + introEdited + "</p>", "expected_updated_at": nil, "source": "ios"}
	if c := e.call(t, "PUT", "/api/reviews/"+itoa(r.ID)+"/edits/b1", body, nil); c != 200 {
		t.Fatalf("edit: %d", c)
	}
}

func TestApprovalNoteListsTheEdits(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	editIntro(t, e, r)
	var got model.Review
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "ios"}, &got); c != 200 || got.Decision != model.ReviewDecisionApprovedWithNote {
		t.Fatalf("approve: %d %+v", c, got)
	}
	after, err := e.st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	job, err := e.st.OrchestrateJobForReview(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	for where, note := range map[string]string{"task": after.ApprovalNote, "job": job.Summary} {
		for _, want := range []string{"Intro paragraph.", introEdited, "Claudio writes them to the file", "do not apply them again"} {
			if !strings.Contains(note, want) {
				t.Errorf("the %s's note is missing %q:\n%s", where, want, note)
			}
		}
	}
}

func TestSendFeedbackWithOnlyAnEdit(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	editIntro(t, e, r)
	var got model.Review
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "source": "ios"}, &got); c != 200 || got.RevisionTaskID == nil {
		t.Fatalf("feedback: %d %+v", c, got)
	}
	task, err := e.st.GetTask(*got.RevisionTaskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1. Before anything else, run `~/.local/bin/claudio review-apply " + itoa(r.ID) + "`", "Intro paragraph.", introEdited} {
		if !strings.Contains(task.Prompt, want) {
			t.Errorf("prompt is missing %q:\n%s", want, task.Prompt)
		}
	}
}

func TestRejectWithOnlyAnEditWritesNothing(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	editIntro(t, e, r)
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "rejected", "source": "ios"}, nil); c != 200 {
		t.Fatalf("reject: %d", c)
	}
	if after, _ := e.st.GetTask(task.ID); after.ApprovalNote != "" {
		t.Errorf("approval note = %q", after.ApprovalNote)
	}
	if jobs := docJobsOf(t, e); len(jobs) != 0 {
		t.Errorf("jobs: %+v", jobs)
	}
}

// frozenEdits is a review with an edit that adds two lines and a comment below it.
func frozenEdits(path string) model.Review {
	return model.Review{ID: 5, Version: 1, Title: "Spec", App: "claudio", Path: path, Content: specV1, Annotations: []model.ReviewAnnotation{
		{Kind: model.AnnotationKindEdit, StartBlock: "b1", EndBlock: "b1", LineStart: 3, LineEnd: 3,
			Quote: "Intro paragraph.", Body: "First.\n\nSecond."},
		{Kind: model.AnnotationKindComment, StartBlock: "b3", EndBlock: "b3", LineStart: 7, LineEnd: 7,
			Quote: "The design is simple.", Body: "Say how."},
	}}
}

func TestRevisionPromptWithEditsAndAFile(t *testing.T) {
	p := revisionPrompt(frozenEdits("docs/spec.md"))
	for _, want := range []string{
		"1. Before anything else, run `~/.local/bin/claudio review-apply 5` in this checkout.",
		"resolve the conflict in the reviewer's favor",
		"\n2. Revise the document",
		"Keep the reviewer's wording exactly, except where another comment of theirs asks for a change.",
		"\n3. Commit the revised file",
		"\n4. Call the `create_review` tool with review_id: 5, path: \"docs/spec.md\"",
		"\n5. Call `complete_task`",
		"(line 9)", // the comment, two lines below where it was
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "(line 7)") {
		t.Errorf("the comment has its line in the unedited text:\n%s", p)
	}
}

func TestRevisionPromptWithEditsAndNoFile(t *testing.T) {
	p := revisionPrompt(frozenEdits(""))
	for _, want := range []string{
		"with the reviewer's own edits already in it",
		"\n1. Revise the document",
		"Keep the reviewer's wording exactly",
		"2. Do not touch any file.",
		"\n## Edited document\n\n```markdown\n# Spec\n\nFirst.\n\nSecond.\n\n## Design\n\nThe design is simple.\n```\n",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "review-apply") || strings.Contains(p, "## Original document") {
		t.Errorf("prompt:\n%s", p)
	}
}

func TestRevisionPromptWithoutEditsIsAsBefore(t *testing.T) {
	r := frozenEdits("docs/spec.md")
	r.Annotations = r.Annotations[1:]
	p := revisionPrompt(r)
	if strings.Contains(p, "review-apply") || strings.Contains(p, "wording") || !strings.Contains(p, "\n1. Revise the document") || !strings.Contains(p, "(line 7)") {
		t.Errorf("prompt:\n%s", p)
	}
}

func TestApprovalNoteOfAReviewWithoutAFile(t *testing.T) {
	note := approvalNote(frozenEdits(""), model.ReviewDecisionApprovedWithNote, "")
	if !strings.Contains(note, "`get_review` returns the text with the edits in it") || strings.Contains(note, "writes them to the file") {
		t.Errorf("note:\n%s", note)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api -run "Edit|ApprovalNote|RevisionPrompt"`
Expected: FAIL to build, `undefined: approvalNote`

- [ ] **Step 3: Write the note and the prompt**

In `internal/api/review_prompt.go`:

```diff
@@ -31,6 +31,41 @@ func feedbackFor(r model.Review, decision, note string) string {
 	})
 }
 
+// decisionFeedback is feedbackFor with the line numbers of the edited document, which is what the
+// file holds by the time an agent reads the feedback.
+func decisionFeedback(r model.Review, decision, note string) string {
+	answers, _ := review.Answers(r.Content, r.AnswerPicks())
+	annotations := toFeedbackAnnotations(r.Annotations)
+	// The decision is refused when the edits do not apply, so there is no error to report here.
+	if lines, err := reviewfile.EditedLines(r); err == nil {
+		for i := range annotations {
+			a := &annotations[i]
+			a.LineStart, a.LineEnd = lines(a.LineStart, a.LineEnd)
+		}
+		for i := range answers {
+			a := &answers[i]
+			a.LineStart, a.LineEnd = lines(a.LineStart, a.LineEnd)
+		}
+	}
+	return review.Feedback(review.FeedbackInput{
+		Path: r.Path, Version: r.Version, Decision: decision, Note: note, Answers: answers, Annotations: annotations,
+	})
+}
+
+// approvalNote is what the linked task and the orchestrator pass get when the user approves with a
+// note, comments, answers or edits. The edits are listed with their text before and after, so it
+// says who writes them: nobody may apply them a second time.
+func approvalNote(r model.Review, decision, note string) string {
+	out := decisionFeedback(r, decision, note)
+	switch {
+	case len(reviewfile.Edits(r)) == 0:
+		return out
+	case r.Path == "":
+		return out + "\nThe user made the edits above in the document's text. This review has no file: `get_review` returns the text with the edits in it. Use that text and keep the user's wording.\n"
+	}
+	return out + "\nThe user made the edits above in the document's text. Claudio writes them to the file and commits it before any planning, so do not apply them again. Keep the user's wording.\n"
+}
+
 // fenceFor returns a backtick fence longer than any run of backticks in s, so s can be wrapped
 // in it without ending the block early.
 func fenceFor(s string) string {
@@ -50,39 +85,59 @@ func fenceFor(s string) string {
 
 // revisionPrompt is the self-contained prompt of the revision task queued by "Send feedback"
 // (spec section 6). r is the frozen review: status revising, annotations included. The agent
-// revises the file, commits, publishes the next version with create_review and finishes.
+// puts the user's edits in the file, revises it, commits, publishes the next version with
+// create_review and finishes. The edits must apply (reviewfile.EditedText).
 func revisionPrompt(r model.Review) string {
 	var b strings.Builder
+	step := 0
+	next := func(format string, args ...any) {
+		step++
+		fmt.Fprintf(&b, "%d. "+format+"\n", append([]any{step}, args...)...)
+	}
+	edited := len(reviewfile.Edits(r)) > 0
+	content := r.Content
+	if text, err := reviewfile.EditedText(r); err == nil {
+		content = text
+	}
 	fmt.Fprintf(&b, "You are revising a document after the reviewer's feedback on review #%d (version %d), \"%s\", in the app %s.\n\n",
 		r.ID, r.Version, r.Title, r.App)
-	if r.Path != "" {
+	switch {
+	case r.Path != "":
 		fmt.Fprintf(&b, "The document is the file `%s` in this checkout.\n\n", r.Path)
-	} else {
+	case edited:
+		b.WriteString("This review has no file: the markdown, with the reviewer's own edits already in it, is embedded at the end of this prompt.\n\n")
+	default:
 		b.WriteString("This review has no file: the original markdown is embedded at the end of this prompt.\n\n")
 	}
 	b.WriteString("What to do:\n\n")
-	b.WriteString("1. Revise the document so that it addresses every item of feedback below and the general note.\n")
+	if edited && r.Path != "" {
+		next("Before anything else, run `~/.local/bin/claudio review-apply %d` in this checkout. It writes the reviewer's own edits into the file; running it again changes nothing. If it reports a conflict it has written nothing: make every edit listed in the feedback by hand, and resolve the conflict in the reviewer's favor.", r.ID)
+	}
+	next("Revise the document so that it addresses every item of feedback below and the general note.")
+	if edited {
+		b.WriteString("   The items that show the reviewer's edits are already done by then. Keep the reviewer's wording exactly, except where another comment of theirs asks for a change. Line numbers refer to the edited document.\n")
+	}
 	if len(r.Answers) > 0 {
 		b.WriteString("   Treat a checked option as the reviewer's decision: write it into the document and remove that question's `radio` or `checkbox` block. Leave a question marked \"Not answered\" in place unless other feedback settles it.\n")
 	}
-	hasImages := len(review.Images(r.Content)) > 0
+	hasImages := len(review.Images(content)) > 0
 	if hasImages {
 		b.WriteString("   Where the reviewer picked an option that has an image, keep that image in the document as the decision, and remove the rejected options' images from the text.\n")
 	}
 	if r.Path != "" {
-		fmt.Fprintf(&b, "2. Commit the revised file on this worktree branch; do not merge and do not push.\n")
-		fmt.Fprintf(&b, "3. Call the `create_review` tool with review_id: %d, path: %q, a summary of the document and a concise change_summary of what you changed.\n", r.ID, r.Path)
+		next("Commit the revised file on this worktree branch; do not merge and do not push.")
+		next("Call the `create_review` tool with review_id: %d, path: %q, a summary of the document and a concise change_summary of what you changed.", r.ID, r.Path)
 	} else {
 		if hasImages {
-			b.WriteString("2. Do not commit anything. Only for a new or redrawn image, write the file in this checkout under a new name, reference it, and delete it after `create_review` has uploaded it.\n")
+			next("Do not commit anything. Only for a new or redrawn image, write the file in this checkout under a new name, reference it, and delete it after `create_review` has uploaded it.")
 		} else {
-			b.WriteString("2. Do not touch any file.\n")
+			next("Do not touch any file.")
 		}
-		fmt.Fprintf(&b, "3. Call the `create_review` tool with review_id: %d, content: <the full revised markdown>, a summary of the document and a concise change_summary of what you changed.\n", r.ID)
+		next("Call the `create_review` tool with review_id: %d, content: <the full revised markdown>, a summary of the document and a concise change_summary of what you changed.", r.ID)
 	}
-	b.WriteString("4. Call `complete_task`. Do not wait for the reviewer to approve: the next version arrives as a new push notification.\n\n")
-	b.WriteString("## Reviewer feedback\n\n")
-	b.WriteString(feedbackFor(r, model.ReviewDecisionChangesRequested, r.Note))
+	next("Call `complete_task`. Do not wait for the reviewer to approve: the next version arrives as a new push notification.")
+	b.WriteString("\n## Reviewer feedback\n\n")
+	b.WriteString(decisionFeedback(r, model.ReviewDecisionChangesRequested, r.Note))
 	b.WriteString("\n")
 	if r.Path == "" {
 		if len(r.Images) > 0 {
@@ -93,8 +148,12 @@ func revisionPrompt(r model.Review) string {
 			b.WriteString(". To keep an image, repeat its reference exactly as written: `create_review` reuses it while no file is at that path.\n\n")
 			b.WriteString(reviewfile.ImageList(r.Images))
 		}
-		fence := fenceFor(r.Content)
-		fmt.Fprintf(&b, "\n## Original document\n\n%smarkdown\n%s\n%s\n", fence, strings.TrimRight(r.Content, "\n"), fence)
+		heading := "Original document"
+		if edited {
+			heading = "Edited document"
+		}
+		fence := fenceFor(content)
+		fmt.Fprintf(&b, "\n## %s\n\n%smarkdown\n%s\n%s\n", heading, fence, strings.TrimRight(content, "\n"), fence)
 	}
 	return b.String()
 }
```

- [ ] **Step 4: Use them in the decision**

In `internal/api/review_decide.go`:

```diff
@@ -7,6 +7,7 @@ import (
 	"strings"
 
 	"claudio/internal/model"
+	"claudio/internal/reviewfile"
 	"claudio/internal/store"
 )
 
@@ -47,6 +48,7 @@ func (s *Server) revisionProject(r model.Review) *int64 {
 //	                                  a spec (docs/superpowers/specs/*-design.md) also queues one
 //	                                  orchestrator job with document_path set to it, and so does
 //	                                  any other document, unless it is a plan that has its tasks
+//	                                  and no edits
 //	rejected                      -> review decided, linked task approval_status=rejected
 //	changes_requested             -> review revising, a queued revision task is created atomically
 //
@@ -75,7 +77,7 @@ func (s *Server) decideReview(w http.ResponseWriter, r *http.Request) {
 		if d.Decision == model.ReviewDecisionRejected || (d.Note == "" && len(r.Annotations) == 0 && len(r.Answers) == 0) {
 			return d.Note
 		}
-		return feedbackFor(r, d.Decision, d.Note)
+		return approvalNote(r, d.Decision, d.Note)
 	}
 	if is, err := s.Store.IsRevisionReview(id); err != nil {
 		reviewErr(w, err)
@@ -86,6 +88,9 @@ func (s *Server) decideReview(w http.ResponseWriter, r *http.Request) {
 	}
 	project := s.revisionProject(before)
 	revision := func(frozen model.Review) (model.CreateTaskRequest, error) {
+		if _, err := reviewfile.EditedText(frozen); err != nil { // the prompt is built from it
+			return model.CreateTaskRequest{}, err
+		}
 		for i := range frozen.Images { // the store leaves the address to the API
 			frozen.Images[i].URL = s.ReviewBaseURL + reviewImagesPath + frozen.Images[i].SHA256
 		}
```

- [ ] **Step 5: Run the tests**

Run: `go vet ./internal/api && go test ./internal/api`
Expected: `ok  	claudio/internal/api` (about 30 s), with the older revision prompt tests unchanged

- [ ] **Step 6: Commit**

```bash
git add internal/api
git commit -m "api: list the edits in the approval note and the revision prompt"
```

### Task 6: Check the whole

- [ ] **Step 1: Run everything**

Run: `gofmt -l cmd/claudio internal/reviewfile internal/runner internal/store internal/model; go vet ./... && go test ./...`
Expected: no file names and no `FAIL` (about 35 s; Go runs the packages in parallel)

- [ ] **Step 2: Try the command by hand on a review without edits**

Run, with the id of any existing review: `go run ./cmd/claudio review-apply <id>`
Expected: `review #<id> has no edits`, and `git status --short` prints nothing.

- [ ] **Step 3: Check the tree**

Run: `git status --short`
Expected: no output.

The server, the runner and the `claudio` command must be deployed together, by the project's deploy task. The revision task calls `~/.local/bin/claudio`, so every machine that runs tasks needs the new command. A server deployed before its runner is safe: jobs with edits wait in the queue.

## Known limit

A draft task linked to the review is approved in the same moment as the review. If another orchestrator pass holds the only slot, that task may start before the edits reach `main`; its approval note still lists them with their text before and after.
