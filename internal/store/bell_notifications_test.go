package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestBellNotificationsAddAndPageNewestFirstWithTieBreak(t *testing.T) {
	s, now := newStore(t)
	base := *now

	add := func(at time.Time, title string) model.BellNotification {
		t.Helper()
		*now = at
		got, unread, err := s.AddBellNotification(model.BellNotification{
			Title:    title,
			Subtitle: "claudio",
			App:      "claudio",
			Body:     "body " + title,
			Event:    model.EventAgent,
		})
		if err != nil {
			t.Fatal(err)
		}
		if got.ID == 0 || got.ReadAt != nil || unread == 0 {
			t.Fatalf("add %s: %+v unread=%d", title, got, unread)
		}
		return got
	}

	a := add(base.Add(1*time.Hour), "a")
	b := add(base.Add(3*time.Hour), "b")
	c := add(base.Add(2*time.Hour), "c")
	d := add(base.Add(2*time.Hour), "d") // same created_at as c: id breaks the tie

	want := []int64{b.ID, d.ID, c.ID, a.ID}
	var got []int64
	var before *model.BellNotificationCursor
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		page, err := s.ListBellNotificationsPage(2, before)
		if err != nil {
			t.Fatal(err)
		}
		if page.UnreadCount != 4 {
			t.Fatalf("page %d unread_count = %d, want 4", pages, page.UnreadCount)
		}
		for _, n := range page.Notifications {
			got = append(got, n.ID)
		}
		if !page.HasMore {
			if page.NextCursor != "" {
				t.Fatalf("last page has cursor %q", page.NextCursor)
			}
			break
		}
		cur, err := model.ParseBellNotificationCursor(page.NextCursor)
		if err != nil {
			t.Fatal(err)
		}
		before = &cur
	}
	if len(got) != len(want) {
		t.Fatalf("want %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("want %v, got %v", want, got)
		}
	}

	// Empty page returns a non-nil slice.
	empty, err := s.ListBellNotificationsPage(10, &model.BellNotificationCursor{CreatedAt: 0, ID: 0})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Notifications == nil || len(empty.Notifications) != 0 || empty.HasMore || empty.UnreadCount != 4 {
		t.Fatalf("empty page: %+v", empty)
	}
}

