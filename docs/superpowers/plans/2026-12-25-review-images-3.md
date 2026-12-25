# Review Images, Phase 3 (Page) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The review page shows a question's images as cards, opens any image in a full-screen viewer that can pick the option, and takes comments on images.

**Architecture:** The server already renders the `<img>`, missing and web boxes (phase 1). `web/images.js` wraps each image in a button, marks cards and owns image comments; `web/viewer.js` is the full-screen view and holds only a block id and a number, so redraws cannot break it. No API, database or CSP change.

**Tech Stack:** Hand-written browser JavaScript and CSS embedded by Go, `node --test` with stub pages, the dev server in `internal/api/reviewui/devserver`. No new dependency. `web/dist` and `frontend/` are not touched.

**Spec:** `docs/superpowers/specs/2026-12-25-review-images-design.md`: phase 3 of section 10, section 6, the placeholder and link rules of section 4, the page tests of section 9.

## Global Constraints

- **Phase 1 must be merged first** (`docs/superpowers/plans/2026-12-25-review-images-1.md`). Phase 2 is not needed.
- The page's CSP does not change. No inline script, style or handler; setting a style property from a script is allowed.
- Nothing added inside a `.blk-body` may hold a text node: comment and find offsets are counted in its `textContent`.
- Tapping an image never changes the pick.
- Cards: one per row on a phone, two from a window width of 700px, images at most `60vh` high, never enlarged, in proportion, with a thin border.
- The quote of an image comment is `Image REF: ALT`, with `REF` as written in the document.
- Documents without images must look and behave as before.

## File Structure

| File | What it is for |
|---|---|
| `web/images.js` (new) | Buttons around images, card class, sizes, comment quote, outlines |
| `web/viewer.js` (new) | The full-screen viewer and its keys |
| `web/doc.js`, `web/questions.js`, `web/main.js`, `web/panel.js` | Small hooks: wiring, `RV.choose`, no redraw while viewing, scrolling to a commented image |
| `web/review.css`, `web/review.html`, `reviewui_test.go` | Styles, script tags, Go checks |
| `devserver/main.go` | Serves the images of a `-doc` document |
| `docs/examples/sample-doc-with-images.md` and `images/` | The sample, with committed PNGs |

All `web/`, `jstest/` and `devserver/` paths are under `internal/api/reviewui/`.

## Interfaces

| Name | Meaning |
|---|---|
| `RV.wireImages(body, block, index)`, `RV.resetImages()` | Called by `renderDoc` |
| `RV.imagesOf(blockId)` | `[{block, index, n, pos, src, alt, width, height, quote, option, caption}]`; `option` is `null` outside a question |
| `RV.markImages()`, `RV.commentImage(item)` | Outline commented images; open the comment box (`false` if one is already open) |
| `RV.chosen(block, option)`, `RV.choose(block, option)` | Read and toggle a pick |
| `RV.openViewer(block, n)`, `RV.viewing()`, `RV.syncViewer()` | The viewer |

An image comment is an ordinary annotation on the image's block with `start_offset == end_offset` (the image's position in the block's text). The empty range marks no text; `-1` would have highlighted the whole block.

## Choices the spec left open

- **An image inside a link** (`[![a](a.png)](url)`) stays a link: no button, no viewer.
- **A missing image in an option** still makes the question cards; its box picks the option like the rest of the card.
- **A `data:` image** is quoted as `Image (inline): ALT`.
- **Comment in the viewer** closes it, then opens the comment box. With another comment half written, the viewer stays and a toast says so.
- **Phase 1 already draws** the "Image not available" and "Web image" labels by CSS. This phase adds a test for them.

## Before You Start

- [ ] Check that phase 1 is on your branch.

```bash
test -f internal/review/imagehtml.go && grep -n 'attr(data-alt)' internal/api/reviewui/web/review.css && go test ./internal/review/ ./internal/api/reviewui/...
```

Expected: two CSS lines and `ok` for each package. If not, stop: phase 1 has not merged.

The diffs below were made against phase 1's code as its plan writes it. Line numbers may differ; match on the context lines.

---

## Task 1: Sample document and dev server images

**Files:**
- Create: `docs/examples/sample-doc-with-images.md`, `docs/examples/images/sample-doc-with-images/{list,a-bubbles,b-rows}.{svg,png}`
- Modify: `devserver/main.go`
- Test: `devserver/main_test.go`

**Interfaces:**
- Consumes: `review.Images`, `review.RenderImages`, `review.ImageSource`, `review.CheckImage`, `review.RefLocal` (phase 1).
- Produces: `go run ./internal/api/reviewui/devserver -doc docs/examples/sample-doc-with-images.md`, review 3 at `/r/3`, images at `GET /api/review-images/{sha256}`.

- [ ] **Step 1: Write the failing test**

Modify `internal/api/reviewui/devserver/main_test.go`:

`````diff
@@ -3,6 +3,7 @@ package main
 import (
 	"net/http"
 	"net/http/httptest"
+	"regexp"
 	"strings"
 	"testing"
 )
@@ -51,3 +52,30 @@ func TestDevServerRoundTrip(t *testing.T) {
 		t.Fatalf("annotation after decision: %d, want 409", code)
 	}
 }
+
+func TestDevServerServesImagesOfTheDocument(t *testing.T) {
+	s := newServer()
+	if err := s.addDoc("../../../../docs/examples/sample-doc-with-images.md"); err != nil {
+		t.Fatal(err)
+	}
+	html := ""
+	for _, b := range s.revs[3].Blocks {
+		html += b.HTML
+	}
+	srcs := regexp.MustCompile(`src="(/api/review-images/[0-9a-f]{64})"`).FindAllStringSubmatch(html, -1)
+	if len(srcs) != 3 || !strings.Contains(html, `class="img-missing"`) || !strings.Contains(html, `class="img-web"`) {
+		t.Fatalf("want 3 stored images, a missing one and a web one: %d\n%s", len(srcs), html)
+	}
+	ts := httptest.NewServer(s.handler())
+	defer ts.Close()
+	for _, m := range srcs {
+		res, err := http.Get(ts.URL + m[1])
+		if err != nil {
+			t.Fatal(err)
+		}
+		res.Body.Close()
+		if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
+			t.Errorf("%s: %d %s", m[1], res.StatusCode, res.Header.Get("Content-Type"))
+		}
+	}
+}
`````

- [ ] **Step 2: Run it to see it fail**

`````bash
go test -count=1 ./internal/api/reviewui/...
`````

Expected: FAIL, `open ../../../../docs/examples/sample-doc-with-images.md: no such file or directory`.

- [ ] **Step 3: Write the sample**

Create `docs/examples/sample-doc-with-images.md`:

`````markdown
# Kite Club Messages: pick a layout

> **This is a fake document.** It shows the images a document under review can have. Tap a
> picture to enlarge it; tap the text or the circle to pick an option.

## The list today

![The template list, with three templates](images/sample-doc-with-images/list.png)

## Editing a template

```radio
How should a template's messages look while editing?
- **A. Bubbles** (recommended)
  Same look as the chat.
  ![A: messages as chat bubbles](images/sample-doc-with-images/a-bubbles.png)
- **B. Rows**
  More messages fit on the screen.
  ![B: messages as compact rows](images/sample-doc-with-images/b-rows.png)
```

## Pictures that cannot be shown

A file that does not exist: ![A sketch nobody saved](images/sample-doc-with-images/missing.png)

A picture from the web is a link: ![The club's flag](https://example.com/flag.png)
`````

The missing image and the web image are on purpose.

Create `docs/examples/images/sample-doc-with-images/list.svg`:

`````xml
<svg xmlns="http://www.w3.org/2000/svg" width="780" height="400" viewBox="0 0 780 400" font-family="sans-serif">
  <rect width="780" height="400" fill="#ffffff"/>
  <text x="24" y="70" font-size="24" fill="#1d1d1f" font-weight="700">Kite club messages</text>
  <rect x="20" y="110" width="740" height="76" rx="12" fill="#f2f2f5"/>
  <text x="40" y="142" font-size="20" fill="#1d1d1f" font-weight="700">Wind warning</text>
  <text x="40" y="168" font-size="16" fill="#6b6b73">Template 1</text>
  <rect x="20" y="202" width="740" height="76" rx="12" fill="#f2f2f5"/>
  <text x="40" y="234" font-size="20" fill="#1d1d1f" font-weight="700">Practice moved</text>
  <text x="40" y="260" font-size="16" fill="#6b6b73">Template 2</text>
  <rect x="20" y="294" width="740" height="76" rx="12" fill="#f2f2f5"/>
  <text x="40" y="326" font-size="20" fill="#1d1d1f" font-weight="700">Bring spare line</text>
  <text x="40" y="352" font-size="16" fill="#6b6b73">Template 3</text>
</svg>
`````

Create `docs/examples/images/sample-doc-with-images/a-bubbles.svg`:

`````xml
<svg xmlns="http://www.w3.org/2000/svg" width="390" height="844" viewBox="0 0 390 844" font-family="sans-serif">
  <rect width="390" height="844" fill="#ffffff"/>
  <text x="24" y="70" font-size="24" fill="#1d1d1f" font-weight="700">Kite club messages</text>
  <rect x="40" y="110" width="300" height="72" rx="22" fill="#e9e9ee"/>
  <text x="60" y="152" font-size="18" fill="#1d1d1f">Wind warning</text>
  <rect x="70" y="210" width="300" height="72" rx="22" fill="#0a62d0"/>
  <text x="90" y="252" font-size="18" fill="#ffffff">Practice moved</text>
  <rect x="70" y="310" width="300" height="72" rx="22" fill="#e9e9ee"/>
  <text x="90" y="352" font-size="18" fill="#1d1d1f">Bring spare line</text>
  <rect x="20" y="760" width="350" height="48" rx="24" fill="#f2f2f5"/>
  <text x="44" y="790" font-size="16" fill="#6b6b73">Write a message</text>
</svg>
`````

