package review

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

func openers(spans []*span) string {
	var b strings.Builder
	for _, s := range spans {
		if s.raw == "" || strings.HasPrefix(s.raw, "[") || strings.HasPrefix(s.raw, "<") {
			b.WriteString(s.open)
		}
	}
	return b.String()
}

// sourceReader turns markdown into the same leaves as pageReader, with their source positions.
type sourceReader struct {
	conv   converter
	src    []byte
	leaves []*leaf
	path   []*box
	recent map[*box]*box
	// The leaf the page is still adding to: text of a tight list and raw HTML are in no element
	// of their own, so what follows them in the same box is the same leaf.
	open *leaf
}

func (c converter) readSource(src string) []*leaf {
	r := &sourceReader{conv: c, src: []byte(src), recent: map[*box]*box{}}
	r.blocks(c.parse(r.src), 0)
	return r.leaves
}

// blocks reads the children of n. start is where the content of n begins.
func (r *sourceReader) blocks(n ast.Node, start int) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c.(type) {
		case *ast.LinkReferenceDefinition, *ast.TextBlock, *ast.HTMLBlock:
		default:
			r.open = nil // it has an element of its own, which ends the open leaf
		}
		switch t := c.(type) {
		case *ast.LinkReferenceDefinition:
		case *ast.Paragraph, *ast.TextBlock:
			l := &leaf{kind: leafText}
			r.lines(l, c)
			l.textFrom, l.textTo = l.from, l.to
			r.text(l, c)
			switch {
			case len(l.units) == 0:
			case t.Kind() == ast.KindTextBlock:
				r.bare(l)
			default:
				r.add(l)
			}
		case *ast.Heading:
			r.heading(t)
		case *ast.HTMLBlock:
			r.htmlBlock(t)
		case *ast.List:
			r.list(t, start)
		case *ast.Blockquote:
			b := &box{kind: 'q', open: ">"}
			if at := r.pos(c) + 1; at < len(r.src) && r.src[at] == ' ' {
				b.open = "> "
			}
			b.open = r.lead(r.pos(c), start) + b.open
			b.cont = b.open
			r.path = append(r.path, b)
			r.blocks(c, r.pos(c)+len(strings.TrimLeft(b.open, " ")))
			r.path = r.path[:len(r.path)-1]
			delete(r.recent, r.parent())
			r.open = nil
		default:
			r.fixed(c, start)
		}
	}
}

// htmlBlock adds what the page shows for raw HTML: a comment, and another when it closes on a
// later line. The first stands for all the source and the second for none of it, so the source
// cannot be written in halves.
func (r *sourceReader) htmlBlock(n *ast.HTMLBlock) {
	l := &leaf{kind: leafText, from: r.pos(n)}
	l.to = r.lineEnd(r.lastPos(n))
	l.textFrom, l.textTo = l.from, l.to
	l.units = []unit{{obj: objRaw, from: l.from, to: l.to}}
	if n.HasClosure() {
		l.units = append(l.units, unit{text: " ", from: l.to, to: l.to}, unit{obj: objRaw, from: l.to, to: l.to})
	}
	r.bare(l)
}

// bare adds a leaf that the page does not put in an element of its own.
func (r *sourceReader) bare(l *leaf) {
	p := r.open
	if p == nil {
		r.add(l)
		r.open = l
		return
	}
	first := l.units[0]
	if !strings.HasPrefix(p.units[len(p.units)-1].obj, objTask) { // as tidy does
		p.units = append(p.units, unit{text: " ", from: p.to, to: max(p.to, first.from-len(openers(first.spans)))})
	}
	p.units = append(p.units, l.units...)
	p.to, p.textTo = l.to, l.textTo
}

// pos is where n starts. goldmark can be off by a little after tabs, even past the end; what
// comes of a wrong position is caught when the result is checked.
func (r *sourceReader) pos(n ast.Node) int { return min(max(n.Pos(), 0), len(r.src)) }

