package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestCLIDoneAndAdd(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody = nil
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(model.Task{ID: 7, App: "claudio", Title: "T", Status: "completing"})
	}))
	defer srv.Close()

	if err := run(srv.URL, srv.Client(), []string{"add", "--title", "My task", "claudio", "do", "thing"}, ""); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/tasks" || gotBody["app"] != "claudio" || gotBody["project"] != "claudio" || gotBody["title"] != "My task" || gotBody["prompt"] != "do thing" {
		t.Fatalf("unexpected add request: %s %+v", gotPath, gotBody)
	}

	if err := run(srv.URL, srv.Client(), []string{"done", "--summary", "merged ok"}, "7"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/tasks/7/transitions/complete" || gotBody["summary"] != "merged ok" || gotBody["actor"] != "agent" {
		t.Fatalf("unexpected done request: %s %+v", gotPath, gotBody)
	}
}

func TestCLIDoneExplicitIDOverridesEnv(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_ = json.NewEncoder(w).Encode(model.Task{ID: 42, App: "claudio", Title: "Explicit", Status: "completing"})
	}))
	defer srv.Close()

	if err := run(srv.URL, srv.Client(), []string{"done", "--summary", "done explicitly", "42"}, "7"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/tasks/42/transitions/complete" || gotBody["summary"] != "done explicitly" || gotBody["actor"] != "agent" {
		t.Fatalf("expected explicit task id 42 to override env 7: got %s %+v", gotPath, gotBody)
	}
}

func TestCLIDoneMissingOrInvalidTaskID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected HTTP request: %s", r.URL.Path)
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name      string
		args      []string
		envTaskID string
	}{
		{name: "missing both", args: []string{"done"}, envTaskID: ""},
		{name: "non-numeric env", args: []string{"done"}, envTaskID: "abc"},
		{name: "zero id", args: []string{"done", "0"}, envTaskID: ""},
		{name: "negative id", args: []string{"done"}, envTaskID: "-3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := run(srv.URL, srv.Client(), tc.args, tc.envTaskID)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestCLIHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "task not found", http.StatusNotFound)
	}))
	defer srv.Close()

	err := run(srv.URL, srv.Client(), []string{"done", "99"}, "")
	if err == nil {
		t.Fatal("expected HTTP error, got nil")
	}
	if !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "task not found") {
		t.Fatalf("expected error to include status and body, got: %v", err)
	}
}

func TestCLIUsageErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected HTTP request: %s", r.URL.Path)
	}))
	defer srv.Close()

	for _, args := range [][]string{
		nil,
		{},
		{"unknown"},
		{"add"},
		{"add", "claudio"},
	} {
		if err := run(srv.URL, srv.Client(), args, ""); err == nil {
			t.Fatalf("expected usage error for args %v, got nil", args)
		}
	}
}

