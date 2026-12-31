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

// reviewedFile names the file of a review for an agent. With edits it is the path from the root of
// the repo, where review-apply writes, also when the review was published from a subfolder.
func reviewedFile(r model.Review) string {
	if r.Path == "" || len(reviewfile.Edits(r)) == 0 {
		return r.Path
	}
	return reviewfile.DocumentPath(r)
}

// decisionFeedback is feedbackFor with the line numbers of the edited document, which is what the
// file holds by the time an agent reads the feedback.
func decisionFeedback(r model.Review, decision, note string) string {
	answers, _ := review.Answers(r.Content, r.AnswerPicks())
	annotations := toFeedbackAnnotations(r.Annotations)
	// The decision is refused when the edits do not apply, so there is no error to report here.
	if lines, err := reviewfile.EditedLines(r); err == nil {
		for i := range annotations {
			a := &annotations[i]
			a.LineStart, a.LineEnd = lines(a.LineStart, a.LineEnd)
		}
		for i := range answers {
			a := &answers[i]
			a.LineStart, a.LineEnd = lines(a.LineStart, a.LineEnd)
		}
	}
	return review.Feedback(review.FeedbackInput{
		Path: reviewedFile(r), Version: r.Version, Decision: decision, Note: note, Answers: answers, Annotations: annotations,
	})
}

// approvalNote is what the linked task and the orchestrator pass get when the user approves with a
// note, comments, answers or edits. The edits are listed with their text before and after, so it
// says who writes them: nobody may apply them a second time.
func approvalNote(r model.Review, decision, note string) string {
	out := decisionFeedback(r, decision, note)
	switch {
	case len(reviewfile.Edits(r)) == 0:
		return out
	case r.Path == "":
		return out + "\nThe user made the edits above in the document's text. This review has no file: `get_review` returns the text with the edits in it. Use that text and keep the user's wording.\n"
	}
	return out + "\nThe user made the edits above in the document's text. Claudio writes them to the file and commits it before any planning, so do not apply them again. Keep the user's wording.\n"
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
// puts the user's edits in the file, revises it, commits, publishes the next version with
// create_review and finishes. The edits must apply (reviewfile.EditedText).
func revisionPrompt(r model.Review) string {
	var b strings.Builder
	step := 0
	next := func(format string, args ...any) {
		step++
		fmt.Fprintf(&b, "%d. "+format+"\n", append([]any{step}, args...)...)
	}
	edited := len(reviewfile.Edits(r)) > 0
	content := r.Content
	if text, err := reviewfile.EditedText(r); err == nil {
		content = text
	}
	fmt.Fprintf(&b, "You are revising a document after the reviewer's feedback on review #%d (version %d), \"%s\", in the app %s.\n\n",
		r.ID, r.Version, r.Title, r.App)
	switch {
	case r.Path != "":
		fmt.Fprintf(&b, "The document is the file `%s` in this checkout.\n\n", reviewedFile(r))
	case edited:
		b.WriteString("This review has no file: the markdown, with the reviewer's own edits already in it, is embedded at the end of this prompt.\n\n")
	default:
		b.WriteString("This review has no file: the original markdown is embedded at the end of this prompt.\n\n")
	}
	b.WriteString("What to do:\n\n")
	if edited && r.Path != "" {
		next("Before anything else, run `~/.local/bin/claudio review-apply %d` in this checkout. It writes the reviewer's own edits into the file; running it again changes nothing. If it reports a conflict it has written nothing: make every edit listed in the feedback by hand, and resolve the conflict in the reviewer's favor. If it fails for any other reason, apply those edits by hand. If this branch already has a commit that applies this revision (`git log main..HEAD`, a retried task), skip this step.", r.ID)
	}
	next("Revise the document so that it addresses every item of feedback below and the general note.")
	if edited {
		b.WriteString("   The items that show the reviewer's edits are already done by then. Keep the reviewer's wording exactly, except where another comment of theirs asks for a change. Line numbers refer to the edited document.\n")
	}
	if len(r.Answers) > 0 {
		b.WriteString("   Treat a checked option as the reviewer's decision: write it into the document and remove that question's `radio` or `checkbox` block. Leave a question marked \"Not answered\" in place unless other feedback settles it.\n")
	}
	hasImages := len(review.Images(content)) > 0
	if hasImages {
		b.WriteString("   Where the reviewer picked an option that has an image, keep that image in the document as the decision, and remove the rejected options' images from the text.\n")
	}
	if r.Path != "" {
		next("Commit the revised file on this worktree branch; do not merge and do not push.")
		next("Call the `create_review` tool with review_id: %d, path: %q, a summary of the document and a concise change_summary of what you changed.", r.ID, reviewedFile(r))
	} else {
		if hasImages {
			next("Do not commit anything. Only for a new or redrawn image, write the file in this checkout under a new name, reference it, and delete it after `create_review` has uploaded it.")
		} else {
			next("Do not touch any file.")
		}
		next("Call the `create_review` tool with review_id: %d, content: <the full revised markdown>, a summary of the document and a concise change_summary of what you changed.", r.ID)
	}
	next("Call `complete_task`. Do not wait for the reviewer to approve: the next version arrives as a new push notification.")
	b.WriteString("\n## Reviewer feedback\n\n")
	b.WriteString(decisionFeedback(r, model.ReviewDecisionChangesRequested, r.Note))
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
		heading := "Original document"
		if edited {
			heading = "Edited document"
		}
		fence := fenceFor(content)
		fmt.Fprintf(&b, "\n## %s\n\n%smarkdown\n%s\n%s\n", heading, fence, strings.TrimRight(content, "\n"), fence)
	}
	return b.String()
}
