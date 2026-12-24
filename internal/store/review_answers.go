package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"claudio/internal/model"
)

// ListAnswers returns what the user picked in a review's questions, in document order.
func (s *Store) ListAnswers(reviewID int64) ([]model.ReviewAnswer, error) {
	rows, err := s.db.Query(`SELECT block, selected, source, updated_at FROM review_answers
		WHERE review_id=? ORDER BY CAST(SUBSTR(block, 2) AS INTEGER)`, reviewID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ReviewAnswer
	for rows.Next() {
		var a model.ReviewAnswer
		var selected string
		var updated int64
		if err := rows.Scan(&a.Block, &selected, &a.Source, &updated); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(selected), &a.Selected); err != nil {
			return nil, fmt.Errorf("review %d answer %s: %w", reviewID, a.Block, err)
		}
		a.UpdatedAt = time.UnixMilli(updated)
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAnswer replaces the answer to one question of an open review; an empty selection removes
// it. The caller has checked the block and the options against the document.
func (s *Store) SetAnswer(reviewID int64, block string, in model.AnswerInput) (model.ReviewAnswer, error) {
	out := model.ReviewAnswer{Block: block, Selected: append([]int{}, in.Selected...), Source: in.Source}
	slices.Sort(out.Selected)
	err := s.inTx(func(tx *Store) error {
		if err := tx.requireOpen(reviewID); err != nil {
			return err
		}
		if !blockID.MatchString(block) {
			return fmt.Errorf("%w: block must look like b12", ErrInvalidReview)
		}
		if in.Source != model.ReviewSourceWeb && in.Source != model.ReviewSourceIOS {
			return fmt.Errorf("%w: source must be web or ios, got %q", ErrInvalidReview, in.Source)
		}
		now := tx.Now().UnixMilli()
		out.UpdatedAt = time.UnixMilli(now)
		if len(out.Selected) == 0 {
			_, err := tx.db.Exec(`DELETE FROM review_answers WHERE review_id=? AND block=?`, reviewID, block)
			return err
		}
		selected, err := json.Marshal(out.Selected)
		if err != nil {
			return err
		}
		_, err = tx.db.Exec(`INSERT INTO review_answers(review_id, block, selected, source, updated_at) VALUES(?,?,?,?,?)
			ON CONFLICT(review_id, block) DO UPDATE SET selected=excluded.selected, source=excluded.source, updated_at=excluded.updated_at`,
			reviewID, block, string(selected), in.Source, now)
		return err
	})
	return out, err
}
