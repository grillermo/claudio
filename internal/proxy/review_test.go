package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"claudio/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// reviewServer fakes the P3 review routes and records every request.
type reviewServer struct {
	mu      sync.Mutex
	posts   []model.PostReviewRequest
	paths   []string // "METHOD /path" of every request
	answer  func(model.PostReviewRequest) (int, any)
	getBody model.Review
	getCode int
	putCode int // for image uploads
	srv     *httptest.Server
}

type reviewHarness struct {
	*reviewServer
	cwd, home string
	client    *Client
	session   *mcp.ClientSession
}

func newReviewHarness(t *testing.T) *reviewHarness {
	t.Helper()
	rs := &reviewServer{getCode: 200, putCode: 200}
	rs.answer = func(req model.PostReviewRequest) (int, any) {
		return 201, model.Review{ID: 42, Version: 1, Status: model.ReviewStatusOpen, App: req.App, Title: req.Title, URL: "/r/42"}
	}
	rs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		defer rs.mu.Unlock()
		rs.paths = append(rs.paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/reviews":
			var req model.PostReviewRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("bad review body: %v", err)
			}
			rs.posts = append(rs.posts, req)
			code, body := rs.answer(req)
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(body)
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/review-images/"):
			w.WriteHeader(rs.putCode)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/reviews/"):
			w.WriteHeader(rs.getCode)
			if rs.getCode/100 == 2 {
				json.NewEncoder(w).Encode(rs.getBody)
			} else {
				w.Write([]byte(`{"error":"review not found"}`))
			}
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(rs.srv.Close)

	base := t.TempDir()
	h := &reviewHarness{reviewServer: rs, cwd: filepath.Join(base, "c", "claudio"), home: filepath.Join(base, "home")}
	if err := os.MkdirAll(h.cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	tid := int64(9)
	h.client = &Client{BaseURL: rs.srv.URL, HTTP: rs.srv.Client(), MaxBackoff: 20 * time.Millisecond, TaskID: &tid, Home: h.home,
		Session: model.Session{ID: "s1", Machine: "pc", Cwd: h.cwd}}
	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(server, h.client, Options{PollEvery: time.Second, MaxBlock: time.Second})
	ct, st := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	var err error
	h.session, err = mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.session.Close() })
	return h
}

func (h *reviewHarness) write(t *testing.T, rel, content string) {
	t.Helper()
	p := filepath.Join(h.cwd, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// call runs a tool and returns its structured output and whether it failed.
func (h *reviewHarness) call(t *testing.T, name string, args map[string]any, out any) (failed bool, text string) {
	t.Helper()
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return true, err.Error()
	}
	if res.IsError {
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text += tc.Text
			}
		}
		return true, text
	}
	if out != nil {
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	return false, ""
}

func TestCreateReviewFromFile(t *testing.T) {
	h := newReviewHarness(t)
	h.write(t, "docs/specs/a-design.md", "# Alpha Design\n\nwords\n")
	var out CreateReviewOutput
	if failed, text := h.call(t, "create_review", map[string]any{"path": "docs/specs/a-design.md", "summary": "  The alpha spec; check section 2.  "}, &out); failed {
		t.Fatalf("create_review failed: %s", text)
	}
	if out.ReviewID != 42 || out.Version != 1 || out.Status != "open" || out.URL != h.srv.URL+"/r/42" {
		t.Fatalf("unexpected output: %+v", out)
	}
	for _, want := range []string{"Do not wait", "complete_task", out.URL} {
		if !strings.Contains(out.Message, want) {
			t.Errorf("message %q lacks %q", out.Message, want)
		}
	}
	if len(h.posts) != 1 {
		t.Fatalf("want exactly one POST, got %d", len(h.posts))
	}
	p := h.posts[0]
	if p.Path != "docs/specs/a-design.md" || p.Title != "Alpha Design" || p.App != "claudio" || p.Summary != "The alpha spec; check section 2." ||
		p.Content != "# Alpha Design\n\nwords\n" || p.Machine != "pc" || p.Cwd != h.cwd || p.SessionID != "s1" || p.ReviewID != 0 {
		t.Fatalf("unexpected body: %+v", p)
	}
	if p.TaskID == nil || *p.TaskID != 9 {
		t.Fatalf("task id should default to the session's CLAUDIO_TASK_ID, got %v", p.TaskID)
	}
	// Non-blocking: nothing but the single POST was requested (no wait, no poll).
	if len(h.paths) != 1 || h.paths[0] != "POST /api/reviews" {
		t.Fatalf("unexpected requests: %v", h.paths)
	}
}

