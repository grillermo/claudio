package api

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"claudio/internal/model"
	"claudio/internal/store"
)

const (
	defaultBellPage = 30
	maxBellPage     = 200
)

// recordBell stores an alert notification in the persistent bell log and publishes a
// notification.created event over the WebSocket hub with the new unread count.
func (s *Server) recordBell(alert model.BellNotification) (model.BellNotification, error) {
	saved, unread, err := s.Store.AddBellNotification(alert)
	if err != nil {
		log.Printf("bell notification: %v", err)
		return model.BellNotification{}, err
	}
	if s.Hub != nil {
		s.Hub.Publish(model.Event{
			Type:         "notification.created",
			Notification: &saved,
			UnreadCount:  &unread,
		})
	}
	return saved, nil
}

// listBellNotifications serves GET /api/notifications?limit=N&before=cursor, newest first,
// together with the current unread count.
func (s *Server) listBellNotifications(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := defaultBellPage
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeErr(w, 400, "bad limit")
			return
		}
		limit = min(n, maxBellPage)
	}
	var before *model.BellNotificationCursor
	if raw := q.Get("before"); raw != "" {
		c, err := model.ParseBellNotificationCursor(raw)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		before = &c
	}
	page, err := s.Store.ListBellNotificationsPage(limit, before)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, page)
}

// readBellNotification serves POST /api/notifications/{id}/read.
func (s *Server) readBellNotification(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	n, changed, unread, err := s.Store.MarkBellNotificationRead(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		if changed && s.Hub != nil {
			s.Hub.Publish(model.Event{
				Type:         "notification.updated",
				Notification: &n,
				UnreadCount:  &unread,
			})
		}
		writeJSON(w, 200, model.BellNotificationReadResponse{Notification: n, UnreadCount: unread})
	}
}

// readAllBellNotifications serves POST /api/notifications/read-all.
func (s *Server) readAllBellNotifications(w http.ResponseWriter, r *http.Request) {
	updated, unread, err := s.Store.MarkAllBellNotificationsRead()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if updated > 0 && s.Hub != nil {
		s.Hub.Publish(model.Event{
			Type:        "notifications.read_all",
			UnreadCount: &unread,
		})
	}
	writeJSON(w, 200, model.BellNotificationsReadAllResponse{Updated: updated, UnreadCount: unread})
}
