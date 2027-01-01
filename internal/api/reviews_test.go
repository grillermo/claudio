package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

// reviewEnv is a server with a store, a hub and a recording notifier.
type reviewEnv struct {
	srv *httptest.Server
	st  *store.Store
	hub *hub.Hub
	n   *fakeNotifier
}

func newReviewEnv(t *testing.T) *reviewEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "reviews.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &reviewEnv{st: st, hub: hub.New(), n: &fakeNotifier{
		created: make(chan int, 8), badges: make(chan int, 8), tasks: make(chan taskNote, 8), reviews: make(chan reviewNote, 8),
	}}
	e.srv = httptest.NewServer((&Server{Store: st, Hub: e.hub, Notifier: e.n, MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(e.srv.Close)
	return e
}

// call sends a JSON request and decodes the answer into out (when non-nil); it returns the status.
func (e *reviewEnv) call(t *testing.T, method, path string, body, out any) int {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode != 204 {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

func (e *reviewEnv) wantPush(t *testing.T) reviewNote {
	t.Helper()
	select {
	case n := <-e.n.reviews:
		return n
	case <-time.After(2 * time.Second):
		t.Fatal("no review push")
		return reviewNote{}
	}
}

func (e *reviewEnv) wantNoPush(t *testing.T) {
	t.Helper()
	select {
	case n := <-e.n.reviews:
		t.Fatalf("unexpected review push %+v", n)
	case <-time.After(150 * time.Millisecond):
	}
}

// events collects hub events until stop is called.
func (e *reviewEnv) events() (get func() []model.Event) {
	ch, cancel := e.hub.Subscribe()
	var got []model.Event
	return func() []model.Event {
		time.Sleep(100 * time.Millisecond)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					return got
				}
				got = append(got, ev)
			default:
				cancel()
				return got
			}
		}
	}
}

func eventTypes(evs []model.Event) string {
	var ts []string
	for _, e := range evs {
		ts = append(ts, e.Type)
	}
	return strings.Join(ts, ",")
}

const specV1 = "# Spec\n\nIntro paragraph.\n\n## Design\n\nThe design is simple.\n"

func newReviewBody(content string) map[string]any {
	return map[string]any{"app": "claudio", "path": "docs/spec.md", "title": "Spec",
		"summary": "A spec.", "content": content, "machine": "pc", "cwd": "/c/claudio"}
}

func TestGetReviewHasBlocksContentAndURL(t *testing.T) {
	e := newReviewEnv(t)
	var made model.Review
	if c := e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &made); c != 201 {
		t.Fatalf("create: %d", c)
	}
	var got model.Review
	if c := e.call(t, "GET", "/api/reviews/"+itoa(made.ID), nil, &got); c != 200 {
		t.Fatalf("get: %d", c)
	}
	if got.Content != specV1 || len(got.Blocks) < 3 || got.Blocks[0].ID != "b0" || got.Blocks[0].Kind != "heading" {
		t.Fatalf("content/blocks: %q %+v", got.Content, got.Blocks)
	}
	if got.URL != "/r/"+itoa(made.ID) || got.Status != "open" || got.Version != 1 {
		t.Fatalf("review: %+v", got)
	}
	if c := e.call(t, "GET", "/api/reviews/9999", nil, nil); c != 404 {
		t.Fatalf("missing: want 404, got %d", c)
	}
	if c := e.call(t, "GET", "/api/reviews/abc", nil, nil); c != 400 {
		t.Fatalf("bad id: want 400, got %d", c)
	}
}

func TestListReviewsFiltersAndOmitsBodies(t *testing.T) {
	e := newReviewEnv(t)
	for _, app := range []string{"claudio", "other"} {
		b := newReviewBody(specV1)
		b["app"] = app
		if c := e.call(t, "POST", "/api/reviews", b, nil); c != 201 {
			t.Fatalf("create %s: %d", app, c)
		}
	}
	var all, onlyOther, none []model.Review
	e.call(t, "GET", "/api/reviews", nil, &all)
	e.call(t, "GET", "/api/reviews?app=other&status=open&limit=5", nil, &onlyOther)
	e.call(t, "GET", "/api/reviews?status=decided", nil, &none)
	if len(all) != 2 || all[0].App != "other" { // newest first
		t.Fatalf("all: %+v", all)
	}
	if all[0].Content != "" || all[0].Blocks != nil || all[0].URL == "" {
		t.Fatalf("list entries carry no bodies: %+v", all[0])
	}
	if len(onlyOther) != 1 || onlyOther[0].App != "other" {
		t.Fatalf("filtered: %+v", onlyOther)
	}
	if none == nil || len(none) != 0 {
		t.Fatalf("empty list must be [], got %#v", none)
	}
	if c := e.call(t, "GET", "/api/reviews?status=bogus", nil, nil); c != 422 {
		t.Fatalf("bad status: want 422, got %d", c)
	}
}

