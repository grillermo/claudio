# M8 Plan 3: Projects, Task Kinds and Plan Paths Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The server stores projects (groups of tasks inside an app), and each task's project, kind and plan path, and the JSON contract that plans 4–8 build on is fixed.

**Architecture:** A new `projects` table and three columns on `tasks`, added when the server opens its database. A project's status is computed from its tasks each time it is read, so no code that changes a task has to update it. The orchestrator's new output fields are defined in `internal/model` and accepted by the server, but nothing acts on them yet.

**Tech Stack:** Go 1.27, `net/http` ServeMux patterns, SQLite through `modernc.org/sqlite`.

**Spec:** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`: gap 1 (projects table), gap 3 (task kind and plan path), gap 5 (what "done" means).

---

## The contract

Plans 4–8 use these names exactly.

**Project** (`model.Project`): `id`, `app`, `title`, `spec_path` (omitted when empty), `status` (`draft`, `active`, `done`), `linked_project_id` (omitted when null; the finished project this one follows up), `created_at`.

**Task** gains `project_id` (omitted when null), `kind` (`task`, `plan`, `execute`, `deploy`; always present) and `plan_path` (omitted when empty). `POST /api/tasks` accepts the same three; no `kind` means `task`.

**App graph** gains `projects`: a list, `[]` when there are none.

**Suggestions** (`POST /api/apps/{app}/suggestions`):

| Where | Field | Meaning |
|---|---|---|
| top level | `project` `{title, spec_path?}` | The project an approved spec turns into |
| `new_tasks[]` | `kind` | As on a task |
| `new_tasks[]` | `plan_path` | The plan a `plan` task writes or an `execute` task reads |
| `new_tasks[]` | `plan_client_id` | On an `execute` task: `client_id` of the task that writes its plan |
| `new_tasks[]` | `placement` | `{mode, project_id?, new_project_title?, linked_project_id?, reason}` |

`placement.mode` is `independent`, `dependency` or `follow_up`. `project_id` is the existing project the task joins, `new_project_title` the one it starts, and `linked_project_id` the finished project a new one follows up.

Two fields are called `project` and mean different things. On tasks, questions, jobs and graphs it is the old name of `app`, a string (see `internal/model/compat.go`). In a suggestions body it is the object above. No JSON object carries both.

**Routes**

- `GET /api/apps/{app}/projects`: the app's projects, oldest first
- `GET /api/projects/{id}`: one project; 404 when there is none, 400 when the id is not a number

`/api/projects/{id}` does not collide with the old `/api/projects/{app}/graph`, `/orchestrate` and `/suggestions`: those have one more path segment, and ServeMux accepts both patterns. No `/api/project-groups` is needed. Until the old routes are removed, do not add `/api/projects/{id}/graph`, `/orchestrate` or `/suggestions`, which would collide.

## Decisions

- **Status is derived on read.** Over the project's tasks that are not cancelled:
  1. No tasks: the stored `projects.status` (`draft` unless `UpdateProject` set it). This is the only use of the column.
  2. The `deploy` task is done: `done`, even if another task joined afterwards.
  3. Every task is a draft: `draft`.
  4. Every task other than `deploy` is done: `done`. This is the spec's "the final task can run", and assumes the deploy task depends on all the others, which plan 6 enforces.
  5. Anything else: `active`.
- **`done` can go back to `active`** if a task joins before the deploy task has run. Plan 6 must therefore read the status before it adds a task, to choose between joining and starting a linked project.
- **Validation is in the store.** `CreateTask` and `CreateProject` reject a project that does not exist or belongs to another app. Like `task_id` on questions, the columns have no SQL foreign key.
- **The migration only adds.** An older server runs on the migrated database: its queries name their columns, and the new ones have defaults. Rolling back needs no SQL.
- **`ErrNotFound` now reads "not found".** It said "question not found", which the API already returned for missing tasks.

## Not in this plan

- `ApplySuggestions` and `orchestrate_jobs` are plans 5 and 6. Until then, suggested tasks are stored with kind `task` and no project.
- The orchestrator's prompt, its JSON schema, and passing the top-level `project` through `ParseOrchestratorOutput` are plan 4.
- HTTP routes that create, change or delete projects, and project events on the WebSocket. `CreateProject`, `UpdateProject` and `DeleteProject` are store functions only.
- The old names from plan 1 all stay. The iOS app ignores the new fields; plan 8 shows them.

## Files

| File | Change |
|---|---|
| `internal/model/model.go` | New types, constants and fields |
| `internal/model/contract_test.go` (new) | Pins the JSON names |
| `internal/store/tasks.go` | Columns, `CreateTask`, `queryTasks`, `AppGraph` |
| `internal/store/projects.go`, `projects_test.go` (new) | Table, CRUD, status |
| `internal/store/store.go` | `ErrNotFound` text |
| `internal/store/migrate_test.go`, `tasks_test.go` | Old rows get defaults; kinds; graph |
| `internal/api/projects.go`, `projects_test.go` (new) | The two routes |
| `internal/api/api.go` | Route registration |
| `docs/ROADMAP.md` | Plan 3 checked off |

## Order

Run the tasks in order; each leaves the tree green. A `diff` block shows an edit against the file as the previous task left it. If `main` has moved, apply the same edit by hand.

---

### Task 1: The model contract

**Files:**
- Create: `internal/model/contract_test.go`
- Modify: `internal/model/model.go`

- [ ] **Step 1: Write the failing test**

Create `internal/model/contract_test.go`:

```go
package model

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The orchestrator's output, as plan 4's prompt will produce it and plan 6 will apply it.
// Raw JSON on purpose: these names are the contract.
const suggestionsJSON = `{
	"job_id": 12,
	"project": {"title": "M8", "spec_path": "docs/specs/m8.md"},
	"new_tasks": [
		{"client_id": "plan-1", "title": "Write plan 1", "prompt": "write it", "kind": "plan",
		 "plan_path": "docs/plans/m8-1.md",
		 "placement": {"mode": "independent", "new_project_title": "M8", "reason": "new feature"}},
		{"client_id": "exec-1", "title": "Execute plan 1", "prompt": "run it", "kind": "execute",
		 "plan_path": "docs/plans/m8-1.md", "plan_client_id": "plan-1",
		 "placement": {"mode": "dependency", "project_id": 3, "reason": "project 3 needs it"}},
		{"client_id": "fix", "title": "Fix", "prompt": "fix it", "kind": "task",
		 "placement": {"mode": "follow_up", "linked_project_id": 2, "new_project_title": "M7 fixes", "reason": "M7 is done"}}
	]
}`

func TestSuggestionsContractRoundTrips(t *testing.T) {
	var req SuggestionsRequest
	if err := json.Unmarshal([]byte(suggestionsJSON), &req); err != nil {
		t.Fatal(err)
	}
	three, two := int64(3), int64(2)
	want := SuggestionsRequest{
		JobID:   12,
		Project: &SuggestedProject{Title: "M8", SpecPath: "docs/specs/m8.md"},
		NewTasks: []SuggestedTask{
			{ClientID: "plan-1", Title: "Write plan 1", Prompt: "write it", Kind: TaskKindPlan, PlanPath: "docs/plans/m8-1.md",
				Placement: &Placement{Mode: PlacementIndependent, NewProjectTitle: "M8", Reason: "new feature"}},
			{ClientID: "exec-1", Title: "Execute plan 1", Prompt: "run it", Kind: TaskKindExecute, PlanPath: "docs/plans/m8-1.md", PlanClientID: "plan-1",
				Placement: &Placement{Mode: PlacementDependency, ProjectID: &three, Reason: "project 3 needs it"}},
			{ClientID: "fix", Title: "Fix", Prompt: "fix it", Kind: TaskKindTask,
				Placement: &Placement{Mode: PlacementFollowUp, LinkedProjectID: &two, NewProjectTitle: "M7 fixes", Reason: "M7 is done"}},
		},
	}
	if !reflect.DeepEqual(req, want) {
		t.Fatalf("decoded:\n got %+v\nwant %+v", req, want)
	}

	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var got, sent any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(suggestionsJSON), &sent); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, sent) {
		t.Fatalf("encoded:\n got %s\nwant %s", b, suggestionsJSON)
	}
}

// What the runner built before M8 posts: none of the new fields.
func TestOldSuggestionsStillDecode(t *testing.T) {
	var req SuggestionsRequest
	if err := json.Unmarshal([]byte(`{"job_id":1,"new_tasks":[{"client_id":"a","title":"A","prompt":"do a"}]}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.Project != nil || len(req.NewTasks) != 1 || req.NewTasks[0] != (SuggestedTask{ClientID: "a", Title: "A", Prompt: "do a"}) {
		t.Fatalf("got %+v", req)
	}
}

func TestTaskAndProjectFieldNames(t *testing.T) {
	three := int64(3)
	cases := []struct {
		name string
		in   any
		want map[string]any
	}{
		{"task", Task{App: "claudio", ProjectID: &three, Kind: TaskKindPlan, PlanPath: "docs/p.md"},
			map[string]any{"app": "claudio", "project": "claudio", "project_id": 3.0, "kind": "plan", "plan_path": "docs/p.md"}},
		{"create task", CreateTaskRequest{App: "claudio", ProjectID: &three, Kind: TaskKindDeploy, PlanPath: "docs/p.md"},
			map[string]any{"app": "claudio", "project": "claudio", "project_id": 3.0, "kind": "deploy", "plan_path": "docs/p.md"}},
		{"project", Project{ID: 4, App: "claudio", Title: "M8", SpecPath: "docs/s.md", Status: ProjectStatusActive, LinkedProjectID: &three},
			map[string]any{"id": 4.0, "app": "claudio", "title": "M8", "spec_path": "docs/s.md", "status": "active", "linked_project_id": 3.0}},
		{"graph", AppGraph{App: "claudio", Projects: []Project{}},
			map[string]any{"app": "claudio", "project": "claudio", "projects": []any{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.want {
				if !reflect.DeepEqual(got[k], v) {
					t.Errorf("%s = %v, want %v in %s", k, got[k], v, b)
				}
			}
		})
	}
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./internal/model/`
Expected: build failure, with `undefined: SuggestedProject` and `undefined: TaskKindPlan`.

- [ ] **Step 3: Add the types and fields**

In `internal/model/model.go`:

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -97,6 +97,19 @@ const (
 	TaskStatusNeedsReview = "needs_review"
 	TaskStatusCancelled   = "cancelled"
 
+	TaskKindTask    = "task"    // a plain prompt
+	TaskKindPlan    = "plan"    // writes the plan at PlanPath
+	TaskKindExecute = "execute" // carries out the plan at PlanPath
+	TaskKindDeploy  = "deploy"  // the project's final task: integrate, deploy, notify
+
+	ProjectStatusDraft  = "draft"  // nothing approved yet
+	ProjectStatusActive = "active" // work left before the final task
+	ProjectStatusDone   = "done"   // the final task can run, or has run
+
+	PlacementIndependent = "independent" // starts a new project
+	PlacementDependency  = "dependency"  // joins a project; some of its unstarted tasks wait on it
+	PlacementFollowUp    = "follow_up"   // joins a project and waits on some of its tasks
+
 	DepKindTask     = "task"
 	DepKindQuestion = "question"
 
@@ -109,6 +122,9 @@ type Task struct {
 	ID                 int64      `json:"id"`
 	App                string     `json:"app"`
 	LegacyProject      string     `json:"project,omitempty"` // old name of App; see compat.go
+	ProjectID          *int64     `json:"project_id,omitempty"`
+	Kind               string     `json:"kind"`                // TaskKind*
+	PlanPath           string     `json:"plan_path,omitempty"` // the plan a plan task writes or an execute task reads
 	Title              string     `json:"title"`
 	Prompt             string     `json:"prompt"`
 	Status             string     `json:"status"`
@@ -126,6 +142,17 @@ type Task struct {
 	CompletedAt        *time.Time `json:"completed_at,omitempty"`
 }
 
+// Project is a group of interdependent tasks inside an app, such as one feature.
+type Project struct {
+	ID              int64     `json:"id"`
+	App             string    `json:"app"`
+	Title           string    `json:"title"`
+	SpecPath        string    `json:"spec_path,omitempty"`
+	Status          string    `json:"status"`                      // ProjectStatus*, derived from its tasks
+	LinkedProjectID *int64    `json:"linked_project_id,omitempty"` // the finished project this one follows up
+	CreatedAt       time.Time `json:"created_at"`
+}
+
 // Dependency is a directed edge (dep_kind, dep_id) -> task_id.
 type Dependency struct {
 	ID        int64     `json:"id"`
@@ -171,6 +198,7 @@ type AppSummary struct {
 type AppGraph struct {
 	App           string      `json:"app"`
 	LegacyProject string      `json:"project,omitempty"` // old name of App; see compat.go
+	Projects      []Project   `json:"projects"`
 	Nodes         []GraphNode `json:"nodes"`
 	Edges         []GraphEdge `json:"edges"`
 }
@@ -181,6 +209,25 @@ type CreateTaskRequest struct {
 	LegacyProject string `json:"project,omitempty"` // old name of App; see compat.go
 	Title         string `json:"title,omitempty"`
 	Prompt        string `json:"prompt"`
+	ProjectID     *int64 `json:"project_id,omitempty"`
+	Kind          string `json:"kind,omitempty"` // TaskKind*; empty means task
+	PlanPath      string `json:"plan_path,omitempty"`
+}
+
+// CreateProjectRequest is what the store needs to start a project.
+type CreateProjectRequest struct {
+	App             string `json:"app"`
+	Title           string `json:"title"`
+	SpecPath        string `json:"spec_path,omitempty"`
+	LinkedProjectID *int64 `json:"linked_project_id,omitempty"`
+}
+
+// UpdateProjectRequest changes the fields that are set. Status only shows while the project
+// has no live tasks; otherwise it is derived from them.
+type UpdateProjectRequest struct {
+	Title    *string `json:"title,omitempty"`
+	SpecPath *string `json:"spec_path,omitempty"`
+	Status   *string `json:"status,omitempty"`
 }
 
 // UpdateTaskRequest is the body of PATCH /api/tasks/{id}.
@@ -216,9 +263,28 @@ type OrchestrateJob struct {
 
 // SuggestedTask is a new draft task created by the orchestrator when splitting a plan/prompt.
 type SuggestedTask struct {
-	ClientID string `json:"client_id"`
+	ClientID     string     `json:"client_id"`
+	Title        string     `json:"title"`
+	Prompt       string     `json:"prompt"`
+	Kind         string     `json:"kind,omitempty"` // TaskKind*; empty means task
+	PlanPath     string     `json:"plan_path,omitempty"`
+	PlanClientID string     `json:"plan_client_id,omitempty"` // on an execute task: client_id of the task that writes its plan
+	Placement    *Placement `json:"placement,omitempty"`
+}
+
+// Placement says which project a new task belongs to, and why.
+type Placement struct {
+	Mode            string `json:"mode"`                        // Placement*
+	ProjectID       *int64 `json:"project_id,omitempty"`        // the existing project it joins
+	NewProjectTitle string `json:"new_project_title,omitempty"` // the project it starts
+	LinkedProjectID *int64 `json:"linked_project_id,omitempty"` // the finished project a new one follows up
+	Reason          string `json:"reason"`
+}
+
+// SuggestedProject is the project an approved spec turns into.
+type SuggestedProject struct {
 	Title    string `json:"title"`
-	Prompt   string `json:"prompt"`
+	SpecPath string `json:"spec_path,omitempty"`
 }
 
 // SuggestedEdge connects either new client_ids or existing task/question IDs.
@@ -233,12 +299,13 @@ type SuggestedEdge struct {
 
 // SuggestionsRequest is the body of POST /api/apps/{app}/suggestions.
 type SuggestionsRequest struct {
-	JobID         int64            `json:"job_id,omitempty"`
-	ReplaceTaskID *int64           `json:"replace_task_id,omitempty"`
-	NewTasks      []SuggestedTask  `json:"new_tasks,omitempty"`
-	Edges         []SuggestedEdge  `json:"edges,omitempty"`
-	Titles        map[int64]string `json:"titles,omitempty"`
-	Error         string           `json:"error,omitempty"`
+	JobID         int64             `json:"job_id,omitempty"`
+	Project       *SuggestedProject `json:"project,omitempty"`
+	ReplaceTaskID *int64            `json:"replace_task_id,omitempty"`
+	NewTasks      []SuggestedTask   `json:"new_tasks,omitempty"`
+	Edges         []SuggestedEdge   `json:"edges,omitempty"`
+	Titles        map[int64]string  `json:"titles,omitempty"`
+	Error         string            `json:"error,omitempty"`
 }
 
 // ClaimRequest is the body of POST /api/tasks/{id}/claim.
```

`Task`, `AppGraph` and `CreateTaskRequest` have custom JSON methods in `compat.go`. They convert the whole struct, so the new fields need nothing there.

- [ ] **Step 4: Run the tests**

Run: `go vet ./... && go test ./...`
Expected: every package `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/model
git commit -m "Define projects, task kinds and placement in the model" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Task columns

**Files:**
- Modify: `internal/store/tasks.go`
- Test: `internal/store/migrate_test.go`, `internal/store/tasks_test.go`

- [ ] **Step 1: Write the failing tests**

In `internal/store/migrate_test.go`, check a task from before M8. The test opens the database twice, so it also covers running the migration again:

```diff
diff --git a/internal/store/migrate_test.go b/internal/store/migrate_test.go
--- a/internal/store/migrate_test.go
+++ b/internal/store/migrate_test.go
@@ -128,6 +128,9 @@ func checkMigrated(t *testing.T, s *Store) {
 	if err != nil || other.App != "mema" || other.Status != model.TaskStatusDraft {
 		t.Fatalf("task 5: %+v, %v", other, err)
 	}
+	if other.Kind != model.TaskKindTask || other.PlanPath != "" || other.ProjectID != nil {
+		t.Fatalf("task 5 should be a plain task outside any project: %+v", other)
+	}
 	job, err := s.NextOrchestrateJob()
 	if err != nil || job == nil || job.ID != 7 || job.App != "claudio" || job.DocumentPath != "docs/plan.md" {
 		t.Fatalf("job: %+v, %v", job, err)
```

At the end of `internal/store/tasks_test.go`:

```diff
diff --git a/internal/store/tasks_test.go b/internal/store/tasks_test.go
--- a/internal/store/tasks_test.go
+++ b/internal/store/tasks_test.go
@@ -419,3 +419,20 @@ func TestDeleteTaskCleansDependenciesAndQuestions(t *testing.T) {
 		t.Fatalf("expected question.task_id cleared, got %+v, %v", gotQs, err)
 	}
 }
+
+func TestCreateTaskKindAndPlanPath(t *testing.T) {
+	s, _ := newStore(t)
+	plain, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
+	if err != nil || plain.Kind != model.TaskKindTask || plain.PlanPath != "" || plain.ProjectID != nil {
+		t.Fatalf("plain task: %+v, %v", plain, err)
+	}
+	for _, kind := range []string{model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy} {
+		got, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", Kind: kind, PlanPath: " docs/p.md "})
+		if err != nil || got.Kind != kind || got.PlanPath != "docs/p.md" {
+			t.Fatalf("%s: %+v, %v", kind, got, err)
+		}
+	}
+	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", Kind: "review"}); !errors.Is(err, ErrInvalidTask) {
+		t.Fatalf("want ErrInvalidTask for an unknown kind, got %v", err)
+	}
+}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: `TestOpenRenamesProjectToAppInOldDatabase` fails with "task 5 should be a plain task outside any project", and `TestCreateTaskKindAndPlanPath` with "plain task", both because `Kind` is empty.

- [ ] **Step 3: Add the columns and carry them**

In `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -76,6 +76,32 @@ func (s *Store) migrateTasks() error {
 			return fmt.Errorf("add questions.task_id: %w", err)
 		}
 	}
+	return s.addTaskColumns()
+}
+
+// addTaskColumns adds the columns tasks gained with projects. New databases get them here
+// too, so each is defined once.
+func (s *Store) addTaskColumns() error {
+	cols, err := s.columns("tasks")
+	if err != nil {
+		return err
+	}
+	for _, c := range []struct{ name, def string }{
+		{"project_id", "INTEGER"},
+		{"kind", "TEXT NOT NULL DEFAULT 'task'"},
+		{"plan_path", "TEXT NOT NULL DEFAULT ''"},
+	} {
+		if cols[c.name] {
+			continue
+		}
+		if _, err := s.db.Exec(`ALTER TABLE tasks ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
+			return fmt.Errorf("add tasks.%s: %w", c.name, err)
+		}
+	}
+	// Not in taskSchema: that runs before the column exists.
+	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS tasks_project_id ON tasks(project_id)`); err != nil {
+		return fmt.Errorf("index tasks.project_id: %w", err)
+	}
 	return nil
 }
 
@@ -134,15 +160,23 @@ func (s *Store) CreateTask(req model.CreateTaskRequest) (model.Task, error) {
 	req.App = strings.TrimSpace(req.App)
 	req.Prompt = strings.TrimSpace(req.Prompt)
 	req.Title = strings.TrimSpace(req.Title)
+	req.PlanPath = strings.TrimSpace(req.PlanPath)
 	if req.App == "" || req.Prompt == "" {
 		return model.Task{}, fmt.Errorf("%w: app and prompt required", ErrInvalidTask)
 	}
 	if req.Title == "" {
 		req.Title = defaultTitle(req.Prompt)
 	}
+	switch req.Kind {
+	case "":
+		req.Kind = model.TaskKindTask
+	case model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy:
+	default:
+		return model.Task{}, fmt.Errorf("%w: kind must be task, plan, execute or deploy, got %q", ErrInvalidTask, req.Kind)
+	}
 	now := s.Now().UnixMilli()
-	res, err := s.db.Exec(`INSERT INTO tasks(app, title, prompt, status, orchestrator_needed, created_at)
-		VALUES(?,?,?,?,1,?)`, req.App, req.Title, req.Prompt, model.TaskStatusDraft, now)
+	res, err := s.db.Exec(`INSERT INTO tasks(app, project_id, kind, plan_path, title, prompt, status, orchestrator_needed, created_at)
+		VALUES(?,?,?,?,?,?,?,1,?)`, req.App, req.ProjectID, req.Kind, req.PlanPath, req.Title, req.Prompt, model.TaskStatusDraft, now)
 	if err != nil {
 		return model.Task{}, err
 	}
@@ -365,7 +399,7 @@ func (s *Store) DeleteDependency(id int64) (model.Dependency, error) {
 }
 
 func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
-	rows, err := s.db.Query(`SELECT t.id, t.app, t.title, t.prompt, t.status, t.orchestrator_needed,
+	rows, err := s.db.Query(`SELECT t.id, t.app, t.project_id, t.kind, t.plan_path, t.title, t.prompt, t.status, t.orchestrator_needed,
 		t.orchestrator_error, t.runner_machine, t.worktree_path, t.branch, t.tmux_session,
 		t.summary, t.error, t.created_at, t.started_at, t.completed_at,
 		EXISTS(SELECT 1 FROM questions q WHERE q.task_id=t.id AND q.status='open')
@@ -378,13 +412,16 @@ func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
 	for rows.Next() {
 		var t model.Task
 		var created int64
-		var started, completed sql.NullInt64
+		var projectID, started, completed sql.NullInt64
 		var waiting bool
-		if err := rows.Scan(&t.ID, &t.App, &t.Title, &t.Prompt, &t.Status, &t.OrchestratorNeeded,
+		if err := rows.Scan(&t.ID, &t.App, &projectID, &t.Kind, &t.PlanPath, &t.Title, &t.Prompt, &t.Status, &t.OrchestratorNeeded,
 			&t.OrchestratorError, &t.RunnerMachine, &t.WorktreePath, &t.Branch, &t.TmuxSession,
 			&t.Summary, &t.Error, &created, &started, &completed, &waiting); err != nil {
 			return nil, err
 		}
+		if projectID.Valid {
+			t.ProjectID = &projectID.Int64
+		}
 		t.CreatedAt = time.UnixMilli(created)
 		if started.Valid {
 			tm := time.UnixMilli(started.Int64)
```

- [ ] **Step 4: Run the tests**

Run: `go vet ./... && go test ./...`
Expected: every package `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/store
git commit -m "Store each task's project, kind and plan path" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: The projects table

**Files:**
- Create: `internal/store/projects.go`, `internal/store/projects_test.go`
- Modify: `internal/store/tasks.go`, `internal/store/store.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/store/projects_test.go`:

```go
package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

func newProject(t *testing.T, s *Store, app, title string) model.Project {
	t.Helper()
	p, err := s.CreateProject(model.CreateProjectRequest{App: app, Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCreateGetAndListProjects(t *testing.T) {
	s, now := newStore(t)
	first, err := s.CreateProject(model.CreateProjectRequest{App: " claudio ", Title: " M8 ", SpecPath: " docs/m8.md "})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == 0 || first.App != "claudio" || first.Title != "M8" || first.SpecPath != "docs/m8.md" ||
		first.Status != model.ProjectStatusDraft || first.LinkedProjectID != nil || !first.CreatedAt.Equal(*now) {
		t.Fatalf("created: %+v", first)
	}
	second, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8 fixes", LinkedProjectID: &first.ID})
	if err != nil || second.LinkedProjectID == nil || *second.LinkedProjectID != first.ID {
		t.Fatalf("linked: %+v, %v", second, err)
	}
	newProject(t, s, "mema", "Other")

	got, err := s.GetProject(first.ID)
	if err != nil || got.Title != "M8" {
		t.Fatalf("get: %+v, %v", got, err)
	}
	ps, err := s.ListProjects("claudio")
	if err != nil || len(ps) != 2 || ps[0].ID != first.ID || ps[1].ID != second.ID {
		t.Fatalf("list: %+v, %v", ps, err)
	}
	if none, err := s.ListProjects("nothing"); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("want an empty non-nil list, got %#v, %v", none, err)
	}
}

func TestProjectValidation(t *testing.T) {
	s, _ := newStore(t)
	other := newProject(t, s, "mema", "Other")
	missing := int64(999)
	for name, req := range map[string]model.CreateProjectRequest{
		"no app":            {Title: "x"},
		"no title":          {App: "claudio", Title: " "},
		"unknown link":      {App: "claudio", Title: "x", LinkedProjectID: &missing},
		"link in other app": {App: "claudio", Title: "x", LinkedProjectID: &other.ID},
	} {
		if _, err := s.CreateProject(req); !errors.Is(err, ErrInvalidProject) {
			t.Errorf("%s: want ErrInvalidProject, got %v", name, err)
		}
	}
	empty, bogus := " ", "paused"
	for name, req := range map[string]model.UpdateProjectRequest{"empty title": {Title: &empty}, "bad status": {Status: &bogus}} {
		if _, err := s.UpdateProject(other.ID, req); !errors.Is(err, ErrInvalidProject) {
			t.Errorf("%s: want ErrInvalidProject, got %v", name, err)
		}
	}
	if _, err := s.GetProject(missing); !errors.Is(err, ErrNotFound) {
		t.Errorf("get: want ErrNotFound, got %v", err)
	}
	if _, err := s.UpdateProject(missing, model.UpdateProjectRequest{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update: want ErrNotFound, got %v", err)
	}
	if _, err := s.DeleteProject(missing); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete: want ErrNotFound, got %v", err)
	}
}

func TestUpdateProject(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "M8")
	title, spec, done := "Apps", "docs/new.md", model.ProjectStatusDone
	got, err := s.UpdateProject(p.ID, model.UpdateProjectRequest{Title: &title, SpecPath: &spec, Status: &done})
	if err != nil || got.Title != title || got.SpecPath != spec || got.Status != done {
		t.Fatalf("updated: %+v, %v", got, err)
	}
	// Once it has a live task, the status comes from the task.
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID}); err != nil {
		t.Fatal(err)
	}
	if got, err = s.GetProject(p.ID); err != nil || got.Status != model.ProjectStatusDraft || got.Title != title {
		t.Fatalf("with a draft task: %+v, %v", got, err)
	}
}

func TestDeleteProjectKeepsTasksAndFollowUps(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "M8")
	next, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8 fixes", LinkedProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if deleted, err := s.DeleteProject(p.ID); err != nil || deleted.ID != p.ID {
		t.Fatalf("delete: %+v, %v", deleted, err)
	}
	if task, err = s.GetTask(task.ID); err != nil || task.ProjectID != nil {
		t.Fatalf("task should stay, without a project: %+v, %v", task, err)
	}
	if next, err = s.GetProject(next.ID); err != nil || next.LinkedProjectID != nil {
		t.Fatalf("follow-up should stay, without a link: %+v, %v", next, err)
	}
}

func TestCreateTaskInProject(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "M8")
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
	if err != nil || task.ProjectID == nil || *task.ProjectID != p.ID {
		t.Fatalf("task: %+v, %v", task, err)
	}
	missing := int64(999)
	for name, req := range map[string]model.CreateTaskRequest{
		"unknown project":      {App: "claudio", Prompt: "go", ProjectID: &missing},
		"project in other app": {App: "mema", Prompt: "go", ProjectID: &p.ID},
	} {
		if _, err := s.CreateTask(req); !errors.Is(err, ErrInvalidTask) {
			t.Errorf("%s: want ErrInvalidTask, got %v", name, err)
		}
	}
}

func TestProjectStatusFollowsItsTasks(t *testing.T) {
	type task struct{ kind, status string }
	const (
		work, deploy             = model.TaskKindTask, model.TaskKindDeploy
		draft, queued, running   = model.TaskStatusDraft, model.TaskStatusQueued, model.TaskStatusRunning
		completing, review, done = model.TaskStatusCompleting, model.TaskStatusNeedsReview, model.TaskStatusDone
		cancelled                = model.TaskStatusCancelled
	)
	cases := []struct {
		name  string
		tasks []task
		want  string
	}{
		{"no tasks", nil, model.ProjectStatusDraft},
		{"only cancelled", []task{{work, cancelled}}, model.ProjectStatusDraft},
		{"all draft", []task{{work, draft}, {deploy, draft}}, model.ProjectStatusDraft},
		{"approved", []task{{work, queued}, {deploy, draft}}, model.ProjectStatusActive},
		{"running", []task{{work, running}, {deploy, queued}}, model.ProjectStatusActive},
		{"merging", []task{{work, completing}, {deploy, queued}}, model.ProjectStatusActive},
		{"needs review", []task{{work, done}, {work, review}}, model.ProjectStatusActive},
		{"half done, rest draft", []task{{work, done}, {work, draft}}, model.ProjectStatusActive},
		{"final task can run", []task{{work, done}, {work, done}, {deploy, queued}}, model.ProjectStatusDone},
		{"final task done", []task{{work, done}, {deploy, done}}, model.ProjectStatusDone},
		{"no final task, all done", []task{{work, done}, {work, cancelled}}, model.ProjectStatusDone},
		{"final task ran, a task joined later", []task{{work, queued}, {deploy, done}}, model.ProjectStatusDone},
		{"only a draft final task", []task{{deploy, draft}}, model.ProjectStatusDraft},
		{"only a queued final task", []task{{deploy, queued}}, model.ProjectStatusDone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			p := newProject(t, s, "claudio", "M8")
			for _, tk := range tc.tasks {
				created, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", Kind: tk.kind, ProjectID: &p.ID})
				if err != nil {
					t.Fatal(err)
				}
				// Straight to the column: some statuses are only reachable through the runner.
				if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, tk.status, created.ID); err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.GetProject(p.ID)
			if err != nil || got.Status != tc.want {
				t.Fatalf("got %q, %v; want %q", got.Status, err, tc.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/`
Expected: build failure, with `s.CreateProject undefined` and `undefined: ErrInvalidProject`.

- [ ] **Step 3: Write `internal/store/projects.go`**

The store has a single database connection, so a query made while another query's rows are open waits forever. That is why `queryProjects` counts the tasks in the same query.

```go
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"claudio/internal/model"
)

// ErrInvalidProject is returned when a project's fields fail validation.
var ErrInvalidProject = errors.New("invalid project")

// projects.status is what the project shows while it has no live tasks. With tasks, the
// status is derived from them on every read, so no task change has to update it.
const projectSchema = `
CREATE TABLE IF NOT EXISTS projects (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	app TEXT NOT NULL,
	title TEXT NOT NULL,
	spec_path TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'draft',
	linked_project_id INTEGER,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS projects_app ON projects(app);
`

// CreateProject starts an empty project in an app, optionally as a follow-up to another
// project of the same app.
func (s *Store) CreateProject(req model.CreateProjectRequest) (model.Project, error) {
	req.App = strings.TrimSpace(req.App)
	req.Title = strings.TrimSpace(req.Title)
	req.SpecPath = strings.TrimSpace(req.SpecPath)
	if req.App == "" || req.Title == "" {
		return model.Project{}, fmt.Errorf("%w: app and title required", ErrInvalidProject)
	}
	if req.LinkedProjectID != nil {
		if err := s.checkProjectInApp(*req.LinkedProjectID, req.App); err != nil {
			return model.Project{}, fmt.Errorf("%w: linked_project_id: %v", ErrInvalidProject, err)
		}
	}
	res, err := s.db.Exec(`INSERT INTO projects(app, title, spec_path, status, linked_project_id, created_at) VALUES(?,?,?,?,?,?)`,
		req.App, req.Title, req.SpecPath, model.ProjectStatusDraft, req.LinkedProjectID, s.Now().UnixMilli())
	if err != nil {
		return model.Project{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetProject(id)
}

// GetProject returns one project, or ErrNotFound.
func (s *Store) GetProject(id int64) (model.Project, error) {
	ps, err := s.queryProjects(`WHERE p.id=?`, id)
	if err != nil {
		return model.Project{}, err
	}
	if len(ps) == 0 {
		return model.Project{}, ErrNotFound
	}
	return ps[0], nil
}

// ListProjects returns an app's projects, oldest first.
func (s *Store) ListProjects(app string) ([]model.Project, error) {
	return s.queryProjects(`WHERE p.app=?`, app)
}

// UpdateProject changes the fields set in req.
func (s *Store) UpdateProject(id int64, req model.UpdateProjectRequest) (model.Project, error) {
	if _, err := s.GetProject(id); err != nil {
		return model.Project{}, err
	}
	var sets []string
	var args []any
	set := func(column, value string) {
		sets = append(sets, column+"=?")
		args = append(args, value)
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" {
			return model.Project{}, fmt.Errorf("%w: title required", ErrInvalidProject)
		}
		set("title", title)
	}
	if req.SpecPath != nil {
		set("spec_path", strings.TrimSpace(*req.SpecPath))
	}
	if req.Status != nil {
		switch *req.Status {
		case model.ProjectStatusDraft, model.ProjectStatusActive, model.ProjectStatusDone:
		default:
			return model.Project{}, fmt.Errorf("%w: status must be draft, active or done, got %q", ErrInvalidProject, *req.Status)
		}
		set("status", *req.Status)
	}
	if len(sets) > 0 {
		if _, err := s.db.Exec(`UPDATE projects SET `+strings.Join(sets, ", ")+` WHERE id=?`, append(args, id)...); err != nil {
			return model.Project{}, err
		}
	}
	return s.GetProject(id)
}

// DeleteProject removes a project and returns it. Its tasks and follow-up projects stay,
// no longer pointing at it.
func (s *Store) DeleteProject(id int64) (model.Project, error) {
	p, err := s.GetProject(id)
	if err != nil {
		return model.Project{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return model.Project{}, err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE tasks SET project_id=NULL WHERE project_id=?`,
		`UPDATE projects SET linked_project_id=NULL WHERE linked_project_id=?`,
		`DELETE FROM projects WHERE id=?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return model.Project{}, err
		}
	}
	return p, tx.Commit()
}

// checkProjectInApp fails unless the project exists and belongs to app.
func (s *Store) checkProjectInApp(id int64, app string) error {
	p, err := s.GetProject(id)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("no project %d", id)
	}
	if err != nil {
		return err
	}
	if p.App != app {
		return fmt.Errorf("project %d belongs to %s, not %s", id, p.App, app)
	}
	return nil
}

// projectTaskCounts counts a project's live (not cancelled) tasks.
type projectTaskCounts struct {
	live, draft int
	work        int // everything but the final deploy task
	workDone    int
	deployDone  int
}

// projectStatus derives a project's status from its live tasks; ok is false when it has none.
// Done means its final task can run or has run: all other work is merged. A project without
// a final task is done when all its tasks are.
func projectStatus(n projectTaskCounts) (status string, ok bool) {
	switch {
	case n.live == 0:
		return "", false
	case n.deployDone > 0:
		return model.ProjectStatusDone, true
	case n.draft == n.live:
		return model.ProjectStatusDraft, true
	case n.workDone == n.work:
		return model.ProjectStatusDone, true
	}
	return model.ProjectStatusActive, true
}

func (s *Store) queryProjects(where string, args ...any) ([]model.Project, error) {
	rows, err := s.db.Query(`SELECT p.id, p.app, p.title, p.spec_path, p.status, p.linked_project_id, p.created_at,
		COUNT(t.id),
		COUNT(CASE WHEN t.status='draft' THEN 1 END),
		COUNT(CASE WHEN t.kind!='deploy' THEN 1 END),
		COUNT(CASE WHEN t.kind!='deploy' AND t.status='done' THEN 1 END),
		COUNT(CASE WHEN t.kind='deploy' AND t.status='done' THEN 1 END)
		FROM projects p LEFT JOIN tasks t ON t.project_id=p.id AND t.status!='cancelled'
		`+where+` GROUP BY p.id ORDER BY p.id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Project{}
	for rows.Next() {
		var p model.Project
		var linked sql.NullInt64
		var created int64
		var n projectTaskCounts
		if err := rows.Scan(&p.ID, &p.App, &p.Title, &p.SpecPath, &p.Status, &linked, &created,
			&n.live, &n.draft, &n.work, &n.workDone, &n.deployDone); err != nil {
			return nil, err
		}
		if linked.Valid {
			p.LinkedProjectID = &linked.Int64
		}
		p.CreatedAt = time.UnixMilli(created)
		if status, ok := projectStatus(n); ok {
			p.Status = status
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
```

- [ ] **Step 4: Create the table on open and check `project_id`**

In `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -67,6 +67,9 @@ func (s *Store) migrateTasks() error {
 	if _, err := s.db.Exec(taskSchema); err != nil {
 		return fmt.Errorf("task schema: %w", err)
 	}
+	if _, err := s.db.Exec(projectSchema); err != nil {
+		return fmt.Errorf("project schema: %w", err)
+	}
 	cols, err := s.columns("questions")
 	if err != nil {
 		return err
@@ -174,6 +177,11 @@ func (s *Store) CreateTask(req model.CreateTaskRequest) (model.Task, error) {
 	default:
 		return model.Task{}, fmt.Errorf("%w: kind must be task, plan, execute or deploy, got %q", ErrInvalidTask, req.Kind)
 	}
+	if req.ProjectID != nil {
+		if err := s.checkProjectInApp(*req.ProjectID, req.App); err != nil {
+			return model.Task{}, fmt.Errorf("%w: project_id: %v", ErrInvalidTask, err)
+		}
+	}
 	now := s.Now().UnixMilli()
 	res, err := s.db.Exec(`INSERT INTO tasks(app, project_id, kind, plan_path, title, prompt, status, orchestrator_needed, created_at)
 		VALUES(?,?,?,?,?,?,?,1,?)`, req.App, req.ProjectID, req.Kind, req.PlanPath, req.Title, req.Prompt, model.TaskStatusDraft, now)
```

In `internal/store/store.go`:

```diff
diff --git a/internal/store/store.go b/internal/store/store.go
--- a/internal/store/store.go
+++ b/internal/store/store.go
@@ -19,8 +19,8 @@ import (
 // ErrAlreadyAnswered is returned by Answer when the question already has an answer.
 var ErrAlreadyAnswered = errors.New("question already answered")
 
-// ErrNotFound is returned when a question id does not exist.
-var ErrNotFound = errors.New("question not found")
+// ErrNotFound is returned when a question, task, dependency or project id does not exist.
+var ErrNotFound = errors.New("not found")
 
 // ErrInvalidAnswer is returned by Answer when the answer fails validation.
 var ErrInvalidAnswer = errors.New("invalid answer")
```

- [ ] **Step 5: Run the tests**

Run: `go vet ./... && go test ./...`
Expected: every package `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/store
git commit -m "Add projects, with a status derived from their tasks" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: Projects in the app graph

**Files:**
- Modify: `internal/store/tasks.go` (`AppGraph`)
- Test: `internal/store/tasks_test.go`

- [ ] **Step 1: Write the failing test**

At the end of `internal/store/tasks_test.go`:

```diff
diff --git a/internal/store/tasks_test.go b/internal/store/tasks_test.go
--- a/internal/store/tasks_test.go
+++ b/internal/store/tasks_test.go
@@ -436,3 +436,28 @@ func TestCreateTaskKindAndPlanPath(t *testing.T) {
 		t.Fatalf("want ErrInvalidTask for an unknown kind, got %v", err)
 	}
 }
+
+func TestAppGraphListsItsProjects(t *testing.T) {
+	s, _ := newStore(t)
+	empty, err := s.AppGraph("claudio")
+	if err != nil || empty.Projects == nil || len(empty.Projects) != 0 {
+		t.Fatalf("want an empty non-nil list, got %#v, %v", empty.Projects, err)
+	}
+	p, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8"})
+	if err != nil {
+		t.Fatal(err)
+	}
+	if _, err := s.CreateProject(model.CreateProjectRequest{App: "mema", Title: "Other"}); err != nil {
+		t.Fatal(err)
+	}
+	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", Kind: model.TaskKindPlan, ProjectID: &p.ID}); err != nil {
+		t.Fatal(err)
+	}
+	g, err := s.AppGraph("claudio")
+	if err != nil || len(g.Projects) != 1 || g.Projects[0].ID != p.ID {
+		t.Fatalf("projects: %+v, %v", g.Projects, err)
+	}
+	if len(g.Nodes) != 1 || g.Nodes[0].Task.ProjectID == nil || *g.Nodes[0].Task.ProjectID != p.ID || g.Nodes[0].Task.Kind != model.TaskKindPlan {
+		t.Fatalf("nodes: %+v", g.Nodes)
+	}
+}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./internal/store/ -run TestAppGraphListsItsProjects`
Expected: FAIL, "want an empty non-nil list, got []model.Project(nil)".

- [ ] **Step 3: Fill in the projects**

In `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -688,7 +688,7 @@ func (s *Store) ListApps() ([]model.AppSummary, error) {
 	return out, nil
 }
 
-// AppGraph returns all non-cancelled tasks and open/recent (24 h) questions for an app,
+// AppGraph returns the app's projects, all non-cancelled tasks and open/recent (24 h) questions for an app,
 // along with both explicit dependency edges and asking_task -> question links.
 func (s *Store) AppGraph(app string) (model.AppGraph, error) {
 	ts, err := s.queryTasks(`WHERE t.app=? AND t.status != 'cancelled' ORDER BY t.id ASC`, app)
@@ -700,7 +700,11 @@ func (s *Store) AppGraph(app string) (model.AppGraph, error) {
 	if err != nil {
 		return model.AppGraph{}, err
 	}
-	g := model.AppGraph{App: app, Nodes: []model.GraphNode{}, Edges: []model.GraphEdge{}}
+	projects, err := s.ListProjects(app)
+	if err != nil {
+		return model.AppGraph{}, err
+	}
+	g := model.AppGraph{App: app, Projects: projects, Nodes: []model.GraphNode{}, Edges: []model.GraphEdge{}}
 	taskIDs := map[int64]bool{}
 	for i := range ts {
 		taskIDs[ts[i].ID] = true
```

- [ ] **Step 4: Run the tests**

Run: `go vet ./... && go test ./...`
Expected: every package `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/store
git commit -m "Include an app's projects in its graph" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 5: The read routes

**Files:**
- Create: `internal/api/projects.go`, `internal/api/projects_test.go`
- Modify: `internal/api/api.go`

- [ ] **Step 1: Write the failing test**

Create `internal/api/projects_test.go`. `TestSuggestionsAcceptPlacementFields` passes from the start; it is there so that later plans keep accepting the contract.

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

func TestProjectRoutes(t *testing.T) {
	// No route creates a project yet, so this test keeps the store.
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	var none []model.Project
	getJSON(t, srv.URL+"/api/apps/claudio/projects", &none)
	if none == nil || len(none) != 0 {
		t.Fatalf("want [], got %#v", none)
	}

	p, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8", SpecPath: "docs/m8.md"})
	if err != nil {
		t.Fatal(err)
	}
	resp := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{
		App: "claudio", Prompt: "go", ProjectID: &p.ID, Kind: model.TaskKindExecute, PlanPath: "docs/plan.md",
	})
	var task model.Task
	json.NewDecoder(resp.Body).Decode(&task)
	resp.Body.Close()
	if resp.StatusCode != 200 || task.ProjectID == nil || *task.ProjectID != p.ID || task.Kind != model.TaskKindExecute || task.PlanPath != "docs/plan.md" {
		t.Fatalf("create task: %d %+v", resp.StatusCode, task)
	}

	var list []model.Project
	getJSON(t, srv.URL+"/api/apps/claudio/projects", &list)
	if len(list) != 1 || list[0].ID != p.ID || list[0].Status != model.ProjectStatusDraft {
		t.Fatalf("list: %+v", list)
	}
	var one model.Project
	getJSON(t, fmt.Sprintf("%s/api/projects/%d", srv.URL, p.ID), &one)
	if one.Title != "M8" || one.App != "claudio" || one.SpecPath != "docs/m8.md" {
		t.Fatalf("project: %+v", one)
	}

	// /api/projects/{app}/graph is still the old name of the app's graph.
	var g model.AppGraph
	getJSON(t, srv.URL+"/api/projects/claudio/graph", &g)
	if g.App != "claudio" || len(g.Projects) != 1 || len(g.Nodes) != 1 {
		t.Fatalf("legacy graph: %+v", g)
	}

	for path, want := range map[string]int{"/api/projects/999": 404, "/api/projects/claudio": 400} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s: %d, want %d", path, resp.StatusCode, want)
		}
	}
}

// The server accepts the whole suggestions contract. Applying placement is a later plan.
func TestSuggestionsAcceptPlacementFields(t *testing.T) {
	srv := newServer(t)
	resp, err := http.Post(srv.URL+"/api/apps/claudio/suggestions", "application/json", strings.NewReader(`{
		"project": {"title": "M8", "spec_path": "docs/m8.md"},
		"new_tasks": [
			{"client_id": "p1", "title": "Write plan 1", "prompt": "write", "kind": "plan", "plan_path": "docs/p1.md",
			 "placement": {"mode": "independent", "new_project_title": "M8", "reason": "new feature"}},
			{"client_id": "e1", "title": "Execute plan 1", "prompt": "run", "kind": "execute", "plan_path": "docs/p1.md", "plan_client_id": "p1"}
		],
		"edges": [{"from_kind": "task", "from_client_id": "p1", "to_client_id": "e1", "reason": "needs the plan"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Tasks        []model.Task       `json:"tasks"`
		Dependencies []model.Dependency `json:"dependencies"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || len(out.Tasks) != 2 || len(out.Dependencies) != 1 {
		t.Fatalf("status %d, %+v", resp.StatusCode, out)
	}
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./internal/api/ -run 'TestProjectRoutes|TestSuggestionsAccept'`
Expected: `TestProjectRoutes` fails with `GET …/api/apps/claudio/projects: 404`.

- [ ] **Step 3: Write `internal/api/projects.go`**

```go
package api

import (
	"errors"
	"net/http"
	"strconv"

	"claudio/internal/store"
)

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListProjects(r.PathValue("app"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ps)
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	p, err := s.Store.GetProject(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, p)
	}
}
```

- [ ] **Step 4: Register the routes**

In `internal/api/api.go`:

```diff
diff --git a/internal/api/api.go b/internal/api/api.go
--- a/internal/api/api.go
+++ b/internal/api/api.go
@@ -52,6 +52,10 @@ func (s *Server) Handler() http.Handler {
 		mux.HandleFunc("POST "+app+"/orchestrate", s.orchestrateApp)
 		mux.HandleFunc("POST "+app+"/suggestions", s.applySuggestions)
 	}
+	mux.HandleFunc("GET /api/apps/{app}/projects", s.listProjects)
+	// A project's id, not an app name. It does not clash with the old routes above, which
+	// all have one more path segment (graph, orchestrate, suggestions).
+	mux.HandleFunc("GET /api/projects/{id}", s.getProject)
 	mux.HandleFunc("GET /api/tasks", s.listTasks)
 	mux.HandleFunc("POST /api/tasks", s.createTask)
 	mux.HandleFunc("PATCH /api/tasks/{id}", s.updateTask)
```

- [ ] **Step 5: Run the tests**

Run: `go vet ./... && go test ./...`
Expected: every package `ok`, including `TestLegacyRunnerAndProxyStillWork`.

- [ ] **Step 6: Commit**

```bash
git add internal/api
git commit -m "Serve an app's projects and single projects" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 6: Check against live data and update the roadmap

**Files:**
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Run everything with the race detector**

Run: `gofmt -l internal cmd && go vet ./... && go test -race -count=1 ./...`
Expected: `gofmt` lists nothing and every package is `ok`.

- [ ] **Step 2: Migrate a copy of the live database**

The macmini's server restarts on this code as soon as it is merged. This reads the live database without changing it, and starts the new server twice on a local copy:

```bash
bash <<'EOF'
set -euo pipefail
dir=$(mktemp -d)
command ssh -n -o BatchMode=yes -o ConnectTimeout=10 macmini 'sqlite3 -readonly ~/c/claudio/data/claudio.db .dump' > "$dir/live.sql"
sqlite3 "$dir/copy.db" < "$dir/live.sql"
echo "before: $(sqlite3 "$dir/copy.db" 'SELECT COUNT(*) FROM tasks')"
go build -o "$dir/claudio-server" ./cmd/claudio-server
for run in 1 2; do
  "$dir/claudio-server" -addr 127.0.0.1:4699 -db "$dir/copy.db" 2> "$dir/log" &
  pid=$!
  sleep 1
  curl -fsS http://127.0.0.1:4699/api/apps/claudio/projects; echo
  curl -fsS http://127.0.0.1:4699/api/projects/claudio/graph | grep -o '"projects":\[\]'
  kill "$pid"; wait "$pid" 2>/dev/null || true
done
echo "after: $(sqlite3 "$dir/copy.db" "SELECT COUNT(*), SUM(kind='task'), SUM(project_id IS NULL), SUM(plan_path='') FROM tasks")"
sqlite3 "$dir/copy.db" "SELECT name FROM sqlite_master WHERE name IN ('projects','projects_app','tasks_project_id') ORDER BY name"
rm -r "$dir"
EOF
```

Expected: each start prints `[]` and `"projects":[]`. The four numbers after `after:` all equal the `before:` count (every task kept, kind `task`, no project, no plan path). Then `projects`, `projects_app` and `tasks_project_id`. If the macmini can't be reached, say so in the handoff rather than skipping it silently.

- [ ] **Step 3: Check off plan 3 in the roadmap**

In `docs/ROADMAP.md`, add this line after the last checked `Plan` line of Phase M8:

```markdown
- [x] **Plan 3, projects, task kinds and plan paths:** `docs/superpowers/plans/2026-12-21-m8-projects-schema.md`. The contract section lists the JSON names plans 4–8 use. Suggested placement is accepted but not applied until plan 6.
```

- [ ] **Step 4: Commit**

```bash
git add docs/ROADMAP.md
git commit -m "Record the projects schema in the roadmap" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

- [ ] **Step 5: Hand off**

`git status --short` prints nothing. Do not merge, push or deploy. Call `complete_task` with the final field names, routes and store functions, and anything that differs from this plan.
