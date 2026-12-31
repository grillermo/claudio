package review

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The pieces of a block, read either from the page's HTML (this file) or from markdown
// (editsource.go). Both sides produce the same types, so they can be compared.

// format is how a character looks. link is the href as rendered; "" is a link without one.
type format struct {
	bold, italic, strike, code, linked bool
	link                               string
}

// unit is one character of text, " " for any run of white space, "\n" for a hard line break, or
// an object: something that is kept or deleted but not typed (picture, checkbox, raw HTML).
type unit struct {
	text string
	obj  string // identifies an object; text is "" then
	fmt  format

	// Set on units read from markdown.
	from, to int
	spans    []*span // enclosing formatting, outermost first
}

func (u unit) space() bool { return u.obj == "" && (u.text == " " || u.text == "\n") }
func (u unit) same(v unit) bool {
	return u.text == v.text && u.obj == v.obj
}

// span is one piece of inline formatting and the markdown around it.
type span struct {
	kind        byte // 'b', 'i', 's' (strikethrough), 'c' (code), 'a' (link)
	href        string
	open, close string

	// A link that is only valid with exactly this text: a bare URL, <url>, [label] or [label][].
	// raw is all of it and size its number of units; close is for any other text.
	raw  string
	size int
}

func hasSpan(spans []*span, s *span) bool {
	for _, x := range spans {
		if x == s {
			return true
		}
	}
	return false
}

// box is a list, a list item or a quote around a leaf.
type box struct {
	kind  byte // 'u' and 'o' lists, 'l' item, 'q' quote
	start int  // first number of an 'o' list

	// What the box adds to its first line and to its later lines. Set on boxes read from
	// markdown, and on edited ones just before they are written.
	open, cont string
	tight      bool // lists

	last *box // while reading HTML: the latest item of a list
	src  *box // edited side: the box of the current markdown it continues
	like *box // edited side: the box it was split from
}

const (
	leafText  = 'p' // paragraph, or the text of a list item
	leafHead  = 'h'
	leafCode  = 'c' // top-level code block, the only editable kind
	leafFixed = 'x' // table, rule, or code inside a list or quote: kept or deleted whole
)

// leaf is a piece of a block that holds content.
type leaf struct {
	kind  byte
	level int    // headings
	units []unit // leafText, leafHead
	text  string // leafCode: the code. leafFixed: what identifies it
	lang  string // leafCode
	code  string // code block read from HTML, leafCode or leafFixed: its text, for oneLeaf
	path  []*box // outermost first

	// Set on leaves read from markdown (editsource.go).
	from, to         int // its source, without what its boxes add before the first line
	textFrom, textTo int // leafHead: the text between the # marks
	solid            bool
	src              *leaf // edited side: the leaf of the current markdown it continues
	like             *leaf // edited side: the leaf it was split from
}

// content is everything about l except where it is.
func (l *leaf) content() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%c%d ", l.kind, l.level)
	if l.kind == leafCode || l.kind == leafFixed {
		fmt.Fprintf(&b, "%q %q", l.lang, l.text)
		return b.String()
	}
	var f format
	for _, u := range l.units {
		if u.fmt != f {
			f = u.fmt
			fmt.Fprintf(&b, "\x01%t,%t,%t,%t,%t,%q\x01", f.bold, f.italic, f.strike, f.code, f.linked, f.link)
		}
		if u.obj != "" {
			fmt.Fprintf(&b, "\x02%q\x02", u.obj)
		} else if u.text == "\n" {
			b.WriteByte('\x04') // "\n" separates the leaves in describe
		} else {
			b.WriteString(u.text)
		}
	}
	return b.String()
}

func commonBoxes(a, b []*box) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// describe is a block's text, formatting and structure as one string: two blocks look the same
// when it is equal. Whether a list is loose or tight is left out, and so is wrapping.
func describe(leaves []*leaf) string {
	var b strings.Builder
	var prev []*box
	for _, l := range leaves {
		n := commonBoxes(prev, l.path)
		fmt.Fprintf(&b, "%d", n)
		for _, x := range l.path[n:] {
			fmt.Fprintf(&b, "%c%d", x.kind, x.start)
		}
		b.WriteString(" " + l.content() + "\n")
		prev = l.path
	}
	return b.String()
}

