package review

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// How much of the current source a writer may reuse. Each level is tried when the one before it
// did not give what the page shows.
const (
	reuseAll    = iota // everything that did not change
	reuseLeaves        // unchanged paragraphs; changed ones are written from their pieces
	reuseNone          // pictures and other objects only
)

// writer writes edited leaves as markdown.
type writer struct {
	src      string
	old, new []*leaf
	from     origins
	reuse    int
	italic   string // the mark for new italics, "*" or "_"
	cell     bool   // the text is one table cell
	windows  bool   // a Windows line ending may follow any line

	index  map[*leaf]int     // of old
	closes map[string]string // by address, the end of the links in old; "" if they differ
	hashes *leaf             // the title hashesFrom is for
	// hashesFrom is where the run of "#" at the end of that title starts.
	hashesFrom int
	changed    map[*box]bool // items whose marker differs from their source
	out        strings.Builder
}

// write returns the markdown, or false when something in the leaves has no markdown.
func (w *writer) write() (string, bool) {
	w.index, w.changed = map[*leaf]int{}, map[*box]bool{}
	for i, l := range w.old {
		w.index[l] = i
	}
	w.boxes()
	for i, l := range w.new {
		w.gap(i)
		if !w.leaf(l) {
			return "", false
		}
	}
	if n := len(w.new); n > 0 && w.reuse < reuseNone && w.new[n-1].src != nil && w.new[n-1].src == w.old[len(w.old)-1] {
		w.out.WriteString(cut(w.src, w.new[n-1].src.to, len(w.src)))
	}
	return w.out.String(), true
}

var numberRe = regexp.MustCompile(`^( *)(\d+)([.)] +)$`)

// boxes decides what every list item and quote puts before its lines.
func (w *writer) boxes() {
	type list struct {
		items   []*box
		byCount bool // the numbers count up by one
	}
	lists := map[*box]*list{}
	collect := func(leaves []*leaf) {
		for _, l := range leaves {
			for i, b := range l.path {
				if b.kind != 'u' && b.kind != 'o' {
					continue
				}
				if lists[b] == nil {
					lists[b] = &list{byCount: true}
				}
				if it := lists[b]; len(it.items) == 0 || it.items[len(it.items)-1] != l.path[i+1] {
					it.items = append(it.items, l.path[i+1])
				}
			}
		}
	}
	collect(w.old)
	for _, l := range lists {
		for i := 1; i < len(l.items); i++ {
			l.byCount = l.byCount && number(l.items[i]) == number(l.items[i-1])+1
		}
	}
	collect(w.new)
	done := map[*box]bool{}
	for _, l := range w.new {
		for _, b := range l.path {
			if done[b] {
				continue
			}
			done[b] = true
			from := b.src
			if from == nil {
				from = b.like
			}
			switch b.kind {
			case 'q':
				b.open = "> "
				if from != nil && w.reuse < reuseNone {
					b.open = from.open
				}
				b.cont = b.open
			case 'u', 'o':
				b.tight = from == nil || from.tight
				w.items(b, lists[b].items, b.src == nil || lists[b.src].byCount)
			}
		}
	}
}

func number(b *box) int {
	if m := numberRe.FindStringSubmatch(b.open); m != nil {
		n, _ := strconv.Atoi(m[2])
		return n
	}
	return 0
}

func (w *writer) items(list *box, items []*box, byCount bool) {
	usual := "- "
	if list.kind == 'o' {
		usual = "1. "
	}
	open := "" // a new item looks like the one before it, or else like the first old one
	for _, b := range items {
		if open == "" && b.src != nil {
			open = b.src.open
		}
	}
	for i, b := range items {
		switch {
		case w.reuse == reuseNone:
			b.open = usual
		case b.src != nil:
			b.open = b.src.open
		case b.like != nil:
			b.open = b.like.open
		case open != "":
			b.open = open
		default:
			b.open = usual
		}
		if ordered := numberRe.MatchString(b.open); ordered != (list.kind == 'o') {
			b.open = usual
		}
		if list.kind == 'o' {
			n := number(b)
			switch {
			case i == 0:
				n = list.start
			case byCount || w.reuse == reuseNone:
				n = list.start + i
			case b.src == nil:
				n = number(items[i-1])
			}
			if n != number(b) {
				b.open = numberRe.ReplaceAllString(b.open, "${1}"+strconv.Itoa(n)+"${3}")
			}
		}
		open = b.open
		b.cont = strings.Repeat(" ", len(b.open))
		w.changed[b] = b.src == nil || b.src.open != b.open
	}
}

