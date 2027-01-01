package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
)

// imageGrace protects a file that was uploaded for a review or task that has not been created yet.
const imageGrace = 24 * time.Hour

var imageHashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// imagePath is the file of hash, or ErrNotFound for anything that is not a SHA-256, so a
// request can never name another path.
func (s *Store) imagePath(hash string) (string, error) {
	if !imageHashRe.MatchString(hash) {
		return "", ErrNotFound
	}
	return filepath.Join(s.ImageDir, hash), nil
}

// PutImage stores data under hash, which the caller has checked against it. Storing it again
// renews its time. Do not call it inside a transaction: see SweepImages.
func (s *Store) PutImage(hash string, data []byte) error {
	path, err := s.imagePath(hash)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.ImageDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.ImageDir, ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // nothing is left to remove once renamed
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	now := s.Now()
	if err := os.Chtimes(tmp.Name(), now, now); err != nil {
		return err
	}
	s.imageMu.Lock()
	defer s.imageMu.Unlock()
	return os.Rename(tmp.Name(), path)
}

// ReadImage returns a stored file, or ErrNotFound.
func (s *Store) ReadImage(hash string) ([]byte, error) {
	path, err := s.imagePath(hash)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return data, err
}

// HasImage reports whether the file of hash is on disk: the folder is not backed up.
func (s *Store) HasImage(hash string) bool {
	path, err := s.imagePath(hash)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// UseImage describes a stored file that a new review or task is about to link, and renews its time so
// the sweep leaves it alone meanwhile. ErrNotFound when it was never uploaded. Do not call it
// inside a transaction: see SweepImages.
func (s *Store) UseImage(hash string) (model.ReviewImage, error) {
	data, err := s.readAndRenewImage(hash)
	if err != nil {
		return model.ReviewImage{}, err
	}
	mime, width, height, err := review.CheckImage(data)
	if err != nil {
		return model.ReviewImage{}, err
	}
	return model.ReviewImage{SHA256: hash, Mime: mime, Width: width, Height: height}, nil
}

// readAndRenewImage reads a stored file and renews its time as one step for the sweep.
func (s *Store) readAndRenewImage(hash string) ([]byte, error) {
	path, err := s.imagePath(hash)
	if err != nil {
		return nil, err
	}
	s.imageMu.Lock()
	defer s.imageMu.Unlock()
	data, err := s.ReadImage(hash)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	return data, os.Chtimes(path, now, now)
}

// listReviewImages returns a review's images by reference, without URL.
func (s *Store) listReviewImages(reviewID int64) ([]model.ReviewImage, error) {
	rows, err := s.db.Query(`SELECT ref, sha256, mime, width, height FROM review_images WHERE review_id=? ORDER BY ref`, reviewID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ReviewImage
	for rows.Next() {
		var i model.ReviewImage
		if err := rows.Scan(&i.Ref, &i.SHA256, &i.Mime, &i.Width, &i.Height); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// SweepImages deletes every file in ImageDir that no review or task uses and that is more than
// imageGrace old (abandoned temporary files included), and returns how many it removed.
func (s *Store) SweepImages() (int, error) {
	entries, err := os.ReadDir(s.ImageDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cutoff := s.Now().Add(-imageGrace)
	n := 0
	for _, e := range entries {
		removed, err := s.sweepImage(e.Name(), cutoff)
		if err != nil {
			return n, err
		}
		if removed {
			n++
		}
	}
	return n, nil
}

// sweepImage removes one file of ImageDir if it is older than cutoff and unused. It holds
// imageMu while it queries the database, which has a single connection: a caller inside a
// transaction that waits for imageMu would deadlock with it.
func (s *Store) sweepImage(name string, cutoff time.Time) (bool, error) {
	s.imageMu.Lock()
	defer s.imageMu.Unlock()
	path := filepath.Join(s.ImageDir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) { // an upload's temporary file, renamed meanwhile
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.IsDir() || info.ModTime().After(cutoff) {
		return false, nil
	}
	var used bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM review_images WHERE sha256=?)
		OR EXISTS(SELECT 1 FROM task_images WHERE sha256=?)`, name, name).Scan(&used); err != nil {
		return false, err
	}
	if used {
		return false, nil
	}
	if err := os.Remove(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}
