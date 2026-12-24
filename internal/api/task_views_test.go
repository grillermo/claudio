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
