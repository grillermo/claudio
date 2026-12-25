package reviewfile

import (
	"fmt"
	"strings"

	"claudio/internal/model"
)

// ImageList is one markdown line per image, for the prompt of an agent that has the document's
// text and none of its files.
func ImageList(images []model.ReviewImage) string {
	var b strings.Builder
	for _, i := range images {
		fmt.Fprintf(&b, "- `%s`: %s (%dx%d)\n", i.Ref, i.URL, i.Width, i.Height)
	}
	return b.String()
}
