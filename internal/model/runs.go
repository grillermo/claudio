package model

import "time"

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

// RunSourceClaudeResult marks an orchestrator pass whose numbers are what claude -p printed when it
// ended. A task's run never has it.
const RunSourceClaudeResult = "claude-result"

// PassSources are the Source values a runner may post for an orchestrator pass.
var PassSources = append([]string{RunSourceClaudeResult}, RunSources...)

// Where a run's cost came from (TaskRun.CostSource).
const (
	CostSourceClaudeCode = "claude-code"
	CostSourcePriceTable = "price-table"
)

// Values of StatsFilter.GroupBy.
const (
	GroupByHour  = "hour"
	GroupByDay   = "day"
	GroupByWeek  = "week"
	GroupByModel = "model"
	GroupByAgent = "agent"
	GroupByApp   = "app"
	// GroupByLoopPart keys are the LoopPart* values, and LoopFilterNone for usage outside any loop.
	GroupByLoopPart = "loop_part"
)

// GroupBys are the GroupBy values GET /api/stats takes; "" means totals only.
var GroupBys = []string{GroupByHour, GroupByDay, GroupByWeek, GroupByModel, GroupByAgent, GroupByApp, GroupByLoopPart}

// Values of the metric of GET /api/stats/top.
const (
	MetricCost        = "cost"
	MetricWeeklyPct   = "weekly_pct"
	MetricTokens      = "tokens"
	MetricOutput      = "output"
	MetricPeakContext = "peak_context"
	MetricDuration    = "duration"
)

// TopMetrics are the metrics GET /api/stats/top takes.
var TopMetrics = []string{MetricCost, MetricWeeklyPct, MetricTokens, MetricOutput, MetricPeakContext, MetricDuration}

// Special values of StatsFilter.Loop; a positive integer selects one loop by id.
const (
	LoopFilterAny  = "any"
	LoopFilterNone = "none"
)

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
	// WeeklyPct, here and beside every other CostUSD, is the share of a week's limit of all
	// counted accounts, in percentage points. The server computes it; nil = unknown.
	WeeklyPct *float64 `json:"weekly_pct,omitempty"`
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
	WeeklyPct         *float64       `json:"weekly_pct,omitempty"`
	CostSource        string         `json:"cost_source"` // CostSource* or ""
	APIDurationMS     *int64         `json:"api_duration_ms"`
	StartedAt         time.Time      `json:"started_at"`
	EndedAt           time.Time      `json:"ended_at"`
	Complete          bool           `json:"complete"`
	CollectedAt       time.Time      `json:"collected_at"`
	Usage             []TaskRunUsage `json:"usage"`
}

// OrchestratorRun is one agent session of an orchestrator pass: a TaskRun of a job instead of a
// task. Its part is always LoopPartPlanning. TaskID hides the embedded one, and Attempt counts the
// sessions of the job, which has several when it ran again.
type OrchestratorRun struct {
	JobID     int64  `json:"job_id"`
	App       string `json:"app"`
	LoopRunID *int64 `json:"loop_run_id,omitempty"` // nil when the pass belongs to no loop run
	TaskID    int64  `json:"task_id,omitempty"`     // always 0
	TaskRun
}

// RunStats is the compact summary of a task's runs. Only the stats routes return it; Task
// never carries it (decision D9; Task has only the agent and model of the current run).
type RunStats struct {
	Agent             string   `json:"agent"`
	Model             string   `json:"model"`
	Effort            string   `json:"effort"`
	TotalTokens       int64    `json:"total_tokens"` // input + output + cache read + cache write
	OutputTokens      int64    `json:"output_tokens"`
	PeakContextTokens int64    `json:"peak_context_tokens"`
	ContextWindow     int64    `json:"context_window"` // of the run with the highest peak
	CostUSD           *float64 `json:"cost_usd"`       // nil when no run knows its cost
	WeeklyPct         *float64 `json:"weekly_pct,omitempty"`
	DurationMS        int64    `json:"duration_ms"`
	Runs              int      `json:"runs"`
}

// RunStatsOf sums a task's runs. Agent, Model and Effort come from the main run: the one with
// the most API calls (the first on a tie).
func RunStatsOf(runs []TaskRun) RunStats {
	var out RunStats
	var main *TaskRun
	var cost, pct float64
	var known, pctKnown bool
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
		if r.WeeklyPct != nil {
			pct += *r.WeeklyPct
			pctKnown = true
		}
		out.DurationMS += r.EndedAt.Sub(r.StartedAt).Milliseconds()
		out.Runs++
	}
	if known {
		out.CostUSD = &cost
	}
	if pctKnown {
		out.WeeklyPct = &pct
	}
	if main != nil {
		out.Agent, out.Model, out.Effort = main.Agent, main.Model, main.Effort
	}
	return out
}

// PutRunsRequest is the body of PUT /api/orchestrate/jobs/{id}/runs, without None, and of
// PUT /api/tasks/{id}/runs: runs to upsert, or None to mark a
// task whose agent files were gone. Exactly one of the two.
type PutRunsRequest struct {
	Runs []TaskRun `json:"runs,omitempty"`
	None bool      `json:"none,omitempty"`
}