func TestReviewDiffRoute(t *testing.T) {
	e := newReviewEnv(t)
	var v1, v2 model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &v1)
	var d struct {
		From  int64 `json:"from"`
		To    int64 `json:"to"`
		Hunks []struct {
			Op    string   `json:"op"`
			Lines []string `json:"lines"`
		} `json:"hunks"`
	}
	if c := e.call(t, "GET", "/api/reviews/"+itoa(v1.ID)+"/diff", nil, &d); c != 404 {
		t.Fatalf("v1 has no previous version: want 404, got %d", c)
	}
	b := newReviewBody(specV1 + "\nA new closing line.\n")
	b["review_id"] = v1.ID
	e.call(t, "POST", "/api/reviews", b, &v2)
	if c := e.call(t, "GET", "/api/reviews/"+itoa(v2.ID)+"/diff", nil, &d); c != 200 {
		t.Fatalf("diff: %d", c)
	}
	if d.From != v1.ID || d.To != v2.ID || len(d.Hunks) == 0 {
		t.Fatalf("diff: %+v", d)
	}
	added := false
	for _, h := range d.Hunks {
		if h.Op == "add" && strings.Contains(strings.Join(h.Lines, "\n"), "A new closing line.") {
			added = true
		}
	}
	if !added {
		t.Fatalf("diff has no added line: %+v", d.Hunks)
	}
}

func TestReviewMutationsNeedJSONContentType(t *testing.T) {
	e := newReviewEnv(t)
	b, _ := json.Marshal(newReviewBody(specV1))
	resp, err := http.Post(e.srv.URL+"/api/reviews", "text/plain", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 415 {
		t.Fatalf("want 415, got %d", resp.StatusCode)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
func TestCreateReviewV1PublishesEventAndPush(t *testing.T) {
	e := newReviewEnv(t)
	events := e.events()
	var r model.Review
	if c := e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	if r.ID == 0 || r.Version != 1 || r.Status != "open" || r.Attention != "buzz" || r.URL != "/r/"+itoa(r.ID) {
		t.Fatalf("review: %+v", r)
	}
	if r.Content != "" || r.Blocks != nil {
		t.Fatalf("create answer carries no bodies: %+v", r)
	}
	push := e.wantPush(t)
	if push.event != model.ReviewEventCreated || push.review.ID != r.ID || push.openCount != 1 {
		t.Fatalf("push: %+v", push)
	}
	if got := eventTypes(events()); got != "review.created,notification.created" {
		t.Fatalf("events: %s", got)
	}
}

func TestCreateReviewIsIdempotent(t *testing.T) {
	e := newReviewEnv(t)
	var a, b model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &a)
	e.wantPush(t)
	events := e.events()
	if c := e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &b); c != 200 {
		t.Fatalf("re-post: want 200, got %d", c)
	}
	if b.ID != a.ID {
		t.Fatalf("re-post made a new review: %d vs %d", b.ID, a.ID)
	}
	e.wantNoPush(t)
	if got := eventTypes(events()); got != "" {
		t.Fatalf("no events expected, got %s", got)
	}
}

func TestCreateReviewDifferentContentSamePathPublishesNextVersion(t *testing.T) {
	e := newReviewEnv(t)
	var v1, v2 model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &v1)
	e.wantPush(t)
	events := e.events()
	body := newReviewBody(specV1 + "\n## Extra\n\nMore.\n") // no review_id: matched by (app, path)
	body["change_summary"] = "Added an Extra section."
	if c := e.call(t, "POST", "/api/reviews", body, &v2); c != 201 {
		t.Fatalf("v2: %d", c)
	}
	if v2.Version != 2 || v2.PreviousReviewID == nil || *v2.PreviousReviewID != v1.ID {
		t.Fatalf("v2: %+v", v2)
	}
	if !strings.Contains(v2.DiffSummary, "+") || v2.ChangeSummary != "Added an Extra section." {
		t.Fatalf("summaries: %q / %q", v2.DiffSummary, v2.ChangeSummary)
	}
	push := e.wantPush(t)
	if push.event != model.ReviewEventRevised || push.review.ID != v2.ID || push.review.DiffSummary != v2.DiffSummary {
		t.Fatalf("push: %+v", push)
	}
	if got := eventTypes(events()); got != "review.updated,review.created,notification.created" {
		t.Fatalf("events: %s", got)
	}
	var old model.Review
	e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, &old)
	if old.Status != "superseded" || old.NextReviewID == nil || *old.NextReviewID != v2.ID {
		t.Fatalf("v1: %+v", old)
	}
}

