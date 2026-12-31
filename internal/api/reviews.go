package api

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime"
	"net/http"
	"reflect"
	"slices"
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
	mux.HandleFunc("PUT /api/reviews/{id}/answers/{block}", jsonOnly(s.putAnswer))
	mux.HandleFunc("PUT /api/reviews/{id}/edits/{block}", jsonOnly(s.putEdit))
	mux.HandleFunc("POST /api/reviews/{id}/decision", jsonOnly(s.decideReview))
	mux.HandleFunc("DELETE /api/reviews/{id}", s.deleteReview)
	mux.HandleFunc("PUT /api/review-images/{sha256}", s.putReviewImage)
	mux.HandleFunc("GET /api/review-images/{sha256}", s.getReviewImage)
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
	case transitionErrCode(err) != 0: // a decision that approves the task fires approve
		writeErr(w, transitionErrCode(err), err.Error())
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

// fullReview is GET /api/reviews/{id}'s answer: the stored review, its blocks drawn with the edits, its
// images and its URL. An image whose file is gone is left out, so the page says it is missing.
func (s *Server) fullReview(id int64) (model.Review, error) {
	r, err := s.Store.GetReview(id)
	if err != nil {
		return model.Review{}, err
	}
	if r.Editable, err = s.editable(r); err != nil {
		return model.Review{}, err
	}
	stored := s.linkImages(&r)
	blocks, err := review.RenderImages(r.Content, stored)
	if err != nil {
		return model.Review{}, err
	}
	r.Blocks = make([]model.ReviewBlock, 0, len(blocks))
	var render func(string) (string, error) // made for the first edit: it reads the whole document
	for _, b := range blocks {
		edit := store.EditOf(r.Annotations, b.ID)
		if edit != nil && render == nil {
			render = review.EditRenderer(r.Content, stored)
		}
		drawn, err := drawBlock(b, edit, render)
		if err != nil {
			return model.Review{}, err
		}
		r.Blocks = append(r.Blocks, drawn)
	}
	return s.withURL(r), nil
}

// linkImages gives r's images their addresses, drops those whose file is gone, and returns the
// rest as the renderer takes them.
func (s *Server) linkImages(r *model.Review) map[string]review.ImageSource {
	stored := map[string]review.ImageSource{}
	images := r.Images[:0]
	for _, i := range r.Images {
		if !s.Store.HasImage(i.SHA256) {
			continue
		}
		stored[i.Ref] = review.ImageSource{URL: reviewImagesPath + i.SHA256, Width: i.Width, Height: i.Height}
		i.URL = s.ReviewBaseURL + reviewImagesPath + i.SHA256
		images = append(images, i)
	}
	r.Images = images
	return stored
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

// reviewDiff answers the line diff between a review and its previous version, as the user edited
// it: what is left is what the agent changed.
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
	hunks := review.Diff(prev.TextWithEdits(), cur.Content)
	if hunks == nil {
		hunks = []review.Hunk{}
	}
	writeJSON(w, 200, map[string]any{"from": prev.ID, "to": cur.ID, "hunks": hunks})
}

func decodeJSON(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }

// createReviewBody is POST /api/reviews (the proxy fills path content, summary and the rest).
type createReviewBody struct {
	ReviewID      *int64 `json:"review_id"`
	SessionID     string `json:"session_id"`
	TaskID        *int64 `json:"task_id"`
	Machine       string `json:"machine"`
	Cwd           string `json:"cwd"`
	App           string `json:"app"`
	Path          string `json:"path"`
	Title         string `json:"title"`
	Summary       string `json:"summary"`
	ChangeSummary string `json:"change_summary"`
	Attention     string `json:"attention"`
	Content       string `json:"content"`
	// Images maps a reference in Content to the SHA-256 of an uploaded file.
	Images map[string]string `json:"images"`
}

