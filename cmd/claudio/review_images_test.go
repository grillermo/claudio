package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// imageFixture is a cwd under ~/c/claudio holding docs/a.md and a server that records
// requests and answers each upload with the next of putCodes, then 200.
func imageFixture(t *testing.T, doc string, putCodes ...int) (srv *httptest.Server, paths *[]string, posts *[]model.PostReviewRequest, hash string) {
	t.Helper()
	paths, posts = &[]string{}, &[]model.PostReviewRequest{}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.Method+" "+r.URL.Path)
		if r.Method == "PUT" {
			if len(putCodes) > 0 {
				w.WriteHeader(putCodes[0])
				putCodes = putCodes[1:]
			}
			return
		}
		var req model.PostReviewRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
		}
		*posts = append(*posts, req)
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(model.Review{ID: 9, Version: 1, Status: "open", URL: "/r/9"})
	}))
	t.Cleanup(srv.Close)
	base := t.TempDir()
	cwd := filepath.Join(base, "c", "claudio")
	if err := os.MkdirAll(filepath.Join(cwd, "docs", "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewGray(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(img.Bytes())
	for name, data := range map[string][]byte{"docs/a.md": []byte(doc), "docs/images/a.png": img.Bytes()} {
		if err := os.WriteFile(filepath.Join(cwd, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("CLAUDIO_MACHINE", "pc")
	t.Chdir(cwd)
	old := uploadBackoff
	uploadBackoff = time.Millisecond
	t.Cleanup(func() { uploadBackoff = old })
	var out, errs bytes.Buffer
	stdout, stderr = &out, &errs
	t.Cleanup(func() { stdout, stderr = os.Stdout, os.Stderr })
	return srv, paths, posts, hex.EncodeToString(sum[:])
}

var reviewArgs = []string{"review", "docs/a.md", "--summary", "s"}

func TestCLIReviewUploadsImages(t *testing.T) {
	srv, paths, posts, hash := imageFixture(t, "# A\n\n![a](images/a.png) ![w](https://x.test/w.png)\n", 503)
	var errs bytes.Buffer
	stderr = &errs
	if err := run(srv.URL, srv.Client(), reviewArgs, ""); err != nil {
		t.Fatal(err)
	}
	put := "PUT /api/review-images/" + hash
	if want := []string{put, put, "POST /api/reviews"}; !slices.Equal(*paths, want) {
		t.Fatalf("requests %v", *paths)
	}
	if (*posts)[0].Images["images/a.png"] != hash {
		t.Fatalf("images %v", (*posts)[0].Images)
	}
	if want := "warning: line 3: https://x.test/w.png is not downloaded; the review shows a link instead\n"; errs.String() != want {
		t.Fatalf("stderr %q", errs.String())
	}
}

func TestCLIReviewImageErrors(t *testing.T) {
	srv, paths, _, _ := imageFixture(t, "![a](images/a.png) ![b](nope.png)\n")
	err := run(srv.URL, srv.Client(), reviewArgs, "")
	if err == nil || !strings.Contains(err.Error(), "nope.png: no such file (looked in docs/nope.png)") || len(*paths) != 0 {
		t.Fatalf("a bad image sends nothing: %v %v", err, *paths)
	}
	srv, paths, posts, _ := imageFixture(t, "![a](images/a.png)\n", 404)
	err = run(srv.URL, srv.Client(), reviewArgs, "")
	if err == nil || err.Error() != "claudio review: this claudio-server cannot store images yet; update it" || len(*posts) != 0 {
		t.Fatalf("old server: %v %v", err, *paths)
	}
}
