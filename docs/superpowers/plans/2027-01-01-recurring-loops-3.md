# Recurring Loops: Weekly Limits & Loop Statistics (Server & Runner) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Estimate each Claude account's weekly limit from `cswap list --json` and local Claude transcripts, add missing Claude model prices (`claude-opus-5-6` and Haiku 5.5 cache prices), expose `weekly_pct` alongside `cost_usd` across Statistics and task runs, add the `loop` filter, `loop_part` grouping, orchestrator pass inclusion, and the new `/api/stats/loops` and `/api/stats/loops/{id}/runs` endpoints.

**Architecture:** `internal/usage` fills in missing model prices from Anthropic's pricing page and sums per-account Claude transcript weight over any time window across all config dirs (including non-Claudio sessions and subagents). `internal/runner` polls `cswap list --json` every 30 minutes and sends readable accounts' percentages and window weights to `PUT /api/runner/weekly-limits`. `internal/store` persists `weekly_limit_readings` and per-calendar-week `weekly_limits` snapshots (keeping past weeks immutable and using a 4-week rolling max), attaches `weekly_pct` beside `cost_usd` everywhere, merges `orchestrator_runs` into Statistics totals without counting them as tasks, and serves loop and loop-run aggregations whose numbers add up exactly under every filter.

**Tech Stack:** Go 1.27, SQLite (`modernc.org/sqlite`), `net/http` (`http.ServeMux`), standard `testing` + `net/http/httptest`.

---

## Scope & Neighbouring Plans

**In scope (this plan):**
- Spec section 7.4 (weight = API cost, 30-minute `cswap list --json` polling, >= 10-point rise in one week, all PC Claude sessions of that account, 4-week rolling max, accounts read in the last 7 days, average of others for an active account with no size yet, past weeks keep their size, weeks before first measurement use the first one, "Measuring your weekly limit" state before first size, missing prices for `claude-opus-5-6` and Haiku 5.5 cache tokens, tasks with no percentage never shown as 0%).
- Spec section 7.1 filters (`from`, `to`, `app`, `project_id`, `agent`, `model`, `loop`) and adding-up rules (sessions counted on the day they started; runs show only what falls in range/filters; runs that started no task or have no collected usage are not counted; runs add up to the loop, loops add up to the total, passes enter totals but not task counts or task lists).
- Spec section 7.5: `weekly_limit_readings`, `weekly_limits`, `PUT /api/runner/weekly-limits` (plus `GET /api/runner/weekly-limits` so a restarted runner resumes from the last saved reading time), `loop` filter and `weekly_pct` on `/api/stats`, `/api/stats/top`, `/api/stats/tasks` (and `weekly_pct` on `/api/tasks/{id}/runs` for the run page), `group_by=loop_part` on `/api/stats`, `weekly_limit` account metadata on `/api/stats`, `GET /api/stats/loops`, and `GET /api/stats/loops/{id}/runs`.
- Spec section 9: Weekly limit tests (rising readings, reset between two readings, unreadable account, no size yet, past weeks keeping theirs) and Statistics/loop adding-up tests.
- Backward compatibility: `cost_usd` stays in every JSON response alongside `weekly_pct` so older iOS/Mac apps keep working unchanged.

**Needs first:**
- `docs/superpowers/plans/2027-01-01-recurring-loops-1.md` (`loops`, `loop_runs`, `loop_tasks`, `loops.deleted_at`).
- `docs/superpowers/plans/2027-01-01-recurring-loops-2.md` (`tasks.loop_run_id`, `tasks.loop_part`, `model.LoopPart*`, `orchestrator_runs`, `orchestrator_run_usage`).

**Out of scope (owned by neighbouring plans):**
- **Statistics UI plan (Plan 5):** All Swift / SwiftUI screens (`ClaudioCore` models, Loops section in Statistics, Loop filter chip, replacing API cost display with weekly limit percentage, "Measuring your weekly limit", "N tasks have no percentage", older-server detection).
- **Loops UI plan (`docs/superpowers/plans/2027-01-01-recurring-loops-4.md`):** Loops tab, list/detail/edit/Run now.
- **External repos (`docs/superpowers/plans/2027-01-01-recurring-loops-6.md`):** `auto-email-classifier` and `server/routes.yml`.

---

## Shared Contracts Reference (for the Statistics UI Plan)

The Statistics UI plan relies on these exact routes, query parameters, status codes, field names, and invariants.

### 1. Units & Conventions

- **`weekly_pct`**: Percentage points of one full week across all counted Claude accounts (`0.5` means `0.5%`, `3.7` means `3.7%`, `100.0` means one full week; ranges longer than 7 days such as 30 d or All can exceed `100.0`).
- **`weekly_pct` when unknown**: Pointer is `nil` and the key is **omitted** from JSON (`omitempty`), never `0`. A known zero cost when limits are measured serializes as `0`. An agy-only or unpriced task/loop/run always omits `weekly_pct` and increments `tasks_without_pct`.
- **Unpriced sessions:** a session (task run or orchestrator pass) with a model that has no price has no `weekly_pct` in any view, under any grouping or filter, and neither do its usage rows. `cost_usd` may still report what its priced usage rows add up to (`group_by=model`, model filter), so a row can have `cost_usd` and no `weekly_pct`.
- **`cost_usd`**: Retained on every struct that already had it (`TaskRun`, `TaskRunUsage`, `RunStats`, `StatsGroup`) and included on the new loop stats structs so older apps continue working unchanged.
- **Older-server detection**: New servers always include the `"weekly_limit"` object in `GET /api/stats` (and answer `200` on `GET /api/stats/loops`). Older servers omit `"weekly_limit"` and return `404` on `/api/stats/loops`.
- **Adding-up invariants (hold under every combination of `from`, `to`, `app`, `project_id`, `agent`, `model`, `loop`):**
  1. `SUM(tasks) + planning == run` for every run in `GET /api/stats/loops/{id}/runs`.
  2. `SUM(all pages of GET /api/stats/loops/{id}/runs) == row(id)` in `GET /api/stats/loops` (for `runs == total`, `tasks`, `tasks_without_pct`, token buckets, `total_tokens`, `cost_usd`, `weekly_pct`).
  3. `SUM(loops)` == `totals` in `GET /api/stats/loops`.
  4. `GET /api/stats/loops` `totals` == `GET /api/stats?loop=any` `totals` (or `loop=<id>` when narrowed to one loop).
  5. `SUM(groups of GET /api/stats?loop=<id>&group_by=loop_part)` == `row(id)` in `GET /api/stats/loops`.
  6. For the stacked chart, `SUM_L(GET /api/stats?loop=L&group_by=hour|day|week)` per bucket == `GET /api/stats?loop=any&group_by=hour|day|week`.
  7. Orchestrator passes (`orchestrator_runs`, part `"planning"`) enter `GET /api/stats`, `GET /api/stats/loops`, and `GET /api/stats/loops/{id}/runs` totals/tokens/cost/weekly_pct, but are excluded from `tasks`, `tasks_without_pct`, `median_peak_context`, `max_peak_context`, `GET /api/stats/top`, `GET /api/stats/tasks`, and when `project_id` is filtered.

### 2. SQLite Tables (New in This Plan)

```sql
CREATE TABLE IF NOT EXISTS weekly_limit_readings (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	account     TEXT NOT NULL,
	read_at     INTEGER NOT NULL,        -- Unix ms
	pct         REAL NOT NULL,           -- cswap sevenDay.pct
	resets_at   INTEGER NOT NULL,        -- Unix ms of cswap sevenDay.resetsAt
	weight_usd  REAL NOT NULL DEFAULT 0, -- PC Claude API-cost weight in (since_at, read_at]
	since_at    INTEGER NOT NULL DEFAULT 0,  -- Unix ms; 0: from the previous reading
	UNIQUE(account, read_at)
);
CREATE INDEX IF NOT EXISTS weekly_limit_readings_time ON weekly_limit_readings(read_at, account);

CREATE TABLE IF NOT EXISTS weekly_limits (
	week_start      TEXT NOT NULL,       -- Monday UTC 'YYYY-MM-DD'
	account         TEXT NOT NULL,
	measured_size   REAL,                -- NULL until >= 10 pt rise in this week
	effective_size  REAL,                -- NULL until at least one active account has a size
	estimated       INTEGER NOT NULL DEFAULT 0, -- 1 when effective_size came from average of other active accounts
	last_read_at    INTEGER NOT NULL,    -- Unix ms
	updated_at      INTEGER NOT NULL,    -- Unix ms
	PRIMARY KEY (week_start, account)
);
```

**Readings (`model.WeeklyLimitReading`):** `account`, `read_at`, `since` (optional), `pct`, `resets_at`, `weight_usd`. `weight_usd` covers `(since, read_at]`; no `since` means since the previous reading, and `since == read_at` means unknown. A later window that covers an earlier reading zeroes that reading's weight, so nothing counts twice.

**Validation** (one bad reading refuses the whole batch with `422`): `account` non-empty, at most 320 bytes, no whitespace; `read_at` and `resets_at` required; `read_at` at most 24 h ahead of the server clock; `pct` 0–1000; `weight_usd` 0–1e7; `since` not after `read_at`.

**Runner:** `-cswap` (env `CLAUDIO_CSWAP`) defaults to `cswap` on Linux only and to empty, which is off, elsewhere: only one runner may poll.

### 3. Routes & Query Parameters

| Method & Route | Query / Body | Success Response | Error Statuses |
|---|---|---|---|
| `GET /api/runner/weekly-limits` | — | `200` `model.WeeklyLimitStatus` | `500` |
| `PUT /api/runner/weekly-limits` | `model.PutWeeklyLimitsRequest` (`{"readings":[...]}`) | `200` `model.WeeklyLimitStatus` | `400` bad JSON, `422` empty/invalid readings |
| `GET /api/stats` | Existing + `loop=any\|none\|<id>`, `group_by` adds `loop_part` | `200` `model.StatsResponse` (gains `weekly_pct`, `tasks_without_pct`, `weekly_limit`) | `400` bad filter/group_by |
| `GET /api/stats/top` | Existing + `loop=any\|none\|<id>`, `metric` adds `weekly_pct` (default stays `cost`) | `200` `[]model.TopTask` (`run_stats` gains `weekly_pct`) | `400` bad filter/metric/limit |
| `GET /api/stats/tasks` | Existing + `loop=any\|none\|<id>` | `200` `model.StatsTasksPage` (`run_stats` gains `weekly_pct`) | `400` bad filter/limit/offset |
| `GET /api/tasks/{id}/runs` | — | `200` `[]model.TaskRun` (`TaskRun` and `TaskRunUsage` gain `weekly_pct`) | `400`, `404` |
| `GET /api/stats/loops` | `from`, `to`, `app`, `project_id`, `agent`, `model`, `loop` | `200` `model.LoopStatsResponse` | `400` bad filter |
| `GET /api/stats/loops/{id}/runs` | `from`, `to`, `app`, `project_id`, `agent`, `model`, `limit` (def 50, max 200), `offset` (def 0) | `200` `model.LoopRunsStatsPage` | `400` bad id/filter/paging, `404` unknown loop id |

### 4. Exact JSON Response Shapes

**`model.WeeklyLimitStatus`** (embedded as `"weekly_limit"` on `/api/stats`, `/api/stats/loops`, `/api/stats/loops/{id}/runs`, and returned by `GET`/`PUT /api/runner/weekly-limits`):
```json
{
  "measured": true,
  "total_week_size": 4000.0,
  "accounts": [
    {
      "account": "claude@grillermo.com",
      "last_read_at": "2027-01-01T19:39:56Z",
      "week_size": 2000.0,
      "estimated": false
    },
    {
      "account": "hola@grillermo.com",
      "last_read_at": "2027-01-01T19:39:56Z",
      "week_size": 2000.0,
      "estimated": true
    }
  ]
}
```
(`total_week_size` and `week_size` are omitted when nil; `accounts` is always an array, never `null`. When `measured` is `false`, Statistics shows "Measuring your weekly limit". `measured` can be `true` with no `total_week_size` and an empty `accounts`, when no account was read in the last 7 days.)

**`GET /api/stats` (`model.StatsResponse`):**
```json
{
  "totals": {
    "tasks": 179,
    "tasks_without_pct": 31,
    "input_tokens": 1200000,
    "output_tokens": 450000,
    "cache_read_tokens": 190000000,
    "cache_write_tokens": 20000000,
    "cost_usd": 142.5,
    "weekly_pct": 7.125,
    "median_peak_context": 85000,
    "max_peak_context": 210000
  },
  "groups": [
    {
      "key": "run",
      "tasks": 7,
      "tasks_without_pct": 0,
      "input_tokens": 100000,
      "output_tokens": 50000,
      "cache_read_tokens": 6000000,
      "cache_write_tokens": 400000,
      "cost_usd": 24.0,
      "weekly_pct": 1.2,
      "median_peak_context": 70000,
      "max_peak_context": 120000
    }
  ],
  "weekly_limit": {
    "measured": true,
    "total_week_size": 2000.0,
    "accounts": [
      {
        "account": "claude@grillermo.com",
        "last_read_at": "2027-01-01T19:39:56Z",
        "week_size": 2000.0,
        "estimated": false
      }
    ]
  }
}
```
(`group_by=loop_part` emits keys `"run"`, `"created"`, `"follow_up"`, `"planning"`, and `"none"` for rows outside any loop when `loop` is unfiltered.)

**`GET /api/stats/loops` (`model.LoopStatsResponse`):**
```json
{
  "totals": {
    "runs": 9,
    "tasks": 24,
    "tasks_without_pct": 1,
    "input_tokens": 500000,
    "output_tokens": 200000,
    "cache_read_tokens": 20000000,
    "cache_write_tokens": 900000,
    "total_tokens": 21600000,
    "cost_usd": 74.0,
    "weekly_pct": 3.7
  },
  "loops": [
    {
      "id": 1,
      "slug": "app-updates",
      "name": "App updates",
      "enabled": true,
      "deleted": false,
      "runs": 7,
      "tasks": 22,
      "tasks_without_pct": 0,
      "input_tokens": 400000,
      "output_tokens": 170000,
      "cache_read_tokens": 17400000,
      "cache_write_tokens": 730000,
      "total_tokens": 18700000,
      "cost_usd": 64.0,
      "weekly_pct": 3.2
    }
  ],
  "weekly_limit": {
    "measured": true,
    "total_week_size": 2000.0,
    "accounts": [ ... ]
  }
}
```
(`group_by` is ignored here. `loops` is ordered by `weekly_pct` (unknown last), then `total_tokens`, then `id`. `loops` is never `null`. Active/paused loops stay in `loops` even with `runs: 0` unless excluded by `loop=none` or `loop=<other>`. Deleted loops appear with `"deleted": true` only when they have matching usage under the active filters. When `loops` is empty, the UI hides the Loops section.)

