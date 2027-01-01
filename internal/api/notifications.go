package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"claudio/internal/model"
	"claudio/internal/push"
	"claudio/internal/store"
)

const (
	// repeatWindow is how long a notification suppresses the same one.
	repeatWindow = 10 * time.Minute
	// maxEncodedURL keeps a link full of &, which JSON writes as 6 bytes, from filling the push.
	maxEncodedURL = 2048
)

var reviewPagePath = regexp.MustCompile(`^/r/[0-9]+/?$`)

// postNotification serves POST /api/notifications. Unlike the other pushes it is sent before
// the answer, which says what happened: there is no retry and no other channel.
func (s *Server) postNotification(w http.ResponseWriter, r *http.Request) {
	// A web page cannot send this content type across origins without a preflight.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeErr(w, 415, "Content-Type must be application/json")
		return
	}
	var req model.PostNotificationRequest
	if !readJSON(w, r, &req) {
		return
	}
	n, err := newNotification(req)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}

	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	var task *model.Task
	var warning string
	if n.TaskID != nil {
		t, err := s.Store.GetTask(*n.TaskID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			warning = fmt.Sprintf("task #%d does not exist; sent without it", *n.TaskID)
			n.TaskID = nil
		case err != nil:
			writeErr(w, 500, err.Error())
			return
		default:
			task = &t
			if n.App == "" {
				n.App = t.App
			}
		}
	}

	result, devices, stored, err := s.deliver(n, task, r.Host)
	switch {
	case errors.Is(err, errPushOff), errors.Is(err, push.ErrNoDevices):
		writeErr(w, 503, err.Error())
	case errors.Is(err, push.ErrRejected):
		writeErr(w, 502, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, model.PostNotificationResponse{Result: result, Devices: devices, Notification: stored, Warning: warning})
	}
}

var errPushOff = errors.New("push notifications are off: APNs is not configured on claudio-server")

// deliver applies the rules in order: a review page is never pushed, a repeat is merged into
// the first, a deploy task's success waits for project_done, and anything else is pushed now.
// The caller holds notifyMu.
func (s *Server) deliver(n model.Notification, task *model.Task, host string) (result string, devices int, out model.Notification, err error) {
	record := func(status string) error {
		n.Status = status
		if out, err = s.Store.AddNotification(n); err != nil {
			return err
		}
		s.publishNotified(out)
		return nil
	}
	if len(n.Links) > 0 && s.isReviewPage(n.Links[0].URL, host) {
		err = record(model.NotificationReviewLink)
		return model.NotificationReviewLink, 0, out, err
	}

	attach := task != nil && task.Kind == model.TaskKindDeploy && !n.Failed &&
		task.Status != model.TaskStatusDone && task.Status != model.TaskStatusCancelled

	recent, err := s.Store.RecentNotifications(s.Store.Now().Add(-repeatWindow))
	if err != nil {
		return "", 0, out, err
	}
	for _, prev := range recent {
		accepted := prev.Status == model.NotificationSent || prev.Status == model.NotificationAttached
		// A deploy task's text must reach its own project_done push.
		if attach {
			accepted = prev.Status == model.NotificationAttached && prev.TaskID != nil && *prev.TaskID == task.ID
		}
		if !accepted || prev.Failed != n.Failed || !sameEvent(prev, n) {
			continue
		}
		if out, err = s.Store.AddNotificationLinks(prev.ID, n.Links); err != nil {
			return "", 0, out, err
		}
		s.publishNotified(out)
		return model.NotificationRepeat, 0, out, nil
	}

	undeliverable := func(cause error) (string, int, model.Notification, error) {
		if err := record(model.NotificationUndelivered); err != nil {
			return "", 0, out, err
		}
		return "", 0, out, cause
	}
	if attach {
		if s.Notifier == nil {
			return undeliverable(errPushOff)
		}
		ds, err := s.Store.ListDevices()
		if err != nil {
			return "", 0, out, err
		}
		if len(ds) == 0 {
			return undeliverable(push.ErrNoDevices)
		}
		err = record(model.NotificationAttached)
		return model.NotificationAttached, 0, out, err
	}

	var projectID *int64
	if task != nil {
		projectID = task.ProjectID
	}
	// Recorded first, so a push that went out is never missing from the task or the bell log.
	if err := record(model.NotificationUndelivered); err != nil {
		return "", 0, out, err
	}
	bell, _ := s.recordBell(push.AgentAlert(out, projectID))
	if s.Notifier == nil {
		return "", 0, out, errPushOff
	}
	// Not the request's context: a client that gives up does not cancel the push.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if devices, err = s.Notifier.NotifyAgent(ctx, out, projectID, bell.ID); err != nil {
		return "", 0, out, err
	}
	out.Status = model.NotificationSent
	// The push is out: an error here would make the sender push it again.
	if err := s.Store.SetNotificationStatus(out.ID, out.Status); err != nil {
		log.Printf("notification #%d: sent, but its status was not saved: %v", out.ID, err)
	} else {
		s.publishNotified(out)
	}
	return model.NotificationSent, devices, out, nil
}