// kept reports whether l stands where its source leaf stood: in the same boxes.
func (w *writer) kept(l *leaf) bool {
	if w.reuse == reuseNone || l.src == nil || len(l.path) != len(l.src.path) {
		return false
	}
	for i, b := range l.path {
		if b.src != l.src.path[i] || w.changed[b] {
			return false
		}
	}
	return true
}

// gap writes what stands between leaf i-1 and leaf i.
func (w *writer) gap(i int) {
	l := w.new[i]
	if w.kept(l) {
		k := w.index[l.src]
		if i == 0 && k == 0 {
			w.out.WriteString(cut(w.src, 0, l.src.from))
			return
		}
		if i > 0 && k > 0 && w.kept(w.new[i-1]) && w.new[i-1].src == w.old[k-1] {
			w.out.WriteString(cut(w.src, w.old[k-1].to, l.src.from))
			return
		}
	}
	n, start := 0, ""
	if i > 0 {
		prev := w.new[i-1]
		n = commonBoxes(prev.path, l.path)
		start = contPrefix(l.path[:n])
		w.out.WriteByte('\n')
		if blankBetween(prev, l, n) {
			w.out.WriteString(strings.TrimRight(start, " ") + "\n")
		}
	}
	for _, b := range l.path[n:] {
		start += b.open
	}
	// No space after an empty bullet, unless "\r\n" may follow: goldmark does not read "-\r\n"
	// as a bullet.
	if l.kind == leafText && len(l.units) == 0 && !w.windows {
		start = strings.TrimRight(start, " ")
	}
	w.out.WriteString(start)
}

// blankBetween reports whether a blank line goes between two leaves with n boxes in common.
func blankBetween(a, b *leaf, n int) bool {
	switch {
	case n < len(a.path) && n < len(b.path) && n > 0 && a.path[n].kind == 'l' && b.path[n].kind == 'l':
		return !b.path[n-1].tight // two items of one list
	case n == len(a.path) && n+1 < len(b.path) && n > 1 && a.path[n-1].kind == 'l':
		// A list inside an item, right under its text. Only some lists can interrupt text.
		list := b.path[n]
		return !a.path[n-2].tight || list.kind == 'q' || list.kind == 'o' && list.start != 1 || len(b.units) == 0
	}
	return true
}

func (w *writer) source(l *leaf, path []*box) string {
	return shift(cut(w.src, l.from, l.to), contPrefix(l.path), contPrefix(path))
}

// shift moves source lines from one container to another.
func shift(s, from, to string) string {
	if from == to {
		return s
	}
	ls := strings.Split(s, "\n")
	for i := 1; i < len(ls); i++ {
		rest, ok := strings.CutPrefix(ls[i], from)
		if !ok {
			rest = strings.TrimLeft(ls[i], "> ")
		}
		ls[i] = strings.TrimRight(to+rest, " ")
	}
	return strings.Join(ls, "\n")
}

