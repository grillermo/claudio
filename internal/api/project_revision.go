package api

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/push"
)

// publishRevisionPass announces what an orchestrator pass did about a project revision: a proposal
// is published and pushed like any other document review, and one whose feedback led to no new
// proposal is over.
func (s *Server) publishRevisionPass(res model.SuggestionsResult) {
	if res.ClosedReview != nil {
		s.publishReview("review.updated", *res.ClosedReview)
	}
	if res.Review == nil || !res.ReviewCreated {
		return
	}
	event := model.ReviewEventCreated
	if prev := res.Review.PreviousReviewID; prev != nil {
		event = model.ReviewEventRevised
		if old, err := s.Store.GetReview(*prev); err == nil {
			s.publishReview("review.updated", old)
		}
	}
	s.publishReview("review.created", *res.Review)
	s.notifyReview(*res.Review, event)
}

// decideRevision is decideReview for the review of a project revision: approving applies it,
// rejecting drops it, and changes_requested queues an orchestrator pass with the feedback. Changes
// that could no longer be made are pushed to the user and added to the document.
func (s *Server) decideRevision(w http.ResponseWriter, before model.Review, d model.ReviewDecision) {
	var decided model.Review
	var err error
	unfinished, uerr := s.Store.UnfinishedTasks(before.App)
	if uerr != nil {
		log.Printf("review #%d: list unfinished tasks: %v", before.ID, uerr)
	}
	s.publishingChanges(before.App, func() []model.Task {
		decided, err = s.Store.DecideReview(before.ID, d, nil)
		return nil
	})
	if err != nil {
		s.writeDecideErr(w, before.ID, decided, err)
		return
	}
	s.publishReview("review.updated", decided)
	// A revision cancels tasks without a transition request, so the loop hook runs here.
	for _, old := range unfinished {
		if t, err := s.Store.GetTask(old.ID); err == nil && t.Status == model.TaskStatusCancelled {
			s.afterTaskChanged(t)
		}
	}
	if out := decided.Revision; out != nil {
		for i := range out.Tasks {
			s.Hub.Publish(model.Event{Type: "task.created", Task: &out.Tasks[i]})
		}
		for i := range out.RemovedDependencies {
			s.Hub.Publish(model.Event{Type: "dependency.deleted", Dependency: &out.RemovedDependencies[i]})
		}
		for i := range out.Dependencies {
			s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &out.Dependencies[i]})
		}
		if out.JobID != 0 {
			if job, err := s.Store.GetOrchestrateJob(out.JobID); err == nil {
				s.Hub.Publish(model.Event{Type: "orchestrate.queued", OrchestrateJob: &job})
			}
		}
		if len(out.Skipped) > 0 {
			s.notifySkipped(decided, out.Skipped)
		}
	}
	s.notifyBadge()
	writeJSON(w, 200, s.withURL(brief(decided)))
}

// notifySkipped tells the user which approved changes were not made, without holding up the
// response. The whole list is at the end of the review's document, which the push opens. It does
// not go through deliver, which never pushes a review page: there that would repeat the review's
// own push.
func (s *Server) notifySkipped(r model.Review, skipped []string) {
	req := model.PostNotificationRequest{App: r.App, Title: "Not every change was made", Body: strings.Join(skipped, ". ") + "."}
	if link := s.withURL(r).URL; checkLink(link) == nil { // without ReviewBaseURL it is only a path
		req.Links = []model.NotificationLink{{URL: link, Label: "Open review"}}
	}
	n, err := newNotification(req)
	if err != nil {
		log.Printf("review #%d: tell the user about skipped changes: %v", r.ID, err)
		return
	}
	n.Status = model.NotificationUndelivered
	if n, err = s.Store.AddNotification(n); err != nil {
		log.Printf("review #%d: record the skipped changes: %v", r.ID, err)
		return
	}
	bell, _ := s.recordBell(push.AgentAlert(n, nil))
	if s.Notifier == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := s.Notifier.NotifyAgent(ctx, n, nil, bell.ID); err != nil {
			log.Printf("review #%d: push the skipped changes: %v", r.ID, err)
			return
		}
		if err := s.Store.SetNotificationStatus(n.ID, model.NotificationSent); err != nil {
			log.Printf("notification #%d: sent, but its status was not saved: %v", n.ID, err)
		}
	}()
}