func TestBellNotificationsMarkReadAndMarkAllRead(t *testing.T) {
	s, now := newStore(t)
	base := *now
	a, _, err := s.AddBellNotification(model.BellNotification{Title: "a", Body: "ba"})
	if err != nil {
		t.Fatal(err)
	}
	*now = base.Add(time.Minute)
	b, _, err := s.AddBellNotification(model.BellNotification{Title: "b", Body: "bb"})
	if err != nil {
		t.Fatal(err)
	}
	*now = base.Add(2 * time.Minute)
	c, _, err := s.AddBellNotification(model.BellNotification{Title: "c", Body: "bc"})
	if err != nil {
		t.Fatal(err)
	}

	readTime := base.Add(5 * time.Minute)
	*now = readTime
	got, changed, unread, err := s.MarkBellNotificationRead(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || unread != 2 || got.ReadAt == nil || got.ReadAt.UnixMilli() != readTime.UnixMilli() {
		t.Fatalf("first read: %+v changed=%v unread=%d", got, changed, unread)
	}

	// Second read is idempotent and preserves original read_at.
	*now = base.Add(10 * time.Minute)
	got2, changed, unread, err := s.MarkBellNotificationRead(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if changed || unread != 2 || got2.ReadAt == nil || got2.ReadAt.UnixMilli() != readTime.UnixMilli() {
		t.Fatalf("second read: %+v changed=%v unread=%d", got2, changed, unread)
	}

	// Unknown id -> ErrNotFound.
	if _, _, _, err := s.MarkBellNotificationRead(99999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing id: %v", err)
	}

	// Mark all read updates b and c only.
	allTime := base.Add(15 * time.Minute)
	*now = allTime
	updated, unread, err := s.MarkAllBellNotificationsRead()
	if err != nil {
		t.Fatal(err)
	}
	if updated != 2 || unread != 0 {
		t.Fatalf("mark all: updated=%d unread=%d", updated, unread)
	}
	// Mark all read again -> 0 updated.
	updated, unread, err = s.MarkAllBellNotificationsRead()
	if err != nil {
		t.Fatal(err)
	}
	if updated != 0 || unread != 0 {
		t.Fatalf("mark all again: updated=%d unread=%d", updated, unread)
	}
	page, err := s.ListBellNotificationsPage(10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if page.UnreadCount != 0 || len(page.Notifications) != 3 {
		t.Fatalf("after mark all: %+v", page)
	}
	byID := map[int64]model.BellNotification{}
	for _, n := range page.Notifications {
		byID[n.ID] = n
	}
	if byID[a.ID].ReadAt.UnixMilli() != readTime.UnixMilli() {
		t.Fatalf("a read_at changed: %v", byID[a.ID].ReadAt)
	}
	if byID[b.ID].ReadAt.UnixMilli() != allTime.UnixMilli() || byID[c.ID].ReadAt.UnixMilli() != allTime.UnixMilli() {
		t.Fatalf("b/c read_at: %v, %v", byID[b.ID].ReadAt, byID[c.ID].ReadAt)
	}
}

func TestBellNotificationsSurviveTaskQuestionDeleteAndReviewPrune(t *testing.T) {
	s, now := newStore(t)
	proj, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "P"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T", Prompt: "go", ProjectID: &proj.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, created, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		Attention: "buzz",
		Questions: []model.QuestionInput{{Header: "H", Question: "Q?"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	q := created[0]
	rev, _, err := s.CreateReview(model.CreateReviewRequest{App: "claudio", Title: "Spec", Content: "# Hi\n\nBody."})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.AddBellNotification(model.BellNotification{
		Title: "Task failed", App: "claudio", Body: "boom", TaskID: &task.ID, ProjectID: &proj.ID, Event: model.TaskEventMergeFailed,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddBellNotification(model.BellNotification{
		Title: q.Header, App: "claudio", Body: q.Question, QuestionID: &q.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddBellNotification(model.BellNotification{
		Title: "Review: Spec", App: "claudio", Body: "read it", ReviewID: &rev.ID, Event: model.ReviewEventCreated,
	}); err != nil {
		t.Fatal(err)
	}

	// Delete task, answer & delete question, decide & prune review.
	if _, _, err := s.DeleteTaskEffects(task.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Answer(q.ID, model.Answer{Text: "ok", Source: "app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteQuestion(q.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideReview(rev.ID, model.ReviewDecision{Decision: model.ReviewDecisionApproved, Source: "ios"}, nil); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(model.ReviewRetention + time.Hour)
	if pruned, err := s.PruneReviews(); err != nil || pruned != 1 {
		t.Fatalf("prune reviews: pruned=%d err=%v", pruned, err)
	}

	page, err := s.ListBellNotificationsPage(10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Notifications) != 3 || page.UnreadCount != 3 {
		t.Fatalf("surviving notifications: %+v", page)
	}
}

func TestBellNotificationsBackfillsExistingAgentNotificationsAsRead(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "backfill.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return base }

	proj, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Proj"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T", Prompt: "go", ProjectID: &proj.ID})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an older DB before bell_notifications existed.
	if _, err := s.db.Exec(`DROP TABLE bell_notifications`); err != nil {
		t.Fatal(err)
	}
	addOld := func(at time.Time, n model.Notification) {
		t.Helper()
		s.Now = func() time.Time { return at }
		if _, err := s.AddNotification(n); err != nil {
			t.Fatal(err)
		}
	}
	t1 := base.Add(time.Minute)
	addOld(t1, model.Notification{
		TaskID: &task.ID, App: "claudio", Machine: "pc", Title: "Build done", Body: "Installed 1.0",
		Links: []model.NotificationLink{{URL: "https://x/install", Label: "Install"}, {URL: "https://x/log"}},
		Status: model.NotificationSent,
	})
	t2 := base.Add(2 * time.Minute)
	addOld(t2, model.Notification{
		App: "vvterm", Machine: "mac", Title: "Build failed", Body: "xcode error",
		Failed: true, Status: model.NotificationUndelivered,
	})
	// Attached and review_link must NOT be backfilled.
	addOld(base.Add(3*time.Minute), model.Notification{
		TaskID: &task.ID, App: "claudio", Title: "Attached", Body: "held", Status: model.NotificationAttached,
	})
	addOld(base.Add(4*time.Minute), model.Notification{
		App: "claudio", Title: "Review", Body: "see /r/1", Status: model.NotificationReviewLink,
	})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-open: triggers migration and backfill.
	s, err = Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.ListBellNotificationsPage(10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if page.UnreadCount != 0 || len(page.Notifications) != 2 {
		t.Fatalf("after backfill: unread=%d len=%d (%+v)", page.UnreadCount, len(page.Notifications), page.Notifications)
	}
	// Newest first: t2 then t1.
	n0, n1 := page.Notifications[0], page.Notifications[1]
	if n0.Title != "Build failed" || n0.Subtitle != "vvterm · failed" || n0.App != "vvterm" || n0.Body != "xcode error" ||
		n0.Event != model.EventAgent || n0.URL != "" || n0.TaskID != nil || n0.ReadAt == nil || n0.CreatedAt.UnixMilli() != t2.UnixMilli() {
		t.Fatalf("backfilled n0: %+v", n0)
	}
	if n1.Title != "Build done" || n1.Subtitle != "claudio" || n1.App != "claudio" || n1.Body != "Installed 1.0" ||
		n1.Event != model.EventAgent || n1.URL != "https://x/install" ||
		n1.TaskID == nil || *n1.TaskID != task.ID || n1.ProjectID == nil || *n1.ProjectID != proj.ID ||
		n1.ReadAt == nil || n1.CreatedAt.UnixMilli() != t1.UnixMilli() {
		t.Fatalf("backfilled n1: %+v", n1)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-open a second time: backfill must be idempotent.
	s, err = Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	page2, err := s.ListBellNotificationsPage(10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Notifications) != 2 || page2.UnreadCount != 0 {
		t.Fatalf("after second open: %+v", page2)
	}
}