Create `docs/examples/images/sample-doc-with-images/b-rows.svg`:

`````xml
<svg xmlns="http://www.w3.org/2000/svg" width="390" height="844" viewBox="0 0 390 844" font-family="sans-serif">
  <rect width="390" height="844" fill="#ffffff"/>
  <text x="24" y="70" font-size="24" fill="#1d1d1f" font-weight="700">Kite club messages</text>
  <text x="24" y="134" font-size="18" fill="#1d1d1f">Wind warning</text>
  <rect x="24" y="152" width="342" height="1" fill="#e4e4e8"/>
  <text x="24" y="190" font-size="18" fill="#1d1d1f">Practice moved</text>
  <rect x="24" y="208" width="342" height="1" fill="#e4e4e8"/>
  <text x="24" y="246" font-size="18" fill="#1d1d1f">Bring spare line</text>
  <rect x="24" y="264" width="342" height="1" fill="#e4e4e8"/>
  <rect x="20" y="760" width="350" height="48" rx="24" fill="#0a62d0"/>
  <text x="140" y="790" font-size="18" fill="#ffffff" font-weight="700">New message</text>
</svg>
`````

Render them and look at each PNG with the Read tool (no text cut off, no shape past the edge):

`````bash
cd docs/examples/images/sample-doc-with-images
rsvg-convert -o list.png list.svg
rsvg-convert -w 780 -o a-bubbles.png a-bubbles.svg
rsvg-convert -w 780 -o b-rows.png b-rows.svg
`````

- [ ] **Step 4: Serve the images from the dev server**

Modify `internal/api/reviewui/devserver/main.go`:

`````diff
@@ -6,15 +6,19 @@
 //
 //	go run ./internal/api/reviewui/devserver -addr 127.0.0.1:4611
 //	go run ./internal/api/reviewui/devserver -doc docs/examples/sample-doc-for-dropdown-review.md
+//	go run ./internal/api/reviewui/devserver -doc docs/examples/sample-doc-with-images.md
 package main
 
 import (
+	"crypto/sha256"
 	"embed"
+	"encoding/hex"
 	"encoding/json"
 	"flag"
 	"fmt"
 	"log"
 	"net/http"
+	"net/url"
 	"os"
 	"path/filepath"
 	"strconv"
@@ -75,11 +79,17 @@ type answer struct {
 	Selected []int  `json:"selected"`
 }
 
+type image struct {
+	data []byte
+	mime string
+}
+
 type server struct {
 	mu      sync.Mutex
 	revs    map[int64]*rev
 	anns    map[int64][]annotation
 	picks   map[int64]map[string][]int
+	images  map[string]image // sha256 -> a picture of the -doc document
 	nextAnn int64
 }
 
@@ -104,7 +114,7 @@ func newServer() *server {
 	v1 := string(must(fixtures.ReadFile("testdata/v1.md")))
 	v2 := string(must(fixtures.ReadFile("testdata/v2.md")))
 	id1, id2 := int64(1), int64(2)
-	s := &server{revs: map[int64]*rev{}, anns: map[int64][]annotation{}, picks: map[int64]map[string][]int{}, nextAnn: 1}
+	s := &server{revs: map[int64]*rev{}, anns: map[int64][]annotation{}, picks: map[int64]map[string][]int{}, images: map[string]image{}, nextAnn: 1}
 	s.revs[1] = &rev{
 		ID: 1, NextReviewID: &id2, Version: 1, App: "claudio", Machine: "pc", Path: "docs/pocket-gardens.md",
 		Title: "Pocket Gardens — design", Summary: "A fake spec for trying the review page.",
@@ -126,7 +136,7 @@ func (s *server) addDoc(path string) error {
 	if err != nil {
 		return err
 	}
-	blocks, err := review.Render(string(b))
+	blocks, err := review.RenderImages(string(b), s.loadImages(filepath.Dir(path), string(b)))
 	if err != nil {
 		return err
 	}
@@ -138,6 +148,39 @@ func (s *server) addDoc(path string) error {
 	return nil
 }
 
+// loadImages reads the document's local images from dir, so the page shows them as the server
+// would. One that cannot be used is logged and shows as "Image not available".
+func (s *server) loadImages(dir, src string) map[string]review.ImageSource {
+	stored := map[string]review.ImageSource{}
+	for _, img := range review.Images(src) {
+		if img.Kind != review.RefLocal {
+			continue
+		}
+		name, err := url.PathUnescape(img.Ref)
+		if err != nil {
+			name = img.Ref
+		}
+		if !filepath.IsAbs(name) {
+			name = filepath.Join(dir, name)
+		}
+		data, err := os.ReadFile(name)
+		if err != nil {
+			log.Printf("line %d: %v", img.Line, err)
+			continue
+		}
+		mime, width, height, err := review.CheckImage(data)
+		if err != nil {
+			log.Printf("line %d: %s: %v", img.Line, img.Ref, err)
+			continue
+		}
+		sum := sha256.Sum256(data)
+		hash := hex.EncodeToString(sum[:])
+		s.images[hash] = image{data, mime}
+		stored[img.Ref] = review.ImageSource{URL: "/api/review-images/" + hash, Width: width, Height: height}
+	}
+	return stored
+}
+
 // get returns a copy of review id, or false. Callers hold s.mu.
 func (s *server) get(id int64, full bool) (rev, bool) {
 	r, ok := s.revs[id]
@@ -197,6 +240,18 @@ func (s *server) handler() http.Handler {
 		prev := s.revs[*cur.PreviousReviewID]
 		writeJSON(w, 200, map[string]any{"from": prev.ID, "to": cur.ID, "hunks": review.Diff(prev.Content, cur.Content)})
 	})
+	mux.HandleFunc("GET /api/review-images/{sha256}", func(w http.ResponseWriter, r *http.Request) {
+		s.mu.Lock()
+		img, ok := s.images[r.PathValue("sha256")]
+		s.mu.Unlock()
+		if !ok {
+			writeErr(w, 404, "image not found")
+			return
+		}
+		w.Header().Set("Content-Type", img.mime)
+		w.Header().Set("X-Content-Type-Options", "nosniff")
+		_, _ = w.Write(img.data)
+	})
 	mux.HandleFunc("POST /api/reviews/{id}/annotations", s.jsonOnly(s.addAnnotation))
 	mux.HandleFunc("PATCH /api/reviews/{id}/annotations/{aid}", s.jsonOnly(s.patchAnnotation))
 	mux.HandleFunc("DELETE /api/reviews/{id}/annotations/{aid}", s.jsonOnly(s.deleteAnnotation))
`````

- [ ] **Step 5: Run the tests**

`````bash
go test -count=1 ./internal/api/reviewui/...
`````

Expected: `ok` for both packages.

- [ ] **Step 6: Commit**

`````bash
git add docs/examples internal/api/reviewui/devserver
git commit -m "devserver: serve a document's images, and a sample with images" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 2: Image buttons and cards

**Files:**
- Create: `web/images.js`
- Modify: `web/doc.js`, `web/review.html`, `web/review.css`
- Test: `jstest/images.test.js` (new), `reviewui_test.go`

**Interfaces:**
- Consumes: phase 1's `img.review-img` (`src`, `alt`, `data-ref`, `width`, `height`) and `.img-missing`; the question HTML (`.question`, `.q-opt`, `.q-label`).
- Produces: `RV.wireImages`, `RV.resetImages`, `RV.imagesOf`, `imageQuote(ref, alt)`; the classes `img-btn` and `has-images`. A click calls `RV.openViewer(block, n)` when it exists (Task 4).

The image becomes a `<button>` inside the option's `<label>`. A label ignores clicks on interactive content, and the handler also calls `preventDefault()`. The CSS custom properties `--iw` and `--ih` keep the room for a lazy image before it loads.

- [ ] **Step 1: Write the failing tests**

Create `internal/api/reviewui/jstest/images.test.js`:

`````js
'use strict';
// web/images.js: the buttons around the document's pictures, and the comments made on them.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const src = fs.readFileSync(path.join(__dirname, '../web/images.js'), 'utf8');
const { imageQuote } = require('../web/images.js');

// A rendered <img>. opt is the option holding it ({ value, text }), linked one inside a link.
function img(attrs, { opt = null, linked = false, before = '' } = {}) {
  const option = opt && {
    querySelector: (sel) => (sel === 'input' ? { value: String(opt.value) } : { textContent: opt.text }),
  };
  const node = {
    attrs, before, vars: {}, button: null,
    style: { setProperty: (k, v) => { node.vars[k] = v; } },
    getAttribute: (k) => attrs[k] ?? null,
    closest: (sel) => (sel === 'a' ? (linked ? {} : null) : option),
    replaceWith: (btn) => { node.button = btn; },
  };
  return node;
}

function page() {
  const opened = [];
  const RV = {
    el: (tag, attrs) => {
      const on = {};
      return { tag, attrs, on, kids: [], append(k) { this.kids.push(k); }, addEventListener: (k, f) => { on[k] = f; } };
    },
    openViewer: (block, n) => opened.push([block, n]),
  };
  const document = {
    createRange: () => {
      let text = '';
      return { setStart() {}, setEndBefore: (node) => { text = node.before; }, toString: () => text };
    },
  };
  vm.runInNewContext(src, { window: { RV }, document });
  const wire = (kind, imgs, { missing = false, id = 'b3' } = {}) => {
    const classes = [];
    const body = {
      querySelectorAll: () => imgs,
      querySelector: (sel) => (sel === '.question' ? { classList: { add: (c) => classes.push(c) } }
        : missing || imgs.some((i) => i.closest('.q-opt')) ? {} : null),
    };
    RV.wireImages(body, { id, kind }, 3);
    return classes;
  };
  return { RV, opened, wire };
}

// Values made inside the vm context have that context's prototypes; compare them as plain data.
const plain = (v) => JSON.parse(JSON.stringify(v));

