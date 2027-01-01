// Package push sends APNs notifications for Claudio inbox cards.
package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/sideshow/apns2"
	"github.com/sideshow/apns2/token"
)

// Sender delivers one APNs notification to either the "production" or "sandbox" gateway.
type Sender interface {
	Push(ctx context.Context, env string, n *apns2.Notification) (*apns2.Response, error)
}

// APNsSender holds both production and development APNs HTTP/2 clients backed by one .p8 key.
type APNsSender struct {
	prod *apns2.Client
	dev  *apns2.Client
}

// NewAPNsSender loads a .p8 AuthKey and creates both production and sandbox APNs clients.
func NewAPNsSender(keyPath, keyID, teamID string) (*APNsSender, error) {
	authKey, err := token.AuthKeyFromFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("load apns key %s: %w", keyPath, err)
	}
	tok := &token.Token{AuthKey: authKey, KeyID: keyID, TeamID: teamID}
	return &APNsSender{
		prod: apns2.NewTokenClient(tok).Production(),
		dev:  apns2.NewTokenClient(tok).Development(),
	}, nil
}

// Push sends n to APNs production or sandbox.
func (a *APNsSender) Push(ctx context.Context, env string, n *apns2.Notification) (*apns2.Response, error) {
	if env == "sandbox" {
		return a.dev.PushWithContext(ctx, n)
	}
	return a.prod.PushWithContext(ctx, n)
}

// Service fans inbox notifications out to all registered devices and prunes dead tokens.
type Service struct {
	Store  *store.Store
	Sender Sender
	Topic  string // Bundle ID, e.g. "com.grillermo.claudio"
}

// NotifyCreated sends pushes for each newly created card according to its attention level.
// Optional bellIDs maps question id -> bell notification id so buzzing pushes carry notification_id.
func (s *Service) NotifyCreated(ctx context.Context, created []model.Question, openCount int, bellIDs ...map[int64]int64) {
	if s == nil || s.Sender == nil || s.Store == nil || len(created) == 0 {
		return
	}
	devices, err := s.Store.ListDevices()
	if err != nil {
		log.Printf("apns list devices: %v", err)
		return
	}
	if len(devices) == 0 {
		return
	}
	var ids map[int64]int64
	if len(bellIDs) > 0 {
		ids = bellIDs[0]
	}
	for _, q := range created {
		base := BuildQuestionNotification(q, openCount, s.Topic, ids[q.ID])
		if base == nil {
			continue
		}
		s.sendAll(ctx, devices, base)
	}
}

// NotifyBadge pushes a quiet badge-count update (e.g. after a card is answered).
func (s *Service) NotifyBadge(ctx context.Context, openCount int) {
	if s == nil || s.Sender == nil || s.Store == nil {
		return
	}
	devices, err := s.Store.ListDevices()
	if err != nil {
		log.Printf("apns list devices: %v", err)
		return
	}
	if len(devices) == 0 {
		return
	}
	s.sendAll(ctx, devices, BuildBadgeUpdate(openCount, s.Topic))
}

// Task pushes keep under APNs's 4 KB payload limit, whatever a task's title or summary holds.
// The limits count bytes as JSON encodes them (see truncate), not raw bytes.
const (
	maxTaskTitle = 200
	maxTaskBody  = 1500
)

