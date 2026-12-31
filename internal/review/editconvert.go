package review

import (
	"fmt"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

func unconvertible(why string) error { return fmt.Errorf("%w: %s", ErrUnconvertible, why) }

// endings gives markdown the document's line endings. Everything here works on "\n", but what
// is checked is always the final text: goldmark reads a few things differently with "\r\n".
func (c converter) endings(markdown string) string {
	if c.crlf {
		return strings.ReplaceAll(markdown, "\n", "\r\n")
	}
	return markdown
}

func (c converter) convertBlock(raw, page string) (string, error) {
	edited, err := readPage(page)
	if err != nil { // the reviewer's HTML, which the parser gave up on
		return "", unconvertible(err.Error())
	}
	current, err := c.page(raw)
	if err != nil {
		return "", err
	}
	want := describe(edited)
	if want == describe(current) {
		return raw, nil
	}
	src := unixLines(raw)
	if !hasContent(edited) {
		return c.endings(strings.TrimPrefix(missingLinks(src, ""), "\n\n")), nil
	}
	old := c.readSource(src)
	for _, l := range old {
		checkSource(src, l)
	}
	w := writer{src: src, old: old, new: edited, from: match(old, edited)}
	for _, l := range edited { // a browser may type U+00A0 in code too
		if l.kind == leafCode && !strings.Contains(src, "\u00a0") {
			l.text = strings.ReplaceAll(l.text, "\u00a0", " ")
		}
	}
	want = describe(edited)
	return w.first(w.write, func(out string) (string, bool) {
		out = c.endings(strings.TrimRight(out, "\n") + missingLinks(src, out))
		got, err := c.page(out)
		return out, err == nil && describe(got) == want
	})
}

// first returns the first markdown that passes check, trying the ones closest to the source
// before the ones written from scratch.
func (w *writer) first(write func() (string, bool), check func(string) (string, bool)) (string, error) {
	for _, w.reuse = range []int{reuseAll, reuseLeaves, reuseNone} {
		for _, w.italic = range []string{"*", "_"} {
			w.out.Reset()
			if out, ok := write(); ok {
				if out, ok = check(out); ok {
					return out, nil
				}
			}
		}
	}
	return "", unconvertible("it does not come out as shown")
}

// checkSource marks l solid when its pieces give back its exact source, so that they can be
// reused one by one.
func checkSource(src string, l *leaf) {
	if l.kind != leafText && l.kind != leafHead {
		return
	}
	l.solid = true
	same := *l
	same.src = l
	from := origins{}
	for i := range l.units {
		from[spot{&same, i}] = spot{l, i}
	}
	w := writer{src: src, old: []*leaf{l}, from: from, italic: "*"}
	out, ok := w.inline(&same)
	l.solid = ok && out == cut(src, l.textFrom, l.textTo)
}

// missingLinks is the link definitions of old that new lost. Other blocks may use them.
func missingLinks(old, new string) string {
	defs := func(src string) []*ast.LinkReferenceDefinition {
		var out []*ast.LinkReferenceDefinition
		_ = ast.Walk(md.Parser().Parse(text.NewReader([]byte(src))), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if d, ok := n.(*ast.LinkReferenceDefinition); ok && entering {
				out = append(out, d)
			}
			return ast.WalkContinue, nil
		})
		return out
	}
	have := map[string]bool{}
	for _, d := range defs(new) {
		have[string(d.Label)] = true
	}
	var b strings.Builder
	for _, d := range defs(old) {
		if have[string(d.Label)] {
			continue
		}
		have[string(d.Label)] = true
		if b.Len() == 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "\n[%s]: %s", d.Label, destination(string(d.Destination)))
		if title := string(d.Title); title != "" {
			quote := `"`
			if strings.Contains(title, quote) {
				quote = "'"
			}
			b.WriteString(" " + quote + title + quote)
		}
	}
	return b.String()
}