**`GET /api/stats/loops/{id}/runs` (`model.LoopRunsStatsPage`):**
```json
{
  "loop": {
    "id": 1,
    "slug": "app-updates",
    "name": "App updates",
    "enabled": true,
    "deleted": false
  },
  "total": 7,
  "runs": [
    {
      "id": 42,
      "cause": "schedule",
      "subject": "",
      "started_at": "2027-01-15T15:00:00Z",
      "task_id": 450,
      "tasks_count": 3,
      "tasks_without_pct": 0,
      "input_tokens": 100000,
      "output_tokens": 40000,
      "cache_read_tokens": 3100000,
      "cache_write_tokens": 160000,
      "total_tokens": 3400000,
      "cost_usd": 11.6,
      "weekly_pct": 0.58,
      "planning": {
        "passes": 1,
        "input_tokens": 5000,
        "output_tokens": 2000,
        "cache_read_tokens": 100000,
        "cache_write_tokens": 10000,
        "total_tokens": 117000,
        "cost_usd": 0.4,
        "weekly_pct": 0.02
      },
      "tasks": [
        {
          "task": {
            "id": 450,
            "title": "App updates",
            "app": "server",
            "project_title": "App updates",
            "status": "done"
          },
          "loop_part": "run",
          "input_tokens": 50000,
          "output_tokens": 20000,
          "cache_read_tokens": 1500000,
          "cache_write_tokens": 80000,
          "total_tokens": 1650000,
          "cost_usd": 5.6,
          "weekly_pct": 0.28,
          "agent": "claude",
          "model": "claude-sonnet-5-6",
          "runs": 1
        }
      ]
    }
  ],
  "weekly_limit": {
    "measured": true,
    "total_week_size": 2000.0,
    "accounts": [ ... ]
  }
}
```
(`subject`, `task_id`, `weekly_pct`, `planning` use `omitempty`. `runs` and `tasks` are always JSON arrays, never `null`. `tasks` are ordered `run`, then `created`, then `follow_up`, then `task.id ASC`. `runs` are newest `started_at` first, then `id` descending. The path id replaces any `loop` parameter, a `limit` over 200 is clamped, and a soft-deleted loop still answers `200`. A task's `agent`/`model` are those of its matching session with the most API calls; under a `model` filter, that model.)

---

## File Structure

| File | Responsibility |
|---|---|
| `internal/usage/tables.go` | Add `claude-opus-5-6` context window & price, and `claude-haiku-5-5` cache-read price from Anthropic's pricing page |
| `internal/usage/tables_test.go` | Verify `claude-opus-5-6` and `claude-haiku-5-5` (including cache reads/writes) pricing |
| `internal/usage/weight.go` (new) | `ClaudeAccountWeight` summing deduplicated Claude API-cost weight across all config dirs for one account over `(since, until]` |
| `internal/usage/weight_test.go` (new) | Unit tests for account matching, subagents, streaming deduplication, time windowing, symlink dedup, mtime skip |
| `internal/model/weekly_limits.go` (new) | `WeeklyLimitReading`, `PutWeeklyLimitsRequest`, `WeeklyLimitAccount`, `WeeklyLimitStatus` |
| `internal/model/runs.go` | Add `GroupByLoopPart`, `MetricWeeklyPct`, `LoopFilterAny`/`LoopFilterNone`, `WeeklyPct` on `TaskRunUsage`/`TaskRun`/`RunStats`/`StatsGroup`, `TasksWithoutPct`, `StatsFilter.Loop`, `StatsResponse.WeeklyLimit`, and loop stats structs (`LoopStatsTotals`, `LoopStatsRow`, `LoopStatsResponse`, `LoopRef`, `LoopPlanningStats`, `LoopRunTaskStats`, `LoopRunStats`, `LoopRunsStatsPage`) |
| `internal/store/weekly_limits.go` (new) | `weeklyLimitSchema`, `migrateWeeklyLimits`, `RecordWeeklyLimitReadings`, `WeeklyLimitStatus`, `loadWeeklyScale`, `weekStart`, reset detection, 4-week rolling max, immutable past weeks |
| `internal/store/weekly_limits_test.go` (new) | Section 9 Weekly limit tests: rising readings, reset between readings, unreadable account, no size yet, past weeks keeping theirs, 4-week max |
| `internal/store/store.go` | Call `s.migrateWeeklyLimits()` in `Open` after `s.migrateLoops()` |
| `internal/store/runs.go` | Populate `WeeklyPct` on `TaskRun` and `TaskRunUsage` in `loadRuns` |
| `internal/store/stats.go` | Parse/validate `f.Loop`, include `orchestrator_runs` in `Stats`, support `group_by=loop_part` and `metric=weekly_pct`, compute `WeeklyPct`, `TasksWithoutPct`, and `WeeklyLimit` |
| `internal/store/stats_loops.go` (new) | `Store.StatsLoops` and `Store.StatsLoopRuns` |
| `internal/store/stats_loops_test.go` (new) | Store tests for `loop` filter, `loop_part` grouping, orchestrator passes, deleted loops, agy/unpriced tasks, `StatsLoops`, `StatsLoopRuns`, and adding-up invariants |
| `internal/api/weekly_limits.go` (new) | `GET` and `PUT /api/runner/weekly-limits` handlers |
| `internal/api/weekly_limits_test.go` (new) | HTTP tests for `GET` and `PUT /api/runner/weekly-limits` |
| `internal/api/stats.go` | Read `loop` query param in `statsFilter`; add `getStatsLoops` and `getStatsLoopRuns` handlers |
| `internal/api/api.go` | Register `GET`/`PUT /api/runner/weekly-limits`, `GET /api/stats/loops`, `GET /api/stats/loops/{id}/runs` |
| `internal/api/stats_loops_test.go` (new) | HTTP tests for all new/updated stats endpoints, older-app `cost_usd` compatibility, and end-to-end adding-up invariants |
| `internal/runner/client.go` | Add `WeeklyLimitStatus` and `PutWeeklyLimitReadings` client methods |
| `internal/runner/weeklylimits.go` (new) | `cswap list --json` parser, `PollWeeklyLimits`, `weeklyLimitLoop` (every 30 minutes) |
| `internal/runner/weeklylimits_test.go` (new) | Runner tests with fake `cswap` script, Claude transcripts, restart seeding, stale skip, and failed-PUT retry |
| `internal/runner/runner.go` | Add `CswapBin`, `WeeklyLimitInterval`, `WeeklyLimitNow` fields and start `go r.weeklyLimitLoop(ctx)` in `Run` |
| `cmd/claudio-runner/main.go` | Add `-cswap` and `-weekly-limit-interval` flags and wire `Runner.CswapBin` / `Runner.WeeklyLimitInterval` |

---

### Task 1: Missing Claude Model Prices (`claude-opus-5-6` and Haiku 5.5 Cache Prices)

**Files:**
- Modify: `internal/usage/tables.go`
- Modify: `internal/usage/tables_test.go`

Prices verified directly from Anthropic's official pricing page (`https://platform.claude.com/docs/en/about-claude/pricing`) and Opus 5.6 overview (`https://platform.claude.com/docs/en/models/opus-5-6/overview`):
- `claude-opus-5-6`: 1,000,000 context window; Input `$4/MTok`, Output `$20/MTok`, 5m cache write `$5/MTok` (`1.25x`), 1h cache write `$8/MTok` (`2x`), Cache read `$0.20/MTok` (`0.05x`).
- `claude-haiku-5-5` (standard prompts up to 100K tokens): Input `$0.10/MTok`, Output `$0.50/MTok`, 5m cache write `$0.125/MTok` (`1.25x`), 1h cache write `$0.20/MTok` (`2x`), Cache read `$0.01/MTok` (`0.10x`).

- [ ] **Step 1: Write the failing tests in `internal/usage/tables_test.go`**

In `internal/usage/tables_test.go`:
1. Add `"claude-opus-5-6": 1_000_000` and `"claude-opus-5-6[1m]": 1_000_000` to `TestContextWindow`.
2. Add `TestCostOpus56` and `TestCostHaiku55WithCache`, and update `TestCostUnknownWhenUnpriced` (Haiku cache pricing is now known):

```go
func TestCostOpus56(t *testing.T) {
	// Opus 5.6: $4/M input, $20/M output, $0.20/M cache read, $5/M 5m write, $8/M 1h write.
	got, ok := Cost("claude-opus-5-6", Tokens{
		Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite5m: 1_000_000, CacheWrite1h: 1_000_000,
	})
	if !ok || !near(got, 37.20) {
		t.Fatalf("Cost(opus-5-6) = %v, %v; want 37.20, true", got, ok)
	}
	if got2, ok := Cost("claude-opus-5-6[1m]", Tokens{Input: 500_000}); !ok || !near(got2, 2.0) {
		t.Fatalf("Cost(opus-5-6[1m]) = %v, %v; want 2.0, true", got2, ok)
	}
}

func TestCostHaiku55WithCache(t *testing.T) {
	// Haiku 5.5 (<=100K): $0.10/M input, $0.50/M output, $0.01/M cache read, $0.125/M 5m write, $0.20/M 1h write.
	got, ok := Cost("claude-haiku-5-5", Tokens{
		Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite5m: 1_000_000, CacheWrite1h: 1_000_000,
	})
	if !ok || !near(got, 0.935) {
		t.Fatalf("Cost(haiku-5-5 with cache) = %v, %v; want 0.935, true", got, ok)
	}
}

func TestCostUnknownWhenUnpriced(t *testing.T) {
	if _, ok := Cost("mystery-model", Tokens{Input: 1}); ok {
		t.Error("an unknown model must not be priced")
	}
	got, ok := Cost("claude-haiku-5-5", Tokens{Input: 1000, Output: 1000})
	if !ok || !near(got, 0.0006) {
		t.Errorf("haiku without cache = %v, %v; want 0.0006, true", got, ok)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/usage -v -run 'TestContextWindow|TestCost'`
Expected: FAIL (`ContextWindow("claude-opus-5-6") = 0`, `Cost(opus-5-6) = 0, false`, `Cost(haiku-5-5 with cache) = 0, false`).

- [ ] **Step 3: Update `internal/usage/tables.go` with `claude-opus-5-6` and Haiku 5.5 cache prices**

In `internal/usage/tables.go`, update `contextWindows` and `prices`:

```go
// contextWindows is each model's context window in tokens. Claude Code does not record it
// and the runner has no API key to ask the Models API, so it is a table (spec 3.4).
// Source: Anthropic model table (claude-api reference, cached 2026-11-03);
// claude-sonnet-5-6 from https://platform.claude.com/docs/en/models/sonnet-5-6/overview (2026-12-24);
// claude-opus-5-6 from https://platform.claude.com/docs/en/models/opus-5-6/overview (2027-01-01).
var contextWindows = map[string]int64{
	"claude-opus-5-5":   1_000_000,
	"claude-opus-5-6":   1_000_000,
	"claude-sonnet-5-5": 1_000_000,
	"claude-sonnet-5-6": 1_000_000,
	"claude-haiku-5-5":  1_000_000,
	"claude-fable-5-2":  1_000_000,
}

// prices, same source and date as contextWindows (spec 3.5); claude-sonnet-5-6 (2026-12-24),
// claude-opus-5-6 and claude-haiku-5-5 cache read (2027-01-01) from
// https://platform.claude.com/docs/en/about-claude/pricing. Haiku 5.5 uses its standard
// <=100K prompt tier ($0.10/$0.50/$0.01 per MTok; 5m write 1.25x = $0.125, 1h write 2x = $0.20).
var prices = map[string]ModelPrice{
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.20, CacheKnown: true},
	"claude-opus-5-6":   {Input: 4, Output: 20, CacheRead: 0.20, CacheKnown: true},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: 0.10, CacheKnown: true},
	"claude-sonnet-5-6": {Input: 2, Output: 10, CacheRead: 0.10, CacheKnown: true},
	"claude-haiku-5-5":  {Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheKnown: true},
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: 0.20, CacheKnown: true},
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/usage -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/usage/tables.go internal/usage/tables_test.go
git commit -m "feat(usage): add claude-opus-5-6 and haiku-5-5 cache prices from Anthropic pricing"
```

---

### Task 2: Per-Account PC Claude Transcript Weight Over a Time Window

**Files:**
- Create: `internal/usage/weight.go`
- Create: `internal/usage/weight_test.go`

To measure an account's weekly limit size, the runner needs the total API-cost weight of **all** Claude sessions of that account on the PC in `(since, until]` — Claudio tasks, orchestrator passes, subagents, and the user's own interactive Claude Code sessions outside Claudio — without double-counting sessions that span multiple 30-minute polls.

- [ ] **Step 1: Write failing tests in `internal/usage/weight_test.go`**

Create `internal/usage/weight_test.go`:

```go
package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeWeightFixture(t *testing.T, path, content string, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if !modTime.IsZero() {
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
}

func TestClaudeAccountWeightWindowSubagentsAndAccountFilter(t *testing.T) {
	home := t.TempDir()
	// Account A has two config dirs (~/.claude and a claude-swap session dir) plus a symlink to one.
	dirA1 := filepath.Join(home, ".claude")
	dirA2 := filepath.Join(home, "1-alice_example.com")
	dirA2Link := filepath.Join(home, "link-alice")
	dirB := filepath.Join(home, "2-bob_example.com")
	for _, d := range []string{dirA1, dirA2, dirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"),
		[]byte(`{"oauthAccount":{"emailAddress":"alice@example.com"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dirA2, dirA2Link); err != nil {
		t.Fatal(err)
	}

	since := ts(t, "2027-01-01T10:00:00Z")
	until := ts(t, "2027-01-01T10:30:00Z")

	// Session in dirA1 (outside Claudio):
	// - msg_early at 09:59:59 (before since -> excluded)
	// - msg_stream chunk 1 at 10:05:00 (out 100) and final chunk at 10:05:02 (out 1_000_000) -> deduped, $20
	// - msg_late at 10:30:01 (after until -> excluded)
	// - <synthetic> -> excluded
	writeWeightFixture(t, filepath.Join(dirA1, "projects", "-home-u-notes", "s1.jsonl"),
		`{"type":"assistant","timestamp":"2027-01-01T09:59:59Z","message":{"id":"msg_early","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}
{"type":"assistant","timestamp":"2027-01-01T10:05:00Z","message":{"id":"msg_stream","model":"claude-opus-5-6","usage":{"input_tokens":0,"output_tokens":100}}}
{"type":"assistant","timestamp":"2027-01-01T10:05:02Z","message":{"id":"msg_stream","model":"claude-opus-5-6","usage":{"input_tokens":0,"output_tokens":1000000}}}
{"type":"assistant","timestamp":"2027-01-01T10:30:01Z","message":{"id":"msg_late","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}
{"type":"assistant","timestamp":"2027-01-01T10:10:00Z","message":{"id":"msg_syn","model":"<synthetic>","usage":{"input_tokens":1000000,"output_tokens":1000000}}}
`, until)

	// Subagent in dirA2 (Haiku 5.5 with cache read + 5m cache write):
	// 1M cache read ($0.01) + 1M 5m cache write ($0.125) = $0.135.
	writeWeightFixture(t, filepath.Join(dirA2, "projects", "-home-u-app", "s2", "subagents", "agent-1.jsonl"),
		`{"type":"assistant","timestamp":"2027-01-01T10:30:00Z","message":{"id":"msg_sub","model":"claude-haiku-5-5","usage":{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":1000000,"cache_creation_input_tokens":1000000}}}
`, until)

	// Old file in dirA2 whose ModTime is before since -> skipped fast.
	writeWeightFixture(t, filepath.Join(dirA2, "projects", "-home-u-old", "old.jsonl"),
		`{"type":"assistant","timestamp":"2027-01-01T10:15:00Z","message":{"id":"msg_old","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}
`, since.Add(-time.Minute))

	// Another account (bob) in the same time window -> must not count for alice.
	writeWeightFixture(t, filepath.Join(dirB, "projects", "-home-u-bob", "sb.jsonl"),
		`{"type":"assistant","timestamp":"2027-01-01T10:15:00Z","message":{"id":"msg_bob","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}
`, until)

	got, err := ClaudeAccountWeight([]string{dirA1, dirA2, dirA2Link, dirB}, "ALICE@example.com", since, until)
	if err != nil {
		t.Fatal(err)
	}
	if !near(got, 20.135) {
		t.Fatalf("ClaudeAccountWeight(alice) = %v, want 20.135", got)
	}

	gotBob, err := ClaudeAccountWeight([]string{dirA1, dirA2, dirB}, "bob@example.com", since, until)
	if err != nil {
		t.Fatal(err)
	}
	if !near(gotBob, 4.0) {
		t.Fatalf("ClaudeAccountWeight(bob) = %v, want 4.0", gotBob)
	}

	// Empty or inverted window returns 0.
	if zero, err := ClaudeAccountWeight([]string{dirA1}, "alice@example.com", until, since); err != nil || zero != 0 {
		t.Fatalf("inverted window = %v, %v; want 0, nil", zero, err)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/usage -run TestClaudeAccountWeight`
Expected: FAIL to compile (`undefined: ClaudeAccountWeight`).

- [ ] **Step 3: Implement `internal/usage/weight.go`**

Create `internal/usage/weight.go`:

```go
package usage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ClaudeAccountWeight sums the API-cost weight (USD) of every Claude assistant API call
// recorded on disk for account across configDirs whose timestamp falls in (since, until].
// It walks every project and subagents/ folder under each matching config dir (including
// interactive sessions outside Claudio), deduplicates streaming chunks by message id, skips
// files whose mtime precedes since, and deduplicates symlinked config dirs.
func ClaudeAccountWeight(configDirs []string, account string, since, until time.Time) (float64, error) {
	account = strings.TrimSpace(account)
	if account == "" || !until.After(since) {
		return 0, nil
	}
	seenDirs := map[string]bool{}
	var total float64
	for _, dir := range configDirs {
		canonical := filepath.Clean(dir)
		if real, err := filepath.EvalSymlinks(canonical); err == nil {
			canonical = real
		}
		if seenDirs[canonical] {
			continue
		}
		seenDirs[canonical] = true

		acc, _ := ClaudeAccount(dir)
		if !strings.EqualFold(acc, account) {
			continue
		}
		projectsDir := filepath.Join(dir, "projects")
		if _, err := os.Stat(projectsDir); err != nil {
			continue
		}
		err := filepath.WalkDir(projectsDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable subfolder must not stop the scan
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
				return nil
			}
			if info, err := d.Info(); err == nil && info.ModTime().Before(since) {
				return nil
			}
			w, err := fileWeightInWindow(path, since, until)
			if err != nil {
				return nil
			}
			total += w
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

type timedCall struct {
	model string
	usage claudeUsage
	ts    time.Time
}

// fileWeightInWindow reads one JSONL transcript, deduplicates assistant calls by message id
// (keeping the chunk with the largest OutputTokens, matching readClaudeFile), and sums Cost
// for every deduplicated call whose timestamp lies in (since, until].
func fileWeightInWindow(path string, since, until time.Time) (float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	var calls []timedCall
	byID := map[string]int{}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			addTimedCall(line, &calls, byID)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}

	var total float64
	for _, c := range calls {
		if c.ts.IsZero() || !c.ts.After(since) || c.ts.After(until) {
			continue
		}
		w5, w1 := c.usage.CacheSplit.M5, c.usage.CacheSplit.H1
		if w5+w1 == 0 {
			w5 = c.usage.CacheCreation
		}
		if usd, ok := Cost(c.model, Tokens{
			Input:        c.usage.InputTokens,
			Output:       c.usage.OutputTokens,
			CacheRead:    c.usage.CacheRead,
			CacheWrite5m: w5,
			CacheWrite1h: w1,
		}); ok {
			total += usd
		}
	}
	return total, nil
}

func addTimedCall(line []byte, calls *[]timedCall, byID map[string]int) {
	var l struct {
		Type      string          `json:"type"`
		Timestamp string          `json:"timestamp"`
		Message   json.RawMessage `json:"message"`
	}
	if json.Unmarshal(line, &l) != nil || l.Type != "assistant" {
		return
	}
	var m claudeMessage
	if json.Unmarshal(l.Message, &m) != nil || m.Usage == nil || m.Model == "" || m.Model == "<synthetic>" {
		return
	}
	ts, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
	call := timedCall{model: m.Model, usage: *m.Usage, ts: ts}
	if m.ID == "" {
		*calls = append(*calls, call)
		return
	}
	if i, seen := byID[m.ID]; seen {
		if call.usage.OutputTokens > (*calls)[i].usage.OutputTokens {
			(*calls)[i] = call
		}
		return
	}
	byID[m.ID] = len(*calls)
	*calls = append(*calls, call)
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/usage -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/usage/weight.go internal/usage/weight_test.go
git commit -m "feat(usage): add ClaudeAccountWeight to sum PC Claude weight per account over a window"
```

---

### Task 3: Weekly Limit Models, SQLite Schema, and Store Calculations

**Files:**
- Create: `internal/model/weekly_limits.go`
- Create: `internal/store/weekly_limits.go`
- Modify: `internal/store/store.go`
- Create: `internal/store/weekly_limits_test.go`

Implements spec section 7.4's weekly limit estimation and all five Weekly limit test cases of section 9:
- Rising readings (`>= 10` percentage points in the same reset period -> `deltaWeight * 100 / deltaPct`).
- A reset between two readings (detected when `|cur.ResetsAt - prev.ResetsAt| > 1h`, `cur.ReadAt >= prev.ResetsAt`, or `cur.Pct < prev.Pct`; cross-reset `weight_usd` is excluded from both segments).
- Active accounts: those read within the last 7 days; an active account with no size yet takes the average of the other active accounts that do have a size (`estimated: true`).
- 4-week rolling max per account (largest measured size in `[W-21d, W]`, with fallback to most recent earlier measurement if a quiet 4-week stretch had no 10-point rise).
- Past weeks keep their stored size; weeks before the first measured week use the first measured week's size; before any measurement exists, `Measured == false` and `weekly_pct` is `nil`.

- [ ] **Step 1: Write the failing store tests in `internal/store/weekly_limits_test.go`**

Create `internal/store/weekly_limits_test.go`:

```go
package store

import (
	"errors"
	"math"
	"testing"
	"time"

	"claudio/internal/model"
)

func nearPct(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestWeeklyLimitNoSizeYetAndRisingReadings(t *testing.T) {
	s, now := newStore(t)
	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) // Tue of week 2026-12-21
	reset := time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)
	*now = base

	// Before any readings: not measured.
	st, err := s.WeeklyLimitStatus()
	if err != nil {
		t.Fatal(err)
	}
	if st.Measured || st.TotalWeekSize != nil || len(st.Accounts) != 0 {
		t.Fatalf("empty status: %+v", st)
	}
	sc, err := s.loadWeeklyScale()
	if err != nil {
		t.Fatal(err)
	}
	ten := 10.0
	if p := sc.pct(&ten, base); p != nil {
		t.Fatalf("pct before measurement = %v, want nil", *p)
	}

	// Reading 1 (baseline) and Reading 2 (+5 pts < 10): still not measured.
	st, err = s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: base, Pct: 10, ResetsAt: reset, WeightUSD: 0},
		{Account: "a@example.com", ReadAt: base.Add(30 * time.Minute), Pct: 15, ResetsAt: reset, WeightUSD: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	*now = base.Add(30 * time.Minute)
	if st.Measured || st.TotalWeekSize != nil || len(st.Accounts) != 1 {
		t.Fatalf("below 10-pt rise: %+v", st)
	}

	// Reading 3 (+10 pts total, $200 total weight -> 100% = $2000).
	*now = base.Add(time.Hour)
	st, err = s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: *now, Pct: 20, ResetsAt: reset, WeightUSD: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 2000) {
		t.Fatalf("after 10-pt rise: %+v, want total_week_size=2000", st)
	}
	if len(st.Accounts) != 1 || st.Accounts[0].Estimated || st.Accounts[0].WeekSize == nil || !nearPct(*st.Accounts[0].WeekSize, 2000) {
		t.Fatalf("accounts: %+v", st.Accounts)
	}
	sc, err = s.loadWeeklyScale()
	if err != nil {
		t.Fatal(err)
	}
	if p := sc.pct(&ten, base); p == nil || !nearPct(*p, 0.5) {
		t.Fatalf("pct($10 / 2000) = %v, want 0.5", p)
	}
}

func TestWeeklyLimitResetBetweenReadings(t *testing.T) {
	s, now := newStore(t)
	t1 := time.Date(2026, 12, 24, 19, 0, 0, 0, time.UTC)
	reset1 := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	reset2 := reset1.Add(7 * 24 * time.Hour)
	*now = t1.Add(2 * time.Hour)

	// Rise of 8 pts before reset (< 10), then reset with $999 cross-reset weight that must be ignored,
	// then a clean +10 pt rise with $250 weight -> week size must be 2500.
	st, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: t1, Pct: 20, ResetsAt: reset1, WeightUSD: 0},
		{Account: "a@example.com", ReadAt: t1.Add(30 * time.Minute), Pct: 28, ResetsAt: reset1, WeightUSD: 160},
		{Account: "a@example.com", ReadAt: t1.Add(90 * time.Minute), Pct: 5, ResetsAt: reset2, WeightUSD: 999},
		{Account: "a@example.com", ReadAt: t1.Add(2 * time.Hour), Pct: 15, ResetsAt: reset2, WeightUSD: 250},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 2500) {
		t.Fatalf("after reset: %+v, want 2500", st)
	}

	// A pct drop even with the same resets_at also starts a new segment and discards its weight.
	t2 := t1.Add(4 * time.Hour)
	*now = t2.Add(time.Hour)
	st, err = s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: t2, Pct: 2, ResetsAt: reset2, WeightUSD: 800},
		{Account: "a@example.com", ReadAt: t2.Add(30 * time.Minute), Pct: 12, ResetsAt: reset2, WeightUSD: 300},
	})
	if err != nil {
		t.Fatal(err)
	}
	// New segment measured 3000 > 2500, so max in this week becomes 3000 (not 800+300=11000).
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 3000) {
		t.Fatalf("after pct-drop reset: %+v, want 3000", st)
	}
}

