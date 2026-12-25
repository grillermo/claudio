package review

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"regexp"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Limits of a document's images. The server enforces them; publishers check them first.
const (
	MaxImageBytes  = 5 << 20    // bytes of one file
	MaxImagePixels = 25_000_000 // width x height of one image, to protect the phone's memory
	MaxImages      = 20         // different images in one document
)

// What a reference points at, as RefKind reports it.
const (
	RefLocal = "local" // a file beside the document: uploaded and served by claudio-server
	RefWeb   = "web"   // http, https or //host: never downloaded, shown as a link
	RefData  = "data"  // data: inside the document itself
	RefOther = "other" // any other scheme, an anchor or nothing: rendered as goldmark does
)

// Two or more characters, so a Windows drive letter is not a scheme.
var schemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]+:`)

// RefKind classifies an image reference as written in the document.
func RefKind(ref string) string {
	switch scheme := strings.ToLower(schemeRe.FindString(ref)); {
	case scheme == "http:" || scheme == "https:" || strings.HasPrefix(ref, "//"):
		return RefWeb
	case scheme == "data:":
		return RefData
	case scheme != "" || ref == "" || strings.HasPrefix(ref, "#"):
		return RefOther
	}
	return RefLocal
}

// Image is one image reference of a document.
type Image struct {
	Ref  string // the destination as written, without <>; not percent-decoded
	Alt  string // plain text
	Kind string // Ref*
	Line int    // 1-based source line
}

// Images lists every image the page would show, in document order, repeats included. It reads
// the document with the page's parser: radio and checkbox fences are read, other code is not.
func Images(src string) []Image {
	b := []byte(src)
	ix := newLineIndex(b)
	var out []Image
	// walk adds the images under doc, which was parsed from source; line turns an offset in
	// source into a document line.
	walk := func(doc ast.Node, source []byte, line func(int) int) {
		_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if img, ok := n.(*ast.Image); ok && entering {
				ref := string(img.Destination)
				out = append(out, Image{Ref: ref, Alt: plainText(img, source), Kind: RefKind(ref), Line: line(img.Pos())})
				return ast.WalkSkipChildren, nil // images in alt text are not shown
			}
			return ast.WalkContinue, nil
		})
	}
	// part walks a piece of a question, rendered from markdown whose lines sit at offs in src.
	part := func(markdown string, offs []int) {
		s := []byte(markdown)
		walk(md.Parser().Parse(text.NewReader(s)), s, func(pos int) int {
			i := bytes.Count(s[:max(pos, 0)], []byte("\n"))
			return ix.of(offs[min(i, len(offs)-1)])
		})
	}
	doc := md.Parser().Parse(text.NewReader(b))
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if f, ok := n.(*ast.FencedCodeBlock); ok {
			if q, ok := parseQuestion(f, b); ok {
				textLines, options := questionParts(f, b)
				joined, offs := joinLines(textLines)
				lead := strings.Count(joined[:len(joined)-len(strings.TrimLeftFunc(joined, unicode.IsSpace))], "\n")
				if q.Text != "" {
					part(q.Text, offs[lead:])
				}
				for i, o := range options {
					_, offs := joinLines(o)
					part(optionMarkdown(q.Options[i]), offs)
				}
			}
			continue
		}
		walk(n, b, func(pos int) int { return ix.of(pos) })
	}
	return out
}

func joinLines(lines []fenceLine) (string, []int) {
	s := make([]string, len(lines))
	offs := make([]int, len(lines))
	for i, l := range lines {
		s[i], offs[i] = l.text, l.off
	}
	return strings.Join(s, "\n"), offs
}

// plainText is the text under n with escapes and entities resolved: an image's alt text.
func plainText(n ast.Node, source []byte) string {
	var b strings.Builder
	var add func(ast.Node)
	add = func(n ast.Node) {
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			switch t := c.(type) {
			case *ast.Text:
				v := t.Segment.Value(source)
				if !t.IsRaw() {
					v = util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(v)))
				}
				b.Write(v)
				if t.SoftLineBreak() || t.HardLineBreak() {
					b.WriteByte(' ')
				}
			case *ast.AutoLink:
				b.Write(t.Label(source))
			case *ast.String:
				b.Write(t.Value)
			default:
				add(c)
			}
		}
	}
	add(n)
	return b.String()
}

// CheckImage accepts the bytes of a PNG or JPEG within the limits and reports their type and
// size. It reads the header only.
func CheckImage(data []byte) (mime string, width, height int, err error) {
	if len(data) == 0 {
		return "", 0, 0, errors.New("image is empty")
	}
	if len(data) > MaxImageBytes {
		return "", 0, 0, fmt.Errorf("image is over %d MiB", MaxImageBytes>>20)
	}
	var cfg image.Config
	switch mime = ImageType(data); mime {
	case "image/png":
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case "image/jpeg":
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
	default:
		return "", 0, 0, errors.New("not a PNG or JPEG image")
	}
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		return "", 0, 0, errors.New("not a PNG or JPEG image")
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return "", 0, 0, fmt.Errorf("image is %dx%d, over %d megapixels", cfg.Width, cfg.Height, MaxImagePixels/1_000_000)
	}
	return mime, cfg.Width, cfg.Height, nil
}

// ImageType is "image/png", "image/jpeg" or "", by the first bytes.
func ImageType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	}
	return ""
}
