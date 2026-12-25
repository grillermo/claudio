package review

import (
	"fmt"
	stdhtml "html"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

// ImageSource is where the page gets a stored image from.
type ImageSource struct {
	URL           string
	Width, Height int
}

// newMarkdown is md with images drawn from stored, keyed by the reference as written.
func newMarkdown(stored map[string]ImageSource) goldmark.Markdown {
	return goldmark.New(goldmark.WithExtensions(extension.GFM),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(imageRenderer(stored), 100))))
}

// imageRenderer replaces goldmark's <img> renderer. The boxes for missing and web images are
// empty elements labelled by CSS from data-alt: comment offsets count the block's text.
type imageRenderer map[string]ImageSource

func (r imageRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindImage, r.render)
}

func (r imageRenderer) render(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Image)
	ref := string(n.Destination)
	alt := stdhtml.EscapeString(plainText(n, source))
	href := util.URLEscape(n.Destination, true)
	switch RefKind(ref) {
	case RefLocal:
		if s, ok := r[ref]; ok {
			fmt.Fprintf(w, `<img class="review-img" src="%s" alt="%s" data-ref="%s" width="%d" height="%d" loading="lazy">`,
				stdhtml.EscapeString(s.URL), alt, stdhtml.EscapeString(ref), s.Width, s.Height)
			break
		}
		fmt.Fprintf(w, `<span class="img-missing" role="img" aria-label="%s" data-alt="%s" data-ref="%s"></span>`,
			alt, alt, stdhtml.EscapeString(ref))
	case RefWeb:
		if insideLink(n) { // links do not nest
			fmt.Fprintf(w, `<span class="img-web" data-alt="%s" aria-label="%s" role="img"></span>`, alt, alt)
			break
		}
		fmt.Fprintf(w, `<a class="img-web" href="%s" data-alt="%s" aria-label="%s"></a>`, util.EscapeHTML(href), alt, alt)
	default: // goldmark's own <img>
		_, _ = w.WriteString(`<img src="`)
		if !html.IsDangerousURL(href) {
			_, _ = w.Write(util.EscapeHTML(href))
		}
		fmt.Fprintf(w, `" alt="%s"`, alt)
		if n.Title != nil {
			_, _ = w.WriteString(` title="`)
			html.DefaultWriter.Write(w, n.Title)
			_ = w.WriteByte('"')
		}
		_ = w.WriteByte('>')
	}
	return ast.WalkSkipChildren, nil
}

func insideLink(n ast.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if _, ok := p.(*ast.Link); ok {
			return true
		}
	}
	return false
}
