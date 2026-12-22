# Async Document Review P1: Store & Model Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add the `model.Review*` types, the `reviews` and `review_annotations` tables, the `tasks` approval columns, and the store CRUD, version chaining, decision handling, `OpenCount` and 90-day pruning sweep that the rest of the async review feature builds on.

**Architecture:** Pure data layer in `internal/model` (new `review.go`) and `internal/store` (new `reviews*.go` files). One `reviews` row per version, chained by `root_review_id` / `previous_review_id` (spec D1). All schema changes are idempotent (`CREATE ... IF NOT EXISTS`, column checks via `s.columns`). Multi-statement operations run in `s.inTx`. No HTTP, rendering, push or proxy code: those are P2-P5.

**Tech Stack:** Go 1.27, `database/sql` + `modernc.org/sqlite` (single connection, `foreign_keys(1)`), standard `testing`.

**Source spec:** `docs/superpowers/specs/2026-12-22-claudio-async-document-review-design.md` section 16 phase P1, plus sections 5, 6, 7.1, 7.2.

**Out of scope (owned by other plans):** goldmark rendering, `Blocks`, line diff / `diff_summary` computation, `Feedback()` export (P2); HTTP routes, WS events, APNs, setting `Review.URL`, scheduling the daily prune goroutine (P3); `create_review` MCP tool and path rules (P4); building the revision-task prompt and calling `DecideReview` from `POST /decision` (P5); iOS (P6).

## Decisions made in this plan (where the spec is silent or needs adjusting)

1. **No `REFERENCES tasks(id)` on `reviews.task_id` / `reviews.revision_task_id`.** `DeleteTask` deletes task rows directly and the database runs with `foreign_keys(1)`, so a real FK would make deleting a reviewed task fail. `questions.task_id` has no FK either. The self-references `root_review_id` / `previous_review_id` keep their FK but with `ON DELETE SET NULL`, so pruning an old version never blocks on a surviving newer one.
2. **v1 has `root_review_id = NULL`.** The chain root of any row is `COALESCE(root_review_id, id)`.
3. **`NextReviewID` is derived**, not stored: `(SELECT id FROM reviews n WHERE n.previous_review_id = r.id)`.
4. **`diff_summary` is passed in** by the caller (`CreateReviewRequest.DiffSummary`); the store never diffs.
5. **Task approval `pending`:** creating any review with a `task_id` sets `tasks.approval_status='pending'` when it is still `''`. Approve/reject overwrite it.
6. **`DecideReview` creates the revision task inside its own transaction** through a callback, so "freeze review + create task + link" is atomic and the callback sees the annotations as frozen at decision time.
7. **Prune age:** `decided` reviews by `decided_at`; `superseded` reviews by the `created_at` of the version that superseded them (there is no `superseded_at` column).
8. **Idempotent create:** re-posting identical content for the same `(app, path)` while a review of it is `open`/`revising` returns the existing review (`created=false`). Re-posting the same `PreviousReviewID` + same content after the chain already advanced returns the existing next version.

## File Structure

| File | Responsibility |
|---|---|
| Create `internal/model/review.go` | Review constants, `Review`, `ReviewBlock`, `ReviewAnnotation`, `CreateReviewRequest`, `AnnotationInput`, `ReviewDecision`, task approval constants, limits |
| Create `internal/model/review_test.go` | JSON shape tests |
| Modify `internal/model/model.go` (`Task` struct, ~line 265) | `ApprovalStatus`, `ApprovalNote`, `ApprovedAt` fields |
| Create `internal/store/reviews.go` | `reviewSchema`, `migrateReviews`, errors, `CreateReview`, `GetReview`, `ListReviews`, `ReviewVersions`, `FindLiveReview`, `ReopenReview`, `PruneReviews` |
| Create `internal/store/review_annotations.go` | `AddAnnotation`, `UpdateAnnotation`, `DeleteAnnotation`, `ListAnnotations` |
| Create `internal/store/review_decide.go` | `DecideReview` |
| Modify `internal/store/store.go` | call `migrateReviews` in `Open`; `OpenCount` counts open reviews |
| Modify `internal/store/tasks.go` | `addTaskColumns` gets the 3 approval columns; `queryTasks` selects and scans them |
| Create `internal/store/reviews_test.go`, `review_annotations_test.go`, `review_decide_test.go`, `review_prune_test.go` | tests |

Test helper `newStore(t)` (in `internal/store/store_test.go`) returns `(*Store, *time.Time)`; the time pointer is the store's clock, advance it with `*now = now.Add(...)`.

---

### Task 1: Model types and Task approval fields

**Files:**
- Create: `internal/model/review.go`
- Create: `internal/model/review_test.go`
- Modify: `internal/model/model.go` (the `Task` struct)

- [ ] **Step 1: Write the failing test**

`internal/model/review_test.go`:

```go
package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestReviewJSONShape(t *testing.T) {
	root, task := int64(3), int64(9)
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	r := Review{
		ID: 4, RootReviewID: &root, Version: 2, TaskID: &task, App: "claudio", Title: "Spec",
		Summary: "s", Attention: "buzz", Status: ReviewStatusOpen, URL: "/r/4", CreatedAt: at,
		Annotations: []ReviewAnnotation{{ID: 1, ReviewID: 4, Kind: AnnotationKindComment, StartBlock: "b1", EndBlock: "b1", Quote: "q", Source: ReviewSourceWeb}},
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"id":4`, `"root_review_id":3`, `"version":2`, `"task_id":9`, `"status":"open"`, `"annotation_count":0`, `"url":"/r/4"`, `"start_block":"b1"`} {
		if !strings.Contains(s, want) {
			t.Errorf("json %s lacks %s", s, want)
		}
	}
	for _, absent := range []string{`"previous_review_id"`, `"next_review_id"`, `"decision"`, `"decided_at"`, `"content"`} {
		if strings.Contains(s, absent) {
			t.Errorf("json %s should omit %s", s, absent)
		}
	}
}

func TestTaskApprovalFieldsOmittedWhenEmpty(t *testing.T) {
	b, _ := json.Marshal(Task{ID: 1})
	if strings.Contains(string(b), "approval") || strings.Contains(string(b), "approved_at") {
		t.Fatalf("empty approval fields leaked: %s", b)
	}
	at := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	b, _ = json.Marshal(Task{ID: 1, ApprovalStatus: TaskApprovalApproved, ApprovalNote: "ok", ApprovedAt: &at})
	for _, want := range []string{`"approval_status":"approved"`, `"approval_note":"ok"`, `"approved_at"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("json %s lacks %s", b, want)
		}
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `go test ./internal/model/ -run 'TestReviewJSONShape|TestTaskApprovalFields'`
Expected: FAIL to compile (`undefined: Review`).

- [ ] **Step 3: Implement**

`internal/model/review.go`:

```go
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
	MaxReviewNote        = 32 << 10 // bytes
	MaxReviewTitle       = 200      // runes
	// ReviewRetention is how long decided and superseded reviews are kept.
	ReviewRetention = 90 * 24 * time.Hour
)

// Review is one version of a document under review. List calls leave Content, Blocks and
// Annotations empty; GetReview fills Content and Annotations. Blocks is filled by the API (P2/P3).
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
}

// ReviewBlock is one top-level markdown block of a rendered review (filled by internal/review).
type ReviewBlock struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // heading | paragraph | list | code | table | quote | rule
	Level     int    `json:"level,omitempty"`
	LineStart int    `json:"line_start"`
	LineEnd   int    `json:"line_end"`
	HTML      string `json:"html"`
}

// ReviewAnnotation is a comment or a deletion anchored to a text range of one review version.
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
}

// ReviewDecision is the body of POST /api/reviews/{id}/decision.
type ReviewDecision struct {
	Decision string `json:"decision"` // ReviewDecision*
	Note     string `json:"note,omitempty"`
	Source   string `json:"source"` // ReviewSource*
	// ApprovalNote is what is stored in tasks.approval_note (the note plus the formatted
	// annotations, built by the caller). Empty means "use Note".
	ApprovalNote string `json:"-"`
}
```

In `internal/model/model.go`, add to `Task` (after `CompletedAt`):

```go
	ApprovalStatus     string     `json:"approval_status,omitempty"` // TaskApproval*; set by a review decision
	ApprovalNote       string     `json:"approval_note,omitempty"`
	ApprovedAt         *time.Time `json:"approved_at,omitempty"`
```

- [ ] **Step 4: Run tests**

Run: `go test ./internal/model/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/model/review.go internal/model/review_test.go internal/model/model.go
git commit -m "model: Review types, annotation and decision inputs, task approval fields"
```

---

### Task 2: Schema, idempotent migrations, task approval columns

**Files:**
- Create: `internal/store/reviews.go` (schema + migrate + errors only for now)
- Modify: `internal/store/store.go` (`Open`)
- Modify: `internal/store/tasks.go` (`addTaskColumns` ~line 115, `queryTasks` ~line 588)
- Create: `internal/store/reviews_test.go`

- [ ] **Step 1: Write the failing test**

`internal/store/reviews_test.go`:

```go
package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"claudio/internal/model"
)

