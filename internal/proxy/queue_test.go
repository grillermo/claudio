package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// add_to_queue creates an unplaced draft task in the session's app, on hold for its first
// seconds; the end of the hold queues the orchestrator pass that places it in the graph.
func TestAddToQueue(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "add_to_queue",
		Arguments: map[string]any{"prompt": "  Add a dark mode toggle  "},
	})
	if err != nil || res.IsError {
		t.Fatalf("add_to_queue failed: %v, %+v", err, res)
	}
	var out AddToQueueOutput
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	tk := out.Task
	if tk.ID == 0 || tk.App != "claudio" || tk.Prompt != "Add a dark mode toggle" || tk.Status != model.TaskStatusOnHold || tk.PrevStatus != model.TaskStatusDraft || tk.ProjectID != nil || !tk.OrchestratorNeeded {
		t.Fatalf("unexpected task: %s", b)
	}

	if !strings.Contains(out.Message, "Do not implement it in this session") {
		t.Errorf("the result must tell the session not to do the work: %q", out.Message)
	}
	if !strings.Contains(out.Message, "on hold for about 10 seconds") {
		t.Errorf("the result must say the task is on hold: %q", out.Message)
	}
	tools, err := h.session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools.Tools {
		if tl.Name == "add_to_queue" && !strings.Contains(tl.Description, "Rule: after calling this, do not implement the task") {
			t.Errorf("add_to_queue's description lost its do-not-implement rule: %q", tl.Description)
		}
		if tl.Name == "add_to_queue" && (!strings.Contains(tl.Description, "Define the task before calling") ||
			!strings.Contains(tl.Description, "this server's ask_question tool")) {
			t.Errorf("add_to_queue's description lost its define-first rule or its ask_question step: %q", tl.Description)
		}
	}

	h.store.Now = func() time.Time { return time.Now().Add(model.NewTaskHold) }
	if released, err := h.store.ReleaseExpiredHolds(); err != nil || len(released) != 1 {
		t.Fatalf("released %+v, %v", released, err)
	}
	resp, err := http.Get(h.srv.URL + "/api/orchestrate/jobs")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var q model.OrchestrateQueue
	json.NewDecoder(resp.Body).Decode(&q)
	if len(q.Jobs) != 1 || q.Jobs[0].App != "claudio" || q.Jobs[0].Status != model.OrchestrateQueued {
		t.Fatalf("want one queued orchestrator job for claudio, got %+v", q.Jobs)
	}

	res, err = h.session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "add_to_queue", Arguments: map[string]any{"prompt": "x", "app": "other", "title": "Other thing"},
	})
	if err != nil || res.IsError {
		t.Fatalf("add_to_queue with app failed: %v, %+v", err, res)
	}
	b, _ = json.Marshal(res.StructuredContent)
	json.Unmarshal(b, &out)
	if out.Task.App != "other" || out.Task.Title != "Other thing" {
		t.Fatalf("explicit app/title ignored: %s", b)
	}

	res, err = h.session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "add_to_queue", Arguments: map[string]any{"prompt": "   "},
	})
	if err == nil && !res.IsError {
		t.Fatal("add_to_queue accepted an empty prompt")
	}
}

func TestAppFromCwd(t *testing.T) {
	for cwd, want := range map[string]string{
		"/home/u/c/claudio":                 "claudio",
		"/Users/u/c/claudio/.worktrees/t-4": "claudio",
		"/home/u/c/claudio/ios/Sources":     "claudio",
		"/home/u/c":                         "",
		"/tmp/elsewhere":                    "",
	} {
		if got := appFromCwd(cwd); got != want {
			t.Errorf("appFromCwd(%q) = %q, want %q", cwd, got, want)
		}
	}
}
