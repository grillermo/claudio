package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/model"
)

func testPNG(t *testing.T, width int) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	return hashOf(b.Bytes()), b.Bytes()
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// put uploads data to the image address of hash and returns the status and the answer.
func (e *reviewEnv) put(t *testing.T, hash string, data []byte) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("PUT", e.srv.URL+"/api/review-images/"+hash, bytes.NewReader(data))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, out
}

// upload stores a PNG of the given width and returns its hash.
func (e *reviewEnv) upload(t *testing.T, width int) string {
	t.Helper()
	hash, data := testPNG(t, width)
	if code, out := e.put(t, hash, data); code != 200 {
		t.Fatalf("upload: %d %v", code, out)
	}
	return hash
}

func TestUploadReviewImage(t *testing.T) {
	e := newReviewEnv(t)
	hash, data := testPNG(t, 3)
	for range 2 { // repeating is harmless
		code, out := e.put(t, hash, data)
		if code != 200 || out["sha256"] != hash || out["mime"] != "image/png" || out["width"] != 3.0 ||
			out["height"] != 2.0 || out["url"] != "/api/review-images/"+hash {
			t.Fatalf("upload: %d %v", code, out)
		}
	}
	text := []byte("<svg/>")
	big := make([]byte, 5<<20+1)
	for _, c := range []struct {
		hash, msg string
		data      []byte
		code      int
	}{
		{"nothex", "the image address must end in the file's SHA-256 in lowercase hex", data, 400},
		{strings.ToUpper(hash), "the image address must end in the file's SHA-256 in lowercase hex", data, 400},
		{hashOf(text), "the body does not match its SHA-256", data, 422},
		{hashOf(text), "not a PNG or JPEG image", text, 422},
		{hashOf(nil), "image is empty", nil, 422},
		{hashOf(big), "image is over 5 MiB", big, 413},
	} {
		if code, out := e.put(t, c.hash, c.data); code != c.code || out["error"] != c.msg {
			t.Errorf("want %d %q, got %d %v", c.code, c.msg, code, out)
		}
	}
}

func TestServeReviewImage(t *testing.T) {
	e := newReviewEnv(t)
	hash := e.upload(t, 3)
	_, data := testPNG(t, 3)
	resp, err := http.Get(e.srv.URL + "/api/review-images/" + hash)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !bytes.Equal(body, data) {
		t.Fatalf("get: %d, %d bytes", resp.StatusCode, len(body))
	}
	for name, want := range map[string]string{
		"Content-Type":            "image/png",
		"X-Content-Type-Options":  "nosniff",
		"Cache-Control":           "private, max-age=31536000, immutable",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Referrer-Policy":         "no-referrer",
	} {
		if got := resp.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if code := e.call(t, "GET", "/api/review-images/"+strings.Repeat("0", 64), nil, nil); code != 404 {
		t.Errorf("unknown hash: %d", code)
	}
}

const imageSpec = "# Spec\n\n![The list](images/list.png)\n"

func imageBody(content string, images map[string]string) map[string]any {
	b := newReviewBody(content)
	b["images"] = images
	return b
}

func TestCreateReviewWithImages(t *testing.T) {
	e := newReviewEnv(t)
	a, b := e.upload(t, 3), e.upload(t, 4)
	var v1, again, v2, got model.Review
	first := imageBody(imageSpec, map[string]string{"images/list.png": a, "not/in/the/document.png": b})
	if c := e.call(t, "POST", "/api/reviews", first, &v1); c != 201 {
		t.Fatalf("create: %d", c)
	}
	if v1.Images != nil {
		t.Fatalf("a create answer carries no bodies: %+v", v1.Images)
	}
	if c := e.call(t, "POST", "/api/reviews", first, &again); c != 200 || again.ID != v1.ID {
		t.Fatalf("exact repeat: %d %+v", c, again)
	}
	e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, &got)
	want := model.ReviewImage{Ref: "images/list.png", SHA256: a, Mime: "image/png", Width: 3, Height: 2, URL: "/api/review-images/" + a}
	if len(got.Images) != 1 || got.Images[0] != want {
		t.Fatalf("images: %+v", got.Images)
	}
	if html := got.Blocks[1].HTML; !strings.Contains(html, `src="/api/review-images/`+a+`" alt="The list" data-ref="images/list.png" width="3" height="2"`) {
		t.Fatalf("html: %s", html)
	}
	// The same text with a redrawn image is a new version, and each version keeps its own.
	if c := e.call(t, "POST", "/api/reviews", imageBody(imageSpec, map[string]string{"images/list.png": b}), &v2); c != 201 || v2.Version != 2 {
		t.Fatalf("v2: %d %+v", c, v2)
	}
	if v2.DiffSummary != "1 image changed" {
		t.Fatalf("diff summary %q", v2.DiffSummary)
	}
	e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, &got)
	if got.Images[0].SHA256 != a {
		t.Fatalf("v1 changed: %+v", got.Images)
	}
}

func TestCreateReviewUnknownImage(t *testing.T) {
	e := newReviewEnv(t)
	var out map[string]string
	body := imageBody(imageSpec, map[string]string{"images/list.png": strings.Repeat("0", 64)})
	if c := e.call(t, "POST", "/api/reviews", body, &out); c != 422 {
		t.Fatalf("create: %d %v", c, out)
	}
	want := `invalid review: unknown image for "images/list.png": send it with PUT /api/review-images/{sha256} first`
	if out["error"] != want {
		t.Fatalf("error %q", out["error"])
	}
	var all []model.Review
	if e.call(t, "GET", "/api/reviews", nil, &all); len(all) != 0 {
		t.Fatalf("a review was created: %+v", all)
	}
}

