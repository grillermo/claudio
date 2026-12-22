package push

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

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
		App:       "claudio",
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
		ID: 7, App: "claudio", Machine: "pc", Header: "Deploy", Question: "Ship it?", Attention: "buzz",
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
		ID: 9, App: "claudio", Machine: "pc", Header: "Deploy", Question: "Ship it?", Attention: "buzz",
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

func taskPayload(t *testing.T, n *apns2.Notification) (body, alert map[string]any) {
	t.Helper()
	if err := json.Unmarshal(n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	return body, body["aps"].(map[string]any)["alert"].(map[string]any)
}

func TestBuildTaskNotificationByEvent(t *testing.T) {
	seven := int64(7)
	task := model.Task{ID: 15, App: "claudio", ProjectID: &seven, Kind: model.TaskKindTask, Title: "Task pushes",
		Error: "merge conflict in api.go", Summary: "Pushes for tasks. Try: break a merge."}
	cases := []struct {
		event, title, subtitle, body string
	}{
		{model.TaskEventNeedsReview, "Task pushes", "claudio · needs review", "merge conflict in api.go"},
		{model.TaskEventMergeFailed, "Task pushes", "claudio · merge failed", "merge conflict in api.go"},
		{model.TaskEventDone, "Task pushes", "claudio · done", "Pushes for tasks. Try: break a merge."},
		{model.TaskEventProjectDone, "M8", "claudio · deployed", "Pushes for tasks. Try: break a merge."},
	}
	for _, c := range cases {
		n := BuildTaskNotification(task, c.event, "M8", "com.grillermo.claudio")
		if n == nil || n.PushType != apns2.PushTypeAlert || n.Priority != apns2.PriorityHigh || n.Topic != "com.grillermo.claudio" {
			t.Fatalf("%s: unexpected notification %+v", c.event, n)
		}
		body, alert := taskPayload(t, n)
		if alert["title"] != c.title || alert["subtitle"] != c.subtitle || alert["body"] != c.body {
			t.Fatalf("%s: alert %+v", c.event, alert)
		}
		aps := body["aps"].(map[string]any)
		if aps["sound"] != "default" || aps["thread-id"] != "claudio" || aps["badge"] != nil {
			t.Fatalf("%s: aps %+v", c.event, aps)
		}
		if body["task_id"] != float64(15) || body["project_id"] != float64(7) || body["event"] != c.event {
			t.Fatalf("%s: payload %+v", c.event, body)
		}
	}
	if n := BuildTaskNotification(task, "bogus", "", "com.grillermo.claudio"); n != nil {
		t.Fatalf("unknown event should build nothing, got %+v", n)
	}
}

func TestBuildTaskNotificationDefaults(t *testing.T) {
	task := model.Task{ID: 3, App: "vvterm", Kind: model.TaskKindDeploy, Title: "Deploy"}
	cases := map[string][2]string{
		model.TaskEventNeedsReview: {"Deploy", "The session stopped without completing."},
		model.TaskEventMergeFailed: {"Deploy", "The branch could not be merged."},
		model.TaskEventDone:        {"Deploy", "Done."},
		model.TaskEventProjectDone: {"Deploy", "Deployed."},
	}
	for event, want := range cases {
		body, alert := taskPayload(t, BuildTaskNotification(task, event, "", "topic"))
		if alert["title"] != want[0] || alert["body"] != want[1] {
			t.Fatalf("%s: alert %+v", event, alert)
		}
		if _, ok := body["project_id"]; ok {
			t.Fatalf("%s: project_id should be absent without a project: %+v", event, body)
		}
	}
}

func TestBuildTaskNotificationFitsAPNsLimit(t *testing.T) {
	task := model.Task{ID: 1, App: "claudio", Title: strings.Repeat("t", 500), Summary: strings.Repeat("é", 5000)}
	n := BuildTaskNotification(task, model.TaskEventProjectDone, "", "topic")
	if size := len(n.Payload.([]byte)); size > 4096 {
		t.Fatalf("payload is %d bytes, over 4096", size)
	}
	_, alert := taskPayload(t, n)
	title, body := alert["title"].(string), alert["body"].(string)
	if len(title) > maxTaskTitle || len(body) > maxTaskBody {
		t.Fatalf("title %d bytes, body %d bytes", len(title), len(body))
	}
	if !utf8.ValidString(body) || !strings.HasSuffix(body, "…") {
		t.Fatalf("body should be cut on a rune boundary and end in …: %q", body[len(body)-10:])
	}
}

func TestServiceNotifyTaskTitlesProjectDoneWithProject(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "prod-ok", Environment: "production", Platform: "ios"})
	p, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Task pushes"})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeSender{}
	svc := &Service{Store: st, Sender: fake, Topic: "com.grillermo.claudio"}
	missing := int64(999)
	svc.NotifyTask(context.Background(), model.Task{ID: 4, App: "claudio", ProjectID: &p.ID, Kind: model.TaskKindDeploy,
		Title: "Deploy", Summary: "New: task pushes."}, model.TaskEventProjectDone)
	svc.NotifyTask(context.Background(), model.Task{ID: 5, App: "claudio", ProjectID: &missing, Kind: model.TaskKindDeploy,
		Title: "Deploy other"}, model.TaskEventProjectDone)
	svc.NotifyTask(context.Background(), model.Task{ID: 6, App: "claudio", Title: "Nothing"}, "bogus")

	if len(fake.sent) != 2 {
		t.Fatalf("want 2 pushes, got %d", len(fake.sent))
	}
	if p := fake.sent[0]; p.env != "production" || p.n.DeviceToken != "prod-ok" {
		t.Fatalf("unexpected push %+v", p)
	}
	_, first := taskPayload(t, fake.sent[0].n)
	_, second := taskPayload(t, fake.sent[1].n)
	if first["title"] != "Task pushes" || first["body"] != "New: task pushes." {
		t.Fatalf("project title expected: %+v", first)
	}
	if second["title"] != "Deploy other" {
		t.Fatalf("unknown project should fall back to the task title: %+v", second)
	}
}

