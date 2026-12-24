package api

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

const questionsMD = "# Q\n\n```radio\nWhich store?\n- SQLite\n- Postgres\n```\n\n```checkbox\nWhich exports?\n- CSV\n- PDF\n- JSON\n```\n"

func questionReview(t *testing.T, e *reviewEnv) model.Review {
	t.Helper()
	task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Ask", Prompt: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	body := newReviewBody(questionsMD)
	body["task_id"] = task.ID
	var r model.Review
	if c := e.call(t, "POST", "/api/reviews", body, &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	e.wantPush(t)
	return r
}

func answer(t *testing.T, e *reviewEnv, r model.Review, block string, selected ...int) int {
	t.Helper()
	return e.call(t, "PUT", "/api/reviews/"+itoa(r.ID)+"/answers/"+block, map[string]any{"selected": selected, "source": "ios"}, nil)
}

func TestAnswersAloneCanBeSentAsFeedback(t *testing.T) {
	e := newReviewEnv(t)
	r := questionReview(t, e)
	for _, c := range []struct {
		block string
		sel   []int
		want  int
	}{
		{"b1", []int{0}, 200}, {"b1", []int{1}, 200}, {"b2", []int{2, 0}, 200},
		{"b1", []int{0, 1}, 422}, {"b2", []int{3}, 422}, {"b0", []int{0}, 404}, {"b9", []int{0}, 404},
	} {
		if got := answer(t, e, r, c.block, c.sel...); got != c.want {
			t.Errorf("%s %v: got %d, want %d", c.block, c.sel, got, c.want)
		}
	}
	var got model.Review
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "source": "ios"}, &got); c != 200 || got.RevisionTaskID == nil {
		t.Fatalf("feedback: %d %+v", c, got)
	}
	task, err := e.st.GetTask(*got.RevisionTaskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- [ ] SQLite", "- [x] Postgres", "- [x] CSV", "- [ ] PDF", "- [x] JSON", "checked option"} {
		if !strings.Contains(task.Prompt, want) {
			t.Errorf("revision prompt lacks %q:\n%s", want, task.Prompt)
		}
	}
	if c := answer(t, e, r, "b1", 0); c != 409 {
		t.Errorf("answering while revising: want 409, got %d", c)
	}
}

func TestApprovingWithAnswersStoresThemOnTheTask(t *testing.T) {
	e := newReviewEnv(t)
	r := questionReview(t, e)
	answer(t, e, r, "b1", 0)
	var got model.Review
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "web"}, &got); c != 200 || got.Decision != "approved_with_note" {
		t.Fatalf("approve: %d %+v", c, got)
	}
	task, _ := e.st.GetTask(*r.TaskID)
	if !strings.Contains(task.ApprovalNote, "- [x] SQLite") {
		t.Fatalf("approval note: %q", task.ApprovalNote)
	}
}

func TestClearedAnswerIsNoFeedback(t *testing.T) {
	e := newReviewEnv(t)
	r := questionReview(t, e)
	answer(t, e, r, "b1", 0)
	answer(t, e, r, "b1")
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "source": "web"}, nil); c != 422 {
		t.Fatalf("want 422, got %d", c)
	}
}

// The agent replaces a version the user had only answered questions in.
func TestPublishingOverAnOpenVersionReturnsItsAnswers(t *testing.T) {
	e := newReviewEnv(t)
	r := questionReview(t, e)
	answer(t, e, r, "b1", 1)
	next := newReviewBody(questionsMD + "\nMore.\n")
	next["review_id"] = r.ID
	var v2 model.Review
	if c := e.call(t, "POST", "/api/reviews", next, &v2); c != 201 || !strings.Contains(v2.UndeliveredFeedback, "- [x] Postgres") {
		t.Fatalf("the answer reaches nobody: %d %q", c, v2.UndeliveredFeedback)
	}
}
