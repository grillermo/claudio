# Run Statistics 1: Server Schema, Routes and Aggregates — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store per-run token statistics on the server (`task_runs`, `task_run_usage`, `tasks.agent/model/effort`) and serve them through `PUT/GET /api/tasks/{id}/runs`, `GET /api/runner/stats-pending`, `GET /api/stats`, `GET /api/stats/top` and `GET /api/stats/tasks`.

**Architecture:** Two new tables plus three idempotent `tasks` columns, created in `migrateTasks`. A `store` layer (`runs.go`, `stats.go`) owns every SQL statement; thin `api` handlers (`runs.go`, `stats.go`) parse, call the store and map errors. The claim request carries `agent`/`model`/`effort` through `lifecycle.ClaimArgs` into the `tasks` row. `model.Task` and every event stay byte-for-byte as they are (decision D9): run data is returned only by the new routes.

**Tech Stack:** Go 1.27, `net/http` ServeMux, SQLite through `modernc.org/sqlite`, table-free stdlib tests (`go test ./...`).

**Spec:** `docs/superpowers/specs/2026-12-23-task-run-statistics-design.md` — sections 4, 5, 7 and phases 1 and 4 of section 12.

## Scope

In this plan (work in `internal/model`, `internal/store`, `internal/api`, plus a three-field change in `internal/lifecycle/lifecycle.go` that the claim needs):

- `task_runs` and `task_run_usage` tables, `tasks.agent/model/effort` columns, all idempotent.
- `model.TaskRun`, `model.TaskRunUsage`, `model.RunStats` and the stats request/response types.
- Store methods, the three routes of phase 1 and the three aggregate routes of phase 4.
- The claim request (`model.ClaimRequest`, `model.TransitionRequest`) carrying agent/model/effort.

Owned by other plans (not planned here): `internal/usage` parsers, `claudio-runner` changes (`handleMerge` collection, `statsLoop`, sending agent/model/effort in the claim), iOS Statistics screen, connector tools (`task_stats`, `top_tasks`), weekly digest.

**Must not change:** the `model.Task` JSON, `GET /api/tasks`, task events (`task.created`, `task.updated`…). A `PUT …/runs` publishes no event.

## Decisions this plan makes where the spec is open

- **`model_requested` / `effort_requested`:** the server fills them from `tasks.model` / `tasks.effort` (set at claim) when the runner posts them empty. The runner never has to send them.
- **Run totals:** when a posted run has `usage` rows, the server overwrites `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens` with the sums of those rows (spec: "the run's token columns are the sums of its usage rows"). `api_calls`, `peak_context_tokens`, `thinking_tokens` and `cost_usd` are stored as posted.
- **The "none" mark:** `{"none":true}` stores one row with `source='none'`, `source_ref='none'`, `complete=1`, `attempt=0`. Real runs never list it, aggregate it or number it; a later real upsert deletes it. A "none" posted when real runs exist does nothing.
- **`stats-pending`:** a task on `?machine=` with status `done`, `cancelled`, or `needs_review` idle for more than 1 h (last `task_transitions` row older than 1 h), that has no run with `complete=1` and no run collected within the last hour.
- **Stats time basis:** a run counts in `[from, to)` by its `started_at`. `day` and `week` keys are UTC (`2026-12-22`; a week is its Monday). `from`/`to` accept RFC 3339 or `YYYY-MM-DD`.
- **`median_peak_context`** is the median of the per-row peaks (run rows, or usage rows when grouping/filtering by model); an even count averages the two middle values (integer division).
- **`GET /api/stats/tasks`** lists only `done` tasks that have at least one run, newest `completed_at` first, with `total` for paging.

## Interfaces other plans rely on

```go
// internal/model/runs.go
type TaskRunUsage struct{ Model string; InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int64; APICalls int; PeakContextTokens int64; CostUSD *float64 }
type TaskRun struct{ ID, TaskID int64; Attempt int; Agent, Source, SourceRef, ModelRequested, EffortRequested, Model, Effort string; InputTokens, OutputTokens, ThinkingTokens, CacheReadTokens, CacheWriteTokens int64; APICalls, Subagents int; PeakContextTokens, ContextWindow int64; CostUSD *float64; CostSource string; APIDurationMS *int64; StartedAt, EndedAt time.Time; Complete bool; CollectedAt time.Time; Usage []TaskRunUsage }
type RunStats struct{ Agent, Model, Effort string; TotalTokens, OutputTokens, PeakContextTokens, ContextWindow int64; CostUSD *float64; DurationMS int64; Runs int }
type PutRunsRequest struct{ Runs []TaskRun; None bool }
func RunStatsOf(runs []TaskRun) RunStats

// internal/store
func (s *Store) UpsertTaskRuns(taskID int64, runs []model.TaskRun) ([]model.TaskRun, error)
func (s *Store) MarkRunsNone(taskID int64) error
func (s *Store) ListTaskRuns(taskID int64) ([]model.TaskRun, error)
func (s *Store) PendingStatsTasks(machine string, limit int) ([]model.Task, error)
func (s *Store) Stats(f model.StatsFilter) (model.StatsResponse, error)
func (s *Store) TopTasks(f model.StatsFilter, metric string, limit int) ([]model.TopTask, error)
func (s *Store) StatsTasks(f model.StatsFilter, q string, limit, offset int) (model.StatsTasksPage, error)
var ErrInvalidRun, ErrInvalidFilter
```

JSON names are snake_case (`peak_context_tokens`, `cost_usd`, `source_ref`…).

## File structure

| File | Responsibility |
|---|---|
| `internal/model/runs.go` (create) | All run and stats types, constants, `RunStatsOf` |
| `internal/model/runs_test.go` (create) | JSON shape, `RunStatsOf`, "Task has no run fields" guard |
| `internal/model/model.go` (modify) | `ClaimRequest`, `TransitionRequest` gain `Agent`, `Model`, `Effort` |
| `internal/lifecycle/lifecycle.go` (modify) | `ClaimArgs` gains the same three fields (same order as `ClaimRequest`, the conversion `lifecycle.ClaimArgs(req)` needs identical fields) |
| `internal/store/tasks.go` (modify) | `addTaskColumns` adds `agent`, `model`, `effort`; `migrateTasks` runs `runSchema`; `DeleteTask` removes runs |
| `internal/store/fire.go` (modify) | `OnClaim` writes the three columns |
| `internal/store/runs.go` (create) | `runSchema`, upsert, list, none mark, pending, `taskLaunch` |
| `internal/store/stats.go` (create) | `Stats`, `TopTasks`, `StatsTasks` |
| `internal/api/transitions.go` (modify) | `transitionArgs` copies agent/model/effort |
| `internal/api/runs.go` (create) | `putRuns`, `getRuns`, `statsPending` |
| `internal/api/stats.go` (create) | `getStats`, `getStatsTop`, `getStatsTasks`, filter parsing |
| `internal/api/api.go` (modify) | six `mux.HandleFunc` lines |

Test helpers in `internal/store/runs_test.go` are reused by `stats_test.go`; do Task 3 before Task 6.

Every commit message ends with:

```
Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>
```

---

### Task 1: Model types

**Files:**
- Create: `internal/model/runs.go`
- Test: `internal/model/runs_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/model/runs_test.go`:

```go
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

// Decision D9: run numbers never ride on the Task that lists and events carry.
func TestTaskHasNoRunFields(t *testing.T) {
	typ := reflect.TypeOf(Task{})
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		switch name {
		case "agent", "model", "effort", "run_stats", "runs", "usage":
			t.Errorf("Task must not carry %q (decision D9)", name)
		}
	}
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./internal/model -run 'RunStatsOf|TaskRunJSON|TaskHasNoRun' -v`
Expected: FAIL to compile (`undefined: TaskRun`, `AgentClaude`, `RunStats`…).

- [ ] **Step 3: Write the types**

Create `internal/model/runs.go`:

```go
package model

import "time"

// Agents that run tasks.
const (
	AgentClaude = "claude"
	AgentAgy    = "agy"
)

// Where a run's numbers came from (TaskRun.Source). RunSourceNone marks a task whose agent
// files were gone: it leaves the stats-pending list and is never listed or aggregated.
const (
	RunSourceClaudeCostState  = "claude-cost-state"
	RunSourceClaudeTranscript = "claude-transcript"
	RunSourceAgyGenMetadata   = "agy-gen-metadata"
	RunSourceNone             = "none"
)

// RunSources are the Source values a runner may post.
var RunSources = []string{RunSourceClaudeCostState, RunSourceClaudeTranscript, RunSourceAgyGenMetadata}

// Where a run's cost came from (TaskRun.CostSource).
const (
	CostSourceClaudeCode = "claude-code"
	CostSourcePriceTable = "price-table"
)

// Values of StatsFilter.GroupBy.
const (
	GroupByDay   = "day"
	GroupByWeek  = "week"
	GroupByModel = "model"
	GroupByAgent = "agent"
	GroupByApp   = "app"
)

// GroupBys are the GroupBy values GET /api/stats takes; "" means totals only.
var GroupBys = []string{GroupByDay, GroupByWeek, GroupByModel, GroupByAgent, GroupByApp}

// Values of the metric of GET /api/stats/top.
const (
	MetricCost        = "cost"
	MetricTokens      = "tokens"
	MetricOutput      = "output"
	MetricPeakContext = "peak_context"
	MetricDuration    = "duration"
)

// TopMetrics are the metrics GET /api/stats/top takes.
var TopMetrics = []string{MetricCost, MetricTokens, MetricOutput, MetricPeakContext, MetricDuration}

// TaskRunUsage is the tokens of one model inside one run: a session mixes models (the main
// thread, subagents, side calls).
type TaskRunUsage struct {
	Model             string   `json:"model"`
	InputTokens       int64    `json:"input_tokens"`
	OutputTokens      int64    `json:"output_tokens"`
	CacheReadTokens   int64    `json:"cache_read_tokens"`
	CacheWriteTokens  int64    `json:"cache_write_tokens"`
	APICalls          int      `json:"api_calls"` // 0 when only cost-state knew the model
	PeakContextTokens int64    `json:"peak_context_tokens"`
	CostUSD           *float64 `json:"cost_usd"` // nil = unknown
}

// TaskRun is one agent session of a task. The runner posts it; the server numbers Attempt and
// sets ID, TaskID and CollectedAt.
type TaskRun struct {
	ID                int64          `json:"id"`
	TaskID            int64          `json:"task_id"`
	Attempt           int            `json:"attempt"` // 1, 2… in StartedAt order
	Agent             string         `json:"agent"`   // AgentClaude | AgentAgy
	Source            string         `json:"source"`  // RunSource*
	SourceRef         string         `json:"source_ref"`
	ModelRequested    string         `json:"model_requested"`
	EffortRequested   string         `json:"effort_requested"`
	Model             string         `json:"model"`
	Effort            string         `json:"effort"`
	InputTokens       int64          `json:"input_tokens"`
	OutputTokens      int64          `json:"output_tokens"` // includes thinking
	ThinkingTokens    int64          `json:"thinking_tokens"`
	CacheReadTokens   int64          `json:"cache_read_tokens"`
	CacheWriteTokens  int64          `json:"cache_write_tokens"`
	APICalls          int            `json:"api_calls"`
	Subagents         int            `json:"subagents"`
	PeakContextTokens int64          `json:"peak_context_tokens"`
	ContextWindow     int64          `json:"context_window"` // 0 = unknown
	CostUSD           *float64       `json:"cost_usd"`       // nil = unknown
	CostSource        string         `json:"cost_source"`    // CostSource* or ""
	APIDurationMS     *int64         `json:"api_duration_ms"`
	StartedAt         time.Time      `json:"started_at"`
	EndedAt           time.Time      `json:"ended_at"`
	Complete          bool           `json:"complete"`
	CollectedAt       time.Time      `json:"collected_at"`
	Usage             []TaskRunUsage `json:"usage"`
}

// RunStats is the compact summary of a task's runs. Only the stats routes return it; Task
// never carries it (decision D9).
type RunStats struct {
	Agent             string   `json:"agent"`
	Model             string   `json:"model"`
	Effort            string   `json:"effort"`
	TotalTokens       int64    `json:"total_tokens"` // input + output + cache read + cache write
	OutputTokens      int64    `json:"output_tokens"`
	PeakContextTokens int64    `json:"peak_context_tokens"`
	ContextWindow     int64    `json:"context_window"` // of the run with the highest peak
	CostUSD           *float64 `json:"cost_usd"`       // nil when no run knows its cost
	DurationMS        int64    `json:"duration_ms"`
	Runs              int      `json:"runs"`
}

// RunStatsOf sums a task's runs. Agent, Model and Effort come from the main run: the one with
// the most API calls (the first on a tie).
func RunStatsOf(runs []TaskRun) RunStats {
	var out RunStats
	var main *TaskRun
	var cost float64
	var known bool
	for i := range runs {
		r := &runs[i]
		if main == nil || r.APICalls > main.APICalls {
			main = r
		}
		out.TotalTokens += r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheWriteTokens
		out.OutputTokens += r.OutputTokens
		if r.PeakContextTokens > out.PeakContextTokens || out.Runs == 0 {
			out.PeakContextTokens, out.ContextWindow = r.PeakContextTokens, r.ContextWindow
		}
		if r.CostUSD != nil {
			cost += *r.CostUSD
			known = true
		}
		out.DurationMS += r.EndedAt.Sub(r.StartedAt).Milliseconds()
		out.Runs++
	}
	if known {
		out.CostUSD = &cost
	}
	if main != nil {
		out.Agent, out.Model, out.Effort = main.Agent, main.Model, main.Effort
	}
	return out
}

// PutRunsRequest is the body of PUT /api/tasks/{id}/runs: runs to upsert, or None to mark a
// task whose agent files were gone. Exactly one of the two.
type PutRunsRequest struct {
	Runs []TaskRun `json:"runs,omitempty"`
	None bool      `json:"none,omitempty"`
}

// StatsFilter narrows the stats routes. Zero values mean no filter. A run counts when its
// StartedAt is in [From, To).
type StatsFilter struct {
	From, To  time.Time
	App       string
	ProjectID *int64
	Agent     string
	Model     string
	GroupBy   string // GroupBy*, or "" for totals only
}

// StatsGroup is one row of GET /api/stats (Key set), or its totals (Key empty).
type StatsGroup struct {
	Key               string   `json:"key,omitempty"`
	Tasks             int      `json:"tasks"`
	InputTokens       int64    `json:"input_tokens"`
	OutputTokens      int64    `json:"output_tokens"`
	CacheReadTokens   int64    `json:"cache_read_tokens"`
	CacheWriteTokens  int64    `json:"cache_write_tokens"`
	CostUSD           *float64 `json:"cost_usd"`
	MedianPeakContext int64    `json:"median_peak_context"`
	MaxPeakContext    int64    `json:"max_peak_context"`
}

// StatsResponse is the body of GET /api/stats. Groups is never null.
type StatsResponse struct {
	Totals StatsGroup   `json:"totals"`
	Groups []StatsGroup `json:"groups"`
}

// TaskRef is the part of a task the stats lists show.
type TaskRef struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	App          string `json:"app"`
	ProjectTitle string `json:"project_title,omitempty"`
}

// TopTask is one row of GET /api/stats/top.
type TopTask struct {
	Task     TaskRef  `json:"task"`
	RunStats RunStats `json:"run_stats"`
}

// StatsTask is one row of GET /api/stats/tasks.
type StatsTask struct {
	Task        TaskRef    `json:"task"`
	RunStats    RunStats   `json:"run_stats"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

