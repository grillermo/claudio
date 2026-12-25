package push

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/model"

	"github.com/sideshow/apns2"
)

func payloadOf(t *testing.T, n *apns2.Notification) (body map[string]any, aps, alert map[string]any) {
	t.Helper()
	if err := json.Unmarshal(n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	aps = body["aps"].(map[string]any)
	alert = aps["alert"].(map[string]any)
	return body, aps, alert
}

func TestBuildAgentNotification(t *testing.T) {
	id, project := int64(867), int64(12)
	link := []model.NotificationLink{{URL: "https://x/a", Label: "Open"}, {URL: "https://x/b"}}

	body, aps, alert := payloadOf(t, BuildAgentNotification(model.Notification{TaskID: &id, App: "daisolar-chat", Title: "T", Body: "B", Links: link}, &project, "topic"))
	if alert["title"] != "T" || alert["subtitle"] != "daisolar-chat" || alert["body"] != "B" {
		t.Fatalf("alert: %+v", alert)
	}
	if aps["category"] != "AGENT_LINK_TASK" || aps["thread-id"] != "daisolar-chat" || aps["sound"] != "default" {
		t.Fatalf("aps: %+v", aps)
	}
	if body["event"] != "agent" || body["task_id"] != float64(867) || body["project_id"] != float64(12) || body["url"] != "https://x/a" {
		t.Fatalf("payload: %+v", body)
	}

	body, aps, alert = payloadOf(t, BuildAgentNotification(model.Notification{App: "x", Title: "T", Body: "B", Links: link, Failed: true}, nil, "topic"))
	if aps["category"] != "AGENT_LINK" || alert["subtitle"] != "x · failed" || body["task_id"] != nil || body["project_id"] != nil {
		t.Fatalf("link without task: %+v", body)
	}

	body, aps, alert = payloadOf(t, BuildAgentNotification(model.Notification{Title: "T", Body: "B"}, nil, "topic"))
	if aps["category"] != nil || body["url"] != nil || aps["thread-id"] != nil || alert["subtitle"] != nil {
		t.Fatalf("bare: %+v", body)
	}

	// The longest request stays under APNs's 4096 bytes.
	long := []model.NotificationLink{{URL: "https://x/" + strings.Repeat("a&", 200) + strings.Repeat("a", 600)}}
	n := BuildAgentNotification(model.Notification{TaskID: &id, App: strings.Repeat("a", 200), Title: strings.Repeat("<", 1000),
		Body: strings.Repeat("<", 5000), Links: long}, &project, "topic")
	if got := len(n.Payload.([]byte)); got > 4096 {
		t.Fatalf("payload is %d bytes", got)
	}

	// A query string full of "&" counts one byte each, not the six of "\u0026".
	long = []model.NotificationLink{{URL: "https://x/?" + strings.Repeat("&", model.MaxNotificationURL-12)}}
	n = BuildAgentNotification(model.Notification{TaskID: &id, App: "x", Title: "T", Body: strings.Repeat("b", 5000), Links: long}, &project, "topic")
	body, _, _ = payloadOf(t, n)
	if got := len(n.Payload.([]byte)); got > 4096 || body["url"] != long[0].URL {
		t.Fatalf("payload with a long query is %d bytes", got)
	}
}

func TestNotifyAgent(t *testing.T) {
	st := newTestStore(t)
	svc := &Service{Store: st, Sender: &fakeSender{}, Topic: "topic"}
	n := model.Notification{Title: "T", Body: "B"}
	if _, err := svc.NotifyAgent(context.Background(), n, nil); !errors.Is(err, ErrNoDevices) {
		t.Fatalf("no devices: %v", err)
	}
	_ = st.RegisterDevice(model.Device{Token: "one", Environment: "production", Platform: "ios"})
	_ = st.RegisterDevice(model.Device{Token: "two", Environment: "sandbox", Platform: "macos"})
	rejected := &apns2.Response{StatusCode: http.StatusForbidden, Reason: "InvalidProviderToken"}
	svc.Sender = &fakeSender{responses: map[string]*apns2.Response{"two": rejected}}
	if got, err := svc.NotifyAgent(context.Background(), n, nil); err != nil || got != 1 {
		t.Fatalf("one accepted: %d, %v", got, err)
	}
	svc.Sender = &fakeSender{responses: map[string]*apns2.Response{"one": rejected, "two": rejected}}
	_, err := svc.NotifyAgent(context.Background(), n, nil)
	if !errors.Is(err, ErrRejected) || err.Error() != "every push was rejected: 403 InvalidProviderToken" {
		t.Fatalf("all rejected: %v", err)
	}
}

func TestProjectDoneUsesTheAttachedNotification(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "one", Environment: "production", Platform: "ios"})
	proj, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Live"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Deploy", Prompt: "p", Kind: model.TaskKindDeploy, ProjectID: &proj.ID})
	if err != nil {
		t.Fatal(err)
	}
	task.Summary = "the long task summary"
	add := func(body, status string, links ...model.NotificationLink) {
		t.Helper()
		if _, err := st.AddNotification(model.Notification{TaskID: &task.ID, App: "claudio", Title: "x", Body: body, Links: links, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	push := func() (map[string]any, map[string]any, map[string]any) {
		t.Helper()
		f := &fakeSender{}
		(&Service{Store: st, Sender: f, Topic: "topic"}).NotifyTask(context.Background(), task, model.TaskEventProjectDone)
		if len(f.sent) != 1 {
			t.Fatalf("pushes: %d", len(f.sent))
		}
		return payloadOf(t, f.sent[0].n)
	}

	add("failed before", model.NotificationUndelivered, model.NotificationLink{URL: "https://x/no"})
	body, aps, alert := push()
	if alert["body"] != "the long task summary" || body["url"] != nil || aps["category"] != nil {
		t.Fatalf("nothing attached: %+v", body)
	}

	add("app installed", model.NotificationAttached, model.NotificationLink{URL: "https://x/install"})
	add("server restarted", model.NotificationAttached)
	body, aps, alert = push()
	if alert["body"] != "server restarted" || alert["subtitle"] != "claudio · deployed" || body["event"] != model.TaskEventProjectDone {
		t.Fatalf("attached text: %+v", body)
	}
	if body["url"] != "https://x/install" || aps["category"] != "AGENT_LINK_TASK" {
		t.Fatalf("attached link: %+v", body)
	}
}
