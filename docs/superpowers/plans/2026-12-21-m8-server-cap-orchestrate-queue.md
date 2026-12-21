# M8 Plan 5: Server Cap and Orchestrator Queue Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** claudio-server enforces one cap on running agents (task sessions plus at most one orchestrator, which counts as one), and orchestrator passes become leased jobs in one queue shared by every app. The queue can be listed and a failed job retried.

**Architecture:** `orchestrate_jobs` gains a status and a lease (new `internal/store/orchestrate.go`). Adding a task queues a job for its app, or joins the one already queued. `/api/runner/next` counts running tasks plus the claimed job against `CLAUDIO_MAX_AGENTS` and claims a job when it hands one out. A runner that dies mid-pass loses the job when its lease runs out. The runner runs the pass in a goroutine, so merges and launches keep flowing during a pass, and it no longer caps itself.

**Tech Stack:** Go 1.27, `net/http` ServeMux patterns, SQLite through `modernc.org/sqlite`, `github.com/coder/websocket` (already used by `/ws`).

**Spec:** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`, gap 6 in full.

---

## Rules for the executor

- **This plan builds on plans 3 and 9.** Plan 3 (`docs/superpowers/plans/2026-12-21-m8-projects-schema.md`) changes `CreateTask`, `migrateTasks` and `checkMigrated`. Plan 9 (`docs/superpowers/plans/2026-12-21-m8-runner-hardening.md`) adds fields, a reaper and a merge gate to `internal/runner/runner.go`. Merge both before you start. Where they touch the same lines, the step says so and gives the change for both states.
- **Code in this plan was run.** Every task was applied in order to a scratch clone of `8afee08`, which is before plans 3 and 9 merged. After each task, `go vet ./...` and `go test -race -count=1 ./...` passed. The runner package also passed 3 repeats under `-race`. A `diff` block shows the change against the file as the previous task left it. Line numbers will have moved since then, so if a hunk doesn't apply, make the same change by hand. The context lines show where it goes.
- **Diffs:** save a `diff` block to a file and run `git apply <file>` from the repo root, or make the edit by hand.
- **Files you may touch:** only the ones in the table below. `ApplySuggestions` gets exactly two one-line changes (Task 2). Plan 6 rewrites the rest of it.
- **When this takes effect:** the server half goes live when git-sync lands `main` on the macmini and the server restarts. The PC runner stays on the old binary until M8's deploy task. The new server must keep working with that runner. It does: the server claims a job when it hands one out, finishes the job when the old runner posts suggestions with `job_id`, still honors `can_run=0`, and names a runner that sends no id by its address. Don't restart the runner and don't run `./activate`.
- **Runner rules:** you run inside a claudio-runner task worktree. Don't run finishing-a-development-branch. Don't merge, push or deploy, and don't call `orchestrate_project` or `orchestrate_app`. Commit everything and leave `git status` clean.

## The contract

**Job statuses** (`model.OrchestrateQueued`, `OrchestrateRunning`, `OrchestrateDone`, `OrchestrateFailed`): `queued` → `running` (claimed, with a lease) → `done` or `failed` (with the error). A `running` job whose lease has run out goes back to `queued`.

**New `orchestrate_jobs` columns**, added by idempotent `ALTER TABLE`s at every `Open`:

| Column | Type | Meaning |
|---|---|---|
| `status` | `TEXT NOT NULL DEFAULT 'queued'` | As above. Rows from before this plan become `queued`. |
| `claimed_by` | `TEXT NOT NULL DEFAULT ''` | The runner holding the job: `?runner=`, or `runner at <ip>` for an old runner |
| `claimed_at` | `INTEGER` (ms) | When it was claimed |
| `lease_until` | `INTEGER` (ms) | When the claim runs out |
| `error` | `TEXT NOT NULL DEFAULT ''` | Why it failed |
| `finished_at` | `INTEGER` (ms) | When it ended |

Plus index `orchestrate_jobs_status (status, app)`.

**`model.OrchestrateJob` JSON** gains `status` (always present), `claimed_by`, `claimed_at`, `lease_until`, `error` and `finished_at` (each omitted when empty). The legacy `project` field stays.

**Store** (`internal/store/orchestrate.go`):

| Function | Does |
|---|---|
| `QueueOrchestrate(app, req)` | Moved from `tasks.go`. A request with a document or a summary gets its own job. An empty one joins the app's queued job if there is one. |
| `NextOrchestrateJob()` | Moved. The job the next claim would get, or nil. Changes nothing. The id-less fallback it used to make up is gone. |
| `ClaimOrchestrateJob(runner, lease)` | In one transaction: puts expired leases back in the queue, returns nil if a job is running, drops queued jobs that have nothing left to place, then claims the oldest queued job. |
| `FinishOrchestrateJob(id, errText)` | `done`, or `failed` with `errText`. A job that already ended is returned unchanged. `ErrNotFound` for an unknown id. |
| `RetryOrchestrateJob(id)` | `failed` → `queued`, and the app's drafts that carry an `orchestrator_error` wait for the orchestrator again. `ErrJobNotFailed` if the job is not failed, `ErrNotFound` if it doesn't exist. |
| `GetOrchestrateJob(id)`, `ListOrchestrateJobs()` | One job. The queue, oldest first: everything not done, plus jobs done in the last 24 h. Listing expires leases first. |
| `AgentLoad(max)` | `model.AgentLoad{Running, Orchestrating, Max}` |
| unexported | `addOrchestrateColumns`, `queueForApp(app)` (called by `CreateTask`), `expireLeases`, `queryJobs`, `millis`, the constants `placeTasksSummary` and `hasWork` |

**Cap math** (`model.AgentLoad`): `Used() = Running + (1 if Orchestrating)`. `Running` counts tasks whose status is `running`, which includes `waiting_for_answer` since that is a running task with an open question. `completing`, `needs_review` and `queued` don't count. `CanOrchestrate() = !Orchestrating && Used() < Max` and `CanRun() = Used() < Max`.

**`/api/runner/next`:** merge first, never capped. Then orchestrate, if `CanOrchestrate` and a job can be claimed. Then run, if `can_run` is not `0` and `CanRun`. The optional `?runner=<name>` becomes `claimed_by`.

**Routes** (new `internal/api/orchestrate.go`):

- `GET /api/orchestrate/jobs` returns `model.OrchestrateQueue` `{"jobs": [...], "load": {"running", "orchestrating", "max"}}`.
- `POST /api/orchestrate/jobs/{id}/retry` returns 200 with the job, 409 with the job when it has not failed, 404 for an unknown id and 400 for a non-numeric one.

**WebSocket events:** `orchestrate.queued` (`POST …/orchestrate`) and `orchestrate.updated` (claimed, finished, retried). Both carry `orchestrate_job`. A task joining a queued job and a job being dropped have no event of their own. A queue view refetches `/api/orchestrate/jobs` on `task.*` and `orchestrate.*` events.

**Server config:** env `CLAUDIO_MAX_AGENTS`, default `4` (`api.DefaultMaxAgents`). A bad value logs and uses the default. The lease is `api.DefaultOrchestrateLease`, 20 min (`Server.OrchestrateLease`, no env var).

**Runner:** `Step` runs an orchestrate job in a goroutine (`WaitOrchestrator()` waits for it, and `Run` waits before it returns). A pass gets `orchestrateTimeout` (15 min, shorter than the lease) before it is reported failed. `Client.NextWork(ctx, runner, canRun, timeoutSec)` sends `runner=<Machine>`. `-slots`/`CLAUDIO_SLOTS` is now a soft cap that defaults to `0` (off). With 0 the runner always asks for run work and the server's cap decides.

## Decisions

- **Every pass sees the whole graph,** so one queued job per app is enough to place any number of new tasks. `CreateTask` joins the app's queued job. A `running` job doesn't count, because its pass read the graph before the task existed. An explicit request with a document or a summary (an approved spec) always gets its own job, because the orchestrator reads one document per pass.
- **Jobs with nothing to do are dropped at claim time.** `ApplySuggestions` creates the suggested tasks through `CreateTask` while their job is still `running`, so every pass would queue an "echo" job for its own output. Changing that means editing `ApplySuggestions`, which plan 6 owns. So a job that `CreateTask` queued (summary `Place new tasks`, no document) is skipped by `NextOrchestrateJob` and deleted by `ClaimOrchestrateJob` once no draft of its app has `orchestrator_needed=1`. That covers the echo, and also drafts that were approved, deleted or placed by another pass before the job ran. Jobs from `QueueOrchestrate` are never dropped.
- **Drafts from before this plan still get placed.** They relied on the made-up job. `addOrchestrateColumns` queues a `Place new tasks` job for every app that has a waiting draft and no queued or running job. It does this at every `Open`, which also covers a crash between inserting a task and queueing its job.
- **The lease outlasts the pass.** The runner kills a pass after 15 minutes and reports it failed. The server's lease is 20 minutes, so a live runner never loses its job to another one. A runner that dies loses it 20 minutes after the claim. A late result from a slow runner still ends the job.
- **Merges are never capped.** A merge doesn't start an agent, and it frees one.
- **`?can_run=0` is still honored.** The old runner sends it when its own 3 slots are full. Until the deploy task, the effective cap is the smaller of the two.
- **`ApplySuggestions`:** only its two `DELETE FROM orchestrate_jobs` lines change, to `FinishOrchestrateJob`. The handler in `internal/api/tasks.go` publishes `orchestrate.updated` after it.

## Known limits (for later plans)

- **A task added during a pass can lose its placement.** That was already true before this plan. `ApplySuggestions` clears `orchestrator_needed` on every draft of the app, including one added while the pass ran. Its queued job then has nothing to do and is dropped. Plan 6 should clear the flag only on drafts created before the job's `claimed_at`.
- **Plan 6's transaction variant of `CreateTask` must not call `queueForApp`.** A suggested task is placed by the pass that suggested it. `queueForApp` uses `s.db`, which would deadlock inside an open transaction anyway (the store has one connection).
- **The lease isn't renewed.** A pass that legitimately ran past 20 minutes would be handed out again. The runner's 15-minute timeout prevents that.
- **Plan 9's merge gate runs inline in the runner loop**, so while `.claudio/check` runs the runner asks for no work. The orchestrator goroutine is unaffected.

## Files

| File | Change |
|---|---|
| `internal/model/model.go` | Job statuses and fields, `AgentLoad`, `OrchestrateQueue`, `Event.OrchestrateJob` |
| `internal/model/orchestrate_test.go` (new) | Pins the JSON names |
| `internal/store/orchestrate.go`, `orchestrate_test.go` (new) | The queue |
| `internal/store/tasks.go` | `migrateTasks` calls `addOrchestrateColumns`; `CreateTask` queues; `QueueOrchestrate`/`NextOrchestrateJob` move out; two lines of `ApplySuggestions` |
| `internal/store/tasks_test.go`, `migrate_test.go` | The made-up job is gone; old jobs become `queued` |
| `internal/api/api.go` | `MaxAgents`, `OrchestrateLease`, two routes |
| `internal/api/runner.go` | The cap, claims, `?runner=` |
| `internal/api/runner_cap_test.go` (new) | Cap math, cap and one-at-a-time end to end |
| `internal/api/orchestrate.go`, `orchestrate_test.go` (new) | List and retry routes |
| `internal/api/tasks.go` | Events carry the job |
| `cmd/claudio-server/main.go`, `main_test.go` (new) | `CLAUDIO_MAX_AGENTS` |
| `internal/runner/runner.go`, `client.go`, `client_test.go`, `runner_test.go` | Background pass, `runner=`, soft cap |
| `cmd/claudio-runner/main.go` | `-slots` defaults to 0 |
| `docs/ROADMAP.md` | One line in the M8 section |

---

### Task 1: The model

**Files:**
- Modify: `internal/model/model.go`
- Create: `internal/model/orchestrate_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/model/orchestrate_test.go`:

```go
package model