func (w *writer) leaf(l *leaf) bool {
	switch {
	case l.kind == leafFixed:
		from := l.src
		for _, o := range w.old {
			if from == nil && o.kind == leafFixed && o.text == l.text {
				from = o
			}
		}
		if from == nil {
			return false
		}
		w.out.WriteString(w.source(from, l.path))
		return true
	case w.reuse < reuseNone && l.src != nil && l.src.content() == l.content():
		w.out.WriteString(w.source(l.src, l.path))
		return true
	case l.kind == leafCode:
		w.out.WriteString(w.code(l))
		return true
	}
	head, tail := "", ""
	if l.kind == leafHead {
		head = strings.Repeat("#", l.level) + " "
		if l.src != nil && w.reuse < reuseNone {
			head = cut(w.src, l.src.from, l.src.textFrom)
			tail = shift(cut(w.src, l.src.textTo, l.src.to), contPrefix(l.src.path), contPrefix(l.path))
		}
	}
	w.out.WriteString(head)
	s, ok := w.inline(l)
	w.out.WriteString(s + tail)
	return ok
}

// code writes a code block. Lines that did not change keep their source.
func (w *writer) code(l *leaf) string {
	lines := strings.Split(strings.TrimRight(l.text, "\n"), "\n")
	open, end, indent, char := "```"+l.lang, "```", "", "`"
	if o := l.src; o != nil && w.reuse == reuseAll {
		raw := strings.Split(cut(w.src, o.from, o.to), "\n")
		body := raw
		mark := strings.TrimLeft(raw[0], " ")
		if fenced := strings.HasPrefix(mark, "```") || strings.HasPrefix(mark, "~~~"); fenced {
			open, char = raw[0], mark[:1]
			indent = strings.Repeat(" ", len(raw[0])-len(mark))
			body, end = raw[1:], ""
			if n := len(raw) - 1; n > 0 && closeFenceRe.MatchString(raw[n]) && strings.TrimSpace(raw[n])[:1] == char {
				body, end = raw[1:n], raw[n]
			}
		} else {
			open, end, indent, char = "", "", "    ", ""
		}
		was := strings.Split(o.text, "\n")
		if o.text == "" {
			was = nil
		}
		if len(body) >= len(was) {
			keep := edges(len(was), len(lines), func(i, j int) bool { return was[i] == lines[j] })
			kept := map[int]string{}
			for _, p := range keep {
				kept[p[1]] = body[p[0]]
			}
			for i, s := range lines {
				if k, ok := kept[i]; ok {
					lines[i] = k
				} else if s != "" {
					lines[i] = indent + s
				}
			}
			lines = append(lines, body[len(was):]...) // blank lines at the end, which a page hides
		}
	}
	if char == "" {
		return strings.Join(lines, "\n")
	}
	mark := strings.TrimLeft(open, " ")
	size := len(mark) - len(strings.TrimLeft(mark, char))
	longest := 0
	for _, s := range lines {
		t := strings.TrimLeft(s, " ")
		longest = max(longest, len(t)-len(strings.TrimLeft(t, char)))
	}
	if longest >= size {
		more := strings.Repeat(char, longest+1-size)
		open = indent + more + mark
		if end != "" {
			at := len(end) - len(strings.TrimLeft(end, " "))
			end = end[:at] + more + end[at:]
		}
	}
	all := append([]string{open}, lines...)
	if end != "" {
		all = append(all, end)
	}
	return strings.Join(all, "\n")
}

// linkClose is what follows the text of the link that starts at unit i of l: the end of the
// current link it continues, which may hold a title or a reference. When all of its text is new,
// that is the end all current links to the address share, so that no title is borrowed.
func (w *writer) linkClose(l *leaf, i int) string {
	href := l.units[i].fmt.link
	link := func(u unit) *span {
		for _, s := range u.spans {
			if s.kind == 'a' && s.href == href {
				return s
			}
		}
		return nil
	}
	for k := i; k < len(l.units) && l.units[k].fmt.linked && l.units[k].fmt.link == href; k++ {
		if o, ok := w.from[spot{l, k}]; ok {
			if s := link(o.unit()); s != nil {
				return shift(s.close, contPrefix(o.leaf.path), contPrefix(l.path))
			}
		}
	}
	if w.closes == nil { // all of its text is new
		w.closes = map[string]string{}
		for _, o := range w.old {
			for _, u := range o.units {
				for _, s := range u.spans {
					if s.kind != 'a' {
						continue
					}
					end := shift(s.close, contPrefix(o.path), "")
					if was, ok := w.closes[s.href]; ok && was != end {
						end = ""
					}
					w.closes[s.href] = end
				}
			}
		}
	}
	if s := w.closes[href]; s != "" {
		return shift(s, "", contPrefix(l.path))
	}
	return "](" + destination(href) + ")"
}