// StatsTasksPage is the body of GET /api/stats/tasks. Total counts every match, not only this page.
type StatsTasksPage struct {
	Tasks []StatsTask `json:"tasks"`
	Total int         `json:"total"`
}
```


- [ ] **Step 4: Run the test to verify it passes**

Run: `gofmt -l internal/model; go test ./internal/model -v`
Expected: `gofmt` prints nothing; all model tests PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/model/runs.go internal/model/runs_test.go
git commit -m "model: TaskRun, RunStats and the stats request/response types"
```

---

### Task 2: `tasks.agent/model/effort` and the claim request

**Files:**
- Modify: `internal/model/model.go` (`ClaimRequest` ~line 710, `TransitionRequest` ~line 346)
- Modify: `internal/lifecycle/lifecycle.go` (`ClaimArgs` ~line 112)
- Modify: `internal/store/tasks.go` (`addTaskColumns` ~line 117)
- Modify: `internal/store/fire.go` (`OnClaim` ~line 183)
- Modify: `internal/api/transitions.go` (`transitionArgs`)
- Create: `internal/store/runs.go` (only `taskLaunch` here; the rest comes in Task 3)
- Test: `internal/store/runs_test.go`, `internal/api/runs_test.go`

- [ ] **Step 1: Write the failing store tests**

Create `internal/store/runs_test.go`:

```go
package store

import (
	"path/filepath"
	"testing"

	"claudio/internal/model"
)

// queuedTask creates a task that is queued and ready to be claimed.
func queuedTask(t *testing.T, s *Store, app string) model.Task {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: app, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	if task, err = s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestClaimStoresAgentModelEffort(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: "/w", Branch: "b",
		TmuxSession: "claude-task-1-x", Agent: "claude", Model: "opus", Effort: "medium"}); err != nil {
		t.Fatal(err)
	}
	agent, mdl, effort, err := s.taskLaunch(task.ID)
	if err != nil || agent != "claude" || mdl != "opus" || effort != "medium" {
		t.Fatalf("taskLaunch = %q %q %q, %v", agent, mdl, effort, err)
	}
}

func TestClaimWithoutAgentLeavesColumnsEmpty(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s"}); err != nil {
		t.Fatal(err)
	}
	agent, mdl, effort, err := s.taskLaunch(task.ID)
	if err != nil || agent != "" || mdl != "" || effort != "" {
		t.Fatalf("taskLaunch = %q %q %q, %v; an old runner sends none", agent, mdl, effort, err)
	}
}

func TestTaskColumnsMigrationIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Make it look like a database from before this change.
	for _, c := range []string{"agent", "model", "effort"} {
		if _, err := s.db.Exec(`ALTER TABLE tasks DROP COLUMN ` + c); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	for i := 0; i < 2; i++ { // the first open adds them, the second must not fail
		s, err = Open(path)
		if err != nil {
			t.Fatalf("open #%d: %v", i+1, err)
		}
		cols, err := s.columns("tasks")
		if err != nil || !cols["agent"] || !cols["model"] || !cols["effort"] {
			t.Fatalf("open #%d: columns %v, %v", i+1, cols, err)
		}
		s.Close()
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/store -run 'ClaimStores|ClaimWithoutAgent|TaskColumnsMigration' -v`
Expected: FAIL to compile (`unknown field Agent in struct literal of type model.ClaimRequest`, `s.taskLaunch undefined`).

- [ ] **Step 3: Add the fields**

In `internal/model/model.go`, `ClaimRequest`:

```go
type ClaimRequest struct {
	RunnerMachine string `json:"runner_machine"`
	WorktreePath  string `json:"worktree_path"`
	Branch        string `json:"branch"`
	TmuxSession   string `json:"tmux_session"`
	Agent         string `json:"agent,omitempty"`  // AgentClaude | AgentAgy; "" from a runner that predates run statistics
	Model         string `json:"model,omitempty"`  // what the runner passed as --model; "" = the agent's default
	Effort        string `json:"effort,omitempty"` // what the runner passed as effort
}
```

In `TransitionRequest`, after `TmuxSession`, add the same three fields:

```go
	Agent         string `json:"agent,omitempty"`  // claim only; see ClaimRequest
	Model         string `json:"model,omitempty"`  // claim only
	Effort        string `json:"effort,omitempty"` // claim only
```

In `internal/lifecycle/lifecycle.go`, `ClaimArgs` must have the same fields in the same order as `ClaimRequest` (`store.ClaimTask` and `claimTask` convert with `lifecycle.ClaimArgs(req)`):

```go
type ClaimArgs struct {
	RunnerMachine string
	WorktreePath  string
	Branch        string
	TmuxSession   string
	Agent         string
	Model         string
	Effort        string
}
```

In `internal/api/transitions.go`, replace the `a.Claim = ...` assignment:

```go
		if req.Agent != "" && req.Agent != model.AgentClaude && req.Agent != model.AgentAgy {
			return a, fmt.Errorf("%w: agent must be %s or %s", errMissingArgs, model.AgentClaude, model.AgentAgy)
		}
		a.Claim = lifecycle.ClaimArgs{RunnerMachine: req.RunnerMachine, WorktreePath: req.WorktreePath,
			Branch: req.Branch, TmuxSession: req.TmuxSession, Agent: req.Agent, Model: req.Model, Effort: req.Effort}
```

In `internal/store/tasks.go` `addTaskColumns`, append to the list:

```go
		{"agent", "TEXT NOT NULL DEFAULT ''"},  // claim: claude | agy
		{"model", "TEXT NOT NULL DEFAULT ''"},  // claim: the --model the runner passed
		{"effort", "TEXT NOT NULL DEFAULT ''"}, // claim: the effort the runner passed
```

(Do **not** add them to `queryTasks`: `model.Task` must not change.)

In `internal/store/fire.go`, replace `OnClaim`:

```go
func (h *fireHooks) OnClaim(_ context.Context, a lifecycle.ClaimArgs) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET runner_machine=?, worktree_path=?, branch=?, tmux_session=?, agent=?, model=?, effort=?, started_at=? WHERE id=?`,
		a.RunnerMachine, a.WorktreePath, a.Branch, a.TmuxSession, a.Agent, a.Model, a.Effort, h.tx.Now().UnixMilli(), h.before.ID)
	return err
}
```

Create `internal/store/runs.go`:

```go
package store

// taskLaunch returns what the runner recorded at claim: the agent, and the model and effort it
// asked for. Empty for a task claimed by a runner that predates run statistics.
func (s *Store) taskLaunch(id int64) (agent, model, effort string, err error) {
	err = s.db.QueryRow(`SELECT agent, model, effort FROM tasks WHERE id=?`, id).Scan(&agent, &model, &effort)
	return
}
```

- [ ] **Step 4: Write the API test**

Create `internal/api/runs_test.go` (more is added in Task 5):

```go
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
```

- [ ] **Step 5: Run everything it touches**

Run: `gofmt -l internal; go build ./... && go test ./internal/model ./internal/lifecycle ./internal/store ./internal/api -v -run 'Claim|TaskColumns|Lifecycle|Task' 2>&1 | tail -30`
Expected: PASS. If `go build` complains that `lifecycle.ClaimArgs(req)` cannot convert, the field order or types of `ClaimArgs` and `ClaimRequest` differ: make them identical.

- [ ] **Step 6: Commit**

```bash
git add internal/model/model.go internal/lifecycle/lifecycle.go internal/store/tasks.go internal/store/fire.go internal/store/runs.go internal/store/runs_test.go internal/api/transitions.go internal/api/runs_test.go
git commit -m "Record agent, model and effort at claim on the tasks row, not on Task"
```

---

### Task 3: `task_runs` schema, upsert, list, none mark

**Files:**
- Modify: `internal/store/runs.go`
- Modify: `internal/store/tasks.go` (`migrateTasks`, `DeleteTask` ~line 542)
- Test: `internal/store/runs_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/store/runs_test.go` (add `"errors"` and `"time"` to its imports):

```go
func f64(v float64) *float64 { return &v }

