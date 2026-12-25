package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/push"
	"claudio/internal/store"

	"github.com/sideshow/apns2"
)

type apnsFake struct {
	mu       sync.Mutex
	payloads []map[string]any
	reject   bool
	delay    time.Duration
}

func (f *apnsFake) Push(_ context.Context, _ string, n *apns2.Notification) (*apns2.Response, error) {
	time.Sleep(f.delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	var p map[string]any
	_ = json.Unmarshal(n.Payload.([]byte), &p)
	f.payloads = append(f.payloads, p)
	if f.reject {
		return &apns2.Response{StatusCode: 403, Reason: "InvalidProviderToken"}, nil
	}
	return &apns2.Response{StatusCode: 200}, nil
}

func (f *apnsFake) sent() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any{}, f.payloads...)
}

type notifyEnv struct {
	url  string
	st   *store.Store
	apns *apnsFake
	now  *time.Time
	hub  *hub.Hub
}

func newNotifyEnv(t *testing.T, apnsOn, device bool) notifyEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0
	now := time.Now()
	st.Now = func() time.Time { return now }
	t.Cleanup(func() { st.Close() })
	if device {
		if err := st.RegisterDevice(model.Device{Token: "tok", Environment: "production", Platform: "ios"}); err != nil {
			t.Fatal(err)
		}
	}
	f := &apnsFake{}
	s := &Server{Store: st, Hub: hub.New(), MaxWait: time.Second, ReviewBaseURL: "http://claudio.example:4610"}
	if apnsOn {
		s.Notifier = &push.Service{Store: st, Sender: f, Topic: "topic"}
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return notifyEnv{srv.URL, st, f, &now, s.Hub}
}

// send posts and returns the status, the decoded response and the error text.
func (e notifyEnv) send(t *testing.T, req model.PostNotificationRequest) (int, model.PostNotificationResponse, string) {
	t.Helper()
	r := post(t, e.url+"/api/notifications", req)
	defer r.Body.Close()
	var out struct {
		model.PostNotificationResponse
		Error string `json:"error"`
	}
	if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return r.StatusCode, out.PostNotificationResponse, out.Error
}

func (e notifyEnv) list(t *testing.T, id int64) (int, []model.Notification) {
	t.Helper()
	r, err := http.Get(fmt.Sprintf("%s/api/tasks/%d/notifications", e.url, id))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var out []model.Notification
	if r.StatusCode == 200 {
		if err := json.NewDecoder(r.Body).Decode(&out); err != nil || out == nil {
			t.Fatalf("list: %v, %v", out, err)
		}
	}
	return r.StatusCode, out
}

func note(body string, links ...string) model.PostNotificationRequest {
	req := model.PostNotificationRequest{Title: "T", Body: body, App: "claudio", Machine: "pc"}
	for _, l := range links {
		req.Links = append(req.Links, model.NotificationLink{URL: l})
	}
	return req
}

