package api

import (
	"reflect"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestCreateTaskWithImages(t *testing.T) {
	e := newReviewEnv(t)
	b, a := e.upload(t, 4), e.upload(t, 3)
	events, stop := e.hub.Subscribe()
	defer stop()
	var task, got map[string]any
	body := map[string]any{"app": "claudio", "prompt": "like this", "images": []string{b, a}}
	if code := e.call(t, "POST", "/api/tasks", body, &task); code != 200 {
		t.Fatalf("create: %d %v", code, task)
	}
	want := []any{
		map[string]any{"sha256": b, "mime": "image/png", "width": 4.0, "height": 2.0, "url": "/api/review-images/" + b},
		map[string]any{"sha256": a, "mime": "image/png", "width": 3.0, "height": 2.0, "url": "/api/review-images/" + a},
	}
	if !reflect.DeepEqual(task["images"], want) {
		t.Fatalf("created: %v", task["images"])
	}
	if code := e.call(t, "GET", "/api/tasks/1", nil, &got); code != 200 || !reflect.DeepEqual(got["images"], want) {
		t.Fatalf("read: %d %v", code, got["images"])
	}
	if ev := <-events; ev.Type != "task.created" || len(ev.Task.Images) != 2 || ev.Task.Images[0].URL == "" {
		t.Fatalf("event: %+v", ev)
	}
	var graph model.AppGraph
	if code := e.call(t, "GET", "/api/apps/claudio/graph", nil, &graph); code != 200 || len(graph.Nodes) != 1 || len(graph.Nodes[0].Task.Images) != 2 {
		t.Fatalf("graph: %d %+v", code, graph)
	}

	var plain, refused map[string]any
	if code := e.call(t, "POST", "/api/tasks", map[string]any{"app": "claudio", "prompt": "p"}, &plain); code != 200 {
		t.Fatalf("plain: %d", code)
	}
	if _, ok := plain["images"]; ok {
		t.Fatalf("a task without images must omit the field: %v", plain)
	}
	body["images"] = []string{strings.Repeat("0", 64)}
	if code := e.call(t, "POST", "/api/tasks", body, &refused); code != 422 || !strings.Contains(refused["error"].(string), "PUT /api/review-images/{sha256} first") {
		t.Fatalf("unknown image: %d %v", code, refused)
	}
}