import (
	"encoding/json"
	"testing"
	"time"
)

// The queue view (plan 8) and the old runner read these names.
func TestOrchestrateJobJSON(t *testing.T) {
	at := time.UnixMilli(1000)
	b, err := json.Marshal(OrchestrateJob{
		ID: 1, App: "claudio", Status: OrchestrateRunning, ClaimedBy: "pc",
		ClaimedAt: &at, LeaseUntil: &at, CreatedAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "app", "project", "status", "claimed_by", "claimed_at", "lease_until", "created_at"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("missing %q in %s", k, b)
		}
	}
	for _, k := range []string{"error", "finished_at", "document_path", "summary"} {
		if _, ok := raw[k]; ok {
			t.Errorf("%q should be omitted when empty: %s", k, b)
		}
	}

	b, _ = json.Marshal(OrchestrateQueue{Jobs: []OrchestrateJob{}, Load: AgentLoad{Running: 2, Orchestrating: true, Max: 4}})
	if string(b) != `{"jobs":[],"load":{"running":2,"orchestrating":true,"max":4}}` {
		t.Errorf("queue: %s", b)
	}
	b, _ = json.Marshal(Event{Type: "orchestrate.updated", OrchestrateJob: &OrchestrateJob{ID: 1}})
	raw = nil
	if err := json.Unmarshal(b, &raw); err != nil || raw["orchestrate_job"] == nil {
		t.Errorf("event: %s", b)
	}
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./internal/model/`
Expected: build failure, `unknown field Status in struct literal of type OrchestrateJob` (and `undefined: OrchestrateQueue`).

- [ ] **Step 3: Add the types**

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -65,10 +65,12 @@ type AskRequest struct {
 
 // Event is pushed to app clients over the WebSocket.
 type Event struct {
-	Type       string      `json:"type"` // question.{created,updated}, task.{created,updated}, dependency.{created,deleted}
+	Type       string      `json:"type"` // question.{created,updated}, task.{created,updated}, dependency.{created,deleted}, orchestrate.{queued,updated}
 	Question   *Question   `json:"question,omitempty"`
 	Task       *Task       `json:"task,omitempty"`
 	Dependency *Dependency `json:"dependency,omitempty"`
+	// OrchestrateJob is set on orchestrate.queued and orchestrate.updated.
+	OrchestrateJob *OrchestrateJob `json:"orchestrate_job,omitempty"`
 }
 
 const (
@@ -204,14 +206,58 @@ type OrchestrateRequest struct {
 	Summary      string `json:"summary,omitempty"`
 }
 
-// OrchestrateJob is a queued orchestrator run for claudio-runner.
+// Orchestrate job statuses: queued, then running once a runner claims it (with a lease),
+// then done or failed.
+const (
+	OrchestrateQueued  = "queued"
+	OrchestrateRunning = "running"
+	OrchestrateDone    = "done"
+	OrchestrateFailed  = "failed"
+)
+
+// OrchestrateJob is one orchestrator pass in the server's queue, shared by every app.
 type OrchestrateJob struct {
-	ID            int64     `json:"id"`
-	App           string    `json:"app"`
-	LegacyProject string    `json:"project,omitempty"` // old name of App; see compat.go
-	DocumentPath  string    `json:"document_path,omitempty"`
-	Summary       string    `json:"summary,omitempty"`
-	CreatedAt     time.Time `json:"created_at"`
+	ID            int64      `json:"id"`
+	App           string     `json:"app"`
+	LegacyProject string     `json:"project,omitempty"` // old name of App; see compat.go
+	DocumentPath  string     `json:"document_path,omitempty"`
+	Summary       string     `json:"summary,omitempty"`
+	Status        string     `json:"status"`
+	ClaimedBy     string     `json:"claimed_by,omitempty"`
+	ClaimedAt     *time.Time `json:"claimed_at,omitempty"`
+	LeaseUntil    *time.Time `json:"lease_until,omitempty"`
+	Error         string     `json:"error,omitempty"`
+	FinishedAt    *time.Time `json:"finished_at,omitempty"`
+	CreatedAt     time.Time  `json:"created_at"`
+}
+
+// AgentLoad is what counts against the server's cap on running agents: every task session
+// that is running (waiting_for_answer included) plus 1 while an orchestrate job is claimed.
+type AgentLoad struct {
+	Running       int  `json:"running"`
+	Orchestrating bool `json:"orchestrating"`
+	Max           int  `json:"max"`
+}
+
+// Used is the number of agents counted against Max.
+func (l AgentLoad) Used() int {
+	if l.Orchestrating {
+		return l.Running + 1
+	}
+	return l.Running
+}
+
+// CanOrchestrate reports whether an orchestrate job may be handed out: none is claimed and
+// a slot is free.
+func (l AgentLoad) CanOrchestrate() bool { return !l.Orchestrating && l.Used() < l.Max }
+
+// CanRun reports whether another task session may start.
+func (l AgentLoad) CanRun() bool { return l.Used() < l.Max }
+
+// OrchestrateQueue is the body of GET /api/orchestrate/jobs.
+type OrchestrateQueue struct {
+	Jobs []OrchestrateJob `json:"jobs"`
+	Load AgentLoad        `json:"load"`
 }
 
 // SuggestedTask is a new draft task created by the orchestrator when splitting a plan/prompt.
```

- [ ] **Step 4: Run the tests**

Run: `go vet ./... && go test ./...`
Expected: every package `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/model
git commit -m "Define orchestrate job statuses and the agent load

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: A queued job per app, finished instead of deleted

**Files:**
- Create: `internal/store/orchestrate.go`, `internal/store/orchestrate_test.go`
- Modify: `internal/store/tasks.go`, `internal/store/tasks_test.go`, `internal/store/migrate_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/store/orchestrate_test.go`:

```go
package store

import (
	"errors"
	"path/filepath"
	"testing"

	"claudio/internal/model"
)

func TestCreateTaskJoinsTheAppsQueuedJob(t *testing.T) {
	s, _ := newStore(t)
	for _, app := range []string{"claudio", "claudio", "mema"} {
		if _, err := s.CreateTask(model.CreateTaskRequest{App: app, Prompt: "go"}); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.ListOrchestrateJobs()
	if err != nil || len(jobs) != 2 {
		t.Fatalf("want one job per app, got %+v, %v", jobs, err)
	}
	for i, app := range []string{"claudio", "mema"} {
		if jobs[i].App != app || jobs[i].Status != model.OrchestrateQueued || jobs[i].Summary != placeTasksSummary {
			t.Fatalf("job %d: %+v", i, jobs[i])
		}
	}
}

func TestQueueOrchestrateJoinsOnlyWhenEmpty(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.QueueOrchestrate(" ", model.OrchestrateRequest{}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask without an app, got %v", err)
	}
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	placed, _ := s.NextOrchestrateJob()
	rerun, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{})
	if err != nil || rerun.ID != placed.ID {
		t.Fatalf("an empty request should join job %d, got %+v, %v", placed.ID, rerun, err)
	}
	spec, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: " docs/spec.md ", Summary: "approved"})
	if err != nil || spec.ID == placed.ID || spec.DocumentPath != "docs/spec.md" || spec.Status != model.OrchestrateQueued {
		t.Fatalf("a spec should get its own job, got %+v, %v", spec, err)
	}
}

func TestNextSkipsJobsWithNothingToPlace(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}) // approved without the orchestrator
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("nothing left to place, got %+v", next)
	}
}

