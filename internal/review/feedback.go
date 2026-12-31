package review

import (
	"fmt"
	"sort"
	"strings"
)

const (
	KindComment  = "comment"
	KindDeletion = "deletion"
	KindEdit     = "edit" // Quote is a block's markdown, Body its new one; "" deletes the block
)

// Annotation is the part of a stored annotation Feedback needs. P3 copies model.ReviewAnnotation
// into it; keeping the type here keeps this package free of the model and store packages.
type Annotation struct {
	Kind                   string // KindComment | KindDeletion | KindEdit
	StartBlock, EndBlock   string // "b4"
	StartOffset, EndOffset int
	Quote, Body            string
	LineStart, LineEnd     int
}

// FeedbackInput is one decided review.
type FeedbackInput struct {
	Path        string // may be empty (content-only review)
	Version     int
	Decision    string // approved | approved_with_note | changes_requested | rejected
	Note        string
	Answers     []Answer // from Answers; nil when nothing was answered
	Annotations []Annotation
}

var decisionLabels = map[string]string{
	"approved":           "approved",
	"approved_with_note": "approved with note",
	"changes_requested":  "changes requested",
	"rejected":           "rejected",
}

// Feedback is the markdown handed to the agent: the general note, the answers to the
// document's questions (every option, the picked ones checked), then every annotation in
// document order. Deletions say "Remove this" with the quote in a fence; comments say
// "Feedback on" with the comment as a block quote; edits show the text before and after.
func Feedback(in FeedbackInput) string {
	label, ok := decisionLabels[in.Decision]
	if !ok {
		label = in.Decision
	}
	anns := append([]Annotation(nil), in.Annotations...)
	sort.SliceStable(anns, func(i, j int) bool {
		a, b := anns[i], anns[j]
		if a.LineStart != b.LineStart {
			return a.LineStart < b.LineStart
		}
		if x, y := BlockNumber(a.StartBlock), BlockNumber(b.StartBlock); x != y {
			return x < y
		}
		return a.StartOffset < b.StartOffset
	})

	var sb strings.Builder
	fmt.Fprintf(&sb, "# Document Feedback — version %d, %s\n", in.Version, label)
	if in.Path != "" {
		fmt.Fprintf(&sb, "\n%s\n", in.Path)
	}
	note := strings.TrimSpace(in.Note)
	if note != "" {
		fmt.Fprintf(&sb, "\n## Note\n%s\n", note)
	}
	if note == "" && len(anns) == 0 && len(in.Answers) == 0 {
		fmt.Fprintf(&sb, "\n%s — no notes.\n", strings.ToUpper(label[:1])+label[1:])
		return sb.String()
	}
	writeAnswers(&sb, in.Answers)
	for i, a := range anns {
		ref := lineRef(a.LineStart, a.LineEnd)
		body := strings.TrimSpace(a.Body)
		if a.Kind == KindEdit {
			writeEdit(&sb, i+1, ref, a)
			continue
		}
		if a.Kind == KindDeletion {
			fmt.Fprintf(&sb, "\n## %d. Remove this (%s)\n", i+1, ref)
			fence := fenceFor(a.Quote)
			fmt.Fprintf(&sb, "%s\n%s\n%s\n", fence, a.Quote, fence)
			if body != "" {
				fmt.Fprintf(&sb, "Reason: %s\n", body)
			}
			continue
		}
		fmt.Fprintf(&sb, "\n## %d. Feedback on: \"%s\" (%s)\n", i+1, shortQuote(a.Quote), ref)
		if body != "" {
			for _, l := range strings.Split(body, "\n") {
				fmt.Fprintf(&sb, "> %s\n", l)
			}
		}
	}
	return sb.String()
}

// writeEdit reports a change the reviewer made themselves. The text is exact: it is not trimmed.
func writeEdit(sb *strings.Builder, n int, ref string, a Annotation) {
	fenced := func(s string) {
		s = strings.TrimRight(unixLines(s), "\n")
		fence := fenceFor(s)
		fmt.Fprintf(sb, "%s\n%s\n%s\n", fence, s, fence)
	}
	if strings.TrimSpace(a.Body) == "" {
		fmt.Fprintf(sb, "\n## %d. The reviewer deleted this (%s)\n", n, ref)
		fenced(a.Quote)
		return
	}
	fmt.Fprintf(sb, "\n## %d. The reviewer rewrote this (%s)\nBefore:\n", n, ref)
	fenced(a.Quote)
	sb.WriteString("After:\n")
	fenced(a.Body)
}

func lineRef(start, end int) string {
	if end <= start {
		return fmt.Sprintf("line %d", start)
	}
	return fmt.Sprintf("lines %d-%d", start, end)
}

// shortQuote makes a quote fit in a heading: one line, at most 120 characters.
func shortQuote(q string) string {
	s := strings.Join(strings.Fields(q), " ")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120]) + "…"
	}
	return s
}

// fenceFor returns a backtick fence longer than any backtick run inside s (at least three).
func fenceFor(s string) string {
	longest, run := 0, 0
	for _, c := range s {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}
