package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/push"
)

func (e notifyEnv) bellPage(t *testing.T, query string) (int, model.BellNotificationPage) {
	t.Helper()
	u := e.url + "/api/notifications"
	if query != "" {
		u += "?" + query
	}
	r, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var page model.BellNotificationPage
	if r.StatusCode == 200 {
		if err := json.NewDecoder(r.Body).Decode(&page); err != nil {
			t.Fatal(err)
		}
	}
	return r.StatusCode, page
}

func drainBellEvents(ch <-chan model.Event) []model.Event {
	var out []model.Event
	for {
		select {
		case ev := <-ch:
			if ev.Type == "notification.created" || ev.Type == "notification.updated" || ev.Type == "notifications.read_all" {
				out = append(out, ev)
			}
		default:
			return out
		}
	}
}

func TestBellNotificationsRoutesPagingAndMarkRead(t *testing.T) {
	e := newNotifyEnv(t, true, true)
	events, cancel := e.hub.Subscribe()
	defer cancel()

	// Empty list.
	code, page := e.bellPage(t, "")
	if code != 200 || page.UnreadCount != 0 || page.HasMore || page.Notifications == nil || len(page.Notifications) != 0 {
		t.Fatalf("empty: %d %+v", code, page)
	}

	// Bad params.
	for _, q := range []string{"limit=0", "limit=-5", "limit=abc", "before=bad"} {
		if code, _ := e.bellPage(t, q); code != 400 {
			t.Errorf("GET ?%s: got %d, want 400", q, code)
		}
	}
	r := post(t, e.url+"/api/notifications/notanid/read", nil)
	r.Body.Close()
	if r.StatusCode != 400 {
		t.Fatalf("bad id read: %d", r.StatusCode)
	}
	r = post(t, e.url+"/api/notifications/99999/read", nil)
	r.Body.Close()
	if r.StatusCode != 404 {
		t.Fatalf("missing id read: %d", r.StatusCode)
	}

	// Create 3 agent notifications at distinct timestamps.
	for i := 1; i <= 3; i++ {
		*e.now = e.now.Add(time.Minute)
		if code, _, _ := e.send(t, note(fmt.Sprintf("msg %d", i))); code != 200 {
			t.Fatalf("send %d: %d", i, code)
		}
	}
	createdEvents := drainBellEvents(events)
	if len(createdEvents) != 3 {
		t.Fatalf("want 3 notification.created events, got %d", len(createdEvents))
	}
	for i, ev := range createdEvents {
		if ev.Type != "notification.created" || ev.Notification == nil || ev.UnreadCount == nil || *ev.UnreadCount != i+1 {
			t.Fatalf("event %d: %+v", i, ev)
		}
	}

	// Cursor paging: 2 + 1 newest first.
	code, p1 := e.bellPage(t, "limit=2")
	if code != 200 || len(p1.Notifications) != 2 || !p1.HasMore || p1.NextCursor == "" || p1.UnreadCount != 3 {
		t.Fatalf("page 1: %d %+v", code, p1)
	}
	if p1.Notifications[0].Body != "msg 3" || p1.Notifications[1].Body != "msg 2" {
		t.Fatalf("page 1 order: %+v", p1.Notifications)
	}
	code, p2 := e.bellPage(t, "limit=2&before="+p1.NextCursor)
	if code != 200 || len(p2.Notifications) != 1 || p2.HasMore || p2.NextCursor != "" || p2.UnreadCount != 3 {
		t.Fatalf("page 2: %d %+v", code, p2)
	}
	if p2.Notifications[0].Body != "msg 1" {
		t.Fatalf("page 2 body: %+v", p2.Notifications[0])
	}

	// Mark one read.
	firstID := p1.Notifications[0].ID
	r = post(t, fmt.Sprintf("%s/api/notifications/%d/read", e.url, firstID), nil)
	var readResp model.BellNotificationReadResponse
	if err := json.NewDecoder(r.Body).Decode(&readResp); err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 200 || readResp.UnreadCount != 2 || readResp.Notification.ID != firstID || readResp.Notification.ReadAt == nil {
		t.Fatalf("read one: %d %+v", r.StatusCode, readResp)
	}
	evs := drainBellEvents(events)
	if len(evs) != 1 || evs[0].Type != "notification.updated" || evs[0].Notification == nil || evs[0].Notification.ID != firstID ||
		evs[0].UnreadCount == nil || *evs[0].UnreadCount != 2 {
		t.Fatalf("read one ws: %+v", evs)
	}

	// Idempotent second read emits no WS event.
	r = post(t, fmt.Sprintf("%s/api/notifications/%d/read", e.url, firstID), nil)
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("read again: %d", r.StatusCode)
	}
	if evs := drainBellEvents(events); len(evs) != 0 {
		t.Fatalf("second read should not emit ws event: %+v", evs)
	}

	// Mark all read.
	r = post(t, e.url+"/api/notifications/read-all", nil)
	var allResp model.BellNotificationsReadAllResponse
	if err := json.NewDecoder(r.Body).Decode(&allResp); err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 200 || allResp.Updated != 2 || allResp.UnreadCount != 0 {
		t.Fatalf("read all: %d %+v", r.StatusCode, allResp)
	}
	evs = drainBellEvents(events)
	if len(evs) != 1 || evs[0].Type != "notifications.read_all" || evs[0].UnreadCount == nil || *evs[0].UnreadCount != 0 {
		t.Fatalf("read all ws: %+v", evs)
	}

	// Mark all read again -> updated=0, no WS event.
	r = post(t, e.url+"/api/notifications/read-all", nil)
	allResp = model.BellNotificationsReadAllResponse{}
	_ = json.NewDecoder(r.Body).Decode(&allResp)
	r.Body.Close()
	if r.StatusCode != 200 || allResp.Updated != 0 || allResp.UnreadCount != 0 {
		t.Fatalf("read all again: %d %+v", r.StatusCode, allResp)
	}
	if evs := drainBellEvents(events); len(evs) != 0 {
		t.Fatalf("second read-all should not emit ws event: %+v", evs)
	}
}