func TestWeeklyLimitUnreadableAccountAndAverageFallback(t *testing.T) {
	s, now := newStore(t)
	w1 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) // week 2026-12-21
	reset1 := w1.Add(5 * 24 * time.Hour)
	*now = w1.Add(time.Hour)

	// Account A measures 2000; Account B is read in the same 7-day window with no 10-pt rise yet.
	// B takes the average of A (2000) with estimated=true, so total = 4000.
	st, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: w1, Pct: 10, ResetsAt: reset1, WeightUSD: 0},
		{Account: "a@example.com", ReadAt: w1.Add(time.Hour), Pct: 20, ResetsAt: reset1, WeightUSD: 200},
		{Account: "b@example.com", ReadAt: w1.Add(time.Hour), Pct: 3, ResetsAt: reset1, WeightUSD: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 4000) || len(st.Accounts) != 2 {
		t.Fatalf("with estimated B: %+v, want 4000 across 2 accounts", st)
	}
	if st.Accounts[0].Account != "a@example.com" || st.Accounts[0].Estimated {
		t.Fatalf("account A: %+v", st.Accounts[0])
	}
	if st.Accounts[1].Account != "b@example.com" || !st.Accounts[1].Estimated || !nearPct(*st.Accounts[1].WeekSize, 2000) {
		t.Fatalf("account B should be estimated 2000: %+v", st.Accounts[1])
	}

	// 8 days later (week 2026-12-28): B cannot be read (> 7 days stale), only A is read -> total drops to 2000.
	w2 := w1.Add(8 * 24 * time.Hour)
	reset2 := w2.Add(5 * 24 * time.Hour)
	*now = w2
	st, err = s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "a@example.com", ReadAt: w2, Pct: 5, ResetsAt: reset2, WeightUSD: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Measured || st.TotalWeekSize == nil || !nearPct(*st.TotalWeekSize, 2000) || len(st.Accounts) != 1 {
		t.Fatalf("after B became unreadable: %+v, want 2000 across 1 account", st)
	}
}

func TestWeeklyLimitPastWeeksKeepSizeAndFourWeekRollingMax(t *testing.T) {
	s, now := newStore(t)
	w0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) // week 2026-12-14 (before first measurement)
	w1 := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) // week 2026-12-21
	w2 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) // week 2026-12-28
	w3 := time.Date(2027, 1, 6, 12, 0, 0, 0, time.UTC)   // week 2027-01-04
	w6 := time.Date(2027, 1, 27, 12, 0, 0, 0, time.UTC)  // week 2027-01-25 (5 weeks after w1)

	recordPair := func(acc string, at time.Time, deltaWeight float64) {
		t.Helper()
		*now = at.Add(time.Hour)
		reset := at.Add(3 * 24 * time.Hour)
		if _, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
			{Account: acc, ReadAt: at, Pct: 10, ResetsAt: reset, WeightUSD: 0},
			{Account: acc, ReadAt: at.Add(time.Hour), Pct: 20, ResetsAt: reset, WeightUSD: deltaWeight},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Week 1: only account A, size 2000.
	recordPair("a@example.com", w1, 200)
	// Week 2: A measures 1000 (other-machine use -> 4-week max keeps 2000!) and B joins with 3000 -> total 5000.
	recordPair("a@example.com", w2, 100)
	recordPair("b@example.com", w2, 300)
	// Week 3: A measures 1500 (still within 4 weeks of w1's 2000 -> keeps 2000); B measures 3000 -> total 5000.
	recordPair("a@example.com", w3, 150)
	recordPair("b@example.com", w3, 300)
	// Week 6 (5 weeks after w1, w1 aged out of 4-week window): only A is active and measures 1500 -> total 1500.
	recordPair("a@example.com", w6, 150)

	sc, err := s.loadWeeklyScale()
	if err != nil {
		t.Fatal(err)
	}
	cost := 10.0
	for _, tc := range []struct {
		name string
		at   time.Time
		want float64
	}{
		{"before first measurement uses w1 (2000)", w0, 0.5},
		{"w1 keeps 2000", w1, 0.5},
		{"w2 keeps 5000 (4w max kept A=2000 + B=3000)", w2, 0.2},
		{"w3 keeps 5000", w3, 0.2},
		{"w6 adapts to 1500 after w1 aged out", w6, 10.0 * 100.0 / 1500.0},
	} {
		got := sc.pct(&cost, tc.at)
		if got == nil || !nearPct(*got, tc.want) {
			t.Errorf("%s: got %v, want %.6f", tc.name, got, tc.want)
		}
	}
}

