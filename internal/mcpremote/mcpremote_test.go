package mcpremote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"claudio/internal/api"
	"claudio/internal/hub"
	"claudio/internal/apppicker"
	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testToken = "0123456789abcdef0123456789abcdef-test"

// harness runs a real claudio-server API in-process, claudio-mcp's handler in front of it,
// and an MCP client that reaches the handler over streamable HTTP with the bearer token.
type harness struct {
	api     *httptest.Server
	mcp     *httptest.Server
	store   *store.Store
	session *mcp.ClientSession
}

// bearer adds an Authorization header to every request, as the connector's API key does.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

func newHarness(t *testing.T) *harness { return newHarnessWith(t, nil) }

// newHarnessWith is newHarness with wrap, when not nil, in front of claudio-server's API.
func newHarnessWith(t *testing.T, wrap func(http.Handler) http.Handler) *harness {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "mcp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	var apiHandler http.Handler = (&api.Server{Store: st, Hub: hub.New(), MaxWait: time.Second}).Handler()
	if wrap != nil {
		apiHandler = wrap(apiHandler)
	}
	apiSrv := httptest.NewServer(apiHandler)
	t.Cleanup(apiSrv.Close)
	h, err := Handler(&Client{BaseURL: apiSrv.URL, HTTP: apiSrv.Client()}, testToken, "test")
	if err != nil {
		t.Fatal(err)
	}
	mcpSrv := httptest.NewServer(h)
	t.Cleanup(mcpSrv.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   mcpSrv.URL + Path,
		HTTPClient: &http.Client{Transport: bearer{token: testToken, next: http.DefaultTransport}},
		MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return &harness{api: apiSrv, mcp: mcpSrv, store: st, session: session}
}

// call runs a tool and decodes its structured result into out. It fails the test on a tool
// error; use callErr to expect one.
func (h *harness) call(t *testing.T, tool string, args any, out any) {
	t.Helper()
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if res.IsError {
		t.Fatalf("%s: tool error: %s", tool, text(res))
	}
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatalf("%s: decode %s: %v", tool, b, err)
	}
}

