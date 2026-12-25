package api

import (
	"fmt"
	"strings"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/reviewfile"
)

// toFeedbackAnnotations converts stored annotations to what review.Feedback takes.
func toFeedbackAnnotations(in []model.ReviewAnnotation) []review.Annotation {
	out := make([]review.Annotation, 0, len(in))
	for _, a := range in {
		out = append(out, review.Annotation{Kind: a.Kind, StartBlock: a.StartBlock, EndBlock: a.EndBlock,
			StartOffset: a.StartOffset, EndOffset: a.EndOffset, Quote: a.Quote, Body: a.Body,
			LineStart: a.LineStart, LineEnd: a.LineEnd})
	}
	return out
}

// feedbackFor is the markdown handed to agents and stored as a task's approval_note: the
// general note, the answers to its questions, then every annotation in document order (review.Feedback).
func feedbackFor(r model.Review, decision, note string) string {
	// Render has already accepted this content when the page showed it; it cannot fail here.
	answers, _ := review.Answers(r.Content, r.AnswerPicks())
	return review.Feedback(review.FeedbackInput{
		Path: r.Path, Version: r.Version, Decision: decision, Note: note, Answers: answers,
		Annotations: toFeedbackAnnotations(r.Annotations),
	})
}

// fenceFor returns a backtick fence longer than any run of backticks in s, so s can be wrapped
// in it without ending the block early.
func fenceFor(s string) string {
	longest, run := 2, 0
	for _, c := range s {
		if c == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", longest+1)
}

// revisionPrompt is the self-contained prompt of the revision task queued by "Send feedback"
// (spec section 6). r is the frozen review: status revising, annotations included. The agent
// revises the file, commits, publishes the next version with create_review and finishes.
func revisionPrompt(r model.Review) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are revising a document after the reviewer's feedback on review #%d (version %d), \"%s\", in the app %s.\n\n",
		r.ID, r.Version, r.Title, r.App)
	if r.Path != "" {
		fmt.Fprintf(&b, "The document is the file `%s` in this checkout.\n\n", r.Path)
	} else {
		b.WriteString("This review has no file: the original markdown is embedded at the end of this prompt.\n\n")
	}
	b.WriteString("What to do:\n\n")
	b.WriteString("1. Revise the document so that it addresses every item of feedback below and the general note.\n")
	if len(r.Answers) > 0 {
		b.WriteString("   Treat a checked option as the reviewer's decision: write it into the document and remove that question's `radio` or `checkbox` block. Leave a question marked \"Not answered\" in place unless other feedback settles it.\n")
	}
	hasImages := len(review.Images(r.Content)) > 0
	if hasImages {
		b.WriteString("   Where the reviewer picked an option that has an image, keep that image in the document as the decision, and remove the rejected options' images from the text.\n")
	}
	if r.Path != "" {
		fmt.Fprintf(&b, "2. Commit the revised file on this worktree branch; do not merge and do not push.\n")
		fmt.Fprintf(&b, "3. Call the `create_review` tool with review_id: %d, path: %q, a summary of the document and a concise change_summary of what you changed.\n", r.ID, r.Path)
	} else {
		if hasImages {
			b.WriteString("2. Do not commit anything. Only for a new or redrawn image, write the file in this checkout under a new name, reference it, and delete it after `create_review` has uploaded it.\n")
		} else {
			b.WriteString("2. Do not touch any file.\n")
		}
		fmt.Fprintf(&b, "3. Call the `create_review` tool with review_id: %d, content: <the full revised markdown>, a summary of the document and a concise change_summary of what you changed.\n", r.ID)
	}
	b.WriteString("4. Call `complete_task`. Do not wait for the reviewer to approve: the next version arrives as a new push notification.\n\n")
	b.WriteString("## Reviewer feedback\n\n")
	b.WriteString(feedbackFor(r, model.ReviewDecisionChangesRequested, r.Note))
	b.WriteString("\n")
	if r.Path == "" {
		if len(r.Images) > 0 {
			b.WriteString("\n## Images\n\nThis review has no folder to read them from; each is served at its address below")
			if !strings.Contains(r.Images[0].URL, "://") {
				b.WriteString(" (a path on claudio-server, at $CLAUDIO_URL)")
			}
			b.WriteString(". To keep an image, repeat its reference exactly as written: `create_review` reuses it while no file is at that path.\n\n")
			b.WriteString(reviewfile.ImageList(r.Images))
		}
		fence := fenceFor(r.Content)
		fmt.Fprintf(&b, "\n## Original document\n\n%smarkdown\n%s\n%s\n", fence, strings.TrimRight(r.Content, "\n"), fence)
	}
	return b.String()
}
