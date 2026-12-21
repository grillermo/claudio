package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestCLIDoneAndAdd(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody = nil
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(model.Task{ID: 7, App: "claudio", Title: "T", Status: "completing"})
	}))
	defer srv.Close()

	if err := run(srv.URL, srv.Client(), []string{"add", "--title", "My task", "claudio", "do", "thing"}, ""); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/tasks" || gotBody["app"] != "claudio" || gotBody["project"] != "claudio" || gotBody["title"] != "My task" || gotBody["prompt"] != "do thing" {
		t.Fatalf("unexpected add request: %s %+v", gotPath, gotBody)
	}

	if err := run(srv.URL, srv.Client(), []string{"done", "--summary", "merged ok"}, "7"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/tasks/7/complete" || gotBody["summary"] != "merged ok" {
		t.Fatalf("unexpected done request: %s %+v", gotPath, gotBody)
	}
}

func TestCLIDoneExplicitIDOverridesEnv(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_ = json.NewEncoder(w).Encode(model.Task{ID: 42, App: "claudio", Title: "Explicit", Status: "completing"})
	}))
	defer srv.Close()

	if err := run(srv.URL, srv.Client(), []string{"done", "--summary", "done explicitly", "42"}, "7"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/tasks/42/complete" || gotBody["summary"] != "done explicitly" {
		t.Fatalf("expected explicit task id 42 to override env 7: got %s %+v", gotPath, gotBody)
	}
}

func TestCLIDoneMissingOrInvalidTaskID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected HTTP request: %s", r.URL.Path)
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name      string
		args      []string
		envTaskID string
	}{
		{name: "missing both", args: []string{"done"}, envTaskID: ""},
		{name: "non-numeric env", args: []string{"done"}, envTaskID: "abc"},
		{name: "zero id", args: []string{"done", "0"}, envTaskID: ""},
		{name: "negative id", args: []string{"done"}, envTaskID: "-3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := run(srv.URL, srv.Client(), tc.args, tc.envTaskID)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestCLIHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "task not found", http.StatusNotFound)
	}))
	defer srv.Close()

	err := run(srv.URL, srv.Client(), []string{"done", "99"}, "")
	if err == nil {
		t.Fatal("expected HTTP error, got nil")
	}
	if !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "task not found") {
		t.Fatalf("expected error to include status and body, got: %v", err)
	}
}

func TestCLIUsageErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected HTTP request: %s", r.URL.Path)
	}))
	defer srv.Close()

	for _, args := range [][]string{
		nil,
		{},
		{"unknown"},
		{"add"},
		{"add", "claudio"},
	} {
		if err := run(srv.URL, srv.Client(), args, ""); err == nil {
			t.Fatalf("expected usage error for args %v, got nil", args)
		}
	}
}
