package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
)

func TestDevServerRoundTrip(t *testing.T) {
	ts := httptest.NewServer(newServer().handler())
	defer ts.Close()
	do := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if method != "GET" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var sb strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := res.Body.Read(buf)
			sb.Write(buf[:n])
			if err != nil {
				break
			}
		}
		return res.StatusCode, sb.String()
	}
	if code, body := do("GET", "/api/reviews/2", ""); code != 200 || !strings.Contains(body, `"blocks"`) {
		t.Fatalf("GET review: %d %.200s", code, body)
	}
	if code, body := do("GET", "/api/reviews/2/diff", ""); code != 200 || !strings.Contains(body, `"hunks"`) {
		t.Fatalf("GET diff: %d %.200s", code, body)
	}
	ann := `{"kind":"comment","start_block":"b1","end_block":"b1","start_offset":2,"end_offset":7,"quote":"small","body":"hm","line_start":3,"line_end":3,"source":"web"}`
	if code, _ := do("POST", "/api/reviews/2/annotations", ann); code != 201 {
		t.Fatalf("POST annotation: %d", code)
	}
	if code, _ := do("POST", "/api/reviews/2/decision", `{"decision":"changes_requested","note":"","source":"web"}`); code != 200 {
		t.Fatalf("decision with an annotation: %d", code)
	}
	if code, _ := do("POST", "/api/reviews/2/decision", `{"decision":"approved","source":"web"}`); code != 409 {
		t.Fatalf("second decision: %d, want 409", code)
	}
	if code, _ := do("POST", "/api/reviews/2/annotations", ann); code != 409 {
		t.Fatalf("annotation after decision: %d, want 409", code)
	}
}

func TestDevServerServesImagesOfTheDocument(t *testing.T) {
	s := newServer()
	if err := s.addDoc("../../../../docs/examples/sample-doc-with-images.md"); err != nil {
		t.Fatal(err)
	}
	html := ""
	for _, b := range s.revs[3].Blocks {
		html += b.HTML
	}
	srcs := regexp.MustCompile(`src="(/api/review-images/[0-9a-f]{64})"`).FindAllStringSubmatch(html, -1)
	if len(srcs) != 3 || !strings.Contains(html, `class="img-missing"`) || !strings.Contains(html, `class="img-web"`) {
		t.Fatalf("want 3 stored images, a missing one and a web one: %d\n%s", len(srcs), html)
	}
	ts := httptest.NewServer(s.handler())
	defer ts.Close()
	for _, m := range srcs {
		res, err := http.Get(ts.URL + m[1])
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
			t.Errorf("%s: %d %s", m[1], res.StatusCode, res.Header.Get("Content-Type"))
		}
	}
}

type editReply struct {
	Code       string      `json:"code"`
	Annotation *annotation `json:"annotation"`
	Block      struct {
		HTML string `json:"html"`
	} `json:"block"`
}

// call sends one JSON request, decodes the answer into out when given, and returns the status.
func call(t *testing.T, ts *httptest.Server, method, path, body string, out any) int {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	return res.StatusCode
}

func TestDevServerEditsABlock(t *testing.T) {
	ts := httptest.NewServer(newServer().handler())
	defer ts.Close()
	const path = "/api/reviews/2/edits/b1"
	var one, again, stale editReply
	if code := call(t, ts, "PUT", path, `{"cell":null,"html":"<p>Two words.</p>","expected_updated_at":null,"source":"web"}`, &one); code != 200 {
		t.Fatalf("PUT edit: %d", code)
	}
	if one.Annotation == nil || one.Annotation.Kind != "edit" || one.Annotation.Body != "Two words." || one.Block.HTML != "<p>Two words.</p>" {
		t.Fatalf("PUT edit answered %+v", one)
	}
	if code := call(t, ts, "PUT", path, `{"cell":null,"html":"<p>Two words.</p>","expected_updated_at":null,"source":"web"}`, &again); code != 200 || again.Annotation.ID != one.Annotation.ID {
		t.Fatalf("the same save again: %d %+v", code, again)
	}
	if code := call(t, ts, "PUT", path, `{"cell":null,"html":"<p>Other words.</p>","expected_updated_at":null,"source":"web"}`, &stale); code != 409 || stale.Code != "stale" || stale.Block.HTML != "<p>Two words.</p>" {
		t.Fatalf("stale save: %d %+v", code, stale)
	}
	var got struct {
		Editable bool
		Blocks   []struct{ HTML string }
	}
	if call(t, ts, "GET", "/api/reviews/2", "", &got); !got.Editable || got.Blocks[1].HTML != "<p>Two words.</p>" {
		t.Fatalf("GET after an edit: editable %v, %q", got.Editable, got.Blocks[1].HTML)
	}
	if code := call(t, ts, "PATCH", fmt.Sprintf("/api/reviews/2/annotations/%d", one.Annotation.ID), `{"body":"x"}`, nil); code != 422 {
		t.Fatalf("PATCH of an edit: %d, want 422", code)
	}
	if code := call(t, ts, "DELETE", fmt.Sprintf("/api/reviews/2/annotations/%d", one.Annotation.ID), "", nil); code != 204 {
		t.Fatalf("revert: %d", code)
	}
	if call(t, ts, "GET", "/api/reviews/2", "", &got); !strings.Contains(got.Blocks[1].HTML, "A small spec") {
		t.Fatalf("the original is not back: %q", got.Blocks[1].HTML)
	}
}

