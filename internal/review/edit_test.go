package review

import (
	"strings"
	"testing"
)

// editDoc has every construct the conversion knows, with unusual but valid source.
var editDoc = strings.Join([]string{
	"# A *title* #", "", "Set __ext__", "heading", "===", "",
	"One line\nwrapped `code ``x` and ``a`b`` \\*not\\* &amp; &copy; <b>raw</b>  \nhard\\\nbreak ~~gone~~ ~s~", "",
	"[in](u 'T') [full][r] [r][] [r] <http://a.b> https://x.yz/a ![p](a.png) [![q](b.png)](<c d>)", "",
	"* one\n  two\n  * nested **b**\n\n    second\n    ```go\n    x\n    ```\n* [ ] task\n* [x] done\n*", "",
	"1) a\n2) b", "",
	"> q *i*\n> wrapped\nlazy\n>\n> - in\n>   - deep\n>\n> | a | b |\n> |---|---|\n> | 1 | 2 |\n>\n> [r2]: v", "",
	"    indented\n      code", "",
	"~~~sh\necho\n\n~~~", "",
	"| a | `x\\|y` |\n|---|:-:|\n| *1* |\n| \\| | 4 |", "",
	"---", "", "[r]: http://ref.example 'Ref'",
}, "\n") + "\n"

func TestBlockSource(t *testing.T) {
	doc := "# T\r\n\r\na\r\nb\r\n\r\nlast"
	blocks, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"# T", "a\r\nb", "last"} {
		if got := BlockSource(doc, blocks[i]); got != want {
			t.Errorf("block %d is %q, want %q", i, got, want)
		}
	}
	if got := BlockSource(doc, Block{LineStart: 5, LineEnd: 9}); got != "" {
		t.Errorf("lines past the end give %q", got)
	}
}

func TestRenderEditedBlock(t *testing.T) {
	doc := "# T\n\nold [r]\n\nlast\n\n[r]: http://ref.example\n"
	images := map[string]ImageSource{"a.png": {URL: "/i/1", Width: 2, Height: 3}}
	b, err := RenderEditedBlock(doc, "b1", "one [r]\n\ntwo ![x](a.png)", images)
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != "b1" || b.Kind != "paragraph" || b.LineStart != 3 || b.LineEnd != 3 {
		t.Errorf("block is %+v", b)
	}
	for _, s := range []string{`<p>one <a href="http://ref.example">r</a></p>`, `<p>two <img class="review-img" src="/i/1"`} {
		if !strings.Contains(b.HTML, s) {
			t.Errorf("no %s in %s", s, b.HTML)
		}
	}
	if b, err = RenderEditedBlock(doc, "b1", "", nil); err != nil || b.ID != "b1" || b.HTML != "" {
		t.Errorf("a deleted block gives %+v, %v", b, err)
	}
	for _, id := range []string{"b9", "x", ""} {
		if _, err := RenderEditedBlock(doc, id, "a", nil); err == nil {
			t.Errorf("block %q was found", id)
		}
	}
}

func TestRenderEditedBlockUnchangedIsTheSame(t *testing.T) {
	blocks, err := Render(editDoc)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		got, err := RenderEditedBlock(editDoc, b.ID, BlockSource(editDoc, b), nil)
		if err != nil || got != b {
			t.Errorf("got %+v, %v\nwant %+v", got, err, b)
		}
	}
}
