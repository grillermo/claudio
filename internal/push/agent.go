package push

import (
	"bytes"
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
// it. Unlike the other pushes it reports failure: ErrNoDevices or ErrRejected.
func (s *Service) NotifyAgent(ctx context.Context, n model.Notification, projectID *int64) (int, error) {
	devices, err := s.Store.ListDevices()
	if err != nil {
		return 0, err
	}
	if len(devices) == 0 {
		return 0, ErrNoDevices
	}
	accepted, reason := s.sendAll(ctx, devices, BuildAgentNotification(n, projectID, s.Topic))
	if accepted == 0 {
		return 0, fmt.Errorf("%w: %s", ErrRejected, reason)
	}
	return accepted, nil
}

// BuildAgentNotification builds the alert for an agent's notification. url and category are
// present only with a link; only the first link travels in the payload.
func BuildAgentNotification(n model.Notification, projectID *int64, topic string) *apns2.Notification {
	alert := map[string]string{"title": truncate(n.Title, maxTaskTitle)}
	aps := map[string]any{"alert": alert, "sound": "default"}
	if n.App != "" {
		subtitle := n.App
		if n.Failed {
			subtitle += " · failed"
		}
		alert["subtitle"] = truncate(subtitle, maxTaskTitle)
		aps["thread-id"] = n.App
	}
	payload := map[string]any{"aps": aps, "event": model.EventAgent}
	category := categoryLink
	if n.TaskID != nil {
		payload["task_id"] = *n.TaskID
		category = categoryLinkTask
	}
	if projectID != nil {
		payload["project_id"] = *projectID
	}
	if len(n.Links) > 0 {
		payload["url"] = n.Links[0].URL
		aps["category"] = category
	}
	return alertNotification(payload, alert, n.Body, topic)
}

// alertNotification sets the alert's body, cut to what is left of the payload limit (a long
// link takes from it), and wraps the payload.
func alertNotification(payload map[string]any, alert map[string]string, body, topic string) *apns2.Notification {
	alert["body"] = ""
	alert["body"] = truncate(body, min(maxTaskBody, apnsLimit-len(marshalPlain(payload))-16))
	b := marshalPlain(payload)
	return &apns2.Notification{
		Topic:    topic,
		PushType: apns2.PushTypeAlert,
		Priority: apns2.PriorityHigh,
		Payload:  b,
	}
}

// marshalPlain is json.Marshal without HTML escaping, which would write each "&" of a link's
// query as 6 bytes and could take a long one past apnsLimit.
func marshalPlain(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}
