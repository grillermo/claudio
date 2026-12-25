package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/store"
)

const reviewImagesPath = "/api/review-images/"

// maxImageEntries caps the images map of a create request: several references may share a file,
// so it is well above review.MaxImages.
const maxImageEntries = 200

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// putReviewImage is PUT /api/review-images/{sha256} with the file as the body. Repeating it is
// harmless. It never answers 404: a publisher reads 404 as a server too old to store images.
func (s *Server) putReviewImage(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("sha256")
	if !sha256Re.MatchString(hash) {
		writeErr(w, 400, "the image address must end in the file's SHA-256 in lowercase hex")
		return
	}
	var body bytes.Buffer
	if _, err := body.ReadFrom(http.MaxBytesReader(w, r.Body, review.MaxImageBytes)); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("image is over %d MiB", review.MaxImageBytes>>20))
			return
		}
		writeErr(w, 400, "read image: "+err.Error())
		return
	}
	data := body.Bytes()
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != hash {
		writeErr(w, 422, "the body does not match its SHA-256")
		return
	}
	mime, width, height, err := review.CheckImage(data)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	if err := s.Store.PutImage(hash, data); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, model.ReviewImage{SHA256: hash, Mime: mime, Width: width, Height: height,
		URL: s.ReviewBaseURL + reviewImagesPath + hash})
}

// getReviewImage serves a stored file. The content of a hash never changes, hence the cache;
// the policy keeps the file from ever running a script on the page's origin.
func (s *Server) getReviewImage(w http.ResponseWriter, r *http.Request) {
	data, err := s.Store.ReadImage(r.PathValue("sha256"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "image not found")
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	h := w.Header()
	h.Set("Content-Type", review.ImageType(data))
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Referrer-Policy", "no-referrer")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// linkedImages turns the images of a create request into what the store links: the references
// content really has, each with its stored file. A hash that was never uploaded is refused.
func (s *Server) linkedImages(content string, sent map[string]string) ([]model.ReviewImage, error) {
	if len(sent) == 0 {
		return nil, nil
	}
	if len(sent) > maxImageEntries {
		return nil, fmt.Errorf("%w: more than %d image entries", store.ErrInvalidReview, maxImageEntries)
	}
	local := map[string]bool{}
	for _, i := range review.Images(content) {
		if i.Kind == review.RefLocal {
			local[i.Ref] = true
		}
	}
	var out []model.ReviewImage
	used := map[string]model.ReviewImage{} // by hash: each file is read once
	for _, ref := range slices.Sorted(maps.Keys(sent)) {
		img, ok := used[sent[ref]]
		if !ok {
			var err error
			img, err = s.Store.UseImage(sent[ref])
			if errors.Is(err, store.ErrNotFound) {
				return nil, fmt.Errorf("%w: unknown image for %q: send it with PUT %s{sha256} first", store.ErrInvalidReview, ref, reviewImagesPath)
			}
			if err != nil {
				return nil, err
			}
			used[sent[ref]] = img
		}
		if local[ref] {
			img.Ref = ref
			out = append(out, img)
		}
	}
	return out, nil
}