// cut is src[from:to], or what of it exists.
func cut[T string | []byte](src T, from, to int) string {
	from = min(max(from, 0), len(src))
	return string(src[from:min(max(from, to), len(src))])
}

func (r *sourceReader) parent() *box {
	if len(r.path) == 0 {
		return nil
	}
	return r.path[len(r.path)-1]
}

func (r *sourceReader) add(l *leaf) {
	l.path = append([]*box(nil), r.path...)
	delete(r.recent, r.parent())
	r.leaves = append(r.leaves, l)
}

// lines sets the source of a leaf from the lines goldmark found, without outer white space.
func (r *sourceReader) lines(l *leaf, n ast.Node) {
	ls := n.Lines()
	if ls.Len() == 0 {
		l.from, l.to = r.pos(n), r.pos(n)
		return
	}
	l.from, l.to = ls.At(0).Start, ls.At(ls.Len()-1).Stop
	for l.from < l.to && util.IsSpace(r.src[l.from]) {
		l.from++
	}
	for l.to > l.from && util.IsSpace(r.src[l.to-1]) {
		l.to--
	}
}

// lineEnd is the end of the line holding pos, without trailing white space.
func (r *sourceReader) lineEnd(pos int) int {
	end := len(r.src)
	if i := bytes.IndexByte(r.src[pos:], '\n'); i >= 0 {
		end = pos + i
	}
	for end > pos && util.IsSpace(r.src[end-1]) {
		end--
	}
	return end
}

func (r *sourceReader) nextLine(pos int) (int, bool) {
	i := bytes.IndexByte(r.src[pos:], '\n')
	return pos + i + 1, i >= 0 && pos+i+1 < len(r.src)
}

func (r *sourceReader) lineStart(pos int) int { return bytes.LastIndexByte(r.src[:pos], '\n') + 1 }

// lead is the indentation before pos that its container does not account for.
func (r *sourceReader) lead(pos, start int) string {
	ls := r.lineStart(pos)
	from := ls
	if start >= ls {
		from = start
	} else if p := contPrefix(r.path); strings.HasPrefix(string(r.src[ls:pos]), p) {
		from = ls + len(p)
	}
	if s := string(r.src[min(from, pos):pos]); strings.Trim(s, " ") == "" {
		return s
	}
	return ""
}

func contPrefix(path []*box) string {
	var b strings.Builder
	for _, x := range path {
		b.WriteString(x.cont)
	}
	return b.String()
}

var atxRe = regexp.MustCompile(`^#{1,6}([ \t\r\n]|$)`)

func (r *sourceReader) heading(n *ast.Heading) {
	l := &leaf{kind: leafHead, level: n.Level}
	r.lines(l, n)
	l.textFrom, l.textTo = l.from, l.to
	if r.pos(n) < l.from && atxRe.Match(r.src[r.pos(n):]) && r.lineStart(r.pos(n)) == r.lineStart(l.from) {
		l.from, l.to = r.pos(n), r.lineEnd(r.pos(n))
	} else if under, ok := r.nextLine(l.to); ok {
		l.to = r.lineEnd(under)
	}
	r.text(l, n)
	if len(l.units) > 0 {
		r.add(l)
	}
}

// lastPos is a position in the last source line of a block goldmark keeps as lines.
func (r *sourceReader) lastPos(n ast.Node) int {
	pos := r.pos(n)
	if ls := n.Lines(); ls != nil && ls.Len() > 0 {
		pos = max(ls.At(ls.Len()-1).Start, pos)
	}
	if h, ok := n.(*ast.HTMLBlock); ok && h.HasClosure() {
		pos = max(h.ClosureLine.Start, pos)
	}
	return pos
}

