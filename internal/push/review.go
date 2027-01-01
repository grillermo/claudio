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
// openCount is the app icon badge (open questions plus open reviews). Optional bellID carries
// the bell notification id into the push payload.
func (s *Service) NotifyReview(ctx context.Context, r model.Review, event string, openCount int, bellID ...int64) {
	if s == nil || s.Sender == nil || s.Store == nil {
		return
	}
	n := BuildReviewNotification(r, event, openCount, s.Topic, bellID...)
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

// ReviewAlert builds the bell log entry for a published review alert, or ok=false for silent,
// badge-only or unknown events.
func ReviewAlert(r model.Review, event string) (model.BellNotification, bool) {
	switch r.Attention {
	case "silent", "badge":
		return model.BellNotification{}, false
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
		return model.BellNotification{}, false
	}
	rid := r.ID
	return model.BellNotification{
		Title:    truncate(title, maxTaskTitle),
		Subtitle: truncate(subtitle, maxTaskTitle),
		App:      r.App,
		Body:     truncate(body, maxTaskBody),
		ReviewID: &rid,
		Event:    event,
	}, true
}

// BuildReviewNotification builds the alert for a published review (spec section 11), or nil for
// attention "silent" or an unknown event. Attention "badge" gives a badge-only update. The
// payload carries review_id, version and event next to "aps"; tapping it opens the review.
func BuildReviewNotification(r model.Review, event string, openCount int, topic string, notificationID ...int64) *apns2.Notification {
	switch r.Attention {
	case "silent":
		return nil
	case "badge":
		return BuildBadgeUpdate(openCount, topic)
	}
	a, ok := ReviewAlert(r, event)
	if !ok {
		return nil
	}
	body := map[string]any{
		"aps": map[string]any{
			"alert": map[string]string{
				"title":    a.Title,
				"subtitle": a.Subtitle,
				"body":     a.Body,
			},
			"badge":     openCount,
			"sound":     "default",
			"thread-id": r.App,
		},
		"review_id": r.ID,
		"version":   r.Version,
		"event":     event,
	}
	if len(notificationID) > 0 && notificationID[0] > 0 {
		body["notification_id"] = notificationID[0]
	}
	payload, _ := json.Marshal(body)
	return &apns2.Notification{
		Topic:    topic,
		PushType: apns2.PushTypeAlert,
		Priority: apns2.PriorityHigh,
		Payload:  payload,
	}
}
