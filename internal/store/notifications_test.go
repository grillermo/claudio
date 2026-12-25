package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestNotifications(t *testing.T) {
	s, now := newStore(t)
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.AddNotification(model.Notification{TaskID: &task.ID, App: "claudio", Machine: "pc", Title: "A", Body: "a",
		Links: []model.NotificationLink{{URL: "https://x/1", Label: "One"}}, Status: model.NotificationUndelivered})
	if err != nil || a.ID == 0 || !a.CreatedAt.Equal(*now) {
		t.Fatalf("add: %+v, %v", a, err)
	}
	if err := s.SetNotificationStatus(a.ID, model.NotificationSent); err != nil {
		t.Fatal(err)
	}
	got, err := s.AddNotificationLinks(a.ID, []model.NotificationLink{{URL: "https://x/1"}, {URL: "https://x/2"}})
	if err != nil || len(got.Links) != 2 || got.Links[0].Label != "One" || got.Links[1].URL != "https://x/2" || got.Status != model.NotificationSent {
		t.Fatalf("add links: %+v, %v", got, err)
	}
	*now = now.Add(time.Minute)
	b, err := s.AddNotification(model.Notification{App: "claudio", Title: "B", Body: "b", Failed: true, Status: model.NotificationSent})
	if err != nil || b.Links == nil {
		t.Fatalf("add without links: %+v, %v", b, err)
	}

	list, err := s.ListNotifications(task.ID)
	if err != nil || len(list) != 1 || list[0].ID != a.ID || *list[0].TaskID != task.ID || len(list[0].Links) != 2 {
		t.Fatalf("list: %+v, %v", list, err)
	}
	recent, err := s.RecentNotifications(now.Add(-30 * time.Second))
	if err != nil || len(recent) != 1 || recent[0].ID != b.ID || !recent[0].Failed || recent[0].TaskID != nil {
		t.Fatalf("recent: %+v, %v", recent, err)
	}

	if _, err := s.DeleteTask(task.ID); err != nil {
		t.Fatalf("delete a task with notifications: %v", err)
	}
	if _, err := s.ListNotifications(task.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("list of a deleted task: %v", err)
	}
	recent, err = s.RecentNotifications(now.Add(-time.Hour))
	if err != nil || len(recent) != 1 || recent[0].ID != b.ID {
		t.Fatalf("after delete: %+v, %v", recent, err)
	}
}
