# M8 Plan 6: Task Placement Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When an orchestrator pass posts its suggestions, the server puts every new task in a project, refuses edges into work that has started, and keeps each project's one deploy task waiting for everything else in the project.

**Architecture:** `ApplySuggestions` becomes one real transaction. A new `Store.inTx` hands out a `Store` bound to the transaction, so the existing store methods run inside it unchanged. A `pass` value in `internal/store/projects.go` holds the state of one pass (client ids, projects started, skipped edges) and does placement, the guard rails and the deploy re-wire; `ApplySuggestions` in `tasks.go` runs its steps in order.

**Tech Stack:** Go 1.27, `net/http`, SQLite through `modernc.org/sqlite`.

**Spec:** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`: gap 1 ("The orchestrator places every new task", "Guard rails"), gap 5 (the final task is re-wired when a task joins), and the decision that a follow-up to a finished project starts a new, linked one.

---

## Rules for the executor

- **Needs plans 3 and 5 merged.** Check with `grep -n "func (s \*Store) FinishOrchestrateJob" internal/store/orchestrate.go` and `grep -n "func (s \*Store) checkProjectInApp" internal/store/projects.go`. If either prints nothing, stop and ask.
- **This code was run.** Plan 5 was replayed on `02d7796` (which has plan 3), then these tasks in order. After each task `go vet ./...` and `go test -race -count=1 ./...` passed. Plans 4, 7 and 9 were not merged then. They touch other functions, but if a hunk doesn't apply, make the same edit by hand; the context lines show where.
- **Diffs:** save a `diff` block to a file and run `git apply --recount <file>` from the repo root, or edit by hand. A diff is against the file as the previous task left it.
- **Files you may touch:** only those in the table below.
- **Old suggestions must keep working.** The PC runner stays on its old binary until the M8 deploy task. It sends no `placement`, `kind` or `project`, and its tasks are stored as today: kind `task`, no project, no deploy task.
- **Runner rules:** you run in a claudio-runner worktree. Don't run finishing-a-development-branch, don't merge, push or deploy, and don't call `orchestrate_project` or `orchestrate_app`. Commit everything and leave `git status` clean.

## What a pass does

In one transaction, in this order:

1. Start the project in `req.project`, if there is one.
2. Check `replace_task_id`: it must still be a draft of this app.
3. For each new task: find its project, then insert it with its kind, `plan_path` and `project_id`.
4. Cancel the replaced draft and hand its edges to the new tasks.
5. Set titles.
6. Add the suggested edges, then an edge from plan task to execute task for each `plan_client_id` that has none.
7. Give each project that got a task its deploy task, and wire it.
8. Record the skipped edges on the job, settle the app's waiting drafts, finish the job.

**Placement**

| `placement` | The task goes to |
|---|---|
| `independent` | A new project titled `new_project_title`. Without a title: the spec's project if the pass has one, else a new project named after the task. |
| `dependency` or `follow_up`, project still open | That project (`project_id`, else `linked_project_id`). |
| `dependency` or `follow_up`, project finished | A new project with `linked_project_id` set, titled `new_project_title` or "Follow-up to <old title>". |
| none, pass has a spec | The spec's project. |
| none, no spec | The replaced draft's project, else none. |

- A project is **finished** when its status is `done`, or its deploy task is no longer `draft` or `queued`. The server checks this itself, because the project can finish while the pass runs.
- New projects are shared by title within a pass: two tasks naming the same new title land in one project.
- The edges themselves come from the orchestrator. `dependency` edges go from the new task into unstarted tasks, `follow_up` edges from the project's tasks into the new one. The server doesn't guess missing ones. The only edges it adds itself are plan → execute, the deploy task's, and those of a replaced draft.

**Guard rails.** A suggested edge is skipped, and the rest of the pass still applies, when:

- the task that would wait is anything but `draft` or `queued` (so `running`, `completing`, `done` which is what a merged task is, `needs_review`, `cancelled`), or belongs to another app;
- the task it would wait for is cancelled, or is its own project's deploy task;
- an end doesn't exist (an unknown `client_id`, a task deleted meanwhile), or the edge would close a cycle.

Each skipped edge is returned in `skipped_edges` with a `why`, and stored on the job, so `GET /api/orchestrate/jobs` shows it.

**Rejected passes.** An unknown kind or placement mode, a project of another app, or a draft that was approved or deleted meanwhile rejects the whole pass: nothing is created, the job becomes `failed` with the reason (it can be retried), and the response is 422. Without that, the job would run again each time its lease expired.

**The deploy task**

- Every project that a pass puts a task in has exactly one live task of kind `deploy`. If the orchestrator sent none and the project has none, the server creates a draft with a standard prompt. If it sends one for a project that has one, it is folded: its `client_id` then means the existing task, and its prompt is dropped.
- It waits directly on every other task of the project that is not cancelled, so it also gets all their summaries as upstream context. Edges from cancelled tasks are removed.
- Wiring runs after every pass, in `CreateTask` when a task is added to a project by hand, and in `UpdateTask` when a task is cancelled or restored. By hand, no deploy task is created, and a second one is refused.
- Once the deploy task has started, nothing is wired into it.
- The edge carries the placement's reason ("Joined as follow_up: …"). `Task` has no field for it.

## Contract changes

- `Store.ApplySuggestions` returns `(model.SuggestionsResult, error)` instead of three values.
- `POST /api/apps/{app}/suggestions` answers `{"projects": [...], "tasks": [...], "dependencies": [...], "skipped_edges": [...]}`; the first and last are new, and none is ever null. `projects` holds only those the pass started; `tasks` includes a deploy task the server added. Invalid suggestions answer 422 instead of 500.
- `model.SkippedEdge`: a `SuggestedEdge` with resolved ids plus `why`.
- `OrchestrateJob` gains `skipped_edges` (omitted when empty), from a new column `orchestrate_jobs.skipped_edges TEXT NOT NULL DEFAULT ''` holding JSON. It is added at `Open` like plan 5's columns, and an older server ignores it.

## Decisions

- **One draft per pass.** Plan 4's prompt places the oldest unplaced draft and leaves the others for the next pass, but today `ApplySuggestions` clears `orchestrator_needed` on all of them, so they would never be placed. After a pass that placed a draft, or one that worked on a spec, the app's other drafts without a project keep the flag and a job is queued for them. A placement pass that placed nothing clears them, so passes always end.
- **Drafts added during a pass keep their flag.** Only drafts created up to the job's `claimed_at` are settled. This closes the first known limit of plan 5.
- **Suggested tasks queue no job.** They are inserted with `insertTask`, the part of `CreateTask` that doesn't call `queueForApp`. Plan 5's dropping of empty jobs stays: it still covers drafts approved or deleted before their pass.
- **A replaced draft hands over its edges.** Plan 4 replaces every draft it places. Whatever the user had made wait for that draft would otherwise wait for a cancelled task forever.
- **`done` closes a project even if its deploy task hasn't run.** That is plan 3's definition ("the final task can run") and what plan 4 tells the orchestrator.

## Known limits

- Edges added by hand through `POST /api/tasks/{id}/dependencies` are not checked against the guard rails.
- A task that waits for a task cancelled by hand still waits forever. Only the deploy task drops such edges.
- There is no WebSocket event for projects. `task.created` already makes the app reload its graph, which lists them.

## Files

| File | Change |
|---|---|
| `internal/store/store.go` | `querier`, `begin`, `inTx` |
| `internal/store/tasks.go` | `ApplySuggestions` and its steps, `insertTask`, wiring in `CreateTask` and `UpdateTask`, duplicate-edge id fix |
| `internal/store/projects.go` | `pass`: placement, guard rails, replaced drafts, deploy re-wire |
| `internal/store/orchestrate.go` | `skipped_edges` column, `recordSkippedEdges` |
| `internal/store/placement_test.go` (new) | Tests for all of the above |
| `internal/store/tasks_test.go`, `orchestrate_test.go` | The new return value |
| `internal/model/model.go` | `SuggestionsResult`, `SkippedEdge`, `OrchestrateJob.SkippedEdges` |
| `internal/api/tasks.go` | The `applySuggestions` handler |
| `internal/api/tasks_test.go`, `projects_test.go` | 422, the deploy task, the path over HTTP |
| `docs/ROADMAP.md` | One line |

---

### Task 1: Store methods that run in a transaction

The store has one database connection. A method that uses `s.db` while a transaction is open waits forever, so today `ApplySuggestions` can't call `CreateTask` or `AddDependency` in a transaction. This task lets it. It also fixes `AddDependency` returning some other edge's id when the edge already exists (SQLite's last insert id survives an ignored insert), which later tasks depend on.

**Files:**
- Modify: `internal/store/store.go`, `internal/store/tasks.go`, `internal/store/projects.go`, `internal/store/orchestrate.go`
- Create: `internal/store/placement_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/store/placement_test.go`:

```go
package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

func addTask(t *testing.T, s *Store, req model.CreateTaskRequest) model.Task {
	t.Helper()
	if req.App == "" {
		req.App = "claudio"
	}
	if req.Prompt == "" {
		req.Prompt = "go"
	}
	task, err := s.CreateTask(req)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func TestInTxRollsBackEverything(t *testing.T) {
	s, _ := newStore(t)
	boom := errors.New("boom")
	err := s.inTx(func(tx *Store) error {
		// The store has one connection: a method that went around the transaction would hang here.
		if _, err := tx.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"}); err != nil {
			return err
		}
		if _, err := tx.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8"}); err != nil {
			return err
		}
		return tx.inTx(func(*Store) error { return boom }) // joins the open transaction
	})
	if !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
	ts, _ := s.ListTasks("", "")
	ps, _ := s.ListProjects("claudio")
	jobs, _ := s.ListOrchestrateJobs()
	if len(ts) != 0 || len(ps) != 0 || len(jobs) != 0 {
		t.Fatalf("left behind: %+v %+v %+v", ts, ps, jobs)
	}
}