func TestApplySuggestionsFinishesTheJob(t *testing.T) {
	s, _ := newStore(t)
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	job, _ := s.NextOrchestrateJob()
	_, _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID:    job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	done, _ := s.GetOrchestrateJob(job.ID)
	if done.Status != model.OrchestrateDone || done.FinishedAt == nil {
		t.Fatalf("want done, got %+v", done)
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("want nothing queued, got %+v", next)
	}

	failing, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "spec"})
	s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: failing.ID, Error: "clauto failed"})
	failed, _ := s.GetOrchestrateJob(failing.ID)
	if failed.Status != model.OrchestrateFailed || failed.Error != "clauto failed" {
		t.Fatalf("want failed, got %+v", failed)
	}
	if again, _ := s.FinishOrchestrateJob(failing.ID, ""); again.Status != model.OrchestrateFailed {
		t.Fatalf("a finished job must not change: %+v", again)
	}
	if _, err := s.FinishOrchestrateJob(999, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestOpenQueuesJobsForDraftsThatHaveNone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	// A database from before the queue: a waiting draft and no job.
	if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for i := 0; i < 2; i++ { // and again: no duplicate
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		jobs, _ := s.ListOrchestrateJobs()
		if len(jobs) != 1 || jobs[0].App != "claudio" || jobs[0].Status != model.OrchestrateQueued {
			t.Fatalf("open %d: %+v", i, jobs)
		}
		s.Close()
	}
}
```

In `internal/store/tasks_test.go`, `TestOrchestrateSynthesisReplaceErrorAndListApps` expects the made-up job. Expect a real one:

```diff
diff --git a/internal/store/tasks_test.go b/internal/store/tasks_test.go
--- a/internal/store/tasks_test.go
+++ b/internal/store/tasks_test.go
@@ -298,14 +298,14 @@ func TestApplySuggestionsDecomposesPlanAtomically(t *testing.T) {
 func TestOrchestrateSynthesisReplaceErrorAndListApps(t *testing.T) {
 	s, _ := newStore(t)
 
-	// Synthesized orchestrate job from draft task with orchestrator_needed=1.
+	// A new draft task queues a real job for its app.
 	orig, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Big task", Prompt: "split me"})
 	if err != nil {
 		t.Fatal(err)
 	}
-	synth, err := s.NextOrchestrateJob()
-	if err != nil || synth == nil || synth.ID != 0 || synth.App != "claudio" {
-		t.Fatalf("expected synthesized job for claudio, got %+v, %v", synth, err)
+	job, err := s.NextOrchestrateJob()
+	if err != nil || job == nil || job.ID == 0 || job.App != "claudio" || job.Summary != placeTasksSummary {
+		t.Fatalf("expected a queued job for claudio, got %+v, %v", job, err)
 	}
 
 	// ApplySuggestions with ReplaceTaskID cancels original and creates replacements.
```

In `internal/store/migrate_test.go`, `checkMigrated` (plan 3 adds three lines just above this one). An old job comes back as `queued`:

```diff
diff --git a/internal/store/migrate_test.go b/internal/store/migrate_test.go
--- a/internal/store/migrate_test.go
+++ b/internal/store/migrate_test.go
@@ -129,7 +129,7 @@ func checkMigrated(t *testing.T, s *Store) {
 		t.Fatalf("task 5: %+v, %v", other, err)
 	}
 	job, err := s.NextOrchestrateJob()
-	if err != nil || job == nil || job.ID != 7 || job.App != "claudio" || job.DocumentPath != "docs/plan.md" {
+	if err != nil || job == nil || job.ID != 7 || job.App != "claudio" || job.DocumentPath != "docs/plan.md" || job.Status != model.OrchestrateQueued {
 		t.Fatalf("job: %+v, %v", job, err)
 	}
 }
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: build failure, `undefined: placeTasksSummary` and `s.GetOrchestrateJob undefined`.

- [ ] **Step 3: Create the queue**

Create `internal/store/orchestrate.go`:

```go
package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"claudio/internal/model"
)

// placeTasksSummary is the summary of a job that CreateTask queues. Such a job exists only to
// place draft tasks, so ClaimOrchestrateJob drops it once no draft of its app waits for the
// orchestrator (a pass that ran meanwhile placed them, or they were approved or deleted).
const placeTasksSummary = "Place new tasks"

// hasWork is true for an orchestrate_jobs row j that still has something to do. It takes
// placeTasksSummary as its one argument.
const hasWork = `NOT (j.document_path='' AND j.summary=? AND NOT EXISTS (
	SELECT 1 FROM tasks t WHERE t.app=j.app AND t.status='draft' AND t.orchestrator_needed=1))`

const jobColumns = `j.id, j.app, j.document_path, j.summary, j.status, j.claimed_by, j.claimed_at,
	j.lease_until, j.error, j.finished_at, j.created_at`

// addOrchestrateColumns gives orchestrate_jobs its status and lease. It runs at every Open and
// changes nothing the second time.
func (s *Store) addOrchestrateColumns() error {
	cols, err := s.columns("orchestrate_jobs")
	if err != nil {
		return err
	}
	for _, c := range []struct{ name, def string }{
		{"status", "TEXT NOT NULL DEFAULT 'queued'"},
		{"claimed_by", "TEXT NOT NULL DEFAULT ''"},
		{"claimed_at", "INTEGER"},
		{"lease_until", "INTEGER"},
		{"error", "TEXT NOT NULL DEFAULT ''"},
		{"finished_at", "INTEGER"},
	} {
		if cols[c.name] {
			continue
		}
		if _, err := s.db.Exec(`ALTER TABLE orchestrate_jobs ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
			return fmt.Errorf("add orchestrate_jobs.%s: %w", c.name, err)
		}
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS orchestrate_jobs_status ON orchestrate_jobs(status, app)`); err != nil {
		return fmt.Errorf("index orchestrate_jobs.status: %w", err)
	}
	// A draft waiting for the orchestrator used to need no job: NextOrchestrateJob made one up.
	// Give each such app a real one, so drafts from before this change still get placed.
	_, err = s.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at)
		SELECT DISTINCT t.app, ?, 'queued', ? FROM tasks t
		WHERE t.status='draft' AND t.orchestrator_needed=1
		AND NOT EXISTS (SELECT 1 FROM orchestrate_jobs j WHERE j.app=t.app AND j.status IN ('queued','running'))`,
		placeTasksSummary, s.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("queue jobs for waiting drafts: %w", err)
	}
	return nil
}

// QueueOrchestrate queues an orchestrator pass for app. A request with a document or a
// summary (an approved spec, a plan) gets a job of its own. An empty one joins the app's
// queued job when there is one, since every pass sees the app's whole graph.
func (s *Store) QueueOrchestrate(app string, req model.OrchestrateRequest) (model.OrchestrateJob, error) {
	app = strings.TrimSpace(app)
	if app == "" {
		return model.OrchestrateJob{}, fmt.Errorf("%w: app required", ErrInvalidTask)
	}
	req.DocumentPath = strings.TrimSpace(req.DocumentPath)
	req.Summary = strings.TrimSpace(req.Summary)
	if req.DocumentPath == "" && req.Summary == "" {
		jobs, err := s.queryJobs(`WHERE j.app=? AND j.status='queued' ORDER BY j.id ASC LIMIT 1`, app)
		if err != nil {
			return model.OrchestrateJob{}, err
		}
		if len(jobs) > 0 {
			return jobs[0], nil
		}
	}
	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, document_path, summary, status, created_at) VALUES(?,?,?,'queued',?)`,
		app, req.DocumentPath, req.Summary, s.Now().UnixMilli())
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetOrchestrateJob(id)
}

// queueForApp makes sure app has a queued job, so that a task just added gets placed. The
// task joins any queued job of its app; a new job is added only when there is none. A job
// that is already running does not count: its pass read the graph before the task existed.
func (s *Store) queueForApp(app string) error {
	_, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at)
		SELECT ?, ?, 'queued', ? WHERE NOT EXISTS (SELECT 1 FROM orchestrate_jobs WHERE app=? AND status='queued')`,
		app, placeTasksSummary, s.Now().UnixMilli(), app)
	return err
}

// NextOrchestrateJob returns the queued job that ClaimOrchestrateJob would hand out next, or
// nil. It changes nothing.
func (s *Store) NextOrchestrateJob() (*model.OrchestrateJob, error) {
	jobs, err := s.queryJobs(`WHERE j.status='queued' AND `+hasWork+` ORDER BY j.id ASC LIMIT 1`, placeTasksSummary)
	if err != nil || len(jobs) == 0 {
		return nil, err
	}
	return &jobs[0], nil
}

// FinishOrchestrateJob ends a job: done when errText is empty, failed with errText otherwise.
// A job that already ended is returned unchanged.
func (s *Store) FinishOrchestrateJob(id int64, errText string) (model.OrchestrateJob, error) {
	status := model.OrchestrateDone
	if errText != "" {
		status = model.OrchestrateFailed
	}
	if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET status=?, error=?, finished_at=?, lease_until=NULL
		WHERE id=? AND status IN ('queued','running')`, status, errText, s.Now().UnixMilli(), id); err != nil {
		return model.OrchestrateJob{}, err
	}
	return s.GetOrchestrateJob(id)
}

// GetOrchestrateJob returns one job, or ErrNotFound.
func (s *Store) GetOrchestrateJob(id int64) (model.OrchestrateJob, error) {
	jobs, err := s.queryJobs(`WHERE j.id=?`, id)
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	if len(jobs) == 0 {
		return model.OrchestrateJob{}, ErrNotFound
	}
	return jobs[0], nil
}

// ListOrchestrateJobs returns the queue oldest first: every job that is queued, running or
// failed, and the ones done in the last 24 hours.
func (s *Store) ListOrchestrateJobs() ([]model.OrchestrateJob, error) {
	now := s.Now()
	jobs, err := s.queryJobs(`WHERE j.status != 'done' OR j.finished_at >= ? ORDER BY j.id ASC`,
		now.Add(-24*time.Hour).UnixMilli())
	if jobs == nil && err == nil {
		jobs = []model.OrchestrateJob{}
	}
	return jobs, err
}

func (s *Store) queryJobs(where string, args ...any) ([]model.OrchestrateJob, error) {
	rows, err := s.db.Query(`SELECT `+jobColumns+` FROM orchestrate_jobs j `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.OrchestrateJob
	for rows.Next() {
		var j model.OrchestrateJob
		var claimed, lease, finished sql.NullInt64
		var created int64
		if err := rows.Scan(&j.ID, &j.App, &j.DocumentPath, &j.Summary, &j.Status, &j.ClaimedBy, &claimed,
			&lease, &j.Error, &finished, &created); err != nil {
			return nil, err
		}
		j.ClaimedAt, j.LeaseUntil, j.FinishedAt = millis(claimed), millis(lease), millis(finished)
		j.CreatedAt = time.UnixMilli(created)
		out = append(out, j)
	}
	return out, rows.Err()
}

func millis(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64)
	return &t
}
```

- [ ] **Step 4: Wire it into `tasks.go`**

Call `addOrchestrateColumns` at the end of `migrateTasks`. With plan 3 merged, the function ends in `return s.addTaskColumns()`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ func (s *Store) migrateTasks() error {
 			return fmt.Errorf("add questions.task_id: %w", err)
 		}
 	}
-	return s.addTaskColumns()
+	if err := s.addTaskColumns(); err != nil {
+		return err
+	}
+	return s.addOrchestrateColumns()
 }
