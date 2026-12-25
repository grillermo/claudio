# Review Images, Phase 1 (Server) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** claudio-server accepts, stores, serves and renders the images of a document review, so a review created with hand-made requests shows its images.

**Architecture:** `internal/review` finds image references with the page's own goldmark parser, checks files and draws the HTML. `internal/store` keeps bytes in `review-images/<sha256>` beside the database and links them per review version in a `review_images` table. `internal/api` adds `PUT`/`GET /api/review-images/{sha256}` and an optional `images` map on `POST /api/reviews`.

**Tech Stack:** Go 1.27, goldmark 1.8.8, `modernc.org/sqlite`, standard `image/png` and `image/jpeg`. No new dependency.

**Spec:** `docs/superpowers/specs/2026-12-25-review-images-design.md`, phase 1 of section 10.

## Global Constraints

- Formats: PNG and JPEG only, checked by content. 5 MiB (`5 << 20`) per image, 25,000,000 pixels per image, 20 different images per document.
- A request without `images` must keep working, and a review without images keeps its current `content_sha256`.
- The stored document is never changed.
- The boxes for missing and web images add no text to a block: comment offsets are counted in that text.
- The review page's CSP stays as it is. Raw HTML stays off in goldmark.
- Stored files are not backed up and are deleted only when no `review_images` row uses them and they are over 24 hours old.
- Not in this plan: finding and uploading files, `content` reuse, `get_review`, the revision prompt and the orchestrator list (phase 2, `internal/{reviewfile,proxy,runner}`, `cmd/claudio`); image cards, the viewer, image comments and the dev server (phase 3, `internal/api/reviewui`); instructions (phases 4 and 5).
- The diffs below were built and tested against commit `12ac4cd`. If a hunk no longer applies, make the same change by hand.

## File Structure

| File | Responsibility |
|---|---|
| `internal/review/images.go` (new) | limits, `RefKind`, `Images`, `CheckImage`, `ImageType` |
| `internal/review/imagehtml.go` (new) | `ImageSource` and the goldmark image renderer |
| `internal/review/{render,questions,diff}.go` | `RenderImages`, question line numbers, images in the change summary |
| `internal/store/review_images.go` (new) | image files, image rows, sweep |
| `internal/store/{store,reviews}.go` | `ImageDir`, table, version comparison |
| `internal/model/review.go` | `ReviewImage`, `images` fields |
| `internal/api/review_images.go` (new) | upload, serving, linking a create request's images |
| `internal/api/{reviews,review_publish}.go` | routes, create, full review |
| `cmd/claudio-server/main.go` | the daily sweep |
| `internal/api/reviewui/web/review.css` | three rules the server's HTML needs (see Task 8) |

## Contract for later plans

**`internal/review`**

- `const MaxImageBytes = 5 << 20`, `MaxImagePixels = 25_000_000`, `MaxImages = 20`
- `const RefLocal = "local"`, `RefWeb = "web"`, `RefData = "data"`, `RefOther = "other"`
- `func RefKind(ref string) string`
- `type Image struct { Ref, Alt, Kind string; Line int }` and `func Images(src string) []Image` (document order, repeats included)
- `func CheckImage(data []byte) (mime string, width, height int, err error)` and `func ImageType(data []byte) string`
- `type ImageSource struct { URL string; Width, Height int }` and `func RenderImages(src string, stored map[string]ImageSource) ([]Block, error)`
- `DiffSummary.ImagesChanged int` and `func ChangedImages(old, new map[string]string) int`

`Image.Ref` is goldmark's destination: `<>` removed, but percent escapes, backslash escapes and entities still in it. It is the key of the `images` map exactly as is. Phase 2 decodes it only to find the file.

**`internal/model`**

- `ReviewImage{ref, sha256, mime, width, height, url}` (JSON names), `func ImageHashes([]ReviewImage) map[string]string`
- `Review.Images` (`images`), `PostReviewRequest.Images map[string]string` (`images`), `CreateReviewRequest.Images []ReviewImage`

**HTTP**

| Request | Answer |
|---|---|
| `PUT /api/review-images/{sha256}`, raw bytes | 200 `{sha256, mime, width, height, url}`, repeatable. 400, 413 or 422 `{"error": …}`, never 404 |
| `GET /api/review-images/{sha256}` | the bytes, or 404 `image not found` |
| `POST /api/reviews` with `images: {ref: sha256}` | as before. 422 for a hash never uploaded |
| `GET /api/reviews/{id}` | adds `images: [{ref, sha256, mime, width, height, url}]`, sorted by `ref` |

- A server without this plan answers **404** to the `PUT` and silently ignores `images` on the `POST`. That is how phase 2 tells it is too old.
- `url` is `CLAUDIO_PUBLIC_URL` + `/api/review-images/<sha256>`, and relative when that is unset.
- An image whose file is gone is left out of `images`, so phase 2 cannot reuse a hash that would answer 422.
- Entries of `images` whose `ref` the document does not have are not stored. Their hashes are still checked.
- Lists, events and create answers carry no `images`.
- `Store.GetReview` fills `Review.Images` (no `url`), so the frozen review that `revisionPrompt` receives already has them.

**Error messages**

- `the image address must end in the file's SHA-256 in lowercase hex` (400)
- `image is over 5 MiB` (413)
- `the body does not match its SHA-256`, `image is empty`, `not a PNG or JPEG image`, `image is WxH, over 25 megapixels` (422)
- `invalid review: unknown image for "REF": send it with PUT /api/review-images/{sha256} first` (422, `{sha256}` is literal)
- `invalid review: the document has N different images, more than 20` (422)

**Rendered HTML**

| Case | HTML |
|---|---|
| Stored | `<img class="review-img" src="/api/review-images/SHA" alt="ALT" data-ref="REF" width="W" height="H" loading="lazy">` |
| Local, not stored | `<span class="img-missing" role="img" aria-label="ALT" data-alt="ALT" data-ref="REF"></span>` |
| Web | `<a class="img-web" href="URL" data-alt="ALT" aria-label="ALT"></a>` (the page's `doc.js` adds `target` and `rel`) |
| Web, inside a link | `<span class="img-web" data-alt="ALT" aria-label="ALT" role="img"></span>` |
| `data:` and other schemes | goldmark's plain `<img>`, as before |

---

## Task 1: Image references and checks

One place decides what an image reference is, so the publisher (phase 2) and the page agree. `radio` and `checkbox` fences are code to goldmark, so `Images` parses their question and options the way the page renders them. `questions.go` is split so both know which source line each piece came from. `Image.Pos()` is the offset of the `!`.

**Files:**
- Create: `internal/review/images.go`
- Modify: `internal/review/questions.go`
- Create: `internal/review/images_test.go`

**Interfaces:**
- Consumes: `parseQuestion`, `lineIndex` (existing).
- Produces: `Images`, `Image`, `RefKind`, `Ref*`, `Max*`, `CheckImage`, `ImageType`; internal `plainText`, `questionParts`, `optionMarkdown`, `joinLines`.

- [ ] **Step 1: Write the failing tests**

Create `internal/review/images_test.go`:

`````go
package review

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"reflect"
	"strings"
	"testing"
)

// Line numbers are in the comments; the tests assert them.
var imageDoc = strings.Join([]string{
	"# Title ![head](h.png)",                 // 1
	"",                                       // 2
	"Words and ![](a.png) then",              // 3
	"![two **words** &amp; more](<b c.png>)", // 4
	"",                                       // 5
	"- item",                                 // 6
	"",                                       // 7
	"  ![ref style][r]",                      // 8
	"",                                       // 9
	"| t |",                                  // 10
	"|---|",                                  // 11
	"| ![cell](my%20t.png) |",                // 12
	"",                                       // 13
	"```md",                                  // 14
	"![code](no.png)",                        // 15
	"```",                                    // 16
	"",                                       // 17
	"```radio",                               // 18
	"",                                       // 19
	"Which? ![q](q.png)",                     // 20
	"- **A** ![a](opt-a.png)",                // 21
	"- **B**",                                // 22
	"  More.",                                // 23
	"",                                       // 24
	"  ![b](opt-b.png)",                      // 25
	"```",                                    // 26
	"",                                       // 27
	"`![span](no.png)` ![w](https://x.test/w.png) ![d](data:image/png;base64,AAAA) ![a](a.png)", // 28
	"",             // 29
	"[r]: ref.png", // 30
}, "\n") + "\n"

func TestImages(t *testing.T) {
	want := []Image{
		{"h.png", "head", RefLocal, 1},
		{"a.png", "", RefLocal, 3},
		{"b c.png", "two words & more", RefLocal, 4},
		{"ref.png", "ref style", RefLocal, 8},
		{"my%20t.png", "cell", RefLocal, 12},
		{"q.png", "q", RefLocal, 20},
		{"opt-a.png", "a", RefLocal, 21},
		{"opt-b.png", "b", RefLocal, 25},
		{"https://x.test/w.png", "w", RefWeb, 28},
		{"data:image/png;base64,AAAA", "d", RefData, 28},
		{"a.png", "a", RefLocal, 28},
	}
	if got := Images(imageDoc); !reflect.DeepEqual(got, want) {
		t.Fatalf("Images:\n got %+v\nwant %+v", got, want)
	}
	// A fence that is not a question is code.
	if got := Images("```radio\nOne option ![x](x.png)\n- a\n```\n"); got != nil {
		t.Fatalf("incomplete question: %+v", got)
	}
}

