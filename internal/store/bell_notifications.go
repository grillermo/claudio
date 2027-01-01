package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"claudio/internal/model"
)

// bellNotificationSchema holds the persistent log of alert notifications shown under the app's
// bell icon. It intentionally has no foreign keys to tasks, projects, questions or reviews so
// entries survive task deletion, question deletion and review pruning indefinitely.
const bellNotificationSchema = `
CREATE TABLE IF NOT EXISTS bell_notifications (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	title       TEXT NOT NULL,
	subtitle    TEXT NOT NULL,
	app         TEXT NOT NULL,
	body        TEXT NOT NULL,
	url         TEXT NOT NULL,
	task_id     INTEGER,
	project_id  INTEGER,
	question_id INTEGER,
	review_id   INTEGER,
	event       TEXT NOT NULL,
	created_at  INTEGER NOT NULL,
	read_at     INTEGER
);
CREATE INDEX IF NOT EXISTS bell_notifications_created ON bell_notifications(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS bell_notifications_unread ON bell_notifications(read_at) WHERE read_at IS NULL;
`

func (s *Store) migrateBellNotifications() error {
	return s.inTx(func(tx *Store) error {
		var exists int
		err := tx.db.QueryRow(`SELECT 1 FROM sqlite_master WHERE type='table' AND name='bell_notifications'`).Scan(&exists)
		alreadyExists := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("check bell_notifications: %w", err)
		}
		if _, err := tx.db.Exec(bellNotificationSchema); err != nil {
			return fmt.Errorf("bell_notifications schema: %w", err)
		}
		if alreadyExists {
			return nil
		}
		return tx.backfillBellNotifications()
	})
}

