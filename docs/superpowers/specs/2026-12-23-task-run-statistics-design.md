# Task Run Statistics — Design

Date: 2026-12-23 · Status: proposed (v2: all presentation in the Statistics screen) · Task: #533 (from draft #532)

## 1. Summary

The user wants to know, for every task Claudio runs, **which agent ran it, which model and
effort, how many tokens it burned, and how full its context window got at its peak**, and wants
to browse that per task and in aggregate. Today Claudio records none of it: the `tasks` row keeps
the tmux session name and the worktree path, and nothing about the agent, model or usage.

The numbers already exist on disk on the runner machine (the PC), left behind by the agents:
Claude Code writes a JSONL transcript per session with exact per-call usage and, at exit, a
`cost-state` line with totals and a dollar cost; agy writes a SQLite database per conversation
whose `gen_metadata` rows carry per-call token counts and the context limit. This spec adds:

- a `task_runs` table (one row per agent session of a task) and a `task_run_usage` table (tokens
  per model inside that session), written by the runner;
- a parser in the runner that reads those files when a task merges, plus a sweep that catches
  tasks that ended another way and backfills the ~365 tasks already run;
- routes to read a task's runs and aggregate statistics;
- one dedicated **Statistics** screen that holds every view of this data (charts, a
  most-expensive leaderboard, a per-task run page), and read-only connector tools. Nothing about
  runs is added to the existing task views (D9).

## 2. Goals and non-goals

**Goals**

- G1. Record, for every task run: agent (`claude` or `agy`), model(s), effort, input / output /
  cache-read / cache-write tokens, API calls (turns), subagents, peak context tokens, the model's
  context window, start / end / duration, a cost estimate, and where each number came from.
- G2. Collect automatically with no action from the agent or the user, and backfill old tasks.
- G3. Show it per task and in aggregate (by agent, model, app, project, over time), all inside
  the Statistics screen.
- G4. Expose it to the Claude connector (claudio-mcp) so the user can ask Claude about spend.

**Non-goals**

- N1. Live, while-it-runs token meters (an alternative in §9, not v1).
- N2. Orchestrator passes (`clauto -p` / `agy -p` in `internal/runner/orchestrator.go`). They burn
  tokens too, but they are not task runs; see open question Q4.
- N3. Billing truth. The agents run on subscription logins (`api-request-route` says
  `"credential":"login"`), so dollar figures are **API-equivalent estimates**, not a bill.
- N4. Storing prompts, transcripts or any message content on the server. Only numbers.
- N5. Budgets or alerts ("stop a task past $5"). Possible later on top of this data.
- N6. Showing run numbers in the existing task views (task details, Completed rows, graph nodes,
  task lists). See D9.

## 3. What data exists today (measured, not assumed)

All findings below were checked on the PC on 2026-12-23 against real finished tasks. The server
(`claudio-server` on macmini, `192.168.1.1:4610`) reports **371 tasks: 363 done, 365 run on the
PC, 325 with a `claude-…` tmux session and 40 with an `agy-…` one** (`GET /api/tasks`).

### 3.1 In Claudio itself

| Item | Where | Available? |
|---|---|---|
| Agent picked | `pickAgent` in `internal/runner/agy.go`; only visible afterwards in `tasks.tmux_session` prefix (`claude-task-N-…` vs `agy-task-N-…`) | Inferred from the session name; not stored |
| Model / effort requested | `claudeConfigForKind` / `agyConfigForKind` + `mergeTaskModels` / `mergeAgyConfig` (DB settings over runner flags), vetted by `vetModel` | Computed at launch, then **lost** (logged only) |
| Start / end | `tasks.started_at`, `tasks.completed_at`; `task_transitions` rows (`claim`, `complete`, `merged`, `session_lost`…) with ms timestamps | Yes |
| Attempts | The lifecycle (`internal/lifecycle/machine.go`) permits `claim` only from `queued`, and nothing returns a task to `queued` after it ran. A task therefore has **one** launch today; a user may keep working in the same tmux session after `needs_review`, which appends to the same transcript | One launch per task |
| Runner machine, worktree path, branch, tmux session | `tasks` row | Yes |

