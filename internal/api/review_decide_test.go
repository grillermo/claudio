package api

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

func frozenReview() model.Review {
	return model.Review{
		ID: 12, Version: 1, App: "claudio", Path: "docs/superpowers/specs/foo-design.md", Title: "Foo design",
		Note: "Please tighten section 2.",
		Annotations: []model.ReviewAnnotation{
			{Kind: "deletion", StartBlock: "b3", EndBlock: "b3", Quote: "remove this sentence", LineStart: 9, LineEnd: 9, Body: "redundant"},
			{Kind: "comment", StartBlock: "b1", EndBlock: "b1", Quote: "Intro paragraph", LineStart: 3, LineEnd: 3, Body: "Say more."},
		},
	}
}

func TestRevisionPromptForFileReview(t *testing.T) {
	r := frozenReview()
	p := revisionPrompt(r)
	for _, want := range []string{
		"review #12", "version 1", "docs/superpowers/specs/foo-design.md",
		"review_id: 12", `path: "docs/superpowers/specs/foo-design.md"`, "change_summary", "complete_task",
		"do not merge", "do not push",
		"Please tighten section 2.", "Intro paragraph", "Say more.", "remove this sentence",
	} {
		if !strings.Contains(strings.ToLower(p), strings.ToLower(want)) {
			t.Errorf("prompt misses %q\n%s", want, p)
		}
	}
	if strings.Contains(p, "Original document") {
		t.Errorf("a file review must not embed the document:\n%s", p)
	}
	// Feedback is in document order: the comment on line 3 comes before the deletion on line 9.
	if strings.Index(p, "Intro paragraph") > strings.Index(p, "remove this sentence") {
		t.Errorf("feedback is not in document order:\n%s", p)
	}
}

func TestRevisionPromptForContentOnlyReviewEmbedsTheDocument(t *testing.T) {
	r := frozenReview()
	r.Path = ""
	r.Content = "# Doc\n\n```go\nfmt.Println()\n```\n"
	p := revisionPrompt(r)
	if !strings.Contains(p, "Original document") || !strings.Contains(p, "fmt.Println()") {
		t.Fatalf("content review must embed the document:\n%s", p)
	}
	if !strings.Contains(p, "content:") || strings.Contains(p, "path:") {
		t.Fatalf("content review asks for create_review with content, not path:\n%s", p)
	}
	// The document holds a ``` fence, so the wrapper fence must be longer.
	if !strings.Contains(p, "````markdown") {
		t.Fatalf("wrapper fence must be longer than any fence inside:\n%s", p)
	}
}

func TestFenceFor(t *testing.T) {
	cases := map[string]string{"plain": "```", "has ``` inside": "````", "a ````` b": "``````"}
	for in, want := range cases {
		if got := fenceFor(in); got != want {
			t.Errorf("fenceFor(%q) = %q, want %q", in, got, want)
		}
	}
}
