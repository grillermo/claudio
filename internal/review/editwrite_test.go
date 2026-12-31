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
		"nesting too deep to read":   {"a", "a", strings.Repeat("<blockquote>", 600) + "a"},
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
