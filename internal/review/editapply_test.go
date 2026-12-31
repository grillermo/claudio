package review

import "testing"

func TestApplyEdits(t *testing.T) {
	for _, c := range []struct {
		name, content string
		edits         []Edit
		want          string
	}{
		{"none", "a\n", nil, "a\n"},
		{"replace", "a\n\nb\n\nc\n", []Edit{{3, 3, "b", "x\n\ny"}}, "a\n\nx\n\ny\n\nc\n"},
		{"several, out of order", "a\n\nb\n\nc\n", []Edit{{5, 5, "c", "z"}, {1, 1, "a", "x"}}, "x\n\nb\n\nz\n"},
		{"delete", "a\n\nb\n\nc\n", []Edit{{3, 3, "b", ""}}, "a\n\nc\n"},
		{"delete first", "a\n\nb\n", []Edit{{1, 1, "a", ""}}, "b\n"},
		{"delete last", "a\n\nb\n", []Edit{{3, 3, "b", ""}}, "a\n"},
		{"delete last keeps trailing spaces", "    c \t\n\nb\n", []Edit{{3, 3, "b", ""}}, "    c \t\n"},
		{"delete last after white lines", "c  \r\n \t\r\n\r\nb\r\n", []Edit{{4, 4, "b", ""}}, "c  \r\n"},
		{"delete all but white space", " \n\t\na\n", []Edit{{3, 3, "a", ""}}, ""},
		{"delete all", "a\n", []Edit{{1, 1, "a", ""}}, ""},
		{"delete neighbors", "a\n\nb\n\nc\n\nd\n", []Edit{{3, 3, "b", ""}, {5, 5, "c", ""}}, "a\n\nd\n"},
		{"delete between lines", "a\n# T\nb\n", []Edit{{2, 2, "# T", ""}}, "a\n\nb\n"},
		{"no final newline", "a\n\nb", []Edit{{3, 3, "b", "c"}}, "a\n\nc"},
		{"windows lines", "a\r\nb\r\n\r\nc\r\n", []Edit{{1, 2, "a\r\nb", "x\r\n\r\ny"}}, "x\r\n\r\ny\r\n\r\nc\r\n"},
		{"stays tight", "# T\na\n- l\n", []Edit{{2, 2, "a", "b"}}, "# T\nb\n- l\n"},
		{"would run into the text before", "a\n- b\n", []Edit{{2, 2, "- b", "-\n- b"}}, "a\n\n-\n- b\n"},
		{"link definition stays", "[r]\n\n[r]: u\n", []Edit{{1, 1, "[r]", "x [r]"}}, "x [r]\n\n[r]: u\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ApplyEdits(c.content, c.edits)
			if err != nil || got != c.want {
				t.Errorf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

func TestApplyEditsRefuses(t *testing.T) {
	for name, edits := range map[string][]Edit{
		"other text":   {{1, 1, "x", "y"}},
		"past the end": {{4, 4, "", "y"}},
		"no lines":     {{0, 0, "", "y"}},
		"overlap":      {{1, 3, "a\n\nb", "x"}, {3, 3, "b", "y"}},
		"twice":        {{1, 1, "a", "x"}, {1, 1, "a", "x"}},
	} {
		if got, err := ApplyEdits("a\n\nb\n", edits); err == nil || got != "" {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
}
