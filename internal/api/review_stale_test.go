package api

import (
	"strings"
	"testing"
	"time"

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
		c.Review.Status != model.ReviewStatusOpen || len(c.Review.Annotations) != 2 || len(c.Review.Blocks) == 0 {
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

// R2: the reply to the publish is lost and the agent sends it again.
func TestARepeatedPublishStillReturnsTheComments(t *testing.T) {
	for name, byID := range map[string]bool{"with review_id": true, "by path": false} {
		t.Run(name, func(t *testing.T) {
			e := newReviewEnv(t)
			var v1 model.Review
			if code := e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &v1); code != 201 {
				t.Fatalf("v1: %d", code)
			}
			a := annotate(t, e, v1)
			next := newReviewBody(specV1 + "\nMore.\n")
			if byID {
				next["review_id"] = v1.ID
			}
			var first, again model.Review
			if code := e.call(t, "POST", "/api/reviews", next, &first); code != 201 {
				t.Fatalf("v2: %d", code)
			}
			if code := e.call(t, "POST", "/api/reviews", next, &again); code != 200 || again.ID != first.ID {
				t.Fatalf("again: %d %+v", code, again)
			}
			if !strings.Contains(again.UndeliveredFeedback, a.Body) || again.UndeliveredFeedback != first.UndeliveredFeedback {
				t.Fatalf("the retry lost the comment: %q", again.UndeliveredFeedback)
			}
		})
	}
}

// Comments sent as feedback already reached the revision task.
func TestPublishingARevisionReturnsNoComments(t *testing.T) {
	e := newReviewEnv(t)
	rev, _ := openReview(t, e, nil)
	annotate(t, e, rev)
	d := model.ReviewDecision{Decision: model.ReviewDecisionChangesRequested, Source: model.ReviewSourceWeb}
	if code := e.call(t, "POST", decisionPath(rev), d, nil); code != 200 {
		t.Fatalf("send feedback: %d", code)
	}
	next := newReviewBody(specV1 + "\nMore.\n")
	next["review_id"] = rev.ID
	for _, want := range []int{201, 200} {
		var v2 model.Review
		if code := e.call(t, "POST", "/api/reviews", next, &v2); code != want || v2.UndeliveredFeedback != "" {
			t.Fatalf("%d (want %d): %q", code, want, v2.UndeliveredFeedback)
		}
	}
}

// R4: the comment was on screen, but in an older version.
func TestADecisionThatMissedAnEditIsRefused(t *testing.T) {
	e := newReviewEnv(t)
	now := time.Now()
	e.st.Now = func() time.Time { now = now.Add(time.Second); return now }
	rev, _ := openReview(t, e, nil)
	a := annotate(t, e, rev)
	path := "/api/reviews/" + itoa(rev.ID) + "/annotations/" + itoa(a.ID)
	if code := e.call(t, "PATCH", path, model.AnnotationUpdate{Body: "reworded elsewhere"}, nil); code != 200 {
		t.Fatalf("edit: %d", code)
	}
	seen := []model.SeenAnnotation{{ID: a.ID, UpdatedAt: a.UpdatedAt}}
	d := model.ReviewDecision{Decision: model.ReviewDecisionApproved, Source: model.ReviewSourceWeb, Seen: &seen}
	var c model.ReviewConflict
	if code := e.call(t, "POST", decisionPath(rev), d, &c); code != 409 || c.Code != model.ConflictStale {
		t.Fatalf("%d %+v", code, c)
	}
}

// R6: the orchestrator job of an approved spec gets the comments too.
func TestAnApprovedSpecsJobIncludesTheComments(t *testing.T) {
	e := newReviewEnv(t)
	body := newReviewBody(specV1)
	body["path"] = "docs/superpowers/specs/2026-12-24-x-design.md"
	var rev model.Review
	if code := e.call(t, "POST", "/api/reviews", body, &rev); code != 201 {
		t.Fatalf("create: %d", code)
	}
	a := annotate(t, e, rev)
	d := model.ReviewDecision{Decision: model.ReviewDecisionApproved, Source: model.ReviewSourceWeb}
	if code := e.call(t, "POST", decisionPath(rev), d, nil); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	job, err := e.st.OrchestrateJobForReview(rev.ID)
	if err != nil || !strings.Contains(job.Summary, a.Body) || !strings.Contains(job.Summary, a.Quote) {
		t.Fatalf("job summary misses the comment: %q, %v", job.Summary, err)
	}
}
