package review

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	extast "github.com/yuin/goldmark/extension/ast"
	"golang.org/x/net/html"
)

// convertCell is convertBlock for one cell of a table.
func (c converter) convertCell(raw, page string, cell int) (string, error) {
	src := unixLines(raw)
	doc := c.parse([]byte(src))
	table, ok := doc.FirstChild().(*extast.Table)
	if !ok || table.NextSibling() != nil {
		return "", errors.New("the block is not a table")
	}
	cols := len(table.Alignments)
	if cell < 0 || cols == 0 || cell/cols >= table.ChildCount() {
		return "", fmt.Errorf("the table has no cell %d", cell)
	}
	row := table.FirstChild()
	for i := 0; i < cell/cols; i++ {
		row = row.NextSibling()
	}
	r := &sourceReader{conv: c, src: []byte(src), recent: map[*box]*box{}}
	var cells []*leaf
	for n := row.FirstChild(); n != nil; n = n.NextSibling() {
		l := &leaf{kind: leafText, from: -1}
		if n.Lines().Len() > 0 {
			r.lines(l, n)
		}
		l.textFrom, l.textTo = l.from, l.to
		r.text(l, n)
		cells = append(cells, l)
	}
	leaves, err := readPage(page)
	if err != nil { // the reviewer's HTML, which the parser gave up on
		return "", unconvertible(err.Error())
	}
	old, edited := cells[cell%cols], oneLeaf(leaves)
	if old.content() == edited.content() {
		return raw, nil
	}
	want, err := c.cells(raw)
	if err != nil || cell >= len(want) {
		return "", unconvertible("the table cannot be read")
	}
	want[cell] = edited.content()

	if old.from >= 0 {
		checkSource(src, old)
	}
	w := writer{src: src, old: []*leaf{old}, new: []*leaf{edited}, from: match([]*leaf{old}, []*leaf{edited}), cell: true}
	line := r.lineStart(r.pos(row))
	end := r.lineEnd(r.pos(row))
	return w.first(func() (string, bool) { return w.inline(edited) }, func(s string) (string, bool) {
		var tries []string
		if len(old.units) > 0 && s != "" {
			tries = append(tries, src[:old.from]+s+src[old.to:])
		}
		// An empty cell has no place of its own: write the row again around it.
		all := make([]string, cols)
		for i, l := range cells {
			if l.from >= 0 {
				all[i] = cut(src, l.from, l.to)
			}
		}
		all[cell%cols] = s
		indent, rest := splitRow(src[line:end], cols)
		tries = append(tries, src[:line]+indent+"| "+strings.Join(all, " | ")+" |"+rest+src[end:])
		for _, t := range tries {
			t = c.endings(t)
			if got, err := c.cells(t); err == nil && slices.Equal(got, want) {
				return t, true
			}
		}
		return "", false
	})
}

// splitRow is the indentation of a table row, and what follows the pipe closing its cell number
// cols. goldmark ignores that rest, so the page does not show it, and it stays as it is. Cells
// are split as goldmark does: at every pipe without a backslash before it, code or not.
func splitRow(row string, cols int) (indent, rest string) {
	text := strings.TrimLeft(row, " \t")
	indent = row[:len(row)-len(text)]
	for i := 1; i < len(text); i++ { // a pipe at 0 opens the first cell
		if text[i] == '|' && text[i-1] != '\\' {
			if cols--; cols == 0 {
				return indent, text[i+1:]
			}
		}
	}
	return indent, ""
}

// cells is the content of every cell of the only block of src, a table.
func (c converter) cells(src string) ([]string, error) {
	h, err := c.render(src)
	if err != nil {
		return nil, err
	}
	nodes, err := html.ParseFragment(strings.NewReader(h), nil)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range nodes {
		for _, t := range tableCells(n) {
			out = append(out, cellLeaf(t).content())
		}
	}
	return out, nil
}
