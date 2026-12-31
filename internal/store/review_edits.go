package store

import (
	"fmt"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
)

// BlockEdit is what SetEdit takes: the new markdown of one top-level block. The caller has read
// Quote, the block's original markdown, and its lines from the document.
type BlockEdit struct {
	Block              string // "b4"
	LineStart, LineEnd int
	Quote, Body        string     // Body "" deletes the block
	ExpectedUpdatedAt  *time.Time // updated_at of the block's edit the user started from; nil for none
	Source             string
}

// EditOf returns the edit of a block, or nil.
func EditOf(annotations []model.ReviewAnnotation, block string) *model.ReviewAnnotation {
	for _, a := range annotations {
		if a.Kind == model.AnnotationKindEdit && a.StartBlock == block {
			return &a
		}
	}
	return nil
}

// SameEdit reports whether edit, which may be nil, is the version last updated at expected.
func SameEdit(edit *model.ReviewAnnotation, expected *time.Time) bool {
	if edit == nil || expected == nil {
		return edit == nil && expected == nil
	}
	return edit.UpdatedAt.UnixMilli() == expected.UnixMilli()
}

// SetEdit saves the edit of one block of an open review, or removes it when Body is the original
// text again. It returns the block's edit before and after, each nil for none. A repeat of a save
// changes nothing, whatever it expected. When the block has another edit than the expected one,
// that edit is returned as both, with ErrStale.
func (s *Store) SetEdit(reviewID int64, e BlockEdit) (before, after *model.ReviewAnnotation, err error) {
	err = s.inTx(func(tx *Store) error {
		if err := tx.requireOpen(reviewID); err != nil {
			return err
		}
		in := model.AnnotationInput{Kind: model.AnnotationKindEdit, StartBlock: e.Block, EndBlock: e.Block, StartOffset: -1, EndOffset: -1,
			Quote: e.Quote, LineStart: e.LineStart, LineEnd: e.LineEnd, Body: e.Body, Source: e.Source}
		if err := validateAnchor(in); err != nil {
			return err
		}
		as, err := tx.ListAnnotations(reviewID)
		if err != nil {
			return err
		}
		before = EditOf(as, e.Block)
		after = before
		text := e.Quote
		if before != nil {
			text = before.Body
		}
		if e.Body == text {
			return nil
		}
		if !SameEdit(before, e.ExpectedUpdatedAt) {
			return ErrStale
		}
		if e.Body == e.Quote {
			after = nil
			_, err := tx.db.Exec(`DELETE FROM review_annotations WHERE id=?`, before.ID)
			return err
		}
		if len(e.Body) > model.MaxEditBody {
			return fmt.Errorf("%w: the edited text is over %d bytes", ErrInvalidReview, model.MaxEditBody)
		}
		if before == nil {
			_, err = tx.insertAnnotation(reviewID, in)
		} else {
			// Always a new updated_at: it is how a stale save is told apart.
			_, err = tx.db.Exec(`UPDATE review_annotations SET body=?, source=?, updated_at=MAX(?, updated_at+1) WHERE id=?`,
				e.Body, e.Source, tx.Now().UnixMilli(), before.ID)
		}
		if err != nil {
			return err
		}
		// Reading the review applies its edits, so one that cannot be applied is never stored.
		r, err := tx.GetReview(reviewID)
		if err != nil {
			return err
		}
		if len(r.EditedContent) > model.MaxReviewContent {
			return fmt.Errorf("%w: the edited document is over %d bytes", ErrInvalidReview, model.MaxReviewContent)
		}
		after = EditOf(r.Annotations, e.Block)
		return nil
	})
	return before, after, err
}

// editedContent is r.Content with the edits among r.Annotations in it, or "" without edits.
func editedContent(r model.Review) (string, error) {
	var edits []review.Edit
	for _, a := range r.Annotations {
		if a.Kind == model.AnnotationKindEdit {
			edits = append(edits, review.Edit{LineStart: a.LineStart, LineEnd: a.LineEnd, Quote: a.Quote, Body: a.Body})
		}
	}
	if len(edits) == 0 {
		return "", nil
	}
	text, err := review.ApplyEdits(r.Content, edits)
	if err != nil {
		return "", fmt.Errorf("edits of review %d: %w", r.ID, err)
	}
	return text, nil
}