func TestRefKind(t *testing.T) {
	for ref, want := range map[string]string{
		"images/a.png": RefLocal, "/tmp/a.png": RefLocal, "C:/a.png": RefLocal,
		"HTTP://x/a.png": RefWeb, "https://x/a.png": RefWeb, "//x/a.png": RefWeb,
		"data:image/png;base64,AA": RefData,
		"file:///a.png":            RefOther, "javascript:alert(1)": RefOther, "#top": RefOther, "": RefOther,
	} {
		if got := RefKind(ref); got != want {
			t.Errorf("RefKind(%q) = %q, want %q", ref, got, want)
		}
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCheckImage(t *testing.T) {
	mime, w, h, err := CheckImage(pngBytes(t, 3, 2))
	if err != nil || mime != "image/png" || w != 3 || h != 2 {
		t.Fatalf("png: %s %dx%d %v", mime, w, h, err)
	}
	var j bytes.Buffer
	if err := jpeg.Encode(&j, image.NewGray(image.Rect(0, 0, 4, 5)), nil); err != nil {
		t.Fatal(err)
	}
	if mime, w, h, err = CheckImage(j.Bytes()); err != nil || mime != "image/jpeg" || w != 4 || h != 5 {
		t.Fatalf("jpeg: %s %dx%d %v", mime, w, h, err)
	}
	// A PNG header that claims 6000x5000: only the header is read.
	big := pngBytes(t, 1, 1)
	copy(big[16:24], []byte{0, 0, 0x17, 0x70, 0, 0, 0x13, 0x88})
	binary.BigEndian.PutUint32(big[29:33], crc32.ChecksumIEEE(big[12:29]))
	for want, data := range map[string][]byte{
		"image is empty":                         nil,
		"not a PNG or JPEG image":                []byte("<svg></svg>"),
		"image is over 5 MiB":                    make([]byte, MaxImageBytes+1),
		"image is 6000x5000, over 25 megapixels": big,
	} {
		if _, _, _, err := CheckImage(data); err == nil || err.Error() != want {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if _, _, _, err := CheckImage([]byte("\x89PNG\r\n\x1a\ntruncated")); err == nil {
		t.Error("a bare signature is not an image")
	}
}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/review`
Expected: FAIL, the package does not build (`undefined: Image`, `undefined: RefLocal`).

- [ ] **Step 3: Implement**

Create `internal/review/images.go`:

`````go
package review

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Limits of a document's images. The server enforces them; publishers check them first.
const (
	MaxImageBytes  = 5 << 20    // bytes of one file
	MaxImagePixels = 25_000_000 // width x height of one image, to protect the phone's memory
	MaxImages      = 20         // different images in one document
)

// What a reference points at, as RefKind reports it.
const (
	RefLocal = "local" // a file beside the document: uploaded and served by claudio-server
	RefWeb   = "web"   // http, https or //host: never downloaded, shown as a link
	RefData  = "data"  // data: inside the document itself
	RefOther = "other" // any other scheme, an anchor or nothing: rendered as goldmark does
)

// Two or more characters, so a Windows drive letter is not a scheme.
var schemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]+:`)

// RefKind classifies an image reference as written in the document.
func RefKind(ref string) string {
	switch scheme := strings.ToLower(schemeRe.FindString(ref)); {
	case scheme == "http:" || scheme == "https:" || strings.HasPrefix(ref, "//"):
		return RefWeb
	case scheme == "data:":
		return RefData
	case scheme != "" || ref == "" || strings.HasPrefix(ref, "#"):
		return RefOther
	}
	return RefLocal
}

// Image is one image reference of a document.
type Image struct {
	Ref  string // the destination as written, without <>; not percent-decoded
	Alt  string // plain text
	Kind string // Ref*
	Line int    // 1-based source line
}

// Images lists every image the page would show, in document order, repeats included. It reads
// the document with the page's parser: radio and checkbox fences are read, other code is not.
func Images(src string) []Image {
	b := []byte(src)
	ix := newLineIndex(b)
	var out []Image
	// walk adds the images under doc, which was parsed from source; line turns an offset in
	// source into a document line.
	walk := func(doc ast.Node, source []byte, line func(int) int) {
		_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if img, ok := n.(*ast.Image); ok && entering {
				ref := string(img.Destination)
				out = append(out, Image{Ref: ref, Alt: plainText(img, source), Kind: RefKind(ref), Line: line(img.Pos())})
			}
			return ast.WalkContinue, nil
		})
	}
	// part walks a piece of a question, rendered from markdown whose lines sit at offs in src.
	part := func(markdown string, offs []int) {
		s := []byte(markdown)
		walk(md.Parser().Parse(text.NewReader(s)), s, func(pos int) int {
			i := bytes.Count(s[:max(pos, 0)], []byte("\n"))
			return ix.of(offs[min(i, len(offs)-1)])
		})
	}
	doc := md.Parser().Parse(text.NewReader(b))
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if f, ok := n.(*ast.FencedCodeBlock); ok {
			if q, ok := parseQuestion(f, b); ok {
				textLines, options := questionParts(f, b)
				joined, offs := joinLines(textLines)
				lead := strings.Count(joined[:len(joined)-len(strings.TrimLeft(joined, " \t\r\n"))], "\n")
				if q.Text != "" {
					part(q.Text, offs[lead:])
				}
				for i, o := range options {
					_, offs := joinLines(o)
					part(optionMarkdown(q.Options[i]), offs)
				}
			}
			continue
		}
		walk(n, b, func(pos int) int { return ix.of(pos) })
	}
	return out
}

func joinLines(lines []fenceLine) (string, []int) {
	s := make([]string, len(lines))
	offs := make([]int, len(lines))
	for i, l := range lines {
		s[i], offs[i] = l.text, l.off
	}
	return strings.Join(s, "\n"), offs
}

// plainText is the text under n with escapes and entities resolved: an image's alt text.
func plainText(n ast.Node, source []byte) string {
	var b strings.Builder
	var add func(ast.Node)
	add = func(n ast.Node) {
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			switch t := c.(type) {
			case *ast.Text:
				v := t.Segment.Value(source)
				if !t.IsRaw() {
					v = util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(v)))
				}
				b.Write(v)
				if t.SoftLineBreak() || t.HardLineBreak() {
					b.WriteByte(' ')
				}
			case *ast.String:
				b.Write(t.Value)
			default:
				add(c)
			}
		}
	}
	add(n)
	return b.String()
}

// CheckImage accepts the bytes of a PNG or JPEG within the limits and reports their type and
// size. It reads the header only.
func CheckImage(data []byte) (mime string, width, height int, err error) {
	if len(data) == 0 {
		return "", 0, 0, errors.New("image is empty")
	}
	if len(data) > MaxImageBytes {
		return "", 0, 0, fmt.Errorf("image is over %d MiB", MaxImageBytes>>20)
	}
	var cfg image.Config
	switch mime = ImageType(data); mime {
	case "image/png":
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case "image/jpeg":
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
	default:
		return "", 0, 0, errors.New("not a PNG or JPEG image")
	}
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		return "", 0, 0, errors.New("not a PNG or JPEG image")
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return "", 0, 0, fmt.Errorf("image is %dx%d, over %d megapixels", cfg.Width, cfg.Height, MaxImagePixels/1_000_000)
	}
	return mime, cfg.Width, cfg.Height, nil
}

// ImageType is "image/png", "image/jpeg" or "", by the first bytes.
func ImageType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	}
	return ""
}
`````

Modify `internal/review/questions.go`:

`````diff
--- a/internal/review/questions.go
+++ b/internal/review/questions.go
@@ -44,22 +44,41 @@ func parseQuestion(n *ast.FencedCodeBlock, src []byte) (q Question, ok bool) {
 	default:
 		return q, false
 	}
-	var text []string
+	textLines, options := questionParts(n, src)
+	for _, o := range options {
+		s, _ := joinLines(o)
+		q.Options = append(q.Options, s)
+	}
+	s, _ := joinLines(textLines)
+	q.Text = strings.TrimSpace(s)
+	return q, q.Text != "" && len(q.Options) >= 2
+}
+
+// fenceLine is one line of a question fence, and where it starts in the document.
+type fenceLine struct {
+	text string
+	off  int
+}
+
+// questionParts splits a fence into the question's lines and each option's lines.
+func questionParts(n *ast.FencedCodeBlock, src []byte) (text []fenceLine, options [][]fenceLine) {
 	for i := 0; i < n.Lines().Len(); i++ {
 		seg := n.Lines().At(i)
 		line := strings.TrimRight(string(seg.Value(src)), " \t\r\n")
 		if m := optionRe.FindStringSubmatch(line); m != nil {
-			q.Options = append(q.Options, m[1])
-		} else if k := len(q.Options); k == 0 {
-			text = append(text, line)
+			options = append(options, []fenceLine{{m[1], seg.Start}})
+		} else if k := len(options); k == 0 {
+			text = append(text, fenceLine{line, seg.Start})
 		} else if t := strings.TrimSpace(line); t != "" {
-			q.Options[k-1] += "\n" + t
+			options[k-1] = append(options[k-1], fenceLine{t, seg.Start})
 		}
 	}
-	q.Text = strings.TrimSpace(strings.Join(text, "\n"))
-	return q, q.Text != "" && len(q.Options) >= 2
+	return text, options
 }
 
+// optionMarkdown is what an option is rendered from: its line breaks are kept.
+func optionMarkdown(o string) string { return strings.ReplaceAll(o, "\n", "  \n") }
+
 // html is the question as form controls. The inputs are disabled until the page enables them
 // (web/questions.js), so a closed review stays read-only.
 func (q Question) html() (string, error) {
@@ -76,7 +95,7 @@ func (q Question) html() (string, error) {
 	fmt.Fprintf(&b, "<div class=\"question\" role=\"%s\" aria-labelledby=\"q-%s\">\n<div class=\"q-text\" id=\"q-%s\">%s</div>\n<div class=\"q-hint\">%s</div>\n",
 		role, id, id, text, hint)
 	for i, o := range q.Options {
-		label, err := fragment(strings.ReplaceAll(o, "\n", "  \n")) // keep the option's line breaks
+		label, err := fragment(optionMarkdown(o))
 		if err != nil {
 			return "", err
 		}
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/review/images.go internal/review/images_test.go internal/review/questions.go; go test ./internal/review`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/review/images.go internal/review/images_test.go internal/review/questions.go
git commit -m "review: list a document's images and check image files" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

## Task 2: Rendering

A goldmark instance per render carries the stored images into a replacement `<img>` renderer (priority 100 beats the default 1000). `Render` keeps its signature, so `Questions`, feedback and the dev server are unchanged.

**Files:**
- Create: `internal/review/imagehtml.go`
- Modify: `internal/review/questions.go`
- Modify: `internal/review/render.go`
- Create: `internal/review/imagehtml_test.go`

**Interfaces:**
- Consumes: `RefKind`, `plainText` (Task 1).
- Produces: `ImageSource`, `RenderImages`.

- [ ] **Step 1: Write the failing tests**

Create `internal/review/imagehtml_test.go`:

`````go
package review

import (
	"regexp"
	"strings"
	"testing"
)

func TestRenderImages(t *testing.T) {
	src := "![A \"x\" & y](a.png)\n\n![gone](gone.png)\n\n![site](https://x.test/w.png?a=1&b=2) [![in](https://x.test/i.png)](https://x.test)\n\n" +
		"![d](data:image/png;base64,AAAA)\n\n![bad](javascript:alert)\n\n```radio\nPick\n- ![one](a.png)\n- two\n```\n"
	blocks, err := RenderImages(src, map[string]ImageSource{"a.png": {URL: "/api/review-images/abc", Width: 30, Height: 20}})
	if err != nil {
		t.Fatal(err)
	}
	img := `<img class="review-img" src="/api/review-images/abc" alt="%s" data-ref="a.png" width="30" height="20" loading="lazy">`
	for i, want := range []string{
		"<p>" + strings.Replace(img, "%s", "A &#34;x&#34; &amp; y", 1) + "</p>",
		`<p><span class="img-missing" role="img" aria-label="gone" data-alt="gone" data-ref="gone.png"></span></p>`,
		`<p><a class="img-web" href="https://x.test/w.png?a=1&amp;b=2" data-alt="site" aria-label="site"></a> ` +
			`<a href="https://x.test"><span class="img-web" data-alt="in" aria-label="in" role="img"></span></a></p>`,
		`<p><img src="data:image/png;base64,AAAA" alt="d"></p>`,
		`<p><img src="" alt="bad"></p>`,
	} {
		if blocks[i].HTML != want {
			t.Errorf("block %d:\n got %s\nwant %s", i, blocks[i].HTML, want)
		}
	}
	if want := strings.Replace(img, "%s", "one", 1); !strings.Contains(blocks[5].HTML, want) {
		t.Errorf("option lacks the image:\n%s", blocks[5].HTML)
	}
	// Render has no stored images, so a local reference is missing.
	plain, err := Render("![one](a.png)")
	if err != nil || !strings.Contains(plain[0].HTML, `class="img-missing"`) {
		t.Fatalf("Render: %v %+v", err, plain)
	}
}

// Comment offsets are counted in a block's text, so no image form may add any.
func TestRenderedImagesAddNoText(t *testing.T) {
	tags := regexp.MustCompile(`<[^>]*>`)
	for _, stored := range []map[string]ImageSource{nil, {"a.png": {URL: "/u", Width: 1, Height: 1}}} {
		blocks, err := RenderImages("before ![alt a](a.png) ![alt w](https://x.test/w.png) after", stored)
		if err != nil {
			t.Fatal(err)
		}
		if got := tags.ReplaceAllString(blocks[0].HTML, ""); got != "before   after" {
			t.Errorf("text = %q", got)
		}
	}
}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/review`
Expected: FAIL, the package does not build (`undefined: RenderImages`).

- [ ] **Step 3: Implement**

Create `internal/review/imagehtml.go`:

`````go
package review

import (
	"fmt"
	stdhtml "html"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

// ImageSource is where the page gets a stored image from.
type ImageSource struct {
	URL           string
	Width, Height int
}

// newMarkdown is md with images drawn from stored, keyed by the reference as written.
func newMarkdown(stored map[string]ImageSource) goldmark.Markdown {
	return goldmark.New(goldmark.WithExtensions(extension.GFM),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(imageRenderer(stored), 100))))
}

// imageRenderer replaces goldmark's <img> renderer. The boxes for missing and web images are
// empty elements labelled by CSS from data-alt: comment offsets count the block's text.
type imageRenderer map[string]ImageSource

func (r imageRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindImage, r.render)
}

func (r imageRenderer) render(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Image)
	ref := string(n.Destination)
	alt := stdhtml.EscapeString(plainText(n, source))
	href := util.URLEscape(n.Destination, true)
	switch RefKind(ref) {
	case RefLocal:
		if s, ok := r[ref]; ok {
			fmt.Fprintf(w, `<img class="review-img" src="%s" alt="%s" data-ref="%s" width="%d" height="%d" loading="lazy">`,
				stdhtml.EscapeString(s.URL), alt, stdhtml.EscapeString(ref), s.Width, s.Height)
			break
		}
		fmt.Fprintf(w, `<span class="img-missing" role="img" aria-label="%s" data-alt="%s" data-ref="%s"></span>`,
			alt, alt, stdhtml.EscapeString(ref))
	case RefWeb:
		if insideLink(n) { // links do not nest
			fmt.Fprintf(w, `<span class="img-web" data-alt="%s" aria-label="%s" role="img"></span>`, alt, alt)
			break
		}
		fmt.Fprintf(w, `<a class="img-web" href="%s" data-alt="%s" aria-label="%s"></a>`, util.EscapeHTML(href), alt, alt)
	default: // goldmark's own <img>
		_, _ = w.WriteString(`<img src="`)
		if !html.IsDangerousURL(href) {
			_, _ = w.Write(util.EscapeHTML(href))
		}
		fmt.Fprintf(w, `" alt="%s"`, alt)
		if n.Title != nil {
			_, _ = w.WriteString(` title="`)
			html.DefaultWriter.Write(w, n.Title)
			_ = w.WriteByte('"')
		}
		_ = w.WriteByte('>')
	}
	return ast.WalkSkipChildren, nil
}

func insideLink(n ast.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if _, ok := p.(*ast.Link); ok {
			return true
		}
	}
	return false
}
`````

Modify `internal/review/questions.go`:

`````diff
--- a/internal/review/questions.go
+++ b/internal/review/questions.go
@@ -7,6 +7,7 @@ import (
 	"regexp"
 	"strings"
 
+	"github.com/yuin/goldmark"
 	"github.com/yuin/goldmark/ast"
 )
 
