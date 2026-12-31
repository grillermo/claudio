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
