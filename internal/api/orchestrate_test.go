package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"claudio/internal/model"
)

func TestListOrchestrateJobs(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	var q model.OrchestrateQueue
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	if q.Jobs == nil || len(q.Jobs) != 0 || q.Load != (model.AgentLoad{Max: 4}) {
		t.Fatalf("empty queue: %+v", q)
	}

	st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "a"})
	st.QueueOrchestrate("mema", model.OrchestrateRequest{Summary: "b"})
	nextWork(t, srv, "runner=pc")
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	if len(q.Jobs) != 2 || q.Jobs[0].Status != model.OrchestrateRunning || q.Jobs[0].ClaimedBy != "pc" || q.Jobs[1].Status != model.OrchestrateQueued {
		t.Fatalf("queue: %+v", q.Jobs)
	}
	if q.Load != (model.AgentLoad{Running: 0, Orchestrating: true, Max: 4}) {
		t.Fatalf("load: %+v", q.Load)
	}
}

func TestRetryOrchestrateJob(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	events, cancel := h.Subscribe()
	defer cancel()

	st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	w := nextWork(t, srv, "runner=pc")
	if w.Kind != "orchestrate" {
		t.Fatalf("want orchestrate, got %+v", w)
	}
	id := w.OrchestrateJob.ID
	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: id, Error: "clauto failed"}).Body.Close()

	var q model.OrchestrateQueue
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	if len(q.Jobs) != 1 || q.Jobs[0].Status != model.OrchestrateFailed || q.Jobs[0].Error != "clauto failed" {
		t.Fatalf("want the job failed, got %+v", q.Jobs)
	}

	retry := func(path string) (int, model.OrchestrateJob) {
		resp := post(t, srv.URL+path, nil)
		defer resp.Body.Close()
		var job model.OrchestrateJob
		json.NewDecoder(resp.Body).Decode(&job)
		return resp.StatusCode, job
	}
	if code, job := retry(fmt.Sprintf("/api/orchestrate/jobs/%d/retry", id)); code != 200 || job.Status != model.OrchestrateQueued {
		t.Fatalf("retry: %d %+v", code, job)
	}
	if code, job := retry(fmt.Sprintf("/api/orchestrate/jobs/%d/retry", id)); code != http.StatusConflict || job.ID != id {
		t.Fatalf("retrying a queued job: want 409 with the job, got %d %+v", code, job)
	}
	if code, _ := retry("/api/orchestrate/jobs/999/retry"); code != 404 {
		t.Fatalf("unknown job: want 404, got %d", code)
	}
	if code, _ := retry("/api/orchestrate/jobs/x/retry"); code != 400 {
		t.Fatalf("bad id: want 400, got %d", code)
	}

	// claimed, failed, retried: each one reached WebSocket clients.
	var statuses []string
	for len(events) > 0 {
		if e := <-events; e.OrchestrateJob != nil && e.Type == "orchestrate.updated" {
			statuses = append(statuses, e.OrchestrateJob.Status)
		}
	}
	if fmt.Sprint(statuses) != "[running failed queued]" {
		t.Fatalf("orchestrate.updated statuses: %v", statuses)
	}
}
