package api

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/push"
)

// brief is r without the heavy fields: what events, lists and create answers carry.
func brief(r model.Review) model.Review {
	r.Content, r.EditedContent, r.Blocks, r.Annotations, r.Answers, r.Images = "", "", nil, nil, nil, nil
	return r
}

// publishReview sends a review.* event on the hub (without content, blocks or annotations).
func (s *Server) publishReview(typ string, r model.Review) {
	b := s.withURL(brief(r))
	s.Hub.Publish(model.Event{Type: typ, Review: &b})
}

// notifyReview records the bell entry and pushes a published review without holding up the
// response, as notifyTrigger does.
func (s *Server) notifyReview(r model.Review, event string) {
	r = brief(r)
	var bellID int64
	if alert, ok := push.ReviewAlert(r, event); ok {
		if saved, err := s.recordBell(alert); err == nil {
			bellID = saved.ID
		}
	}
	if s.Notifier == nil {
		return
	}
	openCount, err := s.Store.OpenCount()
	if err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.Notifier.NotifyReview(ctx, r, event, openCount, bellID)
	}()
}

// notifyBadge pushes the new open count (a review was decided, so the icon badge drops).
func (s *Server) notifyBadge() {
	if s.Notifier == nil {
		return
	}
	openCount, err := s.Store.OpenCount()
	if err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.Notifier.NotifyBadge(ctx, openCount)
	}()
}

// defaultTitle names a review whose caller gave no title: its first markdown heading, else the
// file name without extension, else "Untitled document".
func defaultTitle(content, path string) string {
	for _, line := range strings.Split(content, "\n") {
		if t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#")); strings.HasPrefix(strings.TrimSpace(line), "#") && t != "" {
			return t
		}
	}
	if path != "" {
		base := filepath.Base(path)
		return strings.TrimSuffix(base, filepath.Ext(base))
	}
	return "Untitled document"
}
