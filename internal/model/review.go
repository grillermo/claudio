package model

import "time"

// Review statuses. draft is reserved: create_review always starts a review in open.
const (
	ReviewStatusDraft      = "draft"
	ReviewStatusOpen       = "open"
	ReviewStatusDecided    = "decided"
	ReviewStatusRevising   = "revising"
	ReviewStatusSuperseded = "superseded"

	ReviewDecisionApproved         = "approved"
	ReviewDecisionApprovedWithNote = "approved_with_note"
	ReviewDecisionChangesRequested = "changes_requested"
	ReviewDecisionRejected         = "rejected"

	// Push payload "event" values.
	ReviewEventCreated = "review_created"
	ReviewEventRevised = "review_revised"

	ReviewSourceWeb = "web"
	ReviewSourceIOS = "ios"

	AnnotationKindComment  = "comment"
	AnnotationKindDeletion = "deletion"
	// AnnotationKindEdit is the new text of one block, written by the user: Quote is the block's
	// markdown and Body what replaces it ("" deletes the block). A block has at most one, saved
	// only with PUT /api/reviews/{id}/edits/{block}.
	AnnotationKindEdit = "edit"
)

// tasks.approval_status values ("" means no review is attached).
const (
	TaskApprovalPending  = "pending"
	TaskApprovalApproved = "approved"
	TaskApprovalRejected = "rejected"
)

// Limits (spec 7.1). Content and title are checked in bytes and runes respectively.
const (
	MaxReviewContent     = 1 << 20  // bytes of markdown
	MaxReviewAnnotations = 500      // per review
	MaxAnnotationBody    = 16 << 10 // bytes
	MaxEditBody          = 64 << 10 // bytes of one block's new markdown
	MaxReviewNote        = 32 << 10 // bytes
	MaxReviewTitle       = 200      // runes
	// ReviewRetention is how long decided and superseded reviews are kept.
	ReviewRetention = 90 * 24 * time.Hour
)

// Review is one version of a document under review. List calls leave Content, Blocks,
// Annotations and Answers empty; GetReview fills all but Blocks. Blocks is filled by the API (P2/P3).
type Review struct {
	ID               int64              `json:"id"`
	RootReviewID     *int64             `json:"root_review_id,omitempty"` // nil on v1
	PreviousReviewID *int64             `json:"previous_review_id,omitempty"`
	NextReviewID     *int64             `json:"next_review_id,omitempty"` // set once superseded
	Version          int                `json:"version"`
	SessionID        string             `json:"session_id,omitempty"`
	TaskID           *int64             `json:"task_id,omitempty"`
	RevisionTaskID   *int64             `json:"revision_task_id,omitempty"`
	Machine          string             `json:"machine,omitempty"`
	Cwd              string             `json:"cwd,omitempty"`
	App              string             `json:"app"`
	Path             string             `json:"path,omitempty"`
	Title            string             `json:"title"`
	Summary          string             `json:"summary"`
	ChangeSummary    string             `json:"change_summary,omitempty"`
	DiffSummary      string             `json:"diff_summary,omitempty"`
	Attention        string             `json:"attention"`
	Status           string             `json:"status"`
	Decision         string             `json:"decision,omitempty"`
	Note             string             `json:"note,omitempty"`
	DecidedSource    string             `json:"decided_source,omitempty"`
	AnnotationCount  int                `json:"annotation_count"`
	URL              string             `json:"url"` // filled by the API, never by the store
	CreatedAt        time.Time          `json:"created_at"`
	DecidedAt        *time.Time         `json:"decided_at,omitempty"`
	Content          string             `json:"content,omitempty"`
	Blocks           []ReviewBlock      `json:"blocks,omitempty"`
	Annotations      []ReviewAnnotation `json:"annotations,omitempty"`
	Answers          []ReviewAnswer     `json:"answers,omitempty"`
	Images           []ReviewImage      `json:"images,omitempty"`
	// UndeliveredFeedback is set only in the answer to publishing a new version over one that was
	// still open: the comments and answers the user had given on it, which no revision task ever got.
	UndeliveredFeedback string `json:"undelivered_feedback,omitempty"`
	// EditedContent is Content with the user's edits in it, filled by GetReview only when there are
	// edits. Read it through TextWithEdits: it is also "" when the edits delete everything.
	EditedContent string `json:"edited_content,omitempty"`
	// Editable is filled by the API: PUT .../edits/{block} takes edits of this review now.
	Editable bool `json:"editable,omitempty"`
	// Revision is set only by Store.DecideReview, on the review of a project revision.
	Revision *RevisionOutcome `json:"-"`
}

