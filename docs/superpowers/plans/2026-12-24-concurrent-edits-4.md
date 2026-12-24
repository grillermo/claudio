# Document Reviews on Two Devices Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** No review comment or note is lost, duplicated, overwritten or missed by a decision, and the page works through a dropped connection.

**Architecture:** Comments are saved with a client key and edited against the version the user saw. A decision names the comments on screen and is refused when others exist. The page keeps typed text on the device until it is sent, offers it back when it cannot be, and looks for news every 15 seconds.

**Tech Stack:** Go and SQLite; the review page is plain JavaScript without a build step, tested with `node --test` and `vm`

---

## Before you start

- **Scenarios fixed:** R1, R2, R3, R4, R5, R6, R7, N5. They are described in `docs/concurrency/audit.md` and `docs/concurrency/live-tests.md`.
- **Design:** `docs/concurrency/design.md`, section 6.
- **Depends on:** plan 1 (`ErrStale`, `ConflictStale`) and plan 3 (`request_keys.go`).
- **Can run in parallel with:** plans 5, 6 and 7 (app only).
- **Files other plans also edit:** `internal/api/reviews.go` with plan 3. Run after plan 3. Tasks 3 and 4 only touch the page.

The code below was compiled and tested commit by commit in a scratch clone of `fee6e67`, with the plans this one depends on applied. A `diff` block is a git patch: save it and run `git apply --recount <file>`, or make the same edit by hand when `main` has moved. Line numbers are those before the task.

Never test against the production server or database. `docs/concurrency/audit.md` ("Live test setup") shows how to start a separate one.

## File structure

| File | Change | Responsibility here |
|---|---|---|
| `internal/api/annotation_conflict_test.go` | new | tests |
| `internal/api/review_decide.go` | edit | the stale answer |
| `internal/api/review_stale_test.go` | new | tests |
| `internal/api/reviews.go` | edit | annotation conflicts, undelivered comments |
| `internal/api/reviewui/jstest/decide.test.js` | edit | tests |
| `internal/api/reviewui/jstest/drafts.test.js` | edit | tests |
| `internal/api/reviewui/jstest/main.test.js` | new | tests |
| `internal/api/reviewui/jstest/unsent.test.js` | new | tests |
| `internal/api/reviewui/reviewui_test.go` | edit | tests |
| `internal/api/reviewui/web/doc.js` | edit | draws the unsent box |
| `internal/api/reviewui/web/drafts.js` | edit | stores key and base version |
| `internal/api/reviewui/web/main.js` | edit | polling, offline, retry on load |
| `internal/api/reviewui/web/panel.js` | edit | decisions with `seen` |
| `internal/api/reviewui/web/review.css` | edit | its style |
| `internal/api/reviewui/web/review.html` | edit | its place and script |
| `internal/api/reviewui/web/select.js` | edit | composer: key, base, conflict |
| `internal/api/reviewui/web/unsent.js` | new | text that could not be sent |
| `internal/model/review.go` | edit | keys, versions, `seen`, conflicts |
| `internal/proxy/review.go` | edit | tells the agent about undelivered comments |
| `internal/proxy/review_test.go` | edit | tests |
| `internal/store/review_annotations.go` | edit | save once, checked edits |
| `internal/store/review_decide.go` | edit | checks `seen`, builds the note inside the transaction |
| `internal/store/review_decide_test.go` | edit | tests |

### Task 1: Save a review comment once and refuse stale comment edits

R3 and R5. `client_key` works as for tasks, with one addition: a retry whose text was changed in the meantime becomes an edit of the comment it already made. `expected_updated_at` on an edit gives 409 `stale` with the stored comment.

**Files:**
- Modify: `internal/api/reviews.go:287-298, 326-338`
- Modify: `internal/model/review.go:140-145`
- Modify: `internal/store/review_annotations.go:80-88, 109-118, 127-132, 139-144`
- Test: `internal/api/annotation_conflict_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Create `internal/api/annotation_conflict_test.go`:

```go
package api

import (
	"testing"
	"time"

	"claudio/internal/model"
)

// R5: the reply to a new comment is lost and Save is tapped again.
func TestSavingACommentTwiceKeepsOne(t *testing.T) {
	e := newReviewEnv(t)
	rev, _ := openReview(t, e, nil)
	path := "/api/reviews/" + itoa(rev.ID) + "/annotations"
	body := commentBody()
	body["client_key"] = "k1"
	var first, again model.ReviewAnnotation
	if code := e.call(t, "POST", path, body, &first); code != 201 {
		t.Fatalf("first: %d", code)
	}
	if code := e.call(t, "POST", path, body, &again); code != 201 || again.ID != first.ID {
		t.Fatalf("again: %d %+v", code, again)
	}
	body["body"] = "reworded before the retry"
	if code := e.call(t, "POST", path, body, &again); code != 201 || again.ID != first.ID || again.Body != "reworded before the retry" {
		t.Fatalf("reworded: %d %+v", code, again)
	}
	if as, _ := e.st.ListAnnotations(rev.ID); len(as) != 1 {
		t.Fatalf("%d comments saved, want 1", len(as))
	}
}