test('imageQuote names the reference and the alt text', () => {
  assert.equal(imageQuote('images/a.png', 'A: messages as\n chat bubbles'), 'Image images/a.png: A: messages as chat bubbles');
  assert.equal(imageQuote('images/a.png', ''), 'Image images/a.png');
  assert.equal(imageQuote(null, 'dot'), 'Image (inline): dot'); // a data: image has no reference
});

test('every picture becomes a button that opens the viewer and picks nothing', () => {
  const { RV, opened, wire } = page();
  const a = img({ src: '/api/review-images/aa', alt: 'A', 'data-ref': 'a.png', width: '780', height: '1688' },
    { opt: { value: 0, text: '  A. Bubbles\n  Same look.  ' }, before: 'Choose' });
  const linked = img({ src: 'x', alt: 'L' }, { linked: true });
  const inline = img({ src: 'data:image/png;base64,AAAA', alt: 'dot' });
  assert.deepEqual(wire('question', [a, linked, inline]), ['has-images']);

  assert.equal(linked.button, null, 'a linked picture stays a link');
  assert.equal(a.button.attrs.type, 'button');
  assert.equal(a.button.attrs['aria-label'], 'Enlarge image: A');
  assert.deepEqual(a.button.kids, [a]);
  assert.deepEqual(a.vars, { '--iw': '780', '--ih': '1688' });
  assert.deepEqual(inline.vars, {});
  let stopped = 0;
  a.button.on.click({ preventDefault: () => { stopped++; } });
  assert.equal(stopped, 1, 'the label must not get the click');
  assert.deepEqual(opened, [['b3', 0]]);

  assert.deepEqual(plain(RV.imagesOf('b3')), [{
    block: 'b3', index: 3, n: 0, pos: 6, src: '/api/review-images/aa', alt: 'A', width: 780, height: 1688,
    quote: 'Image a.png: A', option: 0, caption: 'A. Bubbles Same look.',
  }, {
    block: 'b3', index: 3, n: 1, pos: 0, src: 'data:image/png;base64,AAAA', alt: 'dot', width: 0, height: 0,
    quote: 'Image (inline): dot', option: null, caption: 'dot',
  }]);
  RV.resetImages();
  assert.deepEqual(plain(RV.imagesOf('b3')), []);
});

test('cards only for a question with a picture in an option, even a missing one', () => {
  const { wire } = page();
  assert.deepEqual(wire('question', []), []);
  assert.deepEqual(wire('question', [], { missing: true }), ['has-images']);
  assert.deepEqual(wire('paragraph', [img({ src: 'x', alt: '' })]), []);
});
`````

Modify `internal/api/reviewui/reviewui_test.go`:

`````diff
@@ -84,8 +84,8 @@ var assetRef = regexp.MustCompile(`/r/assets/([A-Za-z0-9._-]+)`)
 func TestAssetsAreHashedTypedAndImmutable(t *testing.T) {
 	_, page := get(t, "/r/1")
 	refs := assetRef.FindAllStringSubmatch(page, -1)
-	if len(refs) != 18 { // app.css, review.css + anchor, drafts, find, doc, unsent, copy, copybtn, questions, select, comments, app, panel, dictate, mic, findbar, main
-		t.Fatalf("review shell references %d assets, want 17: %v", len(refs), refs)
+	if len(refs) != 19 { // app.css, review.css + anchor, drafts, find, doc, unsent, copy, copybtn, questions, images, select, comments, app, panel, dictate, mic, findbar, main
+		t.Fatalf("review shell references %d assets, want 19: %v", len(refs), refs)
 	}
 	hashed := regexp.MustCompile(`^[a-z]+\.[0-9a-f]{10}\.(js|css)$`)
 	for _, m := range refs {
@@ -192,14 +192,15 @@ func TestReactBundleIsEmbeddedAndServed(t *testing.T) {
 // visits), jstest/decide.test.js (the decision menu's actions and the comments summary button),
 // jstest/find.test.js (the find bar's matching), jstest/comments.test.js (the summary's text
 // and the panel's order), jstest/dictate.test.js (the mic's gestures and how dictation lands on
-// a field), jstest/mic.test.js (the mic's controller and its bridge to the app) and
-// jstest/copy.test.js (what the copy buttons copy).
+// a field), jstest/mic.test.js (the mic's controller and its bridge to the app),
+// jstest/copy.test.js (what the copy buttons copy) and jstest/images.test.js (the pictures'
+// buttons and the comments on them).
 func TestPageJS(t *testing.T) {
 	node, err := exec.LookPath("node")
 	if err != nil {
 		t.Skip("node not installed")
 	}
-	out, err := exec.Command(node, "--test", "jstest/anchor.test.js", "jstest/drafts.test.js", "jstest/decide.test.js", "jstest/find.test.js", "jstest/comments.test.js", "jstest/dictate.test.js", "jstest/mic.test.js", "jstest/copy.test.js").CombinedOutput()
+	out, err := exec.Command(node, "--test", "jstest/anchor.test.js", "jstest/drafts.test.js", "jstest/decide.test.js", "jstest/find.test.js", "jstest/comments.test.js", "jstest/dictate.test.js", "jstest/mic.test.js", "jstest/copy.test.js", "jstest/images.test.js").CombinedOutput()
 	if err != nil {
 		t.Fatalf("node --test failed: %v\n%s", err, out)
 	}
@@ -448,3 +449,26 @@ func TestReviewMic(t *testing.T) {
 		}
 	}
 }
+
+// Pictures (web/images.js): cards in a question, stacked on a phone and two to a row from
+// 700px. The boxes for missing and web images are drawn by CSS, so they add no text to the
+// block, which is what comment offsets are counted in.
+func TestImageStyles(t *testing.T) {
+	b, err := webFS.ReadFile("web/review.css")
+	if err != nil {
+		t.Fatal(err)
+	}
+	css := string(b)
+	for _, want := range []string{
+		`.img-missing::before { content: "Image not available: " attr(data-alt);`,
+		`.img-web::before { content: "Web image: " attr(data-alt); }`,
+		`.blk-body img { max-width: 100%; height: auto; }`,
+		`.img-btn img { display: block; border: 1px solid var(--line);`,
+		`@media (min-width: 700px) { .question.has-images { grid-template-columns: repeat(2, minmax(0, 1fr)); } }`,
+		`calc(60vh * var(--iw) / var(--ih))`,
+	} {
+		if !strings.Contains(css, want) {
+			t.Errorf("review.css lacks %q", want)
+		}
+	}
+}
`````

- [ ] **Step 2: Run them to see them fail**

`````bash
go test -count=1 ./internal/api/reviewui/...
`````

Expected: FAIL: 18 assets instead of 19, `node --test failed` (no `web/images.js`), and three `review.css lacks …` lines.

- [ ] **Step 3: Implement**

Create `internal/api/reviewui/web/images.js`:

`````js
'use strict';
// Images of the document: cards in a question, a button around every picture (a tap opens
// web/viewer.js and never picks the option), and the comments made on them. The buttons hold
// no text node: annotations and find count offsets in the body's textContent.
(function () {
  // The quote of a comment on an image: the reference as written, then the alt text.
  function imageQuote(ref, alt) {
    const name = 'Image ' + (ref || '(inline)');
    const words = String(alt || '').replace(/\s+/g, ' ').trim();
    return words ? name + ': ' + words : name;
  }

  if (typeof module !== 'undefined' && module.exports) module.exports = { imageQuote };
  if (typeof window === 'undefined' || !window.RV) return;
  const RV = window.RV;
  const { el } = RV;

  let byBlock = new Map(); // block id -> its images, in document order

  RV.imagesOf = (block) => byBlock.get(block) || [];
  RV.resetImages = () => { byBlock = new Map(); };

  // UTF-16 offset of the image in the body's text, the units annotations count in.
  function textBefore(body, node) {
    const r = document.createRange();
    r.setStart(body, 0);
    r.setEndBefore(node);
    return r.toString().length;
  }

  // The option's words, or nothing for an image that is not in an option.
  const words = (opt) => (opt ? opt.querySelector('.q-label').textContent.replace(/\s+/g, ' ').trim() : '');

  // Called for each block body as it is rendered (web/doc.js), block index i.
  RV.wireImages = function (body, b, i) {
    if (b.kind === 'question' && body.querySelector('.q-label img, .q-label .img-missing')) {
      body.querySelector('.question').classList.add('has-images');
    }
    const list = [];
    for (const img of body.querySelectorAll('img')) {
      if (img.closest('a')) continue; // a linked picture stays a link
      // A card sizes its picture from these (review.css): the room is kept while it loads.
      const w = Number(img.getAttribute('width'));
      const h = Number(img.getAttribute('height'));
      if (w && h) {
        img.style.setProperty('--iw', String(w));
        img.style.setProperty('--ih', String(h));
      }
      const alt = img.getAttribute('alt') || '';
      const opt = img.closest('.q-opt');
      const btn = el('button', {
        type: 'button', class: 'img-btn', 'aria-label': alt ? 'Enlarge image: ' + alt : 'Enlarge image',
        'data-block': b.id, 'data-n': String(list.length),
      });
      const item = {
        block: b.id, index: i, n: list.length, pos: textBefore(body, img),
        src: img.getAttribute('src'), alt, width: w, height: h,
        quote: imageQuote(img.getAttribute('data-ref'), alt),
        option: opt ? Number(opt.querySelector('input').value) : null,
      };
      item.caption = words(opt) || alt;
      btn.addEventListener('click', (e) => {
        e.preventDefault(); // inside a label, a click would otherwise pick the option
        if (RV.openViewer) RV.openViewer(item.block, item.n);
      });
      img.replaceWith(btn);
      btn.append(img);
      list.push(item);
    }
    if (list.length) byBlock.set(b.id, list);
  };
})();
`````

Modify `internal/api/reviewui/web/doc.js`:

`````diff
@@ -88,6 +88,7 @@
     const doc = RV.$('#doc');
     doc.replaceChildren();
     RV.state.texts = [];
+    RV.resetImages();
     RV.state.blocks.forEach((b, i) => {
       const body = RV.el('div', { class: 'blk-body' });
       body.innerHTML = b.html; // goldmark output with raw HTML disabled (internal/review/render.go)
@@ -97,6 +98,7 @@
       }
       RV.wireQuestion(body, b); // web/questions.js: adds no text either
       RV.addCopyButtons(body); // web/copybtn.js: adds no text, so the offsets below hold
+      RV.wireImages(body, b, i); // web/images.js: adds no text either
       const blk = RV.el('div', { class: 'blk blk-' + b.kind, 'data-block': b.id, 'data-index': String(i) }, body);
       doc.append(blk);
       RV.state.texts[i] = body.textContent;
`````

Modify `internal/api/reviewui/web/review.html`:

`````diff
@@ -15,6 +15,7 @@
 <script src="/r/assets/copy.js" defer></script>
 <script src="/r/assets/copybtn.js" defer></script>
 <script src="/r/assets/questions.js" defer></script>
+<script src="/r/assets/images.js" defer></script>
 <script src="/r/assets/select.js" defer></script>
 <script src="/r/assets/comments.js" defer></script>
 <script src="/r/assets/app.js" defer></script>
`````

Modify `internal/api/reviewui/web/review.css`:

`````diff
@@ -89,6 +89,22 @@ textarea { font: inherit; width: 100%; color: var(--fg); background: var(--bg);
 .q-opt:has(input:focus-visible) { outline: 2px solid var(--accent); outline-offset: 2px; }
 .q-opt:has(input:disabled) { cursor: default; }
 
+/* images (web/images.js). Each picture is a button that opens the viewer. In a question with
+   images the options are cards: stacked on a phone, two to a row from 700px. */
+.img-btn { display: inline-block; max-width: 100%; margin: 0; padding: 0; border: 0; background: none; vertical-align: top; cursor: zoom-in; }
+.img-btn img { display: block; border: 1px solid var(--line); border-radius: 6px; }
+.img-btn:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
+.question.has-images { display: grid; grid-template-columns: minmax(0, 1fr); column-gap: 8px; }
+.has-images > .q-text, .has-images > .q-hint { grid-column: 1 / -1; }
+.has-images .q-opt { min-width: 0; }
+/* as wide as the card (under the radio button too), at most 60% of the screen's height, in
+   proportion, never larger than the picture. --iw and --ih are its pixels (web/images.js). */
+.has-images .q-label .img-btn { display: block; margin: 6px 0 0 -30px; }
+.has-images .q-label img { max-width: 100%; max-height: 60vh; width: auto; height: auto; }
+.has-images .q-label img[width] { width: min(100%, calc(var(--iw) * 1px), calc(60vh * var(--iw) / var(--ih))); max-height: none; aspect-ratio: var(--iw) / var(--ih); }
+.has-images .img-missing { overflow-wrap: anywhere; }
+@media (min-width: 700px) { .question.has-images { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
+
 /* copy buttons (web/copybtn.js). Inside a block they are icons only: no text, so annotation
    offsets hold. The code's button sits outside the <pre>, which scrolls sideways under it. */
 .copy-btn { display: inline-flex; align-items: center; justify-content: center; gap: 5px; min-width: 32px; min-height: 32px; padding: 4px 8px; border: 1px solid var(--line); border-radius: 8px; background: var(--bg); color: var(--accent); font-size: 13px; cursor: pointer; }
`````

- [ ] **Step 4: Run the tests**

`````bash
go test -count=1 ./internal/api/reviewui/...
`````

Expected: `ok` for both packages.

- [ ] **Step 5: Commit**

`````bash
git add internal/api/reviewui/
git commit -m "review page: image buttons and cards in questions" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 3: Comments on images

**Files:**
- Modify: `web/images.js`, `web/doc.js`, `web/panel.js`, `web/review.css`
- Test: `jstest/images.test.js`, `jstest/decide.test.js`

**Interfaces:**
- Consumes: `RV.makeAnchor`, `RV.compose` (`web/select.js`), `RV.imagesOf`.
- Produces: `commentsOn(annotations, block, quote)`, `RV.markImages`, `RV.commentImage(item)`; the class `img-commented` and `data-aids` on the buttons.

- [ ] **Step 1: Write the failing tests**

Modify `internal/api/reviewui/jstest/images.test.js`:

`````diff
@@ -7,7 +7,7 @@ const path = require('node:path');
 const vm = require('node:vm');
 
 const src = fs.readFileSync(path.join(__dirname, '../web/images.js'), 'utf8');
-const { imageQuote } = require('../web/images.js');
+const { imageQuote, commentsOn } = require('../web/images.js');
 
 // A rendered <img>. opt is the option holding it ({ value, text }), linked one inside a link.
 function img(attrs, { opt = null, linked = false, before = '' } = {}) {
@@ -26,7 +26,16 @@ function img(attrs, { opt = null, linked = false, before = '' } = {}) {
 
 function page() {
   const opened = [];
+  const composed = [];
+  const toasts = [];
+  const composer = { hidden: true };
+  const buttons = [];
   const RV = {
+    state: { annotations: [] },
+    $: () => composer, $$: () => buttons,
+    toast: (t) => toasts.push(t),
+    compose: (c) => composed.push(c),
+    makeAnchor: (si, so, ei, eo) => ({ start_block: 'b' + si, end_block: 'b' + ei, start_offset: so, end_offset: eo, quote: '' }),
     el: (tag, attrs) => {
       const on = {};
       return { tag, attrs, on, kids: [], append(k) { this.kids.push(k); }, addEventListener: (k, f) => { on[k] = f; } };
@@ -50,7 +59,7 @@ function page() {
     RV.wireImages(body, { id, kind }, 3);
     return classes;
   };
-  return { RV, opened, wire };
+  return { RV, opened, wire, composed, toasts, composer, buttons };
 }
 
 // Values made inside the vm context have that context's prototypes; compare them as plain data.
@@ -98,3 +107,43 @@ test('cards only for a question with a picture in an option, even a missing one'
   assert.deepEqual(wire('question', [], { missing: true }), ['has-images']);
   assert.deepEqual(wire('paragraph', [img({ src: 'x', alt: '' })]), []);
 });
+
+const comment = (id, extra) => ({ id, start_block: 'b3', end_block: 'b3', start_offset: 6, end_offset: 6, quote: 'Image a.png: A', ...extra });
+
+test('commentsOn matches the block, the quote and an empty range', () => {
+  const list = [
+    comment(1), comment(2, { start_block: 'b4', end_block: 'b4' }), comment(3, { quote: 'Image b.png' }),
+    comment(4, { end_offset: 20 }), comment(5, { start_offset: -1, end_offset: -1 }), comment(6),
+  ];
+  assert.deepEqual(commentsOn(list, 'b3', 'Image a.png: A'), [1, 6]);
+});
+
+test('a comment on a picture quotes it and marks none of the text', () => {
+  const { RV, wire, composed } = page();
+  wire('question', [img({ alt: 'A', 'data-ref': 'a.png' }, { opt: { value: 0, text: 'A' }, before: 'Choose' })]);
+  assert.equal(RV.commentImage(RV.imagesOf('b3')[0]), true);
+  assert.deepEqual(plain(composed), [{
+    kind: 'comment',
+    anchor: { start_block: 'b3', end_block: 'b3', start_offset: 6, end_offset: 6, quote: 'Image a.png: A' },
+  }]);
+});
+
+test('a comment being written is not replaced by one on a picture', () => {
+  const { RV, composed, toasts, composer } = page();
+  composer.hidden = false;
+  assert.equal(RV.commentImage({ index: 0, pos: 0, quote: 'Image a.png' }), false);
+  assert.deepEqual(composed, []);
+  assert.deepEqual(toasts, ['Save or discard your comment first.']);
+});
+
+test('a commented picture is outlined and carries the comment ids', () => {
+  const { RV, wire, buttons } = page();
+  wire('paragraph', [img({ alt: 'A', 'data-ref': 'a.png' }), img({ alt: 'B', 'data-ref': 'b.png' })]);
+  for (const n of ['0', '1']) {
+    const classes = new Set();
+    buttons.push({ classes, dataset: { block: 'b3', n }, classList: { toggle: (c, on) => (on ? classes.add(c) : classes.delete(c)) } });
+  }
+  RV.state.annotations = [comment(1, { start_offset: 0, end_offset: 0 }), comment(7, { start_offset: 0, end_offset: 0 })];
+  RV.markImages();
+  assert.deepEqual(buttons.map((b) => [[...b.classes], b.dataset.aids]), [[['img-commented'], '1 7'], [[], '']]);
+});
`````

Modify `internal/api/reviewui/jstest/decide.test.js`:

`````diff
@@ -402,3 +402,15 @@ test('an old failed save does not undo a newer pick', async () => {
   assert.equal(await p.RV.answersSaved(), true);
   assert.deepEqual(plain(p.RV.state.answers), [{ block: 'b1', selected: [2] }]);
 });
+
+test('tapping a comment on a picture scrolls to the picture', () => {
+  const { RV } = page();
+  const seen = [];
+  const button = (aids) => ({
+    dataset: { aids }, scrollIntoView: () => seen.push(aids), classList: { add: () => seen.push('pulse'), remove() {} },
+  });
+  RV.$$ = (sel) => (sel === '#doc .img-btn' ? [button('3'), button('4 12')] : []);
+  RV.focusAnnotation(12);
+  RV.focusAnnotation(1); // part of 12, not the same comment: nothing
+  assert.deepEqual(seen, ['4 12', 'pulse']);
+});
`````

- [ ] **Step 2: Run them to see them fail**

`````bash
go test -count=1 ./internal/api/reviewui/...
`````

Expected: FAIL, `node --test failed` (`commentsOn is not a function`, `RV.commentImage is not a function`, and nothing scrolled).

- [ ] **Step 3: Implement**

Modify `internal/api/reviewui/web/images.js`:

`````diff
@@ -10,7 +10,14 @@
     return words ? name + ': ' + words : name;
   }
 
-  if (typeof module !== 'undefined' && module.exports) module.exports = { imageQuote };
+  // The comments made on a picture: its block and quote, and an empty range, so none of the
+  // text is marked. A text selection has a length, or covers the whole block (-1).
+  function commentsOn(annotations, block, quote) {
+    return annotations.filter((a) => a.start_block === block && a.end_block === block
+      && a.start_offset >= 0 && a.start_offset === a.end_offset && a.quote === quote).map((a) => a.id);
+  }
+
+  if (typeof module !== 'undefined' && module.exports) module.exports = { imageQuote, commentsOn };
   if (typeof window === 'undefined' || !window.RV) return;
   const RV = window.RV;
   const { el } = RV;
@@ -69,4 +76,22 @@
     }
     if (list.length) byBlock.set(b.id, list);
   };
+
+  // Outlines the pictures that have comments; data-aids lets the panel find them (web/panel.js).
+  RV.markImages = function () {
+    for (const btn of RV.$$('#doc .img-btn')) {
+      const item = RV.imagesOf(btn.dataset.block)[Number(btn.dataset.n)];
+      const ids = item ? commentsOn(RV.state.annotations, item.block, item.quote) : [];
+      btn.classList.toggle('img-commented', ids.length > 0);
+      btn.dataset.aids = ids.join(' ');
+    }
+  };
+
+  // Opens the comment box for a picture. False when another comment is still being written.
+  RV.commentImage = function (item) {
+    if (!RV.$('#composer').hidden) { RV.toast('Save or discard your comment first.'); return false; }
+    const anchor = RV.makeAnchor(item.index, item.pos, item.index, item.pos);
+    RV.compose({ kind: 'comment', anchor: { ...anchor, quote: item.quote } });
+    return true;
+  };
 })();
`````

Modify `internal/api/reviewui/web/doc.js`:

`````diff
@@ -146,6 +146,7 @@
         wrapRange(bodies[i], Math.min(s, len), Math.min(e, len), cls, a.id);
       }
     }
+    RV.markImages(); // web/images.js
   };
 
   RV.refresh = function () {
`````

Modify `internal/api/reviewui/web/panel.js`:

`````diff
@@ -155,10 +155,16 @@
     else RV.openPanel();
   };
 
+  // Where an annotation shows in the document: its marked text, or the picture it is on.
+  const marksOf = (id) => [
+    ...RV.$$('mark.hl').filter((m) => m.dataset.aid === String(id)),
+    ...RV.$$('#doc .img-btn').filter((b) => (b.dataset.aids || '').split(' ').includes(String(id))),
+  ];
+
   // Scrolls an annotation's text to the middle of the screen and flashes it. On a phone the
   // sheet goes away first, so the text is not under it.
   RV.focusAnnotation = function (id) {
-    const marks = RV.$$('mark.hl').filter((m) => m.dataset.aid === String(id));
+    const marks = marksOf(id);
     if (!marks.length) return;
     if (narrow()) RV.closePanel();
     marks[0].scrollIntoView({ block: 'center', behavior: 'smooth' });
`````

Modify `internal/api/reviewui/web/review.css`:

`````diff
@@ -94,6 +94,8 @@ textarea { font: inherit; width: 100%; color: var(--fg); background: var(--bg);
 .img-btn { display: inline-block; max-width: 100%; margin: 0; padding: 0; border: 0; background: none; vertical-align: top; cursor: zoom-in; }
 .img-btn img { display: block; border: 1px solid var(--line); border-radius: 6px; }
 .img-btn:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
+.img-btn.img-commented img { outline: 3px solid var(--hl-comment); outline-offset: 1px; }
+.img-btn.pulse img { outline: 3px solid var(--accent); outline-offset: 1px; }
 .question.has-images { display: grid; grid-template-columns: minmax(0, 1fr); column-gap: 8px; }
 .has-images > .q-text, .has-images > .q-hint { grid-column: 1 / -1; }
 .has-images .q-opt { min-width: 0; }
`````

- [ ] **Step 4: Run the tests**

`````bash
go test -count=1 ./internal/api/reviewui/...
`````

Expected: `ok` for both packages.

- [ ] **Step 5: Commit**

`````bash
git add internal/api/reviewui/
git commit -m "review page: comments on images" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 4: The viewer

**Files:**
- Create: `web/viewer.js`
- Modify: `web/questions.js`, `web/doc.js`, `web/main.js`, `web/review.html`, `web/review.css`
- Test: `jstest/viewer.test.js` (new), `jstest/main.test.js`, `reviewui_test.go`

**Interfaces:**
- Consumes: `RV.imagesOf`, `RV.commentImage`, `RV.pick`, `RV.isOpen`.
- Produces: `RV.openViewer`, `RV.viewing`, `RV.syncViewer`, `RV.chosen`, `RV.choose`.

`viewer.js` must load before `findbar.js`: both listen for keys in the capture phase, and Escape has to close only the viewer. `jstest/main.test.js` exists already but `TestPageJS` never ran it; this task adds it to the list.

- [ ] **Step 1: Write the failing tests**

Create `internal/api/reviewui/jstest/viewer.test.js`:

`````js
'use strict';
// web/viewer.js (with web/questions.js, whose picks it makes) against a stub page.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const read = (name) => fs.readFileSync(path.join(__dirname, '../web', name), 'utf8');
const questionsSrc = read('questions.js');
const viewerSrc = read('viewer.js');
const flush = () => new Promise((r) => setImmediate(r));

function node(tag, attrs = {}, kids = []) {
  const classes = new Set();
  const on = {};
  const n = {
    tag, attrs: { ...attrs }, kids, id: attrs.id, hidden: !!attrs.hidden, disabled: false, inert: false,
    textContent: attrs.text || '', focused: 0,
    classList: {
      add: (c) => classes.add(c), remove: (c) => classes.delete(c), contains: (c) => classes.has(c),
      toggle: (c) => (classes.has(c) ? classes.delete(c) : classes.add(c)),
    },
    addEventListener: (k, f) => { on[k] = f; },
    click: () => (on.click || attrs.onclick)(),
    setAttribute: (k, v) => { n.attrs[k] = v; },
    getAttribute: (k) => n.attrs[k] ?? null,
    focus: () => { n.focused++; },
  };
  return n;
}

const picture = (n, option, extra = {}) => ({
  block: 'b1', index: 1, n, pos: 0, src: '/img/' + n, alt: 'alt ' + n, caption: 'Option ' + n, option, quote: 'Image ' + n, ...extra,
});

function page({ status = 'open', kind = 'question', type = 'radio', images = [picture(0, 0), picture(1, 1)], answers = [], api } = {}) {
  const calls = { keys: [], commented: [], saved: [] };
  const head = node('header');
  const toast = node('div', { id: 'toast' });
  const body = node('body');
  body.children = [head, toast];
  body.append = (e) => { body.children.push(e); };
  const html = node('html');
  const composer = node('div', { id: 'composer', hidden: true });
  const thumb = node('button');
  const inputs = [0, 1].map((v) => ({ name: 'q-b1', value: String(v), type, checked: false }));
  const list = { images };
  const RV = {
    state: { review: { id: 9, status }, blocks: [{ id: 'b1', kind }], answers: [] },
    el: (tag, attrs, ...kids) => node(tag, attrs || {}, kids),
    $: (sel) => (sel === '#composer' ? composer : sel.startsWith('#doc .img-btn') ? thumb : null),
    $$: () => inputs,
    isOpen: () => RV.state.review.status === 'open',
    imagesOf: (block) => (block === 'b1' ? list.images : []),
    commentImage: (it) => { calls.commented.push(it.quote); return composer.hidden; },
    renderSummary() {}, apiError() {},
    api: async (method, url, sent) => { calls.saved.push(sent.selected); return api ? api() : { ok: true, status: 200 }; },
  };
  const document = {
    body, documentElement: html,
    addEventListener: (type_, fn, capture) => { if (type_ === 'keydown') calls.keys.push({ fn, capture }); },
  };
  const ctx = vm.createContext({ window: { RV }, document });
  vm.runInContext(questionsSrc, ctx);
  vm.runInContext(viewerSrc, ctx);
  RV.adoptAnswers(answers);
  const box = () => body.children.find((e) => e.id === 'viewer');
  const ui = () => {
    const [top, stage, caption, actions] = box().kids;
    const [prev, choose, comment, next] = actions.kids;
    const scroll = stage.kids[0];
    return { close: top.kids[0], scroll, img: scroll.kids[0], caption, prev, choose, comment, next };
  };
  const press = (key, extra = {}) => {
    const e = { key, stopped: false, prevented: false, ...extra };
    e.stopImmediatePropagation = () => { e.stopped = true; };
    e.preventDefault = () => { e.prevented = true; };
    calls.keys[0].fn(e);
    return e;
  };
  return { RV, calls, box, ui, press, head, toast, html, composer, thumb, inputs, list };
}

const plain = (v) => JSON.parse(JSON.stringify(v));

test('opening shows the picture over an inert page, and closing gives it back', () => {
  const { RV, box, ui, head, toast, html, thumb } = page();
  assert.equal(RV.viewing(), false);
  RV.openViewer('b1', 0);
  assert.equal(RV.viewing(), true);
  assert.equal(box().hidden, false);
  assert.equal(ui().img.attrs.src, '/img/0');
  assert.equal(ui().caption.textContent, 'Option 0');
  assert.equal(ui().close.focused, 1);
  assert.equal(head.inert, true);
  assert.equal(toast.inert, false);
  assert.equal(html.classList.contains('viewing'), true);
  ui().close.click();
  assert.equal(RV.viewing(), false);
  assert.equal(box().hidden, true);
  assert.equal(head.inert, false);
  assert.equal(html.classList.contains('viewing'), false);
  assert.equal(thumb.focused, 1, 'focus returns to the picture');
});

test('Previous, Next and the arrow keys move between the pictures of a question', () => {
  const { RV, ui, press } = page();
  RV.openViewer('b1', 0);
  assert.equal(ui().prev.disabled, true);
  assert.equal(ui().next.disabled, false);
  ui().next.click();
  assert.equal(ui().img.attrs.src, '/img/1');
  assert.equal(ui().caption.textContent, 'Option 1');
  assert.equal(ui().next.disabled, true);
  press('ArrowRight'); // already the last one
  assert.equal(ui().img.attrs.src, '/img/1');
  assert.equal(press('ArrowLeft').prevented, true);
  assert.equal(ui().img.attrs.src, '/img/0');
});

test('a tap on the picture switches between fit and actual size; another picture starts fitted', () => {
  const { RV, ui } = page();
  RV.openViewer('b1', 0);
  ui().img.click();
  assert.equal(ui().scroll.classList.contains('actual'), true);
  ui().next.click();
  assert.equal(ui().scroll.classList.contains('actual'), false);
});

test('a picture outside a question has only Comment and Close', () => {
  const { RV, ui } = page({ kind: 'paragraph', images: [picture(0, null), picture(1, null)] });
  RV.openViewer('b1', 0);
  assert.deepEqual([ui().prev.hidden, ui().next.hidden, ui().choose.hidden, ui().comment.hidden], [true, true, true, false]);
});

test('after a decision Choose and Comment are hidden', () => {
  const { RV, ui } = page({ status: 'decided' });
  RV.openViewer('b1', 0);
  assert.deepEqual([ui().choose.hidden, ui().comment.hidden, ui().next.hidden], [true, true, false]);
});

test('Choose picks the option on screen, reads Chosen, and clears it when tapped again', async () => {
  const { RV, ui, inputs, calls } = page({ answers: [{ block: 'b1', selected: [0] }] });
  RV.openViewer('b1', 1);
  assert.equal(ui().choose.textContent, 'Choose');
  ui().choose.click();
  assert.equal(ui().choose.textContent, 'Chosen');
  assert.equal(ui().choose.attrs['aria-pressed'], 'true');
  assert.deepEqual(inputs.map((i) => i.checked), [false, true]);
  ui().choose.click();
  assert.equal(ui().choose.textContent, 'Choose');
  assert.deepEqual(inputs.map((i) => i.checked), [false, false]);
  await flush();
  assert.deepEqual(plain(calls.saved), [[1], []]);
});

test('Choose adds to and removes from a checkbox question', async () => {
  const { RV, ui, calls } = page({ type: 'checkbox', answers: [{ block: 'b1', selected: [1] }] });
  RV.openViewer('b1', 0);
  ui().choose.click();
  ui().choose.click();
  await flush();
  assert.deepEqual(plain(calls.saved), [[0, 1], [1]]);
});

test('a pick the server refused is undone in the viewer too', async () => {
  const { RV, ui } = page({ api: () => ({ ok: false, status: 0 }) });
  RV.openViewer('b1', 0);
  ui().choose.click();
  await flush();
  assert.equal(ui().choose.textContent, 'Choose');
});

test('Escape closes only the viewer, and no other shortcut runs while it is open', () => {
  const { RV, press, composer, calls } = page();
  assert.equal(calls.keys[0].capture, true);
  assert.equal(press('Escape').stopped, false, 'closed: the key is the page\'s');
  composer.hidden = false;
  RV.openViewer('b1', 0);
  assert.equal(press('c').stopped, true);
  assert.equal(press('Enter', { metaKey: true }).stopped, true);
  assert.equal(press('Escape').stopped, true);
  assert.equal(RV.viewing(), false);
  assert.equal(composer.hidden, false, 'the comment being written is kept');
});

test('Comment closes the viewer and comments on the picture on screen', () => {
  const { RV, ui, calls } = page();
  RV.openViewer('b1', 1);
  ui().comment.click();
  assert.equal(RV.viewing(), false);
  assert.deepEqual(calls.commented, ['Image 1']);
});

test('with a comment half written the viewer stays open', () => {
  const { RV, ui, calls, composer } = page();
  composer.hidden = false;
  RV.openViewer('b1', 0);
  ui().comment.click();
  assert.equal(RV.viewing(), true);
  assert.deepEqual(calls.commented, ['Image 0']); // web/images.js says why not
});

test('a redraw that drops the picture closes the viewer', () => {
  const { RV, list } = page();
  RV.openViewer('b1', 1);
  list.images = [];
  RV.syncViewer();
  assert.equal(RV.viewing(), false);
});
`````

Modify `internal/api/reviewui/jstest/main.test.js`:

`````diff
@@ -189,3 +189,15 @@ test('the poll leaves a lost pick for the decision to notice', async () => {
   await p.tick();
   assert.equal(await p.RV.answersSaved(), false);
 });
+
+test('nothing is redrawn while a picture is open in the viewer', async () => {
+  const p = await page(review());
+  const drawn = p.refreshed;
+  p.answer = review({ annotations: [{ id: 4 }] });
+  p.RV.viewing = () => true;
+  await p.tick();
+  assert.equal(p.refreshed, drawn);
+  p.RV.viewing = () => false;
+  await p.tick();
+  assert.equal(p.refreshed, drawn + 1);
+});
`````

Modify `internal/api/reviewui/reviewui_test.go`:

`````diff
@@ -84,8 +84,8 @@ var assetRef = regexp.MustCompile(`/r/assets/([A-Za-z0-9._-]+)`)
 func TestAssetsAreHashedTypedAndImmutable(t *testing.T) {
 	_, page := get(t, "/r/1")
 	refs := assetRef.FindAllStringSubmatch(page, -1)
-	if len(refs) != 19 { // app.css, review.css + anchor, drafts, find, doc, unsent, copy, copybtn, questions, images, select, comments, app, panel, dictate, mic, findbar, main
-		t.Fatalf("review shell references %d assets, want 19: %v", len(refs), refs)
+	if len(refs) != 20 { // app.css, review.css + anchor, drafts, find, doc, unsent, copy, copybtn, questions, images, viewer, select, comments, app, panel, dictate, mic, findbar, main
+		t.Fatalf("review shell references %d assets, want 20: %v", len(refs), refs)
 	}
 	hashed := regexp.MustCompile(`^[a-z]+\.[0-9a-f]{10}\.(js|css)$`)
 	for _, m := range refs {
@@ -193,14 +193,15 @@ func TestReactBundleIsEmbeddedAndServed(t *testing.T) {
 // jstest/find.test.js (the find bar's matching), jstest/comments.test.js (the summary's text
 // and the panel's order), jstest/dictate.test.js (the mic's gestures and how dictation lands on
 // a field), jstest/mic.test.js (the mic's controller and its bridge to the app),
-// jstest/copy.test.js (what the copy buttons copy) and jstest/images.test.js (the pictures'
-// buttons and the comments on them).
+// jstest/copy.test.js (what the copy buttons copy), jstest/images.test.js (the pictures'
+// buttons and the comments on them), jstest/viewer.test.js (the full-screen viewer) and
+// jstest/main.test.js (when the page redraws).
 func TestPageJS(t *testing.T) {
 	node, err := exec.LookPath("node")
 	if err != nil {
 		t.Skip("node not installed")
 	}
-	out, err := exec.Command(node, "--test", "jstest/anchor.test.js", "jstest/drafts.test.js", "jstest/decide.test.js", "jstest/find.test.js", "jstest/comments.test.js", "jstest/dictate.test.js", "jstest/mic.test.js", "jstest/copy.test.js", "jstest/images.test.js").CombinedOutput()
+	out, err := exec.Command(node, "--test", "jstest/anchor.test.js", "jstest/drafts.test.js", "jstest/decide.test.js", "jstest/find.test.js", "jstest/comments.test.js", "jstest/dictate.test.js", "jstest/mic.test.js", "jstest/copy.test.js", "jstest/images.test.js", "jstest/viewer.test.js", "jstest/main.test.js").CombinedOutput()
 	if err != nil {
 		t.Fatalf("node --test failed: %v\n%s", err, out)
 	}
@@ -472,3 +473,12 @@ func TestImageStyles(t *testing.T) {
 		}
 	}
 }
+
+// The viewer's key handler must run before the find bar's, so Escape closes the viewer alone.
+func TestViewerLoadsBeforeTheFindBar(t *testing.T) {
+	_, page := get(t, "/r/1")
+	viewer, find := strings.Index(page, "/r/assets/viewer."), strings.Index(page, "/r/assets/findbar.")
+	if viewer < 0 || find < 0 || viewer > find {
+		t.Errorf("viewer.js at %d must come before findbar.js at %d", viewer, find)
+	}
+}
`````

- [ ] **Step 2: Run them to see them fail**

`````bash
go test -count=1 ./internal/api/reviewui/...
`````

Expected: FAIL: 19 assets instead of 20, `node --test failed`, and `viewer.js at -1 must come before findbar.js`.

- [ ] **Step 3: Implement**

Create `internal/api/reviewui/web/viewer.js`:

`````js
'use strict';
// The full-screen view of one picture, over the page. In a question it moves between the
// question's pictures and picks the option on screen. It holds a block id and a number, never
// an element of the document, so a redraw underneath cannot leave it pointing at nothing.
(function () {
  const RV = window.RV;
  const { el, $ } = RV;
  let at = null;    // { block, n } while open
  let ui = null;    // built on the first open
  let behind = [];  // what was made inert

  const button = (text, onclick, cls = '') => el('button', { type: 'button', class: 'btn ' + cls, text, onclick });

  function build() {
    const img = el('img', { class: 'viewer-img' });
    const scroll = el('div', { class: 'viewer-scroll' }, img);
    // Between fit and actual size; at actual size the picture scrolls.
    img.addEventListener('click', () => scroll.classList.toggle('actual'));
    const u = {
      img, scroll,
      close: button('Close', close, 'viewer-close'),
      caption: el('p', { class: 'viewer-caption' }),
      prev: button('Previous', () => step(-1)),
      choose: button('Choose', choose, 'viewer-choose'),
      comment: button('Comment', comment),
      next: button('Next', () => step(1)),
    };
    u.box = el('div', { id: 'viewer', role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Image', hidden: true },
      el('div', { class: 'viewer-top' }, u.close),
      el('div', { class: 'viewer-stage' }, scroll),
      u.caption,
      el('div', { class: 'viewer-actions' }, u.prev, u.choose, u.comment, u.next));
    document.body.append(u.box);
    return u;
  }

  const item = () => RV.imagesOf(at.block)[at.n];
  // Only a question's pictures are stepped through.
  const siblings = () => (RV.state.blocks.some((b) => b.id === at.block && b.kind === 'question') ? RV.imagesOf(at.block) : []);

  function draw() {
    const it = item();
    if (!it) { close(); return; } // the document changed under it
    if (ui.img.getAttribute('src') !== it.src) {
      ui.img.setAttribute('src', it.src);
      ui.scroll.classList.remove('actual');
    }
    ui.img.setAttribute('alt', it.alt);
    ui.caption.textContent = it.caption;
    const many = siblings().length > 1;
    ui.prev.hidden = ui.next.hidden = !many;
    ui.prev.disabled = at.n === 0;
    ui.next.disabled = at.n >= siblings().length - 1;
    const open = RV.isOpen();
    ui.comment.hidden = !open;
    ui.choose.hidden = !open || it.option == null;
    if (!ui.choose.hidden) {
      const chosen = RV.chosen(it.block, it.option);
      ui.choose.textContent = chosen ? 'Chosen' : 'Choose';
      ui.choose.setAttribute('aria-pressed', String(chosen));
    }
  }

  function step(d) {
    const n = at.n + d;
    if (n < 0 || n >= siblings().length) return;
    at = { block: at.block, n };
    draw();
  }

  function choose() {
    const it = item();
    RV.choose(it.block, it.option);
    draw();
  }

  function comment() {
    const it = item();
    // With a comment already being written the viewer stays, and a toast says why.
    if ($('#composer').hidden) close();
    RV.commentImage(it);
  }

  function close() {
    if (!at) return;
    const from = $(`#doc .img-btn[data-block="${at.block}"][data-n="${at.n}"]`);
    at = null;
    ui.box.hidden = true;
    for (const e of behind) e.inert = false;
    behind = [];
    document.documentElement.classList.remove('viewing');
    if (from) from.focus({ preventScroll: true });
  }

  RV.viewing = () => !!at; // web/main.js does not redraw meanwhile

  RV.openViewer = function (block, n) {
    if (at || !RV.imagesOf(block)[n]) return;
    if (!ui) ui = build();
    at = { block, n };
    // Keeps focus and screen readers in the viewer; the toast stays readable.
    behind = Array.from(document.body.children).filter((e) => e !== ui.box && e.id !== 'toast' && !e.inert);
    for (const e of behind) e.inert = true;
    document.documentElement.classList.add('viewing');
    ui.box.hidden = false;
    draw();
    ui.close.focus();
  };

  // Called after the document is drawn again (web/doc.js, web/questions.js).
  RV.syncViewer = () => { if (at) draw(); };

  // Capture phase and loaded before web/findbar.js: while open, no other shortcut of the page
  // runs. Escape closes only the viewer, so a comment being written under it is kept.
  document.addEventListener('keydown', (e) => {
    if (!at) return;
    e.stopImmediatePropagation();
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key === 'Escape') { e.preventDefault(); close(); return; }
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') { e.preventDefault(); step(e.key === 'ArrowLeft' ? -1 : 1); }
  }, true);
})();
`````

Modify `internal/api/reviewui/web/questions.js`:

`````diff
@@ -60,10 +60,26 @@
       setPick(block, back);
       for (const i of inputs(block)) i.checked = back.includes(Number(i.value));
       RV.renderSummary();
+      if (RV.syncViewer) RV.syncViewer(); // web/viewer.js: its Choose button
       RV.apiError(res, 'Could not save the answer.');
     });
   };
 
+  RV.chosen = (block, option) => pickOf(block).includes(option);
+
+  // Picks or clears an option from outside the document (web/viewer.js), as a tap on it would.
+  RV.choose = function (block, option) {
+    const all = inputs(block);
+    const input = all.find((i) => Number(i.value) === option);
+    if (!input || !RV.isOpen()) return;
+    const now = pickOf(block);
+    let selected;
+    if (now.includes(option)) selected = now.filter((x) => x !== option);
+    else selected = input.type === 'radio' ? [option] : [...now, option].sort((a, b) => a - b);
+    for (const i of all) i.checked = selected.includes(Number(i.value));
+    RV.pick(block, selected);
+  };
+
   // Called for each block body as it is rendered (web/doc.js).
   RV.wireQuestion = function (body, b) {
     if (b.kind !== 'question') return;
`````

Modify `internal/api/reviewui/web/doc.js`:

`````diff
@@ -153,6 +153,7 @@
     if (RV.state.diffOn) RV.renderDiff();
     else RV.renderDoc();
     RV.renderPanel();
+    if (RV.syncViewer) RV.syncViewer(); // web/viewer.js
     if (RV.renderUnsent) RV.renderUnsent();
     if (RV.find) RV.find.refresh(); // web/findbar.js: search the new text nodes again
   };
`````

Modify `internal/api/reviewui/web/main.js`:

`````diff
@@ -104,12 +104,12 @@
   // Another device may have annotated or decided: look again when the page comes back, when the
   // network does, and every POLL_MS while it is on screen. Not while drawing the page again
   // would get in the way: a comment being typed, a passage selected, dictation writing to a
-  // field, an answer being saved, or a decision on its way.
+  // field, an answer being saved, a decision on its way, or a picture open in the viewer.
   const POLL_MS = 15000;
   const selecting = () => { const s = window.getSelection(); return !!s && !s.isCollapsed; };
   const busy = () => document.hidden || !RV.state.review || RV.state.diffOn || !$('#composer').hidden
     || selecting() || !!(RV.mic && RV.mic.active()) || !!(RV.deciding && RV.deciding())
-    || RV.answersPending()
+    || RV.answersPending() || !!(RV.viewing && RV.viewing())
     || !!$('#decide-menu [aria-expanded="true"]'); // the Decide menu: the tap counts what was seen
   // What a redraw would change. By id: the server lists comments in document order, the page
   // appends the ones made here.
`````

Modify `internal/api/reviewui/web/review.html`:

`````diff
@@ -16,6 +16,7 @@
 <script src="/r/assets/copybtn.js" defer></script>
 <script src="/r/assets/questions.js" defer></script>
 <script src="/r/assets/images.js" defer></script>
+<script src="/r/assets/viewer.js" defer></script>
 <script src="/r/assets/select.js" defer></script>
 <script src="/r/assets/comments.js" defer></script>
 <script src="/r/assets/app.js" defer></script>
`````

Modify `internal/api/reviewui/web/review.css`:

`````diff
@@ -107,6 +107,20 @@ textarea { font: inherit; width: 100%; color: var(--fg); background: var(--bg);
 .has-images .img-missing { overflow-wrap: anywhere; }
 @media (min-width: 700px) { .question.has-images { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
 
+/* the picture viewer (web/viewer.js): over the page, the composer and the find bar; under the
+   toast. The picture fits the stage; .actual shows it at its own size, and the stage scrolls. */
+#viewer { position: fixed; z-index: 38; inset: 0; display: flex; flex-direction: column; gap: 8px; background: var(--bg); padding: calc(8px + env(safe-area-inset-top)) calc(12px + env(safe-area-inset-right)) calc(8px + env(safe-area-inset-bottom)) calc(12px + env(safe-area-inset-left)); }
+.viewer-top { display: flex; justify-content: flex-end; }
+.viewer-stage { position: relative; flex: 1 1 auto; min-height: 0; }
+.viewer-scroll { position: absolute; inset: 0; display: flex; overflow: auto; overscroll-behavior: contain; }
+.viewer-img { margin: auto; max-width: 100%; max-height: 100%; object-fit: contain; border: 1px solid var(--line); cursor: zoom-in; }
+.viewer-scroll.actual .viewer-img { flex: 0 0 auto; max-width: none; max-height: none; cursor: zoom-out; }
+.viewer-caption { margin: 0 auto; max-width: 780px; max-height: 4.8em; overflow: auto; text-align: center; font-size: 14px; }
+.viewer-actions { display: flex; justify-content: center; flex-wrap: wrap; gap: 8px; }
+.viewer-actions .btn, .viewer-close { min-height: 44px; padding: 8px 14px; cursor: pointer; }
+.btn.viewer-choose[aria-pressed="true"] { background: var(--accent); border-color: var(--accent); color: #fff; }
+html.viewing { overflow: hidden; }
+
 /* copy buttons (web/copybtn.js). Inside a block they are icons only: no text, so annotation
    offsets hold. The code's button sits outside the <pre>, which scrolls sideways under it. */
 .copy-btn { display: inline-flex; align-items: center; justify-content: center; gap: 5px; min-width: 32px; min-height: 32px; padding: 4px 8px; border: 1px solid var(--line); border-radius: 8px; background: var(--bg); color: var(--accent); font-size: 13px; cursor: pointer; }
`````

- [ ] **Step 4: Run the tests**

`````bash
go test -count=1 ./internal/api/reviewui/...
`````

Expected: `ok` for both packages.

- [ ] **Step 5: Commit**

`````bash
git add internal/api/reviewui/
git commit -m "review page: full-screen image viewer" -m "Co-Authored-By: Claude Sonnet 5.6 <noreply@anthropic.com>"
`````

---

## Task 5: Check in a real browser

The stub tests cannot show how a button inside a label behaves or how the cards are laid out.

**Files:** none committed. The script and screenshots are scratch.

- [ ] **Step 1: Save the script** as `/tmp/review-images-check/check.mjs` (it needs `chromium` and Node 22 or later):

`````js
// Drives the review page in headless Chromium over the DevTools protocol. Scratch only.
//   node check.mjs http://127.0.0.1:4613/r/3 outdir
import { spawn } from 'node:child_process';
import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

const [url, out] = process.argv.slice(2);
const profile = mkdtempSync(path.join(tmpdir(), 'cdp-'));
const chrome = spawn('chromium', ['--headless', '--remote-debugging-port=9333', `--user-data-dir=${profile}`, 'about:blank'], { stdio: 'ignore' });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let target;
for (let i = 0; i < 50 && !target; i++) {
  await sleep(200);
  try { target = (await (await fetch('http://127.0.0.1:9333/json')).json()).find((t) => t.type === 'page'); } catch (e) { /* not up yet */ }
}
const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((r) => { ws.onopen = r; });
let id = 0;
const waiting = new Map();
const problems = [];
ws.onmessage = (m) => {
  const d = JSON.parse(m.data);
  if (d.id) { waiting.get(d.id)(d); return; }
  if (d.method === 'Runtime.exceptionThrown') problems.push(d.params.exceptionDetails.exception?.description);
  if (d.method === 'Log.entryAdded' && d.params.entry.level === 'error') problems.push(d.params.entry.text);
};
const send = (method, params = {}) => new Promise((r) => { waiting.set(++id, r); ws.send(JSON.stringify({ id, method, params })); });
const js = async (expression) => (await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })).result.result.value;
const click = async (selector) => {
  const at = await js(`(() => { const e = document.querySelector(${JSON.stringify(selector)}); e.scrollIntoView({ block: 'center' });
    const r = e.getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2 }; })()`);
  for (const type of ['mousePressed', 'mouseReleased']) await send('Input.dispatchMouseEvent', { type, ...at, button: 'left', clickCount: 1 });
  await sleep(300);
};
const key = async (name, code) => {
  for (const type of ['keyDown', 'keyUp']) await send('Input.dispatchKeyEvent', { type, key: name, windowsVirtualKeyCode: code, ...(name === 'Enter' && type === 'keyDown' ? { text: '\r' } : {}) });
  await sleep(200);
};
const shot = async (name) => {
  const r = await send('Page.captureScreenshot', { format: 'png' });
  writeFileSync(path.join(out, name + '.png'), Buffer.from(r.result.data, 'base64'));
};
const state = (label) => js(`JSON.stringify({
  checked: [...document.querySelectorAll('#doc input')].map((i) => i.checked),
  viewer: !!document.querySelector('#viewer:not([hidden])'),
  composer: !document.querySelector('#composer').hidden,
  outlined: document.querySelectorAll('.img-commented').length,
  comments: document.querySelectorAll('#ann-list .ann').length,
})`).then((s) => console.log(label.padEnd(34), s));

await send('Runtime.enable');
await send('Log.enable');
await send('Page.enable');
for (const [name, width, height] of [['phone', 390, 844], ['wide', 1200, 800]]) {
  await send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false });
  await send('Page.navigate', { url });
  await sleep(1500);
  console.log(name, await js(`JSON.stringify([...document.querySelectorAll('.img-btn img')].map((i) => [i.clientWidth, i.clientHeight]))`),
    await js(`JSON.stringify([...document.querySelectorAll('.q-opt')].map((o) => [Math.round(o.getBoundingClientRect().x), Math.round(o.getBoundingClientRect().width)]))`),
    'overflow', await js('document.documentElement.scrollWidth - innerWidth'));
  await js(`document.querySelector('.question').scrollIntoView()`);
  await shot(name + '-cards');
  await js('scrollTo(0, 0)');
  await shot(name + '-top');
  await js('scrollTo(0, document.body.scrollHeight)');
  await shot(name + '-end');
}
await state('loaded');
await click('.q-opt .img-btn img');
await state('tapped image in option A');
await shot('viewer');
await click('#viewer .viewer-img');
await shot('viewer-actual');
await click('#viewer .viewer-img');
await click('#viewer .viewer-actions button:nth-child(4)');
await click('#viewer .viewer-choose');
await state('Next, Choose');
await shot('viewer-chosen');
await key('Escape', 27);
await state('Escape');
await click('.q-opt .img-btn img');
await click('#viewer .viewer-actions button:nth-child(3)');
await state('viewer Comment');
await js(`(() => { const t = document.querySelector('#composer textarea'); t.value = 'rounder bubbles'; t.dispatchEvent(new Event('input')); })()`);
await click('.q-opt .img-btn img');
await key('Escape', 27);
await state('viewer over comment, Escape');
await click('#composer button.primary');
await state('saved');
await shot('commented');
await click('#ann-list .ann');
await state('tapped the comment');
await click('.q-opt:nth-of-type(1) .q-label strong');
await state('tapped option text');
await click('.q-opt .img-btn img');
await key('Enter', 13);
await state('keyboard Enter on Close');
console.log('quote', await js(`document.querySelector('#ann-list blockquote').textContent`));
console.log('problems', JSON.stringify(problems));
ws.close();
chrome.kill();
process.exit(0);
`````

- [ ] **Step 2: Run it** from the repository root, against a fresh dev server (picks and comments stay in its memory):

`````bash
mkdir -p /tmp/review-images-check/shots
go build -o /tmp/review-images-check/devserver ./internal/api/reviewui/devserver
/tmp/review-images-check/devserver -addr 127.0.0.1:4613 -doc docs/examples/sample-doc-with-images.md >/tmp/review-images-check/server.log 2>&1 &
server=$!
sleep 1
timeout 100 node /tmp/review-images-check/check.mjs http://127.0.0.1:4613/r/3 /tmp/review-images-check/shots
kill $server
`````

Expected (image sizes and card positions within a few pixels):

`````
phone [[341,175],[232,504],[232,504]] [[29,317],[29,317]] overflow -15
wide [[778,399],[220,478],[220,478]] [[32,373],[413,373]] overflow -15
loaded                             {"checked":[false,false],"viewer":false,"composer":false,"outlined":0,"comments":0}
tapped image in option A           {"checked":[false,false],"viewer":true,"composer":false,"outlined":0,"comments":0}
Next, Choose                       {"checked":[false,true],"viewer":true,"composer":false,"outlined":0,"comments":0}
Escape                             {"checked":[false,true],"viewer":false,"composer":false,"outlined":0,"comments":0}
viewer Comment                     {"checked":[false,true],"viewer":false,"composer":true,"outlined":0,"comments":0}
viewer over comment, Escape        {"checked":[false,true],"viewer":false,"composer":true,"outlined":0,"comments":0}
saved                              {"checked":[false,true],"viewer":false,"composer":false,"outlined":1,"comments":1}
tapped the comment                 {"checked":[false,true],"viewer":false,"composer":false,"outlined":1,"comments":1}
tapped option text                 {"checked":[true,false],"viewer":false,"composer":false,"outlined":1,"comments":1}
keyboard Enter on Close            {"checked":[true,false],"viewer":false,"composer":false,"outlined":1,"comments":1}
quote Image images/sample-doc-with-images/a-bubbles.png: A: messages as chat bubbles
problems ["Failed to load resource: the server responded with a status of 404 (Not Found)"]
`````

The one 404 is the dev server's missing favicon. Any other problem, above all a CSP violation, is a bug.

- [ ] **Step 3: Look at the screenshots** in `/tmp/review-images-check/shots` with the Read tool: the phone has stacked cards, the wide window two side by side, the images have borders, the two placeholder labels are readable, and the viewer's buttons fit.

- [ ] **Step 4: Run the whole suite**

`````bash
go test ./...
git status --short
`````

Expected: every package `ok`, nothing to commit.

- [ ] **Step 5: Report the by-hand check.** It is the phase's "done when", it needs the iPhone and the Mac apps, and only the user can do it, after the server is deployed. Put this in your final summary and do not claim it passed. To try it in a browser before that: run the dev server with `-addr 0.0.0.0:4611`.

  In each app, on a published document with images (`claudio review` once phase 2 is in, or the hand-made requests of phase 1's Task 8):

  1. Tap an image: the viewer opens and nothing is picked.
  2. In the viewer, pinch, tap to actual size and scroll, then Previous, Next and Choose.
  3. Comment on an image, save, and tap the comment in the panel.
  4. On the Mac: arrow keys move, Escape closes the viewer and keeps a half-written comment.
  5. Send feedback and check that it quotes the image.

---

## Self-Review

| Spec requirement | Where |
|---|---|
| Cards, 700px, 60% height, proportion, border, accent on the picked card (already there) | Task 2 CSS, Task 5 |
| Tap image vs. tap text; real button, keyboard | Task 2, Task 5 |
| Viewer: fit and actual size, pinch, Previous, Next, arrows, caption, Choose/Chosen, Comment, Close, Escape | Task 4 (pinch is by hand) |
| Image outside a question; after a decision | Task 4 |
| No redraw while the viewer is open | Task 4 |
| Image comments: quote, outline, scroll from the panel | Task 3 |
| Placeholder and link drawn by CSS, no block text | Phase 1 CSS, test in Task 2 |
| Dev server, sample with committed PNGs | Task 1 |
| Page tests: quote, moving between options, no redraw, Escape keeps a comment | Tasks 3 and 4 |
| By hand on iPhone and Mac | Task 5, step 5 (the user) |

No server, API, CSP or app change. The `create_review` description and the guide are phase 4.
