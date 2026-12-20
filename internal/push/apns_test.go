package push

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/sideshow/apns2"
)

type recordedPush struct {
	env string
	n   *apns2.Notification
}

type fakeSender struct {
	sent      []recordedPush
	responses map[string]*apns2.Response // keyed by device token
	errs      map[string]error           // keyed by device token
}

func (f *fakeSender) Push(_ context.Context, env string, n *apns2.Notification) (*apns2.Response, error) {
	f.sent = append(f.sent, recordedPush{env: env, n: n})
	if err, ok := f.errs[n.DeviceToken]; ok {
		return nil, err
	}
	if r, ok := f.responses[n.DeviceToken]; ok {
		return r, nil
	}
	return &apns2.Response{StatusCode: http.StatusOK}, nil
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "push.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestBuildNotificationByAttention(t *testing.T) {
	q := model.Question{
		ID:        42,
		Project:   "claudio",
		Machine:   "pc",
		Header:    "Color",
		Question:  "Which color?",
		Attention: "silent",
	}
	if n := BuildQuestionNotification(q, 3, "com.grillermo.claudio"); n != nil {
		t.Fatalf("silent should produce nil notification, got %+v", n)
	}

	q.Attention = "badge"
	n := BuildQuestionNotification(q, 3, "com.grillermo.claudio")
	if n == nil || n.PushType != apns2.PushTypeAlert || n.Priority != apns2.PriorityLow {
		t.Fatalf("unexpected badge notification: %+v", n)
	}
	var body map[string]any
	if err := json.Unmarshal(n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	aps := body["aps"].(map[string]any)
	if int(aps["badge"].(float64)) != 3 || aps["alert"] != nil || aps["sound"] != nil {
		t.Fatalf("badge aps mismatch: %+v", aps)
	}

	q.Attention = "buzz"
	n = BuildQuestionNotification(q, 3, "com.grillermo.claudio")
	if n == nil || n.PushType != apns2.PushTypeAlert || n.Priority != apns2.PriorityHigh {
		t.Fatalf("unexpected buzz notification: %+v", n)
	}
	body = nil
	if err := json.Unmarshal(n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	aps = body["aps"].(map[string]any)
	alert := aps["alert"].(map[string]any)
	if alert["title"] != "Color" || alert["subtitle"] != "claudio · pc" || alert["body"] != "Which color?" {
		t.Fatalf("unexpected alert: %+v", alert)
	}
	if aps["sound"] != "default" || int(body["question_id"].(float64)) != 42 {
		t.Fatalf("unexpected buzz payload: %+v", body)
	}
}

func TestServiceRoutesByEnvironmentAndPrunesInvalidTokens(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "prod-ok", Environment: "production", Platform: "ios"})
	_ = st.RegisterDevice(model.Device{Token: "sand-dead", Environment: "sandbox", Platform: "ios"})

	fake := &fakeSender{
		responses: map[string]*apns2.Response{
			"sand-dead": {StatusCode: http.StatusGone, Reason: apns2.ReasonUnregistered},
		},
	}
	svc := &Service{Store: st, Sender: fake, Topic: "com.grillermo.claudio"}
	svc.NotifyCreated(context.Background(), []model.Question{{
		ID: 7, Project: "claudio", Machine: "pc", Header: "Deploy", Question: "Ship it?", Attention: "buzz",
	}}, 1)

	if len(fake.sent) != 2 {
		t.Fatalf("want 2 pushes, got %d", len(fake.sent))
	}
	sentEnv := make(map[string]string, len(fake.sent))
	for _, p := range fake.sent {
		sentEnv[p.n.DeviceToken] = p.env
	}
	if sentEnv["prod-ok"] != "production" {
		t.Fatalf("want prod-ok sent to production, got %q", sentEnv["prod-ok"])
	}
	if sentEnv["sand-dead"] != "sandbox" {
		t.Fatalf("want sand-dead sent to sandbox, got %q", sentEnv["sand-dead"])
	}
	devs, err := st.ListDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 || devs[0].Token != "prod-ok" {
		t.Fatalf("want sand-dead pruned, remaining: %+v", devs)
	}
}

func TestServicePreservesTokensOnTransientFailuresAndErrors(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "tok-429", Environment: "production", Platform: "ios"})
	_ = st.RegisterDevice(model.Device{Token: "tok-500", Environment: "production", Platform: "ios"})
	_ = st.RegisterDevice(model.Device{Token: "tok-err", Environment: "sandbox", Platform: "ios"})

	fake := &fakeSender{
		responses: map[string]*apns2.Response{
			"tok-429": {StatusCode: http.StatusTooManyRequests, Reason: apns2.ReasonTooManyRequests},
			"tok-500": {StatusCode: http.StatusInternalServerError, Reason: apns2.ReasonInternalServerError},
		},
		errs: map[string]error{
			"tok-err": errors.New("connection reset by peer"),
		},
	}
	svc := &Service{Store: st, Sender: fake, Topic: "com.grillermo.claudio"}
	svc.NotifyCreated(context.Background(), []model.Question{{
		ID: 9, Project: "claudio", Machine: "pc", Header: "Deploy", Question: "Ship it?", Attention: "buzz",
	}}, 1)

	if len(fake.sent) != 3 {
		t.Fatalf("want 3 pushes attempted, got %d", len(fake.sent))
	}
	devs, err := st.ListDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 3 {
		t.Fatalf("want all 3 tokens preserved on transient failures/errors, got %+v", devs)
	}
}

func TestServiceNotifyBadgeSendsQuietBadgeUpdate(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "prod-ok", Environment: "production", Platform: "ios"})
	fake := &fakeSender{}
	svc := &Service{Store: st, Sender: fake, Topic: "com.grillermo.claudio"}
	svc.NotifyBadge(context.Background(), 0)

	if len(fake.sent) != 1 {
		t.Fatalf("want 1 badge push, got %d", len(fake.sent))
	}
	var body map[string]any
	if err := json.Unmarshal(fake.sent[0].n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	aps := body["aps"].(map[string]any)
	if int(aps["badge"].(float64)) != 0 || aps["alert"] != nil {
		t.Fatalf("unexpected badge update aps: %+v", aps)
	}
}
