package review

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ApplyEdits returns content with the edits made. It fails when an edit does not match the
// content or two edits overlap. Everything outside the edited blocks stays as it is, except that
// a blank line is added beside an edited block when the text would otherwise run into it, and
// that a deleted block takes the blank lines after it along.
func ApplyEdits(content string, edits []Edit) (string, error) {
	if len(edits) == 0 {
		return content, nil
	}
	es := append([]Edit(nil), edits...)
	sort.Slice(es, func(i, j int) bool { return es[i].LineStart < es[j].LineStart })
	text := func(s string) string { return strings.TrimRight(s, "\r\n") }
	prev := 0
	for _, e := range es {
		if e.LineStart <= prev {
			return "", fmt.Errorf("edits overlap at line %d", e.LineStart)
		}
		if got := BlockSource(content, Block{LineStart: e.LineStart, LineEnd: e.LineEnd}); got == "" || text(got) != text(e.Quote) {
			return "", fmt.Errorf("lines %d-%d are not the edited text", e.LineStart, e.LineEnd)
		}
		prev = e.LineEnd
	}
	out := splice(content, es, false)
	if want, err := editedHTML(content, es); err != nil {
		return "", err
	} else if got, err := Render(out); err != nil {
		return "", err
	} else if joinHTML(got) != want {
		out = splice(content, es, true)
	}
	return out, nil
}

// endBlankRe is the end of the last line with text, and the blank lines after it.
var endBlankRe = regexp.MustCompile(`(?:\r?\n[ \t]*)+$`)

// splice makes the edits. With apart set, every edited block gets blank lines around it.
func splice(content string, es []Edit, apart bool) string {
	ix := newLineIndex([]byte(content))
	nl := lineEnding(content)
	var b strings.Builder
	blankBefore := func() bool {
		s := strings.TrimRight(b.String(), " \t\r")
		return s == "" || strings.HasSuffix(s, "\n\n") || strings.HasSuffix(s, "\n\r\n")
	}
	next := 1
	copyTo := func(line int) { // up to, not including, line
		for ; next < line; next++ {
			b.Write(ix.text(next))
		}
	}
	for _, e := range es {
		copyTo(e.LineStart)
		next = e.LineEnd + 1
		body := strings.TrimRight(e.Body, "\r\n")
		if strings.TrimSpace(body) == "" {
			if blankBefore() || next > ix.count {
				for next <= ix.count && ix.blank(next) {
					next++
				}
				if next > ix.count { // the last block: no blank lines at the end either
					rest := endBlankRe.ReplaceAllString(b.String(), "")
					if strings.TrimSpace(rest) == "" {
						rest = ""
					}
					b.Reset()
					if b.WriteString(rest); rest != "" && strings.HasSuffix(content, "\n") {
						b.WriteString(nl)
					}
				}
			} else if !ix.blank(next) {
				b.WriteString(nl)
			}
			continue
		}
		if apart && !blankBefore() {
			b.WriteString(nl)
		}
		b.WriteString(body)
		if next <= ix.count || strings.HasSuffix(content, "\n") {
			b.WriteString(nl)
		}
		if apart && next <= ix.count && !ix.blank(next) {
			b.WriteString(nl)
		}
	}
	copyTo(ix.count + 1)
	return b.String()
}

// editedHTML is what the page shows of content with the edits made.
func editedHTML(content string, es []Edit) (string, error) {
	blocks, err := Render(content)
	if err != nil {
		return "", err
	}
	c := newConverter(content, nil)
	for i, b := range blocks {
		for _, e := range es {
			if e.LineStart <= b.LineStart && b.LineStart <= e.LineEnd {
				blocks[i].HTML = ""
				if b.LineStart == e.LineStart {
					if blocks[i].HTML, err = c.render(e.Body); err != nil {
						return "", err
					}
				}
			}
		}
	}
	return joinHTML(blocks), nil
}
