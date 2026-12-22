package push

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"claudio/internal/model"

	"github.com/sideshow/apns2"
)

// NotifyReview sends the push for a review that was just published: event is
// model.ReviewEventCreated for v1 and model.ReviewEventRevised for v2 and later.
// openCount is the app icon badge (open questions plus open reviews).
func (s *Service) NotifyReview(ctx context.Context, r model.Review, event string, openCount int) {
	if s == nil || s.Sender == nil || s.Store == nil {
		return
	}
	n := BuildReviewNotification(r, event, openCount, s.Topic)
	if n == nil {
		return
	}
	devices, err := s.Store.ListDevices()
	if err != nil {
		log.Printf("apns list devices: %v", err)
		return
	}
	s.sendAll(ctx, devices, n)
}

// BuildReviewNotification builds the alert for a published review (spec section 11), or nil for
// attention "silent" or an unknown event. Attention "badge" gives a badge-only update. The
// payload carries review_id, version and event next to "aps"; tapping it opens the review.
func BuildReviewNotification(r model.Review, event string, openCount int, topic string) *apns2.Notification {
	switch r.Attention {
	case "silent":
		return nil
	case "badge":
		return BuildBadgeUpdate(openCount, topic)
	}
	var title, subtitle, body string
	switch event {
	case model.ReviewEventCreated:
		title = "Review: " + r.Title
		subtitle = fmt.Sprintf("%s · v%d", r.App, r.Version)
		body = orDefault(r.Summary, "Open it to read and annotate.")
	case model.ReviewEventRevised:
		title = fmt.Sprintf("Revised (v%d): %s", r.Version, r.Title)
		subtitle = r.App + " · " + orDefault(r.DiffSummary, "revised")
		body = orDefault(r.ChangeSummary, "A new version is ready to review.")
	default:
		return nil
	}
	payload, _ := json.Marshal(map[string]any{
		"aps": map[string]any{
			"alert": map[string]string{
				"title":    truncate(title, maxTaskTitle),
				"subtitle": truncate(subtitle, maxTaskTitle),
				"body":     truncate(body, maxTaskBody),
			},
			"badge":     openCount,
			"sound":     "default",
			"thread-id": r.App,
		},
		"review_id": r.ID,
		"version":   r.Version,
		"event":     event,
	})
	return &apns2.Notification{
		Topic:    topic,
		PushType: apns2.PushTypeAlert,
		Priority: apns2.PriorityHigh,
		Payload:  payload,
	}
}
