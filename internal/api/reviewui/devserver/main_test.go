package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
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
