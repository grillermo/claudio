package proxy

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"claudio/internal/api"
	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

// Against the real server: a document with an image is published, and a revision made where
// the file is gone keeps it.
func TestImagesSurviveARevision(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&api.Server{Store: st, Hub: hub.New()}).Handler())
	t.Cleanup(srv.Close)
	cwd := filepath.Join(t.TempDir(), "c", "claudio")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	hash, data := pngData(t, 3)
	if err := os.WriteFile(filepath.Join(cwd, "a.png"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), Home: t.TempDir(), Session: model.Session{ID: "s", Machine: "pc", Cwd: cwd}}
	ctx := context.Background()
	v1, err := createReview(ctx, c, CreateReviewInput{Content: "# Look\n\n![a](a.png)\n", Summary: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(cwd, "a.png")); err != nil {
		t.Fatal(err)
	}
	v2, err := createReview(ctx, c, CreateReviewInput{ReviewID: v1.ReviewID, Content: "# Look again\n\n![a](a.png)\n", ChangeSummary: "c"})
	if err != nil || v2.Version != 2 {
		t.Fatalf("v2: %+v %v", v2, err)
	}
	got, err := getReview(ctx, c, GetReviewInput{ReviewID: v2.ReviewID})
	if err != nil || len(got.Review.Images) != 1 || got.Review.Images[0].SHA256 != hash ||
		got.Review.Images[0].URL != srv.URL+"/api/review-images/"+hash {
		t.Fatalf("%+v %v", got.Review.Images, err)
	}
}
