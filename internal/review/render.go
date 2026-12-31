// Package review turns a markdown document into the pieces the review page and the task
// system need: top-level blocks with source line ranges, section ranges, the Plannotator-style
// feedback export and a line diff. It has no store, HTTP or model dependency.
package review

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// Raw HTML stays off (goldmark's default): it is replaced by an HTML comment, and links with
// unsafe schemes such as javascript: are blanked. Do not add html.WithUnsafe().
var md = goldmark.New(goldmark.WithExtensions(extension.GFM))

// Block is one top-level markdown block, the unit annotations anchor to.
type Block struct {
	ID        string `json:"id"`              // "b0", "b1", ... in document order
	Kind      string `json:"kind"`            // heading | paragraph | list | code | table | quote | rule | question
	Level     int    `json:"level,omitempty"` // heading level 1-6
	LineStart int    `json:"line_start"`      // 1-based source lines, inclusive
	LineEnd   int    `json:"line_end"`
	HTML      string `json:"html"`

	// Question is set on a question block (questions.go).
	Question *Question `json:"-"`
}

var closeFenceRe = regexp.MustCompile("^\\s{0,3}(`{3,}|~{3,})\\s*$")

// Render splits src into its top-level blocks.
//
// goldmark gives a source position only to some nodes, so a block starts at the first source
// line of its first descendant that has one (a fenced block starts one line earlier, at its
// opening fence). A block with no such anchor (a thematic break, an empty bullet) starts at the
// position goldmark gives the block itself. A block ends on the last non-blank line before
// the next block starts, which also takes in lines goldmark drops, like a table's delimiter row.
func Render(src string) ([]Block, error) { return RenderImages(src, nil) }

// RenderImages is Render for a document with stored images, keyed by the reference as written.
// A local reference that is not in stored renders as an "image not available" box.
func RenderImages(src string, stored map[string]ImageSource) ([]Block, error) {
	return renderBlocks(src, newMarkdown(stored), parser.NewContext())
}

// renderBlocks renders src with m. pc may bring link definitions from elsewhere.
func renderBlocks(src string, m goldmark.Markdown, pc parser.Context) ([]Block, error) {
	b := []byte(src)
	doc := md.Parser().Parse(text.NewReader(b), parser.WithContext(pc))
	ix := newLineIndex(b)

	type span struct {
		node        ast.Node
		start, last int
	}
	var spans []span
	prevLast := 0
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		start := firstLine(n, ix)
		if pos := n.Pos(); pos >= 0 && (start == 0 || ix.of(pos) < start) {
			start = ix.of(pos) // a rule, or a list or quote that starts with an empty line
		}
		if start == 0 {
			start = ix.nextNonBlank(prevLast + 1)
		}
		last := max(lastLine(n, ix), start)
		if _, ok := n.(*ast.FencedCodeBlock); ok && last+1 <= ix.count && closeFenceRe.Match(ix.text(last+1)) {
			last++
		}
		spans = append(spans, span{n, start, last})
		prevLast = last
	}

	blocks := make([]Block, 0, len(spans))
	for i, sp := range spans {
		end := ix.count
		if i+1 < len(spans) {
			end = spans[i+1].start - 1
		}
		for end > sp.last && ix.blank(end) {
			end--
		}
		end = max(end, sp.last)

		var buf bytes.Buffer
		if err := m.Renderer().Render(&buf, b, sp.node); err != nil {
			return nil, err
		}
		blk := Block{
			ID:        fmt.Sprintf("b%d", i),
			Kind:      kindOf(sp.node),
			LineStart: sp.start,
			LineEnd:   end,
			HTML:      strings.TrimSpace(buf.String()),
		}
		if h, ok := sp.node.(*ast.Heading); ok {
			blk.Level = h.Level
		}
		if f, ok := sp.node.(*ast.FencedCodeBlock); ok {
			if q, ok := parseQuestion(f, b); ok {
				q.Block, q.LineStart, q.LineEnd = blk.ID, blk.LineStart, blk.LineEnd
				form, err := q.html(m)
				if err != nil {
					return nil, err
				}
				blk.Kind, blk.HTML, blk.Question = kindQuestion, form, &q
			}
		}
		blocks = append(blocks, blk)
	}
	return blocks, nil
}

func kindOf(n ast.Node) string {
	switch n.(type) {
	case *ast.Heading:
		return "heading"
	case *ast.List:
		return "list"
	case *ast.FencedCodeBlock, *ast.CodeBlock:
		return "code"
	case *extast.Table:
		return "table"
	case *ast.Blockquote:
		return "quote"
	case *ast.ThematicBreak:
		return "rule"
	default:
		return "paragraph"
	}
}

// firstLine is the 1-based line where n starts, or 0 when no descendant carries a position.
func firstLine(n ast.Node, ix *lineIndex) int {
	if n.Type() == ast.TypeBlock { // Lines() panics on inline nodes
		if l := n.Lines(); l.Len() > 0 {
			ln := ix.of(l.At(0).Start)
			if _, ok := n.(*ast.FencedCodeBlock); ok {
				ln-- // Lines() holds the content only; the opening fence is the line above
			}
			return ln
		}
	}
	if t, ok := n.(*ast.Text); ok {
		return ix.of(t.Segment.Start)
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if ln := firstLine(c, ix); ln > 0 {
			return ln
		}
	}
	return 0
}

// lastLine is the last line holding text of n or any descendant, or 0.
func lastLine(n ast.Node, ix *lineIndex) int {
	last := 0
	if n.Type() == ast.TypeBlock {
		if l := n.Lines(); l.Len() > 0 {
			seg := l.At(l.Len() - 1)
			last = ix.of(max(seg.Start, seg.Stop-1))
		}
	}
	if t, ok := n.(*ast.Text); ok {
		last = max(last, ix.of(max(t.Segment.Start, t.Segment.Stop-1)))
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		last = max(last, lastLine(c, ix))
	}
	return last
}

type lineIndex struct {
	src    []byte
	starts []int // byte offset of each line start
	count  int   // number of lines; a final "\n" does not open another one
}

func newLineIndex(src []byte) *lineIndex {
	ix := &lineIndex{src: src, starts: []int{0}}
	for i, c := range src {
		if c == '\n' && i+1 < len(src) {
			ix.starts = append(ix.starts, i+1)
		}
	}
	ix.count = len(ix.starts)
	return ix
}

// of returns the 1-based line containing byte offset off.
func (ix *lineIndex) of(off int) int {
	return sort.Search(len(ix.starts), func(i int) bool { return ix.starts[i] > off })
}

func (ix *lineIndex) text(line int) []byte {
	from := ix.starts[line-1]
	to := len(ix.src)
	if line < len(ix.starts) {
		to = ix.starts[line]
	}
	return ix.src[from:to]
}

func (ix *lineIndex) blank(line int) bool { return len(bytes.TrimSpace(ix.text(line))) == 0 }

func (ix *lineIndex) nextNonBlank(from int) int {
	for l := from; l <= ix.count; l++ {
		if !ix.blank(l) {
			return l
		}
	}
	return ix.count
}