// reviewFixture returns a fake server, a cwd under a fake ~/c/claudio holding docs/a.md, and
// the bodies the server received. It points HOME at an empty dir and chdirs into the cwd.
func reviewFixture(t *testing.T, answer func(model.PostReviewRequest) (int, any)) (*httptest.Server, *[]model.PostReviewRequest) {
	t.Helper()
	var got []model.PostReviewRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/reviews" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var req model.PostReviewRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
		}
		got = append(got, req)
		code, body := answer(req)
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	base := t.TempDir()
	cwd := filepath.Join(base, "c", "claudio")
	if err := os.MkdirAll(filepath.Join(cwd, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "docs", "a.md"), []byte("# Alpha\n\ntext\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("CLAUDIO_MACHINE", "pc")
	t.Chdir(cwd)
	return srv, &got
}

func okReview(model.PostReviewRequest) (int, any) {
	return 201, model.Review{ID: 9, Version: 1, Status: "open", URL: "/r/9"}
}

func TestCLIReviewPostsFileAndPrintsURL(t *testing.T) {
	srv, got := reviewFixture(t, okReview)
	var out bytes.Buffer
	stdout = &out
	t.Cleanup(func() { stdout = os.Stdout })

	// Flags after the file name work too.
	args := []string{"review", "docs/a.md", "--summary", "The alpha doc", "--attention", "badge"}
	if err := run(srv.URL, srv.Client(), args, "12"); err != nil {
		t.Fatal(err)
	}
	r := (*got)[0]
	if r.Path != "docs/a.md" || r.Title != "Alpha" || r.App != "claudio" || r.Summary != "The alpha doc" || r.Attention != "badge" ||
		r.Machine != "pc" || r.Content != "# Alpha\n\ntext\n" || r.TaskID == nil || *r.TaskID != 12 {
		t.Fatalf("unexpected body: %+v", r)
	}
	if want := "review #9 v1 (open)\n" + srv.URL + "/r/9\n"; out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
}

func TestCLIReviewJSONAndRevision(t *testing.T) {
	srv, got := reviewFixture(t, func(model.PostReviewRequest) (int, any) {
		return 201, model.Review{ID: 10, Version: 2, Status: "open", URL: "/r/10"}
	})
	var out bytes.Buffer
	stdout = &out
	t.Cleanup(func() { stdout = os.Stdout })

	args := []string{"review", "--review-id", "9", "--change-summary", "Rewrote part 2", "--task-id", "3", "--json", "docs/a.md"}
	if err := run(srv.URL, srv.Client(), args, ""); err != nil {
		t.Fatal(err)
	}
	r := (*got)[0]
	if r.ReviewID != 9 || r.ChangeSummary != "Rewrote part 2" || r.Summary != "" || r.TaskID == nil || *r.TaskID != 3 {
		t.Fatalf("unexpected body: %+v", r)
	}
	var rv model.Review
	if err := json.Unmarshal(out.Bytes(), &rv); err != nil || rv.ID != 10 || rv.Version != 2 {
		t.Fatalf("--json must print the server's review on one line, got %q (%v)", out.String(), err)
	}
}

// Comments on the replaced version reach the agent that publishes from the command line.
func TestCLIReviewPrintsUndeliveredComments(t *testing.T) {
	srv, _ := reviewFixture(t, func(model.PostReviewRequest) (int, any) {
		return 201, model.Review{ID: 10, Version: 2, Status: "open", URL: "/r/10", UndeliveredFeedback: "Rename the table."}
	})
	var out bytes.Buffer
	stdout = &out
	t.Cleanup(func() { stdout = os.Stdout })

	if err := run(srv.URL, srv.Client(), []string{"review", "--review-id", "9", "docs/a.md"}, ""); err != nil {
		t.Fatal(err)
	}
	want := "review #10 v2 (open)\n" + srv.URL + "/r/10\n" +
		"The user had already commented on, edited or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\nRename the table.\n"
	if out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
}

func TestCLIReviewErrors(t *testing.T) {
	srv, got := reviewFixture(t, func(model.PostReviewRequest) (int, any) {
		return 409, map[string]string{"error": "review 9 is already decided"}
	})
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no file":           {[]string{"review", "--summary", "s"}, "usage"},
		"two files":         {[]string{"review", "docs/a.md", "docs/a.md", "--summary", "s"}, "usage"},
		"no summary":        {[]string{"review", "docs/a.md"}, "--summary"},
		"bad attention":     {[]string{"review", "docs/a.md", "--summary", "s", "--attention", "loud"}, "attention"},
		"outside the roots": {[]string{"review", "/etc/hosts", "--summary", "s"}, "outside"},
		"server says no":    {[]string{"review", "docs/a.md", "--summary", "s"}, "already decided"},
	} {
		err := run(srv.URL, srv.Client(), c.args, "")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v, want it to mention %q", name, err, c.want)
		}
	}
	if len(*got) != 1 {
		t.Errorf("only the last case may reach the server, got %d requests", len(*got))
	}
}

func TestDoneFallsBackToRetryMergeFromNeedsReview(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/complete") {
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"error":"cannot complete a needs review task","status":"needs_review","permitted":["retry_merge","resolve"]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":9,"title":"t","status":"completing"}`))
	}))
	defer srv.Close()
	if err := run(srv.URL, srv.Client(), []string{"done", "9"}, ""); err != nil {
		t.Fatal(err)
	}
	want := []string{"/api/tasks/9/transitions/complete", "/api/tasks/9/transitions/retry_merge"}
	if !slices.Equal(paths, want) {
		t.Fatalf("paths %v, want %v", paths, want)
	}
}

func TestCLIAddNamesTheSessionsTask(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(model.Task{ID: 8, App: "claudio", Status: "draft"})
	}))
	defer srv.Close()
	for env, want := range map[string]any{"41": float64(41), "": nil, "x": nil} {
		if err := run(srv.URL, srv.Client(), []string{"add", "claudio", "do", "thing"}, env); err != nil {
			t.Fatal(err)
		}
		if body["source_task_id"] != want {
			t.Errorf("CLAUDIO_TASK_ID=%q: source_task_id %v, want %v", env, body["source_task_id"], want)
		}
	}
}