func TestBuildTaskNotificationFitsAPNsLimitWhenEscaped(t *testing.T) {
	// json.Marshal writes these as 6 bytes (< \u003c, ESC \u001b), 2 (newline) or 3 (\xff as U+FFFD; "a" keeps runs of it from collapsing into one).
	for _, unit := range []string{"<", "\x1b", "\n", "\xffa", "\"", "&"} {
		huge := strings.Repeat(unit, 5000)
		task := model.Task{ID: 1, App: "claudio", Title: huge, Error: "x" + huge + "x"} // "x": orDefault trims surrounding whitespace
		n := BuildTaskNotification(task, model.TaskEventNeedsReview, "", "topic")
		if size := len(n.Payload.([]byte)); size > 4096 {
			t.Fatalf("%q: payload is %d bytes, over 4096", unit, size)
		}
		_, alert := taskPayload(t, n)
		for _, field := range []string{"title", "body"} {
			got := alert[field].(string)
			if !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
				t.Fatalf("%q: %s should be valid UTF-8 ending in …: %q", unit, field, got[max(0, len(got)-10):])
			}
		}
	}
}

func TestTruncateKeepsTextThatJustFits(t *testing.T) {
	plain := strings.Repeat("a", maxTaskBody)
	if got := truncate(plain, maxTaskBody); got != plain {
		t.Fatalf("text of exactly %d plain bytes was cut to %d bytes", maxTaskBody, len(got))
	}
	if got := truncate(plain+"a", maxTaskBody); !strings.HasSuffix(got, "…") || len(got) > maxTaskBody {
		t.Fatalf("one byte over should be cut: %d bytes", len(got))
	}
	// 250 "<" encode to 1500 bytes: fits exactly; 251 does not.
	if got := truncate(strings.Repeat("<", 250), maxTaskBody); strings.HasSuffix(got, "…") {
		t.Fatalf("250 escaped bytes fit exactly but were cut")
	}
	if got := truncate(strings.Repeat("<", 251), maxTaskBody); !strings.HasSuffix(got, "…") {
		t.Fatalf("251 escaped bytes should be cut")
	}
}
