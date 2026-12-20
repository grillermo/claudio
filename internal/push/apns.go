// Package push sends APNs notifications for Claudio inbox cards.
package push

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"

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
func (s *Service) NotifyCreated(ctx context.Context, created []model.Question, openCount int) {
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
	for _, q := range created {
		base := BuildQuestionNotification(q, openCount, s.Topic)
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

func (s *Service) sendAll(ctx context.Context, devices []model.Device, base *apns2.Notification) {
	for _, d := range devices {
		n := *base
		n.DeviceToken = d.Token
		resp, err := s.Sender.Push(ctx, d.Environment, &n)
		if err != nil {
			log.Printf("apns push (%s %s): %v", d.Environment, shortToken(d.Token), err)
			continue
		}
		if resp == nil {
			log.Printf("apns push (%s %s): empty response", d.Environment, shortToken(d.Token))
			continue
		}
		if !resp.Sent() {
			log.Printf("apns rejected (%s %s): %d %s", d.Environment, shortToken(d.Token), resp.StatusCode, resp.Reason)
			if isDeadToken(resp) {
				if err := s.Store.DeleteDevice(d.Token); err != nil {
					log.Printf("apns delete dead token %s: %v", shortToken(d.Token), err)
				}
			}
		}
	}
}

// BuildQuestionNotification builds the APNs notification for a newly created card,
// or nil when attention is "silent".
func BuildQuestionNotification(q model.Question, openCount int, topic string) *apns2.Notification {
	switch q.Attention {
	case "badge":
		return BuildBadgeUpdate(openCount, topic)
	case "buzz":
		payload, _ := json.Marshal(map[string]any{
			"aps": map[string]any{
				"alert": map[string]string{
					"title":    q.Header,
					"subtitle": q.Project + " · " + q.Machine,
					"body":     q.Question,
				},
				"badge": openCount,
				"sound": "default",
			},
			"question_id": q.ID,
		})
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
