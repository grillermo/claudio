package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestRunnerNextWakesOnApproval(t *testing.T) {
	srv := newServer(t)
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()

	// Clear orchestrator flag via empty suggestions so runner waits for a runnable task.
	post(t, srv.URL+"/api/projects/claudio/suggestions", model.SuggestionsRequest{}).Body.Close()

	got := make(chan model.RunnerWork, 1)
	go func() {
		resp, err := http.Get(srv.URL + "/api/runner/next?timeout=5")
		if err != nil {
			return
		}
		defer resp.Body.Close()
		var w model.RunnerWork
		json.NewDecoder(resp.Body).Decode(&w)
		got <- w
	}()
	time.Sleep(100 * time.Millisecond)

	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID),
		strings.NewReader(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("approve: %v %v", resp, err)
	}
	resp.Body.Close()

	select {
	case w := <-got:
		if w.Kind != "run" || w.Task == nil || w.Task.ID != task.ID {
			t.Fatalf("got %+v", w)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runner/next did not wake on task approval")
	}
}

func TestRunnerNextRespectsCanRunZeroAndMergePriority(t *testing.T) {
	srv := newServer(t)
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()
	post(t, srv.URL+"/api/projects/claudio/suggestions", model.SuggestionsRequest{}).Body.Close()

	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), strings.NewReader(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("approve: %v %v", resp, err)
	}
	resp.Body.Close()

	// With can_run=0, ready task is skipped and returns kind="none".
	resp, err = http.Get(srv.URL + "/api/runner/next?can_run=0&timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	var w model.RunnerWork
	json.NewDecoder(resp.Body).Decode(&w)
	resp.Body.Close()
	if w.Kind != "none" {
		t.Fatalf("want kind=none when can_run=0, got %+v", w)
	}

	// Claim and complete -> merge work is returned even when can_run=0.
	post(t, fmt.Sprintf("%s/api/tasks/%d/claim", srv.URL, task.ID), model.ClaimRequest{RunnerMachine: "pc"}).Body.Close()
	post(t, fmt.Sprintf("%s/api/tasks/%d/complete", srv.URL, task.ID), model.CompleteRequest{Summary: "done"}).Body.Close()

	resp, err = http.Get(srv.URL + "/api/runner/next?can_run=0&timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	w = model.RunnerWork{}
	json.NewDecoder(resp.Body).Decode(&w)
	resp.Body.Close()
	if w.Kind != "merge" || w.Task == nil || w.Task.ID != task.ID {
		t.Fatalf("want kind=merge, got %+v", w)
	}
}

func TestRunnerNextPrioritizesOrchestrateOverRun(t *testing.T) {
	srv := newServer(t)
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()

	// Approve task so it is ready to run.
	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), strings.NewReader(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("approve: %v %v", resp, err)
	}
	resp.Body.Close()

	// Queue an orchestrate job while the ready task is waiting.
	or := post(t, srv.URL+"/api/projects/claudio/orchestrate", model.OrchestrateRequest{Summary: "plan"})
	var job model.OrchestrateJob
	json.NewDecoder(or.Body).Decode(&job)
	or.Body.Close()
	if or.StatusCode != 200 || job.ID == 0 {
		t.Fatalf("orchestrate: status=%d job=%+v", or.StatusCode, job)
	}

	// Orchestrate must take priority over run.
	resp, err = http.Get(srv.URL + "/api/runner/next?timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	var w model.RunnerWork
	json.NewDecoder(resp.Body).Decode(&w)
	resp.Body.Close()
	if w.Kind != "orchestrate" || w.OrchestrateJob == nil || w.OrchestrateJob.ID != job.ID {
		t.Fatalf("want kind=orchestrate for job %d, got %+v", job.ID, w)
	}

	// Clearing the orchestrate job via suggestions lets the ready task be returned as run.
	post(t, srv.URL+"/api/projects/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID}).Body.Close()

	resp, err = http.Get(srv.URL + "/api/runner/next?timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	w = model.RunnerWork{}
	json.NewDecoder(resp.Body).Decode(&w)
	resp.Body.Close()
	if w.Kind != "run" || w.Task == nil || w.Task.ID != task.ID {
		t.Fatalf("want kind=run for task %d, got %+v", task.ID, w)
	}
}
