# Recurring Loops (Server, Runner & Agent Tool) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the server-side recurring loops engine (`loops`, `loop_runs`, `loop_tasks`, schedule tick, event rules, `/api/loops` HTTP API, `loop.updated`/`loop.deleted` WebSocket events, soft delete, empty-run seen marking), the `add_loop_task` MCP agent tool, and per-task `model`/`effort` support in the server and runner (never routing a task with its own `model` to `agy`).

**Architecture:** Domain types, schedule math, slugification, and prompt variable rendering live in `internal/model/loops.go`. SQLite persistence, transactional scheduling, event rule evaluation (rules 1–5), task/project creation, and `add_loop_task` deduplication live in `internal/store/loops.go`. HTTP routes, WebSocket publishing, lifecycle hooks (waiting-event drain + empty-run seen marking), and the 1-minute scheduler goroutine live in `internal/api/loops.go`. `internal/proxy/loops.go` exposes `add_loop_task` to loop run sessions, and `internal/runner` honors `Task.Model` and `Task.Effort` ahead of Settings.

**Tech Stack:** Go 1.27, SQLite (`modernc.org/sqlite`), `net/http` (`http.ServeMux`), WebSocket (`github.com/coder/websocket`), MCP Go SDK (`github.com/modelcontextprotocol/go-sdk/mcp`), standard `testing` + `net/http/httptest`.

---

## Scope & Neighbouring Plans

**In scope (this plan):**
- Spec sections 1, 2, 5.1, 5.4, server & runner cases of section 8, Server & Runner bullets of section 9, and from section 5.2 only a task using its own `model` and `effort` (and never `agy` when it has a `model`).
- Tables `loops`, `loop_runs`, `loop_tasks`, and `tasks.task_model` / `tasks.task_effort` columns.
- Schedule calculation (daily, weekly, monthly with month-end clamping, 10-minute grace window, `missed` with no catch-up, `skipped: still_open`, restart safety).
- Event rules 1–5 (`duplicate`, `skipped: paused`, `skipped: covered`, `waiting` with subject joining, `started`), FIFO waiting drain with rule 3 re-check, 24-hour blocking limit for event loops, and single-line <= 200-char variable validation.
- Runs becoming tasks in their own approved project without an orchestrator pass and without a deploy task.
- HTTP routes `/api/loops`, `/api/loops/{slug}`, `/api/loops/{slug}/run`, `/api/loops/{slug}/events`, `/api/loops/tasks`, and `/api/loops/{slug}/tasks/{id}/create-anyway`.
- WebSocket messages `loop.updated` and `loop.deleted` (plus existing `task.created`, `task.updated`, `dependency.created`, `task_views.updated`).
- Soft delete (`loops.deleted_at`) freeing the slug for reuse while preserving rows for Statistics.
- `add_loop_task` MCP tool with all four results (`created`, `updated`, `exists`, `already_tried`), caller verification, optional `deploy_prompt`, `needs_approval` + `approval_reason`, `task_model` inheritance, and cross-subject sibling wait wiring.
- Marking a finished loop run that created zero tasks as seen in `task_views` (and publishing `task_views.updated`), plus read-only `Task.LoopID` / `Task.LoopSlug` and `Project.LoopID` so the app can render the **Loop** tag and exclude a run's project from Cards.

**Out of scope (owned by neighbouring plans):**
- **Usage & Statistics plan (Section 7):** `tasks.loop_run_id`, `tasks.loop_part`, `orchestrator_runs`, `weekly_limit_readings`, `weekly_limits`, `GET /api/stats/loops`, `GET /api/stats/loops/{id}/runs`, `POST /api/loops/{slug}/attach`, `PUT /api/orchestrate/jobs/{id}/runs`, `PUT /api/runner/weekly-limits`, `source_task_id` propagation, runner orchestrator usage + `cswap` weekly-limit polling + missing Claude prices.
- **iOS & Mac app plan (Sections 6 & 7.1):** Swift models, Loops tab / sidebar row, create/edit/detail/run-now views, Cards filtering, Statistics Loops section.
- **Other repos (Sections 3 & 4):** `auto-email-classifier` switching `InvestigationQueue` to `POST /api/loops/{slug}/events`, `server/routes.yml` `app:` key and `./routes` updates.

---

## Shared Contracts Reference (for Downstream Plans)

Downstream plans (Usage/Statistics, iOS/Mac app, `auto-email-classifier`) rely on these exact names, schemas, routes, and JSON shapes.

### 1. SQLite Tables & Columns

**`tasks` additions** (added in `addTaskColumns` in `internal/store/tasks.go`; existing `model` and `effort` columns stay untouched as claim-time `model_requested`/`effort_requested`):
- `task_model TEXT NOT NULL DEFAULT ''` — configured per-task Claude model override (`model.Task.Model`).
- `task_effort TEXT NOT NULL DEFAULT ''` — configured per-task effort override (`model.Task.Effort`).

**`loops`** (created in `internal/store/loops.go`):
```sql
CREATE TABLE IF NOT EXISTS loops (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	slug          TEXT NOT NULL,
	name          TEXT NOT NULL,
	enabled       INTEGER NOT NULL DEFAULT 1,
	trigger       TEXT NOT NULL,              -- 'schedule' | 'event'
	schedule_json TEXT NOT NULL DEFAULT '',   -- JSON LoopSchedule when trigger='schedule'
	app           TEXT NOT NULL,
	prompt        TEXT NOT NULL,
	model         TEXT NOT NULL DEFAULT '',   -- Claude model for run task; '' = default
	task_model    TEXT NOT NULL DEFAULT '',   -- Claude model for add_loop_task tasks; '' = default
	next_run_at   INTEGER,                    -- Unix ms; NULL when event or paused or deleted
	created_at    INTEGER NOT NULL,
	updated_at    INTEGER NOT NULL,
	deleted_at    INTEGER                     -- Unix ms; NULL while active (soft delete)
);
CREATE UNIQUE INDEX IF NOT EXISTS loops_active_slug ON loops(slug) WHERE deleted_at IS NULL;
```

**`loop_runs`** (created in `internal/store/loops.go`):
```sql
CREATE TABLE IF NOT EXISTS loop_runs (
	id               INTEGER PRIMARY KEY AUTOINCREMENT,
	loop_id          INTEGER NOT NULL REFERENCES loops(id),
	cause            TEXT NOT NULL,              -- 'schedule' | 'event' | 'manual'
	scheduled_at     INTEGER,                    -- Unix ms; set for cause='schedule'
	event_key        TEXT,                       -- primary event key; NULL for non-events
	joined_keys_json TEXT NOT NULL DEFAULT '[]', -- JSON []string of extra keys joined onto a waiting run
	subject          TEXT NOT NULL DEFAULT '',
	vars_json        TEXT NOT NULL DEFAULT '{}', -- JSON map[string]string
	occurred_at      INTEGER,                    -- Unix ms; event occurrence time
	status           TEXT NOT NULL,              -- 'waiting' | 'started' | 'skipped' | 'missed'
	reason           TEXT NOT NULL DEFAULT '',   -- 'still_open' | 'paused' | 'covered' | ''
	task_id          INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
	created_at       INTEGER NOT NULL,
	started_at       INTEGER                     -- Unix ms; when this run created its task
);
CREATE INDEX IF NOT EXISTS loop_runs_loop_created ON loop_runs(loop_id, created_at DESC, id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS loop_runs_loop_event_key ON loop_runs(loop_id, event_key) WHERE event_key IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS loop_runs_task ON loop_runs(task_id) WHERE task_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS loop_runs_waiting ON loop_runs(loop_id, id) WHERE status='waiting';
```

**`loop_tasks`** (created in `internal/store/loops.go`):
```sql
CREATE TABLE IF NOT EXISTS loop_tasks (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	loop_id        INTEGER NOT NULL REFERENCES loops(id),
	loop_run_id    INTEGER NOT NULL REFERENCES loop_runs(id),
	task_id        INTEGER REFERENCES tasks(id) ON DELETE CASCADE,   -- NULL when outcome='already_tried'
	deploy_task_id INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
	prior_task_id  INTEGER REFERENCES tasks(id) ON DELETE SET NULL,  -- set when outcome='already_tried'
	subject        TEXT NOT NULL,
	fingerprint    TEXT NOT NULL,
	outcome        TEXT NOT NULL DEFAULT 'created',                  -- 'created' | 'already_tried'
	request_json   TEXT NOT NULL DEFAULT '',                         -- JSON AddLoopTaskRequest when outcome='already_tried'
	created_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS loop_tasks_loop_subject ON loop_tasks(loop_id, subject);
CREATE INDEX IF NOT EXISTS loop_tasks_run ON loop_tasks(loop_run_id);
```

### 2. HTTP Routes & Status Codes

| Method & Route | Request Body | Success Response | Error Statuses |
|---|---|---|---|
| `GET /api/loops` | — | `200` `[]model.Loop` (active only, oldest first, `[]` when empty) | `500` |
| `POST /api/loops` | `model.CreateLoopRequest` | `200` `model.Loop` | `400` bad JSON, `409` duplicate explicit slug, `422` invalid fields |
| `GET /api/loops/{slug}` | Query: `?limit=N` (default 50, max 200) | `200` `model.LoopDetail` (`Loop` fields + `runs` newest first) | `400` bad limit, `404` unknown/deleted slug |
| `PATCH /api/loops/{slug}` | `model.UpdateLoopRequest` | `200` `model.Loop` | `400` bad JSON, `404`, `422` invalid fields |
| `DELETE /api/loops/{slug}` | — | `204` (soft delete; tasks remain; slug reusable) | `404` |
| `POST /api/loops/{slug}/run` | `model.RunLoopRequest` (optional body) | `200` `model.RunLoopResponse` | `400`, `404`, `409` (`model.LoopOpenConflict`), `422` missing/invalid vars |
| `POST /api/loops/{slug}/events` | `model.LoopEventRequest` | `200` `model.LoopEventResponse` | `400`, `404`, `422` not event loop / missing key / invalid or missing vars |
| `POST /api/loops/tasks` | `model.AddLoopTaskRequest` | `200` `model.AddLoopTaskResponse` | `400`, `403` caller is not a running loop run task, `422` invalid fields |
| `POST /api/loops/{slug}/tasks/{id}/create-anyway` | — | `200` `model.AddLoopTaskResponse` (`result: "created"`) | `400`, `404`, `409` already created or open task exists for subject |

### 3. Exact JSON Shapes

**`model.Loop`:**
```json
{
  "id": 1,
  "slug": "app-updates",
  "name": "App updates",
  "enabled": true,
  "trigger": "schedule",
  "schedule": {"kind": "daily", "hour": 9, "minute": 0},
  "app": "server",
  "prompt": "Find apps that need updating...",
  "placeholders": [],
  "model": "sonnet",
  "task_model": "sonnet",
  "next_run_at": "2027-01-02T09:00:00-06:00",
  "last_run": {
    "id": 12,
    "status": "started",
    "task_id": 450,
    "task_status": "done",
    "created_at": "2027-01-01T09:00:00-06:00"
  },
  "open_run": null,
  "created_at": "2027-01-01T08:00:00-06:00",
  "updated_at": "2027-01-01T08:00:00-06:00"
}
```
(`schedule`, `model`, `task_model`, `next_run_at`, `last_run`, `open_run`, `deleted_at` are omitted when empty/nil. `placeholders` is always a JSON array, never `null`.)

**`model.LoopDetail`** (`GET /api/loops/{slug}`): all `Loop` fields at top level plus `"runs": [ ... ]` (never `null`), each element:
```json
{
  "id": 12,
  "loop_id": 1,
  "cause": "schedule",
  "scheduled_at": "2027-01-01T09:00:00-06:00",
  "event_key": "",
  "subject": "",
  "vars": {},
  "occurred_at": null,
  "status": "started",
  "reason": "",
  "task_id": 450,
  "task_status": "done",
  "task_summary": "Checked 8 apps, created 1 task, 0 skipped, 0 not checked.",
  "task_error": "",
  "tasks": [
    {
      "id": 3,
      "task_id": 451,
      "deploy_task_id": 452,
      "app": "readitsoon",
      "title": "Update readitsoon",
      "subject": "readitsoon",
      "fingerprint": "rails@8.1.2",
      "task_status": "queued",
      "deploy_status": "queued",
      "created_at": "2027-01-01T09:03:00-06:00"
    }
  ],
  "skipped_tasks": [
    {
      "id": 4,
      "app": "mema",
      "title": "Update mema",
      "subject": "mema",
      "fingerprint": "nokogiri@1.18.4",
      "prior_task_id": 410,
      "needs_approval": false,
      "created_at": "2027-01-01T09:04:00-06:00"
    }
  ],
  "created_at": "2027-01-01T09:00:00-06:00",
  "started_at": "2027-01-01T09:00:00-06:00"
}
```
(Empty optional fields `scheduled_at`, `event_key`, `subject`, `vars`, `occurred_at`, `reason`, `task_id`, `task_status`, `task_summary`, `task_error`, `skipped_tasks`, `started_at`, `deploy_task_id`, `deploy_status`, `prior_task_id`, `approval_reason` use `omitempty`. `tasks` is always a JSON array.)

**`POST /api/loops/{slug}/events` request & response:**
```json
// Request:
{"key": "sentry-investigation:<msg>:<issue>", "subject": "7922990008",
 "occurred_at": "2026-12-30T08:10:00-06:00", "vars": {"issue_id": "7922990008"}}

// Response (200):
{"result": "started", "run_id": 14, "task_id": 460}
// or {"result": "waiting", "run_id": 15}
// or {"result": "skipped", "reason": "paused", "run_id": 16}
// or {"result": "skipped", "reason": "covered", "run_id": 17}
// or {"result": "duplicate", "run_id": 14, "task_id": 460}
```

**`POST /api/loops/{slug}/run` request, 200 response & 409 conflict:**
```json
// Request (optional body):
{"vars": {"issue_id": "7922990008"}, "subject": "7922990008"}

// 200 Response:
{"run": { ...LoopRun... }, "task": { ...Task... }}

// 409 Response (when a run is already open):
{"error": "a run is already open", "open_run_id": 14, "open_task_id": 460}
```

**`POST /api/loops/tasks` (and `add_loop_task` MCP tool) request & response:**
```json
// HTTP Request (MCP tool omits caller_task_id; claudio-proxy supplies it from CLAUDIO_TASK_ID):
{
  "caller_task_id": 450,
  "app": "readitsoon",
  "title": "Update readitsoon",
  "prompt": "Update rails to 8.1.2...",
  "deploy_prompt": "Verify live version...",
  "subject": "readitsoon",
  "fingerprint": "rails@8.1.2",
  "needs_approval": true,
  "approval_reason": "Major version update required"
}

// 200 Response:
{"result": "created", "task_id": 451, "deploy_task_id": 452, "project_id": 99, "message": "..."}
// result is one of: "created" | "updated" | "exists" | "already_tried"
```

**WebSocket events (`model.Event`):**
- `{"type": "loop.updated", "loop": { ...Loop... }}` — on create, edit, run start, tick, event, waiting drain, `add_loop_task`, `create-anyway`, and status transitions of a loop run's task.
- `{"type": "loop.deleted", "loop": { ...Loop with deleted_at set... }}` — on soft delete.
- Existing events also emitted as appropriate: `task.created`, `task.updated`, `dependency.created`, and `task_views.updated` (when a loop run finishes `done` with 0 created tasks).

**Additions to existing `model.Task` and `model.Project` JSON:**
- `Task`: `"model"` (`omitempty`), `"effort"` (`omitempty`), `"loop_id"` (`*int64, omitempty`, read-only, set only on a loop run's own task), `"loop_slug"` (`string, omitempty`, read-only, set only on a loop run's own task).
- `CreateTaskRequest`: `"model"` (`omitempty`), `"effort"` (`omitempty`).
- `Project`: `"loop_id"` (`*int64, omitempty`, read-only, set only on a loop run's own project so Cards can exclude it).

---

## File Structure

| File | Responsibility |
|---|---|
| `internal/model/model.go` | Add `Model`, `Effort`, `LoopID`, `LoopSlug` to `Task`; `Model`, `Effort` to `CreateTaskRequest`; `LoopID` to `Project`; `Loop *Loop` to `Event` |
| `internal/model/runs_test.go` | Update `TestTaskHasNoRunFields` so per-task config fields `model`/`effort` are permitted |
| `internal/model/loops.go` | Loop types, constants, `Slugify`, `LoopPlaceholders`, `ValidateLoopVars`, `RenderLoopPrompt`, `NextScheduleTime` |
| `internal/model/loops_test.go` | Unit tests for JSON shapes, schedule math, slugification, variable validation, and prompt rendering |
| `internal/store/store.go` | Run `s.migrateLoops()` in `Open` after `migrateTasks()` |
| `internal/store/tasks.go` | Add `task_model`/`task_effort` columns, validate/store in `insertTaskWithStatus`, scan in `queryTasks` with read-only `loop_id`/`loop_slug`, clean up `loop_runs`/`loop_tasks` in `deleteTask` |
| `internal/store/projects.go` | Scan read-only `loop_id` in `queryProjectsOrdered` |
| `internal/store/fire.go` | Call `wireOpenLoopSiblings` on `Approve`/`Release->Queued` and `removeCrossProjectLoopDeps` in `OnCancelled` |
| `internal/store/loops.go` | `loopSchema`, `migrateLoops`, CRUD, soft delete, `RunLoopNow`, `TickLoops`, `HandleLoopEvent`, `DrainWaitingRuns`, `OnLoopTaskDone`, `LoopIDForTask`, `AddLoopTask`, `CreateLoopTaskAnyway`, sibling dependency helpers |
| `internal/store/loops_test.go` | Fake-clock unit tests for every store behavior and edge case |
| `internal/api/api.go` | Register `/api/loops*` routes and `LoopTickInterval` field on `Server` |
| `internal/api/loops.go` | HTTP handlers, `TickLoops`, `RunLoops(ctx)`, `afterTaskChanged`, `afterLoopRunTaskDeleted` |
| `internal/api/transitions.go` | Call `s.afterTaskChanged(task)` in `fireTask` |
| `internal/api/tasks.go` | Capture `LoopIDForTask` before `DeleteTaskEffects` and call `s.afterLoopRunTaskDeleted(loopID)` |
| `internal/api/loops_test.go` | HTTP, WebSocket, and concurrency tests for all loop endpoints and task-end hooks |
| `cmd/claudio-server/main.go` | Start `go srv.RunLoops(context.Background())` |
| `internal/proxy/loops.go` | `add_loop_task` MCP tool and `Client.AddLoopTask` |
| `internal/proxy/tools.go` | Call `registerLoopTools(s, c)` in `Register` |
| `internal/proxy/loops_test.go` | MCP harness tests for `add_loop_task` |
| `internal/runner/runner.go` | Honor `task.Model` / `task.Effort` in `handleRun`, forcing Claude when `task.Model != ""` |
| `internal/runner/agy.go` | Accept optional `taskEffort` in `launchAgyWithOverrides` when `task.Model == ""` |
| `internal/runner/taskmodel_test.go` | Runner tests verifying task `model`/`effort` priority and never using `agy` when `model` is set |

---

### Task 1: Per-Task `model` and `effort` in Model and Store

**Files:**
- Modify: `internal/model/model.go:340-390`, `internal/model/model.go:680-710`
- Modify: `internal/model/runs_test.go:69-82`
- Modify: `internal/model/contract_test.go:67-95`
- Modify: `internal/store/tasks.go:150-190`, `internal/store/tasks.go:315-375`, `internal/store/tasks.go:1040-1085`
- Test: `internal/store/tasks_test.go`

- [ ] **Step 1: Write failing tests for `Task.Model` / `Task.Effort` contract and persistence**

In `internal/model/contract_test.go`, add a test verifying `model` and `effort` serialize when set and omit when empty:

```go
func TestTaskModelAndEffortJSON(t *testing.T) {
	b, err := json.Marshal(Task{ID: 1, App: "claudio", Model: "sonnet", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["model"] != "sonnet" || m["effort"] != "high" {
		t.Fatalf("got model=%v effort=%v in %s", m["model"], m["effort"], b)
	}
	empty, err := json.Marshal(Task{ID: 2, App: "claudio"})
	if err != nil {
		t.Fatal(err)
	}
	var em map[string]any
	if err := json.Unmarshal(empty, &em); err != nil {
		t.Fatal(err)
	}
	if _, ok := em["model"]; ok {
		t.Fatalf("empty model should be omitted: %s", empty)
	}
	if _, ok := em["effort"]; ok {
		t.Fatalf("empty effort should be omitted: %s", empty)
	}
}
```

In `internal/store/tasks_test.go`, add a test verifying `CreateTask` persists `Model` and `Effort`, validates `Effort`, and that `ClaimTask` does NOT overwrite the task's configured `Model`/`Effort`:

```go
func TestTaskConfiguredModelAndEffortSurviveClaim(t *testing.T) {
	s, _ := newStore(t)
	task, err := s.CreateTask(model.CreateTaskRequest{
		App:    "claudio",
		Title:  "Sonnet task",
		Prompt: "do work",
		Model:  "sonnet",
		Effort: "medium",
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.Model != "sonnet" || task.Effort != "medium" {
		t.Fatalf("got model=%q effort=%q, want sonnet/medium", task.Model, task.Effort)
	}
	if _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimTask(task.ID, model.ClaimRequest{
		RunnerMachine: "pc", TmuxSession: "t1", Agent: model.AgentClaude, Model: "opus", Effort: "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Model != "sonnet" || claimed.Effort != "medium" {
		t.Fatalf("claim overwrote configured model/effort: got %q/%q", claimed.Model, claimed.Effort)
	}
	if claimed.ModelRequested != "opus" {
		t.Fatalf("claim ModelRequested = %q, want opus", claimed.ModelRequested)
	}
	if _, err := s.CreateTask(model.CreateTaskRequest{
		App: "claudio", Prompt: "bad effort", Effort: "extreme",
	}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("bad effort err = %v, want ErrInvalidTask", err)
	}
	if _, err := s.CreateTask(model.CreateTaskRequest{
		App: "claudio", Prompt: "bad model", Model: "Claude Sonnet",
	}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("bad model err = %v, want ErrInvalidTask", err)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/model -run TestTaskModelAndEffortJSON && go test ./internal/store -run TestTaskConfiguredModelAndEffortSurviveClaim`
Expected: FAIL to compile (`unknown field Model in struct literal of type model.Task` / `model.CreateTaskRequest`).

- [ ] **Step 3: Add `Model` and `Effort` to `model.Task` and `model.CreateTaskRequest`, and update `TestTaskHasNoRunFields`**

In `internal/model/model.go`:
1. Add `Model` and `Effort` to `Task` (right before `Agent`):
```go
	// Model and Effort are optional per-task overrides configured when the task is created
	// (for example by a loop run or add_loop_task). A task with Model set always runs on
	// Claude with that model and never on agy. Distinct from ModelRequested, which is what
	// the runner passed at claim time.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
```
2. Add `Model` and `Effort` to `CreateTaskRequest`:
```go
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
```
3. Add a shared model-id validator in `internal/model/model.go`:
```go
var taskModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\[\]-]*$`)

