package review

import (
	"slices"
	"testing"
)

func TestLinks(t *testing.T) {
	src := "# T\n\nSee [a](x/a.md) and [b][ref].\n\n| P |\n|---|\n| [c](../c.md#top) |\n\n`[no](code.md)`\n\n```\n[no](fence.md)\n```\n\n[ref]: b.md\n"
	if got, want := Links(src), []string{"x/a.md", "b.md", "../c.md#top"}; !slices.Equal(got, want) {
		t.Fatalf("Links = %q, want %q", got, want)
	}
}