// claudeRun is a finished Claude run; usage rows decide its token totals.
func claudeRun(ref string, start time.Time, usage ...model.TaskRunUsage) model.TaskRun {
	return model.TaskRun{Agent: model.AgentClaude, Source: model.RunSourceClaudeCostState, SourceRef: ref,
		Model: "claude-opus-5-5", Effort: "medium", APICalls: 5, PeakContextTokens: 80000, ContextWindow: 1000000,
		CostUSD: f64(2.0), CostSource: model.CostSourceClaudeCode,
		StartedAt: start, EndedAt: start.Add(10 * time.Minute), Complete: true, Usage: usage}
}

func opusUsage() model.TaskRunUsage {
	return model.TaskRunUsage{Model: "claude-opus-5-5", InputTokens: 10, OutputTokens: 100,
		CacheReadTokens: 1000, CacheWriteTokens: 50, APICalls: 5, PeakContextTokens: 80000, CostUSD: f64(1.5)}
}

func sonnetUsage() model.TaskRunUsage {
	return model.TaskRunUsage{Model: "claude-sonnet-5-5", InputTokens: 5, OutputTokens: 50,
		CacheReadTokens: 500, PeakContextTokens: 30000, CostUSD: f64(0.5)}
}

// setStatus forces a task's status and completion time, skipping the lifecycle.
func setStatus(t *testing.T, s *Store, id int64, status string, completed time.Time) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE tasks SET status=?, completed_at=? WHERE id=?`, status, completed.UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
}

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func TestUpsertTaskRunsStoresRunAndSumsUsage(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s", Agent: "claude", Model: "opus", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	run := claudeRun("sess-1", t0, opusUsage(), sonnetUsage())
	run.InputTokens = 999 // the server overwrites token totals with the usage sums
	got, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{run})
	if err != nil || len(got) != 1 {
		t.Fatalf("upsert: %v, %d runs", err, len(got))
	}
	r := got[0]
	if r.TaskID != task.ID || r.Attempt != 1 || r.InputTokens != 15 || r.OutputTokens != 150 ||
		r.CacheReadTokens != 1500 || r.CacheWriteTokens != 50 {
		t.Fatalf("run totals: %+v", r)
	}
	if r.ModelRequested != "opus" || r.EffortRequested != "high" {
		t.Fatalf("requested not filled from the task: %q %q", r.ModelRequested, r.EffortRequested)
	}
	if len(r.Usage) != 2 || r.Usage[0].Model != "claude-opus-5-5" || *r.Usage[1].CostUSD != 0.5 {
		t.Fatalf("usage: %+v", r.Usage)
	}
	if r.CostUSD == nil || *r.CostUSD != 2.0 || !r.Complete || !r.StartedAt.Equal(t0) || r.CollectedAt.IsZero() {
		t.Fatalf("scalars: %+v", r)
	}
}

func TestUpsertTaskRunsIsIdempotentAndReplacesUsage(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun("sess-1", t0, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	again := claudeRun("sess-1", t0, opusUsage()) // the sonnet row is gone now
	again.Complete = false
	got, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{again})
	if err != nil || len(got) != 1 {
		t.Fatalf("second upsert: %v, %d runs", err, len(got))
	}
	if len(got[0].Usage) != 1 || got[0].CacheReadTokens != 1000 || got[0].Complete {
		t.Fatalf("not replaced: %+v", got[0])
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM task_run_usage`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("task_run_usage rows = %d, %v; want 1", n, err)
	}
}

func TestUpsertTaskRunsNumbersAttemptsByStart(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	late := claudeRun("late", t0.Add(time.Hour), opusUsage())
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{late}); err != nil {
		t.Fatal(err)
	}
	got, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun("early", t0, opusUsage())})
	if err != nil || len(got) != 2 {
		t.Fatalf("upsert: %v, %d runs", err, len(got))
	}
	if got[0].SourceRef != "early" || got[0].Attempt != 1 || got[1].SourceRef != "late" || got[1].Attempt != 2 {
		t.Fatalf("attempts: %+v", got)
	}
}

func TestUpsertTaskRunsValidates(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	bad := map[string]func(*model.TaskRun){
		"agent":     func(r *model.TaskRun) { r.Agent = "gpt" },
		"source":    func(r *model.TaskRun) { r.Source = "none" },
		"source_ref": func(r *model.TaskRun) { r.SourceRef = " " },
		"times":     func(r *model.TaskRun) { r.EndedAt = r.StartedAt.Add(-time.Second) },
		"negative":  func(r *model.TaskRun) { r.OutputTokens = -1 },
		"usage":     func(r *model.TaskRun) { r.Usage = []model.TaskRunUsage{{Model: ""}} },
	}
	for name, mutate := range bad {
		r := claudeRun("x", t0, opusUsage())
		mutate(&r)
		if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{r}); !errors.Is(err, ErrInvalidRun) {
			t.Errorf("%s: err = %v, want ErrInvalidRun", name, err)
		}
	}
	if _, err := s.UpsertTaskRuns(9999, []model.TaskRun{claudeRun("x", t0)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown task: %v, want ErrNotFound", err)
	}
}

func TestMarkRunsNone(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if err := s.MarkRunsNone(task.ID); err != nil {
		t.Fatal(err)
	}
	if runs, err := s.ListTaskRuns(task.ID); err != nil || len(runs) != 0 {
		t.Fatalf("a none mark is never listed: %v, %v", runs, err)
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM task_runs WHERE task_id=? AND source='none' AND complete=1`, task.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("none rows = %d, want 1", n)
	}
	if err := s.MarkRunsNone(task.ID); err != nil { // twice is fine
		t.Fatal(err)
	}
	// A real run replaces the mark.
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun("s", t0, opusUsage())}); err != nil {
		t.Fatal(err)
	}
	s.db.QueryRow(`SELECT COUNT(*) FROM task_runs WHERE task_id=? AND source='none'`, task.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("none rows after a real run = %d, want 0", n)
	}
	// And a none posted afterwards changes nothing.
	if err := s.MarkRunsNone(task.ID); err != nil {
		t.Fatal(err)
	}
	s.db.QueryRow(`SELECT COUNT(*) FROM task_runs WHERE task_id=?`, task.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("rows = %d, want only the real run", n)
	}
	if err := s.MarkRunsNone(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
}

func TestListTaskRunsUnknownTask(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.ListTaskRuns(42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	task := queuedTask(t, s, "claudio")
	runs, err := s.ListTaskRuns(task.ID)
	if err != nil || runs == nil || len(runs) != 0 {
		t.Fatalf("a task without runs lists []: %#v, %v", runs, err)
	}
}

func TestDeleteTaskRemovesItsRuns(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun("s", t0, opusUsage())}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTask(task.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	var runs, usage int
	s.db.QueryRow(`SELECT COUNT(*) FROM task_runs`).Scan(&runs)
	s.db.QueryRow(`SELECT COUNT(*) FROM task_run_usage`).Scan(&usage)
	if runs != 0 || usage != 0 {
		t.Fatalf("left behind: %d runs, %d usage rows", runs, usage)
	}
}
```

(`gofmt -w` aligns the map literal in `TestUpsertTaskRunsValidates`.) If `DeleteTask` has a different signature, check `internal/store/tasks.go` near line 520 and adapt the call in this test only.

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/store -run 'UpsertTaskRuns|MarkRunsNone|ListTaskRuns|DeleteTaskRemoves' -v`
Expected: FAIL to compile (`s.UpsertTaskRuns undefined`, `ErrInvalidRun undefined`…).

- [ ] **Step 3: Implement**

Replace `internal/store/runs.go` with (this keeps `taskLaunch` from Task 2):

```go
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"claudio/internal/model"
)

// ErrInvalidRun is returned by UpsertTaskRuns for a run that fails validation.
var ErrInvalidRun = errors.New("invalid run")

// runSchema holds the per-run statistics. Timestamps are Unix milliseconds. task_runs rows
// reference tasks (DeleteTask removes them first); usage rows go with their run.
const runSchema = `
CREATE TABLE IF NOT EXISTS task_runs (
	id                  INTEGER PRIMARY KEY,
	task_id             INTEGER NOT NULL REFERENCES tasks(id),
	attempt             INTEGER NOT NULL,
	agent               TEXT NOT NULL,
	source              TEXT NOT NULL,
	source_ref          TEXT NOT NULL,
	model_requested     TEXT NOT NULL DEFAULT '',
	effort_requested    TEXT NOT NULL DEFAULT '',
	model               TEXT NOT NULL DEFAULT '',
	effort              TEXT NOT NULL DEFAULT '',
	input_tokens        INTEGER NOT NULL DEFAULT 0,
	output_tokens       INTEGER NOT NULL DEFAULT 0,
	thinking_tokens     INTEGER NOT NULL DEFAULT 0,
	cache_read_tokens   INTEGER NOT NULL DEFAULT 0,
	cache_write_tokens  INTEGER NOT NULL DEFAULT 0,
	api_calls           INTEGER NOT NULL DEFAULT 0,
	subagents           INTEGER NOT NULL DEFAULT 0,
	peak_context_tokens INTEGER NOT NULL DEFAULT 0,
	context_window      INTEGER NOT NULL DEFAULT 0,
	cost_usd            REAL,
	cost_source         TEXT NOT NULL DEFAULT '',
	api_duration_ms     INTEGER,
	started_at          INTEGER NOT NULL,
	ended_at            INTEGER NOT NULL,
	complete            INTEGER NOT NULL DEFAULT 0,
	collected_at        INTEGER NOT NULL,
	UNIQUE(task_id, source_ref)
);
CREATE INDEX IF NOT EXISTS task_runs_started ON task_runs(started_at);

CREATE TABLE IF NOT EXISTS task_run_usage (
	run_id              INTEGER NOT NULL REFERENCES task_runs(id) ON DELETE CASCADE,
	model               TEXT NOT NULL,
	input_tokens        INTEGER NOT NULL DEFAULT 0,
	output_tokens       INTEGER NOT NULL DEFAULT 0,
	cache_read_tokens   INTEGER NOT NULL DEFAULT 0,
	cache_write_tokens  INTEGER NOT NULL DEFAULT 0,
	api_calls           INTEGER NOT NULL DEFAULT 0,
	peak_context_tokens INTEGER NOT NULL DEFAULT 0,
	cost_usd            REAL,
	PRIMARY KEY (run_id, model)
);
`

// taskLaunch returns what the runner recorded at claim: the agent, and the model and effort it
// asked for. Empty for a task claimed by a runner that predates run statistics.
func (s *Store) taskLaunch(id int64) (agent, model, effort string, err error) {
	err = s.db.QueryRow(`SELECT agent, model, effort FROM tasks WHERE id=?`, id).Scan(&agent, &model, &effort)
	return
}

func validateRun(r model.TaskRun) error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrInvalidRun, fmt.Sprintf(format, a...))
	}
	if r.Agent != model.AgentClaude && r.Agent != model.AgentAgy {
		return bad("agent must be %s or %s, got %q", model.AgentClaude, model.AgentAgy, r.Agent)
	}
	if !slices.Contains(model.RunSources, r.Source) {
		return bad("source must be one of %v, got %q", model.RunSources, r.Source)
	}
	if strings.TrimSpace(r.SourceRef) == "" {
		return bad("source_ref required")
	}
	if r.StartedAt.IsZero() || r.EndedAt.Before(r.StartedAt) {
		return bad("started_at is required and ended_at may not be before it")
	}
	counts := []int64{r.InputTokens, r.OutputTokens, r.ThinkingTokens, r.CacheReadTokens, r.CacheWriteTokens,
		int64(r.APICalls), int64(r.Subagents), r.PeakContextTokens, r.ContextWindow}
	for _, u := range r.Usage {
		if strings.TrimSpace(u.Model) == "" {
			return bad("usage rows need a model")
		}
		counts = append(counts, u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens,
			int64(u.APICalls), u.PeakContextTokens)
	}
	for _, c := range counts {
		if c < 0 {
			return bad("counts may not be negative")
		}
	}
	return nil
}