// ValidModelName reports whether m is empty or a valid CLI model identifier/alias
// (such as "sonnet", "claude-sonnet-4-6", or "claude-sonnet-4-6[1m]").
func ValidModelName(m string) bool {
	return m == "" || taskModelPattern.MatchString(m)
}
```
4. Update `TestTaskHasNoRunFields` in `internal/model/runs_test.go`:
```go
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
```

- [ ] **Step 4: Persist and read `task_model` and `task_effort` in `internal/store/tasks.go`**

In `internal/store/tasks.go`:
1. In `addTaskColumns()`, append two new columns to the slice:
```go
		{"task_model", "TEXT NOT NULL DEFAULT ''"},  // model.Task.Model: configured per-task Claude model override
		{"task_effort", "TEXT NOT NULL DEFAULT ''"}, // model.Task.Effort: configured per-task effort override
```
2. In `insertTaskWithStatus(...)`, trim and validate `req.Model` and `req.Effort` right after trimming `req.PlanPath`:
```go
	req.Model = strings.TrimSpace(req.Model)
	req.Effort = strings.TrimSpace(req.Effort)
	if !model.ValidModelName(req.Model) {
		return model.Task{}, fmt.Errorf("%w: invalid model %q", ErrInvalidTask, req.Model)
	}
	if !isValidEffort(req.Effort) {
		return model.Task{}, fmt.Errorf("%w: effort must be empty or one of none, low, medium, high, xhigh, max (got %q)", ErrInvalidTask, req.Effort)
	}
```
And update the `INSERT INTO tasks(...)` statement in `insertTaskWithStatus`:
```go
	res, err := s.db.Exec(`INSERT INTO tasks(app, project_id, kind, plan_path, title, prompt, status, orchestrator_needed, task_model, task_effort, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, req.App, req.ProjectID, req.Kind, req.PlanPath, req.Title, req.Prompt, status, needsOrchestrator, req.Model, req.Effort, now)
```
3. In `queryTasks(...)`, add `t.task_model, t.task_effort` to the `SELECT` list and `&t.Model, &t.Effort` to `rows.Scan(...)`.

- [ ] **Step 5: Run tests to verify they pass**

Run: `go test ./internal/model ./internal/store ./internal/api -run 'TestTask|TestOpenRenames'`
Expected: PASS (including `TestTaskHasNoRunFields`, `TestTaskListsAndDetailsStayFreeOfRunData`, `TestTaskModelAndEffortJSON`, `TestTaskConfiguredModelAndEffortSurviveClaim`, and `TestOpenRenamesProjectToAppInOldDatabase`).

- [ ] **Step 6: Commit**

```bash
git add internal/model/model.go internal/model/runs_test.go internal/model/contract_test.go internal/store/tasks.go internal/store/tasks_test.go
git commit -m "feat: add per-task model and effort overrides to Task and store"
```

---

### Task 2: Runner Honors Task's Own `model` and `effort` (Never `agy` When `model` Is Set)

**Files:**
- Modify: `internal/runner/runner.go:360-385`, `internal/runner/runner.go:555-665`
- Modify: `internal/runner/agy.go:254-315`
- Create: `internal/runner/taskmodel_test.go`

- [ ] **Step 1: Write failing runner tests in `internal/runner/taskmodel_test.go`**

Create `internal/runner/taskmodel_test.go`:

```go
package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestTaskOwnModelWinsOverSettingsAndStaysOffAgy(t *testing.T) {
	for _, tc := range []struct {
		name      string
		agentCmd  string
		pickerOut string
		taskKind  string
	}{
		{"agent mode picker chooses agy", AgentCmdAgent, "agy", model.TaskKindTask},
		{"agy-only runner", AgentCmdAgy, "", model.TaskKindPlan},
		{"clauto mode with plan settings", AgentCmdClauto, "", model.TaskKindPlan},
		{"explainer kind with explicit model", AgentCmdAgent, "agy", model.TaskKindExplainer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			argsFile := filepath.Join(bin, "clauton-args")
			clauton := writeScript(t, filepath.Join(bin, "clauton"),
				"printf '%s\\0' \"$@\" > "+argsFile+"\necho claude-task-9\n")
			agyMarker := filepath.Join(bin, "agy-ran")
			agy := writeScript(t, filepath.Join(bin, "agy"), "touch "+agyMarker+"\n")
			var picker string
			if tc.pickerOut != "" {
				picker = writeScript(t, filepath.Join(bin, "claude-menu"), "echo "+tc.pickerOut+"\n")
			}

			r := &Runner{
				AgentCmd:   tc.agentCmd,
				ClautonBin: clauton,
				AgyBin:     agy,
				PickerBin:  picker,
				TmuxBin:    fakeAgyTmux(t, bin, "none"),
				TaskModels: TaskModels{Plan: "opus", PlanEffort: "high", Execute: "opus", ExecuteEffort: "max"},
			}
			r.init()

			got, err := r.launchTaskWithOverrides(context.Background(), t.TempDir(), "claudio/task-9", 9, tc.taskKind, "sonnet", "low", "do it")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(agyMarker); err == nil {
				t.Fatalf("agy was invoked for a task with explicit model")
			}
			if got.Agent != model.AgentClaude || got.Model != "sonnet" || got.Effort != "low" {
				t.Fatalf("launched = %+v, want claude/sonnet/low", got)
			}
			args := strings.Split(strings.TrimSuffix(string(mustReadFile(t, argsFile)), "\x00"), "\x00")
			if !hasFlagPair(args, "--model", "sonnet") || !hasFlagPair(args, "--effort", "low") {
				t.Fatalf("clauton args = %q, want --model sonnet --effort low", args)
			}
		})
	}
}

func TestTaskOwnModelWithoutEffortFallsBackToKindEffort(t *testing.T) {
	bin := t.TempDir()
	clauton := writeScript(t, filepath.Join(bin, "clauton"), "echo claude-task-10\n")
	r := &Runner{
		AgentCmd:   AgentCmdAgy,
		ClautonBin: clauton,
		TmuxBin:    fakeAgyTmux(t, bin, "none"),
		TaskModels: TaskModels{Plan: "opus", PlanEffort: "high"},
	}
	r.init()
	got, err := r.launchTaskWithOverrides(context.Background(), t.TempDir(), "claudio/task-10", 10, model.TaskKindPlan, "sonnet", "", "plan it")
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent != model.AgentClaude || got.Model != "sonnet" || got.Effort != "high" {
		t.Fatalf("launched = %+v, want claude/sonnet/high", got)
	}
}

func TestTaskOwnEffortWithoutModelStillAllowsAgy(t *testing.T) {
	bin := t.TempDir()
	wt := filepath.Join(t.TempDir(), "task-11")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	agy := writeScript(t, filepath.Join(bin, "agy"), "exit 0\n")
	r := &Runner{
		AgentCmd:      AgentCmdAgy,
		AgyBin:        agy,
		AgyTaskModel:  "gemini-4-neon-low",
		AgyTaskModels: AgyTaskModels{PlanModel: "gemini-4-neon", PlanEffort: "low"},
		TmuxBin:       fakeAgyTmux(t, bin, "none"),
	}
	r.init()
	got, err := r.launchTaskWithOverrides(context.Background(), wt, "claudio/task-11", 11, model.TaskKindPlan, "", "xhigh", "plan it")
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent != model.AgentAgy || got.Model != "gemini-4-neon" || got.Effort != "xhigh" {
		t.Fatalf("launched = %+v, want agy/gemini-4-neon/xhigh", got)
	}
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func hasFlagPair(args []string, flag, val string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == val {
			return true
		}
	}
	return false
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/runner -run 'TestTaskOwn'`
Expected: FAIL to compile (`r.launchTaskWithOverrides undefined`).

- [ ] **Step 3: Implement `launchTaskWithOverrides` in `internal/runner/runner.go` and `internal/runner/agy.go`**

In `internal/runner/runner.go`:
1. In `handleRun`, change the launch call from:
```go
	l, err := r.launchTaskInfo(ctx, wtPath, branch, task.ID, modelKind(task), prompt)
```
to:
```go
	l, err := r.launchTaskWithOverrides(ctx, wtPath, branch, task.ID, modelKind(task), task.Model, task.Effort, prompt)
```
2. Keep `launchTaskInfo` calling `launchTaskWithOverrides` with empty overrides so all existing tests stay valid, and add `launchTaskWithOverrides`:
```go
func (r *Runner) launchTaskInfo(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string) (launched, error) {
	return r.launchTaskWithOverrides(ctx, worktreePath, branch, taskID, taskKind, "", "", prompt)
}

// launchTaskWithOverrides launches a task with optional per-task model and effort overrides.
// When taskModel is set, the task always runs on Claude with taskModel (never agy), even
// when AgentCmd is agy, the picker selects agy, or taskKind is explainer.
func (r *Runner) launchTaskWithOverrides(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, taskModel, taskEffort, prompt string) (launched, error) {
	var overrides model.ModelSettings
	if r.Client != nil {
		s, err := r.Client.ModelSettings(ctx)
		if err != nil {
			log.Printf("task #%d: fetch model settings failed (falling back to runner flags): %v", taskID, err)
		} else {
			overrides = s
		}
	}
	taskModel = strings.TrimSpace(taskModel)
	taskEffort = strings.TrimSpace(taskEffort)
	if taskModel != "" {
		log.Printf("task #%d: launching on %s (task model %q)", taskID, AgentCmdClauto, taskModel)
		return r.launchClautonWithOverrides(ctx, worktreePath, taskID, taskKind, taskModel, taskEffort, prompt, overrides)
	}
	if taskKind == model.TaskKindExplainer {
		return r.launchExplainer(ctx, worktreePath, branch, taskID, prompt, overrides)
	}
	agent := r.pickAgent(ctx)
	log.Printf("task #%d: launching on %s", taskID, agent)
	if agent == AgentCmdAgy {
		return r.launchAgyWithOverrides(ctx, worktreePath, branch, taskID, taskKind, taskEffort, prompt, overrides)
	}
	return r.launchClautonWithOverrides(ctx, worktreePath, taskID, taskKind, "", taskEffort, prompt, overrides)
}
```
3. Update `launchClautonWithSettings` to delegate to `launchClautonWithOverrides`:
```go
func (r *Runner) launchClautonWithSettings(ctx context.Context, worktreePath string, taskID int64, taskKind, prompt string, overrides model.ModelSettings) (launched, error) {
	return r.launchClautonWithOverrides(ctx, worktreePath, taskID, taskKind, "", "", prompt, overrides)
}

func (r *Runner) launchClautonWithOverrides(ctx context.Context, worktreePath string, taskID int64, taskKind, taskModel, taskEffort, prompt string, overrides model.ModelSettings) (launched, error) {
	arg, err := launchPrompt(ctx, worktreePath, taskID, prompt)
	if err != nil {
		return launched{}, err
	}
	args := []string{
		"--unattended", "--detached",
		"-e", fmt.Sprintf("CLAUDIO_TASK_ID=%d", taskID),
		"--disallowedTools", "AskUserQuestion",
		"--settings", stopHookSettings(),
	}
	effective := mergeTaskModels(r.TaskModels, overrides)
	mdl, effort := claudeConfigForKind(taskKind, effective)
	flagModel, _ := claudeConfigForKind(taskKind, r.TaskModels)
	if taskModel != "" {
		mdl = taskModel
	}
	if taskEffort != "" {
		effort = taskEffort
	}
	mdl = r.vetModel(ctx, model.AgentClaude, taskID, mdl, flagModel)
	stdout, stderr, err := r.runClauton(ctx, worktreePath, args, mdl, effort, arg)
	if err != nil && mdl != "" && IsModelRejection(stderr+stdout) {
		fallback := ""
		if flagModel != mdl {
			fallback = flagModel
		}
		msg := fmt.Sprintf("Claude Code rejected model %q: %s. Task #%d launched with %s instead; pick another model in Settings.",
			mdl, firstRejectionLine(stderr+stdout), taskID, cmp.Or(fallback, "Claude's default model"))
		log.Printf("task #%d: %s", taskID, msg)
		r.recordModelWarning(ctx, model.ModelWarning{Agent: model.AgentClaude, Model: mdl, Fallback: fallback, TaskID: taskID, Message: msg})
		mdl = fallback
		stdout, stderr, err = r.runClauton(ctx, worktreePath, args, mdl, effort, arg)
	}
	if err != nil {
		return launched{}, fmt.Errorf("clauton failed: %v (stderr: %s)", err, strings.TrimSpace(stderr))
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	session := strings.TrimSpace(lines[len(lines)-1])
	if session == "" {
		return launched{}, fmt.Errorf("clauton did not print a tmux session name")
	}
	return launched{Session: session, Agent: model.AgentClaude, Model: mdl, Effort: effort}, nil
}
```
4. In `internal/runner/agy.go`, wrap `launchAgyWithSettings` around `launchAgyWithOverrides`:
```go
func (r *Runner) launchAgyWithSettings(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string, overrides model.ModelSettings) (launched, error) {
	return r.launchAgyWithOverrides(ctx, worktreePath, branch, taskID, taskKind, "", prompt, overrides)
}

func (r *Runner) launchAgyWithOverrides(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, taskEffort, prompt string, overrides model.ModelSettings) (launched, error) {
	bin, err := exec.LookPath(r.AgyBin)
	if err != nil {
		return launched{}, fmt.Errorf("agy not found (%s): %w", r.AgyBin, err)
	}
	arg, err := launchPrompt(ctx, worktreePath, taskID, prompt+agyTaskInstructions(taskID))
	if err != nil {
		return launched{}, err
	}
	absWT, err := filepath.Abs(worktreePath)
	if err != nil {
		return launched{}, err
	}
	trust, err := json.Marshal(map[string][]string{"trustedWorkspaces": {absWT}})
	if err != nil {
		return launched{}, err
	}

	base := agySessionBase(absWT, branch)
	session := base
	for n := 1; r.tmuxHasSession(ctx, session); n++ {
		session = fmt.Sprintf("%s-%d", base, n)
	}

	args := []string{
		"new-session", "-d", "-s", session, "-c", absWT,
		"zsh", "-c", agyKeepPane, "_agy_launch",
		"env", fmt.Sprintf("CLAUDIO_TASK_ID=%d", taskID),
		bin, "--no-server", "--dangerously-skip-permissions",
		"--settings", string(trust),
	}
	fallback, effective := mergeAgyConfig(r.AgyTaskModel, r.AgyTaskModels, overrides)
	mdl, effort := agyConfigForKind(taskKind, fallback, effective)
	if taskEffort != "" {
		effort = taskEffort
	}
	flagModel, _ := agyConfigForKind(taskKind, r.AgyTaskModel, r.AgyTaskModels)
	mdl = r.vetModel(ctx, model.AgentAgy, taskID, mdl, flagModel)
	if mdl != "" {
		args = append(args, "--model", mdl)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	args = append(args, "-i", arg)
	cmd := exec.CommandContext(ctx, r.TmuxBin, args...)
	cmd.Dir = absWT
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return launched{}, fmt.Errorf("start agy in tmux: %v (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	return launched{Session: session, Agent: model.AgentAgy, Model: mdl, Effort: effort}, nil
}
```

- [ ] **Step 4: Run runner tests to verify they pass**

Run: `go test ./internal/runner -v -run 'TestTaskOwn|TestLaunchTaskInfo'`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/runner/runner.go internal/runner/agy.go internal/runner/taskmodel_test.go
git commit -m "feat(runner): honor task model and effort, keeping tasks with model off agy"
```

---

### Task 3: Loop Domain Types, Schedule Math, Slugification, and Variable Rendering

**Files:**
- Modify: `internal/model/model.go:75-105`, `internal/model/model.go:395-425`, `internal/model/model.go:630-650`
- Create: `internal/model/loops.go`
- Create: `internal/model/loops_test.go`

- [ ] **Step 1: Write failing tests in `internal/model/loops_test.go`**

Create `internal/model/loops_test.go`:

```go
package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Sentry investigations": "sentry-investigations",
		"App updates":           "app-updates",
		"  My---Loop!! 2027  ":  "my-loop-2027",
		"!!!":                   "",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoopPlaceholdersAndRender(t *testing.T) {
	prompt := "Investigate {{issue_id}} in {{repo}} (again {{issue_id}})."
	got := LoopPlaceholders(prompt)
	if len(got) != 2 || got[0] != "issue_id" || got[1] != "repo" {
		t.Fatalf("placeholders = %v, want [issue_id repo]", got)
	}
	if empty := LoopPlaceholders("no vars here"); empty == nil || len(empty) != 0 {
		t.Fatalf("empty placeholders = %#v, want non-nil []string{}", empty)
	}

	// Single-pass rendering: a variable value containing {{repo}} is NOT re-expanded.
	rendered := RenderLoopPrompt(prompt, map[string]string{
		"issue_id": "{{repo}}",
		"repo":     "daisolar-chat",
	})
	want := "Investigate {{repo}} in daisolar-chat (again {{repo}})."
	if rendered != want {
		t.Fatalf("rendered = %q, want %q", rendered, want)
	}
}

func TestValidateLoopVars(t *testing.T) {
	prompt := "Investigate {{issue_id}}"
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": "7922990008"}); err != nil {
		t.Fatalf("valid vars rejected: %v", err)
	}
	if err := ValidateLoopVars(prompt, map[string]string{}); err == nil {
		t.Fatal("missing variable should fail")
	}
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": "   "}); err == nil {
		t.Fatal("blank variable should fail")
	}
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": "line1\nline2"}); err == nil {
		t.Fatal("multiline variable should fail")
	}
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": strings.Repeat("a", MaxLoopVarLength+1)}); err == nil {
		t.Fatal(">200 char variable should fail")
	}
	if err := ValidateLoopVars(prompt, map[string]string{"issue_id": strings.Repeat("é", MaxLoopVarLength)}); err != nil {
		t.Fatalf("200-rune variable should pass: %v", err)
	}
}

