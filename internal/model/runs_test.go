package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func f64(v float64) *float64 { return &v }

func TestRunStatsOfSumsRuns(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	runs := []TaskRun{
		{Agent: AgentClaude, Model: "claude-opus-5-5", Effort: "medium", APICalls: 5,
			InputTokens: 10, OutputTokens: 100, CacheReadTokens: 1000, CacheWriteTokens: 50,
			PeakContextTokens: 80000, ContextWindow: 1000000, CostUSD: f64(1.5),
			StartedAt: t0, EndedAt: t0.Add(10 * time.Minute)},
		{Agent: AgentClaude, Model: "claude-sonnet-5-5", APICalls: 2,
			InputTokens: 1, OutputTokens: 2, CacheReadTokens: 3, CacheWriteTokens: 4,
			PeakContextTokens: 90000, ContextWindow: 500000, CostUSD: f64(0.25),
			StartedAt: t0.Add(time.Hour), EndedAt: t0.Add(time.Hour + time.Minute)},
	}
	got := RunStatsOf(runs)
	want := RunStats{Agent: AgentClaude, Model: "claude-opus-5-5", Effort: "medium",
		TotalTokens: 1160 + 10, OutputTokens: 102, PeakContextTokens: 90000, ContextWindow: 500000,
		CostUSD: f64(1.75), DurationMS: 11 * 60 * 1000, Runs: 2}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestRunStatsOfUnknownCostStaysNil(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	got := RunStatsOf([]TaskRun{{Agent: AgentAgy, StartedAt: t0, EndedAt: t0}})
	if got.CostUSD != nil || got.Runs != 1 {
		t.Fatalf("got %+v, want nil cost and 1 run", got)
	}
	if empty := RunStatsOf(nil); empty.Runs != 0 || empty.CostUSD != nil {
		t.Fatalf("empty: %+v", empty)
	}
}

func TestTaskRunJSONNames(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	b, err := json.Marshal(TaskRun{TaskID: 7, Agent: AgentClaude, SourceRef: "abc", StartedAt: t0, EndedAt: t0,
		Usage: []TaskRunUsage{{Model: "m"}}})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "task_id", "attempt", "agent", "source", "source_ref", "model_requested",
		"effort_requested", "model", "effort", "input_tokens", "output_tokens", "thinking_tokens",
		"cache_read_tokens", "cache_write_tokens", "api_calls", "subagents", "peak_context_tokens",
		"context_window", "cost_usd", "cost_source", "api_duration_ms", "started_at", "ended_at",
		"complete", "collected_at", "usage"} {
		if _, ok := m[k]; !ok {
			t.Errorf("TaskRun JSON lacks %q: %s", k, b)
		}
	}
	if m["cost_usd"] != nil || m["api_duration_ms"] != nil {
		t.Errorf("unknown cost and duration must be null: %s", b)
	}
}

// Decision D9: run numbers never ride on the Task that lists and events carry. Task #673 lets
// only the agent and the requested and observed model through (agent, model_requested,
// model_observed), for the running task's details, and task #1421 the account. Task.Model and
// Task.Effort are per-task launch overrides (recurring loops spec section 1), not run numbers.
func TestTaskHasNoRunFields(t *testing.T) {
	typ := reflect.TypeOf(Task{})
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		switch name {
		case "effort_requested", "run_stats", "runs", "usage", "cost_usd", "peak_context_tokens", "context_window", "checks":
			t.Errorf("Task must not carry %q (decision D9)", name)
		}
	}
}