// backfillBellNotifications copies already-stored agent notifications (sent or undelivered)
// into bell_notifications as read. Attached and review_link rows are skipped because they are
// not standalone alert notifications.
func (s *Store) backfillBellNotifications() error {
	rows, err := s.db.Query(`SELECT n.task_id, t.project_id, n.app, n.title, n.body, n.links_json, n.failed, n.created_at
		FROM notifications n
		LEFT JOIN tasks t ON t.id = n.task_id
		WHERE n.status IN (?, ?)
		ORDER BY n.created_at ASC, n.id ASC`,
		model.NotificationSent, model.NotificationUndelivered)
	if err != nil {
		return fmt.Errorf("query notifications for backfill: %w", err)
	}
	type row struct {
		taskID    sql.NullInt64
		projectID sql.NullInt64
		app       string
		title     string
		body      string
		linksJSON string
		failed    bool
		createdAt int64
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.taskID, &r.projectID, &r.app, &r.title, &r.body, &r.linksJSON, &r.failed, &r.createdAt); err != nil {
			rows.Close()
			return fmt.Errorf("scan notification for backfill: %w", err)
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate notifications for backfill: %w", err)
	}
	rows.Close()

	for _, r := range all {
		var links []model.NotificationLink
		_ = json.Unmarshal([]byte(r.linksJSON), &links)
		var firstURL string
		if len(links) > 0 {
			firstURL = links[0].URL
		}
		subtitle := r.app
		if subtitle != "" && r.failed {
			subtitle += " · failed"
		}
		if _, err := s.db.Exec(`INSERT INTO bell_notifications(
			title, subtitle, app, body, url, task_id, project_id, question_id, review_id, event, created_at, read_at
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.title, subtitle, r.app, r.body, firstURL,
			r.taskID, r.projectID, nil, nil,
			model.EventAgent, r.createdAt, r.createdAt,
		); err != nil {
			return fmt.Errorf("insert backfilled bell notification: %w", err)
		}
	}
	return nil
}

// AddBellNotification inserts n as unread and returns it with its id and created_at, along
// with the new total unread count.
func (s *Store) AddBellNotification(n model.BellNotification) (model.BellNotification, int, error) {
	var unread int
	err := s.inTx(func(tx *Store) error {
		now := tx.Now().UnixMilli()
		res, err := tx.db.Exec(`INSERT INTO bell_notifications(
			title, subtitle, app, body, url, task_id, project_id, question_id, review_id, event, created_at, read_at
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,NULL)`,
			n.Title, n.Subtitle, n.App, n.Body, n.URL,
			n.TaskID, n.ProjectID, n.QuestionID, n.ReviewID,
			n.Event, now,
		)
		if err != nil {
			return err
		}
		if n.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		n.CreatedAt = time.UnixMilli(now)
		n.ReadAt = nil
		unread, err = tx.bellUnreadCount()
		return err
	})
	return n, unread, err
}

// BellUnreadCount returns the number of unread bell notifications.
func (s *Store) BellUnreadCount() (int, error) {
	return s.bellUnreadCount()
}

func (s *Store) bellUnreadCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM bell_notifications WHERE read_at IS NULL`).Scan(&n)
	return n, err
}

// ListBellNotificationsPage returns one page of bell notifications, newest first, older than
// before when set, together with the total unread count.
func (s *Store) ListBellNotificationsPage(limit int, before *model.BellNotificationCursor) (model.BellNotificationPage, error) {
	if limit <= 0 {
		return model.BellNotificationPage{}, fmt.Errorf("%w: limit must be positive", ErrInvalidTask)
	}
	unread, err := s.bellUnreadCount()
	if err != nil {
		return model.BellNotificationPage{}, err
	}
	where := ""
	var args []any
	if before != nil {
		where = "WHERE (created_at, id) < (?, ?)"
		args = append(args, before.CreatedAt, before.ID)
	}
	args = append(args, limit+1)
	ns, err := s.queryBellNotifications(where+" ORDER BY created_at DESC, id DESC LIMIT ?", args...)
	if err != nil {
		return model.BellNotificationPage{}, err
	}
	page := model.BellNotificationPage{
		Notifications: ns,
		UnreadCount:   unread,
	}
	if len(ns) > limit {
		page.Notifications = ns[:limit]
		page.HasMore = true
		page.NextCursor = model.BellCursorAfter(page.Notifications[limit-1]).String()
	}
	if page.Notifications == nil {
		page.Notifications = []model.BellNotification{}
	}
	return page, nil
}

// MarkBellNotificationRead marks one bell notification read if it is still unread. It is
// idempotent: an already-read entry keeps its original read_at and returns changed=false.
// Returns ErrNotFound when id does not exist.
func (s *Store) MarkBellNotificationRead(id int64) (model.BellNotification, bool, int, error) {
	var out model.BellNotification
	var changed bool
	var unread int
	err := s.inTx(func(tx *Store) error {
		now := tx.Now().UnixMilli()
		res, err := tx.db.Exec(`UPDATE bell_notifications SET read_at=? WHERE id=? AND read_at IS NULL`, now, id)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		changed = affected > 0
		ns, err := tx.queryBellNotifications(`WHERE id=?`, id)
		if err != nil {
			return err
		}
		if len(ns) == 0 {
			return ErrNotFound
		}
		out = ns[0]
		unread, err = tx.bellUnreadCount()
		return err
	})
	return out, changed, unread, err
}

// MarkAllBellNotificationsRead marks every unread bell notification read and returns how many
// rows changed plus the new unread count (0).
func (s *Store) MarkAllBellNotificationsRead() (int, int, error) {
	var updated int
	var unread int
	err := s.inTx(func(tx *Store) error {
		now := tx.Now().UnixMilli()
		res, err := tx.db.Exec(`UPDATE bell_notifications SET read_at=? WHERE read_at IS NULL`, now)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		updated = int(affected)
		unread, err = tx.bellUnreadCount()
		return err
	})
	return updated, unread, err
}

func (s *Store) queryBellNotifications(where string, args ...any) ([]model.BellNotification, error) {
	rows, err := s.db.Query(`SELECT id, title, subtitle, app, body, url, task_id, project_id, question_id, review_id, event, created_at, read_at
		FROM bell_notifications `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.BellNotification{}
	for rows.Next() {
		var n model.BellNotification
		var taskID, projectID, questionID, reviewID, readAt sql.NullInt64
		var createdAt int64
		if err := rows.Scan(&n.ID, &n.Title, &n.Subtitle, &n.App, &n.Body, &n.URL,
			&taskID, &projectID, &questionID, &reviewID, &n.Event, &createdAt, &readAt); err != nil {
			return nil, err
		}
		n.TaskID = nullPtr(taskID)
		n.ProjectID = nullPtr(projectID)
		n.QuestionID = nullPtr(questionID)
		n.ReviewID = nullPtr(reviewID)
		n.CreatedAt = time.UnixMilli(createdAt)
		if readAt.Valid {
			t := time.UnixMilli(readAt.Int64)
			n.ReadAt = &t
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