func TestNextScheduleTime(t *testing.T) {
	loc := time.FixedZone("CST", -6*3600)
	date := func(y int, m time.Month, d, h, min, sec int) time.Time {
		return time.Date(y, m, d, h, min, sec, 0, loc)
	}

	cases := []struct {
		name  string
		sched LoopSchedule
		after time.Time
		want  time.Time
	}{
		{
			name:  "daily before time today",
			sched: LoopSchedule{Kind: ScheduleDaily, Hour: 9, Minute: 0},
			after: date(2027, 1, 1, 8, 59, 59),
			want:  date(2027, 1, 1, 9, 0, 0),
		},
		{
			name:  "daily at exact time moves to tomorrow",
			sched: LoopSchedule{Kind: ScheduleDaily, Hour: 9, Minute: 0},
			after: date(2027, 1, 1, 9, 0, 0),
			want:  date(2027, 1, 2, 9, 0, 0),
		},
		{
			name:  "weekly picks next chosen weekday",
			sched: LoopSchedule{Kind: ScheduleWeekly, Hour: 10, Minute: 30, Weekdays: []int{int(time.Monday), int(time.Thursday)}},
			after: date(2027, 1, 1, 12, 0, 0), // Friday Jan 1, 2027
			want:  date(2027, 1, 4, 10, 30, 0), // Monday Jan 4, 2027
		},
		{
			name:  "monthly day 31 clamps to Feb 28 in non-leap year",
			sched: LoopSchedule{Kind: ScheduleMonthly, Hour: 9, Minute: 0, Day: 31},
			after: date(2027, 1, 31, 9, 0, 0),
			want:  date(2027, 2, 28, 9, 0, 0),
		},
		{
			name:  "monthly day 31 clamps to Feb 29 in leap year",
			sched: LoopSchedule{Kind: ScheduleMonthly, Hour: 9, Minute: 0, Day: 31},
			after: date(2028, 1, 31, 9, 0, 0),
			want:  date(2028, 2, 29, 9, 0, 0),
		},
		{
			name:  "monthly day 31 returns to Mar 31 after Feb 28",
			sched: LoopSchedule{Kind: ScheduleMonthly, Hour: 9, Minute: 0, Day: 31},
			after: date(2027, 2, 28, 9, 0, 0),
			want:  date(2027, 3, 31, 9, 0, 0),
		},
		{
			name:  "monthly day 31 clamps to Apr 30",
			sched: LoopSchedule{Kind: ScheduleMonthly, Hour: 9, Minute: 0, Day: 31},
			after: date(2027, 3, 31, 9, 0, 0),
			want:  date(2027, 4, 30, 9, 0, 0),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NextScheduleTime(tc.sched, tc.after)
			if !got.Equal(tc.want) {
				t.Fatalf("NextScheduleTime = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestLoopEventAndDetailJSONContract(t *testing.T) {
	ev := Event{Type: "loop.updated", Loop: &Loop{ID: 1, Slug: "sentry", Name: "Sentry", Trigger: LoopTriggerEvent}}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	lp := m["loop"].(map[string]any)
	if _, ok := lp["placeholders"].([]any); !ok {
		t.Fatalf("placeholders must marshal as JSON array: %s", b)
	}
	detailBytes, err := json.Marshal(LoopDetail{Loop: Loop{ID: 1, Slug: "sentry"}})
	if err != nil {
		t.Fatal(err)
	}
	var dm map[string]any
	if err := json.Unmarshal(detailBytes, &dm); err != nil {
		t.Fatal(err)
	}
	if _, ok := dm["runs"].([]any); !ok {
		t.Fatalf("runs must marshal as JSON array: %s", detailBytes)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/model -run 'TestSlugify|TestLoop|TestValidateLoopVars|TestNextScheduleTime'`
Expected: FAIL to compile (`undefined: Slugify`, `undefined: LoopSchedule`, etc.).

- [ ] **Step 3: Create `internal/model/loops.go` and add fields to `internal/model/model.go`**

In `internal/model/model.go`:
1. On `Event`:
```go
	// Loop is set on loop.updated and loop.deleted.
	Loop *Loop `json:"loop,omitempty"`
```
2. On `Task`:
```go
	// LoopID and LoopSlug are read-only, set when this task IS a loop run's own task.
	LoopID   *int64 `json:"loop_id,omitempty"`
	LoopSlug string `json:"loop_slug,omitempty"`
```
3. On `Project`:
```go
	// LoopID is read-only, set when this project is a loop run's own project (excluded from Cards).
	LoopID *int64 `json:"loop_id,omitempty"`
```

Create `internal/model/loops.go`:

```go
package model

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	LoopTriggerSchedule = "schedule"
	LoopTriggerEvent    = "event"

	ScheduleDaily   = "daily"
	ScheduleWeekly  = "weekly"
	ScheduleMonthly = "monthly"

	LoopCauseSchedule = "schedule"
	LoopCauseEvent    = "event"
	LoopCauseManual   = "manual"

	LoopRunWaiting = "waiting"
	LoopRunStarted = "started"
	LoopRunSkipped = "skipped"
	LoopRunMissed  = "missed"

	LoopSkipStillOpen = "still_open"
	LoopSkipPaused    = "paused"
	LoopSkipCovered   = "covered"

	LoopEventResultStarted   = "started"
	LoopEventResultWaiting   = "waiting"
	LoopEventResultSkipped   = "skipped"
	LoopEventResultDuplicate = "duplicate"

	AddLoopTaskCreated      = "created"
	AddLoopTaskUpdated      = "updated"
	AddLoopTaskExists       = "exists"
	AddLoopTaskAlreadyTried = "already_tried"

	LoopTaskOutcomeCreated      = "created"
	LoopTaskOutcomeAlreadyTried = "already_tried"

	// MaxLoopVarLength caps each event/manual variable value (runes) because it goes into a prompt.
	MaxLoopVarLength = 200

	// LoopGraceWindow is how late a scheduled run may fire and still count as on time.
	LoopGraceWindow = 10 * time.Minute

	// LoopEventBlockWindow is how long an open event-loop run blocks newer events.
	LoopEventBlockWindow = 24 * time.Hour
)

// LoopSchedule configures when a schedule-triggered loop fires, in the server's local timezone.
type LoopSchedule struct {
	Kind     string `json:"kind"`               // "daily", "weekly", "monthly"
	Hour     int    `json:"hour"`               // 0..23
	Minute   int    `json:"minute"`             // 0..59
	Weekdays []int  `json:"weekdays,omitempty"` // 0=Sunday..6=Saturday; weekly only
	Day      int    `json:"day,omitempty"`      // 1..31; monthly only (clamped to month's last day)
}

// LoopRunBrief summarizes one run on Loop (last_run / open_run) for list and detail headers.
type LoopRunBrief struct {
	ID         int64     `json:"id"`
	Status     string    `json:"status"`                // waiting, started, skipped, missed
	Reason     string    `json:"reason,omitempty"`      // still_open, paused, covered
	TaskID     *int64    `json:"task_id,omitempty"`
	TaskStatus string    `json:"task_status,omitempty"` // live task status
	CreatedAt  time.Time `json:"created_at"`
}

// Loop is a saved trigger plus action prompt.
type Loop struct {
	ID           int64         `json:"id"`
	Slug         string        `json:"slug"`
	Name         string        `json:"name"`
	Enabled      bool          `json:"enabled"`
	Trigger      string        `json:"trigger"`
	Schedule     *LoopSchedule `json:"schedule,omitempty"`
	App          string        `json:"app"`
	Prompt       string        `json:"prompt"`
	Placeholders []string      `json:"placeholders"`
	Model        string        `json:"model,omitempty"`
	TaskModel    string        `json:"task_model,omitempty"`
	NextRunAt    *time.Time    `json:"next_run_at,omitempty"`
	LastRun      *LoopRunBrief `json:"last_run,omitempty"`
	OpenRun      *LoopRunBrief `json:"open_run,omitempty"`
	CreatedAt    time.Time     `json:"created_at"`
	UpdatedAt    time.Time     `json:"updated_at"`
	DeletedAt    *time.Time    `json:"deleted_at,omitempty"`
}

func (l Loop) MarshalJSON() ([]byte, error) {
	type wire Loop
	if l.Placeholders == nil {
		l.Placeholders = []string{}
	}
	return json.Marshal(wire(l))
}

// LoopRunTask is a task created by a loop run via add_loop_task, with live task statuses.
type LoopRunTask struct {
	ID           int64     `json:"id"`
	TaskID       int64     `json:"task_id"`
	DeployTaskID *int64    `json:"deploy_task_id,omitempty"`
	App          string    `json:"app"`
	Title        string    `json:"title"`
	Subject      string    `json:"subject"`
	Fingerprint  string    `json:"fingerprint"`
	TaskStatus   string    `json:"task_status"`
	DeployStatus string    `json:"deploy_status,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// LoopSkippedTask is an add_loop_task call that returned already_tried, kept so the user can
// trigger "Create anyway" from the run's row.
type LoopSkippedTask struct {
	ID             int64     `json:"id"`
	App            string    `json:"app"`
	Title          string    `json:"title"`
	Subject        string    `json:"subject"`
	Fingerprint    string    `json:"fingerprint"`
	PriorTaskID    *int64    `json:"prior_task_id,omitempty"`
	NeedsApproval  bool      `json:"needs_approval"`
	ApprovalReason string    `json:"approval_reason,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// LoopRun is one firing record of a loop (including waiting, skipped, and missed runs).
type LoopRun struct {
	ID          int64             `json:"id"`
	LoopID      int64             `json:"loop_id"`
	Cause       string            `json:"cause"`
	ScheduledAt *time.Time        `json:"scheduled_at,omitempty"`
	EventKey    string            `json:"event_key,omitempty"`
	Subject     string            `json:"subject,omitempty"`
	Vars        map[string]string `json:"vars,omitempty"`
	OccurredAt  *time.Time        `json:"occurred_at,omitempty"`
	Status      string            `json:"status"`
	Reason      string            `json:"reason,omitempty"`
	TaskID      *int64            `json:"task_id,omitempty"`
	TaskStatus  string            `json:"task_status,omitempty"`
	TaskSummary string            `json:"task_summary,omitempty"`
	TaskError   string            `json:"task_error,omitempty"`
	Tasks       []LoopRunTask     `json:"tasks"`
	Skipped     []LoopSkippedTask `json:"skipped_tasks,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	StartedAt   *time.Time        `json:"started_at,omitempty"`
}

func (r LoopRun) MarshalJSON() ([]byte, error) {
	type wire LoopRun
	if r.Tasks == nil {
		r.Tasks = []LoopRunTask{}
	}
	return json.Marshal(wire(r))
}

// LoopDetail is the response of GET /api/loops/{slug}.
type LoopDetail struct {
	Loop
	Runs []LoopRun `json:"runs"`
}

func (d LoopDetail) MarshalJSON() ([]byte, error) {
	type wire struct {
		Loop
		Runs []LoopRun `json:"runs"`
	}
	if d.Loop.Placeholders == nil {
		d.Loop.Placeholders = []string{}
	}
	runs := d.Runs
	if runs == nil {
		runs = []LoopRun{}
	}
	return json.Marshal(wire{Loop: d.Loop, Runs: runs})
}

// CreateLoopRequest is the body of POST /api/loops.
type CreateLoopRequest struct {
	Name      string        `json:"name"`
	Slug      string        `json:"slug,omitempty"`
	Enabled   *bool         `json:"enabled,omitempty"`
	Trigger   string        `json:"trigger"`
	Schedule  *LoopSchedule `json:"schedule,omitempty"`
	App       string        `json:"app"`
	Prompt    string        `json:"prompt"`
	Model     string        `json:"model,omitempty"`
	TaskModel string        `json:"task_model,omitempty"`
}

// UpdateLoopRequest is the body of PATCH /api/loops/{slug}. Slug is immutable.
type UpdateLoopRequest struct {
	Name      *string       `json:"name,omitempty"`
	Enabled   *bool         `json:"enabled,omitempty"`
	Trigger   *string       `json:"trigger,omitempty"`
	Schedule  *LoopSchedule `json:"schedule,omitempty"`
	App       *string       `json:"app,omitempty"`
	Prompt    *string       `json:"prompt,omitempty"`
	Model     *string       `json:"model,omitempty"`
	TaskModel *string       `json:"task_model,omitempty"`
}

// RunLoopRequest is the optional body of POST /api/loops/{slug}/run.
type RunLoopRequest struct {
	Vars    map[string]string `json:"vars,omitempty"`
	Subject string            `json:"subject,omitempty"`
}

// RunLoopResponse is the 200 body of POST /api/loops/{slug}/run.
type RunLoopResponse struct {
	Run  LoopRun `json:"run"`
	Task Task    `json:"task"`
}

// LoopOpenConflict is the 409 body of POST /api/loops/{slug}/run when a run is already open.
type LoopOpenConflict struct {
	Error      string `json:"error"`
	OpenRunID  int64  `json:"open_run_id"`
	OpenTaskID *int64 `json:"open_task_id,omitempty"`
}

// LoopEventRequest is the body of POST /api/loops/{slug}/events.
type LoopEventRequest struct {
	Key        string            `json:"key"`
	Subject    string            `json:"subject,omitempty"`
	OccurredAt *time.Time        `json:"occurred_at,omitempty"`
	Vars       map[string]string `json:"vars,omitempty"`
}

// LoopEventResponse is the 200 body of POST /api/loops/{slug}/events.
type LoopEventResponse struct {
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
	RunID  int64  `json:"run_id"`
	TaskID *int64 `json:"task_id,omitempty"`
}

// AddLoopTaskRequest is the body of POST /api/loops/tasks (behind add_loop_task).
type AddLoopTaskRequest struct {
	CallerTaskID   int64  `json:"caller_task_id"`
	App            string `json:"app"`
	Title          string `json:"title"`
	Prompt         string `json:"prompt"`
	DeployPrompt   string `json:"deploy_prompt,omitempty"`
	Subject        string `json:"subject"`
	Fingerprint    string `json:"fingerprint"`
	NeedsApproval  bool   `json:"needs_approval,omitempty"`
	ApprovalReason string `json:"approval_reason,omitempty"`
}

// AddLoopTaskResponse is the 200 body of POST /api/loops/tasks and create-anyway.
type AddLoopTaskResponse struct {
	Result       string `json:"result"`
	TaskID       *int64 `json:"task_id,omitempty"`
	DeployTaskID *int64 `json:"deploy_task_id,omitempty"`
	ProjectID    *int64 `json:"project_id,omitempty"`
	Message      string `json:"message,omitempty"`
}

var (
	loopSlugPattern        = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	loopNonSlugChars       = regexp.MustCompile(`[^a-z0-9]+`)
	loopPlaceholderPattern = regexp.MustCompile(`\{\{([a-zA-Z_][a-zA-Z0-9_]*)\}\}`)
)

// Slugify turns a loop name into a lowercase hyphen-separated slug.
func Slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = loopNonSlugChars.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// ValidLoopSlug reports whether s is a valid explicit slug (and not the reserved "tasks" path).
func ValidLoopSlug(s string) bool {
	return s != "tasks" && loopSlugPattern.MatchString(s)
}

// LoopPlaceholders returns the unique {{name}} placeholder names in prompt, in order of first appearance.
func LoopPlaceholders(prompt string) []string {
	matches := loopPlaceholderPattern.FindAllStringSubmatch(prompt, -1)
	out := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, m := range matches {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

// ValidateLoopVarValues checks that every provided variable value is single-line and at most
// MaxLoopVarLength runes.
func ValidateLoopVarValues(vars map[string]string) error {
	for k, v := range vars {
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("variable %q must be single-line", k)
		}
		if utf8.RuneCountInString(v) > MaxLoopVarLength {
			return fmt.Errorf("variable %q exceeds %d characters", k, MaxLoopVarLength)
		}
	}
	return nil
}

// ValidateLoopVars validates var values and checks that every {{name}} placeholder in prompt
// has a non-blank value in vars.
func ValidateLoopVars(prompt string, vars map[string]string) error {
	if err := ValidateLoopVarValues(vars); err != nil {
		return err
	}
	for _, name := range LoopPlaceholders(prompt) {
		v, ok := vars[name]
		if !ok || strings.TrimSpace(v) == "" {
			return fmt.Errorf("missing variable %q", name)
		}
	}
	return nil
}

// RenderLoopPrompt replaces every {{name}} placeholder in prompt in a single pass.
func RenderLoopPrompt(prompt string, vars map[string]string) string {
	return loopPlaceholderPattern.ReplaceAllStringFunc(prompt, func(match string) string {
		name := match[2 : len(match)-2]
		if v, ok := vars[name]; ok {
			return v
		}
		return match
	})
}

// NormalizeSchedule validates and normalizes sched (sorting and deduplicating weekly weekdays).
func NormalizeSchedule(sched LoopSchedule) (LoopSchedule, error) {
	if sched.Hour < 0 || sched.Hour > 23 {
		return LoopSchedule{}, fmt.Errorf("schedule hour must be 0..23, got %d", sched.Hour)
	}
	if sched.Minute < 0 || sched.Minute > 59 {
		return LoopSchedule{}, fmt.Errorf("schedule minute must be 0..59, got %d", sched.Minute)
	}
	switch sched.Kind {
	case ScheduleDaily:
		if len(sched.Weekdays) > 0 || sched.Day != 0 {
			return LoopSchedule{}, fmt.Errorf("daily schedule must not set weekdays or day")
		}
		return LoopSchedule{Kind: ScheduleDaily, Hour: sched.Hour, Minute: sched.Minute}, nil
	case ScheduleWeekly:
		if len(sched.Weekdays) == 0 || sched.Day != 0 {
			return LoopSchedule{}, fmt.Errorf("weekly schedule requires weekdays (0..6) and no day")
		}
		days := make([]int, 0, len(sched.Weekdays))
		for _, d := range sched.Weekdays {
			if d < 0 || d > 6 {
				return LoopSchedule{}, fmt.Errorf("weekday must be 0..6, got %d", d)
			}
			if !slices.Contains(days, d) {
				days = append(days, d)
			}
		}
		slices.Sort(days)
		return LoopSchedule{Kind: ScheduleWeekly, Hour: sched.Hour, Minute: sched.Minute, Weekdays: days}, nil
	case ScheduleMonthly:
		if sched.Day < 1 || sched.Day > 31 || len(sched.Weekdays) > 0 {
			return LoopSchedule{}, fmt.Errorf("monthly schedule requires day 1..31 and no weekdays")
		}
		return LoopSchedule{Kind: ScheduleMonthly, Hour: sched.Hour, Minute: sched.Minute, Day: sched.Day}, nil
	default:
		return LoopSchedule{}, fmt.Errorf("schedule kind must be daily, weekly or monthly, got %q", sched.Kind)
	}
}

// NextScheduleTime returns the earliest scheduled firing strictly after `after`, in after.Location().
func NextScheduleTime(sched LoopSchedule, after time.Time) time.Time {
	loc := after.Location()
	y, m, d := after.Date()
	switch sched.Kind {
	case ScheduleDaily:
		cand := time.Date(y, m, d, sched.Hour, sched.Minute, 0, 0, loc)
		if cand.After(after) {
			return cand
		}
		return time.Date(y, m, d+1, sched.Hour, sched.Minute, 0, 0, loc)
	case ScheduleWeekly:
		for offset := 0; offset <= 7; offset++ {
			cand := time.Date(y, m, d+offset, sched.Hour, sched.Minute, 0, 0, loc)
			if slices.Contains(sched.Weekdays, int(cand.Weekday())) && cand.After(after) {
				return cand
			}
		}
	case ScheduleMonthly:
		for offset := 0; offset <= 2; offset++ {
			first := time.Date(y, m+time.Month(offset), 1, 0, 0, 0, 0, loc)
			lastDay := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, loc).Day()
			day := min(sched.Day, lastDay)
			cand := time.Date(first.Year(), first.Month(), day, sched.Hour, sched.Minute, 0, 0, loc)
			if cand.After(after) {
				return cand
			}
		}
	}
	return time.Time{}
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/model -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/model/model.go internal/model/loops.go internal/model/loops_test.go
git commit -m "feat(model): add loop types, JSON contracts, validation, and schedule math"
```

---

### Task 4: SQLite Schema (`loops`, `loop_runs`, `loop_tasks`), CRUD, Soft Delete, and Read-Only Task/Project Links

**Files:**
- Create: `internal/store/loops.go`
- Create: `internal/store/loops_test.go`
- Modify: `internal/store/store.go:130-165`
- Modify: `internal/store/tasks.go:830-875`, `internal/store/tasks.go:1040-1090`
- Modify: `internal/store/projects.go:250-290`

- [ ] **Step 1: Write failing store tests in `internal/store/loops_test.go`**

Create `internal/store/loops_test.go`:

```go
package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/model"
)

func boolPtr(b bool) *bool { return &b }
func strPtr(s string) *string { return &s }

func TestLoopCRUDSoftDeleteAndSlugReuse(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)

	created, err := s.CreateLoop(model.CreateLoopRequest{
		Name:      "App updates",
		Trigger:   model.LoopTriggerSchedule,
		Schedule:  &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:       "server",
		Prompt:    "Check apps",
		Model:     "sonnet",
		TaskModel: "sonnet",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Slug != "app-updates" || !created.Enabled || created.NextRunAt == nil {
		t.Fatalf("unexpected created loop: %+v", created)
	}
	wantNext := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	if !created.NextRunAt.Equal(wantNext) {
		t.Fatalf("next_run_at = %s, want %s", created.NextRunAt, wantNext)
	}

	// Editing changes fields, keeps slug, and pausing clears next_run_at.
	updated, err := s.UpdateLoop(created.Slug, model.UpdateLoopRequest{
		Name:    strPtr("Daily App Updates"),
		Enabled: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Slug != "app-updates" || updated.Name != "Daily App Updates" || updated.Enabled || updated.NextRunAt != nil {
		t.Fatalf("unexpected updated loop: %+v", updated)
	}

	// Re-enabling recomputes next_run_at from now.
	*now = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	updated, err = s.UpdateLoop(created.Slug, model.UpdateLoopRequest{Enabled: boolPtr(true)})
	if err != nil {
		t.Fatal(err)
	}
	wantTomorrow := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	if updated.NextRunAt == nil || !updated.NextRunAt.Equal(wantTomorrow) {
		t.Fatalf("re-enabled next_run_at = %v, want %s", updated.NextRunAt, wantTomorrow)
	}

	// Soft delete hides loop from ListLoops and GetLoop, keeps DB row, and frees the slug.
	deleted, err := s.DeleteLoop(created.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if deleted.DeletedAt == nil {
		t.Fatalf("expected deleted_at to be set: %+v", deleted)
	}
	if _, err := s.GetLoop(created.Slug); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetLoop after delete = %v, want ErrNotFound", err)
	}
	list, err := s.ListLoops()
	if err != nil || len(list) != 0 {
		t.Fatalf("ListLoops after delete = %+v, %v", list, err)
	}

	// Reusing the same name/slug creates a new row with a new id.
	recreated, err := s.CreateLoop(model.CreateLoopRequest{
		Name:     "App updates",
		Trigger:  model.LoopTriggerEvent,
		App:      "server",
		Prompt:   "Check {{app}}",
	})
	if err != nil {
		t.Fatalf("recreate with freed slug failed: %v", err)
	}
	if recreated.ID == created.ID || recreated.Slug != "app-updates" {
		t.Fatalf("recreated = %+v, old id = %d", recreated, created.ID)
	}
	if len(recreated.Placeholders) != 1 || recreated.Placeholders[0] != "app" {
		t.Fatalf("placeholders = %v, want [app]", recreated.Placeholders)
	}

	// Explicit duplicate slug among active loops returns ErrSlugExists.
	if _, err := s.CreateLoop(model.CreateLoopRequest{
		Name:    "Other",
		Slug:    "app-updates",
		Trigger: model.LoopTriggerEvent,
		App:     "server",
		Prompt:  "hi",
	}); !errors.Is(err, ErrSlugExists) {
		t.Fatalf("duplicate explicit slug err = %v, want ErrSlugExists", err)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/store -run TestLoopCRUDSoftDeleteAndSlugReuse`
Expected: FAIL to compile (`s.CreateLoop undefined`).

- [ ] **Step 3: Create `internal/store/loops.go` with schema, migration, CRUD, and soft delete**

Create `internal/store/loops.go`:

```go
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"claudio/internal/apppicker"
	"claudio/internal/model"
)

var (
	ErrInvalidLoop    = errors.New("invalid loop")
	ErrSlugExists     = errors.New("loop slug already in use")
	ErrLoopOpen       = errors.New("loop already has an open run")
	ErrNotLoopRunTask = errors.New("only a running loop run task may call add_loop_task")
)

// LoopOpenError is returned when RunLoopNow is called while a run is already open.
type LoopOpenError struct {
	OpenRunID  int64
	OpenTaskID *int64
}

func (e *LoopOpenError) Error() string { return ErrLoopOpen.Error() }
func (e *LoopOpenError) Is(t error) bool { return t == ErrLoopOpen }

const loopSchema = `
CREATE TABLE IF NOT EXISTS loops (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	slug          TEXT NOT NULL,
	name          TEXT NOT NULL,
	enabled       INTEGER NOT NULL DEFAULT 1,
	trigger       TEXT NOT NULL,
	schedule_json TEXT NOT NULL DEFAULT '',
	app           TEXT NOT NULL,
	prompt        TEXT NOT NULL,
	model         TEXT NOT NULL DEFAULT '',
	task_model    TEXT NOT NULL DEFAULT '',
	next_run_at   INTEGER,
	created_at    INTEGER NOT NULL,
	updated_at    INTEGER NOT NULL,
	deleted_at    INTEGER
);
CREATE UNIQUE INDEX IF NOT EXISTS loops_active_slug ON loops(slug) WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS loop_runs (
	id               INTEGER PRIMARY KEY AUTOINCREMENT,
	loop_id          INTEGER NOT NULL REFERENCES loops(id),
	cause            TEXT NOT NULL,
	scheduled_at     INTEGER,
	event_key        TEXT,
	joined_keys_json TEXT NOT NULL DEFAULT '[]',
	subject          TEXT NOT NULL DEFAULT '',
	vars_json        TEXT NOT NULL DEFAULT '{}',
	occurred_at      INTEGER,
	status           TEXT NOT NULL,
	reason           TEXT NOT NULL DEFAULT '',
	task_id          INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
	created_at       INTEGER NOT NULL,
	started_at       INTEGER
);
CREATE INDEX IF NOT EXISTS loop_runs_loop_created ON loop_runs(loop_id, created_at DESC, id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS loop_runs_loop_event_key ON loop_runs(loop_id, event_key) WHERE event_key IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS loop_runs_task ON loop_runs(task_id) WHERE task_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS loop_runs_waiting ON loop_runs(loop_id, id) WHERE status='waiting';

CREATE TABLE IF NOT EXISTS loop_tasks (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	loop_id        INTEGER NOT NULL REFERENCES loops(id),
	loop_run_id    INTEGER NOT NULL REFERENCES loop_runs(id),
	task_id        INTEGER REFERENCES tasks(id) ON DELETE CASCADE,
	deploy_task_id INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
	prior_task_id  INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
	subject        TEXT NOT NULL,
	fingerprint    TEXT NOT NULL,
	outcome        TEXT NOT NULL DEFAULT 'created',
	request_json   TEXT NOT NULL DEFAULT '',
	created_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS loop_tasks_loop_subject ON loop_tasks(loop_id, subject);
CREATE INDEX IF NOT EXISTS loop_tasks_run ON loop_tasks(loop_run_id);
`

func (s *Store) migrateLoops() error {
	if _, err := s.db.Exec(loopSchema); err != nil {
		return fmt.Errorf("loop schema: %w", err)
	}
	return nil
}

func validateLoopFields(name, trigger string, sched *model.LoopSchedule, app, prompt, mdl, taskMdl string) (normSched *model.LoopSchedule, err error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("%w: name required", ErrInvalidLoop)
	}
	app = strings.TrimSpace(app)
	if app == "" || apppicker.IsNewApp(app) {
		return nil, fmt.Errorf("%w: valid app folder required", ErrInvalidLoop)
	}
	if strings.TrimSpace(prompt) == "" {
		return nil, fmt.Errorf("%w: prompt required", ErrInvalidLoop)
	}
	if !model.ValidModelName(strings.TrimSpace(mdl)) {
		return nil, fmt.Errorf("%w: invalid model %q", ErrInvalidLoop, mdl)
	}
	if !model.ValidModelName(strings.TrimSpace(taskMdl)) {
		return nil, fmt.Errorf("%w: invalid task_model %q", ErrInvalidLoop, taskMdl)
	}
	switch trigger {
	case model.LoopTriggerSchedule:
		if sched == nil {
			return nil, fmt.Errorf("%w: schedule is required for schedule trigger", ErrInvalidLoop)
		}
		ns, err := model.NormalizeSchedule(*sched)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidLoop, err)
		}
		return &ns, nil
	case model.LoopTriggerEvent:
		if sched != nil {
			return nil, fmt.Errorf("%w: schedule must be omitted for event trigger", ErrInvalidLoop)
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("%w: trigger must be schedule or event, got %q", ErrInvalidLoop, trigger)
	}
}

func (s *Store) activeSlugTaken(slug string) (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM loops WHERE slug=? AND deleted_at IS NULL)`, slug).Scan(&exists)
	return exists, err
}

func (s *Store) allocateSlug(name, explicit string) (string, error) {
	explicit = strings.TrimSpace(explicit)
	if explicit != "" {
		if !model.ValidLoopSlug(explicit) {
			return "", fmt.Errorf("%w: invalid slug %q", ErrInvalidLoop, explicit)
		}
		taken, err := s.activeSlugTaken(explicit)
		if err != nil {
			return "", err
		}
		if taken {
			return "", fmt.Errorf("%w: %q", ErrSlugExists, explicit)
		}
		return explicit, nil
	}
	base := model.Slugify(name)
	if !model.ValidLoopSlug(base) {
		return "", fmt.Errorf("%w: name %q does not produce a valid slug", ErrInvalidLoop, name)
	}
	cand := base
	for n := 2; ; n++ {
		taken, err := s.activeSlugTaken(cand)
		if err != nil {
			return "", err
		}
		if !taken {
			return cand, nil
		}
		cand = fmt.Sprintf("%s-%d", base, n)
	}
}

// CreateLoop validates and inserts a new active loop.
func (s *Store) CreateLoop(req model.CreateLoopRequest) (model.Loop, error) {
	req.Name = strings.TrimSpace(req.Name)
	req.App = strings.TrimSpace(req.App)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.Model = strings.TrimSpace(req.Model)
	req.TaskModel = strings.TrimSpace(req.TaskModel)
	sched, err := validateLoopFields(req.Name, req.Trigger, req.Schedule, req.App, req.Prompt, req.Model, req.TaskModel)
	if err != nil {
		return model.Loop{}, err
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	var schedJSON string
	if sched != nil {
		b, err := json.Marshal(sched)
		if err != nil {
			return model.Loop{}, err
		}
		schedJSON = string(b)
	}
	var out model.Loop
	err = s.inTx(func(tx *Store) error {
		slug, err := tx.allocateSlug(req.Name, req.Slug)
		if err != nil {
			return err
		}
		now := tx.Now()
		var nextRun sql.NullInt64
		if enabled && sched != nil {
			nextRun = sql.NullInt64{Int64: model.NextScheduleTime(*sched, now).UnixMilli(), Valid: true}
		}
		ms := now.UnixMilli()
		res, err := tx.db.Exec(`INSERT INTO loops(slug, name, enabled, trigger, schedule_json, app, prompt, model, task_model, next_run_at, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			slug, req.Name, enabled, req.Trigger, schedJSON, req.App, req.Prompt, req.Model, req.TaskModel, nextRun, ms, ms)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		out, err = tx.getLoopByID(id, false)
		return err
	})
	return out, err
}

// GetLoop returns one active loop by slug, or ErrNotFound.
func (s *Store) GetLoop(slug string) (model.Loop, error) {
	ls, err := s.queryLoops(`WHERE l.slug=? AND l.deleted_at IS NULL`, slug)
	if err != nil {
		return model.Loop{}, err
	}
	if len(ls) == 0 {
		return model.Loop{}, ErrNotFound
	}
	return ls[0], nil
}

// GetLoopByID returns one active loop by id, or ErrNotFound.
func (s *Store) GetLoopByID(id int64) (model.Loop, error) {
	return s.getLoopByID(id, false)
}

// getLoopByID loads one loop by id (optionally including soft-deleted rows).
func (s *Store) getLoopByID(id int64, includeDeleted bool) (model.Loop, error) {
	where := `WHERE l.id=? AND l.deleted_at IS NULL`
	if includeDeleted {
		where = `WHERE l.id=?`
	}
	ls, err := s.queryLoops(where, id)
	if err != nil {
		return model.Loop{}, err
	}
	if len(ls) == 0 {
		return model.Loop{}, ErrNotFound
	}
	return ls[0], nil
}

// ListLoops returns all active loops oldest first.
func (s *Store) ListLoops() ([]model.Loop, error) {
	ls, err := s.queryLoops(`WHERE l.deleted_at IS NULL ORDER BY l.id ASC`)
	if err != nil {
		return nil, err
	}
	if ls == nil {
		ls = []model.Loop{}
	}
	return ls, nil
}

// UpdateLoop edits an active loop (future runs only). Slug is never changed.
// Re-enabling an event loop is handled by the caller via DrainWaitingRuns if desired.
func (s *Store) UpdateLoop(slug string, req model.UpdateLoopRequest) (model.Loop, error) {
	var out model.Loop
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetLoop(slug)
		if err != nil {
			return err
		}
		name, enabled, trigger, app, prompt, mdl, taskMdl := cur.Name, cur.Enabled, cur.Trigger, cur.App, cur.Prompt, cur.Model, cur.TaskModel
		sched := cur.Schedule
		schedChanged := false
		if req.Name != nil {
			name = strings.TrimSpace(*req.Name)
		}
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		if req.Trigger != nil {
			trigger = *req.Trigger
			if trigger != cur.Trigger {
				schedChanged = true
				if trigger == model.LoopTriggerEvent {
					sched = nil
				}
			}
		}
		if req.Schedule != nil {
			sched = req.Schedule
			schedChanged = true
		}
		if req.App != nil {
			app = strings.TrimSpace(*req.App)
		}
		if req.Prompt != nil {
			prompt = strings.TrimSpace(*req.Prompt)
		}
		if req.Model != nil {
			mdl = strings.TrimSpace(*req.Model)
		}
		if req.TaskModel != nil {
			taskMdl = strings.TrimSpace(*req.TaskModel)
		}
		normSched, err := validateLoopFields(name, trigger, sched, app, prompt, mdl, taskMdl)
		if err != nil {
			return err
		}
		var schedJSON string
		if normSched != nil {
			b, err := json.Marshal(normSched)
			if err != nil {
				return err
			}
			schedJSON = string(b)
		}
		now := tx.Now()
		var nextRun sql.NullInt64
		switch {
		case !enabled || normSched == nil:
			nextRun = sql.NullInt64{}
		case !cur.Enabled || schedChanged || cur.NextRunAt == nil:
			nextRun = sql.NullInt64{Int64: model.NextScheduleTime(*normSched, now).UnixMilli(), Valid: true}
		default:
			nextRun = sql.NullInt64{Int64: cur.NextRunAt.UnixMilli(), Valid: true}
		}
		if _, err := tx.db.Exec(`UPDATE loops SET name=?, enabled=?, trigger=?, schedule_json=?, app=?, prompt=?, model=?, task_model=?, next_run_at=?, updated_at=? WHERE id=?`,
			name, enabled, trigger, schedJSON, app, prompt, mdl, taskMdl, nextRun, now.UnixMilli(), cur.ID); err != nil {
			return err
		}
		out, err = tx.getLoopByID(cur.ID, false)
		return err
	})
	return out, err
}

// DeleteLoop soft-deletes an active loop, keeping its rows for Statistics and freeing its slug.
func (s *Store) DeleteLoop(slug string) (model.Loop, error) {
	var out model.Loop
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetLoop(slug)
		if err != nil {
			return err
		}
		now := tx.Now().UnixMilli()
		if _, err := tx.db.Exec(`UPDATE loops SET enabled=0, next_run_at=NULL, deleted_at=?, updated_at=? WHERE id=?`, now, now, cur.ID); err != nil {
			return err
		}
		out, err = tx.getLoopByID(cur.ID, true)
		return err
	})
	return out, err
}

// GetLoopDetail returns one active loop with its recent runs (newest first, capped by limit).
func (s *Store) GetLoopDetail(slug string, limit int) (model.LoopDetail, error) {
	if limit <= 0 {
		limit = 50
	}
	lp, err := s.GetLoop(slug)
	if err != nil {
		return model.LoopDetail{}, err
	}
	runs, err := s.listLoopRuns(lp.ID, limit)
	if err != nil {
		return model.LoopDetail{}, err
	}
	return model.LoopDetail{Loop: lp, Runs: runs}, nil
}

func (s *Store) queryLoops(where string, args ...any) ([]model.Loop, error) {
	rows, err := s.db.Query(`SELECT l.id, l.slug, l.name, l.enabled, l.trigger, l.schedule_json,
		l.app, l.prompt, l.model, l.task_model, l.next_run_at, l.created_at, l.updated_at, l.deleted_at
		FROM loops l `+where, args...)
	if err != nil {
		return nil, err
	}
	var out []model.Loop
	for rows.Next() {
		var l model.Loop
		var schedJSON string
		var nextRun, deletedAt sql.NullInt64
		var createdAt, updatedAt int64
		if err := rows.Scan(&l.ID, &l.Slug, &l.Name, &l.Enabled, &l.Trigger, &schedJSON,
			&l.App, &l.Prompt, &l.Model, &l.TaskModel, &nextRun, &createdAt, &updatedAt, &deletedAt); err != nil {
			rows.Close()
			return nil, err
		}
		if schedJSON != "" {
			var sc model.LoopSchedule
			if err := json.Unmarshal([]byte(schedJSON), &sc); err != nil {
				rows.Close()
				return nil, fmt.Errorf("loop %d schedule: %w", l.ID, err)
			}
			l.Schedule = &sc
		}
		l.Placeholders = model.LoopPlaceholders(l.Prompt)
		l.NextRunAt = millis(nextRun)
		l.CreatedAt = time.UnixMilli(createdAt)
		l.UpdatedAt = time.UnixMilli(updatedAt)
		l.DeletedAt = millis(deletedAt)
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].LastRun, err = s.lastLoopRunBrief(out[i].ID); err != nil {
			return nil, err
		}
		if out[i].OpenRun, err = s.openLoopRunBrief(out[i].ID, out[i].Trigger); err != nil {
			return nil, err
		}
	}
	return out, nil
}

const liveTaskStatusExpr = `CASE WHEN t.status='on_hold' THEN COALESCE(NULLIF(t.prev_status,''), 'draft') ELSE COALESCE(t.status, '') END`

func (s *Store) lastLoopRunBrief(loopID int64) (*model.LoopRunBrief, error) {
	var b model.LoopRunBrief
	var taskID sql.NullInt64
	var created int64
	err := s.db.QueryRow(`SELECT r.id, r.status, r.reason, r.task_id, `+liveTaskStatusExpr+`, r.created_at
		FROM loop_runs r LEFT JOIN tasks t ON t.id = r.task_id
		WHERE r.loop_id=? ORDER BY r.created_at DESC, r.id DESC LIMIT 1`, loopID).
		Scan(&b.ID, &b.Status, &b.Reason, &taskID, &b.TaskStatus, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b.TaskID = nullPtr(taskID)
	b.CreatedAt = time.UnixMilli(created)
	return &b, nil
}

// openLoopRunBrief returns the currently blocking open run for loopID, or nil if none is open.
// For event loops, runs open for more than LoopEventBlockWindow (24 h) stop blocking.
// For schedule loops, any open task (draft, on_hold, queued, running, completing) blocks.
func (s *Store) openLoopRunBrief(loopID int64, trigger string) (*model.LoopRunBrief, error) {
	query := `SELECT r.id, r.status, r.reason, r.task_id, ` + liveTaskStatusExpr + `, r.created_at
		FROM loop_runs r JOIN tasks t ON t.id = r.task_id
		WHERE r.loop_id=? AND r.status='started'
		  AND t.status IN ('draft','on_hold','queued','running','completing')`
	args := []any{loopID}
	if trigger == model.LoopTriggerEvent {
		cutoff := s.Now().Add(-model.LoopEventBlockWindow).UnixMilli()
		query += ` AND COALESCE(r.started_at, r.created_at) >= ?`
		args = append(args, cutoff)
	}
	query += ` ORDER BY r.id DESC LIMIT 1`
	var b model.LoopRunBrief
	var taskID sql.NullInt64
	var created int64
	err := s.db.QueryRow(query, args...).Scan(&b.ID, &b.Status, &b.Reason, &taskID, &b.TaskStatus, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b.TaskID = nullPtr(taskID)
	b.CreatedAt = time.UnixMilli(created)
	return &b, nil
}

func (s *Store) listLoopRuns(loopID int64, limit int) ([]model.LoopRun, error) {
	rows, err := s.db.Query(`SELECT r.id, r.loop_id, r.cause, r.scheduled_at, COALESCE(r.event_key, ''),
		r.subject, r.vars_json, r.occurred_at, r.status, r.reason, r.task_id,
		`+liveTaskStatusExpr+`, COALESCE(t.summary, ''), COALESCE(t.error, ''),
		r.created_at, r.started_at
		FROM loop_runs r LEFT JOIN tasks t ON t.id = r.task_id
		WHERE r.loop_id=? ORDER BY r.created_at DESC, r.id DESC LIMIT ?`, loopID, limit)
	if err != nil {
		return nil, err
	}
	out := []model.LoopRun{}
	for rows.Next() {
		var r model.LoopRun
		var schedAt, occAt, taskID, startedAt sql.NullInt64
		var varsJSON string
		var createdAt int64
		if err := rows.Scan(&r.ID, &r.LoopID, &r.Cause, &schedAt, &r.EventKey,
			&r.Subject, &varsJSON, &occAt, &r.Status, &r.Reason, &taskID,
			&r.TaskStatus, &r.TaskSummary, &r.TaskError, &createdAt, &startedAt); err != nil {
			rows.Close()
			return nil, err
		}
		r.ScheduledAt = millis(schedAt)
		r.OccurredAt = millis(occAt)
		r.TaskID = nullPtr(taskID)
		r.CreatedAt = time.UnixMilli(createdAt)
		r.StartedAt = millis(startedAt)
		if varsJSON != "" && varsJSON != "{}" {
			_ = json.Unmarshal([]byte(varsJSON), &r.Vars)
		}
		r.Tasks = []model.LoopRunTask{}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].Tasks, out[i].Skipped, err = s.listLoopRunTasks(out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) listLoopRunTasks(runID int64) ([]model.LoopRunTask, []model.LoopSkippedTask, error) {
	rows, err := s.db.Query(`SELECT lt.id, lt.task_id, lt.deploy_task_id, lt.prior_task_id,
		lt.subject, lt.fingerprint, lt.outcome, lt.request_json, lt.created_at,
		COALESCE(t.app, ''), COALESCE(t.title, ''),
		CASE WHEN t.status='on_hold' THEN COALESCE(NULLIF(t.prev_status,''), 'draft') ELSE COALESCE(t.status, '') END,
		CASE WHEN dt.status='on_hold' THEN COALESCE(NULLIF(dt.prev_status,''), 'draft') ELSE COALESCE(dt.status, '') END
		FROM loop_tasks lt
		LEFT JOIN tasks t ON t.id = lt.task_id
		LEFT JOIN tasks dt ON dt.id = lt.deploy_task_id
		WHERE lt.loop_run_id=? ORDER BY lt.id ASC`, runID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	created := []model.LoopRunTask{}
	var skipped []model.LoopSkippedTask
	for rows.Next() {
		var id, createdAt int64
		var taskID, deployID, priorID sql.NullInt64
		var subject, fingerprint, outcome, reqJSON, app, title, tStatus, dStatus string
		if err := rows.Scan(&id, &taskID, &deployID, &priorID, &subject, &fingerprint,
			&outcome, &reqJSON, &createdAt, &app, &title, &tStatus, &dStatus); err != nil {
			return nil, nil, err
		}
		if outcome == model.LoopTaskOutcomeAlreadyTried || !taskID.Valid {
			var req model.AddLoopTaskRequest
			if reqJSON != "" {
				_ = json.Unmarshal([]byte(reqJSON), &req)
			}
			skipped = append(skipped, model.LoopSkippedTask{
				ID:             id,
				App:            req.App,
				Title:          req.Title,
				Subject:        subject,
				Fingerprint:    fingerprint,
				PriorTaskID:    nullPtr(priorID),
				NeedsApproval:  req.NeedsApproval,
				ApprovalReason: req.ApprovalReason,
				CreatedAt:      time.UnixMilli(createdAt),
			})
			continue
		}
		created = append(created, model.LoopRunTask{
			ID:           id,
			TaskID:       taskID.Int64,
			DeployTaskID: nullPtr(deployID),
			App:          app,
			Title:        title,
			Subject:      subject,
			Fingerprint:  fingerprint,
			TaskStatus:   tStatus,
			DeployStatus: dStatus,
			CreatedAt:    time.UnixMilli(createdAt),
		})
	}
	return created, skipped, rows.Err()
}
```

- [ ] **Step 4: Wire `migrateLoops`, `queryTasks` read-only loop fields, `deleteTask` cleanup, and `queryProjectsOrdered` read-only `LoopID`**

1. In `internal/store/store.go`, call `s.migrateLoops()` immediately after `s.migrateTasks()`:
```go
	if err := s.migrateTasks(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.migrateLoops(); err != nil {
		db.Close()
		return nil, err
	}
```
2. In `internal/store/tasks.go`:
   - In `deleteTask(task)`, before `DELETE FROM tasks WHERE id=?`, add:
```go
	if _, err := s.db.Exec(`UPDATE loop_runs SET task_id=NULL WHERE task_id=?`, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`UPDATE loop_tasks SET deploy_task_id=NULL WHERE deploy_task_id=?`, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`UPDATE loop_tasks SET prior_task_id=NULL WHERE prior_task_id=?`, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM loop_tasks WHERE task_id=?`, id); err != nil {
		return nil, nil, err
	}
```
   - In `queryTasks`, join `loop_runs` and `loops` and scan `LoopID` and `LoopSlug`:
     Add `lr.loop_id, COALESCE(lp.slug, '')` to the `SELECT` list, add `LEFT JOIN loop_runs lr ON lr.task_id=t.id LEFT JOIN loops lp ON lp.id=lr.loop_id` after `LEFT JOIN projects tp ON tp.id=t.project_id`, and scan `var loopID sql.NullInt64` + `&t.LoopSlug` then `t.LoopID = nullPtr(loopID)`.
3. In `internal/store/projects.go`, in `queryProjectsOrdered`, add:
   `(SELECT lr.loop_id FROM loop_runs lr JOIN tasks lt ON lt.id=lr.task_id WHERE lt.project_id=p.id LIMIT 1)` to the `SELECT` list, scan into `var loopID sql.NullInt64`, and set `p.LoopID = nullPtr(loopID)`.

- [ ] **Step 5: Run tests to verify they pass**

Run: `go test ./internal/store -v -run 'TestLoopCRUD|TestOpenRenames'`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add internal/store/store.go internal/store/tasks.go internal/store/projects.go internal/store/loops.go internal/store/loops_test.go
git commit -m "feat(store): add loops, loop_runs, loop_tasks schema, CRUD, and soft delete"
```

---

### Task 5: Starting a Run as an Approved Project + Task, Manual Run Now, and Scheduled Ticking

**Files:**
- Modify: `internal/store/loops.go`
- Modify: `internal/store/loops_test.go`

- [ ] **Step 1: Write failing tests for manual runs and schedule ticking (grace window, missed, still_open, needs_review, queued next day, restart)**

Append to `internal/store/loops_test.go`:

```go
func TestRunLoopNowCreatesApprovedProjectAndQueuedTask(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)

	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name:    "App updates",
		Enabled: boolPtr(false), // paused: Run now must still work
		Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:     "server",
		Prompt:  "Update apps",
		Model:   "sonnet",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Run.Cause != model.LoopCauseManual || res.Run.Status != model.LoopRunStarted {
		t.Fatalf("run = %+v", res.Run)
	}
	if res.Task.Status != model.TaskStatusQueued || res.Task.OrchestratorNeeded || res.Task.Model != "sonnet" {
		t.Fatalf("task = %+v, want queued, no orchestrator, model sonnet", res.Task)
	}
	if res.Task.ProjectID == nil || res.Task.LoopID == nil || *res.Task.LoopID != lp.ID || res.Task.LoopSlug != lp.Slug {
		t.Fatalf("task loop/project links = %+v", res.Task)
	}
	proj, err := s.GetProject(*res.Task.ProjectID)
	if err != nil || !proj.Approved || proj.Title != lp.Name || proj.LoopID == nil || *proj.LoopID != lp.ID {
		t.Fatalf("project = %+v, %v", proj, err)
	}
	// No deploy task is created for the run itself.
	if final, err := s.finalTask(proj.ID); err != nil || final != nil {
		t.Fatalf("expected no deploy task, got %+v, %v", final, err)
	}
	// Second RunLoopNow while first is open returns ErrLoopOpen.
	if _, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{}); !errors.Is(err, ErrLoopOpen) {
		t.Fatalf("second run err = %v, want ErrLoopOpen", err)
	}
}

func TestTickLoopsScheduleGraceMissedSkippedAndRestart(t *testing.T) {
	s, now := newStore(t)
	loc := time.FixedZone("CST", -6*3600)
	*now = time.Date(2027, 1, 1, 8, 0, 0, 0, loc)

	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name:     "App updates",
		Trigger:  model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:      "server",
		Prompt:   "Check apps",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Within 10-minute grace window (09:08): counts as on time and starts a task.
	*now = time.Date(2027, 1, 1, 9, 8, 0, 0, loc)
	tick1, err := s.TickLoops()
	if err != nil {
		t.Fatal(err)
	}
	if len(tick1.CreatedTasks) != 1 || len(tick1.UpdatedLoopIDs) != 1 {
		t.Fatalf("tick1 = %+v", tick1)
	}
	// Restart / second tick at 09:09 does NOT fire twice.
	*now = time.Date(2027, 1, 1, 9, 9, 0, 0, loc)
	tickDup, err := s.TickLoops()
	if err != nil || len(tickDup.CreatedTasks) != 0 || len(tickDup.UpdatedLoopIDs) != 0 {
		t.Fatalf("restart tick should be no-op, got %+v, %v", tickDup, err)
	}

	// 2. Day 2 at 09:00: Day 1's task is still queued (runner down) -> skipped: still_open.
	*now = time.Date(2027, 1, 2, 9, 0, 0, 0, loc)
	tick2, err := s.TickLoops()
	if err != nil {
		t.Fatal(err)
	}
	if len(tick2.CreatedTasks) != 0 {
		t.Fatalf("expected still_open skip, got created=%+v", tick2.CreatedTasks)
	}
	detail, err := s.GetLoopDetail(lp.Slug, 10)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Runs[0].Status != model.LoopRunSkipped || detail.Runs[0].Reason != model.LoopSkipStillOpen {
		t.Fatalf("day 2 run = %+v, want skipped: still_open", detail.Runs[0])
	}

	// 3. Day 1's task moves to needs_review: does NOT block Day 3.
	if _, err := s.Fire(tick1.CreatedTasks[0].ID, lifecycle.LaunchFailed, FireOpts{Actor: lifecycle.ActorRunner, Error: "folder gone"}); err != nil {
		t.Fatal(err)
	}
	*now = time.Date(2027, 1, 3, 9, 0, 0, 0, loc)
	tick3, err := s.TickLoops()
	if err != nil || len(tick3.CreatedTasks) != 1 {
		t.Fatalf("needs_review should not block day 3: %+v, %v", tick3, err)
	}

	// 4. Server off past 10-minute grace window on Day 4 (09:11): recorded as missed, waits for Day 5.
	*now = time.Date(2027, 1, 4, 9, 11, 0, 0, loc)
	tick4, err := s.TickLoops()
	if err != nil || len(tick4.CreatedTasks) != 0 {
		t.Fatalf("expected missed run, got %+v, %v", tick4, err)
	}
	detail, err = s.GetLoopDetail(lp.Slug, 10)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Runs[0].Status != model.LoopRunMissed {
		t.Fatalf("day 4 run = %+v, want missed", detail.Runs[0])
	}
	wantDay5 := time.Date(2027, 1, 5, 9, 0, 0, 0, loc)
	if detail.NextRunAt == nil || !detail.NextRunAt.Equal(wantDay5) {
		t.Fatalf("next_run_at after miss = %v, want %s", detail.NextRunAt, wantDay5)
	}
}
```
(Import `"claudio/internal/lifecycle"` in `internal/store/loops_test.go`.)

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/store -run 'TestRunLoopNow|TestTickLoopsSchedule'`
Expected: FAIL to compile (`s.RunLoopNow undefined`, `s.TickLoops undefined`).

- [ ] **Step 3: Implement `startRunTask`, `RunLoopNow`, and `TickLoops` in `internal/store/loops.go`**

Append to `internal/store/loops.go`:

```go
// TickResult lists what one TickLoops pass created or updated, for WebSocket publishing.
type TickResult struct {
	CreatedTasks   []model.Task
	UpdatedLoopIDs []int64
}

// startRunTask creates an approved project titled after lp and one queued task (no orchestrator
// pass, no deploy task). It must run inside inTx.
func (s *Store) startRunTask(lp model.Loop, subject, renderedPrompt string) (model.Task, error) {
	proj, err := s.CreateProject(model.CreateProjectRequest{App: lp.App, Title: lp.Name})
	if err != nil {
		return model.Task{}, err
	}
	if _, err := s.db.Exec(`UPDATE projects SET approved=1 WHERE id=?`, proj.ID); err != nil {
		return model.Task{}, err
	}
	title := lp.Name
	if strings.TrimSpace(subject) != "" {
		title = fmt.Sprintf("%s (%s)", lp.Name, strings.TrimSpace(subject))
	}
	return s.insertTaskWithStatus(model.CreateTaskRequest{
		App:       lp.App,
		ProjectID: &proj.ID,
		Kind:      model.TaskKindTask,
		Title:     title,
		Prompt:    renderedPrompt,
		Model:     lp.Model,
	}, false, model.TaskStatusQueued)
}

func (s *Store) getLoopRunByID(id int64) (model.LoopRun, error) {
	rows, err := s.db.Query(`SELECT r.id, r.loop_id, r.cause, r.scheduled_at, COALESCE(r.event_key, ''),
		r.subject, r.vars_json, r.occurred_at, r.status, r.reason, r.task_id,
		`+liveTaskStatusExpr+`, COALESCE(t.summary, ''), COALESCE(t.error, ''),
		r.created_at, r.started_at
		FROM loop_runs r LEFT JOIN tasks t ON t.id = r.task_id
		WHERE r.id=?`, id)
	if err != nil {
		return model.LoopRun{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		return model.LoopRun{}, ErrNotFound
	}
	var r model.LoopRun
	var schedAt, occAt, taskID, startedAt sql.NullInt64
	var varsJSON string
	var createdAt int64
	if err := rows.Scan(&r.ID, &r.LoopID, &r.Cause, &schedAt, &r.EventKey,
		&r.Subject, &varsJSON, &occAt, &r.Status, &r.Reason, &taskID,
		&r.TaskStatus, &r.TaskSummary, &r.TaskError, &createdAt, &startedAt); err != nil {
		return model.LoopRun{}, err
	}
	r.ScheduledAt = millis(schedAt)
	r.OccurredAt = millis(occAt)
	r.TaskID = nullPtr(taskID)
	r.CreatedAt = time.UnixMilli(createdAt)
	r.StartedAt = millis(startedAt)
	if varsJSON != "" && varsJSON != "{}" {
		_ = json.Unmarshal([]byte(varsJSON), &r.Vars)
	}
	r.Tasks = []model.LoopRunTask{}
	return r, rows.Err()
}

// RunLoopNow starts a manual run for an active loop (even if paused). Returns *LoopOpenError
// when a run is already open, or ErrInvalidLoop when required variables are missing/invalid.
func (s *Store) RunLoopNow(slug string, req model.RunLoopRequest) (model.RunLoopResponse, error) {
	var out model.RunLoopResponse
	err := s.inTx(func(tx *Store) error {
		lp, err := tx.GetLoop(slug)
		if err != nil {
			return err
		}
		if lp.Trigger == model.LoopTriggerEvent {
			if err := model.ValidateLoopVars(lp.Prompt, req.Vars); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidLoop, err)
			}
		} else if err := model.ValidateLoopVarValues(req.Vars); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidLoop, err)
		}
		if open, err := tx.openLoopRunBrief(lp.ID, lp.Trigger); err != nil {
			return err
		} else if open != nil {
			return &LoopOpenError{OpenRunID: open.ID, OpenTaskID: open.TaskID}
		}
		prompt := lp.Prompt
		if lp.Trigger == model.LoopTriggerEvent {
			prompt = model.RenderLoopPrompt(lp.Prompt, req.Vars)
		}
		subject := strings.TrimSpace(req.Subject)
		task, err := tx.startRunTask(lp, subject, prompt)
		if err != nil {
			return err
		}
		varsJSON := "{}"
		if len(req.Vars) > 0 {
			b, _ := json.Marshal(req.Vars)
			varsJSON = string(b)
		}
		now := tx.Now().UnixMilli()
		res, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, subject, vars_json, status, task_id, created_at, started_at)
			VALUES(?,?,?,?,?,?,?,?)`,
			lp.ID, model.LoopCauseManual, subject, varsJSON, model.LoopRunStarted, task.ID, now, now)
		if err != nil {
			return err
		}
		runID, _ := res.LastInsertId()
		// Re-read task so read-only LoopID/LoopSlug are populated.
		task, err = tx.GetTask(task.ID)
		if err != nil {
			return err
		}
		run, err := tx.getLoopRunByID(runID)
		if err != nil {
			return err
		}
		out = model.RunLoopResponse{Run: run, Task: task}
		return nil
	})
	return out, err
}

// TickLoops fires any due schedule loops (recording missed or skipped: still_open as needed)
// and drains waiting events on event loops whose open run passed the 24-hour blocking window.
func (s *Store) TickLoops() (TickResult, error) {
	var res TickResult
	now := s.Now()
	rows, err := s.db.Query(`SELECT id FROM loops
		WHERE deleted_at IS NULL AND enabled=1 AND trigger='schedule'
		  AND next_run_at IS NOT NULL AND next_run_at <= ?
		ORDER BY next_run_at ASC, id ASC`, now.UnixMilli())
	if err != nil {
		return res, err
	}
	var dueIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return res, err
		}
		dueIDs = append(dueIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, err
	}
	for _, id := range dueIDs {
		task, changed, err := s.tickOneScheduleLoop(id)
		if err != nil {
			return res, err
		}
		if task != nil {
			res.CreatedTasks = append(res.CreatedTasks, *task)
		}
		if changed {
			res.UpdatedLoopIDs = append(res.UpdatedLoopIDs, id)
		}
	}
	// Also drain event loops with waiting runs (handles a blocker crossing the 24h limit).
	wrows, err := s.db.Query(`SELECT DISTINCT l.id FROM loops l
		JOIN loop_runs r ON r.loop_id = l.id
		WHERE l.deleted_at IS NULL AND l.enabled=1 AND l.trigger='event' AND r.status='waiting'
		ORDER BY l.id ASC`)
	if err != nil {
		return res, err
	}
	var waitIDs []int64
	for wrows.Next() {
		var id int64
		if err := wrows.Scan(&id); err != nil {
			wrows.Close()
			return res, err
		}
		waitIDs = append(waitIDs, id)
	}
	wrows.Close()
	if err := wrows.Err(); err != nil {
		return res, err
	}
	for _, id := range waitIDs {
		task, changed, err := s.DrainWaitingRuns(id)
		if err != nil {
			return res, err
		}
		if task != nil {
			res.CreatedTasks = append(res.CreatedTasks, *task)
		}
		if changed {
			res.UpdatedLoopIDs = append(res.UpdatedLoopIDs, id)
		}
	}
	return res, nil
}

func (s *Store) tickOneScheduleLoop(loopID int64) (*model.Task, bool, error) {
	var created *model.Task
	var changed bool
	err := s.inTx(func(tx *Store) error {
		lp, err := tx.getLoopByID(loopID, false)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		now := tx.Now()
		if !lp.Enabled || lp.Trigger != model.LoopTriggerSchedule || lp.Schedule == nil || lp.NextRunAt == nil || lp.NextRunAt.After(now) {
			return nil
		}
		scheduledAt := lp.NextRunAt.In(now.Location())
		nowMS := now.UnixMilli()
		schedMS := scheduledAt.UnixMilli()
		var nextAt time.Time
		if now.Sub(scheduledAt) > model.LoopGraceWindow {
			if _, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, scheduled_at, status, created_at) VALUES(?,?,?,?,?)`,
				lp.ID, model.LoopCauseSchedule, schedMS, model.LoopRunMissed, nowMS); err != nil {
				return err
			}
			nextAt = model.NextScheduleTime(*lp.Schedule, now)
		} else {
			open, err := tx.openLoopRunBrief(lp.ID, lp.Trigger)
			if err != nil {
				return err
			}
			if open != nil {
				if _, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, scheduled_at, status, reason, created_at) VALUES(?,?,?,?,?,?)`,
					lp.ID, model.LoopCauseSchedule, schedMS, model.LoopRunSkipped, model.LoopSkipStillOpen, nowMS); err != nil {
					return err
				}
			} else {
				task, err := tx.startRunTask(lp, "", lp.Prompt)
				if err != nil {
					return err
				}
				if _, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, scheduled_at, status, task_id, created_at, started_at) VALUES(?,?,?,?,?,?,?)`,
					lp.ID, model.LoopCauseSchedule, schedMS, model.LoopRunStarted, task.ID, nowMS, nowMS); err != nil {
					return err
				}
				task, err = tx.GetTask(task.ID)
				if err != nil {
					return err
				}
				created = &task
			}
			nextAt = model.NextScheduleTime(*lp.Schedule, scheduledAt)
			if !nextAt.After(now) {
				nextAt = model.NextScheduleTime(*lp.Schedule, now)
			}
		}
		if _, err := tx.db.Exec(`UPDATE loops SET next_run_at=?, updated_at=? WHERE id=?`, nextAt.UnixMilli(), nowMS, lp.ID); err != nil {
			return err
		}
		changed = true
		return nil
	})
	return created, changed, err
}

// DrainWaitingRuns is implemented in full in Task 6; stubbed here so Task 5 compiles cleanly.
func (s *Store) DrainWaitingRuns(loopID int64) (*model.Task, bool, error) {
	return nil, false, nil
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/store -v -run 'TestRunLoopNow|TestTickLoopsSchedule'`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/store/loops.go internal/store/loops_test.go
git commit -m "feat(store): add manual run-now and schedule ticking with grace window"
```

---

### Task 6: Event Rules (1–5), Waiting Queue, 24-Hour Expiry, and Empty-Run Seen Marking

**Files:**
- Modify: `internal/store/loops.go`
- Modify: `internal/store/loops_test.go`

- [ ] **Step 1: Write failing tests for all 5 event rules, waiting order, 24h expiry, concurrency, and marking empty runs seen**

Append to `internal/store/loops_test.go`:

```go
func TestHandleLoopEventAllFiveRulesAndDrainOrder(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name:    "Sentry investigations",
		Trigger: model.LoopTriggerEvent,
		App:     "daisolar-chat",
		Prompt:  "Investigate Sentry issue {{issue_id}}.",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Missing variable -> ErrInvalidLoop.
	if _, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{Key: "k0", Subject: "1"}); !errors.Is(err, ErrInvalidLoop) {
		t.Fatalf("missing var err = %v, want ErrInvalidLoop", err)
	}

	// Rule 5: starts when idle.
	t1 := now.Add(-2 * time.Minute)
	r1, task1, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k1", Subject: "100", OccurredAt: &t1, Vars: map[string]string{"issue_id": "100"},
	})
	if err != nil || r1.Result != model.LoopEventResultStarted || task1 == nil || r1.TaskID == nil || *r1.TaskID != task1.ID {
		t.Fatalf("r1 = %+v, task1 = %+v, err = %v", r1, task1, err)
	}
	if task1.Prompt != "Investigate Sentry issue 100." || task1.Title != "Sentry investigations (100)" {
		t.Fatalf("unexpected task1: %+v", task1)
	}

	// Rule 1: known key returns duplicate with same run_id and task_id.
	dup, dupTask, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k1", Subject: "100", OccurredAt: &t1, Vars: map[string]string{"issue_id": "100"},
	})
	if err != nil || dup.Result != model.LoopEventResultDuplicate || dup.RunID != r1.RunID || dupTask != nil {
		t.Fatalf("dup = %+v, task = %+v, err = %v", dup, dupTask, err)
	}

	// Rule 3: covered when a run for same subject started at or after occurred_at.
	tCovered := *now // equals r1 started_at
	rcov, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k-cov", Subject: "100", OccurredAt: &tCovered, Vars: map[string]string{"issue_id": "100"},
	})
	if err != nil || rcov.Result != model.LoopEventResultSkipped || rcov.Reason != model.LoopSkipCovered {
		t.Fatalf("rcov = %+v, err = %v", rcov, err)
	}

	// Rule 4: another run is open -> waiting; second event for same waiting subject joins it.
	*now = now.Add(time.Minute)
	t2 := *now
	rw1, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k2", Subject: "200", OccurredAt: &t2, Vars: map[string]string{"issue_id": "200"},
	})
	if err != nil || rw1.Result != model.LoopEventResultWaiting {
		t.Fatalf("rw1 = %+v, err = %v", rw1, err)
	}
	*now = now.Add(time.Minute)
	t2b := *now
	rw1Join, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k2b", Subject: "200", OccurredAt: &t2b, Vars: map[string]string{"issue_id": "200"},
	})
	if err != nil || rw1Join.Result != model.LoopEventResultWaiting || rw1Join.RunID != rw1.RunID {
		t.Fatalf("join waiting = %+v (want run_id %d), err = %v", rw1Join, rw1.RunID, err)
	}
	// Re-sending the joined key hits Rule 1 (duplicate).
	rw1JoinDup, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k2b", Subject: "200", OccurredAt: &t2b, Vars: map[string]string{"issue_id": "200"},
	})
	if err != nil || rw1JoinDup.Result != model.LoopEventResultDuplicate || rw1JoinDup.RunID != rw1.RunID {
		t.Fatalf("joined key duplicate = %+v, err = %v", rw1JoinDup, err)
	}

	// Queue a third subject "300" behind "200".
	*now = now.Add(time.Minute)
	t3 := *now
	rw2, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k3", Subject: "300", OccurredAt: &t3, Vars: map[string]string{"issue_id": "300"},
	})
	if err != nil || rw2.Result != model.LoopEventResultWaiting || rw2.RunID == rw1.RunID {
		t.Fatalf("rw2 = %+v, err = %v", rw2, err)
	}

	// Finish task1 -> oldest waiting ("200") starts, AND task1 (created 0 loop_tasks) is marked seen!
	if _, err := s.ClaimTask(task1.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteTask(task1.ID, "No issues found"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkMerged(task1.ID, model.MergedRequest{OK: true}); err != nil {
		t.Fatal(err)
	}
	fin, err := s.OnLoopTaskChanged(task1.ID, model.TaskStatusDone)
	if err != nil {
		t.Fatal(err)
	}
	if !fin.MarkedSeen || fin.StartedTask == nil || fin.StartedTask.Prompt != "Investigate Sentry issue 200." {
		t.Fatalf("OnLoopTaskChanged = %+v", fin)
	}
	views, err := s.TaskViews()
	if err != nil || len(views.Viewed) != 1 || views.Viewed[0] != task1.ID {
		t.Fatalf("TaskViews = %+v, %v; want task1 marked viewed", views, err)
	}

	// 24-hour blocking expiry: after > 24h, open task for "200" stops blocking and TickLoops starts "300".
	*now = now.Add(model.LoopEventBlockWindow + time.Minute)
	tick, err := s.TickLoops()
	if err != nil || len(tick.CreatedTasks) != 1 || tick.CreatedTasks[0].Prompt != "Investigate Sentry issue 300." {
		t.Fatalf("24h drain tick = %+v, %v", tick, err)
	}

	// Rule 2: paused loop records skipped: paused.
	if _, err := s.UpdateLoop(lp.Slug, model.UpdateLoopRequest{Enabled: boolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	rp, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "k-paused", Subject: "400", Vars: map[string]string{"issue_id": "400"},
	})
	if err != nil || rp.Result != model.LoopEventResultSkipped || rp.Reason != model.LoopSkipPaused {
		t.Fatalf("paused = %+v, err = %v", rp, err)
	}
}

func TestDrainWaitingRechecksCoveredRule(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "daisolar-chat", Prompt: "Issue {{issue_id}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Run 1 starts for issue 100 at 10:00.
	t0 := *now
	_, task1, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "a", Subject: "100", OccurredAt: &t0, Vars: map[string]string{"issue_id": "100"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Event for 200 at 10:01 waits. Event for 300 at 10:02 waits.
	t1 := now.Add(time.Minute)
	w200, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "b", Subject: "200", OccurredAt: &t1, Vars: map[string]string{"issue_id": "200"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t2 := now.Add(2 * time.Minute)
	_, _, err = s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{
		Key: "c", Subject: "300", OccurredAt: &t2, Vars: map[string]string{"issue_id": "300"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate another run for 200 having started at 10:05 (after w200.occurred_at=10:01).
	*now = now.Add(5 * time.Minute)
	if _, err := s.db.Exec(`INSERT INTO loop_runs(loop_id, cause, subject, status, created_at, started_at) VALUES(?,?,?,?,?,?)`,
		lp.ID, model.LoopCauseManual, "200", model.LoopRunStarted, now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	// Cancel task1 -> drain re-checks rule 3 on w200 (now covered -> skipped: covered) and starts 300!
	if _, err := s.Fire(task1.ID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	fin, err := s.OnLoopTaskChanged(task1.ID, model.TaskStatusCancelled)
	if err != nil {
		t.Fatal(err)
	}
	if fin.MarkedSeen {
		t.Fatal("cancelled run must not be marked seen")
	}
	if fin.StartedTask == nil || fin.StartedTask.Prompt != "Issue 300" {
		t.Fatalf("expected 300 to start after 200 skipped as covered, got %+v", fin)
	}
	got200, err := s.getLoopRunByID(w200.RunID)
	if err != nil || got200.Status != model.LoopRunSkipped || got200.Reason != model.LoopSkipCovered {
		t.Fatalf("w200 = %+v, %v; want skipped: covered", got200, err)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/store -run 'TestHandleLoopEvent|TestDrainWaitingRechecks'`
Expected: FAIL to compile (`s.HandleLoopEvent undefined`, `s.OnLoopTaskChanged undefined`).

- [ ] **Step 3: Implement `HandleLoopEvent`, `DrainWaitingRuns`, `LoopIDForTask`, and `OnLoopTaskChanged` in `internal/store/loops.go`**

Replace the stub `DrainWaitingRuns` in `internal/store/loops.go` and add `HandleLoopEvent`, `LoopIDForTask`, `OnLoopTaskChanged`, and `LoopTaskChangeEffects`:

```go
// LoopTaskChangeEffects reports what side effects a loop run task's transition produced.
type LoopTaskChangeEffects struct {
	LoopID      int64
	MarkedSeen  bool
	StartedTask *model.Task
}

func (s *Store) isSubjectCovered(loopID int64, subject string, occurredAtMS int64) (bool, error) {
	if subject == "" {
		return false, nil
	}
	var covered bool
	err := s.db.QueryRow(`SELECT EXISTS(
		SELECT 1 FROM loop_runs
		WHERE loop_id=? AND subject=? AND status='started'
		  AND COALESCE(started_at, created_at) >= ?
	)`, loopID, subject, occurredAtMS).Scan(&covered)
	return covered, err
}

// HandleLoopEvent applies event rules 1-5 atomically inside one SQLite transaction.
func (s *Store) HandleLoopEvent(slug string, req model.LoopEventRequest) (model.LoopEventResponse, *model.Task, error) {
	var resp model.LoopEventResponse
	var createdTask *model.Task
	err := s.inTx(func(tx *Store) error {
		lp, err := tx.GetLoop(slug)
		if err != nil {
			return err
		}
		if lp.Trigger != model.LoopTriggerEvent {
			return fmt.Errorf("%w: loop %q is not an event loop", ErrInvalidLoop, slug)
		}
		key := strings.TrimSpace(req.Key)
		if key == "" {
			return fmt.Errorf("%w: key is required", ErrInvalidLoop)
		}
		if err := model.ValidateLoopVarValues(req.Vars); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidLoop, err)
		}
		// Rule 1: Known key (primary or previously joined onto a waiting run).
		var existingID int64
		var existingTaskID sql.NullInt64
		err = tx.db.QueryRow(`SELECT id, task_id FROM loop_runs
			WHERE loop_id=? AND (
				event_key=? OR EXISTS (SELECT 1 FROM json_each(joined_keys_json) WHERE value=?)
			) LIMIT 1`, lp.ID, key, key).Scan(&existingID, &existingTaskID)
		if err == nil {
			resp = model.LoopEventResponse{
				Result: model.LoopEventResultDuplicate,
				RunID:  existingID,
				TaskID: nullPtr(existingTaskID),
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := model.ValidateLoopVars(lp.Prompt, req.Vars); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidLoop, err)
		}

		now := tx.Now()
		nowMS := now.UnixMilli()
		occ := now
		if req.OccurredAt != nil && !req.OccurredAt.IsZero() {
			occ = *req.OccurredAt
		}
		occMS := occ.UnixMilli()
		subject := strings.TrimSpace(req.Subject)
		varsJSON := "{}"
		if len(req.Vars) > 0 {
			b, _ := json.Marshal(req.Vars)
			varsJSON = string(b)
		}

		// Rule 2: Loop is off -> skipped: paused.
		if !lp.Enabled {
			r, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, event_key, subject, vars_json, occurred_at, status, reason, created_at)
				VALUES(?,?,?,?,?,?,?,?,?)`,
				lp.ID, model.LoopCauseEvent, key, subject, varsJSON, occMS, model.LoopRunSkipped, model.LoopSkipPaused, nowMS)
			if err != nil {
				return err
			}
			id, _ := r.LastInsertId()
			resp = model.LoopEventResponse{Result: model.LoopEventResultSkipped, Reason: model.LoopSkipPaused, RunID: id}
			return nil
		}

		// Rule 3: Covered by a run for the same subject started at or after occurred_at.
		covered, err := tx.isSubjectCovered(lp.ID, subject, occMS)
		if err != nil {
			return err
		}
		if covered {
			r, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, event_key, subject, vars_json, occurred_at, status, reason, created_at)
				VALUES(?,?,?,?,?,?,?,?,?)`,
				lp.ID, model.LoopCauseEvent, key, subject, varsJSON, occMS, model.LoopRunSkipped, model.LoopSkipCovered, nowMS)
			if err != nil {
				return err
			}
			id, _ := r.LastInsertId()
			resp = model.LoopEventResponse{Result: model.LoopEventResultSkipped, Reason: model.LoopSkipCovered, RunID: id}
			return nil
		}

		// Rule 4: Another run is open -> waiting (or join an existing waiting run for the same subject).
		open, err := tx.openLoopRunBrief(lp.ID, lp.Trigger)
		if err != nil {
			return err
		}
		if open != nil {
			if subject != "" {
				var waitID int64
				var waitOcc sql.NullInt64
				var joinedJSON string
				err := tx.db.QueryRow(`SELECT id, occurred_at, joined_keys_json FROM loop_runs
					WHERE loop_id=? AND status='waiting' AND subject=? ORDER BY id ASC LIMIT 1`, lp.ID, subject).
					Scan(&waitID, &waitOcc, &joinedJSON)
				if err == nil {
					var joined []string
					_ = json.Unmarshal([]byte(joinedJSON), &joined)
					joined = append(joined, key)
					jb, _ := json.Marshal(joined)
					if !waitOcc.Valid || occMS > waitOcc.Int64 {
						_, err = tx.db.Exec(`UPDATE loop_runs SET joined_keys_json=?, occurred_at=?, vars_json=? WHERE id=?`,
							string(jb), occMS, varsJSON, waitID)
					} else {
						_, err = tx.db.Exec(`UPDATE loop_runs SET joined_keys_json=? WHERE id=?`, string(jb), waitID)
					}
					if err != nil {
						return err
					}
					resp = model.LoopEventResponse{Result: model.LoopEventResultWaiting, RunID: waitID}
					return nil
				}
				if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			r, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, event_key, subject, vars_json, occurred_at, status, created_at)
				VALUES(?,?,?,?,?,?,?,?)`,
				lp.ID, model.LoopCauseEvent, key, subject, varsJSON, occMS, model.LoopRunWaiting, nowMS)
			if err != nil {
				return err
			}
			id, _ := r.LastInsertId()
			resp = model.LoopEventResponse{Result: model.LoopEventResultWaiting, RunID: id}
			return nil
		}

		// Rule 5: Start the run immediately.
		rendered := model.RenderLoopPrompt(lp.Prompt, req.Vars)
		task, err := tx.startRunTask(lp, subject, rendered)
		if err != nil {
			return err
		}
		r, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, event_key, subject, vars_json, occurred_at, status, task_id, created_at, started_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`,
			lp.ID, model.LoopCauseEvent, key, subject, varsJSON, occMS, model.LoopRunStarted, task.ID, nowMS, nowMS)
		if err != nil {
			return err
		}
		id, _ := r.LastInsertId()
		task, err = tx.GetTask(task.ID)
		if err != nil {
			return err
		}
		createdTask = &task
		resp = model.LoopEventResponse{Result: model.LoopEventResultStarted, RunID: id, TaskID: &task.ID}
		return nil
	})
	return resp, createdTask, err
}

// DrainWaitingRuns starts the oldest waiting run of an active, enabled event loop when no run
// is blocking it, re-checking Rule 3 (covered) for each waiting run in FIFO order.
func (s *Store) DrainWaitingRuns(loopID int64) (*model.Task, bool, error) {
	var started *model.Task
	var changed bool
	err := s.inTx(func(tx *Store) error {
		lp, err := tx.getLoopByID(loopID, false)
		if errors.Is(err, ErrNotFound) || !lp.Enabled || lp.Trigger != model.LoopTriggerEvent {
			return nil
		}
		if err != nil {
			return err
		}
		if open, err := tx.openLoopRunBrief(lp.ID, lp.Trigger); err != nil || open != nil {
			return err
		}
		for {
			var waitID int64
			var subject, varsJSON string
			var occAt sql.NullInt64
			err := tx.db.QueryRow(`SELECT id, subject, vars_json, occurred_at FROM loop_runs
				WHERE loop_id=? AND status='waiting' ORDER BY id ASC LIMIT 1`, lp.ID).
				Scan(&waitID, &subject, &varsJSON, &occAt)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			occMS := occAt.Int64
			if occAt.Valid {
				covered, err := tx.isSubjectCovered(lp.ID, subject, occMS)
				if err != nil {
					return err
				}
				if covered {
					if _, err := tx.db.Exec(`UPDATE loop_runs SET status=?, reason=? WHERE id=?`,
						model.LoopRunSkipped, model.LoopSkipCovered, waitID); err != nil {
						return err
					}
					changed = true
					continue
				}
			}
			vars := map[string]string{}
			if varsJSON != "" {
				_ = json.Unmarshal([]byte(varsJSON), &vars)
			}
			rendered := model.RenderLoopPrompt(lp.Prompt, vars)
			task, err := tx.startRunTask(lp, subject, rendered)
			if err != nil {
				return err
			}
			nowMS := tx.Now().UnixMilli()
			if _, err := tx.db.Exec(`UPDATE loop_runs SET status=?, task_id=?, started_at=? WHERE id=?`,
				model.LoopRunStarted, task.ID, nowMS, waitID); err != nil {
				return err
			}
			task, err = tx.GetTask(task.ID)
			if err != nil {
				return err
			}
			started = &task
			changed = true
			return nil
		}
	})
	return started, changed, err
}

// LoopIDForTask returns the loop_id of the loop run that owns taskID, or 0 if taskID is not
// a loop run's own task.
func (s *Store) LoopIDForTask(taskID int64) (int64, error) {
	var loopID int64
	err := s.db.QueryRow(`SELECT loop_id FROM loop_runs WHERE task_id=?`, taskID).Scan(&loopID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return loopID, err
}

// OnLoopTaskChanged handles loop-side effects when taskID transitions to status:
// - If status == done and the run created zero tasks, marks taskID viewed in task_views.
// - If status is terminal/non-blocking (done, cancelled, needs_review), drains waiting runs.
func (s *Store) OnLoopTaskChanged(taskID int64, status string) (LoopTaskChangeEffects, error) {
	var runID, loopID int64
	err := s.db.QueryRow(`SELECT id, loop_id FROM loop_runs WHERE task_id=?`, taskID).Scan(&runID, &loopID)
	if errors.Is(err, sql.ErrNoRows) {
		return LoopTaskChangeEffects{}, nil
	}
	if err != nil {
		return LoopTaskChangeEffects{}, err
	}
	fx := LoopTaskChangeEffects{LoopID: loopID}
	if status == model.TaskStatusDone {
		var createdCount int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM loop_tasks WHERE loop_run_id=? AND task_id IS NOT NULL`, runID).Scan(&createdCount); err != nil {
			return fx, err
		}
		if createdCount == 0 {
			if err := s.AddTaskViews(model.TaskViews{Viewed: []int64{taskID}}); err != nil {
				return fx, err
			}
			fx.MarkedSeen = true
		}
	}
	switch status {
	case model.TaskStatusDone, model.TaskStatusCancelled, model.TaskStatusNeedsReview:
		started, _, err := s.DrainWaitingRuns(loopID)
		if err != nil {
			return fx, err
		}
		fx.StartedTask = started
	}
	return fx, nil
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/store -v -run 'TestHandleLoopEvent|TestDrainWaitingRechecks'`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/store/loops.go internal/store/loops_test.go
git commit -m "feat(store): add event rules 1-5, waiting drain, 24h expiry, and empty-run seen marking"
```