// UpsertTaskRuns stores runs of a task by (task_id, source_ref), replacing their usage rows,
// then renumbers the task's attempts in started_at order and returns all its runs. A run with
// usage rows gets its token totals from them. ModelRequested and EffortRequested default to
// what the task recorded at claim. A "none" mark the task had is dropped. ErrNotFound for an
// unknown task, ErrInvalidRun for a run that fails validation (nothing is stored then).
func (s *Store) UpsertTaskRuns(taskID int64, runs []model.TaskRun) ([]model.TaskRun, error) {
	for _, r := range runs {
		if err := validateRun(r); err != nil {
			return nil, err
		}
	}
	err := s.inTx(func(tx *Store) error {
		if _, err := tx.GetTask(taskID); err != nil {
			return err
		}
		_, reqModel, reqEffort, err := tx.taskLaunch(taskID)
		if err != nil {
			return err
		}
		now := tx.Now().UnixMilli()
		if _, err := tx.db.Exec(`DELETE FROM task_runs WHERE task_id=? AND source=?`, taskID, model.RunSourceNone); err != nil {
			return err
		}
		for _, r := range runs {
			if len(r.Usage) > 0 {
				r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens = 0, 0, 0, 0
				for _, u := range r.Usage {
					r.InputTokens += u.InputTokens
					r.OutputTokens += u.OutputTokens
					r.CacheReadTokens += u.CacheReadTokens
					r.CacheWriteTokens += u.CacheWriteTokens
				}
			}
			if r.ModelRequested == "" {
				r.ModelRequested = reqModel
			}
			if r.EffortRequested == "" {
				r.EffortRequested = reqEffort
			}
			if _, err := tx.db.Exec(`INSERT INTO task_runs(task_id, attempt, agent, source, source_ref,
				model_requested, effort_requested, model, effort, input_tokens, output_tokens, thinking_tokens,
				cache_read_tokens, cache_write_tokens, api_calls, subagents, peak_context_tokens, context_window,
				cost_usd, cost_source, api_duration_ms, started_at, ended_at, complete, collected_at)
				VALUES(?,0,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
				ON CONFLICT(task_id, source_ref) DO UPDATE SET agent=excluded.agent, source=excluded.source,
				model_requested=excluded.model_requested, effort_requested=excluded.effort_requested,
				model=excluded.model, effort=excluded.effort, input_tokens=excluded.input_tokens,
				output_tokens=excluded.output_tokens, thinking_tokens=excluded.thinking_tokens,
				cache_read_tokens=excluded.cache_read_tokens, cache_write_tokens=excluded.cache_write_tokens,
				api_calls=excluded.api_calls, subagents=excluded.subagents,
				peak_context_tokens=excluded.peak_context_tokens, context_window=excluded.context_window,
				cost_usd=excluded.cost_usd, cost_source=excluded.cost_source, api_duration_ms=excluded.api_duration_ms,
				started_at=excluded.started_at, ended_at=excluded.ended_at, complete=excluded.complete,
				collected_at=excluded.collected_at`,
				taskID, r.Agent, r.Source, r.SourceRef, r.ModelRequested, r.EffortRequested, r.Model, r.Effort,
				r.InputTokens, r.OutputTokens, r.ThinkingTokens, r.CacheReadTokens, r.CacheWriteTokens,
				r.APICalls, r.Subagents, r.PeakContextTokens, r.ContextWindow, r.CostUSD, r.CostSource,
				r.APIDurationMS, r.StartedAt.UnixMilli(), r.EndedAt.UnixMilli(), r.Complete, now); err != nil {
				return err
			}
			var runID int64
			if err := tx.db.QueryRow(`SELECT id FROM task_runs WHERE task_id=? AND source_ref=?`, taskID, r.SourceRef).Scan(&runID); err != nil {
				return err
			}
			if _, err := tx.db.Exec(`DELETE FROM task_run_usage WHERE run_id=?`, runID); err != nil {
				return err
			}
			for _, u := range r.Usage {
				if _, err := tx.db.Exec(`INSERT INTO task_run_usage(run_id, model, input_tokens, output_tokens,
					cache_read_tokens, cache_write_tokens, api_calls, peak_context_tokens, cost_usd)
					VALUES(?,?,?,?,?,?,?,?,?)`, runID, u.Model, u.InputTokens, u.OutputTokens, u.CacheReadTokens,
					u.CacheWriteTokens, u.APICalls, u.PeakContextTokens, u.CostUSD); err != nil {
					return err
				}
			}
		}
		return tx.renumberRuns(taskID)
	})
	if err != nil {
		return nil, err
	}
	return s.ListTaskRuns(taskID)
}

// renumberRuns sets attempt 1, 2… on a task's real runs in started_at order.
func (s *Store) renumberRuns(taskID int64) error {
	rows, err := s.db.Query(`SELECT id FROM task_runs WHERE task_id=? AND source!=? ORDER BY started_at, id`, taskID, model.RunSourceNone)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close() // the database has one connection: free it before writing
	for i, id := range ids {
		if _, err := s.db.Exec(`UPDATE task_runs SET attempt=? WHERE id=?`, i+1, id); err != nil {
			return err
		}
	}
	return nil
}

// MarkRunsNone records that a task's agent files were gone, so it leaves the stats-pending list.
// It does nothing when the task already has a real run. ErrNotFound for an unknown task.
func (s *Store) MarkRunsNone(taskID int64) error {
	return s.inTx(func(tx *Store) error {
		if _, err := tx.GetTask(taskID); err != nil {
			return err
		}
		var real int
		if err := tx.db.QueryRow(`SELECT COUNT(*) FROM task_runs WHERE task_id=? AND source!=?`, taskID, model.RunSourceNone).Scan(&real); err != nil {
			return err
		}
		if real > 0 {
			return nil
		}
		now := tx.Now().UnixMilli()
		_, err := tx.db.Exec(`INSERT INTO task_runs(task_id, attempt, agent, source, source_ref, started_at, ended_at, complete, collected_at)
			VALUES(?,0,'',?,?,?,?,1,?)
			ON CONFLICT(task_id, source_ref) DO UPDATE SET collected_at=excluded.collected_at`,
			taskID, model.RunSourceNone, model.RunSourceNone, now, now, now)
		return err
	})
}

// ListTaskRuns returns a task's runs with their usage rows, oldest first; [] when it has none.
// ErrNotFound when the task does not exist.
func (s *Store) ListTaskRuns(taskID int64) ([]model.TaskRun, error) {
	if _, err := s.GetTask(taskID); err != nil {
		return nil, err
	}
	return s.loadRuns(`WHERE r.task_id=? AND r.source!='none'`, taskID)
}

// loadRuns reads task_runs (alias r) matching where, oldest first, with their usage rows.
// where must be a WHERE clause on r only. The result is never nil.
func (s *Store) loadRuns(where string, args ...any) ([]model.TaskRun, error) {
	rows, err := s.db.Query(`SELECT r.id, r.task_id, r.attempt, r.agent, r.source, r.source_ref, r.model_requested,
		r.effort_requested, r.model, r.effort, r.input_tokens, r.output_tokens, r.thinking_tokens,
		r.cache_read_tokens, r.cache_write_tokens, r.api_calls, r.subagents, r.peak_context_tokens,
		r.context_window, r.cost_usd, r.cost_source, r.api_duration_ms, r.started_at, r.ended_at,
		r.complete, r.collected_at FROM task_runs r `+where+` ORDER BY r.started_at, r.id`, args...)
	if err != nil {
		return nil, err
	}
	out := []model.TaskRun{}
	byID := map[int64]int{}
	for rows.Next() {
		var r model.TaskRun
		var cost sql.NullFloat64
		var apiMS sql.NullInt64
		var started, ended, collected int64
		if err := rows.Scan(&r.ID, &r.TaskID, &r.Attempt, &r.Agent, &r.Source, &r.SourceRef, &r.ModelRequested,
			&r.EffortRequested, &r.Model, &r.Effort, &r.InputTokens, &r.OutputTokens, &r.ThinkingTokens,
			&r.CacheReadTokens, &r.CacheWriteTokens, &r.APICalls, &r.Subagents, &r.PeakContextTokens,
			&r.ContextWindow, &cost, &r.CostSource, &apiMS, &started, &ended, &r.Complete, &collected); err != nil {
			rows.Close()
			return nil, err
		}
		if cost.Valid {
			r.CostUSD = &cost.Float64
		}
		if apiMS.Valid {
			r.APIDurationMS = &apiMS.Int64
		}
		r.StartedAt, r.EndedAt, r.CollectedAt = time.UnixMilli(started), time.UnixMilli(ended), time.UnixMilli(collected)
		r.Usage = []model.TaskRunUsage{}
		byID[r.ID] = len(out)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(out) == 0 {
		return out, nil
	}
	urows, err := s.db.Query(`SELECT u.run_id, u.model, u.input_tokens, u.output_tokens, u.cache_read_tokens,
		u.cache_write_tokens, u.api_calls, u.peak_context_tokens, u.cost_usd
		FROM task_run_usage u JOIN task_runs r ON r.id=u.run_id `+where+` ORDER BY u.run_id, u.model`, args...)
	if err != nil {
		return nil, err
	}
	defer urows.Close()
	for urows.Next() {
		var runID int64
		var u model.TaskRunUsage
		var cost sql.NullFloat64
		if err := urows.Scan(&runID, &u.Model, &u.InputTokens, &u.OutputTokens, &u.CacheReadTokens,
			&u.CacheWriteTokens, &u.APICalls, &u.PeakContextTokens, &cost); err != nil {
			return nil, err
		}
		if cost.Valid {
			u.CostUSD = &cost.Float64
		}
		i := byID[runID]
		out[i].Usage = append(out[i].Usage, u)
	}
	return out, urows.Err()
}
```

In `internal/store/tasks.go` `migrateTasks`, right after the `fixSchema` block add:

```go
	if _, err := s.db.Exec(runSchema); err != nil {
		return fmt.Errorf("run schema: %w", err)
	}
```

In `DeleteTask`, before the `DELETE FROM task_transitions` statement (~line 542) add:

```go
	if _, err := tx.Exec(`DELETE FROM task_runs WHERE task_id=?`, id); err != nil { // usage rows cascade
		return model.Task{}, err
	}
```

- [ ] **Step 4: Run to verify it passes**

Run: `gofmt -w internal/store/runs_test.go && gofmt -l internal; go vet ./internal/store && go test ./internal/store -v 2>&1 | tail -30`
Expected: all store tests PASS, including the pre-existing ones (a regression in `migrate_test.go` means `runSchema` ran before `tasks` existed: it must run after `taskSchema`).

- [ ] **Step 5: Commit**

```bash
git add internal/store/runs.go internal/store/runs_test.go internal/store/tasks.go
git commit -m "store: task_runs and task_run_usage with idempotent upsert, list and none mark"
```

---

### Task 4: Pending selection and per-task `RunStats`

**Files:**
- Modify: `internal/store/runs.go`
- Test: `internal/store/runs_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/store/runs_test.go`:

```go
// claimedOn queues a task, claims it for machine and forces its status.
func claimedOn(t *testing.T, s *Store, machine, status string) model.Task {
	t.Helper()
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: machine, TmuxSession: "s", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, task.ID, status, t0)
	return task
}

func pendingIDs(t *testing.T, s *Store, machine string, limit int) []int64 {
	t.Helper()
	ts, err := s.PendingStatsTasks(machine, limit)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, tk := range ts {
		ids = append(ids, tk.ID)
	}
	return ids
}

