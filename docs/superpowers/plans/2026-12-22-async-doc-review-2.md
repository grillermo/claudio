# Async Document Review P2: Render, Diff and Selection Page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship the `internal/review` package (goldmark blocks with line ranges, section ranges, `Feedback()` export, line diff and diff summary) and the embedded `/r/` and `/r/{id}` pages (HTML, vanilla JS, CSS) with iPhone touch text selection and the CSP, talking to the HTTP JSON contract of spec sections 7.2 and 8.

**Architecture:** `internal/review` is pure Go with no store, HTTP or `model` import, so it tests alone. `internal/api/reviewui` embeds `web/*` with `go:embed`, hashes each asset at start-up (`review.<hash10>.css`), rewrites the page shells to the hashed names, and exposes `Mount(mux)` for P3 to call. The page logic lives in five small scripts (pure anchor math, document render and highlights, selection and composer, panel and decisions, boot and keys); the pure part runs under `node --test` when Node is present. A throw-away `devserver` fakes the P3 API in memory so the page can be exercised in a real browser before P3 exists.

**Tech Stack:** Go 1.27, `github.com/yuin/goldmark` (GFM), `embed`, `net/http` 1.22 patterns, vanilla JS (no build step, no npm), CSS.

**Spec:** `docs/superpowers/specs/2026-12-22-claudio-async-document-review-design.md`, section 16 phase P2, plus section 5 (anchors) and section 10.1 (web page). Sections 7.2 and 8 are the contract the page speaks; section 12 gives the CSP.

---

## Scope and neighbours

This plan owns only:

- `internal/review/` (render, sections, feedback, diff).
- `internal/api/reviewui/` (embedded page, `Mount`, node tests, dev server).
- one section appended to `docs/e2e.md`.

It does **not** own, and must not create:

- `model.Review*`, tables, store methods, task approval columns: **P1**.
- `internal/api/reviews.go` routes, WebSocket events, APNs push, the 1 MiB / 500 annotation / 16 KiB limits, calling `reviewui.Mount`: **P3**. P3 also converts `model.ReviewAnnotation` to `review.Annotation` and `review.Block` to `model.ReviewBlock` (same JSON tags, a field-by-field copy).
- decision side effects, revision prompt text: **P5** (it calls `review.Feedback`).
- `WKWebView`, the native `claudio` message handler, `runJavaScriptConfirmPanel`: **P6**. This page never calls `alert`/`confirm`/`prompt`, so P6 needs no `WKUIDelegate` for it.

## The contract (what P3 and P5 can rely on)

**Go API of `internal/review`:**

```go
type Block struct { ID, Kind string; Level, LineStart, LineEnd int; HTML string }   // json: id kind level,omitempty line_start line_end html
func Render(src string) ([]Block, error)
func BlockNumber(id string) int                                   // "b12" -> 12, anything else -> -1
func SectionRange(blocks []Block, headingID string) (startID, endID string, ok bool)

type Annotation struct { Kind, StartBlock, EndBlock string; StartOffset, EndOffset int; Quote, Body string; LineStart, LineEnd int }
type FeedbackInput struct { Path string; Version int; Decision, Note string; Annotations []Annotation }
func Feedback(in FeedbackInput) string

type Hunk struct { Op string; OldStart, NewStart int; Lines []string }   // json: op old_start new_start lines; Op is "equal" | "add" | "del"
func Diff(oldText, newText string) []Hunk
type DiffSummary struct { Added, Removed int; Headings []string }
func Summarize(oldText, newText string) DiffSummary
func (DiffSummary) String() string                                // "+18 / -7 lines across 3 sections", "no changes"
```

