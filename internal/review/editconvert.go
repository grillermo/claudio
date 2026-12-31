package review

import (
	"fmt"
	"maps"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

func unconvertible(why string) error { return fmt.Errorf("%w: %s", ErrUnconvertible, why) }

// endings gives markdown the block's line endings. Everything here works on "\n", but what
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
	if !hasContent(edited) { // only the definitions stay, and they must not show
		out := c.endings(strings.TrimPrefix(missingLinks(src, ""), "\n\n"))
		if shown, err := c.render(out); err != nil || shown != "" || !sameLinks(src, out) {
			return "", unconvertible("its link definitions cannot be kept on their own")
		}
		return out, nil
	}
	old := c.readSource(src)
	for _, l := range old {
		checkSource(src, l)
	}
	w := writer{src: src, old: old, new: edited, from: match(old, edited), windows: c.windows}
	for _, l := range edited { // a browser may type U+00A0 in code too
		if l.kind == leafCode && !strings.Contains(src, "\u00a0") {
			l.text = strings.ReplaceAll(l.text, "\u00a0", " ")
		}
	}
	want = describe(edited)
	shows := func(markdown string) bool {
		got, err := c.page(markdown)
		return err == nil && describe(got) == want
	}
	return w.first(w.write, func(out string) (string, bool) {
		out = c.endings(strings.TrimRight(out, "\n") + missingLinks(src, out))
		// The line ending that will follow the block can change how its last line is read.
		return out, shows(out) && (!c.windows || shows(out+"\r\n")) && sameLinks(src, out)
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

// definitions are the link definitions written in src, and what each label stands for.
func definitions(src string) ([]*ast.LinkReferenceDefinition, map[string]string) {
	pc := parser.NewContext()
	var defs []*ast.LinkReferenceDefinition
	doc := md.Parser().Parse(text.NewReader([]byte(src)), parser.WithContext(pc))
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if d, ok := n.(*ast.LinkReferenceDefinition); ok && entering {
			defs = append(defs, d)
		}
		return ast.WalkContinue, nil
	})
	refs := map[string]string{}
	for _, r := range pc.References() {
		refs[util.ToLinkReference(r.Label())] = fmt.Sprintf("%q %q", r.Destination(), r.Title())
	}
	return defs, refs
}

// sameLinks reports whether markdown defines the links that src does, and no others.
func sameLinks(src, markdown string) bool {
	_, want := definitions(src)
	_, got := definitions(unixLines(markdown))
	return maps.Equal(got, want)
}

// missingLinks is the link definitions of old that new lost, each as it was written, without
// what the quotes and lists around it put before its lines. Other blocks may use them.
func missingLinks(old, new string) string {
	defs, _ := definitions(old)
	_, have := definitions(new)
	var b strings.Builder
	for _, d := range defs {
		label := util.ToLinkReference(d.Label)
		if _, ok := have[label]; ok {
			continue
		}
		have[label] = "" // the first definition of a label is the one that counts
		if b.Len() == 0 {
			b.WriteByte('\n')
		}
		lines := d.Lines()
		for i := range lines.Len() {
			line := lines.At(i)
			b.WriteString("\n" + strings.TrimRight(string(line.Value([]byte(old))), "\r\n"))
		}
	}
	return b.String()
}

// ConvertEdit turns edited HTML back into the markdown of one block. blockMarkdown is the block
// as it stands, earlier edits included, and html all of the block's HTML, or with cell set the
// HTML of that table cell. Cells count from 0, row by row, the header first. What did not change
// keeps its exact source. The result is "" when nothing is left of the block.
//
// The markdown is returned only if it renders to the text and formatting of html. Otherwise the
// error wraps ErrUnconvertible.
func ConvertEdit(doc, blockMarkdown, html string, cell *int) (string, error) {
	c := newConverter(doc, nil)
	own := blockMarkdown
	if !strings.Contains(own, "\n") { // a single line has no line ending of its own
		own = doc
	}
	c.crlf = lineEnding(own) == "\r\n"
	c.windows = strings.Contains(blockMarkdown+doc, "\r\n")
	if cell != nil {
		return c.convertCell(blockMarkdown, html, *cell)
	}
	return c.convertBlock(blockMarkdown, html)
}