// formatSpans are the spans that give unit i of l its format, taking those of near when they fit.
func (w *writer) formatSpans(l *leaf, i int, near ...[]*span) []*span {
	f := l.units[i].fmt
	want := map[byte]bool{'a': f.linked, 'b': f.bold, 'i': f.italic, 's': f.strike, 'c': f.code}
	var out, code []*span
	add := func(s *span) {
		want[s.kind] = false
		if s.kind == 'c' { // always innermost
			code = append(code, s)
		} else {
			out = append(out, s)
		}
	}
	for _, spans := range near {
		for _, s := range spans {
			if want[s.kind] && (s.kind != 'a' || s.href == f.link) {
				add(s)
			}
		}
	}
	if want['a'] {
		add(&span{kind: 'a', href: f.link, open: "[", close: w.linkClose(l, i)})
	}
	for _, s := range []span{
		{kind: 'b', open: "**", close: "**"},
		{kind: 'i', open: w.italic, close: w.italic},
		{kind: 's', open: "~~", close: "~~"},
		{kind: 'c', open: "`", close: "`"},
	} {
		if want[s.kind] {
			add(&s)
		}
	}
	return append(out, code...)
}

// spans decides the formatting marks around every unit of l.
func (w *writer) spans(l *leaf) [][]*span {
	out := make([][]*span, len(l.units))
	own := func(i int) (o spot, ok bool) { // the source's marks fit when the format is the same
		if i < 0 || i >= len(l.units) {
			return o, false
		}
		o, ok = w.from[spot{l, i}]
		return o, ok && w.reuse < reuseNone && o.leaf.solid && o.unit().fmt == l.units[i].fmt
	}
	joined := map[*span]*span{}
	for i := range l.units {
		var before, after []*span
		if i > 0 {
			before = out[i-1]
		}
		o, ok := own(i)
		if !ok {
			if next, ok := own(i + 1); ok {
				after = next.unit().spans
			}
			out[i] = w.formatSpans(l, i, before, after)
			continue
		}
		// Two pieces of one format that now touch become one piece: **a****b** is not bold.
		if p, ok := own(i - 1); !ok || p.leaf != o.leaf || p.index != o.index-1 {
			for _, s := range o.unit().spans {
				delete(joined, s)
				for _, t := range before {
					if t.kind == s.kind && t.href == s.href {
						joined[s] = t
					}
				}
			}
		}
		var now, rest []*span
		for _, s := range o.unit().spans {
			if t := joined[s]; t != nil {
				s = t
			}
			rest = append(rest, s)
		}
		for _, s := range before { // stay open in the order they were opened
			if hasSpan(rest, s) {
				now = append(now, s)
			}
		}
		for _, s := range rest {
			if !hasSpan(now, s) {
				now = append(now, s)
			}
		}
		out[i] = now
	}
	return out
}

