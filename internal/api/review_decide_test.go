package api

import (
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// openReview posts a review linked to a fresh draft task and returns both.
func openReview(t *testing.T, e *reviewEnv, project *int64) (model.Review, model.Task) {
	t.Helper()
	task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Write the spec", Prompt: "write", ProjectID: project})
	if err != nil {
		t.Fatal(err)
	}
	body := newReviewBody(specV1)
	body["task_id"] = task.ID
	var r model.Review
	if c := e.call(t, "POST", "/api/reviews", body, &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	e.wantPush(t)
	return r, task
}

func decisionPath(r model.Review) string { return "/api/reviews/" + itoa(r.ID) + "/decision" }

func annotate(t *testing.T, e *reviewEnv, r model.Review) model.ReviewAnnotation {
	t.Helper()
	var a model.ReviewAnnotation
	if c := e.call(t, "POST", "/api/reviews/"+itoa(r.ID)+"/annotations", commentBody(), &a); c != 201 {
		t.Fatalf("annotate: %d", c)
	}
	return a
}

func TestApproveMarksTaskApprovedAndQueuesDraft(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	if task.Status != model.TaskStatusDraft {
		t.Fatalf("setup: task should be draft, is %s", task.Status)
	}
	events := e.events()
	var got model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "ios"}, &got)
	if c != 200 || got.Status != "decided" || got.Decision != "approved" || got.DecidedSource != "ios" {
		t.Fatalf("approve: %d %+v", c, got)
	}
	after, _ := e.st.GetTask(task.ID)
	if after.ApprovalStatus != model.TaskApprovalApproved || after.ApprovedAt == nil || after.Status != model.TaskStatusQueued {
		t.Fatalf("task: %+v", after)
	}
	if got := eventTypes(events()); got != "review.updated,task.updated" {
		t.Fatalf("events: %s", got)
	}
	select {
	case n := <-e.n.badges:
		if n != 0 {
			t.Fatalf("badge after deciding the only open review: %d", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no badge push after the decision")
	}
}

func TestApproveWithAnnotationsIsApprovedWithNoteAndStoresFeedback(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	annotate(t, e, r)
	var got model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "note": "Looks good overall.", "source": "web"}, &got)
	if c != 200 || got.Decision != "approved_with_note" {
		t.Fatalf("D7: %d %+v", c, got)
	}
	after, _ := e.st.GetTask(task.ID)
	for _, want := range []string{"Looks good overall.", "Intro", "Say more."} {
		if !strings.Contains(after.ApprovalNote, want) {
			t.Errorf("approval_note misses %q: %q", want, after.ApprovalNote)
		}
	}
}

func TestApproveWithNoteNeedsFeedback(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved_with_note", "source": "web"}, nil); c != 422 {
		t.Fatalf("want 422, got %d", c)
	}
}

func TestRejectMarksTaskRejectedAndSpawnsNothing(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	before, _ := e.st.ListTasks("", "")
	var got model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "rejected", "note": "Wrong direction.", "source": "web"}, &got)
	if c != 200 || got.Status != "decided" || got.Decision != "rejected" || got.RevisionTaskID != nil {
		t.Fatalf("reject: %d %+v", c, got)
	}
	after, _ := e.st.GetTask(task.ID)
	if after.ApprovalStatus != model.TaskApprovalRejected || after.ApprovalNote != "Wrong direction." {
		t.Fatalf("task: %+v", after)
	}
	now, _ := e.st.ListTasks("", "")
	if len(now) != len(before) {
		t.Fatalf("reject must not create tasks: %d -> %d", len(before), len(now))
	}
}

func TestSendFeedbackQueuesRevisionTask(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	annotate(t, e, r)
	events := e.events()
	var got model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "note": "Tighten it.", "source": "ios"}, &got)
	if c != 200 || got.Status != "revising" || got.Decision != "changes_requested" || got.RevisionTaskID == nil {
		t.Fatalf("feedback: %d %+v", c, got)
	}
	rev, err := e.st.GetTask(*got.RevisionTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if rev.Status != model.TaskStatusQueued || rev.Kind != model.TaskKindTask || rev.App != "claudio" ||
		rev.Title != "Revise Spec (v2)" {
		t.Fatalf("revision task: %+v", rev)
	}
	for _, want := range []string{"review_id: " + itoa(r.ID), "docs/spec.md", "Tighten it.", "Say more.", "Intro"} {
		if !strings.Contains(rev.Prompt, want) {
			t.Errorf("revision prompt misses %q:\n%s", want, rev.Prompt)
		}
	}
	if orig, _ := e.st.GetTask(task.ID); orig.ApprovalStatus != model.TaskApprovalPending {
		t.Fatalf("feedback leaves the originating task pending, got %q", orig.ApprovalStatus)
	}
	if got := eventTypes(events()); got != "review.updated,task.created" {
		t.Fatalf("events: %s", got)
	}
	// Annotations are frozen once feedback is sent.
	if c := e.call(t, "POST", "/api/reviews/"+itoa(r.ID)+"/annotations", commentBody(), nil); c != 409 {
		t.Fatalf("annotate while revising: want 409, got %d", c)
	}
}

func TestSendFeedbackNeedsNoteOrAnnotation(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "source": "web"}, nil); c != 422 {
		t.Fatalf("want 422, got %d", c)
	}
	var still model.Review
	e.call(t, "GET", "/api/reviews/"+itoa(r.ID), nil, &still)
	if still.Status != "open" {
		t.Fatalf("a refused decision leaves the review open, got %s", still.Status)
	}
}

func TestRevisionTaskInheritsLiveProjectButNotDoneOne(t *testing.T) {
	e := newReviewEnv(t)
	live, err := e.st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Live project"})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := openReview(t, e, &live.ID)
	var got model.Review
	e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "note": "Fix.", "source": "web"}, &got)
	rev, _ := e.st.GetTask(*got.RevisionTaskID)
	if rev.ProjectID == nil || *rev.ProjectID != live.ID {
		t.Fatalf("revision task should join the project: %+v", rev)
	}
}

func TestDecisionIsFirstWins(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "web"}, nil)
	var stored model.Review
	c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "rejected", "source": "ios"}, &stored)
	if c != 409 || stored.ID != r.ID || stored.Decision != "approved" || stored.Status != "decided" {
		t.Fatalf("second decision: %d %+v", c, stored)
	}
	if c := e.call(t, "POST", decisionPath(model.Review{ID: 9999}), map[string]string{"decision": "approved", "source": "web"}, nil); c != 404 {
		t.Fatalf("unknown review: want 404, got %d", c)
	}
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "maybe", "source": "web"}, nil); c != 409 {
		t.Fatalf("a decided review answers 409 before validating: got %d", c)
	}
}

func TestDecisionRejectsBadInput(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "maybe", "source": "web"}, nil); c != 422 {
		t.Fatalf("unknown decision: want 422, got %d", c)
	}
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "tv"}, nil); c != 422 {
		t.Fatalf("unknown source: want 422, got %d", c)
	}
}