### 3.2 Claude Code transcripts

- **Location.** `<config dir>/projects/<project key>/<session uuid>.jsonl`, where `<project key>`
  is the worktree's absolute path with every non-alphanumeric character replaced by `-`
  (`/home/grillermo/c/claudio/.worktrees/task-521` →
  `-home-grillermo-c-claudio--worktrees-task-521`). Subagents write
  `<session uuid>/subagents/agent-<id>.jsonl` plus `agent-<id>.meta.json`
  (`agentType`, `model`, `pickedEffortModel`, `description`).
- **Several config dirs.** `clauton` → `clauto` uses claude-swap, so a task's transcript may be
  under `~/.claude` (108 task dirs found), `~/.local/share/claude-swap/sessions/1-…` (77) or
  `…/2-…` (57). The runner must search all of them.
- **Matching a transcript to a task.** Each transcript carries `custom-title` and `agent-name`
  lines equal to the tmux session (`"customTitle":"claude-task-521-claudio-task-521"`), which is
  `tasks.tmux_session`. That is an exact key; the project key plus timestamps is the fallback.
- **Per call** (`type:"assistant"`, `message.usage`): `input_tokens`, `output_tokens`,
  `output_tokens_details.thinking_tokens`, `cache_read_input_tokens`,
  `cache_creation_input_tokens` split into `ephemeral_5m_input_tokens` /
  `ephemeral_1h_input_tokens`, `service_tier`, `speed`; `message.model`; `isSidechain`;
  `timestamp`. **One API response is written as several lines (one per content block) with the
  same `message.id` and the same usage**, so lines must be de-duplicated by `message.id` or
  tokens are counted 2-3×. `<synthetic>` model lines (local placeholders) carry no real usage and
  are skipped.
- **Per request** (`type:"api-request"`): `params.model`, `params.output_config.effort` (the
  effort actually sent, e.g. `"medium"`), `params.max_tokens`, `params.betas`, `querySource`
  (`repl_main_thread` for the main loop).
- **Totals** (`type:"cost-state"`, written when the session exits): `totalCostUSD`,
  `totalAPIDuration`, `totalDuration`, `totalToolDuration`, `startTime`, `hasUnknownModelCost`,
  and `modelUsage{model: inputTokens, outputTokens, thinkingTokens, cacheReadInputTokens,
  cacheCreationInputTokens, …1h/5m split, webSearchRequests, costUSD}`. It **includes subagents
  and small background calls** (e.g. `claude-haiku-5-5` title generation) that appear in no
  transcript. Checked on task 8: transcript output 10,931 + subagents 45,107 = 56,038 =
  `modelUsage` opus 32,160 + sonnet 23,878.
- **Cost check.** For task 521 the summed transcript usage (in 56, out 15,598, cache read
  1,686,771, 1h cache write 72,708) priced at Opus 5.5 rates ($4 in, $20 out, $0.20 cache read,
  $8 1h cache write = 2× input) gives $1.2312, exactly `totalCostUSD` 1.2312022. So Claude
  Code's own figure can be trusted, and the same table reproduces it when `cost-state` is
  missing.
- **Missing.** `cost-state` is absent while the session is still open (2 of 243 task
  transcripts, the running ones) and appears twice when a session was resumed (2 of 243; the
  last one wins). **The context window size is not written anywhere.**

Across all 243 task transcripts on the PC (main thread only):

| Metric | Value |
|---|---|
| Models | `claude-opus-5-5` 225 sessions, `claude-sonnet-5-5` 18 (subagents also use sonnet) |
| Effort sent | `medium` in all 243 |
| Peak context (input + cache read + cache write of one call) | min 34,083 · median 68,046 · p90 139,619 · max 262,012 |
| Sessions over 200k context | 6 (no 1M beta header sent, so the default window is > 200k) |
| Sum of `totalCostUSD` | $334.13 |
| Total output tokens | 3,475,607 |
| Size on disk | 359 MB across 442 files (incl. subagents) |

