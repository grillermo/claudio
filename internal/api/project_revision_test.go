package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// proposeRevision posts a revision that rewrites one task of a project and returns its review, the
// rewritten task and the information task.
func proposeRevision(t *testing.T, e *reviewEnv) (r model.Review, edited, info model.Task) {
	t.Helper()
	proj, err := e.st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "TV remote"})
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range []*model.Task{&edited, &info} {
		if *task, err = e.st.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &proj.ID, Title: "T", Prompt: "old"}); err != nil {
			t.Fatal(err)
		}
	}
	var res model.SuggestionsResult
	c := e.call(t, "POST", "/api/apps/claudio/suggestions", map[string]any{"revision": map[string]any{
		"project_id": proj.ID, "info_task_id": info.ID, "summary": "News.",
		"edits":     []any{map[string]any{"task_id": edited.ID, "prompt": "new", "reason": "news"}},
		"new_tasks": []any{map[string]any{"client_id": "a", "title": "Added", "prompt": "do", "reason": "needed"}},
	}}, &res)
	if c != 200 || res.Review == nil || res.Review.URL == "" || res.Review.Content != "" {
		t.Fatalf("suggestions: %d %+v", c, res)
	}
	if push := e.wantPush(t); push.event != model.ReviewEventCreated || push.review.ID != res.Review.ID {
		t.Fatalf("push: %+v", push)
	}
	return *res.Review, edited, info
}

func TestApprovingARevisionOverTheAPI(t *testing.T) {
	e := newReviewEnv(t)
	r, edited, info := proposeRevision(t, e)

	var conflict model.TransitionConflict
	if c := e.call(t, "POST", "/api/tasks/"+itoa(info.ID)+"/transitions/approve", map[string]any{}, &conflict); c != http.StatusConflict ||
		!strings.Contains(conflict.Error, "review #"+itoa(r.ID)) {
		t.Fatalf("approve the information task: %d %+v", c, conflict)
	}

	jobs, _ := e.st.ListOrchestrateJobs()
	events := e.events()
	var got model.Review
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "note": "ok", "source": "ios"}, &got); c != 200 || got.Status != "decided" {
		t.Fatalf("approve: %d %+v", c, got)
	}
	types := eventTypes(events())
	for _, want := range []string{"review.updated", "task.updated", "task.created"} {
		if !strings.Contains(types, want) {
			t.Errorf("events lack %s: %s", want, types)
		}
	}
	if strings.Contains(types, "orchestrate.queued") {
		t.Errorf("approving queued a pass: %s", types)
	}
	if now, _ := e.st.ListOrchestrateJobs(); len(now) != len(jobs) {
		t.Errorf("jobs: %+v", now)
	}
	if task, _ := e.st.GetTask(edited.ID); task.Prompt != "new" {
		t.Errorf("not applied: %+v", task)
	}
	if task, _ := e.st.GetTask(info.ID); task.Status != model.TaskStatusCancelled {
		t.Errorf("info: %+v", task)
	}
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "rejected", "source": "ios"}, nil); c != http.StatusConflict {
		t.Errorf("second decision: %d", c)
	}
}

func TestSkippedRevisionChangesAreNotified(t *testing.T) {
	e := newReviewEnv(t)
	r, edited, _ := proposeRevision(t, e)
	if c := e.call(t, "PATCH", "/api/tasks/"+itoa(edited.ID), map[string]string{"prompt": "mine"}, nil); c != 200 {
		t.Fatalf("edit: %d", c)
	}
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "web"}, nil); c != 200 {
		t.Fatalf("approve: %d", c)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		ns, err := e.st.RecentNotifications(time.Now().Add(-time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if len(ns) == 1 && ns[0].Status == model.NotificationSent {
			if !strings.Contains(ns[0].Body, "#"+itoa(edited.ID)) {
				t.Errorf("body: %q", ns[0].Body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("notifications: %+v", ns)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var full model.Review
	e.call(t, "GET", "/api/reviews/"+itoa(r.ID), nil, &full)
	if !strings.Contains(full.Content, "Skipped when you approved this") {
		t.Errorf("document:\n%s", full.Content)
	}
}

func TestFeedbackOnARevisionQueuesAPass(t *testing.T) {
	e := newReviewEnv(t)
	r, _, _ := proposeRevision(t, e)
	annotate(t, e, r)
	before, _ := e.st.ListTasks("", "")
	events := e.events()
	var got model.Review
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "note": "Smaller.", "source": "ios"}, &got); c != 200 ||
		got.Status != "revising" || got.RevisionTaskID != nil {
		t.Fatalf("feedback: %d %+v", c, got)
	}
	if types := eventTypes(events()); types != "review.updated,orchestrate.queued" {
		t.Errorf("events: %s", types)
	}
	if now, _ := e.st.ListTasks("", ""); len(now) != len(before) {
		t.Errorf("a Revise task was created: %+v", now)
	}
	jobs, _ := e.st.ListOrchestrateJobs()
	last := jobs[len(jobs)-1]
	for _, want := range []string{"Smaller.", "Say more.", `"revision"`} {
		if !strings.Contains(last.Summary, want) {
			t.Errorf("job lacks %q: %s", want, last.Summary)
		}
	}
}
