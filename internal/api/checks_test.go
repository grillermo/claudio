package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/model"
)

func getBody(t *testing.T, url string) (int, string) {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, strings.TrimSpace(string(b))
}

func TestPutAndGetTaskChecks(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	url := fmt.Sprintf("%s/api/tasks/%d/checks", srv.URL, task.ID)

	if code, body := getBody(t, url); code != 200 || body != "[]" {
		t.Fatalf("no checks yet: %d %s, want 200 []", code, body)
	}
	checks := []model.TaskCheck{
		{Kind: "typecheck", Command: "go vet ./...", Runs: 1, LastResult: "unknown", LastRunAt: apiT0},
		{Kind: "test", Command: "go test ./...", Runs: 3, LastResult: "passed", LastRunAt: apiT0},
	}
	resp := putJSON(t, url, model.PutChecksRequest{Checks: checks})
	var put []model.TaskCheck
	err := json.NewDecoder(resp.Body).Decode(&put)
	resp.Body.Close()
	if resp.StatusCode != 200 || err != nil || len(put) != 2 || put[0].Kind != "test" {
		t.Fatalf("put: %d %+v %v", resp.StatusCode, put, err)
	}
	// The exact JSON the app decodes.
	want := `[{"kind":"test","command":"go test ./...","runs":3,"last_result":"passed","last_run_at":"2026-12-20T10:00:00Z"},` +
		`{"kind":"typecheck","command":"go vet ./...","runs":1,"last_result":"unknown","last_run_at":"2026-12-20T10:00:00Z"}]`
	if code, body := getBody(t, url); code != 200 || body != want {
		t.Fatalf("get: %d\n%s\nwant\n%s", code, body, want)
	}
	resp = putJSON(t, url, map[string]any{"checks": []any{}})
	resp.Body.Close()
	if code, body := getBody(t, url); resp.StatusCode != 200 || code != 200 || body != "[]" {
		t.Fatalf("an empty list clears them: %d, %d %s", resp.StatusCode, code, body)
	}
}

func TestTaskChecksErrors(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	url := fmt.Sprintf("%s/api/tasks/%d/checks", srv.URL, task.ID)
	ok := model.TaskCheck{Kind: "test", Command: "go test", Runs: 1, LastResult: "passed", LastRunAt: apiT0}
	bad := ok
	bad.LastResult = "green"
	for name, c := range map[string]struct {
		url  string
		body any
		want int
	}{
		"unknown task": {srv.URL + "/api/tasks/9999/checks", model.PutChecksRequest{Checks: []model.TaskCheck{ok}}, 404},
		"bad result":   {url, model.PutChecksRequest{Checks: []model.TaskCheck{bad}}, 422},
		"no checks":    {url, map[string]any{}, 422},
	} {
		resp := putJSON(t, c.url, c.body)
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", name, resp.StatusCode, c.want)
		}
	}
	for id, want := range map[string]int{"x": 400, "9999": 404} {
		if code, _ := getBody(t, srv.URL+"/api/tasks/"+id+"/checks"); code != want {
			t.Errorf("GET checks of task %s: %d, want %d", id, code, want)
		}
	}
}
