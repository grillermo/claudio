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
