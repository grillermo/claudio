package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"claudio/internal/model"
)

func TestClientEndpoints(t *testing.T) {
	var lastPath, lastQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastQuery = r.URL.RawQuery
		switch r.URL.Path {
		case "/api/runner/next":
			json.NewEncoder(w).Encode(model.RunnerWork{Kind: "none"})
		case "/api/tasks":
			json.NewEncoder(w).Encode([]model.Task{{ID: 3, Status: "running", TmuxSession: "claude-3"}})
		case "/api/projects/claudio/graph":
			json.NewEncoder(w).Encode(model.ProjectGraph{Project: "claudio"})
		case "/api/projects/claudio/suggestions":
			json.NewEncoder(w).Encode(map[string]any{"tasks": []any{}, "dependencies": []any{}})
		case "/api/tasks/3/claim":
			json.NewEncoder(w).Encode(model.Task{ID: 3, Status: "running"})
		case "/api/tasks/3/merged":
			json.NewEncoder(w).Encode(model.Task{ID: 3, Status: "done"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	ctx := context.Background()

	w, err := c.NextWork(ctx, false, 10)
	if err != nil || w.Kind != "none" || lastQuery != "can_run=0&timeout=10" {
		t.Fatalf("NextWork: %+v %v query=%q", w, err, lastQuery)
	}
	running, err := c.ListRunningTasks(ctx, "pc")
	if err != nil || len(running) != 1 || lastPath != "/api/tasks" {
		t.Fatalf("ListRunningTasks: %+v %v", running, err)
	}
	g, err := c.ProjectGraph(ctx, "claudio")
	if err != nil || g.Project != "claudio" {
		t.Fatalf("ProjectGraph: %+v %v", g, err)
	}
	if err := c.PostSuggestions(ctx, "claudio", model.SuggestionsRequest{JobID: 1}); err != nil {
		t.Fatalf("PostSuggestions: %v", err)
	}
	claimed, err := c.ClaimTask(ctx, 3, model.ClaimRequest{RunnerMachine: "pc"})
	if err != nil || claimed.ID != 3 {
		t.Fatalf("ClaimTask: %+v %v", claimed, err)
	}
	merged, err := c.MarkMerged(ctx, 3, model.MergedRequest{OK: true})
	if err != nil || merged.Status != "done" {
		t.Fatalf("MarkMerged: %+v %v", merged, err)
	}
}
