package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/store"
)

func newTask(t *testing.T, srv string) model.Task {
	t.Helper()
	resp := post(t, srv+"/api/tasks", model.CreateTaskRequest{App: "claudio", Prompt: "x"})
	defer resp.Body.Close()
	var task model.Task
	if err := json.NewDecoder(resp.Body).Decode(&task); err != nil || resp.StatusCode != 200 {
		t.Fatalf("create: %d %v", resp.StatusCode, err)
	}
	return task
}

func TestRefusedTransitionsAnswer409OnTheLegacyRoutes(t *testing.T) {
	srv := newServer(t)
	task := newTask(t, srv.URL) // a draft

	resp := post(t, fmt.Sprintf("%s/api/tasks/%d/complete", srv.URL, task.ID), model.CompleteRequest{Summary: "x"})
	resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("/complete on a draft: %d", resp.StatusCode)
	}
	resp = post(t, fmt.Sprintf("%s/api/tasks/%d/merged", srv.URL, task.ID), model.MergedRequest{OK: true})
	resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("/merged on a draft: %d", resp.StatusCode)
	}

	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), strings.NewReader(`{"status":"needs_review"}`))
	req.Header.Set("Content-Type", "application/json")
	patch, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	patch.Body.Close()
	if patch.StatusCode != 409 {
		t.Fatalf("PATCH needs_review: %d", patch.StatusCode)
	}
}

func TestTransitionErrCodeMapsTheFireErrors(t *testing.T) {
	cases := []struct {
		err  error
		code int
	}{
		{&store.RefusedError{Trigger: lifecycle.Complete, Status: "draft"}, 409},
		{&store.RefusedError{Trigger: lifecycle.Complete, Status: "draft", Conflict: true}, 409},
		{fmt.Errorf("wrapped: %w", store.ErrConflict), 409},
		{fmt.Errorf("%w: %q", store.ErrUnknownTrigger, "fly"), 400},
		{store.ErrNotFound, 0},
		{errors.New("disk on fire"), 0},
	}
	for _, c := range cases {
		if got := transitionErrCode(c.err); got != c.code {
			t.Errorf("%v: %d, want %d", c.err, got, c.code)
		}
	}
}