---

### Task 7: `AddLoopTask`, `CreateLoopTaskAnyway`, and Cross-Subject Sibling Dependency Wiring

**Files:**
- Modify: `internal/store/loops.go`
- Modify: `internal/store/fire.go:130-150`, `internal/store/fire.go:295-315`
- Modify: `internal/store/loops_test.go`

- [ ] **Step 1: Write failing tests for all four `add_loop_task` results, caller check, deploy task, `needs_approval`, `CreateLoopTaskAnyway`, and sibling wait**

Append to `internal/store/loops_test.go`:

```go
func TestAddLoopTaskAllResultsAndAuth(t *testing.T) {
	s, _ := newStore(t)
	lp, err := s.CreateLoop(model.CreateLoopRequest{
		Name:      "App updates",
		Trigger:   model.LoopTriggerSchedule,
		Schedule:  &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:       "server",
		Prompt:    "Check apps",
		Model:     "sonnet",
		TaskModel: "sonnet",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Non-loop task is rejected with ErrNotLoopRunTask.
	normalTask, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "normal"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: normalTask.ID, App: "readitsoon", Title: "Update", Prompt: "p", Subject: "readitsoon", Fingerprint: "rails@8.1.1",
	}); !errors.Is(err, ErrNotLoopRunTask) {
		t.Fatalf("non-loop caller err = %v, want ErrNotLoopRunTask", err)
	}

	// Start a loop run and move its task to running.
	runRes, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(runRes.Task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "r1"}); err != nil {
		t.Fatal(err)
	}

	// 1. created (with deploy_prompt and needs_approval=true).
	res, effects, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID:   runRes.Task.ID,
		App:            "readitsoon",
		Title:          "Update readitsoon",
		Prompt:         "Update rails to 8.1.1",
		DeployPrompt:   "Deploy readitsoon",
		Subject:        "readitsoon",
		Fingerprint:    "rails@8.1.1",
		NeedsApproval:  true,
		ApprovalReason: "App has no tests",
	})
	if err != nil || res.Result != model.AddLoopTaskCreated || res.TaskID == nil || res.DeployTaskID == nil || res.ProjectID == nil {
		t.Fatalf("created = %+v, err = %v", res, err)
	}
	if len(effects.CreatedTasks) != 2 {
		t.Fatalf("expected main + deploy task created, got %d", len(effects.CreatedTasks))
	}
	mainTask, _ := s.GetTask(*res.TaskID)
	deployTask, _ := s.GetTask(*res.DeployTaskID)
	if mainTask.Status != model.TaskStatusDraft || mainTask.Model != "sonnet" || deployTask.Model != "sonnet" {
		t.Fatalf("main=%+v deploy=%+v", mainTask, deployTask)
	}
	if mainTask.Prompt != "App has no tests\n\nUpdate rails to 8.1.1" {
		t.Fatalf("approval reason not prepended: %q", mainTask.Prompt)
	}

	// 2. same subject + same fingerprint while open -> exists.
	sameRes, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID:   runRes.Task.ID,
		App:            "readitsoon",
		Title:          "Update readitsoon",
		Prompt:         "Update rails to 8.1.1",
		Subject:        "readitsoon",
		Fingerprint:    "rails@8.1.1",
		NeedsApproval:  true,
		ApprovalReason: "App has no tests",
	})
	if err != nil || sameRes.Result != model.AddLoopTaskExists || *sameRes.TaskID != *res.TaskID {
		t.Fatalf("same fingerprint = %+v, err = %v", sameRes, err)
	}

	// 3. open & unstarted + different fingerprint -> updated (prompt replaced).
	updRes, updEffects, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID:   runRes.Task.ID,
		App:            "readitsoon",
		Title:          "Update readitsoon",
		Prompt:         "Update rails to 8.1.2",
		DeployPrompt:   "Deploy readitsoon 8.1.2",
		Subject:        "readitsoon",
		Fingerprint:    "rails@8.1.2",
		NeedsApproval:  true,
		ApprovalReason: "App has no tests",
	})
	if err != nil || updRes.Result != model.AddLoopTaskUpdated || *updRes.TaskID != *res.TaskID || len(updEffects.UpdatedTasks) == 0 {
		t.Fatalf("updated = %+v, effects = %+v, err = %v", updRes, updEffects, err)
	}
	mainTask, _ = s.GetTask(*res.TaskID)
	if mainTask.Prompt != "App has no tests\n\nUpdate rails to 8.1.2" {
		t.Fatalf("updated prompt = %q", mainTask.Prompt)
	}

	// 4. started + different fingerprint -> exists (does not clobber started task).
	if _, err := s.Fire(mainTask.ID, lifecycle.Approve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(mainTask.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "u1"}); err != nil {
		t.Fatal(err)
	}
	startedRes, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Update readitsoon",
		Prompt: "Update rails to 8.1.3", Subject: "readitsoon", Fingerprint: "rails@8.1.3",
	})
	if err != nil || startedRes.Result != model.AddLoopTaskExists {
		t.Fatalf("started different fp = %+v, err = %v", startedRes, err)
	}

	// 4b. needs_review also counts as open for add_loop_task -> exists.
	if _, err := s.Fire(mainTask.ID, lifecycle.SessionLost, FireOpts{Actor: lifecycle.ActorRunner, Error: "lost"}); err != nil {
		t.Fatal(err)
	}
	nrRes, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Update readitsoon",
		Prompt: "Update rails to 8.1.3", Subject: "readitsoon", Fingerprint: "rails@8.1.3",
	})
	if err != nil || nrRes.Result != model.AddLoopTaskExists {
		t.Fatalf("needs_review should block duplicate: %+v, err = %v", nrRes, err)
	}

	// 5. cancelled task + same fingerprint -> already_tried, then CreateLoopTaskAnyway creates it!
	if _, err := s.Fire(mainTask.ID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fire(deployTask.ID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	triedRes, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Update readitsoon",
		Prompt: "Update rails to 8.1.2", Subject: "readitsoon", Fingerprint: "rails@8.1.2",
	})
	if err != nil || triedRes.Result != model.AddLoopTaskAlreadyTried {
		t.Fatalf("already_tried = %+v, err = %v", triedRes, err)
	}
	detail, err := s.GetLoopDetail(lp.Slug, 10)
	if err != nil || len(detail.Runs[0].Skipped) != 1 {
		t.Fatalf("expected 1 skipped_task on run for Create anyway, got %+v, %v", detail.Runs[0].Skipped, err)
	}
	anywayRes, _, err := s.CreateLoopTaskAnyway(lp.Slug, detail.Runs[0].Skipped[0].ID)
	if err != nil || anywayRes.Result != model.AddLoopTaskCreated || anywayRes.TaskID == nil {
		t.Fatalf("CreateLoopTaskAnyway = %+v, err = %v", anywayRes, err)
	}

	// Run that created tasks is NOT marked seen when finished.
	if _, err := s.CompleteTask(runRes.Task.ID, "Created 1 task"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkMerged(runRes.Task.ID, model.MergedRequest{OK: true}); err != nil {
		t.Fatal(err)
	}
	fin, err := s.OnLoopTaskChanged(runRes.Task.ID, model.TaskStatusDone)
	if err != nil || fin.MarkedSeen {
		t.Fatalf("run that created tasks must not be marked seen: %+v, %v", fin, err)
	}
}

func TestLoopMajorTaskWaitsForStartedSiblingOnApprove(t *testing.T) {
	s, _ := newStore(t)
	lp, _ := s.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App: "server", Prompt: "Check",
	})
	runRes, _ := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	_, _ = s.ClaimTask(runRes.Task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "r1"})

	// Create auto-approved readitsoon (with deploy) and start it.
	minor, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Minor update",
		Prompt: "minor", DeployPrompt: "deploy minor", Subject: "readitsoon", Fingerprint: "a@1.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(*minor.TaskID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "m1"}); err != nil {
		t.Fatal(err)
	}

	// Create draft readitsoon/major.
	major, _, err := s.AddLoopTask(model.AddLoopTaskRequest{
		CallerTaskID: runRes.Task.ID, App: "readitsoon", Title: "Major update",
		Prompt: "major", Subject: "readitsoon/major", Fingerprint: "a@2.0",
		NeedsApproval: true, ApprovalReason: "Major version",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Approve readitsoon/major while readitsoon is running -> major must wait for readitsoon's deploy task.
	if _, err := s.Fire(*major.TaskID, lifecycle.Approve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	next, err := s.NextReadyTask()
	if err != nil {
		t.Fatal(err)
	}
	if next != nil && next.ID == *major.TaskID {
		t.Fatalf("readitsoon/major must wait while started readitsoon is open")
	}

	// Cancelling readitsoon (and its deploy task) removes the cross-project wait edge so major becomes ready.
	if _, err := s.Fire(*minor.TaskID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fire(*minor.DeployTaskID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	next, err = s.NextReadyTask()
	if err != nil || next == nil || next.ID != *major.TaskID {
		t.Fatalf("expected major (%d) to be ready after sibling cancelled, got %+v, %v", *major.TaskID, next, err)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/store -run 'TestAddLoopTask|TestLoopMajorTaskWaits'`
