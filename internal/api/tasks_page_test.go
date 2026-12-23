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
	// PATCH done only resolves a task that needs review: approve it, fail its launch, resolve it.
	do := func(method, path, body string) {
		t.Helper()
		req, _ := http.NewRequest(method, fmt.Sprintf("%s/api/tasks/%d%s", base, task.ID, path), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s %s: %d", method, path, resp.StatusCode)
		}
		json.NewDecoder(resp.Body).Decode(&task)
	}
	do("PATCH", "", `{"status":"queued"}`)
	do("POST", "/merged", `{"ok":false,"error":"test"}`)
	do("PATCH", "", `{"status":"done"}`)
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
		"status=done&q=a&before=nope",
		"status=done&q=a&before=" + url.QueryEscape("1:2"), // a done-list cursor with q
		"status=done&limit=x&q=a",
		"q=a",
		"status=running&q=a",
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

func searchPage(t *testing.T, base, rawQuery string) model.TaskPage {
	t.Helper()
	resp, err := http.Get(base + "/api/tasks?" + rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("%s: want 200, got %d", rawQuery, resp.StatusCode)
	}
	var page model.TaskPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestSearchDoneTasksEndpoint(t *testing.T) {
	srv := newServer(t)
	markDone(t, srv.URL, "Search box")
	markDone(t, srv.URL, "Unrelated")
	typo := markDone(t, srv.URL, "Seach results")
	exact := markDone(t, srv.URL, "Search on pull down")
	post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "Search draft", Prompt: "go"}).Body.Close()

	// Without limit: the default page size, ranked, done tasks only.
	page := searchPage(t, srv.URL, "status=done&q=search")
	if len(page.Tasks) != 3 || page.HasMore || page.Tasks[0].ID != exact.ID || page.Tasks[2].ID != typo.ID {
		t.Fatalf("want 3 ranked matches with the typo last, got %+v", page)
	}

	// With limit: pages through a cursor with no repeats.
	var got []int64
	before := ""
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		q := "status=done&limit=1&q=" + url.QueryEscape("serch")
		if before != "" {
			q += "&before=" + url.QueryEscape(before)
		}
		page := searchPage(t, srv.URL, q)
		for _, task := range page.Tasks {
			got = append(got, task.ID)
		}
		if !page.HasMore {
			break
		}
		before = page.NextCursor
	}
	if len(got) != 3 || got[0] == got[1] || got[1] == got[2] || got[0] == got[2] {
		t.Fatalf("want 3 distinct matches over 3 pages, got %v", got)
	}

	// An id query puts that task first.
	page = searchPage(t, srv.URL, "status=done&q="+url.QueryEscape(fmt.Sprintf("#%d", typo.ID)))
	if len(page.Tasks) == 0 || page.Tasks[0].ID != typo.ID {
		t.Fatalf("want task %d first, got %+v", typo.ID, page.Tasks)
	}
}

func TestBlankSearchIsTheUsualList(t *testing.T) {
	srv := newServer(t)
	markDone(t, srv.URL, "T1")
	// A blank q with limit pages newest first with a done-list cursor, as without q.
	page := searchPage(t, srv.URL, "status=done&limit=5&q=%20")
	if len(page.Tasks) != 1 {
		t.Fatalf("want the done list, got %+v", page)
	}
	// A blank q alone is still the plain list.
	resp, err := http.Get(srv.URL + "/api/tasks?status=done&q=")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var list []model.Task
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil || len(list) != 1 {
		t.Fatalf("want a JSON array of 1, got %v (%v)", list, err)
	}
}

// A search with status=active ranks unfinished tasks; status=all ranks both.
func TestSearchActiveAndAllTasksEndpoint(t *testing.T) {
	srv := newServer(t)
	done := markDone(t, srv.URL, "Search box")
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "Search draft", Prompt: "go"})
	var draft model.Task
	json.NewDecoder(r.Body).Decode(&draft)
	r.Body.Close()

	page := searchPage(t, srv.URL, "status=active&q=search")
	if len(page.Tasks) != 1 || page.Tasks[0].ID != draft.ID {
		t.Fatalf("active: want only the draft, got %+v", page.Tasks)
	}
	page = searchPage(t, srv.URL, "status=all&limit=5&q=search")
	if len(page.Tasks) != 2 || page.Tasks[0].ID != done.ID || page.Tasks[1].ID != draft.ID {
		t.Fatalf("all: want done then draft, got %+v", page.Tasks)
	}
}

func TestGetTaskEndpoint(t *testing.T) {
	srv := newServer(t)
	done := markDone(t, srv.URL, "One")
	resp, err := http.Get(fmt.Sprintf("%s/api/tasks/%d", srv.URL, done.ID))
	if err != nil {
		t.Fatal(err)
	}
	var got model.Task
	json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if resp.StatusCode != 200 || got.ID != done.ID || got.Status != model.TaskStatusDone {
		t.Fatalf("want task %d, got %d %+v", done.ID, resp.StatusCode, got)
	}
	for path, code := range map[string]int{"/api/tasks/999": 404, "/api/tasks/x": 400} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != code {
			t.Fatalf("%s: want %d, got %d", path, code, resp.StatusCode)
		}
	}
}