func TestBellNotificationsRecordsAllAlertSourcesAndPushIDs(t *testing.T) {
	e := newNotifyEnv(t, true, true)

	// 1. Questions: buzz recorded; badge and silent NOT recorded.
	ask := func(att, header, q string) {
		t.Helper()
		*e.now = e.now.Add(time.Second)
		r := post(t, e.url+"/api/questions", model.AskRequest{
			Session:   model.Session{ID: "s-" + att, Machine: "pc", Cwd: "/home/u/c/claudio"},
			Attention: att,
			Questions: []model.QuestionInput{{Header: header, Question: q}},
		})
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("ask %s: %d", att, r.StatusCode)
		}
	}
	ask("silent", "Silent", "silent q")
	ask("badge", "Badge", "badge q")
	ask("buzz", "Buzz", "buzz q")

	// 2. Reviews: buzz created + revised recorded; silent + badge NOT recorded.
	createRev := func(att, title string) model.Review {
		t.Helper()
		*e.now = e.now.Add(time.Second)
		r := post(t, e.url+"/api/reviews", model.CreateReviewRequest{
			App: "claudio", Title: title, Content: "# " + title + "\n\nBody.", Attention: att,
		})
		defer r.Body.Close()
		if r.StatusCode != 201 && r.StatusCode != 200 {
			t.Fatalf("review %s: %d", att, r.StatusCode)
		}
		var rev model.Review
		_ = json.NewDecoder(r.Body).Decode(&rev)
		return rev
	}
	createRev("silent", "Silent Rev")
	createRev("badge", "Badge Rev")
	buzzRev := createRev("buzz", "Buzz Rev")

	// 3. Agent notification: review-page link NOT recorded; repeat NOT recorded; normal recorded.
	*e.now = e.now.Add(time.Second)
	if code, out, _ := e.send(t, note("see review", fmt.Sprintf("%s/r/%d", e.url, buzzRev.ID))); code != 200 || out.Result != "review_link" {
		t.Fatalf("review link: %d %+v", code, out)
	}
	*e.now = e.now.Add(time.Second)
	if code, out, _ := e.send(t, note("agent one", "https://x/1")); code != 200 || out.Result != "sent" {
		t.Fatalf("agent one: %d %+v", code, out)
	}
	*e.now = e.now.Add(time.Second)
	if code, out, _ := e.send(t, note("agent repeat", "https://x/1")); code != 200 || out.Result != "repeat" {
		t.Fatalf("agent repeat: %d %+v", code, out)
	}

	// 4. Task events: needs_review, merge_failed, project_done (with attached deploy note).
	proj, err := e.st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Ship Bell"})
	if err != nil {
		t.Fatal(err)
	}
	step := func(id int64, endpoint string, body any) {
		t.Helper()
		*e.now = e.now.Add(time.Second)
		r := post(t, fmt.Sprintf("%s/api/tasks/%d/%s", e.url, id, endpoint), body)
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("%s #%d: %d", endpoint, id, r.StatusCode)
		}
	}
	stuck := startTask(t, e.url, model.TaskKindTask)
	step(stuck.ID, "merged", model.MergedRequest{OK: false, Error: "session died"})

	conflict := startTask(t, e.url, model.TaskKindTask)
	step(conflict.ID, "complete", model.CompleteRequest{Summary: "done"})
	step(conflict.ID, "merged", model.MergedRequest{OK: false, Error: "conflict"})
	// Plain merge does NOT add a bell entry.
	plain := startTask(t, e.url, model.TaskKindTask)
	step(plain.ID, "complete", model.CompleteRequest{Summary: "ok"})
	step(plain.ID, "merged", model.MergedRequest{OK: true})

	deploy := startTask(t, e.url, model.TaskKindDeploy, proj.ID)
	attReq := note("installed 1.2", "https://x/ota")
	attReq.TaskID = &deploy.ID
	if code, out, _ := e.send(t, attReq); code != 200 || out.Result != "attached" {
		t.Fatalf("attach: %d %+v", code, out)
	}
	step(deploy.ID, "complete", model.CompleteRequest{Summary: "ignored summary"})
	step(deploy.ID, "merged", model.MergedRequest{OK: true})

	// Wait for async pushes (badge question + buzz question + badge review + buzz review + agent + 3 task pushes = 8).
	deadline := time.Now().Add(2 * time.Second)
	for len(e.apns.sent()) < 8 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	// Check bell entries: should be exactly 6 (buzz question, buzz review, agent one, needs_review, merge_failed, project_done).
	_, page := e.bellPage(t, "limit=50")
	if len(page.Notifications) != 6 || page.UnreadCount != 6 {
		t.Fatalf("want 6 bell entries, got %d (unread=%d): %+v", len(page.Notifications), page.UnreadCount, page.Notifications)
	}
	// Newest first: project_done, merge_failed, needs_review, agent one, buzz review, buzz question.
	if page.Notifications[0].Event != model.TaskEventProjectDone || page.Notifications[0].Body != "installed 1.2" ||
		page.Notifications[0].URL != "https://x/ota" || page.Notifications[0].Title != "Ship Bell" {
		t.Fatalf("project_done entry: %+v", page.Notifications[0])
	}
	if page.Notifications[1].Event != model.TaskEventMergeFailed {
		t.Fatalf("merge_failed entry: %+v", page.Notifications[1])
	}
	if page.Notifications[2].Event != model.TaskEventNeedsReview {
		t.Fatalf("needs_review entry: %+v", page.Notifications[2])
	}
	if page.Notifications[3].Event != model.EventAgent || page.Notifications[3].Body != "agent one" {
		t.Fatalf("agent entry: %+v", page.Notifications[3])
	}
	if page.Notifications[4].Event != model.ReviewEventCreated || page.Notifications[4].ReviewID == nil || *page.Notifications[4].ReviewID != buzzRev.ID {
		t.Fatalf("review entry: %+v", page.Notifications[4])
	}
	if page.Notifications[5].QuestionID == nil || page.Notifications[5].Body != "buzz q" {
		t.Fatalf("question entry: %+v", page.Notifications[5])
	}

	// Every bell entry's ID must appear as notification_id in the APNs payloads sent.
	pushedIDs := map[int64]bool{}
	for _, p := range e.apns.sent() {
		if id, ok := p["notification_id"].(float64); ok {
			pushedIDs[int64(id)] = true
		}
	}
	for _, n := range page.Notifications {
		if !pushedIDs[n.ID] {
			t.Errorf("bell entry #%d (%s %q) missing notification_id in APNs payloads: %+v", n.ID, n.Event, n.Title, e.apns.sent())
		}
	}
}

