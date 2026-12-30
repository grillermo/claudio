package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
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
	st.NewTaskHold = 0 // tests act on a new task at once; newtask_hold_test.go covers the window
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

// The whole path over HTTP: a pass places a follow-up to a finished project, one of its edges
// is refused, and the queue shows why.
func TestSuggestionsPlaceTasksAndReportSkippedEdges(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0 // tests act on a new task at once; newtask_hold_test.go covers the window
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	old, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M7"})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &old.ID})
	if err != nil {
		t.Fatal(err)
	}
	// PATCH done only resolves a task that needs review: approve, fail the launch, then resolve.
	queued, done := model.TaskStatusQueued, model.TaskStatusDone
	if _, err := st.UpdateTask(merged.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MarkMerged(merged.ID, model.MergedRequest{Error: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateTask(merged.ID, model.UpdateTaskRequest{Status: &done}); err != nil {
		t.Fatal(err)
	}
	job, err := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "place"})
	if err != nil {
		t.Fatal(err)
	}

	claimJob(t, srv, job.ID)
	resp := post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{
		JobID: job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "fix", Title: "Fix", Prompt: "fix it",
			Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "M7 fixes", LinkedProjectID: &old.ID, Reason: "M7 is done"}}},
		Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: merged.ID, ToClientID: "fix", Reason: "builds on it"},
			{FromKind: "task", FromClientID: "fix", ToID: merged.ID, Reason: "too late"},
		},
	})
	defer resp.Body.Close()
	var out model.SuggestionsResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != 200 {
		t.Fatalf("status %d, %v", resp.StatusCode, err)
	}
	if len(out.Projects) != 1 || out.Projects[0].LinkedProjectID == nil || *out.Projects[0].LinkedProjectID != old.ID {
		t.Fatalf("projects: %+v", out.Projects)
	}
	// A one-task project is very simple: the server gives it no deploy task.
	if len(out.Tasks) != 1 || out.Tasks[0].Kind != model.TaskKindTask || len(out.Dependencies) != 1 || len(out.SkippedEdges) != 1 {
		t.Fatalf("result: %+v", out)
	}

	var q model.OrchestrateQueue
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	i := slices.IndexFunc(q.Jobs, func(j model.OrchestrateJob) bool { return j.ID == job.ID })
	if i < 0 || q.Jobs[i].Status != model.OrchestrateDone || len(q.Jobs[i].SkippedEdges) != 1 ||
		q.Jobs[i].SkippedEdges[0].ToID != merged.ID || !strings.Contains(q.Jobs[i].SkippedEdges[0].Why, "is done") {
		t.Fatalf("queue: %+v", q.Jobs)
	}
}

func TestApproveProjectRoute(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0 // tests act on a new task at once; newtask_hold_test.go covers the window
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	p, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M9"})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID}); err != nil {
			t.Fatal(err)
		}
	}
	resp := post(t, fmt.Sprintf("%s/api/projects/%d/approve", srv.URL, p.ID), struct{}{})
	var res model.ApproveProjectResult
	json.NewDecoder(resp.Body).Decode(&res)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(res.Tasks) != 3 || res.Project.ID != p.ID {
		t.Fatalf("approve: %d %+v", resp.StatusCode, res)
	}
	for _, task := range res.Tasks {
		if task.Status != model.TaskStatusQueued {
			t.Fatalf("task %d is %s", task.ID, task.Status)
		}
	}
	resp = post(t, srv.URL+"/api/projects/999/approve", struct{}{})
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("unknown project: %d", resp.StatusCode)
	}
}

func TestListAllProjectsRoute(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	// Empty DB returns 200 [].
	var empty []model.Project
	getJSON(t, srv.URL+"/api/projects", &empty)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("want [], got %#v", empty)
	}

	p1, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Cards", SpecPath: "docs/cards.md"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p1.ID}); err != nil {
		t.Fatal(err)
	}

	p2, err := st.CreateProject(model.CreateProjectRequest{App: "mema", Title: "Dictation"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(model.CreateTaskRequest{App: "mema", Prompt: "go", ProjectID: &p2.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveProject(p2.ID); err != nil {
		t.Fatal(err)
	}

	var list []model.Project
	getJSON(t, srv.URL+"/api/projects", &list)
	if len(list) != 2 {
		t.Fatalf("want 2 projects, got %+v", list)
	}
	// Ordered id DESC.
	if list[0].ID != p2.ID || list[0].App != "mema" || list[0].Title != "Dictation" ||
		list[0].Status != model.ProjectStatusActive || !list[0].Approved {
		t.Fatalf("first project: %+v", list[0])
	}
	if list[1].ID != p1.ID || list[1].App != "claudio" || list[1].Title != "Cards" ||
		list[1].SpecPath != "docs/cards.md" || list[1].Status != model.ProjectStatusDraft || list[1].Approved {
		t.Fatalf("second project: %+v", list[1])
	}

	// Single-project route still resolves by id.
	var one model.Project
	getJSON(t, fmt.Sprintf("%s/api/projects/%d", srv.URL, p1.ID), &one)
	if one.ID != p1.ID {
		t.Fatalf("single project: %+v", one)
	}
}