func TestAddDependencyTwiceReturnsTheSameEdge(t *testing.T) {
	s, _ := newStore(t)
	a, b, c := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	first, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(c.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID}); err != nil {
		t.Fatal(err)
	}
	again, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID})
	if err != nil || again.ID != first.ID {
		t.Fatalf("want edge %d again, got %+v, %v", first.ID, again, err)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: build failure, `s.inTx undefined`.

- [ ] **Step 3: Add `inTx`**

```diff
diff --git a/internal/store/store.go b/internal/store/store.go
--- a/internal/store/store.go
+++ b/internal/store/store.go
@@ -28,10 +28,45 @@ var ErrInvalidAnswer = errors.New("invalid answer")
 // ErrInvalidDevice is returned by RegisterDevice when the device fails validation.
 var ErrInvalidDevice = errors.New("invalid device")
 
+// querier is what store methods need to talk to SQLite: the database, or a transaction.
+type querier interface {
+	Exec(query string, args ...any) (sql.Result, error)
+	Query(query string, args ...any) (*sql.Rows, error)
+	QueryRow(query string, args ...any) *sql.Row
+}
+
 // Store wraps the SQLite database. Now is replaceable in tests.
 type Store struct {
-	db  *sql.DB
-	Now func() time.Time
+	db   querier // the database, or the open transaction in the Store that inTx hands out
+	pool *sql.DB // nil in the Store that inTx hands out
+	Now  func() time.Time
+}
+
+// begin opens a transaction. Inside inTx use inTx, which joins the open one: the database
+// has a single connection, so a second transaction would wait forever.
+func (s *Store) begin() (*sql.Tx, error) {
+	if s.pool == nil {
+		return nil, errors.New("store: already in a transaction")
+	}
+	return s.pool.Begin()
+}
+
+// inTx runs fn with a Store whose methods all work in one transaction. It commits when fn
+// returns nil and rolls everything back otherwise. Inside another inTx it joins it. fn must
+// use only the Store it is given.
+func (s *Store) inTx(fn func(tx *Store) error) error {
+	if s.pool == nil {
+		return fn(s)
+	}
+	tx, err := s.begin()
+	if err != nil {
+		return err
+	}
+	defer tx.Rollback()
+	if err := fn(&Store{db: tx, Now: s.Now}); err != nil {
+		return err
+	}
+	return tx.Commit()
 }
 
 const schema = `
@@ -79,7 +114,7 @@ func Open(path string) (*Store, error) {
 		db.Close()
 		return nil, fmt.Errorf("schema: %w", err)
 	}
-	s := &Store{db: db, Now: time.Now}
+	s := &Store{db: db, pool: db, Now: time.Now}
 	if err := s.migrateTasks(); err != nil {
 		db.Close()
 		return nil, err
@@ -88,7 +123,7 @@ func Open(path string) (*Store, error) {
 }
 
 // Close closes the database.
-func (s *Store) Close() error { return s.db.Close() }
+func (s *Store) Close() error { return s.pool.Close() }
 
 // Heartbeat records that a session is alive, creating it if needed.
 func (s *Store) Heartbeat(sess model.Session) error {
@@ -107,7 +142,7 @@ func (s *Store) Ask(req model.AskRequest) (all []model.Question, created []model
 		return nil, nil, err
 	}
 	now := s.Now()
-	tx, err := s.db.Begin()
+	tx, err := s.begin()
 	if err != nil {
 		return nil, nil, err
 	}
```

- [ ] **Step 4: Open the other transactions through `begin`, and return the right edge id**

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -127,7 +127,7 @@ func (s *Store) renameProjectToApp() error {
 	if len(old) == 0 {
 		return nil
 	}
-	tx, err := s.db.Begin()
+	tx, err := s.begin()
 	if err != nil {
 		return err
 	}
@@ -322,9 +322,11 @@ func (s *Store) AddDependency(taskID int64, req model.AddDependencyRequest) (mod
 		return model.Dependency{}, err
 	}
 	id, _ := res.LastInsertId()
-	if id == 0 {
-		_ = s.db.QueryRow(`SELECT id FROM task_dependencies WHERE task_id=? AND dep_kind=? AND dep_id=?`,
-			taskID, req.DepKind, req.DepID).Scan(&id)
+	if n, _ := res.RowsAffected(); n == 0 { // the edge exists; LastInsertId is some earlier row
+		if err := s.db.QueryRow(`SELECT id FROM task_dependencies WHERE task_id=? AND dep_kind=? AND dep_id=?`,
+			taskID, req.DepKind, req.DepID).Scan(&id); err != nil {
+			return model.Dependency{}, err
+		}
 	}
 	return model.Dependency{
 		ID: id, TaskID: taskID, DepKind: req.DepKind, DepID: req.DepID,
@@ -373,7 +375,7 @@ func (s *Store) DeleteTask(id int64) (model.Task, error) {
 	if err != nil {
 		return model.Task{}, err
 	}
-	tx, err := s.db.Begin()
+	tx, err := s.begin()
 	if err != nil {
 		return model.Task{}, err
 	}
```

```diff
diff --git a/internal/store/projects.go b/internal/store/projects.go
--- a/internal/store/projects.go
+++ b/internal/store/projects.go
@@ -112,7 +112,7 @@ func (s *Store) DeleteProject(id int64) (model.Project, error) {
 	if err != nil {
 		return model.Project{}, err
 	}
-	tx, err := s.db.Begin()
+	tx, err := s.begin()
 	if err != nil {
 		return model.Project{}, err
 	}
```

```diff
diff --git a/internal/store/orchestrate.go b/internal/store/orchestrate.go
--- a/internal/store/orchestrate.go
+++ b/internal/store/orchestrate.go
@@ -118,7 +118,7 @@ func (s *Store) NextOrchestrateJob() (*model.OrchestrateJob, error) {
 // queued first, so a runner that died mid-pass does not block the queue.
 func (s *Store) ClaimOrchestrateJob(runner string, lease time.Duration) (*model.OrchestrateJob, error) {
 	now := s.Now().UnixMilli()
-	tx, err := s.db.Begin()
+	tx, err := s.begin()
 	if err != nil {
 		return nil, err
 	}
@@ -189,7 +189,7 @@ func (s *Store) RetryOrchestrateJob(id int64) (model.OrchestrateJob, error) {
 	if job.Status != model.OrchestrateFailed {
 		return job, ErrJobNotFailed
 	}
-	tx, err := s.db.Begin()
+	tx, err := s.begin()
 	if err != nil {
 		return model.OrchestrateJob{}, err
 	}
```

Afterwards `grep -rn "s.db.Begin()" internal/store` must print nothing.

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal cmd; go vet ./... && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then every package `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/store
git commit -m "Let store methods run inside one transaction" -m "Applying an orchestrator pass needs CreateTask, AddDependency and the rest in a single transaction, and the store has one connection." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Apply a pass all or nothing

**Files:**
- Modify: `internal/model/model.go`, `internal/store/tasks.go`, `internal/store/projects.go`, `internal/api/tasks.go`
- Test: `internal/store/placement_test.go`, `internal/store/tasks_test.go`, `internal/store/orchestrate_test.go`, `internal/api/tasks_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/store/placement_test.go`:

```go
func TestApplySuggestionsStoresKindAndPlanPathWithoutQueueingAnotherPass(t *testing.T) {
	s, _ := newStore(t)
	job, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/spec.md"})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, NewTasks: []model.SuggestedTask{
		{ClientID: "a", Title: "Write plan 1", Prompt: "write", Kind: model.TaskKindPlan, PlanPath: "docs/p1.md"},
		{ClientID: "b", Title: "Old format", Prompt: "do b"},
	}})
	if err != nil || len(res.Tasks) != 2 {
		t.Fatalf("%+v, %v", res, err)
	}
	plan, old := res.Tasks[0], res.Tasks[1]
	if plan.Kind != model.TaskKindPlan || plan.PlanPath != "docs/p1.md" || plan.OrchestratorNeeded || plan.Status != model.TaskStatusDraft {
		t.Fatalf("plan: %+v", plan)
	}
	if old.Kind != model.TaskKindTask || old.PlanPath != "" || old.ProjectID != nil || old.OrchestratorNeeded {
		t.Fatalf("old format: %+v", old)
	}
	jobs, _ := s.ListOrchestrateJobs()
	if len(jobs) != 1 || jobs[0].Status != model.OrchestrateDone {
		t.Fatalf("want only the finished job, got %+v", jobs)
	}
}