**Embed paths:** `internal/api/reviewui/web/` holds `review.html`, `index.html`, `review.css`, `anchor.js`, `doc.js`, `select.js`, `panel.js`, `main.js`, `index.js`. Served as `GET /r/{$}` (index shell), `GET /r/{id}` (review shell, numeric id only, else 404) and `GET /r/assets/{file}` (hashed names such as `review.3f9a1c0b7d.css`, `Cache-Control: public, max-age=31536000, immutable`). Shells are `no-store`. Every response carries the spec section 12 CSP, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`.

**JSON the page expects from P3** (errors are `{"error": "..."}`, like `writeErr` in `internal/api/api.go`; every non-GET request from the page carries `Content-Type: application/json`):

| Call | Body | Answer the page reads |
|---|---|---|
| `GET /api/reviews?limit=100` | none | JSON array of `Review` (newest first, no content/blocks) |
| `GET /api/reviews/{id}` | none | `Review` with `blocks`, `annotations`, `previous_review_id`, `next_review_id`, `revision_task_id`, `change_summary`, `diff_summary` |
| `GET /api/reviews/{id}/diff` | none | `{"from": prevID, "to": id, "hunks": [Hunk...]}` (use `review.Diff`; `hunks` must be `[]`, never `null`) |
| `POST /api/reviews/{id}/annotations` | `kind, start_block, end_block, start_offset, end_offset, quote, prefix, suffix, line_start, line_end, body, source` | `201` + the stored `ReviewAnnotation`; `409` not open; `422` invalid |
| `PATCH /api/reviews/{id}/annotations/{aid}` | `{"body": "..."}` | `200` + stored annotation |
| `DELETE /api/reviews/{id}/annotations/{aid}` | none | `204` |
| `POST /api/reviews/{id}/decision` | `{"decision": "...", "note": "...", "source": "web"\|"ios"}` | `200` + `Review`; `409` + the stored `Review`; `422` + `{"error"}` |

Block ids are `b0`, `b1`, ... in document order, so `blocks[n].id === "b"+n`. Offsets are UTF-16 code units into the block's text content; `-1` means "whole block" (start `-1` = 0, end `-1` = block length).

---

## File structure

| File | Responsibility |
|---|---|
| `internal/review/render.go` | goldmark parse, top-level blocks, line ranges, HTML per block |
| `internal/review/sections.go` | `BlockNumber`, `SectionRange` |
| `internal/review/feedback.go` | `Feedback` markdown export |
| `internal/review/diff.go` | `Diff`, `Summarize`, `DiffSummary` |
| `internal/review/*_test.go` | tests for each of the above |
| `internal/api/reviewui/reviewui.go` | embed, asset hashing, `Mount`, security headers |
| `internal/api/reviewui/reviewui_test.go` | handler tests, node test runner |
| `internal/api/reviewui/web/review.html`, `index.html` | page shells (no inline script/style) |
| `internal/api/reviewui/web/review.css` | all styling, light/dark, touch and desktop bar |
| `internal/api/reviewui/web/anchor.js` | pure anchor and section math (DOM free) |
| `internal/api/reviewui/web/doc.js` | state, api helper, document render, highlights |
| `internal/api/reviewui/web/select.js` | selection to anchor, action bar, composer, annotation writes |
| `internal/api/reviewui/web/panel.js` | header, banners, drawer, decision footer, diff view |
| `internal/api/reviewui/web/main.js` | boot, refresh on focus, keyboard shortcuts |
| `internal/api/reviewui/web/index.js` | the `/r/` list |
| `internal/api/reviewui/jstest/anchor.test.js` | `node --test` for `anchor.js` |
| `internal/api/reviewui/devserver/` | fake API plus fixtures for browser checks |

---

### Task 1: goldmark dependency and `review.Render`

**Files:**
- Modify: `go.mod`, `go.sum`
- Create: `internal/review/render.go`
- Test: `internal/review/render_test.go`

- [ ] **Step 1: Add the dependency**

```bash
go get github.com/yuin/goldmark@latest
```

Expected: `go.mod` gains `github.com/yuin/goldmark vX.Y.Z` in the first `require` block. (`~/go/pkg/mod/github.com/yuin/goldmark` already has v1.8.x.)

- [ ] **Step 2: Write the failing test**

Create `internal/review/render_test.go`:

````go
package review

import (
	"strings"
	"testing"
)

// Line numbers are in the comments; the tests assert them.
var sampleDoc = strings.Join([]string{
	"# Title",                    // 1
	"",                           // 2
	"Intro with <script>alert(1)</script> and [x](javascript:alert(2)).", // 3
	"",                           // 4
	"## List",                    // 5
	"",                           // 6
	"- one",                      // 7
	"- two",                      // 8
	"",                           // 9
	"```go",                      // 10
	`fmt.Println("x")`,           // 11
	"```",                        // 12
	"",                           // 13
	"| a | b |",                  // 14
	"|---|---|",                  // 15
	"| 1 | 2 |",                  // 16
	"",                           // 17
	"> quoted",                   // 18
	"",                           // 19
	"---",                        // 20
	"",                           // 21
	"Last.",                      // 22
}, "\n") + "\n"

func TestRenderBlocks(t *testing.T) {
	blocks, err := Render(sampleDoc)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		id, kind         string
		level, start, end int
		html             string
	}{
		{"b0", "heading", 1, 1, 1, "<h1"},
		{"b1", "paragraph", 0, 3, 3, "<p>"},
		{"b2", "heading", 2, 5, 5, "<h2"},
		{"b3", "list", 0, 7, 8, "<ul>"},
		{"b4", "code", 0, 10, 12, "<pre"},
		{"b5", "table", 0, 14, 16, "<table"},
		{"b6", "quote", 0, 18, 18, "<blockquote>"},
		{"b7", "rule", 0, 20, 20, "<hr"},
		{"b8", "paragraph", 0, 22, 22, "Last."},
	}
	if len(blocks) != len(want) {
		t.Fatalf("got %d blocks, want %d: %+v", len(blocks), len(want), blocks)
	}
	for i, w := range want {
		b := blocks[i]
		if b.ID != w.id || b.Kind != w.kind || b.Level != w.level || b.LineStart != w.start || b.LineEnd != w.end {
			t.Errorf("block %d = {%s %s L%d %d-%d}, want {%s %s L%d %d-%d}",
				i, b.ID, b.Kind, b.Level, b.LineStart, b.LineEnd, w.id, w.kind, w.level, w.start, w.end)
		}
		if !strings.Contains(b.HTML, w.html) {
			t.Errorf("block %d html %q does not contain %q", i, b.HTML, w.html)
		}
	}
}

func TestRenderEscapesRawHTML(t *testing.T) {
	src := "<div onclick=\"x()\">hi</div>\n\n<script>alert(1)</script>\n\nText <img src=x onerror=alert(1)> end\n\n[a](javascript:alert(1))\n"
	blocks, err := Render(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		for _, bad := range []string{"<script", "onerror", "onclick", "javascript:", "<img"} {
			if strings.Contains(b.HTML, bad) {
				t.Errorf("block %s html %q contains %q", b.ID, b.HTML, bad)
			}
		}
	}
}

func TestRenderEdgeCases(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		kinds []string
		lines [][2]int
	}{
		{"empty", "", nil, nil},
		{"setext heading", "Title\n=====\n", []string{"heading"}, [][2]int{{1, 2}}},
		{"empty fence", "```\n```\n", []string{"code"}, [][2]int{{1, 2}}},
		{"two rules", "---\n\n***\n", []string{"rule", "rule"}, [][2]int{{1, 1}, {3, 3}}},
		{"fence right after paragraph", "para\n```\ncode\n```\n", []string{"paragraph", "code"}, [][2]int{{1, 1}, {2, 4}}},
		{"rule after fence", "```\nx\n```\n---\n", []string{"code", "rule"}, [][2]int{{1, 3}, {4, 4}}},
		{"no trailing newline", "a\n\nb", []string{"paragraph", "paragraph"}, [][2]int{{1, 1}, {3, 3}}},
		{"multi-line paragraph", "a\nb\nc\n\nd\n", []string{"paragraph", "paragraph"}, [][2]int{{1, 3}, {5, 5}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			blocks, err := Render(c.src)
			if err != nil {
				t.Fatal(err)
			}
			if len(blocks) != len(c.kinds) {
				t.Fatalf("got %d blocks (%+v), want %d", len(blocks), blocks, len(c.kinds))
			}
			for i, b := range blocks {
				if b.Kind != c.kinds[i] || b.LineStart != c.lines[i][0] || b.LineEnd != c.lines[i][1] {
					t.Errorf("block %d = %s %d-%d, want %s %d-%d", i, b.Kind, b.LineStart, b.LineEnd, c.kinds[i], c.lines[i][0], c.lines[i][1])
				}
			}
		})
	}
}
````

- [ ] **Step 3: Run it to see it fail**

Run: `go test ./internal/review/ -run TestRender -v`
Expected: FAIL to compile, `undefined: Render`.

- [ ] **Step 4: Implement `render.go`**

Create `internal/review/render.go`:

````go
// Package review turns a markdown document into the pieces the review page and the task
// system need: top-level blocks with source line ranges, section ranges, the Plannotator-style
// feedback export and a line diff. It has no store, HTTP or model dependency.
package review

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// Raw HTML stays off (goldmark's default): it is replaced by an HTML comment, and links with
// unsafe schemes such as javascript: are blanked. Do not add html.WithUnsafe().
var md = goldmark.New(goldmark.WithExtensions(extension.GFM))

// Block is one top-level markdown block, the unit annotations anchor to.
type Block struct {
	ID        string `json:"id"`              // "b0", "b1", ... in document order
	Kind      string `json:"kind"`            // heading | paragraph | list | code | table | quote | rule
	Level     int    `json:"level,omitempty"` // heading level 1-6
	LineStart int    `json:"line_start"`      // 1-based source lines, inclusive
	LineEnd   int    `json:"line_end"`
	HTML      string `json:"html"`
}

var closeFenceRe = regexp.MustCompile("^\\s{0,3}(`{3,}|~{3,})\\s*$")

// Render splits src into its top-level blocks.
//
// goldmark gives a source position only to some nodes, so a block starts at the first source
// line of its first descendant that has one (a fenced block starts one line earlier, at its
// opening fence). A block with no such anchor (a thematic break, an empty fence) starts at the
// next non-blank line after the previous block. A block ends on the last non-blank line before
// the next block starts, which also takes in lines goldmark drops, like a table's delimiter row.
func Render(src string) ([]Block, error) {
	b := []byte(src)
	doc := md.Parser().Parse(text.NewReader(b))
	ix := newLineIndex(b)

	type span struct {
		node        ast.Node
		start, last int
	}
	var spans []span
	prevLast := 0
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		start := firstLine(n, ix)
		if start == 0 {
			start = ix.nextNonBlank(prevLast + 1)
		}
		last := max(lastLine(n, ix), start)
		if _, ok := n.(*ast.FencedCodeBlock); ok && last+1 <= ix.count && closeFenceRe.Match(ix.text(last+1)) {
			last++
		}
		spans = append(spans, span{n, start, last})
		prevLast = last
	}

	blocks := make([]Block, 0, len(spans))
	for i, sp := range spans {
		end := ix.count
		if i+1 < len(spans) {
			end = spans[i+1].start - 1
		}
		for end > sp.last && ix.blank(end) {
			end--
		}
		end = max(end, sp.last)

		var buf bytes.Buffer
		if err := md.Renderer().Render(&buf, b, sp.node); err != nil {
			return nil, err
		}
		blk := Block{
			ID:        fmt.Sprintf("b%d", i),
			Kind:      kindOf(sp.node),
			LineStart: sp.start,
			LineEnd:   end,
			HTML:      strings.TrimSpace(buf.String()),
		}
		if h, ok := sp.node.(*ast.Heading); ok {
			blk.Level = h.Level
		}
		blocks = append(blocks, blk)
	}
	return blocks, nil
}

func kindOf(n ast.Node) string {
	switch n.(type) {
	case *ast.Heading:
		return "heading"
	case *ast.List:
		return "list"
	case *ast.FencedCodeBlock, *ast.CodeBlock:
		return "code"
	case *extast.Table:
		return "table"
	case *ast.Blockquote:
		return "quote"
	case *ast.ThematicBreak:
		return "rule"
	default:
		return "paragraph"
	}
}

// firstLine is the 1-based line where n starts, or 0 when no descendant carries a position.
func firstLine(n ast.Node, ix *lineIndex) int {
	if n.Type() == ast.TypeBlock { // Lines() panics on inline nodes
		if l := n.Lines(); l.Len() > 0 {
			ln := ix.of(l.At(0).Start)
			if _, ok := n.(*ast.FencedCodeBlock); ok {
				ln-- // Lines() holds the content only; the opening fence is the line above
			}
			return ln
		}
	}
	if t, ok := n.(*ast.Text); ok {
		return ix.of(t.Segment.Start)
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if ln := firstLine(c, ix); ln > 0 {
			return ln
		}
	}
	return 0
}

// lastLine is the last line holding text of n or any descendant, or 0.
func lastLine(n ast.Node, ix *lineIndex) int {
	last := 0
	if n.Type() == ast.TypeBlock {
		if l := n.Lines(); l.Len() > 0 {
			seg := l.At(l.Len() - 1)
			last = ix.of(max(seg.Start, seg.Stop-1))
		}
	}
	if t, ok := n.(*ast.Text); ok {
		last = max(last, ix.of(max(t.Segment.Start, t.Segment.Stop-1)))
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		last = max(last, lastLine(c, ix))
	}
	return last
}

type lineIndex struct {
	src    []byte
	starts []int // byte offset of each line start
	count  int   // number of lines; a final "\n" does not open another one
}

func newLineIndex(src []byte) *lineIndex {
	ix := &lineIndex{src: src, starts: []int{0}}
	for i, c := range src {
		if c == '\n' && i+1 < len(src) {
			ix.starts = append(ix.starts, i+1)
		}
	}
	ix.count = len(ix.starts)
	return ix
}

// of returns the 1-based line containing byte offset off.
func (ix *lineIndex) of(off int) int {
	return sort.Search(len(ix.starts), func(i int) bool { return ix.starts[i] > off })
}

func (ix *lineIndex) text(line int) []byte {
	from := ix.starts[line-1]
	to := len(ix.src)
	if line < len(ix.starts) {
		to = ix.starts[line]
	}
	return ix.src[from:to]
}

func (ix *lineIndex) blank(line int) bool { return len(bytes.TrimSpace(ix.text(line))) == 0 }

func (ix *lineIndex) nextNonBlank(from int) int {
	for l := from; l <= ix.count; l++ {
		if !ix.blank(l) {
			return l
		}
	}
	return ix.count
}
````

- [ ] **Step 5: Run the tests**

Run: `go test ./internal/review/ -run TestRender -v`
Expected: PASS. If a line range differs, print the blocks and work out whether the implementation or the expectation is wrong before touching either; the expectations were derived by hand from the numbered `sampleDoc`.

- [ ] **Step 6: Commit**

```bash
gofmt -l internal/review && go vet ./internal/review/
git add go.mod go.sum internal/review/render.go internal/review/render_test.go
git commit -m "review: render markdown into line-ranged blocks with goldmark

Annotations anchor to top-level blocks, so the review page and the
revision prompt need stable ids and source line ranges. Raw HTML stays
off so the page can inject block HTML without sanitising it again."
```

(End the commit message with the `Co-Authored-By` line from the session attribution.)

---

### Task 2: block numbers and section ranges

**Files:**
- Create: `internal/review/sections.go`
- Test: `internal/review/sections_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/review/sections_test.go`:

```go
package review

import "testing"

func TestBlockNumber(t *testing.T) {
	for id, want := range map[string]int{"b0": 0, "b12": 12, "": -1, "x": -1, "b": -1, "b-1": -1, "b+3": -1, "b1x": -1} {
		if got := BlockNumber(id); got != want {
			t.Errorf("BlockNumber(%q) = %d, want %d", id, got, want)
		}
	}
}

func TestSectionRange(t *testing.T) {
	blocks, err := Render("## A\n\ntext\n\n### B\n\ntext\n\n## C\n")
	if err != nil {
		t.Fatal(err)
	}
	// b0 ## A, b1 text, b2 ### B, b3 text, b4 ## C
	cases := []struct {
		id         string
		start, end string
		ok         bool
	}{
		{"b0", "b0", "b3", true}, // up to the next heading of the same level
		{"b2", "b2", "b3", true}, // a ### ends at the next heading of any higher or equal level
		{"b4", "b4", "b4", true}, // last section is just its heading
		{"b1", "", "", false},    // not a heading
		{"b9", "", "", false},    // unknown
	}
	for _, c := range cases {
		s, e, ok := SectionRange(blocks, c.id)
		if s != c.start || e != c.end || ok != c.ok {
			t.Errorf("SectionRange(%s) = %q %q %v, want %q %q %v", c.id, s, e, ok, c.start, c.end, c.ok)
		}
	}
}

func TestSectionRangeRunsToEndOfDocument(t *testing.T) {
	blocks, _ := Render("# Top\n\na\n\n## Sub\n\nb\n")
	s, e, ok := SectionRange(blocks, "b0")
	if s != "b0" || e != "b3" || !ok {
		t.Errorf("got %q %q %v, want b0 b3 true", s, e, ok)
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/review/ -run 'TestBlockNumber|TestSectionRange' -v`
Expected: FAIL to compile, `undefined: BlockNumber`.

- [ ] **Step 3: Implement**

Create `internal/review/sections.go`:

```go
package review

import "strconv"

// BlockNumber turns "b12" into 12. Anything else is -1.
func BlockNumber(id string) int {
	if len(id) < 2 || id[0] != 'b' {
		return -1
	}
	n, err := strconv.ParseUint(id[1:], 10, 31) // no sign, no spaces
	if err != nil {
		return -1
	}
	return int(n)
}

// SectionRange is the range "Delete section" marks: the heading headingID through the last block
// before the next heading of the same or a higher level (or the end of the document).
func SectionRange(blocks []Block, headingID string) (startID, endID string, ok bool) {
	for i, b := range blocks {
		if b.ID != headingID {
			continue
		}
		if b.Kind != "heading" {
			return "", "", false
		}
		end := i
		for j := i + 1; j < len(blocks); j++ {
			if blocks[j].Kind == "heading" && blocks[j].Level <= b.Level {
				break
			}
			end = j
		}
		return b.ID, blocks[end].ID, true
	}
	return "", "", false
}
```

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/review/ -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/review/sections.go internal/review/sections_test.go
git commit -m "review: section ranges for Delete section and block number parsing

Delete section marks a heading through the next heading of the same or a
higher level; the feedback export sorts annotations by block number."
```

---

### Task 3: `Feedback()` export

**Files:**
- Create: `internal/review/feedback.go`
- Test: `internal/review/feedback_test.go`

The text follows the earlier spec's section 9.3 layout (Plannotator's `exportAnnotations`) and this spec's section 5 table.

- [ ] **Step 1: Write the failing test**

Create `internal/review/feedback_test.go`:

````go
package review

import (
	"strings"
	"testing"
)

func lines(ls ...string) string { return strings.Join(ls, "\n") + "\n" }

func TestFeedbackApprovedNothingAttached(t *testing.T) {
	got := Feedback(FeedbackInput{Version: 1, Decision: "approved"})
	want := lines("# Document Feedback — version 1, approved", "", "Approved — no notes.")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFeedbackRejectedWithNoteOnly(t *testing.T) {
	got := Feedback(FeedbackInput{Version: 1, Decision: "rejected", Note: "  Wrong direction.  "})
	want := lines("# Document Feedback — version 1, rejected", "", "## Note", "Wrong direction.")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFeedbackOrdersByDocumentPosition(t *testing.T) {
	got := Feedback(FeedbackInput{
		Path: "docs/x.md", Version: 2, Decision: "changes_requested", Note: "Tighten section 3.",
		Annotations: []Annotation{ // given out of order
			{Kind: "deletion", StartBlock: "b9", EndBlock: "b10", StartOffset: -1, EndOffset: -1, Quote: "Old text", Body: "Redundant", LineStart: 40, LineEnd: 44},
			{Kind: "comment", StartBlock: "b3", EndBlock: "b3", StartOffset: 4, EndOffset: 15, Quote: "fast enough", Body: "Define fast.", LineStart: 12, LineEnd: 12},
		},
	})
	want := lines(
		"# Document Feedback — version 2, changes requested",
		"",
		"docs/x.md",
		"",
		"## Note",
		"Tighten section 3.",
		"",
		`## 1. Feedback on: "fast enough" (line 12)`,
		"> Define fast.",
		"",
		"## 2. Remove this (lines 40-44)",
		"```",
		"Old text",
		"```",
		"Reason: Redundant",
	)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFeedbackSameLineOrdersByBlockThenOffset(t *testing.T) {
	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Annotations: []Annotation{
		{Kind: "comment", StartBlock: "b2", EndBlock: "b2", StartOffset: 30, Quote: "second", Body: "B", LineStart: 5, LineEnd: 5},
		{Kind: "comment", StartBlock: "b2", EndBlock: "b2", StartOffset: 3, Quote: "first", Body: "A", LineStart: 5, LineEnd: 5},
	}})
	if i, j := strings.Index(got, `"first"`), strings.Index(got, `"second"`); i < 0 || j < 0 || i > j {
		t.Errorf("first must come before second:\n%s", got)
	}
}

func TestFeedbackQuoteWithFenceUsesLongerFence(t *testing.T) {
	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Annotations: []Annotation{
		{Kind: "deletion", Quote: "```go\nx := 1\n```", LineStart: 3, LineEnd: 5},
	}})
	want := lines(
		"# Document Feedback — version 1, changes requested",
		"",
		"## 1. Remove this (lines 3-5)",
		"````",
		"```go",
		"x := 1",
		"```",
		"````",
	)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFeedbackCommentHeadingIsOneLineAndClipped(t *testing.T) {
	long := strings.Repeat("word ", 60)
	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Annotations: []Annotation{
		{Kind: "comment", Quote: "line one\nline two", Body: "first\nsecond", LineStart: 7, LineEnd: 7},
		{Kind: "comment", Quote: long, Body: "x", LineStart: 9, LineEnd: 9},
	}})
	if !strings.Contains(got, `## 1. Feedback on: "line one line two" (line 7)`+"\n> first\n> second\n") {
		t.Errorf("multi-line quote/body not formatted:\n%s", got)
	}
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, "## 2.") && !strings.Contains(l, `…" (line 9)`) {
			t.Errorf("long quote not clipped in heading: %q", l)
		}
	}
}

func TestFenceFor(t *testing.T) {
	for in, want := range map[string]string{"x": "```", "a ``` b": "````", "``": "```", "`````": "``````"} {
		if got := fenceFor(in); got != want {
			t.Errorf("fenceFor(%q) = %q, want %q", in, got, want)
		}
	}
}
````

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/review/ -run 'TestFeedback|TestFenceFor' -v`
Expected: FAIL to compile, `undefined: Feedback`.

- [ ] **Step 3: Implement**

Create `internal/review/feedback.go`:

````go
package review

import (
	"fmt"
	"sort"
	"strings"
)

const (
	KindComment  = "comment"
	KindDeletion = "deletion"
)

// Annotation is the part of a stored annotation Feedback needs. P3 copies model.ReviewAnnotation
// into it; keeping the type here keeps this package free of the model and store packages.
type Annotation struct {
	Kind                  string // KindComment | KindDeletion
	StartBlock, EndBlock  string // "b4"
	StartOffset, EndOffset int
	Quote, Body           string
	LineStart, LineEnd    int
}

// FeedbackInput is one decided review.
type FeedbackInput struct {
	Path        string // may be empty (content-only review)
	Version     int
	Decision    string // approved | approved_with_note | changes_requested | rejected
	Note        string
	Annotations []Annotation
}

var decisionLabels = map[string]string{
	"approved":          "approved",
	"approved_with_note": "approved with note",
	"changes_requested": "changes requested",
	"rejected":          "rejected",
}

// Feedback is the markdown handed to the agent: the general note, then every annotation in
// document order. Deletions say "Remove this" with the quote in a fence; comments say
// "Feedback on" with the comment as a block quote.
func Feedback(in FeedbackInput) string {
	label, ok := decisionLabels[in.Decision]
	if !ok {
		label = in.Decision
	}
	anns := append([]Annotation(nil), in.Annotations...)
	sort.SliceStable(anns, func(i, j int) bool {
		a, b := anns[i], anns[j]
		if a.LineStart != b.LineStart {
			return a.LineStart < b.LineStart
		}
		if x, y := BlockNumber(a.StartBlock), BlockNumber(b.StartBlock); x != y {
			return x < y
		}
		return a.StartOffset < b.StartOffset
	})

	var sb strings.Builder
	fmt.Fprintf(&sb, "# Document Feedback — version %d, %s\n", in.Version, label)
	if in.Path != "" {
		fmt.Fprintf(&sb, "\n%s\n", in.Path)
	}
	note := strings.TrimSpace(in.Note)
	if note != "" {
		fmt.Fprintf(&sb, "\n## Note\n%s\n", note)
	}
	if note == "" && len(anns) == 0 {
		fmt.Fprintf(&sb, "\n%s — no notes.\n", strings.ToUpper(label[:1])+label[1:])
		return sb.String()
	}
	for i, a := range anns {
		ref := lineRef(a.LineStart, a.LineEnd)
		body := strings.TrimSpace(a.Body)
		if a.Kind == KindDeletion {
			fmt.Fprintf(&sb, "\n## %d. Remove this (%s)\n", i+1, ref)
			fence := fenceFor(a.Quote)
			fmt.Fprintf(&sb, "%s\n%s\n%s\n", fence, a.Quote, fence)
			if body != "" {
				fmt.Fprintf(&sb, "Reason: %s\n", body)
			}
			continue
		}
		fmt.Fprintf(&sb, "\n## %d. Feedback on: \"%s\" (%s)\n", i+1, shortQuote(a.Quote), ref)
		if body != "" {
			for _, l := range strings.Split(body, "\n") {
				fmt.Fprintf(&sb, "> %s\n", l)
			}
		}
	}
	return sb.String()
}

func lineRef(start, end int) string {
	if end <= start {
		return fmt.Sprintf("line %d", start)
	}
	return fmt.Sprintf("lines %d-%d", start, end)
}

// shortQuote makes a quote fit in a heading: one line, at most 120 characters.
func shortQuote(q string) string {
	s := strings.Join(strings.Fields(q), " ")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120]) + "…"
	}
	return s
}

// fenceFor returns a backtick fence longer than any backtick run inside s (at least three).
func fenceFor(s string) string {
	longest, run := 0, 0
	for _, c := range s {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}
````

- [ ] **Step 4: Run to see it pass**

Run: `gofmt -w internal/review && go test ./internal/review/ -v`
Expected: PASS (`gofmt -w` realigns the struct and map literals).

- [ ] **Step 5: Commit**

```bash
git add internal/review/feedback.go internal/review/feedback_test.go
git commit -m "review: Feedback() markdown export of decisions and annotations

One function builds the text the revision task and the CLI hand to the
agent, so every caller sees the same document-ordered feedback."
```

---

### Task 4: line diff and diff summary

**Files:**
- Create: `internal/review/diff.go`
- Test: `internal/review/diff_test.go`

`Diff` backs `GET /api/reviews/{id}/diff` and `Summarize` the push subtitle (`+18 / -7 lines`, decision D3).

- [ ] **Step 1: Write the failing test**

Create `internal/review/diff_test.go`:

````go
package review

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func ops(hs []Hunk) []string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Op+":"+strings.Join(h.Lines, ","))
	}
	return out
}

func TestDiffIdentical(t *testing.T) {
	got := ops(Diff("a\nb\n", "a\nb\n"))
	if want := []string{"equal:a,b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDiffEmptyIsNotNil(t *testing.T) {
	if got := Diff("", ""); got == nil || len(got) != 0 {
		t.Errorf("Diff of two empty texts = %#v, want empty non-nil slice", got)
	}
}

func TestDiffInsertKeepsLineNumbers(t *testing.T) {
	hs := Diff("a\nb\nc\n", "a\nx\nb\nc\n")
	if want := []string{"equal:a", "add:x", "equal:b,c"}; !reflect.DeepEqual(ops(hs), want) {
		t.Fatalf("got %v, want %v", ops(hs), want)
	}
	if hs[1].OldStart != 2 || hs[1].NewStart != 2 {
		t.Errorf("add starts at old %d new %d, want 2 2", hs[1].OldStart, hs[1].NewStart)
	}
	if hs[2].OldStart != 2 || hs[2].NewStart != 3 {
		t.Errorf("tail starts at old %d new %d, want 2 3", hs[2].OldStart, hs[2].NewStart)
	}
}

func TestDiffReplace(t *testing.T) {
	got := ops(Diff("a\nb\nc", "a\nB\nc"))
	if want := []string{"equal:a", "del:b", "add:B", "equal:c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDiffHugeChangeFallsBackToReplaceAll(t *testing.T) {
	var a, b []string
	for i := 0; i < 1500; i++ {
		a = append(a, fmt.Sprintf("old %d", i))
		b = append(b, fmt.Sprintf("new %d", i))
	}
	hs := Diff(strings.Join(a, "\n"), strings.Join(b, "\n"))
	if len(hs) != 2 || hs[0].Op != OpDel || hs[1].Op != OpAdd || len(hs[0].Lines) != 1500 || len(hs[1].Lines) != 1500 {
		t.Errorf("want one del hunk and one add hunk of 1500 lines, got %d hunks", len(hs))
	}
}

func TestSummarize(t *testing.T) {
	s := Summarize("# T\n\n## A\nold\n\n## B\nkeep\n", "# T\n\n## A\nnew\n\n## B\nkeep\n")
	if s.Added != 1 || s.Removed != 1 || !reflect.DeepEqual(s.Headings, []string{"A"}) {
		t.Errorf("got %+v", s)
	}
	if got, want := s.String(), "+1 / -1 lines across 1 section"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestSummarizeStringForms(t *testing.T) {
	cases := map[string]DiffSummary{
		"no changes":                       {},
		"+3 / -0 lines":                    {Added: 3},
		"+18 / -7 lines across 3 sections": {Added: 18, Removed: 7, Headings: []string{"a", "b", "c"}},
	}
	for want, s := range cases {
		if got := s.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}

func TestSummarizeIgnoresHashLinesInsideFences(t *testing.T) {
	s := Summarize("## A\n```\n# c\n```\n", "## A\n```\n# d\n```\n")
	if !reflect.DeepEqual(s.Headings, []string{"A"}) {
		t.Errorf("headings = %v, want [A]", s.Headings)
	}
}

func TestSummarizeRemovedHeadingCountsUnderItself(t *testing.T) {
	s := Summarize("## A\nx\n## B\ny\n", "## A\nx\n")
	if s.Removed != 2 || !reflect.DeepEqual(s.Headings, []string{"B"}) {
		t.Errorf("got %+v, want 2 removed under B", s)
	}
}
````

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/review/ -run 'TestDiff|TestSummarize' -v`
Expected: FAIL to compile, `undefined: Diff`.

- [ ] **Step 3: Implement**

Create `internal/review/diff.go`:

````go
package review

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	OpEqual = "equal"
	OpAdd   = "add"
	OpDel   = "del"
)

// maxDiffCells bounds the LCS table (int32 cells, so 4 MB). A change bigger than that in the
// middle of the document, after trimming common head and tail, is reported as delete-all then
// add-all instead of spending memory on an exact diff.
const maxDiffCells = 1_000_000

// Hunk is a run of consecutive lines with the same Op. OldStart and NewStart are the 1-based
// line numbers of its first line in the old and the new text (for an add hunk, OldStart is the
// old line the insertion lands before; for a del hunk, NewStart is the new line after it).
type Hunk struct {
	Op       string   `json:"op"`
	OldStart int      `json:"old_start"`
	NewStart int      `json:"new_start"`
	Lines    []string `json:"lines"`
}

type edit struct{ op, line string }

// Diff is a line diff of oldText against newText.
func Diff(oldText, newText string) []Hunk {
	a, b := splitLines(oldText), splitLines(newText)
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	var edits []edit
	for _, l := range a[:p] {
		edits = append(edits, edit{OpEqual, l})
	}
	ma, mb := a[p:len(a)-s], b[p:len(b)-s]
	if len(ma)*len(mb) > maxDiffCells {
		for _, l := range ma {
			edits = append(edits, edit{OpDel, l})
		}
		for _, l := range mb {
			edits = append(edits, edit{OpAdd, l})
		}
	} else {
		edits = append(edits, lcsEdits(ma, mb)...)
	}
	for _, l := range a[len(a)-s:] {
		edits = append(edits, edit{OpEqual, l})
	}
	return group(edits)
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

func lcsEdits(a, b []string) []edit {
	n, m := len(a), len(b)
	dp := make([][]int32, n+1) // dp[i][j] = LCS length of a[i:] and b[j:]
	for i := range dp {
		dp[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				dp[i][j] = dp[i+1][j+1] + 1
			case dp[i+1][j] >= dp[i][j+1]:
				dp[i][j] = dp[i+1][j]
			default:
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var out []edit
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			out = append(out, edit{OpEqual, a[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			out = append(out, edit{OpDel, a[i]})
			i++
		default:
			out = append(out, edit{OpAdd, b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, edit{OpDel, a[i]})
	}
	for ; j < m; j++ {
		out = append(out, edit{OpAdd, b[j]})
	}
	return out
}

func group(edits []edit) []Hunk {
	out := []Hunk{}
	oldNo, newNo := 1, 1
	for _, e := range edits {
		if n := len(out); n == 0 || out[n-1].Op != e.op {
			out = append(out, Hunk{Op: e.op, OldStart: oldNo, NewStart: newNo})
		}
		h := &out[len(out)-1]
		h.Lines = append(h.Lines, e.line)
		if e.op != OpAdd {
			oldNo++
		}
		if e.op != OpDel {
			newNo++
		}
	}
	return out
}

// DiffSummary counts the change and names the sections it touches.
type DiffSummary struct {
	Added, Removed int
	Headings       []string // headings the changed lines sit under, in order of first change
}

var (
	headRe  = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$`)
	fenceRe = regexp.MustCompile("^\\s{0,3}(```|~~~)")
)

// Summarize compares two versions. A changed line belongs to the nearest heading above it in
// its own version (old text for removed lines, new text for added ones); `#` lines inside code
// fences are not headings.
func Summarize(oldText, newText string) DiffSummary {
	oldHeads := headingsPerLine(splitLines(oldText))
	newHeads := headingsPerLine(splitLines(newText))
	var s DiffSummary
	seen := map[string]bool{}
	note := func(h string) {
		if h != "" && !seen[h] {
			seen[h] = true
			s.Headings = append(s.Headings, h)
		}
	}
	for _, h := range Diff(oldText, newText) {
		for k := range h.Lines {
			switch h.Op {
			case OpAdd:
				s.Added++
				note(newHeads[h.NewStart-1+k])
			case OpDel:
				s.Removed++
				note(oldHeads[h.OldStart-1+k])
			}
		}
	}
	return s
}

func headingsPerLine(lines []string) []string {
	out := make([]string, len(lines))
	cur, fence := "", ""
	for i, l := range lines {
		if m := fenceRe.FindStringSubmatch(l); m != nil {
			if fence == "" {
				fence = m[1]
			} else if fence == m[1] {
				fence = ""
			}
		} else if fence == "" {
			if m := headRe.FindStringSubmatch(l); m != nil {
				cur = m[1]
			}
		}
		out[i] = cur
	}
	return out
}

// String is the push subtitle and the change banner: "+18 / -7 lines across 3 sections".
func (s DiffSummary) String() string {
	if s.Added == 0 && s.Removed == 0 {
		return "no changes"
	}
	out := fmt.Sprintf("+%d / -%d lines", s.Added, s.Removed)
	switch n := len(s.Headings); n {
	case 0:
	case 1:
		out += " across 1 section"
	default:
		out += fmt.Sprintf(" across %d sections", n)
	}
	return out
}
````

- [ ] **Step 4: Run to see it pass**

Run: `gofmt -l internal/review; go vet ./internal/review/ && go test ./internal/review/... -v`
Expected: PASS for all of `internal/review`. This is the done criterion `go test ./internal/review/...`.

- [ ] **Step 5: Commit**

```bash
git add internal/review/diff.go internal/review/diff_test.go
git commit -m "review: line diff and +N / -M summary for version changes

The revised-version push and the page's diff view need a diff without an
external binary; huge rewrites fall back to replace-all to bound memory."
```

---

### Task 5: `anchor.js`, the DOM-free page logic, with node tests

**Read first:** `~/c/agents-configs/reference/single-node-version.md`. This task adds no `package.json`, installs nothing and never switches Node versions; `node --test` needs no packages. If `node` is not on the PATH of this machine, write the files, skip the node run, and say so in the commit message.

**Files:**
- Create: `internal/api/reviewui/web/anchor.js`
- Test: `internal/api/reviewui/jstest/anchor.test.js`

- [ ] **Step 1: Write the failing test**

Create `internal/api/reviewui/jstest/anchor.test.js`:

```js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const A = require('../web/anchor.js');

test('blockNumber', () => {
  assert.equal(A.blockNumber('b0'), 0);
  assert.equal(A.blockNumber('b12'), 12);
  assert.equal(A.blockNumber('x'), -1);
  assert.equal(A.blockNumber('b-1'), -1);
  assert.equal(A.blockNumber(undefined), -1);
});

test('single block anchor has context', () => {
  const a = A.buildAnchor(['Hello brave new world'], 0, 6, 0, 11);
  assert.deepEqual(a, { quote: 'brave', prefix: 'Hello ', suffix: ' new world' });
});

test('context is clipped to 32 UTF-16 units each side', () => {
  const text = 'x'.repeat(40) + 'WORD' + 'y'.repeat(40);
  const a = A.buildAnchor([text], 0, 40, 0, 44);
  assert.equal(a.quote, 'WORD');
  assert.equal(a.prefix, 'x'.repeat(32));
  assert.equal(a.suffix, 'y'.repeat(32));
});

test('multi-block quote joins block texts with newlines', () => {
  const a = A.buildAnchor(['alpha beta', 'gamma', 'delta epsilon'], 0, 6, 2, 5);
  assert.deepEqual(a, { quote: 'beta\ngamma\ndelta', prefix: 'alpha ', suffix: ' epsilon' });
});

test('-1 offsets mean the whole block', () => {
  assert.deepEqual(A.buildAnchor(['a', 'gamma', 'c'], 1, -1, 1, -1), { quote: 'gamma', prefix: '', suffix: '' });
  assert.deepEqual(A.buildAnchor(['one', 'two', 'three'], 0, -1, 2, -1),
    { quote: 'one\ntwo\nthree', prefix: '', suffix: '' });
});

test('a prefix never starts in the middle of a surrogate pair', () => {
  const text = '\u{1F600}' + 'b'.repeat(31) + 'WORD'; // emoji is 2 units: the 32-unit window would cut it
  const a = A.buildAnchor([text], 0, 33, 0, 37);
  assert.equal(a.quote, 'WORD');
  assert.equal(a.prefix, 'b'.repeat(31));
});

test('a suffix never ends in the middle of a surrogate pair', () => {
  const text = 'WORD' + 'b'.repeat(31) + '\u{1F600}';
  const a = A.buildAnchor([text], 0, 0, 0, 4);
  assert.equal(a.suffix, 'b'.repeat(31));
});

test('sectionRange', () => {
  const blocks = [
    { kind: 'heading', level: 2 }, // 0 ## A
    { kind: 'paragraph' },         // 1
    { kind: 'heading', level: 3 }, // 2 ### B
    { kind: 'paragraph' },         // 3
    { kind: 'heading', level: 2 }, // 4 ## C
  ];
  assert.deepEqual(A.sectionRange(blocks, 0), [0, 3]);
  assert.deepEqual(A.sectionRange(blocks, 2), [2, 3]);
  assert.deepEqual(A.sectionRange(blocks, 4), [4, 4]);
  assert.equal(A.sectionRange(blocks, 1), null);
  assert.equal(A.sectionRange(blocks, 9), null);
});

test('clip', () => {
  assert.equal(A.clip('short', 10), 'short');
  assert.equal(A.clip('a  b\nc', 10), 'a b c');
  assert.equal(A.clip('x'.repeat(20), 5), 'xxxxx…');
});
```

- [ ] **Step 2: Run to see it fail**

Run: `node --test internal/api/reviewui/jstest/anchor.test.js`
Expected: FAIL, `Cannot find module '../web/anchor.js'`.

- [ ] **Step 3: Implement**

Create `internal/api/reviewui/web/anchor.js`:

```js
'use strict';
// Pure helpers for the review page. No DOM, so `node --test` runs them (see jstest/).
(function () {
  const CTX = 32; // characters of context kept on each side of a quote (spec section 5, D5)

  function blockNumber(id) {
    const m = /^b(\d+)$/.exec(String(id));
    return m ? parseInt(m[1], 10) : -1;
  }

  // Cutting a window out of a string can split an emoji; drop the orphaned half.
  function dropBrokenPair(s, atStart) {
    if (!s) return s;
    if (atStart) {
      const c = s.charCodeAt(0);
      return c >= 0xdc00 && c <= 0xdfff ? s.slice(1) : s;
    }
    const c = s.charCodeAt(s.length - 1);
    return c >= 0xd800 && c <= 0xdbff ? s.slice(0, -1) : s;
  }

  // texts[i] is the text content of block i. Offsets are UTF-16 units; -1 means the whole block.
  function buildAnchor(texts, startBlock, startOffset, endBlock, endOffset) {
    const first = texts[startBlock];
    const last = texts[endBlock];
    const so = startOffset < 0 ? 0 : startOffset;
    const eo = endOffset < 0 ? last.length : endOffset;
    let quote;
    if (startBlock === endBlock) {
      quote = first.slice(so, eo);
    } else {
      const parts = [first.slice(so)];
      for (let i = startBlock + 1; i < endBlock; i++) parts.push(texts[i]);
      parts.push(last.slice(0, eo));
      quote = parts.join('\n');
    }
    return {
      quote,
      prefix: dropBrokenPair(first.slice(Math.max(0, so - CTX), so), true),
      suffix: dropBrokenPair(last.slice(eo, eo + CTX), false),
    };
  }

  // The blocks of the section headed by blocks[i]: [first, last] indexes, or null if it is not a heading.
  function sectionRange(blocks, i) {
    const h = blocks[i];
    if (!h || h.kind !== 'heading') return null;
    let end = i;
    for (let k = i + 1; k < blocks.length; k++) {
      if (blocks[k].kind === 'heading' && blocks[k].level <= h.level) break;
      end = k;
    }
    return [i, end];
  }

  // One line of at most n characters, for the drawer and the composer.
  function clip(s, n) {
    const one = String(s).replace(/\s+/g, ' ').trim();
    return one.length > n ? one.slice(0, n) + '…' : one;
  }

  const api = { blockNumber, buildAnchor, sectionRange, clip };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else window.RVAnchor = api;
})();
```

- [ ] **Step 4: Run to see it pass**

Run: `node --test internal/api/reviewui/jstest/anchor.test.js`
Expected: all 9 tests PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui/web/anchor.js internal/api/reviewui/jstest/anchor.test.js
git commit -m "reviewui: DOM-free anchor and section helpers with node tests

The quote/prefix/suffix anchors and the section range are the parts of
the page that can be wrong without anyone noticing, so they are pure and
tested; the DOM code in later commits only feeds them."
```

---

### Task 6: `review.css`

**Files:**
- Create: `internal/api/reviewui/web/review.css`

No unit test; Task 9 and the manual check cover it. Rules are written for the CSP: no inline style attributes anywhere (JS sets `element.style.x`, which CSP allows).

- [ ] **Step 1: Write the stylesheet**

Create `internal/api/reviewui/web/review.css`:

```css
:root {
  color-scheme: light dark;
  --bg: #ffffff; --fg: #1d1d1f; --muted: #6b6b73; --line: #e4e4e8; --panel: #f6f6f8;
  --accent: #0a62d0; --good: #1a7f37; --bad: #c62828; --warn-bg: #fff4d6;
  --hl-comment: #ffe97a; --hl-del: #ffd2d2; --add-bg: #e6f6ea; --del-bg: #fdeaea;
  --footer-h: 0px;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #111114; --fg: #ececf0; --muted: #9a9aa5; --line: #2c2c33; --panel: #1b1b20;
    --accent: #6aa8ff; --good: #4cc38a; --bad: #ff7b7b; --warn-bg: #3a3320;
    --hl-comment: #6b5f12; --hl-del: #6b2323; --add-bg: #17351f; --del-bg: #3a1c1c;
  }
}
* { box-sizing: border-box; }
html { -webkit-text-size-adjust: 100%; }
body {
  margin: 0; background: var(--bg); color: var(--fg);
  font: 16px/1.55 -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
  padding-bottom: calc(var(--footer-h) + 72px + env(safe-area-inset-bottom));
}
a { color: var(--accent); }
button { font: inherit; color: inherit; -webkit-user-select: none; user-select: none; }
textarea { font: inherit; width: 100%; color: var(--fg); background: var(--bg); border: 1px solid var(--line); border-radius: 8px; padding: 8px; }
[hidden] { display: none !important; }

/* header */
#head { padding: 12px 16px 4px; max-width: 1180px; margin: 0 auto; }
.head-top { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; font-size: 14px; }
.head-top .nav { margin-right: auto; text-decoration: none; }
.ios .nav { display: none; }
.ios .head-top { justify-content: flex-end; }
#head h1 { font-size: 22px; margin: 8px 0 2px; line-height: 1.25; }
.meta { color: var(--muted); font-size: 13px; display: flex; gap: 12px; flex-wrap: wrap; }
.summary { margin: 8px 0; font-size: 14px; color: var(--muted); }
.summary summary { cursor: pointer; }
.badge, .pill { border-radius: 999px; padding: 2px 10px; font-size: 12px; border: 1px solid var(--line); background: var(--panel); }
.pill.good { color: var(--good); border-color: var(--good); }
.pill.bad { color: var(--bad); border-color: var(--bad); }
.pill.busy { color: var(--accent); border-color: var(--accent); }
.pill.muted { color: var(--muted); }
.linkish { background: none; border: 0; padding: 4px 6px; color: var(--accent); cursor: pointer; }

