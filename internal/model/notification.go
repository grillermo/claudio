package model

import "time"

// Stored states of a notification, and the results of posting one. NotificationRepeat is only
// a result; NotificationUndelivered is only a stored state.
const (
	NotificationSent        = "sent"        // pushed, and at least one device accepted it
	NotificationAttached    = "attached"    // held for its deploy task's project_done push
	NotificationRepeat      = "repeat"      // same as a recent one: not sent again
	NotificationReviewLink  = "review_link" // its link is a review page: never pushed
	NotificationUndelivered = "undelivered" // the push failed or could not be made
)

// Limits of one posted notification. Title and body are cut as task pushes are.
const (
	MaxNotificationLinks = 3
	MaxNotificationURL   = 1024
	MaxNotificationLabel = 60
)

// EventAgent is the push payload's event for an agent's notification.
const EventAgent = "agent"

// NotificationLink is one URL of a notification, with an optional name for it.
type NotificationLink struct {
	URL   string `json:"url"`
	Label string `json:"label,omitempty"`
}

// PostNotificationRequest is the body of POST /api/notifications.
type PostNotificationRequest struct {
	Title   string             `json:"title"`
	Body    string             `json:"body"`
	Links   []NotificationLink `json:"links,omitempty"`
	Failed  bool               `json:"failed,omitempty"`
	TaskID  *int64             `json:"task_id,omitempty"`
	App     string             `json:"app,omitempty"`
	Machine string             `json:"machine,omitempty"`
}

// Notification is one notification an agent sent, as stored.
type Notification struct {
	ID        int64              `json:"id"`
	TaskID    *int64             `json:"task_id,omitempty"`
	App       string             `json:"app"`
	Machine   string             `json:"machine"`
	Title     string             `json:"title"`
	Body      string             `json:"body"`
	Links     []NotificationLink `json:"links"`
	Failed    bool               `json:"failed"`
	Status    string             `json:"status"`
	CreatedAt time.Time          `json:"created_at"`
}

// PostNotificationResponse is the answer to POST /api/notifications.
type PostNotificationResponse struct {
	Result       string       `json:"result"`  // sent, attached, repeat or review_link
	Devices      int          `json:"devices"` // devices that accepted the push
	Notification Notification `json:"notification"`
	Warning      string       `json:"warning,omitempty"`
}