// An old publisher sends no images, and a lost image folder leaves old reviews readable.
func TestReviewWithMissingImage(t *testing.T) {
	e := newReviewEnv(t)
	var old, got model.Review
	if c := e.call(t, "POST", "/api/reviews", newReviewBody(imageSpec), &old); c != 201 {
		t.Fatalf("no images key: %d", c)
	}
	e.call(t, "GET", "/api/reviews/"+itoa(old.ID), nil, &got)
	if got.Images != nil || !strings.Contains(got.Blocks[1].HTML, `class="img-missing"`) {
		t.Fatalf("old publisher: %+v %s", got.Images, got.Blocks[1].HTML)
	}

	hash := e.upload(t, 3)
	body := imageBody(imageSpec, map[string]string{"images/list.png": hash})
	body["path"] = "docs/other.md"
	var made, lost model.Review
	e.call(t, "POST", "/api/reviews", body, &made)
	if err := os.Remove(filepath.Join(e.st.ImageDir, hash)); err != nil {
		t.Fatal(err)
	}
	e.call(t, "GET", "/api/reviews/"+itoa(made.ID), nil, &lost)
	if lost.Images != nil || !strings.Contains(lost.Blocks[1].HTML, `class="img-missing"`) {
		t.Fatalf("lost file: %+v %s", lost.Images, lost.Blocks[1].HTML)
	}
}

// The page's CSP is img-src 'self', and it may be opened from an address other than the public
// URL (the LAN one): the HTML must stay relative while images[].url carries the public URL.
func TestReviewImageURLWithPublicURL(t *testing.T) {
	e := newReviewEnv(t)
	srv := httptest.NewServer((&Server{Store: e.st, Hub: e.hub, ReviewBaseURL: "https://claudio.example"}).Handler())
	t.Cleanup(srv.Close)
	e.srv = srv
	hash := e.upload(t, 3)
	var made, got model.Review
	e.call(t, "POST", "/api/reviews", imageBody(imageSpec, map[string]string{"images/list.png": hash}), &made)
	e.call(t, "GET", "/api/reviews/"+itoa(made.ID), nil, &got)
	if len(got.Images) != 1 || got.Images[0].URL != "https://claudio.example/api/review-images/"+hash {
		t.Fatalf("images: %+v", got.Images)
	}
	if html := got.Blocks[1].HTML; !strings.Contains(html, `src="/api/review-images/`+hash+`"`) {
		t.Fatalf("html: %s", html)
	}
}

// manyImages is a document with n local references and the images map that names a file for each.
func manyImages(n int, hashFor func(i int) string) (string, map[string]string) {
	content, images := "# Spec\n", map[string]string{}
	for i := range n {
		ref := fmt.Sprintf("images/%d.png", i)
		content += fmt.Sprintf("\n![%d](%s)\n", i, ref)
		images[ref] = hashFor(i)
	}
	return content, images
}

func TestCreateReviewImageEntryCap(t *testing.T) {
	e := newReviewEnv(t)
	hash := e.upload(t, 3)
	same := func(int) string { return hash }

	var out map[string]string
	content, images := manyImages(201, same)
	if c := e.call(t, "POST", "/api/reviews", imageBody(content, images), &out); c != 422 || out["error"] != "invalid review: more than 200 image entries" {
		t.Fatalf("201 entries: %d %v", c, out)
	}

	// At the cap, references that share one file all get it.
	var made, got model.Review
	content, images = manyImages(200, same)
	if c := e.call(t, "POST", "/api/reviews", imageBody(content, images), &made); c != 201 {
		t.Fatalf("200 entries: %d", c)
	}
	e.call(t, "GET", "/api/reviews/"+itoa(made.ID), nil, &got)
	if len(got.Images) != 200 {
		t.Fatalf("images: %d", len(got.Images))
	}
	for _, i := range got.Images {
		if i.SHA256 != hash || i.Width != 3 || i.Height != 2 || i.Mime != "image/png" || images[i.Ref] != hash {
			t.Fatalf("image: %+v", i)
		}
	}
}

func TestCreateReviewTooManyDifferentImages(t *testing.T) {
	e := newReviewEnv(t)
	content, images := manyImages(21, func(i int) string { return e.upload(t, i+1) })
	var out map[string]string
	want := "invalid review: the document has 21 different images, more than 20"
	if c := e.call(t, "POST", "/api/reviews", imageBody(content, images), &out); c != 422 || out["error"] != want {
		t.Fatalf("create: %d %v", c, out)
	}
	var all []model.Review
	if e.call(t, "GET", "/api/reviews", nil, &all); len(all) != 0 {
		t.Fatalf("a review was created: %+v", all)
	}
}

func TestReviseReviewImageByID(t *testing.T) {
	e := newReviewEnv(t)
	a, b := e.upload(t, 3), e.upload(t, 4)
	var v1, v2, again, got model.Review
	if c := e.call(t, "POST", "/api/reviews", imageBody(imageSpec, map[string]string{"images/list.png": a}), &v1); c != 201 {
		t.Fatalf("create: %d", c)
	}
	revision := imageBody(imageSpec, map[string]string{"images/list.png": b})
	revision["review_id"] = v1.ID
	if c := e.call(t, "POST", "/api/reviews", revision, &v2); c != 201 || v2.Version != 2 || v2.DiffSummary != "1 image changed" {
		t.Fatalf("revision: %d %+v", c, v2)
	}
	if c := e.call(t, "POST", "/api/reviews", revision, &again); c != 200 || again.ID != v2.ID {
		t.Fatalf("exact retry: %d %+v", c, again)
	}
	e.call(t, "GET", "/api/reviews/"+itoa(v2.ID), nil, &got)
	if len(got.Images) != 1 || got.Images[0].SHA256 != b {
		t.Fatalf("v2 images: %+v", got.Images)
	}
}
