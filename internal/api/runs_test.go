package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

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
	for _, k := range []string{"agent", "model", "effort", "run_stats", "runs"} {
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
