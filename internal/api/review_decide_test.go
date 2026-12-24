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
	if got := eventTypes(events()); got != "review.updated,orchestrate.queued,task.updated" {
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

// TestFeedbackRevisionV2ApproveLoop is the spec's closed loop: create v1 for task T, annotate,
// send feedback (queued revision task R), R's agent publishes v2 with review_id (v1 superseded,
// re-notified with a diff summary), the user approves v2, and the ORIGINAL task T is approved.
func TestFeedbackRevisionV2ApproveLoop(t *testing.T) {
	e := newReviewEnv(t)
	v1, orig := openReview(t, e, nil)
	annotate(t, e, v1)

	// 1. Send feedback.
	var revising model.Review
	if c := e.call(t, "POST", decisionPath(v1), map[string]string{"decision": "changes_requested", "note": "Add a rollout section.", "source": "ios"}, &revising); c != 200 {
		t.Fatalf("feedback: %d", c)
	}
	rev, _ := e.st.GetTask(*revising.RevisionTaskID)
	if rev.Status != model.TaskStatusQueued || !strings.Contains(rev.Prompt, "Add a rollout section.") {
		t.Fatalf("revision task: %+v", rev)
	}

	// 2. The revision agent publishes v2 through create_review(review_id=...).
	var v2 model.Review
	next := map[string]any{"review_id": v1.ID, "content": specV1 + "\n## Rollout\n\nShip it behind a flag.\n",
		"summary": "Spec with rollout.", "change_summary": "Added the Rollout section.", "task_id": rev.ID}
	if c := e.call(t, "POST", "/api/reviews", next, &v2); c != 201 {
		t.Fatalf("v2: %d", c)
	}
	if v2.Version != 2 || v2.TaskID == nil || *v2.TaskID != orig.ID {
		t.Fatalf("v2 keeps the ORIGINATING task link (not the revision task's): %+v", v2)
	}
	push := e.wantPush(t)
	if push.event != model.ReviewEventRevised || push.review.ID != v2.ID || push.review.ChangeSummary != "Added the Rollout section." ||
		!strings.Contains(push.review.DiffSummary, "+") {
		t.Fatalf("revised push: %+v", push)
	}
	var old model.Review
	e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, &old)
	if old.Status != "superseded" || old.NextReviewID == nil || *old.NextReviewID != v2.ID {
		t.Fatalf("v1 after v2: %+v", old)
	}

	// 3. Approve v2: the originating task is approved.
	var done model.Review
	if c := e.call(t, "POST", decisionPath(v2), map[string]string{"decision": "approved", "source": "ios"}, &done); c != 200 || done.Decision != "approved" {
		t.Fatalf("approve v2: %d %+v", c, done)
	}
	after, _ := e.st.GetTask(orig.ID)
	if after.ApprovalStatus != model.TaskApprovalApproved || after.ApprovedAt == nil {
		t.Fatalf("original task after v2 approval: %+v", after)
	}
	// 4. v1 can no longer be decided (first-decision-wins applies to superseded reviews too).
	if c := e.call(t, "POST", decisionPath(v1), map[string]string{"decision": "approved", "source": "web"}, nil); c != 409 {
		t.Fatalf("deciding the superseded v1: want 409, got %d", c)
	}
}

// specReview posts a review of a spec (docs/superpowers/specs/*-design.md) with no task.
func specReview(t *testing.T, e *reviewEnv, path string) model.Review {
	t.Helper()
	body := newReviewBody(specV1)
	body["path"] = path
	var r model.Review
	if c := e.call(t, "POST", "/api/reviews", body, &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	e.wantPush(t)
	return r
}

func docJobsOf(t *testing.T, e *reviewEnv) []model.OrchestrateJob {
	t.Helper()
	jobs, err := e.st.ListOrchestrateJobs()
	if err != nil {
		t.Fatal(err)
	}
	var out []model.OrchestrateJob
	for _, j := range jobs {
		if j.DocumentPath != "" {
			out = append(out, j)
		}
	}
	return out
}

func TestApprovingSpecReviewQueuesOrchestratorOnce(t *testing.T) {
	e := newReviewEnv(t)
	path := "docs/superpowers/specs/2026-12-23-thing-design.md"
	r := specReview(t, e, path)
	events := e.events()
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "ios"}, nil); c != 200 {
		t.Fatalf("approve: %d", c)
	}
	if got := eventTypes(events()); got != "review.updated,orchestrate.queued" {
		t.Fatalf("events: %s", got)
	}
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "web"}, nil); c != 409 {
		t.Fatalf("repeat approval: %d", c)
	}
	jobs := docJobsOf(t, e)
	if len(jobs) != 1 || jobs[0].App != "claudio" || jobs[0].DocumentPath != path || jobs[0].Status != model.OrchestrateQueued {
		t.Fatalf("jobs: %+v", jobs)
	}
}

func TestApprovingOtherDocumentQueuesOrchestrator(t *testing.T) {
	e := newReviewEnv(t)
	r := specReview(t, e, "docs/spec.md")
	events := e.events()
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "ios"}, nil); c != 200 {
		t.Fatalf("approve: %d", c)
	}
	if got := eventTypes(events()); got != "review.updated,orchestrate.queued" {
		t.Fatalf("events: %s", got)
	}
	if jobs := docJobsOf(t, e); len(jobs) != 1 || jobs[0].DocumentKind != model.DocumentKindOther {
		t.Fatalf("jobs: %+v", jobs)
	}
}

func TestApprovingPlanOrIndexReviewQueuesOrchestratorOnce(t *testing.T) {
	const plan = "docs/superpowers/plans/2026-12-24-thing-1.md"
	for name, c := range map[string]struct {
		path, content string
		implemented   bool
		jobs          int
	}{
		"plan":              {plan, "# Plan\n", false, 1},
		"index":             {"docs/thing/README.md", "# Plans\n\n1. [one](../superpowers/plans/2026-12-24-thing-1.md)\n", false, 1},
		"unrelated":         {"docs/thing/README.md", "# Notes\n", false, 1},
		"implemented plan":  {plan, "# Plan\n", true, 0},
		"implemented index": {"docs/thing/README.md", "[one](../superpowers/plans/2026-12-24-thing-1.md)\n", true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			e := newReviewEnv(t)
			if c.implemented {
				if _, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Kind: model.TaskKindExecute, PlanPath: plan, Title: "Execute", Prompt: "go"}); err != nil {
					t.Fatal(err)
				}
			}
			body := newReviewBody(c.content)
			body["path"] = c.path
			var r model.Review
			if code := e.call(t, "POST", "/api/reviews", body, &r); code != 201 {
				t.Fatalf("create: %d", code)
			}
			e.wantPush(t)
			events := e.events()
			if code := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "ios"}, nil); code != 200 {
				t.Fatalf("approve: %d", code)
			}
			want := "review.updated"
			if c.jobs == 1 {
				want += ",orchestrate.queued"
			}
			if got := eventTypes(events()); got != want {
				t.Fatalf("events: %s, want %s", got, want)
			}
			if code := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "web"}, nil); code != 409 {
				t.Fatalf("repeat approval: %d", code)
			}
			jobs := docJobsOf(t, e)
			if len(jobs) != c.jobs || (c.jobs == 1 && (jobs[0].DocumentPath != c.path || jobs[0].App != "claudio")) {
				t.Fatalf("jobs: %+v", jobs)
			}
		})
	}
}