func TestPendingStatsTasksSelection(t *testing.T) {
	s, _ := newStore(t)
	done := claimedOn(t, s, "PC", model.TaskStatusDone)
	cancelled := claimedOn(t, s, "PC", model.TaskStatusCancelled)
	claimedOn(t, s, "PC", model.TaskStatusRunning) // not finished: never pending
	claimedOn(t, s, "mac", model.TaskStatusDone)   // another machine's
	if got := pendingIDs(t, s, "PC", 10); len(got) != 2 || got[0] != done.ID || got[1] != cancelled.ID {
		t.Fatalf("pending = %v, want done and cancelled of PC in id order", got)
	}
	if got := pendingIDs(t, s, "PC", 1); len(got) != 1 || got[0] != done.ID {
		t.Fatalf("limit 1: %v", got)
	}
	// A complete run takes the task off the list.
	if _, err := s.UpsertTaskRuns(done.ID, []model.TaskRun{claudeRun("a", t0, opusUsage())}); err != nil {
		t.Fatal(err)
	}
	// A none mark does too.
	if err := s.MarkRunsNone(cancelled.ID); err != nil {
		t.Fatal(err)
	}
	if got := pendingIDs(t, s, "PC", 10); len(got) != 0 {
		t.Fatalf("pending after collecting = %v, want none", got)
	}
}

func TestPendingStatsTasksRetriesIncompleteRunsAfterAnHour(t *testing.T) {
	s, now := newStore(t)
	task := claimedOn(t, s, "PC", model.TaskStatusDone)
	open := claudeRun("a", t0, opusUsage())
	open.Complete = false
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{open}); err != nil {
		t.Fatal(err)
	}
	if got := pendingIDs(t, s, "PC", 10); len(got) != 0 {
		t.Fatalf("collected just now: %v, want none", got)
	}
	*now = now.Add(61 * time.Minute)
	if got := pendingIDs(t, s, "PC", 10); len(got) != 1 || got[0] != task.ID {
		t.Fatalf("an hour later: %v, want the task again", got)
	}
}

