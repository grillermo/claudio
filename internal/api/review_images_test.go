package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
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