// R3: two devices edit one comment.
func TestAStaleCommentEditAnswers409WithTheOtherText(t *testing.T) {
	e := newReviewEnv(t)
	now := time.Now()
	e.st.Now = func() time.Time { now = now.Add(time.Second); return now }
	rev, _ := openReview(t, e, nil)
	a := annotate(t, e, rev)
	path := "/api/reviews/" + itoa(rev.ID) + "/annotations/" + itoa(a.ID)
	edit := func(body string, base time.Time, out any) int {
		return e.call(t, "PATCH", path, model.AnnotationUpdate{Body: body, ExpectedUpdatedAt: &base}, out)
	}
	if code := edit("from the phone", a.UpdatedAt, nil); code != 200 {
		t.Fatalf("phone: %d", code)
	}
	var c model.AnnotationConflict
	if code := edit("from the Mac", a.UpdatedAt, &c); code != 409 || c.Code != model.ConflictStale || c.Annotation.Body != "from the phone" {
		t.Fatalf("Mac: %d %+v", code, c)
	}
	if code := edit("from the Mac", c.Annotation.UpdatedAt, nil); code != 200 {
		t.Fatalf("Mac, after seeing it: %d", code)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/api/ -run '^(TestSavingACommentTwiceKeepsOne|TestAStaleCommentEditAnswers409WithTheOtherText)$'
```

Expected: FAIL. The output includes:

```text
internal/api/annotation_conflict_test.go:42:41: undefined: model.AnnotationUpdate
internal/api/annotation_conflict_test.go:47:14: undefined: model.AnnotationConflict
```


- [ ] **Step 3: Implement**

Change `internal/api/reviews.go`:

```diff
diff --git a/internal/api/reviews.go b/internal/api/reviews.go
--- a/internal/api/reviews.go
+++ b/internal/api/reviews.go
@@ -287,12 +287,21 @@ func (s *Server) addAnnotation(w http.ResponseWriter, r *http.Request) {
 	if !readJSON(w, r, &in) {
 		return
 	}
-	a, err := s.Store.AddAnnotation(id, in)
+	a, created, err := s.Store.AddAnnotationOnce(id, in)
+	if errors.Is(err, store.ErrKeyReused) {
+		// The first try was saved but its reply was lost, and the text was changed before this
+		// one: the new text is an edit of that annotation.
+		if a, err = s.Store.UpdateAnnotation(a.ID, in.Body); err == nil {
+			s.Hub.Publish(model.Event{Type: "review.annotation.updated", ReviewAnnotation: &a})
+		}
+	}
 	if err != nil {
 		reviewErr(w, err)
 		return
 	}
-	s.Hub.Publish(model.Event{Type: "review.annotation.created", ReviewAnnotation: &a})
+	if created {
+		s.Hub.Publish(model.Event{Type: "review.annotation.created", ReviewAnnotation: &a})
+	}
 	writeJSON(w, 201, a)
 }
 
@@ -326,13 +335,16 @@ func (s *Server) patchAnnotation(w http.ResponseWriter, r *http.Request) {
 	if !ok {
 		return
 	}
-	var body struct {
-		Body string `json:"body"`
-	}
+	var body model.AnnotationUpdate
 	if !readJSON(w, r, &body) {
 		return
 	}
-	a, err := s.Store.UpdateAnnotation(found.ID, body.Body)
+	a, err := s.Store.UpdateAnnotationFrom(found.ID, body)
+	if errors.Is(err, store.ErrStale) {
+		writeJSON(w, 409, model.AnnotationConflict{Error: "this comment was changed on another device",
+			Code: model.ConflictStale, Annotation: a})
+		return
+	}
 	if err != nil {
 		reviewErr(w, err)
 		return
```

Change `internal/model/review.go`:

```diff
diff --git a/internal/model/review.go b/internal/model/review.go
--- a/internal/model/review.go
+++ b/internal/model/review.go
@@ -140,6 +140,24 @@ type AnnotationInput struct {
 	LineEnd     int    `json:"line_end"`
 	Body        string `json:"body,omitempty"`
 	Source      string `json:"source"`
+	// ClientKey is an id the page makes for this annotation and sends again when it retries, so a
+	// lost reply does not save it twice. Optional.
+	ClientKey string `json:"client_key,omitempty"`
+}
+
+// AnnotationUpdate is the body of PATCH /api/reviews/{id}/annotations/{aid}. With
+// ExpectedUpdatedAt (the updated_at the edit started from), a body someone else changed since is
+// not overwritten. Older pages send none: last write wins.
+type AnnotationUpdate struct {
+	Body              string     `json:"body"`
+	ExpectedUpdatedAt *time.Time `json:"expected_updated_at,omitempty"`
+}
+
+// AnnotationConflict is the 409 body of a stale AnnotationUpdate: the annotation as it is now.
+type AnnotationConflict struct {
+	Error      string           `json:"error"`
+	Code       string           `json:"code"` // ConflictStale
+	Annotation ReviewAnnotation `json:"annotation"`
 }
 
 // ReviewDecision is the body of POST /api/reviews/{id}/decision.
```

Change `internal/store/review_annotations.go`:

```diff
diff --git a/internal/store/review_annotations.go b/internal/store/review_annotations.go
--- a/internal/store/review_annotations.go
+++ b/internal/store/review_annotations.go
@@ -80,9 +80,37 @@ func (s *Store) requireOpen(reviewID int64) error {
 }
 
 // AddAnnotation saves an annotation on an open review (at most MaxReviewAnnotations).
+// With ClientKey, a repeat returns the annotation the first request saved.
 func (s *Store) AddAnnotation(reviewID int64, in model.AnnotationInput) (model.ReviewAnnotation, error) {
-	var out model.ReviewAnnotation
-	err := s.inTx(func(tx *Store) error {
+	out, _, err := s.AddAnnotationOnce(reviewID, in)
+	return out, err
+}
+
+// AddAnnotationOnce is AddAnnotation, and also reports whether this call saved it.
+func (s *Store) AddAnnotationOnce(reviewID int64, in model.AnnotationInput) (out model.ReviewAnnotation, created bool, err error) {
+	key, hash := "", ""
+	if in.ClientKey != "" {
+		key, hash = fmt.Sprintf("annotation:%d:%s", reviewID, in.ClientKey), requestHash(in)
+	}
+	err = s.inTx(func(tx *Store) error {
+		if key != "" {
+			// A body changed between the two tries is saved as an edit by the caller.
+			id, err := tx.createdBy(key, hash)
+			if err != nil && !errors.Is(err, ErrKeyReused) {
+				return err
+			}
+			if id != 0 {
+				as, qerr := tx.queryAnnotations(`WHERE id=?`, id)
+				if qerr != nil {
+					return qerr
+				}
+				if len(as) == 0 {
+					return ErrNotFound // saved, and deleted since
+				}
+				out = as[0]
+				return err
+			}
+		}
 		if err := tx.requireOpen(reviewID); err != nil {
 			return err
 		}
@@ -109,10 +137,13 @@ func (s *Store) AddAnnotation(reviewID int64, in model.AnnotationInput) (model.R
 		if err != nil {
 			return err
 		}
-		out = as[0]
+		out, created = as[0], true
+		if key != "" {
+			return tx.rememberKey(key, hash, id)
+		}
 		return nil
 	})
-	return out, err
+	return out, created && err == nil, err
 }
 
 // annotationReview returns the review an annotation belongs to, or ErrNotFound.
@@ -127,6 +158,13 @@ func (s *Store) annotationReview(id int64) (int64, error) {
 
 // UpdateAnnotation replaces the body of an annotation on an open review.
 func (s *Store) UpdateAnnotation(id int64, body string) (model.ReviewAnnotation, error) {
+	return s.UpdateAnnotationFrom(id, model.AnnotationUpdate{Body: body})
+}
+
+// UpdateAnnotationFrom is UpdateAnnotation for an edit that started from the annotation as it
+// was at ExpectedUpdatedAt. When it has another body since, that one is returned with ErrStale.
+func (s *Store) UpdateAnnotationFrom(id int64, u model.AnnotationUpdate) (model.ReviewAnnotation, error) {
+	body := u.Body
 	if len(body) > model.MaxAnnotationBody {
 		return model.ReviewAnnotation{}, fmt.Errorf("%w: body is over %d bytes", ErrInvalidReview, model.MaxAnnotationBody)
 	}
@@ -139,6 +177,16 @@ func (s *Store) UpdateAnnotation(id int64, body string) (model.ReviewAnnotation,
 		if err := tx.requireOpen(reviewID); err != nil {
 			return err
 		}
+		if u.ExpectedUpdatedAt != nil {
+			as, err := tx.queryAnnotations(`WHERE id=?`, id)
+			if err != nil {
+				return err
+			}
+			if as[0].Body != body && as[0].UpdatedAt.UnixMilli() != u.ExpectedUpdatedAt.UnixMilli() {
+				out = as[0]
+				return ErrStale
+			}
+		}
 		if _, err := tx.db.Exec(`UPDATE review_annotations SET body=?, updated_at=? WHERE id=?`, body, tx.Now().UnixMilli(), id); err != nil {
 			return err
 		}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/api/ -run '^(TestSavingACommentTwiceKeepsOne|TestAStaleCommentEditAnswers409WithTheOtherText)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
bash -lc 'node --test internal/api/reviewui/jstest/'
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/annotation_conflict_test.go internal/api/reviews.go internal/model/review.go internal/store/review_annotations.go
git commit -m "Save a review comment once and refuse stale comment edits"
```

### Task 2: Refuse decisions that missed a comment and return unread ones to the agent

R2, R4 and R6. `seen` lists the comments on the page, each with its `updated_at`; anything else inside the decision's transaction gives 409 `stale` with the current review. The approval note is built by a callback inside that transaction, so it cannot miss a comment. When an agent publishes v2 over a v1 that was still open, v1's comments come back in the publishing answer, and `create_review` hands them to the agent.

They are not moved to v2: its text may have changed under them.

**Files:**
- Modify: `internal/api/review_decide.go:1-11, 56-65, 72-77`
- Modify: `internal/api/reviews.go:259-267, 275-281`
- Modify: `internal/model/review.go:75-80, 165-173`
- Modify: `internal/proxy/review.go:122-127`
- Modify: `internal/store/review_decide.go:27-33, 39-44, 78-86, 166-168`
- Test: `internal/api/review_stale_test.go` (new)
- Test: `internal/proxy/review_test.go`
- Test: `internal/store/review_decide_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/api/review_stale_test.go`:

```go
package api

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

// R4: B approves without having seen the comment A just added.
func TestADecisionThatMissedACommentIsRefused(t *testing.T) {
	e := newReviewEnv(t)
	rev, task := openReview(t, e, nil)
	first := annotate(t, e, rev)
	seen := []model.SeenAnnotation{{ID: first.ID, UpdatedAt: first.UpdatedAt}}
	second := annotate(t, e, rev)
	d := model.ReviewDecision{Decision: model.ReviewDecisionApproved, Source: model.ReviewSourceWeb, Seen: &seen}
	var c model.ReviewConflict
	if code := e.call(t, "POST", decisionPath(rev), d, &c); code != 409 || c.Code != model.ConflictStale ||
		c.Review.Status != model.ReviewStatusOpen || len(c.Review.Annotations) != 2 {
		t.Fatalf("%d %+v", code, c)
	}
	seen = append(seen, model.SeenAnnotation{ID: second.ID, UpdatedAt: second.UpdatedAt})
	if code := e.call(t, "POST", decisionPath(rev), d, nil); code != 200 {
		t.Fatalf("after seeing both: %d", code)
	}
	// R6: the note is built in the decision's transaction, so it holds every comment.
	if after, _ := e.st.GetTask(task.ID); strings.Count(after.ApprovalNote, first.Quote) < 2 {
		t.Fatalf("approval note misses a comment: %q", after.ApprovalNote)
	}
}

// R2: the agent replaces a version the user was still commenting on.
func TestPublishingOverAnOpenVersionReturnsItsComments(t *testing.T) {
	e := newReviewEnv(t)
	var v1, v2 model.Review
	if code := e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &v1); code != 201 {
		t.Fatalf("v1: %d", code)
	}
	a := annotate(t, e, v1)
	next := newReviewBody(specV1 + "\nMore.\n")
	next["review_id"] = v1.ID
	if code := e.call(t, "POST", "/api/reviews", next, &v2); code != 201 {
		t.Fatalf("v2: %d", code)
	}
	if !strings.Contains(v2.UndeliveredFeedback, a.Body) {
		t.Fatalf("the comment reaches nobody: %q", v2.UndeliveredFeedback)
	}
	var got model.Review
	e.call(t, "GET", "/api/reviews/"+itoa(v2.ID), nil, &got)
	if got.UndeliveredFeedback != "" {
		t.Fatal("undelivered_feedback belongs only to the publishing answer")
	}
}
```

Change `internal/proxy/review_test.go`:

```diff
diff --git a/internal/proxy/review_test.go b/internal/proxy/review_test.go
--- a/internal/proxy/review_test.go
+++ b/internal/proxy/review_test.go
@@ -349,3 +349,15 @@ func TestGetReviewErrors(t *testing.T) {
 		t.Errorf("a 404 must reach the agent, got failed=%v %q", failed, text)
 	}
 }
+
+// R2: comments the user made on the replaced version reach the agent that replaced it.
+func TestCreateReviewPassesOnUndeliveredComments(t *testing.T) {
+	h := newReviewHarness(t)
+	h.answer = func(req model.PostReviewRequest) (int, any) {
+		return 201, model.Review{ID: 43, Version: 2, Status: model.ReviewStatusOpen, UndeliveredFeedback: "Rename the table."}
+	}
+	out, err := createReview(context.Background(), h.client, CreateReviewInput{ReviewID: 42, Content: "# v2", ChangeSummary: "x"})
+	if err != nil || !strings.Contains(out.Message, "Rename the table.") {
+		t.Fatalf("%+v, %v", out, err)
+	}
+}
```

Change `internal/store/review_decide_test.go`:

```diff
diff --git a/internal/store/review_decide_test.go b/internal/store/review_decide_test.go
--- a/internal/store/review_decide_test.go
+++ b/internal/store/review_decide_test.go
@@ -78,12 +78,13 @@ func TestApproveWithNoteOrAnnotationsIsApprovedWithNote(t *testing.T) {
 
 	r3, task3 := reviewWithTask(t, s, model.TaskStatusDone)
 	d := decide(model.ReviewDecisionApprovedWithNote, "n")
-	d.ApprovalNote = "n\n\nFeedback on: \"q\"" // the caller's formatted note wins for the task
+	const formatted = "n\n\nFeedback on: \"q\"" // the caller's formatted note wins for the task
+	d.ApprovalNote = func(model.Review, model.ReviewDecision) string { return formatted }
 	if _, err := s.DecideReview(r3.ID, d, nil); err != nil {
 		t.Fatal(err)
 	}
-	if tk, _ := s.GetTask(task3.ID); tk.ApprovalNote != d.ApprovalNote {
-		t.Fatalf("approval_note = %q, want %q", tk.ApprovalNote, d.ApprovalNote)
+	if tk, _ := s.GetTask(task3.ID); tk.ApprovalNote != formatted {
+		t.Fatalf("approval_note = %q, want %q", tk.ApprovalNote, formatted)
 	}
 }
 
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/api/ -run '^(TestADecisionThatMissedACommentIsRefused|TestPublishingOverAnOpenVersionReturnsItsComments)$'
go test ./internal/proxy/ -run '^(TestCreateReviewPassesOnUndeliveredComments)$'
```

Expected: FAIL. The output includes:

```text
internal/api/review_stale_test.go:15:18: undefined: model.SeenAnnotation
internal/api/review_stale_test.go:17:99: unknown field Seen in struct literal of type model.ReviewDecision
internal/proxy/review_test.go:357:80: unknown field UndeliveredFeedback in struct literal of type model.Review
```


- [ ] **Step 3: Implement**

Change `internal/api/review_decide.go`:

```diff
diff --git a/internal/api/review_decide.go b/internal/api/review_decide.go
--- a/internal/api/review_decide.go
+++ b/internal/api/review_decide.go
@@ -1,11 +1,13 @@
 package api
 
 import (
+	"errors"
 	"fmt"
 	"net/http"
 	"strings"
 
 	"claudio/internal/model"
+	"claudio/internal/store"
 )
 
 // revisionProject returns the project a revision task should join: the originating task's
@@ -56,10 +58,12 @@ func (s *Server) decideReview(w http.ResponseWriter, r *http.Request) {
 		return
 	}
 	// Approving stores the note plus the annotations on the task; rejecting stores the note only.
-	if d.Decision == model.ReviewDecisionApproved || d.Decision == model.ReviewDecisionApprovedWithNote {
-		if d.Note != "" || len(before.Annotations) > 0 {
-			d.ApprovalNote = feedbackFor(before, d.Decision, d.Note)
+	// Built inside the decision's transaction, so a comment saved a moment ago is in it.
+	d.ApprovalNote = func(r model.Review, d model.ReviewDecision) string {
+		if d.Decision == model.ReviewDecisionRejected || (d.Note == "" && len(r.Annotations) == 0) {
+			return d.Note
 		}
+		return feedbackFor(r, d.Decision, d.Note)
 	}
 	project := s.revisionProject(before)
 	revision := func(frozen model.Review) (model.CreateTaskRequest, error) {
@@ -72,6 +76,11 @@ func (s *Server) decideReview(w http.ResponseWriter, r *http.Request) {
 		}, nil
 	}
 	decided, err := s.Store.DecideReview(id, d, revision)
+	if errors.Is(err, store.ErrStale) {
+		writeJSON(w, http.StatusConflict, model.ReviewConflict{Error: "the comments changed on another device",
+			Code: model.ConflictStale, Review: s.withURL(decided)})
+		return
+	}
 	if err != nil {
 		if decided.ID != 0 { // ErrReviewNotOpen: the stored review travels with the 409
 			writeJSON(w, http.StatusConflict, s.withURL(brief(decided)))
```

Change `internal/api/reviews.go`:

```diff
diff --git a/internal/api/reviews.go b/internal/api/reviews.go
--- a/internal/api/reviews.go
+++ b/internal/api/reviews.go
@@ -259,9 +259,15 @@ func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
 		writeJSON(w, 200, s.withURL(brief(rev)))
 		return
 	}
+	answer := s.withURL(brief(rev))
 	if prev != nil {
 		if old, err := s.Store.GetReview(prev.ID); err == nil {
 			s.publishReview("review.updated", old)
+			// Comments on a version that was still open never went to a revision task: hand them
+			// to the agent that replaced it.
+			if prev.Status == model.ReviewStatusOpen && len(old.Annotations) > 0 {
+				answer.UndeliveredFeedback = feedbackFor(old, model.ReviewDecisionChangesRequested, "")
+			}
 		}
 	}
 	s.publishReview("review.created", rev)
@@ -275,7 +281,7 @@ func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
 		event = model.ReviewEventRevised
 	}
 	s.notifyReview(rev, event)
-	writeJSON(w, 201, s.withURL(brief(rev)))
+	writeJSON(w, 201, answer)
 }
 
 func (s *Server) addAnnotation(w http.ResponseWriter, r *http.Request) {
```

Change `internal/model/review.go`:

```diff
diff --git a/internal/model/review.go b/internal/model/review.go
--- a/internal/model/review.go
+++ b/internal/model/review.go
@@ -75,6 +75,9 @@ type Review struct {
 	Content          string             `json:"content,omitempty"`
 	Blocks           []ReviewBlock      `json:"blocks,omitempty"`
 	Annotations      []ReviewAnnotation `json:"annotations,omitempty"`
+	// UndeliveredFeedback is set only in the answer to publishing a new version over one that was
+	// still open: the comments the user had made on it, which no revision task ever got.
+	UndeliveredFeedback string `json:"undelivered_feedback,omitempty"`
 }
 
 // ReviewBlock is one top-level markdown block of a rendered review (filled by internal/review).
@@ -165,9 +168,26 @@ type ReviewDecision struct {
 	Decision string `json:"decision"` // ReviewDecision*
 	Note     string `json:"note,omitempty"`
 	Source   string `json:"source"` // ReviewSource*
-	// ApprovalNote is what is stored in tasks.approval_note (the note plus the formatted
-	// annotations, built by the caller). Empty means "use Note".
-	ApprovalNote string `json:"-"`
+	// Seen are the comments the page showed when the user decided. When the review has others by
+	// then, the decision is refused (409, code "stale") so the user can read them first. Older
+	// pages send none and skip the check.
+	Seen *[]SeenAnnotation `json:"seen,omitempty"`
+	// ApprovalNote builds what is stored in tasks.approval_note from the review as it is inside
+	// the decision's transaction (the note plus the formatted annotations). nil means "use Note".
+	ApprovalNote func(Review, ReviewDecision) string `json:"-"`
+}
+
+// SeenAnnotation names one version of an annotation.
+type SeenAnnotation struct {
+	ID        int64     `json:"id"`
+	UpdatedAt time.Time `json:"updated_at"`
+}
+
+// ReviewConflict is the 409 body of a decision made without having seen every comment.
+type ReviewConflict struct {
+	Error  string `json:"error"`
+	Code   string `json:"code"` // ConflictStale
+	Review Review `json:"review"`
 }
 
 // PostReviewRequest is the body of POST /api/reviews, sent by claudio-proxy and the claudio CLI.
```

Change `internal/proxy/review.go`:

```diff
diff --git a/internal/proxy/review.go b/internal/proxy/review.go
--- a/internal/proxy/review.go
+++ b/internal/proxy/review.go
@@ -122,6 +122,9 @@ func createReview(ctx context.Context, c *Client, in CreateReviewInput) (CreateR
 	if rv.Version > 1 {
 		msg += " The previous version is superseded."
 	}
+	if rv.UndeliveredFeedback != "" {
+		msg += " The user had already commented on the previous version. These comments reached nobody else, so handle them now and publish another version if they change the document:\n\n" + rv.UndeliveredFeedback
+	}
 	return CreateReviewOutput{ReviewID: rv.ID, Version: rv.Version, URL: url, Status: rv.Status, Message: msg}, nil
 }
 
```

Change `internal/store/review_decide.go`:

```diff
diff --git a/internal/store/review_decide.go b/internal/store/review_decide.go
--- a/internal/store/review_decide.go
+++ b/internal/store/review_decide.go
@@ -27,7 +27,9 @@ import (
 // The revision callback runs inside the transaction on a single connection: it must only use the
 // review it is handed and must not call back into the Store, or it deadlocks.
 //
-// d.ApprovalNote, when set, is what the task stores instead of d.Note.
+// d.ApprovalNote, when set, builds what the task stores instead of d.Note. It is under the same
+// rule as revision. With d.Seen, a review whose annotations are not exactly those returns the
+// stored review and ErrStale.
 func (s *Store) DecideReview(id int64, d model.ReviewDecision, revision func(model.Review) (model.CreateTaskRequest, error)) (model.Review, error) {
 	var stored model.Review
 	err := s.inTx(func(tx *Store) error {
@@ -39,6 +41,10 @@ func (s *Store) DecideReview(id int64, d model.ReviewDecision, revision func(mod
 			stored = r
 			return ErrReviewNotOpen
 		}
+		if d.Seen != nil && !sawAll(*d.Seen, r.Annotations) {
+			stored = r
+			return ErrStale
+		}
 		d.Note = strings.TrimSpace(d.Note)
 		hasFeedback := d.Note != "" || len(r.Annotations) > 0
 		bad := func(format string, args ...any) error {
@@ -78,9 +84,9 @@ func (s *Store) DecideReview(id int64, d model.ReviewDecision, revision func(mod
 			status, d.Decision, d.Note, d.Source, now, id); err != nil {
 			return err
 		}
-		taskNote := d.ApprovalNote
-		if taskNote == "" {
-			taskNote = d.Note
+		taskNote := d.Note
+		if d.ApprovalNote != nil {
+			taskNote = d.ApprovalNote(r, d)
 		}
 		if d.Decision == model.ReviewDecisionApproved || d.Decision == model.ReviewDecisionApprovedWithNote {
 			// An approved spec goes straight to the orchestrator: nobody has to hand it on.
@@ -166,3 +172,20 @@ func (s *Store) approveForReview(taskID int64) error {
 	_, err = s.fire(taskID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorUser})
 	return err
 }
+
+// sawAll reports whether seen is exactly the annotations in now, each in its latest version.
+func sawAll(seen []model.SeenAnnotation, now []model.ReviewAnnotation) bool {
+	if len(seen) != len(now) {
+		return false
+	}
+	at := map[int64]int64{}
+	for _, a := range seen {
+		at[a.ID] = a.UpdatedAt.UnixMilli()
+	}
+	for _, a := range now {
+		if ms, ok := at[a.ID]; !ok || ms != a.UpdatedAt.UnixMilli() {
+			return false
+		}
+	}
+	return true
+}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/api/ -run '^(TestADecisionThatMissedACommentIsRefused|TestPublishingOverAnOpenVersionReturnsItsComments)$'
go test ./internal/proxy/ -run '^(TestCreateReviewPassesOnUndeliveredComments)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
bash -lc 'node --test internal/api/reviewui/jstest/'
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/review_decide.go internal/api/review_stale_test.go internal/api/reviews.go internal/model/review.go internal/proxy/review.go internal/proxy/review_test.go internal/store/review_decide.go internal/store/review_decide_test.go
git commit -m "Refuse decisions that missed a comment and return unread ones to the agent"
```

### Task 3: Offer back review text that could not be sent

R1, R2, R3 and R5 on the page. The drafts are cleared only after this page's own decision was accepted. When the review was closed elsewhere, or a comment lost its passage, `unsent.js` shows the text with Copy and Discard. The key and base version travel in the stored editor draft, so they survive a reload.

The test "a decision clears what was kept for the review (409)" described the bug; it is replaced.

**Files:**
- Modify: `internal/api/reviewui/web/doc.js:129-134`
- Modify: `internal/api/reviewui/web/drafts.js:7-14, 82-87`
- Modify: `internal/api/reviewui/web/main.js:25-39`
- Modify: `internal/api/reviewui/web/panel.js:325-340`
- Modify: `internal/api/reviewui/web/review.css:47-52`
- Modify: `internal/api/reviewui/web/review.html:11-16, 23-28`
- Modify: `internal/api/reviewui/web/select.js:111-124, 128-134, 144-172, 186-193`
- Create: `internal/api/reviewui/web/unsent.js`
- Test: `internal/api/reviewui/jstest/decide.test.js`
- Test: `internal/api/reviewui/jstest/drafts.test.js`
- Test: `internal/api/reviewui/jstest/unsent.test.js` (new)
- Test: `internal/api/reviewui/reviewui_test.go`

- [ ] **Step 1: Write the failing tests**

Change `internal/api/reviewui/jstest/decide.test.js`:

```diff
diff --git a/internal/api/reviewui/jstest/decide.test.js b/internal/api/reviewui/jstest/decide.test.js
--- a/internal/api/reviewui/jstest/decide.test.js
+++ b/internal/api/reviewui/jstest/decide.test.js
@@ -98,7 +98,7 @@ test('tapping Approve sends it at once and tells the iOS app', async () => {
   tap('approved');
   await flush();
   assert.equal(calls.api.length, 1);
-  assert.deepEqual(plain(calls.api[0]), { method: 'POST', url: '/api/reviews/9/decision', body: { decision: 'approved', note: '', source: 'ios' } });
+  assert.deepEqual(plain(calls.api[0]), { method: 'POST', url: '/api/reviews/9/decision', body: { decision: 'approved', note: '', source: 'ios', seen: [] } });
   assert.equal(calls.posted.length, 1);
   assert.equal(calls.posted[0].type, 'decided');
   assert.equal(calls.posted[0].decision, 'approved');
@@ -182,13 +182,18 @@ test('an already decided review is reported, not posted to the app', async () =>
   const { calls, tap } = page({ response: { ok: false, status: 409, data: { id: 9, status: 'decided', decision: 'approved' } } });
   tap('approved');
   await flush();
-  assert.deepEqual(calls.toasts, ['This review was already decided.']);
+  assert.deepEqual(calls.toasts, ['This review was already decided. Your decision was not sent.']);
   assert.equal(calls.posted.length, 0);
 });
 
-// Deciding ends the review: its note, scroll and composer draft are not needed again.
-for (const response of [undefined, { ok: false, status: 409, data: { id: 9, status: 'decided', decision: 'approved' } }]) {
-  test(`a decision clears what was kept for the review (${response ? '409' : '200'})`, async () => {
+// Deciding ends the review: its note, scroll and composer draft are not needed again. When
+// someone else decided first, what was typed here was never sent, so it must survive (R1).
+for (const [name, response, left] of [
+  ['this decision', undefined, ['rv:10:note']],
+  ['a decision made elsewhere', { ok: false, status: 409, data: { id: 9, status: 'decided', decision: 'approved' } },
+    ['rv:9:note', 'rv:9:v1:scroll', 'rv:9:editor', 'rv:10:note']],
+]) {
+  test(`what is kept for the review after ${name}`, async () => {
     const storage = memory();
     const kept = Drafts.create(storage);
     kept.saveNote(9, { text: 'ship it', open: true });
@@ -198,10 +203,32 @@ for (const response of [undefined, { ok: false, status: 409, data: { id: 9, stat
     const { tap } = page({ storage, response });
     tap('approved');
     await flush();
-    assert.deepEqual([...storage.map.keys()], ['rv:10:note']);
+    assert.deepEqual([...storage.map.keys()], left);
   });
 }
 
+test('the decision names the comments on screen', async () => { // R4
+  const { calls, tap } = page({ annotations: [{ id: 4, updated_at: 't4', body: 'x' }] });
+  tap('approved');
+  await flush();
+  assert.deepEqual(plain(calls.api[0].body.seen), [{ id: 4, updated_at: 't4' }]);
+});
+
+test('a decision that missed a comment shows it instead', async () => { // R4
+  const storage = memory();
+  Drafts.create(storage).saveNote(9, { text: 'my note', open: true });
+  const review = { id: 9, status: 'open', annotations: [{ id: 4 }, { id: 5 }] };
+  const { calls, tap, RV } = page({ storage, response: { ok: false, status: 409, data: { code: 'stale', review } } });
+  RV.adopt = (r) => { RV.state.review = r; RV.state.annotations = r.annotations; };
+  tap('approved');
+  await flush();
+  assert.equal(RV.state.annotations.length, 2);
+  assert.equal(RV.isOpen(), true);
+  assert.equal(calls.posted.length, 0);
+  assert.match(calls.toasts[0], /changed on another device/);
+  assert.ok(storage.getItem('rv:9:note'));
+});
+
 test('a failed decision keeps the note', async () => {
   const storage = memory();
   Drafts.create(storage).saveNote(9, { text: 'ship it', open: true });
```

Change `internal/api/reviewui/jstest/drafts.test.js`:

```diff
diff --git a/internal/api/reviewui/jstest/drafts.test.js b/internal/api/reviewui/jstest/drafts.test.js
--- a/internal/api/reviewui/jstest/drafts.test.js
+++ b/internal/api/reviewui/jstest/drafts.test.js
@@ -86,7 +86,7 @@ test('the composer draft keeps its text, its anchor and what it edits', () => {
   const kept = D.create(s, clock());
   const anchor = { start_block: 'b1', end_block: 'b1', start_offset: 3, end_offset: 9, quote: 'lorem' };
   kept.saveEditor(7, { kind: 'comment', anchor, text: 'too vague', edit: null, caret: 9 });
-  assert.deepEqual(kept.loadEditor(7), { kind: 'comment', anchor, text: 'too vague', edit: null, caret: 9 });
+  assert.deepEqual(kept.loadEditor(7), { kind: 'comment', anchor, text: 'too vague', edit: null, caret: 9, base: null, key: null });
   kept.saveEditor(7, { kind: 'deletion', anchor, text: '', edit: 12, caret: 0 });
   assert.equal(kept.loadEditor(7).edit, 12);
   kept.saveEditor(7, null);
```

Create `internal/api/reviewui/jstest/unsent.test.js`:

```js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const Drafts = require('../web/drafts.js');
const { unsentTexts } = require('../web/unsent.js');

function drafts() {
  const m = new Map();
  return Drafts.create({
    get length() { return m.size; },
    key: (i) => [...m.keys()][i] ?? null,
    getItem: (k) => m.get(k) ?? null,
    setItem: (k, v) => { m.set(k, String(v)); },
    removeItem: (k) => { m.delete(k); },
  });
}

const anchor = { start_block: 'b1', end_block: 'b1', quote: 'the table' };

test('text typed in a review decided elsewhere is offered back', () => { // R1, R2
  const d = drafts();
  d.saveNote(9, { text: 'my note', open: true });
  d.saveEditor(9, { kind: 'comment', anchor, text: 'rename it' });
  const got = unsentTexts(d, 9, { open: false, orphan: false });
  assert.deepEqual(got.map((x) => x.text), ['my note', 'rename it']);
  assert.match(got[1].label, /the table/);
});

test('an open review only lists a comment that lost its place', () => {
  const d = drafts();
  d.saveNote(9, { text: 'my note', open: true });
  d.saveEditor(9, { kind: 'comment', anchor, text: 'rename it' });
  assert.deepEqual(unsentTexts(d, 9, { open: true, orphan: false }), []);
  assert.deepEqual(unsentTexts(d, 9, { open: true, orphan: true }).map((x) => x.kind), ['editor']);
});

test('empty drafts are not offered', () => {
  const d = drafts();
  d.saveNote(9, { text: '  ', open: true });
  assert.deepEqual(unsentTexts(d, 9, { open: false, orphan: false }), []);
});

test('a comment draft keeps its key and the version it edits', () => { // R5, R3
  const d = drafts();
  d.saveEditor(9, { kind: 'comment', anchor, text: 'x', edit: 4, base: 't4', key: 'k' });
  const got = d.loadEditor(9);
  assert.equal(got.base, 't4');
  assert.equal(got.key, 'k');
});
```

Change `internal/api/reviewui/reviewui_test.go`:

```diff
diff --git a/internal/api/reviewui/reviewui_test.go b/internal/api/reviewui/reviewui_test.go
--- a/internal/api/reviewui/reviewui_test.go
+++ b/internal/api/reviewui/reviewui_test.go
@@ -84,8 +84,8 @@ var assetRef = regexp.MustCompile(`/r/assets/([A-Za-z0-9._-]+)`)
 func TestAssetsAreHashedTypedAndImmutable(t *testing.T) {
 	_, page := get(t, "/r/1")
 	refs := assetRef.FindAllStringSubmatch(page, -1)
-	if len(refs) != 14 { // app.css, review.css + anchor, drafts, find, doc, select, comments, app, panel, dictate, mic, findbar, main
-		t.Fatalf("review shell references %d assets, want 14: %v", len(refs), refs)
+	if len(refs) != 15 { // app.css, review.css + anchor, drafts, find, doc, select, comments, app, panel, dictate, mic, findbar, main
+		t.Fatalf("review shell references %d assets, want 15: %v", len(refs), refs)
 	}
 	hashed := regexp.MustCompile(`^[a-z]+\.[0-9a-f]{10}\.(js|css)$`)
 	for _, m := range refs {
```

- [ ] **Step 2: Run them and see them fail**

```bash
bash -lc 'node --test internal/api/reviewui/jstest/decide.test.js internal/api/reviewui/jstest/drafts.test.js internal/api/reviewui/jstest/unsent.test.js'
```

Expected: FAIL. The output includes:

```text
✖ tapping Approve sends it at once and tells the iOS app
✖ an already decided review is reported, not posted to the app
```


- [ ] **Step 3: Implement**

Change `internal/api/reviewui/web/doc.js`:

```diff
diff --git a/internal/api/reviewui/web/doc.js b/internal/api/reviewui/web/doc.js
--- a/internal/api/reviewui/web/doc.js
+++ b/internal/api/reviewui/web/doc.js
@@ -129,6 +129,7 @@
     if (RV.state.diffOn) RV.renderDiff();
     else RV.renderDoc();
     RV.renderPanel();
+    if (RV.renderUnsent) RV.renderUnsent();
     if (RV.find) RV.find.refresh(); // web/findbar.js: search the new text nodes again
   };
 })();
```

Change `internal/api/reviewui/web/drafts.js`:

```diff
diff --git a/internal/api/reviewui/web/drafts.js b/internal/api/reviewui/web/drafts.js
--- a/internal/api/reviewui/web/drafts.js
+++ b/internal/api/reviewui/web/drafts.js
@@ -7,8 +7,9 @@
 // Keys (values are JSON with t = last write, ms since epoch):
 //   rv:<id>:v<version>:scroll  {block, frac} or {y}   where the viewport's top was
 //   rv:<id>:note               {text, open}           the note textarea
-//   rv:<id>:editor             {kind, anchor, text, edit, caret}  the open composer
-// All of a review's keys go once it is decided or superseded (clear), and prune() drops
+//   rv:<id>:editor             {kind, anchor, text, edit, caret, base, key}  the open composer
+// All of a review's keys go once this page decides it (clear). When it was decided or replaced
+// elsewhere, the texts stay and web/unsent.js offers them back. prune() drops
 // reviews untouched for 90 days or beyond the 50 most recently touched.
 (function () {
   const PREFIX = 'rv:';
@@ -82,6 +83,8 @@
           kind: v.kind, anchor: v.anchor, text: typeof v.text === 'string' ? v.text : '',
           edit: v.edit == null ? null : v.edit,
           caret: Number.isFinite(v.caret) ? v.caret : null,
+          base: v.base || null, // edit: the annotation's updated_at when the edit began
+          key: v.key || null, // new comment: its client_key, the same on every retry
         };
       },
 
```

Change `internal/api/reviewui/web/main.js`:

```diff
diff --git a/internal/api/reviewui/web/main.js b/internal/api/reviewui/web/main.js
--- a/internal/api/reviewui/web/main.js
+++ b/internal/api/reviewui/web/main.js
@@ -25,15 +25,20 @@
     return res.data;
   }
 
-  // Decided or superseded: nothing kept for this review is needed again.
   const finished = (r) => r.status === 'decided' || r.status === 'superseded';
 
+  // Shows r. When it was decided or replaced elsewhere, what was typed here stays in the drafts
+  // and web/unsent.js offers it back.
   function adopt(r) {
     RV.state.review = r;
     RV.state.blocks = r.blocks || [];
     RV.state.annotations = r.annotations || [];
-    if (finished(r)) RV.state.drafts.clear(r.id);
+    if (r.status !== 'open') { // hidden, not cancelled: its text is still in the drafts
+      $('#composer').hidden = true;
+      $('#composer').replaceChildren();
+    }
   }
+  RV.adopt = adopt;
 
   // --- scroll: kept as a block id plus a fraction of its height (web/drafts.js) ---
   const D = window.RVDrafts;
```

Change `internal/api/reviewui/web/panel.js`:

```diff
diff --git a/internal/api/reviewui/web/panel.js b/internal/api/reviewui/web/panel.js
--- a/internal/api/reviewui/web/panel.js
+++ b/internal/api/reviewui/web/panel.js
@@ -325,16 +325,25 @@
     if (decision === 'rejected' && !rejectArmed) { armReject(); return; }
     disarmReject();
     setBusy(true);
-    const res = await RV.api('POST', `/api/reviews/${r.id}/decision`, { decision, note, source: RV.state.source });
+    const res = await RV.api('POST', `/api/reviews/${r.id}/decision`, {
+      decision, note, source: RV.state.source,
+      seen: RV.state.annotations.map((a) => ({ id: a.id, updated_at: a.updated_at })),
+    });
     setBusy(false);
+    if (res.status === 409 && res.data && res.data.code === 'stale') {
+      RV.adopt(res.data.review); // comments this page had not shown: read them, then decide
+      RV.refresh();
+      RV.toast('The comments changed on another device. Check them, then decide again.');
+      return;
+    }
     if ((res.ok || res.status === 409) && res.data && res.data.id) {
       const { blocks, annotations, content, ...rest } = res.data; // keep what the page already holds
       RV.state.review = { ...RV.state.review, ...rest };
-      RV.state.drafts.clear(r.id); // decided: the note, scroll and composer draft are done with
       if (res.ok) {
+        RV.state.drafts.clear(r.id); // sent: the note, scroll and composer draft are done with
         tellNative(RV.state.review);
       } else {
-        RV.toast('This review was already decided.');
+        RV.toast('This review was already decided. Your decision was not sent.');
       }
       RV.refresh();
       return;
```

Change `internal/api/reviewui/web/review.css`:

```diff
diff --git a/internal/api/reviewui/web/review.css b/internal/api/reviewui/web/review.css
--- a/internal/api/reviewui/web/review.css
+++ b/internal/api/reviewui/web/review.css
@@ -47,6 +47,8 @@ textarea { font: inherit; width: 100%; color: var(--fg); background: var(--bg);
 .banner { background: var(--panel); border: 1px solid var(--line); border-radius: 10px; padding: 10px 12px; margin: 8px 0; font-size: 14px; }
 .banner.warn { background: var(--warn-bg); }
 .banner p { margin: 4px 0; }
+.unsent textarea { width: 100%; box-sizing: border-box; font: inherit; }
+.unsent button + button { margin-left: 8px; }
 .banner button { margin-top: 4px; border: 1px solid var(--line); background: var(--bg); border-radius: 8px; padding: 6px 10px; }
 
 /* layout: document column plus a notes column on wide screens */
```

Change `internal/api/reviewui/web/review.html`:

```diff
diff --git a/internal/api/reviewui/web/review.html b/internal/api/reviewui/web/review.html
--- a/internal/api/reviewui/web/review.html
+++ b/internal/api/reviewui/web/review.html
@@ -11,6 +11,7 @@
 <script src="/r/assets/drafts.js" defer></script>
 <script src="/r/assets/find.js" defer></script>
 <script src="/r/assets/doc.js" defer></script>
+<script src="/r/assets/unsent.js" defer></script>
 <script src="/r/assets/select.js" defer></script>
 <script src="/r/assets/comments.js" defer></script>
 <script src="/r/assets/app.js" defer></script>
@@ -23,6 +24,7 @@
 <body>
 <header id="head"></header>
 <div id="banners"></div>
+<div id="unsent"></div>
 <div id="layout">
   <main id="doc" aria-live="polite" tabindex="-1"></main>
   <aside id="drawer" aria-label="Comments"></aside>
```

Change `internal/api/reviewui/web/select.js`:

```diff
diff --git a/internal/api/reviewui/web/select.js b/internal/api/reviewui/web/select.js
--- a/internal/api/reviewui/web/select.js
+++ b/internal/api/reviewui/web/select.js
@@ -111,14 +111,16 @@
 
   // The composer: a bottom sheet with the quote and a text box. onSave(body) overrides create
   // (used by edit, which passes the annotation's id as `edit`).
-  RV.compose = function ({ kind, anchor, initial, onSave, edit = null, caret = null }) {
+  // `key` names a new comment for the server, so saving again after a lost reply is the same one.
+  RV.compose = function ({ kind, anchor, initial, onSave, edit = null, caret = null, base = null, key = null }) {
+    if (edit == null && !key) key = newKey();
     const box = $('#composer');
     const ta = el('textarea', {
       rows: '3', maxlength: '16000',
       placeholder: kind === 'deletion' ? 'Reason (optional)' : 'Your comment',
     });
     ta.value = initial || '';
-    const keep = () => keepEditor({ kind, anchor, text: ta.value, edit, caret: ta.selectionEnd });
+    const keep = () => keepEditor({ kind, anchor, text: ta.value, edit, caret: ta.selectionEnd, base, key });
     ta.addEventListener('input', keep);
     const close = () => { box.hidden = true; box.replaceChildren(); keepEditor(null); };
     const save = el('button', { type: 'button', class: 'primary', text: kind === 'deletion' ? 'Mark for deletion' : 'Save' });
@@ -128,7 +130,7 @@
       save.disabled = true;
       const ok = onSave
         ? await onSave(body)
-        : await RV.createAnnotation({ ...anchor, kind, body, source: RV.state.source });
+        : await RV.createAnnotation({ ...anchor, kind, body, source: RV.state.source, client_key: key });
       if (ok) close(); else save.disabled = false;
     });
     box.replaceChildren(
@@ -144,29 +146,39 @@
     keep();
   };
 
-  RV.editAnnotation = function (a, text, caret = null) {
-    RV.compose({ kind: a.kind, anchor: a, initial: text, edit: a.id, caret, onSave: (body) => RV.updateAnnotation(a.id, body) });
+  RV.editAnnotation = function (a, text, caret = null, base = a.updated_at) {
+    RV.compose({ kind: a.kind, anchor: a, initial: text, edit: a.id, caret, base, onSave: (body) => RV.updateAnnotation(a.id, body, base) });
   };
 
+  function newKey() {
+    // crypto.randomUUID needs https; getRandomValues does not.
+    return [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, '0')).join('');
+  }
+
   // Reopens the composer left open on this review, if its text or annotation still exists.
   RV.restoreEditor = function () {
     const id = RV.state.review.id;
     const d = RV.state.drafts.loadEditor(id);
     if (!d) return;
-    if (!RV.isOpen()) { RV.state.drafts.saveEditor(id, null); return; }
+    if (!RV.isOpen()) return; // web/unsent.js offers the text back
     if (d.edit != null) {
       const a = RV.state.annotations.find((x) => x.id === d.edit);
-      if (a) RV.editAnnotation(a, d.text, d.caret); else RV.state.drafts.saveEditor(id, null);
+      if (a) RV.editAnnotation(a, d.text, d.caret, d.base || a.updated_at); else orphan();
       return;
     }
     const ids = new Set(RV.state.blocks.map((b) => b.id));
     if (ids.has(d.anchor.start_block) && ids.has(d.anchor.end_block)) {
-      RV.compose({ kind: d.kind, anchor: d.anchor, initial: d.text, caret: d.caret });
+      RV.compose({ kind: d.kind, anchor: d.anchor, initial: d.text, caret: d.caret, key: d.key });
     } else {
-      RV.state.drafts.saveEditor(id, null);
+      orphan();
     }
   };
 
+  function orphan() {
+    RV.state.orphanEditor = true;
+    RV.renderUnsent();
+  }
+
   RV.closeTransient = function () {
     const box = $('#composer');
     if (!box.hidden) keepEditor(null);
@@ -186,8 +198,20 @@
     return false;
   };
 
-  RV.updateAnnotation = async function (id, body) {
-    const res = await RV.api('PATCH', `/api/reviews/${RV.state.review.id}/annotations/${id}`, { body });
+  // base is the updated_at the edit started from. When someone else changed the comment since,
+  // the composer stays open with this text and theirs is shown in the page; saving again from
+  // there replaces it on purpose.
+  RV.updateAnnotation = async function (id, body, base) {
+    const res = await RV.api('PATCH', `/api/reviews/${RV.state.review.id}/annotations/${id}`,
+      base ? { body, expected_updated_at: base } : { body });
+    if (res.status === 409 && res.data && res.data.code === 'stale') {
+      const theirs = res.data.annotation;
+      RV.state.annotations = RV.state.annotations.map((a) => (a.id === id ? theirs : a));
+      RV.refresh();
+      RV.editAnnotation(theirs, body);
+      RV.toast('Changed on another device to: \u201c' + RV.anchor.clip(theirs.body || '', 120) + '\u201d. Save again to replace it.');
+      return false;
+    }
     if (res.ok) {
       RV.state.annotations = RV.state.annotations.map((a) => (a.id === id ? res.data : a));
       RV.refresh();
```

Create `internal/api/reviewui/web/unsent.js`:

```js
'use strict';
// Text the user typed that this review can no longer take: a note or a comment written while the
// review was decided or replaced elsewhere, or a comment on a passage that is gone. It stays in
// localStorage (web/drafts.js) and is shown here to copy or discard, never dropped silently.
// unsentTexts has no DOM, so `node --test` runs it (jstest/unsent.test.js).
(function () {
  // The kept texts to offer back for review id: [{ kind, label, text }]. While the review is
  // open, the note and a restorable comment are in their own fields, so only a comment that lost
  // its place (orphan) is listed.
  function unsentTexts(drafts, id, { open, orphan }) {
    const out = [];
    const note = open ? null : drafts.loadNote(id);
    if (note && note.text.trim()) out.push({ kind: 'note', label: 'Your note was not sent', text: note.text });
    const editor = !open || orphan ? drafts.loadEditor(id) : null;
    if (editor && editor.text.trim()) {
      const quote = editor.anchor.quote ? ` on \u201c${editor.anchor.quote.slice(0, 80)}\u201d` : '';
      out.push({ kind: 'editor', label: `Your comment${quote} was not saved`, text: editor.text });
    }
    return out;
  }

  if (typeof module !== 'undefined') module.exports = { unsentTexts };
  if (typeof window === 'undefined' || !window.RV) return;
  const RV = window.RV;
  const { $, el } = RV;

  RV.renderUnsent = function () {
    const r = RV.state.review;
    const drafts = RV.state.drafts;
    const items = unsentTexts(drafts, r.id, { open: RV.isOpen(), orphan: !!RV.state.orphanEditor });
    $('#unsent').replaceChildren(...items.map((it) => {
      const ta = el('textarea', { rows: '3', readonly: true, 'aria-label': it.label });
      ta.value = it.text;
      return el('div', { class: 'banner warn unsent' },
        el('p', { text: it.label }), ta,
        // execCommand: navigator.clipboard does not exist on a plain http page.
        el('button', { type: 'button', text: 'Copy', onclick: () => { ta.select(); document.execCommand('copy'); RV.toast('Copied.'); } }),
        el('button', {
          type: 'button', text: 'Discard', onclick: () => {
            if (it.kind === 'note') drafts.saveNote(r.id, { text: '', open: false });
            else { drafts.saveEditor(r.id, null); RV.state.orphanEditor = false; }
            RV.renderUnsent();
          },
        }));
    }));
  };
})();
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
bash -lc 'node --test internal/api/reviewui/jstest/decide.test.js internal/api/reviewui/jstest/drafts.test.js internal/api/reviewui/jstest/unsent.test.js'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
bash -lc 'node --test internal/api/reviewui/jstest/'
go vet ./... && go test ./...
```

By hand: open one review on both devices, type a note on B, approve on A, then return to B. The note must be there to copy.

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui/jstest/decide.test.js internal/api/reviewui/jstest/drafts.test.js internal/api/reviewui/jstest/unsent.test.js internal/api/reviewui/reviewui_test.go internal/api/reviewui/web/doc.js internal/api/reviewui/web/drafts.js internal/api/reviewui/web/main.js internal/api/reviewui/web/panel.js internal/api/reviewui/web/review.css internal/api/reviewui/web/review.html internal/api/reviewui/web/select.js internal/api/reviewui/web/unsent.js
git commit -m "Offer back review text that could not be sent"
```

### Task 4: Keep the review page readable offline and up to date

R4, R7 and N5. A page that already shows the review keeps it when a refetch fails, with a short message. One that never loaded tries again every 5 s and when the browser reports the network is back. While visible, it asks for news every 15 s, unless a comment is being typed or text is selected.

**Files:**
- Modify: `internal/api/reviewui/web/main.js:16-28, 79-96`
- Test: `internal/api/reviewui/jstest/main.test.js` (new)

- [ ] **Step 1: Write the failing tests**

Create `internal/api/reviewui/jstest/main.test.js`:

```js
'use strict';
// Runs web/main.js against a stub page: a fake server (answers), manual timers and listeners.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const src = fs.readFileSync(path.join(__dirname, '../web/main.js'), 'utf8');
const Drafts = require('../web/drafts.js');
const flush = () => new Promise((r) => setImmediate(r));
const OFFLINE = { ok: false, status: 0, data: { error: 'Network error' } };
const review = (over = {}) => ({ ok: true, status: 200, data: { id: 9, version: 1, status: 'open', blocks: [], annotations: [], ...over } });

async function page(first) {
  const p = { answer: first, fatal: null, toasts: [], refreshed: 0, reloads: 0, selected: false, timers: [], on: {} };
  const composer = { hidden: true, replaceChildren() {} };
  const listen = (type, fn) => { (p.on[type] = p.on[type] || []).push(fn); };
  const RV = {
    $: () => composer, $$: () => [],
    state: { drafts: Drafts.create(null), annotations: [] },
    api: async () => p.answer,
    toast: (m) => p.toasts.push(m),
    refresh: () => { p.refreshed++; },
    buildDecide() {}, restoreEditor() {}, closeTransient() {}, closePanel() {},
  };
  const document = {
    hidden: false, documentElement: { classList: { add() {} } }, addEventListener: listen,
    createElement: () => ({}), body: { replaceChildren: (el) => { p.fatal = el.textContent; } },
  };
  const window = {
    RV, RVDrafts: Drafts, scrollY: 0, scrollTo() {}, addEventListener: listen,
    getSelection: () => ({ isCollapsed: !p.selected }),
  };
  vm.runInNewContext(src, {
    window, document, URLSearchParams, history: {},
    location: { search: '', pathname: '/r/9', reload: () => { p.reloads++; } },
    setInterval: (fn) => { p.timers.push(fn); }, requestAnimationFrame: (f) => f(),
  });
  await flush();
  return Object.assign(p, {
    RV, composer, document,
    fire: async (type) => { for (const fn of p.on[type] || []) fn({}); await flush(); },
    tick: async () => { for (const fn of p.timers) fn(); await flush(); },
  });
}

test('coming back offline keeps the page readable', async () => { // R7
  const p = await page(review());
  p.answer = OFFLINE;
  await p.fire('visibilitychange');
  assert.equal(p.fatal, null);
  assert.match(p.toasts[0], /Offline/);
  await p.tick();
  assert.equal(p.toasts.length, 1, 'the poll does not repeat the message');
});

test('a page that could not load opens once the server answers', async () => { // N5
  const p = await page(OFFLINE);
  assert.match(p.fatal, /Could not load/);
  await p.tick();
  assert.equal(p.reloads, 0);
  p.answer = review();
  await p.tick();
  assert.equal(p.reloads, 1);
});

test('a comment made elsewhere appears without leaving the page', async () => { // R4
  const p = await page(review());
  const drawn = p.refreshed;
  p.answer = review({ annotations: [{ id: 4 }] });
  p.composer.hidden = false;
  await p.tick();
  assert.equal(p.refreshed, drawn, 'not while a comment is typed');
  p.composer.hidden = true;
  p.selected = true;
  await p.tick();
  assert.equal(p.refreshed, drawn, 'not while text is selected');
  p.selected = false;
  await p.tick();
  assert.equal(p.refreshed, drawn + 1);
  assert.equal(p.RV.state.annotations.length, 1);
  await p.tick();
  assert.equal(p.refreshed, drawn + 1, 'nothing new, nothing redrawn');
});

test('a review decided elsewhere keeps what was typed here', async () => { // R1
  const p = await page(review());
  const cleared = [];
  p.RV.state.drafts.clear = (id) => cleared.push(id);
  p.answer = review({ status: 'decided', decision: 'approved' });
  await p.fire('visibilitychange');
  assert.equal(p.RV.state.review.status, 'decided');
  assert.deepEqual(cleared, []);
});
```

- [ ] **Step 2: Run them and see them fail**

```bash
bash -lc 'node --test internal/api/reviewui/jstest/main.test.js'
```

Expected: FAIL. The output includes:

```text
✖ coming back offline keeps the page readable
✖ a page that could not load opens once the server answers
```


- [ ] **Step 3: Implement**

Change `internal/api/reviewui/web/main.js`:

```diff
diff --git a/internal/api/reviewui/web/main.js b/internal/api/reviewui/web/main.js
--- a/internal/api/reviewui/web/main.js
+++ b/internal/api/reviewui/web/main.js
@@ -16,13 +16,30 @@
     document.body.replaceChildren(p);
   }
 
-  async function fetchReview() {
+  // The review as the server has it, or null. A page that already shows it stays readable when
+  // the server cannot be reached; one that shows nothing yet waits for it.
+  async function fetchReview({ quiet = false } = {}) {
     const res = await RV.api('GET', `/api/reviews/${match[1]}`);
-    if (!res.ok) {
-      fatal(res.status === 404 ? 'This review does not exist. It may have been deleted.' : 'Could not load the review.');
-      return null;
-    }
-    return res.data;
+    if (res.ok) return res.data;
+    if (res.status === 404) fatal('This review does not exist. It may have been deleted.');
+    else if (!RV.state.review) waitForServer();
+    else if (!quiet) RV.toast('Offline. This is the version loaded last.');
+    return null;
+  }
+
+  const RETRY_MS = 5000;
+  let waiting = false;
+  // Nothing could be loaded: say so, and load the page again once the server answers.
+  function waitForServer() {
+    if (waiting) return;
+    waiting = true;
+    fatal('Could not load the review. It opens by itself once the server can be reached.');
+    const again = async () => {
+      const res = await RV.api('GET', `/api/reviews/${match[1]}`);
+      if (res.ok || res.status === 404) location.reload();
+    };
+    setInterval(again, RETRY_MS);
+    window.addEventListener('online', again);
   }
 
   const finished = (r) => r.status === 'decided' || r.status === 'superseded';
@@ -79,18 +96,26 @@
     RV.refresh();
   };
 
-  // Another device may have annotated or decided: look again when the page comes back.
-  document.addEventListener('visibilitychange', async () => {
-    if (document.hidden) { saveScrollSoon.flush(); return; }
-    if (!RV.state.review || RV.state.diffOn || !$('#composer').hidden) return;
-    const r = await fetchReview();
-    if (!r) return;
+  // Another device may have annotated or decided: look again when the page comes back, when the
+  // network does, and every POLL_MS while it is on screen. Not while a comment is being typed or
+  // a passage is selected, because drawing the page again would take the selection away.
+  const POLL_MS = 15000;
+  const selecting = () => { const s = window.getSelection(); return !!s && !s.isCollapsed; };
+  async function pull(opts) {
+    if (document.hidden || !RV.state.review || RV.state.diffOn || !$('#composer').hidden || selecting()) return;
+    const r = await fetchReview(opts);
+    if (!r || !$('#composer').hidden || selecting()) return;
     const sig = (x) => JSON.stringify([x.status, x.decision, x.annotations || []]);
     if (sig(r) !== sig({ ...RV.state.review, annotations: RV.state.annotations })) {
       adopt(r);
       RV.refresh();
     }
+  }
+  document.addEventListener('visibilitychange', () => {
+    if (document.hidden) saveScrollSoon.flush(); else pull();
   });
+  window.addEventListener('online', () => pull({ quiet: true }));
+  setInterval(() => pull({ quiet: true }), POLL_MS);
 
   document.addEventListener('keydown', (e) => {
     if (e.key === 'Escape') { RV.closeTransient(); RV.closePanel(); return; }
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
bash -lc 'node --test internal/api/reviewui/jstest/main.test.js'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
bash -lc 'node --test internal/api/reviewui/jstest/'
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui/jstest/main.test.js internal/api/reviewui/web/main.js
git commit -m "Keep the review page readable offline and up to date"
```

## Done when

- A comment saved twice with one key exists once.
- A stale comment edit shows the other text, and both can be kept.
- A decision that missed a comment is refused, and the page shows it.
- A note typed while the review was decided elsewhere can be copied.
- Going offline and back never replaces the page with an error for good.
- `.claudio/check` passes.