Expected: FAIL to compile (`s.AddLoopTask undefined`, `s.CreateLoopTaskAnyway undefined`).

- [ ] **Step 3: Implement `AddLoopTask`, `CreateLoopTaskAnyway`, `wireOpenLoopSiblings`, and `removeCrossProjectLoopDeps` in `internal/store/loops.go` and hook into `internal/store/fire.go`**

Append to `internal/store/loops.go`:

```go
// AddLoopTaskEffects carries tasks/edges created or updated by AddLoopTask or CreateLoopTaskAnyway,
// so the HTTP layer can publish WebSocket events.
type AddLoopTaskEffects struct {
	LoopID       int64
	CreatedTasks []model.Task
	UpdatedTasks []model.Task
	CreatedDeps  []model.Dependency
}

// ErrAlreadyCreated is returned by CreateLoopTaskAnyway when the proposal was already created
// or an open task now exists for the subject.
var ErrAlreadyCreated = errors.New("task already created or subject already open")

func formatLoopTaskPrompt(prompt string, needsApproval bool, reason string) string {
	prompt = strings.TrimSpace(prompt)
	reason = strings.TrimSpace(reason)
	if !needsApproval || reason == "" {
		return prompt
	}
	if strings.HasPrefix(prompt, reason) {
		return prompt
	}
	return reason + "\n\n" + prompt
}

// AddLoopTask implements the server side of the add_loop_task agent tool.
// Only a running loop run's own task may call it (ErrNotLoopRunTask otherwise).
func (s *Store) AddLoopTask(req model.AddLoopTaskRequest) (model.AddLoopTaskResponse, AddLoopTaskEffects, error) {
	req.App = strings.TrimSpace(req.App)
	req.Title = strings.TrimSpace(req.Title)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.DeployPrompt = strings.TrimSpace(req.DeployPrompt)
	req.Subject = strings.TrimSpace(req.Subject)
	req.Fingerprint = strings.TrimSpace(req.Fingerprint)
	req.ApprovalReason = strings.TrimSpace(req.ApprovalReason)

	if req.CallerTaskID <= 0 {
		return model.AddLoopTaskResponse{}, AddLoopTaskEffects{}, ErrNotLoopRunTask
	}
	if req.App == "" || apppicker.IsNewApp(req.App) || req.Title == "" || req.Prompt == "" || req.Subject == "" || req.Fingerprint == "" {
		return model.AddLoopTaskResponse{}, AddLoopTaskEffects{}, fmt.Errorf("%w: app, title, prompt, subject and fingerprint are required", ErrInvalidTask)
	}
	if req.NeedsApproval && req.ApprovalReason == "" {
		return model.AddLoopTaskResponse{}, AddLoopTaskEffects{}, fmt.Errorf("%w: approval_reason is required when needs_approval is true", ErrInvalidTask)
	}

	var resp model.AddLoopTaskResponse
	var fx AddLoopTaskEffects
	err := s.inTx(func(tx *Store) error {
		var runID, loopID int64
		var callerStatus string
		err := tx.db.QueryRow(`SELECT r.id, r.loop_id, t.status
			FROM loop_runs r
			JOIN loops l ON l.id = r.loop_id AND l.deleted_at IS NULL
			JOIN tasks t ON t.id = r.task_id
			WHERE r.task_id=?`, req.CallerTaskID).Scan(&runID, &loopID, &callerStatus)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && callerStatus != model.TaskStatusRunning) {
			return ErrNotLoopRunTask
		}
		if err != nil {
			return err
		}
		lp, err := tx.getLoopByID(loopID, false)
		if err != nil {
			return err
		}
		fx.LoopID = loopID
		resp, err = tx.addLoopTaskInTx(lp, runID, req, false, 0, &fx)
		return err
	})
	return resp, fx, err
}

// CreateLoopTaskAnyway creates a task from an already_tried loop_tasks row (section 5.4).
func (s *Store) CreateLoopTaskAnyway(slug string, loopTaskID int64) (model.AddLoopTaskResponse, AddLoopTaskEffects, error) {
	var resp model.AddLoopTaskResponse
	var fx AddLoopTaskEffects
	err := s.inTx(func(tx *Store) error {
		lp, err := tx.GetLoop(slug)
		if err != nil {
			return err
		}
		var runID int64
		var outcome, reqJSON string
		err = tx.db.QueryRow(`SELECT loop_run_id, outcome, request_json FROM loop_tasks WHERE id=? AND loop_id=?`,
			loopTaskID, lp.ID).Scan(&runID, &outcome, &reqJSON)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if outcome != model.LoopTaskOutcomeAlreadyTried || reqJSON == "" {
			return ErrAlreadyCreated
		}
		var req model.AddLoopTaskRequest
		if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
			return err
		}
		fx.LoopID = lp.ID
		resp, err = tx.addLoopTaskInTx(lp, runID, req, true, loopTaskID, &fx)
		if err != nil {
			return err
		}
		if resp.Result != model.AddLoopTaskCreated {
			return ErrAlreadyCreated
		}
		return nil
	})
	return resp, fx, err
}

func (s *Store) addLoopTaskInTx(lp model.Loop, runID int64, req model.AddLoopTaskRequest, force bool, replaceSkippedID int64, fx *AddLoopTaskEffects) (model.AddLoopTaskResponse, error) {
	// 1. Look for any open loop_tasks row for (loop_id, subject).
	// Open means task or deploy_task has status NOT IN ('done', 'cancelled').
	rows, err := s.db.Query(`SELECT lt.id, lt.task_id, lt.deploy_task_id, lt.fingerprint
		FROM loop_tasks lt
		LEFT JOIN tasks t ON t.id = lt.task_id
		LEFT JOIN tasks dt ON dt.id = lt.deploy_task_id
		WHERE lt.loop_id=? AND lt.subject=? AND lt.task_id IS NOT NULL
		  AND (COALESCE(t.status,'cancelled') NOT IN ('done','cancelled')
		       OR (lt.deploy_task_id IS NOT NULL AND COALESCE(dt.status,'cancelled') NOT IN ('done','cancelled')))
		ORDER BY lt.id DESC LIMIT 1`, lp.ID, req.Subject)
	if err != nil {
		return model.AddLoopTaskResponse{}, err
	}
	var openLTID, openTaskID int64
	var openDeployID sql.NullInt64
	var openFP string
	hasOpen := rows.Next()
	if hasOpen {
		if err := rows.Scan(&openLTID, &openTaskID, &openDeployID, &openFP); err != nil {
			rows.Close()
			return model.AddLoopTaskResponse{}, err
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return model.AddLoopTaskResponse{}, err
	}

	if hasOpen {
		mainTask, err := s.GetTask(openTaskID)
		if err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		deployPtr := nullPtr(openDeployID)
		unstarted := (mainTask.Status == model.TaskStatusDraft || mainTask.Status == model.TaskStatusQueued) && mainTask.StartedAt == nil
		if openFP == req.Fingerprint || !unstarted {
			return model.AddLoopTaskResponse{
				Result:       model.AddLoopTaskExists,
				TaskID:       &mainTask.ID,
				DeployTaskID: deployPtr,
				ProjectID:    mainTask.ProjectID,
				Message:      fmt.Sprintf("Open task #%d already covers %s.", mainTask.ID, req.Subject),
			}, nil
		}
		// Open, unstarted, different fingerprint -> update prompt & fingerprint in place.
		finalPrompt := formatLoopTaskPrompt(req.Prompt, req.NeedsApproval, req.ApprovalReason)
		if _, err := s.db.Exec(`UPDATE tasks SET title=?, prompt=? WHERE id=?`, req.Title, finalPrompt, mainTask.ID); err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		if mainTask.ProjectID != nil {
			if _, err := s.db.Exec(`UPDATE projects SET title=?, approved=? WHERE id=?`, req.Title, !req.NeedsApproval, *mainTask.ProjectID); err != nil {
				return model.AddLoopTaskResponse{}, err
			}
		}
		if req.NeedsApproval && mainTask.Status == model.TaskStatusQueued {
			if _, err := s.fire(mainTask.ID, lifecycle.MoveToDraft, FireOpts{Actor: lifecycle.ActorSystem}); err != nil {
				return model.AddLoopTaskResponse{}, err
			}
		} else if !req.NeedsApproval && mainTask.Status == model.TaskStatusDraft {
			if _, err := s.fire(mainTask.ID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorSystem}); err != nil {
				return model.AddLoopTaskResponse{}, err
			}
		}
		if deployPtr != nil {
			dt, err := s.GetTask(*deployPtr)
			if err != nil {
				return model.AddLoopTaskResponse{}, err
			}
			if dt.StartedAt == nil && (dt.Status == model.TaskStatusDraft || dt.Status == model.TaskStatusQueued) {
				if req.DeployPrompt != "" {
					if _, err := s.db.Exec(`UPDATE tasks SET prompt=? WHERE id=?`, req.DeployPrompt, dt.ID); err != nil {
						return model.AddLoopTaskResponse{}, err
					}
					if req.NeedsApproval && dt.Status == model.TaskStatusQueued {
						if _, err := s.fire(dt.ID, lifecycle.MoveToDraft, FireOpts{Actor: lifecycle.ActorSystem}); err != nil {
							return model.AddLoopTaskResponse{}, err
						}
					} else if !req.NeedsApproval && dt.Status == model.TaskStatusDraft {
						if _, err := s.fire(dt.ID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorSystem}); err != nil {
							return model.AddLoopTaskResponse{}, err
						}
					}
					dt, _ = s.GetTask(dt.ID)
					fx.UpdatedTasks = append(fx.UpdatedTasks, dt)
				} else {
					if _, err := s.fire(dt.ID, lifecycle.Cancel, FireOpts{Actor: lifecycle.ActorSystem}); err != nil {
						return model.AddLoopTaskResponse{}, err
					}
					dt, _ = s.GetTask(dt.ID)
					fx.UpdatedTasks = append(fx.UpdatedTasks, dt)
					deployPtr = nil
				}
			}
		} else if req.DeployPrompt != "" && mainTask.ProjectID != nil {
			firstStatus := model.TaskStatusQueued
			if req.NeedsApproval {
				firstStatus = model.TaskStatusDraft
			}
			dt, err := s.insertTaskWithStatus(model.CreateTaskRequest{
				App:       req.App,
				ProjectID: mainTask.ProjectID,
				Kind:      model.TaskKindDeploy,
				Title:     finalTaskTitle,
				Prompt:    req.DeployPrompt,
				Model:     lp.TaskModel,
			}, false, firstStatus)
			if err != nil {
				return model.AddLoopTaskResponse{}, err
			}
			added, _, err := s.wireFinalTask(*mainTask.ProjectID, nil)
			if err != nil {
				return model.AddLoopTaskResponse{}, err
			}
			fx.CreatedTasks = append(fx.CreatedTasks, dt)
			fx.CreatedDeps = append(fx.CreatedDeps, added...)
			id := dt.ID
			deployPtr = &id
		}
		if _, err := s.db.Exec(`UPDATE loop_tasks SET fingerprint=?, loop_run_id=?, deploy_task_id=? WHERE id=?`,
			req.Fingerprint, runID, deployPtr, openLTID); err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		mainTask, err = s.GetTask(mainTask.ID)
		if err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		fx.UpdatedTasks = append(fx.UpdatedTasks, mainTask)
		return model.AddLoopTaskResponse{
			Result:       model.AddLoopTaskUpdated,
			TaskID:       &mainTask.ID,
			DeployTaskID: deployPtr,
			ProjectID:    mainTask.ProjectID,
			Message:      fmt.Sprintf("Updated open task #%d for %s.", mainTask.ID, req.Subject),
		}, nil
	}

	// 2. Check already_tried: any closed loop_tasks row with same (loop_id, subject, fingerprint).
	if !force {
		var priorTaskID int64
		err := s.db.QueryRow(`SELECT task_id FROM loop_tasks
			WHERE loop_id=? AND subject=? AND fingerprint=? AND task_id IS NOT NULL
			ORDER BY id DESC LIMIT 1`, lp.ID, req.Subject, req.Fingerprint).Scan(&priorTaskID)
		if err == nil {
			reqBytes, _ := json.Marshal(req)
			nowMS := s.Now().UnixMilli()
			// Record one already_tried row per (loop_run_id, subject, fingerprint) for "Create anyway".
			var existingSkipped int64
			serr := s.db.QueryRow(`SELECT id FROM loop_tasks
				WHERE loop_run_id=? AND subject=? AND fingerprint=? AND outcome=? LIMIT 1`,
				runID, req.Subject, req.Fingerprint, model.LoopTaskOutcomeAlreadyTried).Scan(&existingSkipped)
			if errors.Is(serr, sql.ErrNoRows) {
				if _, err := s.db.Exec(`INSERT INTO loop_tasks(loop_id, loop_run_id, prior_task_id, subject, fingerprint, outcome, request_json, created_at)
					VALUES(?,?,?,?,?,?,?,?)`,
					lp.ID, runID, priorTaskID, req.Subject, req.Fingerprint, model.LoopTaskOutcomeAlreadyTried, string(reqBytes), nowMS); err != nil {
					return model.AddLoopTaskResponse{}, err
				}
			} else if serr != nil {
				return model.AddLoopTaskResponse{}, serr
			}
			return model.AddLoopTaskResponse{
				Result:  model.AddLoopTaskAlreadyTried,
				TaskID:  &priorTaskID,
				Message: fmt.Sprintf("Task #%d already tried %s (%s).", priorTaskID, req.Subject, req.Fingerprint),
			}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return model.AddLoopTaskResponse{}, err
		}
	}

	// 3. Create new project + main task (+ optional deploy task).
	proj, err := s.CreateProject(model.CreateProjectRequest{App: req.App, Title: req.Title})
	if err != nil {
		return model.AddLoopTaskResponse{}, err
	}
	if !req.NeedsApproval {
		if _, err := s.db.Exec(`UPDATE projects SET approved=1 WHERE id=?`, proj.ID); err != nil {
			return model.AddLoopTaskResponse{}, err
		}
	}
	firstStatus := model.TaskStatusQueued
	if req.NeedsApproval {
		firstStatus = model.TaskStatusDraft
	}
	mainTask, err := s.insertTaskWithStatus(model.CreateTaskRequest{
		App:       req.App,
		ProjectID: &proj.ID,
		Kind:      model.TaskKindTask,
		Title:     req.Title,
		Prompt:    formatLoopTaskPrompt(req.Prompt, req.NeedsApproval, req.ApprovalReason),
		Model:     lp.TaskModel,
	}, false, firstStatus)
	if err != nil {
		return model.AddLoopTaskResponse{}, err
	}
	fx.CreatedTasks = append(fx.CreatedTasks, mainTask)

	var deployPtr *int64
	if req.DeployPrompt != "" {
		dt, err := s.insertTaskWithStatus(model.CreateTaskRequest{
			App:       req.App,
			ProjectID: &proj.ID,
			Kind:      model.TaskKindDeploy,
			Title:     finalTaskTitle,
			Prompt:    req.DeployPrompt,
			Model:     lp.TaskModel,
		}, false, firstStatus)
		if err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		added, _, err := s.wireFinalTask(proj.ID, nil)
		if err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		fx.CreatedTasks = append(fx.CreatedTasks, dt)
		fx.CreatedDeps = append(fx.CreatedDeps, added...)
		id := dt.ID
		deployPtr = &id
	}

	nowMS := s.Now().UnixMilli()
	if replaceSkippedID > 0 {
		if _, err := s.db.Exec(`UPDATE loop_tasks SET task_id=?, deploy_task_id=?, outcome=?, request_json='' WHERE id=?`,
			mainTask.ID, deployPtr, model.LoopTaskOutcomeCreated, replaceSkippedID); err != nil {
			return model.AddLoopTaskResponse{}, err
		}
	} else {
		if _, err := s.db.Exec(`INSERT INTO loop_tasks(loop_id, loop_run_id, task_id, deploy_task_id, subject, fingerprint, outcome, created_at)
			VALUES(?,?,?,?,?,?,?,?)`,
			lp.ID, runID, mainTask.ID, deployPtr, req.Subject, req.Fingerprint, model.LoopTaskOutcomeCreated, nowMS); err != nil {
			return model.AddLoopTaskResponse{}, err
		}
	}

	if !req.NeedsApproval {
		deps, err := s.wireOpenLoopSiblings(mainTask.ID)
		if err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		fx.CreatedDeps = append(fx.CreatedDeps, deps...)
	}

	return model.AddLoopTaskResponse{
		Result:       model.AddLoopTaskCreated,
		TaskID:       &mainTask.ID,
		DeployTaskID: deployPtr,
		ProjectID:    &proj.ID,
		Message:      fmt.Sprintf("Created task #%d for %s.", mainTask.ID, req.Subject),
	}, nil
}

// wireOpenLoopSiblings makes a newly approved/queued loop_tasks task wait on any started, open
// sibling task of the same loop and app (e.g. readitsoon/major waits on started readitsoon).
// It must run inside inTx.
func (s *Store) wireOpenLoopSiblings(taskID int64) ([]model.Dependency, error) {
	var loopID int64
	var subject, app string
	err := s.db.QueryRow(`SELECT lt.loop_id, lt.subject, t.app
		FROM loop_tasks lt JOIN tasks t ON t.id = lt.task_id
		WHERE lt.task_id=?`, taskID).Scan(&loopID, &subject, &app)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT lt.task_id, lt.deploy_task_id, lt.subject,
		COALESCE(dt.status, '')
		FROM loop_tasks lt
		JOIN tasks t ON t.id = lt.task_id
		LEFT JOIN tasks dt ON dt.id = lt.deploy_task_id
		WHERE lt.loop_id=? AND lt.subject!=? AND t.app=? AND lt.task_id!=?
		  AND (t.status IN ('running','completing','needs_review')
		       OR (t.status='done' AND lt.deploy_task_id IS NOT NULL AND COALESCE(dt.status,'cancelled') NOT IN ('done','cancelled')))`,
		loopID, subject, app, taskID)
	if err != nil {
		return nil, err
	}
	type sib struct {
		tailID  int64
		subject string
	}
	var sibs []sib
	for rows.Next() {
		var tid int64
		var did sql.NullInt64
		var sub, dstatus string
		if err := rows.Scan(&tid, &did, &sub, &dstatus); err != nil {
			rows.Close()
			return nil, err
		}
		tail := tid
		if did.Valid && dstatus != model.TaskStatusDone && dstatus != model.TaskStatusCancelled {
			tail = did.Int64
		}
		sibs = append(sibs, sib{tailID: tail, subject: sub})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var added []model.Dependency
	for _, sb := range sibs {
		dep, err := s.AddDependency(taskID, model.AddDependencyRequest{
			DepKind: model.DepKindTask,
			DepID:   sb.tailID,
			Source:  model.DepSourceOrchestrator,
			Reason:  fmt.Sprintf("Waits for started %s task", sb.subject),
		})
		if errors.Is(err, ErrCycle) {
			continue
		}
		if err != nil {
			return nil, err
		}
		added = append(added, dep)
	}
	return added, nil
}