func (r *sourceReader) fixed(n ast.Node, start int) {
	l := &leaf{kind: leafFixed, from: r.pos(n)}
	last := r.pos(n)
	switch n.(type) {
	case *ast.CodeBlock:
		if ls := r.lineStart(l.from); ls > start {
			l.from = min(l.from, ls+len(contPrefix(r.path)))
		} else {
			l.from = start
		}
		last = r.lastPos(n)
	case *ast.FencedCodeBlock:
		last = r.lastPos(n)
		if next, ok := r.nextLine(last); ok {
			line := bytes.TrimLeft(r.src[next:r.lineEnd(next)], " \t>")
			if closeFenceRe.Match(line) && string(line[:1]) == cut(r.src, r.pos(n), r.pos(n)+1) {
				last = next
			}
		}
	case *extast.Table:
		if n.LastChild() == n.FirstChild() { // only a header: the delimiter row follows
			last, _ = r.nextLine(r.pos(n))
		} else {
			last = r.pos(n.LastChild())
		}
	}
	l.to = max(l.from, r.lineEnd(last))

	// Read what goldmark makes of it, so its identity is the page's by construction.
	page, err := readPage(r.conv.html(r.src, n))
	if err != nil || len(page) != 1 {
		return
	}
	l.kind, l.text, l.lang, l.code = page[0].kind, page[0].text, page[0].lang, page[0].code
	if l.kind == leafCode && len(r.path) > 0 {
		l.kind, l.text, l.lang = leafFixed, "code "+l.lang+" "+l.text, ""
	}
	r.add(l)
}

var markerRe = regexp.MustCompile(`^(?:[-+*]|\d{1,9}[.)])( {0,4})`)

func (r *sourceReader) list(n *ast.List, start int) {
	b := &box{kind: 'u', tight: n.IsTight}
	if n.IsOrdered() {
		b.kind, b.start = 'o', n.Start
	}
	parent := r.parent()
	if p := r.recent[parent]; p != nil && p.kind == b.kind { // as pageReader does
		b = p
	}
	r.path = append(r.path, b)
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		r.open = nil
		r.item(c, start)
	}
	r.open = nil
	r.path = r.path[:len(r.path)-1]
	r.recent[parent] = b
}

func (r *sourceReader) item(n ast.Node, start int) {
	m := markerRe.FindSubmatchIndex(r.src[r.pos(n):])
	b := &box{kind: 'l', open: "- "}
	if m != nil {
		mark := string(r.src[r.pos(n) : r.pos(n)+m[1]])
		if m[3]-m[2] > 3 && n.FirstChild() != nil && n.FirstChild().Kind() == ast.KindCodeBlock {
			mark = mark[:m[2]+1] // the other spaces belong to the code
		}
		if !strings.HasSuffix(mark, " ") {
			mark += " " // an empty item, or a tab
		}
		b.open = r.lead(r.pos(n), start) + mark
	}
	b.cont = strings.Repeat(" ", len(b.open))
	r.path = append(r.path, b)
	before := len(r.leaves)
	r.blocks(n, r.pos(n)+len(strings.TrimLeft(b.open, " ")))
	if len(r.leaves) == before {
		at := r.lineEnd(r.pos(n))
		r.add(&leaf{kind: leafText, from: at, to: at, textFrom: at, textTo: at, solid: true})
	}
	r.path = r.path[:len(r.path)-1]
}

// text reads the inline content of n into l.
func (r *sourceReader) text(l *leaf, n ast.Node) {
	var us []unit
	r.inline(&us, n, format{}, nil)
	l.units = r.stretch(tidy(us, l.kind == leafHead))
	// A checkbox keeps the space after it, also at the end of its line.
	if k := len(l.units); k > 0 && l.units[k-1].to > l.textTo && strings.HasPrefix(l.units[k-1].obj, objTask) {
		l.to, l.textTo = l.units[k-1].to, l.units[k-1].to
	}
	count := map[*span]int{}
	for _, u := range l.units {
		for _, s := range u.spans {
			count[s]++
		}
	}
	for s, n := range count {
		s.size = n
	}
}

