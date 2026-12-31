package review

import (
	"fmt"
	"regexp"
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

	index   map[*leaf]int // of old
	changed map[*box]bool // items whose marker differs from their source
	out     strings.Builder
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
	if l.kind == leafText && len(l.units) == 0 { // no space after an empty bullet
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

// formatSpans are the spans that give format f, taking those of near when they fit.
func (w *writer) formatSpans(f format, near ...[]*span) []*span {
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
	for _, s := range []span{
		{kind: 'a', href: f.link, open: "[", close: "](" + destination(f.link) + ")"},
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
	for i, u := range l.units {
		var before, after []*span
		if i > 0 {
			before = out[i-1]
		}
		o, ok := own(i)
		if !ok {
			if next, ok := own(i + 1); ok {
				after = next.unit().spans
			}
			out[i] = w.formatSpans(u.fmt, before, after)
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
	for i := 0; i < len(l.units); i++ {
		u := l.units[i]
		n := 0
		for n < len(open) && n < len(spans[i]) && open[n] == spans[i][n] {
			n++
		}
		for k := len(open) - 1; k >= n; k-- {
			b.WriteString(w.closeOf(l, spans, i, open[k]))
		}
		open = open[:n:n]
		whole := false
		for _, s := range spans[i][n:] {
			if end := i + s.size; s.raw != "" && w.untouched(l, spans, i, s) {
				b.WriteString(s.raw)
				i, whole = end-1, true
				break
			}
			b.WriteString(w.openOf(l, spans, i, s))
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
			if lineStart && len(spans[i]) == 0 && !(keep && w.startsLine(o) && lineMark(o.leaf, o.index) >= 0) {
				mark = lineMark(l, i)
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
		b.WriteString(w.closeOf(l, spans, len(l.units), open[k]))
	}
	return b.String(), true
}

// startsLine reports whether o is the first character of a line of its source.
func (w *writer) startsLine(o spot) bool {
	if o.index == 0 {
		return true
	}
	p := o.leaf.units[o.index-1]
	return p.space() && strings.Contains(cut(w.src, p.from, p.to), "\n")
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

func (w *writer) openOf(l *leaf, spans [][]*span, i int, s *span) string {
	if s.kind != 'c' {
		return s.open
	}
	open, _ := codeMarks(l, spans, i, s)
	return open
}

// closeOf closes s, whose last unit is i-1.
func (w *writer) closeOf(l *leaf, spans [][]*span, i int, s *span) string {
	if s.kind != 'c' {
		return s.close
	}
	for i--; i > 0 && hasSpan(spans[i-1], s); i-- {
	}
	_, end := codeMarks(l, spans, i, s)
	return end
}

// codeMarks are the backticks around the code that starts at unit i: those of s, or longer ones
// when the code contains them.
func codeMarks(l *leaf, spans [][]*span, i int, s *span) (string, string) {
	runs := map[int]bool{}
	run, longest := 0, 0
	first, last := "", ""
	for k := i; k < len(l.units) && hasSpan(spans[k], s); k++ {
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

// lineMark is the offset from unit i, the first of a line, of the character that would make the
// line something other than text, or -1.
func lineMark(l *leaf, i int) int {
	var b strings.Builder
	for _, u := range l.units[i:] {
		if u.text == "\n" {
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
		for k := i; k < len(l.units); k++ {
			if l.units[k].text != "#" {
				return false
			}
		}
		return true
	case "@": // the rest would become links by themselves
		return !l.units[i].fmt.linked && wordy(after)
	case ":":
		return !l.units[i].fmt.linked && after == "/" && near(i+2) == "/"
	case ".":
		return !l.units[i].fmt.linked && strings.EqualFold(near(i-3)+near(i-2)+before, "www")
	}
	return false
}