// removeCrossProjectLoopDeps drops outgoing edges from a cancelled loop task to other projects'
// loop tasks so cancelling readitsoon does not leave readitsoon/major blocked forever.
func (s *Store) removeCrossProjectLoopDeps(cancelledTaskID int64) error {
	_, err := s.db.Exec(`DELETE FROM task_dependencies
		WHERE dep_kind='task' AND dep_id=?
		  AND EXISTS (SELECT 1 FROM loop_tasks WHERE task_id=? OR deploy_task_id=?)
		  AND task_id IN (SELECT task_id FROM loop_tasks WHERE task_id IS NOT NULL)
		  AND COALESCE((SELECT project_id FROM tasks WHERE id=task_dependencies.task_id), -1) !=
		      COALESCE((SELECT project_id FROM tasks WHERE id=?), -2)`,
		cancelledTaskID, cancelledTaskID, cancelledTaskID, cancelledTaskID)
	return err
}
```
(Add `"claudio/internal/lifecycle"` to imports in `internal/store/loops.go`.)

In `internal/store/fire.go`:
1. In `fireCollect`, immediately after `sm.FireCtx(ctx, t, o.Args)` succeeds and before `after, err := s.GetTask(id)`:
```go
	if t == lifecycle.Approve || t == lifecycle.Release {
		cur, err := s.GetTask(id)
		if err != nil {
			return model.Task{}, nil, err
		}
		if cur.Status == model.TaskStatusQueued {
			if _, err := s.wireOpenLoopSiblings(id); err != nil {
				return model.Task{}, nil, err
			}
		}
	}
