# Review Images, Phase 2 (Publishing) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `create_review` and `claudio review` check and upload a document's images, and a revision keeps them.

**Architecture:** `internal/reviewfile`, which the proxy and the CLI already share, finds the images with phase 1's `review.Images`, applies the file rules and uploads each distinct file before the review is posted. The proxy also carries images over when a `content` review is revised. The server and the runner list image addresses for agents that have a document's text but none of its files.

**Tech Stack:** Go 1.27, standard library, goldmark 1.8.8 (`util`, already a dependency). No new dependency.

**Spec:** `docs/superpowers/specs/2026-12-25-review-images-design.md`: phase 2 of section 10, with sections 3, 4 (upload), 5 and the matching tests of section 9.

## Global Constraints

- **Phase 1 first.** Execute `docs/superpowers/plans/2026-12-25-review-images-1.md` before this plan, and deploy its server before this one merges. Check: `go doc ./internal/review Images` and `go doc ./internal/model ReviewImage` must both print a declaration.
- Formats: PNG and JPEG only, with the extension `.png`, `.jpg` or `.jpeg` and PNG or JPEG content. The extension and the content need not name the same one of the two.
- 5 MiB and 25 megapixels per image, 20 different files per document. Use `review.MaxImageBytes`, `review.MaxImages` and `review.CheckImage`; do not repeat the numbers.
- A file must resolve, after symlinks, inside the session's directory or `~/c`.
- Every image is checked before anything is uploaded. One bad image means no upload and no review.
- The key in `images` is `review.Image.Ref` exactly as is. Decode it only to find the file.
- A missing image is reused from the previous version only for a `content` revision of a `content` review.
- A document without images makes the same requests as today.
- Not in this plan: the page, viewer and image comments (phase 3, `internal/api/reviewui`); the `create_review` description and the guide (phase 4); `agents-configs` (phase 5). Task 4 does add one sentence to the `get_review` description.
- The code and diffs below were built and tested on top of phase 1's planned code. If a hunk does not apply because phase 1 came out slightly different, make the same change by hand.

## File Structure

| File | Responsibility |
|---|---|
| `internal/reviewfile/images.go` (new) | `ReadImages`: find, check, hash, reuse |
| `internal/reviewfile/upload.go` (new) | `Upload`: `PUT` with retry, the old-server error |
| `internal/reviewfile/imagelist.go` (new) | `ImageList`: markdown lines for agent prompts |
| `internal/reviewfile/reviewfile.go` | `Doc.Dir`; the root rule shared with images |
| `internal/proxy/{review,client}.go` | `create_review` uploads and reuses; `get_review` full URLs |
| `cmd/claudio/main.go` | `claudio review` uploads |
| `internal/api/{review_prompt,review_decide}.go` | revision prompt |
| `internal/runner/{orchestrator,client}.go` | image list for approved `content` documents |

## Contract for later plans

**`internal/reviewfile`**

- `func ReadImages(cwd, dir, home, content string, previous func() (map[string]string, error)) (ImageSet, error)`
- `type ImageSet struct { Refs map[string]string; Files []ImageFile; Warnings []string }`
- `type ImageFile struct { Ref, SHA256 string; Data []byte }`
- `func Upload(ctx context.Context, hc *http.Client, baseURL string, files []ImageFile, maxBackoff time.Duration) error`
- `var ErrNoImageStore`: `this claudio-server cannot store images yet; update it`
- `func ImageList(images []model.ReviewImage) string`: one ``- `ref`: url (WxH)`` line each
- `Doc.Dir`: the resolved folder of the document

**What a writer sees** (phase 4 documents this)

```
2 images cannot be used, so the review was not created:
- line 14: images/list.png: no such file (looked in docs/superpowers/specs/images/list.png)
- line 22: images/flow.svg: SVG is not accepted; convert it: rsvg-convert -w 1200 -o flow.png flow.svg
```

- Other reasons: `resolves to PATH, outside this session's directory and ~/c`, `not a regular file`, `image is empty`, `image is over 5 MiB`, `not a PNG or JPEG image`, `image is WxH, over 25 megapixels`, `extension must be .png, .jpg or .jpeg`, and for WebP, GIF and HEIC `WEBP is not accepted; convert it: magick 'a.webp' a.png`.
- `the document has N different images, more than 20, so the review was not created`
- Web images publish with `line N: URL is not downloaded; the review shows a link instead`: in the `create_review` message after `Warning:`, and on `claudio review`'s stderr as `warning: …`.

**What an agent receives**

- `get_review`: `review.images` = `[{ref, sha256, mime, width, height, url}]`, `url` absolute.
- Revision prompt of a document with images: an instruction to keep the picked image and drop the rejected ones. For a `content` review also a `## Images` list, and leave to write new image files that are deleted after upload (the spec's "Do not touch any file" would otherwise make a redrawn mockup impossible).
- Orchestrator prompt for an approved `content` document: `## Images of the Approved Document` with the same list.

---

## Task 1: Find and check images

One function turns a document into what a publish needs, so the proxy and the CLI cannot disagree. `review.Images` reads the document with the page's parser. A repeated reference is checked once, and two references to the same bytes upload once. `previous` is called only when a file is missing, so an ordinary publish reads nothing from the server.

**Files:**
- Modify: `internal/reviewfile/reviewfile.go`
- Create: `internal/reviewfile/images.go`
- Create: `internal/reviewfile/images_test.go`

**Interfaces:**
- Consumes: `review.Images`, `review.Ref*`, `review.Max*`, `review.CheckImage` (phase 1); `write` (existing test helper).
- Produces: `ReadImages`, `ImageSet`, `ImageFile`, `Doc.Dir`; internal `allowed`, `shownPath`.

- [ ] **Step 1: Write the failing tests**

Create `internal/reviewfile/images_test.go`:

`````go
package reviewfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/review"
)

func pngFile(t *testing.T, width int) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:]), b.Bytes()
}

// imageDir is a session directory holding docs/a.md's folder.
func imageDir(t *testing.T) (cwd, dir string) {
	t.Helper()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return cwd, filepath.Join(cwd, "docs")
}

func TestReadImages(t *testing.T) {
	cwd, dir := imageDir(t)
	a, aData := pngFile(t, 3)
	b, bData := pngFile(t, 4)
	write(t, filepath.Join(dir, "images", "a.png"), string(aData))
	write(t, filepath.Join(dir, "images", "copy.PNG"), string(aData))
	write(t, filepath.Join(dir, "images", "my list.png"), string(bData))
	write(t, filepath.Join(dir, "100%.png"), string(bData))
	write(t, filepath.Join(cwd, "abs.jpg"), string(bData)) // a PNG named .jpg: both are accepted
	content := strings.Join([]string{
		"![one](images/a.png) ![again](images/a.png) ![same](images/copy.PNG)",
		"![enc](images/my%20list.png) ![angle](<images/my list.png>) ![pct](100%.png)",
		"![abs](" + filepath.ToSlash(filepath.Join(cwd, "abs.jpg")) + ")",
		"![web](https://x.test/w.png) ![d](data:image/png;base64,AAAA)",
		"```",
		"![code](missing.png)",
		"```",
	}, "\n")
	set, err := ReadImages(cwd, dir, "", content, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"images/a.png": a, "images/copy.PNG": a, "images/my%20list.png": b, "images/my list.png": b,
		"100%.png": b, filepath.ToSlash(filepath.Join(cwd, "abs.jpg")): b,
	}
	if fmt.Sprint(set.Refs) != fmt.Sprint(want) {
		t.Fatalf("refs:\n got %v\nwant %v", set.Refs, want)
	}
	if len(set.Files) != 2 || set.Files[0].SHA256 != a || set.Files[0].Ref != "images/a.png" || set.Files[1].SHA256 != b {
		t.Fatalf("each file goes once: %d files", len(set.Files))
	}
	if len(set.Warnings) != 1 || set.Warnings[0] != "line 4: https://x.test/w.png is not downloaded; the review shows a link instead" {
		t.Fatalf("warnings: %q", set.Warnings)
	}
	if set, err := ReadImages(cwd, dir, "", "no images", nil); err != nil || set.Refs != nil || set.Files != nil {
		t.Fatalf("a document without images adds nothing: %+v %v", set, err)
	}
}

