package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// A merge_failed on a merge conflict publishes the task.updated of the original, then the
// task.created of its queued fix task.
func TestMergeConflictPublishesFixTaskCreated(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	task, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("%s/api/tasks/%d/transitions/", srv.URL, task.ID)
	for _, step := range []struct {
		trigger string
		body    model.TransitionRequest
	}{
		{"approve", model.TransitionRequest{}},
		{"claim", model.TransitionRequest{Actor: "runner", RunnerMachine: "pc", TmuxSession: "s", Branch: "claudio/task-1", WorktreePath: "/w"}},
		{"complete", model.TransitionRequest{Actor: "agent", Summary: "done"}},
	} {
		resp := post(t, base+step.trigger, step.body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d", step.trigger, resp.StatusCode)
		}
	}
	ch, cancel := h.Subscribe()
	defer cancel()
	resp := post(t, base+"merge_failed", model.TransitionRequest{Actor: "runner",
		Error: "merge conflict merging claudio/task-1 into main: CONFLICT (content): Merge conflict in a.go"})
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("merge_failed: %d", resp.StatusCode)
	}
	var got []model.Event
	timeout := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case e := <-ch:
			got = append(got, e)
		case <-timeout:
			t.Fatalf("events %+v", got)
		}
	}
	if got[0].Type != "task.updated" || got[0].Task.ID != task.ID || got[0].Task.Status != model.TaskStatusNeedsReview {
		t.Fatalf("first %+v", got[0])
	}
	fix := got[1].Task
	if got[1].Type != "task.created" || fix == nil || fix.Status != model.TaskStatusQueued ||
		fix.Title != fmt.Sprintf("Fix merge conflict blocking task #%d", task.ID) ||
		!strings.Contains(fix.Prompt, fmt.Sprintf("claudio done %d", task.ID)) {
		t.Fatalf("second %+v", got[1])
	}
}
