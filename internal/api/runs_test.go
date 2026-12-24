package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestClaimTransitionStoresLaunchButTaskJSONDoesNotChange(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	resp := post(t, fmt.Sprintf("%s/api/tasks/%d/transitions/claim", srv.URL, task.ID), model.TransitionRequest{
		Actor: "runner", RunnerMachine: "pc", WorktreePath: "/w", Branch: "b", TmuxSession: "claude-task-1-x",
		Agent: "claude", Model: "opus", Effort: "medium"})
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("claim: %d", resp.StatusCode)
	}
	r, err := http.Get(fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var raw map[string]any
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if raw["agent"] != "claude" || raw["model_requested"] != "opus" {
		t.Errorf("agent, model_requested = %v, %v; want claude, opus (task #673)", raw["agent"], raw["model_requested"])
	}
	for _, k := range []string{"model", "effort", "run_stats", "runs"} {
		if _, ok := raw[k]; ok {
			t.Errorf("GET /api/tasks/{id} gained %q (decision D9)", k)
		}
	}
}

func TestClaimRejectsUnknownAgent(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	resp := post(t, fmt.Sprintf("%s/api/tasks/%d/transitions/claim", srv.URL, task.ID), model.TransitionRequest{
		Actor: "runner", RunnerMachine: "pc", TmuxSession: "s", Agent: "gpt"})
	resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Fatalf("claim with agent gpt: %d, want 422", resp.StatusCode)
	}
}

func f64(v float64) *float64 { return &v }

var apiT0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func apiRun(ref string, start time.Time) model.TaskRun {
	return model.TaskRun{Agent: model.AgentClaude, Source: model.RunSourceClaudeCostState, SourceRef: ref,
		Model: "claude-opus-5-5", Effort: "medium", APICalls: 5, PeakContextTokens: 80000, ContextWindow: 1000000,
		CostUSD: f64(2.0), CostSource: model.CostSourceClaudeCode, StartedAt: start, EndedAt: start.Add(10 * time.Minute),
		Complete: true, Usage: []model.TaskRunUsage{{Model: "claude-opus-5-5", InputTokens: 10, OutputTokens: 100,
			CacheReadTokens: 1000, CacheWriteTokens: 50, APICalls: 5, PeakContextTokens: 80000, CostUSD: f64(1.5)}}}
}

func decodeRuns(t *testing.T, resp *http.Response) []model.TaskRun {
	t.Helper()
	defer resp.Body.Close()
	var runs []model.TaskRun
	if err := json.NewDecoder(resp.Body).Decode(&runs); err != nil {
		t.Fatal(err)
	}
	return runs
}

func TestPutAndGetTaskRuns(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	url := fmt.Sprintf("%s/api/tasks/%d/runs", srv.URL, task.ID)

	resp := putJSON(t, url, model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", apiT0)}})
	if resp.StatusCode != 200 {
		t.Fatalf("put: %d", resp.StatusCode)
	}
	if runs := decodeRuns(t, resp); len(runs) != 1 || runs[0].Attempt != 1 || runs[0].InputTokens != 10 {
		t.Fatalf("put response: %+v", runs)
	}
	// Putting the same session again changes nothing but the data.
	again := apiRun("s1", apiT0)
	again.Usage[0].OutputTokens = 7
	decodeRuns(t, putJSON(t, url, model.PutRunsRequest{Runs: []model.TaskRun{again}}))
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	if runs := decodeRuns(t, r); len(runs) != 1 || runs[0].OutputTokens != 7 || len(runs[0].Usage) != 1 {
		t.Fatalf("get: %+v", runs)
	}
}

func TestPutTaskRunsErrors(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	url := fmt.Sprintf("%s/api/tasks/%d/runs", srv.URL, task.ID)
	for name, c := range map[string]struct {
		url  string
		body any
		want int
	}{
		"unknown task": {srv.URL + "/api/tasks/9999/runs", model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s", apiT0)}}, 404},
		"bad agent":    {url, model.PutRunsRequest{Runs: []model.TaskRun{{Agent: "gpt", Source: "none", SourceRef: "x"}}}, 422},
		"empty":        {url, model.PutRunsRequest{}, 422},
		"both":         {url, model.PutRunsRequest{None: true, Runs: []model.TaskRun{apiRun("s", apiT0)}}, 422},
	} {
		resp := putJSON(t, c.url, c.body)
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", name, resp.StatusCode, c.want)
		}
	}
	for _, bad := range []string{"/api/tasks/x/runs", "/api/tasks/9999/runs"} {
		r, err := http.Get(srv.URL + bad)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		want := 400
		if bad == "/api/tasks/9999/runs" {
			want = 404
		}
		if r.StatusCode != want {
			t.Errorf("GET %s: %d, want %d", bad, r.StatusCode, want)
		}
	}
}

func TestPutNoneMarksTaskCollected(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if _, err := st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "PC", TmuxSession: "s"}); err != nil {
		t.Fatal(err)
	}
	resp := putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", srv.URL, task.ID), model.PutRunsRequest{None: true})
	if resp.StatusCode != 200 {
		t.Fatalf("none: %d", resp.StatusCode)
	}
	if runs := decodeRuns(t, resp); len(runs) != 0 {
		t.Fatalf("a none mark lists no runs: %+v", runs)
	}
}

func TestPutRunsPublishesNoEvent(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	events, cancel := h.Subscribe()
	defer cancel()
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", srv.URL, task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", apiT0)}}))
	select {
	case e := <-events:
		t.Fatalf("PUT runs published %+v; no task view shows run data", e)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestStatsPendingRoute(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if _, err := st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "PC", TmuxSession: "s"}); err != nil {
		t.Fatal(err)
	}
	// Claimed and running: not pending yet. Finish it through the lifecycle.
	for _, trig := range []string{"complete"} {
		resp := post(t, fmt.Sprintf("%s/api/tasks/%d/transitions/%s", srv.URL, task.ID, trig), model.TransitionRequest{Actor: "agent", Summary: "ok"})
		resp.Body.Close()
	}
	resp := post(t, fmt.Sprintf("%s/api/tasks/%d/merged", srv.URL, task.ID), map[string]any{"ok": true})
	resp.Body.Close()
	var got []model.Task
	getJSON(t, srv.URL+"/api/runner/stats-pending?machine=PC&limit=5", &got)
	if len(got) != 1 || got[0].ID != task.ID {
		t.Fatalf("pending: %+v", got)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", srv.URL, task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", apiT0)}}))
	getJSON(t, srv.URL+"/api/runner/stats-pending?machine=PC", &got)
	if len(got) != 0 {
		t.Fatalf("pending after collecting: %+v", got)
	}
	for url, want := range map[string]int{
		"/api/runner/stats-pending":                    400, // machine is required
		"/api/runner/stats-pending?machine=PC&limit=0": 400,
		"/api/runner/stats-pending?machine=PC&limit=x": 400,
	} {
		r, err := http.Get(srv.URL + url)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != want {
			t.Errorf("GET %s: %d, want %d", url, r.StatusCode, want)
		}
	}
}

func TestLegacyClaimRejectsUnknownAgent(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	code, _ := legacy(t, srv.URL, task.ID, "claim", model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s", Agent: "gpt"})
	if code != 422 {
		t.Fatalf("legacy claim with agent gpt: %d, want 422", code)
	}
}