Sample rows:

| Task | Model | API calls | In | Out | Cache read | Cache write | Peak ctx | Cost |
|---|---|---|---|---|---|---|---|---|
| 521 | opus-5-5 | 27 | 56 | 15,598 | 1,686,771 | 72,708 | 85,128 | $1.23 |
| 504 | opus-5-5 | 50 | 106 | 78,395 | 5,742,583 | 191,705 | 204,131 | $4.30 |
| 8 (+18 subagents) | opus-5-5, sonnet-5-5, haiku-5-5 | 37 main | 3,622 total | 56,805 | 4,442,745 | 753,263 | 94,013 | $5.23 |

### 3.3 agy (Antigravity CLI)

- `agy --help` has no usage or token output; `--output-format json|stream-json` exists for
  print mode only, and tasks run interactive (`-i`) in tmux, so stdout is not an option.
- `~/.gemini/antigravity-cli/conversation_summaries.db`, table `conversation_summaries`:
  `conversation_id`, `title`, `step_count`, `workspace_uris` (JSON, e.g.
  `["file:///home/grillermo/c/claudio/.worktrees/task-197"]`), `agent_name`,
  `parent_conversation_id` (subagents: `implementer`, `code-reviewer`), `status`,
  `last_modified_time`, `last_user_input_time`. 105 rows point at a `…/.worktrees/task-N`.
- `~/.gemini/antigravity-cli/conversations/<conversation_id>.db`, table `gen_metadata`
  (one protobuf blob per model call). `protoc --decode_raw` shows, under field 1:
  - `19`: model id (`"gemini-4-neon"`); field `20` key/values incl. `model_enum`,
    `used_claude`, `trajectory_id`; the label (`"Gemini Neon (Medium)"`) is also present.
  - `4`: a usage message: `2` grows and shrinks like uncached input, `3` like output,
    `5` like cache-read input (e.g. 22,391 / 361 / 20,218).
  - `9.10`: `{1: 59757, 4: 512000}`: `1` grows call by call like context in use, `4` is constant
    512,000, the context limit.
  - Task 197 (18 calls): in 91,988 · out 18,162 · cache read 904,206 · peak context 87,160 of
    512,000.
- **Caveats.** The schema is undocumented and the field meanings above are **inferred** from
  their behaviour, not from a spec; a few blobs fail to decode cleanly. agy writes no cost and no
  effort (effort is the `--effort` the runner passed, or the model id suffix such as
  `-medium`). Treat agy numbers as best effort and label them so.

### 3.4 Context window maximums

Claude Code does not record the window, and the runner's model catalog
(`internal/runner/models.go`) only lists ids (agy) and aliases (Claude), with no sizes. The live
source is the Models API (`GET /v1/models/{id}` → `max_input_tokens`), but the runner has no API
key (subscription login). So v1 uses a lookup table in code, with its source:

| Model | Context window | Source |
|---|---|---|
| `claude-opus-5-5` | 1,000,000 | Anthropic model table (claude-api reference, cached 2026-11-03) |
| `claude-sonnet-5-5` | 1,000,000 | same |
| `claude-haiku-5-5` | 1,000,000 | same |
| `claude-fable-5-2` | 1,000,000 | same |
| agy models | from `gen_metadata` field 1.9.10.4 (512,000 for `gemini-4-neon`) | the agent's own record |
| unknown | `0` (shown as "unknown") | — |

The observed peak of 262,012 tokens without the `context-1m` beta is consistent with a default
window above 200k. Claude Code also auto-compacts before the hard limit; whether the bar should
show the model maximum or Claude Code's compaction threshold is open question Q5.

### 3.5 Prices (for estimates when Claude Code wrote no cost)

| Model | Input | Output | Cache read | Cache write 5m / 1h |
|---|---|---|---|---|
| `claude-opus-5-5` | $4 | $20 | $0.20 | 1.25× / 2× input |
| `claude-sonnet-5-5` | $2 | $10 | $0.10 | 1.25× / 2× input |
| `claude-haiku-5-5` | $0.10 | $0.50 | — | — |
| `claude-fable-5-2` | $8 | $40 | $0.20 | 1.25× / 2× input |

