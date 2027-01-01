package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/model"
)

const applyDoc = "# Alpha\n\nIt retries twice.\n\nThe end.\n"

// applyFixture serves r as review 9 and chdirs into a git checkout, under a fake ~/c/claudio,
// whose docs/a.md holds file. It returns that file's path and the command's output.
func applyFixture(t *testing.T, r model.Review, file string) (srv *httptest.Server, path string, out *bytes.Buffer) {
	t.Helper()
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "GET" || req.URL.Path != "/api/reviews/9" {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(r)
	}))
	t.Cleanup(srv.Close)
	base := t.TempDir()
	cwd := filepath.Join(base, "c", "claudio")
	path = filepath.Join(cwd, "docs", "a.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command("git", "init", "-q", cwd).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, msg)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Chdir(cwd)
	out = &bytes.Buffer{}
	stdout = out
	t.Cleanup(func() { stdout = os.Stdout })
	return srv, path, out
}

func applyReview(path string) model.Review {
	return model.Review{ID: 9, App: "claudio", Path: path, Content: applyDoc, Annotations: []model.ReviewAnnotation{
		{Kind: model.AnnotationKindEdit, StartBlock: "b1", EndBlock: "b1", LineStart: 3, LineEnd: 3,
			Quote: "It retries twice.", Body: "It retries three times."},
	}}
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("file = %q, %v; want %q", got, err, want)
	}
}

func TestReviewApplyWritesTheEditsOnce(t *testing.T) {
	want := strings.Replace(applyDoc, "twice", "three times", 1)
	for name, stored := range map[string]string{
		"relative path":    "docs/a.md",
		"path in worktree": "/Users/u/c/claudio/.worktrees/task-3/docs/a.md",
	} {
		t.Run(name, func(t *testing.T) {
			srv, path, out := applyFixture(t, applyReview(stored), applyDoc)
			if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
				t.Fatal(err)
			}
			wantFile(t, path, want)
			if got := out.String(); got != "wrote the edits of review #9 (1) to docs/a.md\n" {
				t.Errorf("output = %q", got)
			}
			out.Reset()
			if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
				t.Fatal(err)
			}
			wantFile(t, path, want)
			if got := out.String(); got != "docs/a.md already has the edits of review #9\n" {
				t.Errorf("second output = %q", got)
			}
		})
	}
}

func TestReviewApplyFromASubfolder(t *testing.T) {
	srv, path, _ := applyFixture(t, applyReview("docs/a.md"), applyDoc)
	t.Chdir(filepath.Dir(path))
	t.Setenv("HOME", filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(path))))) // the file is above the cwd, in ~/c
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
		t.Fatal(err)
	}
	wantFile(t, path, strings.Replace(applyDoc, "twice", "three times", 1))
}

func TestReviewApplyConflictLeavesTheFileAlone(t *testing.T) {
	file := strings.Replace(applyDoc, "It retries twice.", "It never retries.", 1)
	srv, path, _ := applyFixture(t, applyReview("docs/a.md"), file)
	err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, "")
	if err == nil || !strings.Contains(err.Error(), `docs/a.md was not changed`) || !strings.Contains(err.Error(), `"It retries three times."`) {
		t.Fatalf("err = %v", err)
	}
	wantFile(t, path, file)
}

func TestReviewApplyWithNothingToWrite(t *testing.T) {
	none := applyReview("docs/a.md")
	none.Annotations = nil
	srv, path, out := applyFixture(t, none, applyDoc)
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil || out.String() != "review #9 has no edits\n" {
		t.Fatalf("%q, %v", out.String(), err)
	}
	wantFile(t, path, applyDoc)
}

func TestReviewApplyErrors(t *testing.T) {
	srv, path, _ := applyFixture(t, applyReview(""), applyDoc)
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no id":          {[]string{"review-apply"}, "usage"},
		"bad id":         {[]string{"review-apply", "x"}, "not a review id"},
		"unknown review": {[]string{"review-apply", "8"}, "HTTP 404"},
		"no file":        {[]string{"review-apply", "9"}, "has no file"},
	} {
		if err := run(srv.URL, srv.Client(), c.args, ""); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
	wantFile(t, path, applyDoc)
}

func TestReviewApplyPublishedFromASubfolder(t *testing.T) {
	r := applyReview("docs/a.md")
	r.Cwd = "/Users/u/c/claudio/.worktrees/task-3/web"
	srv, root, _ := applyFixture(t, r, applyDoc) // same name at the root, not the reviewed file
	sub := filepath.Join(filepath.Dir(filepath.Dir(root)), "web", "docs", "a.md")
	writeDoc(t, sub, applyDoc)
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
		t.Fatal(err)
	}
	wantFile(t, sub, strings.Replace(applyDoc, "twice", "three times", 1))
	wantFile(t, root, applyDoc)
}