func TestOpenCreatesReviewTablesAndApprovalColumns(t *testing.T) {
	s, _ := newStore(t)
	for table, cols := range map[string][]string{
		"reviews":            {"root_review_id", "previous_review_id", "version", "task_id", "revision_task_id", "content_sha256", "status", "decision", "decided_source", "decided_at"},
		"review_annotations": {"review_id", "kind", "start_block", "quote", "prefix", "suffix", "line_start", "source", "updated_at"},
		"tasks":              {"approval_status", "approval_note", "approved_at"},
	} {
		have, err := s.columns(table)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cols {
			if !have[c] {
				t.Errorf("%s lacks column %s", table, c)
			}
		}
	}
}

func TestReviewMigrationsAreIdempotentAndUpgradeOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	// A database from before reviews: tasks without the approval columns.
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(preRenameSchema); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	for i := 0; i < 2; i++ { // the second Open must be a no-op
		s, err := Open(path)
		if err != nil {
			t.Fatalf("open #%d: %v", i+1, err)
		}
		cols, _ := s.columns("tasks")
		if !cols["approval_status"] || !cols["approved_at"] {
			t.Fatalf("open #%d: approval columns missing", i+1)
		}
		task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if task.ApprovalStatus != "" || task.ApprovedAt != nil {
			t.Fatalf("new task has approval state: %+v", task)
		}
		s.Close()
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `go test ./internal/store/ -run 'TestOpenCreatesReview|TestReviewMigrations'`
Expected: FAIL (`reviews lacks column ...`, `approval_status` missing).

- [ ] **Step 3: Implement**

`internal/store/reviews.go`:

```go
package store

import (
	"errors"
	"fmt"
)

// ErrReviewNotOpen is returned when a review that must be open (to annotate it, decide it or
// publish a next version of it) is in another state. The API answers 409.
var ErrReviewNotOpen = errors.New("review is not open")

// ErrInvalidReview is returned when a review, annotation or decision fails validation (422).
var ErrInvalidReview = errors.New("invalid review")

// No REFERENCES tasks(id) on task_id / revision_task_id: DeleteTask removes task rows directly
// and a real foreign key would make deleting a reviewed task fail. The self references are
// SET NULL so pruning an old version never blocks on a newer one.
const reviewSchema = `
CREATE TABLE IF NOT EXISTS reviews (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	root_review_id INTEGER REFERENCES reviews(id) ON DELETE SET NULL,
	previous_review_id INTEGER REFERENCES reviews(id) ON DELETE SET NULL,
	version INTEGER NOT NULL DEFAULT 1,
	session_id TEXT NOT NULL DEFAULT '',
	task_id INTEGER,
	revision_task_id INTEGER,
	machine TEXT NOT NULL DEFAULT '',
	cwd TEXT NOT NULL DEFAULT '',
	app TEXT NOT NULL,
	path TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL,
	summary TEXT NOT NULL DEFAULT '',
	change_summary TEXT NOT NULL DEFAULT '',
	diff_summary TEXT NOT NULL DEFAULT '',
	attention TEXT NOT NULL DEFAULT 'buzz',
	content TEXT NOT NULL,
	content_sha256 TEXT NOT NULL,
	status TEXT NOT NULL,
	decision TEXT,
	note TEXT NOT NULL DEFAULT '',
	decided_source TEXT,
	created_at INTEGER NOT NULL,
	decided_at INTEGER
);
CREATE INDEX IF NOT EXISTS reviews_status ON reviews(status);
CREATE INDEX IF NOT EXISTS reviews_root ON reviews(root_review_id);
CREATE INDEX IF NOT EXISTS reviews_path ON reviews(app, path);
CREATE INDEX IF NOT EXISTS reviews_previous ON reviews(previous_review_id);

CREATE TABLE IF NOT EXISTS review_annotations (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	review_id INTEGER NOT NULL REFERENCES reviews(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	start_block TEXT NOT NULL,
	end_block TEXT NOT NULL,
	start_offset INTEGER NOT NULL,
	end_offset INTEGER NOT NULL,
	quote TEXT NOT NULL,
	prefix TEXT NOT NULL DEFAULT '',
	suffix TEXT NOT NULL DEFAULT '',
	line_start INTEGER NOT NULL,
	line_end INTEGER NOT NULL,
	body TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS review_annotations_review ON review_annotations(review_id);
`

// migrateReviews creates the review tables. Safe to run on every Open.
func (s *Store) migrateReviews() error {
	if _, err := s.db.Exec(reviewSchema); err != nil {
		return fmt.Errorf("review schema: %w", err)
	}
	return nil
}
```

`internal/store/store.go`, in `Open`, after the `migrateTasks` block:

```go
	if err := s.migrateReviews(); err != nil {
		db.Close()
		return nil, err
	}
```

`internal/store/tasks.go`, add to the list in `addTaskColumns`:

```go
		{"approval_status", "TEXT NOT NULL DEFAULT ''"}, // '' | pending | approved | rejected (a review's verdict)
		{"approval_note", "TEXT NOT NULL DEFAULT ''"},
		{"approved_at", "INTEGER"},
```

In `queryTasks`: add `t.approval_status, t.approval_note, t.approved_at,` to the SELECT after `t.created_at, t.started_at, t.completed_at,` (keep the `EXISTS(...)` last), and in the scan add `var ... approved sql.NullInt64` to the existing `projectID, started, completed, holdUntil` declaration, then scan `&t.ApprovalStatus, &t.ApprovalNote, &approved` between `&completed` and `&waiting`, and after `t.HoldUntil = millis(holdUntil)` add `t.ApprovedAt = millis(approved)`.

- [ ] **Step 4: Run the store suite**

Run: `go test ./internal/store/`
Expected: PASS (new tests and every existing task test).

- [ ] **Step 5: Commit**

```bash
git add internal/store/reviews.go internal/store/reviews_test.go internal/store/store.go internal/store/tasks.go
git commit -m "store: reviews and review_annotations tables, tasks approval columns (idempotent migration)"
```

---

### Task 3: CreateReview (v1), GetReview, ListReviews, FindLiveReview

**Files:**
- Modify: `internal/store/reviews.go`
- Modify: `internal/store/reviews_test.go`

- [ ] **Step 1: Write the failing tests** (append to `reviews_test.go`; add imports `errors`, `strings`)

```go
func reviewReq(path, content string) model.CreateReviewRequest {
	return model.CreateReviewRequest{App: "claudio", Path: path, Title: "Design", Summary: "please review", Content: content, Machine: "pc", Cwd: "/c/claudio"}
}

func mustCreate(t *testing.T, s *Store, req model.CreateReviewRequest) model.Review {
	t.Helper()
	r, _, err := s.CreateReview(req)
	if err != nil {
		t.Fatalf("CreateReview: %v", err)
	}
	return r
}

func TestCreateReviewStartsOpenV1(t *testing.T) {
	s, now := newStore(t)
	r, created, err := s.CreateReview(reviewReq("docs/a.md", "# A\n\nbody\n"))
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if r.Status != model.ReviewStatusOpen || r.Version != 1 || r.RootReviewID != nil || r.PreviousReviewID != nil {
		t.Fatalf("unexpected v1: %+v", r)
	}
	if r.Attention != "buzz" || !r.CreatedAt.Equal(*now) || r.Content != "# A\n\nbody\n" {
		t.Fatalf("defaults/content wrong: %+v", r)
	}
	got, err := s.GetReview(r.ID)
	if err != nil || got.Title != "Design" || got.Machine != "pc" {
		t.Fatalf("GetReview: %+v %v", got, err)
	}
	if _, err := s.GetReview(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing review: err = %v, want ErrNotFound", err)
	}
}

func TestCreateReviewValidation(t *testing.T) {
	s, _ := newStore(t)
	for name, mod := range map[string]func(*model.CreateReviewRequest){
		"no app":        func(r *model.CreateReviewRequest) { r.App = " " },
		"no title":      func(r *model.CreateReviewRequest) { r.Title = "" },
		"no content":    func(r *model.CreateReviewRequest) { r.Content = "  \n" },
		"long title":    func(r *model.CreateReviewRequest) { r.Title = strings.Repeat("é", model.MaxReviewTitle+1) },
		"huge content":  func(r *model.CreateReviewRequest) { r.Content = strings.Repeat("a", model.MaxReviewContent+1) },
	} {
		req := reviewReq("a.md", "x")
		mod(&req)
		if _, _, err := s.CreateReview(req); !errors.Is(err, ErrInvalidReview) {
			t.Errorf("%s: err = %v, want ErrInvalidReview", name, err)
		}
	}
	req := reviewReq("a.md", "x")
	req.Attention = "loud"
	if r := mustCreate(t, s, req); r.Attention != "buzz" {
		t.Errorf("unknown attention = %q, want buzz", r.Attention)
	}
	req = reviewReq("b.md", "y")
	req.Attention = "silent"
	if r := mustCreate(t, s, req); r.Attention != "silent" {
		t.Errorf("attention = %q, want silent", r.Attention)
	}
}

func TestCreateReviewIsIdempotentForSameContent(t *testing.T) {
	s, _ := newStore(t)
	a := mustCreate(t, s, reviewReq("a.md", "same"))
	b, created, err := s.CreateReview(reviewReq("a.md", "same"))
	if err != nil || created || b.ID != a.ID {
		t.Fatalf("repost: id=%d created=%v err=%v, want id %d created=false", b.ID, created, err, a.ID)
	}
	c, created, _ := s.CreateReview(reviewReq("a.md", "different"))
	if !created || c.ID == a.ID {
		t.Fatalf("different content must be a new review: %+v", c)
	}
	d, created, _ := s.CreateReview(reviewReq("other.md", "same"))
	if !created || d.ID == a.ID {
		t.Fatalf("same content, other path must be a new review: %+v", d)
	}
}

func TestCreateReviewLinksTaskAsPendingApproval(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "write spec"})
	req := reviewReq("a.md", "x")
	req.TaskID = &task.ID
	r := mustCreate(t, s, req)
	if r.TaskID == nil || *r.TaskID != task.ID {
		t.Fatalf("task_id = %v", r.TaskID)
	}
	got, _ := s.GetTask(task.ID)
	if got.ApprovalStatus != model.TaskApprovalPending {
		t.Fatalf("approval_status = %q, want pending", got.ApprovalStatus)
	}
}

func TestListAndFindLiveReviews(t *testing.T) {
	s, _ := newStore(t)
	a := mustCreate(t, s, reviewReq("a.md", "1"))
	b := mustCreate(t, s, reviewReq("b.md", "2"))
	all, err := s.ListReviews("", 10)
	if err != nil || len(all) != 2 || all[0].ID != b.ID || all[0].Content != "" {
		t.Fatalf("ListReviews = %+v %v (want newest first, no content)", all, err)
	}
	open, _ := s.ListReviews(model.ReviewStatusOpen, 1)
	if len(open) != 1 {
		t.Fatalf("limit ignored: %d", len(open))
	}
	live, err := s.FindLiveReview("claudio", "a.md")
	if err != nil || live == nil || live.ID != a.ID {
		t.Fatalf("FindLiveReview = %+v %v", live, err)
	}
	if none, _ := s.FindLiveReview("claudio", "nope.md"); none != nil {
		t.Fatalf("FindLiveReview(nope) = %+v, want nil", none)
	}
}
```

- [ ] **Step 2: Run to verify failure**

Run: `go test ./internal/store/ -run 'Review'`
Expected: FAIL to compile (`s.CreateReview undefined`).

- [ ] **Step 3: Implement** (add to `internal/store/reviews.go`; extend its imports with `crypto/sha256`, `database/sql`, `encoding/hex`, `strings`, `time`, `unicode/utf8`, `claudio/internal/model`)

```go
// nullPtr turns a nullable integer column into a *int64.
func nullPtr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func reviewAttention(a string) string {
	switch a {
	case "badge", "silent":
		return a
	}
	return "buzz"
}

// validateReview checks a request after its blanks were filled in.
func validateReview(req model.CreateReviewRequest) error {
	switch {
	case req.App == "":
		return fmt.Errorf("%w: app required", ErrInvalidReview)
	case req.Title == "":
		return fmt.Errorf("%w: title required", ErrInvalidReview)
	case utf8.RuneCountInString(req.Title) > model.MaxReviewTitle:
		return fmt.Errorf("%w: title is over %d characters", ErrInvalidReview, model.MaxReviewTitle)
	case strings.TrimSpace(req.Content) == "":
		return fmt.Errorf("%w: content required", ErrInvalidReview)
	case len(req.Content) > model.MaxReviewContent:
		return fmt.Errorf("%w: content is over %d bytes", ErrInvalidReview, model.MaxReviewContent)
	}
	return nil
}

// CreateReview stores a review. Without PreviousReviewID it is a new v1 (created=false when an
// identical open or revising review of the same app and path already exists: the agent re-posted).
// With PreviousReviewID it publishes the next version: the previous one must be open or
// revising and becomes superseded. A retry of a publish that already happened returns the
// stored next version (created=false) when the content matches; otherwise ErrReviewNotOpen.
// Chain fields (version, root_review_id, previous_review_id) are set here, never by the caller.
func (s *Store) CreateReview(req model.CreateReviewRequest) (model.Review, bool, error) {
	req.App = strings.TrimSpace(req.App)
	req.Path = strings.TrimSpace(req.Path)
	req.Title = strings.TrimSpace(req.Title)
	req.Attention = reviewAttention(req.Attention)
	sum := sha256.Sum256([]byte(req.Content))
	sha := hex.EncodeToString(sum[:])

	var id int64
	created := true
	err := s.inTx(func(tx *Store) error {
		version, root, prev := 1, (*int64)(nil), (*int64)(nil)
		if req.PreviousReviewID != nil {
			p, err := tx.GetReview(*req.PreviousReviewID)
			if err != nil {
				return err
			}
			switch p.Status {
			case model.ReviewStatusOpen, model.ReviewStatusRevising:
			case model.ReviewStatusSuperseded:
				if p.NextReviewID != nil {
					var nextSha string
					if err := tx.db.QueryRow(`SELECT content_sha256 FROM reviews WHERE id=?`, *p.NextReviewID).Scan(&nextSha); err != nil {
						return err
					}
					if nextSha == sha {
						id, created = *p.NextReviewID, false
						return nil
					}
				}
				return ErrReviewNotOpen
			default:
				return ErrReviewNotOpen
			}
			req.App = cmpOr(req.App, p.App)
			req.Path = cmpOr(req.Path, p.Path)
			req.Title = cmpOr(req.Title, p.Title)
			if req.TaskID == nil {
				req.TaskID = p.TaskID
			}
			version = p.Version + 1
			pid := p.ID
			prev = &pid
			if p.RootReviewID != nil {
				root = p.RootReviewID
			} else {
				root = &pid
			}
		}
		if err := validateReview(req); err != nil {
			return err
		}
		if prev == nil {
			err := tx.db.QueryRow(`SELECT id FROM reviews
				WHERE app=? AND path=? AND content_sha256=? AND status IN ('open','revising') AND (path!='' OR title=?)
				ORDER BY id DESC LIMIT 1`, req.App, req.Path, sha, req.Title).Scan(&id)
			if err == nil {
				created = false
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		} else if _, err := tx.db.Exec(`UPDATE reviews SET status=? WHERE id=?`, model.ReviewStatusSuperseded, *prev); err != nil {
			return err
		}
		res, err := tx.db.Exec(`INSERT INTO reviews(root_review_id, previous_review_id, version, session_id, task_id, machine, cwd,
			app, path, title, summary, change_summary, diff_summary, attention, content, content_sha256, status, created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			root, prev, version, req.SessionID, req.TaskID, req.Machine, req.Cwd,
			req.App, req.Path, req.Title, req.Summary, req.ChangeSummary, req.DiffSummary, req.Attention,
			req.Content, sha, model.ReviewStatusOpen, tx.Now().UnixMilli())
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if req.TaskID != nil {
			_, err = tx.db.Exec(`UPDATE tasks SET approval_status=? WHERE id=? AND approval_status=''`, model.TaskApprovalPending, *req.TaskID)
		}
		return err
	})
	if err != nil {
		return model.Review{}, false, err
	}
	r, err := s.GetReview(id)
	return r, created, err
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

const reviewSelect = `SELECT r.id, r.root_review_id, r.previous_review_id,
	(SELECT n.id FROM reviews n WHERE n.previous_review_id=r.id ORDER BY n.id LIMIT 1),
	r.version, r.session_id, r.task_id, r.revision_task_id, r.machine, r.cwd, r.app, r.path, r.title, r.summary,
	r.change_summary, r.diff_summary, r.attention, r.status, r.decision, r.note, r.decided_source, r.created_at, r.decided_at,
	(SELECT COUNT(*) FROM review_annotations a WHERE a.review_id=r.id)
	FROM reviews r `

// queryReviews returns reviews without Content or Annotations.
func (s *Store) queryReviews(where string, args ...any) ([]model.Review, error) {
	rows, err := s.db.Query(reviewSelect+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Review
	for rows.Next() {
		var r model.Review
		var root, prev, next, taskID, revTask, decidedAt sql.NullInt64
		var decision, source sql.NullString
		var created int64
		if err := rows.Scan(&r.ID, &root, &prev, &next, &r.Version, &r.SessionID, &taskID, &revTask, &r.Machine, &r.Cwd,
			&r.App, &r.Path, &r.Title, &r.Summary, &r.ChangeSummary, &r.DiffSummary, &r.Attention, &r.Status,
			&decision, &r.Note, &source, &created, &decidedAt, &r.AnnotationCount); err != nil {
			return nil, err
		}
		r.RootReviewID, r.PreviousReviewID, r.NextReviewID = nullPtr(root), nullPtr(prev), nullPtr(next)
		r.TaskID, r.RevisionTaskID = nullPtr(taskID), nullPtr(revTask)
		r.Decision, r.DecidedSource = decision.String, source.String
		r.CreatedAt = time.UnixMilli(created)
		r.DecidedAt = millis(decidedAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetReview returns one review with its Content and Annotations (document order), or ErrNotFound.
func (s *Store) GetReview(id int64) (model.Review, error) {
	rs, err := s.queryReviews(`WHERE r.id=?`, id)
	if err != nil {
		return model.Review{}, err
	}
	if len(rs) == 0 {
		return model.Review{}, ErrNotFound
	}
	r := rs[0]
	if err := s.db.QueryRow(`SELECT content FROM reviews WHERE id=?`, id).Scan(&r.Content); err != nil {
		return model.Review{}, err
	}
	if r.Annotations, err = s.ListAnnotations(id); err != nil {
		return model.Review{}, err
	}
	return r, nil
}

// ListReviews returns reviews newest first, without Content or Annotations. status "" means all.
func (s *Store) ListReviews(status string, limit int) ([]model.Review, error) {
	if status == "" {
		return s.queryReviews(`ORDER BY r.id DESC LIMIT ?`, limit)
	}
	return s.queryReviews(`WHERE r.status=? ORDER BY r.id DESC LIMIT ?`, status, limit)
}

// FindLiveReview returns the newest open or revising review of a path, or nil. An empty path
// never matches (content-only reviews have no path to find them by).
func (s *Store) FindLiveReview(app, path string) (*model.Review, error) {
	if path == "" {
		return nil, nil
	}
	rs, err := s.queryReviews(`WHERE r.app=? AND r.path=? AND r.status IN ('open','revising') ORDER BY r.id DESC LIMIT 1`, app, path)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	return &rs[0], nil
}
```

`GetReview` calls `ListAnnotations`, added in Task 5; add this temporary stub at the end of `reviews.go` so the package compiles now, and delete it in Task 5 step 3:

```go
// TEMP stub, replaced in review_annotations.go (Task 5).
func (s *Store) ListAnnotations(reviewID int64) ([]model.ReviewAnnotation, error) { return nil, nil }
```

- [ ] **Step 4: Run tests**

Run: `go test ./internal/store/ -run 'Review'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/store/reviews.go internal/store/reviews_test.go
git commit -m "store: CreateReview v1, GetReview, ListReviews, FindLiveReview"
```

---

### Task 4: Version chaining

**Files:**
- Modify: `internal/store/reviews.go` (add `ReviewVersions`)
- Modify: `internal/store/reviews_test.go`

`CreateReview` already implements chaining (Task 3). This task proves it and adds the history query.

- [ ] **Step 1: Write the failing tests** (append)

```go
func TestPublishNextVersionSupersedesAndChains(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "spec"})
	req := reviewReq("a.md", "v1 text")
	req.TaskID = &task.ID
	v1 := mustCreate(t, s, req)

	next := model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "v2 text", ChangeSummary: "fixed", DiffSummary: "+1 / -1 lines"}
	v2, created, err := s.CreateReview(next)
	if err != nil || !created {
		t.Fatalf("v2: created=%v err=%v", created, err)
	}
	if v2.Version != 2 || v2.RootReviewID == nil || *v2.RootReviewID != v1.ID || *v2.PreviousReviewID != v1.ID {
		t.Fatalf("v2 chain wrong: %+v", v2)
	}
	if v2.App != "claudio" || v2.Path != "a.md" || v2.Title != "Design" || v2.TaskID == nil || *v2.TaskID != task.ID {
		t.Fatalf("v2 did not inherit app/path/title/task: %+v", v2)
	}
	if v2.ChangeSummary != "fixed" || v2.DiffSummary != "+1 / -1 lines" || v2.Status != model.ReviewStatusOpen {
		t.Fatalf("v2 fields: %+v", v2)
	}
	old, _ := s.GetReview(v1.ID)
	if old.Status != model.ReviewStatusSuperseded || old.NextReviewID == nil || *old.NextReviewID != v2.ID {
		t.Fatalf("v1 after v2: %+v", old)
	}

	v3 := mustCreate(t, s, model.CreateReviewRequest{PreviousReviewID: &v2.ID, Content: "v3 text"})
	if v3.Version != 3 || *v3.RootReviewID != v1.ID || *v3.PreviousReviewID != v2.ID {
		t.Fatalf("v3 chain wrong: %+v", v3)
	}
	for _, id := range []int64{v1.ID, v2.ID, v3.ID} { // any version lists the whole history
		vs, err := s.ReviewVersions(id)
		if err != nil || len(vs) != 3 || vs[0].Version != 1 || vs[2].ID != v3.ID {
			t.Fatalf("ReviewVersions(%d) = %+v %v", id, vs, err)
		}
	}
}

func TestPublishNextVersionRules(t *testing.T) {
	s, _ := newStore(t)
	v1 := mustCreate(t, s, reviewReq("a.md", "one"))
	if _, _, err := s.CreateReview(model.CreateReviewRequest{PreviousReviewID: ptr64(999), Content: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown previous: err = %v, want ErrNotFound", err)
	}
	v2 := mustCreate(t, s, model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "two"})
	// Retrying the same publish returns v2 instead of failing or creating v3.
	again, created, err := s.CreateReview(model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "two"})
	if err != nil || created || again.ID != v2.ID {
		t.Fatalf("retry: id=%d created=%v err=%v, want id %d created=false", again.ID, created, err, v2.ID)
	}
	// Different content on an already superseded review is refused.
	if _, _, err := s.CreateReview(model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "other"}); !errors.Is(err, ErrReviewNotOpen) {
		t.Fatalf("publish on superseded: err = %v, want ErrReviewNotOpen", err)
	}
	// Empty content is invalid even in a chain.
	if _, _, err := s.CreateReview(model.CreateReviewRequest{PreviousReviewID: &v2.ID, Content: " "}); !errors.Is(err, ErrInvalidReview) {
		t.Fatalf("empty content: err = %v, want ErrInvalidReview", err)
	}
	if got, _ := s.GetReview(v2.ID); got.Status != model.ReviewStatusOpen {
		t.Fatalf("a failed publish must leave v2 open, got %q", got.Status)
	}
}

