package runner

import (
	"context"
	"encoding/json"
	"errors"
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
		case "/api/apps/claudio/graph":
			json.NewEncoder(w).Encode(model.AppGraph{App: "claudio"})
		case "/api/apps/claudio/suggestions":
			json.NewEncoder(w).Encode(map[string]any{"tasks": []any{}, "dependencies": []any{}})
		case "/api/tasks/3/claim":
			json.NewEncoder(w).Encode(model.Task{ID: 3, Status: "running"})
		case "/api/tasks/3/merged":
			json.NewEncoder(w).Encode(model.Task{ID: 3, Status: "done"})
		case "/api/tasks/3/transitions/merged":
			var body model.TransitionRequest
			json.NewDecoder(r.Body).Decode(&body)
			if body.Actor != "runner" {
				w.WriteHeader(400)
				return
			}
			json.NewEncoder(w).Encode(model.Task{ID: 3, Status: "done"})
		case "/api/tasks/4/transitions/merged":
			w.WriteHeader(409)
			w.Write([]byte(`{"error":"cannot merged a done task","status":"done","permitted":[]}`))
		case "/api/settings/models":
			json.NewEncoder(w).Encode(model.ModelSettings{PlanModel: "opus", AgyPlanEffort: "high"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	ctx := context.Background()

	w, err := c.NextWork(ctx, "pc", false, 10)
	if err != nil || w.Kind != "none" || lastQuery != "can_run=0&kills=1&runner=pc&timeout=10" {
		t.Fatalf("NextWork: %+v %v query=%q", w, err, lastQuery)
	}
	running, err := c.ListRunningTasks(ctx, "pc")
	if err != nil || len(running) != 1 || lastPath != "/api/tasks" {
		t.Fatalf("ListRunningTasks: %+v %v", running, err)
	}
	g, err := c.AppGraph(ctx, "claudio")
	if err != nil || g.App != "claudio" {
		t.Fatalf("AppGraph: %+v %v", g, err)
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
	fired, err := c.Fire(ctx, 3, "merged", model.TransitionRequest{Actor: "runner"})
	if err != nil || fired.Status != "done" {
		t.Fatalf("Fire: %+v %v", fired, err)
	}
	if _, err := c.Fire(ctx, 4, "merged", model.TransitionRequest{Actor: "runner"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("Fire on a 409: want ErrConflict, got %v", err)
	}
	settings, err := c.ModelSettings(ctx)
	if err != nil || settings.PlanModel != "opus" || settings.AgyPlanEffort != "high" {
		t.Fatalf("ModelSettings: %+v %v", settings, err)
	}
}