Per million tokens, from the same reference. The 1h multiplier is verified by the task 521
reconstruction above; the 5m one is the documented rate and is unverified here (every task used
1h caching). agy: no prices known, so no cost.

## 4. Decisions taken (simplest option, each reviewable)

- **D1. The runner collects, the server stores.** The files exist only on the runner machine.
  The runner parses them and posts numbers; the server never sees transcripts.
- **D2. One `task_runs` row per agent session**, keyed by `(task_id, source_ref)` where
  `source_ref` is the Claude session uuid or the agy conversation id. Today that is one row per
  task; resumed sessions or future re-runs add rows without a schema change. An `attempt` column
  numbers them in start order.
- **D3. Tokens per model in a child table** `task_run_usage`, because one session mixes models
  (opus main thread, sonnet subagents, haiku side calls) and "totals by model" must be a SQL
  `GROUP BY`.
- **D4. Prefer the agent's own totals.** For Claude, `cost-state.modelUsage` is the source when
  present (it includes subagents and side calls); otherwise sum the de-duplicated transcript and
  subagent files and price them with §3.5. `source` records which.
- **D5. Peak context = max over main-thread calls of `input + cache_read + cache_creation`.**
  Subagents have their own contexts; their peaks are kept per subagent only in the max of
  `task_run_usage.peak_context_tokens`, not in the run's headline.
- **D6. Requested agent, model and effort are recorded at claim.** The runner adds `agent`,
  `model` and `effort` to the claim request and the server stores them on the task. The run row
  then shows requested vs observed (e.g. requested `opus`, observed `claude-opus-5-5`).
- **D7. Collect at merge, then sweep.** After a merge the runner collects; a sweep every 10
  minutes collects whatever ended otherwise (cancel, resolve, needs_review left alone) and does
  the backfill with the same code.
