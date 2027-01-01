# Recurring Loops: Task Attribution & Orchestrator Usage Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every task and every orchestrator pass knows which loop run it comes from, the runner saves the usage of every pass, and old Sentry investigations can be attached to their loop.

**Architecture:** `tasks` gets `loop_run_id` and `loop_part`, filled in one place (`insertTaskWithStatus`) from a source task that the client or the server names. `orchestrate_jobs` gets `loop_run_id` when it is queued, and a pass hands it, or that of the draft it replaces, to the tasks it makes. The runner reads a pass's usage when its agent ends and sends it to the new table `orchestrator_runs`.

**Tech Stack:** Go (`net/http`, `modernc.org/sqlite`, MCP Go SDK), Swift 6 (`ClaudioCore`, Swift Testing).

---

## Scope & Neighbouring Plans

**In scope:** spec sections 7.2, 7.3 and 7.6, and from 7.5 only `tasks.loop_run_id` and `loop_part`, `orchestrator_runs`, `source_task_id` on the two routes, `PUT /api/orchestrate/jobs/{id}/runs` and `POST /api/loops/{slug}/attach`.

**Needs first:** `docs/superpowers/plans/2027-01-01-recurring-loops-1.md`, implemented and merged. This plan uses its tables (`loops`, `loop_runs`, `loop_tasks`) and functions.

**Out of scope, for the statistics plans:** `weekly_limit_readings`, `weekly_limits`, `PUT /api/runner/weekly-limits`, prices and weights, `GET /api/stats*` and its filters, `GET /api/stats/loops*`, and everything on screen.

**How to read the changes:** new files are given whole. Changes to existing files are unified diffs against the code with plan 1 and the earlier tasks of this plan applied. Place them by their context, since line numbers may have moved. All the code was compiled and its tests were run on a copy of the repo with plan 1's server code applied.

**Problems in plan 1's text.** If its implementation already solved them in another way, keep that one. The diffs here do not touch these lines.

- `strPtr` (in `internal/store/settings_test.go`) and `doReq` (in `internal/api/tasks_test.go`) already exist, so its tests must not declare them again. `internal/api/loops_test.go` then does not need `bytes`.
- `FireOpts{Error: …}` does not exist. It is `FireOpts{Args: lifecycle.Args{Error: …}}`, and `tasks_test.go` must import `lifecycle`.
- `LoopDetail` embeds `Loop`, whose `MarshalJSON` is promoted, so `runs` is lost from the JSON. Embed `type plain Loop` in the struct that is written.
- `TestAddLoopTaskAllResultsAndAuth` cancels a task in `needs_review`, which the lifecycle refuses. Set the task to `running` first.
- `go vet` reports `dResp` and `vResp` in `internal/api/loops_test.go`: check the error before using the response.

---

## Shared Contracts Reference (for the statistics plans)

### 1. Tasks

| Column | JSON on `Task` | Meaning |
|---|---|---|
| `tasks.loop_run_id INTEGER` (NULL for a normal task) | `loop_run_id` | `loop_runs.id`. The loop is `loop_runs.loop_id`, also for a deleted loop |
| `tasks.loop_part TEXT NOT NULL DEFAULT ''` | `loop_part` | `run`, `created`, `follow_up`, or `''` |

- Partial index `tasks_loop_run_id`.
- Constants in `internal/model/loops.go`: `LoopPartRun`, `LoopPartCreated`, `LoopPartFollowUp`, `LoopPartPlanning`. `planning` is never stored: it is the part of every row of `orchestrator_runs`.
- `loop_run_id` is not `loop_id`. Plan 1's `Task.LoopID` and `Task.LoopSlug` are set only on a run's own task. `Task.LoopRunID` is also set on created and follow-up tasks, in any app.
- Both are read only. `loop_run_id` and `loop_part` in a request are ignored.

To get the usage of the tasks of a loop:

```sql
SELECT r.loop_id, t.loop_part, SUM(u.input_tokens), SUM(u.output_tokens)
FROM task_run_usage u
JOIN task_runs tr ON tr.id = u.run_id
JOIN tasks t ON t.id = tr.task_id
JOIN loop_runs r ON r.id = t.loop_run_id
GROUP BY r.loop_id, t.loop_part;
```

### 2. Orchestrator passes

- `orchestrate_jobs.loop_run_id INTEGER`, JSON `loop_run_id` on `OrchestrateJob`: the loop run of what queued the job. It is not always that of the pass. **Statistics must use `orchestrator_runs.loop_run_id`.**
- `orchestrator_runs`: `id, job_id, app, loop_run_id, attempt, agent, source, source_ref, model_requested, effort_requested, model, effort, input_tokens, output_tokens, thinking_tokens, cache_read_tokens, cache_write_tokens, api_calls, subagents, peak_context_tokens, context_window, cost_usd, cost_source, api_duration_ms, started_at, ended_at, complete, collected_at`. Times are Unix milliseconds. Unique on `(job_id, source_ref)`, with indexes `orchestrator_runs_started` and `orchestrator_runs_loop_run`.
- `orchestrator_run_usage`: `run_id, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, api_calls, peak_context_tokens, cost_usd`, with key `(run_id, model)`, like `task_run_usage`.
- `loop_run_id` is NULL for a pass outside any loop. Such passes are stored too, because every pass enters the totals of Statistics.
- `app` is stored in the row. `job_id` may name a job that is gone, so never use an inner join with `orchestrate_jobs`.
- One row is one agent session. A job that ran again has several, numbered by `attempt`. Failed passes have rows too; whether a pass failed is in `orchestrate_jobs.status`.
- With source `claude-result`, `peak_context_tokens` is 0, `api_calls` is the number of turns, and the rows per model have 0 in both.
- Go: `model.OrchestratorRun`, `model.PassSources`, `model.RunSourceClaudeResult`, `Store.UpsertOrchestratorRuns(jobID, runs)`, `Store.ListOrchestratorRuns(jobID)`.

### 3. Routes

| Route | Body | Answer |
|---|---|---|
| `POST /api/tasks` | New optional `source_task_id` (integer) | The task, with `loop_run_id` and `loop_part` |
| `POST /api/apps/{app}/orchestrate` | New optional `source_task_id` | The job, with `loop_run_id` |
| `PUT /api/orchestrate/jobs/{id}/runs` | `{"runs": [TaskRun, …]}` | 200 with all the job's sessions (`[OrchestratorRun]`: `job_id`, `app`, `loop_run_id` and the fields of a `TaskRun`, without `task_id`). 404 unknown job, 422 no runs, `none` or an invalid run |
| `POST /api/loops/{slug}/attach` | `{"tasks": [{"task_id": 1319, "subject": "7922990008", "event_key": "…"}]}`; `subject` and `event_key` optional | 200 `{"attached": 1, "runs": [LoopRun, …]}`. 404 unknown loop or task, 409 a task of another loop run, 422 an empty or repeated list. All or nothing. Repeating it changes nothing |

A `source_task_id` that is unknown or has no loop run is ignored.

### 4. Which loop run a pass and its tasks get

| What the pass has | Loop run of its tasks | Loop run of its usage |
|---|---|---|
| Only a draft to place | The draft's | The draft's |
| A document, a request or feedback | The job's | The job's |
| Both | The job's, and the draft's for those with `from_draft` | The job's, else the draft's |

### 5. Where each row of the 7.2 table is done

| Row | Task |
|---|---|
| The run itself | 1, and 7 for old ones |
| `add_loop_task` and its deploy task; a draft that a later run updates | 1 |
| A follow-up from the app or the connector | 2 (server), 8 (connector), 9 (app) |
| **Fix this problem** and the merge-conflict fix | 2, 9 |
| `add_to_queue` and `orchestrate_app` in a session | 2, 3, 8 |
| A revision after feedback; the tasks from an approved document | 2; 3 and 4 |
| Tasks made from any of these drafts, and the deploy task added for them | 4 |

---

## File Structure

| File | Responsibility |
|---|---|
| `internal/store/loop_source.go` (new) | Which loop run a new task, a job or a revision belongs to, and the backfill |
| `internal/store/orchestrator_runs.go` (new) | Tables and store of the usage of passes |
| `internal/store/loop_attach.go` (new) | Attaching existing tasks to a loop |
| `internal/runner/passusage.go` (new) | Reading the usage of a pass from Claude or agy, and sending it |
| `internal/usage/paths.go` | `FindClaudePrompt`, next to the other transcript searches |
| `internal/store/tasks.go`, `loops.go`, `projects.go`, `project_revision.go`, `orchestrate.go`, `runs.go` | Call the above where tasks, jobs and runs are written |
| `internal/api/api.go`, `loops.go`, `runs.go` | The two new routes |
| `internal/proxy`, `internal/mcpremote`, `cmd/claudio`, `ios/Sources/ClaudioCore` | Name the source task |

---

### Task 1: Loop run and part on tasks

**Files:**
- Create: `internal/store/loop_source.go`
- Modify: `internal/model/loops.go`
- Modify: `internal/model/model.go`
- Modify: `internal/store/loops.go`
- Modify: `internal/store/tasks.go`
- Test (create): `internal/store/loop_source_test.go`

Two columns on `tasks` and one place that fills them: `insertTaskWithStatus`, through which every new task goes. The task of a run is inserted before its `loop_runs` row exists, so the four places that start a run call `linkRunTask` right after they insert that row, before they read the task again.

- [ ] **Step 1: Write the failing tests**

Create `internal/store/loop_source_test.go`:

```go
package store

import (
	"testing"
	"time"

	"claudio/internal/model"
)

// startLoopRun creates an enabled schedule loop called name and starts a run of it by hand. The
// run's task is running.
func startLoopRun(t *testing.T, s *Store, name string) (model.Loop, model.Task) {
	t.Helper()
	lp, err := s.CreateLoop(model.CreateLoopRequest{Name: name, Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check the apps"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatalf("run now: %+v, %v", res, err)
	}
	setStatus(t, s, res.Task.ID, model.TaskStatusRunning)
	return lp, res.Task
}

// wantLoop checks the loop run and part a task is stored with; run 0 means none.
func wantLoop(t *testing.T, s *Store, taskID, run int64, part string) {
	t.Helper()
	got, err := s.GetTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	var have int64
	if got.LoopRunID != nil {
		have = *got.LoopRunID
	}
	if have != run || got.LoopPart != part {
		t.Errorf("task %d %q: loop run %d part %q, want %d %q", taskID, got.Title, have, got.LoopPart, run, part)
	}
}

func TestRunTasksAndCreatedTasksCarryTheirLoopRun(t *testing.T) {
	s, now := newStore(t)
	lp, task := startLoopRun(t, s, "App updates")
	if task.LoopRunID == nil || task.LoopPart != model.LoopPartRun || task.LoopID == nil {
		t.Fatalf("run now returned %+v", task)
	}
	run1 := *task.LoopRunID
	wantLoop(t, s, task.ID, run1, model.LoopPartRun)

	add := func(caller int64, fingerprint string) model.AddLoopTaskResponse {
		t.Helper()
		res, _, err := s.AddLoopTask(model.AddLoopTaskRequest{CallerTaskID: caller, App: "readitsoon", Title: "Update readitsoon",
			Prompt: "Update it", DeployPrompt: "Deploy it", Subject: "readitsoon", Fingerprint: fingerprint})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	first := add(task.ID, "rails@8.1.1")
	wantLoop(t, s, *first.TaskID, run1, model.LoopPartCreated)
	wantLoop(t, s, *first.DeployTaskID, run1, model.LoopPartCreated)

	// A later run that updates the open task takes it over.
	setStatus(t, s, task.ID, model.TaskStatusDone)
	*now = now.Add(time.Hour)
	second, err := s.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatalf("second run: %+v, %v", second, err)
	}
	setStatus(t, s, second.Task.ID, model.TaskStatusRunning)
	updated := add(second.Task.ID, "rails@8.1.2")
	if updated.Result != model.AddLoopTaskUpdated || *updated.TaskID != *first.TaskID {
		t.Fatalf("updated: %+v", updated)
	}
	run2 := *second.Task.LoopRunID
	wantLoop(t, s, *first.TaskID, run2, model.LoopPartCreated)
	wantLoop(t, s, *first.DeployTaskID, run2, model.LoopPartCreated)
	wantLoop(t, s, task.ID, run1, model.LoopPartRun)
}

func TestScheduledEventAndDrainedRunsMarkTheirTask(t *testing.T) {
	s, now := newStore(t)
	sched, err := s.CreateLoop(model.CreateLoopRequest{Name: "Nightly", Trigger: model.LoopTriggerSchedule,
		Schedule: &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9}, App: "server", Prompt: "Check"})
	if err != nil {
		t.Fatal(err)
	}
	*now = sched.NextRunAt.Add(time.Minute)
	if _, err := s.TickLoops(); err != nil {
		t.Fatal(err)
	}
	ev, err := s.CreateLoop(model.CreateLoopRequest{Name: "Sentry", Trigger: model.LoopTriggerEvent,
		App: "chat", Prompt: "Investigate {{issue_id}}"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1", "2"} {
		if _, _, err := s.HandleLoopEvent(ev.Slug, model.LoopEventRequest{Key: "k" + id, Subject: id, Vars: map[string]string{"issue_id": id}}); err != nil {
			t.Fatal(err)
		}
	}
	tasks, err := s.ListTasks("", "")
	if err != nil || len(tasks) != 2 {
		t.Fatalf("want the scheduled and the first event task, got %+v, %v", tasks, err)
	}
	// The second event waits; it starts once the first one's task is done.
	setStatus(t, s, tasks[1].ID, model.TaskStatusDone)
	if _, _, err := s.DrainWaitingRuns(ev.ID); err != nil {
		t.Fatal(err)
	}
	if tasks, err = s.ListTasks("", ""); err != nil || len(tasks) != 3 {
		t.Fatalf("after the drain: %+v, %v", tasks, err)
	}
	for i, want := range []int64{sched.ID, ev.ID, ev.ID} {
		if tasks[i].LoopRunID == nil || tasks[i].LoopPart != model.LoopPartRun || *tasks[i].LoopID != want {
			t.Errorf("task %d: %+v", tasks[i].ID, tasks[i])
		}
	}
}

func TestBackfillMarksTheTasksOfOldRuns(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	res, _, err := s.AddLoopTask(model.AddLoopTaskRequest{CallerTaskID: task.ID, App: "readitsoon", Title: "Update", Prompt: "p",
		DeployPrompt: "d", Subject: "readitsoon", Fingerprint: "a"})
	if err != nil {
		t.Fatal(err)
	}
	other := addTask(t, s, model.CreateTaskRequest{})
	if _, err := s.db.Exec(`UPDATE tasks SET loop_run_id=NULL, loop_part=''`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time changes nothing
		if err := s.backfillLoopRuns(); err != nil {
			t.Fatal(err)
		}
		wantLoop(t, s, task.ID, *task.LoopRunID, model.LoopPartRun)
		wantLoop(t, s, *res.TaskID, *task.LoopRunID, model.LoopPartCreated)
		wantLoop(t, s, *res.DeployTaskID, *task.LoopRunID, model.LoopPartCreated)
		wantLoop(t, s, other.ID, 0, "")
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/store -run 'RunTasksAndCreated|ScheduledEventAndDrained|BackfillMarks'
```

Expected: FAIL. The package does not build: `got.LoopRunID undefined (type model.Task has no field or method LoopRunID)`.

- [ ] **Step 3: Add the fields and constants**

Change `internal/model/loops.go`:

```diff
--- a/internal/model/loops.go
+++ b/internal/model/loops.go
@@ -44,6 +44,12 @@ const (
 	LoopTaskOutcomeCreated      = "created"
 	LoopTaskOutcomeAlreadyTried = "already_tried"
 
+	// How a task or an orchestrator pass belongs to its loop run (Task.LoopPart).
+	LoopPartRun      = "run"       // the run's own task
+	LoopPartCreated  = "created"   // made with add_loop_task, its deploy task included
+	LoopPartFollowUp = "follow_up" // later work that came from a task of the run
+	LoopPartPlanning = "planning"  // orchestrator passes only, never a task
+
 	// MaxLoopVarLength caps each event/manual variable value (runes) because it goes into a prompt.
 	MaxLoopVarLength = 200
 
```

Change `internal/model/model.go`:

```diff
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -421,6 +421,11 @@ type Task struct {
 	// LoopID and LoopSlug are read-only, set when this task IS a loop run's own task.
 	LoopID   *int64 `json:"loop_id,omitempty"`
 	LoopSlug string `json:"loop_slug,omitempty"`
+	// LoopRunID is the loop run this task comes from, and LoopPart how (LoopPart*): nil and "" for
+	// a normal task. Read only: the server sets both when it creates the task, whatever app it is in.
+	// Unlike LoopID, they are also set on the tasks a run created and on follow-up work.
+	LoopRunID *int64 `json:"loop_run_id,omitempty"`
+	LoopPart  string `json:"loop_part,omitempty"`
 }
 
 // AwaitsApproval reports whether the task waits on the user's approval to run (approving the
@@ -706,6 +711,10 @@ type CreateTaskRequest struct {
 	FixesTaskID int64  `json:"fixes_task_id,omitempty"`
 	Model       string `json:"model,omitempty"`
 	Effort      string `json:"effort,omitempty"`
+	// LoopRunID and LoopPart are what the server itself decided about the new task's loop run.
+	// No client can send them.
+	LoopRunID int64  `json:"-"`
+	LoopPart  string `json:"-"`
 }
 
 // CreateProjectRequest is what the store needs to start a project.
```

- [ ] **Step 4: Write what decides the loop run**

`migrateLoops` runs the backfill on every start. It only touches rows with no `loop_run_id`, so it is free after the first time.

Create `internal/store/loop_source.go`:

```go
package store

import (
	"fmt"

	"claudio/internal/model"
)

// Which loop run a task or an orchestrator pass belongs to. It follows only from where the work
// came from, which is said when the work is created (a source task, a document's publisher, the
// draft a pass places). Waiting for a loop task, or sharing its project, is not belonging.

// loopOfNewTask returns the loop_run_id and loop_part that a new task is stored with.
func (s *Store) loopOfNewTask(req model.CreateTaskRequest) (run any, part string, err error) {
	if req.LoopRunID == 0 {
		return nil, "", nil
	}
	return req.LoopRunID, req.LoopPart, nil
}

// linkRunTask marks task id as the own task of the loop run that names it.
func (s *Store) linkRunTask(id int64) error {
	_, err := s.db.Exec(`UPDATE tasks SET loop_part=?,
		loop_run_id=(SELECT r.id FROM loop_runs r WHERE r.task_id=tasks.id) WHERE id=?`, model.LoopPartRun, id)
	return err
}

// backfillLoopRuns marks the tasks of loop runs started before tasks had loop_run_id: each run's
// own task, and what it made with add_loop_task. It changes nothing the second time.
func (s *Store) backfillLoopRuns() error {
	if _, err := s.db.Exec(`UPDATE tasks SET loop_part=?,
		loop_run_id=(SELECT r.id FROM loop_runs r WHERE r.task_id=tasks.id)
		WHERE loop_run_id IS NULL AND id IN (SELECT task_id FROM loop_runs WHERE task_id IS NOT NULL)`, model.LoopPartRun); err != nil {
		return fmt.Errorf("backfill tasks.loop_run_id of runs: %w", err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET loop_part=?,
		loop_run_id=(SELECT lt.loop_run_id FROM loop_tasks lt WHERE tasks.id IN (lt.task_id, lt.deploy_task_id) ORDER BY lt.id DESC LIMIT 1)
		WHERE loop_run_id IS NULL AND id IN (SELECT task_id FROM loop_tasks WHERE task_id IS NOT NULL
			UNION SELECT deploy_task_id FROM loop_tasks WHERE deploy_task_id IS NOT NULL)`, model.LoopPartCreated); err != nil {
		return fmt.Errorf("backfill tasks.loop_run_id of created tasks: %w", err)
	}
	return nil
}
```

- [ ] **Step 5: Store and read the columns**

The column has no `REFERENCES loop_runs`, because `addTaskColumns` runs before `migrateLoops` creates that table.

Change `internal/store/tasks.go`:

```diff
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -176,6 +176,8 @@ func (s *Store) addTaskColumns() error {
 		{"commits", "TEXT NOT NULL DEFAULT '[]'"},      // JSON []string; model.Task.Commits, set by OnDone
 		{"task_model", "TEXT NOT NULL DEFAULT ''"},     // model.Task.Model: configured per-task Claude model override
 		{"task_effort", "TEXT NOT NULL DEFAULT ''"},    // model.Task.Effort: configured per-task effort override
+		{"loop_run_id", "INTEGER"},                     // model.Task.LoopRunID; see loop_source.go
+		{"loop_part", "TEXT NOT NULL DEFAULT ''"},      // model.LoopPart*
 	} {
 		if cols[c.name] {
 			continue
@@ -188,6 +190,9 @@ func (s *Store) addTaskColumns() error {
 	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS tasks_project_id ON tasks(project_id)`); err != nil {
 		return fmt.Errorf("index tasks.project_id: %w", err)
 	}
+	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS tasks_loop_run_id ON tasks(loop_run_id) WHERE loop_run_id IS NOT NULL`); err != nil {
+		return fmt.Errorf("index tasks.loop_run_id: %w", err)
+	}
 	if _, err := s.db.Exec(revisionTriggers); err != nil {
 		return fmt.Errorf("revision triggers: %w", err)
 	}
@@ -374,8 +379,12 @@ func (s *Store) insertTaskWithStatus(req model.CreateTaskRequest, needsOrchestra
 		status = first
 	}
 	now := s.Now().UnixMilli()
-	res, err := s.db.Exec(`INSERT INTO tasks(app, project_id, kind, plan_path, title, prompt, status, orchestrator_needed, task_model, task_effort, created_at)
-		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, req.App, req.ProjectID, req.Kind, req.PlanPath, req.Title, req.Prompt, status, needsOrchestrator, req.Model, req.Effort, now)
+	loopRun, loopPart, err := s.loopOfNewTask(req)
+	if err != nil {
+		return model.Task{}, err
+	}
+	res, err := s.db.Exec(`INSERT INTO tasks(app, project_id, kind, plan_path, title, prompt, status, orchestrator_needed, task_model, task_effort, loop_run_id, loop_part, created_at)
+		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, req.App, req.ProjectID, req.Kind, req.PlanPath, req.Title, req.Prompt, status, needsOrchestrator, req.Model, req.Effort, loopRun, loopPart, now)
 	if err != nil {
 		return model.Task{}, err
 	}
@@ -1019,7 +1028,7 @@ func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
 	rows, err := s.db.Query(`SELECT t.id, t.revision, t.app, t.project_id, COALESCE(tp.title, ''), t.kind, t.plan_path, t.title, t.prompt, t.status, t.prev_status, t.hold_until, t.orchestrator_needed, t.app_confirmed,
 		t.orchestrator_error, t.runner_machine, t.worktree_path, t.branch, t.tmux_session,
 		t.summary, t.error, t.created_at, t.started_at, t.completed_at,
-		t.approval_status, t.approval_note, t.approved_at, t.agent, t.model, t.model_observed, t.account, t.task_model, t.task_effort, t.priority, t.forced, `+placementOrder+`, `+beingPlaced+`, t.commits, `+taskImagesJSON+`,
+		t.approval_status, t.approval_note, t.approved_at, t.agent, t.model, t.model_observed, t.account, t.task_model, t.task_effort, t.loop_run_id, t.loop_part, t.priority, t.forced, `+placementOrder+`, `+beingPlaced+`, t.commits, `+taskImagesJSON+`,
 		EXISTS(SELECT 1 FROM questions q WHERE q.task_id=t.id AND q.status='open' AND q.deleted_at IS NULL),
 		COALESCE(tp.approved, 0), `+revisionReviewOf("t.id")+`, lr.loop_id, COALESCE(lp.slug, '')
 		FROM tasks t LEFT JOIN projects tp ON tp.id=t.project_id LEFT JOIN loop_runs lr ON lr.task_id=t.id LEFT JOIN loops lp ON lp.id=lr.loop_id `+where, args...)
@@ -1032,12 +1041,12 @@ func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
 		var t model.Task
 		var created int64
 		var commits, images string
-		var projectID, started, completed, holdUntil, approved, revisionReview, loopID sql.NullInt64
+		var projectID, started, completed, holdUntil, approved, revisionReview, loopID, loopRunID sql.NullInt64
 		var waiting, projectApproved bool
 		if err := rows.Scan(&t.ID, &t.Revision, &t.App, &projectID, &t.ProjectTitle, &t.Kind, &t.PlanPath, &t.Title, &t.Prompt, &t.Status, &t.PrevStatus, &holdUntil, &t.OrchestratorNeeded, &t.AppConfirmed,
 			&t.OrchestratorError, &t.RunnerMachine, &t.WorktreePath, &t.Branch, &t.TmuxSession,
 			&t.Summary, &t.Error, &created, &started, &completed, &t.ApprovalStatus, &t.ApprovalNote, &approved,
-			&t.Agent, &t.ModelRequested, &t.ModelObserved, &t.Account, &t.Model, &t.Effort, &t.Priority, &t.Forced, &t.PlacementOrder, &t.BeingPlaced, &commits, &images, &waiting, &projectApproved, &revisionReview, &loopID, &t.LoopSlug); err != nil {
+			&t.Agent, &t.ModelRequested, &t.ModelObserved, &t.Account, &t.Model, &t.Effort, &loopRunID, &t.LoopPart, &t.Priority, &t.Forced, &t.PlacementOrder, &t.BeingPlaced, &commits, &images, &waiting, &projectApproved, &revisionReview, &loopID, &t.LoopSlug); err != nil {
 			return nil, err
 		}
 		if err := json.Unmarshal([]byte(commits), &t.Commits); err != nil {
@@ -1052,6 +1061,7 @@ func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
 		t.CreatedAt = time.UnixMilli(created)
 		t.HoldUntil = millis(holdUntil)
 		t.LoopID = nullPtr(loopID)
+		t.LoopRunID = nullPtr(loopRunID)
 		t.ApprovedAt = millis(approved)
 		if started.Valid {
 			tm := time.UnixMilli(started.Int64)
```

- [ ] **Step 6: Mark run tasks and created tasks**

The four `linkRunTask` calls are in `RunLoopNow`, `tickOneScheduleLoop`, `HandleLoopEvent` and `DrainWaitingRuns`. The rest is in `addLoopTaskInTx`.

Change `internal/store/loops.go`:

```diff
--- a/internal/store/loops.go
+++ b/internal/store/loops.go
@@ -90,7 +90,7 @@ func (s *Store) migrateLoops() error {
 	if _, err := s.db.Exec(loopSchema); err != nil {
 		return fmt.Errorf("loop schema: %w", err)
 	}
-	return nil
+	return s.backfillLoopRuns()
 }
 
 func validateLoopFields(name, trigger string, sched *model.LoopSchedule, app, prompt, mdl, taskMdl string) (normSched *model.LoopSchedule, err error) {
@@ -683,6 +683,9 @@ func (s *Store) RunLoopNow(slug string, req model.RunLoopRequest) (model.RunLoop
 		}
 		runID, _ := res.LastInsertId()
 		// Re-read task so read-only LoopID/LoopSlug are populated.
+		if err := tx.linkRunTask(task.ID); err != nil {
+			return err
+		}
 		task, err = tx.GetTask(task.ID)
 		if err != nil {
 			return err
@@ -814,6 +817,9 @@ func (s *Store) tickOneScheduleLoop(loopID int64) (*model.Task, bool, error) {
 					lp.ID, model.LoopCauseSchedule, schedMS, model.LoopRunStarted, task.ID, nowMS, nowMS); err != nil {
 					return err
 				}
+				if err := tx.linkRunTask(task.ID); err != nil {
+					return err
+				}
 				task, err = tx.GetTask(task.ID)
 				if err != nil {
 					return err
@@ -997,6 +1003,9 @@ func (s *Store) HandleLoopEvent(slug string, req model.LoopEventRequest) (model.
 			return err
 		}
 		id, _ := r.LastInsertId()
+		if err := tx.linkRunTask(task.ID); err != nil {
+			return err
+		}
 		task, err = tx.GetTask(task.ID)
 		if err != nil {
 			return err
@@ -1066,6 +1075,9 @@ func (s *Store) DrainWaitingRuns(loopID int64) (*model.Task, bool, error) {
 				model.LoopRunStarted, task.ID, nowMS, waitID); err != nil {
 				return err
 			}
+			if err := tx.linkRunTask(task.ID); err != nil {
+				return err
+			}
 			task, err = tx.GetTask(task.ID)
 			if err != nil {
 				return err
@@ -1287,6 +1299,11 @@ func (s *Store) addLoopTaskInTx(lp model.Loop, runID int64, req model.AddLoopTas
 		if _, err := s.db.Exec(`UPDATE tasks SET title=?, prompt=? WHERE id=?`, req.Title, finalPrompt, mainTask.ID); err != nil {
 			return model.AddLoopTaskResponse{}, err
 		}
+		// The work is now this run's.
+		if _, err := s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id IN (?, ?)`,
+			runID, model.LoopPartCreated, mainTask.ID, openDeployID); err != nil {
+			return model.AddLoopTaskResponse{}, err
+		}
 		if mainTask.ProjectID != nil {
 			if _, err := s.db.Exec(`UPDATE projects SET title=?, approved=? WHERE id=?`, req.Title, !req.NeedsApproval, *mainTask.ProjectID); err != nil {
 				return model.AddLoopTaskResponse{}, err
@@ -1343,6 +1360,8 @@ func (s *Store) addLoopTaskInTx(lp model.Loop, runID int64, req model.AddLoopTas
 				Title:     finalTaskTitle,
 				Prompt:    req.DeployPrompt,
 				Model:     lp.TaskModel,
+				LoopRunID: runID,
+				LoopPart:  model.LoopPartCreated,
 			}, false, firstStatus)
 			if err != nil {
 				return model.AddLoopTaskResponse{}, err
@@ -1429,6 +1448,8 @@ func (s *Store) addLoopTaskInTx(lp model.Loop, runID int64, req model.AddLoopTas
 		Title:     req.Title,
 		Prompt:    formatLoopTaskPrompt(req.Prompt, req.NeedsApproval, req.ApprovalReason),
 		Model:     lp.TaskModel,
+		LoopRunID: runID,
+		LoopPart:  model.LoopPartCreated,
 	}, false, firstStatus)
 	if err != nil {
 		return model.AddLoopTaskResponse{}, err
@@ -1444,6 +1465,8 @@ func (s *Store) addLoopTaskInTx(lp model.Loop, runID int64, req model.AddLoopTas
 			Title:     finalTaskTitle,
 			Prompt:    req.DeployPrompt,
 			Model:     lp.TaskModel,
+			LoopRunID: runID,
+			LoopPart:  model.LoopPartCreated,
 		}, false, firstStatus)
 		if err != nil {
 			return model.AddLoopTaskResponse{}, err
```

- [ ] **Step 7: Run the tests and see them pass**

```bash
go vet ./internal/model ./internal/store
go test ./internal/store ./internal/model
```

Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add internal/model/loops.go internal/model/model.go internal/store/loop_source.go internal/store/loop_source_test.go internal/store/loops.go internal/store/tasks.go
git commit -m "feat: store the loop run and part of each task"
```

### Task 2: `source_task_id` on new tasks

**Files:**
- Modify: `internal/model/model.go`
- Modify: `internal/store/autofix.go`
- Modify: `internal/store/loop_source.go`
- Modify: `internal/store/review_decide.go`
- Test (create): `internal/api/loop_source_test.go`
- Test: `internal/store/loop_source_test.go`

A request names the task the work comes from, and the server copies that task's loop run. A source that does not exist, or has no loop run, is ignored: statistics never block a task. `fixes_task_id` counts as the source when `source_task_id` is missing, so **Fix this problem** is right even from an app that was not updated.

The two tasks that the server makes by itself, the merge-conflict fix and the document revision, name their source too.

- [ ] **Step 1: Write the failing tests**

Create `internal/api/loop_source_test.go`:

```go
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
}
```

Change `internal/store/loop_source_test.go`:

```diff
--- a/internal/store/loop_source_test.go
+++ b/internal/store/loop_source_test.go
@@ -142,3 +142,69 @@ func TestBackfillMarksTheTasksOfOldRuns(t *testing.T) {
 		wantLoop(t, s, other.ID, 0, "")
 	}
 }
+
+func TestASourceTaskPassesItsLoopRunOn(t *testing.T) {
+	s, _ := newStore(t)
+	_, task := startLoopRun(t, s, "App updates")
+	run := *task.LoopRunID
+	plain := addTask(t, s, model.CreateTaskRequest{})
+
+	// Another app's task belongs to the run too.
+	follow := addTask(t, s, model.CreateTaskRequest{App: "claudio", SourceTaskID: task.ID})
+	wantLoop(t, s, follow.ID, run, model.LoopPartFollowUp)
+	wantLoop(t, s, addTask(t, s, model.CreateTaskRequest{SourceTaskID: follow.ID}).ID, run, model.LoopPartFollowUp)
+	wantLoop(t, s, addTask(t, s, model.CreateTaskRequest{SourceTaskID: plain.ID}).ID, 0, "")
+	wantLoop(t, s, addTask(t, s, model.CreateTaskRequest{SourceTaskID: 9999}).ID, 0, "")
+
+	// Waiting for a loop task is not coming from it.
+	waiting := addTask(t, s, model.CreateTaskRequest{})
+	if _, _, err := s.AddUserDependency(waiting.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: task.ID}); err != nil {
+		t.Fatal(err)
+	}
+	wantLoop(t, s, waiting.ID, 0, "")
+}
+
+func TestFixTasksJoinTheLoopRunOfWhatTheyFix(t *testing.T) {
+	s, _ := newStore(t)
+	_, task := startLoopRun(t, s, "App updates")
+	run := *task.LoopRunID
+
+	// By hand, from an app that does not send source_task_id yet.
+	failed := addTask(t, s, model.CreateTaskRequest{SourceTaskID: task.ID})
+	setStatus(t, s, failed.ID, model.TaskStatusNeedsReview)
+	if _, err := s.db.Exec(`UPDATE tasks SET error='boom' WHERE id=?`, failed.ID); err != nil {
+		t.Fatal(err)
+	}
+	fix, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "fix", FixesTaskID: failed.ID})
+	if err != nil {
+		t.Fatal(err)
+	}
+	wantLoop(t, s, fix.ID, run, model.LoopPartFollowUp)
+
+	// By the server, after a merge conflict.
+	orig := completingTask(t, s, "Add widgets")
+	if _, err := s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, run, model.LoopPartCreated, orig.ID); err != nil {
+		t.Fatal(err)
+	}
+	created := mergeFailed(t, s, orig.ID, conflictErr)
+	if len(created) != 1 {
+		t.Fatalf("created %d tasks", len(created))
+	}
+	wantLoop(t, s, created[0].ID, run, model.LoopPartFollowUp)
+}
+
+func TestReviewRevisionTasksJoinTheLoopRunOfThePublisher(t *testing.T) {
+	s, _ := newStore(t)
+	_, task := startLoopRun(t, s, "App updates")
+	r, publisher := reviewWithTask(t, s, model.TaskStatusDone)
+	if _, err := s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, *task.LoopRunID, model.LoopPartCreated, publisher.ID); err != nil {
+		t.Fatal(err)
+	}
+	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "shorter"), func(model.Review) (model.CreateTaskRequest, error) {
+		return model.CreateTaskRequest{App: "claudio", Title: "Revise a.md", Prompt: "Revise it"}, nil
+	})
+	if err != nil || got.RevisionTaskID == nil {
+		t.Fatalf("decide: %+v, %v", got, err)
+	}
+	wantLoop(t, s, *got.RevisionTaskID, *task.LoopRunID, model.LoopPartFollowUp)
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/store ./internal/api -run 'SourceTask|FixTasksJoin|ReviewRevisionTasksJoin'
```

Expected: FAIL. `internal/store` does not build (`unknown field SourceTaskID in struct literal of type model.CreateTaskRequest`) and `TestTheSourceTaskIsReadFromTheRequests` fails in `internal/api`, because the task has no loop run.

- [ ] **Step 3: Add the request field**

Change `internal/model/model.go`:

```diff
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -711,8 +711,12 @@ type CreateTaskRequest struct {
 	FixesTaskID int64  `json:"fixes_task_id,omitempty"`
 	Model       string `json:"model,omitempty"`
 	Effort      string `json:"effort,omitempty"`
+	// SourceTaskID is the task the new work comes from: the one it follows up, or the one whose
+	// session queued it. The new task joins that task's loop run, if it has one. Optional, and
+	// ignored when there is no such task; without it FixesTaskID is the source.
+	SourceTaskID int64 `json:"source_task_id,omitempty"`
 	// LoopRunID and LoopPart are what the server itself decided about the new task's loop run.
-	// No client can send them.
+	// They win over SourceTaskID and no client can send them.
 	LoopRunID int64  `json:"-"`
 	LoopPart  string `json:"-"`
 }
```

- [ ] **Step 4: Look the source up**

Change `internal/store/loop_source.go`:

```diff
--- a/internal/store/loop_source.go
+++ b/internal/store/loop_source.go
@@ -1,6 +1,8 @@
 package store
 
 import (
+	"database/sql"
+	"errors"
 	"fmt"
 
 	"claudio/internal/model"
@@ -10,12 +12,41 @@ import (
 // came from, which is said when the work is created (a source task, a document's publisher, the
 // draft a pass places). Waiting for a loop task, or sharing its project, is not belonging.
 
+// nullID stores a zero id as NULL.
+func nullID(id int64) any {
+	if id == 0 {
+		return nil
+	}
+	return id
+}
+
+// taskLoopRun returns the loop run task id belongs to, 0 when it has none or is gone.
+func (s *Store) taskLoopRun(id int64) (int64, error) {
+	var run sql.NullInt64
+	err := s.db.QueryRow(`SELECT loop_run_id FROM tasks WHERE id=?`, id).Scan(&run)
+	if err != nil && !errors.Is(err, sql.ErrNoRows) {
+		return 0, err
+	}
+	return run.Int64, nil
+}
+
 // loopOfNewTask returns the loop_run_id and loop_part that a new task is stored with.
 func (s *Store) loopOfNewTask(req model.CreateTaskRequest) (run any, part string, err error) {
-	if req.LoopRunID == 0 {
-		return nil, "", nil
+	id, part := req.LoopRunID, req.LoopPart
+	if id == 0 {
+		source := req.SourceTaskID
+		if source == 0 {
+			source = req.FixesTaskID
+		}
+		if id, err = s.taskLoopRun(source); err != nil {
+			return nil, "", err
+		}
+		part = model.LoopPartFollowUp
 	}
-	return req.LoopRunID, req.LoopPart, nil
+	if id == 0 {
+		part = ""
+	}
+	return nullID(id), part, nil
 }
 
 // linkRunTask marks task id as the own task of the loop run that names it.
```

- [ ] **Step 5: Name the source of the tasks the server makes**

Change `internal/store/autofix.go`:

```diff
--- a/internal/store/autofix.go
+++ b/internal/store/autofix.go
@@ -194,6 +194,8 @@ func (s *Store) createConflictFix(orig model.Task, strict bool) (*model.Task, st
 		App:    orig.App,
 		Title:  fmt.Sprintf("Fix merge conflict blocking task #%d", orig.ID),
 		Prompt: conflictFixPrompt(orig),
+
+		SourceTaskID: orig.ID,
 	}, false, model.TaskStatusQueued)
 	if err != nil {
 		return nil, "", err
```

Change `internal/store/review_decide.go`:

```diff
--- a/internal/store/review_decide.go
+++ b/internal/store/review_decide.go
@@ -154,6 +154,9 @@ func (s *Store) DecideReview(id int64, d model.ReviewDecision, revision func(mod
 			if req.App == "" {
 				req.App = r.App
 			}
+			if r.TaskID != nil {
+				req.SourceTaskID = *r.TaskID
+			}
 			// Straight to queued, bypassing the orchestrator (spec D2/D4): not a transition.
 			task, err := tx.insertTaskWithStatus(req, false, model.TaskStatusQueued)
 			if err != nil {
```

- [ ] **Step 6: Run the tests and see them pass**

```bash
go test ./internal/store
go test ./internal/api -run 'SourceTask|CreateTask|Task'
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/api/loop_source_test.go internal/model/model.go internal/store/autofix.go internal/store/loop_source.go internal/store/loop_source_test.go internal/store/review_decide.go
git commit -m "feat: new tasks join the loop run of their source task"
```

### Task 3: The loop run of an orchestrator job

**Files:**
- Modify: `internal/model/model.go`
- Modify: `internal/store/loop_source.go`
- Modify: `internal/store/orchestrate.go`
- Modify: `internal/store/project_revision.go`
- Test (create): `internal/store/loop_orchestrate_test.go`
- Test: `internal/api/loop_source_test.go`

The job keeps the loop run of what queued it, decided once, when the row is inserted. An approved document brings that of the task that published it. Feedback on a project counts only when all the live tasks of the project share one loop run.

`QueueOrchestrate` can return a job that is already queued. That job keeps what it has: it was queued for something else.

- [ ] **Step 1: Write the failing tests**

Change `internal/api/loop_source_test.go`:

```diff
--- a/internal/api/loop_source_test.go
+++ b/internal/api/loop_source_test.go
@@ -45,4 +45,9 @@ func TestTheSourceTaskIsReadFromTheRequests(t *testing.T) {
 	if task = decodeAs[model.Task](t, post(t, ts.URL+"/api/tasks", body), 200); task.LoopRunID != nil || task.LoopPart != "" {
 		t.Errorf("without a source: %+v", task)
 	}
+	job := decodeAs[model.OrchestrateJob](t, post(t, ts.URL+"/api/apps/claudio/orchestrate",
+		map[string]any{"summary": "Plan it", "source_task_id": run.Task.ID}), 200)
+	if job.LoopRunID == nil || *job.LoopRunID != want {
+		t.Errorf("job: %+v", job)
+	}
 }
```

Create `internal/store/loop_orchestrate_test.go`:

```go
package store

import (
	"testing"

	"claudio/internal/model"
)

// jobLoop returns the loop run a job is stored with, 0 for none.
func jobLoop(t *testing.T, s *Store, id int64) int64 {
	t.Helper()
	job, err := s.GetOrchestrateJob(id)
	if err != nil {
		t.Fatal(err)
	}
	if job.LoopRunID == nil {
		return 0
	}
	return *job.LoopRunID
}

func TestOnlyPlaces(t *testing.T) {
	for _, c := range []struct {
		job  model.OrchestrateJob
		want bool
	}{
		{model.OrchestrateJob{}, true},
		{model.OrchestrateJob{Summary: model.PlaceTasksSummary}, true},
		{model.OrchestrateJob{Summary: "Plan the search"}, false},
		{model.OrchestrateJob{DocumentPath: "docs/a.md"}, false},
		{model.OrchestrateJob{ProjectID: 3}, false},
	} {
		if got := c.job.OnlyPlaces(); got != c.want {
			t.Errorf("%+v: %v, want %v", c.job, got, c.want)
		}
	}
}

func TestAJobKeepsTheLoopRunOfWhatQueuedIt(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	run := *task.LoopRunID

	asked, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan it", SourceTaskID: task.ID})
	if err != nil || jobLoop(t, s, asked.ID) != run {
		t.Fatalf("asked by a loop task: %+v, %v", asked, err)
	}
	plain, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan that", SourceTaskID: 9999})
	if err != nil || jobLoop(t, s, plain.ID) != 0 {
		t.Fatalf("unknown source: %+v, %v", plain, err)
	}

	// An approved document: its publisher.
	r, publisher := reviewWithTask(t, s, model.TaskStatusDone)
	if _, err := s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, run, model.LoopPartCreated, publisher.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	var jobID int64
	if err := s.db.QueryRow(`SELECT id FROM orchestrate_jobs WHERE review_id=?`, r.ID).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	if got := jobLoop(t, s, jobID); got != run {
		t.Errorf("document job: loop run %d, want %d", got, run)
	}
}

func TestProjectFeedbackBelongsToALoopRunOnlyWhenTheWholeProjectDoes(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	run := *task.LoopRunID
	proj := newProject(t, s, "claudio", "Updates")
	feedback := func() int64 {
		t.Helper()
		job, _, err := s.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{Text: "Split it"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET status='done' WHERE id=?`, job.ID); err != nil {
			t.Fatal(err)
		}
		return jobLoop(t, s, job.ID)
	}
	in := func(source int64) model.Task {
		t.Helper()
		got, err := s.insertTask(model.CreateTaskRequest{App: "claudio", ProjectID: &proj.ID, Title: "T", Prompt: "p", SourceTaskID: source}, false)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	in(task.ID)
	in(task.ID)
	if got := feedback(); got != run {
		t.Errorf("all from the run: %d, want %d", got, run)
	}
	mine := in(0)
	if got := feedback(); got != 0 {
		t.Errorf("one task of the user's: %d, want none", got)
	}
	setStatus(t, s, mine.ID, model.TaskStatusCancelled)
	if got := feedback(); got != run {
		t.Errorf("that task cancelled: %d, want %d", got, run)
	}
}

func TestFeedbackOnARevisionKeepsTheLoopRun(t *testing.T) {
	f := newRevisionFixture(t)
	_, task := startLoopRun(t, f.s, "App updates")
	if _, err := f.s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, *task.LoopRunID, model.LoopPartFollowUp, f.info.ID); err != nil {
		t.Fatal(err)
	}
	f.decide(t, f.propose(t), model.ReviewDecisionChangesRequested, "Keep the check")
	var id int64
	if err := f.s.db.QueryRow(`SELECT MAX(id) FROM orchestrate_jobs`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if got := jobLoop(t, f.s, id); got != *task.LoopRunID {
		t.Errorf("feedback job: loop run %d, want %d", got, *task.LoopRunID)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/store ./internal/api -run 'OnlyPlaces|AJobKeeps|ProjectFeedbackBelongs|FeedbackOnARevision|SourceTask'
```

Expected: FAIL. Both packages fail to build: `job.LoopRunID undefined (type model.OrchestrateJob has no field or method LoopRunID)`.

- [ ] **Step 3: Add the fields and `OnlyPlaces`**

Change `internal/model/model.go`:

```diff
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -791,6 +791,10 @@ type RepointDependencyRequest struct {
 type OrchestrateRequest struct {
 	DocumentPath string `json:"document_path,omitempty"`
 	Summary      string `json:"summary,omitempty"`
+	// SourceTaskID is the task whose session asks for the pass. The pass's work joins that task's
+	// loop run, if it has one. Optional, and ignored when there is no such task or when the
+	// request returns a job that is already queued.
+	SourceTaskID int64 `json:"source_task_id,omitempty"`
 }
 
 // ProjectFeedbackRequest is the body of POST /api/projects/{id}/feedback.
@@ -826,6 +830,12 @@ const PlaceTasksSummary = "Place new tasks"
 // has no path, only its review.
 func (j OrchestrateJob) AttachesDocument() bool { return j.DocumentPath != "" || j.ReviewID != nil }
 
+// OnlyPlaces reports whether the pass has no work of its own and only places drafts, as in a job
+// the server queued for them or a plain request for a pass.
+func (j OrchestrateJob) OnlyPlaces() bool {
+	return !j.AttachesDocument() && j.ProjectID == 0 && (j.Summary == "" || j.Summary == PlaceTasksSummary)
+}
+
 // OrchestrateJob is one orchestrator pass in the server's queue, shared by every app.
 type OrchestrateJob struct {
 	ID            int64         `json:"id"`
@@ -856,8 +866,12 @@ type OrchestrateJob struct {
 	RevisionReviewID int64 `json:"revision_review_id,omitempty"`
 	// PlaceTaskID is the draft the pass places: the first in the user's order (PlacementOrder) when
 	// the job was claimed. 0 before that, and when none waited.
-	PlaceTaskID int64     `json:"place_task_id,omitempty"`
-	CreatedAt   time.Time `json:"created_at"`
+	PlaceTaskID int64 `json:"place_task_id,omitempty"`
+	// LoopRunID is the loop run of what queued the job: the task that published its document, the
+	// task whose session asked for it, or the follow-up or project its feedback is about. Nil when
+	// that has none. The draft the pass places has its own (Task.LoopRunID).
+	LoopRunID *int64    `json:"loop_run_id,omitempty"`
+	CreatedAt time.Time `json:"created_at"`
 }
 
 // AgentLoad is what counts against the server's cap on running agents: every task session
```

- [ ] **Step 4: Write the project rule**

Change `internal/store/loop_source.go`:

```diff
--- a/internal/store/loop_source.go
+++ b/internal/store/loop_source.go
@@ -12,6 +12,15 @@ import (
 // came from, which is said when the work is created (a source task, a document's publisher, the
 // draft a pass places). Waiting for a loop task, or sharing its project, is not belonging.
 
+// loopRunOfTask is the SQL for the loop run of the task whose id is its one argument; NULL when
+// there is no such task or it has none.
+const loopRunOfTask = `(SELECT loop_run_id FROM tasks WHERE id=?)`
+
+// loopRunOfProject is the SQL for the one loop run that every live task of the project whose id is
+// its one argument comes from; NULL when they have none, or not all the same.
+const loopRunOfProject = `(SELECT CASE WHEN COUNT(loop_run_id)=COUNT(*) AND COUNT(DISTINCT loop_run_id)=1 THEN MIN(loop_run_id) END
+	FROM tasks WHERE project_id=? AND status!='cancelled')`
+
 // nullID stores a zero id as NULL.
 func nullID(id int64) any {
 	if id == 0 {
@@ -49,6 +58,17 @@ func (s *Store) loopOfNewTask(req model.CreateTaskRequest) (run any, part string
 	return nullID(id), part, nil
 }
 
+// revisionLoopRun returns the loop run of the work that led to a project revision: the follow-up
+// whose information it carries or, for feedback on the whole project, the project's.
+func (s *Store) revisionLoopRun(rev model.ProjectRevision) (int64, error) {
+	if rev.InfoTaskID != 0 {
+		return s.taskLoopRun(rev.InfoTaskID)
+	}
+	var run sql.NullInt64
+	err := s.db.QueryRow(`SELECT `+loopRunOfProject, rev.ProjectID).Scan(&run)
+	return run.Int64, err
+}
+
 // linkRunTask marks task id as the own task of the loop run that names it.
 func (s *Store) linkRunTask(id int64) error {
 	_, err := s.db.Exec(`UPDATE tasks SET loop_part=?,
```

- [ ] **Step 5: Store it with every job**

Change `internal/store/orchestrate.go`:

```diff
--- a/internal/store/orchestrate.go
+++ b/internal/store/orchestrate.go
@@ -35,7 +35,7 @@ const jobColumns = `j.id, j.app, j.document_path, j.summary, j.status, j.claimed
 	COALESCE(j.place_task_id, 0),
 	COALESCE((SELECT pr.info_task_id FROM project_revisions pr WHERE pr.job_id=j.id), 0),
 	COALESCE(j.project_id, 0),
-	COALESCE((SELECT pr.review_id FROM project_revisions pr WHERE pr.job_id=j.id), 0), ` + hasEdits
+	COALESCE((SELECT pr.review_id FROM project_revisions pr WHERE pr.job_id=j.id), 0), ` + hasEdits + `, j.loop_run_id`
 
 // addOrchestrateColumns gives orchestrate_jobs its status and lease. It runs at every Open and
 // changes nothing the second time.
@@ -57,6 +57,7 @@ func (s *Store) addOrchestrateColumns() error {
 		{"turn", "INTEGER"},                           // place in the queue; NULL is the id (jobTurn)
 		{"place_task_id", "INTEGER"},                  // model.OrchestrateJob.PlaceTaskID, set by claimJob
 		{"project_id", "INTEGER"},                     // model.OrchestrateJob.ProjectID: feedback on a whole project
+		{"loop_run_id", "INTEGER"},                    // model.OrchestrateJob.LoopRunID
 	} {
 		if cols[c.name] {
 			continue
@@ -153,8 +154,9 @@ func (s *Store) findOrAddJob(app string, req model.OrchestrateRequest) (model.Or
 			return jobs[0], nil
 		}
 	}
-	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, document_path, summary, status, created_at) VALUES(?,?,?,'queued',?)`,
-		app, req.DocumentPath, req.Summary, s.Now().UnixMilli())
+	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, document_path, summary, status, created_at, loop_run_id)
+		VALUES(?,?,?,'queued',?,`+loopRunOfTask+`)`,
+		app, req.DocumentPath, req.Summary, s.Now().UnixMilli(), req.SourceTaskID)
 	if err != nil {
 		return model.OrchestrateJob{}, err
 	}
@@ -229,8 +231,9 @@ func (s *Store) QueueProjectFeedback(projectID int64, req model.ProjectFeedbackR
 		if err != nil {
 			return err
 		}
-		res, err := tx.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at, project_id) VALUES(?,?,'queued',?,?)`,
-			proj.App, req.Text, tx.Now().UnixMilli(), proj.ID)
+		res, err := tx.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at, project_id, loop_run_id)
+			VALUES(?,?,'queued',?,?,`+loopRunOfProject+`)`,
+			proj.App, req.Text, tx.Now().UnixMilli(), proj.ID, proj.ID)
 		if err != nil {
 			return err
 		}
@@ -295,9 +298,9 @@ func (s *Store) queueDocumentReview(r model.Review, note string) error {
 
 // queueReviewJob queues the job of an approved review; a second one for the same review is a no-op.
 func (s *Store) queueReviewJob(r model.Review, kind, docPath, summary string) error {
-	_, err := s.db.Exec(`INSERT OR IGNORE INTO orchestrate_jobs(app, document_kind, document_path, summary, status, created_at, review_id)
-		VALUES(?,?,?,?,'queued',?,?)`,
-		r.App, kind, docPath, summary, s.Now().UnixMilli(), r.ID)
+	_, err := s.db.Exec(`INSERT OR IGNORE INTO orchestrate_jobs(app, document_kind, document_path, summary, status, created_at, review_id, loop_run_id)
+		VALUES(?,?,?,?,'queued',?,?,`+loopRunOfTask+`)`,
+		r.App, kind, docPath, summary, s.Now().UnixMilli(), r.ID, r.TaskID)
 	return err
 }
 
@@ -601,12 +604,12 @@ func (s *Store) queryJobs(where string, args ...any) ([]model.OrchestrateJob, er
 	var out []model.OrchestrateJob
 	for rows.Next() {
 		var j model.OrchestrateJob
-		var claimed, lease, finished, review sql.NullInt64
+		var claimed, lease, finished, review, loopRun sql.NullInt64
 		var skipped string
 		var created int64
 		if err := rows.Scan(&j.ID, &j.App, &j.DocumentPath, &j.Summary, &j.Status, &j.ClaimedBy, &claimed,
 			&lease, &j.Error, &finished, &skipped, &review, &j.DocumentKind, &created, &j.PlaceTaskID, &j.InfoTaskID,
-			&j.ProjectID, &j.RevisionReviewID, &j.HasEdits); err != nil {
+			&j.ProjectID, &j.RevisionReviewID, &j.HasEdits, &loopRun); err != nil {
 			return nil, err
 		}
 		if skipped != "" {
@@ -615,6 +618,7 @@ func (s *Store) queryJobs(where string, args ...any) ([]model.OrchestrateJob, er
 			}
 		}
 		j.ClaimedAt, j.LeaseUntil, j.FinishedAt = millis(claimed), millis(lease), millis(finished)
+		j.LoopRunID = nullPtr(loopRun)
 		if review.Valid {
 			j.ReviewID = &review.Int64
 		}
```

Change `internal/store/project_revision.go`:

```diff
--- a/internal/store/project_revision.go
+++ b/internal/store/project_revision.go
@@ -696,8 +696,12 @@ The user's feedback:
 The proposal it is about:
 %s`, rev.ProjectID, r.ID, r.Title, rev.ProjectID, strings.TrimSpace(note), previous)
 	}
-	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at, project_id) VALUES(?,?,'queued',?,?)`,
-		r.App, summary, s.Now().UnixMilli(), projectID)
+	loopRun, err := s.revisionLoopRun(rev)
+	if err != nil {
+		return 0, err
+	}
+	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at, project_id, loop_run_id) VALUES(?,?,'queued',?,?,?)`,
+		r.App, summary, s.Now().UnixMilli(), projectID, nullID(loopRun))
 	if err != nil {
 		return 0, err
 	}
```

- [ ] **Step 6: Run the tests and see them pass**

```bash
go test ./internal/store
go test ./internal/api -run 'SourceTask|Orchestrate'
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/api/loop_source_test.go internal/model/model.go internal/store/loop_orchestrate_test.go internal/store/loop_source.go internal/store/orchestrate.go internal/store/project_revision.go
git commit -m "feat: orchestrator jobs keep the loop run of what queued them"
```

### Task 4: The loop run of the tasks a pass makes

**Files:**
- Modify: `docs/orchestrator-prompt.md`
- Modify: `internal/model/model.go`
- Modify: `internal/runner/orchestrator.go`
- Modify: `internal/store/project_revision.go`
- Modify: `internal/store/projects.go`
- Modify: `internal/store/tasks.go`
- Test: `internal/store/loop_orchestrate_test.go`

A pass gives each new task a loop run:

- It only places drafts (`OnlyPlaces`): that of the draft it replaces.
- It has a document or instructions: that of the job. A task that replaces a draft in the same pass says so with `from_draft`, a new optional field of the orchestrator's answer, and gets that of the draft.
- The deploy task the server adds to a project: that of the first task of the pass in the project that has one.
- New tasks of a project revision, and the deploy task after them: that of the follow-up whose information led to it, else that of the project.

`docs/orchestrator-prompt.md` holds a copy of the prompt, so it changes with it.

- [ ] **Step 1: Write the failing tests**

Change `internal/store/loop_orchestrate_test.go`:

```diff
--- a/internal/store/loop_orchestrate_test.go
+++ b/internal/store/loop_orchestrate_test.go
@@ -19,6 +19,21 @@ func jobLoop(t *testing.T, s *Store, id int64) int64 {
 	return *job.LoopRunID
 }
 
+// placeIn is a placement in a new project called title.
+func placeIn(title string) *model.Placement {
+	return &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: title, Reason: "new work"}
+}
+
+// applyPass applies a pass and fails the test when it is refused.
+func applyPass(t *testing.T, s *Store, req model.SuggestionsRequest) model.SuggestionsResult {
+	t.Helper()
+	res, err := s.ApplySuggestions("claudio", req)
+	if err != nil {
+		t.Fatal(err)
+	}
+	return res
+}
+
 func TestOnlyPlaces(t *testing.T) {
 	for _, c := range []struct {
 		job  model.OrchestrateJob
@@ -106,6 +121,75 @@ func TestProjectFeedbackBelongsToALoopRunOnlyWhenTheWholeProjectDoes(t *testing.
 	}
 }
 
+func TestAPlacedDraftKeepsItsLoopRun(t *testing.T) {
+	s, _ := newStore(t)
+	_, task := startLoopRun(t, s, "App updates")
+	run := *task.LoopRunID
+	draft := addTask(t, s, model.CreateTaskRequest{SourceTaskID: task.ID})
+	job, err := s.NextOrchestrateJob()
+	if err != nil || job == nil {
+		t.Fatalf("no job: %v", err)
+	}
+	startJob(t, s, job.ID)
+	res := applyPass(t, s, model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID, NewTasks: []model.SuggestedTask{
+		{ClientID: "a", Title: "A", Prompt: "do a", Placement: placeIn("Widgets")},
+		{ClientID: "b", Title: "B", Prompt: "do b", Placement: placeIn("Widgets")},
+	}})
+	if len(res.Tasks) < 2 {
+		t.Fatalf("tasks: %+v", res.Tasks)
+	}
+	tasks, err := s.ListTasks("", "")
+	if err != nil {
+		t.Fatal(err)
+	}
+	deploys := 0
+	for _, got := range tasks {
+		if got.ProjectID == nil || got.App != "claudio" {
+			continue
+		}
+		wantLoop(t, s, got.ID, run, model.LoopPartFollowUp)
+		if got.Kind == model.TaskKindDeploy {
+			deploys++
+		}
+	}
+	if deploys != 1 {
+		t.Errorf("%d deploy tasks, want the one the server adds", deploys)
+	}
+}
+
+func TestADocumentPassGivesItsOwnTasksTheDocumentsLoopRun(t *testing.T) {
+	s, _ := newStore(t)
+	_, one := startLoopRun(t, s, "App updates")
+	_, two := startLoopRun(t, s, "Sentry checks")
+	draft := addTask(t, s, model.CreateTaskRequest{SourceTaskID: two.ID})
+	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/a.md", SourceTaskID: one.ID})
+	if err != nil {
+		t.Fatal(err)
+	}
+	startJob(t, s, job.ID)
+	res := applyPass(t, s, model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID, NewTasks: []model.SuggestedTask{
+		{ClientID: "doc", Title: "From the document", Prompt: "p", Placement: placeIn("Document work")},
+		{ClientID: "draft", Title: "From the draft", Prompt: "p", FromDraft: true, Placement: placeIn("Draft work")},
+	}})
+	wantLoop(t, s, res.Tasks[0].ID, *one.LoopRunID, model.LoopPartFollowUp)
+	wantLoop(t, s, res.Tasks[1].ID, *two.LoopRunID, model.LoopPartFollowUp)
+}
+
+func TestARevisionsNewTasksJoinTheLoopRunOfItsInformation(t *testing.T) {
+	f := newRevisionFixture(t)
+	_, task := startLoopRun(t, f.s, "App updates")
+	if _, err := f.s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, *task.LoopRunID, model.LoopPartFollowUp, f.info.ID); err != nil {
+		t.Fatal(err)
+	}
+	f.decide(t, f.propose(t), model.ReviewDecisionApproved, "")
+	var id int64
+	if err := f.s.db.QueryRow(`SELECT id FROM tasks WHERE title='Pair the TV'`).Scan(&id); err != nil {
+		t.Fatal(err)
+	}
+	wantLoop(t, f.s, id, *task.LoopRunID, model.LoopPartFollowUp)
+	wantLoop(t, f.s, f.build.ID, 0, "") // an edited task stays what it was
+}
+
 func TestFeedbackOnARevisionKeepsTheLoopRun(t *testing.T) {
 	f := newRevisionFixture(t)
 	_, task := startLoopRun(t, f.s, "App updates")
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/store -run 'PlacedDraft|ADocumentPass|ARevisionsNewTasks'
```

Expected: FAIL. The package does not build: `unknown field FromDraft in struct literal of type model.SuggestedTask`.

- [ ] **Step 3: Add `from_draft` to the model**

Change `internal/model/model.go`:

```diff
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -914,6 +914,9 @@ type SuggestedTask struct {
 	PlanPath     string     `json:"plan_path,omitempty"`
 	PlanClientID string     `json:"plan_client_id,omitempty"` // on an execute task: client_id of the task that writes its plan
 	Placement    *Placement `json:"placement,omitempty"`
+	// FromDraft says that the task replaces the draft ReplaceTaskID names, in a pass that also
+	// creates tasks of its own (OrchestrateJob.OnlyPlaces is false). Only the loop run depends on it.
+	FromDraft bool `json:"from_draft,omitempty"`
 }
 
 // Placement says which project a new task belongs to, and why.
```

- [ ] **Step 4: Give the tasks of a pass their loop run**

Change `internal/store/projects.go`:

```diff
--- a/internal/store/projects.go
+++ b/internal/store/projects.go
@@ -401,21 +401,23 @@ func (s *Store) JoinOrStartFollowUp(p model.Project) (int64, error) {
 type pass struct {
 	s            *Store
 	app          string
-	taskIDs      map[string]int64   // client_id of a suggested task -> its id
-	started      map[string]int64   // title of a project this pass started -> its id
-	links        map[int64]int64    // project this pass started -> linked_project_id, 0 when none
-	specProject  *int64             // the project the request's spec turned into, if it has one
-	replacedOpen bool               // whether the replaced draft's project could still be joined before the draft was cancelled
-	replaced     *model.Task        // the draft that the new tasks replace, if any
-	orphans      []model.Dependency // edges of tasks that waited for a replaced deploy draft
-	joined       []int64            // projects that got a task, in order
-	rewire       []int64            // projects that lost a replaced draft: re-wired, but given no deploy task
-	reasons      map[int64]string   // new task -> why it was placed where it is
+	taskIDs      map[string]int64     // client_id of a suggested task -> its id
+	started      map[string]int64     // title of a project this pass started -> its id
+	links        map[int64]int64      // project this pass started -> linked_project_id, 0 when none
+	specProject  *int64               // the project the request's spec turned into, if it has one
+	replacedOpen bool                 // whether the replaced draft's project could still be joined before the draft was cancelled
+	replaced     *model.Task          // the draft that the new tasks replace, if any
+	orphans      []model.Dependency   // edges of tasks that waited for a replaced deploy draft
+	joined       []int64              // projects that got a task, in order
+	job          model.OrchestrateJob // the pass's job; empty for a revision and for an old runner without job_id
+	loopRuns     map[int64]int64      // project -> loop run of the first task this pass gave it that has one, for its deploy task
+	rewire       []int64              // projects that lost a replaced draft: re-wired, but given no deploy task
+	reasons      map[int64]string     // new task -> why it was placed where it is
 	res          model.SuggestionsResult
 }
 
 func newPass(s *Store, app string) *pass {
-	return &pass{s: s, app: app, taskIDs: map[string]int64{}, started: map[string]int64{}, links: map[int64]int64{}, reasons: map[int64]string{},
+	return &pass{s: s, app: app, taskIDs: map[string]int64{}, started: map[string]int64{}, links: map[int64]int64{}, reasons: map[int64]string{}, loopRuns: map[int64]int64{},
 		res: model.SuggestionsResult{Projects: []model.Project{}, Tasks: []model.Task{}, Dependencies: []model.Dependency{}, SkippedEdges: []model.SkippedEdge{}}}
 }
 
@@ -547,6 +549,19 @@ func (p *pass) loadProjects() error {
 	return nil
 }
 
+// loopRunFor returns the loop run a suggested task joins: that of the draft it replaces, or of
+// the document or request the pass carries. 0 means none.
+func (p *pass) loopRunFor(st model.SuggestedTask) int64 {
+	from := p.job.LoopRunID
+	if p.replaced != nil && (st.FromDraft || p.job.OnlyPlaces()) {
+		from = p.replaced.LoopRunID
+	}
+	if from == nil {
+		return 0
+	}
+	return *from
+}
+
 // addTask creates one suggested task in its project.
 func (p *pass) addTask(st model.SuggestedTask) error {
 	if strings.TrimSpace(st.Prompt) == "" {
@@ -571,8 +586,13 @@ func (p *pass) addTask(st model.SuggestedTask) error {
 			return nil
 		}
 	}
+	loopRun := p.loopRunFor(st)
+	if projectID != nil && p.loopRuns[*projectID] == 0 {
+		p.loopRuns[*projectID] = loopRun
+	}
 	t, err := p.s.insertTask(model.CreateTaskRequest{
 		App: p.app, ProjectID: projectID, Title: st.Title, Prompt: st.Prompt, Kind: st.Kind, PlanPath: st.PlanPath,
+		LoopRunID: loopRun, LoopPart: model.LoopPartFollowUp,
 	}, false)
 	if err != nil {
 		return fmt.Errorf("new task %q: %w", st.ClientID, err)
@@ -854,8 +874,9 @@ func (s *Store) needsFinalTask(projectID int64) (bool, error) {
 }
 
 // ensureFinalTask gives a project its final (deploy) task when it has none and needs one
-// (needsFinalTask). It returns the task it created, or nil.
-func (s *Store) ensureFinalTask(projectID int64) (*model.Task, error) {
+// (needsFinalTask). The new task joins loopRun, the loop run of the work that made it necessary; 0
+// is none. It returns the task it created, or nil.
+func (s *Store) ensureFinalTask(projectID, loopRun int64) (*model.Task, error) {
 	final, err := s.finalTask(projectID)
 	if err != nil || final != nil {
 		return nil, err
@@ -870,6 +891,7 @@ func (s *Store) ensureFinalTask(projectID int64) (*model.Task, error) {
 	}
 	t, err := s.insertTask(model.CreateTaskRequest{
 		App: proj.App, ProjectID: &projectID, Kind: model.TaskKindDeploy, Title: finalTaskTitle, Prompt: finalTaskPrompt(proj),
+		LoopRunID: loopRun, LoopPart: model.LoopPartFollowUp,
 	}, false)
 	if err != nil {
 		return nil, err
@@ -882,7 +904,7 @@ func (s *Store) ensureFinalTask(projectID int64) (*model.Task, error) {
 // for all the others.
 func (p *pass) wireFinalTasks() error {
 	for _, id := range p.joined {
-		t, err := p.s.ensureFinalTask(id)
+		t, err := p.s.ensureFinalTask(id, p.loopRuns[id])
 		if err != nil {
 			return err
 		}
@@ -1222,6 +1244,9 @@ func (p *pass) adoptEdgeProjects() error {
 		if !slices.Contains(p.joined, *projectID) {
 			p.joined = append(p.joined, *projectID)
 		}
+		if p.loopRuns[*projectID] == 0 && t.LoopRunID != nil {
+			p.loopRuns[*projectID] = *t.LoopRunID
+		}
 		if p.res.Tasks[i], err = p.s.GetTask(t.ID); err != nil {
 			return err
 		}
```

Change `internal/store/tasks.go`:

```diff
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -1500,6 +1500,7 @@ func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.Sugge
 	if err != nil {
 		return p.res, err
 	}
+	p.job = job
 	// Before the rest: a document's job that runs again must not ask about these drafts again.
 	if err := p.applyMoves(req, job); err != nil {
 		return p.res, err
```

- [ ] **Step 5: Do the same for a project revision**

The loop run is read before the new tasks are added, because they would count in the project.

Change `internal/store/project_revision.go`:

```diff
--- a/internal/store/project_revision.go
+++ b/internal/store/project_revision.go
@@ -352,6 +352,11 @@ func (s *Store) applyRevision(rev model.ProjectRevision, texts map[int64]taskTex
 		return nil, err
 	}
 	p := newPass(s, proj.App)
+	// Read first: the tasks added below would count in the project's loop run.
+	loopRun, err := s.revisionLoopRun(rev)
+	if err != nil {
+		return nil, err
+	}
 	// Cycles that edges drawn by hand already close through the deploy task are not the revision's.
 	_, oldCycles, err := s.wireFinalTask(proj.ID, nil)
 	if err != nil {
@@ -427,7 +432,7 @@ func (s *Store) applyRevision(rev model.ProjectRevision, texts map[int64]taskTex
 		}
 		run.applied++
 	}
-	if err := p.addRevisionTasks(rev, run); err != nil {
+	if err := p.addRevisionTasks(rev, loopRun, run); err != nil {
 		return nil, err
 	}
 	for _, e := range rev.AddEdges {
@@ -456,7 +461,7 @@ func (s *Store) applyRevision(rev model.ProjectRevision, texts map[int64]taskTex
 		return nil, err
 	}
 	if len(p.res.Tasks) > 0 {
-		final, err := s.ensureFinalTask(proj.ID)
+		final, err := s.ensureFinalTask(proj.ID, loopRun)
 		if err != nil {
 			return nil, err
 		}
@@ -535,7 +540,7 @@ func (s *Store) cancelAndRelease(id int64, why string) error {
 }
 
 // addRevisionTasks creates the revision's new tasks in its project.
-func (p *pass) addRevisionTasks(rev model.ProjectRevision, run *revisionRun) error {
+func (p *pass) addRevisionTasks(rev model.ProjectRevision, loopRun int64, run *revisionRun) error {
 	for _, t := range rev.NewTasks {
 		title := strings.TrimSpace(t.Title)
 		final, err := p.s.finalTask(rev.ProjectID)
@@ -551,7 +556,8 @@ func (p *pass) addRevisionTasks(rev model.ProjectRevision, run *revisionRun) err
 			continue
 		}
 		created, err := p.s.insertTask(model.CreateTaskRequest{App: p.app, ProjectID: &rev.ProjectID,
-			Title: title, Prompt: t.Prompt, Kind: t.Kind, PlanPath: t.PlanPath}, false)
+			Title: title, Prompt: t.Prompt, Kind: t.Kind, PlanPath: t.PlanPath,
+			LoopRunID: loopRun, LoopPart: model.LoopPartFollowUp}, false)
 		if err != nil {
 			return fmt.Errorf("new task %q: %w", t.ClientID, err)
 		}
```

- [ ] **Step 6: Tell the orchestrator about `from_draft`**

Change `internal/runner/orchestrator.go`:

```diff
--- a/internal/runner/orchestrator.go
+++ b/internal/runner/orchestrator.go
@@ -58,7 +58,7 @@ Give every task in new_tasks a placement with a one-line reason:
 - dependency: it joins an existing project that is draft or active (set project_id), and some of that project's tasks that have not started (draft or queued) now wait on it: add edges from it into them.
 - follow_up: it waits on some of an existing project's tasks: add edges from those tasks into it. If that project is draft or active, join it with project_id. If it is done, start a new project linked to it: set new_project_title and linked_project_id, not project_id. A new project is linked to at most one finished project; its other tasks may be independent with the same title.
 Never set project_id to a done project.
-A draft task with no project_id was added by the user and still needs a place. The user arranged these drafts in the order to place them, which is not their age: the lowest placement_order comes first, and the Job section names them in that order. Set replace_task_id to the first one (replace_task_id may only name a draft task, never one that is on_hold: the user has it open, and it waits for a later pass) and emit it again in new_tasks with its placement, split into several tasks if it is too big. Any others wait for the next pass. Never name the replaced task in an edge: it is cancelled, so use its replacements.
+A draft task with no project_id was added by the user and still needs a place. The user arranged these drafts in the order to place them, which is not their age: the lowest placement_order comes first, and the Job section names them in that order. Set replace_task_id to the first one (replace_task_id may only name a draft task, never one that is on_hold: the user has it open, and it waits for a later pass) and emit it again in new_tasks with its placement, split into several tasks if it is too big. When the pass also creates tasks of its own, for the attached document or for what the Trigger summary asks, set from_draft to true on the tasks that replace the draft, and on no other. Any others wait for the next pass. Never name the replaced task in an edge: it is cancelled, so use its replacements.
 
 ## When a draft belongs to another app
 The user files drafts by voice and sometimes under the wrong app. Suspect it when a draft that has no project is clearly about another app's code: it names another app in the Job section's Other apps, or a screen, feature or file that this repository does not have and one of those apps plainly does. When it plainly fits this app, do not ask.
@@ -226,6 +226,7 @@ const orchestratorJSONSchema = `{
           "kind": { "type": "string", "enum": ["task", "plan", "execute", "deploy", "explainer"] },
           "plan_path": { "type": "string" },
           "plan_client_id": { "type": "string" },
+          "from_draft": { "type": "boolean" },
           "placement": {
             "type": "object",
             "required": ["mode", "reason"],
```

Change `docs/orchestrator-prompt.md`:

```diff
--- a/docs/orchestrator-prompt.md
+++ b/docs/orchestrator-prompt.md
@@ -44,7 +44,7 @@ Give every task in new_tasks a placement with a one-line reason:
 - dependency: it joins an existing project that is draft or active (set project_id), and some of that project's tasks that have not started (draft or queued) now wait on it: add edges from it into them.
 - follow_up: it waits on some of an existing project's tasks: add edges from those tasks into it. If that project is draft or active, join it with project_id. If it is done, start a new project linked to it: set new_project_title and linked_project_id, not project_id. A new project is linked to at most one finished project; its other tasks may be independent with the same title.
 Never set project_id to a done project.
-A draft task with no project_id was added by the user and still needs a place. The user arranged these drafts in the order to place them, which is not their age: the lowest placement_order comes first, and the Job section names them in that order. Set replace_task_id to the first one (replace_task_id may only name a draft task, never one that is on_hold: the user has it open, and it waits for a later pass) and emit it again in new_tasks with its placement, split into several tasks if it is too big. Any others wait for the next pass. Never name the replaced task in an edge: it is cancelled, so use its replacements.
+A draft task with no project_id was added by the user and still needs a place. The user arranged these drafts in the order to place them, which is not their age: the lowest placement_order comes first, and the Job section names them in that order. Set replace_task_id to the first one (replace_task_id may only name a draft task, never one that is on_hold: the user has it open, and it waits for a later pass) and emit it again in new_tasks with its placement, split into several tasks if it is too big. When the pass also creates tasks of its own, for the attached document or for what the Trigger summary asks, set from_draft to true on the tasks that replace the draft, and on no other. Any others wait for the next pass. Never name the replaced task in an edge: it is cancelled, so use its replacements.
 
 ### When a draft belongs to another app
 The user files drafts by voice and sometimes under the wrong app. Suspect it when a draft that has no project is clearly about another app's code: it names another app in the Job section's Other apps, or a screen, feature or file that this repository does not have and one of those apps plainly does. When it plainly fits this app, do not ask.
@@ -141,7 +141,7 @@ The pass must return one JSON object. Required: `summary`, `new_tasks`, `edges`.
 - `replace_task_id` (integer, optional): the user-added draft task being replaced.
 - `new_tasks[]`: required `client_id`, `title`, `prompt`, `kind` (`task` | `plan` | `execute` | `deploy` | `explainer`), `placement`.
   - `placement`: required `mode` (`independent` | `dependency` | `follow_up`) and `reason`; optional `project_id`, `new_project_title`, `linked_project_id`.
-  - Optional: `plan_path`, `plan_client_id`, `repo`, `seam`, `estimated_context_pct` (integer), `standalone_value`.
+  - Optional: `plan_path`, `plan_client_id`, `from_draft` (boolean), `repo`, `seam`, `estimated_context_pct` (integer), `standalone_value`.
 - `edges[]`: required `from_kind` (`task` | `question`) and `reason`; ends named by `from_id` / `from_client_id` and `to_id` / `to_client_id`.
 - `titles` (optional): map of existing task id to a new short title.
 - `move_tasks[]` (optional): `{task_id, app, reason}`, all required: unplaced drafts the user agreed to move to another app. The runner adds the `revision` each task had in the graph.
```

- [ ] **Step 7: Run the tests and see them pass**

```bash
go test ./internal/store
go test ./internal/runner -run 'Orchestrator|Prompt|Revision|Schema'
```

Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add docs/orchestrator-prompt.md internal/model/model.go internal/runner/orchestrator.go internal/store/loop_orchestrate_test.go internal/store/project_revision.go internal/store/projects.go internal/store/tasks.go
git commit -m "feat: tasks a pass makes join the loop run they come from"
```

### Task 5: `orchestrator_runs` and its route

**Files:**
- Create: `internal/store/orchestrator_runs.go`
- Modify: `internal/api/api.go`
- Modify: `internal/api/runs.go`
- Modify: `internal/model/runs.go`
- Modify: `internal/store/runs.go`
- Modify: `internal/store/tasks.go`
- Test (create): `internal/store/orchestrator_runs_test.go`
- Test: `internal/api/loop_source_test.go`

The same columns as `task_runs`, with the job, its app and its loop run in place of the task. `job_id` has no foreign key, because `claimJob` deletes jobs that have nothing left to do and their usage must stay. The route takes the same body as `PUT /api/tasks/{id}/runs` and accepts a job that already ended or failed.

`validateRun` now takes the allowed sources, so a task's run cannot use the one of a pass.

- [ ] **Step 1: Write the failing tests**

Change `internal/api/loop_source_test.go`:

```diff
--- a/internal/api/loop_source_test.go
+++ b/internal/api/loop_source_test.go
@@ -2,6 +2,7 @@ package api
 
 import (
 	"encoding/json"
+	"fmt"
 	"net/http"
 	"testing"
 
@@ -51,3 +52,40 @@ func TestTheSourceTaskIsReadFromTheRequests(t *testing.T) {
 		t.Errorf("job: %+v", job)
 	}
 }
+
+func TestPutOrchestratorRuns(t *testing.T) {
+	srv, st, _ := newCappedServer(t, 4)
+	job, err := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan it"})
+	if err != nil {
+		t.Fatal(err)
+	}
+	url := fmt.Sprintf("%s/api/orchestrate/jobs/%d/runs", srv.URL, job.ID)
+	run := apiRun("s1", apiT0)
+	run.Source = model.RunSourceClaudeResult
+	got := decodeAs[[]map[string]any](t, putJSON(t, url, model.PutRunsRequest{Runs: []model.TaskRun{run}}), 200)
+	if len(got) != 1 || got[0]["job_id"] != float64(job.ID) || got[0]["app"] != "claudio" || got[0]["source_ref"] != "s1" {
+		t.Fatalf("runs: %+v", got)
+	}
+	if _, ok := got[0]["task_id"]; ok {
+		t.Error("a pass has no task_id")
+	}
+	bad := apiRun("s2", apiT0)
+	bad.Source = "guess"
+	for name, c := range map[string]struct {
+		url    string
+		body   model.PutRunsRequest
+		status int
+	}{
+		"no runs":     {url, model.PutRunsRequest{}, 422},
+		"none":        {url, model.PutRunsRequest{None: true}, 422},
+		"bad source":  {url, model.PutRunsRequest{Runs: []model.TaskRun{bad}}, 422},
+		"unknown job": {srv.URL + "/api/orchestrate/jobs/999/runs", model.PutRunsRequest{Runs: []model.TaskRun{run}}, 404},
+		"bad id":      {srv.URL + "/api/orchestrate/jobs/x/runs", model.PutRunsRequest{Runs: []model.TaskRun{run}}, 400},
+	} {
+		resp := putJSON(t, c.url, c.body)
+		resp.Body.Close()
+		if resp.StatusCode != c.status {
+			t.Errorf("%s: %d, want %d", name, resp.StatusCode, c.status)
+		}
+	}
+}
```

Create `internal/store/orchestrator_runs_test.go`:

```go
package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/model"
)

// passRun is what the runner posts for a pass that claude answered.
func passRun(ref string, start time.Time) model.TaskRun {
	r := claudeRun(ref, start, opusUsage(), sonnetUsage())
	r.Source = model.RunSourceClaudeResult
	return r
}

func TestUpsertOrchestratorRuns(t *testing.T) {
	s, now := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan it", SourceTaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	later := passRun("s2", now.Add(time.Hour))
	later.Usage = nil
	later.InputTokens = 7
	runs, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{later, passRun("s1", *now)})
	if err != nil || len(runs) != 2 {
		t.Fatalf("upsert: %+v, %v", runs, err)
	}
	first := runs[0]
	if first.JobID != job.ID || first.App != "claudio" || first.LoopRunID == nil || *first.LoopRunID != *task.LoopRunID ||
		first.SourceRef != "s1" || first.Attempt != 1 || runs[1].Attempt != 2 || first.InputTokens != 15 || first.OutputTokens != 150 ||
		len(first.Usage) != 2 || *first.Usage[0].CostUSD != 1.5 || *first.CostUSD != 2.0 || !first.Complete || !first.StartedAt.Equal(*now) {
		t.Errorf("first run: %+v", first)
	}
	if runs[1].InputTokens != 7 || len(runs[1].Usage) != 0 {
		t.Errorf("a run without usage rows keeps its totals: %+v", runs[1])
	}

	// A pass that failed is counted like any other, and a repeat replaces its numbers.
	startJob(t, s, job.ID)
	if _, err := s.FinishOrchestrateJob(job.ID, "agent failed"); err != nil {
		t.Fatal(err)
	}
	again := passRun("s1", *now)
	again.Usage = again.Usage[:1]
	runs, err = s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{again})
	if err != nil || len(runs) != 2 || runs[0].InputTokens != 10 || len(runs[0].Usage) != 1 {
		t.Fatalf("second upsert: %+v, %v", runs, err)
	}
	if list, err := s.ListTaskRuns(task.ID); err != nil || len(list) != 0 {
		t.Errorf("a pass is no task's run: %+v, %v", list, err)
	}
}

func TestUpsertOrchestratorRunsRefuses(t *testing.T) {
	s, now := newStore(t)
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan it"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(9999, []model.TaskRun{passRun("s1", *now)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown job: %v", err)
	}
	bad := passRun("s2", *now)
	bad.Source = "guess"
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{passRun("s1", *now), bad}); !errors.Is(err, ErrInvalidRun) {
		t.Errorf("bad source: %v", err)
	}
	if runs, err := s.ListOrchestratorRuns(job.ID); err != nil || len(runs) != 0 {
		t.Errorf("a refused request stores nothing: %+v, %v", runs, err)
	}
	// A task's run cannot claim to be a pass.
	task := addTask(t, s, model.CreateTaskRequest{})
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{passRun("s1", *now)}); !errors.Is(err, ErrInvalidRun) {
		t.Errorf("task run with a pass source: %v", err)
	}
}

func TestWhichLoopRunAPassBelongsTo(t *testing.T) {
	s, now := newStore(t)
	_, one := startLoopRun(t, s, "App updates")
	_, two := startLoopRun(t, s, "Sentry checks")
	draft := addTask(t, s, model.CreateTaskRequest{SourceTaskID: two.ID})
	mine := addTask(t, s, model.CreateTaskRequest{})
	id := func(task model.Task) *int64 { return task.LoopRunID }
	for name, c := range map[string]struct {
		job  model.OrchestrateJob
		want int64
	}{
		"places a loop draft":               {model.OrchestrateJob{Summary: model.PlaceTasksSummary, PlaceTaskID: draft.ID}, *id(two)},
		"places the user's draft":           {model.OrchestrateJob{PlaceTaskID: mine.ID}, 0},
		"a loop task asked, places another": {model.OrchestrateJob{LoopRunID: id(one), PlaceTaskID: mine.ID}, 0},
		"a loop task asked, no draft":       {model.OrchestrateJob{LoopRunID: id(one)}, *id(one)},
		"a loop's document and a draft":     {model.OrchestrateJob{DocumentPath: "a.md", LoopRunID: id(one), PlaceTaskID: draft.ID}, *id(one)},
		"the user's document and a draft":   {model.OrchestrateJob{DocumentPath: "a.md", PlaceTaskID: draft.ID}, *id(two)},
	} {
		if got, err := s.passLoopRun(c.job); err != nil || got != c.want {
			t.Errorf("%s: %d, %v; want %d", name, got, err, c.want)
		}
	}

	// A job that runs again for another draft keeps the first session where it was.
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	place := func(taskID int64) {
		t.Helper()
		if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET place_task_id=? WHERE id=?`, taskID, job.ID); err != nil {
			t.Fatal(err)
		}
	}
	place(draft.ID)
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{passRun("s1", *now)}); err != nil {
		t.Fatal(err)
	}
	place(mine.ID)
	runs, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{passRun("s1", *now), passRun("s2", now.Add(time.Hour))})
	if err != nil || len(runs) != 2 || runs[0].LoopRunID == nil || *runs[0].LoopRunID != *id(two) || runs[1].LoopRunID != nil {
		t.Fatalf("runs: %+v, %v", runs, err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/store ./internal/api -run 'OrchestratorRuns|WhichLoopRun'
```

Expected: FAIL. Both packages fail to build: `undefined: model.RunSourceClaudeResult` and `s.UpsertOrchestratorRuns undefined`.

- [ ] **Step 3: Add the model**

Change `internal/model/runs.go`:

```diff
--- a/internal/model/runs.go
+++ b/internal/model/runs.go
@@ -14,6 +14,13 @@ const (
 // RunSources are the Source values a runner may post.
 var RunSources = []string{RunSourceClaudeCostState, RunSourceClaudeTranscript, RunSourceAgyGenMetadata}
 
+// RunSourceClaudeResult marks an orchestrator pass whose numbers are what claude -p printed when it
+// ended. A task's run never has it.
+const RunSourceClaudeResult = "claude-result"
+
+// PassSources are the Source values a runner may post for an orchestrator pass.
+var PassSources = append([]string{RunSourceClaudeResult}, RunSources...)
+
 // Where a run's cost came from (TaskRun.CostSource).
 const (
 	CostSourceClaudeCode = "claude-code"
@@ -90,6 +97,17 @@ type TaskRun struct {
 	Usage             []TaskRunUsage `json:"usage"`
 }
 
+// OrchestratorRun is one agent session of an orchestrator pass: a TaskRun of a job instead of a
+// task. Its part is always LoopPartPlanning. TaskID hides the embedded one, and Attempt counts the
+// sessions of the job, which has several when it ran again.
+type OrchestratorRun struct {
+	JobID     int64  `json:"job_id"`
+	App       string `json:"app"`
+	LoopRunID *int64 `json:"loop_run_id,omitempty"` // nil when the pass belongs to no loop run
+	TaskID    int64  `json:"task_id,omitempty"`     // always 0
+	TaskRun
+}
+
 // RunStats is the compact summary of a task's runs. Only the stats routes return it; Task
 // never carries it (decision D9; Task has only the agent and model of the current run).
 type RunStats struct {
@@ -138,7 +156,8 @@ func RunStatsOf(runs []TaskRun) RunStats {
 	return out
 }
 
-// PutRunsRequest is the body of PUT /api/tasks/{id}/runs: runs to upsert, or None to mark a
+// PutRunsRequest is the body of PUT /api/orchestrate/jobs/{id}/runs, without None, and of
+// PUT /api/tasks/{id}/runs: runs to upsert, or None to mark a
 // task whose agent files were gone. Exactly one of the two.
 type PutRunsRequest struct {
 	Runs []TaskRun `json:"runs,omitempty"`
```

- [ ] **Step 4: Share the validation and the sums**

Change `internal/store/runs.go`:

```diff
--- a/internal/store/runs.go
+++ b/internal/store/runs.go
@@ -69,15 +69,15 @@ func (s *Store) taskLaunch(id int64) (agent, model, effort string, err error) {
 	return
 }
 
-func validateRun(r model.TaskRun) error {
+func validateRun(r model.TaskRun, sources []string) error {
 	bad := func(format string, a ...any) error {
 		return fmt.Errorf("%w: %s", ErrInvalidRun, fmt.Sprintf(format, a...))
 	}
 	if r.Agent != model.AgentClaude && r.Agent != model.AgentAgy {
 		return bad("agent must be %s or %s, got %q", model.AgentClaude, model.AgentAgy, r.Agent)
 	}
-	if !slices.Contains(model.RunSources, r.Source) {
-		return bad("source must be one of %v, got %q", model.RunSources, r.Source)
+	if !slices.Contains(sources, r.Source) {
+		return bad("source must be one of %v, got %q", sources, r.Source)
 	}
 	if strings.TrimSpace(r.SourceRef) == "" {
 		return bad("source_ref required")
@@ -107,6 +107,20 @@ func validateRun(r model.TaskRun) error {
 	return nil
 }
 
+// sumUsage sets a run's token totals to the sums of its usage rows, when it has any.
+func sumUsage(r *model.TaskRun) {
+	if len(r.Usage) == 0 {
+		return
+	}
+	r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens = 0, 0, 0, 0
+	for _, u := range r.Usage {
+		r.InputTokens += u.InputTokens
+		r.OutputTokens += u.OutputTokens
+		r.CacheReadTokens += u.CacheReadTokens
+		r.CacheWriteTokens += u.CacheWriteTokens
+	}
+}
+
 // UpsertTaskRuns stores runs of a task by (task_id, source_ref), replacing their usage rows,
 // then renumbers the task's attempts in started_at order and returns all its runs. A run with
 // usage rows gets its token totals from them. ModelRequested and EffortRequested default to
@@ -114,7 +128,7 @@ func validateRun(r model.TaskRun) error {
 // unknown task, ErrInvalidRun for a run that fails validation (nothing is stored then).
 func (s *Store) UpsertTaskRuns(taskID int64, runs []model.TaskRun) ([]model.TaskRun, error) {
 	for _, r := range runs {
-		if err := validateRun(r); err != nil {
+		if err := validateRun(r, model.RunSources); err != nil {
 			return nil, err
 		}
 	}
@@ -131,15 +145,7 @@ func (s *Store) UpsertTaskRuns(taskID int64, runs []model.TaskRun) ([]model.Task
 			return err
 		}
 		for _, r := range runs {
-			if len(r.Usage) > 0 {
-				r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens = 0, 0, 0, 0
-				for _, u := range r.Usage {
-					r.InputTokens += u.InputTokens
-					r.OutputTokens += u.OutputTokens
-					r.CacheReadTokens += u.CacheReadTokens
-					r.CacheWriteTokens += u.CacheWriteTokens
-				}
-			}
+			sumUsage(&r)
 			if r.ModelRequested == "" {
 				r.ModelRequested = reqModel
 			}
```

- [ ] **Step 5: Create the tables**

Change `internal/store/tasks.go`:

```diff
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -91,6 +91,9 @@ func (s *Store) migrateTasks() error {
 	if _, err := s.db.Exec(fixSchema); err != nil {
 		return fmt.Errorf("fix schema: %w", err)
 	}
+	if _, err := s.db.Exec(orchestratorRunSchema); err != nil {
+		return fmt.Errorf("orchestrator run schema: %w", err)
+	}
 	if _, err := s.db.Exec(runSchema); err != nil {
 		return fmt.Errorf("run schema: %w", err)
 	}
```

- [ ] **Step 6: Write the store**

Create `internal/store/orchestrator_runs.go`:

```go
package store

import (
	"database/sql"
	"fmt"
	"time"

	"claudio/internal/model"
)

// orchestratorRunSchema holds the usage of orchestrator passes: the columns of task_runs and
// task_run_usage, with the pass's job, its app and its loop run in place of the task. job_id has no
// foreign key, because claimJob deletes jobs that have nothing left to do and their usage stays.
const orchestratorRunSchema = `
CREATE TABLE IF NOT EXISTS orchestrator_runs (
	id                  INTEGER PRIMARY KEY,
	job_id              INTEGER NOT NULL,
	app                 TEXT NOT NULL,
	loop_run_id         INTEGER,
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
	UNIQUE(job_id, source_ref)
);
CREATE INDEX IF NOT EXISTS orchestrator_runs_started ON orchestrator_runs(started_at);
CREATE INDEX IF NOT EXISTS orchestrator_runs_loop_run ON orchestrator_runs(loop_run_id) WHERE loop_run_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS orchestrator_run_usage (
	run_id              INTEGER NOT NULL REFERENCES orchestrator_runs(id) ON DELETE CASCADE,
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

// passLoopRun returns the loop run a job's pass belongs to, 0 for none. A pass that only places
// drafts belongs to that of its draft. Any other belongs to that of its document, request or
// feedback and, when that has none, to that of the draft it also places.
func (s *Store) passLoopRun(job model.OrchestrateJob) (int64, error) {
	if job.LoopRunID != nil && (job.PlaceTaskID == 0 || !job.OnlyPlaces()) {
		return *job.LoopRunID, nil
	}
	return s.taskLoopRun(job.PlaceTaskID)
}

// UpsertOrchestratorRuns stores the agent sessions of a job's pass by (job, source_ref), replacing
// their usage rows, and returns all the job's sessions. A session with usage rows gets its token
// totals from them. The job may have ended already. A session keeps the loop run it was first stored
// with, since a job that runs again may place another draft. ErrNotFound for an unknown job,
// ErrInvalidRun for a session that fails validation (nothing is stored then).
func (s *Store) UpsertOrchestratorRuns(jobID int64, runs []model.TaskRun) ([]model.OrchestratorRun, error) {
	for _, r := range runs {
		if err := validateRun(r, model.PassSources); err != nil {
			return nil, err
		}
	}
	err := s.inTx(func(tx *Store) error {
		job, err := tx.GetOrchestrateJob(jobID)
		if err != nil {
			return err
		}
		loopRun, err := tx.passLoopRun(job)
		if err != nil {
			return err
		}
		now := tx.Now().UnixMilli()
		for _, r := range runs {
			sumUsage(&r)
			var runID int64
			if err := tx.db.QueryRow(`INSERT INTO orchestrator_runs(job_id, app, loop_run_id, attempt, agent, source, source_ref,
				model_requested, effort_requested, model, effort, input_tokens, output_tokens, thinking_tokens,
				cache_read_tokens, cache_write_tokens, api_calls, subagents, peak_context_tokens, context_window,
				cost_usd, cost_source, api_duration_ms, started_at, ended_at, complete, collected_at)
				VALUES(?,?,?,0,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
				ON CONFLICT(job_id, source_ref) DO UPDATE SET agent=excluded.agent, source=excluded.source,
				model_requested=excluded.model_requested, effort_requested=excluded.effort_requested,
				model=excluded.model, effort=excluded.effort, input_tokens=excluded.input_tokens,
				output_tokens=excluded.output_tokens, thinking_tokens=excluded.thinking_tokens,
				cache_read_tokens=excluded.cache_read_tokens, cache_write_tokens=excluded.cache_write_tokens,
				api_calls=excluded.api_calls, subagents=excluded.subagents,
				peak_context_tokens=excluded.peak_context_tokens, context_window=excluded.context_window,
				cost_usd=excluded.cost_usd, cost_source=excluded.cost_source, api_duration_ms=excluded.api_duration_ms,
				started_at=excluded.started_at, ended_at=excluded.ended_at, complete=excluded.complete,
				collected_at=excluded.collected_at
				RETURNING id`,
				job.ID, job.App, nullID(loopRun), r.Agent, r.Source, r.SourceRef, r.ModelRequested, r.EffortRequested, r.Model, r.Effort,
				r.InputTokens, r.OutputTokens, r.ThinkingTokens, r.CacheReadTokens, r.CacheWriteTokens,
				r.APICalls, r.Subagents, r.PeakContextTokens, r.ContextWindow, r.CostUSD, r.CostSource,
				r.APIDurationMS, r.StartedAt.UnixMilli(), r.EndedAt.UnixMilli(), r.Complete, now).Scan(&runID); err != nil {
				return fmt.Errorf("store orchestrator run: %w", err)
			}
			if _, err := tx.db.Exec(`DELETE FROM orchestrator_run_usage WHERE run_id=?`, runID); err != nil {
				return err
			}
			for _, u := range r.Usage {
				if _, err := tx.db.Exec(`INSERT INTO orchestrator_run_usage(run_id, model, input_tokens, output_tokens,
					cache_read_tokens, cache_write_tokens, api_calls, peak_context_tokens, cost_usd)
					VALUES(?,?,?,?,?,?,?,?,?)`, runID, u.Model, u.InputTokens, u.OutputTokens, u.CacheReadTokens,
					u.CacheWriteTokens, u.APICalls, u.PeakContextTokens, u.CostUSD); err != nil {
					return err
				}
			}
		}
		// Sessions are numbered in the order they started.
		_, err = tx.db.Exec(`UPDATE orchestrator_runs SET attempt=(SELECT COUNT(*) FROM orchestrator_runs o
			WHERE o.job_id=orchestrator_runs.job_id AND (o.started_at, o.id) <= (orchestrator_runs.started_at, orchestrator_runs.id))
			WHERE job_id=?`, job.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.ListOrchestratorRuns(jobID)
}

// ListOrchestratorRuns returns the sessions of a job with their usage rows, oldest first; [] when it
// has none or the job is gone.
func (s *Store) ListOrchestratorRuns(jobID int64) ([]model.OrchestratorRun, error) {
	rows, err := s.db.Query(`SELECT id, job_id, app, loop_run_id, attempt, agent, source, source_ref, model_requested,
		effort_requested, model, effort, input_tokens, output_tokens, thinking_tokens, cache_read_tokens,
		cache_write_tokens, api_calls, subagents, peak_context_tokens, context_window, cost_usd, cost_source,
		api_duration_ms, started_at, ended_at, complete, collected_at
		FROM orchestrator_runs WHERE job_id=? ORDER BY attempt`, jobID)
	if err != nil {
		return nil, err
	}
	out := []model.OrchestratorRun{}
	byID := map[int64]int{}
	for rows.Next() {
		var r model.OrchestratorRun
		var loopRun, apiMS sql.NullInt64
		var cost sql.NullFloat64
		var started, ended, collected int64
		if err := rows.Scan(&r.ID, &r.JobID, &r.App, &loopRun, &r.Attempt, &r.Agent, &r.Source, &r.SourceRef, &r.ModelRequested,
			&r.EffortRequested, &r.Model, &r.Effort, &r.InputTokens, &r.OutputTokens, &r.ThinkingTokens, &r.CacheReadTokens,
			&r.CacheWriteTokens, &r.APICalls, &r.Subagents, &r.PeakContextTokens, &r.ContextWindow, &cost, &r.CostSource,
			&apiMS, &started, &ended, &r.Complete, &collected); err != nil {
			rows.Close()
			return nil, err
		}
		r.LoopRunID, r.APIDurationMS = nullPtr(loopRun), nullPtr(apiMS)
		if cost.Valid {
			r.CostUSD = &cost.Float64
		}
		r.StartedAt, r.EndedAt, r.CollectedAt = time.UnixMilli(started), time.UnixMilli(ended), time.UnixMilli(collected)
		r.Usage = []model.TaskRunUsage{}
		byID[r.ID] = len(out)
		out = append(out, r)
	}
	rows.Close() // the database has one connection: free it before the next query
	if err := rows.Err(); err != nil {
		return nil, err
	}
	urows, err := s.db.Query(`SELECT u.run_id, u.model, u.input_tokens, u.output_tokens, u.cache_read_tokens,
		u.cache_write_tokens, u.api_calls, u.peak_context_tokens, u.cost_usd
		FROM orchestrator_run_usage u JOIN orchestrator_runs r ON r.id=u.run_id
		WHERE r.job_id=? ORDER BY u.run_id, u.model`, jobID)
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

- [ ] **Step 7: Add the route**

Change `internal/api/api.go`:

```diff
--- a/internal/api/api.go
+++ b/internal/api/api.go
@@ -146,6 +146,7 @@ func (s *Server) Handler() http.Handler {
 	mux.HandleFunc("GET /api/runner/next", s.runnerNext)
 	mux.HandleFunc("GET /api/orchestrate/jobs", s.listOrchestrateJobs)
 	mux.HandleFunc("POST /api/orchestrate/jobs/{id}/retry", s.retryOrchestrateJob)
+	mux.HandleFunc("PUT /api/orchestrate/jobs/{id}/runs", s.putOrchestratorRuns)
 	mux.HandleFunc("GET /api/settings/agents", s.getAgentSettings)
 	mux.HandleFunc("PUT /api/settings/agents", s.updateAgentSettings)
 	mux.HandleFunc("GET /api/settings/explainer", s.getExplainerSettings)
```

Change `internal/api/runs.go`:

```diff
--- a/internal/api/runs.go
+++ b/internal/api/runs.go
@@ -39,6 +39,36 @@ func (s *Server) putRuns(w http.ResponseWriter, r *http.Request) {
 	s.writeRuns(w, id, err)
 }
 
+// putOrchestratorRuns serves PUT /api/orchestrate/jobs/{id}/runs for the runner: {"runs":[…]}
+// upserts the agent sessions of the job's pass. It answers all the job's sessions, and publishes no
+// event: no queue view shows run data.
+func (s *Server) putOrchestratorRuns(w http.ResponseWriter, r *http.Request) {
+	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
+	if err != nil {
+		writeErr(w, 400, "bad id")
+		return
+	}
+	var req model.PutRunsRequest
+	if !readJSON(w, r, &req) {
+		return
+	}
+	if req.None || len(req.Runs) == 0 {
+		writeErr(w, 422, `send "runs" with at least one session`)
+		return
+	}
+	runs, err := s.Store.UpsertOrchestratorRuns(id, req.Runs)
+	switch {
+	case errors.Is(err, store.ErrNotFound):
+		writeErr(w, 404, err.Error())
+	case errors.Is(err, store.ErrInvalidRun):
+		writeErr(w, 422, err.Error())
+	case err != nil:
+		writeErr(w, 500, err.Error())
+	default:
+		writeJSON(w, 200, runs)
+	}
+}
+
 // getRuns serves GET /api/tasks/{id}/runs: the task's runs with usage, oldest first.
 func (s *Server) getRuns(w http.ResponseWriter, r *http.Request) {
 	id, ok := taskID(w, r)
```

- [ ] **Step 8: Run the tests and see them pass**

```bash
go test ./internal/store
go test ./internal/api -run 'Runs|SourceTask'
```

Expected: PASS.

- [ ] **Step 9: Commit**

```bash
git add internal/api/api.go internal/api/loop_source_test.go internal/api/runs.go internal/model/runs.go internal/store/orchestrator_runs.go internal/store/orchestrator_runs_test.go internal/store/runs.go internal/store/tasks.go
git commit -m "feat: store the usage of orchestrator passes"
```

### Task 6: The runner saves the usage of every pass

**Files:**
- Create: `internal/runner/passusage.go`
- Modify: `internal/runner/agy.go`
- Modify: `internal/runner/client.go`
- Modify: `internal/runner/orchestrator.go`
- Modify: `internal/runner/runner.go`
- Modify: `internal/usage/paths.go`
- Test (create): `internal/runner/passusage_test.go`
- Test: `internal/usage/paths_test.go`

`Orchestrator.Run` saves the usage as soon as the agent's process ends, before it reads the answer, so these passes count too: one that ended with an error, one with an unusable answer and one that breaks the rules.

- **Claude** prints its usage in the JSON it ends with (`session_id`, `modelUsage`, `total_cost_usd`; checked with Claude Code 2.1.357). A pass that was killed, by the 60-minute limit or a restart, prints nothing. Its transcript is then found in the config dirs by its first prompt, which no other session has.
- **agy** names its conversation in its first event (checked with a real run), so a killed pass is found as well. The numbers come from the conversation's database, read as for tasks.

`Run` keeps its signature. A failure to save is logged and never fails the pass. The runner keeps trying for about 14 seconds while the server restarts, and stops at once on a 404, which is what an older server answers.

- [ ] **Step 1: Write the failing tests**

Create `internal/runner/passusage_test.go`:

```go
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
	"claudio/internal/usage/usagetest"
)

// resultUsage is the usage part of a real claude -p result (Claude Code 2.1.357), rounded.
const resultUsage = `"session_id":"sess-1","total_cost_usd":0.25,"duration_api_ms":4200,"num_turns":6,"subagent_stats":{"spawned":1},` +
	`"modelUsage":{"claude-haiku-5-5":{"inputTokens":30,"outputTokens":4,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":0.01,"contextWindow":200000},` +
	`"claude-sonnet-5-6":{"inputTokens":12,"outputTokens":900,"thinkingTokens":300,"cacheReadInputTokens":5000,"cacheCreationInputTokens":700,"costUSD":0.24,"contextWindow":1000000}}`

// runPass runs one pass and returns the sessions it saved and its error.
func runPass(t *testing.T, ctx context.Context, o *Orchestrator, repo string) ([]model.TaskRun, error) {
	t.Helper()
	var saved []model.TaskRun
	o.SavePassRuns = func(_ context.Context, jobID int64, runs []model.TaskRun) {
		if jobID != 9 {
			t.Errorf("saved for job %d", jobID)
		}
		saved = append(saved, runs...)
	}
	_, err := o.Run(ctx, repo, model.AppGraph{App: "claudio"}, model.OrchestrateJob{ID: 9, App: "claudio"})
	return saved, err
}

func TestAPassSavesTheUsageClaudePrints(t *testing.T) {
	for name, c := range map[string]struct {
		script  string
		wantErr string
	}{
		"good":             {`echo '{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]},` + resultUsage + `}'`, ""},
		"claude failed":    {`echo 'picked account 2'; echo '{"is_error":true,"result":"limit reached",` + resultUsage + `}'; exit 1`, "clauto -p failed"},
		"unusable answer":  {`echo '{"structured_output":"no JSON here",` + resultUsage + `}'`, "decode orchestrator payload"},
		"breaks the rules": {`echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"A","prompt":"p","kind":"task"}],"edges":[]},` + resultUsage + `}'`, "no placement"},
	} {
		t.Run(name, func(t *testing.T) {
			bin := writeScript(t, filepath.Join(t.TempDir(), "clauto"), "cat >/dev/null\n"+c.script+"\n")
			saved, err := runPass(t, context.Background(), &Orchestrator{ClautoBin: bin, Model: "sonnet"}, t.TempDir())
			if (err == nil) != (c.wantErr == "") || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
				t.Errorf("err = %v, want %q", err, c.wantErr)
			}
			if len(saved) != 1 {
				t.Fatalf("saved %+v", saved)
			}
			r := saved[0]
			if r.Agent != model.AgentClaude || r.Source != model.RunSourceClaudeResult || r.SourceRef != "sess-1" || r.ModelRequested != "sonnet" ||
				r.Model != "claude-sonnet-5-6" || r.ContextWindow != 1000000 || r.APICalls != 6 || r.Subagents != 1 || r.ThinkingTokens != 300 ||
				r.CostUSD == nil || *r.CostUSD != 0.25 || r.CostSource != model.CostSourceClaudeCode || *r.APIDurationMS != 4200 ||
				!r.Complete || r.StartedAt.IsZero() || r.EndedAt.Before(r.StartedAt) {
				t.Errorf("run: %+v", r)
			}
			if len(r.Usage) != 2 || r.Usage[1].OutputTokens != 900 || r.Usage[1].CacheReadTokens != 5000 || r.Usage[1].CacheWriteTokens != 700 || *r.Usage[1].CostUSD != 0.24 {
				t.Errorf("usage: %+v", r.Usage)
			}
		})
	}
}

// A pass that runs out of time is killed before claude prints anything: its transcript has the usage.
func TestAKilledPassSavesTheUsageOfItsTranscript(t *testing.T) {
	repo, cfg, bin := t.TempDir(), t.TempDir(), t.TempDir()
	dir := filepath.Join(cfg, "projects", usage.ClaudeProjectKey(repo))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Another session of the same folder, at the same time.
	line := func(prompt string) string {
		b, _ := json.Marshal(map[string]any{"type": "user", "timestamp": "2027-01-01T10:00:00Z", "message": map[string]any{"role": "user", "content": prompt}})
		return string(b) + "\n"
	}
	const answer = `{"type":"assistant","timestamp":"2027-01-01T10:00:05Z","message":{"id":"m1","model":"claude-sonnet-5-6","usage":{"input_tokens":10,"output_tokens":20,"cache_read_input_tokens":30,"cache_creation_input_tokens":40}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "other.jsonl"), []byte(line("mine")+answer), 0o644); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{Model: "sonnet", ClaudeConfigDirs: []string{cfg}}
	o.ClautoBin = writeScript(t, filepath.Join(bin, "clauto"), `cat > "`+bin+`/prompt"; touch "`+bin+`/read"; exec sleep 30`+"\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { // claude writes its transcript as it goes, then the time runs out
		for range 200 {
			if _, err := os.Stat(filepath.Join(bin, "read")); err == nil {
				prompt, _ := os.ReadFile(filepath.Join(bin, "prompt"))
				_ = os.WriteFile(filepath.Join(dir, "pass.jsonl"), []byte(line(string(prompt))+answer), 0o644)
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
	}()
	saved, err := runPass(t, ctx, o, repo)
	if err == nil {
		t.Error("a killed pass must fail")
	}
	if len(saved) != 1 || saved[0].SourceRef != "pass" || saved[0].Source != model.RunSourceClaudeTranscript || saved[0].OutputTokens != 20 || saved[0].ModelRequested != "sonnet" {
		t.Fatalf("saved %+v", saved)
	}
}

func TestAnAgyPassSavesTheUsageOfItsConversation(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "conv-1", "", "/repo", "2027-01-01 10:00:00.000000000+00:00",
		usagetest.Blob(usagetest.Call{Model: "gemini-4-neon", In: 100, Out: 20, CacheRead: 5, Peak: 120, Window: 512000}))
	agyDir := filepath.Dir(filepath.Dir(d.ConversationPath("conv-1")))
	const initEvent = `echo '{"event":"init","conversation_id":"conv-1","init":{"model":"gemini-4-neon"}}'` + "\n"
	for name, c := range map[string]struct {
		script string
		saved  int
	}{
		"good":            {initEvent + `echo '{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}}'`, 1},
		"stopped early":   {initEvent + "exit 1", 1},
		"no conversation": {"exit 1", 0},
		"not an id":       {`echo '{"event":"init","conversation_id":"../conv-1"}'; exit 1`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			bin := writeScript(t, filepath.Join(t.TempDir(), "agy"), "cat >/dev/null\n"+c.script+"\n")
			saved, _ := runPass(t, context.Background(), &Orchestrator{AgentCmd: AgentCmdAgy, AgyBin: bin, AgyDir: agyDir}, t.TempDir())
			if len(saved) != c.saved {
				t.Fatalf("saved %+v, want %d", saved, c.saved)
			}
			if c.saved == 1 && (saved[0].Source != model.RunSourceAgyGenMetadata || saved[0].SourceRef != "conv-1" || saved[0].OutputTokens != 20 ||
				saved[0].StartedAt.IsZero() || !saved[0].Complete || saved[0].ModelRequested == "") {
				t.Errorf("run: %+v", saved[0])
			}
		})
	}
}

// The whole way: the runner hands a failing pass out and the server has its usage.
func TestAFailedPassIsCountedOnTheServer(t *testing.T) {
	st, ts := newTestAPI(t)
	apps := t.TempDir()
	if err := os.Mkdir(filepath.Join(apps, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	job, err := st.QueueOrchestrate("demo", model.OrchestrateRequest{Summary: "Plan it"})
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{
		Client:  NewClient(ts.URL, ts.Client()),
		AppsDir: apps, Machine: "pc", PollTimeoutS: 1,
		Orchestrator: &Orchestrator{ClautoBin: writeScript(t, filepath.Join(t.TempDir(), "clauto"), `cat >/dev/null; echo '{"is_error":true,`+resultUsage+`}'; exit 1`+"\n")},
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if got, _ := st.GetOrchestrateJob(job.ID); got.Status != model.OrchestrateFailed {
		t.Errorf("job: %+v", got)
	}
	runs, err := st.ListOrchestratorRuns(job.ID)
	if err != nil || len(runs) != 1 || runs[0].SourceRef != "sess-1" || runs[0].OutputTokens != 904 {
		t.Fatalf("runs: %+v, %v", runs, err)
	}
}

func TestSavePassRunsTriesAgainButNotForAMissingJob(t *testing.T) {
	for name, c := range map[string]struct{ status, want int }{
		"server down": {http.StatusInternalServerError, 3}, "job gone": {http.StatusNotFound, 1}, "saved": {http.StatusOK, 1},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != http.MethodPut || r.URL.Path != "/api/orchestrate/jobs/7/runs" {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(c.status)
				fmt.Fprint(w, "[]")
			}))
			defer srv.Close()
			r := &Runner{Client: NewClient(srv.URL, srv.Client()), ClaimRetry: []time.Duration{time.Millisecond, time.Millisecond}}
			ctx, cancel := context.WithCancel(context.Background())
			cancel() // the runner is stopping: the usage is still sent
			r.savePassRuns(ctx, 7, []model.TaskRun{{SourceRef: "s"}})
			if calls != c.want {
				t.Errorf("%d calls, want %d", calls, c.want)
			}
		})
	}
}
```

Change `internal/usage/paths_test.go`:

```diff
--- a/internal/usage/paths_test.go
+++ b/internal/usage/paths_test.go
@@ -116,3 +116,38 @@ func TestFindClaudeSessionsPrefersTitleOverWindow(t *testing.T) {
 		t.Fatalf("got %q, want only the titled session %q", got, titled)
 	}
 }
+
+func TestFindClaudePromptMatchesTheWholeFirstPrompt(t *testing.T) {
+	const repo = "/home/u/c/app"
+	cfg := t.TempDir()
+	dir := filepath.Join(cfg, "projects", ClaudeProjectKey(repo))
+	if err := os.MkdirAll(dir, 0o755); err != nil {
+		t.Fatal(err)
+	}
+	now := time.Now()
+	write := func(name, content string, at time.Time) string {
+		t.Helper()
+		p := filepath.Join(dir, name+".jsonl")
+		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
+			t.Fatal(err)
+		}
+		if err := os.Chtimes(p, at, at); err != nil {
+			t.Fatal(err)
+		}
+		return p
+	}
+	const user = `{"type":"user","message":{"role":"user","content":"Place the draft"}}` + "\n"
+	text := write("a", `{"type":"queue-operation"}`+"\n"+user, now)
+	blocks := write("b", `{"type":"user","message":{"content":[{"type":"text","text":"Place the draft"}]}}`+"\n", now)
+	write("longer", `{"type":"user","message":{"content":"Place the draft, and more"}}`+"\n", now)
+	write("later", `{"type":"user","message":{"content":"Hello"}}`+"\n"+user, now)
+	write("old", user, now.Add(-time.Hour))
+
+	got := FindClaudePrompt([]string{cfg}, repo, "Place the draft\n", now)
+	if !slices.Equal(got, []string{text, blocks}) {
+		t.Fatalf("got %q, want %q", got, []string{text, blocks})
+	}
+	if got := FindClaudePrompt([]string{cfg}, repo, " ", now); got != nil {
+		t.Errorf("an empty prompt matches nothing, got %q", got)
+	}
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/usage -run FindClaudePrompt
go test ./internal/runner -run 'Pass'
```

Expected: FAIL. Both packages fail to build: `undefined: FindClaudePrompt` and `o.SavePassRuns undefined (type *Orchestrator has no field or method SavePassRuns)`.

- [ ] **Step 3: Find a transcript by its prompt**

Change `internal/usage/paths.go`:

```diff
--- a/internal/usage/paths.go
+++ b/internal/usage/paths.go
@@ -119,6 +119,70 @@ func sessionHead(path string) (title string, first time.Time) {
 	return title, first
 }
 
+// FindClaudePrompt lists the transcripts of sessions that ran in cwd and whose first prompt is
+// exactly prompt, among those written since the given time. It finds a claude -p session that ended
+// without printing its id: no other session in the folder starts with the same text. The result is
+// sorted.
+func FindClaudePrompt(configDirs []string, cwd, prompt string, since time.Time) []string {
+	prompt = strings.TrimSpace(prompt)
+	if prompt == "" {
+		return nil
+	}
+	var out []string
+	for _, dir := range configDirs {
+		paths, _ := filepath.Glob(filepath.Join(dir, "projects", ClaudeProjectKey(cwd), "*.jsonl"))
+		for _, path := range paths {
+			fi, err := os.Stat(path)
+			// A file system may round the time down.
+			if err != nil || fi.IsDir() || fi.ModTime().Before(since.Add(-time.Second)) {
+				continue
+			}
+			if strings.TrimSpace(firstPrompt(path)) == prompt {
+				out = append(out, path)
+			}
+		}
+	}
+	sort.Strings(out)
+	return out
+}
+
+// firstPrompt returns the text of a transcript's first user message, "" when the first
+// headLines lines have none.
+func firstPrompt(path string) string {
+	f, err := os.Open(path)
+	if err != nil {
+		return ""
+	}
+	defer f.Close()
+	r := bufio.NewReaderSize(f, 1<<20)
+	for range headLines {
+		line, err := r.ReadBytes('\n')
+		var l struct {
+			Type    string `json:"type"`
+			Message struct {
+				Content json.RawMessage `json:"content"`
+			} `json:"message"`
+		}
+		if json.Unmarshal(line, &l) == nil && l.Type == "user" {
+			var text string
+			if json.Unmarshal(l.Message.Content, &text) == nil {
+				return text
+			}
+			var blocks []struct {
+				Text string `json:"text"`
+			}
+			if json.Unmarshal(l.Message.Content, &blocks) == nil && len(blocks) > 0 {
+				return blocks[0].Text
+			}
+			return ""
+		}
+		if err != nil {
+			return ""
+		}
+	}
+	return ""
+}
+
 // FindClaudeSessions lists the session transcripts of a task, across every config dir
 // (claude-swap keeps one per account, so a task can span several). A session belongs to the
 // task when its title equals the task's tmux session. If none does, sessions with no title
```

- [ ] **Step 4: Read the usage of a pass and send it**

Create `internal/runner/passusage.go`:

```go
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

// The usage of an orchestrator pass. Claude prints it in the JSON it ends with, also when it ends
// with an error; a pass that was killed prints nothing, and then its transcript has it. agy names
// its conversation in its first event, so a killed pass is found too, and the numbers are in the
// conversation's database.

// claudeResult is the usage part of what claude -p --output-format json prints (checked with Claude
// Code 2.1.357).
type claudeResult struct {
	SessionID     string                      `json:"session_id"`
	TotalCostUSD  *float64                    `json:"total_cost_usd"`
	DurationAPIMS *int64                      `json:"duration_api_ms"`
	NumTurns      int                         `json:"num_turns"`
	ModelUsage    map[string]claudeModelUsage `json:"modelUsage"`
	SubagentStats struct {
		Spawned int `json:"spawned"`
	} `json:"subagent_stats"`
}

type claudeModelUsage struct {
	InputTokens              int64    `json:"inputTokens"`
	OutputTokens             int64    `json:"outputTokens"`
	ThinkingTokens           int64    `json:"thinkingTokens"`
	CacheReadInputTokens     int64    `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64    `json:"cacheCreationInputTokens"`
	ContextWindow            int64    `json:"contextWindow"`
	CostUSD                  *float64 `json:"costUSD"`
}

// claudePassRuns returns the sessions of a pass that ran in repoDir on prompt.
func (o *Orchestrator) claudePassRuns(stdout, repoDir, prompt, modelRequested string, started, ended time.Time) []model.TaskRun {
	if run, ok := claudeResultRun(stdout, started, ended); ok {
		run.ModelRequested = modelRequested
		return []model.TaskRun{run}
	}
	var runs []model.TaskRun
	for _, path := range usage.FindClaudePrompt(usage.ExpandDirs(o.ClaudeConfigDirs), repoDir, prompt, started) {
		run, err := usage.ParseClaudeSession(path)
		if err != nil {
			if !errors.Is(err, usage.ErrNoUsage) {
				log.Printf("orchestrator usage: read %s: %v", path, err)
			}
			continue
		}
		run.ModelRequested = modelRequested
		runs = append(runs, run)
	}
	return runs
}

// claudeResultRun reads the run out of claude's JSON result; ok is false when stdout has none with
// usage, as for a killed pass.
func claudeResultRun(stdout string, started, ended time.Time) (run model.TaskRun, ok bool) {
	idx := strings.IndexByte(stdout, '{') // after the account picker's banner
	if idx < 0 {
		return run, false
	}
	var res claudeResult
	if json.Unmarshal([]byte(stdout[idx:]), &res) != nil || res.SessionID == "" || len(res.ModelUsage) == 0 {
		return run, false
	}
	run = model.TaskRun{
		Agent: model.AgentClaude, Source: model.RunSourceClaudeResult, SourceRef: res.SessionID,
		APICalls: res.NumTurns, Subagents: res.SubagentStats.Spawned, APIDurationMS: res.DurationAPIMS,
		StartedAt: started, EndedAt: ended, Complete: true,
	}
	if res.TotalCostUSD != nil {
		run.CostUSD, run.CostSource = res.TotalCostUSD, model.CostSourceClaudeCode
	}
	names := make([]string, 0, len(res.ModelUsage))
	for name := range res.ModelUsage {
		names = append(names, name)
	}
	slices.Sort(names)
	most := int64(-1)
	for _, name := range names {
		m := res.ModelUsage[name]
		run.Usage = append(run.Usage, model.TaskRunUsage{
			Model: name, InputTokens: m.InputTokens, OutputTokens: m.OutputTokens,
			CacheReadTokens: m.CacheReadInputTokens, CacheWriteTokens: m.CacheCreationInputTokens, CostUSD: m.CostUSD,
		})
		run.ThinkingTokens += m.ThinkingTokens
		if m.OutputTokens > most { // the pass's model is the one that wrote the most
			run.Model, run.ContextWindow, most = name, m.ContextWindow, m.OutputTokens
		}
	}
	return run, true
}

// agyPassRuns returns the session of an agy pass, read from the conversation that its output names.
func (o *Orchestrator) agyPassRuns(stdout, modelRequested string, started, ended time.Time) []model.TaskRun {
	id := agyConversationID(stdout)
	if o.AgyDir == "" || id == "" {
		return nil
	}
	run, err := usage.ParseAgyConversation(filepath.Join(o.AgyDir, "conversations", id+".db"))
	if err != nil {
		if !errors.Is(err, usage.ErrNoUsage) {
			log.Printf("orchestrator usage: read agy conversation %s: %v", id, err)
		}
		return nil
	}
	run.ModelRequested = modelRequested
	run.StartedAt, run.EndedAt, run.Complete = started, ended, true
	return []model.TaskRun{run}
}

// agyConversationID finds the conversation id in agy's stream-json output. The first event has it,
// so a pass that was stopped early has one too. An id with a path separator is no id.
func agyConversationID(stdout string) string {
	for line := range strings.Lines(stdout) {
		var ev struct {
			ConversationID string `json:"conversation_id"`
			Result         struct {
				ConversationID string `json:"conversation_id"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		for _, id := range []string{ev.ConversationID, ev.Result.ConversationID} {
			if id != "" && filepath.Base(id) == id {
				return id
			}
		}
	}
	return ""
}

// savePassRuns posts the usage of a pass, trying again when the server does not answer. Losing it
// only costs statistics, so it never fails the pass. It also posts for a pass that the runner's
// shutdown or its time limit ended.
func (r *Runner) savePassRuns(ctx context.Context, jobID int64, runs []model.TaskRun) {
	waits := r.ClaimRetry
	if waits == nil {
		waits = defaultClaimRetry
	}
	for attempt := 0; ; attempt++ {
		actx, cancel := detached(ctx)
		err := r.Client.PutOrchestratorRuns(actx, jobID, runs)
		cancel()
		if err == nil {
			return
		}
		// A server from before the route, or a job that is gone: another try gets the same answer.
		if errors.Is(err, ErrNotFound) || attempt >= len(waits) {
			log.Printf("orchestrate: save the usage of job %d: %v", jobID, err)
			return
		}
		time.Sleep(waits[attempt])
	}
}
```

Change `internal/runner/client.go`:

```diff
--- a/internal/runner/client.go
+++ b/internal/runner/client.go
@@ -212,6 +212,12 @@ func (c *Client) PutTaskRuns(ctx context.Context, taskID int64, runs []model.Tas
 	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/tasks/%d/runs", taskID), body, nil)
 }
 
+// PutOrchestratorRuns upserts the agent sessions of a job's pass (PUT /api/orchestrate/jobs/{id}/runs),
+// keyed by (job, source_ref). ErrNotFound means the job is gone or the server is older.
+func (c *Client) PutOrchestratorRuns(ctx context.Context, jobID int64, runs []model.TaskRun) error {
+	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/orchestrate/jobs/%d/runs", jobID), model.PutRunsRequest{Runs: runs}, nil)
+}
+
 // PutTaskChecks replaces the checks recorded for a task (PUT /api/tasks/{id}/checks).
 func (c *Client) PutTaskChecks(ctx context.Context, taskID int64, checks []model.TaskCheck) error {
 	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/tasks/%d/checks", taskID), model.PutChecksRequest{Checks: checks}, nil)
```

- [ ] **Step 5: Call it from both agents**

Change `internal/runner/orchestrator.go`:

```diff
--- a/internal/runner/orchestrator.go
+++ b/internal/runner/orchestrator.go
@@ -302,6 +302,12 @@ type Orchestrator struct {
 	Apps func() ([]string, error)
 	// SaveImages downloads the images of the draft a pass places into a folder. The Runner sets it.
 	SaveImages func(ctx context.Context, dir string, images []model.ReviewImage) []attachedImage
+	// SavePassRuns saves the usage of a pass whose agent has ended, well or badly. The Runner sets it.
+	SavePassRuns func(ctx context.Context, jobID int64, runs []model.TaskRun)
+	// ClaudeConfigDirs and AgyDir are the Runner's, which sets them: where a pass's own usage is
+	// read when the agent did not print it.
+	ClaudeConfigDirs []string
+	AgyDir           string
 }
 
 func (o *Orchestrator) Run(ctx context.Context, repoDir string, graph model.AppGraph, job model.OrchestrateJob) (model.SuggestionsRequest, error) {
@@ -339,10 +345,17 @@ func (o *Orchestrator) Run(ctx context.Context, repoDir string, graph model.AppG
 	taskID, projectID := orchestratorQuestionContext(graph, job, decides)
 	qEnv := orchestratorQuestionEnv(taskID, projectID)
 	var out string
+	var runs []model.TaskRun
 	if o.AgentCmd == AgentCmdAgy {
-		out, err = o.runAgyOrchestrator(ctx, repoDir, strings.Replace(prompt, orchestratorToolsClaude, orchestratorToolsAgy, 1), qEnv)
+		out, runs, err = o.runAgyOrchestrator(ctx, repoDir, strings.Replace(prompt, orchestratorToolsClaude, orchestratorToolsAgy, 1), qEnv)
 	} else {
-		out, err = o.runClauto(ctx, repoDir, prompt, qEnv)
+		out, runs, err = o.runClauto(ctx, repoDir, prompt, qEnv)
+	}
+	switch {
+	case len(runs) == 0:
+		log.Printf("orchestrate %s: the pass of job %d left no usage to save", job.App, job.ID)
+	case o.SavePassRuns != nil:
+		o.SavePassRuns(ctx, job.ID, runs) // before anything below can fail the pass
 	}
 	if err != nil {
 		return model.SuggestionsRequest{}, err
@@ -481,7 +494,7 @@ func (o *Orchestrator) mcpConfigJSON(extraEnv map[string]string) (string, error)
 }
 
 // runClauto runs one orchestrator pass with clauto and returns its stdout.
-func (o *Orchestrator) runClauto(ctx context.Context, repoDir, prompt string, extraEnv map[string]string) (string, error) {
+func (o *Orchestrator) runClauto(ctx context.Context, repoDir, prompt string, extraEnv map[string]string) (string, []model.TaskRun, error) {
 	bin := o.ClautoBin
 	if bin == "" {
 		bin = "clauto"
@@ -492,7 +505,7 @@ func (o *Orchestrator) runClauto(ctx context.Context, repoDir, prompt string, ex
 	}
 	mcpCfg, err := o.mcpConfigJSON(extraEnv)
 	if err != nil {
-		return "", err
+		return "", nil, err
 	}
 	cmd := exec.CommandContext(ctx, bin,
 		"--unattended", "-p",
@@ -516,7 +529,10 @@ func (o *Orchestrator) runClauto(ctx context.Context, repoDir, prompt string, ex
 	var stdout, stderr bytes.Buffer
 	cmd.Stdout = &stdout
 	cmd.Stderr = &stderr
-	if err := cmd.Run(); err != nil {
+	started := time.Now()
+	err = cmd.Run()
+	runs := o.claudePassRuns(stdout.String(), repoDir, prompt, mdl, started, time.Now())
+	if err != nil {
 		detail := strings.TrimSpace(stderr.String())
 		// stderr alone is often just the account picker's banner (task #1025, #1027): claude -p
 		// --output-format json still writes a JSON envelope with the real reason (e.g. "Prompt is
@@ -527,9 +543,9 @@ func (o *Orchestrator) runClauto(ctx context.Context, repoDir, prompt string, ex
 			}
 			detail += result
 		}
-		return "", fmt.Errorf("clauto -p failed: %v (stderr: %s)", err, detail)
+		return "", runs, fmt.Errorf("clauto -p failed: %v (stderr: %s)", err, detail)
 	}
-	return stdout.String(), nil
+	return stdout.String(), runs, nil
 }
 
 // resultFromClaudeOutput pulls the "result" message out of claude -p --output-format json's
```

Change `internal/runner/agy.go`:

```diff
--- a/internal/runner/agy.go
+++ b/internal/runner/agy.go
@@ -314,7 +314,7 @@ func (r *Runner) launchAgyWithSettings(ctx context.Context, worktreePath, branch
 // result, which carries structured_output like Claude's envelope. The prompt goes on stdin
 // as one stream-json event, because the whole graph and spec may be longer than one argv
 // string may be.
-func (o *Orchestrator) runAgyOrchestrator(ctx context.Context, repoDir, prompt string, extraEnv map[string]string) (string, error) {
+func (o *Orchestrator) runAgyOrchestrator(ctx context.Context, repoDir, prompt string, extraEnv map[string]string) (string, []model.TaskRun, error) {
 	bin := o.AgyBin
 	if bin == "" {
 		bin = "agy"
@@ -328,7 +328,7 @@ func (o *Orchestrator) runAgyOrchestrator(ctx context.Context, repoDir, prompt s
 		"message": map[string]string{"role": "user", "content": prompt},
 	})
 	if err != nil {
-		return "", err
+		return "", nil, err
 	}
 	cmd := exec.CommandContext(ctx, bin,
 		"--no-server",
@@ -349,25 +349,27 @@ func (o *Orchestrator) runAgyOrchestrator(ctx context.Context, repoDir, prompt s
 	var stdout, stderr bytes.Buffer
 	cmd.Stdout = &stdout
 	cmd.Stderr = &stderr
+	started := time.Now()
 	runErr := cmd.Run()
+	runs := o.agyPassRuns(stdout.String(), mdl, started, time.Now())
 	result, perr := agyResult(stdout.String())
 	if runErr != nil {
 		msg := strings.TrimSpace(stderr.String())
 		if perr == nil && result.errText() != "" {
 			msg = result.errText()
 		}
-		return "", fmt.Errorf("agy -p failed: %v (%s)", runErr, msg)
+		return "", runs, fmt.Errorf("agy -p failed: %v (%s)", runErr, msg)
 	}
 	if perr != nil {
-		return "", fmt.Errorf("%w (stderr: %s)", perr, strings.TrimSpace(stderr.String()))
+		return "", runs, fmt.Errorf("%w (stderr: %s)", perr, strings.TrimSpace(stderr.String()))
 	}
 	if result.Status != "SUCCESS" {
-		return "", fmt.Errorf("agy run ended with status %q: %s", result.Status, cmp.Or(result.errText(), strings.TrimSpace(stderr.String())))
+		return "", runs, fmt.Errorf("agy run ended with status %q: %s", result.Status, cmp.Or(result.errText(), strings.TrimSpace(stderr.String())))
 	}
 	if len(result.StructuredOutput) == 0 || string(result.StructuredOutput) == "null" {
-		return "", errors.New("agy returned no structured_output: is finish in the claudio-orchestrator agent's tools?")
+		return "", runs, errors.New("agy returned no structured_output: is finish in the claudio-orchestrator agent's tools?")
 	}
-	return string(result.raw), nil
+	return string(result.raw), runs, nil
 }
 
 type agyRunResult struct {
```

Change `internal/runner/runner.go`:

```diff
--- a/internal/runner/runner.go
+++ b/internal/runner/runner.go
@@ -172,6 +172,15 @@ func (r *Runner) init() {
 	if r.Orchestrator.SaveImages == nil && r.Client != nil {
 		r.Orchestrator.SaveImages = r.Client.saveImages
 	}
+	if r.Orchestrator.SavePassRuns == nil && r.Client != nil {
+		r.Orchestrator.SavePassRuns = r.savePassRuns
+	}
+	if r.Orchestrator.ClaudeConfigDirs == nil {
+		r.Orchestrator.ClaudeConfigDirs = r.ClaudeConfigDirs
+	}
+	if r.Orchestrator.AgyDir == "" {
+		r.Orchestrator.AgyDir = r.AgyDir
+	}
 	if r.Orchestrator.Apps == nil && r.AppsDir != "" {
 		r.Orchestrator.Apps = (&apppicker.Picker{Root: r.AppsDir}).Folders
 	}
```

- [ ] **Step 6: Run the tests and see them pass**

```bash
go test ./internal/usage
go test ./internal/runner
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/runner/agy.go internal/runner/client.go internal/runner/orchestrator.go internal/runner/passusage.go internal/runner/passusage_test.go internal/runner/runner.go internal/usage/paths.go internal/usage/paths_test.go
git commit -m "feat: the runner saves the usage of every orchestrator pass"
```

### Task 7: Attach existing tasks to a loop

**Files:**
- Create: `internal/store/loop_attach.go`
- Modify: `internal/api/api.go`
- Modify: `internal/api/loops.go`
- Modify: `internal/model/loops.go`
- Test (create): `internal/store/loop_attach_test.go`
- Test: `internal/api/loop_source_test.go`

Each task becomes a `started` run with the task's own dates, and the task becomes its `run` part. The run counts as finished when its task is, like any other.

An alert task usually went through an orchestrator pass, which cancelled the draft the alert made and created a new task. The `client_key` stayed with the draft. So when no `event_key` is given, the server also looks for the key on a cancelled draft of the same app that ends in `:<subject>`. It forgets keys after 30 days, and then the run has none.

- [ ] **Step 1: Write the failing tests**

Change `internal/api/loop_source_test.go`:

```diff
--- a/internal/api/loop_source_test.go
+++ b/internal/api/loop_source_test.go
@@ -89,3 +89,46 @@ func TestPutOrchestratorRuns(t *testing.T) {
 		}
 	}
 }
+
+func TestAttachLoopTasksRoute(t *testing.T) {
+	s, ts, _ := newLoopServer(t)
+	lp, err := s.Store.CreateLoop(model.CreateLoopRequest{Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "chat", Prompt: "Look"})
+	if err != nil {
+		t.Fatal(err)
+	}
+	other, err := s.Store.CreateLoop(model.CreateLoopRequest{Name: "Other", Trigger: model.LoopTriggerEvent, App: "chat", Prompt: "Look"})
+	if err != nil {
+		t.Fatal(err)
+	}
+	task, err := s.Store.CreateTask(model.CreateTaskRequest{App: "chat", Prompt: "Investigate"})
+	if err != nil {
+		t.Fatal(err)
+	}
+	events, cancel := s.Hub.Subscribe()
+	defer cancel()
+	body := model.AttachLoopTasksRequest{Tasks: []model.AttachLoopTask{{TaskID: task.ID, Subject: "77"}}}
+	got := decodeAs[model.AttachLoopTasksResponse](t, post(t, ts.URL+"/api/loops/"+lp.Slug+"/attach", body), 200)
+	if got.Attached != 1 || len(got.Runs) != 1 || got.Runs[0].Subject != "77" {
+		t.Fatalf("attach: %+v", got)
+	}
+	for _, want := range []string{"task.updated", "loop.updated"} {
+		if ev := <-events; ev.Type != want {
+			t.Errorf("event %q, want %q", ev.Type, want)
+		}
+	}
+	if got = decodeAs[model.AttachLoopTasksResponse](t, post(t, ts.URL+"/api/loops/"+lp.Slug+"/attach", body), 200); got.Attached != 0 || len(got.Runs) != 1 {
+		t.Errorf("again: %+v", got)
+	}
+	for path, status := range map[string]int{other.Slug: 409, "nope": 404} {
+		resp := post(t, ts.URL+"/api/loops/"+path+"/attach", body)
+		resp.Body.Close()
+		if resp.StatusCode != status {
+			t.Errorf("%s: %d, want %d", path, resp.StatusCode, status)
+		}
+	}
+	resp := post(t, ts.URL+"/api/loops/"+lp.Slug+"/attach", model.AttachLoopTasksRequest{})
+	resp.Body.Close()
+	if resp.StatusCode != 422 {
+		t.Errorf("no tasks: %d, want 422", resp.StatusCode)
+	}
+}
```

Create `internal/store/loop_attach_test.go`:

```go
package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/model"
)

func sentryLoop(t *testing.T, s *Store) model.Loop {
	t.Helper()
	lp, err := s.CreateLoop(model.CreateLoopRequest{Name: "Sentry investigations", Trigger: model.LoopTriggerEvent,
		App: "claudio", Prompt: "Investigate {{issue_id}}"})
	if err != nil {
		t.Fatal(err)
	}
	return lp
}

func TestAttachLoopTasks(t *testing.T) {
	s, now := newStore(t)
	// The alert made a draft, and the pass that placed it made the task that ran.
	draft, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "Investigate", ClientKey: "sentry-investigation:m1:77"})
	if err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, draft.ID, model.TaskStatusCancelled)
	placed := addTask(t, s, model.CreateTaskRequest{Title: "Investigate Sentry issue 77"})
	direct, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "Investigate", ClientKey: "sentry-investigation:m2:88"})
	if err != nil {
		t.Fatal(err)
	}
	started := now.Add(5 * time.Minute)
	if _, err := s.db.Exec(`UPDATE tasks SET status='done', started_at=? WHERE id=?`, started.UnixMilli(), placed.ID); err != nil {
		t.Fatal(err)
	}
	created := placed.CreatedAt
	*now = now.Add(48 * time.Hour)
	lp := sentryLoop(t, s)

	req := model.AttachLoopTasksRequest{Tasks: []model.AttachLoopTask{
		{TaskID: placed.ID, Subject: "77"}, {TaskID: direct.ID, Subject: "88", EventKey: "given"}}}
	res, err := s.AttachLoopTasks(lp.Slug, req)
	if err != nil || res.Attached != 2 || len(res.Runs) != 2 {
		t.Fatalf("attach: %+v, %v", res, err)
	}
	run := res.Runs[0]
	if run.Cause != model.LoopCauseEvent || run.Subject != "77" || run.Status != model.LoopRunStarted || run.EventKey != "sentry-investigation:m1:77" ||
		run.TaskID == nil || *run.TaskID != placed.ID || !run.CreatedAt.Equal(created) || run.StartedAt == nil || !run.StartedAt.Equal(started) {
		t.Errorf("run: %+v", run)
	}
	if res.Runs[1].EventKey != "given" {
		t.Errorf("a given key wins: %+v", res.Runs[1])
	}
	wantLoop(t, s, placed.ID, run.ID, model.LoopPartRun)

	// Again: nothing new. And the alert that made the task is a duplicate now.
	if res, err = s.AttachLoopTasks(lp.Slug, req); err != nil || res.Attached != 0 || len(res.Runs) != 2 || res.Runs[0].ID != run.ID {
		t.Fatalf("second attach: %+v, %v", res, err)
	}
	ev, _, err := s.HandleLoopEvent(lp.Slug, model.LoopEventRequest{Key: "sentry-investigation:m1:77", Subject: "77", Vars: map[string]string{"issue_id": "77"}})
	if err != nil || ev.Result != model.LoopEventResultDuplicate {
		t.Errorf("repeated alert: %+v, %v", ev, err)
	}
}

func TestAttachLoopTasksRefuses(t *testing.T) {
	s, _ := newStore(t)
	lp := sentryLoop(t, s)
	_, task := startLoopRun(t, s, "App updates")
	free := addTask(t, s, model.CreateTaskRequest{})
	for name, c := range map[string]struct {
		slug  string
		tasks []model.AttachLoopTask
		want  error
	}{
		"unknown loop":       {"nope", []model.AttachLoopTask{{TaskID: free.ID}}, ErrNotFound},
		"unknown task":       {lp.Slug, []model.AttachLoopTask{{TaskID: free.ID}, {TaskID: 9999}}, ErrNotFound},
		"another loop's run": {lp.Slug, []model.AttachLoopTask{{TaskID: free.ID}, {TaskID: task.ID}}, ErrTaskInLoop},
		"no tasks":           {lp.Slug, nil, ErrInvalidLoop},
		"listed twice":       {lp.Slug, []model.AttachLoopTask{{TaskID: free.ID}, {TaskID: free.ID}}, ErrInvalidLoop},
	} {
		if _, err := s.AttachLoopTasks(c.slug, model.AttachLoopTasksRequest{Tasks: c.tasks}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	wantLoop(t, s, free.ID, 0, "") // every refusal left the other task alone
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/store ./internal/api -run Attach
```

Expected: FAIL. Both packages fail to build: `undefined: model.AttachLoopTasksRequest`.

- [ ] **Step 3: Add the request and the answer**

Change `internal/model/loops.go`:

```diff
--- a/internal/model/loops.go
+++ b/internal/model/loops.go
@@ -270,6 +270,27 @@ type AddLoopTaskResponse struct {
 	Message      string `json:"message,omitempty"`
 }
 
+// AttachLoopTask is one existing task to add to a loop as a past run.
+type AttachLoopTask struct {
+	TaskID  int64  `json:"task_id"`
+	Subject string `json:"subject,omitempty"` // what the run was about, e.g. the Sentry issue number
+	// EventKey is the key of the event that made the task. Without it, the server uses the
+	// client_key the task, or the draft it replaced, was created with, while it still knows it.
+	EventKey string `json:"event_key,omitempty"`
+}
+
+// AttachLoopTasksRequest is the body of POST /api/loops/{slug}/attach.
+type AttachLoopTasksRequest struct {
+	Tasks []AttachLoopTask `json:"tasks"`
+}
+
+// AttachLoopTasksResponse is its answer: the run of each task, in the order of the request, and how
+// many of them are new. The others were attached before.
+type AttachLoopTasksResponse struct {
+	Attached int       `json:"attached"`
+	Runs     []LoopRun `json:"runs"`
+}
+
 var (
 	loopSlugPattern        = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
 	loopNonSlugChars       = regexp.MustCompile(`[^a-z0-9]+`)
```

- [ ] **Step 4: Write the store**

Create `internal/store/loop_attach.go`:

```go
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"claudio/internal/model"
)

// ErrTaskInLoop is returned by AttachLoopTasks for a task that already belongs to another loop, or
// to this one as a created or follow-up task.
var ErrTaskInLoop = errors.New("task already belongs to a loop run")

// AttachLoopTasks adds tasks that exist to an active loop as past runs, each with the task's own
// dates. A task that is already a run of this loop is left as it is, so a repeat changes nothing.
// It is all or nothing: ErrNotFound for an unknown loop or task, ErrTaskInLoop for a task of
// another run, ErrInvalidLoop for an empty or repeated list.
func (s *Store) AttachLoopTasks(slug string, req model.AttachLoopTasksRequest) (model.AttachLoopTasksResponse, error) {
	out := model.AttachLoopTasksResponse{Runs: []model.LoopRun{}}
	err := s.inTx(func(tx *Store) error {
		lp, err := tx.GetLoop(slug)
		if err != nil {
			return err
		}
		if len(req.Tasks) == 0 {
			return fmt.Errorf("%w: tasks required", ErrInvalidLoop)
		}
		seen := map[int64]bool{}
		for _, a := range req.Tasks {
			if seen[a.TaskID] {
				return fmt.Errorf("%w: task %d is listed twice", ErrInvalidLoop, a.TaskID)
			}
			seen[a.TaskID] = true
			runID, added, err := tx.attachLoopTask(lp, a)
			if err != nil {
				return err
			}
			run, err := tx.getLoopRunByID(runID)
			if err != nil {
				return err
			}
			if added {
				out.Attached++
			}
			out.Runs = append(out.Runs, run)
		}
		return nil
	})
	if err != nil {
		return model.AttachLoopTasksResponse{}, err
	}
	return out, nil
}

// attachLoopTask returns the run of task a in lp, and whether it was added now.
func (s *Store) attachLoopTask(lp model.Loop, a model.AttachLoopTask) (runID int64, added bool, err error) {
	task, err := s.GetTask(a.TaskID)
	if errors.Is(err, ErrNotFound) {
		return 0, false, fmt.Errorf("%w: task %d", ErrNotFound, a.TaskID)
	}
	if err != nil {
		return 0, false, err
	}
	if task.LoopRunID != nil {
		if task.LoopPart == model.LoopPartRun && task.LoopID != nil && *task.LoopID == lp.ID {
			return *task.LoopRunID, false, nil
		}
		return 0, false, fmt.Errorf("%w: task %d, run %d", ErrTaskInLoop, task.ID, *task.LoopRunID)
	}
	subject, key := strings.TrimSpace(a.Subject), strings.TrimSpace(a.EventKey)
	if key == "" {
		if key, err = s.taskClientKey(task, subject); err != nil {
			return 0, false, err
		}
	}
	cause := model.LoopCauseManual
	var eventKey any
	if lp.Trigger == model.LoopTriggerEvent {
		cause = model.LoopCauseEvent
		if key != "" {
			// The loop may have a run for the event already. Keys are unique, so this one goes without.
			var taken bool
			if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM loop_runs WHERE loop_id=? AND (event_key=?
				OR EXISTS (SELECT 1 FROM json_each(joined_keys_json) WHERE value=?)))`, lp.ID, key, key).Scan(&taken); err != nil {
				return 0, false, err
			}
			if !taken {
				eventKey = key
			}
		}
	}
	created := task.CreatedAt.UnixMilli()
	started := created
	if task.StartedAt != nil {
		started = task.StartedAt.UnixMilli()
	}
	res, err := s.db.Exec(`INSERT INTO loop_runs(loop_id, cause, event_key, subject, occurred_at, status, task_id, created_at, started_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, lp.ID, cause, eventKey, subject, created, model.LoopRunStarted, task.ID, created, started)
	if err != nil {
		return 0, false, err
	}
	if runID, err = res.LastInsertId(); err != nil {
		return 0, false, err
	}
	return runID, true, s.linkRunTask(task.ID)
}

// taskClientKey returns the client_key that the task was created with, or "" when it had none or the
// server has forgotten it (requestKeyTTL). An orchestrator pass replaces a draft with a new task and
// leaves the key on the cancelled draft, so a key that ends in ":<subject>", on the latest cancelled
// task of the same app from before this one, counts too. Sentry alerts are keyed
// "sentry-investigation:<message>:<issue>".
func (s *Store) taskClientKey(task model.Task, subject string) (string, error) {
	var key string
	err := s.db.QueryRow(`SELECT k.key FROM request_keys k JOIN tasks t ON t.id=k.item_id
		WHERE k.key LIKE 'task:%' AND (t.id=? OR (?!='' AND t.app=? AND t.status='cancelled' AND t.id<?
			AND substr(k.key, -length(?)-1)=':'||?))
		ORDER BY t.id DESC LIMIT 1`, task.ID, subject, task.App, task.ID, subject, subject).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return strings.TrimPrefix(key, "task:"), err
}
```

- [ ] **Step 5: Add the route**

Change `internal/api/api.go`:

```diff
--- a/internal/api/api.go
+++ b/internal/api/api.go
@@ -108,6 +108,7 @@ func (s *Server) Handler() http.Handler {
 	mux.HandleFunc("PATCH /api/loops/{slug}", s.updateLoop)
 	mux.HandleFunc("DELETE /api/loops/{slug}", s.deleteLoop)
 	mux.HandleFunc("POST /api/loops/{slug}/run", s.runLoopNow)
+	mux.HandleFunc("POST /api/loops/{slug}/attach", s.attachLoopTasks)
 	mux.HandleFunc("POST /api/loops/{slug}/events", s.postLoopEvent)
 	mux.HandleFunc("POST /api/loops/{slug}/tasks/{id}/create-anyway", s.createLoopTaskAnyway)
 	mux.HandleFunc("GET /api/tasks", s.listTasks)
```

Change `internal/api/loops.go`:

```diff
--- a/internal/api/loops.go
+++ b/internal/api/loops.go
@@ -140,6 +140,37 @@ func (s *Server) runLoopNow(w http.ResponseWriter, r *http.Request) {
 	}
 }
 
+// attachLoopTasks serves POST /api/loops/{slug}/attach: it adds tasks from before the loop to it as
+// past runs. Doing it again changes nothing.
+func (s *Server) attachLoopTasks(w http.ResponseWriter, r *http.Request) {
+	var req model.AttachLoopTasksRequest
+	if !readJSON(w, r, &req) {
+		return
+	}
+	slug := r.PathValue("slug")
+	res, err := s.Store.AttachLoopTasks(slug, req)
+	switch {
+	case errors.Is(err, store.ErrNotFound):
+		writeErr(w, 404, err.Error())
+	case errors.Is(err, store.ErrTaskInLoop):
+		writeErr(w, 409, err.Error())
+	case errors.Is(err, store.ErrInvalidLoop):
+		writeErr(w, 422, err.Error())
+	case err != nil:
+		writeErr(w, 500, err.Error())
+	default:
+		if res.Attached > 0 {
+			for _, run := range res.Runs {
+				if task, err := s.Store.GetTask(*run.TaskID); err == nil {
+					s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
+				}
+			}
+			s.publishLoopBySlug(slug)
+		}
+		writeJSON(w, 200, res)
+	}
+}
+
 func (s *Server) postLoopEvent(w http.ResponseWriter, r *http.Request) {
 	var req model.LoopEventRequest
 	if !readJSON(w, r, &req) {
```

- [ ] **Step 6: Run the tests and see them pass**

```bash
go test ./internal/store ./internal/api -run 'Attach|Loop'
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/api/api.go internal/api/loop_source_test.go internal/api/loops.go internal/model/loops.go internal/store/loop_attach.go internal/store/loop_attach_test.go
git commit -m "feat: attach existing tasks to a loop as past runs"
```

### Task 8: The agent tools, the connector and the CLI name the source

**Files:**
- Modify: `cmd/claudio/main.go`
- Modify: `internal/mcpremote/followup.go`
- Modify: `internal/proxy/client.go`
- Modify: `internal/proxy/tools.go`
- Test (create): `internal/proxy/source_task_test.go`
- Test: `cmd/claudio/main_test.go`
- Test: `internal/mcpremote/followup_test.go`

The proxy and the CLI know the task of their session from `CLAUDIO_TASK_ID`. No tool gets a new argument, so an agent cannot forget it. The connector names the task that is followed up.

- [ ] **Step 1: Write the failing tests**

Change `cmd/claudio/main_test.go`:

```diff
--- a/cmd/claudio/main_test.go
+++ b/cmd/claudio/main_test.go
@@ -265,3 +265,21 @@ func TestDoneFallsBackToRetryMergeFromNeedsReview(t *testing.T) {
 		t.Fatalf("paths %v, want %v", paths, want)
 	}
 }
+
+func TestCLIAddNamesTheSessionsTask(t *testing.T) {
+	var body map[string]any
+	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
+		body = nil
+		_ = json.NewDecoder(r.Body).Decode(&body)
+		_ = json.NewEncoder(w).Encode(model.Task{ID: 8, App: "claudio", Status: "draft"})
+	}))
+	defer srv.Close()
+	for env, want := range map[string]any{"41": float64(41), "": nil, "x": nil} {
+		if err := run(srv.URL, srv.Client(), []string{"add", "claudio", "do", "thing"}, env); err != nil {
+			t.Fatal(err)
+		}
+		if body["source_task_id"] != want {
+			t.Errorf("CLAUDIO_TASK_ID=%q: source_task_id %v, want %v", env, body["source_task_id"], want)
+		}
+	}
+}
```

Change `internal/mcpremote/followup_test.go`:

```diff
--- a/internal/mcpremote/followup_test.go
+++ b/internal/mcpremote/followup_test.go
@@ -204,3 +204,22 @@ func (h *harness) deps(t *testing.T, id int64) []model.Dependency {
 	}
 	return out
 }
+
+func TestAddFollowUpTaskJoinsTheLoopRunOfItsOriginal(t *testing.T) {
+	h := newHarness(t)
+	lp, err := h.store.CreateLoop(model.CreateLoopRequest{Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "claudio", Prompt: "Look"})
+	if err != nil {
+		t.Fatal(err)
+	}
+	orig := h.task(t, model.CreateTaskRequest{App: "claudio", Title: "Investigate", Prompt: "Look"})
+	res, err := h.store.AttachLoopTasks(lp.Slug, model.AttachLoopTasksRequest{Tasks: []model.AttachLoopTask{{TaskID: orig.ID}}})
+	if err != nil {
+		t.Fatal(err)
+	}
+	var out FollowUpOutput
+	h.call(t, "add_follow_up_task", map[string]any{"task_id": orig.ID, "prompt": "Fix it"}, &out)
+	got, err := h.store.GetTask(out.ID)
+	if err != nil || got.LoopRunID == nil || *got.LoopRunID != res.Runs[0].ID || got.LoopPart != model.LoopPartFollowUp {
+		t.Fatalf("follow-up: %+v, %v", got, err)
+	}
+}
```

Create `internal/proxy/source_task_test.go`:

```go
package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"claudio/internal/model"
)

// Work that an agent queues from a task's session names that task; outside a task it names none.
func TestQueueToolsNameTheSessionsTask(t *testing.T) {
	id := int64(41)
	for name, c := range map[string]struct {
		taskID *int64
		want   any
	}{"in a task": {&id, float64(41)}, "outside": {nil, nil}} {
		t.Run(name, func(t *testing.T) {
			sent := map[string]map[string]any{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				sent[r.URL.Path] = body
				_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "app": "claudio", "status": "queued"})
			}))
			defer srv.Close()
			cl := &Client{BaseURL: srv.URL, HTTP: srv.Client(), Session: model.Session{Machine: "pc", Cwd: "/c/claudio"}, TaskID: c.taskID}
			server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
			Register(server, cl, Options{})
			ct, st := mcp.NewInMemoryTransports()
			ctx := context.Background()
			if _, err := server.Connect(ctx, st, nil); err != nil {
				t.Fatal(err)
			}
			sess, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "test"}, nil).Connect(ctx, ct, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer sess.Close()
			for tool, args := range map[string]map[string]any{
				"add_to_queue":    {"app": "claudio", "title": "T", "prompt": "p"},
				"orchestrate_app": {"app": "claudio", "summary": "Plan it"},
			} {
				if res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args}); err != nil || res.IsError {
					t.Fatalf("%s: %+v, %v", tool, res, err)
				}
			}
			for _, path := range []string{"/api/tasks", "/api/apps/claudio/orchestrate"} {
				body, ok := sent[path]
				if !ok || body["source_task_id"] != c.want {
					t.Errorf("%s: body %v, want source_task_id %v", path, body, c.want)
				}
			}
		})
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/proxy -run QueueToolsName
go test ./internal/mcpremote -run JoinsTheLoopRun
go test ./cmd/claudio -run NamesTheSessionsTask
```

Expected: FAIL. The requests have no `source_task_id` (`source_task_id <nil>, want 41`) and the follow-up has no loop run.

- [ ] **Step 3: Agent tools**

`orchestrate_project`, the old name of `orchestrate_app`, goes through the same client method.

Change `internal/proxy/client.go`:

```diff
--- a/internal/proxy/client.go
+++ b/internal/proxy/client.go
@@ -185,10 +185,18 @@ func (c *Client) CreateTask(ctx context.Context, req model.CreateTaskRequest) (m
 func (c *Client) OrchestrateApp(ctx context.Context, app, documentPath, summary string) (model.OrchestrateJob, error) {
 	var out model.OrchestrateJob
 	path := "/api/apps/" + url.PathEscape(app) + "/orchestrate"
-	_, err := c.do(ctx, "POST", path, model.OrchestrateRequest{DocumentPath: documentPath, Summary: summary}, &out)
+	_, err := c.do(ctx, "POST", path, model.OrchestrateRequest{DocumentPath: documentPath, Summary: summary, SourceTaskID: c.sourceTask()}, &out)
 	return out, err
 }
 
+// sourceTask is the task this session runs, which the work it queues comes from; 0 outside a task.
+func (c *Client) sourceTask() int64 {
+	if c.TaskID == nil {
+		return 0
+	}
+	return *c.TaskID
+}
+
 // home is the directory whose "c" folder holds every app; empty Home means the user's home.
 func (c *Client) home() string {
 	if c.Home != "" {
```

Change `internal/proxy/tools.go`:

```diff
--- a/internal/proxy/tools.go
+++ b/internal/proxy/tools.go
@@ -202,7 +202,8 @@ func addToQueue(ctx context.Context, c *Client, in AddToQueueInput) (AddToQueueO
 	if app == "" {
 		return AddToQueueOutput{}, fmt.Errorf("app is required: this session's directory %q is not inside an app folder (~/c/<app>)", c.Session.Cwd)
 	}
-	task, err := c.CreateTask(ctx, model.CreateTaskRequest{App: app, Title: strings.TrimSpace(in.Title), Prompt: in.Prompt})
+	task, err := c.CreateTask(ctx, model.CreateTaskRequest{App: app, Title: strings.TrimSpace(in.Title), Prompt: in.Prompt,
+		SourceTaskID: c.sourceTask()})
 	if err != nil {
 		return AddToQueueOutput{}, err
 	}
```

- [ ] **Step 4: Connector**

Change `internal/mcpremote/followup.go`:

```diff
--- a/internal/mcpremote/followup.go
+++ b/internal/mcpremote/followup.go
@@ -117,7 +117,7 @@ func addFollowUpTask(ctx context.Context, c *Client, in AddFollowUpTaskInput) (F
 		return FollowUpOutput{}, fmt.Errorf("task %d was cancelled; a cancelled task cannot get a follow-up (use add_task for new work)", in.TaskID)
 	}
 	t, err := c.CreateTask(ctx, model.CreateTaskRequest{App: original.App, Title: strings.TrimSpace(in.Title),
-		Prompt: composeFollowUp(in.Prompt, original)})
+		Prompt: composeFollowUp(in.Prompt, original), SourceTaskID: original.ID})
 	if err != nil {
 		return FollowUpOutput{}, err
 	}
```

- [ ] **Step 5: CLI**

Change `cmd/claudio/main.go`:

```diff
--- a/cmd/claudio/main.go
+++ b/cmd/claudio/main.go
@@ -86,8 +86,9 @@ func run(baseURL string, client *http.Client, args []string, envTaskID string) e
 		}
 		app := fs.Arg(0)
 		prompt := strings.Join(fs.Args()[1:], " ")
+		source, _ := strconv.ParseInt(envTaskID, 10, 64) // 0 outside a task's session
 		var out model.Task
-		if err := postJSON(client, baseURL+"/api/tasks", model.CreateTaskRequest{App: app, Title: *title, Prompt: prompt}, &out); err != nil {
+		if err := postJSON(client, baseURL+"/api/tasks", model.CreateTaskRequest{App: app, Title: *title, Prompt: prompt, SourceTaskID: source}, &out); err != nil {
 			return err
 		}
 		fmt.Printf("task #%d (%s) queued for orchestrator in %s\n", out.ID, out.Title, out.App)
```

- [ ] **Step 6: Run the tests and see them pass**

```bash
go test ./internal/proxy ./internal/mcpremote ./cmd/claudio
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add cmd/claudio/main.go cmd/claudio/main_test.go internal/mcpremote/followup.go internal/mcpremote/followup_test.go internal/proxy/client.go internal/proxy/source_task_test.go internal/proxy/tools.go
git commit -m "feat: agent tools, connector and CLI name the source task"
```

### Task 9: The app names the source

**Files:**
- Modify: `ios/Sources/ClaudioCore/FixProblemContext.swift`
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift`
- Modify: `ios/Sources/ClaudioCore/PendingTaskSends.swift`
- Test: `ios/Tests/ClaudioCoreTests/CreateOnceTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/PendingTaskSendsTests.swift`

`PendingTaskSends.enqueue` builds the request of every new task, and it already gets the follow-up edge, so the source comes from there. An edge from a question is not a source. The Mac app shares this code. Nothing changes on screen.

On Linux, `swift` comes from swiftly, and `CLAUDIO_CORE_ONLY=1` builds only `ClaudioCore` and its tests.

- [ ] **Step 1: Write the failing tests**

Change `ios/Tests/ClaudioCoreTests/CreateOnceTests.swift`:

```diff
--- a/ios/Tests/ClaudioCoreTests/CreateOnceTests.swift
+++ b/ios/Tests/ClaudioCoreTests/CreateOnceTests.swift
@@ -27,6 +27,7 @@ import ClaudioCore
     let stuck = ClaudioTask(id: 9, app: "alpha", prompt: "p", status: "needs_review")
     let request = try #require(FixProblemSheetModel.request(instructions: "", for: stuck))
     #expect(request.fixesTaskId == 9)
+    #expect(request.sourceTaskId == 9)
     #expect(String(decoding: try JSON.encoder.encode(request), as: UTF8.self).contains(#""fixes_task_id":9"#))
     let refusal = TransitionRefusal.decode(Data("""
     {"error":"task #12 already fixes this problem","code":"fix_exists","task":{"id":12,"app":"alpha",
```

Change `ios/Tests/ClaudioCoreTests/PendingTaskSendsTests.swift`:

```diff
--- a/ios/Tests/ClaudioCoreTests/PendingTaskSendsTests.swift
+++ b/ios/Tests/ClaudioCoreTests/PendingTaskSendsTests.swift
@@ -113,3 +113,20 @@ private let serverB = URL(string: "http://192.168.1.4:4610")!
     #expect(kv.object(forKey: PerServerKey.of(PendingTaskSends.storageKey, server: serverA)) == nil)
     #expect(NewTaskDraft.restore(from: kv) == "Newer draft being typed")
 }
+
+@Test func followUpNamesTheTaskItComesFrom() throws {
+    var queue = PendingTaskSends()
+    let followUp = queue.enqueue(
+        app: "claudio", prompt: "Also add tests", userText: "Also add tests",
+        followUpEdge: FollowUpEdge(depId: 42, reason: "Follow-up to task #42"))
+    #expect(followUp.request.sourceTaskId == 42)
+    let body = String(decoding: try JSON.encoder.encode(followUp.request), as: UTF8.self)
+    #expect(body.contains(#""source_task_id":42"#))
+
+    let plain = queue.enqueue(app: "claudio", prompt: "New idea", userText: "New idea")
+    #expect(plain.request.sourceTaskId == nil)
+    let question = queue.enqueue(
+        app: "claudio", prompt: "After the answer", userText: "After the answer",
+        followUpEdge: FollowUpEdge(depKind: "question", depId: 7, reason: "Waits for the answer"))
+    #expect(question.request.sourceTaskId == nil)
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
. ~/.local/share/swiftly/env.sh
(cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'followUpNames|aFixTaskNames')
```

Expected: FAIL. The test target does not build: `value of type 'CreateTaskRequest' has no member 'sourceTaskId'`.

- [ ] **Step 3: Send `source_task_id`**

The JSON encoder turns `sourceTaskId` into `source_task_id`. `nil` is left out.

Change `ios/Sources/ClaudioCore/GraphModels.swift`:

```diff
--- a/ios/Sources/ClaudioCore/GraphModels.swift
+++ b/ios/Sources/ClaudioCore/GraphModels.swift
@@ -427,16 +427,21 @@ public struct CreateTaskRequest: Codable, Hashable, Sendable {
     public var clientKey: String?
     /// The task this one fixes: 409 when it has an open fix task or nothing left to fix.
     public var fixesTaskId: Int64?
+    /// The task this one comes from: the one it follows up or fixes. The new task joins that
+    /// task's loop run, if it has one. A server from before loops ignores it.
+    public var sourceTaskId: Int64?
     /// SHA-256 of the attached images, each uploaded before this request; nil when there are none.
     public var images: [String]?
 
     public init(
-        app: String, title: String? = nil, prompt: String, fixesTaskId: Int64? = nil, images: [String]? = nil
+        app: String, title: String? = nil, prompt: String, fixesTaskId: Int64? = nil,
+        sourceTaskId: Int64? = nil, images: [String]? = nil
     ) {
         self.app = app
         self.title = title
         self.prompt = prompt
         self.fixesTaskId = fixesTaskId
+        self.sourceTaskId = sourceTaskId
         self.images = images
     }
 }
```

Change `ios/Sources/ClaudioCore/PendingTaskSends.swift`:

```diff
--- a/ios/Sources/ClaudioCore/PendingTaskSends.swift
+++ b/ios/Sources/ClaudioCore/PendingTaskSends.swift
@@ -117,7 +117,9 @@ public struct PendingTaskSends: Codable, Equatable, Sendable {
     ) -> PendingTaskSend {
         var once = CreateOnce()
         let stamped = once.stamp(CreateTaskRequest(
-            app: app, prompt: prompt, images: images.isEmpty ? nil : images.map(\.sha256)))
+            app: app, prompt: prompt,
+            sourceTaskId: followUpEdge.flatMap { $0.depKind == "task" ? $0.depId : nil },
+            images: images.isEmpty ? nil : images.map(\.sha256)))
         let send = PendingTaskSend(
             id: id,
             request: stamped,
```

Change `ios/Sources/ClaudioCore/FixProblemContext.swift`:

```diff
--- a/ios/Sources/ClaudioCore/FixProblemContext.swift
+++ b/ios/Sources/ClaudioCore/FixProblemContext.swift
@@ -156,6 +156,6 @@ public enum FixProblemSheetModel {
     public static func request(instructions: String, for task: ClaudioTask) -> CreateTaskRequest? {
         guard let app = app(for: task) else { return nil }
         let prompt = FixProblemContext.compose(userText: trimmedInstructions(instructions), from: task)
-        return CreateTaskRequest(app: app, title: nil, prompt: prompt, fixesTaskId: task.id)
+        return CreateTaskRequest(app: app, title: nil, prompt: prompt, fixesTaskId: task.id, sourceTaskId: task.id)
     }
 }
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
. ~/.local/share/swiftly/env.sh
(cd ios && CLAUDIO_CORE_ONLY=1 swift test)
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/FixProblemContext.swift ios/Sources/ClaudioCore/GraphModels.swift ios/Sources/ClaudioCore/PendingTaskSends.swift ios/Tests/ClaudioCoreTests/CreateOnceTests.swift ios/Tests/ClaudioCoreTests/PendingTaskSendsTests.swift
git commit -m "feat: the app names the task a new task comes from"
```

### Task 10: Check everything together

- [ ] **Step 1: Run every check**

```bash
gofmt -l internal/store internal/model internal/api internal/runner internal/usage internal/proxy cmd
go vet ./...
go test ./...
```

Expected: `gofmt` prints nothing and every package passes.

```bash
. ~/.local/share/swiftly/env.sh
(cd ios && CLAUDIO_CORE_ONLY=1 swift test)
```

Expected: PASS.

- [ ] **Step 2: Check the migration on a copy of real data**

Do not start a server on the copy: it could send notifications and start loop runs. Open it with a temporary test instead. Create `internal/store/zz_live_test.go`:

```go
package store

import (
	"os"
	"testing"
)

func TestLiveCopy(t *testing.T) {
	for range 2 { // the second start changes nothing
		s, err := Open(os.Getenv("CLAUDIO_DB_COPY"))
		if err != nil {
			t.Fatal(err)
		}
		var runs, linked, tasks int
		if err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM loop_runs WHERE task_id IS NOT NULL),
			(SELECT COUNT(*) FROM tasks WHERE loop_part='run'), (SELECT COUNT(*) FROM tasks)`).Scan(&runs, &linked, &tasks); err != nil {
			t.Fatal(err)
		}
		if runs != linked {
			t.Errorf("%d runs with a task, %d tasks marked", runs, linked)
		}
		t.Logf("%d tasks, %d of them loop runs", tasks, linked)
		s.Close()
	}
}
```

Set `live` to the `-db` path of the running server (`pgrep -af claudio-server` shows it), then copy the database, run the test and delete the file:

```bash
d=$(mktemp -d)
sqlite3 "$live" ".backup $d/claudio.db"
CLAUDIO_DB_COPY="$d/claudio.db" go test ./internal/store -run TestLiveCopy -v
rm internal/store/zz_live_test.go
```

Expected: PASS, with the same counts twice. `git status --short` is then empty.

---

## Rollout (not part of the implementation)

1. Update the server before the runners. An older runner sends no usage, and a new runner with an older server logs one 404 per pass. Neither breaks a pass.
2. The proxy, the connector and the app can follow in any order. Until then their follow-ups are not counted.
3. Attach the old Sentry investigations once the Sentry loop exists and the classifier sends its alerts to it (spec section 10). Use the loop's real slug. This lists the tasks it would attach; check them first:

```bash
curl -s http://localhost:4610/api/tasks | jq '{tasks: [.[] | select(.app == "daisolar-chat" and .loop_run_id == null and (.status | IN("draft", "on_hold") | not)) | .id as $id | .prompt | split("\n")[] | capture("^sentry-issue-id:\\s*(?<issue>[0-9]+)\\s*$") | {task_id: $id, subject: .issue}]}' | tee /tmp/attach.json
```

```bash
curl -s -X POST -H 'Content-Type: application/json' --data @/tmp/attach.json http://localhost:4610/api/loops/sentry-investigations/attach | jq
```

On 2027-01-01 the first command gave #1319 and #1321. It leaves out drafts, because a pass may still replace them. Run it again later for any that were left: tasks that are already attached are not listed.