func TestCreateReviewContentModeAndOverrides(t *testing.T) {
	h := newReviewHarness(t)
	var out CreateReviewOutput
	if failed, text := h.call(t, "create_review", map[string]any{"content": "# From Memory\n", "summary": "s", "title": "My Title", "task_id": 55, "attention": "silent"}, &out); failed {
		t.Fatalf("content mode failed: %s", text)
	}
	p := h.posts[0]
	if p.Path != "" || p.Content != "# From Memory\n" || p.Title != "My Title" || p.Attention != "silent" || p.TaskID == nil || *p.TaskID != 55 {
		t.Fatalf("unexpected body: %+v", p)
	}
	// Without a title the heading is used.
	h.call(t, "create_review", map[string]any{"content": "# Heading Title\n", "summary": "s"}, nil)
	if got := h.posts[1].Title; got != "Heading Title" {
		t.Errorf("title = %q, want the first heading", got)
	}
}

func TestCreateReviewRevisionPassesReviewID(t *testing.T) {
	h := newReviewHarness(t)
	h.write(t, "spec.md", "# Spec v2\n")
	h.answer = func(req model.PostReviewRequest) (int, any) {
		return 201, model.Review{ID: 43, Version: 2, Status: model.ReviewStatusOpen, URL: "/r/43"}
	}
	var out CreateReviewOutput
	// A revision needs no summary and no title; change_summary and review_id are what matter.
	if failed, text := h.call(t, "create_review", map[string]any{"path": "spec.md", "review_id": 42, "change_summary": "Rewrote section 2"}, &out); failed {
		t.Fatalf("revision failed: %s", text)
	}
	if out.ReviewID != 43 || out.Version != 2 || !strings.Contains(out.Message, "v2") {
		t.Fatalf("unexpected output: %+v", out)
	}
	p := h.posts[0]
	if p.ReviewID != 42 || p.ChangeSummary != "Rewrote section 2" || p.Summary != "" || p.Title != "" {
		t.Fatalf("a revision must pass review_id and change_summary, and leave title to the server: %+v", p)
	}
}

func TestCreateReviewValidation(t *testing.T) {
	h := newReviewHarness(t)
	h.write(t, "ok.md", "# ok\n")
	cases := map[string]struct {
		args map[string]any
		want string
	}{
		"both path and content": {map[string]any{"path": "ok.md", "content": "# x", "summary": "s"}, "exactly one"},
		"neither":               {map[string]any{"summary": "s"}, "exactly one"},
		"no summary on v1":      {map[string]any{"path": "ok.md"}, "summary is required"},
		"bad attention":         {map[string]any{"path": "ok.md", "summary": "s", "attention": "loud"}, "attention"},
		"outside the roots":     {map[string]any{"path": "/etc/hosts", "summary": "s"}, "outside"},
		"wrong extension":       {map[string]any{"path": "/etc/passwd", "summary": "s"}, "outside"},
		"missing file":          {map[string]any{"path": "nope.md", "summary": "s"}, "cannot read"},
	}
	for name, c := range cases {
		if failed, text := h.call(t, "create_review", c.args, nil); !failed || !strings.Contains(text, c.want) {
			t.Errorf("%s: failed=%v text=%q, want an error mentioning %q", name, failed, text, c.want)
		}
	}
	if len(h.paths) != 0 {
		t.Fatalf("validation must fail before any HTTP call, got %v", h.paths)
	}

	// Outside ~/c the app cannot be derived, which only a first version needs.
	h.client.Session.Cwd = t.TempDir()
	if err := os.WriteFile(filepath.Join(h.client.Session.Cwd, "d.md"), []byte("# d"), 0o644); err != nil {
		t.Fatal(err)
	}
	if failed, text := h.call(t, "create_review", map[string]any{"path": "d.md", "summary": "s"}, nil); !failed || !strings.Contains(text, "app") {
		t.Errorf("a cwd outside ~/c must fail with an app error, got failed=%v %q", failed, text)
	}
}

func TestCreateReviewServerRefusal(t *testing.T) {
	h := newReviewHarness(t)
	h.answer = func(model.PostReviewRequest) (int, any) {
		return 409, map[string]string{"error": "review 42 is already decided"}
	}
	failed, text := h.call(t, "create_review", map[string]any{"content": "# x", "summary": "s", "review_id": 42}, nil)
	if !failed || !strings.Contains(text, "already decided") {
		t.Fatalf("a 409 must reach the agent with the server's text, got failed=%v %q", failed, text)
	}
}

func TestCreateReviewServerDownGivesUpAndPointsAtFallback(t *testing.T) {
	t.Skip("disabled at the user's request after failing the merge check of task #1347")
	h := newReviewHarness(t)
	old := createReviewTimeout
	createReviewTimeout = 300 * time.Millisecond
	t.Cleanup(func() { createReviewTimeout = old })
	h.srv.Close()
	start := time.Now()
	failed, text := h.call(t, "create_review", map[string]any{"content": "# x", "summary": "s"}, nil)
	if !failed || !strings.Contains(text, "Plannotator") {
		t.Fatalf("want a failure that names the Plannotator fallback, got failed=%v %q", failed, text)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("create_review must give up quickly, took %s", time.Since(start))
	}
}

