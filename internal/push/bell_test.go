package push

import (
	"context"
	"encoding/json"
	"testing"

	"claudio/internal/model"
)

func TestQuestionAlertAndNotificationID(t *testing.T) {
	q := model.Question{ID: 42, App: "claudio", Machine: "pc", Header: "Color", Question: "Which?", Attention: "buzz"}
	alert, ok := QuestionAlert(q)
	if !ok {
		t.Fatal("buzz should produce an alert")
	}
	if alert.Title != "Color" || alert.Subtitle != "claudio · pc" || alert.App != "claudio" || alert.Body != "Which?" ||
		alert.QuestionID == nil || *alert.QuestionID != 42 || alert.Event != "" {
		t.Fatalf("unexpected alert: %+v", alert)
	}
	for _, att := range []string{"badge", "silent", ""} {
		q2 := q
		q2.Attention = att
		if _, ok := QuestionAlert(q2); ok {
			t.Errorf("attention %q should not produce an alert", att)
		}
	}

	n := BuildQuestionNotification(q, 2, "topic", 77)
	var body map[string]any
	if err := json.Unmarshal(n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	if body["notification_id"] != float64(77) || body["question_id"] != float64(42) {
		t.Fatalf("payload: %+v", body)
	}

	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "tok", Environment: "production", Platform: "ios"})
	fake := &fakeSender{}
	svc := &Service{Store: st, Sender: fake, Topic: "topic"}
	svc.NotifyCreated(context.Background(), []model.Question{q}, 2, map[int64]int64{42: 77})
	if len(fake.sent) != 1 {
		t.Fatalf("sent: %d", len(fake.sent))
	}
	body = nil
	_ = json.Unmarshal(fake.sent[0].n.Payload.([]byte), &body)
	if body["notification_id"] != float64(77) {
		t.Fatalf("NotifyCreated payload: %+v", body)
	}
}

func TestReviewAlertAndNotificationID(t *testing.T) {
	r := model.Review{ID: 10, Version: 1, App: "claudio", Title: "Plan", Summary: "Short", Attention: "buzz"}
	alert, ok := ReviewAlert(r, model.ReviewEventCreated)
	if !ok {
		t.Fatal("buzz created should produce alert")
	}
	if alert.Title != "Review: Plan" || alert.Subtitle != "claudio · v1" || alert.App != "claudio" || alert.Body != "Short" ||
		alert.ReviewID == nil || *alert.ReviewID != 10 || alert.Event != model.ReviewEventCreated {
		t.Fatalf("created alert: %+v", alert)
	}

	for _, att := range []string{"silent", "badge"} {
		r2 := r
		r2.Attention = att
		if _, ok := ReviewAlert(r2, model.ReviewEventCreated); ok {
			t.Errorf("attention %q should not produce alert", att)
		}
	}
	if _, ok := ReviewAlert(r, "bogus"); ok {
		t.Fatal("bogus event should not produce alert")
	}

	n := BuildReviewNotification(r, model.ReviewEventCreated, 1, "topic", 88)
	p, _ := reviewPayload(t, n.Payload)
	if p["notification_id"] != float64(88) || p["review_id"] != float64(10) {
		t.Fatalf("payload: %+v", p)
	}

	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "tok", Environment: "production", Platform: "ios"})
	fake := &fakeSender{}
	(&Service{Store: st, Sender: fake, Topic: "topic"}).NotifyReview(context.Background(), r, model.ReviewEventCreated, 1, 88)
	if len(fake.sent) != 1 {
		t.Fatalf("sent: %d", len(fake.sent))
	}
	p, _ = reviewPayload(t, fake.sent[0].n.Payload)
	if p["notification_id"] != float64(88) {
		t.Fatalf("NotifyReview payload: %+v", p)
	}
}

func TestTaskAlertAndNotificationID(t *testing.T) {
	projID := int64(5)
	task := model.Task{ID: 12, App: "claudio", ProjectID: &projID, Kind: model.TaskKindDeploy, Title: "Deploy", Summary: "fallback"}
	attached := []model.Notification{
		{Body: "first", Links: []model.NotificationLink{{URL: "https://x/install"}}},
		{Body: "second"},
	}
	alert, ok := TaskAlert(task, model.TaskEventProjectDone, "Bell", attached...)
	if !ok {
		t.Fatal("project_done should produce alert")
	}
	if alert.Title != "Bell" || alert.Subtitle != "claudio · deployed" || alert.App != "claudio" ||
		alert.Body != "second" || alert.URL != "https://x/install" ||
		alert.TaskID == nil || *alert.TaskID != 12 || alert.ProjectID == nil || *alert.ProjectID != 5 ||
		alert.Event != model.TaskEventProjectDone {
		t.Fatalf("task alert: %+v", alert)
	}
	if _, ok := TaskAlert(task, model.TaskEventDone, ""); ok {
		t.Fatal("task_done should not produce alert")
	}

	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "tok", Environment: "production", Platform: "ios"})
	fake := &fakeSender{}
	(&Service{Store: st, Sender: fake, Topic: "topic"}).NotifyTask(context.Background(), task, model.TaskEventNeedsReview, 99)
	if len(fake.sent) != 1 {
		t.Fatalf("sent: %d", len(fake.sent))
	}
	body, _ := taskPayload(t, fake.sent[0].n)
	if body["notification_id"] != float64(99) || body["task_id"] != float64(12) {
		t.Fatalf("NotifyTask payload: %+v", body)
	}
}

func TestAgentAlertAndNotificationID(t *testing.T) {
	tid, pid := int64(7), int64(3)
	n := model.Notification{
		TaskID: &tid, App: "claudio", Title: "Done", Body: "All good",
		Links: []model.NotificationLink{{URL: "https://x/report"}}, Failed: true,
	}
	alert := AgentAlert(n, &pid)
	if alert.Title != "Done" || alert.Subtitle != "claudio · failed" || alert.App != "claudio" ||
		alert.Body != "All good" || alert.URL != "https://x/report" ||
		alert.TaskID == nil || *alert.TaskID != 7 || alert.ProjectID == nil || *alert.ProjectID != 3 ||
		alert.Event != model.EventAgent {
		t.Fatalf("agent alert: %+v", alert)
	}

	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "tok", Environment: "production", Platform: "ios"})
	fake := &fakeSender{}
	svc := &Service{Store: st, Sender: fake, Topic: "topic"}
	if _, err := svc.NotifyAgent(context.Background(), n, &pid, 101); err != nil {
		t.Fatal(err)
	}
	body, _, _ := payloadOf(t, fake.sent[0].n)
	if body["notification_id"] != float64(101) || body["event"] != model.EventAgent {
		t.Fatalf("NotifyAgent payload: %+v", body)
	}
}