- **D8. Cost is labelled "API-equivalent".** See N3.
- **D9. Presentation lives only in the Statistics screen.** Statistics are a specialized view,
  not decoration on the views that manage tasks. No Run block in `TaskDetailsView`, no context
  bars in Completed rows or graph nodes, no new fields on the `Task` JSON that lists and events
  carry. A task's own numbers are one tap away inside Statistics (§8.2).
  **Exception (task #673, asked for by the user):** the details of a *running* task show which
  model is executing it. For that the `Task` JSON carries `agent`, `model_requested` and
  `model_observed` (all omitted when empty), and `PUT /api/tasks/{id}/model` publishes
  `task.updated` when the observed model changes. Nothing else moved: tokens, cost, context and
  effort stay in the Statistics screen, and the runs' `model_requested` still comes from the claim.
  Task #1421 adds `account`, the email of the Claude account, reported by the same route and
  shown for finished tasks too.

## 5. Data model

```sql
CREATE TABLE IF NOT EXISTS task_runs (
	id                    INTEGER PRIMARY KEY,
	task_id               INTEGER NOT NULL REFERENCES tasks(id),
	attempt               INTEGER NOT NULL,          -- 1, 2… in started_at order
	agent                 TEXT NOT NULL,             -- 'claude' | 'agy'
	source                TEXT NOT NULL,             -- 'claude-cost-state' | 'claude-transcript' | 'agy-gen-metadata'
	source_ref            TEXT NOT NULL,             -- Claude session uuid / agy conversation id
	model_requested       TEXT NOT NULL DEFAULT '',  -- what the runner passed (--model), '' = agent default
	effort_requested      TEXT NOT NULL DEFAULT '',
	model                 TEXT NOT NULL DEFAULT '',  -- main-thread model observed (most API calls)
	effort                TEXT NOT NULL DEFAULT '',  -- observed (Claude: output_config.effort)
	input_tokens          INTEGER NOT NULL DEFAULT 0,  -- uncached input
	output_tokens         INTEGER NOT NULL DEFAULT 0,  -- includes thinking
	thinking_tokens       INTEGER NOT NULL DEFAULT 0,  -- 0 when unknown
	cache_read_tokens     INTEGER NOT NULL DEFAULT 0,
	cache_write_tokens    INTEGER NOT NULL DEFAULT 0,
	api_calls             INTEGER NOT NULL DEFAULT 0,  -- main-thread model calls ("turns")
	subagents             INTEGER NOT NULL DEFAULT 0,
	peak_context_tokens   INTEGER NOT NULL DEFAULT 0,  -- main thread
	context_window        INTEGER NOT NULL DEFAULT 0,  -- 0 = unknown
	cost_usd              REAL,                        -- NULL = unknown (agy)
	cost_source           TEXT NOT NULL DEFAULT '',    -- 'claude-code' | 'price-table' | ''
	api_duration_ms       INTEGER,                     -- Claude cost-state only
	started_at            INTEGER NOT NULL,            -- ms, first event
	ended_at              INTEGER NOT NULL,            -- ms, last event
	complete              INTEGER NOT NULL DEFAULT 0,  -- 1 when the session had ended when read
	collected_at          INTEGER NOT NULL,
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
	api_calls           INTEGER NOT NULL DEFAULT 0,  -- 0 when only cost-state knew the model
	peak_context_tokens INTEGER NOT NULL DEFAULT 0,
	cost_usd            REAL,
	PRIMARY KEY (run_id, model)
);

-- On tasks (D6), added by addTaskColumns:
--   agent TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', effort TEXT NOT NULL DEFAULT ''
```

The run's token columns are the sums of its usage rows, stored for cheap list queries. `app` and
`project_id` come from a join on `tasks`; they are not copied.

Go types in `internal/model`:

```go
type TaskRun struct {
	ID, TaskID int64; Attempt int
	Agent, Source, SourceRef                  string
	ModelRequested, EffortRequested           string
	Model, Effort                             string
	InputTokens, OutputTokens, ThinkingTokens int64
	CacheReadTokens, CacheWriteTokens         int64
	APICalls, Subagents                       int
	PeakContextTokens, ContextWindow          int64
	CostUSD                                   *float64
	CostSource                                string
	APIDurationMS                             *int64
	StartedAt, EndedAt                        time.Time
	Complete                                  bool
	Usage                                     []TaskRunUsage
}

// RunStats is the compact summary on every Task (omitempty): the sum over its runs.
type RunStats struct {
	Agent, Model, Effort                 string
	TotalTokens                          int64   // input + output + cache read + cache write
	OutputTokens                         int64
	PeakContextTokens, ContextWindow     int64
	CostUSD                              *float64
	DurationMS                           int64
	Runs                                 int
}
```

JSON uses snake_case like the rest (`peak_context_tokens`, `cost_usd`, …).

## 6. Collection

### 6.1 New package `internal/usage` (pure parsing, no I/O beyond reading files)

- `ClaudeProjectKey(worktreePath) string`, `FindClaudeSessions(configDirs []string,
  worktreePath, tmuxSession string, since, until time.Time) []string`: list
  `<dir>/projects/<key>/*.jsonl`; keep files whose `custom-title`/`agent-name` equals the tmux
  session; if none carries it, keep those whose first timestamp falls in `[since-5m, until]`
  (guards against a reused worktree path).
- `ParseClaudeSession(path) (model.TaskRun, error)`: stream the JSONL; de-duplicate assistant
  lines by `message.id`; skip `<synthetic>`; main-thread calls give `api_calls`, per-model sums
  and `peak_context_tokens`; `api-request` lines give observed effort; `subagents/*.jsonl` are
  summed into the usage rows and counted; the last `cost-state` (if any) replaces the per-model
  totals and gives `cost_usd`, `api_duration_ms` and `complete = true`. Without it, cost comes
  from the price table (§3.5) and `complete` is false.
- `FindAgyConversations(summariesDB, worktreePath)`: root rows whose `workspace_uris` contains
  `file://<worktree>` plus their children by `parent_conversation_id`.
- `ParseAgyConversation(dbPath) (model.TaskRun, error)`: read `gen_metadata` blobs with
  `google.golang.org/protobuf/encoding/protowire` (no generated code; just the field numbers in
  §3.3), skip blobs that do not decode, take `context_window` from field 1.9.10.4. Open the DBs
  read-only (`mode=ro`), as agy may hold them open.
- `ContextWindow(model)` and `Price(model)`: the tables in §3.4 / §3.5 in one file with their
  source in a comment, so updating them is a one-line change.

The runner gains `-claude-config-dirs` (default `~/.claude,~/.local/share/claude-swap/sessions/*`,
globbed) and `-agy-dir` (default `~/.gemini/antigravity-cli`).

### 6.2 When

1. **Claim** (D6): `handleRun` adds `Agent`, `Model`, `Effort` to the claim
   `TransitionRequest`; `launchTask` returns them alongside the session name. The server stores
   them through `OnClaim`.
2. **Merge**: in `handleMerge`, after `MergeAndCleanup` and the tmux kill, the runner waits up
   to 10 s for a `cost-state` line (Claude writes it on exit), parses, and posts. Failure to
   collect is logged and never fails the merge.
3. **Sweep** (`statsLoop`, every 10 min, like `modelsLoop`): `GET /api/runner/stats-pending
   ?machine=PC&limit=20` returns tasks run on this machine that are `done`, `cancelled` or
   `needs_review` (idle > 1 h) and have no run row, or only rows with `complete = 0` collected
   more than 1 h ago. The runner collects each and posts. Upserts make this idempotent.
4. **Backfill** is the sweep with no age limit; it drains ~365 tasks in a few passes. Tasks whose
   files were deleted get a row-less "nothing found" mark (`POST …/runs` with `{"none":true}`,
   stored as a run with `source='none'`) so they leave the pending list.

### 6.3 Size

A run is about 300 bytes plus ~80 per model; 400 tasks × ~2 models is under 200 KB. Parsing a
transcript streams it (largest seen: 2 MB); the full backfill reads ~360 MB once.

## 7. HTTP routes, JSON and events

| Route | Who | What |
|---|---|---|
| `PUT /api/tasks/{id}/runs` | runner | Body: `{"runs":[TaskRun…]}` or `{"none":true}`. Upserts by `(task_id, source_ref)`, renumbers `attempt`, replaces usage rows. 404 unknown task. |
| `GET /api/tasks/{id}/runs` | app, connector | `[]TaskRun` with `usage`, oldest first. |
| `GET /api/runner/stats-pending?machine=&limit=` | runner | `[]Task` needing collection (§6.2). |
| `GET /api/stats?from=&to=&app=&project_id=&agent=&model=&group_by=hour\|day\|week\|model\|agent\|app` | app, connector | `{"totals":{…},"groups":[{"key":"2026-12-22","tasks":12,"input_tokens":…,"output_tokens":…,"cache_read_tokens":…,"cache_write_tokens":…,"cost_usd":…,"median_peak_context":…,"max_peak_context":…}]}`. `model` filtering and grouping use `task_run_usage`; the rest use `task_runs`. |
| `GET /api/stats/top?metric=cost\|tokens\|output\|peak_context\|duration&limit=20&from=&to=&app=&project_id=` | app, connector | `[{"task":{id,title,app,project_title},"run_stats":{…}}]` |
| `GET /api/stats/tasks?q=&app=&project_id=&agent=&model=&from=&to=&all_statuses=&limit=50&offset=` | app | Tasks with their `run_stats` (and `task.status`), newest first. Without `all_statuses=1`, only finished tasks are listed (Statistics task search); with `all_statuses=1`, every status counted by `GET /api/stats` is included (model drill-down). |

`run_stats` (agent, models, totals, peak context, window, duration, cost) is computed by the stats
routes only. The `Task` JSON used by `GET /api/tasks`, details and events does **not** change
(D9, except the running task's agent and model, task #673); the requested `agent` / `model` / `effort` (D6) are stored on the `tasks` row but returned
only through `GET /api/tasks/{id}/runs` and the stats routes.

**Events.** None. A `PUT …/runs` publishes nothing, because no task view shows run data. The
Statistics screen refetches on appear and on pull-to-refresh.

## 8. Presentation (the brainstorm)

### 8.1 Options

All options below are views **inside the Statistics screen** (D9); none touches the existing
task views.

**A. Per-task run page.** Opened from the leaderboard (C) or the task search in B, a page with:

```
Claude · claude-opus-5-5 · medium          7 m 32 s · 27 calls
Tokens   15.6k out · 56 in · 1.69M cache read · 72.7k cache write
Cost     $1.23 (API-equivalent)
Context  ▓▓░░░░░░░░░░░░░░░░░░  85k / 1M (8.5%)
         ▸ 3 subagents (sonnet-5-5: 23.9k out)
```

Requested vs observed shows only when they differ ("asked opus, ran claude-opus-5-5"). agy runs
show "cost unknown" and a "≈ best-effort" mark. A "Open task" link goes to the normal task
details; there is no link the other way.

**B. Statistics screen.** A new screen with:
- range picker (6 h / 8 h / 7 d / 30 d / all) and filter chips for app, project, agent and model;
- a task search (title, app) listing finished tasks with their cost and peak context; a tap opens
  that task's run page (A);
- KPI tiles: tasks run, output tokens, total tokens, API-equivalent cost, median peak context;
- a stacked bar chart of tokens (or cost) per day (per hour for 6 h and 8 h), stacked by model (Swift Charts `BarMark`),
  with a toggle tokens ⇄ cost;
- an agent split bar (Claude vs agy: tasks, tokens) and a model table; tapping a model pushes the
  list of tasks (all statuses, showing status for unfinished ones) that used that model in the
  active range and filters, each row opening the task's run page (A);
- a context histogram: how many tasks peaked in each 50k band, with the window as a rule line.

**C. Leaderboard of the most expensive tasks.** A list sorted by cost (or tokens, peak context,
duration) with app and title; a tap opens the task. Fits as a section of B.

**D. Context bars in the Statistics lists.** A thin bar (peak / window), tinted green < 25 %,
amber < 60 %, red above, on rows of the leaderboard and the task search only. Spots
context-hungry tasks at a glance without adding anything to the Completed tab or the graph.

**E. Connector (claudio-mcp) tools.** `get_task` returns `run_stats` and its runs; new read-only
tools `task_stats` (the `/api/stats` filters and `group_by`) and `top_tasks` (the leaderboard).
Lets the user ask Claude "what did daisolar cost this week, by model?" with no UI work, and
Claude can draw the chart itself.

**F. A weekly digest push.** One ntfy/APNs push on Mondays: tasks, tokens, cost, top task. Low
effort once B's aggregation exists; optional.

### 8.2 Recommendation

Build one **Statistics screen** holding **B, with C, A and D inside it**: the overview first,
the leaderboard and task search below, each row opening the task's run page. Its only entry point
is a single "Statistics" navigation row (where is Q2); no other screen shows run numbers. Then
**E**. Leave F for later. Charts use Swift Charts, which is in the SDK, so no dependency.

Rejected: a Run block in `TaskDetailsView` and context bars in Completed rows or graph nodes.
They spill statistics into views made for managing tasks (D9).

## 9. Alternative designs

| | Design | For | Against |
|---|---|---|---|
| **1 (chosen)** | Runner parses the agents' files after the run, plus a sweep | Works for Claude and agy; backfills history; no agent cooperation; server stays content-free | Parses undocumented formats (Claude JSONL, agy protobuf) that may change; numbers arrive only after the run |
| 2 | Claude Code hooks: a `SessionEnd`/`Stop` hook, seeing `CLAUDIO_TASK_ID`, posts usage | Push-based, exact moment, no path guessing | Claude only (agy has no hooks); hooks live in the user's Claude config, not the runner; no backfill; a missing or broken hook silently loses data |
| 3 | Runner uploads whole transcripts; the server parses and keeps them | Re-parse any time; richer analytics later | Hundreds of MB; prompts and code on the server (privacy); more server work |
| 4 | Live meter: the runner tails the transcript every minute while `running` | Shows burn in real time on running tasks; could stop runaway tasks | More moving parts; needs a new event stream; v1 does not need it. Easy to add on top of 1 since the parser is the same |

## 10. Privacy and size

- Only numbers, model ids, effort, timestamps and the session or conversation id leave the PC.
  No prompt, message, tool output or file path from the transcript is sent.
- The claude-swap account slot (`1-…`, `2-…`) names an email address; v1 does **not** store it
  (Q3).
- Storage is under 1 KB per task (§6.3). The transcripts stay where the agents keep them;
  Claudio never deletes or rewrites them, and opens agy's databases read-only.

## 11. Testing strategy

- **`internal/usage` unit tests** with fixtures in `testdata/`: a trimmed real Claude transcript
  reduced to usage-only lines (content stripped) whose expected totals equal its `cost-state`
  (the task 521 numbers in §3.2); a duplicate-`message.id` case; a `<synthetic>` case; a
  subagent folder; no `cost-state` (price-table cost, `complete=false`); two `cost-state` lines
  (last wins); a transcript of another task in the same project dir, rejected by title and time.
  agy: a small SQLite file built in the test with `protowire`-encoded blobs, plus one corrupt
  blob that must be skipped.
- **Store tests**: upsert idempotency, attempt numbering, usage replacement, `run_stats` aggregate,
  stats aggregation by each `group_by`, filters, `stats-pending` selection.
- **API tests** for each route (404s, bad params, JSON shape), and that `GET /api/tasks` and
  task events keep their current shape (no run fields).
- **Runner tests**: claim carries agent/model/effort; `handleMerge` posts runs and still marks
  merged when collection fails; `statsLoop` with a fake client.
- **iOS**: decoding tests for `TaskRun`, `RunStats`, stats responses; previews for the
  Statistics screen and the per-task run page with fixture data.
- **Manual check after Phase 3**: compare the backfilled total of `cost_usd` with the $334.13
  summed from transcripts in §3.2.

## 12. Phases (each one task)

1. **Server: schema and routes.** `task_runs`, `task_run_usage`, `tasks.agent/model/effort`;
   store methods; `PUT/GET /api/tasks/{id}/runs`; claim accepts agent/model/effort. Tests.
2. **Runner: Claude collection at merge.** `internal/usage` Claude parser + tables; claim sends
   agent/model/effort; `handleMerge` collects. Tests with fixtures.
3. **Runner: agy parser, sweep and backfill.** agy parser; `GET /api/runner/stats-pending`
   (server side) and `statsLoop`; the "none" mark. Run the backfill on the PC.
4. **Server: aggregates.** `GET /api/stats`, `GET /api/stats/top` and `GET /api/stats/tasks`.
   Tests.
5. **iOS: Statistics screen** with filters, charts, the leaderboard, the task search, context
   bars on its rows and the per-task run page (options A–D), behind one navigation row. Deploy.
6. **Connector.** `run_stats` in `get_task`, new `task_stats` and `top_tasks` tools in
   `internal/mcpremote` (option E); update `docs/claude-connector.md`.

## 13. Open questions for the user

- **Q1.** Is an "API-equivalent $" figure useful when you pay a subscription, or would you
  rather see tokens only (or both)? The spec shows both.
- **Q2.** Where should the one entry to Statistics live: a fifth tab, a row in Settings
  (recommended: out of the task views, per D9), or a toolbar button on the Completed tab?
  **Now:** an item in the iOS three-dot menu, which opens a sheet; on the Mac, a Settings tab.
- **Q3.** Should runs record which Claude account (claude-swap slot) they used, to see which
  account burns most? Not stored in v1.
- **Q4.** Should orchestrator passes be counted too, as their own rows (not task runs)?
- **Q5.** For the context bars in Statistics, is "max" the model's window (1M for current Claude models) or
  Claude Code's auto-compaction threshold, which is what a task actually runs into?
- **Q6.** Worth storing a downsampled per-call context series (≤ 64 points) for a sparkline of
  how context grew during a task? Cheap, not in v1.
