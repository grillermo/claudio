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

// The text of a leaf says which one it was, not where it starts: a deleted or new leaf beside an
// edited one must not take its place, or give it its own.
func TestMatchFollowsTheText(t *testing.T) {
	for _, c := range []struct {
		src, page string
		from      []int // for each edited leaf, the current one it continues, or -1
	}{
		{"alpha\n\nbeta", "<p>beta!</p>", []int{1}},
		{"- alpha\n- beta", "<ul><li>beta!</li></ul>", []int{1}},
		{"- alpha\n\n> beta", "<blockquote><p>beta!</p></blockquote>", []int{1}},
		{"- one two", "<ul><li>zzz</li><li>one two!</li></ul>", []int{-1, 0}},
		{"first\n\nsecond one", "<p>new</p><p>first!</p><p>second one</p>", []int{-1, 0, 1}},
		{"alpha", "<p>zzz</p>", []int{0}}, // no text left: the place decides
	} {
		old := converter{md: newMarkdown(nil)}.readSource(c.src)
		edited, err := readPage(c.page)
		if err != nil {
			t.Fatal(err)
		}
		match(old, edited)
		if len(edited) != len(c.from) {
			t.Fatalf("%s: %d leaves", c.page, len(edited))
		}
		for i, want := range c.from {
			got := -1
			for k, o := range old {
				if edited[i].src == o {
					got = k
				}
			}
			if got != want {
				t.Errorf("%q to %s: leaf %d continues %d, want %d", c.src, c.page, i, got, want)
			}
		}
	}
}