// inline writes the text of l with its formatting.
func (w *writer) inline(l *leaf) (string, bool) {
	spans := w.spans(l)
	entity := map[int]bool{}
	if w.reuse > reuseAll {
		entity = w.entities(l, spans)
	}
	var b strings.Builder
	prefix := contPrefix(l.path)
	oneLine := w.cell || l.kind == leafHead
	lineStart := !oneLine
	var open []*span
	codeEnd := "" // closes the code span that is open
	for i := 0; i < len(l.units); i++ {
		u := l.units[i]
		n := 0
		for n < len(open) && n < len(spans[i]) && open[n] == spans[i][n] {
			n++
		}
		for k := len(open) - 1; k >= n; k-- {
			b.WriteString(w.closeOf(l, open[k], codeEnd))
		}
		open = open[:n:n]
		whole := false
		for _, s := range spans[i][n:] {
			if end := i + s.size; s.raw != "" && w.untouched(l, spans, i, s) {
				b.WriteString(s.raw)
				i, whole = end-1, true
				break
			}
			mark := s.open
			if s.kind == 'c' {
				mark, codeEnd = codeMarks(l, spans, i, len(open))
			}
			b.WriteString(mark)
			open = append(open, s)
		}
		if whole {
			lineStart = false
			continue
		}

		o, mapped := w.from[spot{l, i}]
		mapped = mapped && o.leaf.solid && o.unit().fmt.code == u.fmt.code
		raw := ""
		if mapped {
			raw = cut(w.src, o.unit().from, o.unit().to)
		}
		switch {
		case u.obj != "":
			if o, ok := w.from[spot{l, i}]; ok {
				raw = cut(w.src, o.unit().from, o.unit().to)
			} else if raw, ok = w.object(u.obj); !ok {
				return "", false
			}
			b.WriteString(raw)
			lineStart = false
		case u.space():
			switch wraps := strings.Contains(raw, "\n"); {
			case oneLine && wraps && (l.src == nil || l.src != o.leaf || w.reuse == reuseNone):
				b.WriteByte(' ')
			case mapped && w.reuse < reuseNone:
				b.WriteString(shift(raw, contPrefix(o.leaf.path), prefix))
				lineStart = wraps
			case u.text == "\n":
				b.WriteString("\\\n" + prefix)
				lineStart = true
			default:
				b.WriteByte(' ')
			}
		default:
			keep := mapped && w.reuse == reuseAll
			mark := -1
			// A line that looked like this before the edit was already read as text.
			if lineStart && len(spans[i]) == 0 && !(keep && w.startsLine(o) && w.sourceMark(o) >= 0) {
				mark = w.newMark(l, i)
			}
			lineStart = false
			switch {
			case keep:
				if mark == 0 && len(raw) == 1 {
					b.WriteByte('\\')
				}
				b.WriteString(raw)
			case u.fmt.code:
				if w.cell && u.text == "|" {
					b.WriteByte('\\')
				}
				b.WriteString(u.text)
			case entity[i]:
				r, _ := utf8.DecodeRuneInString(u.text)
				fmt.Fprintf(&b, "&#%d;", r)
			default:
				if mark == 0 || w.special(l, i) {
					b.WriteByte('\\')
				}
				b.WriteString(u.text)
			}
			if mark > 0 { // "1." at the start of a line: the digits, then the escaped mark
				for ; mark > 1; mark-- {
					i++
					b.WriteString(l.units[i].text)
				}
				i++
				b.WriteString("\\" + l.units[i].text)
			}
		}
	}
	for k := len(open) - 1; k >= 0; k-- {
		b.WriteString(w.closeOf(l, open[k], codeEnd))
	}
	return b.String(), true
}

// startsLine reports whether o is the first character of a line of its source.
func (w *writer) startsLine(o spot) bool {
	if o.index == 0 {
		return true
	}
	return w.wraps(o.leaf.units[o.index-1])
}

// object is the source of an object that was moved or copied.
func (w *writer) object(key string) (string, bool) {
	for _, l := range w.old {
		for _, u := range l.units {
			if u.obj == key {
				return cut(w.src, u.from, u.to), true
			}
		}
	}
	return "", false
}

// untouched reports whether all of s starts at unit i, as it was.
func (w *writer) untouched(l *leaf, spans [][]*span, i int, s *span) bool {
	if w.reuse == reuseNone || i+s.size > len(l.units) || i+s.size < len(l.units) && hasSpan(spans[i+s.size], s) {
		return false
	}
	first, ok := w.from[spot{l, i}]
	if !ok || first.index > 0 && hasSpan(first.leaf.units[first.index-1].spans, s) {
		return false
	}
	for k := 0; k < s.size; k++ {
		if o, ok := w.from[spot{l, i + k}]; !ok || o != (spot{first.leaf, first.index + k}) || !hasSpan(spans[i+k], s) || o.unit().fmt != l.units[i+k].fmt {
			return false
		}
	}
	return true
}

