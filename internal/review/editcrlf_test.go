package review

import (
	"strings"
	"testing"
)

// An empty bullet survives Windows line endings: the edited block is converted, applied to the
// document, and the whole document then shows what the page sent.
func TestApplyEditsEmptyBulletWindowsLines(t *testing.T) {
	for _, c := range []struct {
		name, block, old, new string
	}{
		{"last", "- a\r\n- b", "</ul>", "<li><br></li></ul>"},
		{"last, numbered", "1. a\r\n2. b", "</ol>", "<li><br></li></ol>"},
		{"last, in a quote", "> - a\r\n> - b", "</ul>", "<li><br></li></ul>"},
		{"last, one item before", "- a", "</ul>", "<li><br></li></ul>"},
		{"first", "- a\r\n- b\r\n- c", "<ul>", "<ul><li><br></li>"},
		{"emptied nested", "- a\r\n  - k\r\n- d", "<li>k</li>", "<li><br></li>"},
		{"emptied last", "- a\r\n- b", "<li>b</li>", "<li><br></li>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, after := range []string{"\r\n\r\nend\r\n", "\r\n", ""} {
				doc := c.block + after
				if !strings.Contains(doc, "\r\n") {
					continue
				}
				conv := newConverter(doc, nil)
				html, err := conv.render(c.block)
				if err != nil || !strings.Contains(html, c.old) {
					t.Fatalf("page %q, %v", html, err)
				}
				html = strings.Replace(html, c.old, c.new, 1)
				body, err := ConvertEdit(doc, c.block, html, nil)
				if err != nil {
					t.Fatalf("%q: %v", doc, err)
				}
				lines := strings.Count(c.block, "\n") + 1
				got, err := ApplyEdits(doc, []Edit{{1, lines, c.block, body}})
				if err != nil {
					t.Fatal(err)
				}
				want := html
				if strings.Contains(after, "end") {
					want += "<p>end</p>"
				}
				shown, err := Render(got)
				if err != nil {
					t.Fatal(err)
				}
				if g, w := described(t, joinHTML(shown)), described(t, want); g != w {
					t.Errorf("%q with body %q gives %q, shown as\n%s\nwant\n%s", doc, body, got, g, w)
				}
			}
		})
	}
}

func described(t *testing.T, html string) string {
	t.Helper()
	leaves, err := readPage(html)
	if err != nil {
		t.Fatal(err)
	}
	return describe(leaves)
}

// An edited block keeps its own line endings; the document's count only when it has none.
func TestEditKeepsTheBlocksLineEndings(t *testing.T) {
	for _, c := range []struct {
		name, doc, block string
		first, last      int
		old, new, want   string
	}{
		{"LF block", "a\r\n\r\nb\nc\n\nd\n", "b\nc", 3, 4, "c<", "c x<", "a\r\n\r\nb\nc x\n\nd\n"},
		{"LF single line", "a\r\n\r\nb\n\nd\n", "b", 3, 3, "b<", "b x<", "a\r\n\r\nb x\n\nd\n"},
		{"CRLF block", "a\n\nb\r\nc\r\n\r\nd\n", "b\r\nc", 3, 4, "c<", "c x<", "a\n\nb\r\nc x\r\n\r\nd\n"},
		{"one line takes the document's", "a\r\n\r\nb", "b", 3, 3, "</p>", "</p><p>c</p>", "a\r\n\r\nb\r\n\r\nc"},
	} {
		t.Run(c.name, func(t *testing.T) {
			html, err := newConverter(c.doc, nil).render(c.block)
			if err != nil {
				t.Fatal(err)
			}
			body, err := ConvertEdit(c.doc, c.block, strings.Replace(html, c.old, c.new, 1), nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ApplyEdits(c.doc, []Edit{{c.first, c.last, c.block, body}})
			if err != nil || got != c.want {
				t.Errorf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

func TestApplyEditsDeletesLastBlockWithMixedLineEndings(t *testing.T) {
	got, err := ApplyEdits("a\r\n\r\nb\n\nc\n", []Edit{{5, 5, "c", ""}})
	if want := "a\r\n\r\nb\n"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}
