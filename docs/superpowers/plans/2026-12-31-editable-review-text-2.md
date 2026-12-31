# Editable Review Text, Plan 2 of 4: Storage, API and get_review

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store the user's edits of a document review on the server, take them through `PUT /api/reviews/{id}/edits/{block}`, and give every reader of the review the edited text.

**Architecture:** An edit is a `review_annotations` row of the new kind `edit`, at most one per top-level block, holding the block's original markdown (`quote`) and its new markdown (`body`). The handler converts the page's HTML with plan 1's `review.ConvertEdit`; `Store.SetEdit` does the stale check and the write in one transaction. `Store.GetReview` fills `EditedContent`, so the API, the diff, the feedback and the tools all read one value.

**Tech Stack:** Go (`net/http`, `database/sql` with SQLite), goldmark through `internal/review`, the Go MCP SDK in `internal/proxy`.

**Spec:** `docs/superpowers/specs/2026-12-31-editable-review-text-design.md`, sections 5 ("Storing an edit", and "Comments on edited text" for the server), 6 ("Other endings") and 7 (the `internal/store`, `internal/model`, `internal/api` and `internal/proxy` rows).

---

## Before you start

**Plan 1 must be merged first** (`docs/superpowers/plans/2026-12-31-editable-review-text-1.md`). Check:

```bash
go doc ./internal/review Edit; go doc ./internal/review ApplyEdits; go doc ./internal/review ConvertEdit; go doc ./internal/review RenderEditedBlock; go doc ./internal/review ErrUnconvertible
```

Expected: all five exist. If one is missing, stop: this plan cannot start.

The code below was compiled and tested against simple stand-ins for those functions, because plan 1 was still being written. It relies on this behavior. If a test fails on one of these points, adapt this plan's caller or test to what plan 1 really does; do not change plan 1's code.

- `ApplyEdits` accepts a `Quote` that is the block's lines exactly as written, without the last line's ending (`review.Source`, Task 1). It keeps that line ending in the document.
- `ConvertEdit` returns its `blockMarkdown` unchanged when the HTML has the same text and formatting. This is what makes a repeated save harmless.
- `ConvertEdit` returns `""` when all the text of a paragraph, title, list, quote or code block was deleted. If plan 1 keeps something there, such as link definitions that belong to the block's lines, the code still works; only `TestDeletingAndRevertingABlock` looks at it, with a block that has none.
- `ConvertEdit` numbers a table's cells from 0 in reading order, the header first, and answers `ErrUnconvertible` for a cell that does not exist. Only the tests depend on the numbering.
- `RenderEditedBlock` returns empty `HTML` for empty markdown.

**Not in this plan:** `claudio review-apply`, the runner, the pass queued on approval, the wording of the approval note and the revision task's prompt (plan 3); the web page and `internal/api/reviewui/devserver` (plan 4). The apps need no change, so there is nothing to deploy to the phone.

## What plans 3 and 4 rely on

`PUT /api/reviews/{id}/edits/{block}`, `Content-Type: application/json`:

```json
{"cell": null, "html": "<p>…</p>", "expected_updated_at": null, "source": "ios"}
```

| Answer | When | Body |
|---|---|---|
| 200 | Saved, removed, or a repeat of a save | `{"annotation": {…} or null, "block": {…}}` |
| 409 | The block's edit is not the expected one | `{"error": "…", "code": "stale", "annotation": {…} or null, "block": {…}}` |
| 409 | The review is not open | `{"error": "…"}`, without `code` |
| 404 | No such review or block | `{"error": "…"}` |
| 413 | The request is over 1 MiB | `{"error": "…"}` |
| 422 | The HTML cannot be converted, the new text is over 64 KiB, the block is a question or a horizontal line, `cell` is missing for a table or given for another block, the review is full (500 annotations), or it is a project revision | `{"error": "…"}` |

- `annotation` is null when the block has its original text: the edit was removed, or, in a 409, reverted on another device.
- `block` has the shape of an entry of `blocks`. Its `id`, `kind`, `level`, `line_start` and `line_end` are always the original block's; only `html` follows the edit, and it is `""` for a deleted block.
- `DELETE /api/reviews/{id}/annotations/{aid}` reverts an edit (204, no body). The page gets the original block by reading the review again.
- Hub events are the existing `review.annotation.created`, `.updated` and `.deleted`, with `kind: "edit"`.
- `GET /api/reviews/{id}` adds `editable` (true while the review is open and is not a project revision; absent otherwise) and `edited_content` (only when there are edits). `blocks` are drawn with the edits; `content` never changes.
- A decision's `seen` must list edits as well as comments, or it answers 409 `stale`.

Go names: `model.AnnotationKindEdit`, `model.MaxEditBody`, `model.EditInput`, `model.EditResult`, `model.EditConflict`, `Review.EditedContent`, `Review.Editable`, `Review.TextWithEdits()`, `store.BlockEdit`, `Store.SetEdit`, `store.EditOf`, `store.SameEdit`, `review.Source`, `review.KindEdit`.

Two notes for plan 3:

- **Read the text with `Review.TextWithEdits()`, not `EditedContent`.** `EditedContent` is `""` both without edits and when the edits delete the whole document; the method tells them apart. `Store.GetReview` fills it, so it is also right inside `DecideReview`, its `ApprovalNote` and its `revision` callback.
- `review.Feedback` already lists edits before and after, so approval notes and revision prompts contain them from this plan on. Their line numbers are those of the reviewed text. Plan 3 adds the instructions around them, and the shift to the edited document's lines for "Send feedback".

## Files

| File | Responsibility |
|---|---|
| `internal/model/review.go` | The kind, its limit, the request and answer types, `EditedContent`, `Editable`, `TextWithEdits` |
| `internal/review/source.go` (new) | A block's markdown exactly as written |
| `internal/review/feedback.go` | Edits in the feedback |
| `internal/store/reviews.go` | The unique index; `GetReview` fills `EditedContent` |
| `internal/store/review_annotations.go` | Shared insert and checks; `PATCH` refuses edits |
| `internal/store/review_edits.go` (new) | `SetEdit` and the edited text |
| `internal/api/review_edits.go` (new) | The `PUT` handler, drawing an edited block, who may edit |
| `internal/api/reviews.go`, `review_publish.go` | The route, redrawn blocks, diff base, feedback for a publishing agent |
| `internal/proxy/review.go` | `get_review` returns the edited text |
| `cmd/claudio/main.go` | One message: the user may have edited the replaced version |

---

### Task 1: The model, a block's source, and edits in the feedback

**Files:**
- Modify: `internal/model/review.go`, `internal/review/feedback.go`
- Create: `internal/review/source.go`
- Test: `internal/review/source_test.go`, `internal/review/feedback_test.go`

If plan 1 already exports a function that returns a block's lines without the last line ending, use it in place of `Source` here and in Task 3, and skip `source.go` and its test.

- [ ] **Step 1: Write the failing tests**

Create `internal/review/source_test.go`:

```go
package review

import "testing"

func TestSourceIsTheLinesAsWritten(t *testing.T) {
	for _, c := range []struct {
		src         string
		first, last int
		want        string
	}{
		{"# A\n\none\ntwo\n\nend\n", 3, 4, "one\ntwo"},
		{"# A\r\n\r\none\r\ntwo\r\n", 3, 4, "one\r\ntwo"},
		{"no line ending", 1, 1, "no line ending"},
	} {
		if got := Source(c.src, c.first, c.last); got != c.want {
			t.Errorf("Source(%q, %d, %d) = %q, want %q", c.src, c.first, c.last, got, c.want)
		}
	}
}
```

Change `internal/review/feedback_test.go`:

`````diff
@@ -105,3 +105,38 @@ func TestFenceFor(t *testing.T) {
 		}
 	}
 }
+
+func TestFeedbackShowsEditsBeforeAndAfter(t *testing.T) {
+	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Annotations: []Annotation{
+		{Kind: "comment", StartBlock: "b1", Quote: "retries", Body: "How often?", LineStart: 3, LineEnd: 4},
+		{Kind: "edit", StartBlock: "b1", StartOffset: -1, Quote: "It retries.", Body: "It retries *twice*.", LineStart: 3, LineEnd: 4},
+		{Kind: "edit", StartBlock: "b2", StartOffset: -1, Quote: "```go\nx\n```", LineStart: 6, LineEnd: 8},
+	}})
+	want := lines(
+		"# Document Feedback — version 1, changes requested",
+		"",
+		"## 1. The reviewer edited this text (lines 3-4)",
+		"Before:",
+		"```markdown",
+		"It retries.",
+		"```",
+		"After:",
+		"```markdown",
+		"It retries *twice*.",
+		"```",
+		"",
+		`## 2. Feedback on: "retries" (lines 3-4)`,
+		"> How often?",
+		"",
+		"## 3. The reviewer deleted this text (lines 6-8)",
+		"Before:",
+		"````markdown",
+		"```go",
+		"x",
+		"```",
+		"````",
+	)
+	if got != want {
+		t.Errorf("got:\n%s\nwant:\n%s", got, want)
+	}
+}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/review`

Expected: the build fails with `undefined: Source`.

- [ ] **Step 3: Implement**

Change `internal/model/review.go`:

```diff
@@ -24,6 +24,10 @@ const (
 
 	AnnotationKindComment  = "comment"
 	AnnotationKindDeletion = "deletion"
+	// AnnotationKindEdit is the new text of one block, written by the user: Quote is the block's
+	// markdown and Body what replaces it ("" deletes the block). A block has at most one, saved
+	// only with PUT /api/reviews/{id}/edits/{block}.
+	AnnotationKindEdit = "edit"
 )
 
 // tasks.approval_status values ("" means no review is attached).
