package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/api"
	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// harness runs a real claudio-server API in-process and an MCP client connected to the proxy.
type harness struct {
	srv      *httptest.Server
	store    *store.Store
	session  *mcp.ClientSession
	progress chan float64
}

func newHarness(t *testing.T, opt Options) *harness {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "proxy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&api.Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MaxBackoff: 100 * time.Millisecond,
		Session: model.Session{ID: "test-session", Machine: "pc", Cwd: "/c/claudio"}}
	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(server, c, opt)

	h := &harness{srv: srv, store: st, progress: make(chan float64, 100)}
	ct, st2 := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, st2, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) { h.progress <- r.Params.Progress },
	})
	h.session, err = client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.session.Close() })
	return h
}

func (h *harness) answer(t *testing.T, id int64, a model.Answer) int {
	t.Helper()
	b, _ := json.Marshal(a)
	resp, err := http.Post(fmt.Sprintf("%s/api/questions/%d/answer", h.srv.URL, id), "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (h *harness) openIDs(t *testing.T) []int64 {
	t.Helper()
	resp, err := http.Get(h.srv.URL + "/api/questions?status=open")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var qs []model.Question
	json.NewDecoder(resp.Body).Decode(&qs)
	var ids []int64
	for _, q := range qs {
		ids = append(ids, q.ID)
	}
	return ids
}

var twoQuestions = map[string]any{
	"summary": "Picking a color and a size.",
	"questions": []map[string]any{
		{"question": "Which color?", "header": "Color", "options": []map[string]string{{"label": "Red"}, {"label": "Blue"}}, "multiSelect": false},
		{"question": "Which sizes?", "header": "Size", "options": []map[string]string{{"label": "S"}, {"label": "M"}, {"label": "L"}}, "multiSelect": true},
	},
}

func callAsk(ctx context.Context, h *harness, args any) (AskOutput, error) {
	params := &mcp.CallToolParams{Name: "ask_question", Arguments: args}
	params.SetProgressToken("tok")
	res, err := h.session.CallTool(ctx, params)
	if err != nil {
		return AskOutput{}, err
	}
	if res.IsError {
		return AskOutput{}, fmt.Errorf("tool error: %v", res.Content)
	}
	var out AskOutput
	b, _ := json.Marshal(res.StructuredContent)
	err = json.Unmarshal(b, &out)
	return out, err
}

func waitForOpen(t *testing.T, h *harness, n int) []int64 {
	t.Helper()
	for i := 0; i < 50; i++ {
		if ids := h.openIDs(t); len(ids) == n {
			return ids
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("never saw %d open cards", n)
	return nil
}

func TestAskBlocksUntilEveryCardIsAnswered(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: time.Hour})
	type result struct {
		out AskOutput
		err error
	}
	got := make(chan result, 1)
	go func() {
		out, err := callAsk(context.Background(), h, twoQuestions)
		got <- result{out, err}
	}()
	ids := waitForOpen(t, h, 2)
	h.answer(t, ids[0], model.Answer{Selected: []string{"Blue"}, Note: "darker if possible", Source: "app"})
	select {
	case <-got:
		t.Fatal("returned with one card still open")
	case <-time.After(300 * time.Millisecond):
	}
	h.answer(t, ids[1], model.Answer{Selected: []string{"S", "L"}, Source: "app"})
	select {
	case r := <-got:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if len(r.out.Answers) != 2 || r.out.Answers[0].Note != "darker if possible" || len(r.out.Answers[1].Selected) != 2 {
			t.Fatalf("got %+v", r.out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ask_question did not return after both answers")
	}
}

func TestAskSendsProgressWhileWaiting(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go callAsk(ctx, h, twoQuestions)
	select {
	case p := <-h.progress:
		if p < 1 {
			t.Fatalf("progress %v", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no progress notification")
	}
}

func TestAskReturnsPendingAfterMaxBlock(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	out, err := callAsk(context.Background(), h, twoQuestions)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Pending {
		t.Fatalf("want pending, got %+v", out)
	}
	if ids := h.openIDs(t); len(ids) != 2 {
		t.Fatalf("cards should stay open, got %v", ids)
	}
}

func TestReaskAfterAnswerReturnsAtOnce(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	callAsk(context.Background(), h, twoQuestions) // pending
	for _, id := range h.openIDs(t) {
		h.answer(t, id, model.Answer{Text: "whatever you think", Source: "app"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := callAsk(ctx, h, twoQuestions)
	if err != nil || out.Pending || len(out.Answers) != 2 {
		t.Fatalf("want both stored answers at once, got %+v, %v", out, err)
	}
}

func TestRecordAnswerFirstWins(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	callAsk(context.Background(), h, twoQuestions)
	ids := h.openIDs(t)
	h.answer(t, ids[0], model.Answer{Selected: []string{"Red"}, Source: "app"})
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: "record_answer",
		Arguments: map[string]any{"question_id": ids[0], "selected": []string{"Blue"}}})
	if err != nil {
		t.Fatal(err)
	}
	var out RecordOutput
	b, _ := json.Marshal(res.StructuredContent)
	json.Unmarshal(b, &out)
	if !out.Conflict || out.Answer.Selected[0] != "Red" || out.Answer.Source != "app" {
		t.Fatalf("got %+v", out)
	}
	res, _ = h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: "record_answer",
		Arguments: map[string]any{"question_id": ids[1], "text": "medium only"}})
	b, _ = json.Marshal(res.StructuredContent)
	out = RecordOutput{}
	json.Unmarshal(b, &out)
	if !out.Recorded || out.Answer.Source != "terminal" {
		t.Fatalf("got %+v", out)
	}
}

func TestOpenQuestions(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	callAsk(context.Background(), h, twoQuestions)
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: "open_questions", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	var out OpenOutput
	b, _ := json.Marshal(res.StructuredContent)
	json.Unmarshal(b, &out)
	if len(out.Questions) != 2 {
		t.Fatalf("got %+v", out)
	}
}

func TestClientRetriesUntilServerIsUp(t *testing.T) {
	var up bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			up = true
			http.Error(w, "restarting", 503)
			return
		}
		w.Write([]byte("[]"))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MaxBackoff: 50 * time.Millisecond, Session: model.Session{ID: "s"}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Mine(ctx); err != nil {
		t.Fatalf("want success after a retry, got %v", err)
	}
}

func createRunningTask(t *testing.T, baseURL, app, title, prompt string) model.Task {
	t.Helper()
	b, _ := json.Marshal(model.CreateTaskRequest{App: app, Title: title, Prompt: prompt})
	resp, err := http.Post(baseURL+"/api/tasks", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	var task model.Task
	json.NewDecoder(resp.Body).Decode(&task)
	resp.Body.Close()

	queued := model.TaskStatusQueued
	pb, _ := json.Marshal(model.UpdateTaskRequest{Status: &queued})
	req, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", baseURL, task.ID), bytes.NewReader(pb))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	cb, _ := json.Marshal(model.ClaimRequest{RunnerMachine: "pc", WorktreePath: "/tmp/wt", Branch: "task-branch", TmuxSession: "claudio-task"})
	resp, err = http.Post(fmt.Sprintf("%s/api/tasks/%d/claim", baseURL, task.ID), "application/json", bytes.NewReader(cb))
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&task)
	resp.Body.Close()
	if task.Status != model.TaskStatusRunning {
		t.Fatalf("expected task to be running, got %+v", task)
	}
	return task
}

func TestCompleteTaskTool(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	h.store.NewTaskHold = 0 // the task starts at once
	task := createRunningTask(t, h.srv.URL, "claudio", "T1", "go")

	// Missing task_id when Client.TaskID is nil should return an error.
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "complete_task",
		Arguments: map[string]any{"summary": "no id"},
	})
	if err == nil && !res.IsError {
		t.Fatalf("expected error when task_id and Client.TaskID are both unset, got %+v", res)
	}

	res, err = h.session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "complete_task",
		Arguments: map[string]any{"task_id": task.ID, "summary": "all done"},
	})
	if err != nil || res.IsError {
		t.Fatalf("complete_task failed: %v, %+v", err, res)
	}
	var compOut CompleteTaskOutput
	cb, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(cb, &compOut); err != nil {
		t.Fatal(err)
	}
	if compOut.Task.ID != task.ID || compOut.Task.Summary != "all done" || compOut.Task.Status != model.TaskStatusCompleting {
		t.Fatalf("unexpected complete_task output: %+v", compOut)
	}

	// When task_id is omitted, complete_task should default to Client.TaskID.
	task2 := createRunningTask(t, h.srv.URL, "claudio", "T2", "go 2")

	tid := task2.ID
	cWithID := &Client{
		BaseURL:    h.srv.URL,
		HTTP:       h.srv.Client(),
		MaxBackoff: 100 * time.Millisecond,
		Session:    model.Session{ID: "test-session-2", Machine: "pc", Cwd: "/c/claudio"},
		TaskID:     &tid,
	}
	srv2 := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(srv2, cWithID, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	ct, st2 := mcp.NewInMemoryTransports()
	if _, err := srv2.Connect(context.Background(), st2, nil); err != nil {
		t.Fatal(err)
	}
	client2 := mcp.NewClient(&mcp.Implementation{Name: "test-client-2", Version: "test"}, nil)
	sess2, err := client2.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess2.Close()

	res, err = sess2.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "complete_task",
		Arguments: map[string]any{"summary": "done via env default"},
	})
	if err != nil || res.IsError {
		t.Fatalf("complete_task with default Client.TaskID failed: %v, %+v", err, res)
	}
	compOut = CompleteTaskOutput{}
	cb, _ = json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(cb, &compOut); err != nil {
		t.Fatal(err)
	}
	if compOut.Task.ID != task2.ID || compOut.Task.Summary != "done via env default" || compOut.Task.Status != model.TaskStatusCompleting {
		t.Fatalf("unexpected default complete_task output: %+v", compOut)
	}
}

