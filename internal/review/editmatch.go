package review

// maxMatchCells bounds the table of lcs. A bigger change counts as replaced whole, which only
// costs the source style of the replaced text. Unchanged leaves inside it can lose their source.
const maxMatchCells = 4_000_000

// lcs pairs equal elements of two sequences of n and m, in order, as many as it can.
func lcs(n, m int, eq func(i, j int) bool) [][2]int {
	var out [][2]int
	p := 0
	for p < n && p < m && eq(p, p) {
		out = append(out, [2]int{p, p})
		p++
	}
	s := 0
	for s < n-p && s < m-p && eq(n-1-s, m-1-s) {
		s++
	}
	if h, w := n-p-s, m-p-s; h > 0 && w > 0 && h*w <= maxMatchCells {
		t := make([]int32, (h+1)*(w+1))
		at := func(i, j int) *int32 { return &t[i*(w+1)+j] }
		for i := h - 1; i >= 0; i-- {
			for j := w - 1; j >= 0; j-- {
				if eq(p+i, p+j) {
					*at(i, j) = *at(i+1, j+1) + 1
				} else {
					*at(i, j) = max(*at(i+1, j), *at(i, j+1))
				}
			}
		}
		for i, j := 0, 0; i < h && j < w; {
			switch {
			case eq(p+i, p+j) && *at(i, j) == *at(i+1, j+1)+1:
				out = append(out, [2]int{p + i, p + j})
				i, j = i+1, j+1
			case *at(i+1, j) >= *at(i, j+1):
				i++
			default:
				j++
			}
		}
	}
	for ; s > 0; s-- {
		out = append(out, [2]int{n - s, m - s})
	}
	return out
}

// spot is a unit of a run of leaves; index -1 is the start of the leaf itself.
type spot struct {
	leaf  *leaf
	index int
}

func (s spot) unit() unit { return s.leaf.units[s.index] }

func spots(leaves []*leaf) []spot {
	var out []spot
	for _, l := range leaves {
		out = append(out, spot{l, -1})
		for i := range l.units {
			out = append(out, spot{l, i})
		}
	}
	return out
}

func sameSpot(a, b spot) bool {
	if a.index < 0 || b.index < 0 {
		return a.index == b.index && a.leaf.kind == b.leaf.kind && a.leaf.level == b.leaf.level &&
			(a.leaf.kind != leafFixed || a.leaf.text == b.leaf.text)
	}
	return a.unit().same(b.unit())
}

func letter(s spot) bool {
	return s.index >= 0 && s.unit().obj == "" && !s.unit().space() && !isPunct(s.unit().text)
}

// words cuts spots into words, so that a new word is not patched together from letters of the
// old one. Every other spot stands alone.
func words(ss []spot) [][]spot {
	var out [][]spot
	for i := 0; i < len(ss); {
		j := i + 1
		for letter(ss[i]) && j < len(ss) && letter(ss[j]) {
			j++
		}
		out = append(out, ss[i:j])
		i = j
	}
	return out
}

// origins maps each edited unit to the current one it is.
type origins map[spot]spot

// match finds what is left of the current leaves in the edited ones.
func match(old, new []*leaf) origins {
	from := origins{}
	pair := func(a, b []spot) { // the same number of spots
		for i := range a {
			from[b[i]] = a[i]
		}
	}
	compare := func(old, new []*leaf) {
		a, b := words(spots(old)), words(spots(new))
		same := func(x, y []spot) bool {
			if len(x) != len(y) {
				return false
			}
			for i := range x {
				if !sameSpot(x[i], y[i]) {
					return false
				}
			}
			return true
		}
		pairs := append(lcs(len(a), len(b), func(i, j int) bool { return same(a[i], b[j]) }), [2]int{len(a), len(b)})
		i, j := 0, 0
		for _, p := range pairs {
			// Between two kept words: letters typed into or deleted from a word.
			x, y := join(a[i:p[0]]), join(b[j:p[1]])
			for _, q := range edges(len(x), len(y), func(i, j int) bool { return sameSpot(x[i], y[j]) }) {
				from[y[q[1]]] = x[q[0]]
			}
			if p[0] < len(a) {
				pair(a[p[0]], b[p[1]])
			}
			i, j = p[0]+1, p[1]+1
		}
	}
	oldKeys, newKeys := contents(old), contents(new)
	pairs := append(lcs(len(old), len(new), func(i, j int) bool { return oldKeys[i] == newKeys[j] }), [2]int{len(old), len(new)})
	i, j := 0, 0
	for _, p := range pairs {
		compare(old[i:p[0]], new[j:p[1]])
		if p[0] < len(old) {
			pair(spots(old[p[0]:p[0]+1]), spots(new[p[1]:p[1]+1]))
		}
		i, j = p[0]+1, p[1]+1
	}

	// A leaf continues the one its text comes from. Only what that leaves over goes by where a leaf
	// starts (spot -1): a leaf deleted or added beside an edited one shares no text with it.
	taken := map[*leaf]bool{}
	for _, first := range []int{0, -1} {
		for _, l := range new {
			for i := first; i < len(l.units) && l.src == nil; i++ {
				o, ok := from[spot{l, i}]
				if !ok || i >= 0 && l.units[i].space() {
					continue
				}
				if l.like == nil {
					l.like = o.leaf
				}
				if !taken[o.leaf] && o.leaf.kind == l.kind && o.leaf.level == l.level {
					l.src = o.leaf
					taken[o.leaf] = true
				}
			}
		}
	}
	matchBoxes(new)
	return from
}

// matchBoxes finds the lists, items and quotes that the edited ones continue.
func matchBoxes(leaves []*leaf) {
	taken := map[*box]bool{}
	for _, exact := range []bool{true, false} {
		for _, l := range leaves {
			o := l.src
			if !exact {
				o = l.like
			}
			if o == nil {
				continue
			}
			for i := 0; i < len(l.path) && i < len(o.path) && l.path[i].kind == o.path[i].kind; i++ {
				b, p := l.path[i], o.path[i]
				if b.like == nil {
					b.like = p
				}
				if b.src == nil && !taken[p] {
					b.src = p
					taken[p] = true
				}
				if b.src != p {
					break
				}
			}
		}
	}
}

func contents(leaves []*leaf) []string {
	out := make([]string, len(leaves))
	for i, l := range leaves {
		out[i] = l.content()
	}
	return out
}

func join(ws [][]spot) []spot {
	var out []spot
	for _, w := range ws {
		out = append(out, w...)
	}
	return out
}

// edges pairs the common start and end of two sequences.
func edges(n, m int, eq func(i, j int) bool) [][2]int {
	var out [][2]int
	p := 0
	for ; p < n && p < m && eq(p, p); p++ {
		out = append(out, [2]int{p, p})
	}
	for s := 1; s <= n-p && s <= m-p && eq(n-s, m-s); s++ {
		out = append(out, [2]int{n - s, m - s})
	}
	return out
}
