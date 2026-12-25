package api

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestRevisionPromptWithImages(t *testing.T) {
	const keep, newFile = "keep that image in the document as the decision", "Only for a new or redrawn image"
	img := []model.ReviewImage{{Ref: "a.png", SHA256: "aa", Width: 3, Height: 2, URL: "http://c.test/api/review-images/aa"}}
	file := revisionPrompt(model.Review{Path: "docs/a.md", Content: "![a](a.png)", Images: img})
	if !strings.Contains(file, keep) || strings.Contains(file, "## Images") || strings.Contains(file, newFile) {
		t.Errorf("file review:\n%s", file)
	}
	content := revisionPrompt(model.Review{Content: "![a](a.png)", Images: img})
	for _, want := range []string{keep, newFile, "## Images", "- `a.png`: http://c.test/api/review-images/aa (3x2)\n", "## Original document"} {
		if !strings.Contains(content, want) {
			t.Errorf("content review is missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "$CLAUDIO_URL") || strings.Contains(content, "Do not touch any file") {
		t.Errorf("content review:\n%s", content)
	}
	img[0].URL = "/api/review-images/aa"
	if rel := revisionPrompt(model.Review{Content: "![a](a.png)", Images: img}); !strings.Contains(rel, "(a path on claudio-server, at $CLAUDIO_URL)") {
		t.Errorf("relative address:\n%s", rel)
	}
	plain := revisionPrompt(model.Review{Content: "# x"})
	if strings.Contains(plain, keep) || strings.Contains(plain, "## Images") || !strings.Contains(plain, "Do not touch any file") {
		t.Errorf("no images:\n%s", plain)
	}
}

// The revision task queued by "Send feedback" carries the addresses.
func TestSendFeedbackListsImages(t *testing.T) {
	e := newReviewEnv(t)
	hash := e.upload(t, 3)
	body := imageBody("# Look\n\n![a](a.png)\n", map[string]string{"a.png": hash})
	body["path"] = ""
	var made, decided model.Review
	if c := e.call(t, "POST", "/api/reviews", body, &made); c != 201 {
		t.Fatalf("create: %d", c)
	}
	d := map[string]any{"decision": "changes_requested", "note": "again", "source": "web"}
	if c := e.call(t, "POST", decisionPath(made), d, &decided); c != 200 || decided.RevisionTaskID == nil {
		t.Fatalf("decide: %d %+v", c, decided)
	}
	task, err := e.st.GetTask(*decided.RevisionTaskID)
	if err != nil || !strings.Contains(task.Prompt, "- `a.png`: /api/review-images/"+hash+" (3x2)") {
		t.Fatalf("prompt: %v\n%s", err, task.Prompt)
	}
}