```

(Without plan 3 the last line is `return nil`. Replace it with `return s.addOrchestrateColumns()`.)

Then queue in `CreateTask`, delete the old `QueueOrchestrate` and `NextOrchestrateJob` (they now live in `orchestrate.go`), and change the two lines in `ApplySuggestions`. Leave everything else in `ApplySuggestions` alone:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -147,6 +147,9 @@ func (s *Store) CreateTask(req model.CreateTaskRequest) (model.Task, error) {
 		return model.Task{}, err
 	}
 	id, _ := res.LastInsertId()
+	if err := s.queueForApp(req.App); err != nil {
+		return model.Task{}, fmt.Errorf("queue orchestrator for task %d: %w", id, err)
+	}
 	return s.GetTask(id)
 }
 
@@ -491,49 +494,6 @@ func (s *Store) MarkMerged(id int64, req model.MergedRequest) (model.Task, error
 	return s.GetTask(id)
 }
 
-// QueueOrchestrate enqueues an explicit orchestrator run (e.g. from writing-plans or brainstorming).
-func (s *Store) QueueOrchestrate(app string, req model.OrchestrateRequest) (model.OrchestrateJob, error) {
-	app = strings.TrimSpace(app)
-	if app == "" {
-		return model.OrchestrateJob{}, fmt.Errorf("%w: app required", ErrInvalidTask)
-	}
-	now := s.Now().UnixMilli()
-	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, document_path, summary, created_at) VALUES(?,?,?,?)`,
-		app, req.DocumentPath, req.Summary, now)
-	if err != nil {
-		return model.OrchestrateJob{}, err
-	}
-	id, _ := res.LastInsertId()
-	return model.OrchestrateJob{
-		ID: id, App: app, DocumentPath: req.DocumentPath, Summary: req.Summary, CreatedAt: time.UnixMilli(now),
-	}, nil
-}
-
-// NextOrchestrateJob returns the oldest queued orchestrate_job, or synthesizes one for any app
-// with draft tasks that have orchestrator_needed=1.
-func (s *Store) NextOrchestrateJob() (*model.OrchestrateJob, error) {
-	var job model.OrchestrateJob
-	var created int64
-	err := s.db.QueryRow(`SELECT id, app, document_path, summary, created_at FROM orchestrate_jobs ORDER BY id ASC LIMIT 1`).
-		Scan(&job.ID, &job.App, &job.DocumentPath, &job.Summary, &created)
-	if err == nil {
-		job.CreatedAt = time.UnixMilli(created)
-		return &job, nil
-	}
-	if !errors.Is(err, sql.ErrNoRows) {
-		return nil, err
-	}
-	var app string
-	err = s.db.QueryRow(`SELECT app FROM tasks WHERE status='draft' AND orchestrator_needed=1 ORDER BY id ASC LIMIT 1`).Scan(&app)
-	if errors.Is(err, sql.ErrNoRows) {
-		return nil, nil
-	}
-	if err != nil {
-		return nil, err
-	}
-	return &model.OrchestrateJob{App: app, CreatedAt: s.Now()}, nil
-}
-
 // ApplySuggestions atomically saves newly decomposed draft tasks, optional title updates,
 // and non-cyclic orchestrator edges, then clears the orchestrator job/flag.
 func (s *Store) ApplySuggestions(app string, req model.SuggestionsRequest) ([]model.Task, []model.Dependency, error) {
@@ -541,7 +501,7 @@ func (s *Store) ApplySuggestions(app string, req model.SuggestionsRequest) ([]mo
 		_, _ = s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error=? WHERE app=? AND status='draft' AND orchestrator_needed=1`,
 			req.Error, app)
 		if req.JobID > 0 {
-			_, _ = s.db.Exec(`DELETE FROM orchestrate_jobs WHERE id=?`, req.JobID)
+			_, _ = s.FinishOrchestrateJob(req.JobID, req.Error)
 		}
 		return nil, nil, nil
 	}
@@ -593,7 +553,7 @@ func (s *Store) ApplySuggestions(app string, req model.SuggestionsRequest) ([]mo
 	}
 	_, _ = s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error='' WHERE app=? AND status='draft' AND orchestrator_needed=1`, app)
 	if req.JobID > 0 {
-		_, _ = s.db.Exec(`DELETE FROM orchestrate_jobs WHERE id=?`, req.JobID)
+		_, _ = s.FinishOrchestrateJob(req.JobID, "")
 	}
 	return createdTasks, createdEdges, nil
 }
```

`tasks.go` still uses `errors`, `database/sql` and `time` elsewhere, so its imports don't change.

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal; go vet ./... && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then every package `ok`. `/api/runner/next` still hands out `NextOrchestrateJob` without claiming it at this point. That works because the job ends when its suggestions are posted.

- [ ] **Step 6: Commit**

```bash
git add internal/store
git commit -m "Queue a real orchestrate job when a task is added

Jobs get a status and end as done or failed instead of being deleted. A
new task joins its app's queued job, and drafts that relied on the made-up
job get a real one when the server opens its database.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: Claims, leases and retries

**Files:**
- Modify: `internal/store/orchestrate.go`, `internal/store/orchestrate_test.go`

- [ ] **Step 1: Write the failing tests**

In `internal/store/orchestrate_test.go`, add `"sync"` and `"time"` to the imports, then append:

```go
func TestTaskAddedDuringAPassQueuesAnotherJob(t *testing.T) {
	s, _ := newStore(t)
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	claimed, err := s.ClaimOrchestrateJob("pc", time.Minute)
	if err != nil || claimed == nil {
		t.Fatalf("claim: %+v, %v", claimed, err)
	}
	// A running job does not take new tasks: its pass read the graph before they existed.
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "later"}); err != nil {
		t.Fatal(err)
	}
	next, _ := s.NextOrchestrateJob()
	if next == nil || next.ID == claimed.ID || next.App != "claudio" {
		t.Fatalf("want a second claudio job, got %+v", next)
	}
}

func TestClaimRunsOneJobAtATimeOldestFirst(t *testing.T) {
	s, now := newStore(t)
	a, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "a"})
	b, _ := s.QueueOrchestrate("mema", model.OrchestrateRequest{Summary: "b"})

	got, err := s.ClaimOrchestrateJob("pc", 10*time.Minute)
	if err != nil || got == nil || got.ID != a.ID || got.Status != model.OrchestrateRunning || got.ClaimedBy != "pc" {
		t.Fatalf("first claim: %+v, %v", got, err)
	}
	if got.ClaimedAt == nil || !got.ClaimedAt.Equal(*now) || got.LeaseUntil == nil || !got.LeaseUntil.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("claim times: %+v", got)
	}
	if again, err := s.ClaimOrchestrateJob("mac", 10*time.Minute); err != nil || again != nil {
		t.Fatalf("a second job must wait while one runs, got %+v, %v", again, err)
	}
	done, err := s.FinishOrchestrateJob(a.ID, "")
	if err != nil || done.Status != model.OrchestrateDone || done.FinishedAt == nil || done.LeaseUntil != nil {
		t.Fatalf("finish: %+v, %v", done, err)
	}
	if next, err := s.ClaimOrchestrateJob("mac", 10*time.Minute); err != nil || next == nil || next.ID != b.ID {
		t.Fatalf("after finishing, want job %d, got %+v, %v", b.ID, next, err)
	}
	if _, err := s.FinishOrchestrateJob(999, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestClaimIsAtomicAcrossRunners(t *testing.T) {
	s, _ := newStore(t)
	for _, app := range []string{"a", "b", "c"} {
		s.QueueOrchestrate(app, model.OrchestrateRequest{Summary: "go"})
	}
	var wg sync.WaitGroup
	got := make(chan int64, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job, err := s.ClaimOrchestrateJob("runner", time.Minute)
			if err != nil {
				t.Error(err)
				return
			}
			if job != nil {
				got <- job.ID
			}
		}()
	}
	wg.Wait()
	close(got)
	var ids []int64
	for id := range got {
		ids = append(ids, id)
	}
	if len(ids) != 1 {
		t.Fatalf("want exactly one claim among 20 runners, got %v", ids)
	}
}

func TestExpiredLeaseGoesBackToTheQueue(t *testing.T) {
	s, now := newStore(t)
	job, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "go"})
	if _, err := s.ClaimOrchestrateJob("dead", time.Minute); err != nil {
		t.Fatal(err)
	}
	load, _ := s.AgentLoad(4)
	if !load.Orchestrating {
		t.Fatalf("a live lease counts: %+v", load)
	}

	*now = now.Add(time.Minute) // the lease ends now
	load, _ = s.AgentLoad(4)
	if load.Orchestrating {
		t.Fatalf("an expired lease does not count: %+v", load)
	}
	jobs, _ := s.ListOrchestrateJobs()
	if len(jobs) != 1 || jobs[0].Status != model.OrchestrateQueued || jobs[0].ClaimedBy != "" || jobs[0].LeaseUntil != nil {
		t.Fatalf("want the job queued again, got %+v", jobs)
	}
	again, err := s.ClaimOrchestrateJob("alive", time.Minute)
	if err != nil || again == nil || again.ID != job.ID || again.ClaimedBy != "alive" {
		t.Fatalf("reclaim: %+v, %v", again, err)
	}

	// The first runner was only slow: its late result still ends the job.
	late, err := s.FinishOrchestrateJob(job.ID, "")
	if err != nil || late.Status != model.OrchestrateDone {
		t.Fatalf("late finish: %+v, %v", late, err)
	}
	if again, _ := s.FinishOrchestrateJob(job.ID, "boom"); again.Status != model.OrchestrateDone || again.Error != "" {
		t.Fatalf("a finished job must not change: %+v", again)
	}
}

func TestClaimDropsJobsWithNothingToPlace(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}) // approved without the orchestrator
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("nothing left to place, got %+v", next)
	}
	if job, err := s.ClaimOrchestrateJob("pc", time.Minute); err != nil || job != nil {
		t.Fatalf("want no job, got %+v, %v", job, err)
	}
	if jobs, _ := s.ListOrchestrateJobs(); len(jobs) != 0 {
		t.Fatalf("the empty job should be gone, got %+v", jobs)
	}
}

func TestFinishedPassLeavesNothingQueued(t *testing.T) {
	s, _ := newStore(t)
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	job, _ := s.ClaimOrchestrateJob("pc", time.Minute)
	// ApplySuggestions creates the suggested task while the job runs, which queues a job for
	// it. The pass placed that task, so the job has nothing to do.
	if _, _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID:    job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
	}); err != nil {
		t.Fatal(err)
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("want nothing to claim, got %+v", next)
	}
	if again, _ := s.ClaimOrchestrateJob("pc", time.Minute); again != nil {
		t.Fatalf("want nothing to claim, got %+v", again)
	}
}

func TestFailedJobRetry(t *testing.T) {
	s, _ := newStore(t)
	draft, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	job, _ := s.ClaimOrchestrateJob("pc", time.Minute)
	if _, _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Error: "clauto failed"}); err != nil {
		t.Fatal(err)
	}
	failed, _ := s.GetOrchestrateJob(job.ID)
	if failed.Status != model.OrchestrateFailed || failed.Error != "clauto failed" || failed.FinishedAt == nil {
		t.Fatalf("want failed, got %+v", failed)
	}

	retried, err := s.RetryOrchestrateJob(job.ID)
	if err != nil || retried.Status != model.OrchestrateQueued || retried.Error != "" || retried.FinishedAt != nil || retried.ClaimedBy != "" {
		t.Fatalf("retry: %+v, %v", retried, err)
	}
	if d, _ := s.GetTask(draft.ID); !d.OrchestratorNeeded || d.OrchestratorError != "" {
		t.Fatalf("the draft should wait for the orchestrator again: %+v", d)
	}
	if next, _ := s.NextOrchestrateJob(); next == nil || next.ID != job.ID {
		t.Fatalf("the retried job should be next, got %+v", next)
	}
	if _, err := s.RetryOrchestrateJob(job.ID); !errors.Is(err, ErrJobNotFailed) {
		t.Fatalf("want ErrJobNotFailed for a queued job, got %v", err)
	}
	if _, err := s.RetryOrchestrateJob(999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestAgentLoadCountsRunningTasks(t *testing.T) {
	s, _ := newStore(t)
	queued := model.TaskStatusQueued
	for i, status := range []string{"running", "running", "completing", "queued"} {
		task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
		s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
		switch status {
		case "running":
			s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"})
		case "completing":
			s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"})
			s.CompleteTask(task.ID, "done")
		}
		if i == 0 { // waiting for an answer is still running
			s.Ask(model.AskRequest{
				Session: model.Session{ID: "s1", Machine: "pc", Cwd: "/c/claudio"}, TaskID: &task.ID,
				Questions: []model.QuestionInput{{Question: "Q?", Header: "Q", Options: []model.Option{{Label: "A"}, {Label: "B"}}}},
			})
		}
	}
	load, err := s.AgentLoad(3)
	if err != nil || load != (model.AgentLoad{Running: 2, Max: 3}) {
		t.Fatalf("load: %+v, %v", load, err)
	}
}
```