func TestReviewApplyNeverWritesOutsideTheCheckout(t *testing.T) {
	for name, c := range map[string]struct {
		path, cwd string
		link      [2]string // a symlink in the checkout: its name and its target
	}{
		"dot dot":                {path: "../other/docs/a.md"},
		"dot dot from subfolder": {path: "../../other/docs/a.md", cwd: "CHECKOUT/web"},
		"another app":            {path: "OUTSIDE"},
		"symlinked file":         {path: "docs/link.md", link: [2]string{"docs/link.md", "OUTSIDE"}},
		"symlinked folder":       {path: "out/a.md", link: [2]string{"out", "OUTSIDEDIR"}},
	} {
		t.Run(name, func(t *testing.T) {
			// The fixture's repo is <base>/c/claudio; ~/c holds the other app, so only the
			// checkout rule keeps the command out of it.
			base := t.TempDir()
			outside := filepath.Join(base, "c", "other", "docs", "a.md")
			writeDoc(t, outside, applyDoc)
			cwd := filepath.Join(base, "c", "claudio")
			writeDoc(t, filepath.Join(cwd, "docs", "a.md"), applyDoc)
			expand := strings.NewReplacer("OUTSIDEDIR", filepath.Dir(outside), "OUTSIDE", outside, "CHECKOUT", cwd).Replace
			r := applyReview(expand(c.path))
			r.Cwd = expand(c.cwd)
			srv, _, _ := applyFixture(t, r, applyDoc)
			t.Setenv("HOME", base)
			t.Chdir(cwd)
			if msg, err := exec.Command("git", "init", "-q", cwd).CombinedOutput(); err != nil {
				t.Fatalf("git init: %v %s", err, msg)
			}
			if c.link[0] != "" {
				if err := os.Symlink(expand(c.link[1]), filepath.Join(cwd, c.link[0])); err != nil {
					t.Fatal(err)
				}
			}
			err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, "")
			if err == nil || !strings.Contains(err.Error(), "outside this checkout") {
				t.Errorf("err = %v", err)
			}
			wantFile(t, outside, applyDoc)
		})
	}
}

func writeDoc(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReviewApplyRefusesAnotherAppsCheckout(t *testing.T) {
	r := applyReview("docs/a.md")
	r.App = "other"
	srv, path, _ := applyFixture(t, r, applyDoc)
	err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, "")
	if err == nil || !strings.Contains(err.Error(), `is a review of "other"`) {
		t.Fatalf("err = %v", err)
	}
	wantFile(t, path, applyDoc)
}

func TestReviewApplyReplacesTheFileAndKeepsItsMode(t *testing.T) {
	srv, path, _ := applyFixture(t, applyReview("docs/a.md"), applyDoc)
	if err := os.Chmod(path, 0o750); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) || after.Mode().Perm() != 0o750 {
		t.Errorf("rewritten in place: %v, mode %v", os.SameFile(before, after), after.Mode())
	}
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Errorf("left behind: %v, %v", files, err)
	}
}

func TestReviewApplyRefusesAReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to read-only files")
	}
	srv, path, _ := applyFixture(t, applyReview("docs/a.md"), applyDoc)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("err = %v", err)
	}
	wantFile(t, path, applyDoc)
}

func TestReviewApplyDeletingEverythingTwice(t *testing.T) {
	r := applyReview("docs/a.md")
	r.Content = "It retries twice.\n"
	r.Annotations[0].LineStart, r.Annotations[0].LineEnd, r.Annotations[0].Body = 1, 1, ""
	srv, path, out := applyFixture(t, r, r.Content)
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(got)) != "" {
		t.Fatalf("file = %q, %v", got, err)
	}
	out.Reset()
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "docs/a.md already has the edits of review #9\n" {
		t.Errorf("second output = %q", got)
	}
}

func TestReviewApplyNeverWritesAFileItWouldReject(t *testing.T) {
	r := applyReview("docs/a.md")
	r.Annotations[0].Body = strings.Repeat("x", model.MaxReviewContent)
	srv, path, _ := applyFixture(t, r, applyDoc)
	if err := run(srv.URL, srv.Client(), []string{"review-apply", "9"}, ""); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v", err)
	}
	wantFile(t, path, applyDoc)
}