// publishNotified tells open apps that a task has a new notification, link or status.
func (s *Server) publishNotified(n model.Notification) {
	if n.TaskID != nil {
		s.publishUpdated([]int64{*n.TaskID})
	}
}

// sameEvent reports whether two notifications announce one thing: the same first link, or,
// with no link, the same task, title and body.
func sameEvent(a, b model.Notification) bool {
	if len(a.Links) > 0 || len(b.Links) > 0 {
		return len(a.Links) > 0 && len(b.Links) > 0 && a.Links[0].URL == b.Links[0].URL
	}
	sameTask := a.TaskID == nil && b.TaskID == nil || a.TaskID != nil && b.TaskID != nil && *a.TaskID == *b.TaskID
	return sameTask && a.Title == b.Title && a.Body == b.Body
}

// isReviewPage reports whether link is a Claudio review page, on the address the sender used
// to reach this server (host) or on the public one. create_review already pushed those.
func (s *Server) isReviewPage(link, host string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || !reviewPagePath.MatchString(u.Path) {
		return false
	}
	if u.Host == host {
		return true
	}
	base, err := url.Parse(s.ReviewBaseURL)
	return err == nil && base.Host != "" && u.Host == base.Host
}

// newNotification validates a request and cuts its texts.
func newNotification(req model.PostNotificationRequest) (model.Notification, error) {
	title, body := strings.TrimSpace(req.Title), strings.TrimSpace(req.Body)
	switch {
	case title == "":
		return model.Notification{}, errors.New("title required")
	case body == "":
		return model.Notification{}, errors.New("body required")
	case len(req.Links) > model.MaxNotificationLinks:
		return model.Notification{}, fmt.Errorf("at most %d links", model.MaxNotificationLinks)
	}
	links := slices.Clone(req.Links)
	for i := range links {
		if err := checkLink(links[i].URL); err != nil {
			return model.Notification{}, err
		}
		label := strings.ToValidUTF8(strings.TrimSpace(links[i].Label), "")
		if len(label) > model.MaxNotificationLabel {
			label = strings.ToValidUTF8(label[:model.MaxNotificationLabel], "")
		}
		links[i].Label = label
	}
	n := model.Notification{TaskID: req.TaskID, App: strings.TrimSpace(req.App), Machine: strings.TrimSpace(req.Machine),
		Links: links, Failed: req.Failed}
	n.Title, n.Body = push.Cut(title, body)
	n.App, _ = push.Cut(n.App, "")
	n.Machine, _ = push.Cut(n.Machine, "")
	if n.TaskID != nil && *n.TaskID <= 0 {
		n.TaskID = nil
	}
	return n, nil
}

func checkLink(link string) error {
	if len(link) > model.MaxNotificationURL {
		return fmt.Errorf("link is longer than %d characters", model.MaxNotificationURL)
	}
	if strings.ContainsFunc(link, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '"' || r == '\\' }) {
		return errors.New("link has a space or a forbidden character")
	}
	u, err := url.Parse(link)
	if err != nil {
		return errors.New("link is not a URL")
	}
	switch u.Scheme {
	case "http", "https":
		if u.Host == "" {
			return errors.New("link has no host")
		}
	case "itms-services":
	default:
		return errors.New("link must be http, https or itms-services")
	}
	if b, _ := json.Marshal(link); len(b) > maxEncodedURL {
		return errors.New("link is too long once encoded")
	}
	return nil
}

// listNotifications serves GET /api/tasks/{id}/notifications, oldest first.
func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	ns, err := s.Store.ListNotifications(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, ns)
	}
}
