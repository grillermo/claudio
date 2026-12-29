package api

import (
	"slices"
	"testing"

	"claudio/internal/model"
)

// A task read on the Mac must not look unread on the phone.
func TestTaskViewsMergeAcrossDevices(t *testing.T) {
	e := newReviewEnv(t)
	var ids []int64
	for range 3 {
		task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "p"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	events := e.events()
	mac := model.TaskViews{Viewed: ids[:1], Opened: ids[1:2], Baseline: 200}
	phone := model.TaskViews{Viewed: []int64{ids[1], ids[2], 999}, Baseline: 100}
	for _, v := range []model.TaskViews{mac, phone, {Viewed: ids[:1], Baseline: 300}} {
		if code := e.call(t, "POST", "/api/task-views", v, nil); code != 204 {
			t.Fatalf("post: %d", code)
		}
	}
	var got model.TaskViews
	if code := e.call(t, "GET", "/api/task-views", nil, &got); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if !slices.Equal(got.Viewed, ids) || !slices.Equal(got.Opened, ids[1:2]) || got.Baseline != 100 {
		t.Fatalf("%+v", got)
	}
	if evs := events(); len(evs) != 3 || evs[0].Type != "task_views.updated" || !slices.Equal(evs[0].TaskViews.Opened, ids[1:2]) {
		t.Fatalf("events: %+v", evs)
	}
	if _, err := e.st.DeleteTask(ids[0]); err != nil {
		t.Fatal(err)
	}
	if v, err := e.st.TaskViews(); err != nil || len(v.Viewed) != 2 {
		t.Fatalf("a deleted task keeps its mark: %+v, %v", v, err)
	}
}

// The other devices decode the event, and Swift cannot decode a null list.
func TestTaskViewsAreCleanedBeforePublishing(t *testing.T) {
	e := newReviewEnv(t)
	events := e.events()
	for _, body := range []map[string]any{{"opened": []int64{4}}, {"viewed": []int64{4}, "baseline": -5}} {
		if code := e.call(t, "POST", "/api/task-views", body, nil); code != 204 {
			t.Fatalf("post: %d", code)
		}
	}
	many := make([]int64, 2001)
	for _, v := range []model.TaskViews{{Viewed: many}, {Opened: many}} {
		if code := e.call(t, "POST", "/api/task-views", v, nil); code != 400 {
			t.Fatalf("too many ids: %d", code)
		}
	}
	if code := e.call(t, "POST", "/api/task-views", model.TaskViews{Viewed: many[:2000], Opened: many[:2000]}, nil); code != 204 {
		t.Fatalf("at the limit: %d", code)
	}
	evs := events()
	if len(evs) != 3 {
		t.Fatalf("events: %+v", evs)
	}
	for _, ev := range evs {
		if v := ev.TaskViews; v.Viewed == nil || v.Opened == nil || v.Baseline < 0 {
			t.Fatalf("%+v", v)
		}
	}
}

// viewed_before advances monotonically (MAX), persists across GET, and broadcasts on task_views.updated.
func TestTaskViewsViewedBeforeWatermark(t *testing.T) {
	e := newReviewEnv(t)
	task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	events := e.events()
	// First post has Baseline == 0 to verify ViewedBefore still persists when Baseline is omitted.
	posts := []model.TaskViews{
		{Viewed: []int64{task.ID}, ViewedBefore: 500},
		{ViewedBefore: 800},
		{ViewedBefore: 600}, // older than 800: must not overwrite
	}
	for _, v := range posts {
		if code := e.call(t, "POST", "/api/task-views", v, nil); code != 204 {
			t.Fatalf("post %+v: %d", v, code)
		}
	}
	var got model.TaskViews
	if code := e.call(t, "GET", "/api/task-views", nil, &got); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if !slices.Equal(got.Viewed, []int64{task.ID}) || got.ViewedBefore != 800 {
		t.Fatalf("got %+v, want viewed=[%d] viewed_before=800", got, task.ID)
	}
	evs := events()
	if len(evs) != 3 {
		t.Fatalf("events: %+v", evs)
	}
	wantWatermarks := []int64{500, 800, 600}
	for i, want := range wantWatermarks {
		if evs[i].Type != "task_views.updated" || evs[i].TaskViews == nil || evs[i].TaskViews.ViewedBefore != want {
			t.Fatalf("event %d: %+v, want viewed_before=%d", i, evs[i], want)
		}
	}
}

// Negative viewed_before is clamped to 0, and the 2000-ID cap still holds alongside viewed_before.
func TestTaskViewsViewedBeforeClampAndCap(t *testing.T) {
	e := newReviewEnv(t)
	events := e.events()
	if code := e.call(t, "POST", "/api/task-views", map[string]any{"viewed": []int64{4}, "viewed_before": -42}, nil); code != 204 {
		t.Fatalf("negative post: %d", code)
	}
	var got model.TaskViews
	if code := e.call(t, "GET", "/api/task-views", nil, &got); code != 200 {
		t.Fatalf("get after negative: %d", code)
	}
	if got.ViewedBefore != 0 {
		t.Fatalf("negative viewed_before stored as %d, want 0", got.ViewedBefore)
	}

	many := make([]int64, 2001)
	if code := e.call(t, "POST", "/api/task-views", model.TaskViews{Viewed: many[:2000], ViewedBefore: 1234}, nil); code != 204 {
		t.Fatalf("2000 viewed + viewed_before: %d", code)
	}
	if code := e.call(t, "POST", "/api/task-views", model.TaskViews{Viewed: many, ViewedBefore: 9999}, nil); code != 400 {
		t.Fatalf("2001 viewed + viewed_before: %d, want 400", code)
	}
	if code := e.call(t, "GET", "/api/task-views", nil, &got); code != 200 {
		t.Fatalf("get after cap: %d", code)
	}
	if got.ViewedBefore != 1234 {
		t.Fatalf("got viewed_before=%d, want 1234", got.ViewedBefore)
	}
	evs := events()
	if len(evs) != 2 || evs[0].TaskViews.ViewedBefore != 0 || evs[1].TaskViews.ViewedBefore != 1234 {
		t.Fatalf("events: %+v", evs)
	}
}
