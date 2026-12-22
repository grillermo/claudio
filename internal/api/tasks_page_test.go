package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"claudio/internal/model"
)

func markDone(t *testing.T, base string, title string) model.Task {
	t.Helper()
	r := post(t, base+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: title, Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()
	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", base, task.ID), strings.NewReader(`{"status":"done"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&task)
	resp.Body.Close()
	return task
}

func TestListDoneTasksPagesEndpoint(t *testing.T) {
	srv := newServer(t)
	var made []model.Task
	for i := range 5 {
		made = append(made, markDone(t, srv.URL, fmt.Sprintf("T%d", i)))
	}
	post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "draft", Prompt: "go"}).Body.Close()

	var got []int64
	before := ""
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		u := srv.URL + "/api/tasks?status=done&limit=2"
		if before != "" {
			u += "&before=" + url.QueryEscape(before)
		}
		resp, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("want 200, got %d", resp.StatusCode)
		}
		var page model.TaskPage
		json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		for _, task := range page.Tasks {
			got = append(got, task.ID)
		}
		if !page.HasMore {
			break
		}
		before = page.NextCursor
	}
	// Completed in creation order (same ms or later), so newest first is id descending.
	if len(got) != len(made) {
		t.Fatalf("want %d done tasks, got %v", len(made), got)
	}
	for i, id := range got {
		if id != made[len(made)-1-i].ID {
			t.Fatalf("want newest first, got %v", got)
		}
	}
}

func TestListTasksWithoutPagingIsStillAPlainList(t *testing.T) {
	srv := newServer(t)
	markDone(t, srv.URL, "T1")
	post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "draft", Prompt: "go"}).Body.Close()
	for _, u := range []string{"/api/tasks", "/api/tasks?status=done"} {
		resp, err := http.Get(srv.URL + u)
		if err != nil {
			t.Fatal(err)
		}
		var list []model.Task
		if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
			t.Fatalf("%s: want a JSON array: %v", u, err)
		}
		resp.Body.Close()
		if len(list) == 0 {
			t.Fatalf("%s: want tasks, got none", u)
		}
	}
}

func TestListDoneTasksPageRejectsBadParameters(t *testing.T) {
	srv := newServer(t)
	for _, q := range []string{
		"status=done&limit=x",
		"status=done&limit=0",
		"status=done&limit=2&before=nope",
		"status=running&limit=2",
		"limit=2",
		"status=done&limit=2&runner_machine=pc",
	} {
		resp, err := http.Get(srv.URL + "/api/tasks?" + q)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Fatalf("%s: want 400, got %d", q, resp.StatusCode)
		}
	}
}
