package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"time"

	"claudio/internal/model"
	"claudio/internal/review"
)

// maxEditRequest is internal/api's cap on PUT .../edits/{block}.
const maxEditRequest = 1 << 20

// editOf is the index of a block's edit in list, or -1.
func editOf(list []annotation, block string) int {
	return slices.IndexFunc(list, func(a annotation) bool { return a.Kind == review.KindEdit && a.StartBlock == block })
}

// drawBlocks is r's blocks with the edits in them. r.Blocks stays the original.
func (s *server) drawBlocks(r *rev) ([]review.Block, error) {
	out := slices.Clone(r.Blocks)
	var render func(string) (string, error) // made for the first edit: it reads the whole document
	for i, b := range out {
		k := editOf(s.anns[r.ID], b.ID)
		if k < 0 {
			continue
		}
		if render == nil {
			render = review.EditRenderer(r.Content, r.stored)
		}
		var err error
		if out[i], err = draw(b, &s.anns[r.ID][k], render); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// draw is block b as edited; only its HTML changes.
func draw(b review.Block, edit *annotation, render func(string) (string, error)) (review.Block, error) {
	html, err := render(edit.Body)
	b.HTML = html
	return b, err
}

// textWithEdits is r's document as the user left it, like model.Review.TextWithEdits.
func (s *server) textWithEdits(r *rev) (string, error) {
	var edits []review.Edit
	for _, a := range s.anns[r.ID] {
		if a.Kind == review.KindEdit {
			edits = append(edits, review.Edit{LineStart: a.LineStart, LineEnd: a.LineEnd, Quote: a.Quote, Body: a.Body})
		}
	}
	return review.ApplyEdits(r.Content, edits)
}

// putEdit answers like internal/api's putEdit and Store.SetEdit, with the same conversion, over
// the in-memory reviews.
func (s *server) putEdit(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	var in model.EditInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxEditRequest)).Decode(&in); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, 413, "request body is too large")
			return
		}
		writeErr(w, 400, "bad json")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rv, ok := s.revs[id]
	if !ok {
		writeErr(w, 404, "no such review")
		return
	}
	if rv.Status != "open" {
		writeErr(w, 409, "review is not open")
		return
	}
	i := slices.IndexFunc(rv.Blocks, func(b review.Block) bool { return b.ID == r.PathValue("block") })
	if i < 0 {
		writeErr(w, 404, "no such block")
		return
	}
	b := rv.Blocks[i]
	if b.Kind == "question" || b.Kind == "rule" || (in.Cell != nil) != (b.Kind == "table") {
		writeErr(w, 422, "this block or cell cannot be edited")
		return
	}
	quote := review.BlockSource(rv.Content, b)
	k := editOf(s.anns[id], b.ID)
	var current *annotation
	if k >= 0 {
		c := s.anns[id][k]
		current = &c
	}
	answer := func(edit *annotation, stale bool) {
		block := b
		if edit != nil {
			var err error
			if block, err = draw(b, edit, review.EditRenderer(rv.Content, rv.stored)); err != nil {
				writeErr(w, 500, err.Error())
				return
			}
		}
		if stale {
			writeJSON(w, 409, map[string]any{"error": "this text was changed on another device", "code": model.ConflictStale,
				"annotation": edit, "block": block})
			return
		}
		writeJSON(w, 200, map[string]any{"annotation": edit, "block": block})
	}
	// The stored times are compared to the millisecond, as the store keeps them.
	same := current == nil && in.ExpectedUpdatedAt == nil ||
		current != nil && in.ExpectedUpdatedAt != nil && current.UpdatedAt.UnixMilli() == in.ExpectedUpdatedAt.UnixMilli()

	from, text := quote, quote // what to convert from, and what the block says now
	if current != nil {
		text = current.Body
		if current.Body != "" { // a deleted block has no text to compare with
			from = current.Body
		}
	}
	var body string
	var err error
	restored := false
	if current != nil && in.Cell == nil { // the original text typed again, however it was written
		original, err := review.ConvertEdit(rv.Content, quote, in.HTML, nil)
		restored = err == nil && original == quote
	}
	if restored {
		body = quote
	} else if body, err = review.ConvertEdit(rv.Content, from, in.HTML, in.Cell); err != nil {
		switch {
		case !same:
			answer(current, true)
		case in.Cell != nil || errors.Is(err, review.ErrUnconvertible): // a cell the table has not is a plain error
			writeErr(w, 422, err.Error())
		default:
			writeErr(w, 500, err.Error())
		}
		return
	}
	switch {
	case in.Source != model.ReviewSourceWeb && in.Source != model.ReviewSourceIOS:
		writeErr(w, 422, "source must be web or ios")
		return
	case body == text: // the same save again
		answer(current, false)
		return
	case !same:
		answer(current, true)
		return
	case body != quote && len(body) > model.MaxEditBody:
		writeErr(w, 422, "the edited text is too long")
		return
	}
	var next *annotation
	if body != quote {
		next = &annotation{ID: s.nextAnn, ReviewID: id, Kind: review.KindEdit, StartBlock: b.ID, EndBlock: b.ID,
			StartOffset: -1, EndOffset: -1, Quote: quote, Body: body, LineStart: b.LineStart, LineEnd: b.LineEnd,
			Source: in.Source, UpdatedAt: time.Now().Truncate(time.Millisecond)}
		if current != nil {
			next.ID = current.ID
			// Always a new updated_at: it is how a stale save is told apart.
			if !next.UpdatedAt.After(current.UpdatedAt) {
				next.UpdatedAt = current.UpdatedAt.Add(time.Millisecond)
			}
		} else {
			s.nextAnn++
		}
	}
	list := slices.Clone(s.anns[id])
	if k >= 0 {
		list = slices.Delete(list, k, k+1)
	}
	if next != nil {
		list = append(list, *next)
	}
	s.anns[id] = list
	log.Printf("edit of %s: %q -> %q", b.ID, quote, body)
	answer(next, false)
}
