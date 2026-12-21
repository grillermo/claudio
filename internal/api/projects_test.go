package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

func TestProjectRoutes(t *testing.T) {
	// No route creates a project yet, so this test keeps the store.
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	var none []model.Project
	getJSON(t, srv.URL+"/api/apps/claudio/projects", &none)
	if none == nil || len(none) != 0 {
		t.Fatalf("want [], got %#v", none)
	}

	p, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8", SpecPath: "docs/m8.md"})
	if err != nil {
		t.Fatal(err)
	}
	resp := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{
		App: "claudio", Prompt: "go", ProjectID: &p.ID, Kind: model.TaskKindExecute, PlanPath: "docs/plan.md",
	})
	var task model.Task
	json.NewDecoder(resp.Body).Decode(&task)
	resp.Body.Close()
	if resp.StatusCode != 200 || task.ProjectID == nil || *task.ProjectID != p.ID || task.Kind != model.TaskKindExecute || task.PlanPath != "docs/plan.md" {
		t.Fatalf("create task: %d %+v", resp.StatusCode, task)
	}

	var list []model.Project
	getJSON(t, srv.URL+"/api/apps/claudio/projects", &list)
	if len(list) != 1 || list[0].ID != p.ID || list[0].Status != model.ProjectStatusDraft {
		t.Fatalf("list: %+v", list)
	}
	var one model.Project
	getJSON(t, fmt.Sprintf("%s/api/projects/%d", srv.URL, p.ID), &one)
	if one.Title != "M8" || one.App != "claudio" || one.SpecPath != "docs/m8.md" {
		t.Fatalf("project: %+v", one)
	}

	// /api/projects/{app}/graph is still the old name of the app's graph.
	var g model.AppGraph
	getJSON(t, srv.URL+"/api/projects/claudio/graph", &g)
	if g.App != "claudio" || len(g.Projects) != 1 || len(g.Nodes) != 1 {
		t.Fatalf("legacy graph: %+v", g)
	}

	for path, want := range map[string]int{"/api/projects/999": 404, "/api/projects/claudio": 400} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s: %d, want %d", path, resp.StatusCode, want)
		}
	}
}

// The server accepts the whole suggestions contract.
func TestSuggestionsAcceptPlacementFields(t *testing.T) {
	srv := newServer(t)
	resp, err := http.Post(srv.URL+"/api/apps/claudio/suggestions", "application/json", strings.NewReader(`{
		"project": {"title": "M8", "spec_path": "docs/m8.md"},
		"new_tasks": [
			{"client_id": "p1", "title": "Write plan 1", "prompt": "write", "kind": "plan", "plan_path": "docs/p1.md",
			 "placement": {"mode": "independent", "new_project_title": "M8", "reason": "new feature"}},
			{"client_id": "e1", "title": "Execute plan 1", "prompt": "run", "kind": "execute", "plan_path": "docs/p1.md", "plan_client_id": "p1"}
		],
		"edges": [{"from_kind": "task", "from_client_id": "p1", "to_client_id": "e1", "reason": "needs the plan"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Tasks        []model.Task       `json:"tasks"`
		Dependencies []model.Dependency `json:"dependencies"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || len(out.Tasks) != 3 || len(out.Dependencies) != 3 { // plus the deploy task, which waits for both
		t.Fatalf("status %d, %+v", resp.StatusCode, out)
	}
}
