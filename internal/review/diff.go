package review

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	OpEqual = "equal"
	OpAdd   = "add"
	OpDel   = "del"
)

// maxDiffCells bounds the LCS table (int32 cells, so 4 MB). A change bigger than that in the
// middle of the document, after trimming common head and tail, is reported as delete-all then
// add-all instead of spending memory on an exact diff.
const maxDiffCells = 1_000_000

// Hunk is a run of consecutive lines with the same Op. OldStart and NewStart are the 1-based
// line numbers of its first line in the old and the new text (for an add hunk, OldStart is the
// old line the insertion lands before; for a del hunk, NewStart is the new line after it).
type Hunk struct {
	Op       string   `json:"op"`
	OldStart int      `json:"old_start"`
	NewStart int      `json:"new_start"`
	Lines    []string `json:"lines"`
}

type edit struct{ op, line string }

// Diff is a line diff of oldText against newText.
func Diff(oldText, newText string) []Hunk {
	a, b := splitLines(oldText), splitLines(newText)
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	var edits []edit
	for _, l := range a[:p] {
		edits = append(edits, edit{OpEqual, l})
	}
	ma, mb := a[p:len(a)-s], b[p:len(b)-s]
	if len(ma)*len(mb) > maxDiffCells {
		for _, l := range ma {
			edits = append(edits, edit{OpDel, l})
		}
		for _, l := range mb {
			edits = append(edits, edit{OpAdd, l})
		}
	} else {
		edits = append(edits, lcsEdits(ma, mb)...)
	}
	for _, l := range a[len(a)-s:] {
		edits = append(edits, edit{OpEqual, l})
	}
	return group(edits)
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

func lcsEdits(a, b []string) []edit {
	n, m := len(a), len(b)
	dp := make([][]int32, n+1) // dp[i][j] = LCS length of a[i:] and b[j:]
	for i := range dp {
		dp[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				dp[i][j] = dp[i+1][j+1] + 1
			case dp[i+1][j] >= dp[i][j+1]:
				dp[i][j] = dp[i+1][j]
			default:
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var out []edit
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			out = append(out, edit{OpEqual, a[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			out = append(out, edit{OpDel, a[i]})
			i++
		default:
			out = append(out, edit{OpAdd, b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, edit{OpDel, a[i]})
	}
	for ; j < m; j++ {
		out = append(out, edit{OpAdd, b[j]})
	}
	return out
}

func group(edits []edit) []Hunk {
	out := []Hunk{}
	oldNo, newNo := 1, 1
	for _, e := range edits {
		if n := len(out); n == 0 || out[n-1].Op != e.op {
			out = append(out, Hunk{Op: e.op, OldStart: oldNo, NewStart: newNo})
		}
		h := &out[len(out)-1]
		h.Lines = append(h.Lines, e.line)
		if e.op != OpAdd {
			oldNo++
		}
		if e.op != OpDel {
			newNo++
		}
	}
	return out
}

// DiffSummary counts the change and names the sections it touches.
type DiffSummary struct {
	Added, Removed int
	Headings       []string // headings the changed lines sit under, in order of first change
	ImagesChanged  int      // set by the caller, from ChangedImages
}

var (
	headRe  = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$`)
	fenceRe = regexp.MustCompile("^\\s{0,3}(```|~~~)")
)

// Summarize compares two versions. A changed line belongs to the nearest heading above it in
// its own version (old text for removed lines, new text for added ones); `#` lines inside code
// fences are not headings.
func Summarize(oldText, newText string) DiffSummary {
	oldHeads := headingsPerLine(splitLines(oldText))
	newHeads := headingsPerLine(splitLines(newText))
	var s DiffSummary
	seen := map[string]bool{}
	note := func(h string) {
		if h != "" && !seen[h] {
			seen[h] = true
			s.Headings = append(s.Headings, h)
		}
	}
	for _, h := range Diff(oldText, newText) {
		for k := range h.Lines {
			switch h.Op {
			case OpAdd:
				s.Added++
				note(newHeads[h.NewStart-1+k])
			case OpDel:
				s.Removed++
				note(oldHeads[h.OldStart-1+k])
			}
		}
	}
	return s
}

func headingsPerLine(lines []string) []string {
	out := make([]string, len(lines))
	cur, fence := "", ""
	for i, l := range lines {
		if m := fenceRe.FindStringSubmatch(l); m != nil {
			if fence == "" {
				fence = m[1]
			} else if fence == m[1] {
				fence = ""
			}
		} else if fence == "" {
			if m := headRe.FindStringSubmatch(l); m != nil {
				cur = m[1]
			}
		}
		out[i] = cur
	}
	return out
}

// ChangedImages counts the references whose image differs between two versions, each a map
// from reference to file hash. A reference only one version has counts too.
func ChangedImages(old, new map[string]string) int {
	n := 0
	for ref, hash := range new {
		if old[ref] != hash {
			n++
		}
	}
	for ref := range old {
		if _, ok := new[ref]; !ok {
			n++
		}
	}
	return n
}

// String is the push subtitle and the change banner: "+18 / -7 lines across 3 sections".
func (s DiffSummary) String() string {
	var parts []string
	if s.Added != 0 || s.Removed != 0 {
		lines := fmt.Sprintf("+%d / -%d lines", s.Added, s.Removed)
		switch n := len(s.Headings); n {
		case 0:
		case 1:
			lines += " across 1 section"
		default:
			lines += fmt.Sprintf(" across %d sections", n)
		}
		parts = append(parts, lines)
	}
	switch s.ImagesChanged {
	case 0:
	case 1:
		parts = append(parts, "1 image changed")
	default:
		parts = append(parts, fmt.Sprintf("%d images changed", s.ImagesChanged))
	}
	if len(parts) == 0 {
		return "no changes"
	}
	return strings.Join(parts, ", ")
}