```
2. In `fireHooks.OnCancelled`, add:
```go
	if err := h.tx.removeCrossProjectLoopDeps(h.before.ID); err != nil {
		return err
	}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/store -v -run 'TestAddLoopTask|TestLoopMajorTaskWaits'`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/store/loops.go internal/store/fire.go internal/store/loops_test.go
git commit -m "feat(store): add add_loop_task deduplication, create-anyway, and sibling wait wiring"
```

---

### Task 8: Server HTTP API Routes, WebSocket Events, and 1-Minute Scheduler Loop

**Files:**
- Create: `internal/api/loops.go`
- Create: `internal/api/loops_test.go`
- Modify: `internal/api/api.go:50-75`, `internal/api/api.go:130-150`
- Modify: `internal/api/transitions.go:115-135`
- Modify: `internal/api/tasks.go:295-330`
- Modify: `cmd/claudio-server/main.go:75-85`

- [ ] **Step 1: Write failing API + WebSocket + concurrency tests in `internal/api/loops_test.go`**

Create `internal/api/loops_test.go`:

```go
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func newLoopServer(t *testing.T) (*Server, *httptest.Server, *time.Time) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "loops.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	t.Cleanup(func() { st.Close() })
	s := &Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return s, ts, &now
}

func doReq(t *testing.T, method, url string, body any) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestLoopsCRUDAndWebSocketEvents(t *testing.T) {
	_, ts, _ := newLoopServer(t)

	// Connect WS subscriber.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + ts.URL[4:] + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	readEvent := func(wantType string) model.Event {
		t.Helper()
		for {
			var ev model.Event
			if err := wsjson.Read(ctx, conn, &ev); err != nil {
				t.Fatalf("read ws waiting for %s: %v", wantType, err)
			}
			if ev.Type == wantType {
				return ev
			}
		}
	}

	// POST /api/loops -> 200 + loop.updated.
	resp := doReq(t, "POST", ts.URL+"/api/loops", model.CreateLoopRequest{
		Name:    "Sentry investigations",
		Trigger: model.LoopTriggerEvent,
		App:     "daisolar-chat",
		Prompt:  "Investigate {{issue_id}}",
	})
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("POST /api/loops status = %d", resp.StatusCode)
	}
	var created model.Loop
	json.NewDecoder(resp.Body).Decode(&created)
	if created.Slug != "sentry-investigations" {
		t.Fatalf("slug = %q", created.Slug)
	}
	ev := readEvent("loop.updated")
	if ev.Loop == nil || ev.Loop.Slug != created.Slug {
		t.Fatalf("ws loop.updated = %+v", ev)
	}

	// GET /api/loops lists it; GET /api/loops/{slug} returns LoopDetail.
	getResp, err := http.Get(ts.URL + "/api/loops")
	if err != nil || getResp.StatusCode != 200 {
		t.Fatalf("GET /api/loops = %v", err)
	}
	var list []model.Loop
	json.NewDecoder(getResp.Body).Decode(&list)
	getResp.Body.Close()
	if len(list) != 1 || list[0].Slug != created.Slug {
		t.Fatalf("list = %+v", list)
	}

	// PATCH /api/loops/{slug} updates name + publishes loop.updated.
	newName := "Sentry"
	patchResp := doReq(t, "PATCH", ts.URL+"/api/loops/"+created.Slug, model.UpdateLoopRequest{Name: &newName})
	patchResp.Body.Close()
	if patchResp.StatusCode != 200 {
		t.Fatalf("PATCH status = %d", patchResp.StatusCode)
	}
	ev = readEvent("loop.updated")
	if ev.Loop == nil || ev.Loop.Name != "Sentry" {
		t.Fatalf("ws after patch = %+v", ev)
	}

	// DELETE /api/loops/{slug} -> 204 + loop.deleted; GET returns 404.
	delResp := doReq(t, "DELETE", ts.URL+"/api/loops/"+created.Slug, nil)
	delResp.Body.Close()
	if delResp.StatusCode != 204 {
		t.Fatalf("DELETE status = %d", delResp.StatusCode)
	}
	ev = readEvent("loop.deleted")
	if ev.Loop == nil || ev.Loop.Slug != created.Slug || ev.Loop.DeletedAt == nil {
		t.Fatalf("ws loop.deleted = %+v", ev)
	}
	missResp, _ := http.Get(ts.URL + "/api/loops/" + created.Slug)
	missResp.Body.Close()
	if missResp.StatusCode != 404 {
		t.Fatalf("GET deleted loop status = %d, want 404", missResp.StatusCode)
	}
}

func TestLoopEventsConcurrentAndDrainOnComplete(t *testing.T) {
	_, ts, _ := newLoopServer(t)

	resp := doReq(t, "POST", ts.URL+"/api/loops", model.CreateLoopRequest{
		Name:    "Sentry",
		Trigger: model.LoopTriggerEvent,
		App:     "daisolar-chat",
		Prompt:  "Issue {{issue_id}}",
	})
	resp.Body.Close()

	// Fire two distinct events concurrently: exactly one starts, one waits.
	var wg sync.WaitGroup
	results := make([]model.LoopEventResponse, 2)
	for i, issue := range []string{"101", "202"} {
		wg.Add(1)
		go func(idx int, id string) {
			defer wg.Done()
			r := doReq(t, "POST", ts.URL+"/api/loops/sentry/events", model.LoopEventRequest{
				Key: "k-" + id, Subject: id, Vars: map[string]string{"issue_id": id},
			})
			defer r.Body.Close()
			if r.StatusCode != 200 {
				t.Errorf("event %s status = %d", id, r.StatusCode)
			}
			json.NewDecoder(r.Body).Decode(&results[idx])
		}(i, issue)
	}
	wg.Wait()

	var startedTaskID int64
	startedCount, waitingCount := 0, 0
	for _, r := range results {
		switch r.Result {
		case model.LoopEventResultStarted:
			startedCount++
			startedTaskID = *r.TaskID
		case model.LoopEventResultWaiting:
			waitingCount++
		}
	}
	if startedCount != 1 || waitingCount != 1 {
		t.Fatalf("concurrent results = %+v, want 1 started and 1 waiting", results)
	}

	// Complete & merge the started task via HTTP transitions -> marks it seen AND starts waiting event.
	doReq(t, "POST", fmt.Sprintf("%s/api/tasks/%d/transitions/claim", ts.URL, startedTaskID),
		model.TransitionRequest{Actor: "runner", RunnerMachine: "pc", TmuxSession: "s1"}).Body.Close()
	doReq(t, "POST", fmt.Sprintf("%s/api/tasks/%d/transitions/complete", ts.URL, startedTaskID),
		model.TransitionRequest{Actor: "agent", Summary: "Done"}).Body.Close()
	doReq(t, "POST", fmt.Sprintf("%s/api/tasks/%d/transitions/merged", ts.URL, startedTaskID),
		model.TransitionRequest{Actor: "runner"}).Body.Close()

	// Check GET /api/loops/sentry: both runs are now started (second drained from waiting).
	dResp, _ := http.Get(ts.URL + "/api/loops/sentry")
	defer dResp.Body.Close()
	var detail model.LoopDetail
	json.NewDecoder(dResp.Body).Decode(&detail)
	if len(detail.Runs) != 2 || detail.Runs[0].Status != model.LoopRunStarted || detail.Runs[1].Status != model.LoopRunStarted {
		t.Fatalf("runs after drain = %+v", detail.Runs)
	}

	// Check /api/task-views: first run (created nothing) was marked viewed.
	vResp, _ := http.Get(ts.URL + "/api/task-views")
	defer vResp.Body.Close()
	var views model.TaskViews
	json.NewDecoder(vResp.Body).Decode(&views)
	if len(views.Viewed) != 1 || views.Viewed[0] != startedTaskID {
		t.Fatalf("views = %+v, want [%d]", views, startedTaskID)
	}
}

func TestPostLoopTasksForbiddenForNonLoopTask(t *testing.T) {
	_, ts, _ := newLoopServer(t)
	r := doReq(t, "POST", ts.URL+"/api/loops/tasks", model.AddLoopTaskRequest{
		CallerTaskID: 999, App: "readitsoon", Title: "T", Prompt: "P", Subject: "readitsoon", Fingerprint: "a@1",
	})
	defer r.Body.Close()
	if r.StatusCode != 403 {
		t.Fatalf("status = %d, want 403", r.StatusCode)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/api -run 'TestLoopsCRUD|TestLoopEventsConcurrent|TestPostLoopTasks'`
