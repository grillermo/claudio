package review

import (
	"strings"
	"testing"
)

// Line numbers are in the comments; the tests assert them.
var sampleDoc = strings.Join([]string{
	"# Title", // 1
	"",        // 2
	"Intro with <script>alert(1)</script> and [x](javascript:alert(2)).", // 3
	"",                 // 4
	"## List",          // 5
	"",                 // 6
	"- one",            // 7
	"- two",            // 8
	"",                 // 9
	"```go",            // 10
	`fmt.Println("x")`, // 11
	"```",              // 12
	"",                 // 13
	"| a | b |",        // 14
	"|---|---|",        // 15
	"| 1 | 2 |",        // 16
	"",                 // 17
	"> quoted",         // 18
	"",                 // 19
	"---",              // 20
	"",                 // 21
	"Last.",            // 22
}, "\n") + "\n"

func TestRenderBlocks(t *testing.T) {
	blocks, err := Render(sampleDoc)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		id, kind          string
		level, start, end int
		html              string
	}{
		{"b0", "heading", 1, 1, 1, "<h1"},
		{"b1", "paragraph", 0, 3, 3, "<p>"},
		{"b2", "heading", 2, 5, 5, "<h2"},
		{"b3", "list", 0, 7, 8, "<ul>"},
		{"b4", "code", 0, 10, 12, "<pre"},
		{"b5", "table", 0, 14, 16, "<table"},
		{"b6", "quote", 0, 18, 18, "<blockquote>"},
		{"b7", "rule", 0, 20, 20, "<hr"},
		{"b8", "paragraph", 0, 22, 22, "Last."},
	}
	if len(blocks) != len(want) {
		t.Fatalf("got %d blocks, want %d: %+v", len(blocks), len(want), blocks)
	}
	for i, w := range want {
		b := blocks[i]
		if b.ID != w.id || b.Kind != w.kind || b.Level != w.level || b.LineStart != w.start || b.LineEnd != w.end {
			t.Errorf("block %d = {%s %s L%d %d-%d}, want {%s %s L%d %d-%d}",
				i, b.ID, b.Kind, b.Level, b.LineStart, b.LineEnd, w.id, w.kind, w.level, w.start, w.end)
		}
		if !strings.Contains(b.HTML, w.html) {
			t.Errorf("block %d html %q does not contain %q", i, b.HTML, w.html)
		}
	}
}

func TestRenderEscapesRawHTML(t *testing.T) {
	src := "<div onclick=\"x()\">hi</div>\n\n<script>alert(1)</script>\n\nText <img src=x onerror=alert(1)> end\n\n[a](javascript:alert(1))\n"
	blocks, err := Render(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		for _, bad := range []string{"<script", "onerror", "onclick", "javascript:", "<img"} {
			if strings.Contains(b.HTML, bad) {
				t.Errorf("block %s html %q contains %q", b.ID, b.HTML, bad)
			}
		}
	}
}

func TestRenderEdgeCases(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		kinds []string
		lines [][2]int
	}{
		{"empty", "", nil, nil},
		{"setext heading", "Title\n=====\n", []string{"heading"}, [][2]int{{1, 2}}},
		{"empty fence", "```\n```\n", []string{"code"}, [][2]int{{1, 2}}},
		{"two rules", "---\n\n***\n", []string{"rule", "rule"}, [][2]int{{1, 1}, {3, 3}}},
		{"fence right after paragraph", "para\n```\ncode\n```\n", []string{"paragraph", "code"}, [][2]int{{1, 1}, {2, 4}}},
		{"rule after a list that ends in code", "- a\n  ```\n  x\n  ```\n---\n", []string{"list", "rule"}, [][2]int{{1, 4}, {5, 5}}},
		{"empty first bullet", "p\n\n-\n- b\n", []string{"paragraph", "list"}, [][2]int{{1, 1}, {3, 4}}},
		{"rule after fence", "```\nx\n```\n---\n", []string{"code", "rule"}, [][2]int{{1, 3}, {4, 4}}},
		{"no trailing newline", "a\n\nb", []string{"paragraph", "paragraph"}, [][2]int{{1, 1}, {3, 3}}},
		{"multi-line paragraph", "a\nb\nc\n\nd\n", []string{"paragraph", "paragraph"}, [][2]int{{1, 3}, {5, 5}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			blocks, err := Render(c.src)
			if err != nil {
				t.Fatal(err)
			}
			if len(blocks) != len(c.kinds) {
				t.Fatalf("got %d blocks (%+v), want %d", len(blocks), blocks, len(c.kinds))
			}
			for i, b := range blocks {
				if b.Kind != c.kinds[i] || b.LineStart != c.lines[i][0] || b.LineEnd != c.lines[i][1] {
					t.Errorf("block %d = %s %d-%d, want %s %d-%d", i, b.Kind, b.LineStart, b.LineEnd, c.kinds[i], c.lines[i][0], c.lines[i][1])
				}
			}
		})
	}
}