func TestReadImagesRules(t *testing.T) {
	cwd, dir := imageDir(t)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, data := pngFile(t, 3)
	big := bytes.Clone(data) // a header that claims 6000x5000
	copy(big[16:24], []byte{0, 0, 0x17, 0x70, 0, 0, 0x13, 0x88})
	binary.BigEndian.PutUint32(big[29:33], crc32.ChecksumIEEE(big[12:29]))
	write(t, filepath.Join(outside, "secret.png"), string(data))
	write(t, filepath.Join(dir, "empty.png"), "")
	write(t, filepath.Join(dir, "text.png"), "<svg></svg>")
	write(t, filepath.Join(dir, "heavy.png"), strings.Repeat("a", review.MaxImageBytes+1))
	write(t, filepath.Join(dir, "huge.png"), string(big))
	for _, name := range []string{"flow.svg", "a.webp", "a.gif", "a.heic", "a.bmp"} {
		write(t, filepath.Join(dir, name), string(data))
	}
	if err := os.Symlink(filepath.Join(outside, "secret.png"), filepath.Join(dir, "link.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "folder.png"), 0o755); err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]string{
		"nope.png":   "no such file (looked in docs/nope.png)",
		"link.png":   "resolves to " + filepath.Join(outside, "secret.png") + ", outside this session's directory and ~/c",
		"folder.png": "not a regular file",
		"empty.png":  "image is empty",
		"text.png":   "not a PNG or JPEG image",
		"heavy.png":  "image is over 5 MiB",
		"huge.png":   "image is 6000x5000, over 25 megapixels",
		"flow.svg":   "SVG is not accepted; convert it: rsvg-convert -w 1200 -o flow.png flow.svg",
		"a.webp":     "WEBP is not accepted; convert it: magick 'a.webp' a.png",
		"a.gif":      "GIF is not accepted; convert it: magick 'a.gif[0]' a.png",
		"a.heic":     "HEIC is not accepted; convert it: magick 'a.heic' a.png",
		"a.bmp":      "extension must be .png, .jpg or .jpeg",
	} {
		_, err := ReadImages(cwd, dir, "", "![x]("+ref+")", nil)
		full := "1 image cannot be used, so the review was not created:\n- line 1: " + ref + ": " + want
		if err == nil || err.Error() != full {
			t.Errorf("%s:\n got %v\nwant %s", ref, err, full)
		}
	}
	// Every problem at once, each with its line.
	_, err = ReadImages(cwd, dir, "", "![a](nope.png)\n\n![b](empty.png) ![a](nope.png)", nil)
	want := "2 images cannot be used, so the review was not created:\n" +
		"- line 1: nope.png: no such file (looked in docs/nope.png)\n- line 3: empty.png: image is empty"
	if err == nil || err.Error() != want {
		t.Errorf("got %v\nwant %s", err, want)
	}
}

func TestReadImagesUnderHomeC(t *testing.T) {
	cwd, dir := imageDir(t)
	home := t.TempDir()
	_, data := pngFile(t, 3)
	path := filepath.Join(home, "c", "other", "a.png")
	write(t, path, string(data))
	if set, err := ReadImages(cwd, dir, home, "![a]("+filepath.ToSlash(path)+")", nil); err != nil || len(set.Files) != 1 {
		t.Fatalf("a file under ~/c is allowed: %v", err)
	}
}

func TestReadImagesCount(t *testing.T) {
	cwd, dir := imageDir(t)
	var content strings.Builder
	for i := 1; i <= 21; i++ {
		_, data := pngFile(t, i)
		write(t, filepath.Join(dir, fmt.Sprintf("%d.png", i)), string(data))
		fmt.Fprintf(&content, "![x](%d.png)\n", i)
	}
	_, err := ReadImages(cwd, dir, "", content.String(), nil)
	if err == nil || err.Error() != "the document has 21 different images, more than 20, so the review was not created" {
		t.Fatalf("err = %v", err)
	}
}

func TestReadImagesReusesThePreviousVersion(t *testing.T) {
	cwd, dir := imageDir(t)
	a, data := pngFile(t, 3)
	write(t, filepath.Join(dir, "here.png"), string(data))
	old := strings.Repeat("1", 64)
	calls := 0
	previous := func() (map[string]string, error) {
		calls++
		return map[string]string{"gone.png": old, "also.png": old, "here.png": old}, nil
	}
	set, err := ReadImages(cwd, dir, "", "![](gone.png) ![](also.png) ![](here.png)", previous)
	if err != nil {
		t.Fatal(err)
	}
	// A file that is there wins over the previous image, and only it is uploaded.
	if set.Refs["gone.png"] != old || set.Refs["also.png"] != old || set.Refs["here.png"] != a || len(set.Files) != 1 || calls != 1 {
		t.Fatalf("set %+v, %d calls", set.Refs, calls)
	}
	if _, err := ReadImages(cwd, dir, "", "![](here.png)", previous); err != nil || calls != 1 {
		t.Fatalf("nothing is missing, so nothing is read: %d calls, %v", calls, err)
	}
	if _, err := ReadImages(cwd, dir, "", "![](new.png)", previous); err == nil || !strings.Contains(err.Error(), "new.png: no such file") {
		t.Fatalf("a reference the previous version lacks: %v", err)
	}
	down := func() (map[string]string, error) { return nil, errors.New("server down") }
	if _, err := ReadImages(cwd, dir, "", "![](gone.png)", down); err == nil || err.Error() != "read the previous version's images: server down" {
		t.Fatalf("err = %v", err)
	}
}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/reviewfile`
Expected: FAIL, `undefined: ReadImages`.

- [ ] **Step 3: Implement**

Modify `internal/reviewfile/reviewfile.go`:

`````diff
--- i/internal/reviewfile/reviewfile.go
+++ w/internal/reviewfile/reviewfile.go
@@ -21,6 +21,7 @@ type Doc struct {
 	Path    string // relative to cwd when the file is inside it, else the resolved absolute path
 	Content string
 	Title   string
+	Dir     string // the resolved folder of the file, where its image references start
 }
 
 // Read applies the path rules to path (relative to cwd or absolute) and returns the file.
@@ -39,17 +40,7 @@ func Read(cwd, path, home string) (Doc, error) {
 		return Doc{}, fmt.Errorf("cannot read %s: %w", path, err)
 	}
 	cwdReal := evalOrEmpty(cwd)
-	roots := []string{cwdReal}
-	if home != "" {
-		roots = append(roots, evalOrEmpty(filepath.Join(home, "c")))
-	}
-	inside := false
-	for _, r := range roots {
-		if _, ok := within(r, real); ok {
-			inside = true
-		}
-	}
-	if !inside {
+	if !allowed(cwd, home, real) {
 		return Doc{}, fmt.Errorf("%s resolves to %s, outside this session's directory and ~/c", path, real)
 	}
 	if !allowedExt[strings.ToLower(filepath.Ext(real))] {
@@ -72,11 +63,29 @@ func Read(cwd, path, home string) (Doc, error) {
 	if err := CheckContent(string(data)); err != nil {
 		return Doc{}, fmt.Errorf("%s: %w", path, err)
 	}
-	shown := real
-	if rel, ok := within(cwdReal, real); ok {
-		shown = rel
+	return Doc{Path: shownPath(cwdReal, real), Content: string(data), Title: TitleOf(string(data), real), Dir: filepath.Dir(real)}, nil
+}
+
+// allowed reports whether real, a resolved path, lies under the session's directory or ~/c.
+func allowed(cwd, home, real string) bool {
+	roots := []string{evalOrEmpty(cwd)}
+	if home != "" {
+		roots = append(roots, evalOrEmpty(filepath.Join(home, "c")))
 	}
-	return Doc{Path: filepath.ToSlash(shown), Content: string(data), Title: TitleOf(string(data), real)}, nil
+	for _, r := range roots {
+		if _, ok := within(r, real); ok {
+			return true
+		}
+	}
+	return false
+}
+
+// shownPath is p relative to cwdReal when it is inside it, else p, with forward slashes.
+func shownPath(cwdReal, p string) string {
+	if rel, ok := within(cwdReal, p); ok {
+		p = rel
+	}
+	return filepath.ToSlash(p)
 }
 
 // CheckContent enforces the limits that apply to content whether it came from a file or not.
`````

Create `internal/reviewfile/images.go`:

`````go
package reviewfile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"claudio/internal/review"

	"github.com/yuin/goldmark/util"
)

// ImageFile is one file to send to the server before the document that references it.
type ImageFile struct {
	Ref    string // the first reference that names it, for error messages
	SHA256 string
	Data   []byte
}

// ImageSet is what a document's images add to a publish.
type ImageSet struct {
	Refs     map[string]string // reference as written -> SHA-256: the request's "images"; nil when none
	Files    []ImageFile       // the different files to upload
	Warnings []string          // for the agent; they do not stop the publish
}

var errImageSize = fmt.Errorf("image is over %d MiB", review.MaxImageBytes>>20)

// ReadImages finds the images of content, checks every local file and returns what to upload.
// A relative reference starts at dir; cwd and home bound where a file may be, as for the
// document. previous, when not nil, gives the earlier version's references and hashes: a
// reference whose file is missing keeps that image. It is called only when a file is missing.
// Every image that cannot be used is listed in one error.
func ReadImages(cwd, dir, home, content string, previous func() (map[string]string, error)) (ImageSet, error) {
	var set ImageSet
	var problems []string
	var earlier map[string]string
	cwdReal := evalOrEmpty(cwd)
	seen, files := map[string]bool{}, map[string]bool{}
	link := func(ref, hash string) {
		if set.Refs == nil {
			set.Refs = map[string]string{}
		}
		set.Refs[ref] = hash
		files[hash] = true
	}
	for _, img := range review.Images(content) {
		if seen[img.Ref] {
			continue
		}
		seen[img.Ref] = true
		switch img.Kind {
		case review.RefWeb:
			set.Warnings = append(set.Warnings, fmt.Sprintf("line %d: %s is not downloaded; the review shows a link instead", img.Line, img.Ref))
		case review.RefLocal:
			path := imagePath(dir, img.Ref)
			data, err := readImage(cwd, home, path)
			if errors.Is(err, fs.ErrNotExist) {
				if previous != nil {
					if earlier == nil {
						m, err := previous()
						if err != nil {
							return ImageSet{}, fmt.Errorf("read the previous version's images: %w", err)
						}
						earlier = m
					}
					if hash, ok := earlier[img.Ref]; ok {
						link(img.Ref, hash)
						continue
					}
				}
				err = fmt.Errorf("no such file (looked in %s)", shownPath(cwdReal, path))
			}
			if err != nil {
				problems = append(problems, fmt.Sprintf("- line %d: %s: %v", img.Line, img.Ref, err))
				continue
			}
			sum := sha256.Sum256(data)
			hash := hex.EncodeToString(sum[:])
			if !files[hash] {
				set.Files = append(set.Files, ImageFile{Ref: img.Ref, SHA256: hash, Data: data})
			}
			link(img.Ref, hash)
		}
	}
	switch n := len(problems); {
	case n == 1:
		return ImageSet{}, fmt.Errorf("1 image cannot be used, so the review was not created:\n%s", problems[0])
	case n > 1:
		return ImageSet{}, fmt.Errorf("%d images cannot be used, so the review was not created:\n%s", n, strings.Join(problems, "\n"))
	case len(files) > review.MaxImages:
		return ImageSet{}, fmt.Errorf("the document has %d different images, more than %d, so the review was not created", len(files), review.MaxImages)
	}
	return set, nil
}

// imagePath is the file a reference names: escapes, entities and percent escapes decoded, a
// relative one joined to dir.
func imagePath(dir, ref string) string {
	p := string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations([]byte(ref)))))
	if decoded, err := url.PathUnescape(p); err == nil {
		p = decoded // a lone % is part of the name
	}
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p
}