`TestClaimIsAtomicAcrossRunners` is the concurrent-claim test, `TestExpiredLeaseGoesBackToTheQueue` the lease-expiry test.

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: build failure, `s.ClaimOrchestrateJob undefined`, `s.AgentLoad undefined`, `undefined: ErrJobNotFailed`.

- [ ] **Step 3: Implement**

```diff
diff --git a/internal/store/orchestrate.go b/internal/store/orchestrate.go
--- a/internal/store/orchestrate.go
+++ b/internal/store/orchestrate.go
@@ -2,6 +2,7 @@ package store
 
 import (
 	"database/sql"
+	"errors"
 	"fmt"
 	"strings"
 	"time"
@@ -9,6 +10,9 @@ import (
 	"claudio/internal/model"
 )
 
+// ErrJobNotFailed is returned by RetryOrchestrateJob for a job that has not failed.
+var ErrJobNotFailed = errors.New("orchestrate job has not failed")
+
 // placeTasksSummary is the summary of a job that CreateTask queues. Such a job exists only to
 // place draft tasks, so ClaimOrchestrateJob drops it once no draft of its app waits for the
 // orchestrator (a pass that ran meanwhile placed them, or they were approved or deleted).
@@ -108,6 +112,59 @@ func (s *Store) NextOrchestrateJob() (*model.OrchestrateJob, error) {
 	return &jobs[0], nil
 }
 
+// ClaimOrchestrateJob hands the oldest queued job to runner, with a lease of the given length.
+// It returns nil when a job is already running with a live lease (one pass at a time, across
+// every app) or when nothing is queued. A running job whose lease has run out goes back to
+// queued first, so a runner that died mid-pass does not block the queue.
+func (s *Store) ClaimOrchestrateJob(runner string, lease time.Duration) (*model.OrchestrateJob, error) {
+	now := s.Now().UnixMilli()
+	tx, err := s.db.Begin()
+	if err != nil {
+		return nil, err
+	}
+	defer tx.Rollback()
+	if err := expireLeases(tx, now); err != nil {
+		return nil, err
+	}
+	var busy bool
+	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM orchestrate_jobs WHERE status='running')`).Scan(&busy); err != nil {
+		return nil, err
+	}
+	if busy {
+		return nil, nil
+	}
+	if _, err := tx.Exec(`DELETE FROM orchestrate_jobs WHERE id IN (
+		SELECT j.id FROM orchestrate_jobs j WHERE j.status='queued' AND NOT `+hasWork+`)`, placeTasksSummary); err != nil {
+		return nil, err
+	}
+	var id int64
+	err = tx.QueryRow(`SELECT id FROM orchestrate_jobs WHERE status='queued' ORDER BY id ASC LIMIT 1`).Scan(&id)
+	if errors.Is(err, sql.ErrNoRows) {
+		return nil, tx.Commit() // keep the deletes
+	}
+	if err != nil {
+		return nil, err
+	}
+	if _, err := tx.Exec(`UPDATE orchestrate_jobs SET status='running', claimed_by=?, claimed_at=?, lease_until=? WHERE id=?`,
+		runner, now, now+lease.Milliseconds(), id); err != nil {
+		return nil, err
+	}
+	if err := tx.Commit(); err != nil {
+		return nil, err
+	}
+	job, err := s.GetOrchestrateJob(id)
+	return &job, err
+}
+
+// expireLeases puts every running job whose lease has run out back in the queue.
+func expireLeases(ex interface {
+	Exec(string, ...any) (sql.Result, error)
+}, now int64) error {
+	_, err := ex.Exec(`UPDATE orchestrate_jobs SET status='queued', claimed_by='', claimed_at=NULL, lease_until=NULL
+		WHERE status='running' AND lease_until <= ?`, now)
+	return err
+}
+
 // FinishOrchestrateJob ends a job: done when errText is empty, failed with errText otherwise.
 // A job that already ended is returned unchanged.
 func (s *Store) FinishOrchestrateJob(id int64, errText string) (model.OrchestrateJob, error) {
@@ -122,6 +179,35 @@ func (s *Store) FinishOrchestrateJob(id int64, errText string) (model.Orchestrat
 	return s.GetOrchestrateJob(id)
 }
 
+// RetryOrchestrateJob puts a failed job back in the queue. The failure had marked its app's
+// drafts as done with the orchestrator, with the error; they wait for it again.
+func (s *Store) RetryOrchestrateJob(id int64) (model.OrchestrateJob, error) {
+	job, err := s.GetOrchestrateJob(id)
+	if err != nil {
+		return model.OrchestrateJob{}, err
+	}
+	if job.Status != model.OrchestrateFailed {
+		return job, ErrJobNotFailed
+	}
+	tx, err := s.db.Begin()
+	if err != nil {
+		return model.OrchestrateJob{}, err
+	}
+	defer tx.Rollback()
+	if _, err := tx.Exec(`UPDATE orchestrate_jobs SET status='queued', claimed_by='', claimed_at=NULL, lease_until=NULL,
+		error='', finished_at=NULL WHERE id=?`, id); err != nil {
+		return model.OrchestrateJob{}, err
+	}
+	if _, err := tx.Exec(`UPDATE tasks SET orchestrator_needed=1, orchestrator_error=''
+		WHERE app=? AND status='draft' AND orchestrator_error != ''`, job.App); err != nil {
+		return model.OrchestrateJob{}, err
+	}
+	if err := tx.Commit(); err != nil {
+		return model.OrchestrateJob{}, err
+	}
+	return s.GetOrchestrateJob(id)
+}
+
 // GetOrchestrateJob returns one job, or ErrNotFound.
 func (s *Store) GetOrchestrateJob(id int64) (model.OrchestrateJob, error) {
 	jobs, err := s.queryJobs(`WHERE j.id=?`, id)
@@ -135,9 +221,13 @@ func (s *Store) GetOrchestrateJob(id int64) (model.OrchestrateJob, error) {
 }
 
 // ListOrchestrateJobs returns the queue oldest first: every job that is queued, running or
-// failed, and the ones done in the last 24 hours.
+// failed, and the ones done in the last 24 hours. Expired leases are put back in the queue
+// first, so the list shows what a runner would see.
 func (s *Store) ListOrchestrateJobs() ([]model.OrchestrateJob, error) {
 	now := s.Now()
+	if err := expireLeases(s.db, now.UnixMilli()); err != nil {
+		return nil, err
+	}
 	jobs, err := s.queryJobs(`WHERE j.status != 'done' OR j.finished_at >= ? ORDER BY j.id ASC`,
 		now.Add(-24*time.Hour).UnixMilli())
 	if jobs == nil && err == nil {
@@ -146,6 +236,17 @@ func (s *Store) ListOrchestrateJobs() ([]model.OrchestrateJob, error) {
 	return jobs, err
 }
 
+// AgentLoad counts what runs against max: tasks in running (a task waiting for an answer is
+// running too) and whether an orchestrate job is claimed with a live lease.
+func (s *Store) AgentLoad(max int) (model.AgentLoad, error) {
+	load := model.AgentLoad{Max: max}
+	err := s.db.QueryRow(`SELECT
+		(SELECT COUNT(*) FROM tasks WHERE status='running'),
+		EXISTS(SELECT 1 FROM orchestrate_jobs WHERE status='running' AND lease_until > ?)`,
+		s.Now().UnixMilli()).Scan(&load.Running, &load.Orchestrating)
+	return load, err
+}
+
 func (s *Store) queryJobs(where string, args ...any) ([]model.OrchestrateJob, error) {
 	rows, err := s.db.Query(`SELECT `+jobColumns+` FROM orchestrate_jobs j `+where, args...)
 	if err != nil {
```

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal; go vet ./... && go test -race -count=3 ./internal/store/ && go test ./...`
Expected: nothing from `gofmt`, then `ok` everywhere, with no `DATA RACE`.

- [ ] **Step 5: Commit**

```bash
git add internal/store
git commit -m "Claim orchestrate jobs with a lease, one at a time

A claim puts expired leases back in the queue, refuses while a job runs,
drops jobs with nothing left to place and takes the oldest. Failed jobs can
be retried, and AgentLoad counts what runs against the cap.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: The cap in `/api/runner/next`

**Files:**
- Modify: `internal/api/api.go`, `internal/api/runner.go`
- Create: `internal/api/runner_cap_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/api/runner_cap_test.go`. `TestAgentLoadCapMath` is the cap math test:

```go
package api

import (
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

func TestAgentLoadCapMath(t *testing.T) {
	for _, tc := range []struct {
		load             model.AgentLoad
		used             int
		orchestrate, run bool
	}{
		{model.AgentLoad{Running: 0, Max: 4}, 0, true, true},
		{model.AgentLoad{Running: 3, Max: 4}, 3, true, true},
		{model.AgentLoad{Running: 3, Orchestrating: true, Max: 4}, 4, false, false},
		{model.AgentLoad{Running: 2, Orchestrating: true, Max: 4}, 3, false, true},
		{model.AgentLoad{Running: 4, Max: 4}, 4, false, false},
		{model.AgentLoad{Running: 6, Max: 4}, 6, false, false}, // the cap was lowered under running tasks
		{model.AgentLoad{Running: 0, Max: 1}, 0, true, true},
		{model.AgentLoad{Running: 0, Orchestrating: true, Max: 1}, 1, false, false},
	} {
		if got := tc.load.Used(); got != tc.used {
			t.Errorf("%+v: Used() = %d, want %d", tc.load, got, tc.used)
		}
		if got := tc.load.CanOrchestrate(); got != tc.orchestrate {
			t.Errorf("%+v: CanOrchestrate() = %v, want %v", tc.load, got, tc.orchestrate)
		}
		if got := tc.load.CanRun(); got != tc.run {
			t.Errorf("%+v: CanRun() = %v, want %v", tc.load, got, tc.run)
		}
	}
}

// newCappedServer is newServer with a cap of max agents, and its store and hub.
func newCappedServer(t *testing.T, max int) (*httptest.Server, *store.Store, *hub.Hub) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := hub.New()
	srv := httptest.NewServer((&Server{Store: st, Hub: h, MaxWait: 5 * time.Second, MaxAgents: max}).Handler())
	t.Cleanup(srv.Close)
	return srv, st, h
}

// readyTask creates a task in app that is queued and needs no orchestrator.
func readyTask(t *testing.T, st *store.Store, app string) model.Task {
	t.Helper()
	task, err := st.CreateTask(model.CreateTaskRequest{App: app, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	if task, err = st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	return task
}

func nextWork(t *testing.T, srv *httptest.Server, query string) model.RunnerWork {
	t.Helper()
	var w model.RunnerWork
	getJSON(t, srv.URL+"/api/runner/next?timeout=1&"+query, &w)
	return w
}

func TestRunnerNextCountsTheOrchestratorAgainstTheCap(t *testing.T) {
	srv, st, _ := newCappedServer(t, 2)
	t1 := readyTask(t, st, "claudio")
	t2 := readyTask(t, st, "claudio")

	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" || w.Task.ID != t1.ID {
		t.Fatalf("want run %d, got %+v", t1.ID, w)
	}
	st.ClaimTask(t1.ID, model.ClaimRequest{RunnerMachine: "pc"}) // 1 of 2

	job, err := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "spec approved"})
	if err != nil {
		t.Fatal(err)
	}
	// Orchestrate comes before run, and takes the last slot.
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "orchestrate" || w.OrchestrateJob.ID != job.ID || w.OrchestrateJob.ClaimedBy != "pc" {
		t.Fatalf("want orchestrate %d claimed by pc, got %+v", job.ID, w)
	}
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("1 task + the orchestrator fill a cap of 2, got %+v", w)
	}

	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID}).Body.Close()
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" || w.Task.ID != t2.ID {
		t.Fatalf("the finished pass frees its slot: want run %d, got %+v", t2.ID, w)
	}
	st.ClaimTask(t2.ID, model.ClaimRequest{RunnerMachine: "pc"}) // 2 of 2

	next, _ := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "another"})
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("a full cap holds back the orchestrator too, got %+v", w)
	}
	st.CompleteTask(t1.ID, "done")
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "merge" {
		t.Fatalf("merges are never capped, got %+v", w)
	}
	st.MarkMerged(t1.ID, model.MergedRequest{OK: true})
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "orchestrate" || w.OrchestrateJob.ID != next.ID {
		t.Fatalf("want orchestrate %d once a slot frees, got %+v", next.ID, w)
	}
}

