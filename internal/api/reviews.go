package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/store"
)

// maxReviewBody caps POST /api/reviews: a 1 MiB document plus JSON overhead (spec 7.1).
const maxReviewBody = 2 << 20

func (s *Server) mountReviews(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/reviews", jsonOnly(s.createReview))
	mux.HandleFunc("GET /api/reviews", s.listReviews)
	mux.HandleFunc("GET /api/reviews/{id}", s.getReview)
	mux.HandleFunc("GET /api/reviews/{id}/diff", s.reviewDiff)
	mux.HandleFunc("POST /api/reviews/{id}/annotations", jsonOnly(s.addAnnotation))
	mux.HandleFunc("PATCH /api/reviews/{id}/annotations/{aid}", jsonOnly(s.patchAnnotation))
	mux.HandleFunc("DELETE /api/reviews/{id}/annotations/{aid}", s.deleteAnnotation)
	mux.HandleFunc("POST /api/reviews/{id}/decision", jsonOnly(s.decideReview))
	mux.HandleFunc("DELETE /api/reviews/{id}", s.deleteReview)
}

// jsonOnly rejects a request whose Content-Type is not application/json (spec section 12).
func jsonOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "application/json" {
			writeErr(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		h(w, r)
	}
}

// readBodyJSON is readJSON with a caller-chosen size cap; an oversized body answers 413.
func readBodyJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	err := decodeJSON(http.MaxBytesReader(w, r.Body, limit), v)
	if err == nil {
		return true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeErr(w, http.StatusRequestEntityTooLarge, "request body is over "+strconv.FormatInt(limit, 10)+" bytes")
		return false
	}
	writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
	return false
}

// reviewErr maps a store error to a status.
func reviewErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrReviewNotOpen), errors.Is(err, store.ErrReviewLive):
		writeErr(w, 409, err.Error())
	case errors.Is(err, store.ErrInvalidReview):
		writeErr(w, 422, err.Error())
	default:
		writeErr(w, 500, err.Error())
	}
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		writeErr(w, 400, "bad "+name)
		return 0, false
	}
	return id, true
}

func (s *Server) withURL(r model.Review) model.Review {
	r.URL = s.ReviewBaseURL + "/r/" + strconv.FormatInt(r.ID, 10)
	return r
}

// fullReview is GET /api/reviews/{id}'s answer: the stored review, its rendered blocks and its URL.
func (s *Server) fullReview(id int64) (model.Review, error) {
	r, err := s.Store.GetReview(id)
	if err != nil {
		return model.Review{}, err
	}
	blocks, err := review.Render(r.Content)
	if err != nil {
		return model.Review{}, err
	}
	r.Blocks = make([]model.ReviewBlock, 0, len(blocks))
	for _, b := range blocks {
		r.Blocks = append(r.Blocks, model.ReviewBlock{ID: b.ID, Kind: b.Kind, Level: b.Level,
			LineStart: b.LineStart, LineEnd: b.LineEnd, HTML: b.HTML})
	}
	return s.withURL(r), nil
}

func (s *Server) getReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	rev, err := s.fullReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	writeJSON(w, 200, rev)
}

func (s *Server) listReviews(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", model.ReviewStatusOpen, model.ReviewStatusRevising, model.ReviewStatusDecided,
		model.ReviewStatusSuperseded, model.ReviewStatusDraft:
	default:
		writeErr(w, 422, "unknown status "+strconv.Quote(status))
		return
	}
	limit := 100
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeErr(w, 400, "bad limit")
			return
		}
		limit = min(n, 500)
	}
	app := strings.TrimSpace(q.Get("app"))
	// App is filtered here, so fetch the cap and trim: reviews are few.
	rs, err := s.Store.ListReviews(status, 500)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]model.Review, 0, min(limit, len(rs)))
	for _, rv := range rs {
		if app != "" && rv.App != app {
			continue
		}
		if len(out) == limit {
			break
		}
		out = append(out, s.withURL(brief(rv)))
	}
	writeJSON(w, 200, out)
}

// reviewDiff answers the line diff between a review and its previous version.
func (s *Server) reviewDiff(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	cur, err := s.Store.GetReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	if cur.PreviousReviewID == nil {
		writeErr(w, 404, "review has no previous version")
		return
	}
	prev, err := s.Store.GetReview(*cur.PreviousReviewID)
	if err != nil {
		reviewErr(w, err)
		return
	}
	hunks := review.Diff(prev.Content, cur.Content)
	if hunks == nil {
		hunks = []review.Hunk{}
	}
	writeJSON(w, 200, map[string]any{"from": prev.ID, "to": cur.ID, "hunks": hunks})
}

func decodeJSON(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }
