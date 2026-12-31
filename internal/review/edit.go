package review

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// ErrUnconvertible is wrapped by ConvertEdit when no markdown gives what the page shows.
var ErrUnconvertible = errors.New("the edited text cannot be written as markdown")

// Edit replaces one top-level block of a document. Quote is the block's markdown (BlockSource)
// and Body its new markdown; an empty Body deletes the block. Lines are 1-based, inclusive.
type Edit struct {
	LineStart, LineEnd int
	Quote, Body        string
}

// BlockSource is the markdown of block b of doc: its lines, without the last line ending.
func BlockSource(doc string, b Block) string {
	ix := newLineIndex([]byte(doc))
	if doc == "" || b.LineStart < 1 || b.LineEnd > ix.count || b.LineEnd < b.LineStart {
		return ""
	}
	from := ix.starts[b.LineStart-1]
	return trimEnding(doc[from : ix.starts[b.LineEnd-1]+len(ix.text(b.LineEnd))])
}

func trimEnding(s string) string { return strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r") }

func lineEnding(s string) string {
	if strings.Contains(s, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func unixLines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// RenderEditedBlock renders markdown in place of block blockID of doc. The result keeps the
// block's id, kind, level and lines, also when markdown holds several paragraphs. Its HTML is
// "" when nothing is left to show.
func RenderEditedBlock(doc, blockID, markdown string, images map[string]ImageSource) (Block, error) {
	blocks, err := Render(doc)
	if err != nil {
		return Block{}, err
	}
	i := BlockNumber(blockID)
	if i < 0 || i >= len(blocks) {
		return Block{}, fmt.Errorf("no block %q", blockID)
	}
	b := blocks[i]
	b.Question = nil
	b.HTML, err = newConverter(doc, images).render(markdown)
	return b, err
}

func joinHTML(blocks []Block) string {
	var out []string
	for _, b := range blocks {
		if b.HTML != "" {
			out = append(out, b.HTML)
		}
	}
	return strings.Join(out, "\n")
}

// converter parses and renders pieces of one document, with the document's link definitions.
type converter struct {
	md   goldmark.Markdown
	refs []parser.Reference
	crlf bool // the edited block is written with Windows line endings
	// windows is set when the document or the block has a Windows line ending anywhere, so
	// that one may follow whatever is written.
	windows bool
}

func newConverter(doc string, images map[string]ImageSource) converter {
	pc := parser.NewContext()
	md.Parser().Parse(text.NewReader([]byte(doc)), parser.WithContext(pc))
	return converter{md: newMarkdown(images), refs: pc.References()}
}

func (c converter) context() parser.Context {
	pc := parser.NewContext()
	for _, r := range c.refs {
		pc.AddReference(r)
	}
	return pc
}

func (c converter) parse(src []byte) ast.Node {
	return c.md.Parser().Parse(text.NewReader(src), parser.WithContext(c.context()))
}

func (c converter) html(src []byte, n ast.Node) string {
	var b bytes.Buffer
	if c.md.Renderer().Render(&b, src, n) != nil {
		return ""
	}
	return b.String()
}

func (c converter) render(markdown string) (string, error) {
	blocks, err := renderBlocks(markdown, c.md, c.context())
	return joinHTML(blocks), err
}

// page is markdown as the page's reader sees it.
func (c converter) page(markdown string) ([]*leaf, error) {
	h, err := c.render(markdown)
	if err != nil {
		return nil, err
	}
	return readPage(h)
}