// TextWithEdits is the document as the user left it: Content with their edits in it.
func (r Review) TextWithEdits() string {
	for _, a := range r.Annotations {
		if a.Kind == AnnotationKindEdit {
			return r.EditedContent
		}
	}
	return r.Content
}

// ReviewBlock is one top-level markdown block of a rendered review (filled by internal/review).
type ReviewBlock struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // heading | paragraph | list | code | table | quote | rule | question
	Level     int    `json:"level,omitempty"`
	LineStart int    `json:"line_start"`
	LineEnd   int    `json:"line_end"`
	HTML      string `json:"html"`
}

// ImagesPath is the route of a stored image, before its SHA-256.
const ImagesPath = "/api/review-images/"

// ReviewImage is a stored image: one reference of a review or, without Ref, the answer to an upload
// or an image of a task.
type ReviewImage struct {
	Ref    string `json:"ref,omitempty"` // as written in the document
	SHA256 string `json:"sha256"`
	Mime   string `json:"mime"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	URL    string `json:"url,omitempty"` // of a review or an upload: filled by the API, not by the store
}

// ImageHashes maps each reference to its file hash.
func ImageHashes(images []ReviewImage) map[string]string {
	out := make(map[string]string, len(images))
	for _, i := range images {
		out[i.Ref] = i.SHA256
	}
	return out
}

// ReviewAnnotation is a comment, a deletion or an edit anchored to a text range of one review version.
type ReviewAnnotation struct {
	ID          int64     `json:"id"`
	ReviewID    int64     `json:"review_id"`
	Kind        string    `json:"kind"` // AnnotationKind*
	StartBlock  string    `json:"start_block"`
	EndBlock    string    `json:"end_block"`
	StartOffset int       `json:"start_offset"`
	EndOffset   int       `json:"end_offset"`
	Quote       string    `json:"quote"`
	Prefix      string    `json:"prefix,omitempty"`
	Suffix      string    `json:"suffix,omitempty"`
	LineStart   int       `json:"line_start"`
	LineEnd     int       `json:"line_end"`
	Body        string    `json:"body,omitempty"`
	Source      string    `json:"source"` // ReviewSource*
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ReviewAnswer is what the user picked in one question block of a review (a radio or checkbox
// fence, see internal/review/questions.go). An unanswered question has none.
type ReviewAnswer struct {
	Block     string    `json:"block"`    // "b4"
	Selected  []int     `json:"selected"` // option indexes, ascending, never empty when stored
	Source    string    `json:"source"`   // ReviewSource*
	UpdatedAt time.Time `json:"updated_at"`
}

// AnswerPicks is a review's answers by block id, as internal/review takes them.
func (r Review) AnswerPicks() map[string][]int {
	picks := make(map[string][]int, len(r.Answers))
	for _, a := range r.Answers {
		picks[a.Block] = a.Selected
	}
	return picks
}

// AnswerInput is the body of PUT /api/reviews/{id}/answers/{block}. An empty Selected clears
// the answer.
type AnswerInput struct {
	Selected []int  `json:"selected"`
	Source   string `json:"source"`
}

// CreateReviewRequest is what Store.CreateReview takes. With PreviousReviewID set it publishes
// the next version of that review; App, Path, Title and TaskID then default to the previous
// version's.
type CreateReviewRequest struct {
	PreviousReviewID *int64
	SessionID        string
	TaskID           *int64
	Machine          string
	Cwd              string
	App              string
	Path             string
	Title            string
	Summary          string
	ChangeSummary    string
	DiffSummary      string // computed by the caller; the store does not diff
	Attention        string // badge | buzz | silent; anything else becomes buzz (spec D6)
	Content          string
	Images           []ReviewImage // files already stored (Store.UseImage), one per reference
}

// AnnotationInput is the body of POST /api/reviews/{id}/annotations.
type AnnotationInput struct {
	Kind        string `json:"kind"`
	StartBlock  string `json:"start_block"`
	EndBlock    string `json:"end_block"`
	StartOffset int    `json:"start_offset"`
	EndOffset   int    `json:"end_offset"`
	Quote       string `json:"quote"`
	Prefix      string `json:"prefix,omitempty"`
	Suffix      string `json:"suffix,omitempty"`
	LineStart   int    `json:"line_start"`
	LineEnd     int    `json:"line_end"`
	Body        string `json:"body,omitempty"`
	Source      string `json:"source"`
	// ClientKey is an id the page makes for this annotation and sends again when it retries, so a
	// lost reply does not save it twice. Optional.
	ClientKey string `json:"client_key,omitempty"`
}

// AnnotationUpdate is the body of PATCH /api/reviews/{id}/annotations/{aid}. With
// ExpectedUpdatedAt (the updated_at the edit started from), a body someone else changed since is
// not overwritten. Older pages send none: last write wins.
type AnnotationUpdate struct {
	Body              string     `json:"body"`
	ExpectedUpdatedAt *time.Time `json:"expected_updated_at,omitempty"`
}

// AnnotationConflict is the 409 body of a stale AnnotationUpdate: the annotation as it is now.
type AnnotationConflict struct {
	Error      string           `json:"error"`
	Code       string           `json:"code"` // ConflictStale
	Annotation ReviewAnnotation `json:"annotation"`
}

// EditInput is the body of PUT /api/reviews/{id}/edits/{block}.
type EditInput struct {
	// Cell is the number of the edited cell of a table, and nil for any other block.
	Cell *int `json:"cell"`
	// HTML is the edited element as the browser has it. It is only read, never stored or shown.
	HTML string `json:"html"`
	// ExpectedUpdatedAt is the updated_at of the block's edit as the page knew it; nil for none.
	ExpectedUpdatedAt *time.Time `json:"expected_updated_at"`
	Source            string     `json:"source"` // ReviewSource*
}

// EditResult answers a saved EditInput. Annotation is null when the block has its original text.
type EditResult struct {
	Annotation *ReviewAnnotation `json:"annotation"`
	Block      ReviewBlock       `json:"block"`
}

// EditConflict is the 409 body of a stale EditInput: the block's edit as it is now (null when it
// was reverted) and the block drawn with it.
type EditConflict struct {
	Error      string            `json:"error"`
	Code       string            `json:"code"` // ConflictStale
	Annotation *ReviewAnnotation `json:"annotation"`
	Block      ReviewBlock       `json:"block"`
}

// ReviewDecision is the body of POST /api/reviews/{id}/decision.
type ReviewDecision struct {
	Decision string `json:"decision"` // ReviewDecision*
	Note     string `json:"note,omitempty"`
	Source   string `json:"source"` // ReviewSource*
	// Seen are the comments the page showed when the user decided. When the review has others by
	// then, the decision is refused (409, code "stale") so the user can read them first. Older
	// pages send none and skip the check.
	Seen *[]SeenAnnotation `json:"seen,omitempty"`
	// ApprovalNote builds what is stored in tasks.approval_note from the review as it is inside
	// the decision's transaction (the note plus the formatted annotations). nil means "use Note".
	ApprovalNote func(Review, ReviewDecision) string `json:"-"`
}

// SeenAnnotation names one version of an annotation.
type SeenAnnotation struct {
	ID        int64     `json:"id"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ReviewConflict is the 409 body of a decision made without having seen every comment.
type ReviewConflict struct {
	Error  string `json:"error"`
	Code   string `json:"code"` // ConflictStale
	Review Review `json:"review"`
}

// PostReviewRequest is the body of POST /api/reviews, sent by claudio-proxy and the claudio CLI.
// With ReviewID set it publishes the next version of that review (App, Path, Title and TaskID
// then default to the previous version's); without it, it creates version 1. The server
// computes diff_summary itself and never reads the filesystem (spec D4).
type PostReviewRequest struct {
	ReviewID      int64  `json:"review_id,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	TaskID        *int64 `json:"task_id,omitempty"`
	Machine       string `json:"machine,omitempty"`
	Cwd           string `json:"cwd,omitempty"`
	App           string `json:"app,omitempty"`
	Path          string `json:"path,omitempty"`
	Title         string `json:"title,omitempty"`
	Summary       string `json:"summary,omitempty"`
	ChangeSummary string `json:"change_summary,omitempty"`
	Attention     string `json:"attention,omitempty"`
	Content       string `json:"content"`
	// Images maps each local reference, as written in Content, to the SHA-256 of a file sent
	// before with PUT /api/review-images/{sha256}. An older server ignores it.
	Images map[string]string `json:"images,omitempty"`
}