/* banners */
#banners { max-width: 1180px; margin: 0 auto; padding: 0 16px; }
.banner { background: var(--panel); border: 1px solid var(--line); border-radius: 10px; padding: 10px 12px; margin: 8px 0; font-size: 14px; }
.banner.warn { background: var(--warn-bg); }
.banner p { margin: 4px 0; }
.banner button { margin-top: 4px; border: 1px solid var(--line); background: var(--bg); border-radius: 8px; padding: 6px 10px; }

/* layout: document column plus a notes column on wide screens */
#layout { max-width: 1180px; margin: 0 auto; display: block; padding: 0 16px; }
#doc { min-width: 0; max-width: 780px; -webkit-user-select: text; user-select: text; }
@media (min-width: 900px) {
  #layout { display: grid; grid-template-columns: minmax(0, 1fr) 320px; gap: 24px; }
  #drawer { position: sticky; top: 12px; align-self: start; max-height: calc(100vh - 24px - var(--footer-h)); overflow: auto; }
  #notes-toggle { display: none; }
}

/* document blocks */
.blk { position: relative; padding-left: 28px; margin: 0; }
.blk-body { -webkit-touch-callout: default; }
.blk-body > :first-child { margin-top: 0.4em; }
.blk-body > :last-child { margin-bottom: 0.4em; }
.blk-body pre { background: var(--panel); padding: 10px 12px; border-radius: 8px; overflow-x: auto; font-size: 13px; }
.blk-body code { font: 13px ui-monospace, SFMono-Regular, Menlo, monospace; }
.blk-body table { border-collapse: collapse; display: block; overflow-x: auto; }
.blk-body th, .blk-body td { border: 1px solid var(--line); padding: 4px 8px; }
.blk-body blockquote { margin: 0; padding-left: 12px; border-left: 3px solid var(--line); color: var(--muted); }
.blk-body img { max-width: 100%; }
.gutter {
  position: absolute; left: 0; top: 4px; width: 26px; height: 26px; padding: 0; line-height: 24px;
  border: 0; border-radius: 6px; background: none; color: var(--muted); opacity: 0.35; cursor: pointer;
}
.gutter:hover, .gutter:focus-visible { opacity: 1; background: var(--panel); }
.gutter-more { top: 32px; }
@media (pointer: coarse) { .gutter { width: 34px; height: 34px; line-height: 32px; opacity: 0.5; } .gutter-more { top: 40px; } .blk { padding-left: 38px; } }
.menu { position: absolute; left: 30px; top: 30px; z-index: 5; background: var(--bg); border: 1px solid var(--line); border-radius: 8px; box-shadow: 0 6px 24px rgba(0,0,0,.18); padding: 4px; }
.menu button { display: block; width: 100%; text-align: left; background: none; border: 0; padding: 10px 14px; border-radius: 6px; color: var(--bad); }