func TestCreateReviewWithReviewIDKeepsTask(t *testing.T) {
	e := newReviewEnv(t)
	task, _ := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Write spec", Prompt: "write"})
	body := newReviewBody(specV1)
	body["task_id"] = task.ID
	var v1, v2 model.Review
	e.call(t, "POST", "/api/reviews", body, &v1)
	next := map[string]any{"review_id": v1.ID, "content": specV1 + "\nMore.\n", "change_summary": "More."}
	if c := e.call(t, "POST", "/api/reviews", next, &v2); c != 201 {
		t.Fatalf("v2 by review_id: %d", c)
	}
	if v2.TaskID == nil || *v2.TaskID != task.ID || v2.App != "claudio" || v2.Path != "docs/spec.md" {
		t.Fatalf("v2 should inherit task, app and path: %+v", v2)
	}
	if c := e.call(t, "POST", "/api/reviews", map[string]any{"review_id": v1.ID, "content": "# other\n"}, nil); c != 409 {
		t.Fatalf("publishing on a superseded review: want 409, got %d", c)
	}
}

func TestCreateReviewValidation(t *testing.T) {
	e := newReviewEnv(t)
	if c := e.call(t, "POST", "/api/reviews", map[string]any{"app": "claudio", "content": "  "}, nil); c != 422 {
		t.Fatalf("blank content: want 422, got %d", c)
	}
	if c := e.call(t, "POST", "/api/reviews", map[string]any{"content": "# x"}, nil); c != 422 {
		t.Fatalf("no app: want 422, got %d", c)
	}
	if c := e.call(t, "POST", "/api/reviews", map[string]any{"review_id": 999, "content": "# x"}, nil); c != 404 {
		t.Fatalf("unknown review_id: want 404, got %d", c)
	}
	big := newReviewBody(strings.Repeat("a", 1<<20+1))
	if c := e.call(t, "POST", "/api/reviews", big, nil); c != 422 {
		t.Fatalf("1 MiB + 1 content: want 422, got %d", c)
	}
	huge := newReviewBody(strings.Repeat("a", 3<<20))
	if c := e.call(t, "POST", "/api/reviews", huge, nil); c != 413 {
		t.Fatalf("body over 2 MiB: want 413, got %d", c)
	}
}

