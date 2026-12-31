# Editable Review Text, Plan 1 of 4 (`internal/review`) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `internal/review` can turn the HTML of an edited block back into markdown that changes only what the reviewer changed, or refuse; and it can render, apply and report such edits.

**Architecture:** The page's HTML and the block's current markdown are read into the same pieces. The pieces are compared, and new markdown is written that reuses the source of everything unchanged. That markdown is rendered and must read back as exactly what the page sent. If it does not, the block is written again from its pieces, and if that fails too the edit is refused.

**Tech Stack:** Go 1.27, goldmark 1.8.8, `golang.org/x/net/html` v0.65.0 (already an indirect dependency; it becomes direct and is updated).

**Spec:** `docs/superpowers/specs/2026-12-31-editable-review-text-design.md`: section 4 (what each element allows), section 5 ("From the edited text back to markdown", and block rendering and `ApplyEdits` in "Storing an edit"), and the `internal/review` row of section 7.

## Global Constraints

- `internal/review` keeps no dependency on the store, HTTP or model packages.
- Raw HTML stays off in goldmark, and nothing from the page's HTML is ever returned or stored: only text and formatting are read from it.
- An unedited block returns its exact source, byte for byte.
- No markdown is returned that does not render to the text and formatting the page sent.
- The code below was written and run against commit `11a2a22`, all tests passing. If a diff no longer applies, make the same change by hand.
- Not in this plan: the `edit` kind in the store, its 64 KiB limit, `PUT /api/reviews/{id}/edits/{block}` and `edited_content` (plan 2); `review-apply`, `git merge-file` and the runner (plan 3); the page (plan 4). Nothing here is visible to users, so there is nothing to deploy.

## File Structure

The spec names one new file, `edit.go`. The conversion is about 2,500 lines, so it is split by responsibility.

| File in `internal/review` | Responsibility |
|---|---|
| `edit.go` (new) | `Edit`, `ErrUnconvertible`, `BlockSource`, `RenderEditedBlock`, and `converter` (parsing and rendering with the document's link definitions) |
| `editpieces.go` (new) | The pieces, and reading them from HTML |
| `editsource.go` (new) | Reading them from markdown, with source positions |
| `editmatch.go` (new) | What is left of the old text in the new |
| `editwrite.go` (new) | Writing markdown, escaping included |
| `editconvert.go` (new) | `ConvertEdit`: compare, write, check, refuse |
| `editcell.go` (new) | The same for one table cell |
| `editapply.go` (new) | `ApplyEdits` |
| `render.go` | `renderBlocks`, and a fix to where some blocks start |
| `feedback.go` | `KindEdit` |

## Contract for the other plans

```go
type Edit struct { LineStart, LineEnd int; Quote, Body string }
var ErrUnconvertible error
const KindEdit = "edit"

func ApplyEdits(content string, edits []Edit) (string, error)
func ConvertEdit(doc, blockMarkdown, html string, cell *int) (string, error)
func RenderEditedBlock(doc, blockID, markdown string, images map[string]ImageSource) (Block, error)
func BlockSource(doc string, b Block) string
```

**Plan 2 (store and API)**

- `Quote` is `BlockSource(content, block)`: the block's lines without the last line ending. `ApplyEdits` fails if the lines do not hold that text, and if two edits overlap.
- `doc` is always the reviewed document, never the edited one. `blockMarkdown` is the block's current markdown: the stored edit's `Body` if there is one, else `Quote`.
- `ConvertEdit` returns `blockMarkdown` itself when nothing changed. Compare the result with `Quote` to decide whether to remove the stored edit.
- An error that wraps `ErrUnconvertible` is the reviewer's text (422). Any other error is about the request or the server.
- `cell` counts from 0, row by row, the header row first.
- The block kinds that do not open (`question`, `rule`, and `table` without a `cell`) are the handler's to refuse. The 64 KiB limit of `Body` is too, and the request body needs one: 64 KiB of markdown takes up to about 1 second to convert.
- Deleting all the text gives `""`, except when the block holds link definitions (possible inside a quote or list). Then the definitions stay as `Body`, so links elsewhere keep working. In both cases `RenderEditedBlock` gives `HTML == ""`; use that, not `Body == ""`, to tell that nothing is shown.
- `RenderEditedBlock` returns the id, kind, level and lines of the original block.
- For `Feedback`, pass edits as annotations with `Kind: KindEdit`, `StartOffset: -1`, and `Quote` and `Body` as stored.

**Plan 3 (file and runner)**

- `ApplyEdits(content, edits)` takes the reviewed content. Its result is the "edited text" side of `git merge-file`.
- It keeps the document's line endings and its final newline, or the lack of one.

**Plan 4 (the page)**

- Send all of the block's HTML, not only the edited element: after an earlier edit a block can hold two paragraphs. For a table send only the cell, as inner or outer HTML.
- Copy buttons, highlights and the `code-box` wrapper may stay in the HTML. The comment `<!-- raw HTML omitted -->` must stay: it stands for source the page does not show.
- In a list whose bullets are spaced apart (`<li><p>…`), Safari's Enter adds a second paragraph to the same bullet; Chrome adds a bullet. The spec wants a bullet, so the page must handle Enter there itself.
- An empty bullet is kept as an empty bullet. Empty paragraphs are dropped.

## Behavior worth knowing

- **Typed text is always plain.** `**`, `# ` or `1. ` are escaped, and so are web and email addresses, which would otherwise turn into links: `https\://…`. They look right on the page, but the file has the backslash.
- **Numbered lists** that count up are renumbered after a new or deleted item. A list written as `1. 1. 1.` stays that way.
- **Letters as `&#98;`**: in rare cases, such as bold that ends in "!" right before a letter, this is the only way to write what the page shows.
- **Large changes**: when over about 1,000 words between the first and last change of one paragraph differ, that stretch loses its line wrapping. The text stays right.
- **Test HTML**: Task 8's rows were captured from Chromium 152 and WebKitGTK 2.52, the engine family of Safari, by script. iOS itself (autocorrect, dictation, the on-screen keyboard) is checked by hand in plan 4.

---

### Task 1: Read the page's HTML

**Files:**
- Create: `internal/review/editpieces.go`
- Modify: `go.mod`, `go.sum`
- Test: `internal/review/editpieces_test.go`

**Produces:** `leaf`, `unit`, `format`, `box`, `span`, `readPage(html) ([]*leaf, error)`, `describe([]*leaf) string`, `hasContent([]*leaf) bool`, `tidy`, `tableCells`, `cellLeaf`, `oneLeaf`.

A block is a list of *leaves* (a paragraph, a title, one bullet's text, a code block), each with the lists and quotes around it (its *path*). Text is a run of *units*: one character with its formatting. `describe` turns that into a string, and two blocks look the same exactly when their strings are equal. Every later check is a comparison of two such strings.

- [ ] **Step 1: Write the failing test**

Create `internal/review/editpieces_test.go`:

``````go
package review

import (
	"strings"
	"testing"
)

func pageOf(t *testing.T, html string) string {
	t.Helper()
	leaves, err := readPage(html)
	if err != nil {
		t.Fatal(err)
	}
	return describe(leaves)
}

// Each pair looks the same to a reader, whatever elements the browser used.
func TestReadPageIgnoresWhatBrowsersAdd(t *testing.T) {
	for name, c := range map[string][2]string{
		"bold and italic tags": {`<p><b>a</b> <i>b</i></p>`, `<p><strong>a</strong> <em>b</em></p>`},
		"styles":               {`<p>a <span style="font-size: 17px; font-weight: 700">b</span></p>`, `<p>a b</p>`},
		"highlights":           {`<p>a <mark class="hl" data-aid="3">b</mark>c</p>`, `<p>a bc</p>`},
		"buttons":              {`<p><a href="u">a</a><button title="Copy"><svg></svg>x</button></p>`, `<p><a href="u">a</a></p>`},
		"code box":             {`<div class="code-box"><pre><code>a</code></pre><button></button></div>`, `<pre><code>a` + "\n" + `</code></pre>`},
		"typed spaces":         {"<p>a&nbsp;b \u00a0c&nbsp;</p>", `<p>a b c</p>`},
		"wrapping":             {"<p>a\nb</p>", `<p>a b</p>`},
		"placeholder br":       {`<p>a<br></p><p><br></p>`, `<p>a</p>`},
		"space inside bold":    {`<p>a <strong>b </strong>c</p>`, `<p>a <strong>b</strong> c</p>`},
		"split bold":           {`<p><strong>a</strong><strong>b</strong></p>`, `<p><strong>ab</strong></p>`},
		"div for a paragraph":  {`<p>a<div>b</div></p>`, `<p>a</p><p>b</p>`},
		"loose and tight":      {`<ul><li><p>a</p></li></ul>`, `<ul><li>a</li></ul>`},
		"split list":           {`<ul><li>a</li></ul><ul><li>b</li></ul>`, `<ul><li>a</li><li>b</li></ul>`},
		"list in a list":       {`<ul><li>a</li><ul><li>b</li></ul></ul>`, `<ul><li>a<ul><li>b</li></ul></li></ul>`},
		"code line as br":      {`<pre><code>a<br>b</code></pre>`, "<pre><code>a\nb</code></pre>"},
		"code line as div":     {`<pre><code>a</code><div><code>b</code></div></pre>`, "<pre><code>a\nb</code></pre>"},
	} {
		if a, b := pageOf(t, c[0]), pageOf(t, c[1]); a != b {
			t.Errorf("%s:\n%s\nreads as\n%q, want\n%q", name, c[0], a, b)
		}
	}
}

func TestReadPageKeepsDifferences(t *testing.T) {
	for name, c := range map[string][2]string{
		"text":         {`<p>a</p>`, `<p>b</p>`},
		"bold":         {`<p><b>a</b></p>`, `<p>a</p>`},
		"link":         {`<p><a href="u">a</a></p>`, `<p><a href="v">a</a></p>`},
		"line break":   {`<p>a<br>b</p>`, `<p>a b</p>`},
		"paragraphs":   {`<p>a</p><p>b</p>`, `<p>a b</p>`},
		"empty bullet": {`<ul><li>a</li><li><br></li></ul>`, `<ul><li>a</li></ul>`},
		"nesting":      {`<ul><li>a<ul><li>b</li></ul></li></ul>`, `<ul><li>a</li><li>b</li></ul>`},
		"list kind":    {`<ol><li>a</li></ol>`, `<ul><li>a</li></ul>`},
		"list start":   {`<ol start="3"><li>a</li></ol>`, `<ol><li>a</li></ol>`},
		"title level":  {`<h1>a</h1>`, `<h2>a</h2>`},
		"checkbox":     {`<ul><li><input type="checkbox" checked> a</li></ul>`, `<ul><li><input type="checkbox"> a</li></ul>`},
		"picture":      {`<p><img data-ref="a.png" alt=""></p>`, `<p><img data-ref="b.png" alt=""></p>`},
	} {
		if a, b := pageOf(t, c[0]), pageOf(t, c[1]); a == b {
			t.Errorf("%s: %s and %s read the same: %q", name, c[0], c[1], a)
		}
	}
}

func TestHasContent(t *testing.T) {
	for html, want := range map[string]bool{
		"": false, "<p><br></p>": false, "<ul><li><br></li></ul>": false, "<p>&nbsp;</p>": false,
		"<pre><code>\n</code></pre>":                         false,
		`<ul><li><input type="checkbox"> </li></ul>`:         false,
		"<p><!-- raw HTML omitted --></p>":                   false,
		"<p>a</p>":                                           true,
		`<p><img data-ref="a.png"></p>`:                      true,
		"<blockquote><pre><code>a</code></pre></blockquote>": true,
	} {
		leaves, err := readPage(html)
		if err != nil {
			t.Fatal(err)
		}
		if got := hasContent(leaves); got != want {
			t.Errorf("hasContent(%s) = %v, want %v", html, got, want)
		}
	}
}

func TestReadPageDeepNesting(t *testing.T) {
	if _, err := readPage(strings.Repeat("<blockquote>", 5000) + "a"); err == nil {
		t.Log("the parser accepted 5000 levels") // either way it must return
	}
}
``````

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/review -run 'ReadPage|HasContent'`
Expected: FAIL, `undefined: readPage`

- [ ] **Step 3: Write the code**

Get the HTML parser (the version already in `go.sum` is from 2022 and can loop on hostile input):

```bash
go get golang.org/x/net@v0.65.0
```

Create `internal/review/editpieces.go`:

``````go
package review

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The pieces of a block, read either from the page's HTML (this file) or from markdown
// (editsource.go). Both sides produce the same types, so they can be compared.

// format is how a character looks. link is the href as rendered; "" is a link without one.
type format struct {
	bold, italic, strike, code, linked bool
	link                               string
}

// unit is one character of text, " " for any run of white space, "\n" for a hard line break, or
// an object: something that is kept or deleted but not typed (picture, checkbox, raw HTML).
type unit struct {
	text string
	obj  string // identifies an object; text is "" then
	fmt  format

	// Set on units read from markdown.
	from, to int
	spans    []*span // enclosing formatting, outermost first
}

func (u unit) space() bool { return u.obj == "" && (u.text == " " || u.text == "\n") }
func (u unit) same(v unit) bool {
	return u.text == v.text && u.obj == v.obj
}

// span is one piece of inline formatting and the markdown around it.
type span struct {
	kind        byte // 'b', 'i', 's' (strikethrough), 'c' (code), 'a' (link)
	href        string
	open, close string

	// A link that is only valid with exactly this text: a bare URL, <url>, [label] or [label][].
	// raw is all of it and size its number of units; close is for any other text.
	raw  string
	size int
}

func hasSpan(spans []*span, s *span) bool {
	for _, x := range spans {
		if x == s {
			return true
		}
	}
	return false
}

// box is a list, a list item or a quote around a leaf.
type box struct {
	kind  byte // 'u' and 'o' lists, 'l' item, 'q' quote
	start int  // first number of an 'o' list

	// What the box adds to its first line and to its later lines. Set on boxes read from
	// markdown, and on edited ones just before they are written.
	open, cont string
	tight      bool // lists

	last *box // while reading HTML: the latest item of a list
	src  *box // edited side: the box of the current markdown it continues
	like *box // edited side: the box it was split from
}

const (
	leafText  = 'p' // paragraph, or the text of a list item
	leafHead  = 'h'
	leafCode  = 'c' // top-level code block, the only editable kind
	leafFixed = 'x' // table, rule, or code inside a list or quote: kept or deleted whole
)

// leaf is a piece of a block that holds content.
type leaf struct {
	kind  byte
	level int    // headings
	units []unit // leafText, leafHead
	text  string // leafCode: the code. leafFixed: what identifies it
	lang  string // leafCode
	path  []*box // outermost first

	// Set on leaves read from markdown (editsource.go).
	from, to         int // its source, without what its boxes add before the first line
	textFrom, textTo int // leafHead: the text between the # marks
	solid            bool
	src              *leaf // edited side: the leaf of the current markdown it continues
	like             *leaf // edited side: the leaf it was split from
}

// content is everything about l except where it is.
func (l *leaf) content() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%c%d ", l.kind, l.level)
	if l.kind == leafCode || l.kind == leafFixed {
		fmt.Fprintf(&b, "%q %q", l.lang, l.text)
		return b.String()
	}
	var f format
	for _, u := range l.units {
		if u.fmt != f {
			f = u.fmt
			fmt.Fprintf(&b, "\x01%t,%t,%t,%t,%t,%q\x01", f.bold, f.italic, f.strike, f.code, f.linked, f.link)
		}
		if u.obj != "" {
			fmt.Fprintf(&b, "\x02%q\x02", u.obj)
		} else {
			b.WriteString(u.text)
		}
	}
	return b.String()
}

func commonBoxes(a, b []*box) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// describe is a block's text, formatting and structure as one string: two blocks look the same
// when it is equal. Whether a list is loose or tight is left out, and so is wrapping.
func describe(leaves []*leaf) string {
	var b strings.Builder
	var prev []*box
	for _, l := range leaves {
		n := commonBoxes(prev, l.path)
		fmt.Fprintf(&b, "%d", n)
		for _, x := range l.path[n:] {
			fmt.Fprintf(&b, "%c%d", x.kind, x.start)
		}
		b.WriteString(" " + l.content() + "\n")
		prev = l.path
	}
	return b.String()
}

// hasContent reports whether anything the reader can see is left.
func hasContent(leaves []*leaf) bool {
	for _, l := range leaves {
		switch l.kind {
		case leafFixed:
			return true
		case leafCode:
			if strings.TrimSpace(l.text) != "" {
				return true
			}
		}
		for _, u := range l.units {
			if !u.space() && u.obj != objRaw && !strings.HasPrefix(u.obj, objTask) {
				return true
			}
		}
	}
	return false
}

const (
	objRaw  = "raw"
	objTask = "task "
	rawNote = " raw HTML omitted " // goldmark's comment in place of raw HTML
)

// tidy brings units to one form: white space collapsed and trimmed as a browser shows it, line
// breaks dropped where oneLine text cannot have them, and white space at the edge of formatting
// left outside it, where markdown needs it.
//
// A space dropped at the edge of code, as in ` M file`, stays in the source of its neighbor.
func tidy(units []unit, oneLine bool) []unit {
	var out []unit
	carry := -1
	for _, u := range units {
		if oneLine && u.obj == "" && u.text == "\n" {
			u.text = " "
		}
		if !u.space() {
			if carry >= 0 && u.fmt.code {
				u.from = carry
			}
			carry = -1
			out = append(out, u)
			continue
		}
		if len(out) == 0 {
			if u.fmt.code && carry < 0 {
				carry = u.from
			}
			continue
		}
		p := &out[len(out)-1]
		if strings.HasPrefix(p.obj, objTask) { // the checkbox includes the space after it
			continue
		}
		if !p.space() || p.text == "\n" && u.text == "\n" {
			out = append(out, u)
			continue
		}
		switch {
		case u.fmt.code && !p.fmt.code:
			if carry < 0 {
				carry = u.from
			}
			continue
		case p.fmt.code && !u.fmt.code && len(out) > 1:
			out[len(out)-2].to = p.to
			text := p.text
			*p = u
			if text == "\n" {
				p.text = text
			}
		default:
			p.to = u.to
		}
		if u.text == "\n" {
			p.text = "\n"
		}
	}
	for len(out) > 0 && out[len(out)-1].space() {
		if n := len(out) - 1; n > 0 && out[n].fmt.code {
			out[n-1].to = out[n].to
		}
		out = out[:len(out)-1]
	}
	for i := 0; i < len(out); i++ {
		if !out[i].space() {
			continue
		}
		j := i
		for out[j].space() { // the last unit is never a space
			j++
		}
		a, b := out[i-1], out[j]
		for ; i < j; i++ {
			f := &out[i].fmt
			f.bold = a.fmt.bold && b.fmt.bold
			f.italic = a.fmt.italic && b.fmt.italic
			f.strike = a.fmt.strike && b.fmt.strike
			f.code = a.fmt.code && b.fmt.code && out[i].text == " "
			f.linked = a.fmt.linked && b.fmt.linked && a.fmt.link == b.fmt.link
			f.link = ""
			if f.linked {
				f.link = a.fmt.link
			}
			var spans []*span
			for _, s := range a.spans {
				if hasSpan(b.spans, s) {
					spans = append(spans, s)
				}
			}
			out[i].spans = spans
		}
	}
	return out
}

func textUnits(s string, f format) []unit {
	var out []unit
	for _, r := range s {
		out = append(out, unit{text: foldSpace(r), fmt: f})
	}
	return out
}

// foldSpace turns every kind of white space into " ". Browsers type U+00A0 for a space at the
// end of a line or beside another one.
func foldSpace(r rune) string {
	switch r {
	case ' ', '\t', '\n', '\r', '\f', '\u00a0':
		return " "
	case 0:
		return string(utf8.RuneError)
	}
	return string(r)
}

// pageReader turns HTML into leaves. It understands goldmark's output and what Safari and Chrome
// make of it while it is edited, and looks only at elements: styles, classes other than those of
// imagehtml.go, buttons and highlights mean nothing.
type pageReader struct {
	leaves []*leaf
	cur    *leaf
	path   []*box
	recent map[*box]*box // the latest list in a box (nil: the block), while nothing followed it
	head   int           // level of the heading being read
}

func readPage(src string) ([]*leaf, error) {
	nodes, err := html.ParseFragment(strings.NewReader(src), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return nil, err
	}
	r := &pageReader{recent: map[*box]*box{}}
	for _, n := range nodes {
		r.node(n, format{})
	}
	r.flush()
	return r.leaves, nil
}

func (r *pageReader) parent() *box {
	if len(r.path) == 0 {
		return nil
	}
	return r.path[len(r.path)-1]
}

func (r *pageReader) add(l *leaf) {
	if p := r.parent(); p != nil && (p.kind == 'u' || p.kind == 'o') { // text directly in a list
		r.path = append(r.path, r.item(p))
		defer func() { r.path = r.path[:len(r.path)-1] }()
	}
	l.path = append([]*box(nil), r.path...)
	delete(r.recent, r.parent())
	r.leaves = append(r.leaves, l)
}

func (r *pageReader) item(list *box) *box {
	list.last = &box{kind: 'l'}
	return list.last
}

func (r *pageReader) flush() {
	l := r.cur
	r.cur = nil
	if l == nil {
		return
	}
	if l.units = tidy(l.units, l.kind == leafHead); len(l.units) > 0 {
		r.add(l)
	}
}

func (r *pageReader) put(us ...unit) {
	if r.cur == nil {
		r.cur = &leaf{kind: leafText}
		if r.head > 0 {
			r.cur.kind, r.cur.level = leafHead, r.head
		}
	}
	r.cur.units = append(r.cur.units, us...)
}

func (r *pageReader) kids(n *html.Node, f format) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		r.node(c, f)
	}
}

func (r *pageReader) node(n *html.Node, f format) {
	switch n.Type {
	case html.TextNode:
		if r.cur != nil || strings.Trim(n.Data, " \t\r\n\f") != "" {
			r.put(textUnits(n.Data, f)...)
		}
		return
	case html.CommentNode:
		if n.Data == rawNote {
			r.put(unit{obj: objRaw, fmt: f})
		}
		return
	case html.ElementNode:
	default:
		return
	}
	if obj := pictureKey(n); obj != "" {
		r.put(unit{obj: obj, fmt: f})
		return
	}
	switch n.DataAtom {
	case atom.Button, atom.Svg, atom.Style, atom.Script, atom.Template, atom.Title, atom.Meta, atom.Link:
	case atom.Br:
		f.code = false
		r.put(unit{text: "\n", fmt: f})
	case atom.Input:
		if attr(n, "type") == "checkbox" {
			state := "open"
			if hasAttr(n, "checked") {
				state = "done"
			}
			r.put(unit{obj: objTask + state, fmt: f})
		}
	case atom.B, atom.Strong:
		f.bold = true
		r.kids(n, f)
	case atom.I, atom.Em:
		f.italic = true
		r.kids(n, f)
	case atom.S, atom.Strike, atom.Del:
		f.strike = true
		r.kids(n, f)
	case atom.Code, atom.Tt:
		f.code = true
		r.kids(n, f)
	case atom.A:
		f.linked, f.link = true, attr(n, "href")
		r.kids(n, f)
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		r.flush()
		r.head = int(n.Data[1] - '0')
		r.kids(n, f)
		r.flush()
		r.head = 0
	case atom.P, atom.Div:
		if r.head > 0 { // Enter in a title: one line all the same
			r.put(unit{text: " "})
			r.kids(n, f)
			return
		}
		r.flush()
		r.kids(n, f)
		r.flush()
	case atom.Ul, atom.Ol:
		r.flush()
		r.list(n)
	case atom.Li:
		r.flush()
		r.listItem(n)
	case atom.Blockquote:
		r.flush()
		r.path = append(r.path, &box{kind: 'q'})
		r.kids(n, f)
		r.flush()
		r.path = r.path[:len(r.path)-1]
		delete(r.recent, r.parent())
	case atom.Pre:
		r.flush()
		l := &leaf{kind: leafCode, text: strings.TrimRight(codeText(n), "\n"), lang: codeLang(n)}
		if len(r.path) > 0 {
			l.kind, l.text, l.lang = leafFixed, "code "+l.lang+" "+l.text, ""
		}
		r.add(l)
	case atom.Table:
		r.flush()
		var cells []string
		for _, c := range tableCells(n) {
			cells = append(cells, cellLeaf(c).content())
		}
		r.add(&leaf{kind: leafFixed, text: "table " + strings.Join(cells, "\x03")})
	case atom.Hr:
		r.flush()
		r.add(&leaf{kind: leafFixed, text: "rule"})
	default:
		r.kids(n, f)
	}
}

func (r *pageReader) list(n *html.Node) {
	kind := byte(n.Data[0])
	parent, depth := r.parent(), len(r.path)
	if parent != nil && parent.kind != 'l' && parent.kind != 'q' { // a list directly in a list
		if parent.last == nil {
			r.item(parent)
		}
		r.path = append(r.path, parent.last)
		parent = parent.last
	}
	// Two lists in a row are one: markdown cannot tell them apart, and browsers split them.
	b := r.recent[parent]
	if b == nil || b.kind != kind {
		b = &box{kind: kind}
		if kind == 'o' {
			b.start = 1
			if s := attr(n, "start"); s != "" {
				fmt.Sscanf(s, "%d", &b.start)
			}
		}
	}
	r.path = append(r.path, b)
	r.kids(n, format{})
	r.flush()
	r.path = r.path[:depth]
	r.recent[parent] = b
}

func (r *pageReader) listItem(n *html.Node) {
	depth := len(r.path)
	if p := r.parent(); p == nil || p.kind == 'l' || p.kind == 'q' { // an item without its list
		b := r.recent[p]
		if b == nil {
			b = &box{kind: 'u'}
		}
		r.path = append(r.path, b)
		defer func() { r.recent[p] = b }()
	}
	r.path = append(r.path, r.item(r.parent()))
	before := len(r.leaves)
	r.kids(n, format{})
	r.flush()
	if len(r.leaves) == before { // an empty bullet is still a bullet
		r.add(&leaf{kind: leafText})
	}
	r.path = r.path[:depth]
}

// pictureKey identifies what imageRenderer drew for a picture, or is "".
func pictureKey(n *html.Node) string {
	class := " " + attr(n, "class") + " "
	switch {
	case strings.Contains(class, " img-missing "):
		return fmt.Sprintf("local %q %q", attr(n, "data-ref"), attr(n, "data-alt"))
	case strings.Contains(class, " img-web "):
		return fmt.Sprintf("web %q %q", attr(n, "href"), attr(n, "data-alt"))
	case n.DataAtom != atom.Img:
		return ""
	case hasAttr(n, "data-ref"):
		return fmt.Sprintf("local %q %q", attr(n, "data-ref"), attr(n, "alt"))
	}
	return fmt.Sprintf("img %q %q", attr(n, "src"), attr(n, "alt"))
}

// codeText is the text of a code block. Browsers start a new line with "\n", <br> or a <div>.
func codeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == html.TextNode:
				b.WriteString(c.Data)
			case c.Type != html.ElementNode || c.DataAtom == atom.Button:
			case c.DataAtom == atom.Br:
				b.WriteByte('\n')
			case c.DataAtom == atom.Div || c.DataAtom == atom.P:
				if s := b.String(); s != "" && !strings.HasSuffix(s, "\n") {
					b.WriteByte('\n')
				}
				before := b.Len()
				walk(c)
				if s := b.String(); len(s) == before || !strings.HasSuffix(s, "\n") {
					b.WriteByte('\n')
				}
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}

func codeLang(pre *html.Node) string {
	for c := pre.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.Code {
			return strings.TrimPrefix(attr(c, "class"), "language-")
		}
	}
	return ""
}

// tableCells lists the cells of a table, header first, row by row.
func tableCells(n *html.Node) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.Td || c.DataAtom == atom.Th {
			out = append(out, c)
		} else {
			out = append(out, tableCells(c)...)
		}
	}
	return out
}

// cellLeaf reads one cell: whatever it holds is one line of text.
func cellLeaf(n *html.Node) *leaf {
	r := &pageReader{recent: map[*box]*box{}}
	r.kids(n, format{})
	r.flush()
	return oneLeaf(r.leaves)
}

func oneLeaf(leaves []*leaf) *leaf {
	out := &leaf{kind: leafText}
	for _, l := range leaves {
		out.units = append(append(out.units, unit{text: " "}), l.units...)
	}
	out.units = tidy(out.units, true)
	return out
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func isPunct(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsPunct(r) || unicode.IsSymbol(r)
}
``````

Then run `go mod tidy`: `golang.org/x/net` moves to the direct requirements.

- [ ] **Step 4: Run the package's tests**

Run: `gofmt -l internal/review; go vet ./internal/review && go test ./internal/review`
Expected: no files listed, then `ok  	claudio/internal/review`

- [ ] **Step 5: Commit**

```bash
git add go.mod go.sum internal/review/editpieces.go internal/review/editpieces_test.go
git commit -m "feat(review): read edited HTML into text and formatting"
```

---

### Task 2: Render one block with the document's links

**Files:**
- Create: `internal/review/edit.go`
- Modify: `internal/review/render.go`
- Test: `internal/review/edit_test.go`, `internal/review/render_test.go`

**Produces:** `Edit`, `ErrUnconvertible`, `BlockSource(doc, Block) string`, `RenderEditedBlock(doc, blockID, markdown, images) (Block, error)`; inside the package `converter` with `newConverter(doc, images)`, `.parse`, `.html(src, node)`, `.render(markdown)`, `.page(markdown) ([]*leaf, error)`, and `unixLines`, `lineEnding`, `joinHTML`.

This also fixes a mistake in `Render` that edits would make harmful. When a list ends in a code block and a `---` follows, the closing fence counted as part of the rule, so deleting the list would leave a lone fence that turns the rest of the document into code. goldmark 1.8 gives such blocks a position, which `Render` did not use. `TestRenderEdgeCases` gets both cases.

- [ ] **Step 1: Write the failing test**

Create `internal/review/edit_test.go`:

``````go
package review

import (
	"strings"
	"testing"
)

// editDoc has every construct the conversion knows, with unusual but valid source.
var editDoc = strings.Join([]string{
	"# A *title* #", "", "Set __ext__", "heading", "===", "",
	"One line\nwrapped `code ``x` and ``a`b`` \\*not\\* &amp; &copy; <b>raw</b>  \nhard\\\nbreak ~~gone~~ ~s~", "",
	"[in](u 'T') [full][r] [r][] [r] <http://a.b> https://x.yz/a ![p](a.png) [![q](b.png)](<c d>)", "",
	"* one\n  two\n  * nested **b**\n\n    second\n    ```go\n    x\n    ```\n* [ ] task\n* [x] done\n*", "",
	"1) a\n2) b", "",
	"> q *i*\n> wrapped\nlazy\n>\n> - in\n>   - deep\n>\n> | a | b |\n> |---|---|\n> | 1 | 2 |\n>\n> [r2]: v", "",
	"    indented\n      code", "",
	"~~~sh\necho\n\n~~~", "",
	"| a | `x\\|y` |\n|---|:-:|\n| *1* |\n| \\| | 4 |", "",
	"---", "", "[r]: http://ref.example 'Ref'",
}, "\n") + "\n"

