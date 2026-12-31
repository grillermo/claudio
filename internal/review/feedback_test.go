package review

import (
	"strings"
	"testing"
)

func lines(ls ...string) string { return strings.Join(ls, "\n") + "\n" }

func TestFeedbackApprovedNothingAttached(t *testing.T) {
	got := Feedback(FeedbackInput{Version: 1, Decision: "approved"})
	want := lines("# Document Feedback — version 1, approved", "", "Approved — no notes.")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFeedbackRejectedWithNoteOnly(t *testing.T) {
	got := Feedback(FeedbackInput{Version: 1, Decision: "rejected", Note: "  Wrong direction.  "})
	want := lines("# Document Feedback — version 1, rejected", "", "## Note", "Wrong direction.")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFeedbackOrdersByDocumentPosition(t *testing.T) {
	got := Feedback(FeedbackInput{
		Path: "docs/x.md", Version: 2, Decision: "changes_requested", Note: "Tighten section 3.",
		Annotations: []Annotation{ // given out of order
			{Kind: "deletion", StartBlock: "b9", EndBlock: "b10", StartOffset: -1, EndOffset: -1, Quote: "Old text", Body: "Redundant", LineStart: 40, LineEnd: 44},
			{Kind: "comment", StartBlock: "b3", EndBlock: "b3", StartOffset: 4, EndOffset: 15, Quote: "fast enough", Body: "Define fast.", LineStart: 12, LineEnd: 12},
		},
	})
	want := lines(
		"# Document Feedback — version 2, changes requested",
		"",
		"docs/x.md",
		"",
		"## Note",
		"Tighten section 3.",
		"",
		`## 1. Feedback on: "fast enough" (line 12)`,
		"> Define fast.",
		"",
		"## 2. Remove this (lines 40-44)",
		"```",
		"Old text",
		"```",
		"Reason: Redundant",
	)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFeedbackSameLineOrdersByBlockThenOffset(t *testing.T) {
	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Annotations: []Annotation{
		{Kind: "comment", StartBlock: "b2", EndBlock: "b2", StartOffset: 30, Quote: "second", Body: "B", LineStart: 5, LineEnd: 5},
		{Kind: "comment", StartBlock: "b2", EndBlock: "b2", StartOffset: 3, Quote: "first", Body: "A", LineStart: 5, LineEnd: 5},
	}})
	if i, j := strings.Index(got, `"first"`), strings.Index(got, `"second"`); i < 0 || j < 0 || i > j {
		t.Errorf("first must come before second:\n%s", got)
	}
}

func TestFeedbackQuoteWithFenceUsesLongerFence(t *testing.T) {
	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Annotations: []Annotation{
		{Kind: "deletion", Quote: "```go\nx := 1\n```", LineStart: 3, LineEnd: 5},
	}})
	want := lines(
		"# Document Feedback — version 1, changes requested",
		"",
		"## 1. Remove this (lines 3-5)",
		"````",
		"```go",
		"x := 1",
		"```",
		"````",
	)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFeedbackCommentHeadingIsOneLineAndClipped(t *testing.T) {
	long := strings.Repeat("word ", 60)
	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Annotations: []Annotation{
		{Kind: "comment", Quote: "line one\nline two", Body: "first\nsecond", LineStart: 7, LineEnd: 7},
		{Kind: "comment", Quote: long, Body: "x", LineStart: 9, LineEnd: 9},
	}})
	if !strings.Contains(got, `## 1. Feedback on: "line one line two" (line 7)`+"\n> first\n> second\n") {
		t.Errorf("multi-line quote/body not formatted:\n%s", got)
	}
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, "## 2.") && !strings.Contains(l, `…" (line 9)`) {
			t.Errorf("long quote not clipped in heading: %q", l)
		}
	}
}

func TestFenceFor(t *testing.T) {
	for in, want := range map[string]string{"x": "```", "a ``` b": "````", "``": "```", "`````": "``````"} {
		if got := fenceFor(in); got != want {
			t.Errorf("fenceFor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFeedbackEdits(t *testing.T) {
	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Annotations: []Annotation{
		{Kind: "edit", StartBlock: "b4", EndBlock: "b4", StartOffset: -1, EndOffset: -1, Quote: "Gone.", LineStart: 9, LineEnd: 9},
		{Kind: "comment", StartBlock: "b2", EndBlock: "b2", StartOffset: 0, Quote: "It", Body: "Why?", LineStart: 3, LineEnd: 4},
		{Kind: "edit", StartBlock: "b2", EndBlock: "b2", StartOffset: -1, EndOffset: -1, Quote: "    It `is`\n    old.", Body: "    It is\n    new.", LineStart: 3, LineEnd: 4},
	}})
	want := lines(
		"# Document Feedback — version 1, changes requested",
		"",
		"## 1. The reviewer rewrote this (lines 3-4)",
		"Before:",
		"```",
		"    It `is`",
		"    old.",
		"```",
		"After:",
		"```",
		"    It is",
		"    new.",
		"```",
		"",
		`## 2. Feedback on: "It" (lines 3-4)`,
		"> Why?",
		"",
		"## 3. The reviewer deleted this (line 9)",
		"```",
		"Gone.",
		"```",
	)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