func TestPostNotificationValidates(t *testing.T) {
	e := newNotifyEnv(t, true, true)
	r, err := http.Post(e.url+"/api/notifications", "text/plain", strings.NewReader(`{"title":"T","body":"B"}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 415 {
		t.Fatalf("content type: %d", r.StatusCode)
	}
	bad := map[string]model.PostNotificationRequest{
		"title required":  note("b"),
		"body required":   note("  "),
		"at most 3 links": note("b", "https://x/1", "https://x/2", "https://x/3", "https://x/4"),
		"link must be http, https or itms-services": note("b", "file:///etc/passwd"),
		"link has a space or a forbidden character": note("b", "https://x/a b"),
		"link has no host":                          note("b", "https:///x"),
		"link is longer than 1024 characters":       note("b", "https://x/"+strings.Repeat("a", 1100)),
		"link is too long once encoded":             note("b", "https://x/"+strings.Repeat("&", 500)),
	}
	noTitle := bad["title required"]
	noTitle.Title = " "
	bad["title required"] = noTitle
	for want, req := range bad {
		code, _, msg := e.send(t, req)
		if code != 422 || msg != want {
			t.Errorf("%s: got %d %q", want, code, msg)
		}
	}
	if len(e.apns.sent()) != 0 {
		t.Fatal("something was pushed")
	}
}

func TestPostNotificationSendsAndCuts(t *testing.T) {
	e := newNotifyEnv(t, true, true)
	req := note(strings.Repeat("b", 3000), "itms-services://?action=download-manifest&url=https://x/m.plist")
	req.Title = strings.Repeat("t", 900)
	code, out, _ := e.send(t, req)
	if code != 200 || out.Result != "sent" || out.Devices != 1 || out.Notification.Status != "sent" || out.Notification.ID == 0 {
		t.Fatalf("%d %+v", code, out)
	}
	if len(out.Notification.Title) > 200 || len(out.Notification.Body) > 1500 {
		t.Fatalf("not cut: %d, %d", len(out.Notification.Title), len(out.Notification.Body))
	}
	if got := e.apns.sent(); len(got) != 1 || got[0]["event"] != "agent" || got[0]["url"] != req.Links[0].URL {
		t.Fatalf("pushed: %+v", got)
	}
}

// An open task screen refetches on task.updated: once when the notification is recorded, as
// undelivered, and again once it is saved as sent.
func TestPostNotificationAnnouncesTheSentStatus(t *testing.T) {
	e := newNotifyEnv(t, true, true)
	task := startTask(t, e.url, model.TaskKindTask)
	events, cancel := e.hub.Subscribe()
	defer cancel()
	req := note("b", "https://x/1")
	req.TaskID = &task.ID
	if code, out, _ := e.send(t, req); code != 200 || out.Result != "sent" {
		t.Fatalf("%d %+v", code, out)
	}
	if got := updateCounts(events); got[task.ID] != 2 || len(got) != 1 {
		t.Fatalf("task.updated: %v", got)
	}
}

func TestPostNotificationFailures(t *testing.T) {
	cases := []struct {
		name         string
		apns, device bool
		reject       bool
		code         int
		msg          string
	}{
		{"apns off", false, true, false, 503, "push notifications are off: APNs is not configured on claudio-server"},
		{"no device", true, false, false, 503, "no registered device"},
		{"rejected", true, true, true, 502, "every push was rejected: 403 InvalidProviderToken"},
	}
	for _, c := range cases {
		e := newNotifyEnv(t, c.apns, c.device)
		e.apns.reject = c.reject
		task := startTask(t, e.url, model.TaskKindTask)
		req := note("b", "https://x/1")
		req.TaskID = &task.ID
		code, _, msg := e.send(t, req)
		if code != c.code || msg != c.msg {
			t.Errorf("%s: %d %q", c.name, code, msg)
		}
		if _, list := e.list(t, task.ID); len(list) != 1 || list[0].Status != "undelivered" {
			t.Errorf("%s: stored %+v", c.name, list)
		}
		// A failed send does not suppress the next try.
		if code, _, _ := e.send(t, req); code != c.code {
			t.Errorf("%s: second try %d", c.name, code)
		}
	}
}

func TestPostNotificationRepeats(t *testing.T) {
	e := newNotifyEnv(t, true, true)
	_, first, _ := e.send(t, note("one", "https://x/install"))
	code, out, _ := e.send(t, note("other words", "https://x/install", "https://x/notes"))
	if code != 200 || out.Result != "repeat" || out.Devices != 0 || out.Notification.ID != first.Notification.ID || len(out.Notification.Links) != 2 {
		t.Fatalf("repeat: %d %+v", code, out)
	}
	failed := note("one", "https://x/install")
	failed.Failed = true
	if _, out, _ := e.send(t, failed); out.Result != "sent" {
		t.Fatalf("--failed is another event: %+v", out)
	}
	e.send(t, note("no link"))
	if _, out, _ := e.send(t, note("no link")); out.Result != "repeat" {
		t.Fatalf("same text: %+v", out)
	}
	if _, out, _ := e.send(t, note("new text")); out.Result != "sent" {
		t.Fatalf("new text: %+v", out)
	}
	*e.now = e.now.Add(10*time.Minute + time.Millisecond)
	if _, out, _ := e.send(t, note("one", "https://x/install")); out.Result != "sent" {
		t.Fatalf("after the window: %+v", out)
	}
	if got := len(e.apns.sent()); got != 5 {
		t.Fatalf("pushes: %d", got)
	}
}

func TestPostNotificationConcurrentRepeat(t *testing.T) {
	e := newNotifyEnv(t, true, true)
	e.apns.delay = 200 * time.Millisecond
	results := make(chan string, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, _ := json.Marshal(note("one", "https://x/install"))
			r, err := http.Post(e.url+"/api/notifications", "application/json", bytes.NewReader(b))
			if err != nil {
				t.Error(err)
				return
			}
			defer r.Body.Close()
			var out model.PostNotificationResponse
			if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
				t.Error(err)
			}
			results <- out.Result
		}()
	}
	wg.Wait()
	close(results)
	var got []string
	for r := range results {
		got = append(got, r)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"repeat", "sent"}) || len(e.apns.sent()) != 1 {
		t.Fatalf("results %v, pushes %d", got, len(e.apns.sent()))
	}
}

func TestPostNotificationReviewLink(t *testing.T) {
	e := newNotifyEnv(t, true, true)
	for _, link := range []string{e.url + "/r/42", "http://claudio.example:4610/r/7#vvterm=Review"} {
		code, out, _ := e.send(t, note("read "+link, link))
		if code != 200 || out.Result != "review_link" || out.Notification.Status != "review_link" {
			t.Fatalf("%s: %d %+v", link, code, out)
		}
	}
	if _, out, _ := e.send(t, note("not ours", "https://reddit.example/r/42")); out.Result != "sent" {
		t.Fatalf("another host's /r/: %+v", out)
	}
	if got := len(e.apns.sent()); got != 1 {
		t.Fatalf("pushes: %d", got)
	}
}

func TestPostNotificationTasks(t *testing.T) {
	e := newNotifyEnv(t, true, true)
	gone := int64(999)
	req := note("b")
	req.TaskID = &gone
	code, out, _ := e.send(t, req)
	if code != 200 || out.Result != "sent" || out.Notification.TaskID != nil || out.Warning != "task #999 does not exist; sent without it" {
		t.Fatalf("unknown task: %d %+v", code, out)
	}
	proj, err := e.st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "P"})
	if err != nil {
		t.Fatal(err)
	}
	task := startTask(t, e.url, model.TaskKindTask, proj.ID)
	if code, list := e.list(t, task.ID); code != 200 || len(list) != 0 {
		t.Fatalf("empty list: %d %v", code, list)
	}
	req = note("from a task")
	req.TaskID = &task.ID
	req.App = ""
	if _, out, _ := e.send(t, req); out.Result != "sent" || out.Notification.App != "claudio" {
		t.Fatalf("task: %+v", out)
	}
	last := e.apns.sent()[1]
	if last["task_id"] != float64(task.ID) || last["project_id"] != float64(proj.ID) {
		t.Fatalf("payload: %+v", last)
	}
	d := doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d", e.url, task.ID), nil)
	d.Body.Close()
	if d.StatusCode != 204 {
		t.Fatalf("delete: %d", d.StatusCode)
	}
	if code, _ := e.list(t, task.ID); code != 404 {
		t.Fatalf("list after delete: %d", code)
	}
}

func TestDeployTaskNotificationRidesProjectDone(t *testing.T) {
	e := newNotifyEnv(t, true, true)
	proj, err := e.st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Live"})
	if err != nil {
		t.Fatal(err)
	}
	task := startTask(t, e.url, model.TaskKindDeploy, proj.ID)
	req := note("0.9.2 is ready", "https://x/install")
	req.TaskID = &task.ID
	code, out, _ := e.send(t, req)
	if code != 200 || out.Result != "attached" || out.Devices != 0 {
		t.Fatalf("attach: %d %+v", code, out)
	}
	if _, again, _ := e.send(t, req); again.Result != "repeat" || again.Notification.ID != out.Notification.ID {
		t.Fatalf("same again: %+v", again)
	}
	// The same link from outside the task is the same event.
	loose := note("0.9.2 deployed", "https://x/install")
	if _, out, _ := e.send(t, loose); out.Result != "repeat" {
		t.Fatalf("script after the agent: %+v", out)
	}
	if len(e.apns.sent()) != 0 {
		t.Fatalf("pushed early: %+v", e.apns.sent())
	}
	failed := note("the server did not start")
	failed.TaskID, failed.Failed = &task.ID, true
	if _, out, _ := e.send(t, failed); out.Result != "sent" {
		t.Fatalf("--failed pushes at once: %+v", out)
	}
	for _, step := range []struct {
		endpoint string
		body     any
	}{{"complete", model.CompleteRequest{Summary: "long summary"}}, {"merged", model.MergedRequest{OK: true}}} {
		r := post(t, fmt.Sprintf("%s/api/tasks/%d/%s", e.url, task.ID, step.endpoint), step.body)
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("%s: %d", step.endpoint, r.StatusCode)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(e.apns.sent()) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	got := e.apns.sent()
	if len(got) != 2 {
		t.Fatalf("pushes: %+v", got)
	}
	done := got[1]
	alert := done["aps"].(map[string]any)["alert"].(map[string]any)
	if done["event"] != model.TaskEventProjectDone || done["url"] != "https://x/install" || alert["body"] != "0.9.2 is ready" || alert["title"] != "Live" {
		t.Fatalf("project_done: %+v", done)
	}
	// Once the task is done there is no push left to ride on.
	late := note("one more thing")
	late.TaskID = &task.ID
	if _, out, _ := e.send(t, late); out.Result != "sent" {
		t.Fatalf("after the merge: %+v", out)
	}
}