func TestAskPropagatesClientTaskID(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	tid := int64(42)
	c := &Client{BaseURL: h.srv.URL, HTTP: h.srv.Client(), MaxBackoff: 50 * time.Millisecond,
		Session: model.Session{ID: "s-task", Machine: "pc", Cwd: "/c/claudio"}, TaskID: &tid}
	qs, err := c.Ask(context.Background(), "sum", "silent", []model.QuestionInput{
		{Question: "Linked?", Header: "Link", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}},
	})
	if err != nil || len(qs) != 1 || qs[0].TaskID == nil || *qs[0].TaskID != 42 {
		t.Fatalf("want task_id=42, got %+v, %v", qs, err)
	}
}

func TestCompleteTaskFallsBackToRetryMerge(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/complete") {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"cannot complete","status":"needs_review","permitted":["retry_merge"]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":5,"status":"completing"}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MaxBackoff: 10 * time.Millisecond}
	got, err := c.CompleteTask(context.Background(), 5, "s")
	if err != nil || got.Status != model.TaskStatusCompleting {
		t.Fatalf("got %+v, %v", got, err)
	}
	if len(paths) != 2 || paths[1] != "/api/tasks/5/transitions/retry_merge" {
		t.Fatalf("paths %v", paths)
	}
}

func TestCompleteTaskReportsOtherConflicts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"task is queued","status":"queued","permitted":["cancel"]}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MaxBackoff: 10 * time.Millisecond}
	if _, err := c.CompleteTask(context.Background(), 5, ""); err == nil || !strings.Contains(err.Error(), "task is queued") {
		t.Fatalf("err %v", err)
	}
}

