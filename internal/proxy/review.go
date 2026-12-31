package proxy

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/reviewfile"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// createReviewTimeout bounds how long create_review retries a server that is down.
var createReviewTimeout = 2 * time.Minute

// CreateReviewInput is the create_review argument.
type CreateReviewInput struct {
	Path          string `json:"path,omitempty" jsonschema:"markdown file to review, relative to cwd or absolute"`
	Content       string `json:"content,omitempty" jsonschema:"markdown content when not backed by a file"`
	Title         string `json:"title,omitempty" jsonschema:"short title; defaults to first heading or filename"`
	Summary       string `json:"summary,omitempty" jsonschema:"2-4 sentences explaining what the document is and what to review"`
	ReviewID      int64  `json:"review_id,omitempty" jsonschema:"previous review id when publishing a revised version"`
	ChangeSummary string `json:"change_summary,omitempty" jsonschema:"brief summary of what changed in this revision (for v2+)"`
	TaskID        int64  `json:"task_id,omitempty" jsonschema:"originating task id; defaults to CLAUDIO_TASK_ID"`
	Attention     string `json:"attention,omitempty" jsonschema:"buzz (default), badge, or silent"`
}

// CreateReviewOutput is the create_review result.
type CreateReviewOutput struct {
	ReviewID int64  `json:"review_id"`
	Version  int    `json:"version"`
	URL      string `json:"url"`
	Status   string `json:"status"`
	Message  string `json:"message"`
}

const createReviewDescription = `Put a markdown document (a spec, a plan, any .md/.txt file) in front of the user for review and return at once. It does not wait for the user.
Commit the document, call create_review, print the returned URL for the user, and finish your turn, or call complete_task if you are in a Claudio task. Do not wait for approval, do not poll, and do not call ask_question about the review: the server pushes a notification to the user's phone, who reads the document in the Claudio app, comments on or deletes any span of text, and decides: approve, approve with a note, send feedback or reject.
The decision reaches Claudio's task system without you: an approval is recorded on the originating task (task_id, which defaults to CLAUDIO_TASK_ID), and every approved document also goes to the orchestrator (a spec becomes plans, a plan or plan index is implemented, and for anything else, such as an evaluation or a proposal, it decides whether a task should follow, usually one that writes a spec), so do not call orchestrate_app for it; "send feedback" queues a revision task that edits the file and calls create_review again with review_id set to this review's id and a change_summary, which publishes the next version and notifies the user again; a rejection is recorded on the task.
Give exactly one of path (a file under your working directory or ~/c, .md/.markdown/.mdx/.txt, at most 1 MiB, UTF-8) or content. summary is required for a first version: 2-4 sentences on what the document is and what to look at. When publishing a revised version, pass review_id and change_summary (summary and title may be left out).
Use get_review later only if you need the user's decision, answers or annotations.
Questions with options: when the document leaves choices to the user, put each one in a fenced block the user answers by tapping. A radio fence takes one option, a checkbox fence takes any number. The lines before the list are the question, each list item is an option (at least two), and an indented line continues an option:
` + "```radio\nWhich store do we use?\n- SQLite (recommended)\n  One file, no server to run.\n- Postgres\n```\n```checkbox\nWhich exports ship first?\n- CSV\n- PDF\n- JSON\n```" + `
Nothing is preselected; say which option you recommend in its text. One question per fence, at the top level of the document (not inside a list or quote), next to the text it is about. Inline markdown works in both. A plain "- [ ]" list is not a question. The answers are sent with the user's decision: they are in the revision task's prompt after "send feedback", in the task's approval note after an approval, and in get_review's feedback, with every option listed, the chosen ones as [x], and unanswered questions marked.
Images: show screens and layouts as real images, never as ASCII art. Reference a committed PNG or JPEG with a path relative to the document. When you offer visual alternatives, give one image per option inside a radio fence and start each option with a bold name ("**A. Bubbles**"). Make a mockup by writing HTML and rendering it to PNG.`

func registerReviewTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{Name: "create_review", Description: createReviewDescription},
		func(ctx context.Context, req *mcp.CallToolRequest, in CreateReviewInput) (*mcp.CallToolResult, CreateReviewOutput, error) {
			out, err := createReview(ctx, c, in)
			return nil, out, err
		})
	registerGetReview(s, c)
}

