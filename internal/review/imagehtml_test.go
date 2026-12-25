package review

import (
	"regexp"
	"strings"
	"testing"
)

func TestRenderImages(t *testing.T) {
	src := "![A \"x\" & y](a.png)\n\n![gone](gone.png)\n\n![site](https://x.test/w.png?a=1&b=2) [![in](https://x.test/i.png)](https://x.test)\n\n" +
		"![d](data:image/png;base64,AAAA)\n\n![bad](javascript:alert)\n\n```radio\nPick\n- ![one](a.png)\n- two\n```\n"
	blocks, err := RenderImages(src, map[string]ImageSource{"a.png": {URL: "/api/review-images/abc", Width: 30, Height: 20}})
	if err != nil {
		t.Fatal(err)
	}
	img := `<img class="review-img" src="/api/review-images/abc" alt="%s" data-ref="a.png" width="30" height="20" loading="lazy">`
	for i, want := range []string{
		"<p>" + strings.Replace(img, "%s", "A &#34;x&#34; &amp; y", 1) + "</p>",
		`<p><span class="img-missing" role="img" aria-label="gone" data-alt="gone" data-ref="gone.png"></span></p>`,
		`<p><a class="img-web" href="https://x.test/w.png?a=1&amp;b=2" data-alt="site" aria-label="site"></a> ` +
			`<a href="https://x.test"><span class="img-web" data-alt="in" aria-label="in" role="img"></span></a></p>`,
		`<p><img src="data:image/png;base64,AAAA" alt="d"></p>`,
		`<p><img src="" alt="bad"></p>`,
	} {
		if blocks[i].HTML != want {
			t.Errorf("block %d:\n got %s\nwant %s", i, blocks[i].HTML, want)
		}
	}
	if want := strings.Replace(img, "%s", "one", 1); !strings.Contains(blocks[5].HTML, want) {
		t.Errorf("option lacks the image:\n%s", blocks[5].HTML)
	}
	// Render has no stored images, so a local reference is missing.
	plain, err := Render("![one](a.png)")
	if err != nil || !strings.Contains(plain[0].HTML, `class="img-missing"`) {
		t.Fatalf("Render: %v %+v", err, plain)
	}
}

// Comment offsets are counted in a block's text, so no image form may add any.
func TestRenderedImagesAddNoText(t *testing.T) {
	tags := regexp.MustCompile(`<[^>]*>`)
	for _, stored := range []map[string]ImageSource{nil, {"a.png": {URL: "/u", Width: 1, Height: 1}}} {
		blocks, err := RenderImages("before ![alt a](a.png) ![alt w](https://x.test/w.png) after", stored)
		if err != nil {
			t.Fatal(err)
		}
		if got := tags.ReplaceAllString(blocks[0].HTML, ""); got != "before   after" {
			t.Errorf("text = %q", got)
		}
	}
}