func TestRunnerNextHandsOutOneOrchestratorAtATime(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	a, _ := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "a"})
	b, _ := st.QueueOrchestrate("mema", model.OrchestrateRequest{Summary: "b"})

	if w := nextWork(t, srv, "runner=pc"); w.Kind != "orchestrate" || w.OrchestrateJob.ID != a.ID {
		t.Fatalf("want job %d, got %+v", a.ID, w)
	}
	if w := nextWork(t, srv, "runner=mac"); w.Kind != "none" {
		t.Fatalf("a second runner must not get job %d while %d runs, got %+v", b.ID, a.ID, w)
	}
}

func TestRunnerNextNamesARunnerWithoutAnID(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "a"})
	w := nextWork(t, srv, "")
	if w.Kind != "orchestrate" || w.OrchestrateJob.ClaimedBy != "runner at 127.0.0.1" {
		t.Fatalf("want the old runner named by its address, got %+v", w.OrchestrateJob)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api/`
Expected: build failure, `unknown field MaxAgents in struct literal of type Server`.

- [ ] **Step 3: Add the server fields**

```diff
diff --git a/internal/api/api.go b/internal/api/api.go
--- a/internal/api/api.go
+++ b/internal/api/api.go
@@ -32,6 +32,10 @@ type Server struct {
 	Notifier Notifier
 	// MaxWait caps one long-poll on /api/wait.
 	MaxWait time.Duration
+	// MaxAgents caps running agents: task sessions plus the orchestrator. 0 means DefaultMaxAgents.
+	MaxAgents int
+	// OrchestrateLease is how long a claimed orchestrate job stays claimed. 0 means DefaultOrchestrateLease.
+	OrchestrateLease time.Duration
 }
 
 // Handler returns the routes.
```

- [ ] **Step 4: Rewrite `internal/api/runner.go`**

Replace the whole file:

```go
package api

import (
	"cmp"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
)

// DefaultMaxAgents is the cap on running agents when Server.MaxAgents is not set.
const DefaultMaxAgents = 4

// DefaultOrchestrateLease is how long a runner holds a claimed orchestrate job when
// Server.OrchestrateLease is not set. It must outlast one orchestrator pass: the runner gives
// a pass 15 minutes before it reports it failed.
const DefaultOrchestrateLease = 20 * time.Minute

func (s *Server) maxAgents() int {
	if s.MaxAgents > 0 {
		return s.MaxAgents
	}
	return DefaultMaxAgents
}

func (s *Server) orchestrateLease() time.Duration {
	if s.OrchestrateLease > 0 {
		return s.OrchestrateLease
	}
	return DefaultOrchestrateLease
}

// runnerNext long-polls until there is work for a runner. Priority: merge (never capped),
// then orchestrate (when no job is claimed and a slot is free), then run (while under the
// cap). ?can_run=0 still holds back run work, for runners that keep a cap of their own.
// ?runner= names the runner that claims an orchestrate job.
func (s *Server) runnerNext(w http.ResponseWriter, r *http.Request) {
	canRun := r.URL.Query().Get("can_run") != "0"
	runner := runnerName(r)
	timeout := s.MaxWait
	if secs, err := strconv.Atoi(r.URL.Query().Get("timeout")); err == nil && secs > 0 && time.Duration(secs)*time.Second < timeout {
		timeout = time.Duration(secs) * time.Second
	}
	deadline := time.After(timeout)
	for {
		changed := s.Hub.Changed()
		if t, err := s.Store.NextCompletingTask(); err != nil {
			writeErr(w, 500, err.Error())
			return
		} else if t != nil {
			writeJSON(w, 200, model.RunnerWork{Kind: "merge", Task: t})
			return
		}
		load, err := s.Store.AgentLoad(s.maxAgents())
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if load.CanOrchestrate() {
			if job, err := s.Store.ClaimOrchestrateJob(runner, s.orchestrateLease()); err != nil {
				writeErr(w, 500, err.Error())
				return
			} else if job != nil {
				s.Hub.Publish(model.Event{Type: "orchestrate.updated", OrchestrateJob: job})
				writeJSON(w, 200, model.RunnerWork{Kind: "orchestrate", OrchestrateJob: job})
				return
			}
		}
		if canRun && load.CanRun() {
			if t, err := s.Store.NextReadyTask(); err != nil {
				writeErr(w, 500, err.Error())
				return
			} else if t != nil {
				upTasks, upQs, err := s.Store.UpstreamForTask(t.ID)
				if err != nil {
					writeErr(w, 500, err.Error())
					return
				}
				writeJSON(w, 200, model.RunnerWork{Kind: "run", Task: t, UpstreamTasks: upTasks, UpstreamQs: upQs})
				return
			}
		}
		select {
		case <-changed:
		case <-deadline:
			writeJSON(w, 200, model.RunnerWork{Kind: "none"})
			return
		case <-r.Context().Done():
			return
		}
	}
}

// runnerName is ?runner=, or for a runner from before the server cap, which sends none, its
// address.
func runnerName(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return cmp.Or(strings.TrimSpace(r.URL.Query().Get("runner")), "runner at "+host)
}
```

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal; go vet ./... && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then every package `ok`. The existing `TestRunnerNextRespectsCanRunZeroAndMergePriority` and `TestRunnerNextPrioritizesOrchestrateOverRun` still pass unchanged. So does the legacy test in `apps_test.go`, which polls with no `runner`.

- [ ] **Step 6: Commit**

```bash
git add internal/api
git commit -m "Enforce the agent cap on the server, counting the orchestrator as one

runner/next counts running tasks plus a claimed orchestrate job against
MaxAgents, hands out a job only when none is claimed and a slot is free,
and claims it for ?runner= (or the caller's address for an old runner).

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 5: List and retry routes, and events

**Files:**
- Create: `internal/api/orchestrate.go`, `internal/api/orchestrate_test.go`
- Modify: `internal/api/api.go`, `internal/api/tasks.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/api/orchestrate_test.go`:

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"claudio/internal/model"
)

func TestListOrchestrateJobs(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	var q model.OrchestrateQueue
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	if q.Jobs == nil || len(q.Jobs) != 0 || q.Load != (model.AgentLoad{Max: 4}) {
		t.Fatalf("empty queue: %+v", q)
	}

	st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "a"})
	st.QueueOrchestrate("mema", model.OrchestrateRequest{Summary: "b"})
	nextWork(t, srv, "runner=pc")
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	if len(q.Jobs) != 2 || q.Jobs[0].Status != model.OrchestrateRunning || q.Jobs[0].ClaimedBy != "pc" || q.Jobs[1].Status != model.OrchestrateQueued {
		t.Fatalf("queue: %+v", q.Jobs)
	}
	if q.Load != (model.AgentLoad{Running: 0, Orchestrating: true, Max: 4}) {
		t.Fatalf("load: %+v", q.Load)
	}
}

func TestRetryOrchestrateJob(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	events, cancel := h.Subscribe()
	defer cancel()

	st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	w := nextWork(t, srv, "runner=pc")
	if w.Kind != "orchestrate" {
		t.Fatalf("want orchestrate, got %+v", w)
	}
	id := w.OrchestrateJob.ID
	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: id, Error: "clauto failed"}).Body.Close()

	var q model.OrchestrateQueue
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	if len(q.Jobs) != 1 || q.Jobs[0].Status != model.OrchestrateFailed || q.Jobs[0].Error != "clauto failed" {
		t.Fatalf("want the job failed, got %+v", q.Jobs)
	}

	retry := func(path string) (int, model.OrchestrateJob) {
		resp := post(t, srv.URL+path, nil)
		defer resp.Body.Close()
		var job model.OrchestrateJob
		json.NewDecoder(resp.Body).Decode(&job)
		return resp.StatusCode, job
	}
	if code, job := retry(fmt.Sprintf("/api/orchestrate/jobs/%d/retry", id)); code != 200 || job.Status != model.OrchestrateQueued {
		t.Fatalf("retry: %d %+v", code, job)
	}
	if code, job := retry(fmt.Sprintf("/api/orchestrate/jobs/%d/retry", id)); code != http.StatusConflict || job.ID != id {
		t.Fatalf("retrying a queued job: want 409 with the job, got %d %+v", code, job)
	}
	if code, _ := retry("/api/orchestrate/jobs/999/retry"); code != 404 {
		t.Fatalf("unknown job: want 404, got %d", code)
	}
	if code, _ := retry("/api/orchestrate/jobs/x/retry"); code != 400 {
		t.Fatalf("bad id: want 400, got %d", code)
	}

	// claimed, failed, retried: each one reached WebSocket clients.
	var statuses []string
	for len(events) > 0 {
		if e := <-events; e.OrchestrateJob != nil && e.Type == "orchestrate.updated" {
			statuses = append(statuses, e.OrchestrateJob.Status)
		}
	}
	if fmt.Sprint(statuses) != "[running failed queued]" {
		t.Fatalf("orchestrate.updated statuses: %v", statuses)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api/ -run 'Orchestrate'`
Expected: `TestListOrchestrateJobs` fails with `GET …/api/orchestrate/jobs: 404`.

- [ ] **Step 3: Add the handlers**

Create `internal/api/orchestrate.go`:

```go
package api

import (
	"errors"
	"net/http"
	"strconv"

	"claudio/internal/model"
	"claudio/internal/store"
)

// listOrchestrateJobs: GET /api/orchestrate/jobs, the orchestrator queue and the agent count.
func (s *Server) listOrchestrateJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.Store.ListOrchestrateJobs()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	load, err := s.Store.AgentLoad(s.maxAgents())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, model.OrchestrateQueue{Jobs: jobs, Load: load})
}

