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
