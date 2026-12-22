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