func ptr64(n int64) *int64 { return &n }
```

(Add `"errors"` to the test imports if not yet present.)

- [ ] **Step 2: Run to verify failure**

Run: `go test ./internal/store/ -run 'PublishNext'`
Expected: FAIL to compile (`s.ReviewVersions undefined`).

- [ ] **Step 3: Implement** (append to `reviews.go`)

```go
// ReviewVersions returns every version in the chain of review id, oldest first, without
// Content or Annotations. ErrNotFound when id does not exist.
func (s *Store) ReviewVersions(id int64) ([]model.Review, error) {
	if _, err := s.queryReviewExists(id); err != nil {
		return nil, err
	}
	return s.queryReviews(`WHERE COALESCE(r.root_review_id, r.id) = (SELECT COALESCE(root_review_id, id) FROM reviews WHERE id=?)
		ORDER BY r.version ASC, r.id ASC`, id)
}

func (s *Store) queryReviewExists(id int64) (bool, error) {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM reviews WHERE id=?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return err == nil, err
}
```

- [ ] **Step 4: Run tests**

Run: `go test ./internal/store/ -run 'Review|Publish'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/store/reviews.go internal/store/reviews_test.go
git commit -m "store: review version chaining tests and ReviewVersions"
```

---

### Task 5: Annotation CRUD

**Files:**
- Create: `internal/store/review_annotations.go`
- Modify: `internal/store/reviews.go` (delete the TEMP `ListAnnotations` stub)
- Create: `internal/store/review_annotations_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/store/review_annotations_test.go`:

```go
package store

