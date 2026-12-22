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
