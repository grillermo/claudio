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