func TestCreateReviewDescriptionTellsAgentNotToWait(t *testing.T) {
	h := newReviewHarness(t)
	tools, err := h.session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, tl := range tools.Tools {
		if tl.Name != "create_review" {
			continue
		}
		found = true
		for _, want := range []string{"Commit the document", "print the", "Do not wait", "complete_task", "```radio", "```checkbox"} {
			if !strings.Contains(tl.Description, want) {
				t.Errorf("create_review description lacks %q: %q", want, tl.Description)
			}
		}
	}
	if !found {
		t.Fatal("create_review is not registered")
	}
}

func TestCreateReviewRevisionNeedsNoApp(t *testing.T) {
	h := newReviewHarness(t)
	h.client.Session.Cwd = t.TempDir() // not under ~/c: no app can be derived
	if err := os.WriteFile(filepath.Join(h.client.Session.Cwd, "d.md"), []byte("# d"), 0o644); err != nil {
		t.Fatal(err)
	}
	if failed, text := h.call(t, "create_review", map[string]any{"path": "d.md", "review_id": 42, "change_summary": "c"}, nil); failed {
		t.Fatalf("a revision takes its app from the previous version, got %q", text)
	}
	if h.posts[0].App != "" {
		t.Errorf("app must be omitted when it cannot be derived, got %q", h.posts[0].App)
	}
}

func TestGetReviewReturnsDecisionAndFeedback(t *testing.T) {
	h := newReviewHarness(t)
	h.getBody = model.Review{
		ID: 5, Version: 2, App: "claudio", Path: "docs/a.md", Title: "A", Status: model.ReviewStatusRevising,
		Decision: model.ReviewDecisionChangesRequested, Note: "Tighten the intro", Content: "# A\n\nbody\n",
		Blocks: []model.ReviewBlock{{ID: "b0"}},
		Annotations: []model.ReviewAnnotation{
			{ID: 2, Kind: model.AnnotationKindDeletion, StartBlock: "b3", EndBlock: "b3", StartOffset: 0, EndOffset: 9, Quote: "drop this sentence", LineStart: 20, LineEnd: 20, Body: "not needed"},
			{ID: 1, Kind: model.AnnotationKindComment, StartBlock: "b1", EndBlock: "b1", StartOffset: 4, EndOffset: 12, Quote: "unclear wording", LineStart: 5, LineEnd: 5, Body: "what does this mean?"},
		},
	}
	var out GetReviewOutput
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 5}, &out); failed {
		t.Fatalf("get_review failed: %s", text)
	}
	if out.Review.ID != 5 || out.Review.Status != model.ReviewStatusRevising || out.Review.Decision != model.ReviewDecisionChangesRequested || len(out.Review.Annotations) != 2 {
		t.Fatalf("unexpected review: %+v", out.Review)
	}
	if out.Review.Content != "" || out.Review.Blocks != nil {
		t.Error("content and blocks must be stripped from the result")
	}
	for _, want := range []string{"unclear wording", "what does this mean?", "drop this sentence", "Tighten the intro"} {
		if !strings.Contains(out.Feedback, want) {
			t.Errorf("feedback lacks %q:\n%s", want, out.Feedback)
		}
	}
	// The fixture lists the b3 deletion first; the b1 comment must come out first (block order).
	if strings.Index(out.Feedback, "unclear wording") > strings.Index(out.Feedback, "drop this sentence") {
		t.Errorf("feedback must list annotations in document order:\n%s", out.Feedback)
	}
	if h.paths[len(h.paths)-1] != "GET /api/reviews/5" {
		t.Errorf("unexpected request: %v", h.paths)
	}
}

func TestGetReviewOpenWithoutAnnotationsHasNoFeedback(t *testing.T) {
	h := newReviewHarness(t)
	h.getBody = model.Review{ID: 6, Version: 1, Status: model.ReviewStatusOpen, URL: "/r/6"}
	var out GetReviewOutput
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 6}, &out); failed {
		t.Fatal(text)
	}
	if out.Feedback != "" || out.Review.Status != "open" || out.Review.URL != h.srv.URL+"/r/6" {
		t.Fatalf("unexpected output: %+v", out)
	}
}

func TestGetReviewIncludesContentWhenAsked(t *testing.T) {
	h := newReviewHarness(t)
	h.getBody = model.Review{ID: 7, Version: 1, Status: model.ReviewStatusDecided, Content: "# Evaluation\n", Blocks: []model.ReviewBlock{{ID: "b0"}}}
	var out GetReviewOutput
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 7, "include_content": true}, &out); failed {
		t.Fatal(text)
	}
	if out.Review.Content != "# Evaluation\n" || out.Review.Blocks != nil {
		t.Fatalf("review: %+v", out.Review)
	}
}

