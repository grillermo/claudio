package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"claudio/internal/model"
)

// decodeAs reads a response with the wanted status into a T.
func decodeAs[T any](t *testing.T, resp *http.Response, status int) T {
	t.Helper()
	defer resp.Body.Close()
	var out T
	if resp.StatusCode != status {
		t.Fatalf("status %d, want %d", resp.StatusCode, status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheSourceTaskIsReadFromTheRequests(t *testing.T) {
	s, ts, _ := newLoopServer(t)
	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{Name: "Nightly", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.Store.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	want := *run.Task.LoopRunID

	// A client cannot name a loop run itself.
	body := map[string]any{"app": "claudio", "prompt": "go", "source_task_id": run.Task.ID, "loop_run_id": 99, "loop_part": "run"}
	task := decodeAs[model.Task](t, post(t, ts.URL+"/api/tasks", body), 200)
	if task.LoopRunID == nil || *task.LoopRunID != want || task.LoopPart != model.LoopPartFollowUp {
		t.Errorf("task: %+v", task)
	}
	delete(body, "source_task_id")
	if task = decodeAs[model.Task](t, post(t, ts.URL+"/api/tasks", body), 200); task.LoopRunID != nil || task.LoopPart != "" {
		t.Errorf("without a source: %+v", task)
	}
	job := decodeAs[model.OrchestrateJob](t, post(t, ts.URL+"/api/apps/claudio/orchestrate",
		map[string]any{"summary": "Plan it", "source_task_id": run.Task.ID}), 200)
	if job.LoopRunID == nil || *job.LoopRunID != want {
		t.Errorf("job: %+v", job)
	}
}

func TestPutOrchestratorRuns(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	job, err := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan it"})
	if err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("%s/api/orchestrate/jobs/%d/runs", srv.URL, job.ID)
	run := apiRun("s1", apiT0)
	run.Source = model.RunSourceClaudeResult
	got := decodeAs[[]map[string]any](t, putJSON(t, url, model.PutRunsRequest{Runs: []model.TaskRun{run}}), 200)
	if len(got) != 1 || got[0]["job_id"] != float64(job.ID) || got[0]["app"] != "claudio" || got[0]["source_ref"] != "s1" {
		t.Fatalf("runs: %+v", got)
	}
	if _, ok := got[0]["task_id"]; ok {
		t.Error("a pass has no task_id")
	}
	bad := apiRun("s2", apiT0)
	bad.Source = "guess"
	for name, c := range map[string]struct {
		url    string
		body   model.PutRunsRequest
		status int
	}{
		"no runs":     {url, model.PutRunsRequest{}, 422},
		"none":        {url, model.PutRunsRequest{None: true}, 422},
		"bad source":  {url, model.PutRunsRequest{Runs: []model.TaskRun{bad}}, 422},
		"unknown job": {srv.URL + "/api/orchestrate/jobs/999/runs", model.PutRunsRequest{Runs: []model.TaskRun{run}}, 404},
		"bad id":      {srv.URL + "/api/orchestrate/jobs/x/runs", model.PutRunsRequest{Runs: []model.TaskRun{run}}, 400},
	} {
		resp := putJSON(t, c.url, c.body)
		resp.Body.Close()
		if resp.StatusCode != c.status {
			t.Errorf("%s: %d, want %d", name, resp.StatusCode, c.status)
		}
	}
}

func TestAttachLoopTasksRoute(t *testing.T) {
	s, ts, _ := newLoopServer(t)
	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "chat", Prompt: "Look"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Store.CreateLoop(model.CreateLoopRequest{Name: "Other", Trigger: model.LoopTriggerEvent, App: "chat", Prompt: "Look"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.Store.CreateTask(model.CreateTaskRequest{App: "chat", Prompt: "Investigate"})
	if err != nil {
		t.Fatal(err)
	}
	events, cancel := s.Hub.Subscribe()
	defer cancel()
	body := model.AttachLoopTasksRequest{Tasks: []model.AttachLoopTask{{TaskID: task.ID, Subject: "77"}}}
	got := decodeAs[model.AttachLoopTasksResponse](t, post(t, ts.URL+"/api/loops/"+lp.Slug+"/attach", body), 200)
	if got.Attached != 1 || len(got.Runs) != 1 || got.Runs[0].Subject != "77" {
		t.Fatalf("attach: %+v", got)
	}
	for _, want := range []string{"task.updated", "loop.updated"} {
		if ev := <-events; ev.Type != want {
			t.Errorf("event %q, want %q", ev.Type, want)
		}
	}
	if got = decodeAs[model.AttachLoopTasksResponse](t, post(t, ts.URL+"/api/loops/"+lp.Slug+"/attach", body), 200); got.Attached != 0 || len(got.Runs) != 1 {
		t.Errorf("again: %+v", got)
	}
	for path, status := range map[string]int{other.Slug: 409, "nope": 404} {
		resp := post(t, ts.URL+"/api/loops/"+path+"/attach", body)
		resp.Body.Close()
		if resp.StatusCode != status {
			t.Errorf("%s: %d, want %d", path, resp.StatusCode, status)
		}
	}
	resp := post(t, ts.URL+"/api/loops/"+lp.Slug+"/attach", model.AttachLoopTasksRequest{})
	resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Errorf("no tasks: %d, want 422", resp.StatusCode)
	}
}