// hasContent reports whether anything the reader can see is left.
func hasContent(leaves []*leaf) bool {
	for _, l := range leaves {
		switch l.kind {
		case leafFixed:
			return true
		case leafCode:
			if strings.TrimSpace(l.text) != "" {
				return true
			}
		}
		for _, u := range l.units {
			if !u.space() && u.obj != objRaw && !strings.HasPrefix(u.obj, objTask) {
				return true
			}
		}
	}
	return false
}

const (
	objRaw  = "raw"
	objTask = "task "
	rawNote = " raw HTML omitted " // goldmark's comment in place of raw HTML
)

// tidy brings units to one form: white space collapsed and trimmed as a browser shows it, line
// breaks dropped where oneLine text cannot have them, and white space at the edge of formatting
// left outside it, where markdown needs it.
//
// A space dropped at the edge of code, as in ` M file`, stays in the source of its neighbor.
func tidy(units []unit, oneLine bool) []unit {
	var out []unit
	carry := -1
	for _, u := range units {
		if oneLine && u.obj == "" && u.text == "\n" {
			u.text = " "
		}
		if !u.space() {
			if carry >= 0 && u.fmt.code {
				u.from = carry
			}
			carry = -1
			out = append(out, u)
			continue
		}
		if len(out) == 0 {
			if u.fmt.code && carry < 0 {
				carry = u.from
			}
			continue
		}
		p := &out[len(out)-1]
		if strings.HasPrefix(p.obj, objTask) { // the checkbox includes the space after it
			continue
		}
		if !p.space() || p.text == "\n" && u.text == "\n" {
			out = append(out, u)
			continue
		}
		switch {
		case u.fmt.code && !p.fmt.code:
			if carry < 0 {
				carry = u.from
			}
			continue
		case p.fmt.code && !u.fmt.code && len(out) > 1:
			out[len(out)-2].to = p.to
			text := p.text
			*p = u
			if text == "\n" {
				p.text = text
			}
		default:
			p.to = u.to
		}
		if u.text == "\n" {
			p.text = "\n"
		}
	}
	for len(out) > 0 && out[len(out)-1].space() {
		if n := len(out) - 1; n > 0 && out[n].fmt.code {
			out[n-1].to = out[n].to
		}
		out = out[:len(out)-1]
	}
	for i := 0; i < len(out); i++ {
		if !out[i].space() {
			continue
		}
		j := i
		for out[j].space() { // the last unit is never a space
			j++
		}
		a, b := out[i-1], out[j]
		for ; i < j; i++ {
			f := &out[i].fmt
			f.bold = a.fmt.bold && b.fmt.bold
			f.italic = a.fmt.italic && b.fmt.italic
			f.strike = a.fmt.strike && b.fmt.strike
			f.code = a.fmt.code && b.fmt.code && out[i].text == " "
			f.linked = a.fmt.linked && b.fmt.linked && a.fmt.link == b.fmt.link
			f.link = ""
			if f.linked {
				f.link = a.fmt.link
			}
			var spans []*span
			for _, s := range a.spans {
				if hasSpan(b.spans, s) {
					spans = append(spans, s)
				}
			}
			out[i].spans = spans
		}
	}
	return out
}

func textUnits(s string, f format) []unit {
	var out []unit
	for _, r := range s {
		out = append(out, unit{text: foldSpace(r), fmt: f})
	}
	return out
}

// foldSpace turns every kind of white space into " ". Browsers type U+00A0 for a space at the
// end of a line or beside another one. Other control characters become U+FFFD: content and
// describe mark formatting with them.
func foldSpace(r rune) string {
	switch r {
	case ' ', '\t', '\n', '\r', '\f', '\u00a0':
		return " "
	}
	if r < ' ' {
		return string(utf8.RuneError)
	}
	return string(r)
}

// pageReader turns HTML into leaves. It understands goldmark's output and what Safari and Chrome
// make of it while it is edited, and looks only at elements: styles, classes other than those of
// imagehtml.go, buttons and highlights mean nothing.
type pageReader struct {
	leaves []*leaf
	cur    *leaf
	path   []*box
	recent map[*box]*box // the latest list in a box (nil: the block), while nothing followed it
	head   int           // level of the heading being read
}

func readPage(src string) ([]*leaf, error) {
	nodes, err := html.ParseFragment(strings.NewReader(src), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return nil, err
	}
	r := &pageReader{recent: map[*box]*box{}}
	for _, n := range nodes {
		r.node(n, format{})
	}
	r.flush()
	return r.leaves, nil
}

func (r *pageReader) parent() *box {
	if len(r.path) == 0 {
		return nil
	}
	return r.path[len(r.path)-1]
}

