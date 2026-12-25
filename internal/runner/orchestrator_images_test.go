package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestDocumentPassListsImages(t *testing.T) {
	job := model.OrchestrateJob{ID: 1, App: "media-server", DocumentKind: model.DocumentKindOther, ReviewID: ptr(17)}
	read := func(path string) func(context.Context, int64) (model.Review, error) {
		return func(context.Context, int64) (model.Review, error) {
			return model.Review{Path: path, Content: "![a](a.png)", Images: []model.ReviewImage{
				{Ref: "a.png", URL: "http://c.test/api/review-images/aa", Width: 3, Height: 2}}}, nil
		}
	}
	const line = "## Images of the Approved Document"
	prompt, _, err := documentRun(t, job, nothing, read(""))
	if err != nil || !strings.Contains(prompt, line) || !strings.Contains(prompt, "- `a.png`: http://c.test/api/review-images/aa (3x2)") {
		t.Fatalf("content document: %v\n%s", err, prompt)
	}
	// A file's images are beside it in the repo.
	if prompt, _, err := documentRun(t, job, nothing, read("docs/a.md")); err != nil || strings.Contains(prompt, line) {
		t.Fatalf("file document: %v", err)
	}
}

func TestClientReviewImageURLs(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"id":1,"images":[{"ref":"a.png","url":"/api/review-images/aa"}]}`))
	}))
	defer ts.Close()
	r, err := NewClient(ts.URL, ts.Client()).Review(context.Background(), 1)
	if err != nil || len(r.Images) != 1 || r.Images[0].URL != ts.URL+"/api/review-images/aa" {
		t.Fatalf("%+v %v", r.Images, err)
	}
}