// retryOrchestrateJob: POST /api/orchestrate/jobs/{id}/retry queues a failed job again.
func (s *Server) retryOrchestrateJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	job, err := s.Store.RetryOrchestrateJob(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrJobNotFailed):
		writeJSON(w, 409, job)
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "orchestrate.updated", OrchestrateJob: &job})
		writeJSON(w, 200, job)
	}
}
```

Register the routes. `/api/orchestrate/…` collides with nothing, old or new:

```diff
diff --git a/internal/api/api.go b/internal/api/api.go
--- a/internal/api/api.go
+++ b/internal/api/api.go
@@ -66,6 +66,8 @@ func (s *Server) Handler() http.Handler {
 	mux.HandleFunc("POST /api/tasks/{id}/complete", s.completeTask)
 	mux.HandleFunc("POST /api/tasks/{id}/merged", s.markMerged)
 	mux.HandleFunc("GET /api/runner/next", s.runnerNext)
+	mux.HandleFunc("GET /api/orchestrate/jobs", s.listOrchestrateJobs)
+	mux.HandleFunc("POST /api/orchestrate/jobs/{id}/retry", s.retryOrchestrateJob)
 	mux.HandleFunc("GET /api/wait", s.wait)
 	mux.HandleFunc("GET /ws", s.ws)
 	return mux
```

Make the existing events carry the job:

```diff
diff --git a/internal/api/tasks.go b/internal/api/tasks.go
--- a/internal/api/tasks.go
+++ b/internal/api/tasks.go
@@ -150,7 +150,7 @@ func (s *Server) orchestrateApp(w http.ResponseWriter, r *http.Request) {
 		writeErr(w, 422, err.Error())
 		return
 	}
-	s.Hub.Publish(model.Event{Type: "orchestrate.queued"})
+	s.Hub.Publish(model.Event{Type: "orchestrate.queued", OrchestrateJob: &job})
 	writeJSON(w, 200, job)
 }
 
@@ -170,6 +170,11 @@ func (s *Server) applySuggestions(w http.ResponseWriter, r *http.Request) {
 	for i := range deps {
 		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &deps[i]})
 	}
+	if req.JobID > 0 {
+		if job, err := s.Store.GetOrchestrateJob(req.JobID); err == nil {
+			s.Hub.Publish(model.Event{Type: "orchestrate.updated", OrchestrateJob: &job})
+		}
+	}
 	writeJSON(w, 200, map[string]any{"tasks": tasks, "dependencies": deps})
 }
 
```

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal; go vet ./... && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then every package `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "List the orchestrator queue and retry failed jobs

GET /api/orchestrate/jobs returns the queue and the agent load; POST
/api/orchestrate/jobs/{id}/retry queues a failed job again. orchestrate.*
WebSocket events now carry the job.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 6: `CLAUDIO_MAX_AGENTS`

**Files:**
- Modify: `cmd/claudio-server/main.go`
- Create: `cmd/claudio-server/main_test.go`

- [ ] **Step 1: Write the failing test**

Create `cmd/claudio-server/main_test.go`:

```go
package main

import (
	"testing"

	"claudio/internal/api"
)

func TestMaxAgentsFromEnv(t *testing.T) {
	for _, tc := range []struct {
		env     string
		want    int
		wantErr bool
	}{
		{"", api.DefaultMaxAgents, false},
		{"6", 6, false},
		{" 2 ", 2, false},
		{"1", 1, false},
		{"0", api.DefaultMaxAgents, true},
		{"-3", api.DefaultMaxAgents, true},
		{"four", api.DefaultMaxAgents, true},
	} {
		got, err := maxAgentsFromEnv(func(k string) string {
			if k == "CLAUDIO_MAX_AGENTS" {
				return tc.env
			}
			return ""
		})
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("CLAUDIO_MAX_AGENTS=%q: got %d, %v; want %d, error %v", tc.env, got, err, tc.want, tc.wantErr)
		}
	}
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./cmd/claudio-server/`
Expected: build failure, `undefined: maxAgentsFromEnv`.

- [ ] **Step 3: Read the variable**

```diff
diff --git a/cmd/claudio-server/main.go b/cmd/claudio-server/main.go
--- a/cmd/claudio-server/main.go
+++ b/cmd/claudio-server/main.go
@@ -3,9 +3,12 @@ package main
 
 import (
 	"flag"
+	"fmt"
 	"log"
 	"net/http"
 	"os"
+	"strconv"
+	"strings"
 	"time"
 
 	"claudio/internal/api"
@@ -43,7 +46,26 @@ func main() {
 	} else {
 		log.Printf("apns disabled (APNS_KEY_PATH / APNS_KEY_ID / APNS_TEAM_ID not set)")
 	}
-	srv := &api.Server{Store: st, Hub: hub.New(), Notifier: notifier, MaxWait: 60 * time.Second}
-	log.Printf("claudio-server listening on %s", *addr)
+	maxAgents, err := maxAgentsFromEnv(os.Getenv)
+	if err != nil {
+		log.Printf("%v; using %d", err, maxAgents)
+	}
+	srv := &api.Server{Store: st, Hub: hub.New(), Notifier: notifier, MaxWait: 60 * time.Second, MaxAgents: maxAgents}
+	log.Printf("claudio-server listening on %s (cap: %d agents, the orchestrator counts as one)", *addr, maxAgents)
 	log.Fatal(http.ListenAndServe(*addr, srv.Handler()))
 }
+
+// maxAgentsFromEnv reads CLAUDIO_MAX_AGENTS, the cap on running agents: task sessions plus
+// the orchestrator. Unset gives api.DefaultMaxAgents. A value that is not a whole number of
+// at least 1 also gives the default, with an error to log, so a typo can't stop the server.
+func maxAgentsFromEnv(getenv func(string) string) (int, error) {
+	v := strings.TrimSpace(getenv("CLAUDIO_MAX_AGENTS"))
+	if v == "" {
+		return api.DefaultMaxAgents, nil
+	}
+	n, err := strconv.Atoi(v)
+	if err != nil || n < 1 {
+		return api.DefaultMaxAgents, fmt.Errorf("CLAUDIO_MAX_AGENTS=%q is not a whole number of at least 1", v)
+	}
+	return n, nil
+}
```

- [ ] **Step 4: Run the tests, then the server**

Run: `go vet ./... && go test ./cmd/claudio-server/`
Expected: `ok`.

Then start a throwaway server on a temporary database and ask it for the queue:

```bash
d=$(mktemp -d)
go build -o "$d/claudio-server" ./cmd/claudio-server
CLAUDIO_MAX_AGENTS=2 "$d/claudio-server" -addr 127.0.0.1:4699 -db "$d/c.db" > "$d/log" 2>&1 &
pid=$!
for i in $(seq 1 50); do curl -s 127.0.0.1:4699/health >/dev/null && break; sleep 0.2; done
curl -s 127.0.0.1:4699/api/orchestrate/jobs; echo
curl -s -X POST 127.0.0.1:4699/api/orchestrate/jobs/1/retry; echo
kill $pid
grep 'listening' "$d/log"
```

Expected:

```
{"jobs":[],"load":{"running":0,"orchestrating":false,"max":2}}
{"error":"not found"}
… claudio-server listening on 127.0.0.1:4699 (cap: 2 agents, the orchestrator counts as one)
```

(`"question not found"` if plan 3's `ErrNotFound` text change isn't in.)

- [ ] **Step 5: Commit**

```bash
git add cmd/claudio-server
git commit -m "Read the agent cap from CLAUDIO_MAX_AGENTS (default 4)

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 7: The runner runs the orchestrator in the background

**Files:**
- Modify: `internal/runner/runner.go`, `internal/runner/client.go`, `internal/runner/client_test.go`, `internal/runner/runner_test.go`, `cmd/claudio-runner/main.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/runner/runner_test.go` (its imports already cover it). The fake `clauto` blocks until the test creates `release`. Meanwhile a task completes, and `Step` must handle its merge:

```go
// A pass runs in the background: while it runs, Step keeps handing out merges.
func TestStepRunsTheOrchestratorInTheBackground(t *testing.T) {
	st, ts := newTestAPI(t)
	tmp := t.TempDir()
	release := filepath.Join(tmp, "release")
	fakeClauto := filepath.Join(tmp, "clauto")
	script := "#!/bin/sh\nwhile [ ! -e " + release + " ]; do sleep 0.05; done\n" +
		`echo '{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}'` + "\n"
	os.WriteFile(fakeClauto, []byte(script), 0755)

	job, _ := st.QueueOrchestrate("demo", model.OrchestrateRequest{Summary: "spec approved"})
	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		Orchestrator: &Orchestrator{ClautoBin: fakeClauto},
		AppsDir:      tmp,
		Machine:      "pc",
		PollTimeoutS: 1,
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step (orchestrate): %v", err)
	}
	running, _ := st.GetOrchestrateJob(job.ID)
	if running.Status != model.OrchestrateRunning || running.ClaimedBy != "pc" {
		t.Fatalf("want the job running for pc while clauto waits, got %+v", running)
	}

	// A task finishes during the pass. Its worktree does not exist, so the merge fails fast,
	// which is enough to show the runner handled it.
	task, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "go"})
	queued := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: filepath.Join(tmp, "gone"), Branch: "claudio/task-1"})
	st.CompleteTask(task.ID, "done")
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step (merge): %v", err)
	}
	if got, _ := st.GetTask(task.ID); got.Status != model.TaskStatusNeedsReview {
		t.Fatalf("want the merge handled during the pass, got %s", got.Status)
	}

	os.WriteFile(release, nil, 0644)
	r.WaitOrchestrator()
	if done, _ := st.GetOrchestrateJob(job.ID); done.Status != model.OrchestrateDone {
		t.Fatalf("want the job done after the pass, got %+v", done)
	}
}
```

The client sends the runner's name:

```diff
diff --git a/internal/runner/client_test.go b/internal/runner/client_test.go
--- a/internal/runner/client_test.go
+++ b/internal/runner/client_test.go
@@ -37,8 +37,8 @@ func TestClientEndpoints(t *testing.T) {
 	c := NewClient(srv.URL, srv.Client())
 	ctx := context.Background()
 
-	w, err := c.NextWork(ctx, false, 10)
-	if err != nil || w.Kind != "none" || lastQuery != "can_run=0&timeout=10" {
+	w, err := c.NextWork(ctx, "pc", false, 10)
+	if err != nil || w.Kind != "none" || lastQuery != "can_run=0&runner=pc&timeout=10" {
 		t.Fatalf("NextWork: %+v %v query=%q", w, err, lastQuery)
 	}
 	running, err := c.ListRunningTasks(ctx, "pc")
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/runner/`
Expected: build failure, `r.WaitOrchestrator undefined` and `too many arguments in call to c.NextWork`.

- [ ] **Step 3: Send `runner=`**

```diff
diff --git a/internal/runner/client.go b/internal/runner/client.go
--- a/internal/runner/client.go
+++ b/internal/runner/client.go
@@ -32,8 +32,13 @@ func NewClient(baseURL string, httpClient *http.Client) *Client {
 	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), HTTP: httpClient}
 }
 