// closeOf closes s. codeEnd is what closes it when it is code.
func (w *writer) closeOf(l *leaf, s *span, codeEnd string) string {
	if s.kind == 'c' {
		return codeEnd
	}
	// A title underlined with "=" or "-" whose source is reused may go on over several lines.
	wrapped := l.kind == leafHead && l.src != nil && w.reuse < reuseNone &&
		strings.Contains(cut(w.src, l.src.textFrom, l.src.textTo), "\n")
	if s.kind == 'a' && (w.cell || l.kind == leafHead && !wrapped) {
		return oneLineEnd(s.close, s.href)
	}
	return s.close
}

var (
	titleRe = regexp.MustCompile(`[ \t\n>]["'(]`) // where the title of a link starts
	breakRe = regexp.MustCompile(`\n[ \t>]*`)     // with what a quote or list puts after it
)

// oneLineEnd is the end of a link without line breaks. A title that has one is given up.
func oneLineEnd(end, href string) string {
	if at := titleRe.FindStringIndex(end); at != nil {
		if title := strings.TrimRight(strings.TrimSuffix(end[at[1]-1:], ")"), " \t\n>"); strings.Contains(title, "\n") {
			return "](" + destination(href) + ")"
		}
	}
	return breakRe.ReplaceAllString(end, " ")
}

// codeMarks are the backticks around the code span that opens at unit i, depth marks deep:
// those of its source, or longer ones when the code contains them. The span lasts until it or
// a mark around it closes. Only those units are read, so that a run of code whose other
// formatting keeps changing is not read again each time it is opened.
func codeMarks(l *leaf, spans [][]*span, i, depth int) (string, string) {
	held := spans[i][:depth+1]
	s := held[depth]
	runs := map[int]bool{}
	run, longest := 0, 0
	first, last := "", ""
	for k := i; k < len(l.units) && len(spans[k]) > depth && slices.Equal(spans[k][:depth+1], held); k++ {
		last = l.units[k].text
		if k == i {
			first = last
		}
		if last == "`" {
			run++
			longest = max(longest, run)
			continue
		}
		runs[run] = true
		run = 0
	}
	runs[run] = true
	size := strings.Count(s.open, "`")
	edge := first == "`" || last == "`"
	if !runs[size] && (!edge || strings.HasSuffix(s.open, " ")) {
		return s.open, s.close
	}
	ticks, pad := strings.Repeat("`", longest+1), ""
	if edge {
		pad = " "
	}
	return ticks + pad, pad + ticks
}

// entities finds the letters that must be written as &#…; for the marks beside them to work:
// **a!**b is not bold, but **a!**&#98; is.
func (w *writer) entities(l *leaf, spans [][]*span) map[int]bool {
	out := map[int]bool{}
	marks := func(a, b []*span) (found bool, code bool) { // in a, not in b
		for _, s := range a {
			if !hasSpan(b, s) {
				found = found || s.kind == 'b' || s.kind == 'i' || s.kind == 's'
				code = code || s.kind == 'c' || s.kind == 'a'
			}
		}
		return found, code
	}
	word := func(i int) bool { return l.units[i].obj == "" && !l.units[i].space() && !isPunct(l.units[i].text) }
	for i := 1; i < len(l.units); i++ {
		if found, code := marks(spans[i], spans[i-1]); found && word(i-1) && !l.units[i-1].fmt.code && (code || !word(i)) {
			out[i-1] = true
		}
		if found, code := marks(spans[i-1], spans[i]); found && word(i) && !l.units[i].fmt.code && (code || !word(i-1)) {
			out[i] = true
		}
	}
	return out
}

