package model

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// BellNotification is one entry in the persistent notification log shown under the app's bell
// icon. It survives task deletion, question deletion and review pruning. Its payload fields
// (URL, TaskID, ProjectID, QuestionID, ReviewID, Event) match the APNs push payload so clients
// can reuse PushPayload.tap directly.
type BellNotification struct {
	ID         int64      `json:"id"`
	Title      string     `json:"title"`
	Subtitle   string     `json:"subtitle,omitempty"`
	App        string     `json:"app,omitempty"`
	Body       string     `json:"body"`
	URL        string     `json:"url,omitempty"`
	TaskID     *int64     `json:"task_id,omitempty"`
	ProjectID  *int64     `json:"project_id,omitempty"`
	QuestionID *int64     `json:"question_id,omitempty"`
	ReviewID   *int64     `json:"review_id,omitempty"`
	Event      string     `json:"event,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ReadAt     *time.Time `json:"read_at,omitempty"`
}

// BellNotificationPage is one page of GET /api/notifications, newest first, together with the
// current unread count across the whole log.
type BellNotificationPage struct {
	Notifications []BellNotification `json:"notifications"`
	UnreadCount   int                `json:"unread_count"`
	NextCursor    string             `json:"next_cursor,omitempty"`
	HasMore       bool               `json:"has_more"`
}

// BellNotificationReadResponse is the answer to POST /api/notifications/{id}/read.
type BellNotificationReadResponse struct {
	Notification BellNotification `json:"notification"`
	UnreadCount  int              `json:"unread_count"`
}

// BellNotificationsReadAllResponse is the answer to POST /api/notifications/read-all.
type BellNotificationsReadAllResponse struct {
	Updated     int `json:"updated"`
	UnreadCount int `json:"unread_count"`
}

// BellNotificationCursor is a position in the bell notification list: created_at in Unix ms
// and id, sorted descending. On the wire it is "<created_at ms>:<id>".
type BellNotificationCursor struct {
	CreatedAt int64
	ID        int64
}

// BellCursorAfter returns the cursor that continues the list after n.
func BellCursorAfter(n BellNotification) BellNotificationCursor {
	return BellNotificationCursor{
		CreatedAt: n.CreatedAt.UnixMilli(),
		ID:        n.ID,
	}
}

func (c BellNotificationCursor) String() string {
	return strconv.FormatInt(c.CreatedAt, 10) + ":" + strconv.FormatInt(c.ID, 10)
}

// ParseBellNotificationCursor reads a cursor written by BellNotificationCursor.String.
func ParseBellNotificationCursor(s string) (BellNotificationCursor, error) {
	ms, id, ok := strings.Cut(s, ":")
	if !ok {
		return BellNotificationCursor{}, fmt.Errorf("bad cursor %q", s)
	}
	var c BellNotificationCursor
	var err error
	if c.CreatedAt, err = strconv.ParseInt(ms, 10, 64); err != nil {
		return BellNotificationCursor{}, fmt.Errorf("bad cursor %q", s)
	}
	if c.ID, err = strconv.ParseInt(id, 10, 64); err != nil {
		return BellNotificationCursor{}, fmt.Errorf("bad cursor %q", s)
	}
	return c, nil
}
