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