// createReview stores v1 of a document, or publishes the next version of one (spec sections 4, 6, 8).
// With review_id it supersedes that review. Without it, a live review of the same (app, path) is
// superseded when the content differs, and returned as is when it matches (the agent re-posted).
// A real create sends review.created, review.updated for the superseded version, and the push.
func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
	var body createReviewBody
	if !readBodyJSON(w, r, &body, maxReviewBody) {
		return
	}
	req := model.CreateReviewRequest{
		PreviousReviewID: body.ReviewID, SessionID: body.SessionID, TaskID: body.TaskID,
		Machine: body.Machine, Cwd: body.Cwd, App: body.App, Path: body.Path, Title: body.Title,
		Summary: body.Summary, ChangeSummary: body.ChangeSummary, Attention: body.Attention, Content: body.Content,
	}
	if body.ReviewID != nil {
		// A revision agent runs inside the revision task, and the proxy sends that task's id.
		// The next version must keep the ORIGINATING task so approving it approves that task.
		req.TaskID = nil
	}
	images, err := s.linkedImages(body.Content, body.Images)
	if err != nil {
		reviewErr(w, err)
		return
	}
	req.Images = images
	var prev *model.Review
	if body.ReviewID != nil {
		p, err := s.Store.GetReview(*body.ReviewID)
		if err != nil {
			reviewErr(w, err)
			return
		}
		prev = &p
	} else if live, err := s.Store.FindLiveReview(strings.TrimSpace(body.App), strings.TrimSpace(body.Path)); err != nil {
		writeErr(w, 500, err.Error())
		return
	} else if live != nil {
		p, err := s.Store.GetReview(live.ID)
		if err != nil {
			reviewErr(w, err)
			return
		}
		if p.Content == body.Content && maps.Equal(model.ImageHashes(p.Images), model.ImageHashes(images)) {
			s.writeRepeatedPublish(w, p)
			return
		}
		prev = &p
		req.PreviousReviewID = &p.ID
	}
	if strings.TrimSpace(req.Title) == "" && prev == nil {
		req.Title = defaultTitle(body.Content, body.Path)
	}
	if prev != nil {
		summary := review.Summarize(prev.TextWithEdits(), body.Content)
		summary.ImagesChanged = review.ChangedImages(imagesLeft(*prev), model.ImageHashes(images))
		req.DiffSummary = summary.String()
	}
	// The linked task before the review is stored: a new version inherits the previous one's.
	taskID := req.TaskID
	if taskID == nil && prev != nil {
		taskID = prev.TaskID
	}
	var task model.Task
	if taskID != nil {
		task, _ = s.Store.GetTask(*taskID) // a missing task stays zero and is not announced
	}
	rev, created, err := s.Store.CreateReview(req)
	if err != nil {
		reviewErr(w, err)
		return
	}
	if !created {
		s.writeRepeatedPublish(w, rev)
		return
	}
	answer := s.withURL(brief(rev))
	if prev != nil {
		if old, err := s.Store.GetReview(prev.ID); err == nil {
			s.publishReview("review.updated", old)
			answer.UndeliveredFeedback = undeliveredFeedback(old)
		}
	}
	s.publishReview("review.created", rev)
	if task.ID != 0 { // a first review makes its approval_status pending
		if now, err := s.Store.GetTask(task.ID); err == nil && !reflect.DeepEqual(task, now) {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &now})
		}
	}
	event := model.ReviewEventCreated
	if rev.Version > 1 {
		event = model.ReviewEventRevised
	}
	s.notifyReview(rev, event)
	writeJSON(w, 201, answer)
}

// unwrittenEdits follows feedback with edits that goes to the agent that replaced the version.
const unwrittenEdits = `The reviewer edited or deleted text directly in the previous version, and no file has those changes. Put each text under "After" into the document word for word, and leave deleted text out, except where another comment asks for something else.`

// undeliveredFeedback is the comments, edits and answers on a replaced version that was still open: they never
// went to a revision task, so the agent that replaced it gets them.
func undeliveredFeedback(old model.Review) string {
	if old.Status != model.ReviewStatusSuperseded || old.Decision != "" || len(old.Annotations)+len(old.Answers) == 0 {
		return ""
	}
	feedback := feedbackFor(old, model.ReviewDecisionChangesRequested, "")
	if slices.ContainsFunc(old.Annotations, func(a model.ReviewAnnotation) bool { return a.Kind == model.AnnotationKindEdit }) {
		feedback += "\n" + unwrittenEdits
	}
	return feedback
}

// writeRepeatedPublish answers a publish that made nothing new. It may be the retry of one whose
// reply was lost, so the comments on the replaced version go with it again.
func (s *Server) writeRepeatedPublish(w http.ResponseWriter, rev model.Review) {
	answer := s.withURL(brief(rev))
	if rev.PreviousReviewID != nil {
		old, err := s.Store.GetReview(*rev.PreviousReviewID)
		if err != nil && !errors.Is(err, store.ErrNotFound) { // pruned: nothing left to hand over
			reviewErr(w, err)
			return
		}
		answer.UndeliveredFeedback = undeliveredFeedback(old)
	}
	writeJSON(w, 200, answer)
}

