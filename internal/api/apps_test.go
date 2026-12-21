package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/model"
)

// The new names, end to end: /api/apps routes and the app field.
func TestAppRoutes(t *testing.T) {
	srv := newServer(t)
	orch := post(t, srv.URL+"/api/apps/claudio/orchestrate", model.OrchestrateRequest{Summary: "plan"})
	var job model.OrchestrateJob
	json.NewDecoder(orch.Body).Decode(&job)
	orch.Body.Close()
	if orch.StatusCode != 200 || job.ID == 0 || job.App != "claudio" {
		t.Fatalf("orchestrate: status=%d job=%+v", orch.StatusCode, job)
	}

	claimJob(t, srv, job.ID)
	sug := post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{
		JobID: job.ID, NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
	})
	sug.Body.Close()
	if sug.StatusCode != 200 {
		t.Fatalf("suggestions: %d", sug.StatusCode)
	}

	var g model.AppGraph
	getJSON(t, srv.URL+"/api/apps/claudio/graph", &g)
	if g.App != "claudio" || len(g.Nodes) != 1 || g.Nodes[0].Task.App != "claudio" {
		t.Fatalf("graph: %+v", g)
	}

	var apps []model.AppSummary
	getJSON(t, srv.URL+"/api/apps", &apps)
	if len(apps) != 1 || apps[0].App != "claudio" || apps[0].Draft != 1 {
		t.Fatalf("apps: %+v", apps)
	}
}

// What the claudio-runner and claudio-proxy built before the rename do: they use the
// /api/projects routes and only know the project field. Raw JSON on purpose, so this test
// does not follow the model types.
func TestLegacyRunnerAndProxyStillWork(t *testing.T) {
	srv := newServer(t)
	postRaw := func(path, body string, out any) {
		t.Helper()
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("POST %s: %d", path, resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	type legacyTask struct {
		ID      int64  `json:"id"`
		Project string `json:"project"`
	}
	type legacyWork struct {
		Kind           string      `json:"kind"`
		Task           *legacyTask `json:"task"`
		OrchestrateJob *legacyTask `json:"orchestrate_job"`
	}

	// Old proxy: orchestrate_project.
	var job legacyTask
	postRaw("/api/projects/claudio/orchestrate", `{"summary":"plan"}`, &job)
	if job.ID == 0 || job.Project != "claudio" {
		t.Fatalf("job: %+v", job)
	}

	// Old runner: polls the job, reads the graph, posts the suggestions.
	var work legacyWork
	getJSON(t, srv.URL+"/api/runner/next?timeout=1", &work)
	if work.Kind != "orchestrate" || work.OrchestrateJob == nil || work.OrchestrateJob.Project != "claudio" {
		t.Fatalf("work: %+v", work)
	}
	var graph struct {
		Project string `json:"project"`
	}
	getJSON(t, srv.URL+"/api/projects/claudio/graph", &graph)
	if graph.Project != "claudio" {
		t.Fatalf("graph: %+v", graph)
	}
	var applied struct {
		Tasks []legacyTask `json:"tasks"`
	}
	postRaw("/api/projects/claudio/suggestions", fmt.Sprintf(`{"job_id":%d,"new_tasks":[{"client_id":"a","title":"A","prompt":"do a"}]}`, job.ID), &applied)
	if len(applied.Tasks) != 1 || applied.Tasks[0].Project != "claudio" {
		t.Fatalf("applied: %+v", applied)
	}

	// Old CLI: creates a task with project; the approved task reaches the old runner with it.
	var created legacyTask
	postRaw("/api/tasks", `{"project":"mema","prompt":"go"}`, &created)
	if created.Project != "mema" {
		t.Fatalf("created: %+v", created)
	}
	postRaw("/api/projects/mema/suggestions", `{}`, &applied) // clears orchestrator_needed
	queued := model.TaskStatusQueued
	doReq(t, http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", srv.URL, created.ID), model.UpdateTaskRequest{Status: &queued}).Body.Close()
	work = legacyWork{}
	getJSON(t, srv.URL+"/api/runner/next?timeout=1", &work)
	if work.Kind != "run" || work.Task == nil || work.Task.ID != created.ID || work.Task.Project != "mema" {
		t.Fatalf("run work: %+v", work)
	}
}

func getJSON(t *testing.T, url string, out any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d", url, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatal(err)
	}
}
