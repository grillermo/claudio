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
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()

	// Clear orchestrator flag via empty suggestions so runner waits for a runnable task.
	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{}).Body.Close()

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
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()
	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{}).Body.Close()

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
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "go"})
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
	or := post(t, srv.URL+"/api/apps/claudio/orchestrate", model.OrchestrateRequest{Summary: "plan"})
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
	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID}).Body.Close()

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

func TestRunnerNextHandsKillOfDeletedTaskOnlyToItsRunnerThatAsks(t *testing.T) {
	srv := newServer(t)
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()
	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), strings.NewReader(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("approve: %v %v", resp, err)
	}
	post(t, fmt.Sprintf("%s/api/tasks/%d/claim", srv.URL, task.ID),
		model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-t1"}).Body.Close()
	del, _ := http.NewRequest("DELETE", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), nil)
	if resp, err := http.DefaultClient.Do(del); err != nil || resp.StatusCode != 204 {
		t.Fatalf("delete: %v %v", resp, err)
	}

	next := func(query string) model.RunnerWork {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/runner/next?can_run=0&timeout=1&" + query)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var w model.RunnerWork
		json.NewDecoder(resp.Body).Decode(&w)
		return w
	}
	// An older runner on the same machine, which would drop it, and another machine get nothing.
	for _, q := range []string{"runner=pc", "runner=mac&kills=1"} {
		if w := next(q); w.Kind != "none" {
			t.Fatalf("%s: want none, got %+v", q, w)
		}
	}
	w := next("runner=pc&kills=1")
	if w.Kind != "kill" || w.Kill == nil || w.Kill.TaskID != task.ID || w.Kill.TmuxSession != "claude-t1" {
		t.Fatalf("want a kill of claude-t1, got %+v", w)
	}
	if w := next("runner=pc&kills=1"); w.Kind != "none" {
		t.Fatalf("want the kill handed out once, got %+v", w)
	}
}

// Only a runner that says documents=1 gets the job of an approved document that is neither a
// spec nor a plan: an older one would implement it as a plan.
func TestRunnerNextHandsDocumentJobsToRunnersThatKnowThem(t *testing.T) {
	e := newReviewEnv(t)
	r := specReview(t, e, "docs/evaluation.md")
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "ios"}, nil); c != 200 {
		t.Fatalf("approve: %d", c)
	}
	var old, now model.RunnerWork
	e.call(t, "GET", "/api/runner/next?runner=pc&kills=1&timeout=1", nil, &old)
	if old.Kind != "none" {
		t.Fatalf("old runner got %+v", old)
	}
	e.call(t, "GET", "/api/runner/next?runner=pc&kills=1&documents=1&timeout=1", nil, &now)
	if j := now.OrchestrateJob; j == nil || j.DocumentKind != model.DocumentKindOther || j.ReviewID == nil || *j.ReviewID != r.ID {
		t.Fatalf("new runner got %+v", now)
	}
}
