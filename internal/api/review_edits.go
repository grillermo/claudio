package api

import (
	"errors"
	"net/http"
	"slices"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/store"
)

// maxEditRequest caps PUT .../edits/{block}: a block's text with the markup a browser adds.
const maxEditRequest = 1 << 20

// editable reports whether the text of r can be edited: it is open, and not the review of a
// project revision, whose text is generated from the proposal.
func (s *Server) editable(r model.Review) (bool, error) {
	if r.Status != model.ReviewStatusOpen {
		return false, nil
	}
	revision, err := s.Store.IsRevisionReview(r.ID)
	return !revision, err
}

// drawBlock is block b of a document with the user's edit, if any, in it. Everything but the HTML
// stays the original's, so an edit never moves the ids and lines that comments and answers use.
func drawBlock(content string, b review.Block, edit *model.ReviewAnnotation, images map[string]review.ImageSource) (model.ReviewBlock, error) {
	out := model.ReviewBlock{ID: b.ID, Kind: b.Kind, Level: b.Level, LineStart: b.LineStart, LineEnd: b.LineEnd, HTML: b.HTML}
	if edit == nil {
		return out, nil
	}
	drawn, err := review.RenderEditedBlock(content, b.ID, edit.Body, images)
	out.HTML = drawn.HTML
	return out, err
}

// putEdit saves the user's new text of one block, sent as the HTML of the edited element. Text
// equal to the original removes the edit. The answer has the block's edit and the block redrawn.
func (s *Server) putEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in model.EditInput
	if !readBodyJSON(w, r, &in, maxEditRequest) {
		return
	}
	rev, err := s.Store.GetReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	if rev.Status != model.ReviewStatusOpen {
		reviewErr(w, store.ErrReviewNotOpen)
		return
	}
	if ok, err := s.editable(rev); err != nil {
		reviewErr(w, err)
		return
	} else if !ok {
		writeErr(w, 422, "the text of a project revision is generated and cannot be edited")
		return
	}
	images := s.linkImages(&rev)
	blocks, err := review.RenderImages(rev.Content, images)
	if err != nil {
		reviewErr(w, err)
		return
	}
	i := slices.IndexFunc(blocks, func(b review.Block) bool { return b.ID == r.PathValue("block") })
	if i < 0 {
		writeErr(w, 404, "no such block")
		return
	}
	b := blocks[i]
	switch {
	case b.Kind == "question" || b.Kind == "rule":
		writeErr(w, 422, "a "+b.Kind+" cannot be edited")
		return
	case (in.Cell != nil) != (b.Kind == "table"):
		writeErr(w, 422, "cell is required for a table, and only for a table")
		return
	}
	answer := func(edit *model.ReviewAnnotation, stale bool) {
		block, err := drawBlock(rev.Content, b, edit, images)
		if err != nil {
			reviewErr(w, err)
			return
		}
		if stale {
			writeJSON(w, http.StatusConflict, model.EditConflict{Error: "this text was changed on another device",
				Code: model.ConflictStale, Annotation: edit, Block: block})
			return
		}
		writeJSON(w, 200, model.EditResult{Annotation: edit, Block: block})
	}

	quote := review.BlockSource(rev.Content, b)
	current := store.EditOf(rev.Annotations, b.ID)
	from := quote
	if current != nil && current.Body != "" { // a deleted block has no text to compare with
		from = current.Body
	}
	body, err := review.ConvertEdit(rev.Content, from, in.HTML, in.Cell)
	if err != nil {
		switch {
		case !store.SameEdit(current, in.ExpectedUpdatedAt): // it was made from another text
			answer(current, true)
		case in.Cell != nil || errors.Is(err, review.ErrUnconvertible): // a cell the table has not is a plain error
			writeErr(w, 422, err.Error())
		default:
			reviewErr(w, err)
		}
		return
	}
	before, after, err := s.Store.SetEdit(id, store.BlockEdit{Block: b.ID, LineStart: b.LineStart, LineEnd: b.LineEnd,
		Quote: quote, Body: body, ExpectedUpdatedAt: in.ExpectedUpdatedAt, Source: in.Source})
	if errors.Is(err, store.ErrStale) {
		answer(after, true)
		return
	}
	if err != nil {
		reviewErr(w, err)
		return
	}
	switch {
	case before == nil && after != nil:
		s.Hub.Publish(model.Event{Type: "review.annotation.created", ReviewAnnotation: after})
	case before != nil && after == nil:
		s.Hub.Publish(model.Event{Type: "review.annotation.deleted", ReviewAnnotation: before})
	case before != after:
		s.Hub.Publish(model.Event{Type: "review.annotation.updated", ReviewAnnotation: after})
	}
	answer(after, false)
}