func TestCreateReviewDefaultsTitleAndSilentAttentionDoesNotPush(t *testing.T) {
	e := newReviewEnv(t)
	var r model.Review
	body := map[string]any{"app": "claudio", "content": "# The Heading\n\nbody\n", "attention": "silent"}
	if c := e.call(t, "POST", "/api/reviews", body, &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	if r.Title != "The Heading" || r.Attention != "silent" {
		t.Fatalf("review: %+v", r)
	}
	// The server still calls the notifier; the silent rule lives in push.BuildReviewNotification.
	if e.wantPush(t).review.Attention != "silent" {
		t.Fatal("notifier should be told the attention")
	}
}

func TestDefaultTitle(t *testing.T) {
	cases := []struct{ content, path, want string }{
		{"# Hello\n", "", "Hello"},
		{"intro\n\n## Second\n", "", "Second"},
		{"no heading", "docs/my-plan.md", "my-plan"},
		{"no heading", "", "Untitled document"},
		{"#\n\n# Real\n", "", "Real"},
	}
	for _, c := range cases {
		if got := defaultTitle(c.content, c.path); got != c.want {
			t.Errorf("defaultTitle(%q,%q) = %q, want %q", c.content, c.path, got, c.want)
		}
	}
}

func commentBody() map[string]any {
	return map[string]any{"kind": "comment", "start_block": "b2", "end_block": "b2", "start_offset": 0, "end_offset": 5,
		"quote": "Intro", "prefix": "", "suffix": " paragraph.", "line_start": 3, "line_end": 3,
		"body": "Say more.", "source": "ios"}
}

func TestAnnotationRoutes(t *testing.T) {
	e := newReviewEnv(t)
	var r model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &r)
	base := "/api/reviews/" + itoa(r.ID) + "/annotations"
	events := e.events()

	var a model.ReviewAnnotation
	if c := e.call(t, "POST", base, commentBody(), &a); c != 201 {
		t.Fatalf("add: %d", c)
	}
	if a.ID == 0 || a.ReviewID != r.ID || a.Quote != "Intro" || a.Source != "ios" {
		t.Fatalf("annotation: %+v", a)
	}
	var patched model.ReviewAnnotation
	if c := e.call(t, "PATCH", base+"/"+itoa(a.ID), map[string]string{"body": "Say much more."}, &patched); c != 200 || patched.Body != "Say much more." {
		t.Fatalf("patch: %d %+v", c, patched)
	}
	bad := commentBody()
	bad["kind"] = "bogus"
	if c := e.call(t, "POST", base, bad, nil); c != 422 {
		t.Fatalf("invalid annotation: want 422, got %d", c)
	}
	if c := e.call(t, "DELETE", base+"/"+itoa(a.ID), nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	if c := e.call(t, "DELETE", base+"/"+itoa(a.ID), nil, nil); c != 404 {
		t.Fatalf("delete twice: want 404, got %d", c)
	}
	if got := eventTypes(events()); got != "review.annotation.created,review.annotation.updated,review.annotation.deleted" {
		t.Fatalf("events: %s", got)
	}
}

func TestAnnotationOfAnotherReviewIs404(t *testing.T) {
	e := newReviewEnv(t)
	var a, b model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &a)
	other := newReviewBody(specV1)
	other["path"] = "docs/other.md"
	e.call(t, "POST", "/api/reviews", other, &b)
	var ann model.ReviewAnnotation
	e.call(t, "POST", "/api/reviews/"+itoa(a.ID)+"/annotations", commentBody(), &ann)
	wrong := "/api/reviews/" + itoa(b.ID) + "/annotations/" + itoa(ann.ID)
	if c := e.call(t, "PATCH", wrong, map[string]string{"body": "x"}, nil); c != 404 {
		t.Fatalf("patch via wrong review: want 404, got %d", c)
	}
	if c := e.call(t, "DELETE", wrong, nil, nil); c != 404 {
		t.Fatalf("delete via wrong review: want 404, got %d", c)
	}
}

func TestAnnotationsLockedOnceNotOpen(t *testing.T) {
	e := newReviewEnv(t)
	var r model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &r)
	var ann model.ReviewAnnotation
	base := "/api/reviews/" + itoa(r.ID) + "/annotations"
	e.call(t, "POST", base, commentBody(), &ann)
	next := map[string]any{"review_id": r.ID, "content": specV1 + "\nmore\n"}
	e.call(t, "POST", "/api/reviews", next, nil) // r is superseded
	if c := e.call(t, "POST", base, commentBody(), nil); c != 409 {
		t.Fatalf("add on superseded: want 409, got %d", c)
	}
	if c := e.call(t, "PATCH", base+"/"+itoa(ann.ID), map[string]string{"body": "late"}, nil); c != 409 {
		t.Fatalf("patch on superseded: want 409, got %d", c)
	}
	if c := e.call(t, "DELETE", base+"/"+itoa(ann.ID), nil, nil); c != 409 {
		t.Fatalf("delete on superseded: want 409, got %d", c)
	}
}

func TestDeleteReviewRoute(t *testing.T) {
	e := newReviewEnv(t)
	var v1, v2 model.Review
	e.call(t, "POST", "/api/reviews", newReviewBody(specV1), &v1)
	e.call(t, "POST", "/api/reviews", map[string]any{"review_id": v1.ID, "content": specV1 + "\nmore\n"}, &v2)
	if c := e.call(t, "DELETE", "/api/reviews/"+itoa(v2.ID), nil, nil); c != 409 {
		t.Fatalf("delete open: want 409, got %d", c)
	}
	events := e.events()
	if c := e.call(t, "DELETE", "/api/reviews/"+itoa(v1.ID), nil, nil); c != 204 {
		t.Fatalf("delete superseded: want 204, got %d", c)
	}
	if got := eventTypes(events()); got != "review.deleted" {
		t.Fatalf("events: %s", got)
	}
	if c := e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, nil); c != 404 {
		t.Fatalf("deleted review: want 404, got %d", c)
	}
	if c := e.call(t, "DELETE", "/api/reviews/"+itoa(v1.ID), nil, nil); c != 404 {
		t.Fatalf("delete again: want 404, got %d", c)
	}
}
