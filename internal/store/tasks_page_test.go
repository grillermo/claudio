package store

import (
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// doneTask creates a task and marks it done at the given time.
func doneTask(t *testing.T, s *Store, now *time.Time, at time.Time, title string) model.Task {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: title, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	*now = at
	// PATCH done only resolves a task that needs review: draft -> done is refused.
	setStatus(t, s, task.ID, model.TaskStatusNeedsReview)
	done := model.TaskStatusDone
	task, err = s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &done})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func ids(ts []model.Task) []int64 {
	out := make([]int64, len(ts))
	for i, t := range ts {
		out[i] = t.ID
	}
	return out
}

func TestListDoneTasksPageWalksNewestFirstWithTieBreak(t *testing.T) {
	s, now := newStore(t)
	base := *now
	a := doneTask(t, s, now, base.Add(1*time.Hour), "a")
	b := doneTask(t, s, now, base.Add(3*time.Hour), "b")
	c := doneTask(t, s, now, base.Add(2*time.Hour), "c")
	d := doneTask(t, s, now, base.Add(2*time.Hour), "d") // same completed_at as c: id breaks the tie
	// Not done: never listed.
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "draft", Prompt: "go"}); err != nil {
		t.Fatal(err)
	}

	want := []int64{b.ID, d.ID, c.ID, a.ID}
	var got []int64
	var before *model.TaskCursor
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		page, err := s.ListDoneTasksPage(3, before)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ids(page.Tasks)...)
		if !page.HasMore {
			if page.NextCursor != "" {
				t.Fatalf("last page has a cursor %q", page.NextCursor)
			}
			break
		}
		c, err := model.ParseTaskCursor(page.NextCursor)
		if err != nil {
			t.Fatal(err)
		}
		before = &c
	}
	if len(got) != len(want) {
		t.Fatalf("want %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("want %v, got %v", want, got)
		}
	}
}

func TestListDoneTasksPageExactFitHasNoMore(t *testing.T) {
	s, now := newStore(t)
	doneTask(t, s, now, now.Add(time.Minute), "a")
	doneTask(t, s, now, now.Add(time.Minute), "b")
	page, err := s.ListDoneTasksPage(2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Tasks) != 2 || page.HasMore || page.NextCursor != "" {
		t.Fatalf("want 2 tasks and no more, got %+v", page)
	}
	empty, err := s.ListDoneTasksPage(2, &model.TaskCursor{CompletedAt: 0, ID: 0})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Tasks == nil || len(empty.Tasks) != 0 || empty.HasMore {
		t.Fatalf("want an empty non-nil page, got %+v", empty)
	}
	if _, err := s.ListDoneTasksPage(0, nil); err == nil {
		t.Fatal("want an error for limit 0")
	}
}

func TestListDoneTasksPageUsesTheDoneIndex(t *testing.T) {
	s, _ := newStore(t)
	rows, err := s.db.Query(`EXPLAIN QUERY PLAN SELECT t.id FROM tasks t WHERE t.status='done'
		AND (COALESCE(t.completed_at, 0), t.id) < (?, ?)
		ORDER BY COALESCE(t.completed_at, 0) DESC, t.id DESC LIMIT ?`, 1, 1, 21)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	joined := strings.Join(plan, "\n")
	if !strings.Contains(joined, "tasks_done_completed") || strings.Contains(joined, "TEMP B-TREE") {
		t.Fatalf("want the done index and no sort, got plan:\n%s", joined)
	}
}

func TestTaskCursorRoundTrip(t *testing.T) {
	c := model.TaskCursor{CompletedAt: 1766232000000, ID: 42}
	got, err := model.ParseTaskCursor(c.String())
	if err != nil || got != c {
		t.Fatalf("want %+v, got %+v (%v)", c, got, err)
	}
	for _, bad := range []string{"", "12", "x:1", "1:y"} {
		if _, err := model.ParseTaskCursor(bad); err == nil {
			t.Fatalf("want an error for %q", bad)
		}
	}
}
