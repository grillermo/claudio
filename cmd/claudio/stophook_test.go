package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"claudio/internal/model"
)

// stopHookFixture points stdout and the state dir at scratch locations for one test.
func stopHookFixture(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	stdout = &out
	t.Cleanup(func() { stdout = nil })
	dir := t.TempDir()
	stopHookStateDir = func() string { return dir }
	t.Cleanup(func() { stopHookStateDir = defaultStopHookStateDir })
	return &out
}

func taskStatusServer(t *testing.T, status string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tasks/5" {
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(model.Task{ID: 5, Status: status})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestStopHookAllowsWhenTaskIDUnset(t *testing.T) {
	out := stopHookFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected request to server: %s", r.URL.Path)
	}))
	defer srv.Close()
	stdin = strings.NewReader(`{}`)

	if err := run(srv.URL, srv.Client(), []string{"stop-hook"}, ""); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if out.String() != "" {
		t.Fatalf("expected no output (allow), got %q", out.String())
	}
}

func TestStopHookBlocksWhileTaskRunning(t *testing.T) {
	out := stopHookFixture(t)
	srv := taskStatusServer(t, model.TaskStatusRunning)
	stdin = strings.NewReader(`{"session_id":"abc"}`)

	if err := run(srv.URL, srv.Client(), []string{"stop-hook"}, "5"); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	var decision struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(out.Bytes(), &decision); err != nil {
		t.Fatalf("expected JSON block decision, got %q: %v", out.String(), err)
	}
	if decision.Decision != "block" {
		t.Fatalf("decision = %q, want block", decision.Decision)
	}
	if !strings.Contains(decision.Reason, "ask_question") || !strings.Contains(decision.Reason, "complete_task") {
		t.Fatalf("reason should mention ask_question and complete_task, got %q", decision.Reason)
	}
}

func TestStopHookAllowsWhenTaskNoLongerRunning(t *testing.T) {
	for _, status := range []string{model.TaskStatusDone, model.TaskStatusCompleting, model.TaskStatusCancelled, model.TaskStatusNeedsReview} {
		t.Run(status, func(t *testing.T) {
			out := stopHookFixture(t)
			srv := taskStatusServer(t, status)
			stdin = strings.NewReader(`{"session_id":"abc"}`)

			if err := run(srv.URL, srv.Client(), []string{"stop-hook"}, "5"); err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if out.String() != "" {
				t.Fatalf("expected no output (allow) for status %s, got %q", status, out.String())
			}
		})
	}
}

func TestStopHookAllowsWhenBackgroundTasksPending(t *testing.T) {
	out := stopHookFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected request to server: %s", r.URL.Path)
	}))
	defer srv.Close()
	stdin = strings.NewReader(`{"session_id":"abc","background_tasks":[{"id":"1","type":"shell","status":"running"}]}`)

	if err := run(srv.URL, srv.Client(), []string{"stop-hook"}, "5"); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if out.String() != "" {
		t.Fatalf("expected no output (allow), got %q", out.String())
	}
}

func TestStopHookAllowsWhenSessionCronsPending(t *testing.T) {
	out := stopHookFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected request to server: %s", r.URL.Path)
	}))
	defer srv.Close()
	stdin = strings.NewReader(`{"session_id":"abc","session_crons":[{"id":"1","schedule":"0 9 * * 1-5"}]}`)

	if err := run(srv.URL, srv.Client(), []string{"stop-hook"}, "5"); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if out.String() != "" {
		t.Fatalf("expected no output (allow), got %q", out.String())
	}
}

func TestStopHookAllowsWhenServerUnreachable(t *testing.T) {
	out := stopHookFixture(t)
	stdin = strings.NewReader(`{"session_id":"abc"}`)

	if err := run("http://127.0.0.1:1", &http.Client{}, []string{"stop-hook"}, "5"); err != nil {
		t.Fatalf("expected no error (fail open), got %v", err)
	}
	if out.String() != "" {
		t.Fatalf("expected no output (allow), got %q", out.String())
	}
}

func TestStopHookAllowsOnMalformedStdin(t *testing.T) {
	out := stopHookFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected request to server: %s", r.URL.Path)
	}))
	defer srv.Close()
	stdin = strings.NewReader(`not json`)

	if err := run(srv.URL, srv.Client(), []string{"stop-hook"}, "5"); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if out.String() != "" {
		t.Fatalf("expected no output (allow), got %q", out.String())
	}
}

func TestStopHookStopsBlockingAfterBoundedAttempts(t *testing.T) {
	out := stopHookFixture(t)
	srv := taskStatusServer(t, model.TaskStatusRunning)

	blocks := 0
	for range stopHookMaxBlocks + 2 {
		out.Reset()
		stdin = strings.NewReader(`{"session_id":"same-session"}`)
		if err := run(srv.URL, srv.Client(), []string{"stop-hook"}, "5"); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if out.String() != "" {
			blocks++
		}
	}
	if blocks != stopHookMaxBlocks {
		t.Fatalf("expected exactly %d blocks out of %d attempts, got %d", stopHookMaxBlocks, stopHookMaxBlocks+2, blocks)
	}
}