/* highlights */
mark.hl { color: inherit; border-radius: 2px; }
mark.hl-comment { background: var(--hl-comment); }
mark.hl-del { background: var(--hl-del); text-decoration: line-through; }
mark.hl.pulse { outline: 2px solid var(--accent); outline-offset: 1px; }

/* selection action bar: docked above the footer on touch screens, floating near the selection with a mouse */
#bar { position: fixed; z-index: 20; display: flex; gap: 6px; padding: 6px; background: var(--bg); border: 1px solid var(--line); border-radius: 12px; box-shadow: 0 6px 24px rgba(0,0,0,.25); }
#bar button { border: 0; border-radius: 8px; padding: 10px 16px; background: var(--panel); min-width: 84px; }
#bar button[data-act="deletion"] { color: var(--bad); }
#bar.dock { left: 50%; transform: translateX(-50%); bottom: calc(var(--footer-h) + 10px + env(safe-area-inset-bottom)); top: auto; }
#bar.dock button { padding: 14px 22px; font-size: 17px; }
#bar.float { bottom: auto; }

/* composer: bottom sheet */
#composer { position: fixed; z-index: 30; left: 0; right: 0; bottom: 0; background: var(--bg); border-top: 1px solid var(--line); box-shadow: 0 -8px 30px rgba(0,0,0,.25); padding: 12px 16px calc(12px + env(safe-area-inset-bottom)); max-width: 640px; margin: 0 auto; border-radius: 14px 14px 0 0; }
.cmp-title { font-weight: 600; margin-bottom: 6px; }
.cmp-quote { margin: 0 0 8px; padding-left: 10px; border-left: 3px solid var(--line); color: var(--muted); font-size: 14px; max-height: 5.5em; overflow: hidden; }
.cmp-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 8px; }
.cmp-actions button { padding: 10px 16px; border-radius: 8px; border: 1px solid var(--line); background: var(--panel); }
.cmp-actions button.primary { background: var(--accent); color: #fff; border-color: var(--accent); }

/* notes drawer: right column on wide screens, bottom sheet below */
#drawer h2 { font-size: 15px; margin: 0 0 8px; }
.ann { border: 1px solid var(--line); border-radius: 10px; padding: 8px 10px; margin-bottom: 8px; background: var(--panel); cursor: pointer; }
.ann-kind { font-size: 11px; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); }
.ann-del .ann-kind { color: var(--bad); }
.ann blockquote { margin: 4px 0; font-size: 13px; color: var(--muted); padding-left: 8px; border-left: 3px solid var(--hl-comment); }
.ann-del blockquote { border-left-color: var(--hl-del); text-decoration: line-through; }
.ann-body { margin: 4px 0; font-size: 14px; white-space: pre-wrap; }
.ann-actions { display: flex; gap: 4px; }
.empty { color: var(--muted); font-size: 14px; }
@media (max-width: 899px) {
  #drawer { display: none; position: fixed; z-index: 25; left: 0; right: 0; bottom: calc(var(--footer-h)); max-height: 55vh; overflow: auto; background: var(--bg); border-top: 1px solid var(--line); padding: 12px 16px; box-shadow: 0 -8px 30px rgba(0,0,0,.25); }
  #drawer.open { display: block; }
}