// readImage applies the image rules to the file at path and returns its bytes. A missing file
// is fs.ErrNotExist.
func readImage(cwd, home, path string) ([]byte, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if !allowed(cwd, home, real) {
		return nil, fmt.Errorf("resolves to %s, outside this session's directory and ~/c", real)
	}
	info, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	base := filepath.Base(real)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg":
	case ".svg":
		return nil, fmt.Errorf("SVG is not accepted; convert it: rsvg-convert -w 1200 -o %s.png %s", stem, base)
	case ".webp", ".gif", ".heic", ".heif":
		frame := base
		if strings.EqualFold(ext, ".gif") {
			frame += "[0]" // the first frame
		}
		return nil, fmt.Errorf("%s is not accepted; convert it: magick '%s' %s.png", strings.ToUpper(ext[1:]), frame, stem)
	default:
		return nil, errors.New("extension must be .png, .jpg or .jpeg")
	}
	if info.Size() > review.MaxImageBytes {
		return nil, errImageSize
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return nil, err
	}
	if _, _, _, err := review.CheckImage(data); err != nil {
		return nil, err
	}
	return data, nil
}
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/reviewfile/images_test.go internal/reviewfile/reviewfile.go internal/reviewfile/images.go; go test ./internal/reviewfile`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/reviewfile/images_test.go internal/reviewfile/reviewfile.go internal/reviewfile/images.go
git commit -m "reviewfile: find and check a document's images" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 2: Upload

Uploading is harmless to repeat, so each file is retried alone on a network error or a 5xx answer. A 404 means the server has no such route, that is, it is older than phase 1.

**Files:**
- Create: `internal/reviewfile/upload.go`
- Create: `internal/reviewfile/upload_test.go`

**Interfaces:**
- Consumes: `ImageFile` (Task 1); `PUT /api/review-images/{sha256}` (phase 1).
- Produces: `Upload`, `ErrNoImageStore`.

- [ ] **Step 1: Write the failing tests**

Create `internal/reviewfile/upload_test.go`:

`````go
package reviewfile

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// uploadServer answers each PUT with the next code, the last one for the rest.
func uploadServer(t *testing.T, codes ...int) (*httptest.Server, *[]string) {
	t.Helper()
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(body))
		code := codes[min(len(got), len(codes))-1]
		w.WriteHeader(code)
		if code >= 400 {
			io.WriteString(w, `{"error":"no"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

var twoFiles = []ImageFile{{Ref: "a.png", SHA256: "aa", Data: []byte("A")}, {Ref: "b.png", SHA256: "bb", Data: []byte("B")}}

func TestUpload(t *testing.T) {
	up := func(ctx context.Context, srv *httptest.Server) error {
		return Upload(ctx, srv.Client(), srv.URL+"/", twoFiles, time.Millisecond)
	}
	// A 5xx is retried for that file alone.
	srv, got := uploadServer(t, 200, 502, 200)
	if err := up(context.Background(), srv); err != nil {
		t.Fatal(err)
	}
	want := []string{"PUT /api/review-images/aa A", "PUT /api/review-images/bb B", "PUT /api/review-images/bb B"}
	if !slices.Equal(*got, want) {
		t.Fatalf("requests %v", *got)
	}

	srv, got = uploadServer(t, 404)
	if err := up(context.Background(), srv); !errors.Is(err, ErrNoImageStore) || len(*got) != 1 {
		t.Fatalf("old server: %v %v", err, *got)
	}
	srv, got = uploadServer(t, 422)
	if err := up(context.Background(), srv); err == nil || err.Error() != `upload a.png: 422 {"error":"no"}` || len(*got) != 1 {
		t.Fatalf("a refusal is not retried: %v %v", err, *got)
	}
	srv, _ = uploadServer(t, 500)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := up(ctx, srv); !errors.Is(err, context.DeadlineExceeded) || !strings.HasPrefix(err.Error(), "upload a.png: ") {
		t.Fatalf("server down: %v", err)
	}
}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/reviewfile`
Expected: FAIL, `undefined: Upload`.

- [ ] **Step 3: Implement**

Create `internal/reviewfile/upload.go`:

`````go
package reviewfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ErrNoImageStore is a claudio-server from before images: it has no upload route.
var ErrNoImageStore = errors.New("this claudio-server cannot store images yet; update it")

// Upload sends each file with PUT /api/review-images/{sha256}, which is harmless to repeat.
// A file whose upload fails with a network error or a 5xx answer is sent again, after a delay
// that doubles up to maxBackoff, until ctx ends.
func Upload(ctx context.Context, hc *http.Client, baseURL string, files []ImageFile, maxBackoff time.Duration) error {
	for _, f := range files {
		backoff := min(time.Second, maxBackoff)
		for {
			retry, err := putImage(ctx, hc, baseURL, f)
			if err == nil {
				break
			}
			if errors.Is(err, ErrNoImageStore) {
				return err
			}
			if !retry {
				return fmt.Errorf("upload %s: %w", f.Ref, err)
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("upload %s: %w (last error: %v)", f.Ref, ctx.Err(), err)
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, maxBackoff)
		}
	}
	return nil
}

// putImage makes one attempt; retry says that another one could succeed.
func putImage(ctx context.Context, hc *http.Client, baseURL string, f ImageFile) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut,
		strings.TrimRight(baseURL, "/")+"/api/review-images/"+f.SHA256, bytes.NewReader(f.Data))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := hc.Do(req)
	if err != nil {
		return true, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return true, err
	}
	switch {
	case resp.StatusCode/100 == 2:
		return false, nil
	case resp.StatusCode == http.StatusNotFound:
		return false, ErrNoImageStore
	}
	return resp.StatusCode >= 500, fmt.Errorf("%d %s", resp.StatusCode, strings.TrimSpace(string(body)))
}
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/reviewfile/upload_test.go internal/reviewfile/upload.go; go test ./internal/reviewfile`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/reviewfile/upload_test.go internal/reviewfile/upload.go
git commit -m "reviewfile: upload a document's images" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 3: create_review publishes images

Order: read and check every image, upload, then post. A relative reference starts at the document's folder, or at the session's directory for `content`. The previous version is read only for a `content` revision with a missing file, and lends images only if it has no `path`: for a file, a missing image was not committed and must fail. `once` keeps sending JSON; uploads go through `Upload`.

**Files:**
- Modify: `internal/proxy/review.go`
- Modify: `internal/proxy/client.go`
- Modify: `internal/proxy/review_test.go`
- Create: `internal/proxy/review_images_test.go`

**Interfaces:**
- Consumes: `ReadImages`, `Upload` (Tasks 1 and 2); `model.ImageHashes`, `PostReviewRequest.Images`, `Review.Images` (phase 1).
- Produces: `(*Client).maxBackoff`, `serverDown`; `reviewServer.putCode` in the test fake.

- [ ] **Step 1: Write the failing tests**

Modify `internal/proxy/review_test.go`:

`````diff
--- i/internal/proxy/review_test.go
+++ w/internal/proxy/review_test.go
@@ -25,6 +25,7 @@ type reviewServer struct {
 	answer  func(model.PostReviewRequest) (int, any)
 	getBody model.Review
 	getCode int
+	putCode int // for image uploads
 	srv     *httptest.Server
 }
 
@@ -37,7 +38,7 @@ type reviewHarness struct {
 
 func newReviewHarness(t *testing.T) *reviewHarness {
 	t.Helper()
-	rs := &reviewServer{getCode: 200}
+	rs := &reviewServer{getCode: 200, putCode: 200}
 	rs.answer = func(req model.PostReviewRequest) (int, any) {
 		return 201, model.Review{ID: 42, Version: 1, Status: model.ReviewStatusOpen, App: req.App, Title: req.Title, URL: "/r/42"}
 	}
@@ -47,6 +48,8 @@ func newReviewHarness(t *testing.T) *reviewHarness {
 		rs.paths = append(rs.paths, r.Method+" "+r.URL.Path)
 		w.Header().Set("Content-Type", "application/json")
 		switch {
+		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/review-images/"):
+			w.WriteHeader(rs.putCode)
 		case r.Method == "POST" && r.URL.Path == "/api/reviews":
 			var req model.PostReviewRequest
 			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
`````

Create `internal/proxy/review_images_test.go`:

`````go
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
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/proxy`
Expected: FAIL, five tests, for example `requests [POST /api/reviews]` where an upload is expected.

- [ ] **Step 3: Implement**

Modify `internal/proxy/review.go`:

`````diff
--- i/internal/proxy/review.go
+++ w/internal/proxy/review.go
@@ -88,12 +88,13 @@ func createReview(ctx context.Context, c *Client, in CreateReviewInput) (CreateR
 		req.TaskID = &id
 	}
 
+	dir := c.Session.Cwd // where a relative image reference starts
 	if hasPath {
 		doc, err := reviewfile.Read(c.Session.Cwd, in.Path, c.home())
 		if err != nil {
 			return CreateReviewOutput{}, err
 		}
-		req.Path, req.Content = doc.Path, doc.Content
+		req.Path, req.Content, dir = doc.Path, doc.Content, doc.Dir
 		if req.Title == "" && in.ReviewID == 0 {
 			req.Title = doc.Title
 		}
@@ -109,12 +110,28 @@ func createReview(ctx context.Context, c *Client, in CreateReviewInput) (CreateR
 
 	ctx, cancel := context.WithTimeout(ctx, createReviewTimeout)
 	defer cancel()
+	// A revision of a content review may run where its images are gone: those it repeats are kept.
+	var previous func() (map[string]string, error)
+	if hasContent && in.ReviewID > 0 {
+		previous = func() (map[string]string, error) {
+			rv, err := c.GetReview(ctx, in.ReviewID)
+			if err != nil || rv.Path != "" { // a file's missing image was not committed
+				return map[string]string{}, err
+			}
+			return model.ImageHashes(rv.Images), nil
+		}
+	}
+	images, err := reviewfile.ReadImages(c.Session.Cwd, dir, c.home(), req.Content, previous)
+	if err != nil {
+		return CreateReviewOutput{}, serverDown(err)
+	}
+	req.Images = images.Refs
+	if err := reviewfile.Upload(ctx, c.HTTP, c.BaseURL, images.Files, c.maxBackoff()); err != nil {
+		return CreateReviewOutput{}, serverDown(err)
+	}
 	rv, err := c.CreateReview(ctx, req)
 	if err != nil {
-		if errors.Is(err, context.DeadlineExceeded) {
-			return CreateReviewOutput{}, fmt.Errorf("claudio-server did not accept the review (%w); if it stays down, fall back to the Plannotator flow", err)
-		}
-		return CreateReviewOutput{}, err
+		return CreateReviewOutput{}, serverDown(err)
 	}
 	url := reviewfile.AbsURL(c.BaseURL, rv.URL)
 	msg := fmt.Sprintf("Review #%d (v%d) is open at %s. The user is notified on their phone. Do not wait for the decision: print this URL and finish your turn", rv.ID, rv.Version, url)
@@ -125,12 +142,23 @@ func createReview(ctx context.Context, c *Client, in CreateReviewInput) (CreateR
 	if rv.Version > 1 {
 		msg += " The previous version is superseded."
 	}
+	if len(images.Warnings) > 0 {
+		msg += " Warning: " + strings.Join(images.Warnings, "; ") + "."
+	}
 	if rv.UndeliveredFeedback != "" {
 		msg += " The user had already commented on or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\n" + rv.UndeliveredFeedback
 	}
 	return CreateReviewOutput{ReviewID: rv.ID, Version: rv.Version, URL: url, Status: rv.Status, Message: msg}, nil
 }
 
+// serverDown names the fallback when err means the server did not answer in time.
+func serverDown(err error) error {
+	if errors.Is(err, context.DeadlineExceeded) {
+		return fmt.Errorf("claudio-server did not accept the review (%w); if it stays down, fall back to the Plannotator flow", err)
+	}
+	return err
+}
+
 // GetReviewInput is the get_review argument.
 type GetReviewInput struct {
 	ReviewID       int64 `json:"review_id" jsonschema:"id returned by create_review"`
`````

Modify `internal/proxy/client.go`:

`````diff
--- i/internal/proxy/client.go
+++ w/internal/proxy/client.go
@@ -43,10 +43,7 @@ func (c *Client) do(ctx context.Context, method, path string, body, out any, okC
 	if body != nil {
 		payload, _ = json.Marshal(body)
 	}
-	maxBackoff := c.MaxBackoff
-	if maxBackoff <= 0 {
-		maxBackoff = 30 * time.Second
-	}
+	maxBackoff := c.maxBackoff()
 	backoff := min(time.Second, maxBackoff)
 	for {
 		code, err := c.once(ctx, method, path, payload, out, okCodes)
@@ -62,6 +59,13 @@ func (c *Client) do(ctx context.Context, method, path string, body, out any, okC
 	}
 }
 
+func (c *Client) maxBackoff() time.Duration {
+	if c.MaxBackoff > 0 {
+		return c.MaxBackoff
+	}
+	return 30 * time.Second
+}
+
 func (c *Client) once(ctx context.Context, method, path string, payload []byte, out any, okCodes []int) (int, error) {
 	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(payload))
 	if err != nil {
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/proxy/review_test.go internal/proxy/review_images_test.go internal/proxy/review.go internal/proxy/client.go; go test ./internal/proxy`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/proxy/review_test.go internal/proxy/review_images_test.go internal/proxy/review.go internal/proxy/client.go
git commit -m "proxy: create_review uploads images and keeps them for content revisions" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 4: get_review returns full image addresses

`model.Review` already carries `images`, so the tool's output has them; only a relative address (a server without `CLAUDIO_PUBLIC_URL`) needs the base URL. The end-to-end test runs the real server: publish, delete the file, revise, read back.

**Files:**
- Modify: `internal/proxy/review.go`
- Modify: `internal/proxy/review_images_test.go`
- Create: `internal/proxy/review_images_e2e_test.go`

**Interfaces:**
- Consumes: Task 3; `Review.Images` (phase 1).
- Produces: absolute `review.images[].url`.

- [ ] **Step 1: Write the failing tests**

Modify `internal/proxy/review_images_test.go`:

`````diff
--- i/internal/proxy/review_images_test.go
+++ w/internal/proxy/review_images_test.go
@@ -109,3 +109,19 @@ func TestContentRevisionReusesImages(t *testing.T) {
 		t.Fatal("a file review's missing image is an error")
 	}
 }
+
+func TestGetReviewImagesHaveFullURLs(t *testing.T) {
+	h := newReviewHarness(t)
+	h.getBody = model.Review{ID: 5, Images: []model.ReviewImage{
+		{Ref: "a.png", SHA256: "aa", Width: 3, Height: 2, URL: "/api/review-images/aa"},
+		{Ref: "b.png", SHA256: "bb", URL: "https://c.test/api/review-images/bb"},
+	}}
+	var out GetReviewOutput
+	if failed, text := h.call(t, "get_review", map[string]any{"review_id": 5}, &out); failed {
+		t.Fatal(text)
+	}
+	got := out.Review.Images
+	if len(got) != 2 || got[0].URL != h.srv.URL+"/api/review-images/aa" || got[0].Width != 3 || got[1].URL != "https://c.test/api/review-images/bb" {
+		t.Fatalf("images %+v", got)
+	}
+}
`````

Create `internal/proxy/review_images_e2e_test.go`:

`````go
package proxy

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"claudio/internal/api"
	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

// Against the real server: a document with an image is published, and a revision made where
// the file is gone keeps it.
func TestImagesSurviveARevision(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&api.Server{Store: st, Hub: hub.New()}).Handler())
	t.Cleanup(srv.Close)
	cwd := filepath.Join(t.TempDir(), "c", "claudio")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	hash, data := pngData(t, 3)
	if err := os.WriteFile(filepath.Join(cwd, "a.png"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), Home: t.TempDir(), Session: model.Session{ID: "s", Machine: "pc", Cwd: cwd}}
	ctx := context.Background()
	v1, err := createReview(ctx, c, CreateReviewInput{Content: "# Look\n\n![a](a.png)\n", Summary: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(cwd, "a.png")); err != nil {
		t.Fatal(err)
	}
	v2, err := createReview(ctx, c, CreateReviewInput{ReviewID: v1.ReviewID, Content: "# Look again\n\n![a](a.png)\n", ChangeSummary: "c"})
	if err != nil || v2.Version != 2 {
		t.Fatalf("v2: %+v %v", v2, err)
	}
	got, err := getReview(ctx, c, GetReviewInput{ReviewID: v2.ReviewID})
	if err != nil || len(got.Review.Images) != 1 || got.Review.Images[0].SHA256 != hash ||
		got.Review.Images[0].URL != srv.URL+"/api/review-images/"+hash {
		t.Fatalf("%+v %v", got.Review.Images, err)
	}
}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/proxy`
Expected: FAIL, `TestGetReviewImagesHaveFullURLs` and `TestImagesSurviveARevision` report `URL:/api/review-images/…`.

- [ ] **Step 3: Implement**

Modify `internal/proxy/review.go`:

`````diff
--- i/internal/proxy/review.go
+++ w/internal/proxy/review.go
@@ -171,7 +171,7 @@ type GetReviewOutput struct {
 	Feedback string       `json:"feedback"`
 }
 
-const getReviewDescription = `Read the state of a review made with create_review: its status (open, revising, decided, superseded), the user's decision and note, its annotations, its answers (option indexes per question block), and "feedback", the same markdown the revision task is given (the answers spelled out, then comments and deletions in document order, with line numbers and quotes). Use it to find out what the user decided after a resume, or to read the annotations of a review you are revising. Pass include_content to also get the text of the document, exactly as the user reviewed it, for when its file is missing or may have changed. It returns at once and never waits for the user.`
+const getReviewDescription = `Read the state of a review made with create_review: its status (open, revising, decided, superseded), the user's decision and note, its annotations, its answers (option indexes per question block), and "feedback", the same markdown the revision task is given (the answers spelled out, then comments and deletions in document order, with line numbers and quotes). Use it to find out what the user decided after a resume, or to read the annotations of a review you are revising. Pass include_content to also get the text of the document, exactly as the user reviewed it, for when its file is missing or may have changed. "review.images" lists the document's images (reference, URL, width, height): download a URL to look at one. It returns at once and never waits for the user.`
 
 func registerGetReview(s *mcp.Server, c *Client) {
 	mcp.AddTool(s, &mcp.Tool{Name: "get_review", Description: getReviewDescription},
@@ -198,6 +198,9 @@ func getReview(ctx context.Context, c *Client, in GetReviewInput) (GetReviewOutp
 		rv.Content = ""
 	}
 	rv.URL = reviewfile.AbsURL(c.BaseURL, rv.URL)
+	for i := range rv.Images {
+		rv.Images[i].URL = reviewfile.AbsURL(c.BaseURL, rv.Images[i].URL)
+	}
 
 	sorted := append([]model.ReviewAnnotation(nil), rv.Annotations...)
 	sort.SliceStable(sorted, func(i, j int) bool {
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/proxy/review_images_test.go internal/proxy/review_images_e2e_test.go internal/proxy/review.go; go test ./internal/proxy`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/proxy/review_images_test.go internal/proxy/review_images_e2e_test.go internal/proxy/review.go
git commit -m "proxy: get_review gives full image addresses" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 5: claudio review publishes images

The CLI reads files only, so it passes no `previous`. Uploads get their own two-minute limit, because the CLI's 15-second client timeout is too short for 5 MiB over a slow link.

**Files:**
- Modify: `cmd/claudio/main.go`
- Create: `cmd/claudio/review_images_test.go`

**Interfaces:**
- Consumes: `ReadImages`, `Upload`, `Doc.Dir`.
- Produces: `uploadBackoff`, `uploadTimeout` in `cmd/claudio`.

- [ ] **Step 1: Write the failing tests**

Create `cmd/claudio/review_images_test.go`:

`````go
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
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./cmd/claudio`
Expected: FAIL, `undefined: uploadBackoff`.

- [ ] **Step 3: Implement**

Modify `cmd/claudio/main.go`:

`````diff
--- i/cmd/claudio/main.go
+++ w/cmd/claudio/main.go
@@ -9,6 +9,7 @@ package main
 
 import (
 	"bytes"
+	"context"
 	"encoding/json"
 	"flag"
 	"fmt"
@@ -25,6 +26,12 @@ import (
 	"claudio/internal/serverurl"
 )
 
+// An image upload is retried for up to uploadTimeout, waiting at most uploadBackoff between
+// attempts; tests shorten the backoff.
+var uploadBackoff = 30 * time.Second
+
+const uploadTimeout = 2 * time.Minute
+
 // stdout and stderr are where review and notify print; tests swap them.
 var (
 	stdout io.Writer = os.Stdout
@@ -180,6 +187,10 @@ func runReview(baseURL string, client *http.Client, args []string, envTaskID str
 	if app == "" && *reviewID == 0 {
 		return fmt.Errorf("claudio review: %q is not inside an app folder (~/c/<app>)", cwd)
 	}
+	images, err := reviewfile.ReadImages(cwd, doc.Dir, home, doc.Content, nil)
+	if err != nil {
+		return fmt.Errorf("claudio review: %w", err)
+	}
 	machine := machineName()
 	req := model.PostReviewRequest{
 		ReviewID: *reviewID, Machine: machine, Cwd: cwd, App: app, Path: doc.Path, Summary: strings.TrimSpace(*summary),
@@ -193,6 +204,17 @@ func runReview(baseURL string, client *http.Client, args []string, envTaskID str
 	} else if id, err := strconv.ParseInt(envTaskID, 10, 64); err == nil && id > 0 {
 		req.TaskID = &id
 	}
+	req.Images = images.Refs
+	ctx, cancel := context.WithTimeout(context.Background(), uploadTimeout)
+	defer cancel()
+	uploader := *client
+	uploader.Timeout = 0 // a 5 MiB file over a slow link needs more than the client's timeout; ctx bounds it
+	if err := reviewfile.Upload(ctx, &uploader, baseURL, images.Files, uploadBackoff); err != nil {
+		return fmt.Errorf("claudio review: %w", err)
+	}
+	for _, w := range images.Warnings {
+		fmt.Fprintln(stderr, "warning: "+w)
+	}
 	var out model.Review
 	if err := postJSON(client, baseURL+"/api/reviews", req, &out); err != nil {
 		return err
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l cmd/claudio/review_images_test.go cmd/claudio/main.go; go test ./cmd/claudio`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add cmd/claudio/review_images_test.go cmd/claudio/main.go
git commit -m "claudio review: upload images" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 6: Revision prompt

`Store.GetReview` fills `Review.Images` without `url`, so the decision handler adds the address before building the prompt. `reviewImagesPath` is phase 1's constant in `internal/api`.

**Files:**
- Create: `internal/reviewfile/imagelist.go`
- Modify: `internal/api/review_prompt.go`
- Modify: `internal/api/review_decide.go`
- Create: `internal/reviewfile/imagelist_test.go`
- Create: `internal/api/review_prompt_images_test.go`

**Interfaces:**
- Consumes: `review.Images`, `Review.Images`, `reviewImagesPath`, and the test helpers `upload` and `imageBody` (phase 1).
- Produces: `reviewfile.ImageList`; the image parts of `revisionPrompt`.

- [ ] **Step 1: Write the failing tests**

Create `internal/reviewfile/imagelist_test.go`:

`````go
package reviewfile

import (
	"testing"

	"claudio/internal/model"
)

func TestImageList(t *testing.T) {
	got := ImageList([]model.ReviewImage{{Ref: "a.png", URL: "http://c/api/review-images/aa", Width: 3, Height: 2}, {Ref: "b c.png", URL: "/x", Width: 1, Height: 1}})
	if want := "- `a.png`: http://c/api/review-images/aa (3x2)\n- `b c.png`: /x (1x1)\n"; got != want {
		t.Fatalf("got %q", got)
	}
}
`````

Create `internal/api/review_prompt_images_test.go`:

`````go
package api

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestRevisionPromptWithImages(t *testing.T) {
	const keep, newFile = "keep that image in the document as the decision", "Only for a new or redrawn image"
	img := []model.ReviewImage{{Ref: "a.png", SHA256: "aa", Width: 3, Height: 2, URL: "http://c.test/api/review-images/aa"}}
	file := revisionPrompt(model.Review{Path: "docs/a.md", Content: "![a](a.png)", Images: img})
	if !strings.Contains(file, keep) || strings.Contains(file, "## Images") || strings.Contains(file, newFile) {
		t.Errorf("file review:\n%s", file)
	}
	content := revisionPrompt(model.Review{Content: "![a](a.png)", Images: img})
	for _, want := range []string{keep, newFile, "## Images", "- `a.png`: http://c.test/api/review-images/aa (3x2)\n", "## Original document"} {
		if !strings.Contains(content, want) {
			t.Errorf("content review is missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "$CLAUDIO_URL") || strings.Contains(content, "Do not touch any file") {
		t.Errorf("content review:\n%s", content)
	}
	img[0].URL = "/api/review-images/aa"
	if rel := revisionPrompt(model.Review{Content: "![a](a.png)", Images: img}); !strings.Contains(rel, "(a path on claudio-server, at $CLAUDIO_URL)") {
		t.Errorf("relative address:\n%s", rel)
	}
	plain := revisionPrompt(model.Review{Content: "# x"})
	if strings.Contains(plain, keep) || strings.Contains(plain, "## Images") || !strings.Contains(plain, "Do not touch any file") {
		t.Errorf("no images:\n%s", plain)
	}
}

// The revision task queued by "Send feedback" carries the addresses.
func TestSendFeedbackListsImages(t *testing.T) {
	e := newReviewEnv(t)
	hash := e.upload(t, 3)
	body := imageBody("# Look\n\n![a](a.png)\n", map[string]string{"a.png": hash})
	body["path"] = ""
	var made, decided model.Review
	if c := e.call(t, "POST", "/api/reviews", body, &made); c != 201 {
		t.Fatalf("create: %d", c)
	}
	d := map[string]any{"decision": "changes_requested", "note": "again", "source": "web"}
	if c := e.call(t, "POST", decisionPath(made), d, &decided); c != 200 || decided.RevisionTaskID == nil {
		t.Fatalf("decide: %d %+v", c, decided)
	}
	task, err := e.st.GetTask(*decided.RevisionTaskID)
	if err != nil || !strings.Contains(task.Prompt, "- `a.png`: /api/review-images/"+hash+" (3x2)") {
		t.Fatalf("prompt: %v\n%s", err, task.Prompt)
	}
}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api ./internal/reviewfile`
Expected: FAIL, `undefined: ImageList` and missing prompt text.

- [ ] **Step 3: Implement**

Create `internal/reviewfile/imagelist.go`:

`````go
package reviewfile

import (
	"fmt"
	"strings"

	"claudio/internal/model"
)

// ImageList is one markdown line per image, for the prompt of an agent that has the document's
// text and none of its files.
func ImageList(images []model.ReviewImage) string {
	var b strings.Builder
	for _, i := range images {
		fmt.Fprintf(&b, "- `%s`: %s (%dx%d)\n", i.Ref, i.URL, i.Width, i.Height)
	}
	return b.String()
}
`````

Modify `internal/api/review_prompt.go`:

`````diff
--- i/internal/api/review_prompt.go
+++ w/internal/api/review_prompt.go
@@ -6,6 +6,7 @@ import (
 
 	"claudio/internal/model"
 	"claudio/internal/review"
+	"claudio/internal/reviewfile"
 )
 
 // toFeedbackAnnotations converts stored annotations to what review.Feedback takes.
@@ -64,11 +65,19 @@ func revisionPrompt(r model.Review) string {
 	if len(r.Answers) > 0 {
 		b.WriteString("   Treat a checked option as the reviewer's decision: write it into the document and remove that question's `radio` or `checkbox` block. Leave a question marked \"Not answered\" in place unless other feedback settles it.\n")
 	}
+	hasImages := len(review.Images(r.Content)) > 0
+	if hasImages {
+		b.WriteString("   Where the reviewer picked an option that has an image, keep that image in the document as the decision, and remove the rejected options' images from the text.\n")
+	}
 	if r.Path != "" {
 		fmt.Fprintf(&b, "2. Commit the revised file on this worktree branch; do not merge and do not push.\n")
 		fmt.Fprintf(&b, "3. Call the `create_review` tool with review_id: %d, path: %q, a summary of the document and a concise change_summary of what you changed.\n", r.ID, r.Path)
 	} else {
-		b.WriteString("2. Do not touch any file.\n")
+		if hasImages {
+			b.WriteString("2. Do not commit anything. Only for a new or redrawn image, write the file in this checkout under a new name, reference it, and delete it after `create_review` has uploaded it.\n")
+		} else {
+			b.WriteString("2. Do not touch any file.\n")
+		}
 		fmt.Fprintf(&b, "3. Call the `create_review` tool with review_id: %d, content: <the full revised markdown>, a summary of the document and a concise change_summary of what you changed.\n", r.ID)
 	}
 	b.WriteString("4. Call `complete_task`. Do not wait for the reviewer to approve: the next version arrives as a new push notification.\n\n")
@@ -76,6 +85,14 @@ func revisionPrompt(r model.Review) string {
 	b.WriteString(feedbackFor(r, model.ReviewDecisionChangesRequested, r.Note))
 	b.WriteString("\n")
 	if r.Path == "" {
+		if len(r.Images) > 0 {
+			b.WriteString("\n## Images\n\nThis review has no folder to read them from; each is served at its address below")
+			if !strings.Contains(r.Images[0].URL, "://") {
+				b.WriteString(" (a path on claudio-server, at $CLAUDIO_URL)")
+			}
+			b.WriteString(". To keep an image, repeat its reference exactly as written: `create_review` reuses it while no file is at that path.\n\n")
+			b.WriteString(reviewfile.ImageList(r.Images))
+		}
 		fence := fenceFor(r.Content)
 		fmt.Fprintf(&b, "\n## Original document\n\n%smarkdown\n%s\n%s\n", fence, strings.TrimRight(r.Content, "\n"), fence)
 	}
`````

Modify `internal/api/review_decide.go`:

`````diff
--- i/internal/api/review_decide.go
+++ w/internal/api/review_decide.go
@@ -68,6 +68,9 @@ func (s *Server) decideReview(w http.ResponseWriter, r *http.Request) {
 	}
 	project := s.revisionProject(before)
 	revision := func(frozen model.Review) (model.CreateTaskRequest, error) {
+		for i := range frozen.Images { // the store leaves the address to the API
+			frozen.Images[i].URL = s.ReviewBaseURL + reviewImagesPath + frozen.Images[i].SHA256
+		}
 		return model.CreateTaskRequest{
 			App:       frozen.App,
 			Title:     fmt.Sprintf("Revise %s (v%d)", frozen.Title, frozen.Version+1),
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/reviewfile/imagelist_test.go internal/api/review_prompt_images_test.go internal/reviewfile/imagelist.go internal/api/review_prompt.go internal/api/review_decide.go; go test ./internal/api ./internal/reviewfile`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/reviewfile/imagelist_test.go internal/api/review_prompt_images_test.go internal/reviewfile/imagelist.go internal/api/review_prompt.go internal/api/review_decide.go
git commit -m "api: tell a revision agent about the document's images" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 7: Image list for the orchestrator

An approved `content` document reaches the orchestrator as text only, so its images are listed after it. A file document's images are beside it in the repo. `Client.Review` makes the addresses absolute, since the runner knows the server's URL.

**Files:**
- Modify: `internal/runner/orchestrator.go`
- Modify: `internal/runner/client.go`
- Create: `internal/runner/orchestrator_images_test.go`

**Interfaces:**
- Consumes: `ImageList` (Task 6), `reviewfile.AbsURL`; `documentRun`, `nothing` and `ptr` (existing test helpers).
- Produces: `## Images of the Approved Document` in the orchestrator prompt.

- [ ] **Step 1: Write the failing tests**

Create `internal/runner/orchestrator_images_test.go`:

`````go
package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestDocumentPassListsImages(t *testing.T) {
	job := model.OrchestrateJob{ID: 1, App: "media-server", DocumentKind: model.DocumentKindOther, ReviewID: ptr(17)}
	read := func(path string) func(context.Context, int64) (model.Review, error) {
		return func(context.Context, int64) (model.Review, error) {
			return model.Review{Path: path, Content: "![a](a.png)", Images: []model.ReviewImage{
				{Ref: "a.png", URL: "http://c.test/api/review-images/aa", Width: 3, Height: 2}}}, nil
		}
	}
	const line = "## Images of the Approved Document"
	prompt, _, err := documentRun(t, job, nothing, read(""))
	if err != nil || !strings.Contains(prompt, line) || !strings.Contains(prompt, "- `a.png`: http://c.test/api/review-images/aa (3x2)") {
		t.Fatalf("content document: %v\n%s", err, prompt)
	}
	// A file's images are beside it in the repo.
	if prompt, _, err := documentRun(t, job, nothing, read("docs/a.md")); err != nil || strings.Contains(prompt, line) {
		t.Fatalf("file document: %v", err)
	}
}

func TestClientReviewImageURLs(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"id":1,"images":[{"ref":"a.png","url":"/api/review-images/aa"}]}`))
	}))
	defer ts.Close()
	r, err := NewClient(ts.URL, ts.Client()).Review(context.Background(), 1)
	if err != nil || len(r.Images) != 1 || r.Images[0].URL != ts.URL+"/api/review-images/aa" {
		t.Fatalf("%+v %v", r.Images, err)
	}
}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/runner`
Expected: FAIL, `TestDocumentPassListsImages` and `TestClientReviewImageURLs`.

- [ ] **Step 3: Implement**

Modify `internal/runner/orchestrator.go`:

`````diff
--- i/internal/runner/orchestrator.go
+++ w/internal/runner/orchestrator.go
@@ -17,6 +17,7 @@ import (
 
 	"claudio/internal/apppicker"
 	"claudio/internal/model"
+	"claudio/internal/reviewfile"
 )
 
 const orchestratorSystemPrompt = `You are Claudio's orchestrator. Each job is one pass over one app. You read the app's task graph, and the approved spec, plan or other document when the job attaches one, and return JSON that adds draft tasks, places each of them in a project, and wires the edges between tasks. You change nothing yourself. Your working directory is the app's repository and you have Read, Grep and Glob: look at the code before you decide how big the work is and where it belongs.
@@ -354,6 +355,10 @@ func (o *Orchestrator) readDocument(ctx context.Context, repoDir string, job mod
 		if err != nil {
 			return "", fmt.Errorf("read the approved document from review #%d: %w", *job.ReviewID, err)
 		}
+		if r.Path == "" && len(r.Images) > 0 { // published as content: its images have no files
+			return r.Content + "\n\n## Images of the Approved Document\nThe document's references are served at these addresses; a task that needs one downloads it from there.\n" +
+				reviewfile.ImageList(r.Images), nil
+		}
 		return r.Content, nil
 	}
 	docPath := job.DocumentPath
`````

Modify `internal/runner/client.go`:

`````diff
--- i/internal/runner/client.go
+++ w/internal/runner/client.go
@@ -15,6 +15,7 @@ import (
 	"time"
 
 	"claudio/internal/model"
+	"claudio/internal/reviewfile"
 )
 
 var (
@@ -97,6 +98,9 @@ func (c *Client) AppGraph(ctx context.Context, app string) (model.AppGraph, erro
 func (c *Client) Review(ctx context.Context, id int64) (model.Review, error) {
 	var out model.Review
 	err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/reviews/%d", id), nil, &out)
+	for i := range out.Images { // relative when the server has no public URL
+		out.Images[i].URL = reviewfile.AbsURL(c.BaseURL, out.Images[i].URL)
+	}
 	return out, err
 }
 
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/runner/orchestrator_images_test.go internal/runner/orchestrator.go internal/runner/client.go; go test ./internal/runner`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/runner/orchestrator_images_test.go internal/runner/orchestrator.go internal/runner/client.go
git commit -m "runner: list the images of an approved content document" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 8: Smoke test with the real binaries

"Done" in the spec: `claudio review` publishes a document with images, and its revision keeps them. This runs a throwaway server, never the live one. Nothing is committed.

**Files:** none.

**Interfaces:**
- Consumes: everything above.
- Produces: nothing.

- [ ] **Step 1: Run the whole suite**

Run: `go test ./...`
Expected: every package `ok`.

- [ ] **Step 2: Publish, redraw, publish a bad reference**

Needs `rsvg-convert`, `magick`, `jq` and a free port 4731 (`ss -ltn | grep :4731` prints nothing; otherwise pick another).

`````bash
repo=$(git rev-parse --show-toplevel)
D=$(mktemp -d)
mkdir -p "$D/data" "$D/c/claudio/docs/images"
(cd "$repo" && go build -o "$D/server" ./cmd/claudio-server && go build -o "$D/claudio" ./cmd/claudio)
echo '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="200"><rect width="300" height="200" fill="teal"/></svg>' | rsvg-convert -o "$D/c/claudio/docs/images/a.png"
printf '# Smoke\n\n![A teal box](images/a.png)\n' > "$D/c/claudio/docs/a.md"
env -u APNS_KEY_PATH -u CLAUDIO_PUBLIC_URL -u CLAUDIO_IOS_MANIFEST_URL "$D/server" -addr 127.0.0.1:4731 -db "$D/data/claudio.db" > "$D/server.log" 2>&1 &
server=$!
sleep 2
cd "$D/c/claudio"
export CLAUDIO_URL=http://127.0.0.1:4731
env -u CLAUDIO_TASK_ID "$D/claudio" review docs/a.md --summary smoke --attention silent
curl -s $CLAUDIO_URL/api/reviews/1 | jq -c '{version, images}'
magick docs/images/a.png -negate docs/images/a.png
env -u CLAUDIO_TASK_ID "$D/claudio" review docs/a.md --review-id 1 --change-summary redraw --attention silent
curl -s $CLAUDIO_URL/api/reviews/2 | jq -c '{version, diff_summary, images}'
printf '![y](images/nope.png)\n' >> docs/a.md
env -u CLAUDIO_TASK_ID "$D/claudio" review docs/a.md --review-id 2
kill $server
cd "$repo"
`````

Run it as one script or one shell session. Expected, in order:

- `review #1 v1 (open)`, then `"version":1` with one `300x200` image `images/a.png`.
- `review #2 v2 (open)`, then `"diff_summary":"1 image changed"` and a different `sha256`.
- `claudio review: 1 image cannot be used, so the review was not created:` and `- line 4: images/nope.png: no such file (looked in docs/images/nope.png)`.

## Self-Review

| Spec requirement | Task |
|---|---|
| §3 relative, absolute, percent-encoded, web, `data:`, code blocks | 1 |
| §3 accepted files; all errors at once with line numbers | 1 |
| §4 upload each distinct file, then post `images`; retry one upload | 2, 3, 5 |
| §5 changed image is a new version, summary counts it | phase 1; checked in 8 |
| §5 revision prompt, list of URLs, reuse for `content` | 3, 6 |
| §5 `get_review` returns images | 4 |
| §5 approved `content` documents to the orchestrator | 7 |
| §5 mixed versions | 2, 3, 5 |
| §9 `reviewfile`, `proxy`, `cmd/claudio` tests | 1 to 5 |
