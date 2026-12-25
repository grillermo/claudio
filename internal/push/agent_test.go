package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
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

	// The longest request stays under APNs's 4096 bytes as sent: apns2 marshals the
	// notification again. The API takes links of up to 2048 bytes as JSON encodes them.
	link = []model.NotificationLink{{URL: "https://x/" + strings.Repeat("&", 338)}}
	encoded, _ := json.Marshal(link[0])
	link[0].URL += strings.Repeat("a", 2048-len(encoded))
	if encoded, _ = json.Marshal(link[0]); len(encoded) != 2048 {
		t.Fatalf("link is %d bytes", len(encoded))
	}
	n := BuildAgentNotification(model.Notification{TaskID: &id, App: strings.Repeat("<", 1000), Title: strings.Repeat("<", 1000),
		Body: strings.Repeat("<", 5000), Links: link, Failed: true}, &project, "topic")
	wire, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	body, _, _ = payloadOf(t, n)
	if len(wire) > 4096 || body["url"] != link[0].URL {
		t.Fatalf("payload is %d bytes on the wire", len(wire))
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

// A transport error names the request's URL, which ends in the device token.
func TestNotifyAgentKeepsTheTokenOutOfTheError(t *testing.T) {
	st := newTestStore(t)
	token := "0123456789abcdef0123456789abcdef"
	_ = st.RegisterDevice(model.Device{Token: token, Environment: "production", Platform: "ios"})
	svc := &Service{Store: st, Topic: "topic", Sender: &fakeSender{errs: map[string]error{token: &url.Error{
		Op: "Post", URL: "https://api.push.apple.com/3/device/" + token, Err: errors.New("connection refused")}}}}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	_, err := svc.NotifyAgent(context.Background(), model.Notification{Title: "T", Body: "B"}, nil)
	if !errors.Is(err, ErrRejected) || err.Error() != "every push was rejected: connection refused" {
		t.Fatalf("error: %v", err)
	}
	if strings.Contains(logged.String(), token) {
		t.Fatalf("log holds the token: %s", logged.String())
	}
}