@@ -38,6 +42,7 @@ const (
 	MaxReviewContent     = 1 << 20  // bytes of markdown
 	MaxReviewAnnotations = 500      // per review
 	MaxAnnotationBody    = 16 << 10 // bytes
+	MaxEditBody          = 64 << 10 // bytes of one block's new markdown
 	MaxReviewNote        = 32 << 10 // bytes
 	MaxReviewTitle       = 200      // runes
 	// ReviewRetention is how long decided and superseded reviews are kept.
@@ -80,10 +85,25 @@ type Review struct {
 	// UndeliveredFeedback is set only in the answer to publishing a new version over one that was
 	// still open: the comments and answers the user had given on it, which no revision task ever got.
 	UndeliveredFeedback string `json:"undelivered_feedback,omitempty"`
+	// EditedContent is Content with the user's edits in it, filled by GetReview only when there are
+	// edits. Read it through TextWithEdits: it is also "" when the edits delete everything.
+	EditedContent string `json:"edited_content,omitempty"`
+	// Editable is filled by the API: PUT .../edits/{block} takes edits of this review now.
+	Editable bool `json:"editable,omitempty"`
 	// Revision is set only by Store.DecideReview, on the review of a project revision.
 	Revision *RevisionOutcome `json:"-"`
 }
 
+// TextWithEdits is the document as the user left it: Content with their edits in it.
+func (r Review) TextWithEdits() string {
+	for _, a := range r.Annotations {
+		if a.Kind == AnnotationKindEdit {
+			return r.EditedContent
+		}
+	}
+	return r.Content
+}
+
 // ReviewBlock is one top-level markdown block of a rendered review (filled by internal/review).
 type ReviewBlock struct {
 	ID        string `json:"id"`
@@ -113,7 +133,7 @@ func ImageHashes(images []ReviewImage) map[string]string {
 	return out
 }
 
-// ReviewAnnotation is a comment or a deletion anchored to a text range of one review version.
+// ReviewAnnotation is a comment, a deletion or an edit anchored to a text range of one review version.
 type ReviewAnnotation struct {
 	ID          int64     `json:"id"`
 	ReviewID    int64     `json:"review_id"`
@@ -212,6 +232,32 @@ type AnnotationConflict struct {
 	Annotation ReviewAnnotation `json:"annotation"`
 }
 
+// EditInput is the body of PUT /api/reviews/{id}/edits/{block}.
+type EditInput struct {
+	// Cell is the number of the edited cell of a table, and nil for any other block.
+	Cell *int `json:"cell"`
+	// HTML is the edited element as the browser has it. It is only read, never stored or shown.
+	HTML string `json:"html"`
+	// ExpectedUpdatedAt is the updated_at of the block's edit as the page knew it; nil for none.
+	ExpectedUpdatedAt *time.Time `json:"expected_updated_at"`
+	Source            string     `json:"source"` // ReviewSource*
+}
+
+// EditResult answers a saved EditInput. Annotation is null when the block has its original text.
+type EditResult struct {
+	Annotation *ReviewAnnotation `json:"annotation"`
+	Block      ReviewBlock       `json:"block"`
+}
+
+// EditConflict is the 409 body of a stale EditInput: the block's edit as it is now (null when it
+// was reverted) and the block drawn with it.
+type EditConflict struct {
+	Error      string            `json:"error"`
+	Code       string            `json:"code"` // ConflictStale
+	Annotation *ReviewAnnotation `json:"annotation"`
+	Block      ReviewBlock       `json:"block"`
+}
+
 // ReviewDecision is the body of POST /api/reviews/{id}/decision.
 type ReviewDecision struct {
 	Decision string `json:"decision"` // ReviewDecision*
```

Create `internal/review/source.go`:

```go
package review

import "strings"

// Source is lines first to last (1-based, inclusive) of src as written, without the last one's
// line ending: the markdown of the block with those LineStart and LineEnd.
func Source(src string, first, last int) string {
	lines := strings.SplitAfter(src, "\n")
	s := strings.Join(lines[first-1:min(last, len(lines))], "")
	return strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r")
}
```

Change `internal/review/feedback.go`:

```diff
@@ -9,12 +9,13 @@ import (
 const (
 	KindComment  = "comment"
 	KindDeletion = "deletion"
+	KindEdit     = "edit"
 )
 
 // Annotation is the part of a stored annotation Feedback needs. P3 copies model.ReviewAnnotation
 // into it; keeping the type here keeps this package free of the model and store packages.
 type Annotation struct {
-	Kind                   string // KindComment | KindDeletion
+	Kind                   string // KindComment | KindDeletion | KindEdit
 	StartBlock, EndBlock   string // "b4"
 	StartOffset, EndOffset int
 	Quote, Body            string
@@ -41,7 +42,7 @@ var decisionLabels = map[string]string{
 // Feedback is the markdown handed to the agent: the general note, the answers to the
 // document's questions (every option, the picked ones checked), then every annotation in
 // document order. Deletions say "Remove this" with the quote in a fence; comments say
-// "Feedback on" with the comment as a block quote.
+// "Feedback on" with the comment as a block quote; edits show the block's markdown before and after.
 func Feedback(in FeedbackInput) string {
 	label, ok := decisionLabels[in.Decision]
 	if !ok {
@@ -75,6 +76,10 @@ func Feedback(in FeedbackInput) string {
 	writeAnswers(&sb, in.Answers)
 	for i, a := range anns {
 		ref := lineRef(a.LineStart, a.LineEnd)
+		if a.Kind == KindEdit {
+			writeEdit(&sb, i+1, ref, a)
+			continue
+		}
 		body := strings.TrimSpace(a.Body)
 		if a.Kind == KindDeletion {
 			fmt.Fprintf(&sb, "\n## %d. Remove this (%s)\n", i+1, ref)
@@ -95,6 +100,21 @@ func Feedback(in FeedbackInput) string {
 	return sb.String()
 }
 
+func writeEdit(sb *strings.Builder, n int, ref string, a Annotation) {
+	fenced := func(label, s string) {
+		fence := fenceFor(s)
+		fmt.Fprintf(sb, "%s:\n%smarkdown\n%s\n%s\n", label, fence, s, fence)
+	}
+	if strings.TrimSpace(a.Body) == "" {
+		fmt.Fprintf(sb, "\n## %d. The reviewer deleted this text (%s)\n", n, ref)
+		fenced("Before", a.Quote)
+		return
+	}
+	fmt.Fprintf(sb, "\n## %d. The reviewer edited this text (%s)\n", n, ref)
+	fenced("Before", a.Quote)
+	fenced("After", a.Body)
+}
+
 func lineRef(start, end int) string {
 	if end <= start {
 		return fmt.Sprintf("line %d", start)
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/review ./internal/model`

Expected: `ok` for both.

- [ ] **Step 5: Commit**

```bash
git add internal/review internal/model
git commit -m "Reviews: the edit annotation and how feedback shows it" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 2: Store an edit

**Files:**
- Modify: `internal/store/reviews.go`, `internal/store/review_annotations.go`
- Create: `internal/store/review_edits.go`
- Test: `internal/store/review_edits_test.go`

How `SetEdit` decides, in this order:

1. The new text is what the block already has: nothing changes, whatever the page expected. This covers a save sent twice.
2. The block's edit is not the version the page knew: `ErrStale`, with the current edit.
3. The new text is the original: the edit is removed.
4. Otherwise it is inserted or updated. `updated_at` always grows, because the stale check compares milliseconds.

- [ ] **Step 1: Write the failing tests**

Create `internal/store/review_edits_test.go`:

```go
package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

const editDoc = "# Title\n\nFirst text.\n\nSecond text.\n"

// blockEdit is an edit of the paragraph on line 3 of editDoc.
func blockEdit(body string, expected *time.Time) BlockEdit {
	return BlockEdit{Block: "b1", LineStart: 3, LineEnd: 3, Quote: "First text.", Body: body, ExpectedUpdatedAt: expected, Source: model.ReviewSourceIOS}
}

func mustEdit(t *testing.T, s *Store, review int64, e BlockEdit) *model.ReviewAnnotation {
	t.Helper()
	_, after, err := s.SetEdit(review, e)
	if err != nil {
		t.Fatalf("SetEdit: %v", err)
	}
	return after
}

func TestSetEditSavesReplacesAndRemoves(t *testing.T) {
	s, _ := newStore(t) // the clock stands still: updated_at must move all the same
	r := mustCreate(t, s, reviewReq("a.md", editDoc))
	if got, _ := s.GetReview(r.ID); got.EditedContent != "" || got.TextWithEdits() != editDoc {
		t.Fatalf("without edits: %+v", got)
	}

	first := mustEdit(t, s, r.ID, blockEdit("One.", nil))
	if first == nil || first.Kind != model.AnnotationKindEdit || first.StartBlock != "b1" || first.EndBlock != "b1" ||
		first.LineStart != 3 || first.Quote != "First text." || first.Body != "One." || first.Source != "ios" {
		t.Fatalf("first: %+v", first)
	}
	second := mustEdit(t, s, r.ID, blockEdit("Two.", &first.UpdatedAt))
	if second.ID != first.ID || second.Body != "Two." || !second.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("second: %+v after %+v", second, first)
	}
	got, _ := s.GetReview(r.ID)
	if want := "# Title\n\nTwo.\n\nSecond text.\n"; got.Content != editDoc || got.EditedContent != want || got.TextWithEdits() != want {
		t.Fatalf("content %q, edited %q", got.Content, got.EditedContent)
	}
	if len(got.Annotations) != 1 {
		t.Fatalf("a block has one edit, got %+v", got.Annotations)
	}

	before, after, err := s.SetEdit(r.ID, blockEdit("First text.", &second.UpdatedAt))
	if err != nil || after != nil || before == nil || before.ID != first.ID {
		t.Fatalf("back to the original: %+v %+v %v", before, after, err)
	}
	if got, _ := s.GetReview(r.ID); len(got.Annotations) != 0 || got.EditedContent != "" {
		t.Fatalf("the edit stayed: %+v", got)
	}
}

func TestSetEditRepeatsAndStaleSaves(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", editDoc))
	first := mustEdit(t, s, r.ID, blockEdit("One.", nil))
	// The reply was lost, so the page sends it again with what it knew.
	if again := mustEdit(t, s, r.ID, blockEdit("One.", nil)); again.ID != first.ID || !again.UpdatedAt.Equal(first.UpdatedAt) {
		t.Fatalf("a repeat changed the edit: %+v", again)
	}
	_, now, err := s.SetEdit(r.ID, blockEdit("Other.", nil))
	if !errors.Is(err, ErrStale) || now == nil || now.Body != "One." {
		t.Fatalf("stale: %+v %v", now, err)
	}
	// Reverted on another device.
	if err := s.DeleteAnnotation(first.ID); err != nil {
		t.Fatal(err)
	}
	if _, now, err = s.SetEdit(r.ID, blockEdit("Other.", &first.UpdatedAt)); !errors.Is(err, ErrStale) || now != nil {
		t.Fatalf("stale after a revert: %+v %v", now, err)
	}
	if after := mustEdit(t, s, r.ID, blockEdit("First text.", &first.UpdatedAt)); after != nil {
		t.Fatalf("the original text makes no edit: %+v", after)
	}
}

func TestSetEditLimitsAndRefusals(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", editDoc))
	if _, _, err := s.SetEdit(9999, blockEdit("x", nil)); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown review: %v", err)
	}
	if _, _, err := s.SetEdit(r.ID, blockEdit(strings.Repeat("a", model.MaxEditBody+1), nil)); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("too long: %v", err)
	}
	bad := blockEdit("x", nil)
	bad.Source = "cli"
	if _, _, err := s.SetEdit(r.ID, bad); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("bad source: %v", err)
	}
	// Longer than a comment may be, and still fine.
	a := mustEdit(t, s, r.ID, blockEdit(strings.Repeat("a", model.MaxEditBody), nil))

	if _, err := s.UpdateAnnotation(a.ID, "x"); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("an edit changed as a comment: %v", err)
	}
	kind := comment("b1", 3, "q")
	kind.Kind = model.AnnotationKindEdit
	if _, err := s.AddAnnotation(r.ID, kind); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("an edit added as a comment: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO review_annotations(review_id, kind, start_block, end_block, start_offset, end_offset, quote, line_start, line_end, source, created_at, updated_at)
		VALUES(?, 'edit', 'b1', 'b1', -1, -1, 'q', 3, 3, 'web', 1, 1)`, r.ID); err == nil {
		t.Error("the database took a second edit of a block")
	}

	full := mustCreate(t, s, reviewReq("b.md", editDoc))
	for range model.MaxReviewAnnotations {
		if _, err := s.AddAnnotation(full.ID, comment("b1", 3, "q")); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.SetEdit(full.ID, blockEdit("x", nil)); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("a full review: %v", err)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetEdit(r.ID, blockEdit("y", &a.UpdatedAt)); !errors.Is(err, ErrReviewNotOpen) {
		t.Errorf("a decided review: %v", err)
	}
}

func TestDecidingWithOnlyAnEdit(t *testing.T) {
	for decision, want := range map[string]string{
		model.ReviewDecisionApproved:         model.ReviewDecisionApprovedWithNote,
		model.ReviewDecisionApprovedWithNote: model.ReviewDecisionApprovedWithNote,
		model.ReviewDecisionChangesRequested: model.ReviewDecisionChangesRequested,
		model.ReviewDecisionRejected:         model.ReviewDecisionRejected,
	} {
		s, _ := newStore(t)
		r := mustCreate(t, s, reviewReq("a.md", editDoc))
		a := mustEdit(t, s, r.ID, blockEdit("One.", nil))
		d := decide(decision, "")
		d.Seen = &[]model.SeenAnnotation{}
		if _, err := s.DecideReview(r.ID, d, nopRevision); !errors.Is(err, ErrStale) {
			t.Errorf("%s without having seen the edit: %v", decision, err)
		}
		d.Seen = &[]model.SeenAnnotation{{ID: a.ID, UpdatedAt: a.UpdatedAt}}
		got, err := s.DecideReview(r.ID, d, nopRevision)
		if err != nil || got.Decision != want || got.EditedContent == "" || len(got.Annotations) != 1 {
			t.Errorf("%s: %+v %v", decision, got, err)
		}
	}
}

func TestCommentsSurviveAnEditAndItsRevert(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", editDoc))
	old, err := s.AddAnnotation(r.ID, comment("b1", 3, "First text."))
	if err != nil {
		t.Fatal(err)
	}
	edit := mustEdit(t, s, r.ID, blockEdit("One.", nil))
	added, err := s.AddAnnotation(r.ID, comment("b1", 3, "One.")) // quotes the new words
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAnnotation(edit.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := s.ListAnnotations(r.ID)
	if len(got) != 2 || got[0] != old || got[1] != added {
		t.Fatalf("comments: %+v", got)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store -run Edit`

Expected: the build fails with `undefined: BlockEdit`.

- [ ] **Step 3: Implement**

The insert moves out of `AddAnnotationOnce` and the common checks out of `validateAnnotation`, so that edits use the same ones.

Change `internal/store/review_annotations.go`:

```diff
@@ -12,25 +12,34 @@ import (
 
 var blockID = regexp.MustCompile(`^b\d+$`)
 
+func badReview(format string, args ...any) error {
+	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidReview}, args...)...)
+}
+
+// validateAnnotation checks a comment or a deletion. An edit is stored by SetEdit instead.
 func validateAnnotation(a model.AnnotationInput) error {
-	bad := func(format string, args ...any) error {
-		return fmt.Errorf("%w: "+format, append([]any{ErrInvalidReview}, args...)...)
-	}
 	switch {
 	case a.Kind != model.AnnotationKindComment && a.Kind != model.AnnotationKindDeletion:
-		return bad("kind must be comment or deletion, got %q", a.Kind)
-	case !blockID.MatchString(a.StartBlock) || !blockID.MatchString(a.EndBlock):
-		return bad("start_block and end_block must look like b12")
-	case a.Quote == "":
-		return bad("quote required")
-	case a.StartOffset < -1 || a.EndOffset < -1:
-		return bad("offsets are -1 (whole block) or >= 0")
-	case a.LineStart < 1 || a.LineEnd < a.LineStart:
-		return bad("line_start must be >= 1 and line_end >= line_start")
-	case a.Source != model.ReviewSourceWeb && a.Source != model.ReviewSourceIOS:
-		return bad("source must be web or ios, got %q", a.Source)
+		return badReview("kind must be comment or deletion, got %q", a.Kind)
 	case len(a.Body) > model.MaxAnnotationBody:
-		return bad("body is over %d bytes", model.MaxAnnotationBody)
+		return badReview("body is over %d bytes", model.MaxAnnotationBody)
+	}
+	return validateAnchor(a)
+}
+
+// validateAnchor checks what every kind of annotation has: its place in the document and its source.
+func validateAnchor(a model.AnnotationInput) error {
+	switch {
+	case !blockID.MatchString(a.StartBlock) || !blockID.MatchString(a.EndBlock):
+		return badReview("start_block and end_block must look like b12")
+	case a.Quote == "":
+		return badReview("quote required")
+	case a.StartOffset < -1 || a.EndOffset < -1:
+		return badReview("offsets are -1 (whole block) or >= 0")
+	case a.LineStart < 1 || a.LineEnd < a.LineStart:
+		return badReview("line_start must be >= 1 and line_end >= line_start")
+	case a.Source != model.ReviewSourceWeb && a.Source != model.ReviewSourceIOS:
+		return badReview("source must be web or ios, got %q", a.Source)
 	}
 	return nil
 }
@@ -117,35 +126,44 @@ func (s *Store) AddAnnotationOnce(reviewID int64, in model.AnnotationInput) (out
 		if err := validateAnnotation(in); err != nil {
 			return err
 		}
-		var n int
-		if err := tx.db.QueryRow(`SELECT COUNT(*) FROM review_annotations WHERE review_id=?`, reviewID).Scan(&n); err != nil {
-			return err
-		}
-		if n >= model.MaxReviewAnnotations {
-			return fmt.Errorf("%w: a review takes at most %d annotations", ErrInvalidReview, model.MaxReviewAnnotations)
-		}
-		now := tx.Now().UnixMilli()
-		res, err := tx.db.Exec(`INSERT INTO review_annotations(review_id, kind, start_block, end_block, start_offset, end_offset,
-			quote, prefix, suffix, line_start, line_end, body, source, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
-			reviewID, in.Kind, in.StartBlock, in.EndBlock, in.StartOffset, in.EndOffset, in.Quote, in.Prefix, in.Suffix,
-			in.LineStart, in.LineEnd, in.Body, in.Source, now, now)
+		a, err := tx.insertAnnotation(reviewID, in)
 		if err != nil {
 			return err
 		}
-		id, _ := res.LastInsertId()
-		as, err := tx.queryAnnotations(`WHERE id=?`, id)
-		if err != nil {
-			return err
-		}
-		out, created = as[0], true
+		out, created = a, true
 		if key != "" {
-			return tx.rememberKey(key, hash, id)
+			return tx.rememberKey(key, hash, a.ID)
 		}
 		return nil
 	})
 	return out, created && err == nil, err
 }
 
+// insertAnnotation stores a checked annotation, unless the review is full.
+func (s *Store) insertAnnotation(reviewID int64, in model.AnnotationInput) (model.ReviewAnnotation, error) {
+	var n int
+	if err := s.db.QueryRow(`SELECT COUNT(*) FROM review_annotations WHERE review_id=?`, reviewID).Scan(&n); err != nil {
+		return model.ReviewAnnotation{}, err
+	}
+	if n >= model.MaxReviewAnnotations {
+		return model.ReviewAnnotation{}, fmt.Errorf("%w: a review takes at most %d annotations", ErrInvalidReview, model.MaxReviewAnnotations)
+	}
+	now := s.Now().UnixMilli()
+	res, err := s.db.Exec(`INSERT INTO review_annotations(review_id, kind, start_block, end_block, start_offset, end_offset,
+		quote, prefix, suffix, line_start, line_end, body, source, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
+		reviewID, in.Kind, in.StartBlock, in.EndBlock, in.StartOffset, in.EndOffset, in.Quote, in.Prefix, in.Suffix,
+		in.LineStart, in.LineEnd, in.Body, in.Source, now, now)
+	if err != nil {
+		return model.ReviewAnnotation{}, err
+	}
+	id, _ := res.LastInsertId()
+	as, err := s.queryAnnotations(`WHERE id=?`, id)
+	if err != nil {
+		return model.ReviewAnnotation{}, err
+	}
+	return as[0], nil
+}
+
 // annotationReview returns the review an annotation belongs to, or ErrNotFound.
 func (s *Store) annotationReview(id int64) (int64, error) {
 	var reviewID int64
@@ -177,11 +195,14 @@ func (s *Store) UpdateAnnotationFrom(id int64, u model.AnnotationUpdate) (model.
 		if err := tx.requireOpen(reviewID); err != nil {
 			return err
 		}
+		as, err := tx.queryAnnotations(`WHERE id=?`, id)
+		if err != nil {
+			return err
+		}
+		if as[0].Kind == model.AnnotationKindEdit {
+			return fmt.Errorf("%w: an edit is changed by saving its block again", ErrInvalidReview)
+		}
 		if u.ExpectedUpdatedAt != nil {
-			as, err := tx.queryAnnotations(`WHERE id=?`, id)
-			if err != nil {
-				return err
-			}
 			if as[0].Body != body && as[0].UpdatedAt.UnixMilli() != u.ExpectedUpdatedAt.UnixMilli() {
 				out = as[0]
 				return ErrStale
@@ -190,7 +211,7 @@ func (s *Store) UpdateAnnotationFrom(id int64, u model.AnnotationUpdate) (model.
 		if _, err := tx.db.Exec(`UPDATE review_annotations SET body=?, updated_at=? WHERE id=?`, body, tx.Now().UnixMilli(), id); err != nil {
 			return err
 		}
-		as, err := tx.queryAnnotations(`WHERE id=?`, id)
+		as, err = tx.queryAnnotations(`WHERE id=?`, id)
 		if err != nil {
 			return err
 		}
```

Change `internal/store/reviews.go`:

```diff
@@ -81,6 +81,7 @@ CREATE TABLE IF NOT EXISTS review_annotations (
 	updated_at INTEGER NOT NULL
 );
 CREATE INDEX IF NOT EXISTS review_annotations_review ON review_annotations(review_id);
+CREATE UNIQUE INDEX IF NOT EXISTS review_annotations_edit ON review_annotations(review_id, start_block) WHERE kind='edit';
 
 CREATE TABLE IF NOT EXISTS review_answers (
 	review_id INTEGER NOT NULL REFERENCES reviews(id) ON DELETE CASCADE,
@@ -322,7 +323,7 @@ func (s *Store) queryReviews(where string, args ...any) ([]model.Review, error)
 	return out, rows.Err()
 }
 
-// GetReview returns one review with its Content, Annotations (document order), Answers and Images, or ErrNotFound.
+// GetReview returns one review with its Content, EditedContent, Annotations (document order), Answers and Images, or ErrNotFound.
 func (s *Store) GetReview(id int64) (model.Review, error) {
 	rs, err := s.queryReviews(`WHERE r.id=?`, id)
 	if err != nil {
@@ -338,6 +339,9 @@ func (s *Store) GetReview(id int64) (model.Review, error) {
 	if r.Annotations, err = s.ListAnnotations(id); err != nil {
 		return model.Review{}, err
 	}
+	if r.EditedContent, err = editedContent(r); err != nil {
+		return model.Review{}, err
+	}
 	if r.Answers, err = s.ListAnswers(id); err != nil {
 		return model.Review{}, err
 	}
```

Create `internal/store/review_edits.go`:

```go
package store

import (
	"fmt"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
)

// BlockEdit is what SetEdit takes: the new markdown of one top-level block. The caller has read
// Quote, the block's original markdown, and its lines from the document.
type BlockEdit struct {
	Block              string // "b4"
	LineStart, LineEnd int
	Quote, Body        string     // Body "" deletes the block
	ExpectedUpdatedAt  *time.Time // updated_at of the block's edit the user started from; nil for none
	Source             string
}

// EditOf returns the edit of a block, or nil.
func EditOf(annotations []model.ReviewAnnotation, block string) *model.ReviewAnnotation {
	for _, a := range annotations {
		if a.Kind == model.AnnotationKindEdit && a.StartBlock == block {
			return &a
		}
	}
	return nil
}

// SameEdit reports whether edit, which may be nil, is the version last updated at expected.
func SameEdit(edit *model.ReviewAnnotation, expected *time.Time) bool {
	if edit == nil || expected == nil {
		return edit == nil && expected == nil
	}
	return edit.UpdatedAt.UnixMilli() == expected.UnixMilli()
}

// SetEdit saves the edit of one block of an open review, or removes it when Body is the original
// text again. It returns the block's edit before and after, each nil for none. A repeat of a save
// changes nothing, whatever it expected. When the block has another edit than the expected one,
// that edit is returned as both, with ErrStale.
func (s *Store) SetEdit(reviewID int64, e BlockEdit) (before, after *model.ReviewAnnotation, err error) {
	err = s.inTx(func(tx *Store) error {
		if err := tx.requireOpen(reviewID); err != nil {
			return err
		}
		in := model.AnnotationInput{Kind: model.AnnotationKindEdit, StartBlock: e.Block, EndBlock: e.Block, StartOffset: -1, EndOffset: -1,
			Quote: e.Quote, LineStart: e.LineStart, LineEnd: e.LineEnd, Body: e.Body, Source: e.Source}
		if err := validateAnchor(in); err != nil {
			return err
		}
		as, err := tx.ListAnnotations(reviewID)
		if err != nil {
			return err
		}
		before = EditOf(as, e.Block)
		after = before
		text := e.Quote
		if before != nil {
			text = before.Body
		}
		if e.Body == text {
			return nil
		}
		if !SameEdit(before, e.ExpectedUpdatedAt) {
			return ErrStale
		}
		if e.Body == e.Quote {
			after = nil
			_, err := tx.db.Exec(`DELETE FROM review_annotations WHERE id=?`, before.ID)
			return err
		}
		if len(e.Body) > model.MaxEditBody {
			return fmt.Errorf("%w: the edited text is over %d bytes", ErrInvalidReview, model.MaxEditBody)
		}
		if before == nil {
			_, err = tx.insertAnnotation(reviewID, in)
		} else {
			// Always a new updated_at: it is how a stale save is told apart.
			_, err = tx.db.Exec(`UPDATE review_annotations SET body=?, source=?, updated_at=MAX(?, updated_at+1) WHERE id=?`,
				e.Body, e.Source, tx.Now().UnixMilli(), before.ID)
		}
		if err != nil {
			return err
		}
		// Reading the review applies its edits, so one that cannot be applied is never stored.
		r, err := tx.GetReview(reviewID)
		if err != nil {
			return err
		}
		if len(r.EditedContent) > model.MaxReviewContent {
			return fmt.Errorf("%w: the edited document is over %d bytes", ErrInvalidReview, model.MaxReviewContent)
		}
		after = EditOf(r.Annotations, e.Block)
		return nil
	})
	return before, after, err
}

// editedContent is r.Content with the edits among r.Annotations in it, or "" without edits.
func editedContent(r model.Review) (string, error) {
	var edits []review.Edit
	for _, a := range r.Annotations {
		if a.Kind == model.AnnotationKindEdit {
			edits = append(edits, review.Edit{LineStart: a.LineStart, LineEnd: a.LineEnd, Quote: a.Quote, Body: a.Body})
		}
	}
	if len(edits) == 0 {
		return "", nil
	}
	text, err := review.ApplyEdits(r.Content, edits)
	if err != nil {
		return "", fmt.Errorf("edits of review %d: %w", r.ID, err)
	}
	return text, nil
}
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/store`

Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/store
git commit -m "Reviews: store one edit per block" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 3: PUT an edit and redraw the block

**Files:**
- Modify: `internal/api/reviews.go`, `internal/api/review_publish.go`
- Create: `internal/api/review_edits.go`
- Test: `internal/api/review_edits_test.go`

The handler converts before it knows whether the save is stale, because only the converted text tells a repeat from a conflict. When the conversion fails and the page knew another version, the answer is 409, not 422: the HTML was made from another text.

- [ ] **Step 1: Write the failing tests**

Create `internal/api/review_edits_test.go`:

````go
package api

import (
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

const editMD = "# Spec\n\nIntro paragraph.\n\n| A | B |\n|---|---|\n| one | two |\n\n---\n\n```radio\nWhich?\n- X\n- Y\n```\n"

func editReview(t *testing.T, e *reviewEnv, content string) model.Review {
	t.Helper()
	var r model.Review
	if c := e.call(t, "POST", "/api/reviews", newReviewBody(content), &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	e.wantPush(t)
	return r
}

func putEdit(t *testing.T, e *reviewEnv, r model.Review, block string, cell *int, html string, expected *time.Time, out any) int {
	t.Helper()
	return e.call(t, "PUT", "/api/reviews/"+itoa(r.ID)+"/edits/"+block,
		model.EditInput{Cell: cell, HTML: html, ExpectedUpdatedAt: expected, Source: model.ReviewSourceIOS}, out)
}

func fetch(t *testing.T, e *reviewEnv, r model.Review) model.Review {
	t.Helper()
	var got model.Review
	if c := e.call(t, "GET", "/api/reviews/"+itoa(r.ID), nil, &got); c != 200 {
		t.Fatalf("get: %d", c)
	}
	return got
}

func TestEditingAParagraph(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	original := fetch(t, e, r)
	if !original.Editable || original.EditedContent != "" {
		t.Fatalf("before: %+v", original)
	}
	events := e.events()

	var first, second, removed model.EditResult
	if c := putEdit(t, e, r, "b1", nil, "<p>Intro, <strong>reworded</strong>.</p>", nil, &first); c != 200 || first.Annotation == nil ||
		first.Annotation.Kind != "edit" || first.Annotation.Quote != "Intro paragraph." || first.Annotation.Body != "Intro, **reworded**." {
		t.Fatalf("first: %d %+v", c, first)
	}
	if b := first.Block; b.ID != "b1" || b.Kind != "paragraph" || b.LineStart != 3 || !strings.Contains(b.HTML, "<strong>reworded</strong>") {
		t.Fatalf("redrawn block: %+v", b)
	}
	got := fetch(t, e, r)
	if got.Content != editMD || got.EditedContent != strings.Replace(editMD, "Intro paragraph.", "Intro, **reworded**.", 1) {
		t.Fatalf("content %q, edited %q", got.Content, got.EditedContent)
	}
	if got.Blocks[1] != first.Block || len(got.Blocks) != len(original.Blocks) || got.Blocks[2] != original.Blocks[2] {
		t.Fatalf("blocks: %+v", got.Blocks)
	}

	// The same save again, as after a lost reply.
	if c := putEdit(t, e, r, "b1", nil, "<p>Intro, <strong>reworded</strong>.</p>", nil, &second); c != 200 ||
		second.Annotation == nil || second.Annotation.ID != first.Annotation.ID || !second.Annotation.UpdatedAt.Equal(first.Annotation.UpdatedAt) {
		t.Fatalf("repeat: %d %+v", c, second)
	}
	if c := putEdit(t, e, r, "b1", nil, "<p>Shorter.</p>", &first.Annotation.UpdatedAt, &second); c != 200 || second.Annotation.Body != "Shorter." {
		t.Fatalf("second: %d %+v", c, second)
	}
	if c := putEdit(t, e, r, "b1", nil, "<p>Intro paragraph.</p>", &second.Annotation.UpdatedAt, &removed); c != 200 ||
		removed.Annotation != nil || removed.Block != original.Blocks[1] {
		t.Fatalf("original text: %d %+v", c, removed)
	}
	if got := eventTypes(events()); got != "review.annotation.created,review.annotation.updated,review.annotation.deleted" {
		t.Fatalf("events: %s", got)
	}
}

func TestDeletingAndRevertingABlock(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	var res model.EditResult
	for range 2 { // the second is a repeat
		if c := putEdit(t, e, r, "b1", nil, "", nil, &res); c != 200 || res.Annotation == nil || res.Annotation.Body != "" || res.Block.ID != "b1" || res.Block.HTML != "" {
			t.Fatalf("delete: %d %+v", c, res)
		}
	}
	got := fetch(t, e, r)
	if strings.Contains(got.EditedContent, "Intro") || got.Blocks[2].ID != "b2" || got.Blocks[2].Kind != "table" {
		t.Fatalf("after deleting: %q %+v", got.EditedContent, got.Blocks)
	}
	if c := e.call(t, "DELETE", "/api/reviews/"+itoa(r.ID)+"/annotations/"+itoa(res.Annotation.ID), nil, nil); c != 204 {
		t.Fatalf("revert: %d", c)
	}
	if got := fetch(t, e, r); got.EditedContent != "" || !strings.Contains(got.Blocks[1].HTML, "Intro paragraph.") {
		t.Fatalf("after reverting: %+v", got)
	}
}

func TestEditingTwoCellsInARow(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	third, fourth := 2, 3 // the header's cells are 0 and 1
	var one, two model.EditResult
	if c := putEdit(t, e, r, "b2", &third, "<td>uno</td>", nil, &one); c != 200 {
		t.Fatalf("first cell: %d", c)
	}
	if c := putEdit(t, e, r, "b2", &fourth, "<td>dos</td>", &one.Annotation.UpdatedAt, &two); c != 200 || two.Annotation.ID != one.Annotation.ID {
		t.Fatalf("second cell: %d %+v", c, two)
	}
	for _, want := range []string{"uno", "dos", "| A | B |"} {
		if !strings.Contains(two.Annotation.Body, want) {
			t.Errorf("table lacks %q: %q", want, two.Annotation.Body)
		}
	}
	if !strings.Contains(two.Block.HTML, "uno") || !strings.Contains(two.Block.HTML, "dos") {
		t.Errorf("redrawn table: %s", two.Block.HTML)
	}
}

func TestAStaleEditAnswers409WithTheOtherText(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	var phone model.EditResult
	putEdit(t, e, r, "b1", nil, "<p>From the phone.</p>", nil, &phone)
	var c model.EditConflict
	if code := putEdit(t, e, r, "b1", nil, "<p>From the Mac.</p>", nil, &c); code != 409 || c.Code != model.ConflictStale ||
		c.Annotation == nil || c.Annotation.Body != "From the phone." || !strings.Contains(c.Block.HTML, "From the phone.") {
		t.Fatalf("Mac: %d %+v", code, c)
	}
	// Reverted on the phone: there is no edit any more.
	e.call(t, "DELETE", "/api/reviews/"+itoa(r.ID)+"/annotations/"+itoa(phone.Annotation.ID), nil, nil)
	c = model.EditConflict{}
	if code := putEdit(t, e, r, "b1", nil, "<p>From the Mac.</p>", &phone.Annotation.UpdatedAt, &c); code != 409 ||
		c.Annotation != nil || !strings.Contains(c.Block.HTML, "Intro paragraph.") {
		t.Fatalf("Mac, after the revert: %d %+v", code, c)
	}
}

func TestEditsThatAreRefused(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	cell, far := 0, 99
	for name, c := range map[string]struct {
		block string
		cell  *int
		html  string
		want  int
	}{
		"unknown block":           {"b9", nil, "x", 404},
		"horizontal line":         {"b3", nil, "x", 422},
		"question":                {"b4", nil, "x", 422},
		"table without a cell":    {"b2", nil, "x", 422},
		"cell of a paragraph":     {"b1", &cell, "x", 422},
		"cell the table has not":  {"b2", &far, "<td>x</td>", 422},
		"over the length allowed": {"b1", nil, "<p>" + strings.Repeat("a", model.MaxEditBody+1) + "</p>", 422},
		"request too large":       {"b1", nil, strings.Repeat("a", maxEditRequest), 413},
	} {
		if got := putEdit(t, e, r, c.block, c.cell, c.html, nil, nil); got != c.want {
			t.Errorf("%s: got %d, want %d", name, got, c.want)
		}
	}
	var res model.EditResult
	putEdit(t, e, r, "b1", nil, "<p>New.</p>", nil, &res)
	notes := "/api/reviews/" + itoa(r.ID) + "/annotations"
	if c := e.call(t, "PATCH", notes+"/"+itoa(res.Annotation.ID), model.AnnotationUpdate{Body: "x"}, nil); c != 422 {
		t.Errorf("PATCH of an edit: %d", c)
	}
	body := commentBody()
	body["kind"] = "edit"
	if c := e.call(t, "POST", notes, body, nil); c != 422 {
		t.Errorf("POST of an edit: %d", c)
	}
	e.call(t, "POST", decisionPath(r), map[string]string{"decision": "rejected", "source": "ios"}, nil)
	if c := putEdit(t, e, r, "b1", nil, "<p>Late.</p>", &res.Annotation.UpdatedAt, nil); c != 409 {
		t.Errorf("a decided review: %d", c)
	}
	if got := fetch(t, e, r); got.Editable || got.Blocks[1].HTML != res.Block.HTML || !strings.Contains(got.EditedContent, "New.") {
		t.Errorf("the edits must stay visible after rejecting: %+v", got)
	}
}

func TestAProjectRevisionIsNotEditable(t *testing.T) {
	e := newReviewEnv(t)
	r, _, _ := proposeRevision(t, e)
	if got := fetch(t, e, r); got.Editable {
		t.Error("shown as editable")
	}
	if c := putEdit(t, e, r, "b0", nil, "<h1>Mine</h1>", nil, nil); c != 422 {
		t.Errorf("got %d, want 422", c)
	}
}
````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api -run 'Edit|Deleting|TwoCells|Refused|ProjectRevision'`

Expected: the build fails with `undefined: maxEditRequest`.

- [ ] **Step 3: Implement**

Create `internal/api/review_edits.go`:

```go
package api

import (
	"errors"
	"net/http"
	"slices"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/store"
)

// maxEditRequest caps PUT .../edits/{block}: a block's text with the markup a browser adds.
const maxEditRequest = 1 << 20

// editable reports whether the text of r can be edited: it is open, and not the review of a
// project revision, whose text is generated from the proposal.
func (s *Server) editable(r model.Review) (bool, error) {
	if r.Status != model.ReviewStatusOpen {
		return false, nil
	}
	revision, err := s.Store.IsRevisionReview(r.ID)
	return !revision, err
}

// drawBlock is block b of a document with the user's edit, if any, in it. Everything but the HTML
// stays the original's, so an edit never moves the ids and lines that comments and answers use.
func drawBlock(content string, b review.Block, edit *model.ReviewAnnotation, images map[string]review.ImageSource) (model.ReviewBlock, error) {
	out := model.ReviewBlock{ID: b.ID, Kind: b.Kind, Level: b.Level, LineStart: b.LineStart, LineEnd: b.LineEnd, HTML: b.HTML}
	if edit == nil {
		return out, nil
	}
	drawn, err := review.RenderEditedBlock(content, b.ID, edit.Body, images)
	out.HTML = drawn.HTML
	return out, err
}

// putEdit saves the user's new text of one block, sent as the HTML of the edited element. Text
// equal to the original removes the edit. The answer has the block's edit and the block redrawn.
func (s *Server) putEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in model.EditInput
	if !readBodyJSON(w, r, &in, maxEditRequest) {
		return
	}
	rev, err := s.Store.GetReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	if rev.Status != model.ReviewStatusOpen {
		reviewErr(w, store.ErrReviewNotOpen)
		return
	}
	if ok, err := s.editable(rev); err != nil {
		reviewErr(w, err)
		return
	} else if !ok {
		writeErr(w, 422, "the text of a project revision is generated and cannot be edited")
		return
	}
	images := s.linkImages(&rev)
	blocks, err := review.RenderImages(rev.Content, images)
	if err != nil {
		reviewErr(w, err)
		return
	}
	i := slices.IndexFunc(blocks, func(b review.Block) bool { return b.ID == r.PathValue("block") })
	if i < 0 {
		writeErr(w, 404, "no such block")
		return
	}
	b := blocks[i]
	switch {
	case b.Kind == "question" || b.Kind == "rule":
		writeErr(w, 422, "a "+b.Kind+" cannot be edited")
		return
	case (in.Cell != nil) != (b.Kind == "table"):
		writeErr(w, 422, "cell is required for a table, and only for a table")
		return
	}
	answer := func(edit *model.ReviewAnnotation, stale bool) {
		block, err := drawBlock(rev.Content, b, edit, images)
		if err != nil {
			reviewErr(w, err)
			return
		}
		if stale {
			writeJSON(w, http.StatusConflict, model.EditConflict{Error: "this text was changed on another device",
				Code: model.ConflictStale, Annotation: edit, Block: block})
			return
		}
		writeJSON(w, 200, model.EditResult{Annotation: edit, Block: block})
	}

	quote := review.Source(rev.Content, b.LineStart, b.LineEnd)
	current := store.EditOf(rev.Annotations, b.ID)
	from := quote
	if current != nil && current.Body != "" { // a deleted block has no text to compare with
		from = current.Body
	}
	body, err := review.ConvertEdit(rev.Content, from, in.HTML, in.Cell)
	if err != nil {
		switch {
		case !store.SameEdit(current, in.ExpectedUpdatedAt): // it was made from another text
			answer(current, true)
		case errors.Is(err, review.ErrUnconvertible):
			writeErr(w, 422, err.Error())
		default:
			reviewErr(w, err)
		}
		return
	}
	before, after, err := s.Store.SetEdit(id, store.BlockEdit{Block: b.ID, LineStart: b.LineStart, LineEnd: b.LineEnd,
		Quote: quote, Body: body, ExpectedUpdatedAt: in.ExpectedUpdatedAt, Source: in.Source})
	if errors.Is(err, store.ErrStale) {
		answer(after, true)
		return
	}
	if err != nil {
		reviewErr(w, err)
		return
	}
	switch {
	case before == nil && after != nil:
		s.Hub.Publish(model.Event{Type: "review.annotation.created", ReviewAnnotation: after})
	case before != nil && after == nil:
		s.Hub.Publish(model.Event{Type: "review.annotation.deleted", ReviewAnnotation: before})
	case before != after:
		s.Hub.Publish(model.Event{Type: "review.annotation.updated", ReviewAnnotation: after})
	}
	answer(after, false)
}
```

Change `internal/api/reviews.go`:

```diff
@@ -29,6 +29,7 @@ func (s *Server) mountReviews(mux *http.ServeMux) {
 	mux.HandleFunc("PATCH /api/reviews/{id}/annotations/{aid}", jsonOnly(s.patchAnnotation))
 	mux.HandleFunc("DELETE /api/reviews/{id}/annotations/{aid}", s.deleteAnnotation)
 	mux.HandleFunc("PUT /api/reviews/{id}/answers/{block}", jsonOnly(s.putAnswer))
+	mux.HandleFunc("PUT /api/reviews/{id}/edits/{block}", jsonOnly(s.putEdit))
 	mux.HandleFunc("POST /api/reviews/{id}/decision", jsonOnly(s.decideReview))
 	mux.HandleFunc("DELETE /api/reviews/{id}", s.deleteReview)
 	mux.HandleFunc("PUT /api/review-images/{sha256}", s.putReviewImage)
@@ -92,13 +93,35 @@ func (s *Server) withURL(r model.Review) model.Review {
 	return r
 }
 
-// fullReview is GET /api/reviews/{id}'s answer: the stored review, its rendered blocks, its
+// fullReview is GET /api/reviews/{id}'s answer: the stored review, its blocks drawn with the edits, its
 // images and its URL. An image whose file is gone is left out, so the page says it is missing.
 func (s *Server) fullReview(id int64) (model.Review, error) {
 	r, err := s.Store.GetReview(id)
 	if err != nil {
 		return model.Review{}, err
 	}
+	if r.Editable, err = s.editable(r); err != nil {
+		return model.Review{}, err
+	}
+	stored := s.linkImages(&r)
+	blocks, err := review.RenderImages(r.Content, stored)
+	if err != nil {
+		return model.Review{}, err
+	}
+	r.Blocks = make([]model.ReviewBlock, 0, len(blocks))
+	for _, b := range blocks {
+		drawn, err := drawBlock(r.Content, b, store.EditOf(r.Annotations, b.ID), stored)
+		if err != nil {
+			return model.Review{}, err
+		}
+		r.Blocks = append(r.Blocks, drawn)
+	}
+	return s.withURL(r), nil
+}
+
+// linkImages gives r's images their addresses, drops those whose file is gone, and returns the
+// rest as the renderer takes them.
+func (s *Server) linkImages(r *model.Review) map[string]review.ImageSource {
 	stored := map[string]review.ImageSource{}
 	images := r.Images[:0]
 	for _, i := range r.Images {
@@ -110,16 +133,7 @@ func (s *Server) fullReview(id int64) (model.Review, error) {
 		images = append(images, i)
 	}
 	r.Images = images
-	blocks, err := review.RenderImages(r.Content, stored)
-	if err != nil {
-		return model.Review{}, err
-	}
-	r.Blocks = make([]model.ReviewBlock, 0, len(blocks))
-	for _, b := range blocks {
-		r.Blocks = append(r.Blocks, model.ReviewBlock{ID: b.ID, Kind: b.Kind, Level: b.Level,
-			LineStart: b.LineStart, LineEnd: b.LineEnd, HTML: b.HTML})
-	}
-	return s.withURL(r), nil
+	return stored
 }
 
 func (s *Server) getReview(w http.ResponseWriter, r *http.Request) {
```

Change `internal/api/review_publish.go`:

```diff
@@ -11,7 +11,7 @@ import (
 
 // brief is r without the heavy fields: what events, lists and create answers carry.
 func brief(r model.Review) model.Review {
-	r.Content, r.Blocks, r.Annotations, r.Answers, r.Images = "", nil, nil, nil, nil
+	r.Content, r.EditedContent, r.Blocks, r.Annotations, r.Answers, r.Images = "", "", nil, nil, nil, nil
 	return r
 }
 
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/api`

Expected: `ok`. This package takes about 30 seconds.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "Reviews: PUT edits, and draw blocks with them" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 4: The next version: diff base and the user's edits

**Files:**
- Modify: `internal/api/review_edits.go`, `internal/api/reviews.go`, `internal/proxy/review.go`, `cmd/claudio/main.go`
- Test: `internal/api/review_edits_test.go`, `cmd/claudio/main_test.go`

The diff and its summary compare a new version with the text as the user left it. An agent that replaces a version while it is open gets the edits with the comments, and is told that no file has them yet.

- [ ] **Step 1: Write the failing tests**

Change `internal/api/review_edits_test.go`:

```diff
@@ -191,3 +191,57 @@ func TestAProjectRevisionIsNotEditable(t *testing.T) {
 		t.Errorf("got %d, want 422", c)
 	}
 }
+
+func TestTheNextVersionIsComparedWithTheEditedText(t *testing.T) {
+	e := newReviewEnv(t)
+	r := editReview(t, e, specV1)
+	putEdit(t, e, r, "b1", nil, "<p>My own intro.</p>", nil, nil)
+	next := newReviewBody(strings.Replace(specV1, "Intro paragraph.", "My own intro.", 1) + "\nMore.\n")
+	next["review_id"] = r.ID
+	var v2 model.Review
+	if c := e.call(t, "POST", "/api/reviews", next, &v2); c != 201 || !strings.HasPrefix(v2.DiffSummary, "+2 / -0 lines") {
+		t.Fatalf("v2: %d %q", c, v2.DiffSummary)
+	}
+	var d struct {
+		Hunks []struct {
+			Op    string   `json:"op"`
+			Lines []string `json:"lines"`
+		} `json:"hunks"`
+	}
+	e.call(t, "GET", "/api/reviews/"+itoa(v2.ID)+"/diff", nil, &d)
+	for _, h := range d.Hunks {
+		if h.Op == "del" || h.Op == "add" && strings.Contains(strings.Join(h.Lines, "\n"), "intro") {
+			t.Errorf("the diff shows the user's own edit: %+v", h)
+		}
+	}
+}
+
+// The agent replaces a version the user had only edited.
+func TestPublishingOverAnOpenVersionReturnsItsEdits(t *testing.T) {
+	e := newReviewEnv(t)
+	r := editReview(t, e, specV1)
+	putEdit(t, e, r, "b1", nil, "<p>My own intro.</p>", nil, nil)
+	next := newReviewBody(specV1 + "\nMore.\n")
+	next["review_id"] = r.ID
+	for _, want := range []int{201, 200} { // the second is a repeat
+		var v2 model.Review
+		c := e.call(t, "POST", "/api/reviews", next, &v2)
+		if c != want || v2.EditedContent != "" {
+			t.Fatalf("%d, want %d: %+v", c, want, v2)
+		}
+		for _, s := range []string{"Intro paragraph.", "My own intro.", unwrittenEdits} {
+			if !strings.Contains(v2.UndeliveredFeedback, s) {
+				t.Errorf("feedback lacks %q:\n%s", s, v2.UndeliveredFeedback)
+			}
+		}
+	}
+}
+
+func TestAnImageTheUserDeletedIsNoChangeOfTheNextVersion(t *testing.T) {
+	r := model.Review{Content: "![a](a.png)\n\n![b](b.png)\n", EditedContent: "![b](b.png)\n",
+		Images:      []model.ReviewImage{{Ref: "a.png", SHA256: "1"}, {Ref: "b.png", SHA256: "2"}},
+		Annotations: []model.ReviewAnnotation{{Kind: model.AnnotationKindEdit, StartBlock: "b0", Quote: "![a](a.png)"}}}
+	if got := imagesLeft(r); len(got) != 1 || got["b.png"] != "2" {
+		t.Fatalf("got %v", got)
+	}
+}
```

Change `cmd/claudio/main_test.go`:

```diff
@@ -213,7 +213,7 @@ func TestCLIReviewPrintsUndeliveredComments(t *testing.T) {
 		t.Fatal(err)
 	}
 	want := "review #10 v2 (open)\n" + srv.URL + "/r/10\n" +
-		"The user had already commented on or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\nRename the table.\n"
+		"The user had already commented on, edited or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\nRename the table.\n"
 	if out.String() != want {
 		t.Fatalf("output = %q, want %q", out.String(), want)
 	}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api ./cmd/claudio -run 'NextVersion|Publishing|Undelivered'`

Expected: the build of `internal/api` fails with `undefined: unwrittenEdits` and `undefined: imagesLeft`, and `TestCLIReviewPrintsUndeliveredComments` fails on the new wording.

- [ ] **Step 3: Implement**

Change `internal/api/review_edits.go`:

```diff
@@ -2,6 +2,7 @@ package api
 
 import (
 	"errors"
+	"maps"
 	"net/http"
 	"slices"
 
@@ -35,6 +36,17 @@ func drawBlock(content string, b review.Block, edit *model.ReviewAnnotation, ima
 	return out, err
 }
 
+// imagesLeft maps each image reference still in r's edited text to its file hash.
+func imagesLeft(r model.Review) map[string]string {
+	hashes := model.ImageHashes(r.Images)
+	used := map[string]bool{}
+	for _, i := range review.Images(r.TextWithEdits()) {
+		used[i.Ref] = true
+	}
+	maps.DeleteFunc(hashes, func(ref, _ string) bool { return !used[ref] })
+	return hashes
+}
+
 // putEdit saves the user's new text of one block, sent as the HTML of the edited element. Text
 // equal to the original removes the edit. The answer has the block's edit and the block redrawn.
 func (s *Server) putEdit(w http.ResponseWriter, r *http.Request) {
```

Change `internal/api/reviews.go`:

```diff
@@ -188,7 +188,8 @@ func (s *Server) listReviews(w http.ResponseWriter, r *http.Request) {
 	writeJSON(w, 200, out)
 }
 
-// reviewDiff answers the line diff between a review and its previous version.
+// reviewDiff answers the line diff between a review and its previous version, as the user edited
+// it: what is left is what the agent changed.
 func (s *Server) reviewDiff(w http.ResponseWriter, r *http.Request) {
 	id, ok := pathID(w, r, "id")
 	if !ok {
@@ -208,7 +209,7 @@ func (s *Server) reviewDiff(w http.ResponseWriter, r *http.Request) {
 		reviewErr(w, err)
 		return
 	}
-	hunks := review.Diff(prev.Content, cur.Content)
+	hunks := review.Diff(prev.TextWithEdits(), cur.Content)
 	if hunks == nil {
 		hunks = []review.Hunk{}
 	}
@@ -288,8 +289,8 @@ func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
 		req.Title = defaultTitle(body.Content, body.Path)
 	}
 	if prev != nil {
-		summary := review.Summarize(prev.Content, body.Content)
-		summary.ImagesChanged = review.ChangedImages(model.ImageHashes(prev.Images), model.ImageHashes(images))
+		summary := review.Summarize(prev.TextWithEdits(), body.Content)
+		summary.ImagesChanged = review.ChangedImages(imagesLeft(*prev), model.ImageHashes(images))
 		req.DiffSummary = summary.String()
 	}
 	// The linked task before the review is stored: a new version inherits the previous one's.
@@ -331,13 +332,20 @@ func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
 	writeJSON(w, 201, answer)
 }
 
-// undeliveredFeedback is the comments and answers on a replaced version that was still open: they never
+// unwrittenEdits follows feedback with edits that goes to the agent that replaced the version.
+const unwrittenEdits = `The reviewer edited or deleted text directly in the previous version, and no file has those changes. Put each text under "After" into the document word for word, and leave deleted text out, except where another comment asks for something else.`
+
+// undeliveredFeedback is the comments, edits and answers on a replaced version that was still open: they never
 // went to a revision task, so the agent that replaced it gets them.
 func undeliveredFeedback(old model.Review) string {
 	if old.Status != model.ReviewStatusSuperseded || old.Decision != "" || len(old.Annotations)+len(old.Answers) == 0 {
 		return ""
 	}
-	return feedbackFor(old, model.ReviewDecisionChangesRequested, "")
+	feedback := feedbackFor(old, model.ReviewDecisionChangesRequested, "")
+	if slices.ContainsFunc(old.Annotations, func(a model.ReviewAnnotation) bool { return a.Kind == model.AnnotationKindEdit }) {
+		feedback += "\n" + unwrittenEdits
+	}
+	return feedback
 }
 
 // writeRepeatedPublish answers a publish that made nothing new. It may be the retry of one whose
```

Change `internal/proxy/review.go`:

```diff
@@ -147,7 +147,7 @@ func createReview(ctx context.Context, c *Client, in CreateReviewInput) (CreateR
 		msg += " Warning: " + strings.Join(images.Warnings, "; ") + "."
 	}
 	if rv.UndeliveredFeedback != "" {
-		msg += " The user had already commented on or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\n" + rv.UndeliveredFeedback
+		msg += " The user had already commented on, edited or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\n" + rv.UndeliveredFeedback
 	}
 	return CreateReviewOutput{ReviewID: rv.ID, Version: rv.Version, URL: url, Status: rv.Status, Message: msg}, nil
 }
```

Change `cmd/claudio/main.go`:

```diff
@@ -229,7 +229,7 @@ func runReview(baseURL string, client *http.Client, args []string, envTaskID str
 	}
 	fmt.Fprintf(stdout, "review #%d v%d (%s)\n%s\n", out.ID, out.Version, out.Status, out.URL)
 	if out.UndeliveredFeedback != "" {
-		fmt.Fprintf(stdout, "The user had already commented on or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\n%s\n", out.UndeliveredFeedback)
+		fmt.Fprintf(stdout, "The user had already commented on, edited or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\n%s\n", out.UndeliveredFeedback)
 	}
 	return nil
 }
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/api ./cmd/claudio ./internal/proxy -run 'NextVersion|Publishing|Undelivered'`

Expected: `ok` for the three.

- [ ] **Step 5: Commit**

```bash
git add internal/api internal/proxy cmd/claudio
git commit -m "Reviews: compare and hand over the text as the user edited it" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 5: get_review returns the edited text

**Files:**
- Modify: `internal/proxy/review.go`
- Test: `internal/proxy/review_test.go`

The answers are still read from `content`: an edit never changes a question, and block ids belong to the reviewed text.

- [ ] **Step 1: Write the failing tests**

Change `internal/proxy/review_test.go`:

```diff
@@ -355,6 +355,37 @@ func TestGetReviewIncludesContentWhenAsked(t *testing.T) {
 	}
 }
 
+func TestGetReviewReturnsTheEditedText(t *testing.T) {
+	h := newReviewHarness(t)
+	h.getBody = model.Review{ID: 8, Version: 1, Status: model.ReviewStatusDecided, Decision: model.ReviewDecisionApprovedWithNote,
+		Content: "Old text.\n", EditedContent: "New text.\n",
+		Annotations: []model.ReviewAnnotation{{ID: 1, Kind: model.AnnotationKindEdit, StartBlock: "b0", EndBlock: "b0", StartOffset: -1, EndOffset: -1,
+			Quote: "Old text.", Body: "New text.", LineStart: 1, LineEnd: 1}}}
+	for include, want := range map[bool]string{true: "New text.\n", false: ""} {
+		var out GetReviewOutput
+		if failed, text := h.call(t, "get_review", map[string]any{"review_id": 8, "include_content": include}, &out); failed {
+			t.Fatal(text)
+		}
+		if out.Review.Content != want || out.Review.EditedContent != "" {
+			t.Errorf("include_content %v: content %q, edited_content %q", include, out.Review.Content, out.Review.EditedContent)
+		}
+		if !strings.Contains(out.Feedback, "Old text.") || !strings.Contains(out.Feedback, "New text.") {
+			t.Errorf("feedback lacks the edit:\n%s", out.Feedback)
+		}
+	}
+}
+
+// Edits that delete the whole document leave edited_content empty, and so out of the JSON.
+func TestGetReviewReturnsNoTextWhenAllOfItWasDeleted(t *testing.T) {
+	h := newReviewHarness(t)
+	h.getBody = model.Review{ID: 9, Version: 1, Status: model.ReviewStatusOpen, Content: "Old text.\n",
+		Annotations: []model.ReviewAnnotation{{ID: 1, Kind: model.AnnotationKindEdit, StartBlock: "b0", EndBlock: "b0", Quote: "Old text.", LineStart: 1, LineEnd: 1}}}
+	var out GetReviewOutput
+	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 9, "include_content": true}, &out); failed || out.Review.Content != "" {
+		t.Fatalf("content %q, %s", out.Review.Content, text)
+	}
+}
+
 func TestCreateReviewDescriptionSaysEveryApprovalIsHandedOn(t *testing.T) {
 	if !strings.Contains(createReviewDescription, "every approved document also goes to the orchestrator") {
 		t.Error(createReviewDescription)
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/proxy -run GetReview`

Expected: `TestGetReviewReturnsTheEditedText` and `TestGetReviewReturnsNoTextWhenAllOfItWasDeleted` fail with the content `"Old text.\n"`.

- [ ] **Step 3: Implement**

Change `internal/proxy/review.go`:

```diff
@@ -163,7 +163,7 @@ func serverDown(err error) error {
 // GetReviewInput is the get_review argument.
 type GetReviewInput struct {
 	ReviewID       int64 `json:"review_id" jsonschema:"id returned by create_review"`
-	IncludeContent bool  `json:"include_content,omitempty" jsonschema:"also return the reviewed document's text, in review.content"`
+	IncludeContent bool  `json:"include_content,omitempty" jsonschema:"also return the text of the document with the user's edits in it, in review.content"`
 }
 
 // GetReviewOutput is the get_review result.
@@ -172,7 +172,7 @@ type GetReviewOutput struct {
 	Feedback string       `json:"feedback"`
 }
 
-const getReviewDescription = `Read the state of a review made with create_review: its status (open, revising, decided, superseded), the user's decision and note, its annotations, its answers (option indexes per question block), and "feedback", the same markdown the revision task is given (the answers spelled out, then comments and deletions in document order, with line numbers and quotes). Use it to find out what the user decided after a resume, or to read the annotations of a review you are revising. Pass include_content to also get the text of the document, exactly as the user reviewed it, for when its file is missing or may have changed. "review.images" lists the document's images (reference, URL, width, height): download a URL to look at one. It returns at once and never waits for the user.`
+const getReviewDescription = `Read the state of a review made with create_review: its status (open, revising, decided, superseded), the user's decision and note, its annotations, its answers (option indexes per question block), and "feedback", the same markdown the revision task is given (the answers spelled out, then comments, deletions and the text the user edited, in document order, with line numbers and quotes). Use it to find out what the user decided after a resume, or to read the annotations of a review you are revising. Pass include_content to also get the text of the document, exactly as the user left it: with the edits they made in the review already in it. Use it when its file is missing or may have changed. "review.images" lists the document's images (reference, URL, width, height): download a URL to look at one. It returns at once and never waits for the user.`
 
 func registerGetReview(s *mcp.Server, c *Client) {
 	mcp.AddTool(s, &mcp.Tool{Name: "get_review", Description: getReviewDescription},
@@ -194,10 +194,11 @@ func getReview(ctx context.Context, c *Client, in GetReviewInput) (GetReviewOutp
 	if err != nil {
 		return GetReviewOutput{}, err
 	}
-	rv.Blocks = nil
-	if !in.IncludeContent {
-		rv.Content = ""
+	content := ""
+	if in.IncludeContent {
+		content = rv.TextWithEdits()
 	}
+	rv.Blocks, rv.Content, rv.EditedContent = nil, content, ""
 	rv.URL = reviewfile.AbsURL(c.BaseURL, rv.URL)
 	for i := range rv.Images {
 		rv.Images[i].URL = reviewfile.AbsURL(c.BaseURL, rv.Images[i].URL)
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/proxy`

Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/proxy
git commit -m "get_review: return the text with the user's edits" -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 6: Check everything together

- [ ] **Step 1: Format and vet**

Run: `gofmt -l internal/model internal/review internal/store internal/api/review*.go internal/proxy cmd/claudio && go vet ./...`

Expected: no output.

- [ ] **Step 2: Run every Go test**

Run: `go test ./...`

Expected: no `FAIL` line.

- [ ] **Step 3: Check that the tree is clean**

Run: `git status --short`

Expected: no output.
