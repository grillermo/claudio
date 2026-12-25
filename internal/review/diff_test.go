package review

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func ops(hs []Hunk) []string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Op+":"+strings.Join(h.Lines, ","))
	}
	return out
}

func TestDiffIdentical(t *testing.T) {
	got := ops(Diff("a\nb\n", "a\nb\n"))
	if want := []string{"equal:a,b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDiffEmptyIsNotNil(t *testing.T) {
	if got := Diff("", ""); got == nil || len(got) != 0 {
		t.Errorf("Diff of two empty texts = %#v, want empty non-nil slice", got)
	}
}

func TestDiffInsertKeepsLineNumbers(t *testing.T) {
	hs := Diff("a\nb\nc\n", "a\nx\nb\nc\n")
	if want := []string{"equal:a", "add:x", "equal:b,c"}; !reflect.DeepEqual(ops(hs), want) {
		t.Fatalf("got %v, want %v", ops(hs), want)
	}
	if hs[1].OldStart != 2 || hs[1].NewStart != 2 {
		t.Errorf("add starts at old %d new %d, want 2 2", hs[1].OldStart, hs[1].NewStart)
	}
	if hs[2].OldStart != 2 || hs[2].NewStart != 3 {
		t.Errorf("tail starts at old %d new %d, want 2 3", hs[2].OldStart, hs[2].NewStart)
	}
}

func TestDiffReplace(t *testing.T) {
	got := ops(Diff("a\nb\nc", "a\nB\nc"))
	if want := []string{"equal:a", "del:b", "add:B", "equal:c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDiffHugeChangeFallsBackToReplaceAll(t *testing.T) {
	var a, b []string
	for i := 0; i < 1500; i++ {
		a = append(a, fmt.Sprintf("old %d", i))
		b = append(b, fmt.Sprintf("new %d", i))
	}
	hs := Diff(strings.Join(a, "\n"), strings.Join(b, "\n"))
	if len(hs) != 2 || hs[0].Op != OpDel || hs[1].Op != OpAdd || len(hs[0].Lines) != 1500 || len(hs[1].Lines) != 1500 {
		t.Errorf("want one del hunk and one add hunk of 1500 lines, got %d hunks", len(hs))
	}
}

func TestSummarize(t *testing.T) {
	s := Summarize("# T\n\n## A\nold\n\n## B\nkeep\n", "# T\n\n## A\nnew\n\n## B\nkeep\n")
	if s.Added != 1 || s.Removed != 1 || !reflect.DeepEqual(s.Headings, []string{"A"}) {
		t.Errorf("got %+v", s)
	}
	if got, want := s.String(), "+1 / -1 lines across 1 section"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestSummarizeStringForms(t *testing.T) {
	cases := map[string]DiffSummary{
		"no changes":                       {},
		"+3 / -0 lines":                    {Added: 3},
		"+18 / -7 lines across 3 sections": {Added: 18, Removed: 7, Headings: []string{"a", "b", "c"}},
	}
	for want, s := range cases {
		if got := s.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}

func TestSummarizeIgnoresHashLinesInsideFences(t *testing.T) {
	s := Summarize("## A\n```\n# c\n```\n", "## A\n```\n# d\n```\n")
	if !reflect.DeepEqual(s.Headings, []string{"A"}) {
		t.Errorf("headings = %v, want [A]", s.Headings)
	}
}

func TestSummarizeRemovedHeadingCountsUnderItself(t *testing.T) {
	s := Summarize("## A\nx\n## B\ny\n", "## A\nx\n")
	if s.Removed != 2 || !reflect.DeepEqual(s.Headings, []string{"B"}) {
		t.Errorf("got %+v, want 2 removed under B", s)
	}
}

func TestSummaryCountsImages(t *testing.T) {
	old := map[string]string{"a.png": "1", "b.png": "2", "c.png": "3"}
	if n := ChangedImages(old, map[string]string{"a.png": "1", "b.png": "9", "d.png": "4"}); n != 3 { // b changed, c gone, d new
		t.Fatalf("ChangedImages = %d, want 3", n)
	}
	if n := ChangedImages(old, old); n != 0 {
		t.Fatalf("same images = %d", n)
	}
	for want, s := range map[string]DiffSummary{
		"no changes":                      {},
		"1 image changed":                 {ImagesChanged: 1},
		"2 images changed":                {ImagesChanged: 2},
		"+3 / -1 lines, 2 images changed": {Added: 3, Removed: 1, ImagesChanged: 2},
		"+1 / -0 lines across 1 section, 1 image changed": {Added: 1, Headings: []string{"A"}, ImagesChanged: 1},
	} {
		if got := s.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}
