package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"claudio/internal/model"
	"claudio/internal/reviewfile"
	"claudio/internal/store"
)

// revisionProject returns the project a revision task should join: the originating task's
// project, or, once that project is done, a project that follows up on it (one already open for
// that, else a new "Follow-up to <title>" project) so the revision does not go untracked. nil
// means the originating task or its project cannot be read.
// It is called before DecideReview: the callback given to DecideReview runs inside the store
// transaction and must not read the store.
func (s *Server) revisionProject(r model.Review) *int64 {
	if r.TaskID == nil {
		return nil
	}
	task, err := s.Store.GetTask(*r.TaskID)
	if err != nil || task.ProjectID == nil {
		return nil
	}
	p, err := s.Store.GetProject(*task.ProjectID)
	if err != nil {
		return nil
	}
	if p.Status != model.ProjectStatusDone {
		id := p.ID
		return &id
	}
	id, err := s.Store.JoinOrStartFollowUp(p)
	if err != nil {
		return nil
	}
	return &id
}

// decideReview records the user's decision (spec section 6). First decision wins: a review that
// is no longer open answers 409 with the stored review.
//
//	approved / approved_with_note -> review decided, linked task approval_status=approved
//	                                  (+ approval_note = note and annotations; draft task -> queued);
//	                                  a spec (docs/superpowers/specs/*-design.md) also queues one
//	                                  orchestrator job with document_path set to it, and so does
//	                                  any other document, unless it is a plan that has its tasks
//	                                  and no edits
//	rejected                      -> review decided, linked task approval_status=rejected
//	changes_requested             -> review revising, a queued revision task is created atomically
//
// The review of a project revision is decided by decideRevision instead.
//
// Events: review.updated, orchestrate.queued for an approved document that queued a job, then task.updated
// for the linked task (approve/reject) or task.created for the revision task. The icon badge is refreshed because one open review is gone.
func (s *Server) decideReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var d model.ReviewDecision
	if !readJSON(w, r, &d) {
		return
	}
	d.Note = strings.TrimSpace(d.Note)
	before, err := s.Store.GetReview(id)
	if err != nil {
		reviewErr(w, err)
		return
	}
	// Approving stores the note plus the answers and annotations on the task; rejecting stores the
	// note only. Built inside the decision's transaction, so one saved a moment ago is in it.
	d.ApprovalNote = func(r model.Review, d model.ReviewDecision) string {
		if d.Decision == model.ReviewDecisionRejected || (d.Note == "" && len(r.Annotations) == 0 && len(r.Answers) == 0) {
			return d.Note
		}
		return approvalNote(r, d.Decision, d.Note)
	}
	if is, err := s.Store.IsRevisionReview(id); err != nil {
		reviewErr(w, err)
		return
	} else if is {
		s.decideRevision(w, before, d)
		return
	}
	project := s.revisionProject(before)
	revision := func(frozen model.Review) (model.CreateTaskRequest, error) {
		if _, err := reviewfile.EditedText(frozen); err != nil { // the prompt is built from it
			return model.CreateTaskRequest{}, err
		}
		for i := range frozen.Images { // the store leaves the address to the API
			frozen.Images[i].URL = s.ReviewBaseURL + reviewImagesPath + frozen.Images[i].SHA256
		}
		return model.CreateTaskRequest{
			App:       frozen.App,
			Title:     fmt.Sprintf("Revise %s (v%d)", frozen.Title, frozen.Version+1),
			Prompt:    revisionPrompt(frozen),
			ProjectID: project,
			Kind:      model.TaskKindTask,
		}, nil
	}
	decided, err := s.Store.DecideReview(id, d, revision)
	if err != nil {
		s.writeDecideErr(w, id, decided, err)
		return
	}
	s.publishReview("review.updated", decided)
	if decided.Status == model.ReviewStatusDecided && decided.Decision != model.ReviewDecisionRejected {
		// An approved document queued its orchestrator pass in the same transaction.
		if job, err := s.Store.OrchestrateJobForReview(decided.ID); err == nil {
			s.Hub.Publish(model.Event{Type: "orchestrate.queued", OrchestrateJob: &job})
		}
	}
	switch {
	case decided.Status == model.ReviewStatusRevising && decided.RevisionTaskID != nil:
		if t, err := s.Store.GetTask(*decided.RevisionTaskID); err == nil {
			s.Hub.Publish(model.Event{Type: "task.created", Task: &t})
		}
	case decided.TaskID != nil:
		if t, err := s.Store.GetTask(*decided.TaskID); err == nil {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &t})
		}
	}
	s.notifyBadge()
	writeJSON(w, 200, s.withURL(brief(decided)))
}

// writeDecideErr answers a decision that DecideReview refused; stored is the review it returned.
func (s *Server) writeDecideErr(w http.ResponseWriter, id int64, stored model.Review, err error) {
	if errors.Is(err, store.ErrStale) {
		// The page redraws from this answer, so it needs the rendered blocks.
		full, err := s.fullReview(id)
		if err != nil {
			reviewErr(w, err)
			return
		}
		writeJSON(w, http.StatusConflict, model.ReviewConflict{Error: "the comments changed on another device",
			Code: model.ConflictStale, Review: full})
		return
	}
	if stored.ID != 0 { // ErrReviewNotOpen: the stored review travels with the 409
		writeJSON(w, http.StatusConflict, s.withURL(brief(stored)))
		return
	}
	reviewErr(w, err)
}
