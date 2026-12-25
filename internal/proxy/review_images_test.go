package proxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"

	"claudio/internal/model"
)

func pngData(t *testing.T, width int) (string, string) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:]), b.String()
}

func TestCreateReviewUploadsImagesFirst(t *testing.T) {
	h := newReviewHarness(t)
	hash, data := pngData(t, 3)
	h.write(t, "docs/a.md", "# A\n\n![one](images/a.png)\n![web](https://x.test/w.png)\n")
	h.write(t, "docs/images/a.png", data)
	var out CreateReviewOutput
	if failed, text := h.call(t, "create_review", map[string]any{"path": "docs/a.md", "summary": "s"}, &out); failed {
		t.Fatal(text)
	}
	if want := []string{"PUT /api/review-images/" + hash, "POST /api/reviews"}; !slices.Equal(h.paths, want) {
		t.Fatalf("requests %v", h.paths)
	}
	if got := h.posts[0].Images; len(got) != 1 || got["images/a.png"] != hash {
		t.Fatalf("images %v", got)
	}
	if !strings.Contains(out.Message, "Warning: line 4: https://x.test/w.png is not downloaded") {
		t.Fatalf("message %q", out.Message)
	}
}

// A content review's references start at the session's directory.
func TestCreateReviewContentImages(t *testing.T) {
	h := newReviewHarness(t)
	hash, data := pngData(t, 3)
	h.write(t, "shot.png", data)
	if failed, text := h.call(t, "create_review", map[string]any{"content": "![s](shot.png)", "summary": "s"}, nil); failed {
		t.Fatal(text)
	}
	if h.posts[0].Images["shot.png"] != hash {
		t.Fatalf("images %v", h.posts[0].Images)
	}
}

func TestCreateReviewBadImageSendsNothing(t *testing.T) {
	h := newReviewHarness(t)
	h.write(t, "a.md", "![x](nope.png)\n")
	failed, text := h.call(t, "create_review", map[string]any{"path": "a.md", "summary": "s"}, nil)
	if !failed || !strings.Contains(text, "- line 1: nope.png: no such file (looked in nope.png)") {
		t.Fatalf("failed=%v %q", failed, text)
	}
	if len(h.paths) != 0 {
		t.Fatalf("requests %v", h.paths)
	}
}

func TestCreateReviewOldServer(t *testing.T) {
	h := newReviewHarness(t)
	h.putCode = 404
	_, data := pngData(t, 3)
	h.write(t, "a.png", data)
	failed, text := h.call(t, "create_review", map[string]any{"content": "![a](a.png)", "summary": "s"}, nil)
	if !failed || !strings.Contains(text, "this claudio-server cannot store images yet; update it") {
		t.Fatalf("failed=%v %q", failed, text)
	}
	if len(h.posts) != 0 {
		t.Fatal("no review may be created")
	}
	// Without images it still works.
	if failed, text := h.call(t, "create_review", map[string]any{"content": "# x", "summary": "s"}, nil); failed {
		t.Fatal(text)
	}
}

func TestContentRevisionReusesImages(t *testing.T) {
	h := newReviewHarness(t)
	old := strings.Repeat("a", 64)
	h.getBody = model.Review{ID: 5, Images: []model.ReviewImage{{Ref: "gone.png", SHA256: old}}}
	args := map[string]any{"content": "![g](gone.png)", "review_id": 5, "change_summary": "c"}
	if failed, text := h.call(t, "create_review", args, nil); failed {
		t.Fatal(text)
	}
	if want := []string{"GET /api/reviews/5", "POST /api/reviews"}; !slices.Equal(h.paths, want) || h.posts[0].Images["gone.png"] != old {
		t.Fatalf("requests %v, images %v", h.paths, h.posts[0].Images)
	}
	// A review of a file never borrows: there the image was not committed.
	h.getBody.Path = "docs/a.md"
	if failed, text := h.call(t, "create_review", args, nil); !failed || !strings.Contains(text, "gone.png: no such file") {
		t.Fatalf("failed=%v %q", failed, text)
	}
	// Nor does a revision published from a file.
	h.getBody.Path = ""
	h.write(t, "a.md", "![g](gone.png)")
	if failed, _ := h.call(t, "create_review", map[string]any{"path": "a.md", "review_id": 5, "change_summary": "c"}, nil); !failed {
		t.Fatal("a file review's missing image is an error")
	}
}

func TestGetReviewImagesHaveFullURLs(t *testing.T) {
	h := newReviewHarness(t)
	h.getBody = model.Review{ID: 5, Images: []model.ReviewImage{
		{Ref: "a.png", SHA256: "aa", Width: 3, Height: 2, URL: "/api/review-images/aa"},
		{Ref: "b.png", SHA256: "bb", URL: "https://c.test/api/review-images/bb"},
	}}
	var out GetReviewOutput
	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 5}, &out); failed {
		t.Fatal(text)
	}
	got := out.Review.Images
	if len(got) != 2 || got[0].URL != h.srv.URL+"/api/review-images/aa" || got[0].Width != 3 || got[1].URL != "https://c.test/api/review-images/bb" {
		t.Fatalf("images %+v", got)
	}
}