func createReview(ctx context.Context, c *Client, in CreateReviewInput) (CreateReviewOutput, error) {
	in.Summary = strings.TrimSpace(in.Summary)
	if in.ReviewID == 0 && in.Summary == "" {
		return CreateReviewOutput{}, errors.New("summary is required for a first version (2-4 sentences on what the document is and what to review)")
	}
	switch in.Attention {
	case "", "buzz", "badge", "silent":
	default:
		return CreateReviewOutput{}, fmt.Errorf("attention must be buzz, badge or silent, not %q", in.Attention)
	}
	hasPath, hasContent := strings.TrimSpace(in.Path) != "", strings.TrimSpace(in.Content) != ""
	if hasPath == hasContent {
		return CreateReviewOutput{}, errors.New("give exactly one of path or content")
	}

	req := model.PostReviewRequest{
		ReviewID: in.ReviewID, SessionID: c.Session.ID, Machine: c.Session.Machine, Cwd: c.Session.Cwd,
		Summary: in.Summary, ChangeSummary: strings.TrimSpace(in.ChangeSummary), Attention: in.Attention,
		Title: strings.TrimSpace(in.Title), App: reviewfile.AppFromCwd(c.Session.Cwd),
	}
	if req.App == "" && in.ReviewID == 0 {
		return CreateReviewOutput{}, fmt.Errorf("app is required: this session's directory %q is not inside an app folder (~/c/<app>)", c.Session.Cwd)
	}
	switch {
	case in.TaskID > 0:
		req.TaskID = &in.TaskID
	case c.TaskID != nil:
		id := *c.TaskID
		req.TaskID = &id
	}

	dir := c.Session.Cwd // where a relative image reference starts
	if hasPath {
		doc, err := reviewfile.Read(c.Session.Cwd, in.Path, c.home())
		if err != nil {
			return CreateReviewOutput{}, err
		}
		req.Path, req.Content, dir = doc.Path, doc.Content, doc.Dir
		if req.Title == "" && in.ReviewID == 0 {
			req.Title = doc.Title
		}
	} else {
		if err := reviewfile.CheckContent(in.Content); err != nil {
			return CreateReviewOutput{}, err
		}
		req.Content = in.Content
		if req.Title == "" && in.ReviewID == 0 {
			req.Title = reviewfile.TitleOf(in.Content, "")
		}
	}

	ctx, cancel := context.WithTimeout(ctx, createReviewTimeout)
	defer cancel()
	var previous func() (map[string]string, error)
	if hasContent && in.ReviewID > 0 {
		previous = func() (map[string]string, error) {
			rv, err := c.GetReview(ctx, in.ReviewID)
			if err != nil || rv.Path != "" {
				return map[string]string{}, err
			}
			return model.ImageHashes(rv.Images), nil
		}
	}
	images, err := reviewfile.ReadImages(c.Session.Cwd, dir, c.home(), req.Content, previous)
	if err != nil {
		return CreateReviewOutput{}, serverDown(err)
	}
	req.Images = images.Refs
	if err := reviewfile.Upload(ctx, c.HTTP, c.BaseURL, images.Files, c.maxBackoff()); err != nil {
		return CreateReviewOutput{}, serverDown(err)
	}

	rv, err := c.CreateReview(ctx, req)
	if err != nil {
		return CreateReviewOutput{}, serverDown(err)
	}
	url := reviewfile.AbsURL(c.BaseURL, rv.URL)
	msg := fmt.Sprintf("Review #%d (v%d) is open at %s. The user is notified on their phone. Do not wait for the decision: print this URL and finish your turn", rv.ID, rv.Version, url)
	if c.TaskID != nil || req.TaskID != nil {
		msg += ", then call complete_task"
	}
	msg += "."
	if rv.Version > 1 {
		msg += " The previous version is superseded."
	}
	if len(images.Warnings) > 0 {
		msg += " Warning: " + strings.Join(images.Warnings, "; ") + "."
	}
	if rv.UndeliveredFeedback != "" {
		msg += " The user had already commented on, edited or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\n" + rv.UndeliveredFeedback
	}
	return CreateReviewOutput{ReviewID: rv.ID, Version: rv.Version, URL: url, Status: rv.Status, Message: msg}, nil
}

