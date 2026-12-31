package review

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Deleting all the text of a block keeps its link definitions, exactly as written.
func TestDeletedBlockKeepsItsDefinitions(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"escaped quote", `[r]: http://u "a\"b'c"` + "\n\ntext", `[r]: http://u "a\"b'c"`},
		{"escape in the address", `[r]: http://u/a\_b` + "\n\ntext", `[r]: http://u/a\_b`},
		{"entity", "[r]: /u?a&amp;b '&quot;'\n\ntext", "[r]: /u?a&amp;b '&quot;'"},
		{"lines", "[r]: http://u\n'two\nlines'\n\ntext", "[r]: http://u\n'two\nlines'"},
		{"in a quote", "> [r]: <a b>\n> \"t\n> u\"\n>\n> text", "[r]: <a b>\n\"t\nu\""},
		{"in a list", "- [r]:\n  /u\n  (t)\n\n  text", "[r]:\n/u\n(t)"},
		{"twice", "[r]: /1\n[R]: /2\n[s]: /3\n\ntext", "[r]: /1\n[s]: /3"},
	} {
		conv := newConverter(c.src, nil)
		got, err := conv.convertBlock(c.src, "")
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v, want %q", c.name, got, err, c.want)
			continue
		}
		if h, err := conv.render(got); err != nil || h != "" {
			t.Errorf("%s: %q shows %q, %v", c.name, got, h, err)
		}
	}
}

func TestConvertBlockKeepsLinkTitles(t *testing.T) {
	for _, c := range []struct{ name, src, old, new, link string }{
		{"written from scratch", `see [t](u "Title") and me@x.co**bold**`, "<strong>", ".<strong>", `[t](u "Title")`},
		{"typed inside the bold", `see [t](u "Title") and me@x.co**bold**`, "<strong>", "<strong>.", `[t](u "Title")`},
		{"other text retyped", `see [tt](u "Title") and me@x.co**bold**`, ">tt<", ">new<", `[new](u "Title")`},
		{"typed at the start of it", `see [t](u "Title") and me@x.co**bold**`, ">t</a>", ">at</a>.", `[at](u "Title")`},
		{"by reference", "see [t][r] and me@x.co**bold**\n\n[r]: u 'Title'", "<strong>", ".<strong>", `[t][r]`},
		{"over lines of a quote", "> see [t](u\n> \"Title\") and me@x.co**bold**", "<strong>", ".<strong>", "[t](u\n> \"Title\")"},
	} {
		got, err := convertBlock(t, c.src, c.old, c.new)
		if err != nil || !strings.Contains(got, c.link) {
			t.Errorf("%s: got %q, %v, want it to hold %q", c.name, got, err, c.link)
		}
	}
}

// A block of 64 KiB, the most an edit may hold, must not take quadratic time.
func TestConvertBlockLongParagraph(t *testing.T) {
	for name, line := range map[string]string{"words": "a\n", "dashes": "-a\n", "numbers": "1a\n"} {
		src := strings.Repeat(line, 64*1024/len(line)) + "end"
		start := time.Now()
		got, err := convertBlock(t, src, "end", "fin")
		took := time.Since(start)
		t.Logf("%s: %v", name, took)
		if err != nil || got != strings.TrimSuffix(src, "end")+"fin" {
			t.Errorf("%s: wrong result, %v", name, err)
		}
		if took > 5*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
}

func TestConvertBlockRefusalTime(t *testing.T) {
	for name, line := range map[string]string{"words": "a\n", "dashes": "-a\n"} {
		src := strings.Repeat(line, 16*1024/len(line)) + "end"
		start := time.Now()
		_, err := convertBlock(t, src, "</p>", `<a href="a b">x</a></p>`)
		took := time.Since(start)
		t.Logf("%s: %v", name, took)
		if !errors.Is(err, ErrUnconvertible) {
			t.Errorf("%s: %v", name, err)
		}
		if took > 5*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
}

// A link whose text is all new gets the title of the links to its address only if they agree.
func TestConvertBlockBorrowsNoTitle(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`[a](u "A") and [b](u "B") x`, `[a](u "A") and [c](u) x`},
		{`[a](u "A") and [b](u) x`, `[a](u "A") and [c](u) x`},
		{`[a](u) and [b](u "B") x`, `[a](u) and [c](u) x`},
		{`[a](u "A") and [b](u "A") x`, `[a](u "A") and [c](u "A") x`},
	} {
		got, err := convertBlock(t, c.src, ">b<", ">c<")
		if err != nil || got != c.want {
			t.Errorf("%q: got %q, %v, want %q", c.src, got, err, c.want)
		}
	}
}

// A title has one line, so a link's end that was on two is written on one.
func TestConvertBlockLinkInATitle(t *testing.T) {
	for src, want := range map[string]string{
		"see [t](u\n\"Title\") x":     `## see [t](u "Title") x`,
		"see [t](u \"Title\"\n) x":    `## see [t](u "Title" ) x`,
		"> see [t](u\n> \"Title\") x": `> ## see [t](u "Title") x`,
		"see [t](u \"Ti\ntle\") x":    `## see [t](u) x`,
		"see [t][a\nb] x\n\n[a b]: u": "## see [t][a b] x\n\n[a b]: u",
	} {
		conv := newConverter(src, nil)
		page, err := conv.render(src)
		if err != nil {
			t.Fatal(err)
		}
		got, err := conv.convertBlock(src, strings.NewReplacer("<p>", "<h2>", "</p>", "</h2>").Replace(page))
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", src, got, err, want)
		}
	}
}

// A title underlined with "=" may span lines, and keeps them when something else in it changes.
func TestConvertBlockLinkInALongTitle(t *testing.T) {
	for _, title := range []string{"__a__ [t](u\n\"T\") x\n===", "__a__ [t](u \"T\nU\") x\n==="} {
		got, err := convertBlock(t, title, " x<", " y<")
		if want := strings.Replace(title, " x\n", " y\n", 1); err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", title, got, err, want)
		}
	}
}

// Formatting that changes all along one code span opens that span again each time, which must
// not read all of it each time.
func TestConvertAlternatingCodeTime(t *testing.T) {
	run := strings.Repeat("<b>a</b>c", 128*1024/9)
	const block = "hello world [t](u) and `c`"
	const table = "| h |\n|---|\n| " + block + " |"
	cell := 1
	for name, c := range map[string]struct {
		src, html string
		cell      *int
	}{
		"paragraph": {block, "<p><code>" + run + "</code></p>", nil},
		"cell":      {table, "<code>" + run + "</code>", &cell},
	} {
		start := time.Now()
		got, err := ConvertEdit(c.src, c.src, c.html, c.cell)
		took := time.Since(start)
		t.Logf("%s: %v", name, took)
		if err != nil || !strings.Contains(got, "**`a`**`c`") {
			t.Errorf("%s: wrong result, %v", name, err)
		}
		if took > 5*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
}
