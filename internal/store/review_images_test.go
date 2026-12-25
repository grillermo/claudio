package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// testImage is a PNG of the given width, and its hash.
func testImage(t *testing.T, width int) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:]), b.Bytes()
}

// putImage stores a PNG and returns it as the image of ref.
func putImage(t *testing.T, s *Store, ref string, width int) model.ReviewImage {
	t.Helper()
	hash, data := testImage(t, width)
	if err := s.PutImage(hash, data); err != nil {
		t.Fatal(err)
	}
	img, err := s.UseImage(hash)
	if err != nil {
		t.Fatal(err)
	}
	img.Ref = ref
	return img
}

func TestImageFiles(t *testing.T) {
	s, _ := newStore(t)
	if filepath.Base(s.ImageDir) != "review-images" {
		t.Fatalf("ImageDir = %q", s.ImageDir)
	}
	img := putImage(t, s, "a.png", 3)
	if img.Mime != "image/png" || img.Width != 3 || img.Height != 2 || !s.HasImage(img.SHA256) {
		t.Fatalf("image: %+v", img)
	}
	if _, data := testImage(t, 3); s.PutImage(img.SHA256, data) != nil { // repeating is harmless
		t.Fatal("second put failed")
	}
	for _, hash := range []string{strings.Repeat("0", 64), "../test.db", ""} {
		if _, err := s.ReadImage(hash); !errors.Is(err, ErrNotFound) {
			t.Errorf("ReadImage(%q) = %v, want ErrNotFound", hash, err)
		}
		if _, err := s.UseImage(hash); !errors.Is(err, ErrNotFound) {
			t.Errorf("UseImage(%q) = %v, want ErrNotFound", hash, err)
		}
	}
	if err := s.PutImage("../x", []byte("x")); err == nil {
		t.Error("a name that is not a hash must be refused")
	}
}

func TestReviewImagesVersionsAndRepeats(t *testing.T) {
	s, _ := newStore(t)
	a, b := putImage(t, s, "a.png", 1), putImage(t, s, "a.png", 2)
	req := reviewReq("a.md", "![a](a.png)\n")
	req.Images = []model.ReviewImage{a}
	v1 := mustCreate(t, s, req)
	if !reflect.DeepEqual(v1.Images, []model.ReviewImage{a}) {
		t.Fatalf("images: %+v", v1.Images)
	}
	if again, created, err := s.CreateReview(req); err != nil || created || again.ID != v1.ID {
		t.Fatalf("exact repeat: %+v %v %v", again, created, err)
	}
	next := model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: req.Content, Images: []model.ReviewImage{b}}
	v2, created, err := s.CreateReview(next)
	if err != nil || !created || v2.Version != 2 || v2.Images[0].SHA256 != b.SHA256 {
		t.Fatalf("v2: %+v %v %v", v2, created, err)
	}
	if retry, created, err := s.CreateReview(next); err != nil || created || retry.ID != v2.ID {
		t.Fatalf("retry of v2: %+v %v %v", retry, created, err)
	}
	next.Images = []model.ReviewImage{a}
	if _, _, err := s.CreateReview(next); !errors.Is(err, ErrReviewNotOpen) {
		t.Fatalf("v1 is superseded by other images: %v", err)
	}
	if old, err := s.GetReview(v1.ID); err != nil || old.Images[0].SHA256 != a.SHA256 {
		t.Fatalf("v1 keeps its image: %+v %v", old.Images, err)
	}
}

func TestContentHashWithoutImagesIsUnchanged(t *testing.T) {
	sum := sha256.Sum256([]byte("text"))
	if got := contentSHA("text", nil); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("contentSHA = %s", got)
	}
}

func TestTooManyImages(t *testing.T) {
	s, _ := newStore(t)
	req := reviewReq("a.md", "x")
	for i := 1; i <= 21; i++ {
		req.Images = append(req.Images, putImage(t, s, strings.Repeat("a", i)+".png", i))
	}
	_, _, err := s.CreateReview(req)
	if !errors.Is(err, ErrInvalidReview) || !strings.Contains(err.Error(), "21 different images, more than 20") {
		t.Fatalf("err = %v", err)
	}
}