func TestBlockSource(t *testing.T) {
	doc := "# T\r\n\r\na\r\nb\r\n\r\nlast"
	blocks, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"# T", "a\r\nb", "last"} {
		if got := BlockSource(doc, blocks[i]); got != want {
			t.Errorf("block %d is %q, want %q", i, got, want)
		}
	}
	if got := BlockSource(doc, Block{LineStart: 5, LineEnd: 9}); got != "" {
		t.Errorf("lines past the end give %q", got)
	}
}

func TestRenderEditedBlock(t *testing.T) {
	doc := "# T\n\nold [r]\n\nlast\n\n[r]: http://ref.example\n"
	images := map[string]ImageSource{"a.png": {URL: "/i/1", Width: 2, Height: 3}}
	b, err := RenderEditedBlock(doc, "b1", "one [r]\n\ntwo ![x](a.png)", images)
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != "b1" || b.Kind != "paragraph" || b.LineStart != 3 || b.LineEnd != 3 {
		t.Errorf("block is %+v", b)
	}
	for _, s := range []string{`<p>one <a href="http://ref.example">r</a></p>`, `<p>two <img class="review-img" src="/i/1"`} {
		if !strings.Contains(b.HTML, s) {
			t.Errorf("no %s in %s", s, b.HTML)
		}
	}
	if b, err = RenderEditedBlock(doc, "b1", "", nil); err != nil || b.ID != "b1" || b.HTML != "" {
		t.Errorf("a deleted block gives %+v, %v", b, err)
	}
	for _, id := range []string{"b9", "x", ""} {
		if _, err := RenderEditedBlock(doc, id, "a", nil); err == nil {
			t.Errorf("block %q was found", id)
		}
	}
}

func TestRenderEditedBlockUnchangedIsTheSame(t *testing.T) {
	blocks, err := Render(editDoc)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		got, err := RenderEditedBlock(editDoc, b.ID, BlockSource(editDoc, b), nil)
		if err != nil || got != b {
			t.Errorf("got %+v, %v\nwant %+v", got, err, b)
		}
	}
}
``````

Apply to `internal/review/render_test.go`:

``````diff
diff --git a/internal/review/render_test.go b/internal/review/render_test.go
index 2fcd294..dcc146e 100644
--- a/internal/review/render_test.go
+++ b/internal/review/render_test.go
@@ -93,6 +93,8 @@ func TestRenderEdgeCases(t *testing.T) {
 		{"empty fence", "```\n```\n", []string{"code"}, [][2]int{{1, 2}}},
 		{"two rules", "---\n\n***\n", []string{"rule", "rule"}, [][2]int{{1, 1}, {3, 3}}},
 		{"fence right after paragraph", "para\n```\ncode\n```\n", []string{"paragraph", "code"}, [][2]int{{1, 1}, {2, 4}}},
+		{"rule after a list that ends in code", "- a\n  ```\n  x\n  ```\n---\n", []string{"list", "rule"}, [][2]int{{1, 4}, {5, 5}}},
+		{"empty first bullet", "p\n\n-\n- b\n", []string{"paragraph", "list"}, [][2]int{{1, 1}, {3, 4}}},
 		{"rule after fence", "```\nx\n```\n---\n", []string{"code", "rule"}, [][2]int{{1, 3}, {4, 4}}},
 		{"no trailing newline", "a\n\nb", []string{"paragraph", "paragraph"}, [][2]int{{1, 1}, {3, 3}}},
 		{"multi-line paragraph", "a\nb\nc\n\nd\n", []string{"paragraph", "paragraph"}, [][2]int{{1, 3}, {5, 5}}},
``````

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/review -run 'BlockSource|RenderEditedBlock|RenderEdgeCases'`
Expected: FAIL, `undefined: BlockSource`

- [ ] **Step 3: Write the code**

Apply to `internal/review/render.go`:

``````diff
diff --git a/internal/review/render.go b/internal/review/render.go
index 4f01327..0a893e7 100644
--- a/internal/review/render.go
+++ b/internal/review/render.go
@@ -14,6 +14,7 @@ import (
 	"github.com/yuin/goldmark/ast"
 	"github.com/yuin/goldmark/extension"
 	extast "github.com/yuin/goldmark/extension/ast"
+	"github.com/yuin/goldmark/parser"
 	"github.com/yuin/goldmark/text"
 )
 
@@ -40,17 +41,21 @@ var closeFenceRe = regexp.MustCompile("^\\s{0,3}(`{3,}|~{3,})\\s*$")
 //
 // goldmark gives a source position only to some nodes, so a block starts at the first source
 // line of its first descendant that has one (a fenced block starts one line earlier, at its