var (
	lineMarkRe   = regexp.MustCompile(`^(?:#{1,6}(?: |$)|>|[-+*](?: |$)|(?:- *){3,}$|=+ *$|-+ *$|~~~|:?-+:? *\|)`)
	lineNumberRe = regexp.MustCompile(`^\d{1,9}[.)](?: |$)`)
)

// wraps reports whether the source of u goes on to another line.
func (w *writer) wraps(u unit) bool {
	return u.space() && strings.Contains(cut(w.src, u.from, u.to), "\n")
}

// sourceMark is lineMark for a line of the current source.
func (w *writer) sourceMark(o spot) int {
	return lineMark(o.leaf, o.index, func(k int) bool { return w.wraps(o.leaf.units[k]) })
}

// newMark is lineMark for a line about to be written, which ends where inline keeps a wrap.
func (w *writer) newMark(l *leaf, i int) int {
	return lineMark(l, i, func(k int) bool {
		o, ok := w.from[spot{l, k}]
		return ok && w.reuse < reuseNone && o.leaf.solid && o.unit().fmt.code == l.units[k].fmt.code && w.wraps(o.unit())
	})
}

// lineMark is the offset from unit i, the first of a line, of the character that would make the
// line something other than text, or -1. ends reports whether the line ends at a unit.
func lineMark(l *leaf, i int, ends func(k int) bool) int {
	// Most lines are told apart by their first character. Looking further only then, and only
	// to the end of the line, keeps a long paragraph from taking quadratic time.
	if !strings.ContainsAny(l.units[i].text, "#>-+*=~:0123456789") {
		return -1
	}
	var b strings.Builder
	for k := i; k < len(l.units); k++ {
		u := l.units[k]
		if u.text == "\n" || ends(k) {
			break
		}
		if u.obj != "" || u.fmt != (format{}) {
			b.WriteByte('x')
			break
		}
		b.WriteString(u.text)
	}
	if s := b.String(); lineMarkRe.MatchString(s) {
		return 0
	} else if lineNumberRe.MatchString(s) {
		return strings.IndexAny(s, ".)")
	}
	return -1
}

// special reports whether the plain character i would be read as markdown.
func (w *writer) special(l *leaf, i int) bool {
	near := func(k int) string {
		if k < 0 || k >= len(l.units) || l.units[k].obj != "" {
			return " "
		}
		return l.units[k].text
	}
	c, before, after := l.units[i].text, near(i-1), near(i+1)
	strict := w.reuse > reuseAll
	wordy := func(s string) bool { return s != " " && s != "\n" && !isPunct(s) }
	switch c {
	case "`", "[", "~":
		return true
	case "]":
		return strict || l.units[i].fmt.linked
	case "*":
		return strict || before != " " || after != " "
	case "_":
		return strict || !(wordy(before) && wordy(after)) && !(before == " " && after == " ")
	case "\\":
		return strict || isPunct(after) || after == "\n" || i+1 == len(l.units) || l.units[i+1].obj != "" || l.units[i].fmt != l.units[i+1].fmt
	case "<":
		return strict || after != " " && after != "="
	case "&":
		return strict || after == "#" || wordy(after)
	case "!":
		return strict && i+1 < len(l.units) && l.units[i+1].fmt.linked && !l.units[i].fmt.linked
	case "|":
		return strict || w.cell
	case "#": // the closing marks of a title
		if l.kind != leafHead {
			return false
		}
		if w.hashes != l {
			w.hashes, w.hashesFrom = l, len(l.units)
			for w.hashesFrom > 0 && l.units[w.hashesFrom-1].text == "#" {
				w.hashesFrom--
			}
		}
		return i >= w.hashesFrom
	case "@": // the rest would become links by themselves
		return !l.units[i].fmt.linked && wordy(after)
	case ":":
		return !l.units[i].fmt.linked && after == "/" && near(i+2) == "/"
	case ".":
		return !l.units[i].fmt.linked && strings.EqualFold(near(i-3)+near(i-2)+before, "www")
	}
	return false
}