// StatsFilter narrows the stats routes. Zero values mean no filter. A run counts when its
// StartedAt is in [From, To).
type StatsFilter struct {
	From, To    time.Time
	App         string
	ProjectID   *int64
	Agent       string
	Model       string
	Loop        string // "", LoopFilterAny, LoopFilterNone or a loop id
	GroupBy     string // GroupBy*, or "" for totals only
	AllStatuses bool   // StatsTasks only: include unfinished tasks alongside done ones
}

// StatsGroup is one row of GET /api/stats (Key set), or its totals (Key empty).
type StatsGroup struct {
	Key               string   `json:"key,omitempty"`
	Tasks             int      `json:"tasks"`
	TasksWithoutPct   int      `json:"tasks_without_pct"` // tasks with no priced usage
	InputTokens       int64    `json:"input_tokens"`
	OutputTokens      int64    `json:"output_tokens"`
	CacheReadTokens   int64    `json:"cache_read_tokens"`
	CacheWriteTokens  int64    `json:"cache_write_tokens"`
	CostUSD           *float64 `json:"cost_usd"`
	WeeklyPct         *float64 `json:"weekly_pct,omitempty"`
	MedianPeakContext int64    `json:"median_peak_context"`
	MaxPeakContext    int64    `json:"max_peak_context"`
}

// StatsResponse is the body of GET /api/stats. Groups is never null.
type StatsResponse struct {
	Totals      StatsGroup        `json:"totals"`
	Groups      []StatsGroup      `json:"groups"`
	WeeklyLimit WeeklyLimitStatus `json:"weekly_limit"`
}

// TaskRef is the part of a task the stats lists show.
type TaskRef struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	App          string `json:"app"`
	ProjectTitle string `json:"project_title,omitempty"`
	Status       string `json:"status,omitempty"`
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

// LoopStatsTotals holds aggregated usage across loops (or one loop).
type LoopStatsTotals struct {
	Runs             int      `json:"runs"`
	Tasks            int      `json:"tasks"`
	TasksWithoutPct  int      `json:"tasks_without_pct"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
	WeeklyPct        *float64 `json:"weekly_pct,omitempty"`
}

// LoopStatsRow is one loop's row in GET /api/stats/loops.
type LoopStatsRow struct {
	ID      int64  `json:"id"`
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Deleted bool   `json:"deleted"`
	LoopStatsTotals
}

// LoopStatsResponse is the body of GET /api/stats/loops. Loops is never null.
type LoopStatsResponse struct {
	Totals      LoopStatsTotals   `json:"totals"`
	Loops       []LoopStatsRow    `json:"loops"`
	WeeklyLimit WeeklyLimitStatus `json:"weekly_limit"`
}

// LoopRef is the loop identity header returned by GET /api/stats/loops/{id}/runs.
type LoopRef struct {
	ID      int64  `json:"id"`
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Deleted bool   `json:"deleted"`
}

// LoopPlanningStats summarizes the orchestrator passes belonging to one loop run under the active filter.
type LoopPlanningStats struct {
	Passes           int      `json:"passes"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
	WeeklyPct        *float64 `json:"weekly_pct,omitempty"`
}

// LoopRunTaskStats is one task's filter-scoped usage inside a loop run.
type LoopRunTaskStats struct {
	Task             TaskRef  `json:"task"`
	LoopPart         string   `json:"loop_part"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
	WeeklyPct        *float64 `json:"weekly_pct,omitempty"`
	Agent            string   `json:"agent"`
	Model            string   `json:"model"`
	Runs             int      `json:"runs"`
}

// LoopRunStats is one run row of GET /api/stats/loops/{id}/runs.
type LoopRunStats struct {
	ID               int64              `json:"id"`
	Cause            string             `json:"cause"`
	Subject          string             `json:"subject,omitempty"`
	StartedAt        time.Time          `json:"started_at"`
	TaskID           *int64             `json:"task_id,omitempty"`
	TasksCount       int                `json:"tasks_count"`
	TasksWithoutPct  int                `json:"tasks_without_pct"`
	InputTokens      int64              `json:"input_tokens"`
	OutputTokens     int64              `json:"output_tokens"`
	CacheReadTokens  int64              `json:"cache_read_tokens"`
	CacheWriteTokens int64              `json:"cache_write_tokens"`
	TotalTokens      int64              `json:"total_tokens"`
	CostUSD          *float64           `json:"cost_usd"`
	WeeklyPct        *float64           `json:"weekly_pct,omitempty"`
	Planning         *LoopPlanningStats `json:"planning,omitempty"`
	Tasks            []LoopRunTaskStats `json:"tasks"`
}

// LoopRunsStatsPage is the body of GET /api/stats/loops/{id}/runs. Runs is never null.
type LoopRunsStatsPage struct {
	Loop        LoopRef           `json:"loop"`
	Total       int               `json:"total"`
	Runs        []LoopRunStats    `json:"runs"`
	WeeklyLimit WeeklyLimitStatus `json:"weekly_limit"`
}