func (r *pageReader) add(l *leaf) {
	if p := r.parent(); p != nil && (p.kind == 'u' || p.kind == 'o') { // text directly in a list
		r.path = append(r.path, r.item(p))
		defer func() { r.path = r.path[:len(r.path)-1] }()
	}
	l.path = append([]*box(nil), r.path...)
	delete(r.recent, r.parent())
	r.leaves = append(r.leaves, l)
}

func (r *pageReader) item(list *box) *box {
	list.last = &box{kind: 'l'}
	return list.last
}

func (r *pageReader) flush() {
	l := r.cur
	r.cur = nil
	if l == nil {
		return
	}
	if l.units = tidy(l.units, l.kind == leafHead); len(l.units) > 0 {
		r.add(l)
	}
}

func (r *pageReader) put(us ...unit) {
	if r.cur == nil {
		r.cur = &leaf{kind: leafText}
		if r.head > 0 {
			r.cur.kind, r.cur.level = leafHead, r.head
		}
	}
	r.cur.units = append(r.cur.units, us...)
}

func (r *pageReader) kids(n *html.Node, f format) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		r.node(c, f)
	}
}

func (r *pageReader) node(n *html.Node, f format) {
	switch n.Type {
	case html.TextNode:
		if r.cur != nil || strings.Trim(n.Data, " \t\r\n\f") != "" {
			r.put(textUnits(n.Data, f)...)
		}
		return
	case html.CommentNode:
		if n.Data == rawNote {
			r.put(unit{obj: objRaw, fmt: f})
		}
		return
	case html.ElementNode:
	default:
		return
	}
	if obj := pictureKey(n); obj != "" {
		r.put(unit{obj: obj, fmt: f})
		return
	}
	switch n.DataAtom {
	case atom.Button, atom.Svg, atom.Style, atom.Script, atom.Template, atom.Title, atom.Meta, atom.Link:
	case atom.Br:
		f.code = false
		r.put(unit{text: "\n", fmt: f})
	case atom.Input:
		if attr(n, "type") == "checkbox" {
			state := "open"
			if hasAttr(n, "checked") {
				state = "done"
			}
			r.put(unit{obj: objTask + state, fmt: f})
		}
	case atom.B, atom.Strong:
		f.bold = true
		r.kids(n, f)
	case atom.I, atom.Em:
		f.italic = true
		r.kids(n, f)
	case atom.S, atom.Strike, atom.Del:
		f.strike = true
		r.kids(n, f)
	case atom.Code, atom.Tt:
		f.code = true
		r.kids(n, f)
	case atom.A:
		f.linked, f.link = true, attr(n, "href")
		r.kids(n, f)
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		r.flush()
		r.head = int(n.Data[1] - '0')
		r.kids(n, f)
		r.flush()
		r.head = 0
	case atom.P, atom.Div, atom.Section, atom.Article, atom.Header, atom.Footer, atom.Nav, atom.Aside,
		atom.Main, atom.Figure, atom.Figcaption, atom.Center, atom.Dl, atom.Dt, atom.Dd, atom.Address,
		atom.Details, atom.Summary:
		if r.head > 0 { // Enter in a title: one line all the same
			r.put(unit{text: " "})
			r.kids(n, f)
			return
		}
		r.flush()
		r.kids(n, f)
		r.flush()
	case atom.Ul, atom.Ol:
		r.flush()
		r.list(n)
	case atom.Li:
		r.flush()
		r.listItem(n)
	case atom.Blockquote:
		r.flush()
		r.path = append(r.path, &box{kind: 'q'})
		r.kids(n, f)
		r.flush()
		r.path = r.path[:len(r.path)-1]
		delete(r.recent, r.parent())
	case atom.Pre:
		r.flush()
		l := &leaf{kind: leafCode, text: strings.TrimRight(codeText(n), "\n"), lang: codeLang(n)}
		l.code = l.text
		if len(r.path) > 0 {
			l.kind, l.text, l.lang = leafFixed, "code "+l.lang+" "+l.text, ""
		}
		r.add(l)
	case atom.Table:
		r.flush()
		var cells []string
		for _, c := range tableCells(n) {
			cells = append(cells, cellLeaf(c).content())
		}
		r.add(&leaf{kind: leafFixed, text: "table " + strings.Join(cells, "\x03")})
	case atom.Hr:
		r.flush()
		r.add(&leaf{kind: leafFixed, text: "rule"})
	default:
		r.kids(n, f)
	}
}