@@ -81,13 +82,13 @@ func optionMarkdown(o string) string { return strings.ReplaceAll(o, "\n", "  \n"
 
 // html is the question as form controls. The inputs are disabled until the page enables them
 // (web/questions.js), so a closed review stays read-only.
-func (q Question) html() (string, error) {
+func (q Question) html(m goldmark.Markdown) (string, error) {
 	var b strings.Builder
 	typ, role, hint := "radio", "radiogroup", "Choose one"
 	if q.Multi {
 		typ, role, hint = "checkbox", "group", "Choose any"
 	}
-	text, err := fragment(q.Text)
+	text, err := fragment(m, q.Text)
 	if err != nil {
 		return "", err
 	}
@@ -95,7 +96,7 @@ func (q Question) html() (string, error) {
 	fmt.Fprintf(&b, "<div class=\"question\" role=\"%s\" aria-labelledby=\"q-%s\">\n<div class=\"q-text\" id=\"q-%s\">%s</div>\n<div class=\"q-hint\">%s</div>\n",
 		role, id, id, text, hint)
 	for i, o := range q.Options {
-		label, err := fragment(optionMarkdown(o))
+		label, err := fragment(m, optionMarkdown(o))
 		if err != nil {
 			return "", err
 		}
@@ -107,9 +108,9 @@ func (q Question) html() (string, error) {
 }
 
 // fragment renders markdown under the same rules as the document (no raw HTML).
-func fragment(src string) (string, error) {
+func fragment(m goldmark.Markdown, src string) (string, error) {
 	var buf bytes.Buffer
-	err := md.Convert([]byte(src), &buf)
+	err := m.Convert([]byte(src), &buf)
 	return strings.TrimSpace(buf.String()), err
 }
 
`````

Modify `internal/review/render.go`:

`````diff
--- a/internal/review/render.go
+++ b/internal/review/render.go
@@ -43,7 +43,12 @@ var closeFenceRe = regexp.MustCompile("^\\s{0,3}(`{3,}|~{3,})\\s*$")
 // opening fence). A block with no such anchor (a thematic break, an empty fence) starts at the
 // next non-blank line after the previous block. A block ends on the last non-blank line before
 // the next block starts, which also takes in lines goldmark drops, like a table's delimiter row.
-func Render(src string) ([]Block, error) {
+func Render(src string) ([]Block, error) { return RenderImages(src, nil) }
+
+// RenderImages is Render for a document with stored images, keyed by the reference as written.
+// A local reference that is not in stored renders as an "image not available" box.
+func RenderImages(src string, stored map[string]ImageSource) ([]Block, error) {
+	m := newMarkdown(stored)
 	b := []byte(src)
 	doc := md.Parser().Parse(text.NewReader(b))
 	ix := newLineIndex(b)
@@ -79,7 +84,7 @@ func Render(src string) ([]Block, error) {
 		end = max(end, sp.last)
 
 		var buf bytes.Buffer
-		if err := md.Renderer().Render(&buf, b, sp.node); err != nil {
+		if err := m.Renderer().Render(&buf, b, sp.node); err != nil {
 			return nil, err
 		}
 		blk := Block{
@@ -95,7 +100,7 @@ func Render(src string) ([]Block, error) {
 		if f, ok := sp.node.(*ast.FencedCodeBlock); ok {
 			if q, ok := parseQuestion(f, b); ok {
 				q.Block, q.LineStart, q.LineEnd = blk.ID, blk.LineStart, blk.LineEnd
-				form, err := q.html()
+				form, err := q.html(m)
 				if err != nil {
 					return nil, err
 				}
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/review/imagehtml.go internal/review/imagehtml_test.go internal/review/questions.go internal/review/render.go; go test ./internal/review`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/review/imagehtml.go internal/review/imagehtml_test.go internal/review/questions.go internal/review/render.go
git commit -m "review: draw stored, missing and web images" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

## Task 3: Change summary

A redrawn mockup changes no line, so the summary counts images too.

**Files:**
- Modify: `internal/review/diff.go`
- Modify: `internal/review/diff_test.go`

**Interfaces:**
- Produces: `DiffSummary.ImagesChanged`, `ChangedImages`.

- [ ] **Step 1: Write the failing tests**

Modify `internal/review/diff_test.go`:

`````diff
--- a/internal/review/diff_test.go
+++ b/internal/review/diff_test.go
@@ -96,3 +96,24 @@ func TestSummarizeRemovedHeadingCountsUnderItself(t *testing.T) {
 		t.Errorf("got %+v, want 2 removed under B", s)
 	}
 }
+
+func TestSummaryCountsImages(t *testing.T) {
+	old := map[string]string{"a.png": "1", "b.png": "2", "c.png": "3"}
+	if n := ChangedImages(old, map[string]string{"a.png": "1", "b.png": "9", "d.png": "4"}); n != 3 { // b changed, c gone, d new
+		t.Fatalf("ChangedImages = %d, want 3", n)
+	}
+	if n := ChangedImages(old, old); n != 0 {
+		t.Fatalf("same images = %d", n)
+	}
+	for want, s := range map[string]DiffSummary{
+		"no changes":                      {},
+		"1 image changed":                 {ImagesChanged: 1},
+		"2 images changed":                {ImagesChanged: 2},
+		"+3 / -1 lines, 2 images changed": {Added: 3, Removed: 1, ImagesChanged: 2},
+		"+1 / -0 lines across 1 section, 1 image changed": {Added: 1, Headings: []string{"A"}, ImagesChanged: 1},
+	} {
+		if got := s.String(); got != want {
+			t.Errorf("String() = %q, want %q", got, want)
+		}
+	}
+}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/review`
Expected: FAIL, the package does not build (`undefined: ChangedImages`).

- [ ] **Step 3: Implement**

Modify `internal/review/diff.go`:

`````diff
--- a/internal/review/diff.go
+++ b/internal/review/diff.go
@@ -138,6 +138,7 @@ func group(edits []edit) []Hunk {
 type DiffSummary struct {
 	Added, Removed int
 	Headings       []string // headings the changed lines sit under, in order of first change
+	ImagesChanged  int      // set by the caller, from ChangedImages
 }
 
 var (
@@ -194,18 +195,46 @@ func headingsPerLine(lines []string) []string {
 	return out
 }
 
+// ChangedImages counts the references whose image differs between two versions, each a map
+// from reference to file hash. A reference only one version has counts too.
+func ChangedImages(old, new map[string]string) int {
+	n := 0
+	for ref, hash := range new {
+		if old[ref] != hash {
+			n++
+		}
+	}
+	for ref := range old {
+		if _, ok := new[ref]; !ok {
+			n++
+		}
+	}
+	return n
+}
+
 // String is the push subtitle and the change banner: "+18 / -7 lines across 3 sections".
 func (s DiffSummary) String() string {
-	if s.Added == 0 && s.Removed == 0 {
-		return "no changes"
+	var parts []string
+	if s.Added != 0 || s.Removed != 0 {
+		lines := fmt.Sprintf("+%d / -%d lines", s.Added, s.Removed)
+		switch n := len(s.Headings); n {
+		case 0:
+		case 1:
+			lines += " across 1 section"
+		default:
+			lines += fmt.Sprintf(" across %d sections", n)
+		}
+		parts = append(parts, lines)
 	}
-	out := fmt.Sprintf("+%d / -%d lines", s.Added, s.Removed)
-	switch n := len(s.Headings); n {
+	switch s.ImagesChanged {
 	case 0:
 	case 1:
-		out += " across 1 section"
+		parts = append(parts, "1 image changed")
 	default:
-		out += fmt.Sprintf(" across %d sections", n)
+		parts = append(parts, fmt.Sprintf("%d images changed", s.ImagesChanged))
 	}
-	return out
+	if len(parts) == 0 {
+		return "no changes"
+	}
+	return strings.Join(parts, ", ")
 }
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/review/diff.go internal/review/diff_test.go; go test ./internal/review`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/review/diff.go internal/review/diff_test.go
git commit -m "review: count changed images in the change summary" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

## Task 4: Store: table, files, versions, sweep

`Store.ImageDir` is `review-images` beside the database. The store never decodes a request: it takes a hash the caller verified. `UseImage` renews a file's time so the sweep cannot take it between the check and the insert. `PutImage` always writes and renames, which renews the time too.

**Files:**
- Modify: `internal/model/review.go`
- Create: `internal/store/review_images.go`
- Modify: `internal/store/reviews.go`
- Modify: `internal/store/store.go`
- Create: `internal/store/review_images_test.go`

**Interfaces:**
- Consumes: `review.CheckImage`, `review.MaxImages`.
- Produces: `Store.ImageDir`, `PutImage(hash, data) error`, `ReadImage(hash) ([]byte, error)`, `HasImage(hash) bool`, `UseImage(hash) (model.ReviewImage, error)`, `SweepImages() (int, error)`, `model.ReviewImage`, `model.ImageHashes`, `CreateReviewRequest.Images`, `Review.Images`.

- [ ] **Step 1: Write the failing tests**

Create `internal/store/review_images_test.go`:

`````go
package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// testImage is a PNG of the given width, and its hash.
func testImage(t *testing.T, width int) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:]), b.Bytes()
}

// putImage stores a PNG and returns it as the image of ref.
func putImage(t *testing.T, s *Store, ref string, width int) model.ReviewImage {
	t.Helper()
	hash, data := testImage(t, width)
	if err := s.PutImage(hash, data); err != nil {
		t.Fatal(err)
	}
	img, err := s.UseImage(hash)
	if err != nil {
		t.Fatal(err)
	}
	img.Ref = ref
	return img
}

func TestImageFiles(t *testing.T) {
	s, _ := newStore(t)
	if filepath.Base(s.ImageDir) != "review-images" {
		t.Fatalf("ImageDir = %q", s.ImageDir)
	}
	img := putImage(t, s, "a.png", 3)
	if img.Mime != "image/png" || img.Width != 3 || img.Height != 2 || !s.HasImage(img.SHA256) {
		t.Fatalf("image: %+v", img)
	}
	if _, data := testImage(t, 3); s.PutImage(img.SHA256, data) != nil { // repeating is harmless
		t.Fatal("second put failed")
	}
	for _, hash := range []string{strings.Repeat("0", 64), "../test.db", ""} {
		if _, err := s.ReadImage(hash); !errors.Is(err, ErrNotFound) {
			t.Errorf("ReadImage(%q) = %v, want ErrNotFound", hash, err)
		}
		if _, err := s.UseImage(hash); !errors.Is(err, ErrNotFound) {
			t.Errorf("UseImage(%q) = %v, want ErrNotFound", hash, err)
		}
	}
	if err := s.PutImage("../x", []byte("x")); err == nil {
		t.Error("a name that is not a hash must be refused")
	}
}

func TestReviewImagesVersionsAndRepeats(t *testing.T) {
	s, _ := newStore(t)
	a, b := putImage(t, s, "a.png", 1), putImage(t, s, "a.png", 2)
	req := reviewReq("a.md", "![a](a.png)\n")
	req.Images = []model.ReviewImage{a}
	v1 := mustCreate(t, s, req)
	if !reflect.DeepEqual(v1.Images, []model.ReviewImage{a}) {
		t.Fatalf("images: %+v", v1.Images)
	}
	if again, created, err := s.CreateReview(req); err != nil || created || again.ID != v1.ID {
		t.Fatalf("exact repeat: %+v %v %v", again, created, err)
	}
	next := model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: req.Content, Images: []model.ReviewImage{b}}
	v2, created, err := s.CreateReview(next)
	if err != nil || !created || v2.Version != 2 || v2.Images[0].SHA256 != b.SHA256 {
		t.Fatalf("v2: %+v %v %v", v2, created, err)
	}
	if retry, created, err := s.CreateReview(next); err != nil || created || retry.ID != v2.ID {
		t.Fatalf("retry of v2: %+v %v %v", retry, created, err)
	}
	next.Images = []model.ReviewImage{a}
	if _, _, err := s.CreateReview(next); !errors.Is(err, ErrReviewNotOpen) {
		t.Fatalf("v1 is superseded by other images: %v", err)
	}
	if old, err := s.GetReview(v1.ID); err != nil || old.Images[0].SHA256 != a.SHA256 {
		t.Fatalf("v1 keeps its image: %+v %v", old.Images, err)
	}
}

func TestContentHashWithoutImagesIsUnchanged(t *testing.T) {
	sum := sha256.Sum256([]byte("text"))
	if got := contentSHA("text", nil); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("contentSHA = %s", got)
	}
}

func TestTooManyImages(t *testing.T) {
	s, _ := newStore(t)
	req := reviewReq("a.md", "x")
	for i := 1; i <= 21; i++ {
		req.Images = append(req.Images, putImage(t, s, strings.Repeat("a", i)+".png", i))
	}
	_, _, err := s.CreateReview(req)
	if !errors.Is(err, ErrInvalidReview) || !strings.Contains(err.Error(), "21 different images, more than 20") {
		t.Fatalf("err = %v", err)
	}
}

func imageRows(t *testing.T, s *Store) (n int) {
	t.Helper()
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM review_images`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDeleteAndPruneDropImageRows(t *testing.T) {
	s, now := newStore(t)
	for i, path := range []string{"deleted.md", "pruned.md"} {
		req := reviewReq(path, "x")
		req.Images = []model.ReviewImage{putImage(t, s, "a.png", i+1)}
		r := mustCreate(t, s, req)
		if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := s.DeleteReview(r.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := imageRows(t, s); n != 1 {
		t.Fatalf("rows after delete = %d", n)
	}
	*now = now.Add(model.ReviewRetention + time.Hour)
	if _, err := s.PruneReviews(); err != nil {
		t.Fatal(err)
	}
	if n := imageRows(t, s); n != 0 {
		t.Fatalf("rows after prune = %d", n)
	}
}

func TestSweepImagesKeepsSharedAndRecent(t *testing.T) {
	s, now := newStore(t)
	if n, err := s.SweepImages(); err != nil || n != 0 { // no folder yet
		t.Fatalf("empty sweep = %d %v", n, err)
	}
	shared, orphan := putImage(t, s, "a.png", 1), putImage(t, s, "b.png", 2)
	var first model.Review
	for _, path := range []string{"one.md", "two.md"} {
		req := reviewReq(path, "x")
		req.Images = []model.ReviewImage{shared}
		r := mustCreate(t, s, req)
		if first.ID == 0 {
			first = r
		}
	}
	if err := os.WriteFile(filepath.Join(s.ImageDir, ".upload-1"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(s.ImageDir, ".upload-1"), *now, *now); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(23 * time.Hour)
	recent := putImage(t, s, "c.png", 3)
	if n, err := s.SweepImages(); err != nil || n != 0 {
		t.Fatalf("young files = %d %v", n, err)
	}
	*now = now.Add(2 * time.Hour)
	if _, err := s.DecideReview(first.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteReview(first.ID); err != nil { // the second review still uses shared
		t.Fatal(err)
	}
	if n, err := s.SweepImages(); err != nil || n != 2 { // orphan and the temporary file
		t.Fatalf("sweep = %d %v, want 2", n, err)
	}
	if !s.HasImage(shared.SHA256) || !s.HasImage(recent.SHA256) || s.HasImage(orphan.SHA256) {
		t.Fatal("wrong files removed")
	}
}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store ./internal/model`
Expected: FAIL, `internal/store` does not build (`undefined: model.ReviewImage`).

- [ ] **Step 3: Implement**

Modify `internal/model/review.go`:

`````diff
--- a/internal/model/review.go
+++ b/internal/model/review.go
@@ -76,6 +76,7 @@ type Review struct {
 	Blocks           []ReviewBlock      `json:"blocks,omitempty"`
 	Annotations      []ReviewAnnotation `json:"annotations,omitempty"`
 	Answers          []ReviewAnswer     `json:"answers,omitempty"`
+	Images           []ReviewImage      `json:"images,omitempty"`
 	// UndeliveredFeedback is set only in the answer to publishing a new version over one that was
 	// still open: the comments and answers the user had given on it, which no revision task ever got.
 	UndeliveredFeedback string `json:"undelivered_feedback,omitempty"`
@@ -91,6 +92,25 @@ type ReviewBlock struct {
 	HTML      string `json:"html"`
 }
 
+// ReviewImage is a stored image: one reference of a review, or the answer to an upload (no Ref).
+type ReviewImage struct {
+	Ref    string `json:"ref,omitempty"` // as written in the document
+	SHA256 string `json:"sha256"`
+	Mime   string `json:"mime"`
+	Width  int    `json:"width"`
+	Height int    `json:"height"`
+	URL    string `json:"url,omitempty"` // filled by the API, never by the store
+}
+
+// ImageHashes maps each reference to its file hash.
+func ImageHashes(images []ReviewImage) map[string]string {
+	out := make(map[string]string, len(images))
+	for _, i := range images {
+		out[i.Ref] = i.SHA256
+	}
+	return out
+}
+
 // ReviewAnnotation is a comment or a deletion anchored to a text range of one review version.
 type ReviewAnnotation struct {
 	ID          int64     `json:"id"`
@@ -153,6 +173,7 @@ type CreateReviewRequest struct {
 	DiffSummary      string // computed by the caller; the store does not diff
 	Attention        string // badge | buzz | silent; anything else becomes buzz (spec D6)
 	Content          string
+	Images           []ReviewImage // files already stored (Store.UseImage), one per reference
 }
 
 // AnnotationInput is the body of POST /api/reviews/{id}/annotations.
`````

Create `internal/store/review_images.go`:

`````go
package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
)

// imageGrace protects a file that was uploaded for a review that has not been created yet.
const imageGrace = 24 * time.Hour

var imageHashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// imagePath is the file of hash, or ErrNotFound for anything that is not a SHA-256, so a
// request can never name another path.
func (s *Store) imagePath(hash string) (string, error) {
	if !imageHashRe.MatchString(hash) {
		return "", ErrNotFound
	}
	return filepath.Join(s.ImageDir, hash), nil
}

// PutImage stores data under hash, which the caller has checked against it. Storing it again
// renews its time.
func (s *Store) PutImage(hash string, data []byte) error {
	path, err := s.imagePath(hash)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.ImageDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.ImageDir, ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // nothing is left to remove once renamed
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	now := s.Now()
	if err := os.Chtimes(tmp.Name(), now, now); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ReadImage returns a stored file, or ErrNotFound.
func (s *Store) ReadImage(hash string) ([]byte, error) {
	path, err := s.imagePath(hash)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return data, err
}

// HasImage reports whether the file of hash is on disk: the folder is not backed up.
func (s *Store) HasImage(hash string) bool {
	path, err := s.imagePath(hash)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// UseImage describes a stored file that a new review is about to link, and renews its time so
// the sweep leaves it alone meanwhile. ErrNotFound when it was never uploaded.
func (s *Store) UseImage(hash string) (model.ReviewImage, error) {
	data, err := s.ReadImage(hash)
	if err != nil {
		return model.ReviewImage{}, err
	}
	mime, width, height, err := review.CheckImage(data)
	if err != nil {
		return model.ReviewImage{}, err
	}
	path, err := s.imagePath(hash)
	if err != nil {
		return model.ReviewImage{}, err
	}
	now := s.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		return model.ReviewImage{}, err
	}
	return model.ReviewImage{SHA256: hash, Mime: mime, Width: width, Height: height}, nil
}

// listReviewImages returns a review's images by reference, without URL.
func (s *Store) listReviewImages(reviewID int64) ([]model.ReviewImage, error) {
	rows, err := s.db.Query(`SELECT ref, sha256, mime, width, height FROM review_images WHERE review_id=? ORDER BY ref`, reviewID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ReviewImage
	for rows.Next() {
		var i model.ReviewImage
		if err := rows.Scan(&i.Ref, &i.SHA256, &i.Mime, &i.Width, &i.Height); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// SweepImages deletes every file in ImageDir that no review uses and that is more than
// imageGrace old (abandoned temporary files included), and returns how many it removed.
func (s *Store) SweepImages() (int, error) {
	entries, err := os.ReadDir(s.ImageDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cutoff := s.Now().Add(-imageGrace)
	n := 0
	for _, e := range entries {
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) { // an upload's temporary file, renamed meanwhile
			continue
		}
		if err != nil {
			return n, err
		}
		if e.IsDir() || info.ModTime().After(cutoff) {
			continue
		}
		var used bool
		if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM review_images WHERE sha256=?)`, e.Name()).Scan(&used); err != nil {
			return n, err
		}
		if used {
			continue
		}
		if err := os.Remove(filepath.Join(s.ImageDir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return n, err
		}
		n++
	}
	return n, nil
}
`````

Modify `internal/store/reviews.go`:

`````diff
--- a/internal/store/reviews.go
+++ b/internal/store/reviews.go
@@ -6,11 +6,14 @@ import (
 	"encoding/hex"
 	"errors"
 	"fmt"
+	"maps"
+	"slices"
 	"strings"
 	"time"
 	"unicode/utf8"
 
 	"claudio/internal/model"
+	"claudio/internal/review"
 )
 
 // ErrReviewNotOpen is returned when a review that must be open (to annotate it, decide it or
@@ -87,6 +90,17 @@ CREATE TABLE IF NOT EXISTS review_answers (
 	updated_at INTEGER NOT NULL,
 	PRIMARY KEY (review_id, block)
 );
+
+CREATE TABLE IF NOT EXISTS review_images (
+	review_id INTEGER NOT NULL REFERENCES reviews(id) ON DELETE CASCADE,
+	ref TEXT NOT NULL,
+	sha256 TEXT NOT NULL,
+	mime TEXT NOT NULL,
+	width INTEGER NOT NULL,
+	height INTEGER NOT NULL,
+	PRIMARY KEY (review_id, ref)
+);
+CREATE INDEX IF NOT EXISTS review_images_sha ON review_images(sha256);
 `
 
 // migrateReviews creates the review tables. Safe to run on every Open.
@@ -128,6 +142,13 @@ func validateReview(req model.CreateReviewRequest) error {
 	case len(req.Content) > model.MaxReviewContent:
 		return fmt.Errorf("%w: content is over %d bytes", ErrInvalidReview, model.MaxReviewContent)
 	}
+	files := map[string]bool{}
+	for _, i := range req.Images {
+		files[i.SHA256] = true
+	}
+	if len(files) > review.MaxImages {
+		return fmt.Errorf("%w: the document has %d different images, more than %d", ErrInvalidReview, len(files), review.MaxImages)
+	}
 	return nil
 }
 
@@ -142,8 +163,7 @@ func (s *Store) CreateReview(req model.CreateReviewRequest) (model.Review, bool,
 	req.Path = strings.TrimSpace(req.Path)
 	req.Title = strings.TrimSpace(req.Title)
 	req.Attention = reviewAttention(req.Attention)
-	sum := sha256.Sum256([]byte(req.Content))
-	sha := hex.EncodeToString(sum[:])
+	sha := contentSHA(req.Content, req.Images)
 
 	var id int64
 	created := true
@@ -213,6 +233,12 @@ func (s *Store) CreateReview(req model.CreateReviewRequest) (model.Review, bool,
 			return err
 		}
 		id, _ = res.LastInsertId()
+		for _, i := range req.Images {
+			if _, err := tx.db.Exec(`INSERT INTO review_images(review_id, ref, sha256, mime, width, height) VALUES(?,?,?,?,?,?)`,
+				id, i.Ref, i.SHA256, i.Mime, i.Width, i.Height); err != nil {
+				return err
+			}
+		}
 		if req.TaskID != nil {
 			_, err = tx.db.Exec(`UPDATE tasks SET approval_status=? WHERE id=? AND approval_status=''`, model.TaskApprovalPending, *req.TaskID)
 		}
@@ -225,6 +251,18 @@ func (s *Store) CreateReview(req model.CreateReviewRequest) (model.Review, bool,
 	return r, created, err
 }
 
+// contentSHA identifies what a version shows: its text and its images. Without images it is the
+// hash of the text alone, so reviews stored before images existed still match.
+func contentSHA(content string, images []model.ReviewImage) string {
+	h := sha256.New()
+	h.Write([]byte(content))
+	hashes := model.ImageHashes(images)
+	for _, ref := range slices.Sorted(maps.Keys(hashes)) {
+		fmt.Fprintf(h, "\x00%s\x00%s", ref, hashes[ref])
+	}
+	return hex.EncodeToString(h.Sum(nil))
+}
+
 func cmpOr(a, b string) string {
 	if a != "" {
 		return a
@@ -267,7 +305,7 @@ func (s *Store) queryReviews(where string, args ...any) ([]model.Review, error)
 	return out, rows.Err()
 }
 
-// GetReview returns one review with its Content, Annotations (document order) and Answers, or ErrNotFound.
+// GetReview returns one review with its Content, Annotations (document order), Answers and Images, or ErrNotFound.
 func (s *Store) GetReview(id int64) (model.Review, error) {
 	rs, err := s.queryReviews(`WHERE r.id=?`, id)
 	if err != nil {
@@ -286,6 +324,9 @@ func (s *Store) GetReview(id int64) (model.Review, error) {
 	if r.Answers, err = s.ListAnswers(id); err != nil {
 		return model.Review{}, err
 	}
+	if r.Images, err = s.listReviewImages(id); err != nil {
+		return model.Review{}, err
+	}
 	return r, nil
 }
 
`````

Modify `internal/store/store.go`:

`````diff
--- a/internal/store/store.go
+++ b/internal/store/store.go
@@ -46,6 +46,8 @@ type Store struct {
 	AppFolders func() ([]string, error)
 	// NewTaskHold is how long CreateTaskOnce keeps a new task on hold; 0 is not at all.
 	NewTaskHold time.Duration
+	// ImageDir holds the bytes of review images, one file per SHA-256, beside the database.
+	ImageDir string
 }
 
 // querier is what store methods need to talk to SQLite: the database, or a transaction.
@@ -78,7 +80,7 @@ func (s *Store) inTx(fn func(tx *Store) error) error {
 		return err
 	}
 	defer tx.Rollback()
-	if err := fn(&Store{db: tx, Now: s.Now, AppFolders: s.AppFolders, NewTaskHold: s.NewTaskHold}); err != nil {
+	if err := fn(&Store{db: tx, Now: s.Now, AppFolders: s.AppFolders, NewTaskHold: s.NewTaskHold, ImageDir: s.ImageDir}); err != nil {
 		return err
 	}
 	return tx.Commit()
@@ -129,7 +131,8 @@ func Open(path string) (*Store, error) {
 		db.Close()
 		return nil, fmt.Errorf("schema: %w", err)
 	}
-	s := &Store{db: db, pool: db, Now: time.Now, NewTaskHold: model.NewTaskHold}
+	s := &Store{db: db, pool: db, Now: time.Now, NewTaskHold: model.NewTaskHold,
+		ImageDir: filepath.Join(filepath.Dir(path), "review-images")}
 	if err := s.migrateTasks(); err != nil {
 		db.Close()
 		return nil, err
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/model/review.go internal/store/review_images.go internal/store/review_images_test.go internal/store/reviews.go internal/store/store.go; go test ./internal/store ./internal/model`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/model/review.go internal/store/review_images.go internal/store/review_images_test.go internal/store/reviews.go internal/store/store.go
git commit -m "store: keep review images and sweep unused files" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

## Task 5: API: upload and serving

Both routes sit behind `api.PrivateOnly` with everything else, because `main.go` wraps the whole handler. The upload ignores `Content-Type`.

**Files:**
- Create: `internal/api/review_images.go`
- Modify: `internal/api/reviews.go`
- Create: `internal/api/review_images_test.go`

**Interfaces:**
- Consumes: `Store.PutImage`, `Store.ReadImage`, `review.CheckImage`, `review.ImageType`.
- Produces: the two routes, `reviewImagesPath`.

- [ ] **Step 1: Write the failing tests**

Create `internal/api/review_images_test.go`:

`````go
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
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api`
Expected: FAIL, `TestUploadReviewImage` and `TestServeReviewImage` fail decoding the router's plain `404 page not found`.

- [ ] **Step 3: Implement**

Create `internal/api/review_images.go`:

`````go
package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/store"
)

const reviewImagesPath = "/api/review-images/"

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// putReviewImage is PUT /api/review-images/{sha256} with the file as the body. Repeating it is
// harmless. It never answers 404: a publisher reads 404 as a server too old to store images.
func (s *Server) putReviewImage(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("sha256")
	if !sha256Re.MatchString(hash) {
		writeErr(w, 400, "the image address must end in the file's SHA-256 in lowercase hex")
		return
	}
	var body bytes.Buffer
	if _, err := body.ReadFrom(http.MaxBytesReader(w, r.Body, review.MaxImageBytes)); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("image is over %d MiB", review.MaxImageBytes>>20))
			return
		}
		writeErr(w, 400, "read image: "+err.Error())
		return
	}
	data := body.Bytes()
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != hash {
		writeErr(w, 422, "the body does not match its SHA-256")
		return
	}
	mime, width, height, err := review.CheckImage(data)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	if err := s.Store.PutImage(hash, data); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, model.ReviewImage{SHA256: hash, Mime: mime, Width: width, Height: height,
		URL: s.ReviewBaseURL + reviewImagesPath + hash})
}

// getReviewImage serves a stored file. The content of a hash never changes, hence the cache;
// the policy keeps the file from ever running a script on the page's origin.
func (s *Server) getReviewImage(w http.ResponseWriter, r *http.Request) {
	data, err := s.Store.ReadImage(r.PathValue("sha256"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "image not found")
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	h := w.Header()
	h.Set("Content-Type", review.ImageType(data))
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Referrer-Policy", "no-referrer")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}
`````

Modify `internal/api/reviews.go`:

`````diff
--- a/internal/api/reviews.go
+++ b/internal/api/reviews.go
@@ -30,6 +30,8 @@ func (s *Server) mountReviews(mux *http.ServeMux) {
 	mux.HandleFunc("PUT /api/reviews/{id}/answers/{block}", jsonOnly(s.putAnswer))
 	mux.HandleFunc("POST /api/reviews/{id}/decision", jsonOnly(s.decideReview))
 	mux.HandleFunc("DELETE /api/reviews/{id}", s.deleteReview)
+	mux.HandleFunc("PUT /api/review-images/{sha256}", s.putReviewImage)
+	mux.HandleFunc("GET /api/review-images/{sha256}", s.getReviewImage)
 }
 
 // jsonOnly rejects a request whose Content-Type is not application/json (spec section 12).
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/api/review_images.go internal/api/review_images_test.go internal/api/reviews.go; go test ./internal/api`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/api/review_images.go internal/api/review_images_test.go internal/api/reviews.go
git commit -m "api: upload and serve review images" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

## Task 6: API: create and show reviews with images

The live-review comparison includes the image hashes, so identical text with a redrawn image publishes v2, and each version keeps its own rows. `fullReview` also backs the 409 of a stale decision, so that answer gets images too.

**Files:**
- Modify: `internal/api/review_images.go`
- Modify: `internal/api/review_publish.go`
- Modify: `internal/api/reviews.go`
- Modify: `internal/model/review.go`
- Modify: `internal/api/review_images_test.go`

**Interfaces:**
- Consumes: `review.Images`, `review.RenderImages`, `review.ChangedImages`, `Store.UseImage`, `Store.HasImage`.
- Produces: `PostReviewRequest.Images`, `images` on create and on the full review.

- [ ] **Step 1: Write the failing tests**

Modify `internal/api/review_images_test.go`:

`````diff
--- a/internal/api/review_images_test.go
+++ b/internal/api/review_images_test.go
@@ -9,8 +9,12 @@ import (
 	"image/png"
 	"io"
 	"net/http"
+	"os"
+	"path/filepath"
 	"strings"
 	"testing"
+
+	"claudio/internal/model"
 )
 
 func testPNG(t *testing.T, width int) (string, []byte) {
@@ -111,3 +115,89 @@ func TestServeReviewImage(t *testing.T) {
 		t.Errorf("unknown hash: %d", code)
 	}
 }
+
+const imageSpec = "# Spec\n\n![The list](images/list.png)\n"
+
+func imageBody(content string, images map[string]string) map[string]any {
+	b := newReviewBody(content)
+	b["images"] = images
+	return b
+}
+
+func TestCreateReviewWithImages(t *testing.T) {
+	e := newReviewEnv(t)
+	a, b := e.upload(t, 3), e.upload(t, 4)
+	var v1, again, v2, got model.Review
+	first := imageBody(imageSpec, map[string]string{"images/list.png": a, "not/in/the/document.png": b})
+	if c := e.call(t, "POST", "/api/reviews", first, &v1); c != 201 {
+		t.Fatalf("create: %d", c)
+	}
+	if v1.Images != nil {
+		t.Fatalf("a create answer carries no bodies: %+v", v1.Images)
+	}
+	if c := e.call(t, "POST", "/api/reviews", first, &again); c != 200 || again.ID != v1.ID {
+		t.Fatalf("exact repeat: %d %+v", c, again)
+	}
+	e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, &got)
+	want := model.ReviewImage{Ref: "images/list.png", SHA256: a, Mime: "image/png", Width: 3, Height: 2, URL: "/api/review-images/" + a}
+	if len(got.Images) != 1 || got.Images[0] != want {
+		t.Fatalf("images: %+v", got.Images)
+	}
+	if html := got.Blocks[1].HTML; !strings.Contains(html, `src="/api/review-images/`+a+`" alt="The list" data-ref="images/list.png" width="3" height="2"`) {
+		t.Fatalf("html: %s", html)
+	}
+	// The same text with a redrawn image is a new version, and each version keeps its own.
+	if c := e.call(t, "POST", "/api/reviews", imageBody(imageSpec, map[string]string{"images/list.png": b}), &v2); c != 201 || v2.Version != 2 {
+		t.Fatalf("v2: %d %+v", c, v2)
+	}
+	if v2.DiffSummary != "1 image changed" {
+		t.Fatalf("diff summary %q", v2.DiffSummary)
+	}
+	e.call(t, "GET", "/api/reviews/"+itoa(v1.ID), nil, &got)
+	if got.Images[0].SHA256 != a {
+		t.Fatalf("v1 changed: %+v", got.Images)
+	}
+}
+
+func TestCreateReviewUnknownImage(t *testing.T) {
+	e := newReviewEnv(t)
+	var out map[string]string
+	body := imageBody(imageSpec, map[string]string{"images/list.png": strings.Repeat("0", 64)})
+	if c := e.call(t, "POST", "/api/reviews", body, &out); c != 422 {
+		t.Fatalf("create: %d %v", c, out)
+	}
+	want := `invalid review: unknown image for "images/list.png": send it with PUT /api/review-images/{sha256} first`
+	if out["error"] != want {
+		t.Fatalf("error %q", out["error"])
+	}
+	var all []model.Review
+	if e.call(t, "GET", "/api/reviews", nil, &all); len(all) != 0 {
+		t.Fatalf("a review was created: %+v", all)
+	}
+}
+
+// An old publisher sends no images, and a lost image folder leaves old reviews readable.
+func TestReviewWithMissingImage(t *testing.T) {
+	e := newReviewEnv(t)
+	var old, got model.Review
+	if c := e.call(t, "POST", "/api/reviews", newReviewBody(imageSpec), &old); c != 201 {
+		t.Fatalf("no images key: %d", c)
+	}
+	e.call(t, "GET", "/api/reviews/"+itoa(old.ID), nil, &got)
+	if got.Images != nil || !strings.Contains(got.Blocks[1].HTML, `class="img-missing"`) {
+		t.Fatalf("old publisher: %+v %s", got.Images, got.Blocks[1].HTML)
+	}
+
+	hash := e.upload(t, 3)
+	body := imageBody(imageSpec, map[string]string{"images/list.png": hash})
+	body["path"] = "docs/other.md"
+	var made, lost model.Review
+	e.call(t, "POST", "/api/reviews", body, &made)
+	if err := os.Remove(filepath.Join(e.st.ImageDir, hash)); err != nil {
+		t.Fatal(err)
+	}
+	e.call(t, "GET", "/api/reviews/"+itoa(made.ID), nil, &lost)
+	if lost.Images != nil || !strings.Contains(lost.Blocks[1].HTML, `class="img-missing"`) {
+		t.Fatalf("lost file: %+v %s", lost.Images, lost.Blocks[1].HTML)
+	}
+}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api`
Expected: FAIL, `TestCreateReviewWithImages` (`images: []`) and `TestCreateReviewUnknownImage` (the create succeeds).

- [ ] **Step 3: Implement**

Modify `internal/api/review_images.go`:

`````diff
--- a/internal/api/review_images.go
+++ b/internal/api/review_images.go
@@ -6,8 +6,10 @@ import (
 	"encoding/hex"
 	"errors"
 	"fmt"
+	"maps"
 	"net/http"
 	"regexp"
+	"slices"
 	"strconv"
 	"time"
 
@@ -77,3 +79,32 @@ func (s *Server) getReviewImage(w http.ResponseWriter, r *http.Request) {
 	h.Set("Referrer-Policy", "no-referrer")
 	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
 }
+
+// linkedImages turns the images of a create request into what the store links: the references
+// content really has, each with its stored file. A hash that was never uploaded is refused.
+func (s *Server) linkedImages(content string, sent map[string]string) ([]model.ReviewImage, error) {
+	if len(sent) == 0 {
+		return nil, nil
+	}
+	local := map[string]bool{}
+	for _, i := range review.Images(content) {
+		if i.Kind == review.RefLocal {
+			local[i.Ref] = true
+		}
+	}
+	var out []model.ReviewImage
+	for _, ref := range slices.Sorted(maps.Keys(sent)) {
+		img, err := s.Store.UseImage(sent[ref])
+		if errors.Is(err, store.ErrNotFound) {
+			return nil, fmt.Errorf("%w: unknown image for %q: send it with PUT %s{sha256} first", store.ErrInvalidReview, ref, reviewImagesPath)
+		}
+		if err != nil {
+			return nil, err
+		}
+		if local[ref] {
+			img.Ref = ref
+			out = append(out, img)
+		}
+	}
+	return out, nil
+}
`````

Modify `internal/api/review_publish.go`:

`````diff
--- a/internal/api/review_publish.go
+++ b/internal/api/review_publish.go
@@ -11,7 +11,7 @@ import (
 
 // brief is r without the heavy fields: what events, lists and create answers carry.
 func brief(r model.Review) model.Review {
-	r.Content, r.Blocks, r.Annotations, r.Answers = "", nil, nil, nil
+	r.Content, r.Blocks, r.Annotations, r.Answers, r.Images = "", nil, nil, nil, nil
 	return r
 }
 
`````

Modify `internal/api/reviews.go`:

`````diff
--- a/internal/api/reviews.go
+++ b/internal/api/reviews.go
@@ -4,6 +4,7 @@ import (
 	"encoding/json"
 	"errors"
 	"io"
+	"maps"
 	"mime"
 	"net/http"
 	"reflect"
@@ -91,13 +92,25 @@ func (s *Server) withURL(r model.Review) model.Review {
 	return r
 }
 
-// fullReview is GET /api/reviews/{id}'s answer: the stored review, its rendered blocks and its URL.
+// fullReview is GET /api/reviews/{id}'s answer: the stored review, its rendered blocks, its
+// images and its URL. An image whose file is gone is left out, so the page says it is missing.
 func (s *Server) fullReview(id int64) (model.Review, error) {
 	r, err := s.Store.GetReview(id)
 	if err != nil {
 		return model.Review{}, err
 	}
-	blocks, err := review.Render(r.Content)
+	stored := map[string]review.ImageSource{}
+	images := r.Images[:0]
+	for _, i := range r.Images {
+		if !s.Store.HasImage(i.SHA256) {
+			continue
+		}
+		stored[i.Ref] = review.ImageSource{URL: reviewImagesPath + i.SHA256, Width: i.Width, Height: i.Height}
+		i.URL = s.ReviewBaseURL + reviewImagesPath + i.SHA256
+		images = append(images, i)
+	}
+	r.Images = images
+	blocks, err := review.RenderImages(r.Content, stored)
 	if err != nil {
 		return model.Review{}, err
 	}
@@ -204,6 +217,8 @@ type createReviewBody struct {
 	ChangeSummary string `json:"change_summary"`
 	Attention     string `json:"attention"`
 	Content       string `json:"content"`
+	// Images maps a reference in Content to the SHA-256 of an uploaded file.
+	Images map[string]string `json:"images"`
 }
 
 // createReview stores v1 of a document, or publishes the next version of one (spec sections 4, 6, 8).
@@ -225,6 +240,12 @@ func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
 		// The next version must keep the ORIGINATING task so approving it approves that task.
 		req.TaskID = nil
 	}
+	images, err := s.linkedImages(body.Content, body.Images)
+	if err != nil {
+		reviewErr(w, err)
+		return
+	}
+	req.Images = images
 	var prev *model.Review
 	if body.ReviewID != nil {
 		p, err := s.Store.GetReview(*body.ReviewID)
@@ -242,7 +263,7 @@ func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
 			reviewErr(w, err)
 			return
 		}
-		if p.Content == body.Content {
+		if p.Content == body.Content && maps.Equal(model.ImageHashes(p.Images), model.ImageHashes(images)) {
 			s.writeRepeatedPublish(w, p)
 			return
 		}
@@ -253,7 +274,9 @@ func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
 		req.Title = defaultTitle(body.Content, body.Path)
 	}
 	if prev != nil {
-		req.DiffSummary = review.Summarize(prev.Content, body.Content).String()
+		summary := review.Summarize(prev.Content, body.Content)
+		summary.ImagesChanged = review.ChangedImages(model.ImageHashes(prev.Images), model.ImageHashes(images))
+		req.DiffSummary = summary.String()
 	}
 	// The linked task before the review is stored: a new version inherits the previous one's.
 	taskID := req.TaskID
`````

Modify `internal/model/review.go`:

`````diff
--- a/internal/model/review.go
+++ b/internal/model/review.go
@@ -254,4 +254,7 @@ type PostReviewRequest struct {
 	ChangeSummary string `json:"change_summary,omitempty"`
 	Attention     string `json:"attention,omitempty"`
 	Content       string `json:"content"`
+	// Images maps each local reference, as written in Content, to the SHA-256 of a file sent
+	// before with PUT /api/review-images/{sha256}. An older server ignores it.
+	Images map[string]string `json:"images,omitempty"`
 }
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal/api/review_images.go internal/api/review_images_test.go internal/api/review_publish.go internal/api/reviews.go internal/model/review.go; go test ./internal/api`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add internal/api/review_images.go internal/api/review_images_test.go internal/api/review_publish.go internal/api/reviews.go internal/model/review.go
git commit -m "api: create and show reviews with images" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

## Task 7: Daily sweep

The job that prunes old reviews then deletes the files nothing uses. Deleting a review by hand leaves its files for the next run.

**Files:**
- Modify: `cmd/claudio-server/main.go`
- Modify: `cmd/claudio-server/main_test.go`

**Interfaces:**
- Consumes: `Store.PruneReviews`, `Store.SweepImages`.
- Produces: `pruneReviews(st) func() (int, error)`.

- [ ] **Step 1: Write the failing tests**

Modify `cmd/claudio-server/main_test.go`:

`````diff
--- a/cmd/claudio-server/main_test.go
+++ b/cmd/claudio-server/main_test.go
@@ -2,6 +2,7 @@ package main
 
 import (
 	"path/filepath"
+	"strings"
 	"testing"
 	"time"
 
@@ -86,3 +87,22 @@ func TestBackfillConflictFixesAtStartIsIdempotent(t *testing.T) {
 		t.Fatalf("backfill duplicated the fix: %+v", fixes)
 	}
 }
+
+func TestDailyPruneSweepsReviewImages(t *testing.T) {
+	st, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
+	if err != nil {
+		t.Fatal(err)
+	}
+	defer st.Close()
+	hash := strings.Repeat("a", 64)
+	if err := st.PutImage(hash, []byte("unused")); err != nil {
+		t.Fatal(err)
+	}
+	st.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
+	if n, err := pruneReviews(st)(); err != nil || n != 0 {
+		t.Fatalf("prune = %d %v", n, err)
+	}
+	if st.HasImage(hash) {
+		t.Fatal("the unused file was not swept")
+	}
+}
`````

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./cmd/claudio-server`
Expected: FAIL, `cmd/claudio-server` does not build (`undefined: pruneReviews`).

- [ ] **Step 3: Implement**

Modify `cmd/claudio-server/main.go`:

`````diff
--- a/cmd/claudio-server/main.go
+++ b/cmd/claudio-server/main.go
@@ -76,7 +76,7 @@ func main() {
 	}
 	log.Printf("claudio-server listening on %s (agent cap: the max_agents setting, else CLAUDIO_MAX_AGENTS=%s, else %d; the orchestrator counts as one)", *addr, envCap, api.DefaultMaxAgents)
 	go srv.ReleaseHolds(context.Background())
-	go pruneEvery(24*time.Hour, nil, st.PruneReviews)
+	go pruneEvery(24*time.Hour, nil, pruneReviews(st))
 	log.Fatal(http.ListenAndServe(*addr, api.PrivateOnly(srv.Handler())))
 }
 
@@ -128,6 +128,21 @@ func maxAgentsFromEnv(getenv func(string) string) (int, error) {
 	return n, nil
 }
 
+// pruneReviews is the daily job: old reviews go, then the image files nothing uses any more.
+func pruneReviews(st *store.Store) func() (int, error) {
+	return func() (int, error) {
+		n, err := st.PruneReviews()
+		if err != nil {
+			return n, err
+		}
+		files, err := st.SweepImages()
+		if files > 0 {
+			log.Printf("deleted %d unused review image(s)", files)
+		}
+		return n, err
+	}
+}
+
 // pruneEvery runs prune now and then every interval until stop is closed, logging what it removed.
 func pruneEvery(interval time.Duration, stop <-chan struct{}, prune func() (int, error)) {
 	t := time.NewTicker(interval)
`````

- [ ] **Step 4: Run the tests**

Run: `gofmt -l cmd/claudio-server/main.go cmd/claudio-server/main_test.go; go test ./cmd/claudio-server`
Expected: no file listed by `gofmt`, every package `ok`.

- [ ] **Step 5: Commit**

`````bash
git add cmd/claudio-server/main.go cmd/claudio-server/main_test.go
git commit -m "server: sweep unused review images daily" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

## Task 8: Labels for images that cannot be shown

The page is phase 3's, but the server's new HTML needs three rules as soon as it is deployed: without them a missing or web image is invisible (today it shows a broken image with its alt text), and `height="…"` would stretch a scaled-down picture on a phone. Phase 3 may restyle them.

**Files:**
- Modify: `internal/api/reviewui/web/review.css`

**Interfaces:**
- Consumes: the classes of Task 2.
- Produces: `.img-missing`, `.img-web`, `height: auto` on block images.

- [ ] **Step 1: Implement**

Modify `internal/api/reviewui/web/review.css`:

`````diff
--- a/internal/api/reviewui/web/review.css
+++ b/internal/api/reviewui/web/review.css
@@ -70,7 +70,11 @@ textarea { font: inherit; width: 100%; color: var(--fg); background: var(--bg);
 .blk-body table { border-collapse: collapse; display: block; overflow-x: auto; }
 .blk-body th, .blk-body td { border: 1px solid var(--line); padding: 4px 8px; }
 .blk-body blockquote { margin: 0; padding-left: 12px; border-left: 3px solid var(--line); color: var(--muted); }
-.blk-body img { max-width: 100%; }
+.blk-body img { max-width: 100%; height: auto; }
+/* images the server cannot show (internal/review/images.go); the label adds no text to the block */
+.img-missing, .img-web { display: inline-block; padding: 4px 10px; border: 1px dashed var(--line); border-radius: 8px; }
+.img-missing::before { content: "Image not available: " attr(data-alt); color: var(--muted); }
+.img-web::before { content: "Web image: " attr(data-alt); }
 
 /* questions (web/questions.js): each option is a full-width row, large enough to tap */
 .question { border: 1px solid var(--line); border-radius: 10px; padding: 10px 12px 12px; margin: 0.6em 0; background: var(--panel); }
`````

- [ ] **Step 2: Run the tests**

Run: `go test ./internal/api/reviewui/...`
Expected: every package `ok`.

- [ ] **Step 3: Try it with hand-made requests (the phase's "done when")**

Save this outside the repository as `/tmp/review-images-smoke.sh` and run `SHOT=/tmp/review-images.png bash /tmp/review-images-smoke.sh` from the repository root. It uses its own database and port 47909, not the live server.

`````bash
set -eu
dir=$(mktemp -d)
go build -o "$dir/server" ./cmd/claudio-server
"$dir/server" -addr 127.0.0.1:47909 -db "$dir/claudio.db" >"$dir/server.log" 2>&1 &
pid=$!
trap 'kill $pid' EXIT
sleep 1
base=http://127.0.0.1:47909
magick -size 780x400 gradient:orange-purple "$dir/a.png"
hash=$(sha256sum "$dir/a.png" | cut -d' ' -f1)
curl -sS -X PUT --data-binary "@$dir/a.png" "$base/api/review-images/$hash"
id=$(curl -sS "$base/api/reviews" -H 'Content-Type: application/json' \
  -d "{\"app\":\"claudio\",\"path\":\"docs/x.md\",\"content\":\"# Images\\n\\n![Gradient](images/a.png)\\n\\n![Gone](gone.png)\\n\",\"images\":{\"images/a.png\":\"$hash\"}}" | jq .id)
curl -sS "$base/api/reviews/$id" | jq '{images, html: [.blocks[].html]}'
curl -sSI -X GET "$base/api/review-images/$hash"
ls "$dir/review-images"
echo "page: $base/r/$id"
if command -v chromium >/dev/null; then
  chromium --headless --hide-scrollbars --window-size=390,700 --virtual-time-budget=4000 --screenshot="${SHOT:-$dir/page.png}" "$base/r/$id" 2>/dev/null
fi
`````

Expected: the upload answers `"width":780,"height":400`; the review JSON lists `images/a.png` with its `url`, an `<img class="review-img" …>` and a `<span class="img-missing" …>`; the headers show `Content-Type: image/png`, `nosniff`, `private, max-age=31536000, immutable` and `default-src 'none'; sandbox`. Open the screenshot with the Read tool: an orange-to-purple picture in proportion, then a dashed box reading "Image not available: Gone".

- [ ] **Step 4: Commit**

`````bash
git add internal/api/reviewui/web/review.css
git commit -m "reviewui: label images that cannot be shown" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

## Self-Review

| Spec | Task |
|---|---|
| §3 references (relative, absolute, web, `data:`, code blocks, fences) | 1, 2. Resolving and percent-decoding paths is phase 2 |
| §3 limits the server checks (format, size, dimensions, count, not empty) | 1, 4, 5. Extension, location and regular file are phase 2 |
| §4 upload, storage, table, cascade, cleanup, serving, rendering | 4, 5, 6, 7 |
| §5 `content_sha256`, comparison, change summary, versions keep images | 3, 4, 6 |
| §5 images in review responses, old client with new server | 6 |
| §9 server tests (`review`, `store`, `api`) | 1 to 7 |

Deployment is not part of this plan's tasks. The spec needs this phase deployed before phase 2 merges.