func TestRecordWeeklyLimitReadingsValidation(t *testing.T) {
	s, _ := newStore(t)
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	for _, bad := range [][]model.WeeklyLimitReading{
		nil,
		{{Account: "", ReadAt: now, Pct: 10, ResetsAt: reset}},
		{{Account: "a@x", ReadAt: time.Time{}, Pct: 10, ResetsAt: reset}},
		{{Account: "a@x", ReadAt: now, Pct: 10, ResetsAt: time.Time{}}},
		{{Account: "a@x", ReadAt: now, Pct: -1, ResetsAt: reset}},
		{{Account: "a@x", ReadAt: now, Pct: 10, ResetsAt: reset, WeightUSD: -5}},
	} {
		if _, err := s.RecordWeeklyLimitReadings(bad); !errors.Is(err, ErrInvalidWeeklyLimit) {
			t.Errorf("readings %+v: err = %v, want ErrInvalidWeeklyLimit", bad, err)
		}
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/store -run TestWeeklyLimit`
Expected: FAIL to compile (`undefined: model.WeeklyLimitReading`, `s.WeeklyLimitStatus undefined`).

- [ ] **Step 3: Create `internal/model/weekly_limits.go`**

Create `internal/model/weekly_limits.go`:

```go
package model

import "time"

// WeeklyLimitReading is one 30-minute sample of an account's 7-day percentage from
// `cswap list --json`, paired with the PC Claude API-cost weight seen since the previous reading.
type WeeklyLimitReading struct {
	Account   string    `json:"account"`
	ReadAt    time.Time `json:"read_at"`
	Pct       float64   `json:"pct"`
	ResetsAt  time.Time `json:"resets_at"`
	WeightUSD float64   `json:"weight_usd"`
}

// PutWeeklyLimitsRequest is the body of PUT /api/runner/weekly-limits.
type PutWeeklyLimitsRequest struct {
	Readings []WeeklyLimitReading `json:"readings"`
}

// WeeklyLimitAccount describes one Claude account currently counted toward 100% of the weekly
// limit (those read in the last 7 days).
type WeeklyLimitAccount struct {
	Account    string    `json:"account"`
	LastReadAt time.Time `json:"last_read_at"`
	WeekSize   *float64  `json:"week_size,omitempty"` // nil when no account has been measured yet
	Estimated  bool      `json:"estimated"`           // true when WeekSize is the average of other active accounts
}

// WeeklyLimitStatus reports which accounts currently make up 100% of the weekly limit, when
// each was last read, and whether a weekly limit size has been measured yet.
type WeeklyLimitStatus struct {
	Measured      bool                 `json:"measured"`
	TotalWeekSize *float64             `json:"total_week_size,omitempty"`
	Accounts      []WeeklyLimitAccount `json:"accounts"`
}
```

- [ ] **Step 4: Create `internal/store/weekly_limits.go` and wire `migrateWeeklyLimits` in `internal/store/store.go`**

Create `internal/store/weekly_limits.go`:

```go
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"claudio/internal/model"
)

// ErrInvalidWeeklyLimit is returned by RecordWeeklyLimitReadings for invalid input.
var ErrInvalidWeeklyLimit = errors.New("invalid weekly limit reading")

const (
	// minWeeklyRisePct is the minimum percentage-point increase within one reset cycle
	// required before a week-size measurement is accepted (spec 7.4).
	minWeeklyRisePct = 10.0
	// weeklyActiveWindow is how recently an account must have been readable to count toward 100%.
	weeklyActiveWindow = 7 * 24 * time.Hour
	// resetJitterGrace tolerates minor clock/API jitter in Anthropic's resetsAt timestamp
	// within the same weekly cycle; an actual weekly reset shifts resetsAt by ~7 days.
	resetJitterGrace = time.Hour
)

const weeklyLimitSchema = `
CREATE TABLE IF NOT EXISTS weekly_limit_readings (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	account     TEXT NOT NULL,
	read_at     INTEGER NOT NULL,
	pct         REAL NOT NULL,
	resets_at   INTEGER NOT NULL,
	weight_usd  REAL NOT NULL DEFAULT 0,
	UNIQUE(account, read_at)
);
CREATE INDEX IF NOT EXISTS weekly_limit_readings_account_time ON weekly_limit_readings(account, read_at);

CREATE TABLE IF NOT EXISTS weekly_limits (
	week_start      TEXT NOT NULL,
	account         TEXT NOT NULL,
	measured_size   REAL,
	effective_size  REAL,
	estimated       INTEGER NOT NULL DEFAULT 0,
	last_read_at    INTEGER NOT NULL,
	updated_at      INTEGER NOT NULL,
	PRIMARY KEY (week_start, account)
);
CREATE INDEX IF NOT EXISTS weekly_limits_week ON weekly_limits(week_start);
`

func (s *Store) migrateWeeklyLimits() error {
	if _, err := s.db.Exec(weeklyLimitSchema); err != nil {
		return fmt.Errorf("weekly limits schema: %w", err)
	}
	return nil
}

// weekStart returns the Monday UTC YYYY-MM-DD of t's calendar week (matching GroupByWeek).
func weekStart(t time.Time) string {
	u := t.UTC()
	monday := u.AddDate(0, 0, -((int(u.Weekday()) + 6) % 7))
	return monday.Format("2006-01-02")
}

// weekStartShift shifts a YYYY-MM-DD Monday key by deltaDays days.
func weekStartShift(week string, deltaDays int) string {
	t, err := time.ParseInLocation("2006-01-02", week, time.UTC)
	if err != nil {
		return week
	}
	return t.AddDate(0, 0, deltaDays).Format("2006-01-02")
}

func validateWeeklyLimitReading(r model.WeeklyLimitReading) (model.WeeklyLimitReading, error) {
	r.Account = strings.TrimSpace(r.Account)
	if r.Account == "" || len(r.Account) > 320 || strings.ContainsAny(r.Account, " \t\r\n") {
		return r, fmt.Errorf("%w: account is required", ErrInvalidWeeklyLimit)
	}
	if r.ReadAt.IsZero() || r.ResetsAt.IsZero() {
		return r, fmt.Errorf("%w: read_at and resets_at are required", ErrInvalidWeeklyLimit)
	}
	if math.IsNaN(r.Pct) || math.IsInf(r.Pct, 0) || r.Pct < 0 {
		return r, fmt.Errorf("%w: pct must be >= 0", ErrInvalidWeeklyLimit)
	}
	if math.IsNaN(r.WeightUSD) || math.IsInf(r.WeightUSD, 0) || r.WeightUSD < 0 {
		return r, fmt.Errorf("%w: weight_usd must be >= 0", ErrInvalidWeeklyLimit)
	}
	return r, nil
}

// RecordWeeklyLimitReadings stores readings from the runner, updates per-week account sizes
// (leaving past calendar weeks untouched), and returns the current WeeklyLimitStatus.
func (s *Store) RecordWeeklyLimitReadings(readings []model.WeeklyLimitReading) (model.WeeklyLimitStatus, error) {
	if len(readings) == 0 {
		return model.WeeklyLimitStatus{}, fmt.Errorf("%w: at least one reading required", ErrInvalidWeeklyLimit)
	}
	norm := make([]model.WeeklyLimitReading, len(readings))
	for i, r := range readings {
		var err error
		if norm[i], err = validateWeeklyLimitReading(r); err != nil {
			return model.WeeklyLimitStatus{}, err
		}
	}
	// Process chronologically so batch uploads match sequential polling deterministically.
	slices.SortFunc(norm, func(a, b model.WeeklyLimitReading) int {
		if c := a.ReadAt.Compare(b.ReadAt); c != 0 {
			return c
		}
		return strings.Compare(a.Account, b.Account)
	})

	err := s.inTx(func(tx *Store) error {
		for _, r := range norm {
			if _, err := tx.db.Exec(`INSERT INTO weekly_limit_readings(account, read_at, pct, resets_at, weight_usd)
				VALUES(?,?,?,?,?)
				ON CONFLICT(account, read_at) DO UPDATE SET
					pct=excluded.pct, resets_at=excluded.resets_at, weight_usd=excluded.weight_usd`,
				r.Account, r.ReadAt.UnixMilli(), r.Pct, r.ResetsAt.UnixMilli(), r.WeightUSD); err != nil {
				return err
			}
			if err := tx.updateWeeklyLimitsAt(r.Account, r.ReadAt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return model.WeeklyLimitStatus{}, err
	}
	return s.WeeklyLimitStatus()
}

type readingRow struct {
	readAt    time.Time
	pct       float64
	resetsAt  time.Time
	weightUSD float64
}

func sameWeeklyCycle(prev, cur readingRow) bool {
	if cur.pct < prev.pct {
		return false
	}
	if !cur.readAt.Before(prev.resetsAt) {
		return false
	}
	diff := cur.resetsAt.Sub(prev.resetsAt)
	if diff < 0 {
		diff = -diff
	}
	return diff <= resetJitterGrace
}

// measureAccountSegment inspects account's contiguous same-week segment ending at readAt.
// Returns (size, true) when pct rose by at least minWeeklyRisePct with positive weight.
func (s *Store) measureAccountSegment(account string, readAt time.Time) (float64, bool, error) {
	since := readAt.Add(-14 * 24 * time.Hour).UnixMilli()
	rows, err := s.db.Query(`SELECT read_at, pct, resets_at, weight_usd FROM weekly_limit_readings
		WHERE account=? AND read_at>=? AND read_at<=? ORDER BY read_at ASC`,
		account, since, readAt.UnixMilli())
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	var list []readingRow
	for rows.Next() {
		var r readingRow
		var readMS, resetMS int64
		if err := rows.Scan(&readMS, &r.pct, &resetMS, &r.weightUSD); err != nil {
			return 0, false, err
		}
		r.readAt, r.resetsAt = time.UnixMilli(readMS), time.UnixMilli(resetMS)
		list = append(list, r)
	}
	if err := rows.Err(); err != nil || len(list) < 2 {
		return 0, false, err
	}
	start := len(list) - 1
	for start > 0 && sameWeeklyCycle(list[start-1], list[start]) {
		start--
	}
	seg := list[start:]
	deltaPct := seg[len(seg)-1].pct - seg[0].pct
	if deltaPct < minWeeklyRisePct {
		return 0, false, nil
	}
	var deltaWeight float64
	for i := 1; i < len(seg); i++ {
		deltaWeight += seg[i].weightUSD
	}
	if deltaWeight <= 0 {
		return 0, false, nil
	}
	return deltaWeight * 100.0 / deltaPct, true, nil
}

// resolvedAccountSize returns the largest measured_size for account across the 4 calendar
// weeks ending at week ([week-21d, week]), falling back to the most recent earlier measurement
// if no measurement happened in those 4 weeks. ok is false if account has never been measured.
func (s *Store) resolvedAccountSize(account, week string) (float64, bool, error) {
	fourWeeksAgo := weekStartShift(week, -21)
	var maxSize sql.NullFloat64
	if err := s.db.QueryRow(`SELECT MAX(measured_size) FROM weekly_limits
		WHERE account=? AND week_start>=? AND week_start<=? AND measured_size IS NOT NULL`,
		account, fourWeeksAgo, week).Scan(&maxSize); err != nil {
		return 0, false, err
	}
	if maxSize.Valid && maxSize.Float64 > 0 {
		return maxSize.Float64, true, nil
	}
	var earlier sql.NullFloat64
	err := s.db.QueryRow(`SELECT measured_size FROM weekly_limits
		WHERE account=? AND week_start<? AND measured_size IS NOT NULL
		ORDER BY week_start DESC LIMIT 1`, account, fourWeeksAgo).Scan(&earlier)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if earlier.Valid && earlier.Float64 > 0 {
		return earlier.Float64, true, nil
	}
	return 0, false, nil
}

// updateWeeklyLimitsAt updates only the calendar week of readAt (never touching past weeks).
func (s *Store) updateWeeklyLimitsAt(account string, readAt time.Time) error {
	w := weekStart(readAt)
	nowMS := s.Now().UnixMilli()

	// 1. Update this account's measured_size in week w if this segment reached >= 10 points.
	if measured, ok, err := s.measureAccountSegment(account, readAt); err != nil {
		return err
	} else if ok {
		var prev sql.NullFloat64
		err := s.db.QueryRow(`SELECT measured_size FROM weekly_limits WHERE week_start=? AND account=?`, w, account).Scan(&prev)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		best := measured
		if prev.Valid && prev.Float64 > best {
			best = prev.Float64
		}
		if _, err := s.db.Exec(`INSERT INTO weekly_limits(week_start, account, measured_size, effective_size, estimated, last_read_at, updated_at)
			VALUES(?,?,?,NULL,0,?,?)
			ON CONFLICT(week_start, account) DO UPDATE SET
				measured_size=excluded.measured_size, last_read_at=MAX(weekly_limits.last_read_at, excluded.last_read_at), updated_at=excluded.updated_at`,
			w, account, best, readAt.UnixMilli(), nowMS); err != nil {
			return err
		}
	}

	// 2. Find all accounts readable in [readAt - 7d, readAt].
	activeSince := readAt.Add(-weeklyActiveWindow).UnixMilli()
	rows, err := s.db.Query(`SELECT account, MAX(read_at) FROM weekly_limit_readings
		WHERE read_at>=? AND read_at<=? GROUP BY account ORDER BY account ASC`,
		activeSince, readAt.UnixMilli())
	if err != nil {
		return err
	}
	type activeAcc struct {
		account    string
		lastReadMS int64
		size       float64
		hasSize    bool
	}
	var active []activeAcc
	activeSet := map[string]bool{}
	for rows.Next() {
		var a activeAcc
		if err := rows.Scan(&a.account, &a.lastReadMS); err != nil {
			rows.Close()
			return err
		}
		active = append(active, a)
		activeSet[a.account] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// 3. Resolve each active account's size and compute average for active accounts without one yet.
	var sumKnown float64
	var countKnown int
	for i := range active {
		sz, ok, err := s.resolvedAccountSize(active[i].account, w)
		if err != nil {
			return err
		}
		active[i].size, active[i].hasSize = sz, ok
		if ok {
			sumKnown += sz
			countKnown++
		}
	}
	var avgKnown float64
	if countKnown > 0 {
		avgKnown = sumKnown / float64(countKnown)
	}

	// 4. Drop carried-over unmeasured accounts in week w that aged past 7 days.
	wRows, err := s.db.Query(`SELECT account FROM weekly_limits WHERE week_start=? AND measured_size IS NULL`, w)
	if err != nil {
		return err
	}
	var drop []string
	for wRows.Next() {
		var acc string
		if err := wRows.Scan(&acc); err != nil {
			wRows.Close()
			return err
		}
		if !activeSet[acc] {
			drop = append(drop, acc)
		}
	}
	wRows.Close()
	if err := wRows.Err(); err != nil {
		return err
	}
	for _, acc := range drop {
		if _, err := s.db.Exec(`DELETE FROM weekly_limits WHERE week_start=? AND account=?`, w, acc); err != nil {
			return err
		}
	}

	// 5. Upsert effective_size and estimated flag for every active account in week w.
	for _, a := range active {
		var eff any
		estimated := 0
		switch {
		case a.hasSize:
			eff = a.size
		case countKnown > 0:
			eff = avgKnown
			estimated = 1
		}
		if _, err := s.db.Exec(`INSERT INTO weekly_limits(week_start, account, measured_size, effective_size, estimated, last_read_at, updated_at)
			VALUES(?,?,NULL,?,?,?,?)
			ON CONFLICT(week_start, account) DO UPDATE SET
				effective_size=excluded.effective_size, estimated=excluded.estimated,
				last_read_at=MAX(weekly_limits.last_read_at, excluded.last_read_at), updated_at=excluded.updated_at`,
			w, a.account, eff, estimated, a.lastReadMS, nowMS); err != nil {
			return err
		}
	}
	return nil
}

// WeeklyLimitStatus returns the accounts readable within the last 7 days of Store.Now(),
// their latest reading time, their resolved week sizes, and whether a weekly limit is measured.
func (s *Store) WeeklyLimitStatus() (model.WeeklyLimitStatus, error) {
	now := s.Now()
	w := weekStart(now)
	since := now.Add(-weeklyActiveWindow).UnixMilli()
	rows, err := s.db.Query(`SELECT account, MAX(read_at) FROM weekly_limit_readings
		WHERE read_at>=? GROUP BY account ORDER BY account ASC`, since)
	if err != nil {
		return model.WeeklyLimitStatus{}, err
	}
	type item struct {
		acc      string
		lastRead time.Time
		size     float64
		hasSize  bool
	}
	var items []item
	for rows.Next() {
		var it item
		var ms int64
		if err := rows.Scan(&it.acc, &ms); err != nil {
			rows.Close()
			return model.WeeklyLimitStatus{}, err
		}
		it.lastRead = time.UnixMilli(ms).UTC()
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return model.WeeklyLimitStatus{}, err
	}

	var sumKnown float64
	var countKnown int
	for i := range items {
		sz, ok, err := s.resolvedAccountSize(items[i].acc, w)
		if err != nil {
			return model.WeeklyLimitStatus{}, err
		}
		items[i].size, items[i].hasSize = sz, ok
		if ok {
			sumKnown += sz
			countKnown++
		}
	}
	var avgKnown float64
	if countKnown > 0 {
		avgKnown = sumKnown / float64(countKnown)
	}

	status := model.WeeklyLimitStatus{Accounts: []model.WeeklyLimitAccount{}}
	var total float64
	for _, it := range items {
		a := model.WeeklyLimitAccount{Account: it.acc, LastReadAt: it.lastRead}
		switch {
		case it.hasSize:
			v := it.size
			a.WeekSize = &v
			total += v
		case countKnown > 0:
			v := avgKnown
			a.WeekSize = &v
			a.Estimated = true
			total += v
		}
		status.Accounts = append(status.Accounts, a)
	}
	if total > 0 {
		status.Measured = true
		status.TotalWeekSize = &total
		return status, nil
	}
	// If no account was read in the last 7 days, check whether historical measurements exist.
	sc, err := s.loadWeeklyScale()
	if err != nil {
		return model.WeeklyLimitStatus{}, err
	}
	status.Measured = len(sc.weeks) > 0
	return status, nil
}

type weekTotal struct {
	weekStart string
	total     float64
}

type weeklyScale struct {
	weeks []weekTotal // sorted by weekStart ASC
}

// loadWeeklyScale loads every calendar week's total weekly limit size across counted accounts.
func (s *Store) loadWeeklyScale() (weeklyScale, error) {
	rows, err := s.db.Query(`SELECT week_start, SUM(effective_size)
		FROM weekly_limits
		WHERE effective_size IS NOT NULL
		GROUP BY week_start
		HAVING SUM(effective_size) > 0
		ORDER BY week_start ASC`)
	if err != nil {
		return weeklyScale{}, err
	}
	defer rows.Close()
	var sc weeklyScale
	for rows.Next() {
		var wt weekTotal
		if err := rows.Scan(&wt.weekStart, &wt.total); err != nil {
			return weeklyScale{}, err
		}
		sc.weeks = append(sc.weeks, wt)
	}
	return sc, rows.Err()
}

// pct converts a session's API-cost weight at timestamp at into percentage points of that
// week's total weekly limit. Weeks before the first measurement use the first one.
// Returns nil when cost is nil or no weekly limit has been measured yet.
func (sc weeklyScale) pct(cost *float64, at time.Time) *float64 {
	if cost == nil || len(sc.weeks) == 0 {
		return nil
	}
	w := weekStart(at)
	total := sc.weeks[0].total
	for _, wt := range sc.weeks {
		if wt.weekStart <= w {
			total = wt.total
		} else {
			break
		}
	}
	if total <= 0 {
		return nil
	}
	p := *cost * 100.0 / total
	return &p
}
```

In `internal/store/store.go`, call `s.migrateWeeklyLimits()` right after `s.migrateLoops()`:

```go
	if err := s.migrateLoops(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.migrateWeeklyLimits(); err != nil {
		db.Close()
		return nil, err
	}
```

- [ ] **Step 5: Run tests to verify they pass**

Run: `go test ./internal/model ./internal/store -v -run 'TestWeeklyLimit|TestRecordWeeklyLimit'`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add internal/model/weekly_limits.go internal/store/weekly_limits.go internal/store/weekly_limits_test.go internal/store/store.go
git commit -m "feat(store): add weekly_limit_readings and weekly_limits tables and week-size math"
```

---

### Task 4: `PUT`/`GET /api/runner/weekly-limits` and Runner 30-Minute `cswap` Polling

**Files:**
- Create: `internal/api/weekly_limits.go`
- Modify: `internal/api/api.go`
- Create: `internal/api/weekly_limits_test.go`
- Modify: `internal/runner/client.go`
- Create: `internal/runner/weeklylimits.go`
- Create: `internal/runner/weeklylimits_test.go`
- Modify: `internal/runner/runner.go`
- Modify: `cmd/claudio-runner/main.go`

- [ ] **Step 1: Write failing API and runner tests**

Create `internal/api/weekly_limits_test.go`:

```go
package api

import (
	"testing"
	"time"

	"claudio/internal/model"
)

func TestRunnerWeeklyLimitsRoutes(t *testing.T) {
	srv := newServer(t)
	var st model.WeeklyLimitStatus
	getJSON(t, srv.URL+"/api/runner/weekly-limits", &st)
	if st.Measured || st.TotalWeekSize != nil || st.Accounts == nil || len(st.Accounts) != 0 {
		t.Fatalf("initial status: %+v", st)
	}

	now := time.Now().UTC().Truncate(time.Second)
	reset := now.Add(5 * 24 * time.Hour)
	resp := putJSON(t, srv.URL+"/api/runner/weekly-limits", model.PutWeeklyLimitsRequest{
		Readings: []model.WeeklyLimitReading{
			{Account: "claude@grillermo.com", ReadAt: now.Add(-30 * time.Minute), Pct: 10, ResetsAt: reset, WeightUSD: 0},
			{Account: "claude@grillermo.com", ReadAt: now, Pct: 20, ResetsAt: reset, WeightUSD: 200},
		},
	})
	st = decodeAs[model.WeeklyLimitStatus](t, resp, 200)
	if !st.Measured || st.TotalWeekSize == nil || *st.TotalWeekSize != 2000 || len(st.Accounts) != 1 {
		t.Fatalf("put response: %+v", st)
	}

	// GET returns the same status so a restarted runner can seed last_read_at.
	var got model.WeeklyLimitStatus
	getJSON(t, srv.URL+"/api/runner/weekly-limits", &got)
	if !got.Measured || len(got.Accounts) != 1 || !got.Accounts[0].LastReadAt.Equal(now) {
		t.Fatalf("get response: %+v", got)
	}

	// Validation errors -> 422; bad JSON -> 400.
	badResp := putJSON(t, srv.URL+"/api/runner/weekly-limits", model.PutWeeklyLimitsRequest{})
	badResp.Body.Close()
	if badResp.StatusCode != 422 {
		t.Fatalf("empty readings status = %d, want 422", badResp.StatusCode)
	}
}
```

Create `internal/runner/weeklylimits_test.go`:

```go
package runner

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestPollWeeklyLimitsReadsCswapSkipsUnreadableAndComputesWeight(t *testing.T) {
	home := t.TempDir()
	// Account 3 config dir with a transcript containing a $4 Opus 5.6 call at 10:15Z.
	dir3 := filepath.Join(home, "3-claude_grillermo.com")
	proj := filepath.Join(dir3, "projects", "-home-u-app")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2027, 1, 1, 10, 30, 0, 0, time.UTC)
	jsonl := filepath.Join(proj, "s1.jsonl")
	if err := os.WriteFile(jsonl, []byte(
		`{"type":"assistant","timestamp":"2027-01-01T10:15:00Z","message":{"id":"m1","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(jsonl, t2, t2); err != nil {
		t.Fatal(err)
	}

	// Fake cswap script that outputs Account 1 (relogin_required) and Account 3 (ok).
	// Reads its JSON from a file so the test can advance usageFetchedAt/pct between polls.
	bin := t.TempDir()
	cswapOut := filepath.Join(bin, "cswap.json")
	cswapScript := writeScript(t, filepath.Join(bin, "cswap"), "cat "+cswapOut+"\n")
	writeCswap := func(fetched time.Time, pct float64) {
		t.Helper()
		payload := map[string]any{
			"schemaVersion": 1,
			"accounts": []map[string]any{
				{
					"number": 1, "email": "hola@grillermo.com",
					"usageStatus": "relogin_required", "usage": nil,
				},
				{
					"number": 3, "email": "claude@grillermo.com",
					"usageStatus": "ok",
					"usage": map[string]any{
						"sevenDay": map[string]any{
							"pct": pct, "resetsAt": "2027-01-07T20:00:00Z",
						},
					},
					"usageFetchedAt": fetched.Format(time.RFC3339),
				},
			},
		}
		b, _ := json.Marshal(payload)
		if err := os.WriteFile(cswapOut, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var posted []model.PutWeeklyLimitsRequest
	var failPut bool
	var serverLastRead time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/runner/weekly-limits":
			st := model.WeeklyLimitStatus{Accounts: []model.WeeklyLimitAccount{}}
			if !serverLastRead.IsZero() {
				st.Accounts = append(st.Accounts, model.WeeklyLimitAccount{
					Account: "claude@grillermo.com", LastReadAt: serverLastRead,
				})
			}
			_ = json.NewEncoder(w).Encode(st)
		case r.Method == http.MethodPut && r.URL.Path == "/api/runner/weekly-limits":
			if failPut {
				http.Error(w, "temporary failure", 500)
				return
			}
			var req model.PutWeeklyLimitsRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			posted = append(posted, req)
			for _, rd := range req.Readings {
				serverLastRead = rd.ReadAt
			}
			_ = json.NewEncoder(w).Encode(model.WeeklyLimitStatus{Accounts: []model.WeeklyLimitAccount{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	now := t1
	r := &Runner{
		Client:           NewClient(srv.URL, srv.Client()),
		CswapBin:         cswapScript,
		ClaudeConfigDirs: []string{filepath.Join(home, "*")},
		WeeklyLimitNow:   func() time.Time { return now },
	}

	// Poll 1: baseline reading (no previous reading -> weight 0; account 1 skipped).
	writeCswap(t1, 10.0)
	if err := r.PollWeeklyLimits(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(posted) != 1 || len(posted[0].Readings) != 1 {
		t.Fatalf("poll 1 posted = %+v, want 1 reading", posted)
	}
	if rd := posted[0].Readings[0]; rd.Account != "claude@grillermo.com" || rd.Pct != 10 || rd.WeightUSD != 0 {
		t.Fatalf("poll 1 reading = %+v", rd)
	}

	// Poll 2 with same usageFetchedAt: skipped (no duplicate POST).
	if err := r.PollWeeklyLimits(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(posted) != 1 {
		t.Fatalf("duplicate fetchedAt should not post: got %d posts", len(posted))
	}

	// Poll 3 fails PUT: lastRead must NOT advance so Poll 4 still covers (t1, t2].
	now = t2
	writeCswap(t2, 20.0)
	failPut = true
	if err := r.PollWeeklyLimits(context.Background()); err == nil {
		t.Fatal("expected error when PUT returns 500")
	}
	failPut = false

	// Simulate runner restart: fresh Runner with empty in-memory map seeds t1 from GET /api/runner/weekly-limits.
	r2 := &Runner{
		Client:           NewClient(srv.URL, srv.Client()),
		CswapBin:         cswapScript,
		ClaudeConfigDirs: []string{filepath.Join(home, "*")},
		WeeklyLimitNow:   func() time.Time { return now },
	}
	if err := r2.PollWeeklyLimits(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(posted) != 2 || len(posted[1].Readings) != 1 {
		t.Fatalf("poll after restart posted = %+v, want 2 total posts", posted)
	}
	if rd := posted[1].Readings[0]; rd.Pct != 20 || math.Abs(rd.WeightUSD-4.0) > 1e-6 {
		t.Fatalf("poll 2 reading = %+v, want pct=20 weight=4.0", rd)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/api -run TestRunnerWeeklyLimitsRoutes && go test ./internal/runner -run TestPollWeeklyLimits`
Expected: FAIL (`TestRunnerWeeklyLimitsRoutes` gets 404; `internal/runner` fails to compile: `r.PollWeeklyLimits undefined`).

- [ ] **Step 3: Add server handlers in `internal/api/weekly_limits.go` and register routes in `internal/api/api.go`**

Create `internal/api/weekly_limits.go`:

```go
package api

import (
	"errors"
	"net/http"

	"claudio/internal/model"
	"claudio/internal/store"
)

// getRunnerWeeklyLimits serves GET /api/runner/weekly-limits: the current weekly limit status
// (including each active account's last_read_at so a restarted runner knows where to resume).
func (s *Server) getRunnerWeeklyLimits(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.WeeklyLimitStatus()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, st)
}

// putRunnerWeeklyLimits serves PUT /api/runner/weekly-limits: records 30-minute cswap readings
// and their PC Claude weight, and returns the updated WeeklyLimitStatus.
func (s *Server) putRunnerWeeklyLimits(w http.ResponseWriter, r *http.Request) {
	var req model.PutWeeklyLimitsRequest
	if !readJSON(w, r, &req) {
		return
	}
	st, err := s.Store.RecordWeeklyLimitReadings(req.Readings)
	switch {
	case errors.Is(err, store.ErrInvalidWeeklyLimit):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, st)
	}
}
```

In `internal/api/api.go`, right next to `GET /api/runner/stats-pending`, register:

```go
	mux.HandleFunc("GET /api/runner/weekly-limits", s.getRunnerWeeklyLimits)
	mux.HandleFunc("PUT /api/runner/weekly-limits", s.putRunnerWeeklyLimits)
```

- [ ] **Step 4: Add runner client methods, polling loop, and CLI flags**

1. In `internal/runner/client.go`, add:

```go
// WeeklyLimitStatus fetches the server's current weekly limit status (GET /api/runner/weekly-limits).
func (c *Client) WeeklyLimitStatus(ctx context.Context) (model.WeeklyLimitStatus, error) {
	sctx, cancel := context.WithTimeout(ctx, settingsFetchTimeout)
	defer cancel()
	var out model.WeeklyLimitStatus
	err := c.doJSON(sctx, http.MethodGet, "/api/runner/weekly-limits", nil, &out)
	return out, err
}

// PutWeeklyLimitReadings posts weekly limit readings to the server (PUT /api/runner/weekly-limits).
func (c *Client) PutWeeklyLimitReadings(ctx context.Context, readings []model.WeeklyLimitReading) (model.WeeklyLimitStatus, error) {
	var out model.WeeklyLimitStatus
	err := c.doJSON(ctx, http.MethodPut, "/api/runner/weekly-limits", model.PutWeeklyLimitsRequest{Readings: readings}, &out)
	return out, err
}
```

2. Create `internal/runner/weeklylimits.go`:

```go
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

const (
	defaultWeeklyLimitInterval = 30 * time.Minute
	cswapTimeout               = 30 * time.Second
)

type cswapListOutput struct {
	Accounts []struct {
		Email          string `json:"email"`
		UsageStatus    string `json:"usageStatus"`
		UsageFetchedAt string `json:"usageFetchedAt"`
		Usage          *struct {
			SevenDay *struct {
				Pct      float64 `json:"pct"`
				ResetsAt string  `json:"resetsAt"`
			} `json:"sevenDay"`
		} `json:"usage"`
	} `json:"accounts"`
}

func (r *Runner) weeklyLimitEnabled() bool {
	return r.Client != nil && r.CswapBin != "" && len(r.ClaudeConfigDirs) > 0
}

func (r *Runner) weeklyLimitNow() time.Time {
	if r.WeeklyLimitNow != nil {
		return r.WeeklyLimitNow()
	}
	return time.Now()
}

// PollWeeklyLimits runs `cswap list --json`, computes the PC Claude weight seen since the last
// reading for each readable account, and posts the readings to the server.
func (r *Runner) PollWeeklyLimits(ctx context.Context) error {
	if !r.weeklyLimitEnabled() {
		return nil
	}
	if r.weeklyLimitLastRead == nil {
		r.weeklyLimitLastRead = map[string]time.Time{}
		if st, err := r.Client.WeeklyLimitStatus(ctx); err == nil {
			for _, a := range st.Accounts {
				r.weeklyLimitLastRead[strings.ToLower(a.Account)] = a.LastReadAt
			}
		} else {
			log.Printf("weekly-limits: seed last-read times: %v", err)
		}
	}

	cctx, cancel := context.WithTimeout(ctx, cswapTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, r.CswapBin, "list", "--json")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cswap list --json: %w (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}

	var parsed cswapListOutput
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		return fmt.Errorf("parse cswap output: %w", err)
	}

	now := r.weeklyLimitNow().UTC()
	dirs := usage.ExpandDirs(r.ClaudeConfigDirs)
	var readings []model.WeeklyLimitReading
	for _, a := range parsed.Accounts {
		email := strings.TrimSpace(a.Email)
		if email == "" || a.UsageStatus != "ok" || a.Usage == nil || a.Usage.SevenDay == nil {
			continue
		}
		resetsAt, err := time.Parse(time.RFC3339Nano, a.Usage.SevenDay.ResetsAt)
		if err != nil {
			continue
		}
		readAt := now
		if a.UsageFetchedAt != "" {
			if parsedAt, err := time.Parse(time.RFC3339Nano, a.UsageFetchedAt); err == nil {
				readAt = parsedAt.UTC()
			}
		}
		key := strings.ToLower(email)
		prev, hasPrev := r.weeklyLimitLastRead[key]
		if hasPrev && !readAt.After(prev) {
			continue
		}
		var weightUSD float64
		if hasPrev {
			w, err := usage.ClaudeAccountWeight(dirs, email, prev, readAt)
			if err != nil {
				log.Printf("weekly-limits: weight for %s: %v", email, err)
				continue
			}
			weightUSD = w
		}
		readings = append(readings, model.WeeklyLimitReading{
			Account:   email,
			ReadAt:    readAt,
			Pct:       a.Usage.SevenDay.Pct,
			ResetsAt:  resetsAt.UTC(),
			WeightUSD: weightUSD,
		})
	}
	if len(readings) == 0 {
		return nil
	}
	if _, err := r.Client.PutWeeklyLimitReadings(ctx, readings); err != nil {
		return err
	}
	for _, rd := range readings {
		r.weeklyLimitLastRead[strings.ToLower(rd.Account)] = rd.ReadAt
	}
	return nil
}

func (r *Runner) weeklyLimitLoop(ctx context.Context) {
	interval := r.WeeklyLimitInterval
	if interval <= 0 {
		interval = defaultWeeklyLimitInterval
	}
	for {
		if err := r.PollWeeklyLimits(ctx); err != nil && ctx.Err() == nil {
			log.Printf("weekly-limits: poll: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}
```

3. In `internal/runner/runner.go`:
   - Add to `Runner` struct:
```go
	// CswapBin is the cswap executable polled for weekly Claude usage percentages; empty disables.
	CswapBin string
	// WeeklyLimitInterval is how often weeklyLimitLoop polls cswap; <= 0 means 30 minutes.
	WeeklyLimitInterval time.Duration
	// WeeklyLimitNow overrides time.Now in weeklyLimitLoop for tests.
	WeeklyLimitNow func() time.Time

	weeklyLimitLastRead map[string]time.Time // lowercased account -> last posted read_at
```
   - In `Run(ctx)`, right after `if r.statsEnabled() { ... }`:
```go
	if r.weeklyLimitEnabled() {
		go r.weeklyLimitLoop(ctx)
	}
```

4. In `cmd/claudio-runner/main.go`:
   - Add flags:
```go
	cswapBin := flag.String("cswap", envDefault("CLAUDIO_CSWAP", "cswap"), "path to cswap executable for weekly Claude limit polling (empty disables); env CLAUDIO_CSWAP")
	weeklyLimitInterval := flag.Duration("weekly-limit-interval", 30*time.Minute, "how often to poll cswap for weekly Claude usage percentages")
```
   - On `r := &runner.Runner{ ... }`, set `WeeklyLimitInterval: *weeklyLimitInterval`, and right after `r` is constructed (or alongside `models.AgyBin`), wire `r.CswapBin` only when `*cswapBin != ""` and `exec.LookPath(*cswapBin) == nil`:
```go
	if *cswapBin != "" {
		if _, err := exec.LookPath(*cswapBin); err == nil {
			r.CswapBin = *cswapBin
		}
	}
```

- [ ] **Step 5: Run tests to verify they pass**

Run: `go test ./internal/api -v -run TestRunnerWeeklyLimitsRoutes && go test ./internal/runner -v -run TestPollWeeklyLimits && go build ./cmd/claudio-runner`
Expected: PASS and clean build.

- [ ] **Step 6: Commit**

```bash
git add internal/api/weekly_limits.go internal/api/api.go internal/api/weekly_limits_test.go internal/runner/client.go internal/runner/weeklylimits.go internal/runner/weeklylimits_test.go internal/runner/runner.go cmd/claudio-runner/main.go
git commit -m "feat: add /api/runner/weekly-limits routes and runner 30-minute cswap polling"
```

---

### Task 5: `weekly_pct`, `loop` Filter, `loop_part` Grouping, and Orchestrator Passes on `/api/stats`, `/api/stats/top`, `/api/stats/tasks`, and `/api/tasks/{id}/runs`

**Files:**
- Modify: `internal/model/runs.go`
- Modify: `internal/store/runs.go`
- Modify: `internal/store/stats.go`
- Modify: `internal/api/stats.go`
- Create: `internal/store/stats_loops_test.go`
- Create: `internal/api/stats_loops_test.go`

Adds:
- `weekly_pct` beside every `cost_usd` (keeping `cost_usd` intact for older apps) on `TaskRun`, `TaskRunUsage`, `RunStats`, and `StatsGroup`.
- `StatsGroup.TasksWithoutPct` and `StatsResponse.WeeklyLimit`.
- `loop` filter (`any`, `none`, or `<id>`, working for both active and soft-deleted loops; invalid values return 400).
- `group_by=loop_part` (`run`, `created`, `follow_up`, `planning`, and `none` for rows outside any loop).
- `metric=weekly_pct` on `/api/stats/top` (default remains `cost`).
- Orchestrator passes (`orchestrator_runs` / `orchestrator_run_usage`) included in `GET /api/stats` totals & groups (except when `project_id` is set, since passes have no project), never counted in `tasks`, `tasks_without_pct`, peak context, `/api/stats/top`, or `/api/stats/tasks`.

- [ ] **Step 1: Write failing store and API tests**

Create `internal/store/stats_loops_test.go`:

```go
package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"claudio/internal/model"
)

// seedWeeklyLimit records a 10-point rise for one account so 100% of that week equals weekSize.
func seedWeeklyLimit(t *testing.T, s *Store, now *time.Time, at time.Time, account string, weekSize float64) {
	t.Helper()
	*now = at.Add(time.Hour)
	reset := at.Add(3 * 24 * time.Hour)
	if _, err := s.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: account, ReadAt: at, Pct: 10, ResetsAt: reset, WeightUSD: 0},
		{Account: account, ReadAt: at.Add(time.Hour), Pct: 20, ResetsAt: reset, WeightUSD: weekSize * 0.10},
	}); err != nil {
		t.Fatal(err)
	}
}

func pricedPassRun(ref string, start time.Time, cost float64) model.TaskRun {
	c := cost
	return model.TaskRun{
		Agent: model.AgentClaude, Source: model.RunSourceClaudeResult, SourceRef: ref,
		Model: "claude-sonnet-5-6", APICalls: 3, CostUSD: &c, CostSource: model.CostSourceClaudeCode,
		StartedAt: start, EndedAt: start.Add(time.Minute), Complete: true,
		Usage: []model.TaskRunUsage{{
			Model: "claude-sonnet-5-6", InputTokens: 100, OutputTokens: 50, CacheReadTokens: 1000, CostUSD: &c,
		}},
	}
}

func TestStatsIncludesPassesLoopFilterLoopPartAndWeeklyPct(t *testing.T) {
	s, now := newStore(t)
	day1 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) // week 2026-12-21
	seedWeeklyLimit(t, s, now, day1, "claude@grillermo.com", 2000)

	// Loop 1: run task ($2, server), created task ($4, readitsoon), follow-up ($6, readitsoon), planning pass ($1, readitsoon).
	lp, runTask := startLoopRun(t, s, "App updates")
	if _, err := s.UpsertTaskRuns(runTask.ID, []model.TaskRun{claudeRun("r1", day1, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, runTask.ID, model.TaskStatusDone, day1.Add(time.Hour))

	added, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runTask.ID, App: "readitsoon", Title: "Update readitsoon",
		Prompt: "update", Subject: "readitsoon", Fingerprint: "rails@8.1.2",
	})
	if err != nil {
		t.Fatal(err)
	}
	createdCost := 4.0
	createdRun := claudeRun("c1", day1.Add(10*time.Minute), model.TaskRunUsage{
		Model: "claude-sonnet-5-6", InputTokens: 100, OutputTokens: 200, CacheReadTokens: 500, CostUSD: &createdCost, PeakContextTokens: 50000,
	})
	createdRun.CostUSD = &createdCost
	if _, err := s.UpsertTaskRuns(*added.TaskID, []model.TaskRun{createdRun}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, *added.TaskID, model.TaskStatusDone, day1.Add(2*time.Hour))

	follow := addTask(t, s, model.CreateTaskRequest{App: "readitsoon", Title: "Fix warning", Prompt: "fix", SourceTaskID: *added.TaskID})
	followCost := 6.0
	followRun := claudeRun("f1", day1.Add(20*time.Minute), model.TaskRunUsage{
		Model: "claude-opus-5-6", InputTokens: 50, OutputTokens: 300, CostUSD: &followCost, PeakContextTokens: 60000,
	})
	followRun.CostUSD = &followCost
	if _, err := s.UpsertTaskRuns(follow.ID, []model.TaskRun{followRun}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, follow.ID, model.TaskStatusDone, day1.Add(3*time.Hour))

	// Orchestrator pass belonging to the same loop run (failed job, or even a deleted job, still counts).
	job, err := s.QueueOrchestrate("readitsoon", model.OrchestrateRequest{Summary: "Plan follow-up", SourceTaskID: follow.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{pricedPassRun("p1", day1.Add(25*time.Minute), 1.0)}); err != nil {
		t.Fatal(err)
	}
	// Delete the orchestrate job row to prove stats never inner-joins orchestrate_jobs.
	if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs WHERE id=?`, job.ID); err != nil {
		t.Fatal(err)
	}

	// Non-loop agy task (no cost/pct) + non-loop planning pass ($2).
	normal := queuedTask(t, s, "claudio")
	agy := model.TaskRun{
		Agent: model.AgentAgy, Source: model.RunSourceAgyGenMetadata, SourceRef: "agy-1", Model: "gemini-4-neon",
		APICalls: 5, PeakContextTokens: 40000, ContextWindow: 512000, StartedAt: day1.Add(30 * time.Minute),
		EndedAt: day1.Add(35 * time.Minute), Complete: true,
		Usage: []model.TaskRunUsage{{Model: "gemini-4-neon", InputTokens: 10, OutputTokens: 20}},
	}
	if _, err := s.UpsertTaskRuns(normal.ID, []model.TaskRun{agy}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, normal.ID, model.TaskStatusDone, day1.Add(4*time.Hour))
	normalJob, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Normal plan"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(normalJob.ID, []model.TaskRun{pricedPassRun("p-normal", day1.Add(35*time.Minute), 2.0)}); err != nil {
		t.Fatal(err)
	}

	// 1. ListTaskRuns attaches weekly_pct beside cost_usd on both run and usage rows.
	runs, err := s.ListTaskRuns(runTask.ID)
	if err != nil || len(runs) != 1 || runs[0].CostUSD == nil || *runs[0].CostUSD != 2.0 ||
		runs[0].WeeklyPct == nil || !nearPct(*runs[0].WeeklyPct, 0.1) {
		t.Fatalf("ListTaskRuns: %+v, %v", runs, err)
	}
	if runs[0].Usage[0].WeeklyPct == nil || !nearPct(*runs[0].Usage[0].WeeklyPct, 0.075) {
		t.Fatalf("ListTaskRuns usage[0] (opus $1.5 / 2000): %+v", runs[0].Usage[0])
	}

	// 2. Unfiltered Stats includes both orchestrator passes in cost/pct/tokens, but tasks == 4 (passes excluded).
	all, err := s.Stats(model.StatsFilter{})
	if err != nil {
		t.Fatal(err)
	}
	// Total cost = 2 + 4 + 6 + 1 (loop pass) + 2 (normal pass) = $15 -> 0.75% of 2000.
	if all.Totals.Tasks != 4 || all.Totals.TasksWithoutPct != 1 ||
		all.Totals.CostUSD == nil || !nearPct(*all.Totals.CostUSD, 15.0) ||
		all.Totals.WeeklyPct == nil || !nearPct(*all.Totals.WeeklyPct, 0.75) {
		t.Fatalf("all stats totals: %+v", all.Totals)
	}
	if !all.WeeklyLimit.Measured || all.WeeklyLimit.TotalWeekSize == nil || !nearPct(*all.WeeklyLimit.TotalWeekSize, 2000) || len(all.WeeklyLimit.Accounts) != 1 {
		t.Fatalf("weekly_limit: %+v", all.WeeklyLimit)
	}

	// 3. loop=any vs loop=none add up to unfiltered totals.
	loopAny, err := s.Stats(model.StatsFilter{Loop: model.LoopFilterAny})
	if err != nil {
		t.Fatal(err)
	}
	loopNone, err := s.Stats(model.StatsFilter{Loop: model.LoopFilterNone})
	if err != nil {
		t.Fatal(err)
	}
	if loopAny.Totals.Tasks != 3 || !nearPct(*loopAny.Totals.CostUSD, 13.0) || !nearPct(*loopAny.Totals.WeeklyPct, 0.65) {
		t.Fatalf("loop=any: %+v", loopAny.Totals)
	}
	if loopNone.Totals.Tasks != 1 || loopNone.Totals.TasksWithoutPct != 1 || !nearPct(*loopNone.Totals.CostUSD, 2.0) || !nearPct(*loopNone.Totals.WeeklyPct, 0.1) {
		t.Fatalf("loop=none: %+v", loopNone.Totals)
	}

	// 4. group_by=loop_part for loop=<id> splits into run, created, follow_up, planning and adds up to loop totals.
	byPart, err := s.Stats(model.StatsFilter{Loop: fmt.Sprintf("%d", lp.ID), GroupBy: model.GroupByLoopPart})
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]model.StatsGroup{}
	var sumPct float64
	for _, g := range byPart.Groups {
		parts[g.Key] = g
		if g.WeeklyPct != nil {
			sumPct += *g.WeeklyPct
		}
	}
	if len(parts) != 4 || !nearPct(*parts[model.LoopPartRun].WeeklyPct, 0.1) ||
		!nearPct(*parts[model.LoopPartCreated].WeeklyPct, 0.2) ||
		!nearPct(*parts[model.LoopPartFollowUp].WeeklyPct, 0.3) ||
		!nearPct(*parts[model.LoopPartPlanning].WeeklyPct, 0.05) ||
		parts[model.LoopPartPlanning].Tasks != 0 ||
		!nearPct(sumPct, *byPart.Totals.WeeklyPct) {
		t.Fatalf("by loop_part: %+v (totals %+v)", parts, byPart.Totals)
	}

	// 5. TopTasks and StatsTasks filter by loop, exclude passes, and support metric=weekly_pct.
	top, err := s.TopTasks(model.StatsFilter{Loop: fmt.Sprintf("%d", lp.ID)}, model.MetricWeeklyPct, 10)
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := []int64{}
	for _, row := range top {
		gotIDs = append(gotIDs, row.Task.ID)
		if row.RunStats.CostUSD == nil || row.RunStats.WeeklyPct == nil {
			t.Errorf("top task %d missing cost/weekly_pct: %+v", row.Task.ID, row.RunStats)
		}
	}
	if !slices.Equal(gotIDs, []int64{follow.ID, *added.TaskID, runTask.ID}) {
		t.Fatalf("top by weekly_pct = %v, want [%d %d %d]", gotIDs, follow.ID, *added.TaskID, runTask.ID)
	}
	page, err := s.StatsTasks(model.StatsFilter{Loop: model.LoopFilterNone}, "", 10, 0)
	if err != nil || page.Total != 1 || page.Tasks[0].Task.ID != normal.ID || page.Tasks[0].RunStats.WeeklyPct != nil {
		t.Fatalf("StatsTasks loop=none: %+v, %v", page, err)
	}

	// 6. Invalid loop filter returns ErrInvalidFilter.
	for _, bad := range []string{"0", "-2", "sentry", "all"} {
		if _, err := s.Stats(model.StatsFilter{Loop: bad}); !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("loop=%q: err = %v, want ErrInvalidFilter", bad, err)
		}
	}
}
```

Create `internal/api/stats_loops_test.go`:

```go
package api

import (
	"fmt"
	"math"
	"testing"
	"time"

	"claudio/internal/model"
)

func nearF(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestStatsLoopFilterLoopPartAndWeeklyPctHTTP(t *testing.T) {
	s, ts, now := newLoopServer(t)
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	*now = day.Add(time.Hour)
	if _, err := s.Store.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "claude@grillermo.com", ReadAt: day, Pct: 10, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 0},
		{Account: "claude@grillermo.com", ReadAt: day.Add(time.Hour), Pct: 20, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 200},
	}); err != nil {
		t.Fatal(err)
	}

	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "daisolar-chat", Prompt: "Check {{issue_id}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	ev, _, err := s.Store.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k1", Subject: "101", Vars: map[string]string{"issue_id": "101"},
	})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, *ev.TaskID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", day)}}))

	// GET /api/tasks/{id}/runs returns weekly_pct beside cost_usd.
	var taskRuns []model.TaskRun
	getJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, *ev.TaskID), &taskRuns)
	if len(taskRuns) != 1 || taskRuns[0].CostUSD == nil || *taskRuns[0].CostUSD != 2.0 ||
		taskRuns[0].WeeklyPct == nil || !nearF(*taskRuns[0].WeeklyPct, 0.1) {
		t.Fatalf("GET /api/tasks/{id}/runs: %+v", taskRuns)
	}

	// GET /api/stats?loop=<id>&group_by=loop_part
	var stats model.StatsResponse
	getJSON(t, fmt.Sprintf("%s/api/stats?loop=%d&group_by=loop_part", ts.URL, lp.ID), &stats)
	if stats.Totals.Tasks != 1 || stats.Totals.CostUSD == nil || *stats.Totals.CostUSD != 2.0 ||
		stats.Totals.WeeklyPct == nil || !nearF(*stats.Totals.WeeklyPct, 0.1) ||
		!stats.WeeklyLimit.Measured || len(stats.Groups) != 1 || stats.Groups[0].Key != model.LoopPartRun {
		t.Fatalf("GET /api/stats: %+v", stats)
	}

	// GET /api/stats/top?loop=any&metric=weekly_pct
	var top []model.TopTask
	getJSON(t, ts.URL+"/api/stats/top?loop=any&metric=weekly_pct", &top)
	if len(top) != 1 || top[0].Task.ID != *ev.TaskID || top[0].RunStats.WeeklyPct == nil || !nearF(*top[0].RunStats.WeeklyPct, 0.1) {
		t.Fatalf("GET /api/stats/top: %+v", top)
	}

	// Bad loop param -> 400 on all three routes.
	for _, path := range []string{"/api/stats?loop=bad", "/api/stats/top?loop=0", "/api/stats/tasks?loop=-1"} {
		if code := status(t, ts.URL+path); code != 400 {
			t.Errorf("GET %s = %d, want 400", path, code)
		}
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/store -run TestStatsIncludesPasses && go test ./internal/api -run TestStatsLoopFilterLoopPart`
Expected: FAIL to compile (`unknown field Loop in struct literal of type model.StatsFilter`, `undefined: model.GroupByLoopPart`, `undefined: model.MetricWeeklyPct`).

- [ ] **Step 3: Update `internal/model/runs.go`**

In `internal/model/runs.go`:
1. Add `GroupByLoopPart = "loop_part"` to the `GroupBy*` constants and `GroupBys` slice:
```go
	GroupByHour     = "hour"
	GroupByDay      = "day"
	GroupByWeek     = "week"
	GroupByModel    = "model"
	GroupByAgent    = "agent"
	GroupByApp      = "app"
	GroupByLoopPart = "loop_part"
```
```go
var GroupBys = []string{GroupByHour, GroupByDay, GroupByWeek, GroupByModel, GroupByAgent, GroupByApp, GroupByLoopPart}
```
2. Add `MetricWeeklyPct = "weekly_pct"` to `TopMetrics` and add `LoopFilter*` constants:
```go
const (
	MetricCost        = "cost"
	MetricWeeklyPct   = "weekly_pct"
	MetricTokens      = "tokens"
	MetricOutput      = "output"
	MetricPeakContext = "peak_context"
	MetricDuration    = "duration"
)

var TopMetrics = []string{MetricCost, MetricWeeklyPct, MetricTokens, MetricOutput, MetricPeakContext, MetricDuration}

// Special values of StatsFilter.Loop (a positive integer string selects one loop by id).
const (
	LoopFilterAny  = "any"
	LoopFilterNone = "none"
)
```
3. Add `WeeklyPct *float64` (`json:"weekly_pct,omitempty"`) right beside `CostUSD` on `TaskRunUsage`, `TaskRun`, `RunStats`, and `StatsGroup`:
   - In `TaskRunUsage`: `WeeklyPct *float64 ` + "`json:\"weekly_pct,omitempty\"`"
   - In `TaskRun`: `WeeklyPct *float64 ` + "`json:\"weekly_pct,omitempty\"`"
   - In `RunStats`: `WeeklyPct *float64 ` + "`json:\"weekly_pct,omitempty\"`"
   - In `RunStatsOf(runs []TaskRun)`: sum `r.WeeklyPct` across runs (setting `out.WeeklyPct = &pct` when at least one run has `r.WeeklyPct != nil`):
```go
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
```
4. Add `Loop string` to `StatsFilter`, `TasksWithoutPct int` (`json:"tasks_without_pct"`) and `WeeklyPct *float64` (`json:"weekly_pct,omitempty"`) to `StatsGroup`, and `WeeklyLimit WeeklyLimitStatus` (`json:"weekly_limit"`) to `StatsResponse`:
```go
type StatsFilter struct {
	From, To    time.Time
	App         string
	ProjectID   *int64
	Agent       string
	Model       string
	Loop        string // "", "any", "none", or positive integer loop id
	GroupBy     string // GroupBy*, or "" for totals only
	AllStatuses bool   // StatsTasks only: include unfinished tasks alongside done ones
}

type StatsGroup struct {
	Key               string   `json:"key,omitempty"`
	Tasks             int      `json:"tasks"`
	TasksWithoutPct   int      `json:"tasks_without_pct"`
	InputTokens       int64    `json:"input_tokens"`
	OutputTokens      int64    `json:"output_tokens"`
	CacheReadTokens   int64    `json:"cache_read_tokens"`
	CacheWriteTokens  int64    `json:"cache_write_tokens"`
	CostUSD           *float64 `json:"cost_usd"`
	WeeklyPct         *float64 `json:"weekly_pct,omitempty"`
	MedianPeakContext int64    `json:"median_peak_context"`
	MaxPeakContext    int64    `json:"max_peak_context"`
}

type StatsResponse struct {
	Totals      StatsGroup        `json:"totals"`
	Groups      []StatsGroup      `json:"groups"`
	WeeklyLimit WeeklyLimitStatus `json:"weekly_limit"`
}
```

- [ ] **Step 4: Populate `WeeklyPct` in `internal/store/runs.go`**

In `internal/store/runs.go`, at the end of `loadRuns(...)` right before `return out, urows.Err()`, attach `WeeklyPct` to every `TaskRun` and every `TaskRunUsage` row using `s.loadWeeklyScale()`:

```go
	if err := urows.Err(); err != nil {
		return nil, err
	}
	urows.Close()
	scale, err := s.loadWeeklyScale()
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].WeeklyPct = scale.pct(out[i].CostUSD, out[i].StartedAt)
		for j := range out[i].Usage {
			out[i].Usage[j].WeeklyPct = scale.pct(out[i].Usage[j].CostUSD, out[i].StartedAt)
		}
	}
	return out, nil
```
(Remove the earlier `defer urows.Close()` in `loadRuns` so `urows` is closed explicitly before `loadWeeklyScale()` runs on the single SQLite connection!)

- [ ] **Step 5: Update `internal/store/stats.go` and `internal/api/stats.go`**

In `internal/store/stats.go`:
1. Add `loopFilter` parsing and validation:
```go
type parsedLoopFilter struct {
	kind   string // "", "any", "none", "id"
	loopID int64
}

func parseLoopFilter(raw string) (parsedLoopFilter, error) {
	switch raw {
	case "":
		return parsedLoopFilter{}, nil
	case model.LoopFilterAny, model.LoopFilterNone:
		return parsedLoopFilter{kind: raw}, nil
	default:
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return parsedLoopFilter{}, fmt.Errorf("%w: loop must be any, none, or a positive loop id", ErrInvalidFilter)
		}
		return parsedLoopFilter{kind: "id", loopID: id}, nil
	}
}
```
(Add `"strconv"` to imports in `internal/store/stats.go`.)

2. Update `runConds(f)` to accept `lf parsedLoopFilter` and add the loop condition on `tasks t`:
```go
func runConds(f model.StatsFilter, lf parsedLoopFilter) (conds []string, args []any) {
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
	switch lf.kind {
	case model.LoopFilterAny:
		conds = append(conds, "t.loop_run_id IS NOT NULL")
	case model.LoopFilterNone:
		conds = append(conds, "t.loop_run_id IS NULL")
	case "id":
		conds, args = append(conds, "t.loop_run_id IN (SELECT id FROM loop_runs WHERE loop_id=?)"), append(args, lf.loopID)
	}
	return conds, args
}

func passConds(f model.StatsFilter, lf parsedLoopFilter) (conds []string, args []any) {
	conds = []string{"1=1"}
	if !f.From.IsZero() {
		conds, args = append(conds, "o.started_at>=?"), append(args, f.From.UnixMilli())
	}
	if !f.To.IsZero() {
		conds, args = append(conds, "o.started_at<?"), append(args, f.To.UnixMilli())
	}
	if f.App != "" {
		conds, args = append(conds, "o.app=?"), append(args, f.App)
	}
	if f.Agent != "" {
		conds, args = append(conds, "o.agent=?"), append(args, f.Agent)
	}
	switch lf.kind {
	case model.LoopFilterAny:
		conds = append(conds, "o.loop_run_id IS NOT NULL")
	case model.LoopFilterNone:
		conds = append(conds, "o.loop_run_id IS NULL")
	case "id":
		conds, args = append(conds, "o.loop_run_id IN (SELECT id FROM loop_runs WHERE loop_id=?)"), append(args, lf.loopID)
	}
	return conds, args
}
```

3. Expand `statRow` and `loadStatRows(f model.StatsFilter, includePasses bool)`:
```go
type statRow struct {
	runID                                      int64 // task_runs.id or orchestrator_runs.id
	taskID                                     int64 // 0 for an orchestrator pass
	loopID                                     int64 // 0 when outside any loop
	loopRunID                                  int64 // 0 when outside any loop
	loopPart                                   string
	app, agent, model                          string
	started                                    time.Time
	input, output, cacheRead, cacheWrite, peak int64
	cost                                       sql.NullFloat64
}

func (s *Store) loadStatRows(f model.StatsFilter, includePasses bool) ([]statRow, error) {
	lf, err := parseLoopFilter(f.Loop)
	if err != nil {
		return nil, err
	}
	conds, args := runConds(f, lf)
	byModel := f.Model != "" || f.GroupBy == model.GroupByModel
	var q string
	if byModel {
		if f.Model != "" {
			conds, args = append(conds, "u.model=?"), append(args, f.Model)
		}
		q = `SELECT r.id, r.task_id, COALESCE(lr.loop_id, 0), COALESCE(t.loop_run_id, 0), t.loop_part,
			t.app, r.agent, u.model, r.started_at, u.input_tokens, u.output_tokens,
			u.cache_read_tokens, u.cache_write_tokens, u.peak_context_tokens, u.cost_usd
			FROM task_run_usage u
			JOIN task_runs r ON r.id=u.run_id
			JOIN tasks t ON t.id=r.task_id
			LEFT JOIN loop_runs lr ON lr.id=t.loop_run_id`
	} else {
		q = `SELECT r.id, r.task_id, COALESCE(lr.loop_id, 0), COALESCE(t.loop_run_id, 0), t.loop_part,
			t.app, r.agent, r.model, r.started_at, r.input_tokens, r.output_tokens,
			r.cache_read_tokens, r.cache_write_tokens, r.peak_context_tokens, r.cost_usd
			FROM task_runs r
			JOIN tasks t ON t.id=r.task_id
			LEFT JOIN loop_runs lr ON lr.id=t.loop_run_id`
	}
	rows, err := s.db.Query(q+` WHERE `+strings.Join(conds, " AND "), args...)
	if err != nil {
		return nil, err
	}
	var out []statRow
	for rows.Next() {
		var r statRow
		var started int64
		if err := rows.Scan(&r.runID, &r.taskID, &r.loopID, &r.loopRunID, &r.loopPart,
			&r.app, &r.agent, &r.model, &started, &r.input, &r.output,
			&r.cacheRead, &r.cacheWrite, &r.peak, &r.cost); err != nil {
			rows.Close()
			return nil, err
		}
		r.started = time.UnixMilli(started).UTC()
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	// Orchestrator passes have no project_id, so they are skipped when filtering by ProjectID.
	if !includePasses || f.ProjectID != nil {
		return out, nil
	}
	pConds, pArgs := passConds(f, lf)
	if byModel {
		if f.Model != "" {
			pConds, pArgs = append(pConds, "u.model=?"), append(pArgs, f.Model)
		}
		q = `SELECT o.id, COALESCE(lr.loop_id, 0), COALESCE(o.loop_run_id, 0),
			o.app, o.agent, u.model, o.started_at, u.input_tokens, u.output_tokens,
			u.cache_read_tokens, u.cache_write_tokens, u.peak_context_tokens, u.cost_usd
			FROM orchestrator_run_usage u
			JOIN orchestrator_runs o ON o.id=u.run_id
			LEFT JOIN loop_runs lr ON lr.id=o.loop_run_id`
	} else {
		q = `SELECT o.id, COALESCE(lr.loop_id, 0), COALESCE(o.loop_run_id, 0),
			o.app, o.agent, o.model, o.started_at, o.input_tokens, o.output_tokens,
			o.cache_read_tokens, o.cache_write_tokens, o.peak_context_tokens, o.cost_usd
			FROM orchestrator_runs o
			LEFT JOIN loop_runs lr ON lr.id=o.loop_run_id`
	}
	pRows, err := s.db.Query(q+` WHERE `+strings.Join(pConds, " AND "), pArgs...)
	if err != nil {
		return nil, err
	}
	defer pRows.Close()
	for pRows.Next() {
		var r statRow
		var started int64
		if err := pRows.Scan(&r.runID, &r.loopID, &r.loopRunID,
			&r.app, &r.agent, &r.model, &started, &r.input, &r.output,
			&r.cacheRead, &r.cacheWrite, &r.peak, &r.cost); err != nil {
			return nil, err
		}
		r.started = time.UnixMilli(started).UTC()
		if r.loopRunID != 0 {
			r.loopPart = model.LoopPartPlanning
		}
		out = append(out, r)
	}
	return out, pRows.Err()
}
```

4. Update `statKey`, `aggregate`, `Stats`, `metricValue`, `TopTasks`, and `StatsTasks` in `internal/store/stats.go`:
```go
func statKey(groupBy string, r statRow) string {
	switch groupBy {
	case model.GroupByHour:
		return r.started.Truncate(time.Hour).Format(time.RFC3339)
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
	case model.GroupByLoopPart:
		if r.loopPart != "" {
			return r.loopPart
		}
		return model.LoopFilterNone
	}
	return ""
}

func aggregate(key string, rows []statRow, scale weeklyScale) model.StatsGroup {
	g := model.StatsGroup{Key: key}
	tasks := map[int64]bool{}
	pricedTasks := map[int64]bool{}
	var peaks []int64
	var cost, pct float64
	knownCost, knownPct := false, false
	for _, r := range rows {
		if r.taskID != 0 {
			tasks[r.taskID] = true
			peaks = append(peaks, r.peak)
			if r.cost.Valid {
				pricedTasks[r.taskID] = true
			}
		}
		g.InputTokens += r.input
		g.OutputTokens += r.output
		g.CacheReadTokens += r.cacheRead
		g.CacheWriteTokens += r.cacheWrite
		if r.cost.Valid {
			cost += r.cost.Float64
			knownCost = true
			if p := scale.pct(&r.cost.Float64, r.started); p != nil {
				pct += *p
				knownPct = true
			}
		}
	}
	g.Tasks = len(tasks)
	g.TasksWithoutPct = len(tasks) - len(pricedTasks)
	if knownCost {
		g.CostUSD = &cost
	}
	if knownPct {
		g.WeeklyPct = &pct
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
```
In `Stats(f)`:
- Load `scale, err := s.loadWeeklyScale()` and `wlStatus, err := s.WeeklyLimitStatus()` alongside `rows, err := s.loadStatRows(f, true)`.
- Pass `scale` to `aggregate("", rows, scale)` and `aggregate(k, rs, scale)`.
- Set `resp.WeeklyLimit = wlStatus`.

In `metricValue(rs, metric)`:
```go
	case model.MetricWeeklyPct:
		if rs.WeeklyPct == nil {
			return -1
		}
		return *rs.WeeklyPct
```
In `TopTasks`: call `s.loadStatRows(f, false)` (passes are not tasks).
In `StatsTasks`: parse `lf, err := parseLoopFilter(f.Loop)` (returning `model.StatsTasksPage{}, err` on invalid `Loop`), and pass `lf` to `runConds(f, lf)`.

5. In `internal/api/stats.go`, update `statsFilter(q url.Values)` to include `Loop: q.Get("loop")`:
```go
func statsFilter(q url.Values) (model.StatsFilter, error) {
	f := model.StatsFilter{
		App: q.Get("app"), Agent: q.Get("agent"), Model: q.Get("model"),
		Loop: q.Get("loop"), GroupBy: q.Get("group_by"),
	}
```

- [ ] **Step 6: Run tests to verify they pass**

Run: `go test ./internal/model ./internal/store ./internal/api -v -run 'TestStats|TestTopTasks|TestGetStats|TestTaskLists'`
Expected: PASS (all existing stats tests and all new tests pass).

- [ ] **Step 7: Commit**

```bash
git add internal/model/runs.go internal/store/runs.go internal/store/stats.go internal/api/stats.go internal/store/stats_loops_test.go internal/api/stats_loops_test.go
git commit -m "feat(stats): add weekly_pct, loop filter, loop_part grouping, and orchestrator pass totals"
```

---

### Task 6: `GET /api/stats/loops` (Per-Loop Totals and Breakdown)

**Files:**
- Modify: `internal/model/runs.go`
- Create: `internal/store/stats_loops.go`
- Modify: `internal/api/stats.go`
- Modify: `internal/api/api.go`
- Modify: `internal/store/stats_loops_test.go`
- Modify: `internal/api/stats_loops_test.go`

- [ ] **Step 1: Write failing store and API tests**

Append to `internal/store/stats_loops_test.go`:

```go
func TestStatsLoopsActivePausedDeletedAgyAndAddingUp(t *testing.T) {
	s, now := newStore(t)
	day1 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	seedWeeklyLimit(t, s, now, day1, "claude@grillermo.com", 2000)

	// No loops and no usage -> empty list (UI hides section).
	empty, err := s.StatsLoops(model.StatsFilter{})
	if err != nil || len(empty.Loops) != 0 || empty.Totals.Runs != 0 || empty.Totals.WeeklyPct != nil {
		t.Fatalf("empty StatsLoops: %+v, %v", empty, err)
	}

	// Loop 1 (active, 2 runs: run 1 has $2 + created $4 + pass $1 = $7; run 2 is agy-only with no cost).
	lp1, run1Task := startLoopRun(t, s, "App updates")
	if _, err := s.UpsertTaskRuns(run1Task.ID, []model.TaskRun{claudeRun("u1", day1, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	added, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: run1Task.ID, App: "readitsoon", Title: "Update readitsoon", Prompt: "p", Subject: "readitsoon", Fingerprint: "a",
	})
	if err != nil {
		t.Fatal(err)
	}
	c4 := 4.0
	cr := claudeRun("u2", day1.Add(time.Hour), model.TaskRunUsage{Model: "claude-sonnet-5-6", InputTokens: 50, OutputTokens: 50, CostUSD: &c4})
	cr.CostUSD = &c4
	if _, err := s.UpsertTaskRuns(*added.TaskID, []model.TaskRun{cr}); err != nil {
		t.Fatal(err)
	}
	job, err := s.QueueOrchestrate("readitsoon", model.OrchestrateRequest{Summary: "Plan", SourceTaskID: *added.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{pricedPassRun("p1", day1.Add(2*time.Hour), 1.0)}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, run1Task.ID, model.TaskStatusDone, day1.Add(3*time.Hour))

	// Run 2 of lp1 on agy (no cost).
	run2, err := s.RunLoopNow(lp1.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	agy := model.TaskRun{
		Agent: model.AgentAgy, Source: model.RunSourceAgyGenMetadata, SourceRef: "agy-run-2", Model: "gemini-4-neon",
		StartedAt: day1.Add(4 * time.Hour), EndedAt: day1.Add(5 * time.Hour), Complete: true,
		Usage: []model.TaskRunUsage{{Model: "gemini-4-neon", InputTokens: 100, OutputTokens: 200}},
	}
	if _, err := s.UpsertTaskRuns(run2.Task.ID, []model.TaskRun{agy}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, run2.Task.ID, model.TaskStatusDone, day1.Add(5*time.Hour))

	// Run 3 of lp1 has no collected usage yet -> must NOT be counted.
	if _, err := s.RunLoopNow(lp1.Slug, model.RunLoopRequest{}); err != nil {
		t.Fatal(err)
	}

	// Loop 2 (paused, 0 runs) -> stays in the list.
	paused, err := s.CreateLoop(model.CreateLoopRequest{
		Name: "Paused loop", Trigger: model.LoopTriggerEvent, App: "claudio", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	off := false
	if _, err := s.UpdateLoop(paused.Slug, model.UpdateLoopRequest{Enabled: &off}); err != nil {
		t.Fatal(err)
	}

	// Loop 3 (deleted after 1 agy-only run -> appears with deleted=true, weekly_pct=nil, tasks_without_pct=1).
	lp3, run3Task := startLoopRun(t, s, "Old Sentry")
	agy3 := agy
	agy3.SourceRef = "agy-run-3"
	if _, err := s.UpsertTaskRuns(run3Task.ID, []model.TaskRun{agy3}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteLoop(lp3.Slug); err != nil {
		t.Fatal(err)
	}

	// Loop 4 (deleted with NO usage) -> left out of the list.
	lp4, err := s.CreateLoop(model.CreateLoopRequest{
		Name: "Never ran", Trigger: model.LoopTriggerEvent, App: "claudio", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteLoop(lp4.Slug); err != nil {
		t.Fatal(err)
	}

	got, err := s.StatsLoops(model.StatsFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Loops) != 3 {
		t.Fatalf("want 3 loops (lp1, lp3 deleted, paused), got %+v", got.Loops)
	}
	// Sorted largest weekly_pct first, then tokens desc: lp1 (0.35%), lp3 (nil, 300 tokens), paused (nil, 0 tokens).
	if got.Loops[0].ID != lp1.ID || got.Loops[0].Runs != 2 || got.Loops[0].Tasks != 3 || got.Loops[0].TasksWithoutPct != 1 ||
		got.Loops[0].WeeklyPct == nil || !nearPct(*got.Loops[0].WeeklyPct, 0.35) {
		t.Fatalf("loops[0] (lp1): %+v", got.Loops[0])
	}
	if got.Loops[1].ID != lp3.ID || !got.Loops[1].Deleted || got.Loops[1].Runs != 1 ||
		got.Loops[1].TasksWithoutPct != 1 || got.Loops[1].WeeklyPct != nil {
		t.Fatalf("loops[1] (deleted agy-only lp3 must have nil weekly_pct): %+v", got.Loops[1])
	}
	if got.Loops[2].ID != paused.ID || got.Loops[2].Enabled || got.Loops[2].Deleted || got.Loops[2].Runs != 0 || got.Loops[2].WeeklyPct != nil {
		t.Fatalf("loops[2] (paused): %+v", got.Loops[2])
	}

	// Totals must equal GET /api/stats?loop=any under every filter.
	for _, f := range []model.StatsFilter{
		{},
		{App: "readitsoon"},
		{Agent: model.AgentAgy},
		{Model: "claude-sonnet-5-6"},
		{From: day1.Add(30 * time.Minute)},
	} {
		ls, err := s.StatsLoops(f)
		if err != nil {
			t.Fatal(err)
		}
		sf := f
		sf.Loop = model.LoopFilterAny
		st, err := s.Stats(sf)
		if err != nil {
			t.Fatal(err)
		}
		stTokens := st.Totals.InputTokens + st.Totals.OutputTokens + st.Totals.CacheReadTokens + st.Totals.CacheWriteTokens
		if ls.Totals.TotalTokens != stTokens || ls.Totals.Tasks != st.Totals.Tasks || ls.Totals.TasksWithoutPct != st.Totals.TasksWithoutPct {
			t.Errorf("filter %+v: StatsLoops totals %+v != Stats(loop=any) %+v", f, ls.Totals, st.Totals)
		}
		if (ls.Totals.WeeklyPct == nil) != (st.Totals.WeeklyPct == nil) ||
			(ls.Totals.WeeklyPct != nil && !nearPct(*ls.Totals.WeeklyPct, *st.Totals.WeeklyPct)) {
			t.Errorf("filter %+v: weekly_pct %v != %v", f, ls.Totals.WeeklyPct, st.Totals.WeeklyPct)
		}
	}

	// loop=none returns empty loops and zero totals.
	none, err := s.StatsLoops(model.StatsFilter{Loop: model.LoopFilterNone})
	if err != nil || len(none.Loops) != 0 || none.Totals.TotalTokens != 0 {
		t.Fatalf("loop=none: %+v, %v", none, err)
	}
}
```

Append to `internal/api/stats_loops_test.go`:

```go
func TestGetStatsLoopsHTTP(t *testing.T) {
	s, ts, now := newLoopServer(t)
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	*now = day.Add(time.Hour)
	if _, err := s.Store.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "claude@grillermo.com", ReadAt: day, Pct: 10, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 0},
		{Account: "claude@grillermo.com", ReadAt: day.Add(time.Hour), Pct: 20, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 200},
	}); err != nil {
		t.Fatal(err)
	}
	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.Store.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, run.Task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", day)}}))

	var got model.LoopStatsResponse
	getJSON(t, ts.URL+"/api/stats/loops", &got)
	if len(got.Loops) != 1 || got.Loops[0].ID != lp.ID || got.Loops[0].Runs != 1 ||
		got.Loops[0].WeeklyPct == nil || !nearF(*got.Loops[0].WeeklyPct, 0.1) ||
		got.Totals.WeeklyPct == nil || !nearF(*got.Totals.WeeklyPct, 0.1) ||
		got.Totals.CostUSD == nil || *got.Totals.CostUSD != 2.0 {
		t.Fatalf("GET /api/stats/loops: %+v", got)
	}
	if code := status(t, ts.URL+"/api/stats/loops?loop=bad"); code != 400 {
		t.Fatalf("bad loop filter = %d, want 400", code)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/store -run TestStatsLoopsActivePaused && go test ./internal/api -run TestGetStatsLoopsHTTP`
Expected: FAIL to compile (`s.StatsLoops undefined`, `undefined: model.LoopStatsResponse`).

- [ ] **Step 3: Add `LoopStats*` types to `internal/model/runs.go`**

Append to `internal/model/runs.go`:

```go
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
```

- [ ] **Step 4: Implement `Store.StatsLoops` in `internal/store/stats_loops.go` and wire `GET /api/stats/loops`**

Create `internal/store/stats_loops.go`:

```go
package store

import (
	"database/sql"
	"slices"

	"claudio/internal/model"
)

func aggregateLoopTotals(rows []statRow, scale weeklyScale) model.LoopStatsTotals {
	var tot model.LoopStatsTotals
	runs := map[int64]bool{}
	tasks := map[int64]bool{}
	pricedTasks := map[int64]bool{}
	var cost, pct float64
	knownCost, knownPct := false, false
	for _, r := range rows {
		if r.loopRunID != 0 {
			runs[r.loopRunID] = true
		}
		if r.taskID != 0 {
			tasks[r.taskID] = true
			if r.cost.Valid {
				pricedTasks[r.taskID] = true
			}
		}
		tot.InputTokens += r.input
		tot.OutputTokens += r.output
		tot.CacheReadTokens += r.cacheRead
		tot.CacheWriteTokens += r.cacheWrite
		if r.cost.Valid {
			cost += r.cost.Float64
			knownCost = true
			if p := scale.pct(&r.cost.Float64, r.started); p != nil {
				pct += *p
				knownPct = true
			}
		}
	}
	tot.Runs = len(runs)
	tot.Tasks = len(tasks)
	tot.TasksWithoutPct = len(tasks) - len(pricedTasks)
	tot.TotalTokens = tot.InputTokens + tot.OutputTokens + tot.CacheReadTokens + tot.CacheWriteTokens
	if knownCost {
		tot.CostUSD = &cost
	}
	if knownPct {
		tot.WeeklyPct = &pct
	}
	return tot
}

// StatsLoops returns loop usage totals and one row per loop matching f, largest weekly_pct first
// (then total_tokens desc, then id asc). Active/paused loops stay in the list even with 0 runs;
// deleted loops appear only when they have matching usage under f.
func (s *Store) StatsLoops(f model.StatsFilter) (model.LoopStatsResponse, error) {
	lf, err := parseLoopFilter(f.Loop)
	if err != nil {
		return model.LoopStatsResponse{}, err
	}
	wlStatus, err := s.WeeklyLimitStatus()
	if err != nil {
		return model.LoopStatsResponse{}, err
	}
	resp := model.LoopStatsResponse{Loops: []model.LoopStatsRow{}, WeeklyLimit: wlStatus}
	if lf.kind == model.LoopFilterNone {
		return resp, nil
	}
	scale, err := s.loadWeeklyScale()
	if err != nil {
		return model.LoopStatsResponse{}, err
	}
	queryFilter := f
	queryFilter.GroupBy = ""
	if lf.kind == "" {
		queryFilter.Loop = model.LoopFilterAny
	}
	rows, err := s.loadStatRows(queryFilter, true)
	if err != nil {
		return model.LoopStatsResponse{}, err
	}
	byLoop := map[int64][]statRow{}
	for _, r := range rows {
		if r.loopID != 0 {
			byLoop[r.loopID] = append(byLoop[r.loopID], r)
		}
	}

	// Read loop metadata (both active and soft-deleted).
	lRows, err := s.db.Query(`SELECT id, slug, name, enabled, deleted_at FROM loops ORDER BY id ASC`)
	if err != nil {
		return model.LoopStatsResponse{}, err
	}
	defer lRows.Close()
	for lRows.Next() {
		var row model.LoopStatsRow
		var deletedAt sql.NullInt64
		if err := lRows.Scan(&row.ID, &row.Slug, &row.Name, &row.Enabled, &deletedAt); err != nil {
			return model.LoopStatsResponse{}, err
		}
		row.Deleted = deletedAt.Valid
		if lf.kind == "id" && row.ID != lf.loopID {
			continue
		}
		matched := byLoop[row.ID]
		if row.Deleted && len(matched) == 0 {
			continue
		}
		row.LoopStatsTotals = aggregateLoopTotals(matched, scale)
		resp.Loops = append(resp.Loops, row)
	}
	if err := lRows.Err(); err != nil {
		return model.LoopStatsResponse{}, err
	}
	resp.Totals = aggregateLoopTotals(rows, scale)

	slices.SortFunc(resp.Loops, func(a, b model.LoopStatsRow) int {
		switch {
		case a.WeeklyPct != nil && b.WeeklyPct != nil:
			if *a.WeeklyPct != *b.WeeklyPct {
				if *a.WeeklyPct > *b.WeeklyPct {
					return -1
				}
				return 1
			}
		case a.WeeklyPct != nil:
			return -1
		case b.WeeklyPct != nil:
			return 1
		}
		if a.TotalTokens != b.TotalTokens {
			if a.TotalTokens > b.TotalTokens {
				return -1
			}
			return 1
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return resp, nil
}
```

In `internal/api/stats.go`, add `getStatsLoops`:

```go
// getStatsLoops serves GET /api/stats/loops with the same filters as /api/stats.
func (s *Server) getStatsLoops(w http.ResponseWriter, r *http.Request) {
	f, err := statsFilter(r.URL.Query())
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	resp, err := s.Store.StatsLoops(f)
	if err != nil {
		writeStatsErr(w, err)
		return
	}
	writeJSON(w, 200, resp)
}
```

In `internal/api/api.go`, right after `GET /api/stats/tasks`:

```go
	mux.HandleFunc("GET /api/stats/loops", s.getStatsLoops)
```

- [ ] **Step 5: Run tests to verify they pass**

Run: `go test ./internal/store -v -run TestStatsLoopsActivePaused && go test ./internal/api -v -run TestGetStatsLoopsHTTP`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add internal/model/runs.go internal/store/stats_loops.go internal/api/stats.go internal/api/api.go internal/store/stats_loops_test.go internal/api/stats_loops_test.go
git commit -m "feat(stats): add GET /api/stats/loops endpoint"
```

---

### Task 7: `GET /api/stats/loops/{id}/runs` (Paged Runs of One Loop with Tasks & Planning)

**Files:**
- Modify: `internal/model/runs.go`
- Modify: `internal/store/stats_loops.go`
- Modify: `internal/api/stats.go`
- Modify: `internal/api/api.go`
- Modify: `internal/store/stats_loops_test.go`
- Modify: `internal/api/stats_loops_test.go`

- [ ] **Step 1: Write failing store and API tests**

Append to `internal/store/stats_loops_test.go`:

```go
func TestStatsLoopRunsPagingTasksPlanningDeletedAndRangeSplitting(t *testing.T) {
	s, now := newStore(t)
	day1 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	seedWeeklyLimit(t, s, now, day1, "claude@grillermo.com", 2000)

	// Event loop with 2 started runs and 1 skipped (paused) run.
	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "daisolar-chat", Prompt: "Investigate {{issue_id}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	*now = day1
	ev1, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k1", Subject: "1001", Vars: map[string]string{"issue_id": "1001"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Run 1: own task on day1 ($2), follow-up on day2 ($4), planning pass on day2 ($1).
	if _, err := s.UpsertTaskRuns(*ev1.TaskID, []model.TaskRun{claudeRun("r1", day1, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, *ev1.TaskID, model.TaskStatusDone, day1.Add(time.Hour))

	follow := addTask(t, s, model.CreateTaskRequest{App: "daisolar-chat", Title: "Fix 1001", Prompt: "fix", SourceTaskID: *ev1.TaskID})
	c4 := 4.0
	fr := claudeRun("f1", day2.Add(time.Hour), model.TaskRunUsage{Model: "claude-sonnet-5-6", InputTokens: 50, OutputTokens: 50, CostUSD: &c4})
	fr.CostUSD = &c4
	if _, err := s.UpsertTaskRuns(follow.ID, []model.TaskRun{fr}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, follow.ID, model.TaskStatusDone, day2.Add(2*time.Hour))
	job, err := s.QueueOrchestrate("daisolar-chat", model.OrchestrateRequest{Summary: "Plan 1001", SourceTaskID: follow.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{pricedPassRun("p1", day2.Add(30*time.Minute), 1.0)}); err != nil {
		t.Fatal(err)
	}

	// Run 2 on day2 ($2).
	*now = day2
	ev2, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k2", Subject: "1002", Vars: map[string]string{"issue_id": "1002"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTaskRuns(*ev2.TaskID, []model.TaskRun{claudeRun("r2", day2, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, *ev2.TaskID, model.TaskStatusDone, day2.Add(time.Hour))

	// Pause and send a 3rd event (skipped: paused) -> must never appear in stats runs.
	off := false
	if _, err := s.UpdateLoop(lp.Slug, model.UpdateLoopRequest{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k3", Subject: "1003", Vars: map[string]string{"issue_id": "1003"},
	}); err != nil {
		t.Fatal(err)
	}

	// Soft-delete the loop -> StatsLoopRuns still returns 200 with loop.deleted = true.
	if _, err := s.DeleteLoop(lp.Slug); err != nil {
		t.Fatal(err)
	}

	page, err := s.StatsLoopRuns(lp.ID, model.StatsFilter{}, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !page.Loop.Deleted || page.Total != 2 || len(page.Runs) != 2 {
		t.Fatalf("page: %+v", page)
	}
	// Newest first: Run 2 (day2, subject 1002), then Run 1 (day1, subject 1001).
	if page.Runs[0].ID != ev2.RunID || page.Runs[0].Subject != "1002" || page.Runs[0].Cause != model.LoopCauseEvent ||
		page.Runs[0].Planning != nil || len(page.Runs[0].Tasks) != 1 || !nearPct(*page.Runs[0].WeeklyPct, 0.1) {
		t.Fatalf("runs[0]: %+v", page.Runs[0])
	}
	r1 := page.Runs[1]
	if r1.ID != ev1.RunID || r1.Subject != "1001" || r1.TasksCount != 2 || len(r1.Tasks) != 2 ||
		r1.Tasks[0].LoopPart != model.LoopPartRun || r1.Tasks[1].LoopPart != model.LoopPartFollowUp ||
		r1.Planning == nil || r1.Planning.Passes != 1 || !nearPct(*r1.Planning.WeeklyPct, 0.05) ||
		!nearPct(*r1.WeeklyPct, 0.35) {
		t.Fatalf("runs[1]: %+v", r1)
	}
	// Run 1 tasks + planning add up to run 1 total.
	if sum := *r1.Tasks[0].WeeklyPct + *r1.Tasks[1].WeeklyPct + *r1.Planning.WeeklyPct; !nearPct(sum, *r1.WeeklyPct) {
		t.Fatalf("run 1 parts %.6f != run total %.6f", sum, *r1.WeeklyPct)
	}

	// Paging: limit=1, offset=1 returns Run 1 with Total=2.
	p2, err := s.StatsLoopRuns(lp.ID, model.StatsFilter{}, 1, 1)
	if err != nil || p2.Total != 2 || len(p2.Runs) != 1 || p2.Runs[0].ID != ev1.RunID {
		t.Fatalf("paged: %+v, %v", p2, err)
	}

	// Range filter starting day2: Run 1 shows ONLY its day2 follow-up ($4) + day2 planning ($1) = $5 (0.25%), NOT day1's run task!
	fromDay2, err := s.StatsLoopRuns(lp.ID, model.StatsFilter{From: day2}, 10, 0)
	if err != nil || fromDay2.Total != 2 {
		t.Fatalf("from day2: %+v, %v", fromDay2, err)
	}
	if r1Day2 := fromDay2.Runs[1]; len(r1Day2.Tasks) != 1 || r1Day2.Tasks[0].Task.ID != follow.ID ||
		r1Day2.Planning == nil || !nearPct(*r1Day2.WeeklyPct, 0.25) {
		t.Fatalf("run 1 under From=day2: %+v", r1Day2)
	}
	// Sum of runs under From=day2 equals loop row in StatsLoops under From=day2.
	lsDay2, err := s.StatsLoops(model.StatsFilter{From: day2})
	if err != nil || len(lsDay2.Loops) != 1 {
		t.Fatalf("StatsLoops day2: %+v, %v", lsDay2, err)
	}
	if sum := *fromDay2.Runs[0].WeeklyPct + *fromDay2.Runs[1].WeeklyPct; !nearPct(sum, *lsDay2.Loops[0].WeeklyPct) {
		t.Fatalf("sum of runs %.6f != loop row %.6f", sum, *lsDay2.Loops[0].WeeklyPct)
	}

	// Unknown loop id -> ErrNotFound.
	if _, err := s.StatsLoopRuns(99999, model.StatsFilter{}, 10, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown loop id: %v, want ErrNotFound", err)
	}
}
```

Append to `internal/api/stats_loops_test.go`:

```go
func TestGetStatsLoopRunsHTTP(t *testing.T) {
	s, ts, now := newLoopServer(t)
	day := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	*now = day.Add(time.Hour)
	if _, err := s.Store.RecordWeeklyLimitReadings([]model.WeeklyLimitReading{
		{Account: "claude@grillermo.com", ReadAt: day, Pct: 10, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 0},
		{Account: "claude@grillermo.com", ReadAt: day.Add(time.Hour), Pct: 20, ResetsAt: day.Add(72 * time.Hour), WeightUSD: 200},
	}); err != nil {
		t.Fatal(err)
	}
	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.Store.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, run.Task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("s1", day)}}))

	var page model.LoopRunsStatsPage
	getJSON(t, fmt.Sprintf("%s/api/stats/loops/%d/runs?limit=10&offset=0", ts.URL, lp.ID), &page)
	if page.Loop.ID != lp.ID || page.Total != 1 || len(page.Runs) != 1 ||
		len(page.Runs[0].Tasks) != 1 || page.Runs[0].WeeklyPct == nil || !nearF(*page.Runs[0].WeeklyPct, 0.1) {
		t.Fatalf("GET /api/stats/loops/{id}/runs: %+v", page)
	}
	if code := status(t, ts.URL+"/api/stats/loops/9999/runs"); code != 404 {
		t.Fatalf("unknown loop = %d, want 404", code)
	}
	for _, bad := range []string{"/api/stats/loops/abc/runs", fmt.Sprintf("/api/stats/loops/%d/runs?limit=0", lp.ID), fmt.Sprintf("/api/stats/loops/%d/runs?offset=-1", lp.ID)} {
		if code := status(t, ts.URL+bad); code != 400 {
			t.Errorf("GET %s = %d, want 400", bad, code)
		}
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/store -run TestStatsLoopRunsPaging && go test ./internal/api -run TestGetStatsLoopRunsHTTP`
Expected: FAIL to compile (`s.StatsLoopRuns undefined`, `undefined: model.LoopRunsStatsPage`).

- [ ] **Step 3: Add `LoopRunsStatsPage` types to `internal/model/runs.go`**

Append to `internal/model/runs.go`:

```go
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
```

- [ ] **Step 4: Implement `Store.StatsLoopRuns` in `internal/store/stats_loops.go` and wire `GET /api/stats/loops/{id}/runs`**

In `internal/store/stats_loops.go`, add imports `"errors"`, `"strconv"`, `"strings"`, `"time"` and append:

```go
func loopPartRank(part string) int {
	switch part {
	case model.LoopPartRun:
		return 0
	case model.LoopPartCreated:
		return 1
	case model.LoopPartFollowUp:
		return 2
	default:
		return 3
	}
}

// StatsLoopRuns returns paged runs of loopID that have usage passing f, newest first,
// each with its filter-scoped totals, optional planning summary, and tasks. Works for
// soft-deleted loops; returns ErrNotFound only when loopID does not exist at all.
func (s *Store) StatsLoopRuns(loopID int64, f model.StatsFilter, limit, offset int) (model.LoopRunsStatsPage, error) {
	if _, err := parseLoopFilter(f.Loop); err != nil {
		return model.LoopRunsStatsPage{}, err
	}
	var ref model.LoopRef
	var deletedAt sql.NullInt64
	err := s.db.QueryRow(`SELECT id, slug, name, enabled, deleted_at FROM loops WHERE id=?`, loopID).
		Scan(&ref.ID, &ref.Slug, &ref.Name, &ref.Enabled, &deletedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return model.LoopRunsStatsPage{}, ErrNotFound
	}
	if err != nil {
		return model.LoopRunsStatsPage{}, err
	}
	ref.Deleted = deletedAt.Valid

	wlStatus, err := s.WeeklyLimitStatus()
	if err != nil {
		return model.LoopRunsStatsPage{}, err
	}
	scale, err := s.loadWeeklyScale()
	if err != nil {
		return model.LoopRunsStatsPage{}, err
	}

	qf := f
	qf.GroupBy = ""
	qf.Loop = strconv.FormatInt(loopID, 10)
	rows, err := s.loadStatRows(qf, true)
	if err != nil {
		return model.LoopRunsStatsPage{}, err
	}

	byRun := map[int64][]statRow{}
	for _, r := range rows {
		if r.loopRunID != 0 {
			byRun[r.loopRunID] = append(byRun[r.loopRunID], r)
		}
	}
	page := model.LoopRunsStatsPage{Loop: ref, Runs: []model.LoopRunStats{}, WeeklyLimit: wlStatus}
	if len(byRun) == 0 {
		return page, nil
	}

	runIDs := make([]any, 0, len(byRun))
	for id := range byRun {
		runIDs = append(runIDs, id)
	}
	metaRows, err := s.db.Query(`SELECT id, cause, subject, task_id, created_at, started_at
		FROM loop_runs
		WHERE id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(runIDs)), ",")+`)
		ORDER BY COALESCE(started_at, created_at) DESC, id DESC`, runIDs...)
	if err != nil {
		return model.LoopRunsStatsPage{}, err
	}
	type runMeta struct {
		id        int64
		cause     string
		subject   string
		taskID    *int64
		startedAt time.Time
	}
	var metas []runMeta
	for metaRows.Next() {
		var m runMeta
		var taskID, startedAt sql.NullInt64
		var createdAt int64
		if err := metaRows.Scan(&m.id, &m.cause, &m.subject, &taskID, &createdAt, &startedAt); err != nil {
			metaRows.Close()
			return model.LoopRunsStatsPage{}, err
		}
		m.taskID = nullPtr(taskID)
		if startedAt.Valid {
			m.startedAt = time.UnixMilli(startedAt.Int64).UTC()
		} else {
			m.startedAt = time.UnixMilli(createdAt).UTC()
		}
		metas = append(metas, m)
	}
	metaRows.Close()
	if err := metaRows.Err(); err != nil {
		return model.LoopRunsStatsPage{}, err
	}

	page.Total = len(metas)
	if offset >= len(metas) {
		return page, nil
	}
	end := len(metas)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	pageMetas := metas[offset:end]

	// Batch-load TaskRefs for every task appearing on this page.
	taskIDSet := map[int64]bool{}
	var taskIDs []int64
	for _, m := range pageMetas {
		for _, r := range byRun[m.id] {
			if r.taskID != 0 && !taskIDSet[r.taskID] {
				taskIDSet[r.taskID] = true
				taskIDs = append(taskIDs, r.taskID)
			}
		}
	}
	refs, err := s.taskRefs(taskIDs)
	if err != nil {
		return model.LoopRunsStatsPage{}, err
	}

	for _, m := range pageMetas {
		runRows := byRun[m.id]
		tot := aggregateLoopTotals(runRows, scale)
		rs := model.LoopRunStats{
			ID:               m.id,
			Cause:            m.cause,
			Subject:          m.subject,
			StartedAt:        m.startedAt,
			TaskID:           m.taskID,
			TasksCount:       tot.Tasks,
			TasksWithoutPct:  tot.TasksWithoutPct,
			InputTokens:      tot.InputTokens,
			OutputTokens:     tot.OutputTokens,
			CacheReadTokens:  tot.CacheReadTokens,
			CacheWriteTokens: tot.CacheWriteTokens,
			TotalTokens:      tot.TotalTokens,
			CostUSD:          tot.CostUSD,
			WeeklyPct:        tot.WeeklyPct,
			Tasks:            []model.LoopRunTaskStats{},
		}

		var passRows []statRow
		byTask := map[int64][]statRow{}
		for _, r := range runRows {
			if r.taskID == 0 {
				passRows = append(passRows, r)
			} else {
				byTask[r.taskID] = append(byTask[r.taskID], r)
			}
		}

		if len(passRows) > 0 {
			pt := aggregateLoopTotals(passRows, scale)
			passIDs := map[int64]bool{}
			for _, pr := range passRows {
				passIDs[pr.runID] = true
			}
			rs.Planning = &model.LoopPlanningStats{
				Passes:           len(passIDs),
				InputTokens:      pt.InputTokens,
				OutputTokens:     pt.OutputTokens,
				CacheReadTokens:  pt.CacheReadTokens,
				CacheWriteTokens: pt.CacheWriteTokens,
				TotalTokens:      pt.TotalTokens,
				CostUSD:          pt.CostUSD,
				WeeklyPct:        pt.WeeklyPct,
			}
		}

		for tid, tRows := range byTask {
			tt := aggregateLoopTotals(tRows, scale)
			sessionIDs := map[int64]bool{}
			bestIdx := 0
			var bestTokens int64 = -1
			for i, tr := range tRows {
				sessionIDs[tr.runID] = true
				if tok := tr.tokens(); tok > bestTokens {
					bestTokens = tok
					bestIdx = i
				}
			}
			rs.Tasks = append(rs.Tasks, model.LoopRunTaskStats{
				Task:             refs[tid],
				LoopPart:         tRows[0].loopPart,
				InputTokens:      tt.InputTokens,
				OutputTokens:     tt.OutputTokens,
				CacheReadTokens:  tt.CacheReadTokens,
				CacheWriteTokens: tt.CacheWriteTokens,
				TotalTokens:      tt.TotalTokens,
				CostUSD:          tt.CostUSD,
				WeeklyPct:        tt.WeeklyPct,
				Agent:            tRows[bestIdx].agent,
				Model:            tRows[bestIdx].model,
				Runs:             len(sessionIDs),
			})
		}
		slices.SortFunc(rs.Tasks, func(a, b model.LoopRunTaskStats) int {
			if ra, rb := loopPartRank(a.LoopPart), loopPartRank(b.LoopPart); ra != rb {
				return ra - rb
			}
			if a.Task.ID < b.Task.ID {
				return -1
			}
			if a.Task.ID > b.Task.ID {
				return 1
			}
			return 0
		})
		page.Runs = append(page.Runs, rs)
	}
	return page, nil
}
```

In `internal/api/stats.go`, add `getStatsLoopRuns`:

```go
// getStatsLoopRuns serves GET /api/stats/loops/{id}/runs?limit=50&offset=0 plus the filters of /api/stats.
func (s *Server) getStatsLoopRuns(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "bad loop id")
		return
	}
	q := r.URL.Query()
	f, err := statsFilter(q)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	limit, err := intParam(q, "limit", defaultStatsTasks, 1)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	offset, err := intParam(q, "offset", 0, 0)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	page, err := s.Store.StatsLoopRuns(id, f, min(limit, maxStatsTasks), offset)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, err.Error())
		return
	}
	if err != nil {
		writeStatsErr(w, err)
		return
	}
	writeJSON(w, 200, page)
}
```

In `internal/api/api.go`, right after `GET /api/stats/loops`:

```go
	mux.HandleFunc("GET /api/stats/loops/{id}/runs", s.getStatsLoopRuns)
```

- [ ] **Step 5: Run tests to verify they pass**

Run: `go test ./internal/store -v -run TestStatsLoopRunsPaging && go test ./internal/api -v -run TestGetStatsLoopRunsHTTP`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add internal/model/runs.go internal/store/stats_loops.go internal/api/stats.go internal/api/api.go internal/store/stats_loops_test.go internal/api/stats_loops_test.go
git commit -m "feat(stats): add GET /api/stats/loops/{id}/runs endpoint"
```

---

### Task 8: End-to-End Adding-Up, Multi-Week History, and Older-App Compatibility Verification

**Files:**
- Modify: `internal/api/stats_loops_test.go`

Verifies every invariant across HTTP endpoints together: stacked chart (`GET /api/stats?loop=L&group_by=day` summed over loops equals `GET /api/stats?loop=any&group_by=day`), `loop_part` breakdown equals loop row, paged runs equal loop row, loops equal totals, totals equal `GET /api/stats?loop=any`, past weeks keep their size while new weeks use the updated total, and `cost_usd` remains populated everywhere for older apps.

- [ ] **Step 1: Add the end-to-end HTTP invariant test to `internal/api/stats_loops_test.go`**

Append to `internal/api/stats_loops_test.go`:

```go
func TestStatsLoopsEndToEndInvariantsAcrossWeeksAndFilters(t *testing.T) {
	s, ts, now := newLoopServer(t)
	w0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) // before first measurement -> uses w1 (2000)
	w1 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) // 1 account -> 2000
	w2 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC) // 2 accounts -> 4000

	// Upload weekly limits via HTTP PUT /api/runner/weekly-limits.
	*now = w1.Add(time.Hour)
	decodeAs[model.WeeklyLimitStatus](t, putJSON(t, ts.URL+"/api/runner/weekly-limits", model.PutWeeklyLimitsRequest{
		Readings: []model.WeeklyLimitReading{
			{Account: "a@grillermo.com", ReadAt: w1, Pct: 10, ResetsAt: w1.Add(72 * time.Hour), WeightUSD: 0},
			{Account: "a@grillermo.com", ReadAt: w1.Add(time.Hour), Pct: 20, ResetsAt: w1.Add(72 * time.Hour), WeightUSD: 200},
		},
	}), 200)
	*now = w2.Add(time.Hour)
	decodeAs[model.WeeklyLimitStatus](t, putJSON(t, ts.URL+"/api/runner/weekly-limits", model.PutWeeklyLimitsRequest{
		Readings: []model.WeeklyLimitReading{
			{Account: "a@grillermo.com", ReadAt: w2, Pct: 5, ResetsAt: w2.Add(72 * time.Hour), WeightUSD: 0},
			{Account: "b@grillermo.com", ReadAt: w2, Pct: 5, ResetsAt: w2.Add(72 * time.Hour), WeightUSD: 0},
		},
	}), 200)

	// Create two loops: App updates (w1 + w2) and Sentry (attached old task from w0).
	lp1, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	lp2, err := s.Store.CreateLoop(model.CreateLoopRequest{
		Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "daisolar-chat", Prompt: "Check {{issue_id}}",
	})
	if err != nil {
		t.Fatal(err)
	}

	// lp1 run 1 in w1 ($2 -> 0.10%) + planning pass in w2 ($4 -> 0.10% at 4000).
	*now = w1
	r1, err := s.Store.RunLoopNow(lp1.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, r1.Task.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("u1", w1)}}))
	job, err := s.Store.QueueOrchestrate("server", model.OrchestrateRequest{Summary: "Plan", SourceTaskID: r1.Task.ID})
	if err != nil {
		t.Fatal(err)
	}
	pRun := apiRun("p1", w2)
	pRun.Source = model.RunSourceClaudeResult
	pRun.CostUSD = f64(4.0)
	pRun.Usage[0].CostUSD = f64(4.0)
	decodeAs[[]model.OrchestratorRun](t, putJSON(t, fmt.Sprintf("%s/api/orchestrate/jobs/%d/runs", ts.URL, job.ID),
		model.PutRunsRequest{Runs: []model.TaskRun{pRun}}), 200)

	// lp2 run in w0 ($2 -> uses first measurement 2000 -> 0.10%).
	*now = w0
	ev, _, err := s.Store.HandleLoopEvent(lp2.Slug, model.LoopEventRequest{
		Key: "k0", Subject: "900", Vars: map[string]string{"issue_id": "900"},
	})
	if err != nil {
		t.Fatal(err)
	}
	decodeRuns(t, putJSON(t, fmt.Sprintf("%s/api/tasks/%d/runs", ts.URL, *ev.TaskID),
		model.PutRunsRequest{Runs: []model.TaskRun{apiRun("u0", w0)}}))
	*now = w2.Add(2 * time.Hour)

	// 1. /api/stats/loops totals equal /api/stats?loop=any totals; cost_usd preserved for older apps.
	var loopsResp model.LoopStatsResponse
	getJSON(t, ts.URL+"/api/stats/loops", &loopsResp)
	var anyResp model.StatsResponse
	getJSON(t, ts.URL+"/api/stats?loop=any&group_by=day", &anyResp)

	if loopsResp.Totals.CostUSD == nil || !nearF(*loopsResp.Totals.CostUSD, 8.0) ||
		loopsResp.Totals.WeeklyPct == nil || !nearF(*loopsResp.Totals.WeeklyPct, 0.30) {
		t.Fatalf("loops totals: %+v, want cost=8.0 pct=0.30", loopsResp.Totals)
	}
	if anyResp.Totals.CostUSD == nil || !nearF(*anyResp.Totals.CostUSD, *loopsResp.Totals.CostUSD) ||
		anyResp.Totals.WeeklyPct == nil || !nearF(*anyResp.Totals.WeeklyPct, *loopsResp.Totals.WeeklyPct) {
		t.Fatalf("stats?loop=any %+v != loops totals %+v", anyResp.Totals, loopsResp.Totals)
	}

	// 2. Stacked chart: per-loop /api/stats?loop=L&group_by=day sums to /api/stats?loop=any&group_by=day.
	daySum := map[string]float64{}
	for _, lp := range loopsResp.Loops {
		var perLoop model.StatsResponse
		getJSON(t, fmt.Sprintf("%s/api/stats?loop=%d&group_by=day", ts.URL, lp.ID), &perLoop)
		for _, g := range perLoop.Groups {
			if g.WeeklyPct != nil {
				daySum[g.Key] += *g.WeeklyPct
			}
		}
		// 3. Per-loop group_by=loop_part sums to the loop row.
		var parts model.StatsResponse
		getJSON(t, fmt.Sprintf("%s/api/stats?loop=%d&group_by=loop_part", ts.URL, lp.ID), &parts)
		var partPct float64
		for _, g := range parts.Groups {
			if g.WeeklyPct != nil {
				partPct += *g.WeeklyPct
			}
		}
		if !nearF(partPct, *lp.WeeklyPct) {
			t.Errorf("loop %d loop_part sum %.6f != loop row %.6f", lp.ID, partPct, *lp.WeeklyPct)
		}
		// 4. Per-loop /runs sums to the loop row.
		var runsPage model.LoopRunsStatsPage
		getJSON(t, fmt.Sprintf("%s/api/stats/loops/%d/runs", ts.URL, lp.ID), &runsPage)
		var runsPct float64
		for _, r := range runsPage.Runs {
			if r.WeeklyPct != nil {
				runsPct += *r.WeeklyPct
			}
		}
		if runsPage.Total != lp.Runs || !nearF(runsPct, *lp.WeeklyPct) {
			t.Errorf("loop %d runs sum %.6f (n=%d) != loop row %.6f (n=%d)", lp.ID, runsPct, runsPage.Total, *lp.WeeklyPct, lp.Runs)
		}
	}
	for _, g := range anyResp.Groups {
		if !nearF(daySum[g.Key], *g.WeeklyPct) {
			t.Errorf("day %s: stacked sum %.6f != loop=any %.6f", g.Key, daySum[g.Key], *g.WeeklyPct)
		}
	}
}
```

- [ ] **Step 2: Run the entire Go test suite and vet**

Run: `go vet ./... && go test ./...`
Expected: PASS across every package with zero warnings.

- [ ] **Step 3: Commit**

```bash
git add internal/api/stats_loops_test.go
git commit -m "test(stats): verify loop statistics adding-up invariants and multi-week limits end to end"
```