func (r *pageReader) list(n *html.Node) {
	kind := byte(n.Data[0])
	parent, depth := r.parent(), len(r.path)
	if parent != nil && parent.kind != 'l' && parent.kind != 'q' { // a list directly in a list
		if parent.last == nil {
			r.item(parent)
		}
		r.path = append(r.path, parent.last)
		parent = parent.last
	}
	// Two lists in a row are one: markdown cannot tell them apart, and browsers split them.
	b := r.recent[parent]
	if b == nil || b.kind != kind {
		b = &box{kind: kind}
		if kind == 'o' {
			b.start = 1
			if s := attr(n, "start"); s != "" {
				fmt.Sscanf(s, "%d", &b.start)
			}
		}
	}
	r.path = append(r.path, b)
	r.kids(n, format{})
	r.flush()
	r.path = r.path[:depth]
	r.recent[parent] = b
}

func (r *pageReader) listItem(n *html.Node) {
	depth := len(r.path)
	if p := r.parent(); p == nil || p.kind == 'l' || p.kind == 'q' { // an item without its list
		b := r.recent[p]
		if b == nil {
			b = &box{kind: 'u'}
		}
		r.path = append(r.path, b)
		defer func() { r.recent[p] = b }()
	}
	r.path = append(r.path, r.item(r.parent()))
	before := len(r.leaves)
	r.kids(n, format{})
	r.flush()
	if len(r.leaves) == before { // an empty bullet is still a bullet
		r.add(&leaf{kind: leafText})
	}
	r.path = r.path[:depth]
}

// pictureKey identifies what imageRenderer drew for a picture, or is "".
func pictureKey(n *html.Node) string {
	class := " " + attr(n, "class") + " "
	switch {
	case strings.Contains(class, " img-missing "):
		return fmt.Sprintf("local %q %q", attr(n, "data-ref"), attr(n, "data-alt"))
	case strings.Contains(class, " img-web "):
		return fmt.Sprintf("web %q %q", attr(n, "href"), attr(n, "data-alt"))
	case n.DataAtom != atom.Img:
		return ""
	case hasAttr(n, "data-ref"):
		return fmt.Sprintf("local %q %q", attr(n, "data-ref"), attr(n, "alt"))
	}
	return fmt.Sprintf("img %q %q", attr(n, "src"), attr(n, "alt"))
}

// codeText is the text of a code block. Browsers start a new line with "\n", <br> or a <div>.
func codeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == html.TextNode:
				b.WriteString(c.Data)
			case c.Type != html.ElementNode || c.DataAtom == atom.Button:
			case c.DataAtom == atom.Br:
				b.WriteByte('\n')
			case c.DataAtom == atom.Div || c.DataAtom == atom.P:
				if s := b.String(); s != "" && !strings.HasSuffix(s, "\n") {
					b.WriteByte('\n')
				}
				before := b.Len()
				walk(c)
				if s := b.String(); len(s) == before || !strings.HasSuffix(s, "\n") {
					b.WriteByte('\n')
				}
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}

func codeLang(pre *html.Node) string {
	for c := pre.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.Code {
			return strings.TrimPrefix(attr(c, "class"), "language-")
		}
	}
	return ""
}

// tableCells lists the cells of a table, header first, row by row.
func tableCells(n *html.Node) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.Td || c.DataAtom == atom.Th {
			out = append(out, c)
		} else {
			out = append(out, tableCells(c)...)
		}
	}
	return out
}

// cellLeaf reads one cell: whatever it holds is one line of text.
func cellLeaf(n *html.Node) *leaf {
	r := &pageReader{recent: map[*box]*box{}}
	r.kids(n, format{})
	r.flush()
	return oneLeaf(r.leaves)
}

func oneLeaf(leaves []*leaf) *leaf {
	out := &leaf{kind: leafText}
	for _, l := range leaves {
		units := l.units
		switch {
		case l.kind == leafCode || strings.HasPrefix(l.text, "code "): // a code block
			units = textUnits(l.code, format{code: true})
		case l.kind == leafFixed: // a rule or a table: one line cannot hold it, so it is not dropped
			units = []unit{{obj: l.text}}
		}
		out.units = append(append(out.units, unit{text: " "}), units...)
	}
	out.units = tidy(out.units, true)
	return out
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func isPunct(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsPunct(r) || unicode.IsSymbol(r)
}
