package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestPutTaskPriority(t *testing.T) {
	srv := newServer(t)
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()
	put := func(id int64, body string) (int, model.Task) {
		t.Helper()
		req, _ := http.NewRequest("PUT", fmt.Sprintf("%s/api/tasks/%d/priority", srv.URL, id), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got model.Task
		json.NewDecoder(resp.Body).Decode(&got)
		return resp.StatusCode, got
	}
	if code, got := put(task.ID, `{"priority":7}`); code != 200 || got.Priority != 7 {
		t.Fatalf("set: %d %+v", code, got)
	}
	if code, _ := put(task.ID, `{}`); code != 422 {
		t.Fatalf("missing priority: %d", code)
	}
	if code, _ := put(task.ID+100, `{"priority":7}`); code != 404 {
		t.Fatalf("unknown task: %d", code)
	}
}

func TestPutTaskOrder(t *testing.T) {
	srv := newServer(t)
	var ids []int64
	for _, title := range []string{"T1", "T2", "T3"} {
		r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: title, Prompt: "go"})
		var task model.Task
		json.NewDecoder(r.Body).Decode(&task)
		r.Body.Close()
		r = post(t, fmt.Sprintf("%s/api/tasks/%d/transitions/approve", srv.URL, task.ID), model.TransitionRequest{})
		json.NewDecoder(r.Body).Decode(&task)
		r.Body.Close()
		if task.Status != model.TaskStatusQueued {
			t.Fatalf("not queued: %+v", task)
		}
		ids = append(ids, task.ID)
	}
	put := func(body string) (int, []model.Task) {
		t.Helper()
		req, _ := http.NewRequest("PUT", srv.URL+"/api/tasks/order", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got []model.Task
		json.NewDecoder(resp.Body).Decode(&got)
		return resp.StatusCode, got
	}
	code, got := put(fmt.Sprintf(`{"task_ids":[%d,%d,%d]}`, ids[2], ids[0], ids[1]))
	if code != 200 || len(got) != 3 || got[0].ID != ids[2] || got[0].Priority != 1 || got[1].ID != ids[0] || got[1].Priority != 0 {
		t.Fatalf("order: %d %+v", code, got)
	}
	if code, _ := put(`{"task_ids":[]}`); code != 422 {
		t.Fatalf("empty: %d", code)
	}
	if code, _ := put(fmt.Sprintf(`{"task_ids":[%d,%d]}`, ids[0], ids[0])); code != 422 {
		t.Fatalf("listed twice: %d", code)
	}
	// Nothing listed is queued any more: an empty list, not null.
	if code, got := put(`{"task_ids":[9999]}`); code != 200 || got == nil || len(got) != 0 {
		t.Fatalf("unknown: %d %+v", code, got)
	}
}