func (s *Server) addAnnotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in model.AnnotationInput
	if !readJSON(w, r, &in) {
		return
	}
	a, created, err := s.Store.AddAnnotationOnce(id, in)
	if errors.Is(err, store.ErrKeyReused) {
		// The first try was saved but its reply was lost, and the text was changed before this
		// one: the new text is an edit of that annotation. A further repeat changes nothing.
		if a.Body == in.Body {
			err = nil
		} else if a, err = s.Store.UpdateAnnotation(a.ID, in.Body); err == nil {
			s.Hub.Publish(model.Event{Type: "review.annotation.updated", ReviewAnnotation: &a})
		}
	}
	if err != nil {
		reviewErr(w, err)
		return
	}
	if created {
		s.Hub.Publish(model.Event{Type: "review.annotation.created", ReviewAnnotation: &a})
	}
	writeJSON(w, 201, a)
}

// annotationOf finds annotation aid among the annotations of review id; 404 when it belongs
// to another review (or none), so a URL cannot reach across reviews.
func (s *Server) annotationOf(w http.ResponseWriter, r *http.Request) (int64, model.ReviewAnnotation, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, model.ReviewAnnotation{}, false
	}
	aid, ok := pathID(w, r, "aid")
	if !ok {
		return 0, model.ReviewAnnotation{}, false
	}
	list, err := s.Store.ListAnnotations(id)
	if err != nil {
		reviewErr(w, err)
		return 0, model.ReviewAnnotation{}, false
	}
	for _, a := range list {
		if a.ID == aid {
			return id, a, true
		}
	}
	writeErr(w, 404, "annotation not found")
	return 0, model.ReviewAnnotation{}, false
}

func (s *Server) patchAnnotation(w http.ResponseWriter, r *http.Request) {
	_, found, ok := s.annotationOf(w, r)
	if !ok {
		return
	}
	var body model.AnnotationUpdate
	if !readJSON(w, r, &body) {
		return
	}
	a, err := s.Store.UpdateAnnotationFrom(found.ID, body)
	if errors.Is(err, store.ErrStale) {
		writeJSON(w, 409, model.AnnotationConflict{Error: "this comment was changed on another device",
			Code: model.ConflictStale, Annotation: a})
		return
	}
	if err != nil {
		reviewErr(w, err)
		return
	}
	s.Hub.Publish(model.Event{Type: "review.annotation.updated", ReviewAnnotation: &a})
	writeJSON(w, 200, a)
}

func (s *Server) deleteAnnotation(w http.ResponseWriter, r *http.Request) {
	_, found, ok := s.annotationOf(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteAnnotation(found.ID); err != nil {
		reviewErr(w, err)
		return
	}
	s.Hub.Publish(model.Event{Type: "review.annotation.deleted", ReviewAnnotation: &found})
	w.WriteHeader(204)
}

// putAnswer saves what the user picked in one question block; an empty selection clears it.
// The options are checked against the document, which never changes within a version.
func (s *Server) putAnswer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in model.AnswerInput
	if !readJSON(w, r, &in) {
		return
	}
	rev, err := s.Store.GetReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	qs, err := review.Questions(rev.Content)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	block := r.PathValue("block")
	i := slices.IndexFunc(qs, func(q review.Question) bool { return q.Block == block })
	if i < 0 {
		writeErr(w, 404, "no such question")
		return
	}
	if err := qs[i].CheckAnswer(in.Selected); err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	a, err := s.Store.SetAnswer(id, block, in)
	if err != nil {
		reviewErr(w, err)
		return
	}
	writeJSON(w, 200, a)
}

// deleteReview removes a decided or superseded review (409 while open or revising).
func (s *Server) deleteReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	rev, err := s.Store.GetReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	// Deleting an edited review fails the job that was to write its edits.
	job, jobErr := s.Store.OrchestrateJobForReview(id)
	if jobErr != nil && !errors.Is(jobErr, store.ErrNotFound) {
		writeErr(w, 500, jobErr.Error())
		return
	}
	if err := s.Store.DeleteReview(id); err != nil {
		reviewErr(w, err)
		return
	}
	if jobErr == nil {
		if after, err := s.Store.GetOrchestrateJob(job.ID); err == nil && after.Error != job.Error {
			s.Hub.Publish(model.Event{Type: "orchestrate.updated", OrchestrateJob: &after})
		}
	}
	s.publishReview("review.deleted", rev)
	w.WriteHeader(204)
}