/* decision footer */
#decide { position: fixed; z-index: 15; left: 0; right: 0; bottom: 0; background: var(--bg); border-top: 1px solid var(--line); padding: 8px 12px calc(8px + env(safe-area-inset-bottom)); }
#decide .row { display: flex; gap: 6px; max-width: 1180px; margin: 0 auto; flex-wrap: wrap; }
#decide textarea { max-width: 1180px; display: block; margin: 0 auto 8px; }
.btn { flex: 1 1 0; min-width: 0; border: 1px solid var(--line); background: var(--panel); border-radius: 10px; padding: 12px 6px; font-size: 14px; }
.btn.primary { background: var(--accent); color: #fff; border-color: var(--accent); }
.btn.bad { color: var(--bad); border-color: var(--bad); background: none; }
.btn[disabled] { opacity: .5; }
@media (min-width: 700px) { .btn { flex: 0 0 auto; padding: 10px 18px; } #decide .row { justify-content: flex-end; } #decide .spacer { flex: 1 1 auto; } }

/* diff view */
.diff { font: 13px/1.5 ui-monospace, SFMono-Regular, Menlo, monospace; border: 1px solid var(--line); border-radius: 8px; overflow: hidden; }
.dl { display: flex; white-space: pre-wrap; word-break: break-word; padding: 0 8px; }
.dl .sign { flex: 0 0 18px; color: var(--muted); }
.dl-add { background: var(--add-bg); }
.dl-del { background: var(--del-bg); }
.dl.skip { color: var(--muted); background: var(--panel); justify-content: center; }

/* list page */
.list { max-width: 780px; margin: 0 auto; padding: 0 16px; }
.list h2 { font-size: 14px; color: var(--muted); text-transform: uppercase; letter-spacing: .04em; margin: 20px 0 6px; }
.row-link { display: block; text-decoration: none; color: inherit; border: 1px solid var(--line); border-radius: 10px; padding: 10px 12px; margin-bottom: 8px; background: var(--panel); }
.row-link strong { display: block; }
.row-link span { color: var(--muted); font-size: 13px; }

#toast { position: fixed; z-index: 40; left: 50%; transform: translateX(-50%); bottom: calc(var(--footer-h) + 80px); background: #222; color: #fff; padding: 10px 16px; border-radius: 999px; font-size: 14px; max-width: 90vw; }
.fatal { max-width: 560px; margin: 20vh auto; padding: 0 16px; text-align: center; color: var(--muted); }
```

- [ ] **Step 2: Commit**

```bash
git add internal/api/reviewui/web/review.css
git commit -m "reviewui: stylesheet with a touch-docked action bar and dark mode

The bar sits above the decision footer on pointer: coarse so it never
overlaps iOS's own Copy / Look Up callout; with a mouse it floats."
```

---

### Task 7: HTML shells and the `/r/` list script

**Files:**
- Create: `internal/api/reviewui/web/review.html`, `internal/api/reviewui/web/index.html`, `internal/api/reviewui/web/index.js`

Shells reference assets as `/r/assets/<name>`; `reviewui.go` (Task 9) rewrites them to hashed names. No inline script, no inline style, no event attributes.

- [ ] **Step 1: Write the review shell**

Create `internal/api/reviewui/web/review.html`:

```html
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="color-scheme" content="light dark">
<title>Review</title>
<link rel="stylesheet" href="/r/assets/review.css">
<script src="/r/assets/anchor.js" defer></script>
<script src="/r/assets/doc.js" defer></script>
<script src="/r/assets/select.js" defer></script>
<script src="/r/assets/panel.js" defer></script>
<script src="/r/assets/main.js" defer></script>
</head>
<body>
<header id="head"></header>
<div id="banners"></div>
<div id="layout">
  <main id="doc" aria-live="polite"></main>
  <aside id="drawer" aria-label="Notes"></aside>
</div>
<div id="bar" hidden>
  <button type="button" data-act="comment">Comment</button>
  <button type="button" data-act="deletion">Delete</button>
</div>
<div id="composer" hidden></div>
<footer id="decide" hidden></footer>
<div id="toast" hidden></div>
</body>
</html>
```

- [ ] **Step 2: Write the list shell and script**

Create `internal/api/reviewui/web/index.html`:

```html
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="color-scheme" content="light dark">
<title>Reviews</title>
<link rel="stylesheet" href="/r/assets/review.css">
<script src="/r/assets/index.js" defer></script>
</head>
<body>
<header id="head"><h1>Reviews</h1></header>
<div class="list" id="list"></div>
</body>
</html>
```

Create `internal/api/reviewui/web/index.js`:

```js
'use strict';
// The /r/ page: open and revising reviews first, then recent decided ones.
(async function () {
  const list = document.getElementById('list');
  const text = (tag, cls, s) => {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    e.textContent = s;
    return e;
  };
  let reviews;
  try {
    const res = await fetch('/api/reviews?limit=100', { credentials: 'same-origin' });
    if (!res.ok) throw new Error(String(res.status));
    reviews = await res.json();
  } catch (e) {
    list.append(text('p', 'fatal', 'Could not load the reviews.'));
    return;
  }
  const groups = [
    ['Needs you', (r) => r.status === 'open'],
    ['Revising', (r) => r.status === 'revising'],
    ['Decided', (r) => r.status === 'decided'],
  ];
  let any = false;
  for (const [title, test] of groups) {
    const rows = reviews.filter(test);
    if (!rows.length) continue;
    any = true;
    list.append(text('h2', '', title));
    for (const r of rows) {
      const a = document.createElement('a');
      a.className = 'row-link';
      a.href = '/r/' + r.id;
      a.append(
        text('strong', '', r.title),
        text('span', '', [r.app, 'v' + r.version, (r.annotation_count || 0) + ' notes', r.decision || ''].filter(Boolean).join(' · ')),
      );
      list.append(a);
    }
  }
  if (!any) list.append(text('p', 'fatal', 'No reviews yet.'));
})();
```

- [ ] **Step 3: Commit**

```bash
git add internal/api/reviewui/web/review.html internal/api/reviewui/web/index.html internal/api/reviewui/web/index.js
git commit -m "reviewui: page shells with no inline script or style, plus the list page

The shells carry only plain asset references so the CSP can stay at
script-src 'self'; the server rewrites them to content-hashed names."
```

---

### Task 8: the review page scripts

Four files, each a plain script sharing one `window.RV` namespace. Load order is fixed by `review.html`: `anchor.js`, `doc.js`, `select.js`, `panel.js`, `main.js`. Functions are looked up at call time, so a file may call something a later file defines as long as it is not at load time. Document HTML comes from the server's goldmark output (raw HTML off); everything else is built with `textContent`.

**Files:**
- Create: `internal/api/reviewui/web/doc.js`, `select.js`, `panel.js`, `main.js`

- [ ] **Step 1: `doc.js` (state, api, document render, highlights)**

Create `internal/api/reviewui/web/doc.js`:

```js
'use strict';
// State, the API helper, document rendering and highlights.
(function () {
  const RV = (window.RV = {
    anchor: window.RVAnchor,
    state: { review: null, blocks: [], texts: [], annotations: [], diff: [], diffOn: false, ios: false, source: 'web' },
  });

  RV.$ = (sel, root = document) => root.querySelector(sel);
  RV.$$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  // el('div', { class: 'x', onclick: fn, text: 'hi' }, child, 'text', ...). Strings become text nodes.
  RV.el = function (tag, attrs, ...kids) {
    const e = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === false || v == null) continue;
      if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
      else if (k === 'text') e.textContent = v;
      else e.setAttribute(k, v === true ? '' : v);
    }
    for (const kid of kids.flat()) if (kid != null && kid !== false) e.append(kid);
    return e;
  };

  // Every non-GET carries Content-Type: application/json (the server's CSRF rule, spec section 12).
  RV.api = async function (method, path, body) {
    const init = { method, credentials: 'same-origin', headers: {} };
    if (method !== 'GET') init.headers['Content-Type'] = 'application/json';
    if (body !== undefined) init.body = JSON.stringify(body);
    let res;
    try {
      res = await fetch(path, init);
    } catch (e) {
      return { ok: false, status: 0, data: { error: 'Network error' } };
    }
    const raw = await res.text();
    let data = null;
    if (raw) {
      try { data = JSON.parse(raw); } catch (e) { data = null; }
    }
    return { ok: res.ok, status: res.status, data };
  };

  RV.apiError = function (res, fallback) {
    if (res.status === 409) {
      RV.toast('This review is no longer open.');
      if (RV.reload) RV.reload();
    } else {
      RV.toast((res.data && res.data.error) || fallback);
    }
  };

  let toastTimer = 0;
  RV.toast = function (msg) {
    const t = RV.$('#toast');
    t.textContent = msg;
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { t.hidden = true; }, 3500);
  };

  RV.isOpen = () => !!RV.state.review && RV.state.review.status === 'open';

  RV.renderDoc = function () {
    const doc = RV.$('#doc');
    doc.replaceChildren();
    RV.state.texts = [];
    RV.state.blocks.forEach((b, i) => {
      const body = RV.el('div', { class: 'blk-body' });
      body.innerHTML = b.html; // goldmark output with raw HTML disabled (internal/review/render.go)
      for (const a of body.querySelectorAll('a[href]')) {
        a.target = '_blank';
        a.rel = 'noopener noreferrer';
      }
      const blk = RV.el('div', { class: 'blk blk-' + b.kind, 'data-block': b.id, 'data-index': String(i) }, body);
      if (RV.isOpen()) {
        // Gutter buttons are siblings of .blk-body, so they never count in a block's text offsets.
        blk.append(RV.el('button', {
          class: 'gutter', type: 'button', title: 'Comment on block', 'aria-label': 'Comment on block',
          onclick: () => RV.commentOnBlock(i), text: '＋',
        }));
        if (b.kind === 'heading') {
          blk.append(RV.el('button', {
            class: 'gutter gutter-more', type: 'button', title: 'Section menu', 'aria-label': 'Section menu',
            onclick: (e) => RV.sectionMenu(i, e.currentTarget), text: '⋯',
          }));
        }
      }
      doc.append(blk);
      RV.state.texts[i] = body.textContent;
    });
    RV.applyHighlights();
  };

  // Wrap [s, e) of body's text in <mark>. Text offsets do not change, so marks can overlap safely.
  function wrapRange(body, s, e, cls, aid) {
    if (s >= e) return;
    const walker = document.createTreeWalker(body, NodeFilter.SHOW_TEXT);
    const nodes = [];
    let pos = 0;
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      nodes.push({ n, from: pos, to: pos + n.nodeValue.length });
      pos += n.nodeValue.length;
    }
    for (const { n, from, to } of nodes) {
      const a = Math.max(s, from);
      const b = Math.min(e, to);
      if (a >= b) continue;
      let target = n;
      if (a > from) target = target.splitText(a - from);
      if (b < to) target.splitText(b - a);
      const mark = document.createElement('mark');
      mark.className = cls;
      mark.dataset.aid = String(aid);
      target.parentNode.insertBefore(mark, target);
      mark.appendChild(target);
    }
  }

  RV.applyHighlights = function () {
    const { annotations, texts } = RV.state;
    const bodies = RV.$$('#doc .blk-body');
    for (const a of annotations) {
      const si = RV.anchor.blockNumber(a.start_block);
      const ei = RV.anchor.blockNumber(a.end_block);
      if (si < 0 || ei < si || ei >= bodies.length) continue;
      const cls = 'hl ' + (a.kind === 'deletion' ? 'hl-del' : 'hl-comment');
      for (let i = si; i <= ei; i++) {
        const len = texts[i].length;
        const s = i === si && a.start_offset >= 0 ? a.start_offset : 0;
        const e = i === ei && a.end_offset >= 0 ? a.end_offset : len;
        wrapRange(bodies[i], Math.min(s, len), Math.min(e, len), cls, a.id);
      }
    }
  };

  RV.refresh = function () {
    if (RV.state.diffOn) RV.renderDiff();
    else RV.renderDoc();
    RV.renderPanel();
  };
})();
```

- [ ] **Step 2: `select.js` (selection, action bar, composer, annotation writes)**

Create `internal/api/reviewui/web/select.js`:

```js
'use strict';
// Turns a text selection into an anchor, shows the Comment / Delete bar, and writes annotations.
(function () {
  const RV = window.RV;
  const { el, $ } = RV;
  const coarse = window.matchMedia('(pointer: coarse)');
  let pending = null;     // last good anchor: tapping the bar can collapse the live selection first
  let barPressed = false; // true while a finger or the mouse is on the bar
  let timer = 0;

  RV.makeAnchor = function (si, so, ei, eo) {
    const { blocks, texts } = RV.state;
    const ctx = RV.anchor.buildAnchor(texts, si, so, ei, eo);
    return {
      start_block: blocks[si].id, end_block: blocks[ei].id,
      start_offset: so, end_offset: eo,
      quote: ctx.quote, prefix: ctx.prefix, suffix: ctx.suffix,
      line_start: blocks[si].line_start, line_end: blocks[ei].line_end,
    };
  };

  // UTF-16 offset of (container, off) from the start of a block body, same units as textContent.length.
  function offsetIn(body, container, off) {
    const r = document.createRange();
    r.setStart(body, 0);
    r.setEnd(container, off);
    return r.toString().length;
  }

  function selectionAnchor() {
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0 || sel.isCollapsed) return null;
    const range = sel.getRangeAt(0);
    if (!$('#doc').contains(range.commonAncestorContainer)) return null;
    let bodies = RV.$$('#doc .blk-body').filter((b) => range.intersectsNode(b));
    if (!bodies.length) return null;
    // A range that merely touches the edge of a body does not count as selecting it.
    if (bodies.length > 1 && bodies[0].contains(range.startContainer) &&
        offsetIn(bodies[0], range.startContainer, range.startOffset) >= bodies[0].textContent.length) bodies = bodies.slice(1);
    if (bodies.length > 1 && bodies[bodies.length - 1].contains(range.endContainer) &&
        offsetIn(bodies[bodies.length - 1], range.endContainer, range.endOffset) === 0) bodies = bodies.slice(0, -1);
    const first = bodies[0];
    const last = bodies[bodies.length - 1];
    const si = Number(first.parentElement.dataset.index);
    const ei = Number(last.parentElement.dataset.index);
    const so = first.contains(range.startContainer) ? offsetIn(first, range.startContainer, range.startOffset) : 0;
    const eo = last.contains(range.endContainer) ? offsetIn(last, range.endContainer, range.endOffset) : last.textContent.length;
    if (si === ei && so >= eo) return null;
    const anchor = RV.makeAnchor(si, so, ei, eo);
    if (!anchor.quote.trim()) return null;
    return { anchor, range };
  }

  function showBar(range) {
    const bar = $('#bar');
    bar.hidden = false;
    if (coarse.matches) {
      bar.className = 'dock';
      bar.style.top = '';
      bar.style.left = '';
      return;
    }
    bar.className = 'float';
    const r = range.getBoundingClientRect();
    bar.style.top = Math.max(8, r.top - 54) + 'px';
    bar.style.left = Math.min(Math.max(8, r.left + r.width / 2 - 100), window.innerWidth - 220) + 'px';
  }

  function hideBar() { $('#bar').hidden = true; }

  function clearPending() {
    pending = null;
    barPressed = false;
    hideBar();
  }

  function onSelectionChange() {
    clearTimeout(timer);
    timer = setTimeout(() => {
      if (!RV.isOpen() || RV.state.diffOn || !$('#composer').hidden) return;
      const s = selectionAnchor();
      if (s) {
        pending = s.anchor;
        showBar(s.range);
      } else if (!barPressed) {
        clearPending();
      }
    }, 120);
  }

  RV.actOnSelection = function (kind) {
    if (!pending || !RV.isOpen()) return;
    const anchor = pending;
    clearPending();
    const sel = window.getSelection();
    if (sel) sel.removeAllRanges();
    RV.compose({ kind, anchor });
  };

  // The composer: a bottom sheet with the quote and a text box. onSave(body) overrides create (used by edit).
  RV.compose = function ({ kind, anchor, initial, onSave }) {
    const box = $('#composer');
    const ta = el('textarea', {
      rows: '3', maxlength: '16000',
      placeholder: kind === 'deletion' ? 'Reason (optional)' : 'Your comment',
    });
    ta.value = initial || '';
    const close = () => { box.hidden = true; box.replaceChildren(); };
    const save = el('button', { type: 'button', class: 'primary', text: kind === 'deletion' ? 'Mark for deletion' : 'Save' });
    save.addEventListener('click', async () => {
      const body = ta.value.trim();
      if (kind === 'comment' && !body) { ta.focus(); return; }
      save.disabled = true;
      const ok = onSave
        ? await onSave(body)
        : await RV.createAnnotation({ ...anchor, kind, body, source: RV.state.source });
      if (ok) close(); else save.disabled = false;
    });
    box.replaceChildren(
      el('div', { class: 'cmp-title', text: kind === 'deletion' ? 'Delete this text' : 'Comment on' }),
      el('blockquote', { class: 'cmp-quote', text: RV.anchor.clip(anchor.quote, 240) }),
      ta,
      el('div', { class: 'cmp-actions' }, el('button', { type: 'button', text: 'Cancel', onclick: close }), save),
    );
    box.hidden = false;
    hideBar();
    ta.focus();
  };

  RV.commentOnBlock = function (i) {
    RV.compose({ kind: 'comment', anchor: RV.makeAnchor(i, -1, i, -1) });
  };

  RV.sectionMenu = function (i, button) {
    RV.closeTransient();
    const range = RV.anchor.sectionRange(RV.state.blocks, i);
    if (!range) return;
    const menu = el('div', { class: 'menu' },
      el('button', {
        type: 'button', text: 'Delete section',
        onclick: () => {
          menu.remove();
          RV.compose({ kind: 'deletion', anchor: RV.makeAnchor(range[0], -1, range[1], -1) });
        },
      }));
    button.parentElement.append(menu);
  };

  RV.closeTransient = function () {
    RV.$$('.menu').forEach((m) => m.remove());
    const box = $('#composer');
    box.hidden = true;
    box.replaceChildren();
    clearPending();
  };

  RV.createAnnotation = async function (payload) {
    const res = await RV.api('POST', `/api/reviews/${RV.state.review.id}/annotations`, payload);
    if (res.ok) {
      RV.state.annotations.push(res.data);
      RV.refresh();
      return true;
    }
    RV.apiError(res, 'Could not save the annotation.');
    return false;
  };

  RV.updateAnnotation = async function (id, body) {
    const res = await RV.api('PATCH', `/api/reviews/${RV.state.review.id}/annotations/${id}`, { body });
    if (res.ok) {
      RV.state.annotations = RV.state.annotations.map((a) => (a.id === id ? res.data : a));
      RV.refresh();
      return true;
    }
    RV.apiError(res, 'Could not update the annotation.');
    return false;
  };

  RV.deleteAnnotation = async function (id) {
    const res = await RV.api('DELETE', `/api/reviews/${RV.state.review.id}/annotations/${id}`);
    if (res.ok) {
      RV.state.annotations = RV.state.annotations.filter((a) => a.id !== id);
      RV.refresh();
      return true;
    }
    RV.apiError(res, 'Could not delete the annotation.');
    return false;
  };

  document.addEventListener('selectionchange', onSelectionChange);
  const bar = $('#bar');
  bar.addEventListener('pointerdown', () => { barPressed = true; });
  bar.addEventListener('pointerup', () => { setTimeout(() => { barPressed = false; }, 800); });
  bar.addEventListener('mousedown', (e) => e.preventDefault()); // keep the desktop selection alive
  bar.addEventListener('click', (e) => {
    const b = e.target.closest('button[data-act]');
    if (b) RV.actOnSelection(b.dataset.act);
  });
  document.addEventListener('click', (e) => {
    if (!e.target.closest('.menu') && !e.target.closest('.gutter-more')) RV.$$('.menu').forEach((m) => m.remove());
  });
})();
```

- [ ] **Step 3: `panel.js` (header, banners, notes drawer, decision footer, diff view)**

Create `internal/api/reviewui/web/panel.js`:

```js
'use strict';
// Everything around the document: header, banners, notes drawer, decision footer, diff view.
(function () {
  const RV = window.RV;
  const { el, $ } = RV;

  const DECISION_TEXT = {
    approved: 'Approved', approved_with_note: 'Approved with note',
    changes_requested: 'Feedback sent', rejected: 'Rejected',
  };

  RV.search = () => location.search; // keeps ?client=ios on links between versions

  function pill(r) {
    if (r.status === 'decided') return { text: DECISION_TEXT[r.decision] || 'Decided', cls: r.decision === 'rejected' ? 'bad' : 'good' };
    if (r.status === 'revising') return { text: 'Revising' + (r.revision_task_id ? ' — Task #' + r.revision_task_id : ''), cls: 'busy' };
    if (r.status === 'superseded') return { text: 'Superseded' + (r.next_review_id ? ' → v' + (r.version + 1) : ''), cls: 'muted' };
    return { text: r.status === 'open' ? 'Open' : r.status, cls: 'open' };
  }

  RV.renderHeader = function () {
    const r = RV.state.review;
    const p = pill(r);
    document.title = r.title;
    const links = [];
    if (r.previous_review_id) links.push(el('a', { href: '/r/' + r.previous_review_id + RV.search(), text: '← v' + (r.version - 1) }));
    if (r.next_review_id) links.push(el('a', { href: '/r/' + r.next_review_id + RV.search(), text: 'v' + (r.version + 1) + ' →' }));
    $('#head').replaceChildren(
      el('div', { class: 'head-top' },
        el('a', { class: 'nav', href: '/r/', text: 'Reviews' }),
        el('span', { class: 'badge', text: 'v' + r.version }),
        el('span', { class: 'pill ' + p.cls, text: p.text }),
        el('button', {
          type: 'button', id: 'notes-toggle', class: 'linkish',
          onclick: () => $('#drawer').classList.toggle('open'),
          text: 'Notes (' + RV.state.annotations.length + ')',
        })),
      el('h1', { text: r.title }),
      el('div', { class: 'meta' }, [r.app + (r.machine ? ' · ' + r.machine : ''), r.path].filter(Boolean).join(' · '), links),
      r.summary ? el('details', { class: 'summary' }, el('summary', { text: 'What to review' }), el('p', { text: r.summary })) : null,
    );
  };

  RV.renderBanners = function () {
    const r = RV.state.review;
    const items = [];
    if (r.version > 1 && (r.change_summary || r.diff_summary)) {
      items.push(el('div', { class: 'banner change' },
        el('strong', { text: 'Changes in v' + r.version }),
        r.diff_summary ? el('span', { text: ' · ' + r.diff_summary }) : null,
        r.change_summary ? el('p', { text: r.change_summary }) : null,
        r.previous_review_id
          ? el('button', { type: 'button', onclick: RV.toggleDiff, text: RV.state.diffOn ? 'Show document' : 'Show diff vs v' + (r.version - 1) })
          : null));
    }
    if (r.status === 'revising') {
      items.push(el('div', { class: 'banner' },
        'Revision in progress' + (r.revision_task_id ? ' — Task #' + r.revision_task_id : '') + '. The new version appears here when it is ready.'));
    }
    if (r.status === 'superseded' && r.next_review_id) {
      items.push(el('div', { class: 'banner warn' }, 'This version was replaced. ',
        el('a', { href: '/r/' + r.next_review_id + RV.search(), text: 'Open v' + (r.version + 1) })));
    }
    if (r.status === 'decided') {
      items.push(el('div', { class: 'banner' },
        el('strong', { text: DECISION_TEXT[r.decision] || 'Decided' }),
        r.decided_source ? el('span', { text: ' · from ' + r.decided_source }) : null,
        r.note ? el('p', { text: r.note }) : null));
    }
    $('#banners').replaceChildren(...items);
  };

  function annOrder(a, b) {
    return RV.anchor.blockNumber(a.start_block) - RV.anchor.blockNumber(b.start_block) || a.start_offset - b.start_offset;
  }

  function sorted() { return RV.state.annotations.slice().sort(annOrder); }

  RV.renderDrawer = function () {
    const list = sorted();
    const open = RV.isOpen();
    $('#drawer').replaceChildren(
      el('h2', { text: 'Notes' }),
      list.length ? null : el('p', { class: 'empty', text: 'Select text to comment on it or mark it for deletion.' }),
      list.map((a) => el('div', { class: 'ann ann-' + (a.kind === 'deletion' ? 'del' : 'comment'), onclick: () => RV.focusAnnotation(a.id) },
        el('div', { class: 'ann-kind', text: a.kind === 'deletion' ? 'Delete' : 'Comment' }),
        el('blockquote', { text: RV.anchor.clip(a.quote, 140) }),
        a.body ? el('p', { class: 'ann-body', text: a.body }) : null,
        open ? el('div', { class: 'ann-actions' },
          el('button', {
            type: 'button', class: 'linkish', text: 'Edit',
            onclick: (e) => {
              e.stopPropagation();
              RV.compose({ kind: a.kind, anchor: a, initial: a.body, onSave: (body) => RV.updateAnnotation(a.id, body) });
            },
          }),
          el('button', {
            type: 'button', class: 'linkish', text: 'Remove',
            onclick: (e) => { e.stopPropagation(); RV.deleteAnnotation(a.id); },
          })) : null)),
    );
  };

  RV.focusAnnotation = function (id) {
    const marks = RV.$$('mark.hl').filter((m) => m.dataset.aid === String(id));
    if (!marks.length) return;
    marks[0].scrollIntoView({ block: 'center', behavior: 'smooth' });
    marks.forEach((m) => m.classList.add('pulse'));
    setTimeout(() => marks.forEach((m) => m.classList.remove('pulse')), 1200);
    if (window.matchMedia('(max-width: 899px)').matches) $('#drawer').classList.remove('open');
  };

  let cursor = -1;
  RV.stepAnnotation = function (dir) {
    const list = sorted();
    if (!list.length) return;
    cursor = (cursor + dir + list.length) % list.length;
    RV.focusAnnotation(list[cursor].id);
  };

  // --- decision footer: built once so the note survives re-renders ---
  const noteKey = () => 'rv-note-' + (RV.state.review ? RV.state.review.id : '');
  let rejectArmedUntil = 0;

  function setFooterHeight() {
    const box = $('#decide');
    document.documentElement.style.setProperty('--footer-h', box.hidden ? '0px' : box.offsetHeight + 'px');
  }

  RV.focusNote = function () {
    const ta = $('#note');
    ta.hidden = false;
    ta.focus();
    setFooterHeight();
  };

  RV.buildDecide = function () {
    const btn = (label, cls, decision) => el('button', {
      type: 'button', class: 'btn ' + cls, 'data-decision': decision,
      onclick: () => RV.decide(decision), text: label,
    });
    const ta = el('textarea', { id: 'note', rows: '3', maxlength: '30000', placeholder: 'General note (sent with your decision)', hidden: true });
    ta.addEventListener('input', () => {
      try { localStorage.setItem(noteKey(), ta.value); } catch (e) { /* private mode: the note is just not kept */ }
    });
    $('#decide').replaceChildren(
      ta,
      el('div', { class: 'row' },
        el('button', { type: 'button', class: 'btn', text: 'Note', onclick: () => { ta.hidden = !ta.hidden; setFooterHeight(); } }),
        el('span', { class: 'spacer' }),
        btn('Approve', 'primary', 'approved'),
        btn('Approve with note', '', 'approved_with_note'),
        btn('Send feedback', '', 'changes_requested'),
        btn('Reject', 'bad', 'rejected')),
    );
  };

  RV.renderDecide = function () {
    const box = $('#decide');
    box.hidden = !RV.isOpen();
    if (!box.hidden) {
      const ta = $('#note');
      if (!ta.value) {
        try { ta.value = localStorage.getItem(noteKey()) || ''; } catch (e) { /* ignore */ }
        if (ta.value) ta.hidden = false;
      }
    }
    requestAnimationFrame(setFooterHeight);
  };

  function setBusy(busy) {
    RV.$$('#decide .btn').forEach((b) => { b.disabled = busy; });
  }

  function tellNative(r) {
    try {
      const h = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.claudio;
      if (h) h.postMessage({ type: 'decided', review_id: r.id, status: r.status, decision: r.decision, revision_task_id: r.revision_task_id || null });
    } catch (e) { /* not inside the app */ }
  }

  RV.decide = async function (decision) {
    if (!RV.isOpen()) return;
    const r = RV.state.review;
    const note = $('#note').value.trim();
    const n = RV.state.annotations.length;
    if ((decision === 'approved_with_note' || decision === 'changes_requested') && !note && n === 0) {
      RV.focusNote();
      RV.toast(decision === 'changes_requested' ? 'Add a note, or select text to comment on, first.' : 'Add a note first.');
      return;
    }
    if (decision === 'rejected') { // two taps, because alert/confirm do nothing inside a bare WKWebView
      const b = $('[data-decision="rejected"]');
      if (Date.now() > rejectArmedUntil) {
        rejectArmedUntil = Date.now() + 4000;
        b.textContent = 'Tap again to reject';
        setTimeout(() => { b.textContent = 'Reject'; }, 4000);
        return;
      }
      b.textContent = 'Reject';
    }
    setBusy(true);
    const res = await RV.api('POST', `/api/reviews/${r.id}/decision`, { decision, note, source: RV.state.source });
    setBusy(false);
    if ((res.ok || res.status === 409) && res.data && res.data.id) {
      const { blocks, annotations, content, ...rest } = res.data; // keep what the page already holds
      RV.state.review = { ...RV.state.review, ...rest };
      if (res.ok) {
        try { localStorage.removeItem(noteKey()); } catch (e) { /* ignore */ }
        tellNative(RV.state.review);
      } else {
        RV.toast('This review was already decided.');
      }
      RV.refresh();
      return;
    }
    RV.apiError(res, 'Could not send the decision.');
  };

  // --- diff against the previous version ---
  RV.toggleDiff = async function () {
    if (RV.state.diffOn) {
      RV.state.diffOn = false;
      RV.refresh();
      return;
    }
    const res = await RV.api('GET', `/api/reviews/${RV.state.review.id}/diff`);
    if (!res.ok) { RV.apiError(res, 'Could not load the diff.'); return; }
    RV.state.diff = (res.data && res.data.hunks) || [];
    RV.state.diffOn = true;
    RV.refresh();
  };

  RV.renderDiff = function () {
    const line = (op, text) => el('div', { class: 'dl dl-' + op },
      el('span', { class: 'sign', text: op === 'add' ? '+' : op === 'del' ? '−' : ' ' }),
      el('span', { text }));
    const box = el('div', { class: 'diff' });
    for (const h of RV.state.diff) {
      if (h.op === 'equal' && h.lines.length > 6) {
        h.lines.slice(0, 3).forEach((l) => box.append(line('equal', l)));
        box.append(el('div', { class: 'dl skip', text: '… ' + (h.lines.length - 6) + ' unchanged lines' }));
        h.lines.slice(-3).forEach((l) => box.append(line('equal', l)));
      } else {
        h.lines.forEach((l) => box.append(line(h.op, l)));
      }
    }
    $('#doc').replaceChildren(box);
    $('#bar').hidden = true;
  };

  RV.renderPanel = function () {
    RV.renderHeader();
    RV.renderBanners();
    RV.renderDrawer();
    RV.renderDecide();
  };
})();
```

- [ ] **Step 4: `main.js` (boot, refresh on focus, keyboard)**

Create `internal/api/reviewui/web/main.js`:

```js
'use strict';
(function () {
  const RV = window.RV;
  const { $ } = RV;
  const params = new URLSearchParams(location.search);
  RV.state.ios = params.get('client') === 'ios';
  RV.state.source = RV.state.ios ? 'ios' : 'web';
  if (RV.state.ios) document.documentElement.classList.add('ios');

  const match = /^\/r\/(\d+)\/?$/.exec(location.pathname);

  function fatal(msg) {
    const p = document.createElement('p');
    p.className = 'fatal';
    p.textContent = msg;
    document.body.replaceChildren(p);
  }

  async function fetchReview() {
    const res = await RV.api('GET', `/api/reviews/${match[1]}`);
    if (!res.ok) {
      fatal(res.status === 404 ? 'This review does not exist. It may have been deleted.' : 'Could not load the review.');
      return null;
    }
    return res.data;
  }

  function adopt(r) {
    RV.state.review = r;
    RV.state.blocks = r.blocks || [];
    RV.state.annotations = r.annotations || [];
  }

  RV.reload = async function () {
    const r = await fetchReview();
    if (!r) return;
    adopt(r);
    RV.state.diffOn = false;
    RV.refresh();
  };

  // Another device may have annotated or decided: look again when the page comes back.
  document.addEventListener('visibilitychange', async () => {
    if (document.hidden || !RV.state.review || RV.state.diffOn || !$('#composer').hidden) return;
    const r = await fetchReview();
    if (!r) return;
    const sig = (x) => JSON.stringify([x.status, x.decision, x.annotations || []]);
    if (sig(r) !== sig({ ...RV.state.review, annotations: RV.state.annotations })) {
      adopt(r);
      RV.refresh();
    }
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') { RV.closeTransient(); return; }
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      RV.decide(e.shiftKey ? 'approved' : 'changes_requested');
      return;
    }
    const t = e.target;
    if ((t && /^(TEXTAREA|INPUT|SELECT)$/.test(t.tagName)) || e.metaKey || e.ctrlKey || e.altKey) return;
    switch (e.key) {
      case 'c': RV.actOnSelection('comment'); break;
      case 'd': RV.actOnSelection('deletion'); break;
      case 'j': RV.stepAnnotation(1); break;
      case 'k': RV.stepAnnotation(-1); break;
      case 'n': e.preventDefault(); RV.focusNote(); break;
      default:
    }
  });

  (async function boot() {
    if (!match) { fatal('Not a review address.'); return; }
    const r = await fetchReview();
    if (!r) return;
    adopt(r);
    RV.buildDecide();
    RV.refresh();
  })();
})();
```

- [ ] **Step 5: Syntax-check the scripts**

If `node` is on the PATH: `for f in internal/api/reviewui/web/*.js; do node --check "$f" || echo "FAIL $f"; done`
Expected: no `FAIL` lines. Without node, skip; Task 11 loads the page in a browser, which surfaces syntax errors in the console.

- [ ] **Step 6: Commit**

```bash
git add internal/api/reviewui/web/doc.js internal/api/reviewui/web/select.js internal/api/reviewui/web/panel.js internal/api/reviewui/web/main.js
git commit -m "reviewui: review page scripts with touch selection and four decisions

Selection is mapped to block id plus UTF-16 offsets and kept in 'pending'
because tapping the bar can collapse the live selection on iOS. Reject
needs a second tap in the page since confirm() is dead in a bare WKWebView."
```

---

### Task 9: embed, hash and `Mount` with the CSP

**Files:**
- Create: `internal/api/reviewui/reviewui.go`
- Test: `internal/api/reviewui/reviewui_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/api/reviewui/reviewui_test.go`:

```go
package reviewui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

const wantCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'"

func mux() *http.ServeMux {
	m := http.NewServeMux()
	Mount(m)
	return m
}

func get(t *testing.T, path string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	mux().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	b, _ := io.ReadAll(rec.Body)
	return rec, string(b)
}

func checkSecurityHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	h := rec.Header()
	if got := h.Get("Content-Security-Policy"); got != wantCSP {
		t.Errorf("CSP = %q, want %q", got, wantCSP)
	}
	if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if got := h.Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q", got)
	}
}

func TestPagesServedWithSecurityHeaders(t *testing.T) {
	for _, path := range []string{"/r/", "/r/42"} {
		rec, body := get(t, path)
		if rec.Code != 200 {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		checkSecurityHeaders(t, rec)
		if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Errorf("%s: content type %q", path, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: cache control %q", path, cc)
		}
		if !strings.Contains(body, "<!doctype html>") {
			t.Errorf("%s: not html: %.80q", path, body)
		}
	}
}

func TestReviewPageIsTheReviewShell(t *testing.T) {
	_, review := get(t, "/r/7")
	_, index := get(t, "/r/")
	if !strings.Contains(review, `id="decide"`) || strings.Contains(index, `id="decide"`) {
		t.Error("/r/{id} must be the review shell and /r/ the list shell")
	}
}

func TestNonNumericIDIs404WithHeaders(t *testing.T) {
	for _, path := range []string{"/r/abc", "/r/assets", "/r/12x", "/r/99999999999999999999"} {
		rec, _ := get(t, path)
		if rec.Code != 404 {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
		checkSecurityHeaders(t, rec)
	}
}

var assetRef = regexp.MustCompile(`/r/assets/([A-Za-z0-9._-]+)`)

func TestAssetsAreHashedTypedAndImmutable(t *testing.T) {
	_, page := get(t, "/r/1")
	refs := assetRef.FindAllStringSubmatch(page, -1)
	if len(refs) != 6 { // review.css + anchor, doc, select, panel, main
		t.Fatalf("review shell references %d assets, want 6: %v", len(refs), refs)
	}
	hashed := regexp.MustCompile(`^[a-z]+\.[0-9a-f]{10}\.(js|css)$`)
	for _, m := range refs {
		name := m[1]
		if !hashed.MatchString(name) {
			t.Errorf("asset %q is not content-hashed", name)
			continue
		}
		rec, body := get(t, "/r/assets/"+name)
		if rec.Code != 200 || len(body) == 0 {
			t.Errorf("%s: status %d, %d bytes", name, rec.Code, len(body))
		}
		checkSecurityHeaders(t, rec)
		want := "text/javascript; charset=utf-8"
		if strings.HasSuffix(name, ".css") {
			want = "text/css; charset=utf-8"
		}
		if ct := rec.Header().Get("Content-Type"); ct != want {
			t.Errorf("%s: content type %q, want %q", name, ct, want)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Errorf("%s: cache control %q", name, cc)
		}
	}
	for _, bad := range []string{"review.css", "review.0000000000.css", "../reviewui.go", "nope.js"} {
		if rec, _ := get(t, "/r/assets/"+bad); rec.Code != 404 {
			t.Errorf("/r/assets/%s: status %d, want 404", bad, rec.Code)
		}
	}
}

func TestListShellReferencesItsOwnScript(t *testing.T) {
	_, page := get(t, "/r/")
	if !regexp.MustCompile(`/r/assets/index\.[0-9a-f]{10}\.js`).MatchString(page) {
		t.Errorf("list shell does not reference a hashed index.js: %s", page)
	}
}

// The CSP forbids inline script and style; a shell that used either would silently break.
func TestShellsHaveNoInlineScriptStyleOrHandlers(t *testing.T) {
	script := regexp.MustCompile(`(?s)<script[^>]*>`)
	for _, path := range []string{"/r/", "/r/1"} {
		_, page := get(t, path)
		for _, tag := range script.FindAllString(page, -1) {
			if !strings.Contains(tag, "src=") {
				t.Errorf("%s: inline script tag %q", path, tag)
			}
		}
		for _, bad := range []string{"<style", ` style=`, ` onclick=`, ` onload=`, `javascript:`} {
			if strings.Contains(page, bad) {
				t.Errorf("%s: contains %q", path, bad)
			}
		}
	}
}

func TestEmbeddedScriptsAvoidEvalAndDialogs(t *testing.T) {
	for name, a := range site.assets {
		if !strings.HasSuffix(name, ".js") {
			continue
		}
		src := string(a.body)
		for _, bad := range []string{"eval(", "new Function", "document.write", "confirm(", "alert(", "prompt("} {
			if strings.Contains(src, bad) {
				t.Errorf("%s uses %q", name, bad)
			}
		}
	}
}

// Runs the DOM-free page logic under node when it is installed; skipped otherwise.
func TestAnchorJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "jstest/anchor.test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node --test failed: %v\n%s", err, out)
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/api/reviewui/ 2>&1 | head`
Expected: FAIL to compile, `undefined: Mount` and `undefined: site`.

- [ ] **Step 3: Implement**

Create `internal/api/reviewui/reviewui.go`:

```go
// Package reviewui serves the review web page: plain HTML, JS and CSS embedded in the binary
// (no build step), content-hashed so a deploy is never served stale, under the CSP of spec
// section 12. It only serves files; the page talks to the JSON API registered elsewhere.
package reviewui

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
)

//go:embed web
var webFS embed.FS

const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'"

type asset struct {
	body  []byte
	ctype string
}

type siteFiles struct {
	review, index []byte           // shells, asset references already rewritten to hashed names
	assets        map[string]asset // hashed name -> content
}

// site is built once at start-up from the embedded files.
var site = mustBuild()

func mustBuild() siteFiles {
	entries, err := fs.ReadDir(webFS, "web")
	if err != nil {
		panic(err)
	}
	s := siteFiles{assets: map[string]asset{}}
	hashedName := map[string]string{} // "review.css" -> "review.3f9a1c0b7d.css"
	pages := map[string][]byte{}
	for _, e := range entries {
		name := e.Name()
		body, err := webFS.ReadFile("web/" + name)
		if err != nil {
			panic(err)
		}
		ext := path.Ext(name)
		switch ext {
		case ".html":
			pages[name] = body
		case ".js", ".css":
			sum := sha256.Sum256(body)
			h := strings.TrimSuffix(name, ext) + "." + hex.EncodeToString(sum[:])[:10] + ext
			hashedName[name] = h
			ctype := "text/javascript; charset=utf-8"
			if ext == ".css" {
				ctype = "text/css; charset=utf-8"
			}
			s.assets[h] = asset{body: body, ctype: ctype}
		}
	}
	rewrite := func(page []byte) []byte {
		out := string(page)
		for orig, h := range hashedName {
			out = strings.ReplaceAll(out, `"/r/assets/`+orig+`"`, `"/r/assets/`+h+`"`)
		}
		return []byte(out)
	}
	s.review = rewrite(pages["review.html"])
	s.index = rewrite(pages["index.html"])
	return s
}

func secure(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

func notFound(w http.ResponseWriter) {
	secure(w)
	http.Error(w, "not found", http.StatusNotFound)
}

func page(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		secure(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	}
}

var digits = regexp.MustCompile(`^[0-9]{1,18}$`)

// Mount registers GET /r/, GET /r/{id} and GET /r/assets/{file} on mux.
func Mount(mux *http.ServeMux) {
	index := page(site.index)
	review := page(site.review)
	mux.HandleFunc("GET /r/{$}", index)
	mux.HandleFunc("GET /r/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !digits.MatchString(r.PathValue("id")) {
			notFound(w)
			return
		}
		review(w, r)
	})
	mux.HandleFunc("GET /r/assets/{file}", func(w http.ResponseWriter, r *http.Request) {
		a, ok := site.assets[r.PathValue("file")]
		if !ok {
			notFound(w)
			return
		}
		secure(w)
		w.Header().Set("Content-Type", a.ctype)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(a.body)
	})
}
```

- [ ] **Step 4: Run to see it pass**

Run: `go vet ./internal/api/reviewui/ && go test ./internal/api/reviewui/ -v`
Expected: PASS (`TestAnchorJS` skipped if node is missing). If the asset count assertion fails, count the `<link>`/`<script src>` lines of `review.html`.

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui/reviewui.go internal/api/reviewui/reviewui_test.go
git commit -m "reviewui: embed the page, hash assets, mount /r/ under the CSP

Hashing at start-up means a new binary never serves a stale script from
a browser or WKWebView cache, and the immutable cache header is safe."
```

---

### Task 10: dev server that fakes the P3 API

Lets you open the real page in a real browser (and on the phone) before P3 exists, and prints `review.Feedback` output when you decide. It is a dev tool: not part of `claudio-server`, nothing persists.

**Files:**
- Create: `internal/api/reviewui/devserver/main.go`, `internal/api/reviewui/devserver/testdata/v1.md`, `internal/api/reviewui/devserver/testdata/v2.md`

- [ ] **Step 1: Fixtures**

Create `internal/api/reviewui/devserver/testdata/v1.md`:

````markdown
# Pocket Gardens — design

A small spec used to try the review page. Select a single word, a phrase, or drag across paragraphs.

## Goals

- Keep the watering schedule readable at a glance.
- Work offline, with emoji 🌱 in plant names such as 🌱 Basil.
- Never nag the user at night.

## Data model

Each plant has a name, a species and a watering interval in days.

```go
type Plant struct {
    Name     string
    Interval int
}
```

| Field    | Type   |
|----------|--------|
| name     | string |
| interval | int    |

## Open questions

> Should the interval adapt to the season?

---

That is the whole document.
````

Create `internal/api/reviewui/devserver/testdata/v2.md`:

````markdown
# Pocket Gardens — design

A small spec used to try the review page. Select a single word, a phrase, or drag across paragraphs.

## Goals

- Keep the watering schedule readable at a glance.
- Work offline, with emoji 🌱 in plant names such as 🌱 Basil.
- Never nag the user at night.
- Show the next watering as a relative date ("in 2 days").

## Data model

Each plant has a name, a species, a watering interval in days and a season factor.

```go
type Plant struct {
    Name     string
    Interval int
    Season   float64
}
```

| Field    | Type    |
|----------|---------|
| name     | string  |
| interval | int     |
| season   | float64 |

---

That is the whole document.
````

- [ ] **Step 2: The server**

Create `internal/api/reviewui/devserver/main.go`:

```go
// Command devserver serves the embedded review pages against an in-memory fake of the review
// API (spec sections 7.2 and 8), so the page can be tried in a browser or on the phone before
// the real routes exist. Review 1 is a superseded v1, review 2 the open v2 of the same
// document. Nothing persists. Deciding prints review.Feedback to stdout.
//
//	go run ./internal/api/reviewui/devserver -addr 127.0.0.1:4611
package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"claudio/internal/api/reviewui"
	"claudio/internal/review"
)

//go:embed testdata/v1.md testdata/v2.md
var fixtures embed.FS

type annotation struct {
	ID          int64  `json:"id"`
	ReviewID    int64  `json:"review_id"`
	Kind        string `json:"kind"`
	StartBlock  string `json:"start_block"`
	EndBlock    string `json:"end_block"`
	StartOffset int    `json:"start_offset"`
	EndOffset   int    `json:"end_offset"`
	Quote       string `json:"quote"`
	Prefix      string `json:"prefix,omitempty"`
	Suffix      string `json:"suffix,omitempty"`
	LineStart   int    `json:"line_start"`
	LineEnd     int    `json:"line_end"`
	Body        string `json:"body,omitempty"`
	Source      string `json:"source"`
}

type rev struct {
	ID               int64          `json:"id"`
	PreviousReviewID *int64         `json:"previous_review_id,omitempty"`
	NextReviewID     *int64         `json:"next_review_id,omitempty"`
	Version          int            `json:"version"`
	RevisionTaskID   *int64         `json:"revision_task_id,omitempty"`
	Machine          string         `json:"machine,omitempty"`
	App              string         `json:"app"`
	Path             string         `json:"path,omitempty"`
	Title            string         `json:"title"`
	Summary          string         `json:"summary"`
	ChangeSummary    string         `json:"change_summary,omitempty"`
	DiffSummary      string         `json:"diff_summary,omitempty"`
	Status           string         `json:"status"`
	Decision         string         `json:"decision,omitempty"`
	Note             string         `json:"note,omitempty"`
	DecidedSource    string         `json:"decided_source,omitempty"`
	AnnotationCount  int            `json:"annotation_count"`
	URL              string         `json:"url"`
	Content          string         `json:"content,omitempty"`
	Blocks           []review.Block `json:"blocks,omitempty"`
	Annotations      []annotation   `json:"annotations,omitempty"`
}

type server struct {
	mu      sync.Mutex
	revs    map[int64]*rev
	anns    map[int64][]annotation
	nextAnn int64
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

func newServer() *server {
	v1 := string(must(fixtures.ReadFile("testdata/v1.md")))
	v2 := string(must(fixtures.ReadFile("testdata/v2.md")))
	id1, id2 := int64(1), int64(2)
	s := &server{revs: map[int64]*rev{}, anns: map[int64][]annotation{}, nextAnn: 1}
	s.revs[1] = &rev{
		ID: 1, NextReviewID: &id2, Version: 1, App: "claudio", Machine: "pc", Path: "docs/pocket-gardens.md",
		Title: "Pocket Gardens — design", Summary: "A fake spec for trying the review page.",
		Status: "superseded", URL: "/r/1", Content: v1, Blocks: must(review.Render(v1)),
	}
	s.revs[2] = &rev{
		ID: 2, PreviousReviewID: &id1, Version: 2, App: "claudio", Machine: "pc", Path: "docs/pocket-gardens.md",
		Title: "Pocket Gardens — design", Summary: "A fake spec for trying the review page.",
		ChangeSummary: "Added the relative-date goal and a season factor.",
		DiffSummary:   review.Summarize(v1, v2).String(),
		Status:        "open", URL: "/r/2", Content: v2, Blocks: must(review.Render(v2)),
	}
	return s
}

// get returns a copy of review id, or false. Callers hold s.mu.
func (s *server) get(id int64, full bool) (rev, bool) {
	r, ok := s.revs[id]
	if !ok {
		return rev{}, false
	}
	c := *r
	c.AnnotationCount = len(s.anns[id])
	if full {
		c.Annotations = append([]annotation{}, s.anns[id]...)
	} else {
		c.Content, c.Blocks = "", nil
	}
	return c, true
}

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/reviews", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := []rev{}
		for id := int64(2); id >= 1; id-- {
			c, _ := s.get(id, false)
			out = append(out, c)
		}
		writeJSON(w, 200, out)
	})
	mux.HandleFunc("GET /api/reviews/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := pathID(r, "id")
		s.mu.Lock()
		defer s.mu.Unlock()
		c, ok := s.get(id, true)
		if !ok {
			writeErr(w, 404, "no such review")
			return
		}
		writeJSON(w, 200, c)
	})
	mux.HandleFunc("GET /api/reviews/{id}/diff", func(w http.ResponseWriter, r *http.Request) {
		id, _ := pathID(r, "id")
		s.mu.Lock()
		defer s.mu.Unlock()
		cur, ok := s.revs[id]
		if !ok || cur.PreviousReviewID == nil {
			writeErr(w, 404, "no previous version")
			return
		}
		prev := s.revs[*cur.PreviousReviewID]
		writeJSON(w, 200, map[string]any{"from": prev.ID, "to": cur.ID, "hunks": review.Diff(prev.Content, cur.Content)})
	})
	mux.HandleFunc("POST /api/reviews/{id}/annotations", s.jsonOnly(s.addAnnotation))
	mux.HandleFunc("PATCH /api/reviews/{id}/annotations/{aid}", s.jsonOnly(s.patchAnnotation))
	mux.HandleFunc("DELETE /api/reviews/{id}/annotations/{aid}", s.jsonOnly(s.deleteAnnotation))
	mux.HandleFunc("POST /api/reviews/{id}/decision", s.jsonOnly(s.decide))
	reviewui.Mount(mux)
	return mux
}

// jsonOnly enforces the CSRF rule of spec section 12 so the page's headers are checked too.
func (s *server) jsonOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeErr(w, 415, "Content-Type must be application/json")
			return
		}
		h(w, r)
	}
}

func (s *server) addAnnotation(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	var a annotation
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		writeErr(w, 422, "bad json")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rv, ok := s.revs[id]
	if !ok {
		writeErr(w, 404, "no such review")
		return
	}
	if rv.Status != "open" {
		writeErr(w, 409, "review is not open")
		return
	}
	if (a.Kind != "comment" && a.Kind != "deletion") || a.StartBlock == "" || a.EndBlock == "" || a.Quote == "" {
		writeErr(w, 422, "kind, start_block, end_block and quote are required")
		return
	}
	a.ID, a.ReviewID = s.nextAnn, id
	s.nextAnn++
	s.anns[id] = append(s.anns[id], a)
	writeJSON(w, 201, a)
}

func (s *server) patchAnnotation(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	aid, _ := pathID(r, "aid")
	var in struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, 422, "bad json")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if rv, ok := s.revs[id]; !ok || rv.Status != "open" {
		writeErr(w, 409, "review is not open")
		return
	}
	for i := range s.anns[id] {
		if s.anns[id][i].ID == aid {
			s.anns[id][i].Body = in.Body
			writeJSON(w, 200, s.anns[id][i])
			return
		}
	}
	writeErr(w, 404, "no such annotation")
}

func (s *server) deleteAnnotation(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	aid, _ := pathID(r, "aid")
	s.mu.Lock()
	defer s.mu.Unlock()
	if rv, ok := s.revs[id]; !ok || rv.Status != "open" {
		writeErr(w, 409, "review is not open")
		return
	}
	list := s.anns[id]
	for i := range list {
		if list[i].ID == aid {
			s.anns[id] = append(list[:i:i], list[i+1:]...)
			w.WriteHeader(204)
			return
		}
	}
	writeErr(w, 404, "no such annotation")
}

func (s *server) decide(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	var in struct {
		Decision, Note, Source string
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, 422, "bad json")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rv, ok := s.revs[id]
	if !ok {
		writeErr(w, 404, "no such review")
		return
	}
	if rv.Status != "open" {
		c, _ := s.get(id, false)
		writeJSON(w, 409, c)
		return
	}
	note := strings.TrimSpace(in.Note)
	n := len(s.anns[id])
	switch in.Decision {
	case "approved":
		if note != "" || n > 0 { // D7
			in.Decision = "approved_with_note"
		}
	case "approved_with_note", "changes_requested":
		if note == "" && n == 0 {
			writeErr(w, 422, "a note or at least one annotation is required")
			return
		}
	case "rejected":
	default:
		writeErr(w, 422, "unknown decision")
		return
	}
	rv.Decision, rv.Note, rv.DecidedSource = in.Decision, note, in.Source
	rv.Status = "decided"
	if in.Decision == "changes_requested" {
		rv.Status = "revising"
		task := int64(99)
		rv.RevisionTaskID = &task
	}
	var anns []review.Annotation
	for _, a := range s.anns[id] {
		anns = append(anns, review.Annotation{
			Kind: a.Kind, StartBlock: a.StartBlock, EndBlock: a.EndBlock, StartOffset: a.StartOffset, EndOffset: a.EndOffset,
			Quote: a.Quote, Body: a.Body, LineStart: a.LineStart, LineEnd: a.LineEnd,
		})
	}
	fmt.Printf("---- feedback for review %d ----\n%s\n", id, review.Feedback(review.FeedbackInput{
		Path: rv.Path, Version: rv.Version, Decision: in.Decision, Note: note, Annotations: anns,
	}))
	c, _ := s.get(id, false)
	writeJSON(w, 200, c)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:4611", "listen address (use 0.0.0.0:4611 to try it on a phone)")
	flag.Parse()
	log.Printf("review page dev server on http://%s/r/2  (v1 superseded: /r/1, list: /r/)", *addr)
	log.Fatal(http.ListenAndServe(*addr, newServer().handler()))
}
```

- [ ] **Step 3: A smoke test for the dev server**

Create `internal/api/reviewui/devserver/main_test.go`:

```go
package main

import (
	"net/http"
	"net/http/httptest"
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
```

- [ ] **Step 4: Run**

Run: `gofmt -l internal/api/reviewui; go vet ./internal/api/reviewui/... && go test ./internal/api/reviewui/... ./internal/review/...`
Expected: PASS. `gofmt -l` prints nothing (run `gofmt -w` on any file it names).

- [ ] **Step 5: Commit**

```bash
git add internal/api/reviewui/devserver
git commit -m "reviewui: dev server faking the review API for browser checks

Lets the page, its CSP and the Feedback() text be tried end to end before
P3 adds the real routes; it also checks the page sends JSON content types."
```

---

### Task 11: manual check and e2e doc

**Files:**
- Modify: `docs/e2e.md` (append a section)

- [ ] **Step 1: Run the dev server**

```bash
go run ./internal/api/reviewui/devserver -addr 127.0.0.1:4611
```

Leave it running (second terminal or background).

- [ ] **Step 2: Desktop check with the chrome-devtools CLI**

Read the skill first: `ls "${CLAUDE_CONFIG_DIR:-$HOME/.claude}"/plugins/cache/claude-plugins-official/chrome-devtools-mcp/*/skills/chrome-devtools-cli/SKILL.md | tail -1`, and its `references/installation.md` for setup (pnpm, Node 24). Open `http://127.0.0.1:4611/r/2` and check, reading the console for CSP violations:

1. Page renders: header `v2`, status `Open`, a "Changes in v2" banner with `+N / -M lines across K sections`, the document with headings, list, code, table, quote, rule.
2. Console shows no `Content-Security-Policy` errors and no script errors. (A `style` violation from a table `align`/`style` attribute inside goldmark HTML is harmless; note it if seen.)
3. Select the word "watering" in a paragraph: the floating bar appears near it. Click **Comment**, type text, **Save**: yellow highlight appears, drawer lists it. Reload: it is still there (server-side draft).
4. Select text across two paragraphs, press `d`: composer "Delete this text", save: red strike-through spans both blocks.
5. Open the `⋯` on `## Data model`, **Delete section**: the heading through the table is struck through; the dev server's feedback (step 7) lists it as `lines X-Y`.
6. **Show diff vs v1** shows green/red lines and a collapsed "unchanged lines" row; **Show document** returns.
7. Type a note, click **Send feedback**. The dev server terminal prints the `# Document Feedback — version 2, changes requested` text with entries in document order, and the page shows `Revising — Task #99` and a banner. Click **Reject** on a fresh server run: first tap says "Tap again to reject".
8. `http://127.0.0.1:4611/r/1` shows "Superseded → v2" and a link to v2; `/r/` lists the reviews; `/r/abc` is a 404.

