package review

import (
	"errors"
	"strings"
	"testing"
)

func TestConvertEditCell(t *testing.T) {
	const table = "| a | b |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 |\n|| z |"
	for _, c := range []struct {
		name       string
		cell       int
		html, want string
	}{
		{"unchanged", 2, `1 <code>x|y</code>`, table},
		{"header", 0, `new`, "| new | b |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 |\n|| z |"},
		{"whole element", 1, `<th align="right">B</th>`, "| a | B |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 |\n|| z |"},
		{"pipe", 3, `p|q`, "| a | b |\n|---|--:|\n| 1 `x\\|y` | p\\|q |\n| 3 |\n|| z |"},
		{"pipe in code", 2, `1 <code>x|y|z</code>`, "| a | b |\n|---|--:|\n| 1 `x\\|y\\|z` | 2 |\n| 3 |\n|| z |"},
		{"line break is a space", 3, `2<br>3<div>4</div>`, "| a | b |\n|---|--:|\n| 1 `x\\|y` | 2 3 4 |\n| 3 |\n|| z |"},
		{"emptied", 3, `<br>`, "| a | b |\n|---|--:|\n| 1 `x\\|y` |  |\n| 3 |\n|| z |"},
		{"missing", 5, `new`, "| a | b |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 | new |\n|| z |"},
		{"empty", 6, `new`, "| a | b |\n|---|--:|\n| 1 `x\\|y` | 2 |\n| 3 |\n| new | z |"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ConvertEdit(table, table, c.html, &c.cell)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

func TestConvertEditCellWithoutOuterPipes(t *testing.T) {
	first := 0
	got, err := ConvertEdit("", "a | b\n--|--\n1 | 2", "", &first)
	if want := "|  | b |\n--|--\n1 | 2"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

func TestConvertEditBadCell(t *testing.T) {
	for _, c := range []struct {
		src  string
		cell int
	}{{"| a |\n|---|", 1}, {"| a |\n|---|", -1}, {"| a |\n|---|", 9}, {"text", 0}, {"", 0}} {
		// A request error, not the reviewer's text.
		if _, err := ConvertEdit(c.src, c.src, "x", &c.cell); err == nil || errors.Is(err, ErrUnconvertible) {
			t.Errorf("cell %d of %q: %v", c.cell, c.src, err)
		}
	}
}

func TestConvertEditCellLineEndings(t *testing.T) {
	last := 1
	got, err := ConvertEdit("| a |\r\n|---|\r\n| 1 |\r\n", "| a |\r\n|---|\r\n| 1 |", "2", &last)
	if want := "| a |\r\n|---|\r\n| 2 |"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

func TestConvertEditLineEndings(t *testing.T) {
	doc := "a [r]\r\nb\r\n\r\nc\r\n\r\n[r]: u\r\n"
	for _, c := range [][3]string{
		{"a [r]\r\nb", `<p>a <a href="u">r</a> b</p>`, "a [r]\r\nb"},
		{"a [r]\r\nb", `<p>a <a href="u">r</a> b</p><p>new</p>`, "a [r]\r\nb\r\n\r\nnew"},
		{"c", `<p>c</p><p>d</p>`, "c\r\n\r\nd"},
		{"c", ``, ""},
		{"1)\r\nb", "<p>1)\nb</p>", "1)\r\nb"}, // text for goldmark, but a list with "\n"
	} {
		if got, err := ConvertEdit(doc, c[0], c[1], nil); err != nil || got != c[2] {
			t.Errorf("%s gives %q, %v; want %q", c[1], got, err, c[2])
		}
	}
}

func TestConvertEditCellUnreadablePage(t *testing.T) {
	first := 0
	got, err := ConvertEdit("", "| a |\n|---|", strings.Repeat("<blockquote>", 600)+"a", &first)
	if !errors.Is(err, ErrUnconvertible) || got != "" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestConvertEditCellKeepsLinkTitle(t *testing.T) {
	const doc = "\n\n[r]: http://r \"R\"\n"
	const table = "| a | b |\n|---|---|\n| [t](u \"p\\|q\") [s][r] | 2 |"
	cell := 2
	got, err := ConvertEdit(table+doc, table,
		`<a href="u" title="p|q">t</a> <a href="http://r" title="R">s</a> more`, &cell)
	if want := "| a | b |\n|---|---|\n| [t](u \"p\\|q\") [s][r] more | 2 |"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

// A cell is one line: what a page puts in it that needs more is flattened or refused, not lost.
func TestConvertEditCellBlockContent(t *testing.T) {
	const table = "| a |\n|---|\n| 1 |"
	cell := 1
	got, err := ConvertEdit(table, table, "1<pre><code>x\ny|z\n</code></pre>2", &cell)
	if want := "| a |\n|---|\n| 1 `x y\\|z` 2 |"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	for _, page := range []string{"1<hr>2", "<hr>", "1<table><tr><td>2</td></tr></table>"} {
		if got, err := ConvertEdit(table, table, page, &cell); !errors.Is(err, ErrUnconvertible) || got != "" {
			t.Errorf("%s gives %q, %v", page, got, err)
		}
	}
}

// A row written again keeps its indentation and what the page leaves out: the cells beyond the
// last column.
func TestConvertEditCellRewriteKeepsRest(t *testing.T) {
	const head = "| a | b |\n|---|---|\n"
	for _, c := range []struct {
		row  string
		cell int
		html string
		want string
	}{
		{"|  | 2 | EXTRA |", 2, "x", "| x | 2 | EXTRA |"},
		{"| 1 |  | EXTRA |", 3, "new", "| 1 | new | EXTRA |"},
		{"| 1 | 2 | keep me |", 2, "", "|  | 2 | keep me |"},
		{"1 |  | c\\|d | `e|f`", 3, "new", "| 1 | new | c\\|d | `e|f`"},
		{"| `x\\|y` |  || z", 3, "new", "| `x\\|y` | new || z"},
		{"  | 1 |  |", 3, "new", "  | 1 | new |"},
		{"   |  | 2 | EXTRA |  ", 2, "x", "   | x | 2 | EXTRA |  "},
	} {
		got, err := ConvertEdit(head+c.row, head+c.row, c.html, &c.cell)
		if err != nil || got != head+c.want {
			t.Errorf("cell %d of %q = %q: got %q, %v; want %q", c.cell, c.row, c.html, got, err, head+c.want)
		}
	}
}

func TestConvertEditCellRewriteKeepsHeaderIndent(t *testing.T) {
	second := 1
	got, err := ConvertEdit("", "  | a |  |\n  |---|---|", "new", &second)
	if want := "  | a | new |\n  |---|---|"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}
