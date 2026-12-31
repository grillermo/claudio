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
			if _, err := ConvertEdit(doc, src, typed, &first); b.Kind == "table" && err != nil && !errors.Is(err, ErrUnconvertible) {
				t.Fatal(err)
			}
		}
		if _, err := ApplyEdits(doc, edits); err != nil {
			t.Fatalf("%v\n%q\n%+v", err, doc, edits)
		}
	})
}