// serverDown names the fallback when err means the server did not answer in time.
func serverDown(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("claudio-server did not accept the review (%w); if it stays down, fall back to the Plannotator flow", err)
	}
	return err
}

// GetReviewInput is the get_review argument.
type GetReviewInput struct {
	ReviewID       int64 `json:"review_id" jsonschema:"id returned by create_review"`
	IncludeContent bool  `json:"include_content,omitempty" jsonschema:"also return the text of the document with the user's edits in it, in review.content"`
}

// GetReviewOutput is the get_review result.
type GetReviewOutput struct {
	Review   model.Review `json:"review"`
	Feedback string       `json:"feedback"`
}

const getReviewDescription = `Read the state of a review made with create_review: its status (open, revising, decided, superseded), the user's decision and note, its annotations, its answers (option indexes per question block), and "feedback", the same markdown the revision task is given (the answers spelled out, then comments, deletions and the text the user edited, in document order, with line numbers and quotes). Use it to find out what the user decided after a resume, or to read the annotations of a review you are revising. Pass include_content to also get the text of the document, exactly as the user left it: with the edits they made in the review already in it. Use it when its file is missing or may have changed. Line numbers in annotations and feedback are those of the text before the edits, and empty content with edits in the feedback means they deleted everything. "review.images" lists the document's images (reference, URL, width, height): download a URL to look at one. It returns at once and never waits for the user.`

func registerGetReview(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{Name: "get_review", Description: getReviewDescription},
		func(ctx context.Context, req *mcp.CallToolRequest, in GetReviewInput) (*mcp.CallToolResult, GetReviewOutput, error) {
			out, err := getReview(ctx, c, in)
			return nil, out, err
		})
}

func getReview(ctx context.Context, c *Client, in GetReviewInput) (GetReviewOutput, error) {
	if in.ReviewID <= 0 {
		return GetReviewOutput{}, errors.New("review_id is required")
	}
	rv, err := c.GetReview(ctx, in.ReviewID)
	if err != nil {
		return GetReviewOutput{}, err
	}
	answers, err := review.Answers(rv.Content, rv.AnswerPicks())
	if err != nil {
		return GetReviewOutput{}, err
	}
	content := ""
	if in.IncludeContent {
		content = rv.TextWithEdits()
	}
	rv.Blocks, rv.Content, rv.EditedContent = nil, content, ""
	rv.URL = reviewfile.AbsURL(c.BaseURL, rv.URL)
	for i := range rv.Images {
		rv.Images[i].URL = reviewfile.AbsURL(c.BaseURL, rv.Images[i].URL)
	}

	sorted := append([]model.ReviewAnnotation(nil), rv.Annotations...)
	sort.SliceStable(sorted, func(i, j int) bool {
		bi, bj := review.BlockNumber(sorted[i].StartBlock), review.BlockNumber(sorted[j].StartBlock)
		if bi != bj {
			return bi < bj
		}
		if sorted[i].StartOffset != sorted[j].StartOffset {
			return sorted[i].StartOffset < sorted[j].StartOffset
		}
		return sorted[i].ID < sorted[j].ID
	})
	anns := make([]review.Annotation, len(sorted))
	for i, a := range sorted {
		anns[i] = review.Annotation{Kind: a.Kind, StartBlock: a.StartBlock, EndBlock: a.EndBlock, StartOffset: a.StartOffset,
			EndOffset: a.EndOffset, Quote: a.Quote, Body: a.Body, LineStart: a.LineStart, LineEnd: a.LineEnd}
	}
	feedback := ""
	if len(anns) > 0 || len(answers) > 0 || strings.TrimSpace(rv.Note) != "" {
		feedback = review.Feedback(review.FeedbackInput{Path: rv.Path, Version: rv.Version, Decision: rv.Decision, Note: rv.Note, Answers: answers, Annotations: anns})
	}
	return GetReviewOutput{Review: rv, Feedback: feedback}, nil
}
