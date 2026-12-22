package review

import "testing"

func TestBlockNumber(t *testing.T) {
	for id, want := range map[string]int{"b0": 0, "b12": 12, "": -1, "x": -1, "b": -1, "b-1": -1, "b+3": -1, "b1x": -1} {
		if got := BlockNumber(id); got != want {
			t.Errorf("BlockNumber(%q) = %d, want %d", id, got, want)
		}
	}
}

func TestSectionRange(t *testing.T) {
	blocks, err := Render("## A\n\ntext\n\n### B\n\ntext\n\n## C\n")
	if err != nil {
		t.Fatal(err)
	}
	// b0 ## A, b1 text, b2 ### B, b3 text, b4 ## C
	cases := []struct {
		id         string
		start, end string
		ok         bool
	}{
		{"b0", "b0", "b3", true}, // up to the next heading of the same level
		{"b2", "b2", "b3", true}, // a ### ends at the next heading of any higher or equal level
		{"b4", "b4", "b4", true}, // last section is just its heading
		{"b1", "", "", false},    // not a heading
		{"b9", "", "", false},    // unknown
	}
	for _, c := range cases {
		s, e, ok := SectionRange(blocks, c.id)
		if s != c.start || e != c.end || ok != c.ok {
			t.Errorf("SectionRange(%s) = %q %q %v, want %q %q %v", c.id, s, e, ok, c.start, c.end, c.ok)
		}
	}
}

func TestSectionRangeRunsToEndOfDocument(t *testing.T) {
	blocks, _ := Render("# Top\n\na\n\n## Sub\n\nb\n")
	s, e, ok := SectionRange(blocks, "b0")
	if s != "b0" || e != "b3" || !ok {
		t.Errorf("got %q %q %v, want b0 b3 true", s, e, ok)
	}
}