import (
	"errors"
	"strings"
	"testing"

	"claudio/internal/model"
)

func comment(block string, line int, quote string) model.AnnotationInput {
	return model.AnnotationInput{Kind: model.AnnotationKindComment, StartBlock: block, EndBlock: block, StartOffset: 0, EndOffset: len(quote),
		Quote: quote, Prefix: "before ", Suffix: " after", LineStart: line, LineEnd: line, Body: "why?", Source: model.ReviewSourceWeb}
}

func TestAnnotationCRUD(t *testing.T) {
	s, now := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))

	late, err := s.AddAnnotation(r.ID, comment("b9", 20, "late"))
	if err != nil || late.ID == 0 || late.ReviewID != r.ID || !late.CreatedAt.Equal(*now) {
		t.Fatalf("AddAnnotation: %+v %v", late, err)
	}
	del := comment("b1", 3, "early")
	del.Kind, del.Body = model.AnnotationKindDeletion, ""
	early, err := s.AddAnnotation(r.ID, del)
	if err != nil {
		t.Fatal(err)
	}

	got, _ := s.GetReview(r.ID)
	if got.AnnotationCount != 2 || len(got.Annotations) != 2 || got.Annotations[0].ID != early.ID {
		t.Fatalf("annotations must come in document order (line_start): %+v", got.Annotations)
	}

	*now = now.Add(time.Minute)
	upd, err := s.UpdateAnnotation(late.ID, "new body")
	if err != nil || upd.Body != "new body" || !upd.UpdatedAt.After(upd.CreatedAt) {
		t.Fatalf("UpdateAnnotation: %+v %v", upd, err)
	}
	if err := s.DeleteAnnotation(late.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAnnotation(late.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: err = %v, want ErrNotFound", err)
	}
	if _, err := s.UpdateAnnotation(late.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update deleted: err = %v, want ErrNotFound", err)
	}
	if _, err := s.AddAnnotation(9999, comment("b1", 1, "q")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown review: err = %v, want ErrNotFound", err)
	}
}

