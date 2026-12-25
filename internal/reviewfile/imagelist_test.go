package reviewfile

import (
	"testing"

	"claudio/internal/model"
)

func TestImageList(t *testing.T) {
	got := ImageList([]model.ReviewImage{{Ref: "a.png", URL: "http://c/api/review-images/aa", Width: 3, Height: 2}, {Ref: "b c.png", URL: "/x", Width: 1, Height: 1}})
	if want := "- `a.png`: http://c/api/review-images/aa (3x2)\n- `b c.png`: /x (1x1)\n"; got != want {
		t.Fatalf("got %q", got)
	}
}