// stretch makes white space own everything up to the next piece: the line break, and the quote
// marks and indentation at the start of the next line.
func (r *sourceReader) stretch(us []unit) []unit {
	for i := range us {
		if !us[i].space() || i+1 == len(us) {
			continue
		}
		var opened []*span
		for _, s := range us[i+1].spans {
			if !hasSpan(us[i].spans, s) {
				opened = append(opened, s)
			}
		}
		us[i].to = max(us[i].from, us[i+1].from-len(openers(opened)))
	}
	return us
}

func (r *sourceReader) inline(us *[]unit, n ast.Node, f format, spans []*span) {
	under := func(c ast.Node, f format, s *span) {
		r.inline(us, c, f, append(append([]*span(nil), spans...), s))
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.Text:
			r.chars(us, t.Segment, t.IsRaw(), f, spans)
			br := unit{text: " ", fmt: f, from: t.Segment.Stop, to: t.Segment.Stop + 1, spans: spans}
			if t.HardLineBreak() {
				br.text = "\n"
			}
			if t.HardLineBreak() || t.SoftLineBreak() {
				*us = append(*us, br)
			}
		case *ast.CodeSpan:
			g := f
			g.code = true
			under(c, g, r.codeSpan(t))
		case *ast.Emphasis:
			g, s := f, &span{kind: 'i'}
			if t.Level == 2 {
				s.kind, g.bold = 'b', true
			} else {
				g.italic = true
			}
			s.open = strings.Repeat(cut(r.src, r.pos(c), r.pos(c)+1), t.Level)
			s.close = s.open
			under(c, g, s)
		case *extast.Strikethrough:
			g, s := f, &span{kind: 's', open: "~"}
			g.strike = true
			if bytes.HasPrefix(r.src[r.pos(c):], []byte("~~")) {
				s.open = "~~"
			}
			s.close = s.open
			under(c, g, s)
		case *ast.Link:
			g := f
			g.linked, g.link = true, r.href(c)
			under(c, g, r.link(t, g.link))
		case *ast.AutoLink:
			g := f
			g.linked, g.link = true, r.href(c)
			label := t.Label(r.src)
			from := r.pos(c) + max(0, bytes.Index(r.src[r.pos(c):], label))
			s := &span{kind: 'a', href: g.link, open: "[", close: "](" + destination(g.link) + ")", raw: string(label)}
			if from > 0 && r.src[from-1] == '<' {
				s.raw = "<" + s.raw + ">"
			}
			in := append(append([]*span(nil), spans...), s)
			for i := 0; i < len(label); {
				ch, w := utf8.DecodeRune(label[i:])
				*us = append(*us, unit{text: foldSpace(ch), fmt: g, from: from + i, to: from + i + w, spans: in})
				i += w
			}
		case *ast.Image:
			page, _ := readPage(r.conv.html(r.src, c))
			if len(page) == 1 && len(page[0].units) == 1 {
				from := r.pos(c)
				label := from + max(0, bytes.IndexByte(r.src[from:], '['))
				*us = append(*us, unit{obj: page[0].units[0].obj, fmt: f, from: from, to: r.linkEnd(label, t.Reference), spans: spans})
			}
		case *ast.RawHTML:
			if k := t.Segments.Len(); k > 0 {
				*us = append(*us, unit{obj: objRaw, fmt: f, from: t.Segments.At(0).Start, to: t.Segments.At(k - 1).Stop, spans: spans})
			}
		case *extast.TaskCheckBox:
			u := unit{obj: objTask + "open", fmt: f, from: r.pos(c), to: r.pos(c) + 3, spans: spans}
			if t.IsChecked {
				u.obj = objTask + "done"
			}
			for u.to < len(r.src) && (r.src[u.to] == ' ' || r.src[u.to] == '\t') {
				u.to++
			}
			*us = append(*us, u)
		default:
			r.inline(us, c, f, spans)
		}
	}
}

func (r *sourceReader) codeSpan(n *ast.CodeSpan) *span {
	end := r.pos(n)
	for end < len(r.src) && r.src[end] == '`' {
		end++
	}
	s := &span{kind: 'c', open: string(r.src[r.pos(n):end])}
	s.close = s.open
	if t, ok := n.FirstChild().(*ast.Text); ok && t.Segment.Start == end+1 { // `` `x` ``
		s.open, s.close = s.open+" ", " "+s.close
	}
	return s
}