func TestAnnotationValidation(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	for name, mod := range map[string]func(*model.AnnotationInput){
		"bad kind":     func(a *model.AnnotationInput) { a.Kind = "replacement" },
		"bad block":    func(a *model.AnnotationInput) { a.StartBlock = "4" },
		"bad end":      func(a *model.AnnotationInput) { a.EndBlock = "" },
		"no quote":     func(a *model.AnnotationInput) { a.Quote = "" },
		"bad offset":   func(a *model.AnnotationInput) { a.StartOffset = -2 },
		"zero line":    func(a *model.AnnotationInput) { a.LineStart = 0 },
		"line order":   func(a *model.AnnotationInput) { a.LineEnd = a.LineStart - 1 },
		"bad source":   func(a *model.AnnotationInput) { a.Source = "cli" },
		"big body":     func(a *model.AnnotationInput) { a.Body = strings.Repeat("a", model.MaxAnnotationBody+1) },
	} {
		a := comment("b1", 2, "q")
		mod(&a)
		if _, err := s.AddAnnotation(r.ID, a); !errors.Is(err, ErrInvalidReview) {
			t.Errorf("%s: err = %v, want ErrInvalidReview", name, err)
		}
	}
	whole := comment("b1", 2, "whole block")
	whole.StartOffset, whole.EndOffset = -1, -1 // -1 means the whole block
	if _, err := s.AddAnnotation(r.ID, whole); err != nil {
		t.Errorf("whole-block annotation: %v", err)
	}
}

func TestAnnotationsOnlyWhileOpenAndCapped(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	a, _ := s.AddAnnotation(r.ID, comment("b1", 1, "q"))
	if _, err := s.db.Exec(`UPDATE reviews SET status='decided' WHERE id=?`, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddAnnotation(r.ID, comment("b1", 1, "q")); !errors.Is(err, ErrReviewNotOpen) {
		t.Errorf("add on decided: err = %v, want ErrReviewNotOpen", err)
	}
	if _, err := s.UpdateAnnotation(a.ID, "x"); !errors.Is(err, ErrReviewNotOpen) {
		t.Errorf("update on decided: err = %v, want ErrReviewNotOpen", err)
	}
	if err := s.DeleteAnnotation(a.ID); !errors.Is(err, ErrReviewNotOpen) {
		t.Errorf("delete on decided: err = %v, want ErrReviewNotOpen", err)
	}

	r2 := mustCreate(t, s, reviewReq("b.md", "y"))
	for i := 0; i < model.MaxReviewAnnotations; i++ {
		if _, err := s.AddAnnotation(r2.ID, comment("b1", 1, "q")); err != nil {
			t.Fatalf("annotation %d: %v", i, err)
		}
	}
	if _, err := s.AddAnnotation(r2.ID, comment("b1", 1, "q")); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("annotation %d: err = %v, want ErrInvalidReview", model.MaxReviewAnnotations+1, err)
	}
}
```

Add `"time"` to the imports.

- [ ] **Step 2: Run to verify failure**

Run: `go test ./internal/store/ -run 'Annotation'`
Expected: FAIL to compile (`s.AddAnnotation undefined`).

- [ ] **Step 3: Implement**

Delete the TEMP `ListAnnotations` stub from `reviews.go`. Create `internal/store/review_annotations.go`:

```go
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"

	"claudio/internal/model"
)

var blockID = regexp.MustCompile(`^b\d+$`)

func validateAnnotation(a model.AnnotationInput) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalidReview}, args...)...)
	}
	switch {
	case a.Kind != model.AnnotationKindComment && a.Kind != model.AnnotationKindDeletion:
		return bad("kind must be comment or deletion, got %q", a.Kind)
	case !blockID.MatchString(a.StartBlock) || !blockID.MatchString(a.EndBlock):
		return bad("start_block and end_block must look like b12")
	case a.Quote == "":
		return bad("quote required")
	case a.StartOffset < -1 || a.EndOffset < -1:
		return bad("offsets are -1 (whole block) or >= 0")
	case a.LineStart < 1 || a.LineEnd < a.LineStart:
		return bad("line_start must be >= 1 and line_end >= line_start")
	case a.Source != model.ReviewSourceWeb && a.Source != model.ReviewSourceIOS:
		return bad("source must be web or ios, got %q", a.Source)
	case len(a.Body) > model.MaxAnnotationBody:
		return bad("body is over %d bytes", model.MaxAnnotationBody)
	}
	return nil
}

const annotationSelect = `SELECT id, review_id, kind, start_block, end_block, start_offset, end_offset, quote, prefix, suffix,
	line_start, line_end, body, source, created_at, updated_at FROM review_annotations `

