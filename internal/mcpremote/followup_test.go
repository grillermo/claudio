package mcpremote

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestFollowUpContextBlockWithSummaryAndBranch(t *testing.T) {
	orig := model.Task{ID: 39, Title: " Connector ", App: "claudio", Branch: "claudio/task-39",
		Status: model.TaskStatusDone, Summary: "  Did it.  ", Prompt: " Build it. "}
	want := "Follow-up to task #39 \"Connector\" (app claudio, branch claudio/task-39)\n\n" +
		"Previous task summary:\nDid it.\n\nOriginal task prompt:\nBuild it."
	if got := followUpContextBlock(orig); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestFollowUpContextBlockWithoutSummaryOrBranch(t *testing.T) {
	running := model.Task{ID: 7, App: "claudio", Status: model.TaskStatusRunning, Prompt: "p"}
	want := "Follow-up to task #7 \"Task #7\" (app claudio, status running)\n\n" +
		"Previous task summary:\nsummary not available yet\n\nOriginal task prompt:\np"
	if got := followUpContextBlock(running); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// A done task without a summary has no summary section at all.
	done := model.Task{ID: 7, Title: "T", App: "claudio", Status: model.TaskStatusDone}
	if got := followUpContextBlock(done); got != "Follow-up to task #7 \"T\" (app claudio)" {
		t.Fatalf("got %q", got)
	}
}

func TestFollowUpContextBlockListsCommits(t *testing.T) {
	orig := model.Task{ID: 39, Title: "Connector", App: "claudio", Status: model.TaskStatusDone,
		Summary: "Did it.", Commits: []string{"aaa111", "bbb222"}}
	want := "Follow-up to task #39 \"Connector\" (app claudio)\n\n" +
		"Previous task summary:\nDid it.\n\n" +
		"Commits task #39 merged to main (oldest first; git show <hash> for each):\naaa111\nbbb222"
	if got := followUpContextBlock(orig); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// No commits (not merged through Claudio, or not done yet): no section at all.
	if got := followUpContextBlock(model.Task{ID: 7, Title: "T", App: "a", Status: model.TaskStatusDone}); strings.Contains(got, "Commits") {
		t.Fatalf("got %q, want no commits section", got)
	}
}

func TestFollowUpContextBlockTruncates(t *testing.T) {
	orig := model.Task{ID: 1, Title: "T", App: "a", Status: model.TaskStatusDone,
		Summary: strings.Repeat("é", followUpSummaryChars+10), Prompt: strings.Repeat("p", followUpPromptChars+1)}
	got := followUpContextBlock(orig)
	if !strings.Contains(got, "Previous task summary:\n"+strings.Repeat("é", followUpSummaryChars)+"… [truncated]\n\n") {
		t.Fatalf("summary not cut at %d characters: %q", followUpSummaryChars, got[:80])
	}
	if !strings.HasSuffix(got, "Original task prompt:\n"+strings.Repeat("p", followUpPromptChars)+"… [truncated]") {
		t.Fatal("prompt not cut")
	}
	exact := strings.Repeat("x", followUpPromptChars)
	if truncateFollowUp(exact, followUpPromptChars) != exact {
		t.Fatal("a text at the limit must not be cut")
	}
}

func TestComposeFollowUpPutsUserTextFirst(t *testing.T) {
	orig := model.Task{ID: 39, Title: "T", App: "a", Status: model.TaskStatusDone}
	block := followUpContextBlock(orig)
	if got := composeFollowUp("  fix the docs \n", orig); got != "fix the docs\n\n"+block {
		t.Fatalf("got %q", got)
	}
	if got := composeFollowUp("  ", orig); got != "Follow-up to task #39.\n\n"+block {
		t.Fatalf("empty text: got %q", got)
	}
}

func TestFollowUpEdgeAndRefusal(t *testing.T) {
	if followUpEdge(model.Task{ID: 39, Status: model.TaskStatusCancelled}) != nil {
		t.Fatal("a cancelled original gets no follow-up, so no edge")
	}
	for _, st := range []string{model.TaskStatusDone, model.TaskStatusDraft, model.TaskStatusQueued, model.TaskStatusRunning,
		model.TaskStatusCompleting, model.TaskStatusNeedsReview, model.TaskStatusOnHold} {
		e := followUpEdge(model.Task{ID: 39, Status: st})
		if e == nil || *e != (model.AddDependencyRequest{DepKind: "task", DepID: 39, Source: "user", Reason: "Follow-up to task #39"}) {
			t.Fatalf("%s: got %+v", st, e)
		}
		if !offersFollowUp(st) {
			t.Fatalf("%s must allow a follow-up", st)
		}
	}
	if offersFollowUp(model.TaskStatusCancelled) || !offersFollowUp(model.TaskStatusDone) {
		t.Fatal("only cancelled tasks refuse a follow-up")
	}
}

// A done original still gets the edge, so the graph connects the two (task #448); it is
// already satisfied, so the follow-up does not wait.
func TestAddFollowUpTaskToADoneTaskLinksIt(t *testing.T) {
	h := newHarness(t)
	orig := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Connector", Prompt: "Build the connector"})
	h.finish(t, orig.ID, "It works.")
	orig, _ = h.store.GetTask(orig.ID)

	var out FollowUpOutput
	h.call(t, "add_follow_up_task", map[string]any{"task_id": orig.ID, "prompt": "Document it", "title": "Docs"}, &out)
	if out.App != "claudio" || out.Title != "Docs" || out.Status != model.TaskStatusOnHold ||
		!strings.Contains(out.Message, "as a draft, on hold for about 10 seconds") || !out.LinkedToOriginal || out.WaitsOnOriginal ||
		out.FollowsUp != orig.ID || !strings.Contains(out.Message, fmt.Sprintf("linked to task %d on the graph", orig.ID)) {
		t.Fatalf("got %+v", out)
	}
	stored, err := h.store.GetTask(out.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Prompt != composeFollowUp("Document it", orig) || !strings.Contains(stored.Prompt, "It works.") {
		t.Fatalf("prompt: %q", stored.Prompt)
	}
	deps := h.deps(t, out.ID)
	if len(deps) != 1 || deps[0].DepKind != "task" || deps[0].DepID != orig.ID || deps[0].Reason != fmt.Sprintf("Follow-up to task #%d", orig.ID) {
		t.Fatalf("want one edge from the done task %d, got %+v", orig.ID, deps)
	}
	if after, _ := h.store.GetTask(orig.ID); after.Status != model.TaskStatusDone {
		t.Fatalf("the done original changed: %+v", after)
	}
}

func TestAddFollowUpTaskWaitsOnAnUnfinishedTask(t *testing.T) {
	h := newHarness(t)
	orig := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Running"})
	h.setStatus(t, orig.ID, model.TaskStatusQueued)

	var out FollowUpOutput
	h.call(t, "add_follow_up_task", map[string]any{"task_id": orig.ID, "prompt": ""}, &out)
	if !out.LinkedToOriginal || !out.WaitsOnOriginal || !strings.Contains(out.Message, fmt.Sprintf("waits on task %d", orig.ID)) {
		t.Fatalf("got %+v", out)
	}
	stored, _ := h.store.GetTask(out.ID)
	if !strings.HasPrefix(stored.Prompt, fmt.Sprintf("Follow-up to task #%d.\n\n", orig.ID)) ||
		!strings.Contains(stored.Prompt, "status queued") || !strings.Contains(stored.Prompt, followUpNoSummary) {
		t.Fatalf("prompt: %q", stored.Prompt)
	}
	deps := h.deps(t, out.ID)
	if len(deps) != 1 || deps[0].DepKind != "task" || deps[0].DepID != orig.ID || deps[0].Reason != fmt.Sprintf("Follow-up to task #%d", orig.ID) {
		t.Fatalf("want one edge to %d, got %+v", orig.ID, deps)
	}
}

func TestAddFollowUpTaskRefusals(t *testing.T) {
	h := newHarness(t)
	gone := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Gone"})
	h.setStatus(t, gone.ID, model.TaskStatusCancelled)
	for args, want := range map[string]map[string]any{
		"was cancelled":       {"task_id": gone.ID, "prompt": "x"},
		"no task with id 9":   {"task_id": 999, "prompt": "x"},
		"task_id is required": {"task_id": 0, "prompt": "x"},
	} {
		if msg := h.callErr(t, "add_follow_up_task", want); !strings.Contains(msg, args) {
			t.Fatalf("want %q, got %q", args, msg)
		}
	}
	if ts, _ := h.store.ListTasks("", ""); len(ts) != 0 {
		t.Fatalf("a refusal must create nothing, got %d tasks", len(ts))
	}
}

func TestAddFollowUpTaskKeepsTheTaskWhenTheEdgeFails(t *testing.T) {
	h := newHarnessWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dependencies") {
				http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	orig := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Draft"})
	var out FollowUpOutput
	h.call(t, "add_follow_up_task", map[string]any{"task_id": orig.ID, "prompt": "then this"}, &out)
	if out.ID == 0 || out.LinkedToOriginal || out.WaitsOnOriginal || !strings.Contains(out.Message, "could not be linked") {
		t.Fatalf("got %+v", out)
	}
	if _, err := h.store.GetTask(out.ID); err != nil {
		t.Fatalf("the follow-up must be kept: %v", err)
	}
}

// deps returns the edges out of task id (what it waits on), from the app graph.
func (h *harness) deps(t *testing.T, id int64) []model.Dependency {
	t.Helper()
	task, err := h.store.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	g, err := h.store.AppGraph(task.App)
	if err != nil {
		t.Fatal(err)
	}
	var out []model.Dependency
	for _, e := range g.Edges {
		if e.ToKind == "task" && e.ToID == id && e.Source != "asked_by" {
			out = append(out, model.Dependency{ID: e.ID, TaskID: id, DepKind: e.FromKind, DepID: e.FromID, Source: e.Source, Reason: e.Reason})
		}
	}
	return out
}

func TestAddFollowUpTaskJoinsTheLoopRunOfItsOriginal(t *testing.T) {
	h := newHarness(t)
	lp, err := h.store.CreateLoop(model.CreateLoopRequest{Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "claudio", Prompt: "Look"})
	if err != nil {
		t.Fatal(err)
	}
	orig := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Investigate", Prompt: "Look"})
	res, err := h.store.AttachLoopTasks(lp.Slug, model.AttachLoopTasksRequest{Tasks: []model.AttachLoopTask{{TaskID: orig.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	var out FollowUpOutput
	h.call(t, "add_follow_up_task", map[string]any{"task_id": orig.ID, "prompt": "Fix it"}, &out)
	got, err := h.store.GetTask(out.ID)
	if err != nil || got.LoopRunID == nil || *got.LoopRunID != res.Runs[0].ID || got.LoopPart != model.LoopPartFollowUp {
		t.Fatalf("follow-up: %+v, %v", got, err)
	}
}
