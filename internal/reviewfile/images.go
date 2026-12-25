package reviewfile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"claudio/internal/review"

	"github.com/yuin/goldmark/util"
)

// ImageFile is one file to send to the server before the document that references it.
type ImageFile struct {
	Ref    string // the first reference that names it, for error messages
	SHA256 string
	Data   []byte
}

// ImageSet is what a document's images add to a publish.
type ImageSet struct {
	Refs     map[string]string // reference as written -> SHA-256: the request's "images"; nil when none
	Files    []ImageFile       // the different files to upload
	Warnings []string          // for the agent; they do not stop the publish
}

var errImageSize = fmt.Errorf("image is over %d MiB", review.MaxImageBytes>>20)

// ReadImages finds the images of content, checks every local file and returns what to upload.
// A relative reference starts at dir; cwd and home bound where a file may be, as for the
// document. previous, when not nil, gives the earlier version's references and hashes: a
// reference whose file is missing keeps that image. It is called only when a file is missing.
// Every image that cannot be used is listed in one error.
func ReadImages(cwd, dir, home, content string, previous func() (map[string]string, error)) (ImageSet, error) {
	var set ImageSet
	var problems []string
	var earlier map[string]string
	cwdReal := evalOrEmpty(cwd)
	seen, files := map[string]bool{}, map[string]bool{}
	link := func(ref, hash string) {
		if set.Refs == nil {
			set.Refs = map[string]string{}
		}
		set.Refs[ref] = hash
		files[hash] = true
	}
	for _, img := range review.Images(content) {
		if seen[img.Ref] {
			continue
		}
		seen[img.Ref] = true
		switch img.Kind {
		case review.RefWeb:
			set.Warnings = append(set.Warnings, fmt.Sprintf("line %d: %s is not downloaded; the review shows a link instead", img.Line, img.Ref))
		case review.RefLocal:
			path := imagePath(dir, img.Ref)
			data, err := readImage(cwd, home, path)
			if errors.Is(err, fs.ErrNotExist) {
				if previous != nil {
					if earlier == nil {
						m, err := previous()
						if err != nil {
							return ImageSet{}, fmt.Errorf("read the previous version's images: %w", err)
						}
						earlier = m
					}
					if hash, ok := earlier[img.Ref]; ok {
						link(img.Ref, hash)
						continue
					}
				}
				err = fmt.Errorf("no such file (looked in %s)", shownPath(cwdReal, path))
			}
			if err != nil {
				problems = append(problems, fmt.Sprintf("- line %d: %s: %v", img.Line, img.Ref, err))
				continue
			}
			sum := sha256.Sum256(data)
			hash := hex.EncodeToString(sum[:])
			if !files[hash] {
				set.Files = append(set.Files, ImageFile{Ref: img.Ref, SHA256: hash, Data: data})
			}
			link(img.Ref, hash)
		}
	}
	switch n := len(problems); {
	case n == 1:
		return ImageSet{}, fmt.Errorf("1 image cannot be used, so the review was not created:\n%s", problems[0])
	case n > 1:
		return ImageSet{}, fmt.Errorf("%d images cannot be used, so the review was not created:\n%s", n, strings.Join(problems, "\n"))
	case len(files) > review.MaxImages:
		return ImageSet{}, fmt.Errorf("the document has %d different images, more than %d, so the review was not created", len(files), review.MaxImages)
	}
	return set, nil
}

// imagePath is the file a reference names: escapes, entities and percent escapes decoded, a
// relative one joined to dir.
func imagePath(dir, ref string) string {
	p := string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations([]byte(ref)))))
	if decoded, err := url.PathUnescape(p); err == nil {
		p = decoded // a lone % is part of the name
	}
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p
}

// readImage applies the image rules to the file at path and returns its bytes. A missing file
// is fs.ErrNotExist.
func readImage(cwd, home, path string) ([]byte, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if !allowed(cwd, home, real) {
		return nil, fmt.Errorf("resolves to %s, outside this session's directory and ~/c", real)
	}
	info, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	base := filepath.Base(real)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg":
	case ".svg":
		return nil, fmt.Errorf("SVG is not accepted; convert it: rsvg-convert -w 1200 -o %s.png %s", stem, base)
	case ".webp", ".gif", ".heic", ".heif":
		frame := base
		if strings.EqualFold(ext, ".gif") {
			frame += "[0]" // the first frame
		}
		return nil, fmt.Errorf("%s is not accepted; convert it: magick '%s' %s.png", strings.ToUpper(ext[1:]), frame, stem)
	default:
		return nil, errors.New("extension must be .png, .jpg or .jpeg")
	}
	if info.Size() > review.MaxImageBytes {
		return nil, errImageSize
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return nil, err
	}
	if _, _, _, err := review.CheckImage(data); err != nil {
		return nil, err
	}
	return data, nil
}
