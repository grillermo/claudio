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