// NotifyTask sends one alert about a task to every device. event is a model.TaskEvent*;
// a project_done push is titled with the task's project when it has one. Optional bellID
// carries the bell notification id into the push payload.
func (s *Service) NotifyTask(ctx context.Context, task model.Task, event string, bellID ...int64) {
	if s == nil || s.Sender == nil || s.Store == nil {
		return
	}
	projectTitle := ""
	if event == model.TaskEventProjectDone && task.ProjectID != nil {
		p, err := s.Store.GetProject(*task.ProjectID)
		if err != nil {
			log.Printf("apns task #%d: project %d: %v", task.ID, *task.ProjectID, err)
		} else {
			projectTitle = p.Title
		}
	}
	var attached []model.Notification
	if event == model.TaskEventProjectDone {
		all, err := s.Store.ListNotifications(task.ID)
		if err != nil {
			log.Printf("apns task #%d: notifications: %v", task.ID, err)
		}
		for _, a := range all {
			if a.Status == model.NotificationAttached {
				attached = append(attached, a)
			}
		}
	}
	var nid int64
	if len(bellID) > 0 {
		nid = bellID[0]
	}
	n := BuildTaskNotificationWithID(task, event, projectTitle, s.Topic, nid, attached...)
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

// TaskAlert builds the bell log entry for a task event, or returns ok=false for an unknown
// event or task_done.
func TaskAlert(task model.Task, event, projectTitle string, attached ...model.Notification) (model.BellNotification, bool) {
	var title, subtitle, body string
	switch event {
	case model.TaskEventNeedsReview:
		title, subtitle = task.Title, task.App+" · needs review"
		body = orDefault(task.Error, "The session stopped without completing.")
	case model.TaskEventMergeFailed:
		title, subtitle = task.Title, task.App+" · merge failed"
		body = orDefault(task.Error, "The branch could not be merged.")
	case model.TaskEventProjectDone:
		title, subtitle = orDefault(projectTitle, task.Title), task.App+" · deployed"
		body = orDefault(task.Summary, "Deployed.")
	default:
		return model.BellNotification{}, false
	}
	var link string
	// A deploy task's own notification replaces its summary: the newest one's text, and the
	// newest link there is.
	if len(attached) > 0 {
		body = attached[len(attached)-1].Body
		for i := len(attached) - 1; i >= 0; i-- {
			if len(attached[i].Links) > 0 {
				link = attached[i].Links[0].URL
				break
			}
		}
	}
	taskID := task.ID
	return model.BellNotification{
		Title:     truncate(title, maxTaskTitle),
		Subtitle:  subtitle,
		App:       task.App,
		Body:      truncate(body, maxTaskBody),
		URL:       link,
		TaskID:    &taskID,
		ProjectID: task.ProjectID,
		Event:     event,
	}, true
}

// BuildTaskNotification builds the alert for a task event, or nil for an unknown event and for
// task_done, which is no longer pushed (only deploys and errors reach the phone).
// Besides "aps" the payload has task_id, event and, when the task has a project, project_id:
// the app opens the project for project_done and the task otherwise. attached, for
// project_done, are the deploy task's held notifications, oldest first.
func BuildTaskNotification(task model.Task, event, projectTitle, topic string, attached ...model.Notification) *apns2.Notification {
	return BuildTaskNotificationWithID(task, event, projectTitle, topic, 0, attached...)
}

// BuildTaskNotificationWithID is BuildTaskNotification with an optional bell notification id.
func BuildTaskNotificationWithID(task model.Task, event, projectTitle, topic string, notificationID int64, attached ...model.Notification) *apns2.Notification {
	a, ok := TaskAlert(task, event, projectTitle, attached...)
	if !ok {
		return nil
	}
	alert := map[string]string{"title": a.Title, "subtitle": a.Subtitle}
	aps := map[string]any{"alert": alert, "sound": "default", "thread-id": task.App}
	payload := map[string]any{
		"aps":     aps,
		"task_id": task.ID,
		"event":   event,
	}
	if notificationID > 0 {
		payload["notification_id"] = notificationID
	}
	if task.ProjectID != nil {
		payload["project_id"] = *task.ProjectID
	}
	if a.URL != "" {
		payload["url"] = a.URL
		aps["category"] = categoryLinkTask
	}
	return alertNotification(payload, alert, a.Body, topic)
}

func orDefault(s, def string) string {
	if s = strings.TrimSpace(s); s == "" {
		return def
	}
	return s
}

// truncate cuts s so that its JSON encoding takes at most max bytes, on a rune boundary,
// ending in "…" when it cuts. Counting encoded bytes matters: json.Marshal writes <, >, &
// and control characters as 6 bytes, and quotes, backslashes and newlines as 2. Invalid
// UTF-8 is replaced with U+FFFD first.
func truncate(s string, max int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	budget := max - jsonLen('…') // where the cut must stop to leave room for the ellipsis
	size, cut := 0, 0
	for i, r := range s {
		if size <= budget {
			cut = i
		}
		size += jsonLen(r)
		if size > max {
			return s[:cut] + "…"
		}
	}
	return s
}

// jsonLen is how many bytes encoding/json uses for r inside a string (control characters
// other than \n, \r and \t are counted as the 6-byte \u00XX form, which never undercounts).
func jsonLen(r rune) int {
	switch {
	case r == '"' || r == '\\' || r == '\n' || r == '\r' || r == '\t':
		return 2
	case r < 0x20 || r == '<' || r == '>' || r == '&' || r == 0x2028 || r == 0x2029:
		return 6
	default:
		return utf8.RuneLen(r)
	}
}

func (s *Service) sendAll(ctx context.Context, devices []model.Device, base *apns2.Notification) (accepted int, reason string) {
	for _, d := range devices {
		n := *base
		n.DeviceToken = d.Token
		resp, err := s.Sender.Push(ctx, d.Environment, &n)
		if err != nil {
			// A *url.Error spells out the request's URL, which ends in the device token.
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			log.Printf("apns push (%s %s): %v", d.Environment, shortToken(d.Token), err)
			reason = err.Error()
			continue
		}
		if resp == nil {
			log.Printf("apns push (%s %s): empty response", d.Environment, shortToken(d.Token))
			reason = "empty response"
			continue
		}
		if !resp.Sent() {
			log.Printf("apns rejected (%s %s): %d %s", d.Environment, shortToken(d.Token), resp.StatusCode, resp.Reason)
			reason = fmt.Sprintf("%d %s", resp.StatusCode, resp.Reason)
			if isDeadToken(resp) {
				if err := s.Store.DeleteDevice(d.Token); err != nil {
					log.Printf("apns delete dead token %s: %v", shortToken(d.Token), err)
				}
			}
			continue
		}
		accepted++
	}
	return accepted, reason
}

// QuestionAlert builds the bell log entry for a buzzing question card, or ok=false for
// badge-only and silent cards.
func QuestionAlert(q model.Question) (model.BellNotification, bool) {
	if q.Attention != "buzz" {
		return model.BellNotification{}, false
	}
	qid := q.ID
	return model.BellNotification{
		Title:      q.Header,
		Subtitle:   q.App + " · " + q.Machine,
		App:        q.App,
		Body:       q.Question,
		QuestionID: &qid,
	}, true
}

// BuildQuestionNotification builds the APNs notification for a newly created card,
// or nil when attention is "silent".
func BuildQuestionNotification(q model.Question, openCount int, topic string, notificationID ...int64) *apns2.Notification {
	switch q.Attention {
	case "badge":
		return BuildBadgeUpdate(openCount, topic)
	case "buzz":
		a, _ := QuestionAlert(q)
		body := map[string]any{
			"aps": map[string]any{
				"alert": map[string]string{
					"title":    a.Title,
					"subtitle": a.Subtitle,
					"body":     a.Body,
				},
				"badge": openCount,
				"sound": "default",
			},
			"question_id": q.ID,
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
	default:
		return nil
	}
}

// BuildBadgeUpdate builds a quiet badge-only APNs notification.
func BuildBadgeUpdate(openCount int, topic string) *apns2.Notification {
	payload, _ := json.Marshal(map[string]any{
		"aps": map[string]any{
			"badge": openCount,
		},
	})
	return &apns2.Notification{
		Topic:    topic,
		PushType: apns2.PushTypeAlert,
		Priority: apns2.PriorityLow,
		Payload:  payload,
	}
}

func isDeadToken(resp *apns2.Response) bool {
	if resp.StatusCode == http.StatusGone {
		return true
	}
	return resp.Reason == apns2.ReasonBadDeviceToken ||
		resp.Reason == apns2.ReasonUnregistered ||
		resp.Reason == apns2.ReasonDeviceTokenNotForTopic
}

func shortToken(t string) string {
	if len(t) <= 8 {
		return t
	}
	return t[:8] + "…"
}