func imageRows(t *testing.T, s *Store) (n int) {
	t.Helper()
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM review_images`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDeleteAndPruneDropImageRows(t *testing.T) {
	s, now := newStore(t)
	for i, path := range []string{"deleted.md", "pruned.md"} {
		req := reviewReq(path, "x")
		req.Images = []model.ReviewImage{putImage(t, s, "a.png", i+1)}
		r := mustCreate(t, s, req)
		if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := s.DeleteReview(r.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := imageRows(t, s); n != 1 {
		t.Fatalf("rows after delete = %d", n)
	}
	*now = now.Add(model.ReviewRetention + time.Hour)
	if _, err := s.PruneReviews(); err != nil {
		t.Fatal(err)
	}
	if n := imageRows(t, s); n != 0 {
		t.Fatalf("rows after prune = %d", n)
	}
}

func TestSweepImagesKeepsSharedAndRecent(t *testing.T) {
	s, now := newStore(t)
	if n, err := s.SweepImages(); err != nil || n != 0 { // no folder yet
		t.Fatalf("empty sweep = %d %v", n, err)
	}
	shared, orphan := putImage(t, s, "a.png", 1), putImage(t, s, "b.png", 2)
	var first model.Review
	for _, path := range []string{"one.md", "two.md"} {
		req := reviewReq(path, "x")
		req.Images = []model.ReviewImage{shared}
		r := mustCreate(t, s, req)
		if first.ID == 0 {
			first = r
		}
	}
	if err := os.WriteFile(filepath.Join(s.ImageDir, ".upload-1"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(s.ImageDir, ".upload-1"), *now, *now); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(23 * time.Hour)
	recent := putImage(t, s, "c.png", 3)
	if n, err := s.SweepImages(); err != nil || n != 0 {
		t.Fatalf("young files = %d %v", n, err)
	}
	*now = now.Add(2 * time.Hour)
	if _, err := s.DecideReview(first.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteReview(first.ID); err != nil { // the second review still uses shared
		t.Fatal(err)
	}
	if n, err := s.SweepImages(); err != nil || n != 2 { // orphan and the temporary file
		t.Fatalf("sweep = %d %v, want 2", n, err)
	}
	if !s.HasImage(shared.SHA256) || !s.HasImage(recent.SHA256) || s.HasImage(orphan.SHA256) {
		t.Fatal("wrong files removed")
	}
}

func TestOpenUpgradesDatabaseWithoutImageTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	req := reviewReq("a.md", "text")
	old := mustCreate(t, s, req)
	if _, err := s.db.Exec(`DROP TABLE review_images`); err != nil { // as before images existed
		t.Fatal(err)
	}
	for i := range 3 {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if s, err = Open(path); err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		r, err := s.GetReview(old.ID)
		if err != nil || r.Content != "text" || len(r.Images) != 0 {
			t.Fatalf("open %d: %+v %v", i, r, err)
		}
		if again, created, err := s.CreateReview(req); err != nil || created || again.ID != old.ID {
			t.Fatalf("open %d, repeat: %+v %v %v", i, again, created, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// The sweep holds imageMu while it queries the only database connection, so uploads and review
// creation running beside it must never wait for each other the other way round.
func TestSweepBesideUploadsAndCreates(t *testing.T) {
	s, _ := newStore(t)
	done := make(chan error, 2)
	go func() {
		for i := range 50 {
			if _, err := s.SweepImages(); err != nil {
				done <- fmt.Errorf("sweep %d: %w", i, err)
				return
			}
		}
		done <- nil
	}()
	go func() {
		for i := range 50 {
			hash, data := testImage(t, i+1)
			if err := s.PutImage(hash, data); err != nil {
				done <- err
				return
			}
			img, err := s.UseImage(hash)
			if err != nil {
				done <- err
				return
			}
			img.Ref = "a.png"
			req := reviewReq(fmt.Sprintf("%d.md", i), "![a](a.png)\n")
			req.Images = []model.ReviewImage{img}
			if _, _, err := s.CreateReview(req); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("deadlock")
		}
	}
}