-func (c *Client) NextWork(ctx context.Context, canRun bool, timeoutSec int) (model.RunnerWork, error) {
+// NextWork long-polls /api/runner/next. runner names this runner when it claims an
+// orchestrate job; canRun=false asks for no run work.
+func (c *Client) NextWork(ctx context.Context, runner string, canRun bool, timeoutSec int) (model.RunnerWork, error) {
 	q := url.Values{}
+	if runner != "" {
+		q.Set("runner", runner)
+	}
 	if !canRun {
 		q.Set("can_run", "0")
 	}
```

- [ ] **Step 4: Run the pass in a goroutine, and make `Slots` a soft cap**

With plan 9 merged, `Runner` also has `CheckTimeout`, `ReapInterval` and `IdleTimeout` after `PollTimeoutS`, and `Run` starts the reaper right after `Reconcile`. Keep those. Put `defer r.WaitOrchestrator()` just before the `for` loop.

```diff
diff --git a/internal/runner/runner.go b/internal/runner/runner.go
--- a/internal/runner/runner.go
+++ b/internal/runner/runner.go
@@ -21,13 +21,14 @@ type Runner struct {
 	Orchestrator *Orchestrator
 	AppsDir      string // e.g. ~/c
 	Machine      string
-	Slots        int
+	Slots        int // soft cap on this runner's tasks; <= 0 leaves the cap to the server (CLAUDIO_MAX_AGENTS)
 	ClautonBin   string
 	TmuxBin      string
 	PollTimeoutS int
 
 	mu     sync.Mutex
 	active map[int64]string // taskID -> tmux_session
+	orch   sync.WaitGroup   // the orchestrator pass running in the background, if any
 }
 
 func (r *Runner) init() {
@@ -36,9 +37,6 @@ func (r *Runner) init() {
 	if r.active == nil {
 		r.active = map[int64]string{}
 	}
-	if r.Slots <= 0 {
-		r.Slots = 3
-	}
 	if r.PollTimeoutS <= 0 {
 		r.PollTimeoutS = 30
 	}
@@ -90,6 +88,7 @@ func (r *Runner) Run(ctx context.Context) error {
 	if err := r.Reconcile(ctx); err != nil {
 		log.Printf("reconcile warning: %v", err)
 	}
+	defer r.WaitOrchestrator()
 	for {
 		if err := ctx.Err(); err != nil {
 			return err
@@ -105,11 +104,13 @@ func (r *Runner) Run(ctx context.Context) error {
 	}
 }
 
-// Step fetches one work item from /api/runner/next and handles it.
+// Step fetches one work item from /api/runner/next and handles it. An orchestrate job runs in
+// the background, so merges and launches keep flowing during a pass; the server hands out
+// one job at a time.
 func (r *Runner) Step(ctx context.Context) error {
 	r.init()
-	canRun := r.ActiveSlots() < r.Slots
-	work, err := r.Client.NextWork(ctx, canRun, r.PollTimeoutS)
+	canRun := r.Slots <= 0 || r.ActiveSlots() < r.Slots
+	work, err := r.Client.NextWork(ctx, r.Machine, canRun, r.PollTimeoutS)
 	if err != nil {
 		return err
 	}
@@ -122,7 +123,14 @@ func (r *Runner) Step(ctx context.Context) error {
 		}
 	case "orchestrate":
 		if work.OrchestrateJob != nil {
-			return r.handleOrchestrate(ctx, *work.OrchestrateJob)
+			job := *work.OrchestrateJob
+			r.orch.Add(1)
+			go func() {
+				defer r.orch.Done()
+				if err := r.handleOrchestrate(ctx, job); err != nil {
+					log.Printf("orchestrate job #%d (%s): %v", job.ID, job.App, err)
+				}
+			}()
 		}
 	case "run":
 		if work.Task != nil {
@@ -132,13 +140,25 @@ func (r *Runner) Step(ctx context.Context) error {
 	return nil
 }
 
+// WaitOrchestrator waits for the background orchestrator pass, if one is running.
+func (r *Runner) WaitOrchestrator() { r.orch.Wait() }
+
+// orchestrateTimeout bounds one orchestrator pass. It is shorter than the server's lease
+// (api.DefaultOrchestrateLease), so a hung pass is reported failed before its job is handed
+// to another runner.
+const orchestrateTimeout = 15 * time.Minute
+
+// handleOrchestrate runs one pass and posts its result. If it can't post (the server is
+// down, or the runner is stopping), the job's lease runs out and the server queues it again.
 func (r *Runner) handleOrchestrate(ctx context.Context, job model.OrchestrateJob) error {
 	graph, err := r.Client.AppGraph(ctx, job.App)
 	if err != nil {
 		return err
 	}
 	repoDir := filepath.Join(r.AppsDir, job.App)
-	suggestions, err := r.Orchestrator.Run(ctx, repoDir, graph, job)
+	octx, cancel := context.WithTimeout(ctx, orchestrateTimeout)
+	defer cancel()
+	suggestions, err := r.Orchestrator.Run(octx, repoDir, graph, job)
 	if err != nil {
 		log.Printf("orchestrate %s failed: %v", job.App, err)
 		return r.Client.PostSuggestions(ctx, job.App, model.SuggestionsRequest{
```

`time` is already imported by `runner.go`.

- [ ] **Step 5: Default `-slots` to off**

With plan 9 merged, the `log.Printf` that prints `slots=%d` is longer. It needs no change.

```diff
diff --git a/cmd/claudio-runner/main.go b/cmd/claudio-runner/main.go
--- a/cmd/claudio-runner/main.go
+++ b/cmd/claudio-runner/main.go
@@ -20,7 +20,7 @@ func main() {
 	if defaultURL == "" {
 		defaultURL = "http://192.168.1.1:4610"
 	}
-	defaultSlots := 3
+	defaultSlots := 0 // the server caps running agents (CLAUDIO_MAX_AGENTS)
 	if s := os.Getenv("CLAUDIO_SLOTS"); s != "" {
 		if n, err := strconv.Atoi(s); err == nil && n > 0 {
 			defaultSlots = n
@@ -30,7 +30,7 @@ func main() {
 	host, _ := os.Hostname()
 
 	serverURL := flag.String("url", defaultURL, "claudio-server base URL")
-	slots := flag.Int("slots", defaultSlots, "maximum concurrent running tasks")
+	slots := flag.Int("slots", defaultSlots, "soft cap on this runner's running tasks (0 = only the server's CLAUDIO_MAX_AGENTS)")
 	appsDir := appsDirFlag(flag.CommandLine, os.Getenv, home)
 	machine := flag.String("machine", host, "runner machine name")
 	clautoBin := flag.String("clauto", "clauto", "path to clauto executable")
```

- [ ] **Step 6: Run the tests**

Run: `gofmt -l internal cmd; go vet ./... && go test -race -count=3 ./internal/runner/ && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then `ok` everywhere, with no `DATA RACE`.

- [ ] **Step 7: Commit**

```bash
git add internal/runner cmd/claudio-runner
git commit -m "Run the orchestrator in the background and leave the cap to the server

A pass took 30-60 s inline, and the runner handed out no merges and
started no tasks meanwhile. It now runs in a goroutine with a 15-minute
limit, shorter than the server's lease. -slots becomes a soft cap that
defaults to off; the server's CLAUDIO_MAX_AGENTS decides.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 8: Roadmap and final check

**Files:**
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Add the roadmap line**

In the "Phase M8" section of `docs/ROADMAP.md`, add this line after the other plan lines. Other plans add lines there too, so put it next to theirs:

```markdown
- [x] **Plan 5, server cap and orchestrator queue:** `docs/superpowers/plans/2026-12-21-m8-server-cap-orchestrate-queue.md`. `CLAUDIO_MAX_AGENTS` (default 4) caps running tasks plus one leased orchestrator; jobs are `queued`/`running`/`done`/`failed` (`GET /api/orchestrate/jobs`, `POST /api/orchestrate/jobs/{id}/retry`). The runner's half takes effect at the M8 deploy.
```

- [ ] **Step 2: Run everything once more**

```bash
go vet ./... && go test -race -count=1 ./...
[ -x .claudio/check ] && ./.claudio/check
git diff "$(git merge-base main HEAD)" --stat -- internal/store/tasks.go
git status --short
```

Expected: all tests pass, and so does `.claudio/check` if plan 9 added it. The `tasks.go` stat shows only `migrateTasks`, `CreateTask`, the moved functions and the two `ApplySuggestions` lines. `git status` prints nothing after the commit below.

- [ ] **Step 3: Commit**

```bash
git add docs/ROADMAP.md
git commit -m "Roadmap: M8 plan 5 done

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

- [ ] **Step 4: Call `complete_task`**

The summary must include:

- the endpoints `GET /api/orchestrate/jobs` and `POST /api/orchestrate/jobs/{id}/retry`, the `?runner=` parameter, and the `orchestrate.queued`/`orchestrate.updated` events;
- `CLAUDIO_MAX_AGENTS`, default 4, and that the lease is 20 minutes while the runner's pass limit is 15;
- the store API: `QueueOrchestrate`, `NextOrchestrateJob`, `ClaimOrchestrateJob`, `FinishOrchestrateJob`, `RetryOrchestrateJob`, `GetOrchestrateJob`, `ListOrchestrateJobs` and `AgentLoad`; that `CreateTask` queues a job; and that jobs with nothing to place are dropped;
- the runner change: a background pass, `-slots` as a soft cap that defaults to 0, and that it only takes effect when the deploy task restarts `claudio-runner`;
- for plan 6: clear `orchestrator_needed` only on drafts created before the job's `claimed_at`, and its transaction variant of `CreateTask` must not queue a job;
- the test results.