func TestPendingStatsTasksWaitsAnHourOnNeedsReview(t *testing.T) {
	s, now := newStore(t)
	task := claimedOn(t, s, "PC", model.TaskStatusNeedsReview)
	if _, err := s.db.Exec(`INSERT INTO task_transitions(task_id, "trigger", from_status, to_status, actor, created_at)
		VALUES(?, 'merge_failed', 'completing', 'needs_review', 'runner', ?)`, task.ID, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if got := pendingIDs(t, s, "PC", 10); len(got) != 0 {
		t.Fatalf("needs_review just now: %v, want none (the user may still be working in it)", got)
	}
	*now = now.Add(61 * time.Minute)
	if got := pendingIDs(t, s, "PC", 10); len(got) != 1 {
		t.Fatalf("needs_review idle > 1h: %v, want the task", got)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/store -run PendingStats -v`
Expected: FAIL to compile (`s.PendingStatsTasks undefined`).

- [ ] **Step 3: Implement**

Append to `internal/store/runs.go`:

```go
// PendingStatsTasks returns up to limit tasks that ran on machine and still need their usage
// collected, in id order: done, cancelled, or needs_review and idle for over an hour, with no
// complete run (a "none" mark counts as complete) and no run collected in the last hour.
func (s *Store) PendingStatsTasks(machine string, limit int) ([]model.Task, error) {
	hourAgo := s.Now().Add(-time.Hour).UnixMilli()
	ts, err := s.queryTasks(`WHERE t.runner_machine=? AND t.status IN ('done','cancelled','needs_review')
		AND (t.status!='needs_review' OR COALESCE((SELECT MAX(x.created_at) FROM task_transitions x WHERE x.task_id=t.id), 0) < ?)
		AND NOT EXISTS (SELECT 1 FROM task_runs r WHERE r.task_id=t.id AND (r.complete=1 OR r.collected_at > ?))
		ORDER BY t.id ASC LIMIT ?`, machine, hourAgo, hourAgo, limit)
	if err != nil {
		return nil, err
	}
	if ts == nil {
		ts = []model.Task{}
	}
	return ts, nil
}

// runStatsByTask returns model.RunStatsOf for each of the tasks that has a real run.
func (s *Store) runStatsByTask(ids []int64) (map[int64]model.RunStats, error) {
	out := map[int64]model.RunStats{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	runs, err := s.loadRuns(`WHERE r.source!='none' AND r.task_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	byTask := map[int64][]model.TaskRun{}
	for _, r := range runs {
		byTask[r.TaskID] = append(byTask[r.TaskID], r)
	}
	for id, rs := range byTask {
		out[id] = model.RunStatsOf(rs)
	}
	return out, nil
}
```

Add a test for `runStatsByTask` to `runs_test.go`:

```go
func TestRunStatsByTask(t *testing.T) {
	s, _ := newStore(t)
	a := queuedTask(t, s, "claudio")
	b := queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(a.ID, []model.TaskRun{claudeRun("a", t0, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	got, err := s.runStatsByTask([]int64{a.ID, b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[b.ID]; ok {
		t.Fatalf("a task without runs has no entry: %+v", got)
	}
	if rs := got[a.ID]; rs.Runs != 1 || rs.TotalTokens != 15+150+1500+50 || rs.Model != "claude-opus-5-5" || rs.Agent != "claude" {
		t.Fatalf("stats of a: %+v", rs)
	}
	if empty, err := s.runStatsByTask(nil); err != nil || len(empty) != 0 {
		t.Fatalf("no ids: %v, %v", empty, err)
	}
}
```

- [ ] **Step 4: Run to verify it passes**

Run: `gofmt -l internal; go vet ./internal/store && go test ./internal/store -v -run 'Pending|RunStatsByTask' 2>&1 | tail -20`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/store/runs.go internal/store/runs_test.go
git commit -m "store: stats-pending selection and per-task RunStats"
```

---

### Task 5: API routes `PUT/GET /api/tasks/{id}/runs` and `GET /api/runner/stats-pending`

**Files:**
- Create: `internal/api/runs.go`
- Modify: `internal/api/api.go` (route table)
- Test: `internal/api/runs_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/api/runs_test.go` (add imports `"bytes"`, `"time"`, `"claudio/internal/hub"` is not needed: `newCappedServer` returns the hub; `hub.Subscribe` returns `(<-chan model.Event, cancel)`):

```go
func f64(v float64) *float64 { return &v }

var apiT0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func apiRun(ref string, start time.Time) model.TaskRun {
	return model.TaskRun{Agent: model.AgentClaude, Source: model.RunSourceClaudeCostState, SourceRef: ref,
		Model: "claude-opus-5-5", Effort: "medium", APICalls: 5, PeakContextTokens: 80000, ContextWindow: 1000000,
		CostUSD: f64(2.0), CostSource: model.CostSourceClaudeCode, StartedAt: start, EndedAt: start.Add(10 * time.Minute),
		Complete: true, Usage: []model.TaskRunUsage{{Model: "claude-opus-5-5", InputTokens: 10, OutputTokens: 100,
			CacheReadTokens: 1000, CacheWriteTokens: 50, APICalls: 5, PeakContextTokens: 80000, CostUSD: f64(1.5)}}}
}

func putJSON(t *testing.T, url string, body any) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("PUT", url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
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
```

`getJSON(t, url, &v)` already exists in the `api` tests (used by `nextWork`). If the completion path above differs (the `merged` body, or `complete` refusing), look at `internal/api/legacy_test.go` and `tasks_page_test.go:markDone` for the working sequence and copy it; the point of the test is only "done task on machine PC appears in the list".

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/api -run 'TaskRuns|PutNone|PutRunsPublishes|StatsPendingRoute' -v`
Expected: FAIL (404 from the mux: routes do not exist).

- [ ] **Step 3: Implement**

Create `internal/api/runs.go`:

```go
package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"claudio/internal/model"
	"claudio/internal/store"
)

// maxStatsPending caps limit on GET /api/runner/stats-pending.
const maxStatsPending = 100

// putRuns serves PUT /api/tasks/{id}/runs for the runner: {"runs":[…]} upserts them, {"none":true}
// marks a task whose agent files were gone. It answers the task's runs, and publishes no event:
// no task view shows run data.
func (s *Server) putRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.PutRunsRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.None == (len(req.Runs) > 0) {
		writeErr(w, 422, `send either "runs" or "none": true`)
		return
	}
	var err error
	if req.None {
		err = s.Store.MarkRunsNone(id)
	} else {
		_, err = s.Store.UpsertTaskRuns(id, req.Runs)
	}
	s.writeRuns(w, id, err)
}

// getRuns serves GET /api/tasks/{id}/runs: the task's runs with usage, oldest first.
func (s *Server) getRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	s.writeRuns(w, id, nil)
}

// writeRuns answers err when it is one, else the task's runs.
func (s *Server) writeRuns(w http.ResponseWriter, id int64, err error) {
	if err == nil {
		var runs []model.TaskRun
		if runs, err = s.Store.ListTaskRuns(id); err == nil {
			writeJSON(w, 200, runs)
			return
		}
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidRun):
		writeErr(w, 422, err.Error())
	default:
		writeErr(w, 500, err.Error())
	}
}

// statsPending serves GET /api/runner/stats-pending?machine=&limit=: the tasks a runner should
// collect usage for (Store.PendingStatsTasks). limit defaults to 20.
func (s *Server) statsPending(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	machine := strings.TrimSpace(q.Get("machine"))
	if machine == "" {
		writeErr(w, 400, "machine required")
		return
	}
	limit := 20
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			writeErr(w, 400, "bad limit")
			return
		}
		limit = min(n, maxStatsPending)
	}
	ts, err := s.Store.PendingStatsTasks(machine, limit)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ts)
}
```

In `internal/api/api.go`, after the `POST /api/tasks/{id}/release` line add:

```go
	mux.HandleFunc("PUT /api/tasks/{id}/runs", s.putRuns)
	mux.HandleFunc("GET /api/tasks/{id}/runs", s.getRuns)
	mux.HandleFunc("GET /api/runner/stats-pending", s.statsPending)
```

- [ ] **Step 4: Run to verify it passes**

Run: `gofmt -l internal; go vet ./internal/api && go test ./internal/api -v 2>&1 | tail -30`
Expected: PASS (the whole `api` package, including older tests).

- [ ] **Step 5: Commit**

```bash
git add internal/api/runs.go internal/api/api.go internal/api/runs_test.go
git commit -m "api: PUT/GET /api/tasks/{id}/runs and GET /api/runner/stats-pending"
```

---

### Task 6: `Store.Stats` (aggregation and grouping)

**Files:**
- Create: `internal/store/stats.go`
- Test: `internal/store/stats_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/store/stats_test.go`. The fixture: task A (app `daisolar`, Claude, run on Sunday 2026-12-20 with opus and sonnet usage) and task B (app `claudio`, agy, run on Monday 2026-12-21, one model, unknown cost). Both are `done`.

```go
package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/model"
)

// statsFixture builds two done tasks. A: app daisolar, claude, started Sun 2026-12-20 10:00Z,
// opus (in 10, out 100, cache read 1000, write 50, peak 80000, $1.5) and sonnet (in 5, out 50,
// read 500, peak 30000, $0.5); run cost $2, peak 80000. B: app claudio, agy, started Mon
// 2026-12-21 09:00Z, model gemini-4-neon (in 20, out 200, read 2000, peak 40000), cost unknown.
func statsFixture(t *testing.T) (s *Store, a, b model.Task) {
	t.Helper()
	s, _ = newStore(t)
	a = queuedTask(t, s, "daisolar")
	b = queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(a.ID, []model.TaskRun{claudeRun("a1", t0, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	agy := model.TaskRun{Agent: model.AgentAgy, Source: model.RunSourceAgyGenMetadata, SourceRef: "conv-1",
		Model: "gemini-4-neon", APICalls: 18, PeakContextTokens: 40000, ContextWindow: 512000,
		StartedAt: start, EndedAt: start.Add(5 * time.Minute), Complete: true,
		Usage: []model.TaskRunUsage{{Model: "gemini-4-neon", InputTokens: 20, OutputTokens: 200, CacheReadTokens: 2000, APICalls: 18, PeakContextTokens: 40000}}}
	if _, err := s.UpsertTaskRuns(b.ID, []model.TaskRun{agy}); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, a.ID, model.TaskStatusDone, t0.Add(time.Hour))
	setStatus(t, s, b.ID, model.TaskStatusDone, start.Add(time.Hour))
	return s, a, b
}

func keys(gs []model.StatsGroup) []string {
	out := []string{}
	for _, g := range gs {
		out = append(out, g.Key)
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestStatsTotals(t *testing.T) {
	s, _, _ := statsFixture(t)
	got, err := s.Stats(model.StatsFilter{})
	if err != nil {
		t.Fatal(err)
	}
	tot := got.Totals
	if tot.Tasks != 2 || tot.InputTokens != 35 || tot.OutputTokens != 350 || tot.CacheReadTokens != 3500 || tot.CacheWriteTokens != 50 {
		t.Fatalf("totals: %+v", tot)
	}
	if tot.CostUSD == nil || *tot.CostUSD != 2.0 {
		t.Fatalf("cost: %v, want 2 (the unknown cost of B adds nothing)", tot.CostUSD)
	}
	if tot.MedianPeakContext != 60000 || tot.MaxPeakContext != 80000 {
		t.Fatalf("peaks: median %d max %d, want 60000 and 80000", tot.MedianPeakContext, tot.MaxPeakContext)
	}
	if got.Groups == nil || len(got.Groups) != 0 {
		t.Fatalf("without group_by, groups is []: %#v", got.Groups)
	}
}

func TestStatsGroupBy(t *testing.T) {
	s, _, _ := statsFixture(t)
	for _, c := range []struct {
		groupBy string
		want    []string
	}{
		{model.GroupByDay, []string{"2026-12-20", "2026-12-21"}},
		{model.GroupByWeek, []string{"2026-12-14", "2026-12-21"}}, // the 20th is a Sunday: its week starts Mon the 14th
		{model.GroupByAgent, []string{"agy", "claude"}},           // most tokens first
		{model.GroupByApp, []string{"claudio", "daisolar"}},
		{model.GroupByModel, []string{"gemini-4-neon", "claude-opus-5-5", "claude-sonnet-5-5"}},
	} {
		got, err := s.Stats(model.StatsFilter{GroupBy: c.groupBy})
		if err != nil {
			t.Fatalf("%s: %v", c.groupBy, err)
		}
		if !equalStrings(keys(got.Groups), c.want) {
			t.Errorf("group_by=%s keys %v, want %v", c.groupBy, keys(got.Groups), c.want)
		}
	}
	got, _ := s.Stats(model.StatsFilter{GroupBy: model.GroupByModel})
	opus := got.Groups[1]
	if opus.Tasks != 1 || opus.InputTokens != 10 || opus.CacheWriteTokens != 50 || *opus.CostUSD != 1.5 || opus.MaxPeakContext != 80000 {
		t.Fatalf("opus group: %+v (model grouping reads the usage rows)", opus)
	}
	if neon := got.Groups[0]; neon.CostUSD != nil {
		t.Fatalf("neon cost: %v, want nil (unknown)", *neon.CostUSD)
	}
}

func TestStatsFilters(t *testing.T) {
	s, _, _ := statsFixture(t)
	tasks := func(f model.StatsFilter) int {
		t.Helper()
		got, err := s.Stats(f)
		if err != nil {
			t.Fatal(err)
		}
		return got.Totals.Tasks
	}
	mon := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	if n := tasks(model.StatsFilter{From: mon}); n != 1 {
		t.Errorf("from monday: %d tasks, want 1", n)
	}
	if n := tasks(model.StatsFilter{To: mon}); n != 1 {
		t.Errorf("to monday (exclusive): %d tasks, want 1", n)
	}
	if n := tasks(model.StatsFilter{App: "claudio"}); n != 1 {
		t.Errorf("app: %d, want 1", n)
	}
	if n := tasks(model.StatsFilter{Agent: model.AgentAgy}); n != 1 {
		t.Errorf("agent: %d, want 1", n)
	}
	if n := tasks(model.StatsFilter{ProjectID: new(int64)}); n != 0 {
		t.Errorf("project 0: %d, want 0", n)
	}
	got, err := s.Stats(model.StatsFilter{Model: "claude-sonnet-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	tot := got.Totals
	if tot.Tasks != 1 || tot.InputTokens != 5 || tot.OutputTokens != 50 || *tot.CostUSD != 0.5 || tot.MaxPeakContext != 30000 {
		t.Fatalf("model filter reads that model's usage rows only: %+v", tot)
	}
}

func TestStatsIgnoresNoneMarksAndRejectsBadGroupBy(t *testing.T) {
	s, _, _ := statsFixture(t)
	c := queuedTask(t, s, "claudio")
	if err := s.MarkRunsNone(c.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.Stats(model.StatsFilter{})
	if err != nil || got.Totals.Tasks != 2 {
		t.Fatalf("none marks are not counted: %+v, %v", got.Totals, err)
	}
	if _, err := s.Stats(model.StatsFilter{GroupBy: "year"}); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("group_by=year: %v, want ErrInvalidFilter", err)
	}
}

func TestStatsMedianOfOddCount(t *testing.T) {
	s, _, _ := statsFixture(t)
	c := queuedTask(t, s, "claudio")
	run := claudeRun("c1", t0.Add(48*time.Hour), opusUsage())
	run.PeakContextTokens = 50000
	if _, err := s.UpsertTaskRuns(c.ID, []model.TaskRun{run}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Stats(model.StatsFilter{})
	if got.Totals.MedianPeakContext != 50000 { // 40000, 50000, 80000
		t.Fatalf("median = %d, want 50000", got.Totals.MedianPeakContext)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/store -run Stats -v`
Expected: FAIL to compile (`s.Stats undefined`, `ErrInvalidFilter undefined`).

- [ ] **Step 3: Implement**

Create `internal/store/stats.go`:

```go
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"claudio/internal/model"
)

// ErrInvalidFilter is returned by the stats methods for a group_by or metric they do not know.
var ErrInvalidFilter = errors.New("invalid stats filter")

// runConds are the WHERE conditions of f on task_runs (alias r) and tasks (alias t), without
// the model filter, which depends on whether the query reads run rows or usage rows. Real
// runs only: the "none" mark is never counted.
func runConds(f model.StatsFilter) (conds []string, args []any) {
	conds = []string{"r.source!='none'"}
	if !f.From.IsZero() {
		conds, args = append(conds, "r.started_at>=?"), append(args, f.From.UnixMilli())
	}
	if !f.To.IsZero() {
		conds, args = append(conds, "r.started_at<?"), append(args, f.To.UnixMilli())
	}
	if f.App != "" {
		conds, args = append(conds, "t.app=?"), append(args, f.App)
	}
	if f.ProjectID != nil {
		conds, args = append(conds, "t.project_id=?"), append(args, *f.ProjectID)
	}
	if f.Agent != "" {
		conds, args = append(conds, "r.agent=?"), append(args, f.Agent)
	}
	return conds, args
}

// statRow is one run (or one usage row of a run) that passed the filter.
type statRow struct {
	taskID                                      int64
	app, agent, model                           string
	started                                     time.Time
	input, output, cacheRead, cacheWrite, peak int64
	cost                                        sql.NullFloat64
}

// loadStatRows reads the rows Stats aggregates: usage rows when the filter or the grouping is
// by model (a run mixes models), run rows otherwise.
func (s *Store) loadStatRows(f model.StatsFilter) ([]statRow, error) {
	conds, args := runConds(f)
	var q string
	if f.Model != "" || f.GroupBy == model.GroupByModel {
		if f.Model != "" {
			conds, args = append(conds, "u.model=?"), append(args, f.Model)
		}
		q = `SELECT r.task_id, t.app, r.agent, u.model, r.started_at, u.input_tokens, u.output_tokens,
			u.cache_read_tokens, u.cache_write_tokens, u.peak_context_tokens, u.cost_usd
			FROM task_run_usage u JOIN task_runs r ON r.id=u.run_id JOIN tasks t ON t.id=r.task_id`
	} else {
		q = `SELECT r.task_id, t.app, r.agent, r.model, r.started_at, r.input_tokens, r.output_tokens,
			r.cache_read_tokens, r.cache_write_tokens, r.peak_context_tokens, r.cost_usd
			FROM task_runs r JOIN tasks t ON t.id=r.task_id`
	}
	rows, err := s.db.Query(q+` WHERE `+strings.Join(conds, " AND "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []statRow
	for rows.Next() {
		var r statRow
		var started int64
		if err := rows.Scan(&r.taskID, &r.app, &r.agent, &r.model, &started, &r.input, &r.output,
			&r.cacheRead, &r.cacheWrite, &r.peak, &r.cost); err != nil {
			return nil, err
		}
		r.started = time.UnixMilli(started).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func (r statRow) tokens() int64 { return r.input + r.output + r.cacheRead + r.cacheWrite }

// statKey is the group a row belongs to.
func statKey(groupBy string, r statRow) string {
	switch groupBy {
	case model.GroupByDay:
		return r.started.Format("2006-01-02")
	case model.GroupByWeek:
		monday := r.started.AddDate(0, 0, -((int(r.started.Weekday()) + 6) % 7))
		return monday.Format("2006-01-02")
	case model.GroupByModel:
		return r.model
	case model.GroupByAgent:
		return r.agent
	case model.GroupByApp:
		return r.app
	}
	return ""
}

// aggregate sums rows into one group. Cost is nil when no row knows its cost.
func aggregate(key string, rows []statRow) model.StatsGroup {
	g := model.StatsGroup{Key: key}
	tasks := map[int64]bool{}
	var peaks []int64
	var cost float64
	known := false
	for _, r := range rows {
		tasks[r.taskID] = true
		g.InputTokens += r.input
		g.OutputTokens += r.output
		g.CacheReadTokens += r.cacheRead
		g.CacheWriteTokens += r.cacheWrite
		peaks = append(peaks, r.peak)
		if r.cost.Valid {
			cost += r.cost.Float64
			known = true
		}
	}
	g.Tasks = len(tasks)
	if known {
		g.CostUSD = &cost
	}
	if len(peaks) > 0 {
		slices.Sort(peaks)
		g.MaxPeakContext = peaks[len(peaks)-1]
		mid := len(peaks) / 2
		if len(peaks)%2 == 1 {
			g.MedianPeakContext = peaks[mid]
		} else {
			g.MedianPeakContext = (peaks[mid-1] + peaks[mid]) / 2
		}
	}
	return g
}

// Stats aggregates the runs that pass f: totals, and one group per f.GroupBy value (none when
// GroupBy is ""). Day and week groups come oldest first (UTC; a week is its Monday); the others
// most tokens first, then by key. ErrInvalidFilter for an unknown GroupBy.
func (s *Store) Stats(f model.StatsFilter) (model.StatsResponse, error) {
	if f.GroupBy != "" && !slices.Contains(model.GroupBys, f.GroupBy) {
		return model.StatsResponse{}, fmt.Errorf("%w: group_by must be one of %v", ErrInvalidFilter, model.GroupBys)
	}
	rows, err := s.loadStatRows(f)
	if err != nil {
		return model.StatsResponse{}, err
	}
	resp := model.StatsResponse{Totals: aggregate("", rows), Groups: []model.StatsGroup{}}
	if f.GroupBy == "" {
		return resp, nil
	}
	byKey := map[string][]statRow{}
	for _, r := range rows {
		k := statKey(f.GroupBy, r)
		byKey[k] = append(byKey[k], r)
	}
	for k, rs := range byKey {
		resp.Groups = append(resp.Groups, aggregate(k, rs))
	}
	timeline := f.GroupBy == model.GroupByDay || f.GroupBy == model.GroupByWeek
	slices.SortFunc(resp.Groups, func(a, b model.StatsGroup) int {
		if !timeline {
			ta := a.InputTokens + a.OutputTokens + a.CacheReadTokens + a.CacheWriteTokens
			tb := b.InputTokens + b.OutputTokens + b.CacheReadTokens + b.CacheWriteTokens
			if ta != tb {
				if ta > tb {
					return -1 // most tokens first
				}
				return 1
			}
		}
		return strings.Compare(a.Key, b.Key)
	})
	return resp, nil
}
```

- [ ] **Step 4: Run to verify it passes**

Run: `gofmt -l internal; go vet ./internal/store && go test ./internal/store -run Stats -v 2>&1 | tail -30`
Expected: PASS. If `TestStatsGroupBy` fails on the order of `agent`/`app`/`model` keys, recompute the fixture's token totals (agy 2220, claude 1715; neon 2220, opus 1160, sonnet 555) before touching the code.

- [ ] **Step 5: Commit**

```bash
git add internal/store/stats.go internal/store/stats_test.go
git commit -m "store: Stats aggregation by day, week, model, agent and app"
```

---

### Task 7: `Store.TopTasks` and `Store.StatsTasks`

**Files:**
- Modify: `internal/store/stats.go`
- Test: `internal/store/stats_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/store/stats_test.go` (add `"strings"` is not needed):

```go
func TestTopTasks(t *testing.T) {
	s, a, b := statsFixture(t)
	ids := func(metric string, f model.StatsFilter) []int64 {
		t.Helper()
		got, err := s.TopTasks(f, metric, 10)
		if err != nil {
			t.Fatalf("%s: %v", metric, err)
		}
		out := []int64{}
		for _, tt := range got {
			out = append(out, tt.Task.ID)
		}
		return out
	}
	eq := func(got []int64, want ...int64) bool { return slices.Equal(got, want) }
	if got := ids(model.MetricCost, model.StatsFilter{}); !eq(got, a.ID, b.ID) { // B's cost is unknown: last
		t.Errorf("cost: %v, want %d then %d", got, a.ID, b.ID)
	}
	if got := ids(model.MetricTokens, model.StatsFilter{}); !eq(got, b.ID, a.ID) {
		t.Errorf("tokens: %v", got)
	}
	if got := ids(model.MetricOutput, model.StatsFilter{}); !eq(got, b.ID, a.ID) {
		t.Errorf("output: %v", got)
	}
	if got := ids(model.MetricPeakContext, model.StatsFilter{}); !eq(got, a.ID, b.ID) {
		t.Errorf("peak_context: %v", got)
	}
	if got := ids(model.MetricDuration, model.StatsFilter{}); !eq(got, a.ID, b.ID) { // 10 min vs 5 min
		t.Errorf("duration: %v", got)
	}
	if got := ids(model.MetricTokens, model.StatsFilter{App: "claudio"}); !eq(got, b.ID) {
		t.Errorf("app filter: %v", got)
	}
	top, _ := s.TopTasks(model.StatsFilter{}, model.MetricCost, 1)
	if len(top) != 1 || top[0].Task.App != "daisolar" || top[0].RunStats.Model != "claude-opus-5-5" || top[0].RunStats.Runs != 1 {
		t.Fatalf("limit 1: %+v", top)
	}
	if _, err := s.TopTasks(model.StatsFilter{}, "karma", 10); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("unknown metric: %v", err)
	}
}

func TestStatsTasks(t *testing.T) {
	s, a, b := statsFixture(t)
	page, err := s.StatsTasks(model.StatsFilter{}, "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Tasks) != 2 || page.Tasks[0].Task.ID != b.ID || page.Tasks[1].Task.ID != a.ID {
		t.Fatalf("newest first: %+v", page)
	}
	if page.Tasks[0].CompletedAt == nil || page.Tasks[1].RunStats.TotalTokens != 15+150+1500+50 {
		t.Fatalf("row contents: %+v", page.Tasks)
	}
	second, _ := s.StatsTasks(model.StatsFilter{}, "", 1, 1)
	if second.Total != 2 || len(second.Tasks) != 1 || second.Tasks[0].Task.ID != a.ID {
		t.Fatalf("limit 1 offset 1: %+v", second)
	}
	// Search by app and by title; a literal % is not a wildcard.
	if got, _ := s.StatsTasks(model.StatsFilter{}, "daisol", 10, 0); got.Total != 1 || got.Tasks[0].Task.ID != a.ID {
		t.Errorf("search app: %+v", got)
	}
	if got, _ := s.StatsTasks(model.StatsFilter{}, "%", 10, 0); got.Total != 0 {
		t.Errorf("search %%: %+v", got)
	}
	if got, _ := s.StatsTasks(model.StatsFilter{Agent: model.AgentAgy}, "", 10, 0); got.Total != 1 || got.Tasks[0].Task.ID != b.ID {
		t.Errorf("agent filter: %+v", got)
	}
	if got, _ := s.StatsTasks(model.StatsFilter{Model: "claude-sonnet-5-5"}, "", 10, 0); got.Total != 1 || got.Tasks[0].Task.ID != a.ID {
		t.Errorf("model filter: %+v", got)
	}
	// A done task with no runs, and a running one with runs, are not listed.
	c := queuedTask(t, s, "claudio")
	setStatus(t, s, c.ID, model.TaskStatusDone, t0)
	d := queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(d.ID, []model.TaskRun{claudeRun("d", t0, opusUsage())}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.StatsTasks(model.StatsFilter{}, "", 10, 0); got.Total != 2 {
		t.Errorf("only done tasks with runs: %+v", got)
	}
}
```

Add `"slices"` to the imports of `stats_test.go`.

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/store -run 'TopTasks|StatsTasks' -v`
Expected: FAIL to compile (`s.TopTasks undefined`).

- [ ] **Step 3: Implement**

Append to `internal/store/stats.go`:

```go
// taskRefs reads the TaskRef of each id.
func (s *Store) taskRefs(ids []int64) (map[int64]model.TaskRef, error) {
	out := map[int64]model.TaskRef{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.Query(`SELECT t.id, t.title, t.app, COALESCE(tp.title, '') FROM tasks t
		LEFT JOIN projects tp ON tp.id=t.project_id
		WHERE t.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r model.TaskRef
		if err := rows.Scan(&r.ID, &r.Title, &r.App, &r.ProjectTitle); err != nil {
			return nil, err
		}
		out[r.ID] = r
	}
	return out, rows.Err()
}

// metricValue is what TopTasks sorts by. A task whose cost is unknown sorts after every known cost.
func metricValue(rs model.RunStats, metric string) float64 {
	switch metric {
	case model.MetricCost:
		if rs.CostUSD == nil {
			return -1
		}
		return *rs.CostUSD
	case model.MetricTokens:
		return float64(rs.TotalTokens)
	case model.MetricOutput:
		return float64(rs.OutputTokens)
	case model.MetricPeakContext:
		return float64(rs.PeakContextTokens)
	}
	return float64(rs.DurationMS)
}

// TopTasks returns up to limit tasks that have runs passing f, highest metric first (task id
// breaks ties). Each task's RunStats covers all its runs. f.GroupBy is ignored. ErrInvalidFilter
// for an unknown metric.
func (s *Store) TopTasks(f model.StatsFilter, metric string, limit int) ([]model.TopTask, error) {
	if !slices.Contains(model.TopMetrics, metric) {
		return nil, fmt.Errorf("%w: metric must be one of %v", ErrInvalidFilter, model.TopMetrics)
	}
	f.GroupBy = ""
	rows, err := s.loadStatRows(f)
	if err != nil {
		return nil, err
	}
	var ids []int64
	seen := map[int64]bool{}
	for _, r := range rows {
		if !seen[r.taskID] {
			seen[r.taskID] = true
			ids = append(ids, r.taskID)
		}
	}
	stats, err := s.runStatsByTask(ids)
	if err != nil {
		return nil, err
	}
	refs, err := s.taskRefs(ids)
	if err != nil {
		return nil, err
	}
	out := make([]model.TopTask, 0, len(ids))
	for _, id := range ids {
		out = append(out, model.TopTask{Task: refs[id], RunStats: stats[id]})
	}
	slices.SortFunc(out, func(a, b model.TopTask) int {
		va, vb := metricValue(a.RunStats, metric), metricValue(b.RunStats, metric)
		switch {
		case va > vb:
			return -1
		case va < vb:
			return 1
		}
		return int(a.Task.ID - b.Task.ID)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// likePattern turns a search word into a LIKE pattern that matches it literally anywhere
// (use with ESCAPE '\').
func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// StatsTasks lists done tasks that have at least one run passing f, newest completed first,
// with their RunStats, for the Statistics screen's task search. q matches the title or app
// (case-insensitive, literal). Total counts every match, not only the page.
func (s *Store) StatsTasks(f model.StatsFilter, q string, limit, offset int) (model.StatsTasksPage, error) {
	conds, args := runConds(f)
	if f.Model != "" {
		conds, args = append(conds, `EXISTS (SELECT 1 FROM task_run_usage u WHERE u.run_id=r.id AND u.model=?)`), append(args, f.Model)
	}
	where := `t.status='done' AND EXISTS (SELECT 1 FROM task_runs r WHERE r.task_id=t.id AND ` + strings.Join(conds, " AND ") + `)`
	if q = strings.TrimSpace(q); q != "" {
		where += ` AND (t.title LIKE ? ESCAPE '\' OR t.app LIKE ? ESCAPE '\')`
		args = append(args, likePattern(q), likePattern(q))
	}
	page := model.StatsTasksPage{Tasks: []model.StatsTask{}}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM tasks t WHERE `+where, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := s.db.Query(`SELECT t.id, t.completed_at FROM tasks t WHERE `+where+`
		ORDER BY COALESCE(t.completed_at, 0) DESC, t.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return page, err
	}
	var ids []int64
	completed := map[int64]*time.Time{}
	for rows.Next() {
		var id int64
		var at sql.NullInt64
		if err := rows.Scan(&id, &at); err != nil {
			rows.Close()
			return page, err
		}
		ids = append(ids, id)
		completed[id] = millis(at)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return page, err
	}
	rows.Close()
	stats, err := s.runStatsByTask(ids)
	if err != nil {
		return page, err
	}
	refs, err := s.taskRefs(ids)
	if err != nil {
		return page, err
	}
	for _, id := range ids {
		page.Tasks = append(page.Tasks, model.StatsTask{Task: refs[id], RunStats: stats[id], CompletedAt: completed[id]})
	}
	return page, nil
}
```

`millis` already exists in the package (`tasks.go` uses `millis(holdUntil)` for `sql.NullInt64`). SQLite `LIKE` is case-insensitive for ASCII, which is what the search wants. In the tie-break `return int(a.Task.ID - b.Task.ID)` ids are small; if `go vet` flags nothing keep it.

- [ ] **Step 4: Run to verify it passes**

Run: `gofmt -l internal; go vet ./internal/store && go test ./internal/store -v 2>&1 | tail -30`
Expected: PASS for the whole package.

- [ ] **Step 5: Commit**

```bash
git add internal/store/stats.go internal/store/stats_test.go
git commit -m "store: TopTasks leaderboard and StatsTasks search"
```

---

### Task 8: API routes `GET /api/stats`, `/api/stats/top`, `/api/stats/tasks`

**Files:**
- Create: `internal/api/stats.go`
- Modify: `internal/api/api.go`
- Test: `internal/api/stats_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/api/stats_test.go`. The fixture creates two tasks through the store, runs through the API, and forces them done with `markDone` (existing helper in `tasks_page_test.go`, takes the server URL):

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"claudio/internal/model"
)

// statsServer has two done tasks: A (claude, Sun 2026-12-20, $2) and B (agy, Mon 2026-12-21, no cost).
func statsServer(t *testing.T) (base string, a, b model.Task) {
	t.Helper()
	srv := newServer(t)
	a, b = markDone(t, srv.URL, "Solar sizing"), markDone(t, srv.URL, "Review UI")
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", srv.URL, a.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("a1", apiT0)}}))
	start := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	agy := model.TaskRun{Agent: model.AgentAgy, Source: model.RunSourceAgyGenMetadata, SourceRef: "c1", Model: "gemini-4-neon",
		APICalls: 18, PeakContextTokens: 40000, ContextWindow: 512000, StartedAt: start, EndedAt: start.Add(5 * time.Minute),
		Complete: true, Usage: []model.TaskRunUsage{{Model: "gemini-4-neon", InputTokens: 20, OutputTokens: 200, CacheReadTokens: 2000, PeakContextTokens: 40000}}}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", srv.URL, b.ID), model.PutRunsRequest{Runs: []model.TaskRun{agy}}))
	return srv.URL, a, b
}

func status(t *testing.T, u string) int {
	t.Helper()
	r, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	return r.StatusCode
}

func TestGetStats(t *testing.T) {
	base, _, _ := statsServer(t)
	var got model.StatsResponse
	getJSON(t, base+"/api/stats?group_by=day", &got)
	if got.Totals.Tasks != 2 || len(got.Groups) != 2 || got.Groups[0].Key != "2026-12-20" || got.Groups[0].OutputTokens != 100 {
		t.Fatalf("stats: %+v", got)
	}
	getJSON(t, base+"/api/stats?agent=agy&from=2026-12-21&to=2026-12-22T00:00:00Z&group_by=agent", &got)
	if got.Totals.Tasks != 1 || len(got.Groups) != 1 || got.Groups[0].Key != "agy" {
		t.Fatalf("filtered stats: %+v", got)
	}
	getJSON(t, base+"/api/stats?model=claude-opus-5-5", &got)
	if got.Totals.Tasks != 1 || len(got.Groups) != 0 {
		t.Fatalf("model filter: %+v", got)
	}
	var raw map[string]json.RawMessage
	getJSON(t, base+"/api/stats", &raw)
	if string(raw["groups"]) != "[]" {
		t.Fatalf(`groups without group_by: %s, want []`, raw["groups"])
	}
}

func TestStatsRoutesRejectBadParameters(t *testing.T) {
	base, _, _ := statsServer(t)
	for _, u := range []string{
		"/api/stats?group_by=year",
		"/api/stats?from=yesterday",
		"/api/stats?to=2026-13-40",
		"/api/stats?project_id=abc",
		"/api/stats/top?metric=karma",
		"/api/stats/top?metric=cost&limit=0",
		"/api/stats/top?metric=cost&limit=x",
		"/api/stats/tasks?limit=-1",
		"/api/stats/tasks?offset=-1",
		"/api/stats/tasks?offset=x",
	} {
		if code := status(t, base+u); code != 400 {
			t.Errorf("GET %s: %d, want 400", u, code)
		}
	}
}

func TestGetStatsTop(t *testing.T) {
	base, a, b := statsServer(t)
	var top []model.TopTask
	getJSON(t, base+"/api/stats/top?metric=cost&limit=5", &top)
	if len(top) != 2 || top[0].Task.ID != a.ID || top[1].Task.ID != b.ID || top[0].RunStats.CostUSD == nil || *top[0].RunStats.CostUSD != 2.0 {
		t.Fatalf("top by cost: %+v", top)
	}
	getJSON(t, base+"/api/stats/top?metric=tokens&limit=1", &top)
	if len(top) != 1 || top[0].Task.ID != b.ID {
		t.Fatalf("top by tokens, limit 1: %+v", top)
	}
	getJSON(t, base+"/api/stats/top", &top) // metric defaults to cost
	if len(top) != 2 || top[0].Task.ID != a.ID {
		t.Fatalf("default metric: %+v", top)
	}
}

func TestGetStatsTasks(t *testing.T) {
	base, a, _ := statsServer(t)
	var page model.StatsTasksPage
	getJSON(t, base+"/api/stats/tasks", &page)
	if page.Total != 2 || len(page.Tasks) != 2 {
		t.Fatalf("page: %+v", page)
	}
	getJSON(t, base+"/api/stats/tasks?"+url.Values{"q": {"solar"}}.Encode(), &page)
	if page.Total != 1 || page.Tasks[0].Task.ID != a.ID {
		t.Fatalf("search: %+v", page)
	}
	getJSON(t, base+"/api/stats/tasks?limit=1&offset=1", &page)
	if page.Total != 2 || len(page.Tasks) != 1 {
		t.Fatalf("paging: %+v", page)
	}
}

// Decision D9: the stats routes must not leak into the task views.
func TestTaskListsAndDetailsStayFreeOfRunData(t *testing.T) {
	base, a, _ := statsServer(t)
	var list []map[string]any
	getJSON(t, base+"/api/tasks?status=done", &list)
	var one map[string]any
	getJSON(t, fmt.Sprintf("%s/api/tasks/%d", base, a.ID), &one)
	for _, m := range append(list, one) {
		for _, k := range []string{"agent", "model", "effort", "run_stats", "runs", "usage"} {
			if _, ok := m[k]; ok {
				t.Errorf("task JSON has %q: %v", k, m)
			}
		}
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/api -run 'GetStats|StatsRoutes|TaskListsAndDetails' -v`
Expected: FAIL (404s from the mux; `getJSON` fails to decode).

- [ ] **Step 3: Implement**

Create `internal/api/stats.go`:

```go
package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

const (
	defaultTopLimit   = 20
	maxTopLimit       = 200
	defaultStatsTasks = 50
	maxStatsTasks     = 200
)

// parseStatsTime reads RFC 3339 or YYYY-MM-DD (midnight UTC); "" is the zero time.
func parseStatsTime(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is neither RFC 3339 nor YYYY-MM-DD", v)
	}
	return t, nil
}

// statsFilter reads from, to, app, project_id, agent, model and group_by.
func statsFilter(q url.Values) (model.StatsFilter, error) {
	f := model.StatsFilter{App: q.Get("app"), Agent: q.Get("agent"), Model: q.Get("model"), GroupBy: q.Get("group_by")}
	var err error
	if f.From, err = parseStatsTime(q.Get("from")); err != nil {
		return f, fmt.Errorf("bad from: %w", err)
	}
	if f.To, err = parseStatsTime(q.Get("to")); err != nil {
		return f, fmt.Errorf("bad to: %w", err)
	}
	if v := q.Get("project_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return f, errors.New("bad project_id")
		}
		f.ProjectID = &id
	}
	return f, nil
}

// intParam reads an integer parameter of at least lo; def when absent.
func intParam(q url.Values, name string, def, lo int) (int, error) {
	v := q.Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo {
		return 0, fmt.Errorf("bad %s", name)
	}
	return n, nil
}

func writeStatsErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrInvalidFilter) {
		writeErr(w, 400, strings.TrimPrefix(err.Error(), store.ErrInvalidFilter.Error()+": "))
		return
	}
	writeErr(w, 500, err.Error())
}

// getStats serves GET /api/stats?from=&to=&app=&project_id=&agent=&model=&group_by=day|week|model|agent|app.
func (s *Server) getStats(w http.ResponseWriter, r *http.Request) {
	f, err := statsFilter(r.URL.Query())
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	resp, err := s.Store.Stats(f)
	if err != nil {
		writeStatsErr(w, err)
		return
	}
	writeJSON(w, 200, resp)
}

// getStatsTop serves GET /api/stats/top?metric=cost|tokens|output|peak_context|duration&limit=20
// plus the filters of /api/stats.
func (s *Server) getStatsTop(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := statsFilter(q)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	limit, err := intParam(q, "limit", defaultTopLimit, 1)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	metric := q.Get("metric")
	if metric == "" {
		metric = model.MetricCost
	}
	top, err := s.Store.TopTasks(f, metric, min(limit, maxTopLimit))
	if err != nil {
		writeStatsErr(w, err)
		return
	}
	writeJSON(w, 200, top)
}

// getStatsTasks serves GET /api/stats/tasks?q=&limit=50&offset=0 plus the filters of /api/stats:
// done tasks that have runs, newest first, with their run_stats.
func (s *Server) getStatsTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := statsFilter(q)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	limit, err := intParam(q, "limit", defaultStatsTasks, 1)
	if err == nil {
		var offset int
		if offset, err = intParam(q, "offset", 0, 0); err == nil {
			var page model.StatsTasksPage
			if page, err = s.Store.StatsTasks(f, q.Get("q"), min(limit, maxStatsTasks), offset); err != nil {
				writeStatsErr(w, err)
				return
			}
			writeJSON(w, 200, page)
			return
		}
	}
	writeErr(w, 400, err.Error())
}
```

In `internal/api/api.go`, next to the runs routes add:

```go
	mux.HandleFunc("GET /api/stats", s.getStats)
	mux.HandleFunc("GET /api/stats/top", s.getStatsTop)
	mux.HandleFunc("GET /api/stats/tasks", s.getStatsTasks)
```

- [ ] **Step 4: Run to verify it passes**

Run: `gofmt -l internal; go vet ./internal/api && go test ./internal/api -v 2>&1 | tail -30`
Expected: PASS for the whole package. If `markDone` leaves tasks without a `completed_at` and the order assertion in `TestGetStatsTasks` is flaky, assert on `Total` only (ids tie-break by `t.id DESC`).

- [ ] **Step 5: Commit**

```bash
git add internal/api/stats.go internal/api/api.go internal/api/stats_test.go
git commit -m "api: GET /api/stats, /api/stats/top and /api/stats/tasks"
```

---

### Task 9: Whole-repo check and spec coverage

**Files:** none new.

- [ ] **Step 1: Run the repo's own gate for Go**

Run: `gofmt -l . | grep -v '^ios/' ; go vet ./... && go test ./... 2>&1 | tail -30`
Expected: `gofmt` lists nothing from `internal/`; `go vet` clean; every package `ok`. Packages that depend on `lifecycle.ClaimArgs` or `model.ClaimRequest` (`internal/runner`, `internal/proxy`, `cmd/...`) must still compile: they construct these structs with named fields, so the new fields default to empty.

- [ ] **Step 2: Check that D9 holds on the wire**

Run: `go test ./internal/model ./internal/api -run 'TaskHasNoRunFields|TaskListsAndDetailsStayFreeOfRunData|ClaimTransitionStoresLaunch|PutRunsPublishesNoEvent' -v`
Expected: all four PASS.

- [ ] **Step 3: Coverage against the spec**

| Spec item | Where |
|---|---|
| §5 `task_runs`, `task_run_usage`, `tasks.agent/model/effort`, idempotent | Tasks 2, 3 (`TestTaskColumnsMigrationIsIdempotent`, `runSchema` uses `IF NOT EXISTS`) |
| §5 `model.TaskRun`, `RunStats` | Task 1 |
| §7 `PUT/GET /api/tasks/{id}/runs`, 404, none | Tasks 3, 5 |
| §7 `GET /api/runner/stats-pending` | Tasks 4, 5 |
| §6.2 / D6 claim carries agent/model/effort | Task 2 |
| §7 `GET /api/stats`, `/top`, `/tasks` | Tasks 6, 7, 8 |
| §7 Task JSON and events unchanged, no events | Tasks 1, 2, 5, 8 |
| §11 store and API tests | every task |

Nothing here for connector tools or the weekly digest (out of scope).

- [ ] **Step 4: Confirm the tree is clean**

Run: `git status --short`
Expected: no output.

If anything was fixed in this task, commit it:

```bash
git add -A internal
git commit -m "Fix issues found by the full run of the statistics server work"
```
