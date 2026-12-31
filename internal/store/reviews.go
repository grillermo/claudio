package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"claudio/internal/model"
	"claudio/internal/review"
)

// ErrReviewNotOpen is returned when a review that must be open (to annotate it, decide it or
// publish a next version of it) is in another state. The API answers 409.
var ErrReviewNotOpen = errors.New("review is not open")

// ErrReviewLive is returned when deleting a review that is still being worked on (draft, open
// or revising). Only decided and superseded reviews can be deleted.
var ErrReviewLive = errors.New("review is still open or revising")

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
CREATE UNIQUE INDEX IF NOT EXISTS review_annotations_edit ON review_annotations(review_id, start_block) WHERE kind='edit';

CREATE TABLE IF NOT EXISTS review_answers (
	review_id INTEGER NOT NULL REFERENCES reviews(id) ON DELETE CASCADE,
	block TEXT NOT NULL,
	selected TEXT NOT NULL,
	source TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (review_id, block)
);

CREATE TABLE IF NOT EXISTS review_images (
	review_id INTEGER NOT NULL REFERENCES reviews(id) ON DELETE CASCADE,
	ref TEXT NOT NULL,
	sha256 TEXT NOT NULL,
	mime TEXT NOT NULL,
	width INTEGER NOT NULL,
	height INTEGER NOT NULL,
	PRIMARY KEY (review_id, ref)
);
CREATE INDEX IF NOT EXISTS review_images_sha ON review_images(sha256);
`

// migrateReviews creates the review tables. Safe to run on every Open.
func (s *Store) migrateReviews() error {
	if _, err := s.db.Exec(reviewSchema); err != nil {
		return fmt.Errorf("review schema: %w", err)
	}
	if _, err := s.db.Exec(projectRevisionSchema); err != nil {
		return fmt.Errorf("project revision schema: %w", err)
	}
	return nil
}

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
	files := map[string]bool{}
	for _, i := range req.Images {
		files[i.SHA256] = true
	}
	if len(files) > review.MaxImages {
		return fmt.Errorf("%w: the document has %d different images, more than %d", ErrInvalidReview, len(files), review.MaxImages)
	}
	return nil
}

// CreateReview stores a review. Without PreviousReviewID it is a new v1 (created=false when an
// identical open or revising review of the same app and path already exists: the agent re-posted).
// With PreviousReviewID it publishes the next version: the previous one must be open or
// revising and becomes superseded. A retry of a publish that already happened returns the
// stored next version (created=false) when the content matches; otherwise ErrReviewNotOpen.
// Chain fields (version, root_review_id, previous_review_id) are set here, never by the caller.
//
// The review of a project revision gets its next version only from an orchestrator pass: a plain
// document in its place could be approved without applying anything.
func (s *Store) CreateReview(req model.CreateReviewRequest) (model.Review, bool, error) {
	if req.PreviousReviewID != nil {
		if is, err := s.IsRevisionReview(*req.PreviousReviewID); err != nil {
			return model.Review{}, false, err
		} else if is {
			return model.Review{}, false, fmt.Errorf("%w: review %d proposes changes to a project: only the orchestrator publishes its next version", ErrInvalidReview, *req.PreviousReviewID)
		}
	}
	return s.createReview(req)
}

func (s *Store) createReview(req model.CreateReviewRequest) (model.Review, bool, error) {
	req.App = strings.TrimSpace(req.App)
	req.Path = strings.TrimSpace(req.Path)
	req.Title = strings.TrimSpace(req.Title)
	req.Attention = reviewAttention(req.Attention)
	sha := contentSHA(req.Content, req.Images)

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
		for _, i := range req.Images {
			if _, err := tx.db.Exec(`INSERT INTO review_images(review_id, ref, sha256, mime, width, height) VALUES(?,?,?,?,?,?)`,
				id, i.Ref, i.SHA256, i.Mime, i.Width, i.Height); err != nil {
				return err
			}
		}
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

// contentSHA identifies what a version shows: its text and its images. Without images it is the
// hash of the text alone, so reviews stored before images existed still match.
func contentSHA(content string, images []model.ReviewImage) string {
	h := sha256.New()
	h.Write([]byte(content))
	hashes := model.ImageHashes(images)
	for _, ref := range slices.Sorted(maps.Keys(hashes)) {
		fmt.Fprintf(h, "\x00%s\x00%s", ref, hashes[ref])
	}
	return hex.EncodeToString(h.Sum(nil))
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

// GetReview returns one review with its Content, EditedContent, Annotations (document order), Answers and Images, or ErrNotFound.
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
	if r.EditedContent, err = editedContent(r); err != nil {
		return model.Review{}, err
	}
	if r.Answers, err = s.ListAnswers(id); err != nil {
		return model.Review{}, err
	}
	if r.Images, err = s.listReviewImages(id); err != nil {
		return model.Review{}, err
	}
	return r, nil
}

// ListReviews returns reviews newest first (callers must clamp limit to a positive value), without Content or Annotations. status "" means all.
func (s *Store) ListReviews(status string, limit int) ([]model.Review, error) {
	if limit < 1 {
		limit = 100 // SQLite reads a negative LIMIT as unbounded
	}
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

// PruneReviews deletes decided reviews decided, and superseded reviews superseded, more than
// model.ReviewRetention ago, and returns how many it removed. Their annotations go with them
// (ON DELETE CASCADE); newer versions that pointed at them lose the link. A superseded review's
// age is the created_at of the version that replaced it. Open and revising reviews are never
// pruned, nor is an edited review whose job is not done: the edits are still to be written. The
// caller (claudio-server, P3) runs it daily.
func (s *Store) PruneReviews() (int, error) {
	cutoff := s.Now().Add(-model.ReviewRetention).UnixMilli()
	var n int
	err := s.inTx(func(tx *Store) error {
		res, err := tx.db.Exec(`DELETE FROM reviews WHERE
		((status=? AND COALESCE(decided_at, created_at) < ?)
		OR (status=? AND COALESCE((SELECT n.created_at FROM reviews n WHERE n.previous_review_id=reviews.id ORDER BY n.id LIMIT 1), created_at) < ?))
		AND NOT EXISTS(SELECT 1 FROM orchestrate_jobs j JOIN review_annotations a ON a.review_id=j.review_id
			WHERE j.review_id=reviews.id AND j.status!=? AND a.kind=?)`,
			model.ReviewStatusDecided, cutoff, model.ReviewStatusSuperseded, cutoff, model.OrchestrateDone, model.AnnotationKindEdit)
		if err != nil {
			return err
		}
		deleted, _ := res.RowsAffected()
		n = int(deleted)
		if n == 0 {
			return nil
		}
		// ON DELETE SET NULL left the survivors of a longer chain with a NULL root. Point each at
		// its predecessor's root (or the predecessor itself) until the whole chain agrees again.
		for {
			res, err := tx.db.Exec(`UPDATE reviews SET root_review_id =
				(SELECT COALESCE(p.root_review_id, p.id) FROM reviews p WHERE p.id = reviews.previous_review_id)
				WHERE previous_review_id IS NOT NULL AND root_review_id IS NULL`)
			if err != nil {
				return err
			}
			if c, _ := res.RowsAffected(); c == 0 {
				return nil
			}
		}
	})
	return n, err
}

// editsLostError is the error of a job whose review was deleted, edits and all, before the job was
// done. RetryOrchestrateJob refuses such a job.
func editsLostError(reviewID int64) string {
	return fmt.Sprintf("review #%d was deleted before its edits were written to the file", reviewID)
}

// DeleteReview removes a decided or superseded review and its annotations (ON DELETE CASCADE).
// A newer version that pointed at it loses the previous link (ON DELETE SET NULL).
// A job that has not done its work with the edits fails, or stays failed, with editsLostError.
// ErrNotFound when id does not exist; ErrReviewLive when the review is draft, open or revising.
func (s *Store) DeleteReview(id int64) error {
	return s.inTx(func(tx *Store) error {
		var status string
		err := tx.db.QueryRow(`SELECT status FROM reviews WHERE id=?`, id).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != model.ReviewStatusDecided && status != model.ReviewStatusSuperseded {
			return ErrReviewLive
		}
		// Before the delete, which takes the edits with it.
		if _, err := tx.db.Exec(`UPDATE orchestrate_jobs SET status=?, error=?, finished_at=?, lease_until=NULL
			WHERE review_id=? AND status IN ('queued','running','failed')
			AND EXISTS(SELECT 1 FROM review_annotations a WHERE a.review_id=orchestrate_jobs.review_id AND a.kind=?)`,
			model.OrchestrateFailed, editsLostError(id),
			tx.Now().UnixMilli(), id, model.AnnotationKindEdit); err != nil {
			return err
		}
		_, err = tx.db.Exec(`DELETE FROM reviews WHERE id=?`, id)
		return err
	})
}