-// opening fence). A block with no such anchor (a thematic break, an empty fence) starts at the
-// next non-blank line after the previous block. A block ends on the last non-blank line before
+// opening fence). A block with no such anchor (a thematic break, an empty bullet) starts at the
+// position goldmark gives the block itself. A block ends on the last non-blank line before
 // the next block starts, which also takes in lines goldmark drops, like a table's delimiter row.
 func Render(src string) ([]Block, error) { return RenderImages(src, nil) }
 
 // RenderImages is Render for a document with stored images, keyed by the reference as written.
 // A local reference that is not in stored renders as an "image not available" box.
 func RenderImages(src string, stored map[string]ImageSource) ([]Block, error) {
-	m := newMarkdown(stored)
+	return renderBlocks(src, newMarkdown(stored), parser.NewContext())
+}
+
+// renderBlocks renders src with m. pc may bring link definitions from elsewhere.
+func renderBlocks(src string, m goldmark.Markdown, pc parser.Context) ([]Block, error) {
 	b := []byte(src)
-	doc := md.Parser().Parse(text.NewReader(b))
+	doc := md.Parser().Parse(text.NewReader(b), parser.WithContext(pc))
 	ix := newLineIndex(b)
 
 	type span struct {
@@ -61,6 +66,9 @@ func RenderImages(src string, stored map[string]ImageSource) ([]Block, error) {
 	prevLast := 0
 	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
 		start := firstLine(n, ix)
+		if pos := n.Pos(); pos >= 0 && (start == 0 || ix.of(pos) < start) {
+			start = ix.of(pos) // a rule, or a list or quote that starts with an empty line
+		}
 		if start == 0 {
 			start = ix.nextNonBlank(prevLast + 1)
 		}
``````

Create `internal/review/edit.go`:

``````go
package review

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// ErrUnconvertible is wrapped by ConvertEdit when no markdown gives what the page shows.
var ErrUnconvertible = errors.New("the edited text cannot be written as markdown")

// Edit replaces one top-level block of a document. Quote is the block's markdown (BlockSource)
// and Body its new markdown; an empty Body deletes the block. Lines are 1-based, inclusive.
type Edit struct {
	LineStart, LineEnd int
	Quote, Body        string
}

// BlockSource is the markdown of block b of doc: its lines, without the last line ending.
func BlockSource(doc string, b Block) string {
	ix := newLineIndex([]byte(doc))
	if doc == "" || b.LineStart < 1 || b.LineEnd > ix.count || b.LineEnd < b.LineStart {
		return ""
	}
	from := ix.starts[b.LineStart-1]
	return trimEnding(doc[from : ix.starts[b.LineEnd-1]+len(ix.text(b.LineEnd))])
}

func trimEnding(s string) string { return strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r") }

func lineEnding(s string) string {
	if strings.Contains(s, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func unixLines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// RenderEditedBlock renders markdown in place of block blockID of doc. The result keeps the
// block's id, kind, level and lines, also when markdown holds several paragraphs. Its HTML is
// "" when nothing is left to show.
func RenderEditedBlock(doc, blockID, markdown string, images map[string]ImageSource) (Block, error) {
	blocks, err := Render(doc)
	if err != nil {
		return Block{}, err
	}
	i := BlockNumber(blockID)
	if i < 0 || i >= len(blocks) {
		return Block{}, fmt.Errorf("no block %q", blockID)
	}
	b := blocks[i]
	b.Question = nil
	b.HTML, err = newConverter(doc, images).render(markdown)
	return b, err
}

func joinHTML(blocks []Block) string {
	var out []string
	for _, b := range blocks {
		if b.HTML != "" {
			out = append(out, b.HTML)
		}
	}
	return strings.Join(out, "\n")
}

// converter parses and renders pieces of one document, with the document's link definitions.
type converter struct {
	md   goldmark.Markdown
	refs []parser.Reference
	crlf bool // the document has Windows line endings
}

func newConverter(doc string, images map[string]ImageSource) converter {
	pc := parser.NewContext()
	md.Parser().Parse(text.NewReader([]byte(doc)), parser.WithContext(pc))
	return converter{md: newMarkdown(images), refs: pc.References()}
}

func (c converter) context() parser.Context {
	pc := parser.NewContext()
	for _, r := range c.refs {
		pc.AddReference(r)
	}
	return pc
}

func (c converter) parse(src []byte) ast.Node {
	return c.md.Parser().Parse(text.NewReader(src), parser.WithContext(c.context()))
}

func (c converter) html(src []byte, n ast.Node) string {
	var b bytes.Buffer
	if c.md.Renderer().Render(&b, src, n) != nil {
		return ""
	}
	return b.String()
}

func (c converter) render(markdown string) (string, error) {
	blocks, err := renderBlocks(markdown, c.md, c.context())
	return joinHTML(blocks), err
}

// page is markdown as the page's reader sees it.
func (c converter) page(markdown string) ([]*leaf, error) {
	h, err := c.render(markdown)
	if err != nil {
		return nil, err
	}
	return readPage(h)
}
``````

- [ ] **Step 4: Run the package's tests**

Run: `gofmt -l internal/review; go vet ./internal/review && go test ./internal/review`
Expected: no files listed, then `ok  	claudio/internal/review`

- [ ] **Step 5: Commit**

```bash
git add internal/review/edit.go internal/review/edit_test.go internal/review/render.go internal/review/render_test.go
git commit -m "feat(review): render an edited block with the document's links"
```

---

### Task 3: Read the markdown with its source positions

**Files:**
- Create: `internal/review/editsource.go`
- Test: `internal/review/editsource_test.go`

**Produces:** `converter.readSource(src) []*leaf` (as `readPage`, plus `from`/`to` on leaves and units and `spans` on units), `destination(href) string`, `cut(src, from, to) string`.

The same leaves, now from goldmark's tree. Each unit knows the bytes it came from: `\*` and `&amp;` are one unit of two and five bytes, and the white space at a wrapped line owns the line break and the next line's `> ` or indentation. Formatting marks belong to a `span`, not to any character. Pictures, code and tables take their identity from goldmark's own HTML read by `readPage`, so both sides agree by construction.

- [ ] **Step 1: Write the failing test**

Create `internal/review/editsource_test.go`:

``````go
package review

import (
	"strings"
	"testing"
)

func TestReadSourceMatchesThePage(t *testing.T) {
	c := newConverter(editDoc, nil)
	blocks, err := Render(editDoc)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		src := BlockSource(editDoc, b)
		leaves := c.readSource(src)
		if got, want := describe(leaves), pageOf(t, b.HTML); got != want {
			t.Errorf("%s\nsource reads as\n%q\npage reads as\n%q", src, got, want)
		}
		for _, l := range leaves {
			for i, u := range l.units {
				if u.from < l.from || u.to > l.to || u.from > u.to {
					t.Errorf("unit %d %q of %q is at %d-%d, outside %d-%d", i, u.text+u.obj, src, u.from, u.to, l.from, l.to)
				}
			}
		}
	}
}

func TestReadSourcePositions(t *testing.T) {
	src := "> a \\* **b**\n> &amp; [c](d \"e)\") ![f](g)"
	leaves := converter{md: newMarkdown(nil)}.readSource(src)
	if len(leaves) != 1 {
		t.Fatalf("got %d leaves", len(leaves))
	}
	var got []string
	for _, u := range leaves[0].units {
		got = append(got, src[u.from:u.to])
	}
	want := []string{"a", " ", `\*`, " ", "b", "\n> ", "&amp;", " ", "c", " ", "![f](g)"}
	if strings.Join(got, "¦") != strings.Join(want, "¦") {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if link := leaves[0].units[8].spans[0]; link.open != "[" || link.close != `](d "e)")` {
		t.Errorf("link marks are %q and %q", link.open, link.close)
	}
}
``````

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/review -run 'ReadSource'`
Expected: FAIL, `readSource undefined`

- [ ] **Step 3: Write the code**

Create `internal/review/editsource.go`:

``````go
package review

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

func openers(spans []*span) string {
	var b strings.Builder
	for _, s := range spans {
		if s.raw == "" || strings.HasPrefix(s.raw, "[") || strings.HasPrefix(s.raw, "<") {
			b.WriteString(s.open)
		}
	}
	return b.String()
}

// sourceReader turns markdown into the same leaves as pageReader, with their source positions.
type sourceReader struct {
	conv   converter
	src    []byte
	leaves []*leaf
	path   []*box
	recent map[*box]*box
}

func (c converter) readSource(src string) []*leaf {
	r := &sourceReader{conv: c, src: []byte(src), recent: map[*box]*box{}}
	r.blocks(c.parse(r.src), 0)
	return r.leaves
}

// blocks reads the children of n. start is where the content of n begins.
func (r *sourceReader) blocks(n ast.Node, start int) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.LinkReferenceDefinition:
		case *ast.Paragraph, *ast.TextBlock:
			l := &leaf{kind: leafText}
			r.lines(l, c)
			l.textFrom, l.textTo = l.from, l.to
			r.text(l, c)
			if len(l.units) > 0 {
				r.add(l)
			}
		case *ast.Heading:
			r.heading(t)
		case *ast.HTMLBlock:
			l := &leaf{kind: leafText, from: r.pos(c), units: []unit{{obj: objRaw}}}
			l.to = r.lineEnd(r.lastPos(c))
			l.units[0].from, l.units[0].to = l.from, l.to
			l.textFrom, l.textTo = l.from, l.to
			r.add(l)
		case *ast.List:
			r.list(t, start)
		case *ast.Blockquote:
			b := &box{kind: 'q', open: ">"}
			if at := r.pos(c) + 1; at < len(r.src) && r.src[at] == ' ' {
				b.open = "> "
			}
			b.open = r.lead(r.pos(c), start) + b.open
			b.cont = b.open
			r.path = append(r.path, b)
			r.blocks(c, r.pos(c)+len(strings.TrimLeft(b.open, " ")))
			r.path = r.path[:len(r.path)-1]
			delete(r.recent, r.parent())
		default:
			r.fixed(c, start)
		}
	}
}

// pos is where n starts. goldmark can be off by a little after tabs, even past the end; what
// comes of a wrong position is caught when the result is checked.
func (r *sourceReader) pos(n ast.Node) int { return min(max(n.Pos(), 0), len(r.src)) }

// cut is src[from:to], or what of it exists.
func cut[T string | []byte](src T, from, to int) string {
	from = min(max(from, 0), len(src))
	return string(src[from:min(max(from, to), len(src))])
}

func (r *sourceReader) parent() *box {
	if len(r.path) == 0 {
		return nil
	}
	return r.path[len(r.path)-1]
}

func (r *sourceReader) add(l *leaf) {
	l.path = append([]*box(nil), r.path...)
	delete(r.recent, r.parent())
	r.leaves = append(r.leaves, l)
}

// lines sets the source of a leaf from the lines goldmark found, without outer white space.
func (r *sourceReader) lines(l *leaf, n ast.Node) {
	ls := n.Lines()
	if ls.Len() == 0 {
		l.from, l.to = r.pos(n), r.pos(n)
		return
	}
	l.from, l.to = ls.At(0).Start, ls.At(ls.Len()-1).Stop
	for l.from < l.to && util.IsSpace(r.src[l.from]) {
		l.from++
	}
	for l.to > l.from && util.IsSpace(r.src[l.to-1]) {
		l.to--
	}
}

// lineEnd is the end of the line holding pos, without trailing white space.
func (r *sourceReader) lineEnd(pos int) int {
	end := len(r.src)
	if i := bytes.IndexByte(r.src[pos:], '\n'); i >= 0 {
		end = pos + i
	}
	for end > pos && util.IsSpace(r.src[end-1]) {
		end--
	}
	return end
}

func (r *sourceReader) nextLine(pos int) (int, bool) {
	i := bytes.IndexByte(r.src[pos:], '\n')
	return pos + i + 1, i >= 0 && pos+i+1 < len(r.src)
}

func (r *sourceReader) lineStart(pos int) int { return bytes.LastIndexByte(r.src[:pos], '\n') + 1 }

// lead is the indentation before pos that its container does not account for.
func (r *sourceReader) lead(pos, start int) string {
	ls := r.lineStart(pos)
	from := ls
	if start >= ls {
		from = start
	} else if p := contPrefix(r.path); strings.HasPrefix(string(r.src[ls:pos]), p) {
		from = ls + len(p)
	}
	if s := string(r.src[min(from, pos):pos]); strings.Trim(s, " ") == "" {
		return s
	}
	return ""
}

func contPrefix(path []*box) string {
	var b strings.Builder
	for _, x := range path {
		b.WriteString(x.cont)
	}
	return b.String()
}

var atxRe = regexp.MustCompile(`^#{1,6}([ \t\r\n]|$)`)

func (r *sourceReader) heading(n *ast.Heading) {
	l := &leaf{kind: leafHead, level: n.Level}
	r.lines(l, n)
	l.textFrom, l.textTo = l.from, l.to
	if r.pos(n) <= l.from && atxRe.Match(r.src[r.pos(n):]) && r.lineStart(r.pos(n)) == r.lineStart(l.from) {
		l.from, l.to = r.pos(n), r.lineEnd(r.pos(n))
	} else if under, ok := r.nextLine(l.to); ok {
		l.to = r.lineEnd(under)
	}
	r.text(l, n)
	if len(l.units) > 0 {
		r.add(l)
	}
}

// lastPos is a position in the last source line of a block goldmark keeps as lines.
func (r *sourceReader) lastPos(n ast.Node) int {
	pos := r.pos(n)
	if ls := n.Lines(); ls != nil && ls.Len() > 0 {
		pos = max(ls.At(ls.Len()-1).Start, pos)
	}
	if h, ok := n.(*ast.HTMLBlock); ok && h.HasClosure() {
		pos = max(h.ClosureLine.Start, pos)
	}
	return pos
}

func (r *sourceReader) fixed(n ast.Node, start int) {
	l := &leaf{kind: leafFixed, from: r.pos(n)}
	last := r.pos(n)
	switch n.(type) {
	case *ast.CodeBlock:
		if ls := r.lineStart(l.from); ls > start {
			l.from = min(l.from, ls+len(contPrefix(r.path)))
		} else {
			l.from = start
		}
		last = r.lastPos(n)
	case *ast.FencedCodeBlock:
		last = r.lastPos(n)
		if next, ok := r.nextLine(last); ok {
			line := bytes.TrimLeft(r.src[next:r.lineEnd(next)], " \t>")
			if closeFenceRe.Match(line) && string(line[:1]) == cut(r.src, r.pos(n), r.pos(n)+1) {
				last = next
			}
		}
	case *extast.Table:
		if n.LastChild() == n.FirstChild() { // only a header: the delimiter row follows
			last, _ = r.nextLine(r.pos(n))
		} else {
			last = r.pos(n.LastChild())
		}
	}
	l.to = max(l.from, r.lineEnd(last))

	// Read what goldmark makes of it, so its identity is the page's by construction.
	page, err := readPage(r.conv.html(r.src, n))
	if err != nil || len(page) != 1 {
		return
	}
	l.kind, l.text, l.lang = page[0].kind, page[0].text, page[0].lang
	if l.kind == leafCode && len(r.path) > 0 {
		l.kind, l.text, l.lang = leafFixed, "code "+l.lang+" "+l.text, ""
	}
	r.add(l)
}

var markerRe = regexp.MustCompile(`^(?:[-+*]|\d{1,9}[.)])( {0,4})`)

func (r *sourceReader) list(n *ast.List, start int) {
	b := &box{kind: 'u', tight: n.IsTight}
	if n.IsOrdered() {
		b.kind, b.start = 'o', n.Start
	}
	parent := r.parent()
	if p := r.recent[parent]; p != nil && p.kind == b.kind { // as pageReader does
		b = p
	}
	r.path = append(r.path, b)
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		r.item(c, start)
	}
	r.path = r.path[:len(r.path)-1]
	r.recent[parent] = b
}

func (r *sourceReader) item(n ast.Node, start int) {
	m := markerRe.FindSubmatchIndex(r.src[r.pos(n):])
	b := &box{kind: 'l', open: "- "}
	if m != nil {
		mark := string(r.src[r.pos(n) : r.pos(n)+m[1]])
		if m[3]-m[2] > 3 && n.FirstChild() != nil && n.FirstChild().Kind() == ast.KindCodeBlock {
			mark = mark[:m[2]+1] // the other spaces belong to the code
		}
		if !strings.HasSuffix(mark, " ") {
			mark += " " // an empty item, or a tab
		}
		b.open = r.lead(r.pos(n), start) + mark
	}
	b.cont = strings.Repeat(" ", len(b.open))
	r.path = append(r.path, b)
	before := len(r.leaves)
	r.blocks(n, r.pos(n)+len(strings.TrimLeft(b.open, " ")))
	if len(r.leaves) == before {
		at := r.lineEnd(r.pos(n))
		r.add(&leaf{kind: leafText, from: at, to: at, textFrom: at, textTo: at, solid: true})
	}
	r.path = r.path[:len(r.path)-1]
}

// text reads the inline content of n into l.
func (r *sourceReader) text(l *leaf, n ast.Node) {
	var us []unit
	r.inline(&us, n, format{}, nil)
	l.units = r.stretch(tidy(us, l.kind == leafHead))
	count := map[*span]int{}
	for _, u := range l.units {
		for _, s := range u.spans {
			count[s]++
		}
	}
	for s, n := range count {
		s.size = n
	}
}

// stretch makes white space own everything up to the next piece: the line break, and the quote
// marks and indentation at the start of the next line.
func (r *sourceReader) stretch(us []unit) []unit {
	for i := range us {
		if !us[i].space() || i+1 == len(us) {
			continue
		}
		var opened []*span
		for _, s := range us[i+1].spans {
			if !hasSpan(us[i].spans, s) {
				opened = append(opened, s)
			}
		}
		us[i].to = max(us[i].from, us[i+1].from-len(openers(opened)))
	}
	return us
}

func (r *sourceReader) inline(us *[]unit, n ast.Node, f format, spans []*span) {
	under := func(c ast.Node, f format, s *span) {
		r.inline(us, c, f, append(append([]*span(nil), spans...), s))
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.Text:
			r.chars(us, t.Segment, t.IsRaw(), f, spans)
			br := unit{text: " ", fmt: f, from: t.Segment.Stop, to: t.Segment.Stop + 1, spans: spans}
			if t.HardLineBreak() {
				br.text = "\n"
			}
			if t.HardLineBreak() || t.SoftLineBreak() {
				*us = append(*us, br)
			}
		case *ast.CodeSpan:
			g := f
			g.code = true
			under(c, g, r.codeSpan(t))
		case *ast.Emphasis:
			g, s := f, &span{kind: 'i'}
			if t.Level == 2 {
				s.kind, g.bold = 'b', true
			} else {
				g.italic = true
			}
			s.open = strings.Repeat(cut(r.src, r.pos(c), r.pos(c)+1), t.Level)
			s.close = s.open
			under(c, g, s)
		case *extast.Strikethrough:
			g, s := f, &span{kind: 's', open: "~"}
			g.strike = true
			if bytes.HasPrefix(r.src[r.pos(c):], []byte("~~")) {
				s.open = "~~"
			}
			s.close = s.open
			under(c, g, s)
		case *ast.Link:
			g := f
			g.linked, g.link = true, r.href(c)
			under(c, g, r.link(t, g.link))
		case *ast.AutoLink:
			g := f
			g.linked, g.link = true, r.href(c)
			label := t.Label(r.src)
			from := r.pos(c) + max(0, bytes.Index(r.src[r.pos(c):], label))
			s := &span{kind: 'a', href: g.link, open: "[", close: "](" + destination(g.link) + ")", raw: string(label)}
			if from > 0 && r.src[from-1] == '<' {
				s.raw = "<" + s.raw + ">"
			}
			in := append(append([]*span(nil), spans...), s)
			for i := 0; i < len(label); {
				ch, w := utf8.DecodeRune(label[i:])
				*us = append(*us, unit{text: foldSpace(ch), fmt: g, from: from + i, to: from + i + w, spans: in})
				i += w
			}
		case *ast.Image:
			page, _ := readPage(r.conv.html(r.src, c))
			if len(page) == 1 && len(page[0].units) == 1 {
				from := r.pos(c)
				label := from + max(0, bytes.IndexByte(r.src[from:], '['))
				*us = append(*us, unit{obj: page[0].units[0].obj, fmt: f, from: from, to: r.linkEnd(label, t.Reference), spans: spans})
			}
		case *ast.RawHTML:
			if k := t.Segments.Len(); k > 0 {
				*us = append(*us, unit{obj: objRaw, fmt: f, from: t.Segments.At(0).Start, to: t.Segments.At(k - 1).Stop, spans: spans})
			}
		case *extast.TaskCheckBox:
			u := unit{obj: objTask + "open", fmt: f, from: r.pos(c), to: r.pos(c) + 3, spans: spans}
			if t.IsChecked {
				u.obj = objTask + "done"
			}
			for u.to < len(r.src) && (r.src[u.to] == ' ' || r.src[u.to] == '\t') {
				u.to++
			}
			*us = append(*us, u)
		default:
			r.inline(us, c, f, spans)
		}
	}
}

func (r *sourceReader) codeSpan(n *ast.CodeSpan) *span {
	end := r.pos(n)
	for end < len(r.src) && r.src[end] == '`' {
		end++
	}
	s := &span{kind: 'c', open: string(r.src[r.pos(n):end])}
	s.close = s.open
	if t, ok := n.FirstChild().(*ast.Text); ok && t.Segment.Start == end+1 { // `` `x` ``
		s.open, s.close = s.open+" ", " "+s.close
	}
	return s
}

func (r *sourceReader) link(n *ast.Link, href string) *span {
	from := r.pos(n)
	label, end := r.labelEnd(from), r.linkEnd(from, n.Reference)
	s := &span{kind: 'a', href: href, open: "[", close: cut(r.src, label, end)}
	if n.Reference != nil && n.Reference.Type != ast.ReferenceLinkFull {
		s.raw = cut(r.src, from, end)
		s.close = "][" + string(n.Reference.Value) + "]"
	}
	return s
}

// labelEnd is the position of the "]" closing the "[" at from.
func (r *sourceReader) labelEnd(from int) int {
	depth := 0
	for i := from; i < len(r.src); i++ {
		switch r.src[i] {
		case '\\':
			i++
		case '`':
			run := i
			for run < len(r.src) && r.src[run] == '`' {
				run++
			}
			ticks := string(r.src[i:run])
			i = run - 1
			if k := bytes.Index(r.src[run:], []byte(ticks)); k >= 0 {
				i = run + k + len(ticks) - 1
			}
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(r.src)
}

// linkEnd is the end of the link or picture whose "[" is at from.
func (r *sourceReader) linkEnd(from int, ref *ast.ReferenceLink) int {
	i := min(r.labelEnd(from)+1, len(r.src))
	if ref != nil {
		if ref.Type != ast.ReferenceLinkShortcut && i < len(r.src) {
			return min(r.labelEnd(i)+1, len(r.src))
		}
		return i
	}
	depth, quote := 0, byte(0)
	for ; i < len(r.src); i++ {
		c := r.src[i]
		switch {
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case (c == '"' || c == '\'') && util.IsSpace(r.src[i-1]):
			quote = c
		case c == '<' && r.src[i-1] == '(':
			quote = '>'
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(r.src)
}

// href is a link's address as the page has it.
func (r *sourceReader) href(n ast.Node) string {
	page, _ := readPage(r.conv.html(r.src, n))
	for _, l := range page {
		for _, u := range l.units {
			if u.fmt.linked {
				return u.fmt.link
			}
		}
	}
	return ""
}

// destination writes an address so that it can stand between the parentheses of a link.
func destination(href string) string {
	if href == "" || strings.ContainsAny(href, " ()<>\\") {
		return "<" + strings.NewReplacer("\\", "\\\\", "<", "\\<", ">", "\\>").Replace(href) + ">"
	}
	return href
}

var entityRe = regexp.MustCompile(`^&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[a-zA-Z][a-zA-Z0-9]*);`)

// chars adds the characters of a piece of source. An escape or an entity is one character with
// a longer source.
func (r *sourceReader) chars(us *[]unit, seg text.Segment, raw bool, f format, spans []*span) {
	put := func(s string, from, to int) {
		for _, ch := range s {
			*us = append(*us, unit{text: foldSpace(ch), fmt: f, from: from, to: to, spans: spans})
			from = to
		}
	}
	for i := seg.Start; i < seg.Stop; {
		c := r.src[i]
		if !raw && c == '\\' && i+1 < seg.Stop && util.IsPunct(r.src[i+1]) {
			put(string(r.src[i+1]), i, i+2)
			i += 2
			continue
		}
		if m := entityRe.Find(r.src[i:seg.Stop]); !raw && m != nil {
			if v := util.ResolveEntityNames(util.ResolveNumericReferences(m)); !bytes.Equal(v, m) {
				put(string(v), i, i+len(m))
				i += len(m)
				continue
			}
		}
		_, w := utf8.DecodeRune(r.src[i:seg.Stop])
		from := i
		if raw && c == '|' && i > 0 && r.src[i-1] == '\\' && i == seg.Start { // code in a table cell
			from--
		}
		put(string(r.src[i:i+w]), from, i+w)
		i += w
	}
}
``````

- [ ] **Step 4: Run the package's tests**

Run: `gofmt -l internal/review; go vet ./internal/review && go test ./internal/review`
Expected: no files listed, then `ok  	claudio/internal/review`

- [ ] **Step 5: Commit**

```bash
git add internal/review/editsource.go internal/review/editsource_test.go
git commit -m "feat(review): read a block's markdown with source positions"
```

---

### Task 4: Find what did not change

**Files:**
- Create: `internal/review/editmatch.go`
- Test: `internal/review/editmatch_test.go`

**Produces:** `lcs(n, m, eq) [][2]int`, `edges(n, m, eq) [][2]int`, `spot{leaf, index}`, `origins` (edited spot to current spot), `match(old, new []*leaf) origins`, which also sets `src` and `like` on edited leaves and boxes.

Whole leaves are paired first, then words inside the changed ones, then letters at the edges of a changed word. `src` means "this is that paragraph or bullet"; `like` means "this was split off from it", which is where a new bullet gets its marker.

- [ ] **Step 1: Write the failing test**

Create `internal/review/editmatch_test.go`:

``````go
package review

import (
	"strings"
	"testing"
)

func TestLCS(t *testing.T) {
	for _, c := range [][3]string{
		{"abcd", "abcd", "abcd"}, {"abcd", "axcd", "acd"}, {"", "a", ""}, {"abc", "", ""},
		{"xaybz", "ab", "ab"}, {"ab", "ba", "b"},
	} {
		var got strings.Builder
		for _, p := range lcs(len(c[0]), len(c[1]), func(i, j int) bool { return c[0][i] == c[1][j] }) {
			if c[0][p[0]] != c[1][p[1]] {
				t.Fatalf("lcs(%q, %q) pairs different elements", c[0], c[1])
			}
			got.WriteByte(c[0][p[0]])
		}
		if got.String() != c[2] {
			t.Errorf("lcs(%q, %q) = %q, want %q", c[0], c[1], got.String(), c[2])
		}
	}
}

func TestMatchKeepsWordsAndBullets(t *testing.T) {
	old := converter{md: newMarkdown(nil)}.readSource("- one two\n- three")
	edited, err := readPage("<ul><li>one</li><li>two</li><li>threex</li></ul>")
	if err != nil {
		t.Fatal(err)
	}
	from := match(old, edited)
	if edited[0].src != old[0] || edited[1].src != nil || edited[1].like != old[0] || edited[2].src != old[1] {
		t.Errorf("bullets matched wrongly: %+v", edited)
	}
	if o := from[spot{edited[1], 0}]; o != (spot{old[0], 4}) {
		t.Errorf("the t of two comes from %+v", o)
	}
	if _, ok := from[spot{edited[2], 5}]; ok {
		t.Error("the typed x has an origin")
	}
	if a, b := edited[0].path[1], edited[1].path[1]; a.src != old[0].path[1] || b.src != nil || b.like != old[0].path[1] {
		t.Error("the new bullet must be a copy of the first, not the first itself")
	}
}
``````

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/review -run 'LCS|Match'`
Expected: FAIL, `undefined: lcs`

- [ ] **Step 3: Write the code**

Create `internal/review/editmatch.go`:

``````go
package review

// maxMatchCells bounds the table of lcs. A bigger change counts as replaced whole, which only
// costs the source style of the replaced text.
const maxMatchCells = 4_000_000

// lcs pairs equal elements of two sequences of n and m, in order, as many as it can.
func lcs(n, m int, eq func(i, j int) bool) [][2]int {
	var out [][2]int
	p := 0
	for p < n && p < m && eq(p, p) {
		out = append(out, [2]int{p, p})
		p++
	}
	s := 0
	for s < n-p && s < m-p && eq(n-1-s, m-1-s) {
		s++
	}
	if h, w := n-p-s, m-p-s; h > 0 && w > 0 && h*w <= maxMatchCells {
		t := make([]int32, (h+1)*(w+1))
		at := func(i, j int) *int32 { return &t[i*(w+1)+j] }
		for i := h - 1; i >= 0; i-- {
			for j := w - 1; j >= 0; j-- {
				if eq(p+i, p+j) {
					*at(i, j) = *at(i+1, j+1) + 1
				} else {
					*at(i, j) = max(*at(i+1, j), *at(i, j+1))
				}
			}
		}
		for i, j := 0, 0; i < h && j < w; {
			switch {
			case eq(p+i, p+j) && *at(i, j) == *at(i+1, j+1)+1:
				out = append(out, [2]int{p + i, p + j})
				i, j = i+1, j+1
			case *at(i+1, j) >= *at(i, j+1):
				i++
			default:
				j++
			}
		}
	}
	for ; s > 0; s-- {
		out = append(out, [2]int{n - s, m - s})
	}
	return out
}

// spot is a unit of a run of leaves; index -1 is the start of the leaf itself.
type spot struct {
	leaf  *leaf
	index int
}

func (s spot) unit() unit { return s.leaf.units[s.index] }

func spots(leaves []*leaf) []spot {
	var out []spot
	for _, l := range leaves {
		out = append(out, spot{l, -1})
		for i := range l.units {
			out = append(out, spot{l, i})
		}
	}
	return out
}

func sameSpot(a, b spot) bool {
	if a.index < 0 || b.index < 0 {
		return a.index == b.index && a.leaf.kind == b.leaf.kind && a.leaf.level == b.leaf.level &&
			(a.leaf.kind != leafFixed || a.leaf.text == b.leaf.text)
	}
	return a.unit().same(b.unit())
}

func letter(s spot) bool {
	return s.index >= 0 && s.unit().obj == "" && !s.unit().space() && !isPunct(s.unit().text)
}

// words cuts spots into words, so that a new word is not patched together from letters of the
// old one. Every other spot stands alone.
func words(ss []spot) [][]spot {
	var out [][]spot
	for i := 0; i < len(ss); {
		j := i + 1
		for letter(ss[i]) && j < len(ss) && letter(ss[j]) {
			j++
		}
		out = append(out, ss[i:j])
		i = j
	}
	return out
}

// origins maps each edited unit to the current one it is.
type origins map[spot]spot

// match finds what is left of the current leaves in the edited ones.
func match(old, new []*leaf) origins {
	from := origins{}
	pair := func(a, b []spot) { // the same number of spots
		for i := range a {
			from[b[i]] = a[i]
		}
	}
	compare := func(old, new []*leaf) {
		a, b := words(spots(old)), words(spots(new))
		same := func(x, y []spot) bool {
			if len(x) != len(y) {
				return false
			}
			for i := range x {
				if !sameSpot(x[i], y[i]) {
					return false
				}
			}
			return true
		}
		pairs := append(lcs(len(a), len(b), func(i, j int) bool { return same(a[i], b[j]) }), [2]int{len(a), len(b)})
		i, j := 0, 0
		for _, p := range pairs {
			// Between two kept words: letters typed into or deleted from a word.
			x, y := join(a[i:p[0]]), join(b[j:p[1]])
			for _, q := range edges(len(x), len(y), func(i, j int) bool { return sameSpot(x[i], y[j]) }) {
				from[y[q[1]]] = x[q[0]]
			}
			if p[0] < len(a) {
				pair(a[p[0]], b[p[1]])
			}
			i, j = p[0]+1, p[1]+1
		}
	}
	oldKeys, newKeys := contents(old), contents(new)
	pairs := append(lcs(len(old), len(new), func(i, j int) bool { return oldKeys[i] == newKeys[j] }), [2]int{len(old), len(new)})
	i, j := 0, 0
	for _, p := range pairs {
		compare(old[i:p[0]], new[j:p[1]])
		if p[0] < len(old) {
			pair(spots(old[p[0]:p[0]+1]), spots(new[p[1]:p[1]+1]))
		}
		i, j = p[0]+1, p[1]+1
	}

	taken := map[*leaf]bool{}
	for _, l := range new {
		for i := -1; i < len(l.units) && l.src == nil; i++ {
			o, ok := from[spot{l, i}]
			if !ok {
				continue
			}
			if l.like == nil {
				l.like = o.leaf
			}
			if !taken[o.leaf] && o.leaf.kind == l.kind && o.leaf.level == l.level {
				l.src = o.leaf
				taken[o.leaf] = true
			}
		}
	}
	matchBoxes(new)
	return from
}

// matchBoxes finds the lists, items and quotes that the edited ones continue.
func matchBoxes(leaves []*leaf) {
	taken := map[*box]bool{}
	for _, exact := range []bool{true, false} {
		for _, l := range leaves {
			o := l.src
			if !exact {
				o = l.like
			}
			if o == nil {
				continue
			}
			for i := 0; i < len(l.path) && i < len(o.path) && l.path[i].kind == o.path[i].kind; i++ {
				b, p := l.path[i], o.path[i]
				if b.like == nil {
					b.like = p
				}
				if b.src == nil && !taken[p] {
					b.src = p
					taken[p] = true
				}
				if b.src != p {
					break
				}
			}
		}
	}
}

func contents(leaves []*leaf) []string {
	out := make([]string, len(leaves))
	for i, l := range leaves {
		out[i] = l.content()
	}
	return out
}

func join(ws [][]spot) []spot {
	var out []spot
	for _, w := range ws {
		out = append(out, w...)
	}
	return out
}

// edges pairs the common start and end of two sequences.
func edges(n, m int, eq func(i, j int) bool) [][2]int {
	var out [][2]int
	p := 0
	for ; p < n && p < m && eq(p, p); p++ {
		out = append(out, [2]int{p, p})
	}
	for s := 1; s <= n-p && s <= m-p && eq(n-s, m-s); s++ {
		out = append(out, [2]int{n - s, m - s})
	}
	return out
}
``````

- [ ] **Step 4: Run the package's tests**

Run: `gofmt -l internal/review; go vet ./internal/review && go test ./internal/review`
Expected: no files listed, then `ok  	claudio/internal/review`

- [ ] **Step 5: Commit**

```bash
git add internal/review/editmatch.go internal/review/editmatch_test.go
git commit -m "feat(review): match edited text with its source"
```

---

### Task 5: Write the markdown and check it

**Files:**
- Create: `internal/review/editwrite.go`
- Create: `internal/review/editconvert.go`
- Test: `internal/review/editwrite_test.go`

**Produces:** `converter.convertBlock(raw, page string) (string, error)`, `writer` with `.write()` and `.inline(leaf)`, `writer.first(write, check)`, `checkSource(src, leaf)`, `missingLinks(old, new) string`.

`first` tries three levels: reuse everything unchanged, write the changed paragraphs again from their pieces, write the whole block again. Each result is rendered and compared with the page; the first that matches wins, and if none does the edit is refused. The writer may therefore be wrong in rare cases without harm.

- [ ] **Step 1: Write the failing test**

Create `internal/review/editwrite_test.go`:

``````go
package review

import (
	"errors"
	"strings"
	"testing"
)

// convertBlock replaces old with new in the HTML of a one-block document and converts it back.
func convertBlock(t *testing.T, src, old, new string) (string, error) {
	t.Helper()
	c := newConverter(src, nil)
	page, err := c.render(src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, old) {
		t.Fatalf("no %q in %s", old, page)
	}
	return c.convertBlock(src, strings.Replace(page, old, new, 1))
}

func TestConvertBlockChangesOnlyWhatDiffers(t *testing.T) {
	for _, c := range []struct{ name, src, old, new, want string }{
		{"type", "The upload\nretries *two* times.", "two", "three", "The upload\nretries *three* times."},
		{"type2", "The upload\nretries __two__ times.", "retries", "tries, 5*3*2", "The upload\ntries, 5\\*3\\*2 __two__ times."},
		{"boldspace", "a **b** c", "b</strong> c", "b </strong>c", "a **b** c"},
		{"split", "one two\nthree **four five** six", "four five", "four</strong></p><p><strong>five", "one two\nthree **four**\n\n**five** six"},
		{"chrome div", "one two", "two", "<div>two</div>", "one\n\ntwo"},
		{"li split", "- one two\n- three", "one two", "one</li><li>two", "- one\n- two\n- three"},
		{"li ol", "1. a\n2. b\n3. c", "a", "a</li><li>x", "1. a\n2. x\n3. b\n4. c"},
		{"li ol del", "1. a\n2. b\n3. c", "<li>a</li>", "", "1. b\n2. c"},
		{"nested", "* a\n  wrapped\n  * b *i*\n\n    para\n* c", "<em>i</em>", "<em>i</em> more", "* a\n  wrapped\n  * b *i* more\n\n    para\n* c"},
		{"nested new", "* a\n  * b\n* c", "b", "b</li><li>d", "* a\n  * b\n  * d\n* c"},
		{"join li", "- one\n- two\n- three", "</li>\n<li>two", " two", "- one two\n- three"},
		{"quote", "> a\n> b\n>\n> c", "b</p>", "b</p><p>n &gt; m</p>", "> a\n> b\n>\n> n > m\n>\n> c"},
		{"link", "see [the docs](http://x.y \"T\") now", "the docs", "the new docs", "see [the new docs](http://x.y \"T\") now"},
		{"bare", "see https://x.yz/a now", "now", "later", "see https://x.yz/a later"},
		{"bare2", "see https://x.yz/a now", ">https://x.yz/a", ">site", "see [site](https://x.yz/a) now"},
		{"typed url", "go now", "now", "https://a.bc and me@x.com and www.x.com", "go https\\://a.bc and me\\@x.com and www\\.x.com"},
		{"code", "use `foo` ok", "foo", "fo`o", "use ``fo`o`` ok"},
		{"code2", "use ``a`b`` ok", "a`b", "ab", "use ``ab`` ok"},
		{"head", "## Title ##", "Title", "Ti #", "## Ti \\# ##"},
		{"setext", "Title\n===", "Title", "New *x*", "New \\*x\\*\n==="},
		{"fence", "```go\na\n\tb\n```", "\">a", "\">a\n```\nx", "````go\na\n```\nx\n\tb\n````"},
		{"indent", "    a\n    b", "a", "a\nc", "    a\n    c\n    b"},
		{"del bold", "a **b** c", "<strong>b</strong>", "", "a c"},
		{"join bold", "a **b** x **c**", "</strong> x <strong>", "", "a **bc**"},
		{"linestart", "one two\nthree", "two", "two</p><p># three - x</p><p>1. y", "one two\n\n\\# three - x\n\n1\\. y\nthree"},
		{"raw", "a <b>x</b> c", "c", "d", "a <b>x</b> d"},
		{"img", "a ![alt [x]](p.png \"t)\") c", "</span> c", "</span> d", "a ![alt [x]](p.png \"t)\") d"},
		{"task", "- [ ] do it\n- [x] done", "do it", "do that", "- [ ] do that\n- [x] done"},
		{"codeinli", "- a\n  ```sh\n  x\n  ```\n- b", "a", "aa", "- aa\n  ```sh\n  x\n  ```\n- b"},
		{"unbold", "a **b c** d", "b c</strong>", "b</strong> c", "a **b** c d"},
		{"makebold", "a b c", "b", "<b>b</b>", "a **b** c"},
		{"punct", "a bang! c", "bang! c", "<b>bang!</b>c", "a **bang!**&#99;"},
		{"br", "a b", "a b", "a<br>b", "a\\\nb"},
		{"hard", "a  \nb c", "c", "d", "a  \nb d"},
		{"nbsp", "a b", "b", "b&nbsp;x&nbsp;", "a b x"},
		{"emoji", "hi 👩‍👩‍👧 there", "there", "you 🎉", "hi 👩‍👩‍👧 you 🎉"},
		{"entity", "a &amp; b &copy; \\* c", "c", "d", "a &amp; b &copy; \\* d"},
		{"exit list", "- a", "</ul>", "</ul><p>new</p>", "- a\n\nnew"},
		{"quote def", "> [a]\n>\n> [a]: http://q\n>\n> end", "end", "fin", "> [a]\n>\n> [a]: http://q\n>\n> fin"},
		{"quote def gone", "> [a]\n>\n> [a]: http://q\n>\n> end", "<p>end</p>", "", "> [a]\n\n[a]: http://q"},
		{"short ref", "> [ab c]\n>\n> [ab c]: http://q", "ab c", "ab d", "> [ab d][ab c]\n>\n> [ab c]: http://q"},
		{"mark", "the word here", "word here", "wo<mark class=\"hl\" data-aid=\"3\">rd ne</mark>w", "the word new"},
		{"del all", "a b", "a b", "<br>", ""},
		{"wrapnum", "the year\n1986. A great", "great", "good", "the year\n1986. A good"},
		{"midword", "upload", "upload", "reupload", "reupload"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := convertBlock(t, c.src, c.old, c.new)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

func TestConvertBlockRefuses(t *testing.T) {
	for name, c := range map[string][3]string{
		"code changed inside a list": {"- a\n\n  ```\n  x\n  ```", "<code>x", "<code>y"},
		"a picture from elsewhere":   {"a", "a", `a <img src="http://x.y/z.png">`},
		"a new table":                {"a", "<p>a</p>", "<table><tr><td>a</td></tr></table>"},
	} {
		if got, err := convertBlock(t, c[0], c[1], c[2]); !errors.Is(err, ErrUnconvertible) || got != "" {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
}

// Whatever is typed is plain text, wherever it is typed.
func TestTypedSymbolsStayPlain(t *testing.T) {
	typed := []string{"**x**", "*", "_a_", "__", "`x`", "``", "~~x~~", "~x~", "[a](b)", "[r]", "![a](b)", "&lt;b&gt;", "&amp;amp;",
		"\\", "\\*", "# x", "&gt; x", "- x", "+ x", "1. x", "1) x", "---", "===", "```", "~~~", "| a |", "http://a.bc", "www.a.bc",
		"me@a.bc", "[ ] x", "[x]: y", "*a", "a*", "👍🏽", "a\\"}
	for _, src := range []string{"word", "a *word* b", "a **word**", "[word](u)", "- word", "> word", "# word", "two\nword", "[r] word\n\n[r]: u"} {
		for _, s := range typed {
			for _, new := range []string{s, "word" + s, s + "word", "word " + s + " word"} {
				if _, err := convertBlock(t, src, "word", new); err != nil {
					t.Errorf("%q with %q: %v", src, new, err)
				}
			}
		}
	}
}
``````

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/review -run 'ConvertBlock|TypedSymbols'`
Expected: FAIL, `c.convertBlock undefined`

- [ ] **Step 3: Write the code**

Create `internal/review/editwrite.go`:

``````go
package review

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// How much of the current source a writer may reuse. Each level is tried when the one before it
// did not give what the page shows.
const (
	reuseAll    = iota // everything that did not change
	reuseLeaves        // unchanged paragraphs; changed ones are written from their pieces
	reuseNone          // pictures and other objects only
)

// writer writes edited leaves as markdown.
type writer struct {
	src      string
	old, new []*leaf
	from     origins
	reuse    int
	italic   string // the mark for new italics, "*" or "_"
	cell     bool   // the text is one table cell

	index   map[*leaf]int // of old
	changed map[*box]bool // items whose marker differs from their source
	out     strings.Builder
}

// write returns the markdown, or false when something in the leaves has no markdown.
func (w *writer) write() (string, bool) {
	w.index, w.changed = map[*leaf]int{}, map[*box]bool{}
	for i, l := range w.old {
		w.index[l] = i
	}
	w.boxes()
	for i, l := range w.new {
		w.gap(i)
		if !w.leaf(l) {
			return "", false
		}
	}
	if n := len(w.new); n > 0 && w.reuse < reuseNone && w.new[n-1].src != nil && w.new[n-1].src == w.old[len(w.old)-1] {
		w.out.WriteString(cut(w.src, w.new[n-1].src.to, len(w.src)))
	}
	return w.out.String(), true
}

var numberRe = regexp.MustCompile(`^( *)(\d+)([.)] +)$`)

// boxes decides what every list item and quote puts before its lines.
func (w *writer) boxes() {
	type list struct {
		items   []*box
		byCount bool // the numbers count up by one
	}
	lists := map[*box]*list{}
	collect := func(leaves []*leaf) {
		for _, l := range leaves {
			for i, b := range l.path {
				if b.kind != 'u' && b.kind != 'o' {
					continue
				}
				if lists[b] == nil {
					lists[b] = &list{byCount: true}
				}
				if it := lists[b]; len(it.items) == 0 || it.items[len(it.items)-1] != l.path[i+1] {
					it.items = append(it.items, l.path[i+1])
				}
			}
		}
	}
	collect(w.old)
	for _, l := range lists {
		for i := 1; i < len(l.items); i++ {
			l.byCount = l.byCount && number(l.items[i]) == number(l.items[i-1])+1
		}
	}
	collect(w.new)
	done := map[*box]bool{}
	for _, l := range w.new {
		for _, b := range l.path {
			if done[b] {
				continue
			}
			done[b] = true
			from := b.src
			if from == nil {
				from = b.like
			}
			switch b.kind {
			case 'q':
				b.open = "> "
				if from != nil && w.reuse < reuseNone {
					b.open = from.open
				}
				b.cont = b.open
			case 'u', 'o':
				b.tight = from == nil || from.tight
				w.items(b, lists[b].items, b.src == nil || lists[b.src].byCount)
			}
		}
	}
}

func number(b *box) int {
	if m := numberRe.FindStringSubmatch(b.open); m != nil {
		n, _ := strconv.Atoi(m[2])
		return n
	}
	return 0
}

func (w *writer) items(list *box, items []*box, byCount bool) {
	usual := "- "
	if list.kind == 'o' {
		usual = "1. "
	}
	open := "" // a new item looks like the one before it, or else like the first old one
	for _, b := range items {
		if open == "" && b.src != nil {
			open = b.src.open
		}
	}
	for i, b := range items {
		switch {
		case w.reuse == reuseNone:
			b.open = usual
		case b.src != nil:
			b.open = b.src.open
		case b.like != nil:
			b.open = b.like.open
		case open != "":
			b.open = open
		default:
			b.open = usual
		}
		if ordered := numberRe.MatchString(b.open); ordered != (list.kind == 'o') {
			b.open = usual
		}
		if list.kind == 'o' {
			n := number(b)
			switch {
			case i == 0:
				n = list.start
			case byCount || w.reuse == reuseNone:
				n = list.start + i
			case b.src == nil:
				n = number(items[i-1])
			}
			if n != number(b) {
				b.open = numberRe.ReplaceAllString(b.open, "${1}"+strconv.Itoa(n)+"${3}")
			}
		}
		open = b.open
		b.cont = strings.Repeat(" ", len(b.open))
		w.changed[b] = b.src == nil || b.src.open != b.open
	}
}

// kept reports whether l stands where its source leaf stood: in the same boxes.
func (w *writer) kept(l *leaf) bool {
	if w.reuse == reuseNone || l.src == nil || len(l.path) != len(l.src.path) {
		return false
	}
	for i, b := range l.path {
		if b.src != l.src.path[i] || w.changed[b] {
			return false
		}
	}
	return true
}

// gap writes what stands between leaf i-1 and leaf i.
func (w *writer) gap(i int) {
	l := w.new[i]
	if w.kept(l) {
		k := w.index[l.src]
		if i == 0 && k == 0 {
			w.out.WriteString(cut(w.src, 0, l.src.from))
			return
		}
		if i > 0 && k > 0 && w.kept(w.new[i-1]) && w.new[i-1].src == w.old[k-1] {
			w.out.WriteString(cut(w.src, w.old[k-1].to, l.src.from))
			return
		}
	}
	n, start := 0, ""
	if i > 0 {
		prev := w.new[i-1]
		n = commonBoxes(prev.path, l.path)
		start = contPrefix(l.path[:n])
		w.out.WriteByte('\n')
		if blankBetween(prev, l, n) {
			w.out.WriteString(strings.TrimRight(start, " ") + "\n")
		}
	}
	for _, b := range l.path[n:] {
		start += b.open
	}
	if l.kind == leafText && len(l.units) == 0 { // no space after an empty bullet
		start = strings.TrimRight(start, " ")
	}
	w.out.WriteString(start)
}

// blankBetween reports whether a blank line goes between two leaves with n boxes in common.
func blankBetween(a, b *leaf, n int) bool {
	switch {
	case n < len(a.path) && n < len(b.path) && n > 0 && a.path[n].kind == 'l' && b.path[n].kind == 'l':
		return !b.path[n-1].tight // two items of one list
	case n == len(a.path) && n+1 < len(b.path) && n > 1 && a.path[n-1].kind == 'l':
		// A list inside an item, right under its text. Only some lists can interrupt text.
		list := b.path[n]
		return !a.path[n-2].tight || list.kind == 'q' || list.kind == 'o' && list.start != 1 || len(b.units) == 0
	}
	return true
}

func (w *writer) source(l *leaf, path []*box) string {
	return shift(cut(w.src, l.from, l.to), contPrefix(l.path), contPrefix(path))
}

// shift moves source lines from one container to another.
func shift(s, from, to string) string {
	if from == to {
		return s
	}
	ls := strings.Split(s, "\n")
	for i := 1; i < len(ls); i++ {
		rest, ok := strings.CutPrefix(ls[i], from)
		if !ok {
			rest = strings.TrimLeft(ls[i], "> ")
		}
		ls[i] = strings.TrimRight(to+rest, " ")
	}
	return strings.Join(ls, "\n")
}

func (w *writer) leaf(l *leaf) bool {
	switch {
	case l.kind == leafFixed:
		from := l.src
		for _, o := range w.old {
			if from == nil && o.kind == leafFixed && o.text == l.text {
				from = o
			}
		}
		if from == nil {
			return false
		}
		w.out.WriteString(w.source(from, l.path))
		return true
	case w.reuse < reuseNone && l.src != nil && l.src.content() == l.content():
		w.out.WriteString(w.source(l.src, l.path))
		return true
	case l.kind == leafCode:
		w.out.WriteString(w.code(l))
		return true
	}
	head, tail := "", ""
	if l.kind == leafHead {
		head = strings.Repeat("#", l.level) + " "
		if l.src != nil && w.reuse < reuseNone {
			head = cut(w.src, l.src.from, l.src.textFrom)
			tail = shift(cut(w.src, l.src.textTo, l.src.to), contPrefix(l.src.path), contPrefix(l.path))
		}
	}
	w.out.WriteString(head)
	s, ok := w.inline(l)
	w.out.WriteString(s + tail)
	return ok
}

// code writes a code block. Lines that did not change keep their source.
func (w *writer) code(l *leaf) string {
	lines := strings.Split(strings.TrimRight(l.text, "\n"), "\n")
	open, end, indent, char := "```"+l.lang, "```", "", "`"
	if o := l.src; o != nil && w.reuse == reuseAll {
		raw := strings.Split(cut(w.src, o.from, o.to), "\n")
		body := raw
		mark := strings.TrimLeft(raw[0], " ")
		if fenced := strings.HasPrefix(mark, "```") || strings.HasPrefix(mark, "~~~"); fenced {
			open, char = raw[0], mark[:1]
			indent = strings.Repeat(" ", len(raw[0])-len(mark))
			body, end = raw[1:], ""
			if n := len(raw) - 1; n > 0 && closeFenceRe.MatchString(raw[n]) && strings.TrimSpace(raw[n])[:1] == char {
				body, end = raw[1:n], raw[n]
			}
		} else {
			open, end, indent, char = "", "", "    ", ""
		}
		was := strings.Split(o.text, "\n")
		if o.text == "" {
			was = nil
		}
		if len(body) >= len(was) {
			keep := edges(len(was), len(lines), func(i, j int) bool { return was[i] == lines[j] })
			kept := map[int]string{}
			for _, p := range keep {
				kept[p[1]] = body[p[0]]
			}
			for i, s := range lines {
				if k, ok := kept[i]; ok {
					lines[i] = k
				} else if s != "" {
					lines[i] = indent + s
				}
			}
			lines = append(lines, body[len(was):]...) // blank lines at the end, which a page hides
		}
	}
	if char == "" {
		return strings.Join(lines, "\n")
	}
	mark := strings.TrimLeft(open, " ")
	size := len(mark) - len(strings.TrimLeft(mark, char))
	longest := 0
	for _, s := range lines {
		t := strings.TrimLeft(s, " ")
		longest = max(longest, len(t)-len(strings.TrimLeft(t, char)))
	}
	if longest >= size {
		more := strings.Repeat(char, longest+1-size)
		open = indent + more + mark
		if end != "" {
			at := len(end) - len(strings.TrimLeft(end, " "))
			end = end[:at] + more + end[at:]
		}
	}
	all := append([]string{open}, lines...)
	if end != "" {
		all = append(all, end)
	}
	return strings.Join(all, "\n")
}

// formatSpans are the spans that give format f, taking those of near when they fit.
func (w *writer) formatSpans(f format, near ...[]*span) []*span {
	want := map[byte]bool{'a': f.linked, 'b': f.bold, 'i': f.italic, 's': f.strike, 'c': f.code}
	var out, code []*span
	add := func(s *span) {
		want[s.kind] = false
		if s.kind == 'c' { // always innermost
			code = append(code, s)
		} else {
			out = append(out, s)
		}
	}
	for _, spans := range near {
		for _, s := range spans {
			if want[s.kind] && (s.kind != 'a' || s.href == f.link) {
				add(s)
			}
		}
	}
	for _, s := range []span{
		{kind: 'a', href: f.link, open: "[", close: "](" + destination(f.link) + ")"},
		{kind: 'b', open: "**", close: "**"},
		{kind: 'i', open: w.italic, close: w.italic},
		{kind: 's', open: "~~", close: "~~"},
		{kind: 'c', open: "`", close: "`"},
	} {
		if want[s.kind] {
			add(&s)
		}
	}
	return append(out, code...)
}

// spans decides the formatting marks around every unit of l.
func (w *writer) spans(l *leaf) [][]*span {
	out := make([][]*span, len(l.units))
	own := func(i int) (o spot, ok bool) { // the source's marks fit when the format is the same
		if i < 0 || i >= len(l.units) {
			return o, false
		}
		o, ok = w.from[spot{l, i}]
		return o, ok && w.reuse < reuseNone && o.leaf.solid && o.unit().fmt == l.units[i].fmt
	}
	joined := map[*span]*span{}
	for i, u := range l.units {
		var before, after []*span
		if i > 0 {
			before = out[i-1]
		}
		o, ok := own(i)
		if !ok {
			if next, ok := own(i + 1); ok {
				after = next.unit().spans
			}
			out[i] = w.formatSpans(u.fmt, before, after)
			continue
		}
		// Two pieces of one format that now touch become one piece: **a****b** is not bold.
		if p, ok := own(i - 1); !ok || p.leaf != o.leaf || p.index != o.index-1 {
			for _, s := range o.unit().spans {
				delete(joined, s)
				for _, t := range before {
					if t.kind == s.kind && t.href == s.href {
						joined[s] = t
					}
				}
			}
		}
		var now, rest []*span
		for _, s := range o.unit().spans {
			if t := joined[s]; t != nil {
				s = t
			}
			rest = append(rest, s)
		}
		for _, s := range before { // stay open in the order they were opened
			if hasSpan(rest, s) {
				now = append(now, s)
			}
		}
		for _, s := range rest {
			if !hasSpan(now, s) {
				now = append(now, s)
			}
		}
		out[i] = now
	}
	return out
}

// inline writes the text of l with its formatting.
func (w *writer) inline(l *leaf) (string, bool) {
	spans := w.spans(l)
	entity := map[int]bool{}
	if w.reuse > reuseAll {
		entity = w.entities(l, spans)
	}
	var b strings.Builder
	prefix := contPrefix(l.path)
	oneLine := w.cell || l.kind == leafHead
	lineStart := !oneLine
	var open []*span
	for i := 0; i < len(l.units); i++ {
		u := l.units[i]
		n := 0
		for n < len(open) && n < len(spans[i]) && open[n] == spans[i][n] {
			n++
		}
		for k := len(open) - 1; k >= n; k-- {
			b.WriteString(w.closeOf(l, spans, i, open[k]))
		}
		open = open[:n:n]
		whole := false
		for _, s := range spans[i][n:] {
			if end := i + s.size; s.raw != "" && w.untouched(l, spans, i, s) {
				b.WriteString(s.raw)
				i, whole = end-1, true
				break
			}
			b.WriteString(w.openOf(l, spans, i, s))
			open = append(open, s)
		}
		if whole {
			lineStart = false
			continue
		}

		o, mapped := w.from[spot{l, i}]
		mapped = mapped && o.leaf.solid && o.unit().fmt.code == u.fmt.code
		raw := ""
		if mapped {
			raw = cut(w.src, o.unit().from, o.unit().to)
		}
		switch {
		case u.obj != "":
			if o, ok := w.from[spot{l, i}]; ok {
				raw = cut(w.src, o.unit().from, o.unit().to)
			} else if raw, ok = w.object(u.obj); !ok {
				return "", false
			}
			b.WriteString(raw)
			lineStart = false
		case u.space():
			switch wraps := strings.Contains(raw, "\n"); {
			case oneLine && wraps && (l.src == nil || l.src != o.leaf || w.reuse == reuseNone):
				b.WriteByte(' ')
			case mapped && w.reuse < reuseNone:
				b.WriteString(shift(raw, contPrefix(o.leaf.path), prefix))
				lineStart = wraps
			case u.text == "\n":
				b.WriteString("\\\n" + prefix)
				lineStart = true
			default:
				b.WriteByte(' ')
			}
		default:
			keep := mapped && w.reuse == reuseAll
			mark := -1
			// A line that looked like this before the edit was already read as text.
			if lineStart && len(spans[i]) == 0 && !(keep && w.startsLine(o) && lineMark(o.leaf, o.index) >= 0) {
				mark = lineMark(l, i)
			}
			lineStart = false
			switch {
			case keep:
				if mark == 0 && len(raw) == 1 {
					b.WriteByte('\\')
				}
				b.WriteString(raw)
			case u.fmt.code:
				if w.cell && u.text == "|" {
					b.WriteByte('\\')
				}
				b.WriteString(u.text)
			case entity[i]:
				r, _ := utf8.DecodeRuneInString(u.text)
				fmt.Fprintf(&b, "&#%d;", r)
			default:
				if mark == 0 || w.special(l, i) {
					b.WriteByte('\\')
				}
				b.WriteString(u.text)
			}
			if mark > 0 { // "1." at the start of a line: the digits, then the escaped mark
				for ; mark > 1; mark-- {
					i++
					b.WriteString(l.units[i].text)
				}
				i++
				b.WriteString("\\" + l.units[i].text)
			}
		}
	}
	for k := len(open) - 1; k >= 0; k-- {
		b.WriteString(w.closeOf(l, spans, len(l.units), open[k]))
	}
	return b.String(), true
}

// startsLine reports whether o is the first character of a line of its source.
func (w *writer) startsLine(o spot) bool {
	if o.index == 0 {
		return true
	}
	p := o.leaf.units[o.index-1]
	return p.space() && strings.Contains(cut(w.src, p.from, p.to), "\n")
}

// object is the source of an object that was moved or copied.
func (w *writer) object(key string) (string, bool) {
	for _, l := range w.old {
		for _, u := range l.units {
			if u.obj == key {
				return cut(w.src, u.from, u.to), true
			}
		}
	}
	return "", false
}

// untouched reports whether all of s starts at unit i, as it was.
func (w *writer) untouched(l *leaf, spans [][]*span, i int, s *span) bool {
	if w.reuse == reuseNone || i+s.size > len(l.units) || i+s.size < len(l.units) && hasSpan(spans[i+s.size], s) {
		return false
	}
	first, ok := w.from[spot{l, i}]
	if !ok || first.index > 0 && hasSpan(first.leaf.units[first.index-1].spans, s) {
		return false
	}
	for k := 0; k < s.size; k++ {
		if o, ok := w.from[spot{l, i + k}]; !ok || o != (spot{first.leaf, first.index + k}) || !hasSpan(spans[i+k], s) || o.unit().fmt != l.units[i+k].fmt {
			return false
		}
	}
	return true
}

func (w *writer) openOf(l *leaf, spans [][]*span, i int, s *span) string {
	if s.kind != 'c' {
		return s.open
	}
	open, _ := codeMarks(l, spans, i, s)
	return open
}

// closeOf closes s, whose last unit is i-1.
func (w *writer) closeOf(l *leaf, spans [][]*span, i int, s *span) string {
	if s.kind != 'c' {
		return s.close
	}
	for i--; i > 0 && hasSpan(spans[i-1], s); i-- {
	}
	_, end := codeMarks(l, spans, i, s)
	return end
}

// codeMarks are the backticks around the code that starts at unit i: those of s, or longer ones
// when the code contains them.
func codeMarks(l *leaf, spans [][]*span, i int, s *span) (string, string) {
	runs := map[int]bool{}
	run, longest := 0, 0
	first, last := "", ""
	for k := i; k < len(l.units) && hasSpan(spans[k], s); k++ {
		last = l.units[k].text
		if k == i {
			first = last
		}
		if last == "`" {
			run++
			longest = max(longest, run)
			continue
		}
		runs[run] = true
		run = 0
	}
	runs[run] = true
	size := strings.Count(s.open, "`")
	edge := first == "`" || last == "`"
	if !runs[size] && (!edge || strings.HasSuffix(s.open, " ")) {
		return s.open, s.close
	}
	ticks, pad := strings.Repeat("`", longest+1), ""
	if edge {
		pad = " "
	}
	return ticks + pad, pad + ticks
}

// entities finds the letters that must be written as &#…; for the marks beside them to work:
// **a!**b is not bold, but **a!**&#98; is.
func (w *writer) entities(l *leaf, spans [][]*span) map[int]bool {
	out := map[int]bool{}
	marks := func(a, b []*span) (found bool, code bool) { // in a, not in b
		for _, s := range a {
			if !hasSpan(b, s) {
				found = found || s.kind == 'b' || s.kind == 'i' || s.kind == 's'
				code = code || s.kind == 'c' || s.kind == 'a'
			}
		}
		return found, code
	}
	word := func(i int) bool { return l.units[i].obj == "" && !l.units[i].space() && !isPunct(l.units[i].text) }
	for i := 1; i < len(l.units); i++ {
		if found, code := marks(spans[i], spans[i-1]); found && word(i-1) && !l.units[i-1].fmt.code && (code || !word(i)) {
			out[i-1] = true
		}
		if found, code := marks(spans[i-1], spans[i]); found && word(i) && !l.units[i].fmt.code && (code || !word(i-1)) {
			out[i] = true
		}
	}
	return out
}

var (
	lineMarkRe   = regexp.MustCompile(`^(?:#{1,6}(?: |$)|>|[-+*](?: |$)|(?:- *){3,}$|=+ *$|-+ *$|~~~|:?-+:? *\|)`)
	lineNumberRe = regexp.MustCompile(`^\d{1,9}[.)](?: |$)`)
)

// lineMark is the offset from unit i, the first of a line, of the character that would make the
// line something other than text, or -1.
func lineMark(l *leaf, i int) int {
	var b strings.Builder
	for _, u := range l.units[i:] {
		if u.text == "\n" {
			break
		}
		if u.obj != "" || u.fmt != (format{}) {
			b.WriteByte('x')
			break
		}
		b.WriteString(u.text)
	}
	if s := b.String(); lineMarkRe.MatchString(s) {
		return 0
	} else if lineNumberRe.MatchString(s) {
		return strings.IndexAny(s, ".)")
	}
	return -1
}

// special reports whether the plain character i would be read as markdown.
func (w *writer) special(l *leaf, i int) bool {
	near := func(k int) string {
		if k < 0 || k >= len(l.units) || l.units[k].obj != "" {
			return " "
		}
		return l.units[k].text
	}
	c, before, after := l.units[i].text, near(i-1), near(i+1)
	strict := w.reuse > reuseAll
	wordy := func(s string) bool { return s != " " && s != "\n" && !isPunct(s) }
	switch c {
	case "`", "[", "~":
		return true
	case "]":
		return strict || l.units[i].fmt.linked
	case "*":
		return strict || before != " " || after != " "
	case "_":
		return strict || !(wordy(before) && wordy(after)) && !(before == " " && after == " ")
	case "\\":
		return strict || isPunct(after) || after == "\n" || i+1 == len(l.units) || l.units[i+1].obj != "" || l.units[i].fmt != l.units[i+1].fmt
	case "<":
		return strict || after != " " && after != "="
	case "&":
		return strict || after == "#" || wordy(after)
	case "!":
		return strict && i+1 < len(l.units) && l.units[i+1].fmt.linked && !l.units[i].fmt.linked
	case "|":
		return strict || w.cell
	case "#": // the closing marks of a title
		if l.kind != leafHead {
			return false
		}
		for k := i; k < len(l.units); k++ {
			if l.units[k].text != "#" {
				return false
			}
		}
		return true
	case "@": // the rest would become links by themselves
		return !l.units[i].fmt.linked && wordy(after)
	case ":":
		return !l.units[i].fmt.linked && after == "/" && near(i+2) == "/"
	case ".":
		return !l.units[i].fmt.linked && strings.EqualFold(near(i-3)+near(i-2)+before, "www")
	}
	return false
}
``````

Create `internal/review/editconvert.go`:

``````go
package review

import (
	"fmt"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

func unconvertible(why string) error { return fmt.Errorf("%w: %s", ErrUnconvertible, why) }

// endings gives markdown the document's line endings. Everything here works on "\n", but what
// is checked is always the final text: goldmark reads a few things differently with "\r\n".
func (c converter) endings(markdown string) string {
	if c.crlf {
		return strings.ReplaceAll(markdown, "\n", "\r\n")
	}
	return markdown
}

func (c converter) convertBlock(raw, page string) (string, error) {
	edited, err := readPage(page)
	if err != nil {
		return "", err
	}
	current, err := c.page(raw)
	if err != nil {
		return "", err
	}
	want := describe(edited)
	if want == describe(current) {
		return raw, nil
	}
	src := unixLines(raw)
	if !hasContent(edited) {
		return c.endings(strings.TrimPrefix(missingLinks(src, ""), "\n\n")), nil
	}
	old := c.readSource(src)
	for _, l := range old {
		checkSource(src, l)
	}
	w := writer{src: src, old: old, new: edited, from: match(old, edited)}
	for _, l := range edited { // a browser may type U+00A0 in code too
		if l.kind == leafCode && !strings.Contains(src, "\u00a0") {
			l.text = strings.ReplaceAll(l.text, "\u00a0", " ")
		}
	}
	want = describe(edited)
	return w.first(w.write, func(out string) (string, bool) {
		out = c.endings(strings.TrimRight(out, "\n") + missingLinks(src, out))
		got, err := c.page(out)
		return out, err == nil && describe(got) == want
	})
}

// first returns the first markdown that passes check, trying the ones closest to the source
// before the ones written from scratch.
func (w *writer) first(write func() (string, bool), check func(string) (string, bool)) (string, error) {
	for _, w.reuse = range []int{reuseAll, reuseLeaves, reuseNone} {
		for _, w.italic = range []string{"*", "_"} {
			w.out.Reset()
			if out, ok := write(); ok {
				if out, ok = check(out); ok {
					return out, nil
				}
			}
		}
	}
	return "", unconvertible("it does not come out as shown")
}

// checkSource marks l solid when its pieces give back its exact source, so that they can be
// reused one by one.
func checkSource(src string, l *leaf) {
	if l.kind != leafText && l.kind != leafHead {
		return
	}
	l.solid = true
	same := *l
	same.src = l
	from := origins{}
	for i := range l.units {
		from[spot{&same, i}] = spot{l, i}
	}
	w := writer{src: src, old: []*leaf{l}, from: from, italic: "*"}
	out, ok := w.inline(&same)
	l.solid = ok && out == cut(src, l.textFrom, l.textTo)
}

// missingLinks is the link definitions of old that new lost. Other blocks may use them.
func missingLinks(old, new string) string {
	defs := func(src string) []*ast.LinkReferenceDefinition {
		var out []*ast.LinkReferenceDefinition
		_ = ast.Walk(md.Parser().Parse(text.NewReader([]byte(src))), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if d, ok := n.(*ast.LinkReferenceDefinition); ok && entering {
				out = append(out, d)
			}
			return ast.WalkContinue, nil
		})
		return out
	}
	have := map[string]bool{}
	for _, d := range defs(new) {
		have[string(d.Label)] = true
	}
	var b strings.Builder
	for _, d := range defs(old) {
		if have[string(d.Label)] {
			continue
		}
		have[string(d.Label)] = true
		if b.Len() == 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "\n[%s]: %s", d.Label, destination(string(d.Destination)))
		if title := string(d.Title); title != "" {
			quote := `"`
			if strings.Contains(title, quote) {
				quote = "'"
			}
			b.WriteString(" " + quote + title + quote)
		}
	}
	return b.String()
}
``````

- [ ] **Step 4: Run the package's tests**

Run: `gofmt -l internal/review; go vet ./internal/review && go test ./internal/review`
Expected: no files listed, then `ok  	claudio/internal/review`

- [ ] **Step 5: Commit**

```bash
git add internal/review/editwrite.go internal/review/editconvert.go internal/review/editwrite_test.go
git commit -m "feat(review): turn edited HTML back into markdown"
```

---

### Task 6: Table cells and `ConvertEdit`

**Files:**
- Create: `internal/review/editcell.go`
- Modify: `internal/review/editconvert.go`
- Test: `internal/review/editcell_test.go`

**Produces:** `ConvertEdit(doc, blockMarkdown, html string, cell *int) (string, error)`.

A cell changes only its own bytes. A cell that is empty or that the row leaves out has none, so its row is written again. The check compares every cell of the table, so a stray `|` cannot shift the others.

- [ ] **Step 1: Write the failing test**

Create `internal/review/editcell_test.go`:

``````go
package review

import (
	"errors"
	"testing"
)

func TestConvertEditCell(t *testing.T) {
	const table = "| a | b |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 |\n|| z |"
	for _, c := range []struct {
		name       string
		cell       int
		html, want string
	}{
		{"unchanged", 2, `1 <code>x|y</code>`, table},
		{"header", 0, `new`, "| new | b |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 |\n|| z |"},
		{"whole element", 1, `<th align="right">B</th>`, "| a | B |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 |\n|| z |"},
		{"pipe", 3, `p|q`, "| a | b |\n|---|--:|\n| 1 `x\\|y` | p\\|q |\n| 3 |\n|| z |"},
		{"pipe in code", 2, `1 <code>x|y|z</code>`, "| a | b |\n|---|--:|\n| 1 `x\\|y\\|z` | 2 |\n| 3 |\n|| z |"},
		{"line break is a space", 3, `2<br>3<div>4</div>`, "| a | b |\n|---|--:|\n| 1 `x\\|y` | 2 3 4 |\n| 3 |\n|| z |"},
		{"emptied", 3, `<br>`, "| a | b |\n|---|--:|\n| 1 `x\\|y` |  |\n| 3 |\n|| z |"},
		{"missing", 5, `new`, "| a | b |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 | new |\n|| z |"},
		{"empty", 6, `new`, "| a | b |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 |\n| new | z |"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ConvertEdit(table, table, c.html, &c.cell)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

func TestConvertEditCellWithoutOuterPipes(t *testing.T) {
	first := 0
	got, err := ConvertEdit("", "a | b\n--|--\n1 | 2", "", &first)
	if want := "|  | b |\n--|--\n1 | 2"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

func TestConvertEditBadCell(t *testing.T) {
	for _, c := range []struct {
		src  string
		cell int
	}{{"| a |\n|---|", 1}, {"| a |\n|---|", -1}, {"text", 0}, {"", 0}} {
		if _, err := ConvertEdit(c.src, c.src, "x", &c.cell); !errors.Is(err, ErrUnconvertible) {
			t.Errorf("cell %d of %q: %v", c.cell, c.src, err)
		}
	}
}

func TestConvertEditCellLineEndings(t *testing.T) {
	last := 1
	got, err := ConvertEdit("| a |\r\n|---|\r\n| 1 |\r\n", "| a |\r\n|---|\r\n| 1 |", "2", &last)
	if want := "| a |\r\n|---|\r\n| 2 |"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

func TestConvertEditLineEndings(t *testing.T) {
	doc := "a [r]\r\nb\r\n\r\nc\r\n\r\n[r]: u\r\n"
	for _, c := range [][3]string{
		{"a [r]\r\nb", `<p>a <a href="u">r</a> b</p>`, "a [r]\r\nb"},
		{"a [r]\r\nb", `<p>a <a href="u">r</a> b</p><p>new</p>`, "a [r]\r\nb\r\n\r\nnew"},
		{"c", `<p>c</p><p>d</p>`, "c\r\n\r\nd"},
		{"c", ``, ""},
		{"1)\r\nb", "<p>1)\nb</p>", "1)\r\nb"}, // text for goldmark, but a list with "\n"
	} {
		if got, err := ConvertEdit(doc, c[0], c[1], nil); err != nil || got != c[2] {
			t.Errorf("%s gives %q, %v; want %q", c[1], got, err, c[2])
		}
	}
}
``````

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/review -run 'ConvertEdit'`
Expected: FAIL, `undefined: ConvertEdit`

- [ ] **Step 3: Write the code**

Create `internal/review/editcell.go`:

``````go
package review

import (
	"slices"
	"strings"

	extast "github.com/yuin/goldmark/extension/ast"
	"golang.org/x/net/html"
)

// convertCell is convertBlock for one cell of a table.
func (c converter) convertCell(raw, page string, cell int) (string, error) {
	src := unixLines(raw)
	doc := c.parse([]byte(src))
	table, ok := doc.FirstChild().(*extast.Table)
	if !ok || table.NextSibling() != nil {
		return "", unconvertible("the block is not a table")
	}
	cols := len(table.Alignments)
	if cell < 0 || cols == 0 || cell/cols >= table.ChildCount() {
		return "", unconvertible("the table has no such cell")
	}
	row := table.FirstChild()
	for i := 0; i < cell/cols; i++ {
		row = row.NextSibling()
	}
	r := &sourceReader{conv: c, src: []byte(src), recent: map[*box]*box{}}
	var cells []*leaf
	for n := row.FirstChild(); n != nil; n = n.NextSibling() {
		l := &leaf{kind: leafText, from: -1}
		if n.Lines().Len() > 0 {
			r.lines(l, n)
		}
		l.textFrom, l.textTo = l.from, l.to
		r.text(l, n)
		cells = append(cells, l)
	}
	leaves, err := readPage(page)
	if err != nil {
		return "", err
	}
	old, edited := cells[cell%cols], oneLeaf(leaves)
	if old.content() == edited.content() {
		return raw, nil
	}
	want, err := c.cells(raw)
	if err != nil || cell >= len(want) {
		return "", unconvertible("the table cannot be read")
	}
	want[cell] = edited.content()

	if old.from >= 0 {
		checkSource(src, old)
	}
	w := writer{src: src, old: []*leaf{old}, new: []*leaf{edited}, from: match([]*leaf{old}, []*leaf{edited}), cell: true}
	line := r.lineStart(r.pos(row))
	end := r.lineEnd(r.pos(row))
	return w.first(func() (string, bool) { return w.inline(edited) }, func(s string) (string, bool) {
		var tries []string
		if len(old.units) > 0 && s != "" {
			tries = append(tries, src[:old.from]+s+src[old.to:])
		}
		// An empty cell has no place of its own: write the row again around it.
		all := make([]string, cols)
		for i, l := range cells {
			if l.from >= 0 {
				all[i] = cut(src, l.from, l.to)
			}
		}
		all[cell%cols] = s
		tries = append(tries, src[:line]+"| "+strings.Join(all, " | ")+" |"+src[end:])
		for _, t := range tries {
			t = c.endings(t)
			if got, err := c.cells(t); err == nil && slices.Equal(got, want) {
				return t, true
			}
		}
		return "", false
	})
}

// cells is the content of every cell of the only block of src, a table.
func (c converter) cells(src string) ([]string, error) {
	h, err := c.render(src)
	if err != nil {
		return nil, err
	}
	nodes, err := html.ParseFragment(strings.NewReader(h), nil)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range nodes {
		for _, t := range tableCells(n) {
			out = append(out, cellLeaf(t).content())
		}
	}
	return out, nil
}
``````

Append to `internal/review/editconvert.go`:

``````go
// ConvertEdit turns edited HTML back into the markdown of one block. blockMarkdown is the block
// as it stands, earlier edits included, and html all of the block's HTML, or with cell set the
// HTML of that table cell. Cells count from 0, row by row, the header first. What did not change
// keeps its exact source. The result is "" when nothing is left of the block.
//
// The markdown is returned only if it renders to the text and formatting of html. Otherwise the
// error wraps ErrUnconvertible.
func ConvertEdit(doc, blockMarkdown, html string, cell *int) (string, error) {
	c := newConverter(doc, nil)
	c.crlf = lineEnding(blockMarkdown+doc) == "\r\n"
	if cell != nil {
		return c.convertCell(blockMarkdown, html, *cell)
	}
	return c.convertBlock(blockMarkdown, html)
}
``````

- [ ] **Step 4: Run the package's tests**

Run: `gofmt -l internal/review; go vet ./internal/review && go test ./internal/review`
Expected: no files listed, then `ok  	claudio/internal/review`

- [ ] **Step 5: Commit**

```bash
git add internal/review/editcell.go internal/review/editconvert.go internal/review/editcell_test.go
git commit -m "feat(review): ConvertEdit, with table cells"
```

---

### Task 7: Apply edits to the document

**Files:**
- Create: `internal/review/editapply.go`
- Test: `internal/review/editapply_test.go`

**Produces:** `ApplyEdits(content string, edits []Edit) (string, error)`.

Edits are spliced in by line. If the result does not render like the page (a new empty bullet right under a paragraph makes it a title, for example), blank lines go around the edited blocks. One difference is accepted: deleting the only paragraph between two lists joins them, because markdown has no other way to write it.

- [ ] **Step 1: Write the failing test**

Create `internal/review/editapply_test.go`:

``````go
package review

import "testing"

func TestApplyEdits(t *testing.T) {
	for _, c := range []struct {
		name, content string
		edits         []Edit
		want          string
	}{
		{"none", "a\n", nil, "a\n"},
		{"replace", "a\n\nb\n\nc\n", []Edit{{3, 3, "b", "x\n\ny"}}, "a\n\nx\n\ny\n\nc\n"},
		{"several, out of order", "a\n\nb\n\nc\n", []Edit{{5, 5, "c", "z"}, {1, 1, "a", "x"}}, "x\n\nb\n\nz\n"},
		{"delete", "a\n\nb\n\nc\n", []Edit{{3, 3, "b", ""}}, "a\n\nc\n"},
		{"delete first", "a\n\nb\n", []Edit{{1, 1, "a", ""}}, "b\n"},
		{"delete last", "a\n\nb\n", []Edit{{3, 3, "b", ""}}, "a\n"},
		{"delete all", "a\n", []Edit{{1, 1, "a", ""}}, ""},
		{"delete neighbors", "a\n\nb\n\nc\n\nd\n", []Edit{{3, 3, "b", ""}, {5, 5, "c", ""}}, "a\n\nd\n"},
		{"delete between lines", "a\n# T\nb\n", []Edit{{2, 2, "# T", ""}}, "a\n\nb\n"},
		{"no final newline", "a\n\nb", []Edit{{3, 3, "b", "c"}}, "a\n\nc"},
		{"windows lines", "a\r\nb\r\n\r\nc\r\n", []Edit{{1, 2, "a\r\nb", "x\r\n\r\ny"}}, "x\r\n\r\ny\r\n\r\nc\r\n"},
		{"stays tight", "# T\na\n- l\n", []Edit{{2, 2, "a", "b"}}, "# T\nb\n- l\n"},
		{"would run into the text before", "a\n- b\n", []Edit{{2, 2, "- b", "-\n- b"}}, "a\n\n-\n- b\n"},
		{"link definition stays", "[r]\n\n[r]: u\n", []Edit{{1, 1, "[r]", "x [r]"}}, "x [r]\n\n[r]: u\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ApplyEdits(c.content, c.edits)
			if err != nil || got != c.want {
				t.Errorf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

func TestApplyEditsRefuses(t *testing.T) {
	for name, edits := range map[string][]Edit{
		"other text":   {{1, 1, "x", "y"}},
		"past the end": {{4, 4, "", "y"}},
		"no lines":     {{0, 0, "", "y"}},
		"overlap":      {{1, 3, "a\n\nb", "x"}, {3, 3, "b", "y"}},
		"twice":        {{1, 1, "a", "x"}, {1, 1, "a", "x"}},
	} {
		if got, err := ApplyEdits("a\n\nb\n", edits); err == nil || got != "" {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
}
``````

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/review -run 'ApplyEdits'`
Expected: FAIL, `undefined: ApplyEdits`

- [ ] **Step 3: Write the code**

Create `internal/review/editapply.go`:

``````go
package review

import (
	"fmt"
	"sort"
	"strings"
)

// ApplyEdits returns content with the edits made. It fails when an edit does not match the
// content or two edits overlap. Everything outside the edited blocks stays as it is, except that
// a blank line is added beside an edited block when the text would otherwise run into it, and
// that a deleted block takes the blank lines after it along.
func ApplyEdits(content string, edits []Edit) (string, error) {
	if len(edits) == 0 {
		return content, nil
	}
	es := append([]Edit(nil), edits...)
	sort.Slice(es, func(i, j int) bool { return es[i].LineStart < es[j].LineStart })
	text := func(s string) string { return strings.TrimRight(s, "\r\n") }
	prev := 0
	for _, e := range es {
		if e.LineStart <= prev {
			return "", fmt.Errorf("edits overlap at line %d", e.LineStart)
		}
		if got := BlockSource(content, Block{LineStart: e.LineStart, LineEnd: e.LineEnd}); got == "" || text(got) != text(e.Quote) {
			return "", fmt.Errorf("lines %d-%d are not the edited text", e.LineStart, e.LineEnd)
		}
		prev = e.LineEnd
	}
	out := splice(content, es, false)
	if want, err := editedHTML(content, es); err != nil {
		return "", err
	} else if got, err := Render(out); err != nil {
		return "", err
	} else if joinHTML(got) != want {
		out = splice(content, es, true)
	}
	return out, nil
}

// splice makes the edits. With apart set, every edited block gets blank lines around it.
func splice(content string, es []Edit, apart bool) string {
	ix := newLineIndex([]byte(content))
	nl := lineEnding(content)
	var b strings.Builder
	blankBefore := func() bool {
		s := strings.TrimRight(b.String(), " \t\r")
		return s == "" || strings.HasSuffix(s, "\n\n") || strings.HasSuffix(s, "\n\r\n")
	}
	next := 1
	copyTo := func(line int) { // up to, not including, line
		for ; next < line; next++ {
			b.Write(ix.text(next))
		}
	}
	for _, e := range es {
		copyTo(e.LineStart)
		next = e.LineEnd + 1
		body := strings.TrimRight(e.Body, "\r\n")
		if strings.TrimSpace(body) == "" {
			if blankBefore() || next > ix.count {
				for next <= ix.count && ix.blank(next) {
					next++
				}
				if next > ix.count { // the last block: no blank lines at the end either
					rest := strings.TrimRight(b.String(), " \t\r\n")
					b.Reset()
					if b.WriteString(rest); rest != "" && strings.HasSuffix(content, "\n") {
						b.WriteString(nl)
					}
				}
			} else if !ix.blank(next) {
				b.WriteString(nl)
			}
			continue
		}
		if apart && !blankBefore() {
			b.WriteString(nl)
		}
		b.WriteString(body)
		if next <= ix.count || strings.HasSuffix(content, "\n") {
			b.WriteString(nl)
		}
		if apart && next <= ix.count && !ix.blank(next) {
			b.WriteString(nl)
		}
	}
	copyTo(ix.count + 1)
	return b.String()
}

// editedHTML is what the page shows of content with the edits made.
func editedHTML(content string, es []Edit) (string, error) {
	blocks, err := Render(content)
	if err != nil {
		return "", err
	}
	c := newConverter(content, nil)
	for i, b := range blocks {
		for _, e := range es {
			if e.LineStart <= b.LineStart && b.LineStart <= e.LineEnd {
				blocks[i].HTML = ""
				if b.LineStart == e.LineStart {
					if blocks[i].HTML, err = c.render(e.Body); err != nil {
						return "", err
					}
				}
			}
		}
	}
	return joinHTML(blocks), nil
}
``````

- [ ] **Step 4: Run the package's tests**

Run: `gofmt -l internal/review; go vet ./internal/review && go test ./internal/review`
Expected: no files listed, then `ok  	claudio/internal/review`

- [ ] **Step 5: Commit**

```bash
git add internal/review/editapply.go internal/review/editapply_test.go
git commit -m "feat(review): apply edits to a document"
```

---

### Task 8: Real browser HTML, this repo's documents, and a fuzz test

**Files:**
- Test: `internal/review/editbrowser_test.go`

**Produces:** nothing for other tasks.

These tests should pass at once: they check the finished conversion against input nobody made up. If one fails, fix the code from the task it points at, not the test.

- [ ] **Step 1: Write the tests**

Create `internal/review/editbrowser_test.go`:

``````go
package review

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The HTML is what Chromium 152 and WebKitGTK 2.52 (Safari's engine) left in a contenteditable
// element after insertText, insertParagraph, delete and bold commands. Where one row stands for
// both, they gave the same.
func TestConvertBrowserHTML(t *testing.T) {
	for _, c := range []struct{ name, src, html, want string }{
		{"type", "The upload\nretries *two* times.", "<p>The upload\nretries <em>two</em> times in a row .</p>", "The upload\nretries *two* times in a row ."},
		{"type at end", "One two.", `<p>One two. Three.&nbsp;</p>`, "One two. Three."},
		{"enter", "one two\nthree **four five** six", "<p>one two\nthree <strong>four&nbsp;</strong><div><strong>five</strong> six</div></p>", "one two\nthree **four**\n\n**five** six"},
		{"enter twice", "one two", `<p>one&nbsp;<div><br></div><div>new two</div></p>`, "one\n\nnew two"},
		{"bullet enter", "- one two\n- three", "<ul>\n<li>one&nbsp;</li><li>two</li>\n<li>three</li>\n</ul>", "- one\n- two\n- three"},
		{"bullet end", "- one\n- two", "<ul>\n<li>one</li>\n<li>two</li><li>three</li>\n</ul>", "- one\n- two\n- three"},
		{"bullet join", "- one\n- two\n- three", "<ul>\n<li>onetwo</li>\n<li>three</li>\n</ul>", "- onetwo\n- three"},
		{"bullet out", "- one\n- two", "<ul>\n<li>one</li>\n<li>two</li><li><br></li><li>after</li>\n</ul>", "- one\n- two\n-\n- after"},
		{"nested enter", "* a\n  * b c\n* d", "<ul>\n<li>a\n<ul>\n<li>b c</li><li>e</li>\n</ul>\n</li>\n<li>d</li>\n</ul>", "* a\n  * b c\n  * e\n* d"},
		{"nested join in Chrome", "* a\n  * b c\n* d", "<ul>\n<li>ab c</li>\n<li>d</li>\n</ul>", "* ab c\n* d"},
		{"nested join in Safari", "* a\n  * b c\n* d", "<ul>\n<li>ab c\n</li>\n<li>d</li>\n</ul>", "* ab c\n* d"},
		{"loose enter in Chrome", "1. one\n\n2. two", "<ol>\n<li>\n<p>one</p>\n</li><li><p>new</p></li>\n<li>\n<p>two</p>\n</li>\n</ol>", "1. one\n\n2. new\n\n3. two"},
		{"loose enter in Safari", "1. one\n\n2. two", "<ol>\n<li>\n<p>one</p><p>new</p>\n</li>\n<li>\n<p>two</p>\n</li>\n</ol>", "1. one\n\n   new\n\n2. two"},
		{"task enter", "- [ ] one\n- [x] two", "<ul>\n<li><input disabled=\"\" type=\"checkbox\"> one</li><li>new</li>\n<li><input checked=\"\" disabled=\"\" type=\"checkbox\"> two</li>\n</ul>", "- [ ] one\n- new\n- [x] two"},
		{"quote enter", "> one two\n>\n> three", "<blockquote>\n<p>one&nbsp;</p><p>two</p>\n<p>three</p>\n</blockquote>", "> one\n>\n> two\n>\n> three"},
		{"quote join", "> one `x`\n>\n> three **b**", "<blockquote>\n<p>one <code>x</code>three <strong>b</strong></p>\n</blockquote>", "> one `x`three **b**"},
		{"code enter in Chrome", "```go\na()\nb()\n```", "<pre><code class=\"language-go\">a()<br>  c()\nb()\n</code></pre>", "```go\na()\n  c()\nb()\n```"},
		{"code enter in Safari", "```go\na()\nb()\n```", "<pre><code class=\"language-go\">a()</code><div><code class=\"language-go\">  c()\nb()\n</code></div></pre>", "```go\na()\n  c()\nb()\n```"},
		{"code end in Chrome", "```\na()\nb()\n```", "<pre><code>a()\nb()<br>c()</code></pre>", "```\na()\nb()\nc()\n```"},
		{"code end in Safari", "```\na()\nb()\n```", "<pre><code>a()\nb()\n</code><div><code>c()</code></div></pre>", "```\na()\nb()\nc()\n```"},
		{"link", "see [docs](http://x.y) now", `<p>see <a href="http://x.y">docs</a>&nbsp;page now</p>`, "see [docs](http://x.y) page now"},
		{"bold", "one two three", `<p>one <b>two</b> three</p>`, "one **two** three"},
		{"unbold", "a **b c** d", `<p>a <strong>b </strong>c d</p>`, "a **b** c d"},
		{"delete across", "a **bold** and *it* z", `<p>a <strong>bo</strong>nd <em>it</em> z</p>`, "a **bo**nd *it* z"},
		{"title", "## Old title", `<h2>Old title &amp; &lt;b&gt;</h2>`, "## Old title & \\<b>"},
		{"clear", "one two", `<p><br></p>`, ""},
		{"clear list", "- one\n- two", "<ul>\n<li><br></li>\n</ul>", ""},
		{"comment", "a noted word", `<p>a <mark class="hl" data-aid="3">noted new wo</mark>rd</p>`, "a noted new word"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ConvertEdit(c.src, c.src, c.html, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

// asShown is a block's HTML with what the page adds to it: highlights and copy buttons.
func asShown(html string) string {
	html = strings.ReplaceAll(html, "</a>", `</a><button class="copy-btn copy-link"><svg><path d="M9 9"></path></svg></button>`)
	html = strings.ReplaceAll(html, "<pre>", `<div class="code-box"><pre>`)
	html = strings.ReplaceAll(html, "</pre>", `</pre><button class="copy-btn copy-code"></button></div>`)
	html = strings.Replace(html, "<p>", `<p><mark class="hl hl-comment" data-aid="1"></mark>`, 1)
	return html
}

// Every block of this repo's own documents: unedited it gives back its source, and a word typed
// at its end changes nothing else.
func TestConvertRepoDocuments(t *testing.T) {
	files, err := filepath.Glob("../../docs/superpowers/specs/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no documents: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc := string(raw)
		blocks, err := Render(doc)
		if err != nil {
			t.Fatal(err)
		}
		c := newConverter(doc, nil)
		for _, b := range blocks {
			src := BlockSource(doc, b)
			if got, err := c.convertBlock(src, asShown(b.HTML)); err != nil || got != src {
				t.Errorf("%s:%d unedited: %v\ngot:\n%s\nwant:\n%s", f, b.LineStart, err, got, src)
			}
			if !strings.HasSuffix(b.HTML, "</p>") {
				continue
			}
			got, err := c.convertBlock(src, strings.TrimSuffix(b.HTML, "</p>")+" word</p>")
			if err != nil || got != src+" word" {
				t.Errorf("%s:%d with a word: %v\ngot:\n%s\nwant:\n%s word", f, b.LineStart, err, got, src)
			}
		}
	}
}

// FuzzConvertEdit: an unedited block gives back its exact source, and any other HTML either
// converts or is refused; edits that converted can be applied.
func FuzzConvertEdit(f *testing.F) {
	f.Add(sampleDoc, uint16(3), "new *w*")
	f.Add(editDoc, uint16(40), "x")
	f.Add("***a** b* _c_ ~~d~~\n\n- a\n  -\n- [ ] b\n", uint16(12), "`")
	f.Add("a\r\nb\r\n\r\n1) c\r\n", uint16(5), "</p><p>1. ")
	f.Add("a c\r\r\n\r\n1)\r\nb\n", uint16(13), "<p>1") // these two were found by this test
	f.Add("***0*-0* _0_ ~~0~~\n\n* \n\t -\n-[]0 \n  ", uint16(72), "O")
	f.Fuzz(func(t *testing.T, doc string, at uint16, typed string) {
		if len(doc) > 2000 || len(typed) > 200 {
			return
		}
		blocks, err := Render(doc)
		if err != nil {
			t.Skip()
		}
		var edits []Edit
		for _, b := range blocks {
			src := BlockSource(doc, b)
			shown, err := RenderEditedBlock(doc, b.ID, src, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := ConvertEdit(doc, src, asShown(shown.HTML), nil); err != nil || got != src {
				t.Fatalf("unedited: %v\ngot %q\nwant %q", err, got, src)
			}
			i := min(int(at), len(shown.HTML))
			got, err := ConvertEdit(doc, src, shown.HTML[:i]+typed+shown.HTML[i:], nil)
			if err != nil && !errors.Is(err, ErrUnconvertible) {
				t.Fatal(err)
			}
			if err == nil && src != "" {
				edits = append(edits, Edit{LineStart: b.LineStart, LineEnd: b.LineEnd, Quote: src, Body: got})
			}
			first := 0
			if _, err := ConvertEdit(doc, src, typed, &first); err != nil && !errors.Is(err, ErrUnconvertible) {
				t.Fatal(err)
			}
		}
		if _, err := ApplyEdits(doc, edits); err != nil {
			t.Fatalf("%v\n%q\n%+v", err, doc, edits)
		}
	})
}
``````

- [ ] **Step 2: Run them**

Run: `go vet ./internal/review && go test ./internal/review`
Expected: `ok  	claudio/internal/review`

- [ ] **Step 3: Fuzz**

Run: `go test ./internal/review -run xxx -fuzz FuzzConvertEdit -fuzztime 45s -fuzzminimizetime 1x`
Expected: `PASS`. On a failure Go saves the input under `internal/review/testdata/fuzz`; fix the cause, add the input as an `f.Add` line and delete the saved file.

- [ ] **Step 4: Commit**

```bash
git add internal/review/editbrowser_test.go
git commit -m "test(review): convert HTML from Chrome and Safari, and fuzz it"
```

---

### Task 9: Edits in the feedback

**Files:**
- Modify: `internal/review/feedback.go`
- Test: `internal/review/feedback_test.go`

**Produces:** `KindEdit = "edit"`; `Feedback` accepts annotations of that kind.

An edit is listed in document order with the comments, with its text before and after in fences. The words say who made the change, not that the agent should make it: plan 3's prompt says what to do with it.

- [ ] **Step 1: Write the failing test**

Apply to `internal/review/feedback_test.go`:

``````diff
diff --git a/internal/review/feedback_test.go b/internal/review/feedback_test.go
index c63c433..614aeb8 100644
--- a/internal/review/feedback_test.go
+++ b/internal/review/feedback_test.go
@@ -105,3 +105,37 @@ func TestFenceFor(t *testing.T) {
 		}
 	}
 }
+
+func TestFeedbackEdits(t *testing.T) {
+	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Annotations: []Annotation{
+		{Kind: "edit", StartBlock: "b4", EndBlock: "b4", StartOffset: -1, EndOffset: -1, Quote: "Gone.", LineStart: 9, LineEnd: 9},
+		{Kind: "comment", StartBlock: "b2", EndBlock: "b2", StartOffset: 0, Quote: "It", Body: "Why?", LineStart: 3, LineEnd: 4},
+		{Kind: "edit", StartBlock: "b2", EndBlock: "b2", StartOffset: -1, EndOffset: -1, Quote: "    It `is`\n    old.", Body: "    It is\n    new.", LineStart: 3, LineEnd: 4},
+	}})
+	want := lines(
+		"# Document Feedback — version 1, changes requested",
+		"",
+		"## 1. The reviewer rewrote this (lines 3-4)",
+		"Before:",
+		"```",
+		"    It `is`",
+		"    old.",
+		"```",
+		"After:",
+		"```",
+		"    It is",
+		"    new.",
+		"```",
+		"",
+		`## 2. Feedback on: "It" (lines 3-4)`,
+		"> Why?",
+		"",
+		"## 3. The reviewer deleted this (line 9)",
+		"```",
+		"Gone.",
+		"```",
+	)
+	if got != want {
+		t.Errorf("got:\n%s\nwant:\n%s", got, want)
+	}
+}
``````

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/review -run 'Feedback'`
Expected: FAIL, the edits come out as "Feedback on"

- [ ] **Step 3: Write the code**

Apply to `internal/review/feedback.go`:

``````diff
diff --git a/internal/review/feedback.go b/internal/review/feedback.go
index b28f384..0be2bf4 100644
--- a/internal/review/feedback.go
+++ b/internal/review/feedback.go
@@ -9,12 +9,13 @@ import (
 const (
 	KindComment  = "comment"
 	KindDeletion = "deletion"
+	KindEdit     = "edit" // Quote is a block's markdown, Body its new one; "" deletes the block
 )
 
 // Annotation is the part of a stored annotation Feedback needs. P3 copies model.ReviewAnnotation
 // into it; keeping the type here keeps this package free of the model and store packages.
 type Annotation struct {
-	Kind                   string // KindComment | KindDeletion
+	Kind                   string // KindComment | KindDeletion | KindEdit
 	StartBlock, EndBlock   string // "b4"
 	StartOffset, EndOffset int
 	Quote, Body            string
@@ -41,7 +42,7 @@ var decisionLabels = map[string]string{
 // Feedback is the markdown handed to the agent: the general note, the answers to the
 // document's questions (every option, the picked ones checked), then every annotation in
 // document order. Deletions say "Remove this" with the quote in a fence; comments say
-// "Feedback on" with the comment as a block quote.
+// "Feedback on" with the comment as a block quote; edits show the text before and after.
 func Feedback(in FeedbackInput) string {
 	label, ok := decisionLabels[in.Decision]
 	if !ok {
@@ -76,6 +77,10 @@ func Feedback(in FeedbackInput) string {
 	for i, a := range anns {
 		ref := lineRef(a.LineStart, a.LineEnd)
 		body := strings.TrimSpace(a.Body)
+		if a.Kind == KindEdit {
+			writeEdit(&sb, i+1, ref, a)
+			continue
+		}
 		if a.Kind == KindDeletion {
 			fmt.Fprintf(&sb, "\n## %d. Remove this (%s)\n", i+1, ref)
 			fence := fenceFor(a.Quote)
@@ -95,6 +100,24 @@ func Feedback(in FeedbackInput) string {
 	return sb.String()
 }
 
+// writeEdit reports a change the reviewer made themselves. The text is exact: it is not trimmed.
+func writeEdit(sb *strings.Builder, n int, ref string, a Annotation) {
+	fenced := func(s string) {
+		s = strings.TrimRight(unixLines(s), "\n")
+		fence := fenceFor(s)
+		fmt.Fprintf(sb, "%s\n%s\n%s\n", fence, s, fence)
+	}
+	if strings.TrimSpace(a.Body) == "" {
+		fmt.Fprintf(sb, "\n## %d. The reviewer deleted this (%s)\n", n, ref)
+		fenced(a.Quote)
+		return
+	}
+	fmt.Fprintf(sb, "\n## %d. The reviewer rewrote this (%s)\nBefore:\n", n, ref)
+	fenced(a.Quote)
+	sb.WriteString("After:\n")
+	fenced(a.Body)
+}
+
 func lineRef(start, end int) string {
 	if end <= start {
 		return fmt.Sprintf("line %d", start)
``````

- [ ] **Step 4: Run the package's tests**

Run: `gofmt -l internal/review; go vet ./internal/review && go test ./internal/review`
Expected: no files listed, then `ok  	claudio/internal/review`

Then the whole repo, because Task 2 touched `Render`: `go build ./... && go test ./internal/... ./cmd/...`
Expected: every package `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/review/feedback.go internal/review/feedback_test.go
git commit -m "feat(review): list the reviewer's edits in the feedback"
```
