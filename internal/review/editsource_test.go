package review

import (
	"strings"
	"testing"
)

// The page merges what it does not put in an element of its own, and draws a comment for both
// ends of raw HTML that closes on a later line.
var mixedDocs = []string{
	"<!--\nx\n-->",
	"- <!-- x -->\n  text",
	"- text\n  <div>\n  x",
	"> <!-- a -->\n>\n> <!-- b -->",
	"- a\n\n  <!--\n  x\n  -->\n- zed",
	"> zed\n>\n> <!--\n> x\n> -->",
	"- <!-- x -->\n  text\n- zed",
	"- text\n  <!--\n  x\n  -->\n  **more**",
	"> <!-- a -->\n> ## t\n> <!-- b -->\n>\n> - c\n>\n> <!-- d -->",
	"- [x] ",
	"- [ ] \n- b",
	"> ```\n> a\n> ```",
}

func TestReadSourceMatchesThePage(t *testing.T) {
	for _, doc := range append([]string{editDoc}, mixedDocs...) {
		c := newConverter(doc, nil)
		blocks, err := Render(doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range blocks {
			src := BlockSource(doc, b)
			leaves := c.readSource(src)
			if got, want := describe(leaves), pageOf(t, b.HTML); got != want {
				t.Errorf("%q\nsource reads as\n%q\npage reads as\n%q", src, got, want)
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
}

// A block's markdown after an edit can hold several blocks, or a definition before them.
func TestReadSourceWhole(t *testing.T) {
	c := converter{md: newMarkdown(nil)}
	for _, src := range []string{
		"<!-- a -->\n\n<!-- b -->\n\n<!--\nx\n-->",
		"<!-- a -->\n\nb\n\n<!-- c -->",
		"[r]: /u\n    # x\ny\n---",
	} {
		leaves := c.readSource(src)
		want, err := c.page(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := describe(leaves); got != describe(want) {
			t.Errorf("%q\nsource reads as\n%q\npage reads as\n%q", src, got, describe(want))
		}
		for _, l := range leaves {
			for _, u := range l.units {
				if u.from < l.from || u.to > l.to || u.from > u.to {
					t.Errorf("%q at %d-%d, outside %d-%d in %q", u.text+u.obj, u.from, u.to, l.from, l.to, src)
				}
			}
		}
	}
}

func TestReadSourceKeepsCode(t *testing.T) {
	leaves := converter{md: newMarkdown(nil)}.readSource("> ```\n> a\n> ```")
	if len(leaves) != 1 || leaves[0].code != "a" {
		t.Errorf("got %+v", leaves)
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
