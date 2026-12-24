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

// R5: the reply to the reworded retry is lost too, and Save is tapped once more.
func TestRepeatingARewordedRetryChangesNothing(t *testing.T) {
	e := newReviewEnv(t)
	now := time.Now()
	e.st.Now = func() time.Time { now = now.Add(time.Second); return now }
	rev, _ := openReview(t, e, nil)
	path := "/api/reviews/" + itoa(rev.ID) + "/annotations"
	body := commentBody()
	body["client_key"] = "k1"
	if code := e.call(t, "POST", path, body, nil); code != 201 {
		t.Fatalf("first: %d", code)
	}
	body["body"] = "reworded before the retry"
	var reworded, again model.ReviewAnnotation
	if code := e.call(t, "POST", path, body, &reworded); code != 201 {
		t.Fatalf("reworded: %d", code)
	}
	if code := e.call(t, "POST", path, body, &again); code != 201 || !again.UpdatedAt.Equal(reworded.UpdatedAt) {
		t.Fatalf("again: %d, updated_at %v, want %v", code, again.UpdatedAt, reworded.UpdatedAt)
	}
}
