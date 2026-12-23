package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/model"
)

func bytesBody(s string) *strings.Reader { return strings.NewReader(s) }

func TestGetTransitionsListsHistoryOldestFirst(t *testing.T) {
	srv := newServer(t)
	task := newTask(t, srv.URL) // draft

	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), bytesBody(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("patch: %d", resp.StatusCode)
	}

	resp, err = http.Get(fmt.Sprintf("%s/api/tasks/%d/transitions", srv.URL, task.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got []model.TaskTransition
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != 200 {
		t.Fatalf("%d %v", resp.StatusCode, err)
	}
	if len(got) != 1 || got[0].Trigger != "approve" || got[0].FromStatus != "draft" || got[0].ToStatus != "queued" {
		t.Fatalf("%+v", got)
	}

	missing, err := http.Get(srv.URL + "/api/tasks/999/transitions")
	if err != nil {
		t.Fatal(err)
	}
	missing.Body.Close()
	if missing.StatusCode != 404 {
		t.Fatalf("missing task: %d", missing.StatusCode)
	}
}

func TestListTransitionsOfATaskWithoutHistoryIsAnEmptyList(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(fmt.Sprintf("%s/api/tasks/%d/transitions", srv.URL, task.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil || resp.StatusCode != 200 || string(raw) != "[]" {
		t.Fatalf("%d %s %v, want 200 []", resp.StatusCode, raw, err)
	}
}