func TestAskReturnsCleanlyWhenTaskDeleted(t *testing.T) {
	h := newHarness(t, Options{PollEvery: 5 * time.Second, MaxBlock: time.Hour})
	h.store.NewTaskHold = 0
	task := createRunningTask(t, h.srv.URL, "claudio", "T-del", "go")
	tid := task.ID
	c := &Client{
		BaseURL:    h.srv.URL,
		HTTP:       h.srv.Client(),
		MaxBackoff: 100 * time.Millisecond,
		Session:    model.Session{ID: "task-session", Machine: "pc", Cwd: "/c/claudio/.worktrees/task-del"},
		TaskID:     &tid,
	}
	srv2 := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(srv2, c, Options{PollEvery: 5 * time.Second, MaxBlock: time.Hour})
	ct, st2 := mcp.NewInMemoryTransports()
	if _, err := srv2.Connect(context.Background(), st2, nil); err != nil {
		t.Fatal(err)
	}
	client2 := mcp.NewClient(&mcp.Implementation{Name: "test-client-del", Version: "test"}, nil)
	sess2, err := client2.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess2.Close()

	type result struct {
		out AskOutput
		err error
	}
	got := make(chan result, 1)
	go func() {
		params := &mcp.CallToolParams{Name: "ask_question", Arguments: twoQuestions}
		res, err := sess2.CallTool(context.Background(), params)
		if err != nil {
			got <- result{err: err}
			return
		}
		if res.IsError {
			got <- result{err: fmt.Errorf("tool error: %v", res.Content)}
			return
		}
		var out AskOutput
		b, _ := json.Marshal(res.StructuredContent)
		err = json.Unmarshal(b, &out)
		got <- result{out: out, err: err}
	}()

	waitForOpen(t, h, 2)
	req, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d", h.srv.URL, task.ID), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("delete task: %d", resp.StatusCode)
	}

	select {
	case r := <-got:
		if r.err != nil {
			t.Fatalf("ask_question error: %v", r.err)
		}
		if !r.out.Deleted || r.out.Pending || r.out.Message == "" {
			t.Fatalf("want Deleted=true, Pending=false, non-empty Message; got %+v", r.out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ask_question hung after task was deleted")
	}
}