func TestGetReviewReturnsTheEditedText(t *testing.T) {
	h := newReviewHarness(t)
	h.getBody = model.Review{ID: 8, Version: 1, Status: model.ReviewStatusDecided, Decision: model.ReviewDecisionApprovedWithNote,
		Content: "Old text.\n", EditedContent: "New text.\n",
		Annotations: []model.ReviewAnnotation{{ID: 1, Kind: model.AnnotationKindEdit, StartBlock: "b0", EndBlock: "b0", StartOffset: -1, EndOffset: -1,
			Quote: "Old text.", Body: "New text.", LineStart: 1, LineEnd: 1}}}
	for include, want := range map[bool]string{true: "New text.\n", false: ""} {
		var out GetReviewOutput
		if failed, text := h.call(t, "get_review", map[string]any{"review_id": 8, "include_content": include}, &out); failed {
			t.Fatal(text)
		}
		if out.Review.Content != want || out.Review.EditedContent != "" {
			t.Errorf("include_content %v: content %q, edited_content %q", include, out.Review.Content, out.Review.EditedContent)
		}
		if !strings.Contains(out.Feedback, "Old text.") || !strings.Contains(out.Feedback, "New text.") {
			t.Errorf("feedback lacks the edit:\n%s", out.Feedback)
		}
	}
}

// Edits that delete the whole document leave edited_content empty, and so out of the JSON.
func TestGetReviewReturnsNoTextWhenAllOfItWasDeleted(t *testing.T) {
	h := newReviewHarness(t)
	h.getBody = model.Review{ID: 9, Version: 1, Status: model.ReviewStatusOpen, Content: "Old text.\n",
		Annotations: []model.ReviewAnnotation{{ID: 1, Kind: model.AnnotationKindEdit, StartBlock: "b0", EndBlock: "b0", Quote: "Old text.", LineStart: 1, LineEnd: 1}}}
	var out GetReviewOutput
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 9, "include_content": true}, &out); failed || out.Review.Content != "" {
		t.Fatalf("content %q, %s", out.Review.Content, text)
	}
}

func TestCreateReviewDescriptionSaysEveryApprovalIsHandedOn(t *testing.T) {
	if !strings.Contains(createReviewDescription, "every approved document also goes to the orchestrator") {
		t.Error(createReviewDescription)
	}
}

func TestCreateReviewDescriptionTellsWritersToUseImages(t *testing.T) {
	for _, want := range []string{
		"never as ASCII art",
		"committed PNG or JPEG",
		"path relative to the document",
		"one image per option inside a radio fence",
		`bold name ("**A. Bubbles**")`,
		"rendering it to PNG",
	} {
		if !strings.Contains(createReviewDescription, want) {
			t.Errorf("create_review description lacks %q", want)
		}
	}
}

func TestGetReviewErrors(t *testing.T) {
	h := newReviewHarness(t)
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 0}, nil); !failed || !strings.Contains(text, "review_id") {
		t.Errorf("review_id 0 must be refused, got failed=%v %q", failed, text)
	}
	h.getCode = 404
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 99}, nil); !failed || !strings.Contains(text, "not found") {
		t.Errorf("a 404 must reach the agent, got failed=%v %q", failed, text)
	}
}

// R2: comments the user made on the replaced version reach the agent that replaced it.
func TestCreateReviewPassesOnUndeliveredComments(t *testing.T) {
	h := newReviewHarness(t)
	h.answer = func(req model.PostReviewRequest) (int, any) {
		return 201, model.Review{ID: 43, Version: 2, Status: model.ReviewStatusOpen, UndeliveredFeedback: "Rename the table."}
	}
	out, err := createReview(context.Background(), h.client, CreateReviewInput{ReviewID: 42, Content: "# v2", ChangeSummary: "x"})
	if err != nil || !strings.Contains(out.Message, "Rename the table.") {
		t.Fatalf("%+v, %v", out, err)
	}
}

func TestGetReviewSpellsOutAnswers(t *testing.T) {
	h := newReviewHarness(t)
	h.getBody = model.Review{ID: 7, Version: 1, Status: model.ReviewStatusOpen,
		Content: "```radio\nWhich store?\n- SQLite\n- Postgres\n```\n",
		Answers: []model.ReviewAnswer{{Block: "b0", Selected: []int{1}, Source: "ios"}}}
	var out GetReviewOutput
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 7}, &out); failed {
		t.Fatal(text)
	}
	if !strings.Contains(out.Feedback, "Which store?") || !strings.Contains(out.Feedback, "- [x] Postgres") {
		t.Fatalf("feedback lacks the answer:\n%s", out.Feedback)
	}
}