func (r *sourceReader) link(n *ast.Link, href string) *span {
	from := r.pos(n)
	label, end := r.labelEnd(from), r.linkEnd(from, n.Reference)
	s := &span{kind: 'a', href: href, open: "[", close: cut(r.src, label, end)}
	if n.Reference != nil && n.Reference.Type != ast.ReferenceLinkFull {
		s.raw = cut(r.src, from, end)
		s.close = "][" + string(n.Reference.Value) + "]"
	}
	return s
}

// labelEnd is the position of the "]" closing the "[" at from.
func (r *sourceReader) labelEnd(from int) int {
	depth := 0
	for i := from; i < len(r.src); i++ {
		switch r.src[i] {
		case '\\':
			i++
		case '`':
			run := i
			for run < len(r.src) && r.src[run] == '`' {
				run++
			}
			ticks := string(r.src[i:run])
			i = run - 1
			if k := bytes.Index(r.src[run:], []byte(ticks)); k >= 0 {
				i = run + k + len(ticks) - 1
			}
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(r.src)
}

// linkEnd is the end of the link or picture whose "[" is at from.
func (r *sourceReader) linkEnd(from int, ref *ast.ReferenceLink) int {
	i := min(r.labelEnd(from)+1, len(r.src))
	if ref != nil {
		if ref.Type != ast.ReferenceLinkShortcut && i < len(r.src) {
			return min(r.labelEnd(i)+1, len(r.src))
		}
		return i
	}
	depth, quote := 0, byte(0)
	for ; i < len(r.src); i++ {
		c := r.src[i]
		switch {
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case (c == '"' || c == '\'') && util.IsSpace(r.src[i-1]):
			quote = c
		case c == '<' && r.src[i-1] == '(':
			quote = '>'
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(r.src)
}

// href is a link's address as the page has it.
func (r *sourceReader) href(n ast.Node) string {
	page, _ := readPage(r.conv.html(r.src, n))
	for _, l := range page {
		for _, u := range l.units {
			if u.fmt.linked {
				return u.fmt.link
			}
		}
	}
	return ""
}

// destination writes an address so that it can stand between the parentheses of a link.
func destination(href string) string {
	if href == "" || strings.ContainsAny(href, " ()<>\\") {
		return "<" + strings.NewReplacer("\\", "\\\\", "<", "\\<", ">", "\\>").Replace(href) + ">"
	}
	return href
}

var entityRe = regexp.MustCompile(`^&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[a-zA-Z][a-zA-Z0-9]*);`)

// chars adds the characters of a piece of source. An escape or an entity is one character with
// a longer source.
func (r *sourceReader) chars(us *[]unit, seg text.Segment, raw bool, f format, spans []*span) {
	put := func(s string, from, to int) {
		for _, ch := range s {
			*us = append(*us, unit{text: foldSpace(ch), fmt: f, from: from, to: to, spans: spans})
			from = to
		}
	}
	for i := seg.Start; i < seg.Stop; {
		c := r.src[i]
		if !raw && c == '\\' && i+1 < seg.Stop && util.IsPunct(r.src[i+1]) {
			put(string(r.src[i+1]), i, i+2)
			i += 2
			continue
		}
		if m := entityRe.Find(r.src[i:seg.Stop]); !raw && m != nil {
			if v := util.ResolveEntityNames(util.ResolveNumericReferences(m)); !bytes.Equal(v, m) {
				put(string(v), i, i+len(m))
				i += len(m)
				continue
			}
		}
		_, w := utf8.DecodeRune(r.src[i:seg.Stop])
		from := i
		if raw && c == '|' && i > 0 && r.src[i-1] == '\\' && i == seg.Start { // code in a table cell
			from--
		}
		put(string(r.src[i:i+w]), from, i+w)
		i += w
	}
}