- [ ] **Step 3: iPhone check (the touch selection)**

Restart the dev server with `-addr 0.0.0.0:4611` and open `http://<this machine's LAN IP>:4611/r/2?client=ios` in Safari on the phone (or in the app's WebView once P6 lands). Check:

1. Long-press a single word: iOS selects it and shows its own Copy / Look Up callout above; the **Comment | Delete** bar is docked at the bottom above the footer, not overlapping the callout.
2. Drag the selection handles over two paragraphs: the bar stays; tap **Comment**, the sheet opens with the multi-block quote (the selection collapsing as you tap the bar does not lose it).
3. Tap the left `＋` of a block: comment on the whole block. Tap `⋯` on a heading: Delete section.
4. **Notes (N)** opens the bottom sheet; tapping an entry scrolls to and pulses its highlight.
5. The "Reviews" back link is hidden (`?client=ios`).

Record any failure as a fix commit; do not mark the task done on a partial pass. If no phone is reachable, say so in the commit message and the `complete_task` summary instead of claiming it passed.

- [ ] **Step 4: Append the e2e section**

Read the end of `docs/e2e.md` and match its heading level and style, then append:

```markdown
## Review page (`/r/`, P2)

Needs only the dev server, until P3 lands the real routes:

    go run ./internal/api/reviewui/devserver -addr 127.0.0.1:4611

Open `/r/2` (v2, open), `/r/1` (superseded v1) and `/r/` (list). Check, on desktop Chrome and on
an iPhone (add `?client=ios`): select a word, a multi-paragraph span, comment on a block, Delete
section from a heading's menu, the diff toggle, each of the four decisions (the dev server prints
the `review.Feedback` text), the docked action bar above iOS's own callout, no CSP errors in the
console. `go test ./internal/review/... ./internal/api/reviewui/...` covers the Go side and, when
Node is installed, the anchor math.
```

- [ ] **Step 5: Commit**

```bash
git add docs/e2e.md
git commit -m "docs: e2e checklist for the review page

Records the manual desktop and iPhone selection checks that the Go tests
cannot cover."
```

---

### Task 12: full verification

- [ ] **Step 1: Run the repo gate**

Run: `gofmt -l . ; go vet ./... && go test ./...`
Expected: `gofmt -l` prints nothing; vet and every test package pass (including `internal/review`, `internal/api/reviewui`, `internal/api/reviewui/devserver`, and all pre-existing packages). `.claudio/check` runs this same gate.

- [ ] **Step 2: Confirm a clean tree**

Run: `git status --short`
Expected: empty. Fix and commit anything left.

---

## Self-review (against the spec)

**Spec coverage**

| Requirement | Task |
|---|---|
| P2 `internal/review`: goldmark blocks | 1 |
| line ranges (`line_start`..`line_end`, section 5) | 1 |
| section ranges for Delete section (section 5, 10.1) | 2 (Go), 5 (JS mirror) |
| `Feedback()` export (section 5 table, earlier spec 9.3) | 3 |
| line diff, diff summary (D3, section 6, section 8 `/diff`) | 4 |
| embedded `/r/` and `/r/{id}` HTML, JS, CSS, `go:embed` in `internal/api/reviewui/` (10.1) | 6, 7, 8, 9 |
| header, version badge, status pill, change banner, diff toggle (10.1) | 8 (`panel.js`) |
| iPhone touch selection, debounced `selectionchange` ~120 ms, docked bottom bar on `pointer: coarse`, floating on desktop (10.1) | 6, 8 (`select.js`) |
| fallback gutter "Comment on block", heading `⋯` Delete section (10.1) | 8 |
| annotation drawer: right column ≥ 900 px, bottom sheet on phone; edit/delete while open (10.1) | 6, 8 |
| sticky decision footer, four buttons, read-only summary after deciding (10.1) | 8 |
| `?client=ios`: hides back chrome, `source: "ios"`, `webkit.messageHandlers.claudio.postMessage` (10.1) | 6, 8 |
| desktop keyboard shortcuts (section 15 in-scope row) | 8 (`main.js`) |
| CSP, `nosniff`, `Referrer-Policy`, hashed immutable assets (section 8, 12) | 9 |
| CSRF `Content-Type: application/json` on mutating calls (section 12) | 8 (`RV.api`), 10 (enforced by dev server) |
| page speaks the 7.2 / 8 JSON contract | contract table, 8, 10 |
| test `go test ./internal/review/...` plus manual desktop/mobile check (P2 done-when) | 4, 11 |

Deliberately left out (YAGNI or owned elsewhere): table of contents; a version dropdown beyond previous/next links (no list-versions route exists in section 8); carry-forward re-anchoring of v1 annotations (section 15 extra 1, which is why `prefix`/`suffix` are stored but not yet read); sub-block line numbers (an annotation's `line_start`/`line_end` are its block's range); live WebSocket sync (the page re-fetches on focus instead).

**Placeholder scan:** no TBD/TODO/"similar to" steps; every code step carries its code.

**Type consistency:** `review.Block` JSON tags equal `model.ReviewBlock`; `review.Annotation` fields are the subset `Feedback` reads and `devserver` fills; JS uses `RV.anchor.{blockNumber,buildAnchor,sectionRange,clip}` exactly as `anchor.js` exports them; `RV.compose`, `RV.createAnnotation`, `RV.updateAnnotation`, `RV.deleteAnnotation`, `RV.makeAnchor`, `RV.commentOnBlock`, `RV.sectionMenu`, `RV.closeTransient`, `RV.actOnSelection` live in `select.js`; `RV.renderPanel`, `RV.renderDiff`, `RV.toggleDiff`, `RV.decide`, `RV.focusNote`, `RV.focusAnnotation`, `RV.stepAnnotation`, `RV.buildDecide` in `panel.js`; `RV.refresh`, `RV.renderDoc`, `RV.applyHighlights` in `doc.js`; `RV.reload` in `main.js`. The shell asset count asserted in Task 9 (6) matches `review.html` (one stylesheet, five scripts).