func TestBellNotificationsRecordedWhenAPNsOffOrFailing(t *testing.T) {
	// APNs completely off (Notifier == nil).
	e := newNotifyEnv(t, false, false)
	events, cancel := e.hub.Subscribe()
	defer cancel()

	// Buzzing question.
	r := post(t, e.url+"/api/questions", model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		Attention: "buzz",
		Questions: []model.QuestionInput{{Header: "H", Question: "Q?"}},
	})
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("ask: %d", r.StatusCode)
	}

	// Buzzing review.
	r = post(t, e.url+"/api/reviews", model.CreateReviewRequest{
		App: "claudio", Title: "Spec", Content: "# Spec\n\nBody.", Attention: "buzz",
	})
	r.Body.Close()
	if r.StatusCode != 201 && r.StatusCode != 200 {
		t.Fatalf("review: %d", r.StatusCode)
	}

	// Task needs_review.
	stuck := startTask(t, e.url, model.TaskKindTask)
	r = post(t, fmt.Sprintf("%s/api/tasks/%d/merged", e.url, stuck.ID), model.MergedRequest{OK: false, Error: "lost"})
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("merged: %d", r.StatusCode)
	}

	// Agent notification returns 503 when APNs is off, but still records a bell entry.
	if code, _, _ := e.send(t, note("agent offline")); code != 503 {
		t.Fatalf("agent with apns off: %d", code)
	}

	_, page := e.bellPage(t, "limit=20")
	if len(page.Notifications) != 4 || page.UnreadCount != 4 {
		t.Fatalf("apns off: want 4 bell entries, got %d (%+v)", len(page.Notifications), page.Notifications)
	}
	if evs := drainBellEvents(events); len(evs) != 4 {
		t.Fatalf("apns off: want 4 ws events, got %d", len(evs))
	}

	// APNs on, delivery rejected -> 502, still records a bell entry.
	e2 := newNotifyEnv(t, true, true)
	e2.apns.reject = true
	if code, _, _ := e2.send(t, note("rejected push")); code != 502 {
		t.Fatalf("rejected: %d", code)
	}
	_, page2 := e2.bellPage(t, "limit=20")
	if len(page2.Notifications) != 1 || page2.UnreadCount != 1 {
		t.Fatalf("rejected: want 1 bell entry, got %+v", page2)
	}
}

