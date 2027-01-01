package api

import (
	"encoding/json"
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