// editServer serves review 3, a document with the given text.
func editServer(t *testing.T, text string) *httptest.Server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newServer()
	if err := s.addDoc(path); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestDevServerRetypingTheOriginalRemovesTheEdit(t *testing.T) {
	ts := editServer(t, "Some __bold__ words.\n")
	var one, back editReply
	call(t, ts, "PUT", "/api/reviews/3/edits/b0", `{"html":"<p>Other words.</p>","source":"web"}`, &one)
	if one.Annotation == nil {
		t.Fatalf("no edit: %+v", one)
	}
	stamp, _ := json.Marshal(one.Annotation.UpdatedAt)
	code := call(t, ts, "PUT", "/api/reviews/3/edits/b0",
		`{"html":"<p>Some <strong>bold</strong> words.</p>","source":"ios","expected_updated_at":`+string(stamp)+`}`, &back)
	if code != 200 || back.Annotation != nil {
		t.Fatalf("retyping the original: %d %+v", code, back)
	}
}

func TestDevServerRefusesEdits(t *testing.T) {
	ts := editServer(t, "| a | b |\n|---|---|\n| c | d |\n\nWords.\n")
	for _, c := range []struct {
		name, block, body string
		want              int
	}{
		{"a cell the table has not", "b0", `{"cell":9,"html":"<td>x</td>","source":"web"}`, 422},
		{"no source", "b1", `{"html":"<p>x</p>"}`, 422},
		{"an unknown source, with nothing changed", "b1", `{"html":"<p>Words.</p>","source":"cli"}`, 422},
		{"a table without a cell", "b0", `{"html":"<td>x</td>","source":"web"}`, 422},
		{"no such block", "b9", `{"html":"<p>x</p>","source":"web"}`, 404},
		{"a text over the limit", "b1", `{"html":"<p>` + strings.Repeat("x", model.MaxEditBody+1) + `</p>","source":"web"}`, 422},
		{"a request over the limit", "b1", `{"html":"` + strings.Repeat("x", 1<<20) + `","source":"web"}`, 413},
	} {
		if code := call(t, ts, "PUT", "/api/reviews/3/edits/"+c.block, c.body, nil); code != c.want {
			t.Errorf("%s: %d, want %d", c.name, code, c.want)
		}
	}
}

func TestDevServerDiffsAgainstTheEditedPreviousVersion(t *testing.T) {
	s := newServer()
	prev := s.revs[1]
	b := prev.Blocks[1]
	s.anns[1] = []annotation{{ID: 1, Kind: "edit", StartBlock: b.ID, Quote: review.BlockSource(prev.Content, b),
		Body: "Only the reviewer wrote this.", LineStart: b.LineStart, LineEnd: b.LineEnd}}
	ts := httptest.NewServer(s.handler())
	defer ts.Close()
	var got json.RawMessage
	if code := call(t, ts, "GET", "/api/reviews/2/diff", "", &got); code != 200 || !strings.Contains(string(got), "Only the reviewer wrote this.") {
		t.Fatalf("diff: %d %s", code, got)
	}
}

func TestDevServerRefusesADecisionThatHasNotSeenEveryAnnotation(t *testing.T) {
	ts := httptest.NewServer(newServer().handler())
	defer ts.Close()
	var one editReply
	call(t, ts, "PUT", "/api/reviews/2/edits/b1", `{"html":"<p>Two words.</p>","source":"web"}`, &one)
	if one.Annotation == nil {
		t.Fatalf("no edit: %+v", one)
	}
	decide := func(seen string, out any) int {
		return call(t, ts, "POST", "/api/reviews/2/decision", `{"decision":"approved","source":"web","seen":`+seen+`}`, out)
	}
	var stale struct {
		Code   string
		Review struct {
			Annotations []annotation
			Blocks      []struct{ HTML string }
		}
	}
	if code := decide(`[]`, &stale); code != 409 || stale.Code != "stale" || len(stale.Review.Annotations) != 1 || stale.Review.Blocks[1].HTML != "<p>Two words.</p>" {
		t.Fatalf("an annotation not seen: %d %+v", code, stale)
	}
	seen := func(at time.Time) string {
		b, _ := json.Marshal([]model.SeenAnnotation{{ID: one.Annotation.ID, UpdatedAt: at}})
		return string(b)
	}
	if code := decide(seen(one.Annotation.UpdatedAt.Add(-time.Second)), nil); code != 409 {
		t.Fatalf("an older version seen: %d, want 409", code)
	}
	if code := decide(seen(one.Annotation.UpdatedAt), nil); code != 200 {
		t.Fatalf("everything seen: %d, want 200", code)
	}
}

func TestDevServerSendsAnEmptyDiffAsAnEmptyList(t *testing.T) {
	s := newServer()
	s.revs[1].Content, s.revs[2].Content = "", ""
	ts := httptest.NewServer(s.handler())
	defer ts.Close()
	var got map[string]json.RawMessage
	if code := call(t, ts, "GET", "/api/reviews/2/diff", "", &got); code != 200 || string(got["hunks"]) != "[]" {
		t.Fatalf("empty diff: %d %s", code, got["hunks"])
	}
}
