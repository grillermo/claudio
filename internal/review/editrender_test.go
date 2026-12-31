package review

import "testing"

func TestEditRenderer(t *testing.T) {
	doc := "# T\n\nSee [the docs][d] and ![a](a.png).\n\n[d]: https://example.com\n"
	images := map[string]ImageSource{"a.png": {URL: "/i/1", Width: 2, Height: 3}}
	render := EditRenderer(doc, images)
	for _, markdown := range []string{"Now [here][d], ![a](a.png).", "One.\n\nTwo.", ""} {
		want, err := RenderEditedBlock(doc, "b1", markdown, images)
		if err != nil {
			t.Fatal(err)
		}
		got, err := render(markdown)
		if err != nil || got != want.HTML {
			t.Errorf("%q: got %q (%v), want %q", markdown, got, err, want.HTML)
		}
	}
	if got, err := render(""); err != nil || got != "" {
		t.Errorf("empty: %q %v", got, err)
	}
}
