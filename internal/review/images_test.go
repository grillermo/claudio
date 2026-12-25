package review

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"reflect"
	"strings"
	"testing"
)

// Line numbers are in the comments; the tests assert them.
var imageDoc = strings.Join([]string{
	"# Title ![head](h.png)",                 // 1
	"",                                       // 2
	"Words and ![](a.png) then",              // 3
	"![two **words** &amp; more](<b c.png>)", // 4
	"",                                       // 5
	"- item",                                 // 6
	"",                                       // 7
	"  ![ref style][r]",                      // 8
	"",                                       // 9
	"| t |",                                  // 10
	"|---|",                                  // 11
	"| ![cell](my%20t.png) |",                // 12
	"",                                       // 13
	"```md",                                  // 14
	"![code](no.png)",                        // 15
	"```",                                    // 16
	"",                                       // 17
	"```radio",                               // 18
	"",                                       // 19
	"Which? ![q](q.png)",                     // 20
	"- **A** ![a](opt-a.png)",                // 21
	"- **B**",                                // 22
	"  More.",                                // 23
	"",                                       // 24
	"  ![b](opt-b.png)",                      // 25
	"```",                                    // 26
	"",                                       // 27
	"`![span](no.png)` ![w](https://x.test/w.png) ![d](data:image/png;base64,AAAA) ![a](a.png)", // 28
	"",             // 29
	"[r]: ref.png", // 30
}, "\n") + "\n"

func TestImages(t *testing.T) {
	want := []Image{
		{"h.png", "head", RefLocal, 1},
		{"a.png", "", RefLocal, 3},
		{"b c.png", "two words & more", RefLocal, 4},
		{"ref.png", "ref style", RefLocal, 8},
		{"my%20t.png", "cell", RefLocal, 12},
		{"q.png", "q", RefLocal, 20},
		{"opt-a.png", "a", RefLocal, 21},
		{"opt-b.png", "b", RefLocal, 25},
		{"https://x.test/w.png", "w", RefWeb, 28},
		{"data:image/png;base64,AAAA", "d", RefData, 28},
		{"a.png", "a", RefLocal, 28},
	}
	if got := Images(imageDoc); !reflect.DeepEqual(got, want) {
		t.Fatalf("Images:\n got %+v\nwant %+v", got, want)
	}
	// A fence that is not a question is code.
	if got := Images("```radio\nOne option ![x](x.png)\n- a\n```\n"); got != nil {
		t.Fatalf("incomplete question: %+v", got)
	}
}

func TestRefKind(t *testing.T) {
	for ref, want := range map[string]string{
		"images/a.png": RefLocal, "/tmp/a.png": RefLocal, "C:/a.png": RefLocal,
		"HTTP://x/a.png": RefWeb, "https://x/a.png": RefWeb, "//x/a.png": RefWeb,
		"data:image/png;base64,AA": RefData,
		"file:///a.png":            RefOther, "javascript:alert(1)": RefOther, "#top": RefOther, "": RefOther,
	} {
		if got := RefKind(ref); got != want {
			t.Errorf("RefKind(%q) = %q, want %q", ref, got, want)
		}
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCheckImage(t *testing.T) {
	mime, w, h, err := CheckImage(pngBytes(t, 3, 2))
	if err != nil || mime != "image/png" || w != 3 || h != 2 {
		t.Fatalf("png: %s %dx%d %v", mime, w, h, err)
	}
	var j bytes.Buffer
	if err := jpeg.Encode(&j, image.NewGray(image.Rect(0, 0, 4, 5)), nil); err != nil {
		t.Fatal(err)
	}
	if mime, w, h, err = CheckImage(j.Bytes()); err != nil || mime != "image/jpeg" || w != 4 || h != 5 {
		t.Fatalf("jpeg: %s %dx%d %v", mime, w, h, err)
	}
	// A PNG header that claims 6000x5000: only the header is read.
	big := pngBytes(t, 1, 1)
	copy(big[16:24], []byte{0, 0, 0x17, 0x70, 0, 0, 0x13, 0x88})
	binary.BigEndian.PutUint32(big[29:33], crc32.ChecksumIEEE(big[12:29]))
	for want, data := range map[string][]byte{
		"image is empty":                         nil,
		"not a PNG or JPEG image":                []byte("<svg></svg>"),
		"image is over 5 MiB":                    make([]byte, MaxImageBytes+1),
		"image is 6000x5000, over 25 megapixels": big,
	} {
		if _, _, _, err := CheckImage(data); err == nil || err.Error() != want {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if _, _, _, err := CheckImage([]byte("\x89PNG\r\n\x1a\ntruncated")); err == nil {
		t.Error("a bare signature is not an image")
	}
}

func TestImagesEdgeCases(t *testing.T) {
	for name, c := range map[string]struct {
		src  string
		want []Image
	}{
		// The page shows only the outer image: the inner one is alt text.
		"image in alt text": {"![o ![i](i.png)](o.png)\n", []Image{{"o.png", "o i", RefLocal, 1}}},
		// strings.TrimSpace drops a leading no-break space line from the question.
		"unicode space before question": {
			"```radio\n\u00a0\nWhich? ![q](q.png)\n- a\n- b\n```\n",
			[]Image{{"q.png", "q", RefLocal, 3}},
		},
		"autolink in alt text": {"![a <http://x.y> b](p.png)\n", []Image{{"p.png", "a http://x.y b", RefLocal, 1}}},
	} {
		if got := Images(c.src); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, c.want)
		}
	}
}
