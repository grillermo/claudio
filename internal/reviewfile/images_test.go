package reviewfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/review"
)

func pngFile(t *testing.T, width int) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:]), b.Bytes()
}

// imageDir is a session directory holding docs/a.md's folder.
func imageDir(t *testing.T) (cwd, dir string) {
	t.Helper()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return cwd, filepath.Join(cwd, "docs")
}

func TestReadImages(t *testing.T) {
	cwd, dir := imageDir(t)
	a, aData := pngFile(t, 3)
	b, bData := pngFile(t, 4)
	write(t, filepath.Join(dir, "images", "a.png"), string(aData))
	write(t, filepath.Join(dir, "images", "copy.PNG"), string(aData))
	write(t, filepath.Join(dir, "images", "my list.png"), string(bData))
	write(t, filepath.Join(dir, "100%.png"), string(bData))
	write(t, filepath.Join(cwd, "abs.jpg"), string(bData)) // a PNG named .jpg: both are accepted
	content := strings.Join([]string{
		"![one](images/a.png) ![again](images/a.png) ![same](images/copy.PNG)",
		"![enc](images/my%20list.png) ![angle](<images/my list.png>) ![pct](100%.png)",
		"![abs](" + filepath.ToSlash(filepath.Join(cwd, "abs.jpg")) + ")",
		"![web](https://x.test/w.png) ![d](data:image/png;base64,AAAA)",
		"```",
		"![code](missing.png)",
		"```",
	}, "\n")
	set, err := ReadImages(cwd, dir, "", content, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"images/a.png": a, "images/copy.PNG": a, "images/my%20list.png": b, "images/my list.png": b,
		"100%.png": b, filepath.ToSlash(filepath.Join(cwd, "abs.jpg")): b,
	}
	if fmt.Sprint(set.Refs) != fmt.Sprint(want) {
		t.Fatalf("refs:\n got %v\nwant %v", set.Refs, want)
	}
	if len(set.Files) != 2 || set.Files[0].SHA256 != a || set.Files[0].Ref != "images/a.png" || set.Files[1].SHA256 != b {
		t.Fatalf("each file goes once: %d files", len(set.Files))
	}
	if len(set.Warnings) != 1 || set.Warnings[0] != "line 4: https://x.test/w.png is not downloaded; the review shows a link instead" {
		t.Fatalf("warnings: %q", set.Warnings)
	}
	if set, err := ReadImages(cwd, dir, "", "no images", nil); err != nil || set.Refs != nil || set.Files != nil {
		t.Fatalf("a document without images adds nothing: %+v %v", set, err)
	}
}