// callErr runs a tool that must fail and returns its error text.
func (h *harness) callErr(t *testing.T, tool string, args any) string {
	t.Helper()
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if !res.IsError {
		t.Fatalf("%s: want a tool error, got %v", tool, res.StructuredContent)
	}
	return text(res)
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func (h *harness) task(t *testing.T, req model.CreateTaskRequest) model.Task {
	t.Helper()
	if req.Prompt == "" {
		req.Prompt = "do " + req.Title
	}
	task, err := h.store.CreateTask(req)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func (h *harness) setStatus(t *testing.T, id int64, status string) model.Task {
	t.Helper()
	if status == model.TaskStatusDone {
		// PATCH done only resolves a task that needs review: walk a draft there first
		// (approve, then a failed launch).
		queued := model.TaskStatusQueued
		if _, err := h.store.UpdateTask(id, model.UpdateTaskRequest{Status: &queued}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.store.MarkMerged(id, model.MergedRequest{Error: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	task, err := h.store.UpdateTask(id, model.UpdateTaskRequest{Status: &status})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func (h *harness) project(t *testing.T, app, title string) model.Project {
	t.Helper()
	p, err := h.store.CreateProject(model.CreateProjectRequest{App: app, Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ids(ts []TaskBrief) []int64 {
	out := []int64{}
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return out
}

// --- auth ---

func TestHandlerRejectsShortToken(t *testing.T) {
	for _, tok := range []string{"", "short"} {
		if _, err := Handler(&Client{}, tok, "test"); err == nil {
			t.Fatalf("token %q: want an error", tok)
		}
	}
}

func TestUnauthenticatedRequestsAreRejected(t *testing.T) {
	h := newHarness(t)
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`
	for name, auth := range map[string]string{
		"no header":    "",
		"wrong token":  "Bearer " + strings.Repeat("x", len(testToken)),
		"token prefix": "Bearer " + testToken[:MinTokenLen],
		"basic scheme": "Basic " + testToken,
		"bare token":   testToken,
	} {
		for _, method := range []string{"POST", "GET", "DELETE"} {
			req, _ := http.NewRequest(method, h.mcp.URL+Path, strings.NewReader(initBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("%s %s: want 401, got %d", name, method, resp.StatusCode)
			}
		}
	}
}

func TestOnlyTheMCPPathIsServed(t *testing.T) {
	h := newHarness(t)
	// Nothing of claudio-server's API shows through, with or without the token.
	for _, path := range []string{"/", "/api/tasks", "/health", "/ws", "/mcp/x"} {
		req, _ := http.NewRequest("GET", h.mcp.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+testToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: want 404, got %d", path, resp.StatusCode)
		}
	}
}

func TestValidTokenIsAcceptedThroughATunnel(t *testing.T) {
	h := newHarness(t)
	// The tunnel connects on loopback with the public Host header; the token is what counts.
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`
	req, _ := http.NewRequest("POST", h.mcp.URL+Path, strings.NewReader(body))
	req.Host = "claudio-mcp.example.com"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(buf.String(), `"serverInfo"`) {
		t.Fatalf("want an initialize result, got %d %s", resp.StatusCode, buf.String())
	}

	// And the SDK client, sending the token, lists every tool.
	tools, err := h.session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	want := "add_follow_up_task add_task approve_project approve_task get_task list_apps list_projects list_tasks search_tasks"
	if got := strings.Join(sorted(names), " "); got != want {
		t.Fatalf("want tools %q, got %q", want, got)
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// --- tools ---

func TestListTasks(t *testing.T) {
	h := newHarness(t)
	p := h.project(t, "claudio", "Remote MCP")
	a := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Draft one", ProjectID: &p.ID})
	b := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Queued one"})
	h.setStatus(t, b.ID, model.TaskStatusQueued)
	other := h.task(t, model.CreateTaskRequest{App: "rulinky", Title: "Other app"})
	done := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Done one"})
	h.setStatus(t, done.ID, model.TaskStatusDone)

	var out TasksOutput
	h.call(t, "list_tasks", map[string]any{}, &out)
	if fmt.Sprint(ids(out.Tasks)) != fmt.Sprint([]int64{other.ID, b.ID, a.ID}) || out.HasMore {
		t.Fatalf("active: want newest first without done, got %v", ids(out.Tasks))
	}
	if got := out.Tasks[2]; got.Project != "Remote MCP" || got.Status != model.TaskStatusDraft || got.App != "claudio" {
		t.Fatalf("want a brief with project and status, got %+v", got)
	}

	h.call(t, "list_tasks", map[string]any{"app": "Claudio"}, &out)
	if fmt.Sprint(ids(out.Tasks)) != fmt.Sprint([]int64{b.ID, a.ID}) {
		t.Fatalf("app filter: got %v", ids(out.Tasks))
	}
	for _, project := range []string{"remote", fmt.Sprint(p.ID), fmt.Sprintf("#%d", p.ID)} {
		h.call(t, "list_tasks", map[string]any{"project": project}, &out)
		if fmt.Sprint(ids(out.Tasks)) != fmt.Sprint([]int64{a.ID}) {
			t.Fatalf("project %q: got %v", project, ids(out.Tasks))
		}
	}
	h.call(t, "list_tasks", map[string]any{"status": "queued"}, &out)
	if fmt.Sprint(ids(out.Tasks)) != fmt.Sprint([]int64{b.ID}) {
		t.Fatalf("queued: got %v", ids(out.Tasks))
	}
	h.call(t, "list_tasks", map[string]any{"status": "done"}, &out)
	if fmt.Sprint(ids(out.Tasks)) != fmt.Sprint([]int64{done.ID}) || out.Tasks[0].CompletedAt == nil {
		t.Fatalf("done: got %+v", out.Tasks)
	}
	h.call(t, "list_tasks", map[string]any{"status": "all", "app": "claudio"}, &out)
	if fmt.Sprint(ids(out.Tasks)) != fmt.Sprint([]int64{b.ID, a.ID, done.ID}) {
		t.Fatalf("all: want active then done, got %v", ids(out.Tasks))
	}
	h.call(t, "list_tasks", map[string]any{"limit": 2}, &out)
	if out.Count != 2 || !out.HasMore {
		t.Fatalf("limit: want 2 with more, got %+v", out)
	}
	if msg := h.callErr(t, "list_tasks", map[string]any{"status": "bogus"}); !strings.Contains(msg, "unknown status") {
		t.Fatalf("want an unknown status error, got %q", msg)
	}
}

func TestListDoneTasksPagesUntilTheFilterFills(t *testing.T) {
	h := newHarness(t)
	// Two old claudio done tasks behind a full page of newer done tasks of another app.
	for i := range 2 {
		h.setStatus(t, h.task(t, model.CreateTaskRequest{App: "claudio", Title: fmt.Sprint("old ", i)}).ID, model.TaskStatusDone)
	}
	for i := range donePageSize {
		h.setStatus(t, h.task(t, model.CreateTaskRequest{App: "noise", Title: fmt.Sprint("newer ", i)}).ID, model.TaskStatusDone)
	}
	var out TasksOutput
	h.call(t, "list_tasks", map[string]any{"status": "done", "app": "claudio"}, &out)
	if len(out.Tasks) != 2 || out.HasMore {
		t.Fatalf("want both claudio done tasks past the first page, got %+v", out)
	}
}

func TestGetTask(t *testing.T) {
	h := newHarness(t)
	task := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Detail", Prompt: "the long prompt"})
	h.store.CompleteTask(task.ID, "it works")
	var out TaskOutput
	h.call(t, "get_task", map[string]any{"id": task.ID}, &out)
	if out.Task.ID != task.ID || out.Task.Prompt != "" {
		t.Fatalf("want the task without its prompt, got %+v", out.Task)
	}
	h.call(t, "get_task", map[string]any{"id": task.ID, "include_prompt": true}, &out)
	if out.Task.Prompt != "the long prompt" {
		t.Fatalf("want the prompt, got %+v", out.Task)
	}
	if msg := h.callErr(t, "get_task", map[string]any{"id": 9999}); !strings.Contains(msg, "no task with id 9999") {
		t.Fatalf("want a not found error, got %q", msg)
	}
}

func TestGetTaskCarriesTheSummary(t *testing.T) {
	h := newHarness(t)
	task := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Summed"})
	h.setStatus(t, task.ID, model.TaskStatusQueued)
	if _, err := h.store.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"}); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("word ", 100)
	if _, err := h.store.CompleteTask(task.ID, long); err != nil {
		t.Fatal(err)
	}
	var out TaskOutput
	h.call(t, "get_task", map[string]any{"id": task.ID}, &out)
	if out.Task.Summary != strings.TrimSpace(long) || out.Task.RunnerMachine != "pc" {
		t.Fatalf("want the full summary and runner, got %+v", out.Task)
	}
	var list TasksOutput
	h.call(t, "list_tasks", map[string]any{"status": "completing"}, &list)
	if len(list.Tasks) != 1 || len([]rune(list.Tasks[0].Summary)) > summaryChars {
		t.Fatalf("want a cut summary in lists, got %+v", list.Tasks)
	}
}

// finish runs a task through running and complete_task to done with summary.
func (h *harness) finish(t *testing.T, id int64, summary string) {
	t.Helper()
	h.setStatus(t, id, model.TaskStatusQueued)
	if _, err := h.store.ClaimTask(id, model.ClaimRequest{RunnerMachine: "pc"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.CompleteTask(id, summary); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.MarkMerged(id, model.MergedRequest{OK: true}); err != nil {
		t.Fatal(err)
	}
}

// "What are the results of task 39?" is get_task with id 39: a done task's Markdown summary
// comes back whole, however long, with no message.
func TestGetTaskReturnsADoneTasksFullMarkdownSummary(t *testing.T) {
	h := newHarness(t)
	task := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Results"})
	var b strings.Builder
	b.WriteString("## Results\n\n- **Changed** `internal/mcpremote/tools.go` — ünïcode ✓\n")
	for i := 0; b.Len() < 8000; i++ {
		fmt.Fprintf(&b, "- line %d with `code`, *emphasis* and a [link](https://example.com/%d)\n", i, i)
	}
	b.WriteString("\n**Tests:** go test ./... passed")
	summary := b.String()
	h.finish(t, task.ID, summary)

	var out TaskOutput
	h.call(t, "get_task", map[string]any{"id": task.ID}, &out)
	if out.Task.Status != model.TaskStatusDone || out.Task.Summary != summary || out.Message != "" {
		t.Fatalf("want the done task's whole summary (%d bytes), got status %q, %d bytes, message %q",
			len(summary), out.Task.Status, len(out.Task.Summary), out.Message)
	}
	// A model may send the id as a float-looking JSON number.
	h.call(t, "get_task", json.RawMessage(fmt.Sprintf(`{"id": %d.0}`, task.ID)), &out)
	if out.Task.Summary != summary {
		t.Fatalf("want the summary for id %d.0, got %d bytes", task.ID, len(out.Task.Summary))
	}
}

func TestGetTaskSaysWhenThereIsNoSummaryYet(t *testing.T) {
	h := newHarness(t)
	draft := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Draft"})
	running := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Running"})
	h.setStatus(t, running.ID, model.TaskStatusQueued)
	if _, err := h.store.ClaimTask(running.ID, model.ClaimRequest{RunnerMachine: "pc"}); err != nil {
		t.Fatal(err)
	}
	for id, status := range map[int64]string{draft.ID: "draft", running.ID: "running"} {
		var out TaskOutput
		h.call(t, "get_task", map[string]any{"id": id}, &out)
		want := fmt.Sprintf("Task %d has no summary yet: it is %s.", id, status)
		if out.Task.Status != status || out.Task.Summary != "" || !strings.HasPrefix(out.Message, want) {
			t.Fatalf("want %q, got status %q, message %q", want, out.Task.Status, out.Message)
		}
	}
	if msg := h.callErr(t, "get_task", map[string]any{"id": 39}); !strings.Contains(msg, "no task with id 39") {
		t.Fatalf("want a not found error, got %q", msg)
	}
	if msg := h.callErr(t, "get_task", map[string]any{"id": 0}); !strings.Contains(msg, "id is required") {
		t.Fatalf("want a missing id error, got %q", msg)
	}
}

func TestGetTaskCapsAHugeSummary(t *testing.T) {
	h := newHarness(t)
	task := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Huge"})
	h.finish(t, task.ID, strings.Repeat("é", maxSummaryChars+1234))
	var out TaskOutput
	h.call(t, "get_task", map[string]any{"id": task.ID}, &out)
	want := strings.Repeat("é", maxSummaryChars) + "\n\n[truncated, 1234 more characters]"
	if out.Task.Summary != want {
		t.Fatalf("want the summary cut at %d characters with a note, got %d runes ending %q",
			maxSummaryChars, len([]rune(out.Task.Summary)), out.Task.Summary[max(0, len(out.Task.Summary)-60):])
	}
}

func TestSearchTasksReusesTheCompletedSearch(t *testing.T) {
	h := newHarness(t)
	box := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Search box"})
	h.setStatus(t, box.ID, model.TaskStatusDone)
	typo := h.task(t, model.CreateTaskRequest{App: "rulinky", Title: "Seach results"})
	h.setStatus(t, typo.ID, model.TaskStatusDone)
	h.setStatus(t, h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Unrelated"}).ID, model.TaskStatusDone)
	draft := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Search draft"})

	// scope=done answers exactly what the iOS Completed tab's search does.
	resp, err := http.Get(h.api.URL + "/api/tasks?status=done&limit=20&q=" + url.QueryEscape("search"))
	if err != nil {
		t.Fatal(err)
	}
	var page model.TaskPage
	json.NewDecoder(resp.Body).Decode(&page)
	resp.Body.Close()
	var apiIDs []int64
	for _, task := range page.Tasks {
		apiIDs = append(apiIDs, task.ID)
	}
	var out TasksOutput
	h.call(t, "search_tasks", map[string]any{"query": "search", "scope": "done", "limit": 20}, &out)
	if fmt.Sprint(ids(out.Tasks)) != fmt.Sprint(apiIDs) || len(apiIDs) != 2 {
		t.Fatalf("want the Completed search's %v, got %v", apiIDs, ids(out.Tasks))
	}

	h.call(t, "search_tasks", map[string]any{"query": "serch"}, &out)
	if len(out.Tasks) != 3 {
		t.Fatalf("all: want 2 done and the draft, got %v", ids(out.Tasks))
	}
	h.call(t, "search_tasks", map[string]any{"query": "search", "scope": "active"}, &out)
	if fmt.Sprint(ids(out.Tasks)) != fmt.Sprint([]int64{draft.ID}) {
		t.Fatalf("active: got %v", ids(out.Tasks))
	}
	h.call(t, "search_tasks", map[string]any{"query": "search", "app": "rulinky"}, &out)
	if fmt.Sprint(ids(out.Tasks)) != fmt.Sprint([]int64{typo.ID}) {
		t.Fatalf("app filter: got %v", ids(out.Tasks))
	}
	h.call(t, "search_tasks", map[string]any{"query": fmt.Sprintf("#%d", typo.ID)}, &out)
	if len(out.Tasks) == 0 || out.Tasks[0].ID != typo.ID {
		t.Fatalf("id: want %d first, got %v", typo.ID, ids(out.Tasks))
	}
	h.call(t, "search_tasks", map[string]any{"query": "search", "limit": 1}, &out)
	if out.Count != 1 || !out.HasMore {
		t.Fatalf("limit: want 1 with more, got %+v", out)
	}
	for args, want := range map[string]string{`{"query":" "}`: "query is required", `{"query":"a","scope":"x"}`: "unknown scope"} {
		var m map[string]any
		json.Unmarshal([]byte(args), &m)
		if msg := h.callErr(t, "search_tasks", m); !strings.Contains(msg, want) {
			t.Fatalf("%s: want %q, got %q", args, want, msg)
		}
	}
}

func TestAddTask(t *testing.T) {
	h := newHarness(t)
	h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Makes the app known"})
	p := h.project(t, "claudio", "Remote MCP server")
	h.project(t, "claudio", "Remote MCP docs")

	var out TaskOutput
	h.call(t, "add_task", map[string]any{"app": "Claudio", "prompt": "Add a list_apps tool", "title": "list_apps"}, &out)
	if out.Task.App != "claudio" || out.Task.Status != model.TaskStatusOnHold || out.Task.HeldFrom != model.TaskStatusDraft ||
		out.Task.Title != "list_apps" || out.Task.ProjectID != nil || !strings.Contains(out.Message, "as a draft, on hold for about 10 seconds") {
		t.Fatalf("want a new draft in claudio, got %q %+v", out.Message, out.Task)
	}
	if msg := h.callErr(t, "approve_task", map[string]any{"id": out.Task.ID}); !strings.Contains(msg, "just added") {
		t.Fatalf("approving a task that was just added: %q", msg)
	}
	stored, err := h.store.GetTask(out.Task.ID)
	if err != nil || !stored.OrchestratorNeeded {
		t.Fatalf("want a task waiting for the orchestrator, got %+v %v", stored, err)
	}
	for _, app := range []string{"new-app", "New App"} {
		h.call(t, "add_task", map[string]any{"app": app, "prompt": "a new app called recipes"}, &out)
		if out.Task.App != apppicker.NewAppName {
			t.Fatalf("add_task app %q: want %q, got %+v", app, apppicker.NewAppName, out.Task)
		}
	}

	for _, project := range []string{"remote mcp server", fmt.Sprint(p.ID)} {
		h.call(t, "add_task", map[string]any{"app": "claudio", "prompt": "x", "project": project}, &out)
		if out.Task.ProjectID == nil || *out.Task.ProjectID != p.ID {
			t.Fatalf("project %q: want project %d, got %+v", project, p.ID, out.Task)
		}
	}
	for args, want := range map[string]string{
		`{"app":"nope","prompt":"x"}`:                       "unknown app",
		`{"app":"claudio","prompt":" "}`:                    "required",
		`{"app":"claudio","prompt":"x","project":"remote"}`: "several projects",
		`{"app":"claudio","prompt":"x","project":"zebra"}`:  "no project matching",
		`{"app":"claudio","prompt":"x","project":"999999"}`: "no project 999999",
	} {
		var m map[string]any
		json.Unmarshal([]byte(args), &m)
		if msg := h.callErr(t, "add_task", m); !strings.Contains(msg, want) {
			t.Fatalf("%s: want %q, got %q", args, want, msg)
		}
	}
}

func TestApproveTask(t *testing.T) {
	h := newHarness(t)
	p := h.project(t, "claudio", "Feature")
	placed := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Placed draft", ProjectID: &p.ID})

	var out TaskOutput
	h.call(t, "approve_task", map[string]any{"id": placed.ID}, &out)
	if out.Task.Status != model.TaskStatusQueued {
		t.Fatalf("want queued, got %+v", out.Task)
	}
	if msg := h.callErr(t, "approve_task", map[string]any{"id": placed.ID}); !strings.Contains(msg, "is queued, not a draft") {
		t.Fatalf("want a not-a-draft error, got %q", msg)
	}

	held := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Held draft", ProjectID: &p.ID})
	resp, err := http.Post(fmt.Sprintf("%s/api/tasks/%d/hold", h.api.URL, held.ID), "application/json", nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("hold: %v %v", resp, err)
	}
	resp.Body.Close()
	if msg := h.callErr(t, "approve_task", map[string]any{"id": held.ID}); !strings.Contains(msg, "on hold") {
		t.Fatalf("want an on-hold error, got %q", msg)
	}
	if got, _ := h.store.GetTask(held.ID); got.Status != model.TaskStatusOnHold {
		t.Fatalf("the held task must stay held, got %s", got.Status)
	}

	unplaced := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Unplaced"})
	if msg := h.callErr(t, "approve_task", map[string]any{"id": unplaced.ID}); !strings.Contains(msg, "orchestrator") {
		t.Fatalf("want an unplaced error, got %q", msg)
	}
	if msg := h.callErr(t, "approve_task", map[string]any{"id": 9999}); !strings.Contains(msg, "no task with id 9999") {
		t.Fatalf("want a not found error, got %q", msg)
	}
}

// An editor can open the draft between the tool's read and its approve: the server then keeps
// it on hold and the answer must not claim it is queued.
func TestApproveTaskOpenedInAnEditorMeanwhile(t *testing.T) {
	var st *store.Store
	h := newHarnessWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/transitions/approve") {
				id, _ := strconv.ParseInt(strings.Split(r.URL.Path, "/")[3], 10, 64)
				if _, err := st.Fire(id, lifecycle.Hold, store.FireOpts{Holder: "phone"}); err != nil {
					t.Error(err)
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	st = h.store
	p := h.project(t, "claudio", "Feature")
	task := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Draft", ProjectID: &p.ID})

	var out TaskOutput
	h.call(t, "approve_task", map[string]any{"id": task.ID}, &out)
	if out.Task.Status != model.TaskStatusOnHold || !strings.Contains(out.Message, "queued once the editor closes") {
		t.Fatalf("got %q for %+v", out.Message, out.Task)
	}
}

func TestApproveProject(t *testing.T) {
	h := newHarness(t)
	p := h.project(t, "claudio", "Feature")
	a := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "A", ProjectID: &p.ID})
	b := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "B", ProjectID: &p.ID})

	var out ApproveProjectOutput
	h.call(t, "approve_project", map[string]any{"id": p.ID}, &out)
	if !out.Project.Approved || len(out.Queued) != 2 {
		t.Fatalf("want an approved project with 2 queued tasks, got %+v", out)
	}
	for _, id := range []int64{a.ID, b.ID} {
		if got, _ := h.store.GetTask(id); got.Status != model.TaskStatusQueued {
			t.Fatalf("task %d: want queued, got %s", id, got.Status)
		}
	}
	h.call(t, "approve_project", map[string]any{"id": p.ID}, &out)
	if len(out.Queued) != 0 || !strings.Contains(out.Message, "no drafts") {
		t.Fatalf("again: want nothing queued, got %+v", out)
	}
	if msg := h.callErr(t, "approve_project", map[string]any{"id": 9999}); !strings.Contains(msg, "no project with id 9999") {
		t.Fatalf("want a not found error, got %q", msg)
	}
}

func TestListAppsAndProjects(t *testing.T) {
	h := newHarness(t)
	h.task(t, model.CreateTaskRequest{App: "claudio", Title: "A"})
	p := h.project(t, "claudio", "Feature")
	var apps ListAppsOutput
	h.call(t, "list_apps", map[string]any{}, &apps)
	if len(apps.Apps) != 1 || apps.Apps[0].App != "claudio" || apps.Apps[0].Draft != 1 {
		t.Fatalf("want claudio with one draft, got %+v", apps)
	}
	var ps ListProjectsOutput
	h.call(t, "list_projects", map[string]any{"app": "claudio"}, &ps)
	if len(ps.Projects) != 1 || ps.Projects[0].ID != p.ID || ps.Projects[0].Title != "Feature" {
		t.Fatalf("want the project, got %+v", ps)
	}
}

func TestBriefCarriesActions(t *testing.T) {
	b := brief(model.Task{ID: 1, Status: "queued", DisplayStatus: "queued", Holdable: true,
		Actions: []model.TaskAction{{Trigger: "move_to_draft", Style: "default"}, {Trigger: "cancel", Style: "destructive"}}})
	if b.DisplayStatus != "queued" || !b.Holdable || !slices.Equal(b.Actions, []string{"move_to_draft", "cancel"}) {
		t.Fatalf("brief: %+v", b)
	}
}