Expected: FAIL (`404` on `/api/loops`).

- [ ] **Step 3: Create `internal/api/loops.go` and wire routes, hooks, and background scheduler**

Create `internal/api/loops.go`:

```go
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

const (
	defaultLoopTickInterval = time.Minute
	defaultLoopRunsLimit    = 50
	maxLoopRunsLimit        = 200
)

func (s *Server) listLoops(w http.ResponseWriter, r *http.Request) {
	ls, err := s.Store.ListLoops()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ls)
}

func (s *Server) createLoop(w http.ResponseWriter, r *http.Request) {
	var req model.CreateLoopRequest
	if !readJSON(w, r, &req) {
		return
	}
	lp, err := s.Store.CreateLoop(req)
	switch {
	case errors.Is(err, store.ErrSlugExists):
		writeErr(w, 409, err.Error())
	case errors.Is(err, store.ErrInvalidLoop):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "loop.updated", Loop: &lp})
		writeJSON(w, 200, lp)
	}
}

func (s *Server) getLoop(w http.ResponseWriter, r *http.Request) {
	limit := defaultLoopRunsLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeErr(w, 400, "bad limit")
			return
		}
		limit = min(n, maxLoopRunsLimit)
	}
	detail, err := s.Store.GetLoopDetail(r.PathValue("slug"), limit)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, detail)
	}
}

func (s *Server) updateLoop(w http.ResponseWriter, r *http.Request) {
	var req model.UpdateLoopRequest
	if !readJSON(w, r, &req) {
		return
	}
	lp, err := s.Store.UpdateLoop(r.PathValue("slug"), req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidLoop):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		// Re-enabling an event loop may unblock waiting events immediately.
		if lp.Enabled && lp.Trigger == model.LoopTriggerEvent {
			if started, _, derr := s.Store.DrainWaitingRuns(lp.ID); derr != nil {
				log.Printf("drain waiting runs for loop %s: %v", lp.Slug, derr)
			} else if started != nil {
				s.Hub.Publish(model.Event{Type: "task.created", Task: started})
				if fresh, gerr := s.Store.GetLoop(lp.Slug); gerr == nil {
					lp = fresh
				}
			}
		}
		s.Hub.Publish(model.Event{Type: "loop.updated", Loop: &lp})
		writeJSON(w, 200, lp)
	}
}

func (s *Server) deleteLoop(w http.ResponseWriter, r *http.Request) {
	lp, err := s.Store.DeleteLoop(r.PathValue("slug"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "loop.deleted", Loop: &lp})
		w.WriteHeader(204)
	}
}

func (s *Server) runLoopNow(w http.ResponseWriter, r *http.Request) {
	var req model.RunLoopRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, 400, "bad json: "+err.Error())
		return
	}
	res, err := s.Store.RunLoopNow(r.PathValue("slug"), req)
	var openErr *store.LoopOpenError
	switch {
	case errors.As(err, &openErr):
		writeJSON(w, 409, model.LoopOpenConflict{
			Error:      openErr.Error(),
			OpenRunID:  openErr.OpenRunID,
			OpenTaskID: openErr.OpenTaskID,
		})
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidLoop), errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.created", Task: &res.Task})
		s.publishLoopBySlug(r.PathValue("slug"))
		writeJSON(w, 200, res)
	}
}

func (s *Server) postLoopEvent(w http.ResponseWriter, r *http.Request) {
	var req model.LoopEventRequest
	if !readJSON(w, r, &req) {
		return
	}
	slug := r.PathValue("slug")
	res, createdTask, err := s.Store.HandleLoopEvent(slug, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidLoop), errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		if createdTask != nil {
			s.Hub.Publish(model.Event{Type: "task.created", Task: createdTask})
		}
		if res.Result != model.LoopEventResultDuplicate {
			s.publishLoopBySlug(slug)
		}
		writeJSON(w, 200, res)
	}
}

func (s *Server) postLoopTask(w http.ResponseWriter, r *http.Request) {
	var req model.AddLoopTaskRequest
	if !readJSON(w, r, &req) {
		return
	}
	res, fx, err := s.Store.AddLoopTask(req)
	switch {
	case errors.Is(err, store.ErrNotLoopRunTask):
		writeErr(w, 403, err.Error())
	case errors.Is(err, store.ErrInvalidTask), errors.Is(err, store.ErrInvalidProject):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.publishAddLoopTaskEffects(fx)
		writeJSON(w, 200, res)
	}
}

func (s *Server) createLoopTaskAnyway(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	res, fx, err := s.Store.CreateLoopTaskAnyway(r.PathValue("slug"), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrAlreadyCreated):
		writeErr(w, 409, err.Error())
	case errors.Is(err, store.ErrInvalidTask), errors.Is(err, store.ErrInvalidProject):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.publishAddLoopTaskEffects(fx)
		writeJSON(w, 200, res)
	}
}

func (s *Server) publishAddLoopTaskEffects(fx store.AddLoopTaskEffects) {
	for i := range fx.CreatedTasks {
		s.Hub.Publish(model.Event{Type: "task.created", Task: &fx.CreatedTasks[i]})
	}
	for i := range fx.UpdatedTasks {
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &fx.UpdatedTasks[i]})
	}
	for i := range fx.CreatedDeps {
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &fx.CreatedDeps[i]})
	}
	if fx.LoopID > 0 {
		s.publishLoopByID(fx.LoopID)
	}
}

func (s *Server) publishLoopBySlug(slug string) {
	if lp, err := s.Store.GetLoop(slug); err == nil {
		s.Hub.Publish(model.Event{Type: "loop.updated", Loop: &lp})
	}
}

func (s *Server) publishLoopByID(id int64) {
	if lp, err := s.Store.GetLoopByID(id); err == nil {
		s.Hub.Publish(model.Event{Type: "loop.updated", Loop: &lp})
	}
}

// afterTaskChanged runs loop side effects when a task transitions: marks empty finished runs
// as seen, drains waiting events on terminal transitions, and publishes loop.updated.
func (s *Server) afterTaskChanged(task model.Task) {
	fx, err := s.Store.OnLoopTaskChanged(task.ID, task.Status)
	if err != nil {
		log.Printf("loop hook for task %d: %v", task.ID, err)
		return
	}
	if fx.LoopID == 0 {
		return
	}
	if fx.MarkedSeen {
		v := model.TaskViews{Viewed: []int64{task.ID}, Opened: []int64{}}
		s.Hub.Publish(model.Event{Type: "task_views.updated", TaskViews: &v})
	}
	if fx.StartedTask != nil {
		s.Hub.Publish(model.Event{Type: "task.created", Task: fx.StartedTask})
	}
	s.publishLoopByID(fx.LoopID)
}

// afterLoopRunTaskDeleted drains waiting events if a loop run's task was deleted.
func (s *Server) afterLoopRunTaskDeleted(loopID int64) {
	if loopID == 0 {
		return
	}
	started, _, err := s.Store.DrainWaitingRuns(loopID)
	if err != nil {
		log.Printf("drain waiting runs after task delete (loop %d): %v", loopID, err)
		return
	}
	if started != nil {
		s.Hub.Publish(model.Event{Type: "task.created", Task: started})
	}
	s.publishLoopByID(loopID)
}

// TickLoops runs one scheduler tick and publishes any resulting task/loop events.
func (s *Server) TickLoops() error {
	res, err := s.Store.TickLoops()
	if err != nil {
		return err
	}
	for i := range res.CreatedTasks {
		s.Hub.Publish(model.Event{Type: "task.created", Task: &res.CreatedTasks[i]})
	}
	for _, id := range res.UpdatedLoopIDs {
		s.publishLoopByID(id)
	}
	return nil
}

// RunLoops ticks immediately on startup and then once every LoopTickInterval (default 1 minute)
// until ctx is cancelled.
func (s *Server) RunLoops(ctx context.Context) {
	interval := s.LoopTickInterval
	if interval <= 0 {
		interval = defaultLoopTickInterval
	}
	if err := s.TickLoops(); err != nil {
		log.Printf("tick loops: %v", err)
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.TickLoops(); err != nil {
				log.Printf("tick loops: %v", err)
			}
		}
	}
}
```

Wire into existing files:
1. `internal/api/api.go`:
   - Add `LoopTickInterval time.Duration` to `Server` struct.
   - In `Handler()`, register:
```go
	mux.HandleFunc("GET /api/loops", s.listLoops)
	mux.HandleFunc("POST /api/loops", s.createLoop)
	mux.HandleFunc("POST /api/loops/tasks", s.postLoopTask)
	mux.HandleFunc("GET /api/loops/{slug}", s.getLoop)
	mux.HandleFunc("PATCH /api/loops/{slug}", s.updateLoop)
	mux.HandleFunc("DELETE /api/loops/{slug}", s.deleteLoop)
	mux.HandleFunc("POST /api/loops/{slug}/run", s.runLoopNow)
	mux.HandleFunc("POST /api/loops/{slug}/events", s.postLoopEvent)
	mux.HandleFunc("POST /api/loops/{slug}/tasks/{id}/create-anyway", s.createLoopTaskAnyway)
```
2. `internal/api/transitions.go`:
   - In `fireTask`, right after `s.notifyTrigger(t, task)`:
```go
	s.afterTaskChanged(task)
```
3. `internal/api/tasks.go`:
   - In `deleteTask`, right before `task, effects, err := s.Store.DeleteTaskEffects(id, expected)`:
```go
	loopID, _ := s.Store.LoopIDForTask(id)
```
   - And in the `default:` branch before `w.WriteHeader(204)`:
```go
		s.afterLoopRunTaskDeleted(loopID)
```
4. `cmd/claudio-server/main.go`:
   - Right after `go srv.ReleaseHolds(context.Background())`:
```go
	go srv.RunLoops(context.Background())
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/api -v -run 'TestLoopsCRUD|TestLoopEventsConcurrent|TestPostLoopTasks'`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/api/api.go internal/api/loops.go internal/api/loops_test.go internal/api/transitions.go internal/api/tasks.go cmd/claudio-server/main.go
git commit -m "feat(api): add /api/loops routes, WebSocket events, and scheduler loop"
```

---

### Task 9: `add_loop_task` MCP Agent Tool in `claudio-proxy`

**Files:**
- Create: `internal/proxy/loops.go`
- Create: `internal/proxy/loops_test.go`
- Modify: `internal/proxy/tools.go:150-190`

- [ ] **Step 1: Write failing MCP tests in `internal/proxy/loops_test.go`**

Create `internal/proxy/loops_test.go`:

```go
package proxy

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/api"
	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newLoopHarness(t *testing.T, taskID *int64) (*store.Store, *mcp.ClientSession) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "proxy-loops.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&api.Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	c := &Client{
		BaseURL:    srv.URL,
		HTTP:       srv.Client(),
		MaxBackoff: 100 * time.Millisecond,
		Session:    model.Session{ID: "loop-sess", Machine: "pc", Cwd: "/c/server"},
		TaskID:     taskID,
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(server, c, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})

	ct, st2 := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, st2, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	sess, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	return st, sess
}

func TestAddLoopTaskRequiresLoopRunSession(t *testing.T) {
	_, sess := newLoopHarness(t, nil)
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "add_loop_task",
		Arguments: map[string]any{
			"app": "readitsoon", "title": "Update", "prompt": "p",
			"subject": "readitsoon", "fingerprint": "rails@8.1.1",
		},
	})
	if err == nil && !res.IsError {
		t.Fatal("expected error without CLAUDIO_TASK_ID")
	}
}

func TestAddLoopTaskToolLifecycle(t *testing.T) {
	st, _ := newLoopHarness(t, nil)
	lp, err := st.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule:  &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:       "server",
		Prompt:    "Check apps",
		TaskModel: "sonnet",
	})
	if err != nil {
		t.Fatal(err)
	}
	runRes, err := st.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimTask(runRes.Task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "r1"}); err != nil {
		t.Fatal(err)
	}

	// Build a proxy connected to the same store/server with c.TaskID = &runRes.Task.ID.
	srv := httptest.NewServer((&api.Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)
	c := &Client{
		BaseURL: srv.URL, HTTP: srv.Client(), MaxBackoff: 100 * time.Millisecond,
		Session: model.Session{ID: "run-sess", Machine: "pc", Cwd: "/c/server"},
		TaskID:  &runRes.Task.ID,
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(server, c, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	ct, st2 := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), st2, nil); err != nil {
		t.Fatal(err)
	}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })

	call := func(args map[string]any) AddLoopTaskOutput {
		t.Helper()
		res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "add_loop_task", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("add_loop_task failed: %v, %+v", err, res)
		}
		var out AddLoopTaskOutput
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. created
	out1 := call(map[string]any{
		"app": "readitsoon", "title": "Update readitsoon", "prompt": "Update rails",
		"deploy_prompt": "Deploy readitsoon", "subject": "readitsoon", "fingerprint": "rails@8.1.1",
	})
	if out1.Result != model.AddLoopTaskCreated || out1.TaskID == nil || out1.DeployTaskID == nil {
		t.Fatalf("out1 = %+v", out1)
	}

	// 2. exists (same fingerprint)
	out2 := call(map[string]any{
		"app": "readitsoon", "title": "Update readitsoon", "prompt": "Update rails",
		"subject": "readitsoon", "fingerprint": "rails@8.1.1",
	})
	if out2.Result != model.AddLoopTaskExists {
		t.Fatalf("out2 = %+v", out2)
	}

	// 3. updated (different fingerprint while unstarted)
	out3 := call(map[string]any{
		"app": "readitsoon", "title": "Update readitsoon", "prompt": "Update rails 8.1.2",
		"deploy_prompt": "Deploy 8.1.2", "subject": "readitsoon", "fingerprint": "rails@8.1.2",
	})
	if out3.Result != model.AddLoopTaskUpdated {
		t.Fatalf("out3 = %+v", out3)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/proxy -run 'TestAddLoopTask'`
Expected: FAIL to compile (`undefined: AddLoopTaskOutput`).

- [ ] **Step 3: Create `internal/proxy/loops.go` and register it in `internal/proxy/tools.go`**

Create `internal/proxy/loops.go`:

```go
package proxy

import (
	"context"
	"fmt"
	"strings"

	"claudio/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// AddLoopTaskInput is the add_loop_task MCP tool argument.
type AddLoopTaskInput struct {
	App            string `json:"app" jsonschema:"app the task works in: the name of its repo folder in ~/c"`
	Title          string `json:"title" jsonschema:"short title for the task and its project"`
	Prompt         string `json:"prompt" jsonschema:"complete self-contained prompt for the task"`
	DeployPrompt   string `json:"deploy_prompt,omitempty" jsonschema:"optional prompt for the project's deploy task; omit when no deploy is needed"`
	Subject        string `json:"subject" jsonschema:"deduplication key that must not have two open tasks, such as readitsoon or readitsoon/major"`
	Fingerprint    string `json:"fingerprint" jsonschema:"exact change identifier, such as a sorted list of package@version"`
	NeedsApproval  bool   `json:"needs_approval,omitempty" jsonschema:"true when the task must wait for user approval instead of running automatically"`
	ApprovalReason string `json:"approval_reason,omitempty" jsonschema:"why the task needs approval (required when needs_approval is true); becomes the task's first line"`
}

// AddLoopTaskOutput is the add_loop_task MCP tool result.
type AddLoopTaskOutput struct {
	Result       string `json:"result"`
	TaskID       *int64 `json:"task_id,omitempty"`
	DeployTaskID *int64 `json:"deploy_task_id,omitempty"`
	ProjectID    *int64 `json:"project_id,omitempty"`
	Message      string `json:"message,omitempty"`
}

const addLoopTaskDescription = `Create or update a task on behalf of the currently running Claudio loop.
Only a loop run's own session may call this tool. Use a stable subject (for example "readitsoon" or "readitsoon/major") to prevent duplicate open tasks, and a fingerprint representing the exact target change (for example sorted "package@version" pairs).
Results: "created" (new project and task, plus optional deploy task), "updated" (replaced the prompt of an open unstarted task with a new fingerprint), "exists" (an open task already covers this subject and is started or has the same fingerprint), or "already_tried" (this exact subject and fingerprint was already tried before).`

func registerLoopTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{Name: "add_loop_task", Description: addLoopTaskDescription},
		func(ctx context.Context, req *mcp.CallToolRequest, in AddLoopTaskInput) (*mcp.CallToolResult, AddLoopTaskOutput, error) {
			out, err := addLoopTask(ctx, c, in)
			return nil, out, err
		})
}

func addLoopTask(ctx context.Context, c *Client, in AddLoopTaskInput) (AddLoopTaskOutput, error) {
	if c.TaskID == nil || *c.TaskID <= 0 {
		return AddLoopTaskOutput{}, fmt.Errorf("add_loop_task may only be called from a loop run's own session (no CLAUDIO_TASK_ID set)")
	}
	res, err := c.AddLoopTask(ctx, model.AddLoopTaskRequest{
		CallerTaskID:   *c.TaskID,
		App:            strings.TrimSpace(in.App),
		Title:          strings.TrimSpace(in.Title),
		Prompt:         strings.TrimSpace(in.Prompt),
		DeployPrompt:   strings.TrimSpace(in.DeployPrompt),
		Subject:        strings.TrimSpace(in.Subject),
		Fingerprint:    strings.TrimSpace(in.Fingerprint),
		NeedsApproval:  in.NeedsApproval,
		ApprovalReason: strings.TrimSpace(in.ApprovalReason),
	})
	if err != nil {
		return AddLoopTaskOutput{}, err
	}
	return AddLoopTaskOutput{
		Result:       res.Result,
		TaskID:       res.TaskID,
		DeployTaskID: res.DeployTaskID,
		ProjectID:    res.ProjectID,
		Message:      res.Message,
	}, nil
}

// AddLoopTask posts a loop-generated task to POST /api/loops/tasks.
func (c *Client) AddLoopTask(ctx context.Context, req model.AddLoopTaskRequest) (model.AddLoopTaskResponse, error) {
	var out model.AddLoopTaskResponse
	_, err := c.do(ctx, "POST", "/api/loops/tasks", req, &out)
	return out, err
}
```

In `internal/proxy/tools.go`, at the end of `Register`:
```go
	registerReviewTools(s, c)
	registerLoopTools(s, c)
```

- [ ] **Step 4: Run proxy tests to verify they pass**

Run: `go test ./internal/proxy -v -run 'TestAddLoopTask'`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/proxy/loops.go internal/proxy/loops_test.go internal/proxy/tools.go
git commit -m "feat(proxy): register add_loop_task MCP tool for loop run sessions"
```

---

### Task 10: Full Verification Suite

**Files:**
- Verify all packages across the repository (`cmd/...`, `internal/...`)

- [ ] **Step 1: Run full Go test suite and vet**

Run: `go vet ./... && go test ./...`
Expected: PASS across every package with zero failures, including `internal/model/runs_test.go`, `internal/api/stats_test.go`, `internal/store/migrate_test.go`, `internal/store/runs_test.go`, `internal/runner/...`, and `internal/proxy/...`.

- [ ] **Step 2: Run race detector on loop concurrency paths**

Run: `go test -race ./internal/model ./internal/store ./internal/api ./internal/proxy ./internal/runner -run 'TestLoop|TestAddLoopTask|TestTaskOwn|TestHandleLoopEvent|TestTickLoops|TestRunLoopNow'`
Expected: PASS with zero race warnings.

- [ ] **Step 3: Check git status**

Run: `git status --short`
Expected: clean working tree (empty output).