func TestReadImagesRules(t *testing.T) {
	cwd, dir := imageDir(t)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, data := pngFile(t, 3)
	big := bytes.Clone(data) // a header that claims 6000x5000
	copy(big[16:24], []byte{0, 0, 0x17, 0x70, 0, 0, 0x13, 0x88})
	binary.BigEndian.PutUint32(big[29:33], crc32.ChecksumIEEE(big[12:29]))
	write(t, filepath.Join(outside, "secret.png"), string(data))
	write(t, filepath.Join(dir, "empty.png"), "")
	write(t, filepath.Join(dir, "text.png"), "<svg></svg>")
	write(t, filepath.Join(dir, "heavy.png"), strings.Repeat("a", review.MaxImageBytes+1))
	write(t, filepath.Join(dir, "huge.png"), string(big))
	for _, name := range []string{"flow.svg", "a.webp", "a.gif", "a.heic", "a.bmp"} {
		write(t, filepath.Join(dir, name), string(data))
	}
	if err := os.Symlink(filepath.Join(outside, "secret.png"), filepath.Join(dir, "link.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "folder.png"), 0o755); err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]string{
		"nope.png":   "no such file (looked in docs/nope.png)",
		"link.png":   "resolves to " + filepath.Join(outside, "secret.png") + ", outside this session's directory and ~/c",
		"folder.png": "not a regular file",
		"empty.png":  "image is empty",
		"text.png":   "not a PNG or JPEG image",
		"heavy.png":  "image is over 5 MiB",
		"huge.png":   "image is 6000x5000, over 25 megapixels",
		"flow.svg":   "SVG is not accepted; convert it: rsvg-convert -w 1200 -o flow.png flow.svg",
		"a.webp":     "WEBP is not accepted; convert it: magick 'a.webp' a.png",
		"a.gif":      "GIF is not accepted; convert it: magick 'a.gif[0]' a.png",
		"a.heic":     "HEIC is not accepted; convert it: magick 'a.heic' a.png",
		"a.bmp":      "extension must be .png, .jpg or .jpeg",
	} {
		_, err := ReadImages(cwd, dir, "", "![x]("+ref+")", nil)
		full := "1 image cannot be used, so the review was not created:\n- line 1: " + ref + ": " + want
		if err == nil || err.Error() != full {
			t.Errorf("%s:\n got %v\nwant %s", ref, err, full)
		}
	}
	// Every problem at once, each with its line.
	_, err = ReadImages(cwd, dir, "", "![a](nope.png)\n\n![b](empty.png) ![a](nope.png)", nil)
	want := "2 images cannot be used, so the review was not created:\n" +
		"- line 1: nope.png: no such file (looked in docs/nope.png)\n- line 3: empty.png: image is empty"
	if err == nil || err.Error() != want {
		t.Errorf("got %v\nwant %s", err, want)
	}
}

func TestReadImagesUnderHomeC(t *testing.T) {
	cwd, dir := imageDir(t)
	home := t.TempDir()
	_, data := pngFile(t, 3)
	path := filepath.Join(home, "c", "other", "a.png")
	write(t, path, string(data))
	if set, err := ReadImages(cwd, dir, home, "![a]("+filepath.ToSlash(path)+")", nil); err != nil || len(set.Files) != 1 {
		t.Fatalf("a file under ~/c is allowed: %v", err)
	}
}

func TestReadImagesCount(t *testing.T) {
	cwd, dir := imageDir(t)
	var content strings.Builder
	for i := 1; i <= 21; i++ {
		_, data := pngFile(t, i)
		write(t, filepath.Join(dir, fmt.Sprintf("%d.png", i)), string(data))
		fmt.Fprintf(&content, "![x](%d.png)\n", i)
	}
	_, err := ReadImages(cwd, dir, "", content.String(), nil)
	if err == nil || err.Error() != "the document has 21 different images, more than 20, so the review was not created" {
		t.Fatalf("err = %v", err)
	}
}

func TestReadImagesReusesThePreviousVersion(t *testing.T) {
	cwd, dir := imageDir(t)
	a, data := pngFile(t, 3)
	write(t, filepath.Join(dir, "here.png"), string(data))
	old := strings.Repeat("1", 64)
	calls := 0
	previous := func() (map[string]string, error) {
		calls++
		return map[string]string{"gone.png": old, "also.png": old, "here.png": old}, nil
	}
	set, err := ReadImages(cwd, dir, "", "![](gone.png) ![](also.png) ![](here.png)", previous)
	if err != nil {
		t.Fatal(err)
	}
	// A file that is there wins over the previous image, and only it is uploaded.
	if set.Refs["gone.png"] != old || set.Refs["also.png"] != old || set.Refs["here.png"] != a || len(set.Files) != 1 || calls != 1 {
		t.Fatalf("set %+v, %d calls", set.Refs, calls)
	}
	if _, err := ReadImages(cwd, dir, "", "![](here.png)", previous); err != nil || calls != 1 {
		t.Fatalf("nothing is missing, so nothing is read: %d calls, %v", calls, err)
	}
	if _, err := ReadImages(cwd, dir, "", "![](new.png)", previous); err == nil || !strings.Contains(err.Error(), "new.png: no such file") {
		t.Fatalf("a reference the previous version lacks: %v", err)
	}
	down := func() (map[string]string, error) { return nil, errors.New("server down") }
	if _, err := ReadImages(cwd, dir, "", "![](gone.png)", down); err == nil || err.Error() != "read the previous version's images: server down" {
		t.Fatalf("err = %v", err)
	}
}