func TestBellNotificationsRecordsNotifySkipped(t *testing.T) {
	// With APNs on: records bell entry and sends push with notification_id.
	e := newNotifyEnv(t, true, true)
	srv := &Server{Store: e.st, Hub: e.hub, Notifier: &push.Service{Store: e.st, Sender: e.apns, Topic: "topic"}, ReviewBaseURL: "http://claudio.example:4610"}
	srv.notifySkipped(model.Review{ID: 7, App: "claudio"}, []string{"Task #1 was already done"})

	deadline := time.Now().Add(2 * time.Second)
	for len(e.apns.sent()) < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	_, page := e.bellPage(t, "limit=10")
	if len(page.Notifications) != 1 || page.UnreadCount != 1 {
		t.Fatalf("notifySkipped bell: %+v", page)
	}
	n := page.Notifications[0]
	if n.Title != "Not every change was made" || n.App != "claudio" || n.Event != model.EventAgent ||
		n.URL != "http://claudio.example:4610/r/7" {
		t.Fatalf("notifySkipped entry: %+v", n)
	}
	sent := e.apns.sent()
	if len(sent) != 1 || sent[0]["notification_id"] != float64(n.ID) {
		t.Fatalf("notifySkipped push: %+v (want notification_id=%d)", sent, n.ID)
	}

	// With APNs off: still records bell entry.
	eOff := newNotifyEnv(t, false, false)
	srvOff := &Server{Store: eOff.st, Hub: eOff.hub, ReviewBaseURL: "http://claudio.example:4610"}
	srvOff.notifySkipped(model.Review{ID: 8, App: "claudio"}, []string{"Task #2 was already done"})
	_, pageOff := eOff.bellPage(t, "limit=10")
	if len(pageOff.Notifications) != 1 || pageOff.UnreadCount != 1 {
		t.Fatalf("notifySkipped apns off: %+v", pageOff)
	}
}
