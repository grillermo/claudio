package store

import (
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"claudio/internal/model"
)

// notificationSchema holds what agents sent with POST /api/notifications. created_at is Unix
// milliseconds. Rows with a task go with it (deleteTask removes them first).
const notificationSchema = `
CREATE TABLE IF NOT EXISTS notifications (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id     INTEGER REFERENCES tasks(id),
	app         TEXT NOT NULL,
	machine     TEXT NOT NULL,
	title       TEXT NOT NULL,
	body        TEXT NOT NULL,
	links_json  TEXT NOT NULL,
	failed      INTEGER NOT NULL,
	status      TEXT NOT NULL,
	created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS notifications_task ON notifications(task_id, id);
CREATE INDEX IF NOT EXISTS notifications_created ON notifications(created_at);
`

// AddNotification stores n and returns it with its id and time.
func (s *Store) AddNotification(n model.Notification) (model.Notification, error) {
	if n.Links == nil {
		n.Links = []model.NotificationLink{}
	}
	links, err := json.Marshal(n.Links)
	if err != nil {
		return n, err
	}
	now := s.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT INTO notifications(task_id, app, machine, title, body, links_json, failed, status, created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, n.TaskID, n.App, n.Machine, n.Title, n.Body, string(links), n.Failed, n.Status, now)
	if err != nil {
		return n, err
	}
	if n.ID, err = res.LastInsertId(); err != nil {
		return n, err
	}
	n.CreatedAt = time.UnixMilli(now)
	return n, nil
}

// SetNotificationStatus records what became of a notification.
func (s *Store) SetNotificationStatus(id int64, status string) error {
	_, err := s.db.Exec(`UPDATE notifications SET status=? WHERE id=?`, status, id)
	return err
}

// AddNotificationLinks appends the links whose URL the notification does not have yet, and
// returns it.
func (s *Store) AddNotificationLinks(id int64, links []model.NotificationLink) (model.Notification, error) {
	ns, err := s.queryNotifications(`WHERE id=?`, id)
	if err != nil {
		return model.Notification{}, err
	}
	if len(ns) == 0 {
		return model.Notification{}, ErrNotFound
	}
	n := ns[0]
	for _, l := range links {
		if !slices.ContainsFunc(n.Links, func(have model.NotificationLink) bool { return have.URL == l.URL }) {
			n.Links = append(n.Links, l)
		}
	}
	b, err := json.Marshal(n.Links)
	if err != nil {
		return n, err
	}
	_, err = s.db.Exec(`UPDATE notifications SET links_json=? WHERE id=?`, string(b), id)
	return n, err
}

// RecentNotifications returns those created at or after since, oldest first.
func (s *Store) RecentNotifications(since time.Time) ([]model.Notification, error) {
	return s.queryNotifications(`WHERE created_at>=? ORDER BY created_at ASC, id ASC`, since.UnixMilli())
}

// ListNotifications returns a task's notifications, oldest first. ErrNotFound when the task
// does not exist.
func (s *Store) ListNotifications(taskID int64) ([]model.Notification, error) {
	if _, err := s.GetTask(taskID); err != nil {
		return nil, err
	}
	return s.queryNotifications(`WHERE task_id=? ORDER BY id ASC`, taskID)
}

func (s *Store) queryNotifications(where string, args ...any) ([]model.Notification, error) {
	rows, err := s.db.Query(`SELECT id, task_id, app, machine, title, body, links_json, failed, status, created_at
		FROM notifications `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Notification{}
	for rows.Next() {
		var n model.Notification
		var taskID sql.NullInt64
		var links string
		var created int64
		if err := rows.Scan(&n.ID, &taskID, &n.App, &n.Machine, &n.Title, &n.Body, &links, &n.Failed, &n.Status, &created); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(links), &n.Links); err != nil {
			return nil, err
		}
		n.TaskID = nullPtr(taskID)
		n.CreatedAt = time.UnixMilli(created)
		out = append(out, n)
	}
	return out, rows.Err()
}