func (s *Store) queryAnnotations(where string, args ...any) ([]model.ReviewAnnotation, error) {
	rows, err := s.db.Query(annotationSelect+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ReviewAnnotation
	for rows.Next() {
		var a model.ReviewAnnotation
		var created, updated int64
		if err := rows.Scan(&a.ID, &a.ReviewID, &a.Kind, &a.StartBlock, &a.EndBlock, &a.StartOffset, &a.EndOffset, &a.Quote,
			&a.Prefix, &a.Suffix, &a.LineStart, &a.LineEnd, &a.Body, &a.Source, &created, &updated); err != nil {
			return nil, err
		}
		a.CreatedAt, a.UpdatedAt = time.UnixMilli(created), time.UnixMilli(updated)
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAnnotations returns a review's annotations in document order (line, offset, then id).
func (s *Store) ListAnnotations(reviewID int64) ([]model.ReviewAnnotation, error) {
	return s.queryAnnotations(`WHERE review_id=? ORDER BY line_start, start_offset, id`, reviewID)
}

// requireOpen returns ErrNotFound for an unknown review and ErrReviewNotOpen unless it is open.
func (s *Store) requireOpen(reviewID int64) error {
	var status string
	err := s.db.QueryRow(`SELECT status FROM reviews WHERE id=?`, reviewID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != model.ReviewStatusOpen {
		return ErrReviewNotOpen
	}
	return nil
}

// AddAnnotation saves an annotation on an open review (at most MaxReviewAnnotations).
func (s *Store) AddAnnotation(reviewID int64, in model.AnnotationInput) (model.ReviewAnnotation, error) {
	var out model.ReviewAnnotation
	err := s.inTx(func(tx *Store) error {
		if err := tx.requireOpen(reviewID); err != nil {
			return err
		}
		if err := validateAnnotation(in); err != nil {
			return err
		}
		var n int
		if err := tx.db.QueryRow(`SELECT COUNT(*) FROM review_annotations WHERE review_id=?`, reviewID).Scan(&n); err != nil {
			return err
		}
		if n >= model.MaxReviewAnnotations {
			return fmt.Errorf("%w: a review takes at most %d annotations", ErrInvalidReview, model.MaxReviewAnnotations)
		}
		now := tx.Now().UnixMilli()
		res, err := tx.db.Exec(`INSERT INTO review_annotations(review_id, kind, start_block, end_block, start_offset, end_offset,
			quote, prefix, suffix, line_start, line_end, body, source, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			reviewID, in.Kind, in.StartBlock, in.EndBlock, in.StartOffset, in.EndOffset, in.Quote, in.Prefix, in.Suffix,
			in.LineStart, in.LineEnd, in.Body, in.Source, now, now)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		as, err := tx.queryAnnotations(`WHERE id=?`, id)
		if err != nil {
			return err
		}
		out = as[0]
		return nil
	})
	return out, err
}

// annotationReview returns the review an annotation belongs to, or ErrNotFound.
func (s *Store) annotationReview(id int64) (int64, error) {
	var reviewID int64
	err := s.db.QueryRow(`SELECT review_id FROM review_annotations WHERE id=?`, id).Scan(&reviewID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return reviewID, err
}

// UpdateAnnotation replaces the body of an annotation on an open review.
func (s *Store) UpdateAnnotation(id int64, body string) (model.ReviewAnnotation, error) {
	if len(body) > model.MaxAnnotationBody {
		return model.ReviewAnnotation{}, fmt.Errorf("%w: body is over %d bytes", ErrInvalidReview, model.MaxAnnotationBody)
	}
	var out model.ReviewAnnotation
	err := s.inTx(func(tx *Store) error {
		reviewID, err := tx.annotationReview(id)
		if err != nil {
			return err
		}
		if err := tx.requireOpen(reviewID); err != nil {
			return err
		}
		if _, err := tx.db.Exec(`UPDATE review_annotations SET body=?, updated_at=? WHERE id=?`, body, tx.Now().UnixMilli(), id); err != nil {
			return err
		}
		as, err := tx.queryAnnotations(`WHERE id=?`, id)
		if err != nil {
			return err
		}
		out = as[0]
		return nil
	})
	return out, err
}

// DeleteAnnotation removes an annotation from an open review.
func (s *Store) DeleteAnnotation(id int64) error {
	return s.inTx(func(tx *Store) error {
		reviewID, err := tx.annotationReview(id)
		if err != nil {
			return err
		}
		if err := tx.requireOpen(reviewID); err != nil {
			return err
		}
		_, err = tx.db.Exec(`DELETE FROM review_annotations WHERE id=?`, id)
		return err
	})
}
```

- [ ] **Step 4: Run tests**

Run: `go test ./internal/store/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/store/review_annotations.go internal/store/reviews.go internal/store/review_annotations_test.go
git commit -m "store: review annotation CRUD with validation, open-only edits and 500 cap"
```

---

### Task 6: DecideReview and ReopenReview

**Files:**
- Create: `internal/store/review_decide.go`
- Modify: `internal/store/reviews.go` (add `ReopenReview`)
- Create: `internal/store/review_decide_test.go`

`DecideReview(id, d, revision)`: first decision wins. On a review that is not `open` it returns the stored review and `ErrReviewNotOpen` (the API answers 409 with that review).

- [ ] **Step 1: Write the failing tests**

`internal/store/review_decide_test.go`:

```go
package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

func decide(d, note string) model.ReviewDecision {
	return model.ReviewDecision{Decision: d, Note: note, Source: model.ReviewSourceIOS}
}

func reviewWithTask(t *testing.T, s *Store, status string) (model.Review, model.Task) {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "write spec"})
	if err != nil {
		t.Fatal(err)
	}
	if status != model.TaskStatusDraft {
		if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, status, task.ID); err != nil {
			t.Fatal(err)
		}
	}
	req := reviewReq("a.md", "text")
	req.TaskID = &task.ID
	return mustCreate(t, s, req), task
}

func TestApproveMarksTaskApprovedAndQueuesDraft(t *testing.T) {
	s, now := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDraft)
	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.ReviewStatusDecided || got.Decision != model.ReviewDecisionApproved || got.DecidedSource != "ios" ||
		got.DecidedAt == nil || !got.DecidedAt.Equal(*now) {
		t.Fatalf("decided review: %+v", got)
	}
	tk, _ := s.GetTask(task.ID)
	if tk.ApprovalStatus != model.TaskApprovalApproved || tk.ApprovedAt == nil || tk.Status != model.TaskStatusQueued {
		t.Fatalf("task after approve: %+v", tk)
	}
}

func TestApproveLeavesDoneTaskDone(t *testing.T) {
	s, _ := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDone)
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	tk, _ := s.GetTask(task.ID)
	if tk.Status != model.TaskStatusDone || tk.ApprovalStatus != model.TaskApprovalApproved {
		t.Fatalf("done task: %+v", tk)
	}
}

func TestApproveWithNoteOrAnnotationsIsApprovedWithNote(t *testing.T) {
	s, _ := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDone)
	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, "ship it, but rename X"), nil)
	if err != nil || got.Decision != model.ReviewDecisionApprovedWithNote {
		t.Fatalf("note upgrade (D7): %+v %v", got, err)
	}
	if tk, _ := s.GetTask(task.ID); tk.ApprovalNote != "ship it, but rename X" {
		t.Fatalf("approval_note = %q", tk.ApprovalNote)
	}

	r2 := mustCreate(t, s, reviewReq("b.md", "text2"))
	if _, err := s.AddAnnotation(r2.ID, comment("b1", 1, "q")); err != nil {
		t.Fatal(err)
	}
	got, err = s.DecideReview(r2.ID, decide(model.ReviewDecisionApproved, ""), nil)
	if err != nil || got.Decision != model.ReviewDecisionApprovedWithNote {
		t.Fatalf("annotation upgrade (D7): %+v %v", got, err)
	}

	r3, task3 := reviewWithTask(t, s, model.TaskStatusDone)
	d := decide(model.ReviewDecisionApprovedWithNote, "n")
	d.ApprovalNote = "n\n\nFeedback on: \"q\"" // the caller's formatted note wins for the task
	if _, err := s.DecideReview(r3.ID, d, nil); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.GetTask(task3.ID); tk.ApprovalNote != d.ApprovalNote {
		t.Fatalf("approval_note = %q, want %q", tk.ApprovalNote, d.ApprovalNote)
	}
}

func TestDecisionValidation(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	for name, d := range map[string]model.ReviewDecision{
		"unknown":                 decide("maybe", ""),
		"with_note needs a note":  decide(model.ReviewDecisionApprovedWithNote, ""),
		"feedback needs a note":   decide(model.ReviewDecisionChangesRequested, " "),
		"bad source":              {Decision: model.ReviewDecisionRejected, Source: "cli"},
	} {
		if _, err := s.DecideReview(r.ID, d, nopRevision); !errors.Is(err, ErrInvalidReview) {
			t.Errorf("%s: err = %v, want ErrInvalidReview", name, err)
		}
	}
	if got, _ := s.GetReview(r.ID); got.Status != model.ReviewStatusOpen {
		t.Fatalf("invalid decisions must not change the review: %q", got.Status)
	}
	if _, err := s.DecideReview(9999, decide(model.ReviewDecisionRejected, ""), nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown review: err = %v, want ErrNotFound", err)
	}
}

func nopRevision(r model.Review) (model.CreateTaskRequest, error) {
	return model.CreateTaskRequest{App: r.App, Title: "Revise", Prompt: "revise"}, nil
}

func TestRejectMarksTaskRejectedWithoutRevision(t *testing.T) {
	s, _ := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDone)
	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, "wrong direction"), nopRevision)
	if err != nil || got.Status != model.ReviewStatusDecided || got.RevisionTaskID != nil {
		t.Fatalf("reject: %+v %v", got, err)
	}
	tk, _ := s.GetTask(task.ID)
	if tk.ApprovalStatus != model.TaskApprovalRejected || tk.ApprovalNote != "wrong direction" || tk.ApprovedAt != nil {
		t.Fatalf("task after reject: %+v", tk)
	}
}

func TestFeedbackFreezesReviewAndQueuesRevisionTask(t *testing.T) {
	s, _ := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDone)
	if _, err := s.AddAnnotation(r.ID, comment("b2", 5, "clarify me")); err != nil {
		t.Fatal(err)
	}
	var seen model.Review
	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "see inline"), func(rv model.Review) (model.CreateTaskRequest, error) {
		seen = rv
		return model.CreateTaskRequest{App: rv.App, Title: "Revise Design (v2)", Prompt: "fix: " + rv.Annotations[0].Quote}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen.Annotations) != 1 || seen.Status != model.ReviewStatusRevising {
		t.Fatalf("callback must see the frozen review with annotations: %+v", seen)
	}
	if got.Status != model.ReviewStatusRevising || got.Decision != model.ReviewDecisionChangesRequested || got.RevisionTaskID == nil {
		t.Fatalf("feedback: %+v", got)
	}
	rt, err := s.GetTask(*got.RevisionTaskID)
	if err != nil || rt.Status != model.TaskStatusQueued || rt.OrchestratorNeeded || rt.Prompt != "fix: clarify me" {
		t.Fatalf("revision task: %+v %v", rt, err)
	}
	if tk, _ := s.GetTask(task.ID); tk.ApprovalStatus != model.TaskApprovalPending {
		t.Fatalf("the original task must stay pending, got %q", tk.ApprovalStatus)
	}
	if _, err := s.AddAnnotation(r.ID, comment("b1", 1, "q")); !errors.Is(err, ErrReviewNotOpen) {
		t.Fatalf("a revising review is frozen: err = %v", err)
	}
}

func TestFeedbackRollsBackWhenRevisionFails(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	boom := errors.New("boom")
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "n"), func(model.Review) (model.CreateTaskRequest, error) {
		return model.CreateTaskRequest{}, boom
	}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got, _ := s.GetReview(r.ID); got.Status != model.ReviewStatusOpen || got.Decision != "" {
		t.Fatalf("rolled back review: %+v", got)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "n"), nil); !errors.Is(err, ErrInvalidReview) {
		t.Fatalf("feedback without a revision callback: err = %v, want ErrInvalidReview", err)
	}
}

func TestFirstDecisionWins(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, "no"), nil); err != nil {
		t.Fatal(err)
	}
	stored, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil)
	if !errors.Is(err, ErrReviewNotOpen) || stored.Decision != model.ReviewDecisionRejected {
		t.Fatalf("second decision: %+v %v, want the stored rejection and ErrReviewNotOpen", stored, err)
	}
}

func TestReopenRevisingReview(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	if _, err := s.ReopenReview(r.ID); !errors.Is(err, ErrReviewNotOpen) {
		t.Fatalf("reopen an open review: err = %v, want ErrReviewNotOpen", err)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "n"), nopRevision); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReopenReview(r.ID)
	if err != nil || got.Status != model.ReviewStatusOpen || got.Decision != "" || got.DecidedAt != nil || got.RevisionTaskID != nil || got.Note != "" {
		t.Fatalf("reopened: %+v %v", got, err)
	}
	if _, err := s.AddAnnotation(r.ID, comment("b1", 1, "q")); err != nil {
		t.Fatalf("annotating a reopened review: %v", err)
	}
	if _, err := s.ReopenReview(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: err = %v, want ErrNotFound", err)
	}
}
```

- [ ] **Step 2: Run to verify failure**

Run: `go test ./internal/store/ -run 'Approve|Decision|Reject|Feedback|FirstDecision|Reopen'`
Expected: FAIL to compile (`s.DecideReview undefined`).

- [ ] **Step 3: Implement**

`internal/store/review_decide.go`:

```go
package store

import (
	"fmt"
	"strings"

	"claudio/internal/model"
)

// DecideReview records the user's decision on an open review. First decision wins: on a review
// that is no longer open it returns the stored review and ErrReviewNotOpen.
//
//   - approved / approved_with_note: status decided. Approved with a note or any annotation is
//     stored as approved_with_note (spec D7). The linked task gets approval_status='approved',
//     approval_note and approved_at; a draft task becomes queued.
//   - rejected: status decided; the linked task gets approval_status='rejected' and the note.
//   - changes_requested: needs a note or an annotation and a non-nil revision callback. Status
//     becomes revising and a queued revision task is created in the same transaction from the
//     request revision returns (it sees the frozen review, annotations included; App defaults
//     to the review's). Its id is stored in revision_task_id. An error from revision rolls
//     everything back.
//
// d.ApprovalNote, when set, is what the task stores instead of d.Note.
func (s *Store) DecideReview(id int64, d model.ReviewDecision, revision func(model.Review) (model.CreateTaskRequest, error)) (model.Review, error) {
	var stored model.Review
	err := s.inTx(func(tx *Store) error {
		r, err := tx.GetReview(id)
		if err != nil {
			return err
		}
		if r.Status != model.ReviewStatusOpen {
			stored = r
			return ErrReviewNotOpen
		}
		d.Note = strings.TrimSpace(d.Note)
		hasFeedback := d.Note != "" || len(r.Annotations) > 0
		bad := func(format string, args ...any) error {
			return fmt.Errorf("%w: "+format, append([]any{ErrInvalidReview}, args...)...)
		}
		if d.Source != model.ReviewSourceWeb && d.Source != model.ReviewSourceIOS {
			return bad("source must be web or ios, got %q", d.Source)
		}
		if len(d.Note) > model.MaxReviewNote {
			return bad("note is over %d bytes", model.MaxReviewNote)
		}
		status := model.ReviewStatusDecided
		switch d.Decision {
		case model.ReviewDecisionApproved:
			if hasFeedback {
				d.Decision = model.ReviewDecisionApprovedWithNote // D7
			}
		case model.ReviewDecisionApprovedWithNote:
			if !hasFeedback {
				return bad("approve with note needs a note or an annotation")
			}
		case model.ReviewDecisionRejected:
		case model.ReviewDecisionChangesRequested:
			if !hasFeedback {
				return bad("send feedback needs a note or an annotation")
			}
			if revision == nil {
				return bad("no revision task builder given")
			}
			status = model.ReviewStatusRevising
		default:
			return bad("unknown decision %q", d.Decision)
		}

		now := tx.Now().UnixMilli()
		if _, err := tx.db.Exec(`UPDATE reviews SET status=?, decision=?, note=?, decided_source=?, decided_at=? WHERE id=?`,
			status, d.Decision, d.Note, d.Source, now, id); err != nil {
			return err
		}
		taskNote := d.ApprovalNote
		if taskNote == "" {
			taskNote = d.Note
		}
		if r.TaskID != nil {
			switch d.Decision {
			case model.ReviewDecisionApproved, model.ReviewDecisionApprovedWithNote:
				if _, err := tx.db.Exec(`UPDATE tasks SET approval_status=?, approval_note=?, approved_at=? WHERE id=?`,
					model.TaskApprovalApproved, taskNote, now, *r.TaskID); err != nil {
					return err
				}
				if _, err := tx.db.Exec(`UPDATE tasks SET status=? WHERE id=? AND status=?`,
					model.TaskStatusQueued, *r.TaskID, model.TaskStatusDraft); err != nil {
					return err
				}
			case model.ReviewDecisionRejected:
				if _, err := tx.db.Exec(`UPDATE tasks SET approval_status=?, approval_note=? WHERE id=?`,
					model.TaskApprovalRejected, taskNote, *r.TaskID); err != nil {
					return err
				}
			}
		}
		if d.Decision == model.ReviewDecisionChangesRequested {
			frozen, err := tx.GetReview(id)
			if err != nil {
				return err
			}
			req, err := revision(frozen)
			if err != nil {
				return err
			}
			if req.App == "" {
				req.App = r.App
			}
			task, err := tx.insertTask(req, false)
			if err != nil {
				return err
			}
			// Straight to queued, bypassing the orchestrator (spec D2).
			if _, err := tx.db.Exec(`UPDATE tasks SET status=?, orchestrator_needed=0 WHERE id=?`, model.TaskStatusQueued, task.ID); err != nil {
				return err
			}
			if _, err := tx.db.Exec(`UPDATE reviews SET revision_task_id=? WHERE id=?`, task.ID, id); err != nil {
				return err
			}
		}
		return nil
	})
	if stored.ID != 0 {
		return stored, err
	}
	if err != nil {
		return model.Review{}, err
	}
	return s.GetReview(id)
}
```

Append to `internal/store/reviews.go`:

```go
// ReopenReview moves a revising review back to open (its revision task was cancelled or failed
// and the user clicked Reopen): the decision, note and revision_task_id are cleared and
// annotations become editable again. ErrReviewNotOpen unless the review is revising.
func (s *Store) ReopenReview(id int64) (model.Review, error) {
	if _, err := s.queryReviewExists(id); err != nil {
		return model.Review{}, err
	}
	res, err := s.db.Exec(`UPDATE reviews SET status=?, decision=NULL, note='', decided_source=NULL, decided_at=NULL, revision_task_id=NULL
		WHERE id=? AND status=?`, model.ReviewStatusOpen, id, model.ReviewStatusRevising)
	if err != nil {
		return model.Review{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Review{}, ErrReviewNotOpen
	}
	return s.GetReview(id)
}
```

- [ ] **Step 4: Run tests**

Run: `go test ./internal/store/`
Expected: PASS. If `TestFeedbackFreezesReviewAndQueuesRevisionTask` fails with a project error, `insertTask` was given a `ProjectID` outside the app; the test passes none.

- [ ] **Step 5: Commit**

```bash
git add internal/store/review_decide.go internal/store/reviews.go internal/store/review_decide_test.go
git commit -m "store: DecideReview (four decisions, task approval wiring, atomic revision task) and ReopenReview"
```

---

### Task 7: OpenCount and the pruning sweep

**Files:**
- Modify: `internal/store/store.go` (`OpenCount`)
- Modify: `internal/store/reviews.go` (add `PruneReviews`)
- Create: `internal/store/review_prune_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/store/review_prune_test.go`:

```go
package store

import (
	"testing"
	"time"

	"claudio/internal/model"
)

func TestOpenCountIncludesOpenReviews(t *testing.T) {
	s, _ := newStore(t)
	if _, _, err := s.Ask(ask("s1", "Which color?")); err != nil {
		t.Fatal(err)
	}
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	mustCreate(t, s, reviewReq("b.md", "y"))
	if n, err := s.OpenCount(); err != nil || n != 3 {
		t.Fatalf("OpenCount = %d %v, want 3 (1 question + 2 reviews)", n, err)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.OpenCount(); n != 2 {
		t.Fatalf("OpenCount after deciding one = %d, want 2", n)
	}
	// A revising review is waiting on the agent, not on the user: it is not counted.
	r2 := mustCreate(t, s, reviewReq("c.md", "z"))
	if _, err := s.DecideReview(r2.ID, decide(model.ReviewDecisionChangesRequested, "n"), nopRevision); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.OpenCount(); n != 2 {
		t.Fatalf("OpenCount with a revising review = %d, want 2", n)
	}
}

func TestPruneReviewsDropsOldDecidedAndSuperseded(t *testing.T) {
	s, now := newStore(t)
	old := mustCreate(t, s, reviewReq("old.md", "old"))
	if _, err := s.AddAnnotation(old.ID, comment("b1", 1, "q")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideReview(old.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
		t.Fatal(err)
	}
	v1 := mustCreate(t, s, reviewReq("chain.md", "one"))
	v2 := mustCreate(t, s, model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "two"}) // supersedes v1 now

	*now = now.Add(model.ReviewRetention - time.Hour) // 1h short of 90 days: nothing goes yet
	if n, err := s.PruneReviews(); err != nil || n != 0 {
		t.Fatalf("early prune = %d %v, want 0", n, err)
	}

	*now = now.Add(2 * time.Hour) // now old and v1 are past retention; v2 is open
	n, err := s.PruneReviews()
	if err != nil || n != 2 {
		t.Fatalf("prune = %d %v, want 2 (old decided + superseded v1)", n, err)
	}
	if _, err := s.GetReview(old.ID); err == nil {
		t.Error("old decided review should be gone")
	}
	var annotations int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM review_annotations`).Scan(&annotations); err != nil || annotations != 0 {
		t.Errorf("annotations left after cascade: %d %v", annotations, err)
	}
	kept, err := s.GetReview(v2.ID)
	if err != nil || kept.Status != model.ReviewStatusOpen {
		t.Fatalf("an open review must survive: %+v %v", kept, err)
	}
	if kept.PreviousReviewID != nil || kept.RootReviewID != nil {
		t.Errorf("links to the pruned v1 should be cleared: prev=%v root=%v", kept.PreviousReviewID, kept.RootReviewID)
	}
	if vs, err := s.ReviewVersions(v2.ID); err != nil || len(vs) != 1 {
		t.Errorf("ReviewVersions after prune = %+v %v", vs, err)
	}
}

func TestPruneKeepsRevisingAndRecentReviews(t *testing.T) {
	s, now := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "n"), nopRevision); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * model.ReviewRetention)
	if n, err := s.PruneReviews(); err != nil || n != 0 {
		t.Fatalf("prune = %d %v, want 0: a revising review waits on a task", n, err)
	}
}
```

- [ ] **Step 2: Run to verify failure**

Run: `go test ./internal/store/ -run 'OpenCount|Prune'`
Expected: FAIL (`OpenCount = 1, want 3`, `s.PruneReviews undefined`).

- [ ] **Step 3: Implement**

In `internal/store/store.go` replace `OpenCount`:

```go
// OpenCount returns what waits on the user: open questions plus open reviews. It is the app
// icon badge.
func (s *Store) OpenCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM questions WHERE status='open')
		+ (SELECT COUNT(*) FROM reviews WHERE status='open')`).Scan(&n)
	return n, err
}
```

Append to `internal/store/reviews.go`:

```go
// PruneReviews deletes decided reviews decided, and superseded reviews superseded, more than
// model.ReviewRetention ago, and returns how many it removed. Their annotations go with them
// (ON DELETE CASCADE); newer versions that pointed at them lose the link. A superseded review's
// age is the created_at of the version that replaced it. Open and revising reviews are never
// pruned. The caller (claudio-server, P3) runs it daily.
func (s *Store) PruneReviews() (int, error) {
	cutoff := s.Now().Add(-model.ReviewRetention).UnixMilli()
	res, err := s.db.Exec(`DELETE FROM reviews WHERE
		(status=? AND COALESCE(decided_at, created_at) < ?)
		OR (status=? AND COALESCE((SELECT n.created_at FROM reviews n WHERE n.previous_review_id=reviews.id ORDER BY n.id LIMIT 1), created_at) < ?)`,
		model.ReviewStatusDecided, cutoff, model.ReviewStatusSuperseded, cutoff)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
```

- [ ] **Step 4: Run tests**

Run: `go test ./internal/store/`
Expected: PASS. If the cascade or `SET NULL` assertions fail, confirm the DSN in `Open` still has `_pragma=foreign_keys(1)`.

- [ ] **Step 5: Commit**

```bash
git add internal/store/store.go internal/store/reviews.go internal/store/review_prune_test.go
git commit -m "store: OpenCount counts open reviews; PruneReviews sweep (90-day retention)"
```

---

### Task 8: Full verification

- [ ] **Step 1: Run the repo gate**

Run: `go vet ./... && go test ./internal/store/... ./internal/model/...`
Expected: no vet output, both packages `ok`.

- [ ] **Step 2: Run the whole Go suite** (a changed `queryTasks` and `OpenCount` reach into the api and runner tests)

Run: `go test ./...`
Expected: all packages `ok`. If an api test compares `OpenCount` or a `Task` struct literally, update the expectation (open reviews now count; approval fields are zero-valued and omitted from JSON).

- [ ] **Step 3: Check the tree**

Run: `git status --short`
Expected: empty. Any leftover change (for example `gofmt -l internal/` listing files) gets formatted with `gofmt -w` and committed as `store: gofmt`.

---

## Self-Review

- **Spec coverage:** 7.1 tables, indexes, task columns (Task 2; deviations 1 and 2 recorded above); 7.2 types (Task 1); section 5 anchors and kinds, 500 cap, body limits (Task 5); section 6 four decisions, D7, task wiring, revision task as queued with `orchestrator_needed=0`, `revision_task_id` (Task 6); version chaining and `task_id` inheritance (Tasks 3-4); `OpenCount` (Task 7); 90-day sweep (Task 7); the `revising -> open` Reopen transition (Task 6). Not covered by design: rendering, diff, routes, push, MCP, the revision prompt text, daily scheduling (listed under out of scope).
- **Placeholders:** none; the only TEMP stub is created and removed within Tasks 3 and 5.
- **Type consistency:** `CreateReview` returns `(model.Review, bool, error)` everywhere; `DecideReview(id, model.ReviewDecision, func(model.Review) (model.CreateTaskRequest, error))` in Tasks 6 and 7; `ErrReviewNotOpen` / `ErrInvalidReview` / `ErrNotFound` used consistently; `nopRevision`, `decide`, `comment`, `reviewReq`, `mustCreate`, `ptr64` are each defined once in the store test package.

## Interfaces other plans rely on

- **model:** `Review`, `ReviewBlock`, `ReviewAnnotation`, `CreateReviewRequest`, `AnnotationInput`, `ReviewDecision`; constants `ReviewStatus{Draft,Open,Decided,Revising,Superseded}`, `ReviewDecision{Approved,ApprovedWithNote,ChangesRequested,Rejected}`, `ReviewEvent{Created,Revised}`, `ReviewSource{Web,IOS}`, `AnnotationKind{Comment,Deletion}`, `TaskApproval{Pending,Approved,Rejected}`, `MaxReview{Content,Annotations,Note,Title}`, `MaxAnnotationBody`, `ReviewRetention`; `Task.ApprovalStatus`, `Task.ApprovalNote`, `Task.ApprovedAt`.
- **store tables:** `reviews`, `review_annotations`, `tasks.approval_status|approval_note|approved_at`.
- **store errors:** `ErrReviewNotOpen` (409), `ErrInvalidReview` (422), existing `ErrNotFound` (404).
- **store methods:** `CreateReview`, `GetReview`, `ListReviews`, `FindLiveReview`, `ReviewVersions`, `AddAnnotation`, `UpdateAnnotation`, `DeleteAnnotation`, `ListAnnotations`, `DecideReview`, `ReopenReview`, `PruneReviews`, and the changed `OpenCount`.