func TestARejectedPassChangesNothingAndFailsItsJob(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Title: "mine"})
	job, _ := s.NextOrchestrateJob()
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, NewTasks: []model.SuggestedTask{
		{ClientID: "a", Title: "Fine", Prompt: "do a"},
		{ClientID: "b", Title: "Bad", Prompt: "do b", Kind: "nonsense"},
	}})
	if !errors.Is(err, ErrInvalidTask) || len(res.Tasks) != 0 {
		t.Fatalf("want ErrInvalidTask and no tasks, got %+v, %v", res, err)
	}
	ts, _ := s.ListTasks("", "")
	if len(ts) != 1 || ts[0].ID != draft.ID || ts[0].OrchestratorNeeded || ts[0].OrchestratorError == "" {
		t.Fatalf("want only the draft, carrying the error, got %+v", ts)
	}
	failed, _ := s.GetOrchestrateJob(job.ID)
	if failed.Status != model.OrchestrateFailed || failed.Error == "" {
		t.Fatalf("job: %+v", failed)
	}
}
```

Append to `internal/api/tasks_test.go`:

```go
func TestRejectedSuggestionsAnswer422(t *testing.T) {
	srv := newServer(t)
	resp := post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a", Kind: "nonsense"}},
	})
	resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Fatalf("want 422, got %d", resp.StatusCode)
	}
}
```

Update the callers of `ApplySuggestions` in the existing tests:

```diff
diff --git a/internal/store/tasks_test.go b/internal/store/tasks_test.go
--- a/internal/store/tasks_test.go
+++ b/internal/store/tasks_test.go
@@ -274,7 +274,7 @@ func TestApplySuggestionsDecomposesPlanAtomically(t *testing.T) {
 	if err != nil {
 		t.Fatal(err)
 	}
-	createdTasks, createdEdges, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
+	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
 		JobID: job.ID,
 		NewTasks: []model.SuggestedTask{
 			{ClientID: "backend", Title: "Backend API", Prompt: "Build API"},
@@ -287,8 +287,8 @@ func TestApplySuggestionsDecomposesPlanAtomically(t *testing.T) {
 	if err != nil {
 		t.Fatal(err)
 	}
-	if len(createdTasks) != 2 || len(createdEdges) != 1 {
-		t.Fatalf("got %d tasks, %d edges", len(createdTasks), len(createdEdges))
+	if len(res.Tasks) != 2 || len(res.Dependencies) != 1 {
+		t.Fatalf("got %d tasks, %d edges", len(res.Tasks), len(res.Dependencies))
 	}
 	if next, _ := s.NextOrchestrateJob(); next != nil {
 		t.Fatalf("job should be cleared, got %+v", next)
@@ -309,12 +309,12 @@ func TestOrchestrateSynthesisReplaceErrorAndListApps(t *testing.T) {
 	}
 
 	// ApplySuggestions with ReplaceTaskID cancels original and creates replacements.
-	created, _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
+	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
 		ReplaceTaskID: &orig.ID,
 		NewTasks:      []model.SuggestedTask{{ClientID: "sub1", Title: "Sub 1", Prompt: "part 1"}},
 	})
-	if err != nil || len(created) != 1 {
-		t.Fatalf("replace failed: %+v, %v", created, err)
+	if err != nil || len(res.Tasks) != 1 {
+		t.Fatalf("replace failed: %+v, %v", res, err)
 	}
 	origAfter, _ := s.GetTask(orig.ID)
 	if origAfter.Status != model.TaskStatusCancelled {
@@ -327,7 +327,7 @@ func TestOrchestrateSynthesisReplaceErrorAndListApps(t *testing.T) {
 	// ApplySuggestions with Error clears orchestrator_needed and records orchestrator_error.
 	errTask, _ := s.CreateTask(model.CreateTaskRequest{App: "other", Title: "Draft", Prompt: "p"})
 	errJob, _ := s.QueueOrchestrate("other", model.OrchestrateRequest{Summary: "plan"})
-	if _, _, err := s.ApplySuggestions("other", model.SuggestionsRequest{JobID: errJob.ID, Error: "llm timeout"}); err != nil {
+	if _, err := s.ApplySuggestions("other", model.SuggestionsRequest{JobID: errJob.ID, Error: "llm timeout"}); err != nil {
 		t.Fatal(err)
 	}
 	errTaskAfter, _ := s.GetTask(errTask.ID)
@@ -337,11 +337,11 @@ func TestOrchestrateSynthesisReplaceErrorAndListApps(t *testing.T) {
 
 	// ListApps summarizes tasks and open questions per app.
 	queued := model.TaskStatusQueued
-	s.UpdateTask(created[0].ID, model.UpdateTaskRequest{Status: &queued})
-	s.ClaimTask(created[0].ID, model.ClaimRequest{RunnerMachine: "pc"})
+	s.UpdateTask(res.Tasks[0].ID, model.UpdateTaskRequest{Status: &queued})
+	s.ClaimTask(res.Tasks[0].ID, model.ClaimRequest{RunnerMachine: "pc"})
 	s.Ask(model.AskRequest{
 		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
-		TaskID:    &created[0].ID,
+		TaskID:    &res.Tasks[0].ID,
 		Questions: []model.QuestionInput{{Question: "Wait?", Header: "W", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}}},
 	})
```

```diff
diff --git a/internal/store/orchestrate_test.go b/internal/store/orchestrate_test.go
--- a/internal/store/orchestrate_test.go
+++ b/internal/store/orchestrate_test.go
@@ -59,7 +59,7 @@ func TestApplySuggestionsFinishesTheJob(t *testing.T) {
 	s, _ := newStore(t)
 	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
 	job, _ := s.NextOrchestrateJob()
-	_, _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
+	_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
 		JobID:    job.ID,
 		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
 	})
@@ -244,9 +244,8 @@ func TestFinishedPassLeavesNothingQueued(t *testing.T) {
 	s, _ := newStore(t)
 	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
 	job, _ := s.ClaimOrchestrateJob("pc", time.Minute)
-	// ApplySuggestions creates the suggested task while the job runs, which queues a job for
-	// it. The pass placed that task, so the job has nothing to do.
-	if _, _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
+	// The pass placed the task it suggests, so that task queues no job of its own.
+	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
 		JobID:    job.ID,
 		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
 	}); err != nil {
@@ -264,7 +263,7 @@ func TestFailedJobRetry(t *testing.T) {
 	s, _ := newStore(t)
 	draft, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
 	job, _ := s.ClaimOrchestrateJob("pc", time.Minute)
-	if _, _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Error: "clauto failed"}); err != nil {
+	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Error: "clauto failed"}); err != nil {
 		t.Fatal(err)
 	}
 	failed, _ := s.GetOrchestrateJob(job.ID)
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: build failure, `assignment mismatch: 2 variables but s.ApplySuggestions returns 3 values`.

- [ ] **Step 3: Add the result type**

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -354,6 +354,13 @@ type SuggestionsRequest struct {
 	Error         string            `json:"error,omitempty"`
 }
 
+// SuggestionsResult is what one orchestrator pass added, and the response of
+// POST /api/apps/{app}/suggestions.
+type SuggestionsResult struct {
+	Tasks        []Task       `json:"tasks"`
+	Dependencies []Dependency `json:"dependencies"`
+}
+
 // ClaimRequest is the body of POST /api/tasks/{id}/claim.
 type ClaimRequest struct {
 	RunnerMachine string `json:"runner_machine"`
```

- [ ] **Step 4: Split `insertTask` from `CreateTask` and rewrite `ApplySuggestions`**

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -161,8 +161,28 @@ func (s *Store) columns(table string) (map[string]bool, error) {
 	return cols, rows.Err()
 }
 
-// CreateTask inserts a draft task and flags it for orchestrator review.
+// CreateTask adds a draft task and queues an orchestrator pass to place it.
 func (s *Store) CreateTask(req model.CreateTaskRequest) (model.Task, error) {
+	var task model.Task
+	err := s.inTx(func(tx *Store) error {
+		var err error
+		if task, err = tx.insertTask(req, true); err != nil {
+			return err
+		}
+		if err := tx.queueForApp(task.App); err != nil {
+			return fmt.Errorf("queue orchestrator for task %d: %w", task.ID, err)
+		}
+		return nil
+	})
+	if err != nil {
+		return model.Task{}, err
+	}
+	return task, nil
+}
+
+// insertTask validates and inserts a draft task. needsOrchestrator is false for a task the
+// orchestrator suggested itself: the pass that suggested it also placed it.
+func (s *Store) insertTask(req model.CreateTaskRequest, needsOrchestrator bool) (model.Task, error) {
 	req.App = strings.TrimSpace(req.App)
 	req.Prompt = strings.TrimSpace(req.Prompt)
 	req.Title = strings.TrimSpace(req.Title)
@@ -187,14 +207,11 @@ func (s *Store) CreateTask(req model.CreateTaskRequest) (model.Task, error) {
 	}
 	now := s.Now().UnixMilli()
 	res, err := s.db.Exec(`INSERT INTO tasks(app, project_id, kind, plan_path, title, prompt, status, orchestrator_needed, created_at)
-		VALUES(?,?,?,?,?,?,?,1,?)`, req.App, req.ProjectID, req.Kind, req.PlanPath, req.Title, req.Prompt, model.TaskStatusDraft, now)
+		VALUES(?,?,?,?,?,?,?,?,?)`, req.App, req.ProjectID, req.Kind, req.PlanPath, req.Title, req.Prompt, model.TaskStatusDraft, needsOrchestrator, now)
 	if err != nil {
 		return model.Task{}, err
 	}
 	id, _ := res.LastInsertId()
-	if err := s.queueForApp(req.App); err != nil {
-		return model.Task{}, fmt.Errorf("queue orchestrator for task %d: %w", id, err)
-	}
 	return s.GetTask(id)
 }
 
@@ -544,68 +561,86 @@ func (s *Store) MarkMerged(id int64, req model.MergedRequest) (model.Task, error
 	return s.GetTask(id)
 }
 
-// ApplySuggestions atomically saves newly decomposed draft tasks, optional title updates,
-// and non-cyclic orchestrator edges, then clears the orchestrator job/flag.
-func (s *Store) ApplySuggestions(app string, req model.SuggestionsRequest) ([]model.Task, []model.Dependency, error) {
+// ApplySuggestions applies one orchestrator pass in a single transaction and finishes its
+// job. A pass that reports an error, or whose suggestions are invalid, changes nothing but
+// fails the job; invalid ones also return ErrInvalidTask or ErrInvalidProject.
+func (s *Store) ApplySuggestions(app string, req model.SuggestionsRequest) (model.SuggestionsResult, error) {
 	if req.Error != "" {
-		_, _ = s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error=? WHERE app=? AND status='draft' AND orchestrator_needed=1`,
-			req.Error, app)
-		if req.JobID > 0 {
-			_, _ = s.FinishOrchestrateJob(req.JobID, req.Error)
-		}
-		return nil, nil, nil
+		return newPass(s, app).res, s.failPass(app, req.JobID, req.Error)
 	}
-	clientMap := map[string]int64{}
-	var createdTasks []model.Task
+	var res model.SuggestionsResult
+	err := s.inTx(func(tx *Store) error {
+		var err error
+		res, err = tx.applyPass(app, req)
+		return err
+	})
+	if errors.Is(err, ErrInvalidTask) || errors.Is(err, ErrInvalidProject) {
+		// The transaction rolled back. Without this the job would run again when its lease expires.
+		err = errors.Join(err, s.failPass(app, req.JobID, err.Error()))
+	}
+	if err != nil {
+		return newPass(s, app).res, err
+	}
+	return res, nil
+}
+
+// failPass records on the job and on the drafts that waited for it why the pass failed.
+func (s *Store) failPass(app string, jobID int64, errText string) error {
+	return s.inTx(func(tx *Store) error {
+		if err := tx.settleDrafts(app, errText); err != nil {
+			return err
+		}
+		return tx.finishPass(jobID, errText)
+	})
+}
+
+// finishPass ends the pass's job. An old runner may send no job_id, and a job may be gone.
+func (s *Store) finishPass(jobID int64, errText string) error {
+	if jobID == 0 {
+		return nil
+	}
+	if _, err := s.FinishOrchestrateJob(jobID, errText); err != nil && !errors.Is(err, ErrNotFound) {
+		return err
+	}
+	return nil
+}
+
+// settleDrafts marks the app's waiting drafts as seen by the orchestrator, with errText when
+// the pass failed.
+func (s *Store) settleDrafts(app, errText string) error {
+	_, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error=?
+		WHERE app=? AND status='draft' AND orchestrator_needed=1`, errText, app)
+	return err
+}
+
+// applyPass does the work of ApplySuggestions. It must run inside inTx.
+func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.SuggestionsResult, error) {
+	p := newPass(s, app)
 	for _, st := range req.NewTasks {
-		t, err := s.CreateTask(model.CreateTaskRequest{App: app, Title: st.Title, Prompt: st.Prompt})
-		if err != nil {
-			return nil, nil, err
+		if err := p.addTask(st); err != nil {
+			return p.res, err
 		}
-		_, _ = s.db.Exec(`UPDATE tasks SET orchestrator_needed=0 WHERE id=?`, t.ID)
-		t.OrchestratorNeeded = false
-		if st.ClientID != "" {
-			clientMap[st.ClientID] = t.ID
-		}
-		createdTasks = append(createdTasks, t)
 	}
-	if req.ReplaceTaskID != nil && len(createdTasks) > 0 {
+	if req.ReplaceTaskID != nil && len(p.res.Tasks) > 0 {
 		cancelled := model.TaskStatusCancelled
-		_, _ = s.UpdateTask(*req.ReplaceTaskID, model.UpdateTaskRequest{Status: &cancelled})
+		if _, err := s.UpdateTask(*req.ReplaceTaskID, model.UpdateTaskRequest{Status: &cancelled}); err != nil && !errors.Is(err, ErrNotFound) {
+			return p.res, err
+		}
 	}
 	for id, title := range req.Titles {
-		t := title
-		_, _ = s.UpdateTask(id, model.UpdateTaskRequest{Title: &t})
+		if _, err := s.UpdateTask(id, model.UpdateTaskRequest{Title: &title}); err != nil && !errors.Is(err, ErrNotFound) {
+			return p.res, err
+		}
 	}
-	var createdEdges []model.Dependency
 	for _, e := range req.Edges {
-		fromID := e.FromID
-		if e.FromClientID != "" {
-			fromID = clientMap[e.FromClientID]
+		if err := p.addSuggestedEdge(e); err != nil {
+			return p.res, err
 		}
-		toID := e.ToID
-		if e.ToClientID != "" {
-			toID = clientMap[e.ToClientID]
-		}
-		if fromID == 0 || toID == 0 {
-			continue
-		}
-		dep, err := s.AddDependency(toID, model.AddDependencyRequest{
-			DepKind: e.FromKind, DepID: fromID, Source: model.DepSourceOrchestrator, Reason: e.Reason,
-		})
-		if errors.Is(err, ErrCycle) {
-			continue
-		}
-		if err != nil {
-			return createdTasks, createdEdges, err
-		}
-		createdEdges = append(createdEdges, dep)
 	}
-	_, _ = s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error='' WHERE app=? AND status='draft' AND orchestrator_needed=1`, app)
-	if req.JobID > 0 {
-		_, _ = s.FinishOrchestrateJob(req.JobID, "")
+	if err := s.settleDrafts(app, ""); err != nil {
+		return p.res, err
 	}
-	return createdTasks, createdEdges, nil
+	return p.res, s.finishPass(req.JobID, "")
 }
 
 // ListApps returns every app that has tasks or questions, with status counts.
```

- [ ] **Step 5: Add the `pass` helpers**

```diff
diff --git a/internal/store/projects.go b/internal/store/projects.go
--- a/internal/store/projects.go
+++ b/internal/store/projects.go
@@ -203,3 +203,60 @@ func (s *Store) queryProjects(where string, args ...any) ([]model.Project, error
 	}
 	return out, rows.Err()
 }
+
+// pass is one orchestrator pass being applied. Its Store is bound to the pass's transaction.
+type pass struct {
+	s       *Store
+	app     string
+	taskIDs map[string]int64 // client_id of a suggested task -> its id
+	res     model.SuggestionsResult
+}
+
+func newPass(s *Store, app string) *pass {
+	return &pass{s: s, app: app, taskIDs: map[string]int64{},
+		res: model.SuggestionsResult{Tasks: []model.Task{}, Dependencies: []model.Dependency{}}}
+}
+
+// addTask creates one suggested task.
+func (p *pass) addTask(st model.SuggestedTask) error {
+	t, err := p.s.insertTask(model.CreateTaskRequest{
+		App: p.app, Title: st.Title, Prompt: st.Prompt, Kind: st.Kind, PlanPath: st.PlanPath,
+	}, false)
+	if err != nil {
+		return fmt.Errorf("new task %q: %w", st.ClientID, err)
+	}
+	if st.ClientID != "" {
+		p.taskIDs[st.ClientID] = t.ID
+	}
+	p.res.Tasks = append(p.res.Tasks, t)
+	return nil
+}
+
+// addSuggestedEdge resolves the edge's client_ids and adds it, leaving out one that would
+// close a cycle.
+func (p *pass) addSuggestedEdge(e model.SuggestedEdge) error {
+	if e.FromClientID != "" {
+		e.FromID = p.taskIDs[e.FromClientID]
+	}
+	if e.ToClientID != "" {
+		e.ToID = p.taskIDs[e.ToClientID]
+	}
+	if e.FromID == 0 || e.ToID == 0 {
+		return nil
+	}
+	return p.addEdge(e, model.DepSourceOrchestrator)
+}
+
+func (p *pass) addEdge(e model.SuggestedEdge, source string) error {
+	dep, err := p.s.AddDependency(e.ToID, model.AddDependencyRequest{
+		DepKind: e.FromKind, DepID: e.FromID, Source: source, Reason: e.Reason,
+	})
+	if errors.Is(err, ErrCycle) {
+		return nil
+	}
+	if err != nil {
+		return err
+	}
+	p.res.Dependencies = append(p.res.Dependencies, dep)
+	return nil
+}
```

- [ ] **Step 6: Answer 422 for invalid suggestions**

```diff
diff --git a/internal/api/tasks.go b/internal/api/tasks.go
--- a/internal/api/tasks.go
+++ b/internal/api/tasks.go
@@ -159,23 +159,26 @@ func (s *Server) applySuggestions(w http.ResponseWriter, r *http.Request) {
 	if !readJSON(w, r, &req) {
 		return
 	}
-	tasks, deps, err := s.Store.ApplySuggestions(r.PathValue("app"), req)
-	if err != nil {
-		writeErr(w, 500, err.Error())
-		return
+	res, err := s.Store.ApplySuggestions(r.PathValue("app"), req)
+	for i := range res.Tasks {
+		s.Hub.Publish(model.Event{Type: "task.created", Task: &res.Tasks[i]})
 	}
-	for i := range tasks {
-		s.Hub.Publish(model.Event{Type: "task.created", Task: &tasks[i]})
+	for i := range res.Dependencies {
+		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &res.Dependencies[i]})
 	}
-	for i := range deps {
-		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &deps[i]})
-	}
-	if req.JobID > 0 {
+	if req.JobID > 0 { // also when the pass was rejected: its job has failed
 		if job, err := s.Store.GetOrchestrateJob(req.JobID); err == nil {
 			s.Hub.Publish(model.Event{Type: "orchestrate.updated", OrchestrateJob: &job})
 		}
 	}
-	writeJSON(w, 200, map[string]any{"tasks": tasks, "dependencies": deps})
+	switch {
+	case errors.Is(err, store.ErrInvalidTask), errors.Is(err, store.ErrInvalidProject):
+		writeErr(w, 422, err.Error())
+	case err != nil:
+		writeErr(w, 500, err.Error())
+	default:
+		writeJSON(w, 200, res)
+	}
 }
 
 func (s *Server) claimTask(w http.ResponseWriter, r *http.Request) {
```

- [ ] **Step 7: Run the tests**

Run: `gofmt -l internal cmd; go vet ./... && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then every package `ok`.

- [ ] **Step 8: Commit**

```bash
git add internal
git commit -m "Apply an orchestrator pass in one transaction" -m "A failure halfway used to leave some of the tasks behind, and kind and plan_path were dropped. Invalid suggestions now change nothing and fail the job." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: Guard rails

**Files:**
- Modify: `internal/model/model.go`, `internal/store/projects.go`, `internal/store/tasks.go`, `internal/store/orchestrate.go`
- Test: `internal/store/placement_test.go`

- [ ] **Step 1: Write the failing tests**

In `internal/store/placement_test.go`, add `"slices"` and `"strings"` to the imports, then append:

```go
func setStatus(t *testing.T, s *Store, id int64, status string) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, status, id); err != nil {
		t.Fatal(err)
	}
}

// waitsOn returns the tasks that id waits on, with each edge's reason.
func waitsOn(t *testing.T, s *Store, id int64) map[int64]string {
	t.Helper()
	rows, err := s.db.Query(`SELECT dep_id, reason FROM task_dependencies WHERE task_id=? AND dep_kind='task'`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var dep int64
		var reason string
		if err := rows.Scan(&dep, &reason); err != nil {
			t.Fatal(err)
		}
		out[dep] = reason
	}
	return out
}

func TestEdgesOnlyGoIntoTasksThatHaveNotStarted(t *testing.T) {
	for status, allowed := range map[string]bool{
		model.TaskStatusDraft:       true,
		model.TaskStatusQueued:      true,
		model.TaskStatusRunning:     false,
		model.TaskStatusCompleting:  false,
		model.TaskStatusDone:        false, // merged
		model.TaskStatusNeedsReview: false,
		model.TaskStatusCancelled:   false,
	} {
		t.Run(status, func(t *testing.T) {
			s, _ := newStore(t)
			target := addTask(t, s, model.CreateTaskRequest{})
			setStatus(t, s, target.ID, status)
			job, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "place"})
			res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
				JobID:    job.ID,
				NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
				Edges:    []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToID: target.ID, Reason: "needs a"}},
			})
			if err != nil || len(res.Tasks) != 1 {
				t.Fatalf("the pass itself must apply: %+v, %v", res, err)
			}
			a := res.Tasks[0].ID
			if _, ok := waitsOn(t, s, target.ID)[a]; ok != allowed {
				t.Fatalf("edge added: %v, want %v", ok, allowed)
			}
			done, _ := s.GetOrchestrateJob(job.ID)
			if allowed {
				if len(res.SkippedEdges) != 0 || len(done.SkippedEdges) != 0 {
					t.Fatalf("skipped: %+v, on the job %+v", res.SkippedEdges, done.SkippedEdges)
				}
				return
			}
			if len(res.SkippedEdges) != 1 || len(done.SkippedEdges) != 1 || done.SkippedEdges[0] != res.SkippedEdges[0] {
				t.Fatalf("skipped: %+v, on the job %+v", res.SkippedEdges, done.SkippedEdges)
			}
			got := res.SkippedEdges[0]
			if got.FromID != a || got.ToID != target.ID || got.Reason != "needs a" || !strings.Contains(got.Why, status) {
				t.Fatalf("skipped edge: %+v", got)
			}
		})
	}
}

func TestUnusableEdgesAreSkippedAndRecorded(t *testing.T) {
	s, _ := newStore(t)
	x, y := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	gone := addTask(t, s, model.CreateTaskRequest{})
	setStatus(t, s, gone.ID, model.TaskStatusCancelled)
	other := addTask(t, s, model.CreateTaskRequest{App: "mema"})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
		{FromKind: "task", FromID: x.ID, ToID: y.ID, Reason: "good"},
		{FromKind: "task", FromID: y.ID, ToID: x.ID, Reason: "cycle"},
		{FromKind: "task", FromClientID: "typo", ToID: y.ID, Reason: "unknown client_id"},
		{FromKind: "task", FromID: 999, ToID: y.ID, Reason: "no such task"},
		{FromKind: "task", FromID: x.ID, ToID: 999, Reason: "no such target"},
		{FromKind: "question", FromID: 999, ToID: y.ID, Reason: "no such question"},
		{FromKind: "task", FromID: gone.ID, ToID: y.ID, Reason: "cancelled upstream"},
		{FromKind: "task", FromID: x.ID, ToID: other.ID, Reason: "another app"},
	}})
	if err != nil || len(res.Dependencies) != 1 || res.Dependencies[0].Reason != "good" {
		t.Fatalf("added: %+v, %v", res.Dependencies, err)
	}
	var skipped []string
	for _, e := range res.SkippedEdges {
		if e.Why == "" {
			t.Errorf("no explanation on %+v", e)
		}
		skipped = append(skipped, e.Reason)
	}
	want := []string{"cycle", "unknown client_id", "no such task", "no such target", "no such question", "cancelled upstream", "another app"}
	if !slices.Equal(skipped, want) {
		t.Fatalf("skipped %q, want %q", skipped, want)
	}
}

func TestAnExecuteTaskWaitsForTheTaskThatWritesItsPlan(t *testing.T) {
	edge := model.SuggestedEdge{FromKind: "task", FromClientID: "plan-1", ToClientID: "exec-1", Reason: "executes the plan"}
	for name, edges := range map[string][]model.SuggestedEdge{"edge given": {edge}, "edge left out": nil} {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
				NewTasks: []model.SuggestedTask{
					{ClientID: "exec-1", Title: "Execute", Prompt: "run", Kind: model.TaskKindExecute, PlanPath: "docs/p.md", PlanClientID: "plan-1"},
					{ClientID: "plan-1", Title: "Write", Prompt: "write", Kind: model.TaskKindPlan, PlanPath: "docs/p.md"},
				},
				Edges: edges,
			})
			if err != nil || len(res.Tasks) != 2 || len(res.Dependencies) != 1 || len(res.SkippedEdges) != 0 {
				t.Fatalf("%+v, %v", res, err)
			}
			if d := res.Dependencies[0]; d.TaskID != res.Tasks[0].ID || d.DepID != res.Tasks[1].ID || d.Reason == "" {
				t.Fatalf("want the execute task to wait for the plan task, got %+v", d)
			}
		})
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: build failure, `res.SkippedEdges undefined`.

- [ ] **Step 3: Add `SkippedEdge`**

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -264,18 +264,19 @@ const (
 
 // OrchestrateJob is one orchestrator pass in the server's queue, shared by every app.
 type OrchestrateJob struct {
-	ID            int64      `json:"id"`
-	App           string     `json:"app"`
-	LegacyProject string     `json:"project,omitempty"` // old name of App; see compat.go
-	DocumentPath  string     `json:"document_path,omitempty"`
-	Summary       string     `json:"summary,omitempty"`
-	Status        string     `json:"status"`
-	ClaimedBy     string     `json:"claimed_by,omitempty"`
-	ClaimedAt     *time.Time `json:"claimed_at,omitempty"`
-	LeaseUntil    *time.Time `json:"lease_until,omitempty"`
-	Error         string     `json:"error,omitempty"`
-	FinishedAt    *time.Time `json:"finished_at,omitempty"`
-	CreatedAt     time.Time  `json:"created_at"`
+	ID            int64         `json:"id"`
+	App           string        `json:"app"`
+	LegacyProject string        `json:"project,omitempty"` // old name of App; see compat.go
+	DocumentPath  string        `json:"document_path,omitempty"`
+	Summary       string        `json:"summary,omitempty"`
+	Status        string        `json:"status"`
+	ClaimedBy     string        `json:"claimed_by,omitempty"`
+	ClaimedAt     *time.Time    `json:"claimed_at,omitempty"`
+	LeaseUntil    *time.Time    `json:"lease_until,omitempty"`
+	Error         string        `json:"error,omitempty"`
+	FinishedAt    *time.Time    `json:"finished_at,omitempty"`
+	SkippedEdges  []SkippedEdge `json:"skipped_edges,omitempty"` // suggested edges the server left out
+	CreatedAt     time.Time     `json:"created_at"`
 }
 
 // AgentLoad is what counts against the server's cap on running agents: every task session
@@ -357,8 +358,16 @@ type SuggestionsRequest struct {
 // SuggestionsResult is what one orchestrator pass added, and the response of
 // POST /api/apps/{app}/suggestions.
 type SuggestionsResult struct {
-	Tasks        []Task       `json:"tasks"`
-	Dependencies []Dependency `json:"dependencies"`
+	Tasks        []Task        `json:"tasks"`
+	Dependencies []Dependency  `json:"dependencies"`
+	SkippedEdges []SkippedEdge `json:"skipped_edges"`
+}
+
+// SkippedEdge is an edge the server did not add, and why. from_id and to_id are the resolved
+// ids; an id is missing when its client_id matched no new task.
+type SkippedEdge struct {
+	SuggestedEdge
+	Why string `json:"why"`
 }
 
 // ClaimRequest is the body of POST /api/tasks/{id}/claim.
```

- [ ] **Step 4: Store skipped edges on the job**

```diff
diff --git a/internal/store/orchestrate.go b/internal/store/orchestrate.go
--- a/internal/store/orchestrate.go
+++ b/internal/store/orchestrate.go
@@ -2,6 +2,7 @@ package store
 
 import (
 	"database/sql"
+	"encoding/json"
 	"errors"
 	"fmt"
 	"strings"
@@ -24,7 +25,7 @@ const hasWork = `NOT (j.document_path='' AND j.summary=? AND NOT EXISTS (
 	SELECT 1 FROM tasks t WHERE t.app=j.app AND t.status='draft' AND t.orchestrator_needed=1))`
 
 const jobColumns = `j.id, j.app, j.document_path, j.summary, j.status, j.claimed_by, j.claimed_at,
-	j.lease_until, j.error, j.finished_at, j.created_at`
+	j.lease_until, j.error, j.finished_at, j.skipped_edges, j.created_at`
 
 // addOrchestrateColumns gives orchestrate_jobs its status and lease. It runs at every Open and
 // changes nothing the second time.
@@ -40,6 +41,7 @@ func (s *Store) addOrchestrateColumns() error {
 		{"lease_until", "INTEGER"},
 		{"error", "TEXT NOT NULL DEFAULT ''"},
 		{"finished_at", "INTEGER"},
+		{"skipped_edges", "TEXT NOT NULL DEFAULT ''"}, // JSON []model.SkippedEdge
 	} {
 		if cols[c.name] {
 			continue
@@ -208,6 +210,19 @@ func (s *Store) RetryOrchestrateJob(id int64) (model.OrchestrateJob, error) {
 	return s.GetOrchestrateJob(id)
 }
 
+// recordSkippedEdges keeps on the job the edges its pass suggested and the server left out.
+func (s *Store) recordSkippedEdges(id int64, skipped []model.SkippedEdge) error {
+	if id == 0 || len(skipped) == 0 {
+		return nil
+	}
+	b, err := json.Marshal(skipped)
+	if err != nil {
+		return err
+	}
+	_, err = s.db.Exec(`UPDATE orchestrate_jobs SET skipped_edges=? WHERE id=?`, string(b), id)
+	return err
+}
+
 // GetOrchestrateJob returns one job, or ErrNotFound.
 func (s *Store) GetOrchestrateJob(id int64) (model.OrchestrateJob, error) {
 	jobs, err := s.queryJobs(`WHERE j.id=?`, id)
@@ -257,11 +272,17 @@ func (s *Store) queryJobs(where string, args ...any) ([]model.OrchestrateJob, er
 	for rows.Next() {
 		var j model.OrchestrateJob
 		var claimed, lease, finished sql.NullInt64
+		var skipped string
 		var created int64
 		if err := rows.Scan(&j.ID, &j.App, &j.DocumentPath, &j.Summary, &j.Status, &j.ClaimedBy, &claimed,
-			&lease, &j.Error, &finished, &created); err != nil {
+			&lease, &j.Error, &finished, &skipped, &created); err != nil {
 			return nil, err
 		}
+		if skipped != "" {
+			if err := json.Unmarshal([]byte(skipped), &j.SkippedEdges); err != nil {
+				return nil, fmt.Errorf("orchestrate job %d: skipped_edges: %w", j.ID, err)
+			}
+		}
 		j.ClaimedAt, j.LeaseUntil, j.FinishedAt = millis(claimed), millis(lease), millis(finished)
 		j.CreatedAt = time.UnixMilli(created)
 		out = append(out, j)
```

- [ ] **Step 5: Check each edge before adding it**

```diff
diff --git a/internal/store/projects.go b/internal/store/projects.go
--- a/internal/store/projects.go
+++ b/internal/store/projects.go
@@ -4,6 +4,7 @@ import (
 	"database/sql"
 	"errors"
 	"fmt"
+	"slices"
 	"strings"
 	"time"
 
@@ -214,7 +215,7 @@ type pass struct {
 
 func newPass(s *Store, app string) *pass {
 	return &pass{s: s, app: app, taskIDs: map[string]int64{},
-		res: model.SuggestionsResult{Tasks: []model.Task{}, Dependencies: []model.Dependency{}}}
+		res: model.SuggestionsResult{Tasks: []model.Task{}, Dependencies: []model.Dependency{}, SkippedEdges: []model.SkippedEdge{}}}
 }
 
 // addTask creates one suggested task.
@@ -232,31 +233,105 @@ func (p *pass) addTask(st model.SuggestedTask) error {
 	return nil
 }
 
-// addSuggestedEdge resolves the edge's client_ids and adds it, leaving out one that would
-// close a cycle.
+// addSuggestedEdge resolves the edge's client_ids and adds it, or records why it can't.
 func (p *pass) addSuggestedEdge(e model.SuggestedEdge) error {
+	if e.FromKind == "" {
+		e.FromKind = model.DepKindTask
+	}
 	if e.FromClientID != "" {
 		e.FromID = p.taskIDs[e.FromClientID]
 	}
 	if e.ToClientID != "" {
 		e.ToID = p.taskIDs[e.ToClientID]
 	}
-	if e.FromID == 0 || e.ToID == 0 {
+	why, err := p.edgeProblem(e)
+	if err != nil {
+		return err
+	}
+	if why != "" {
+		p.skip(e, why)
 		return nil
 	}
 	return p.addEdge(e, model.DepSourceOrchestrator)
 }
 
+// addPlanEdge makes an execute task wait for the task that writes its plan, if the
+// orchestrator's own edges don't already.
+func (p *pass) addPlanEdge(st model.SuggestedTask) error {
+	if st.PlanClientID == "" {
+		return nil
+	}
+	from, to := p.taskIDs[st.PlanClientID], p.taskIDs[st.ClientID]
+	for _, d := range p.res.Dependencies {
+		if d.DepKind == model.DepKindTask && d.DepID == from && d.TaskID == to {
+			return nil
+		}
+	}
+	return p.addSuggestedEdge(model.SuggestedEdge{
+		FromKind: model.DepKindTask, FromClientID: st.PlanClientID, ToClientID: st.ClientID,
+		Reason: "Executes the plan this task writes",
+	})
+}
+
+// edgeProblem says why a suggested edge must not be added, or "". Cycles and missing
+// questions are left to AddDependency.
+func (p *pass) edgeProblem(e model.SuggestedEdge) (string, error) {
+	if e.FromID == 0 || e.ToID == 0 {
+		return "an end of the edge is not a task of this pass or an existing id", nil
+	}
+	to, err := p.s.GetTask(e.ToID)
+	if errors.Is(err, ErrNotFound) {
+		return fmt.Sprintf("there is no task %d", e.ToID), nil
+	}
+	if err != nil {
+		return "", err
+	}
+	if to.App != p.app {
+		return fmt.Sprintf("task %d belongs to %s", to.ID, to.App), nil
+	}
+	if !canStillWait(to) {
+		return fmt.Sprintf("task %d is %s: only a draft or queued task can be made to wait", to.ID, to.Status), nil
+	}
+	if e.FromKind != model.DepKindTask {
+		return "", nil
+	}
+	from, err := p.s.GetTask(e.FromID)
+	if errors.Is(err, ErrNotFound) {
+		return fmt.Sprintf("there is no task %d", e.FromID), nil
+	}
+	if err != nil {
+		return "", err
+	}
+	if from.Status == model.TaskStatusCancelled {
+		return fmt.Sprintf("task %d is cancelled: nothing can wait for it", from.ID), nil
+	}
+	return "", nil
+}
+
+// canStillWait reports whether a task can be given something new to wait for: it must not
+// have started.
+func canStillWait(t model.Task) bool {
+	return t.Status == model.TaskStatusDraft || t.Status == model.TaskStatusQueued
+}
+
+// addEdge adds an edge whose ids are resolved. One that can't be added is recorded, not an error.
 func (p *pass) addEdge(e model.SuggestedEdge, source string) error {
 	dep, err := p.s.AddDependency(e.ToID, model.AddDependencyRequest{
 		DepKind: e.FromKind, DepID: e.FromID, Source: source, Reason: e.Reason,
 	})
-	if errors.Is(err, ErrCycle) {
+	switch {
+	case errors.Is(err, ErrCycle), errors.Is(err, ErrNotFound), errors.Is(err, ErrInvalidTask):
+		p.skip(e, err.Error())
 		return nil
-	}
-	if err != nil {
+	case err != nil:
 		return err
 	}
-	p.res.Dependencies = append(p.res.Dependencies, dep)
+	if !slices.ContainsFunc(p.res.Dependencies, func(d model.Dependency) bool { return d.ID == dep.ID }) {
+		p.res.Dependencies = append(p.res.Dependencies, dep)
+	}
 	return nil
 }
+
+func (p *pass) skip(e model.SuggestedEdge, why string) {
+	p.res.SkippedEdges = append(p.res.SkippedEdges, model.SkippedEdge{SuggestedEdge: e, Why: why})
+}
```

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -637,6 +637,14 @@ func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.Sugge
 			return p.res, err
 		}
 	}
+	for _, st := range req.NewTasks {
+		if err := p.addPlanEdge(st); err != nil {
+			return p.res, err
+		}
+	}
+	if err := s.recordSkippedEdges(req.JobID, p.res.SkippedEdges); err != nil {
+		return p.res, err
+	}
 	if err := s.settleDrafts(app, ""); err != nil {
 		return p.res, err
 	}
```

- [ ] **Step 6: Run the tests**

Run: `gofmt -l internal cmd; go vet ./... && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then every package `ok`.

- [ ] **Step 7: Commit**

```bash
git add internal
git commit -m "Skip and record suggested edges into work that has started" -m "A task that is running or merged cannot wait for anything new. The edges left out are kept on the orchestrate job with the reason." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: Place each new task in a project

**Files:**
- Modify: `internal/model/model.go`, `internal/store/projects.go`, `internal/store/tasks.go`
- Test: `internal/store/placement_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/store/placement_test.go`:

```go
// placementFixture has one project of each state a placement can meet.
type placementFixture struct {
	s                        *Store
	live, finished, shipping model.Project
	started, waiting         model.Task // in live: running, and draft
	merged                   model.Task // in finished
}

func newPlacementFixture(t *testing.T) placementFixture {
	t.Helper()
	s, _ := newStore(t)
	f := placementFixture{s: s, live: newProject(t, s, "claudio", "Live"),
		finished: newProject(t, s, "claudio", "M7"), shipping: newProject(t, s, "claudio", "Shipping")}
	f.started = addTask(t, s, model.CreateTaskRequest{Title: "started", ProjectID: &f.live.ID})
	f.waiting = addTask(t, s, model.CreateTaskRequest{Title: "waiting", ProjectID: &f.live.ID})
	setStatus(t, s, f.started.ID, model.TaskStatusRunning)
	f.merged = addTask(t, s, model.CreateTaskRequest{Title: "merged", ProjectID: &f.finished.ID})
	setStatus(t, s, f.merged.ID, model.TaskStatusDone)
	// Work added by hand after the final task started: active, but too late to join.
	addTask(t, s, model.CreateTaskRequest{Title: "late", ProjectID: &f.shipping.ID})
	final := addTask(t, s, model.CreateTaskRequest{Title: "ship", ProjectID: &f.shipping.ID, Kind: model.TaskKindDeploy})
	setStatus(t, s, final.ID, model.TaskStatusRunning)
	return f
}

func TestPlacementModes(t *testing.T) {
	const newTask = "new" // stands for the new task's id in from and to
	for _, tc := range []struct {
		name   string
		place  func(f placementFixture) *model.Placement
		edge   func(f placementFixture) *model.SuggestedEdge
		joins  func(f placementFixture) int64 // 0 when it starts a project
		title  string                         // of the project it starts
		linked func(f placementFixture) int64 // 0 when that project is not a follow-up
	}{
		{name: "independent starts a project",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: " M8 ", Reason: "new"}
			}, title: "M8"},
		{name: "independent without a title takes the task's",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementIndependent, Reason: "new"}
			}, title: "New task"},
		{name: "dependency joins, and unstarted work waits for it",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementDependency, ProjectID: &f.live.ID, Reason: "Live needs it"}
			},
			edge: func(f placementFixture) *model.SuggestedEdge {
				return &model.SuggestedEdge{FromKind: "task", FromClientID: newTask, ToID: f.waiting.ID, Reason: "needs it"}
			},
			joins: func(f placementFixture) int64 { return f.live.ID }},
		{name: "dependency on a finished project starts a linked one",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementDependency, ProjectID: &f.finished.ID, Reason: "finished meanwhile"}
			}, title: "Follow-up to M7", linked: func(f placementFixture) int64 { return f.finished.ID }},
		{name: "follow-up joins, and waits for started work",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &f.live.ID, Reason: "extends Live"}
			},
			edge: func(f placementFixture) *model.SuggestedEdge {
				return &model.SuggestedEdge{FromKind: "task", FromID: f.started.ID, ToClientID: newTask, Reason: "after it"}
			},
			joins: func(f placementFixture) int64 { return f.live.ID }},
		{name: "follow-up to a finished project starts a linked one",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "M7 fixes", LinkedProjectID: &f.finished.ID, Reason: "M7 is done"}
			},
			edge: func(f placementFixture) *model.SuggestedEdge {
				return &model.SuggestedEdge{FromKind: "task", FromID: f.merged.ID, ToClientID: newTask, Reason: "after it"}
			},
			title: "M7 fixes", linked: func(f placementFixture) int64 { return f.finished.ID }},
		{name: "follow-up that names a finished project as project_id",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &f.finished.ID, Reason: "finished meanwhile"}
			}, title: "Follow-up to M7", linked: func(f placementFixture) int64 { return f.finished.ID }},
		{name: "follow-up linked to a project that is not finished joins it",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "More", LinkedProjectID: &f.live.ID, Reason: "stale graph"}
			}, joins: func(f placementFixture) int64 { return f.live.ID }},
		{name: "a project whose final task has started counts as finished",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &f.shipping.ID, Reason: "too late to join"}
			}, title: "Follow-up to Shipping", linked: func(f placementFixture) int64 { return f.shipping.ID }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPlacementFixture(t)
			req := model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
				{ClientID: newTask, Title: "New task", Prompt: "do it", Placement: tc.place(f)},
			}}
			if tc.edge != nil {
				req.Edges = []model.SuggestedEdge{*tc.edge(f)}
			}
			before, _ := f.s.ListProjects("claudio")
			res, err := f.s.ApplySuggestions("claudio", req)
			if err != nil || len(res.SkippedEdges) != 0 {
				t.Fatalf("%+v, %v", res, err)
			}
			task := res.Tasks[0]
			if task.ProjectID == nil {
				t.Fatalf("no project: %+v", task)
			}
			if tc.edge != nil {
				e := req.Edges[0]
				if e.FromClientID == newTask {
					e.FromID = task.ID
				} else {
					e.ToID = task.ID
				}
				if _, ok := waitsOn(t, f.s, e.ToID)[e.FromID]; !ok {
					t.Errorf("task %d should wait for task %d", e.ToID, e.FromID)
				}
			}
			after, _ := f.s.ListProjects("claudio")
			if tc.joins != nil {
				if *task.ProjectID != tc.joins(f) || len(after) != len(before) || len(res.Projects) != 0 {
					t.Fatalf("want it in project %d and no new project, got %+v, new %+v", tc.joins(f), task, res.Projects)
				}
				return
			}
			if len(after) != len(before)+1 || len(res.Projects) != 1 || res.Projects[0].ID != *task.ProjectID {
				t.Fatalf("want one new project holding the task, got %+v, task %+v", res.Projects, task)
			}
			p := res.Projects[0]
			var linked int64
			if p.LinkedProjectID != nil {
				linked = *p.LinkedProjectID
			}
			var want int64
			if tc.linked != nil {
				want = tc.linked(f)
			}
			if p.Title != tc.title || linked != want || p.Status != model.ProjectStatusDraft {
				t.Fatalf("project %+v, want title %q linked to %d", p, tc.title, want)
			}
		})
	}
}

func TestTasksOfOnePassShareTheProjectsTheyStart(t *testing.T) {
	s, _ := newStore(t)
	place := func(title string) *model.Placement {
		return &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: title, Reason: "new"}
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		Project: &model.SuggestedProject{Title: "M8", SpecPath: "docs/m8.md"},
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a", Placement: place("M8")},
			{ClientID: "b", Title: "B", Prompt: "b"}, // no placement: the spec's project
			{ClientID: "c", Title: "C", Prompt: "c", Placement: place("")},
			{ClientID: "d", Title: "D", Prompt: "d", Placement: place("Other")},
			{ClientID: "e", Title: "E", Prompt: "e", Placement: place("Other")},
		},
	})
	if err != nil || len(res.Projects) != 2 {
		t.Fatalf("%+v, %v", res.Projects, err)
	}
	spec, other := res.Projects[0], res.Projects[1]
	if spec.Title != "M8" || spec.SpecPath != "docs/m8.md" || other.Title != "Other" || other.SpecPath != "" {
		t.Fatalf("projects: %+v", res.Projects)
	}
	for i, want := range []int64{spec.ID, spec.ID, spec.ID, other.ID, other.ID} {
		if got := res.Tasks[i].ProjectID; got == nil || *got != want {
			t.Errorf("task %s is in project %v, want %d", res.Tasks[i].Title, got, want)
		}
	}
}

func TestBadPlacementsRejectThePass(t *testing.T) {
	s, _ := newStore(t)
	theirs := newProject(t, s, "mema", "Theirs")
	missing := int64(999)
	for name, pl := range map[string]model.Placement{
		"unknown mode":          {Mode: "sideways"},
		"no mode":               {},
		"dependency on nothing": {Mode: model.PlacementDependency},
		"follow-up to nothing":  {Mode: model.PlacementFollowUp, NewProjectTitle: "X"},
		"no such project":       {Mode: model.PlacementFollowUp, ProjectID: &missing},
		"another app's project": {Mode: model.PlacementDependency, ProjectID: &theirs.ID},
	} {
		_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
			Project:  &model.SuggestedProject{Title: "Spec"},
			NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a", Placement: &pl}},
		})
		if !errors.Is(err, ErrInvalidTask) {
			t.Errorf("%s: want ErrInvalidTask, got %v", name, err)
		}
	}
	if ps, _ := s.ListProjects("claudio"); len(ps) != 0 {
		t.Fatalf("rejected passes left projects behind: %+v", ps)
	}
}

func TestASpecThatFollowsUpAFinishedProjectIsLinkedToIt(t *testing.T) {
	f := newPlacementFixture(t)
	res, err := f.s.ApplySuggestions("claudio", model.SuggestionsRequest{
		Project: &model.SuggestedProject{Title: "M8", SpecPath: "docs/m8.md"},
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a",
			Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "M8", LinkedProjectID: &f.finished.ID, Reason: "extends M7"}}},
	})
	if err != nil || len(res.Projects) != 1 {
		t.Fatalf("%+v, %v", res.Projects, err)
	}
	if p := res.Projects[0]; p.SpecPath != "docs/m8.md" || p.LinkedProjectID == nil || *p.LinkedProjectID != f.finished.ID {
		t.Fatalf("project: %+v", p)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: build failure, `res.Projects undefined`.

- [ ] **Step 3: Return the projects a pass started**

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -358,6 +358,7 @@ type SuggestionsRequest struct {
 // SuggestionsResult is what one orchestrator pass added, and the response of
 // POST /api/apps/{app}/suggestions.
 type SuggestionsResult struct {
+	Projects     []Project     `json:"projects"` // the projects the pass started
 	Tasks        []Task        `json:"tasks"`
 	Dependencies []Dependency  `json:"dependencies"`
 	SkippedEdges []SkippedEdge `json:"skipped_edges"`
```

- [ ] **Step 4: Find or start each task's project**

```diff
diff --git a/internal/store/projects.go b/internal/store/projects.go
--- a/internal/store/projects.go
+++ b/internal/store/projects.go
@@ -4,6 +4,7 @@ import (
 	"database/sql"
 	"errors"
 	"fmt"
+	"maps"
 	"slices"
 	"strings"
 	"time"
@@ -205,23 +206,143 @@ func (s *Store) queryProjects(where string, args ...any) ([]model.Project, error
 	return out, rows.Err()
 }
 
+// finalTask returns a project's final (deploy) task, or nil when it has none that is live.
+func (s *Store) finalTask(projectID int64) (*model.Task, error) {
+	ts, err := s.queryTasks(`WHERE t.project_id=? AND t.kind='deploy' AND t.status!='cancelled' ORDER BY t.id ASC LIMIT 1`, projectID)
+	if err != nil || len(ts) == 0 {
+		return nil, err
+	}
+	return &ts[0], nil
+}
+
+// canStillJoin reports whether a task can be added to a project: it is not done, and its
+// final task has not started, so that task can still be made to wait for the new one.
+func (s *Store) canStillJoin(projectID int64) (bool, error) {
+	proj, err := s.GetProject(projectID)
+	if err != nil || proj.Status == model.ProjectStatusDone {
+		return false, err
+	}
+	final, err := s.finalTask(projectID)
+	if err != nil {
+		return false, err
+	}
+	return final == nil || canStillWait(*final), nil
+}
+
 // pass is one orchestrator pass being applied. Its Store is bound to the pass's transaction.
 type pass struct {
-	s       *Store
-	app     string
-	taskIDs map[string]int64 // client_id of a suggested task -> its id
-	res     model.SuggestionsResult
+	s           *Store
+	app         string
+	taskIDs     map[string]int64 // client_id of a suggested task -> its id
+	started     map[string]int64 // title of a project this pass started -> its id
+	specProject *int64           // the project the request's spec turned into, if it has one
+	res         model.SuggestionsResult
 }
 
 func newPass(s *Store, app string) *pass {
-	return &pass{s: s, app: app, taskIDs: map[string]int64{},
-		res: model.SuggestionsResult{Tasks: []model.Task{}, Dependencies: []model.Dependency{}, SkippedEdges: []model.SkippedEdge{}}}
+	return &pass{s: s, app: app, taskIDs: map[string]int64{}, started: map[string]int64{},
+		res: model.SuggestionsResult{Projects: []model.Project{}, Tasks: []model.Task{}, Dependencies: []model.Dependency{}, SkippedEdges: []model.SkippedEdge{}}}
 }
 
-// addTask creates one suggested task.
+// startSpecProject starts the project that an approved spec turns into.
+func (p *pass) startSpecProject(sp model.SuggestedProject) error {
+	id, err := p.startProject(model.CreateProjectRequest{Title: sp.Title, SpecPath: sp.SpecPath})
+	p.specProject = id
+	return err
+}
+
+// startProject starts a project, or returns the one this pass already started under that title.
+func (p *pass) startProject(req model.CreateProjectRequest) (*int64, error) {
+	req.App = p.app
+	title := strings.TrimSpace(req.Title)
+	if id, ok := p.started[title]; ok {
+		if req.LinkedProjectID != nil { // a spec that follows up a finished project
+			if _, err := p.s.db.Exec(`UPDATE projects SET linked_project_id=? WHERE id=? AND linked_project_id IS NULL`,
+				*req.LinkedProjectID, id); err != nil {
+				return nil, err
+			}
+		}
+		return &id, nil
+	}
+	proj, err := p.s.CreateProject(req)
+	if err != nil {
+		return nil, err
+	}
+	p.started[title] = proj.ID
+	return &proj.ID, nil
+}
+
+// place returns the project a suggested task belongs to, starting it when needed. It is nil
+// for a task without a placement in a pass without a spec: an old runner's suggestions.
+func (p *pass) place(st model.SuggestedTask) (*int64, error) {
+	pl := st.Placement
+	if pl == nil {
+		return p.specProject, nil
+	}
+	title := strings.TrimSpace(pl.NewProjectTitle)
+	switch pl.Mode {
+	case model.PlacementIndependent:
+		if title == "" && p.specProject != nil {
+			return p.specProject, nil
+		}
+		if title == "" {
+			title = strings.TrimSpace(st.Title)
+		}
+		if title == "" {
+			title = defaultTitle(st.Prompt)
+		}
+		return p.startProject(model.CreateProjectRequest{Title: title})
+	case model.PlacementDependency, model.PlacementFollowUp:
+		target := pl.ProjectID
+		if target == nil {
+			target = pl.LinkedProjectID
+		}
+		if target == nil {
+			return nil, fmt.Errorf("%w: a %s placement needs project_id or linked_project_id", ErrInvalidTask, pl.Mode)
+		}
+		if err := p.s.checkProjectInApp(*target, p.app); err != nil {
+			return nil, fmt.Errorf("%w: placement: %v", ErrInvalidTask, err)
+		}
+		open, err := p.s.canStillJoin(*target)
+		if err != nil {
+			return nil, err
+		}
+		if open {
+			return target, nil
+		}
+		if title == "" {
+			old, err := p.s.GetProject(*target)
+			if err != nil {
+				return nil, err
+			}
+			title = "Follow-up to " + old.Title
+		}
+		return p.startProject(model.CreateProjectRequest{Title: title, LinkedProjectID: target})
+	}
+	return nil, fmt.Errorf("%w: placement mode must be independent, dependency or follow_up, got %q", ErrInvalidTask, pl.Mode)
+}
+
+// loadProjects fills in the projects the pass started, as they are now that it is applied.
+func (p *pass) loadProjects() error {
+	ids := slices.Sorted(maps.Values(p.started))
+	for _, id := range ids {
+		proj, err := p.s.GetProject(id)
+		if err != nil {
+			return err
+		}
+		p.res.Projects = append(p.res.Projects, proj)
+	}
+	return nil
+}
+
+// addTask creates one suggested task in its project.
 func (p *pass) addTask(st model.SuggestedTask) error {
+	projectID, err := p.place(st)
+	if err != nil {
+		return fmt.Errorf("new task %q: %w", st.ClientID, err)
+	}
 	t, err := p.s.insertTask(model.CreateTaskRequest{
-		App: p.app, Title: st.Title, Prompt: st.Prompt, Kind: st.Kind, PlanPath: st.PlanPath,
+		App: p.app, ProjectID: projectID, Title: st.Title, Prompt: st.Prompt, Kind: st.Kind, PlanPath: st.PlanPath,
 	}, false)
 	if err != nil {
 		return fmt.Errorf("new task %q: %w", st.ClientID, err)
```

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -616,6 +616,11 @@ func (s *Store) settleDrafts(app, errText string) error {
 // applyPass does the work of ApplySuggestions. It must run inside inTx.
 func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.SuggestionsResult, error) {
 	p := newPass(s, app)
+	if req.Project != nil {
+		if err := p.startSpecProject(*req.Project); err != nil {
+			return p.res, err
+		}
+	}
 	for _, st := range req.NewTasks {
 		if err := p.addTask(st); err != nil {
 			return p.res, err
@@ -645,6 +650,9 @@ func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.Sugge
 	if err := s.recordSkippedEdges(req.JobID, p.res.SkippedEdges); err != nil {
 		return p.res, err
 	}
+	if err := p.loadProjects(); err != nil {
+		return p.res, err
+	}
 	if err := s.settleDrafts(app, ""); err != nil {
 		return p.res, err
 	}
```

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal cmd; go vet ./... && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then every package `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal
git commit -m "Place suggested tasks in projects" -m "Independent tasks start a project; dependencies and follow-ups join one, or start a linked project when it is already finished." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 5: One deploy task per project, always waiting for the rest

**Files:**
- Modify: `internal/store/projects.go`, `internal/store/tasks.go`
- Test: `internal/store/placement_test.go`, `internal/api/projects_test.go`

- [ ] **Step 1: Write the failing tests**

In `internal/store/placement_test.go`, add `"maps"` to the imports, then append:

```go
func deployTasks(t *testing.T, s *Store, projectID int64) []model.Task {
	t.Helper()
	ts, err := s.queryTasks(`WHERE t.project_id=? AND t.kind='deploy' AND t.status!='cancelled' ORDER BY t.id`, projectID)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// checkFinalTask fails unless the project has exactly one live deploy task and it waits on
// exactly the given tasks.
func checkFinalTask(t *testing.T, s *Store, projectID int64, want ...int64) model.Task {
	t.Helper()
	finals := deployTasks(t, s, projectID)
	if len(finals) != 1 {
		t.Fatalf("want one deploy task, got %+v", finals)
	}
	got := slices.Sorted(maps.Keys(waitsOn(t, s, finals[0].ID)))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("the deploy task waits on %v, want %v", got, want)
	}
	return finals[0]
}

func TestANewProjectGetsAFinalTask(t *testing.T) {
	s, _ := newStore(t)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		Project: &model.SuggestedProject{Title: "M8", SpecPath: "docs/m8.md"},
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a"},
			{ClientID: "b", Title: "B", Prompt: "b"},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "b", Reason: "b needs a"}},
	})
	if err != nil || len(res.Tasks) != 3 || len(res.Dependencies) != 3 {
		t.Fatalf("%+v, %v", res, err)
	}
	final := checkFinalTask(t, s, res.Projects[0].ID, res.Tasks[0].ID, res.Tasks[1].ID)
	if final.ID != res.Tasks[2].ID || final.Status != model.TaskStatusDraft || final.OrchestratorNeeded || final.Title != finalTaskTitle {
		t.Fatalf("final task: %+v", final)
	}
	for _, want := range []string{"M8", "docs/m8.md", "ntfy", "complete_task"} {
		if !strings.Contains(final.Prompt, want) {
			t.Errorf("the final task's prompt does not mention %q", want)
		}
	}
}

func TestTheOrchestratorsDeployTaskIsKeptAndASecondOneFolded(t *testing.T) {
	s, _ := newStore(t)
	place := &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "M8", Reason: "new"}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{
			{ClientID: "ship", Title: "Ship it", Prompt: "deploy my way", Kind: model.TaskKindDeploy, Placement: place},
			{ClientID: "a", Title: "A", Prompt: "a", Placement: place},
			{ClientID: "b", Title: "B", Prompt: "b", Placement: place},
			{ClientID: "ship2", Title: "Ship again", Prompt: "twice", Kind: model.TaskKindDeploy, Placement: place},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "ship2", Reason: "ships a"}},
	})
	if err != nil || len(res.Tasks) != 3 || len(res.SkippedEdges) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	final := checkFinalTask(t, s, res.Projects[0].ID, res.Tasks[1].ID, res.Tasks[2].ID)
	if final.Prompt != "deploy my way" || waitsOn(t, s, final.ID)[res.Tasks[1].ID] != "ships a" {
		t.Fatalf("want the first deploy task with the orchestrator's own edge, got %+v", final)
	}
}

func TestTheFinalTaskIsRewiredWhenATaskJoins(t *testing.T) {
	for _, status := range []string{model.TaskStatusDraft, model.TaskStatusQueued, ""} {
		t.Run("final task "+status, func(t *testing.T) { // "": the project has none yet
			s, _ := newStore(t)
			p := newProject(t, s, "claudio", "Live")
			running := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
			dropped := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
			setStatus(t, s, running.ID, model.TaskStatusRunning)
			setStatus(t, s, dropped.ID, model.TaskStatusCancelled)
			var final model.Task
			if status != "" {
				final = addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
				setStatus(t, s, final.ID, status)
			}
			res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
				{ClientID: "a", Title: "A", Prompt: "a", Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: &p.ID, Reason: "Live needs it"}},
			}})
			if err != nil {
				t.Fatal(err)
			}
			got := checkFinalTask(t, s, p.ID, running.ID, res.Tasks[0].ID)
			if status != "" && got.ID != final.ID {
				t.Fatalf("want the existing final task %d, got %d", final.ID, got.ID)
			}
			if reason := waitsOn(t, s, got.ID)[res.Tasks[0].ID]; reason != "Joined as dependency: Live needs it" {
				t.Fatalf("the edge should carry the placement's reason, got %q", reason)
			}
		})
	}
}

func TestNothingInAProjectWaitsForItsFinalTask(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	work := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	final := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a",
			Placement: &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &p.ID, Reason: "after it ships"}}},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromID: final.ID, ToClientID: "a", Reason: "after it ships"}},
	})
	if err != nil || len(res.SkippedEdges) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	checkFinalTask(t, s, p.ID, work.ID, res.Tasks[0].ID)
}

func TestTasksAddedOrCancelledByHandKeepTheFinalTaskWired(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	first := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	if finals := deployTasks(t, s, p.ID); len(finals) != 0 {
		t.Fatalf("only the orchestrator starts a final task, got %+v", finals)
	}
	final := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	second := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	checkFinalTask(t, s, p.ID, first.ID, second.ID)

	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "again", ProjectID: &p.ID, Kind: model.TaskKindDeploy}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for a second final task, got %v", err)
	}

	cancelled, draft, queued := model.TaskStatusCancelled, model.TaskStatusDraft, model.TaskStatusQueued
	s.UpdateTask(second.ID, model.UpdateTaskRequest{Status: &cancelled})
	checkFinalTask(t, s, p.ID, first.ID)
	s.UpdateTask(second.ID, model.UpdateTaskRequest{Status: &draft})
	checkFinalTask(t, s, p.ID, first.ID, second.ID)

	// A cancelled task no longer holds the final task back.
	s.UpdateTask(second.ID, model.UpdateTaskRequest{Status: &cancelled})
	s.UpdateTask(final.ID, model.UpdateTaskRequest{Status: &queued})
	if ready, _ := s.NextReadyTask(); ready != nil {
		t.Fatalf("the final task must wait for task %d, got %+v", first.ID, ready)
	}
	setStatus(t, s, first.ID, model.TaskStatusDone)
	if ready, _ := s.NextReadyTask(); ready == nil || ready.ID != final.ID {
		t.Fatalf("want the final task ready, got %+v", ready)
	}
}
```

The API's contract test now also gets the deploy task:

```diff
diff --git a/internal/api/projects_test.go b/internal/api/projects_test.go
--- a/internal/api/projects_test.go
+++ b/internal/api/projects_test.go
@@ -75,7 +75,7 @@ func TestProjectRoutes(t *testing.T) {
 	}
 }
 
-// The server accepts the whole suggestions contract. Applying placement is a later plan.
+// The server accepts the whole suggestions contract.
 func TestSuggestionsAcceptPlacementFields(t *testing.T) {
 	srv := newServer(t)
 	resp, err := http.Post(srv.URL+"/api/apps/claudio/suggestions", "application/json", strings.NewReader(`{
@@ -98,7 +98,7 @@ func TestSuggestionsAcceptPlacementFields(t *testing.T) {
 	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
 		t.Fatal(err)
 	}
-	if resp.StatusCode != 200 || len(out.Tasks) != 2 || len(out.Dependencies) != 1 {
+	if resp.StatusCode != 200 || len(out.Tasks) != 3 || len(out.Dependencies) != 3 { // plus the deploy task, which waits for both
 		t.Fatalf("status %d, %+v", resp.StatusCode, out)
 	}
 }
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: build failure, `undefined: finalTaskTitle`.

- [ ] **Step 3: Create, fold and wire the final task**

```diff
diff --git a/internal/store/projects.go b/internal/store/projects.go
--- a/internal/store/projects.go
+++ b/internal/store/projects.go
@@ -215,6 +215,64 @@ func (s *Store) finalTask(projectID int64) (*model.Task, error) {
 	return &ts[0], nil
 }
 
+const finalTaskTitle = "Integrate, deploy and notify"
+
+// finalTaskPrompt is the prompt of a final task the orchestrator left out.
+func finalTaskPrompt(p model.Project) string {
+	spec := ""
+	if p.SpecPath != "" {
+		spec = " Its spec is " + p.SpecPath + "."
+	}
+	return fmt.Sprintf(`Final task of the project %q in the app %s.%s Every other task of the project is merged into main, and this branch starts from it.
+
+1. Run the app's tests and checks. Fix trivial integration breaks and commit them; for anything bigger, use ask_question.
+2. Deploy the app the way it ships: read its README, CLAUDE.md and scripts (for example the deploy-ios skill or ./deploy for an iOS app, ./activate and ./serve for a server, git-sync for the macmini). Start or restart its servers and check that they answer.
+3. Send an ntfy notification (the ntfy skill) that says what is new and how to try it.
+
+You run unattended in your own worktree and the runner merges it: commit and leave a clean tree, do not merge, do not run finishing-a-development-branch, and do not call orchestrate_app or orchestrate_project. When you are done, call complete_task with a summary of what is new and how to try it.`,
+		p.Title, p.App, spec)
+}
+
+// wireFinalTask makes a project's final task wait for every other task of the project that is
+// not cancelled, and for no cancelled one. It does nothing when there is no final task, or
+// once it has started. reasons, by task id, explains the new edges. An edge that would close
+// a cycle is returned in cyclic.
+func (s *Store) wireFinalTask(projectID int64, reasons map[int64]string) (added []model.Dependency, cyclic []model.SkippedEdge, err error) {
+	final, err := s.finalTask(projectID)
+	if err != nil || final == nil || !canStillWait(*final) {
+		return nil, nil, err
+	}
+	if _, err := s.db.Exec(`DELETE FROM task_dependencies WHERE task_id=? AND dep_kind='task'
+		AND dep_id IN (SELECT id FROM tasks WHERE project_id=? AND status='cancelled')`, final.ID, projectID); err != nil {
+		return nil, nil, err
+	}
+	missing, err := s.queryTasks(`WHERE t.project_id=? AND t.id!=? AND t.status!='cancelled'
+		AND NOT EXISTS (SELECT 1 FROM task_dependencies d WHERE d.task_id=? AND d.dep_kind='task' AND d.dep_id=t.id)
+		ORDER BY t.id ASC`, projectID, final.ID, final.ID)
+	if err != nil {
+		return nil, nil, err
+	}
+	for _, t := range missing {
+		reason := reasons[t.ID]
+		if reason == "" {
+			reason = "The final task waits for the rest of the project"
+		}
+		dep, err := s.AddDependency(final.ID, model.AddDependencyRequest{
+			DepKind: model.DepKindTask, DepID: t.ID, Source: model.DepSourceOrchestrator, Reason: reason,
+		})
+		if errors.Is(err, ErrCycle) {
+			cyclic = append(cyclic, model.SkippedEdge{Why: err.Error(), SuggestedEdge: model.SuggestedEdge{
+				FromKind: model.DepKindTask, FromID: t.ID, ToID: final.ID, Reason: reason}})
+			continue
+		}
+		if err != nil {
+			return nil, nil, err
+		}
+		added = append(added, dep)
+	}
+	return added, cyclic, nil
+}
+
 // canStillJoin reports whether a task can be added to a project: it is not done, and its
 // final task has not started, so that task can still be made to wait for the new one.
 func (s *Store) canStillJoin(projectID int64) (bool, error) {
@@ -236,11 +294,13 @@ type pass struct {
 	taskIDs     map[string]int64 // client_id of a suggested task -> its id
 	started     map[string]int64 // title of a project this pass started -> its id
 	specProject *int64           // the project the request's spec turned into, if it has one
+	joined      []int64          // projects that got a task, in order
+	reasons     map[int64]string // new task -> why it was placed where it is
 	res         model.SuggestionsResult
 }
 
 func newPass(s *Store, app string) *pass {
-	return &pass{s: s, app: app, taskIDs: map[string]int64{}, started: map[string]int64{},
+	return &pass{s: s, app: app, taskIDs: map[string]int64{}, started: map[string]int64{}, reasons: map[int64]string{},
 		res: model.SuggestionsResult{Projects: []model.Project{}, Tasks: []model.Task{}, Dependencies: []model.Dependency{}, SkippedEdges: []model.SkippedEdge{}}}
 }
 
@@ -341,6 +401,21 @@ func (p *pass) addTask(st model.SuggestedTask) error {
 	if err != nil {
 		return fmt.Errorf("new task %q: %w", st.ClientID, err)
 	}
+	if projectID != nil && !slices.Contains(p.joined, *projectID) {
+		p.joined = append(p.joined, *projectID)
+	}
+	if projectID != nil && st.Kind == model.TaskKindDeploy {
+		final, err := p.s.finalTask(*projectID)
+		if err != nil {
+			return err
+		}
+		if final != nil { // a project has one final task: this one is folded into it
+			if st.ClientID != "" {
+				p.taskIDs[st.ClientID] = final.ID
+			}
+			return nil
+		}
+	}
 	t, err := p.s.insertTask(model.CreateTaskRequest{
 		App: p.app, ProjectID: projectID, Title: st.Title, Prompt: st.Prompt, Kind: st.Kind, PlanPath: st.PlanPath,
 	}, false)
@@ -350,10 +425,44 @@ func (p *pass) addTask(st model.SuggestedTask) error {
 	if st.ClientID != "" {
 		p.taskIDs[st.ClientID] = t.ID
 	}
+	if st.Placement != nil && strings.TrimSpace(st.Placement.Reason) != "" {
+		p.reasons[t.ID] = "Joined as " + st.Placement.Mode + ": " + strings.TrimSpace(st.Placement.Reason)
+	}
 	p.res.Tasks = append(p.res.Tasks, t)
 	return nil
 }
 
+// wireFinalTasks gives every project that got a task its final task, and makes that task wait
+// for all the others.
+func (p *pass) wireFinalTasks() error {
+	for _, id := range p.joined {
+		final, err := p.s.finalTask(id)
+		if err != nil {
+			return err
+		}
+		if final == nil {
+			proj, err := p.s.GetProject(id)
+			if err != nil {
+				return err
+			}
+			t, err := p.s.insertTask(model.CreateTaskRequest{
+				App: p.app, ProjectID: &id, Kind: model.TaskKindDeploy, Title: finalTaskTitle, Prompt: finalTaskPrompt(proj),
+			}, false)
+			if err != nil {
+				return err
+			}
+			p.res.Tasks = append(p.res.Tasks, t)
+		}
+		added, cyclic, err := p.s.wireFinalTask(id, p.reasons)
+		if err != nil {
+			return err
+		}
+		p.res.Dependencies = append(p.res.Dependencies, added...)
+		p.res.SkippedEdges = append(p.res.SkippedEdges, cyclic...)
+	}
+	return nil
+}
+
 // addSuggestedEdge resolves the edge's client_ids and adds it, or records why it can't.
 func (p *pass) addSuggestedEdge(e model.SuggestedEdge) error {
 	if e.FromKind == "" {
@@ -426,6 +535,9 @@ func (p *pass) edgeProblem(e model.SuggestedEdge) (string, error) {
 	if from.Status == model.TaskStatusCancelled {
 		return fmt.Sprintf("task %d is cancelled: nothing can wait for it", from.ID), nil
 	}
+	if from.Kind == model.TaskKindDeploy && from.ProjectID != nil && to.ProjectID != nil && *from.ProjectID == *to.ProjectID {
+		return fmt.Sprintf("task %d is the project's final task: the project's other tasks come before it", from.ID), nil
+	}
 	return "", nil
 }
```

- [ ] **Step 4: Wire it after a pass, and when a task is added or cancelled by hand**

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -172,7 +172,11 @@ func (s *Store) CreateTask(req model.CreateTaskRequest) (model.Task, error) {
 		if err := tx.queueForApp(task.App); err != nil {
 			return fmt.Errorf("queue orchestrator for task %d: %w", task.ID, err)
 		}
-		return nil
+		if task.ProjectID == nil {
+			return nil
+		}
+		_, _, err = tx.wireFinalTask(*task.ProjectID, nil)
+		return err
 	})
 	if err != nil {
 		return model.Task{}, err
@@ -204,6 +208,15 @@ func (s *Store) insertTask(req model.CreateTaskRequest, needsOrchestrator bool)
 		if err := s.checkProjectInApp(*req.ProjectID, req.App); err != nil {
 			return model.Task{}, fmt.Errorf("%w: project_id: %v", ErrInvalidTask, err)
 		}
+		if req.Kind == model.TaskKindDeploy {
+			final, err := s.finalTask(*req.ProjectID)
+			if err != nil {
+				return model.Task{}, err
+			}
+			if final != nil {
+				return model.Task{}, fmt.Errorf("%w: project %d already has a deploy task, %d", ErrInvalidTask, *req.ProjectID, final.ID)
+			}
+		}
 	}
 	now := s.Now().UnixMilli()
 	res, err := s.db.Exec(`INSERT INTO tasks(app, project_id, kind, plan_path, title, prompt, status, orchestrator_needed, created_at)
@@ -294,6 +307,12 @@ func (s *Store) UpdateTask(id int64, req model.UpdateTaskRequest) (model.Task, e
 	if err != nil {
 		return model.Task{}, err
 	}
+	if cur.ProjectID != nil && (status == model.TaskStatusCancelled) != (cur.Status == model.TaskStatusCancelled) {
+		// The project's final task waits for everything that is not cancelled.
+		if _, _, err := s.wireFinalTask(*cur.ProjectID, nil); err != nil {
+			return model.Task{}, err
+		}
+	}
 	return s.GetTask(id)
 }
 
@@ -647,6 +666,9 @@ func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.Sugge
 			return p.res, err
 		}
 	}
+	if err := p.wireFinalTasks(); err != nil {
+		return p.res, err
+	}
 	if err := s.recordSkippedEdges(req.JobID, p.res.SkippedEdges); err != nil {
 		return p.res, err
 	}
```

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal cmd; go vet ./... && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then every package `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal
git commit -m "Keep one deploy task per project, wired to all its work" -m "The deploy task must run last, so it is re-wired whenever a task joins the project or is cancelled." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 6: Replaced drafts, and drafts the pass did not place

**Files:**
- Modify: `internal/store/projects.go`, `internal/store/tasks.go`
- Test: `internal/store/placement_test.go`

- [ ] **Step 1: Write the failing tests**

In `internal/store/placement_test.go`, add `"time"` to the imports, then append:

```go
func TestAReplacedDraftHandsOverItsEdges(t *testing.T) {
	s, _ := newStore(t)
	before, after := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	draft := addTask(t, s, model.CreateTaskRequest{})
	for _, e := range []struct{ from, to int64 }{{before.ID, draft.ID}, {draft.ID, after.ID}} {
		if _, err := s.AddDependency(e.to, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: e.from, Reason: "by hand"}); err != nil {
			t.Fatal(err)
		}
	}
	place := &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Split", Reason: "new"}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a", Placement: place},
			{ClientID: "b", Title: "B", Prompt: "b", Placement: place},
			{ClientID: "ship", Title: "Ship", Prompt: "s", Kind: model.TaskKindDeploy, Placement: place},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "b", Reason: "b needs a"}},
	})
	if err != nil || len(res.SkippedEdges) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	a, b, ship := res.Tasks[0].ID, res.Tasks[1].ID, res.Tasks[2].ID
	for id, want := range map[int64]map[int64]string{
		a:        {before.ID: "by hand"},
		b:        {before.ID: "by hand", a: "b needs a"},
		after.ID: {a: "by hand", b: "by hand"}, // not ship, and no longer the cancelled draft
		draft.ID: {},
	} {
		if got := waitsOn(t, s, id); !maps.Equal(got, want) {
			t.Errorf("task %d waits on %v, want %v", id, got, want)
		}
	}
	checkFinalTask(t, s, res.Projects[0].ID, a, b)
	if got, _ := s.GetTask(draft.ID); got.Status != model.TaskStatusCancelled || ship == 0 {
		t.Fatalf("draft: %+v", got)
	}
}

func TestReplacementsWithoutAPlacementStayInTheProject(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	draft := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &draft.ID,
		NewTasks:      []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}, {ClientID: "b", Title: "B", Prompt: "b"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkFinalTask(t, s, p.ID, res.Tasks[0].ID, res.Tasks[1].ID)
}

func TestOnlyADraftOfTheAppCanBeReplaced(t *testing.T) {
	s, _ := newStore(t)
	approved, other := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{App: "mema"})
	setStatus(t, s, approved.ID, model.TaskStatusQueued)
	for name, id := range map[string]int64{"approved meanwhile": approved.ID, "another app's": other.ID, "deleted": 999} {
		_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
			ReplaceTaskID: &id, NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}},
		})
		if !errors.Is(err, ErrInvalidTask) {
			t.Errorf("%s: want ErrInvalidTask, got %v", name, err)
		}
	}
	if ts, _ := s.ListTasks("", ""); len(ts) != 2 || ts[0].Status != model.TaskStatusQueued {
		t.Fatalf("tasks changed: %+v", ts)
	}
}

func TestDraftsAPassDidNotPlaceWaitForTheNextOne(t *testing.T) {
	placed := func(replace *int64) model.SuggestionsRequest {
		return model.SuggestionsRequest{ReplaceTaskID: replace, NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a", Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "A", Reason: "new"}},
		}}
	}
	for _, tc := range []struct {
		name string
		doc  string                                          // the job's document
		req  func(first model.Task) model.SuggestionsRequest // what the pass posts
		wait bool                                            // the second draft still waits, with a job
	}{
		{"placed the first draft", "", func(first model.Task) model.SuggestionsRequest { return placed(&first.ID) }, true},
		{"worked on a spec", "docs/spec.md", func(model.Task) model.SuggestionsRequest { return placed(nil) }, true},
		{"placed nothing", "", func(model.Task) model.SuggestionsRequest { return model.SuggestionsRequest{} }, false},
		{"failed", "", func(model.Task) model.SuggestionsRequest { return model.SuggestionsRequest{Error: "clauto failed"} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, now := newStore(t)
			if tc.doc != "" {
				s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: tc.doc})
			}
			first, second := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
			job, _ := s.ClaimOrchestrateJob("pc", time.Hour)
			*now = now.Add(time.Minute)
			during := addTask(t, s, model.CreateTaskRequest{Title: "added during the pass"})

			req := tc.req(first)
			req.JobID = job.ID
			if _, err := s.ApplySuggestions("claudio", req); err != nil {
				t.Fatal(err)
			}
			if got, _ := s.GetTask(during.ID); !got.OrchestratorNeeded || got.OrchestratorError != "" {
				t.Fatalf("the pass never saw this draft: %+v", got)
			}
			if got, _ := s.GetTask(second.ID); got.OrchestratorNeeded != tc.wait {
				t.Fatalf("second draft waits: %v, want %v", got.OrchestratorNeeded, tc.wait)
			}
			if next, _ := s.NextOrchestrateJob(); next == nil || next.ID == job.ID {
				t.Fatalf("want another pass queued, got %+v", next)
			}
		})
	}
}

func TestPlacingDraftsOneByOneEnds(t *testing.T) {
	s, _ := newStore(t)
	for range 3 {
		addTask(t, s, model.CreateTaskRequest{})
	}
	passes := 0
	for {
		job, err := s.ClaimOrchestrateJob("pc", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if job == nil {
			break
		}
		if passes++; passes > 10 {
			t.Fatal("the passes never end")
		}
		ts, _ := s.queryTasks(`WHERE t.status='draft' AND t.project_id IS NULL ORDER BY t.id LIMIT 1`)
		if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &ts[0].ID,
			NewTasks: []model.SuggestedTask{{ClientID: "a", Title: ts[0].Title, Prompt: ts[0].Prompt,
				Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "P", Reason: "new"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if ps, _ := s.ListProjects("claudio"); passes != 3 || len(ps) != 3 {
		t.Fatalf("want 3 passes and 3 projects, got %d and %+v", passes, ps)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: these five tests fail. For example `TestPlacingDraftsOneByOneEnds` says "want 3 passes and 3 projects, got 1".

- [ ] **Step 3: Check the replaced draft and hand over its edges**

```diff
diff --git a/internal/store/projects.go b/internal/store/projects.go
--- a/internal/store/projects.go
+++ b/internal/store/projects.go
@@ -294,6 +294,7 @@ type pass struct {
 	taskIDs     map[string]int64 // client_id of a suggested task -> its id
 	started     map[string]int64 // title of a project this pass started -> its id
 	specProject *int64           // the project the request's spec turned into, if it has one
+	replaced    *model.Task      // the draft that the new tasks replace, if any
 	joined      []int64          // projects that got a task, in order
 	reasons     map[int64]string // new task -> why it was placed where it is
 	res         model.SuggestionsResult
@@ -333,10 +334,14 @@ func (p *pass) startProject(req model.CreateProjectRequest) (*int64, error) {
 }
 
 // place returns the project a suggested task belongs to, starting it when needed. It is nil
-// for a task without a placement in a pass without a spec: an old runner's suggestions.
+// for a task without a placement (an old runner's suggestion) in a pass without a spec, unless
+// it replaces a draft that has one.
 func (p *pass) place(st model.SuggestedTask) (*int64, error) {
 	pl := st.Placement
 	if pl == nil {
+		if p.specProject == nil && p.replaced != nil {
+			return p.replaced.ProjectID, nil
+		}
 		return p.specProject, nil
 	}
 	title := strings.TrimSpace(pl.NewProjectTitle)
@@ -432,6 +437,76 @@ func (p *pass) addTask(st model.SuggestedTask) error {
 	return nil
 }
 
+// loadReplaced checks that the draft to replace is still one: the user may have approved or
+// deleted it while the pass ran.
+func (p *pass) loadReplaced(id int64) error {
+	t, err := p.s.GetTask(id)
+	if errors.Is(err, ErrNotFound) {
+		return fmt.Errorf("%w: replace_task_id: there is no task %d", ErrInvalidTask, id)
+	}
+	if err != nil {
+		return err
+	}
+	if t.App != p.app || t.Status != model.TaskStatusDraft {
+		return fmt.Errorf("%w: replace_task_id: task %d of %s is %s, not a draft of %s", ErrInvalidTask, id, t.App, t.Status, p.app)
+	}
+	p.replaced = &t
+	return nil
+}
+
+// replaceDraft cancels the replaced draft and hands its edges to the new tasks. Left alone,
+// whatever waited for the draft would wait for a cancelled task forever.
+func (p *pass) replaceDraft() error {
+	cancelled := model.TaskStatusCancelled
+	if _, err := p.s.UpdateTask(p.replaced.ID, model.UpdateTaskRequest{Status: &cancelled}); err != nil {
+		return err
+	}
+	edges, err := p.s.edgesOf(p.replaced.ID)
+	if err != nil {
+		return err
+	}
+	if _, err := p.s.db.Exec(`DELETE FROM task_dependencies WHERE task_id=? OR (dep_kind='task' AND dep_id=?)`,
+		p.replaced.ID, p.replaced.ID); err != nil {
+		return err
+	}
+	for _, t := range p.res.Tasks {
+		if t.Kind == model.TaskKindDeploy { // it waits for the others, and nothing waits for it
+			continue
+		}
+		for _, d := range edges {
+			e := model.SuggestedEdge{FromKind: d.DepKind, FromID: d.DepID, ToID: d.TaskID, Reason: d.Reason}
+			if d.TaskID == p.replaced.ID {
+				e.ToID = t.ID
+			} else {
+				e.FromID = t.ID
+			}
+			if err := p.addEdge(e, d.Source); err != nil {
+				return err
+			}
+		}
+	}
+	return nil
+}
+
+// edgesOf returns the edges into and out of a task.
+func (s *Store) edgesOf(taskID int64) ([]model.Dependency, error) {
+	rows, err := s.db.Query(`SELECT id, task_id, dep_kind, dep_id, source, reason FROM task_dependencies
+		WHERE task_id=? OR (dep_kind='task' AND dep_id=?) ORDER BY id ASC`, taskID, taskID)
+	if err != nil {
+		return nil, err
+	}
+	defer rows.Close()
+	var out []model.Dependency
+	for rows.Next() {
+		var d model.Dependency
+		if err := rows.Scan(&d.ID, &d.TaskID, &d.DepKind, &d.DepID, &d.Source, &d.Reason); err != nil {
+			return nil, err
+		}
+		out = append(out, d)
+	}
+	return out, rows.Err()
+}
+
 // wireFinalTasks gives every project that got a task its final task, and makes that task wait
 // for all the others.
 func (p *pass) wireFinalTasks() error {
```

- [ ] **Step 4: Settle only the drafts the pass dealt with**

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -606,7 +606,11 @@ func (s *Store) ApplySuggestions(app string, req model.SuggestionsRequest) (mode
 // failPass records on the job and on the drafts that waited for it why the pass failed.
 func (s *Store) failPass(app string, jobID int64, errText string) error {
 	return s.inTx(func(tx *Store) error {
-		if err := tx.settleDrafts(app, errText); err != nil {
+		job, err := tx.passJob(jobID)
+		if err != nil {
+			return err
+		}
+		if err := tx.settleDrafts(app, job, errText, false); err != nil {
 			return err
 		}
 		return tx.finishPass(jobID, errText)
@@ -624,30 +628,70 @@ func (s *Store) finishPass(jobID int64, errText string) error {
 	return nil
 }
 
+// passJob returns the pass's job, or an empty one when there is none.
+func (s *Store) passJob(id int64) (model.OrchestrateJob, error) {
+	if id == 0 {
+		return model.OrchestrateJob{}, nil
+	}
+	job, err := s.GetOrchestrateJob(id)
+	if errors.Is(err, ErrNotFound) {
+		return model.OrchestrateJob{}, nil
+	}
+	return job, err
+}
+
 // settleDrafts marks the app's waiting drafts as seen by the orchestrator, with errText when
-// the pass failed.
-func (s *Store) settleDrafts(app, errText string) error {
-	_, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error=?
-		WHERE app=? AND status='draft' AND orchestrator_needed=1`, errText, app)
-	return err
+// the pass failed. Drafts added after the job was claimed were not in the graph the pass
+// read, so they keep waiting. With keepUnplaced, so do drafts that have no project yet, and
+// a job is queued to place them.
+func (s *Store) settleDrafts(app string, job model.OrchestrateJob, errText string, keepUnplaced bool) error {
+	query := `UPDATE tasks SET orchestrator_needed=0, orchestrator_error=?
+		WHERE app=? AND status='draft' AND orchestrator_needed=1`
+	args := []any{errText, app}
+	if job.ClaimedAt != nil {
+		query += ` AND created_at<=?`
+		args = append(args, job.ClaimedAt.UnixMilli())
+	}
+	if keepUnplaced {
+		query += ` AND project_id IS NOT NULL`
+	}
+	if _, err := s.db.Exec(query, args...); err != nil {
+		return err
+	}
+	var waiting bool
+	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE app=? AND status='draft' AND orchestrator_needed=1)`, app).Scan(&waiting); err != nil {
+		return err
+	}
+	if waiting {
+		return s.queueForApp(app)
+	}
+	return nil
 }
 
 // applyPass does the work of ApplySuggestions. It must run inside inTx.
 func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.SuggestionsResult, error) {
 	p := newPass(s, app)
+	job, err := s.passJob(req.JobID)
+	if err != nil {
+		return p.res, err
+	}
 	if req.Project != nil {
 		if err := p.startSpecProject(*req.Project); err != nil {
 			return p.res, err
 		}
 	}
+	if req.ReplaceTaskID != nil {
+		if err := p.loadReplaced(*req.ReplaceTaskID); err != nil {
+			return p.res, err
+		}
+	}
 	for _, st := range req.NewTasks {
 		if err := p.addTask(st); err != nil {
 			return p.res, err
 		}
 	}
-	if req.ReplaceTaskID != nil && len(p.res.Tasks) > 0 {
-		cancelled := model.TaskStatusCancelled
-		if _, err := s.UpdateTask(*req.ReplaceTaskID, model.UpdateTaskRequest{Status: &cancelled}); err != nil && !errors.Is(err, ErrNotFound) {
+	if p.replaced != nil && len(p.res.Tasks) > 0 {
+		if err := p.replaceDraft(); err != nil {
 			return p.res, err
 		}
 	}
@@ -675,7 +719,11 @@ func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.Sugge
 	if err := p.loadProjects(); err != nil {
 		return p.res, err
 	}
-	if err := s.settleDrafts(app, ""); err != nil {
+	// The orchestrator places one draft per pass, and a spec's pass may place none. The app's
+	// other drafts without a project then wait for the next pass. A pass that was only asked to
+	// place drafts and placed none is not repeated.
+	keepWaiting := job.DocumentPath != "" || p.replaced != nil && len(p.joined) > 0
+	if err := s.settleDrafts(app, job, "", keepWaiting); err != nil {
 		return p.res, err
 	}
 	return p.res, s.finishPass(req.JobID, "")
```

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal cmd; go vet ./... && go test -race -count=1 ./...`
Expected: nothing from `gofmt`, then every package `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/store
git commit -m "Keep unplaced drafts waiting for the next pass" -m "A pass places one draft, but it cleared the flag on all of them, also on drafts added while it ran. A replaced draft now hands its edges to its replacements." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 7: The path over HTTP, roadmap and final check

**Files:**
- Test: `internal/api/projects_test.go`
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Add the end-to-end test**

In `internal/api/projects_test.go`, add `"slices"` to the imports, then append:

```go
// The whole path over HTTP: a pass places a follow-up to a finished project, one of its edges
// is refused, and the queue shows why.
func TestSuggestionsPlaceTasksAndReportSkippedEdges(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	old, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M7"})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &old.ID})
	if err != nil {
		t.Fatal(err)
	}
	done := model.TaskStatusDone
	if _, err := st.UpdateTask(merged.ID, model.UpdateTaskRequest{Status: &done}); err != nil {
		t.Fatal(err)
	}
	job, err := st.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "place"})
	if err != nil {
		t.Fatal(err)
	}

	resp := post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{
		JobID: job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "fix", Title: "Fix", Prompt: "fix it",
			Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "M7 fixes", LinkedProjectID: &old.ID, Reason: "M7 is done"}}},
		Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: merged.ID, ToClientID: "fix", Reason: "builds on it"},
			{FromKind: "task", FromClientID: "fix", ToID: merged.ID, Reason: "too late"},
		},
	})
	defer resp.Body.Close()
	var out model.SuggestionsResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != 200 {
		t.Fatalf("status %d, %v", resp.StatusCode, err)
	}
	if len(out.Projects) != 1 || out.Projects[0].LinkedProjectID == nil || *out.Projects[0].LinkedProjectID != old.ID {
		t.Fatalf("projects: %+v", out.Projects)
	}
	if len(out.Tasks) != 2 || out.Tasks[1].Kind != model.TaskKindDeploy || len(out.Dependencies) != 2 || len(out.SkippedEdges) != 1 {
		t.Fatalf("result: %+v", out)
	}

	var q model.OrchestrateQueue
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	i := slices.IndexFunc(q.Jobs, func(j model.OrchestrateJob) bool { return j.ID == job.ID })
	if i < 0 || q.Jobs[i].Status != model.OrchestrateDone || len(q.Jobs[i].SkippedEdges) != 1 ||
		q.Jobs[i].SkippedEdges[0].ToID != merged.ID || !strings.Contains(q.Jobs[i].SkippedEdges[0].Why, "is done") {
		t.Fatalf("queue: %+v", q.Jobs)
	}
}
```

- [ ] **Step 2: Run it**

Run: `go test ./internal/api/ -run 'TestSuggestions|TestRejected'`
Expected: `ok`. It tests what Tasks 2 to 6 built, so it passes at once. If it fails, fix the code, not the test.

- [ ] **Step 3: Add the roadmap line**

In the "Phase M8" section of `docs/ROADMAP.md`, next to the other plan lines:

```markdown
- [x] **Plan 6, task placement:** `docs/superpowers/plans/2026-12-21-m8-task-placement.md`. `ApplySuggestions` runs in one transaction and places each new task in a project; edges into started work are skipped and kept on the job (`skipped_edges`); every project has one `deploy` task that waits for all its other tasks.
```

- [ ] **Step 4: Run everything once more**

```bash
gofmt -l internal cmd
go vet ./... && go test -race -count=1 ./...
[ ! -x .claudio/check ] || ./.claudio/check
```

Expected: nothing from `gofmt`, every package `ok`, and `.claudio/check` passes if plan 9 added it.

- [ ] **Step 5: Commit**

```bash
git add internal/api/projects_test.go docs/ROADMAP.md
git commit -m "Test placement over HTTP and record plan 6 in the roadmap" -m "Covers a follow-up to a finished project and a refused edge end to end." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

- [ ] **Step 6: Hand off**

`git status --short` prints nothing. Call `complete_task` with:

- what each placement mode does, including finished projects;
- which edges are skipped, and where they are recorded (`skipped_edges` in the response and on the job);
- how the deploy task is created, folded and re-wired;
- the new response shape and the 422;
- the test results, and anything that differs from this plan.
