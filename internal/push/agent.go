package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"claudio/internal/model"

	"github.com/sideshow/apns2"
)

// Why an agent's notification reached nobody.
var (
	ErrNoDevices = errors.New("no registered device")
	ErrRejected  = errors.New("every push was rejected")
)

// Notification categories the apps register: what long press offers on a notification with a
// link. Tapping either one opens the link.
const (
	categoryLink     = "AGENT_LINK"      // no task: "Open link"
	categoryLinkTask = "AGENT_LINK_TASK" // with a task: "Open task"
)

// apnsLimit is the largest payload APNs takes.
const apnsLimit = 4096

// Cut shortens a notification's title or body the way task pushes are shortened.
func Cut(title, body string) (string, string) {
	return truncate(title, maxTaskTitle), truncate(body, maxTaskBody)
}

// NotifyAgent sends an agent's notification to every device and returns how many accepted
// it. Unlike the other pushes it reports failure: ErrNoDevices or ErrRejected. Optional bellID
// carries the bell notification id into the push payload.
func (s *Service) NotifyAgent(ctx context.Context, n model.Notification, projectID *int64, bellID ...int64) (int, error) {
	devices, err := s.Store.ListDevices()
	if err != nil {
		return 0, err
	}
	if len(devices) == 0 {
		return 0, ErrNoDevices
	}
	accepted, reason := s.sendAll(ctx, devices, BuildAgentNotification(n, projectID, s.Topic, bellID...))
	if accepted == 0 {
		return 0, fmt.Errorf("%w: %s", ErrRejected, reason)
	}
	return accepted, nil
}

// AgentAlert builds the bell log entry for an agent's notification.
func AgentAlert(n model.Notification, projectID *int64) model.BellNotification {
	var subtitle string
	if n.App != "" {
		subtitle = n.App
		if n.Failed {
			subtitle += " · failed"
		}
		subtitle = truncate(subtitle, maxTaskTitle)
	}
	var link string
	if len(n.Links) > 0 {
		link = n.Links[0].URL
	}
	return model.BellNotification{
		Title:     truncate(n.Title, maxTaskTitle),
		Subtitle:  subtitle,
		App:       n.App,
		Body:      truncate(n.Body, maxTaskBody),
		URL:       link,
		TaskID:    n.TaskID,
		ProjectID: projectID,
		Event:     model.EventAgent,
	}
}

// BuildAgentNotification builds the alert for an agent's notification. url and category are
// present only with a link; only the first link travels in the payload.
func BuildAgentNotification(n model.Notification, projectID *int64, topic string, notificationID ...int64) *apns2.Notification {
	a := AgentAlert(n, projectID)
	alert := map[string]string{"title": a.Title}
	aps := map[string]any{"alert": alert, "sound": "default"}
	if a.Subtitle != "" {
		alert["subtitle"] = a.Subtitle
		aps["thread-id"] = truncate(n.App, maxTaskTitle)
	}
	payload := map[string]any{"aps": aps, "event": model.EventAgent}
	if len(notificationID) > 0 && notificationID[0] > 0 {
		payload["notification_id"] = notificationID[0]
	}
	category := categoryLink
	if n.TaskID != nil {
		payload["task_id"] = *n.TaskID
		category = categoryLinkTask
	}
	if projectID != nil {
		payload["project_id"] = *projectID
	}
	if a.URL != "" {
		payload["url"] = a.URL
		aps["category"] = category
	}
	return alertNotification(payload, alert, n.Body, topic)
}

// alertNotification sets the alert's body, cut to what is left of the payload limit (a long
// link takes from it), and wraps the payload.
func alertNotification(payload map[string]any, alert map[string]string, body, topic string) *apns2.Notification {
	alert["body"] = ""
	b, _ := json.Marshal(payload)
	alert["body"] = truncate(body, min(maxTaskBody, apnsLimit-len(b)-16))
	b, _ = json.Marshal(payload)
	return &apns2.Notification{
		Topic:    topic,
		PushType: apns2.PushTypeAlert,
		Priority: apns2.PriorityHigh,
		Payload:  b,
	}
}
