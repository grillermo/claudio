# M8 Plan 1: Rename project → app (Go) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The Go code, database, HTTP API, MCP tool and CLI call a repo an **app**, while the old `claudio-runner` and already-open `claudio-proxy` processes keep working unchanged.

**Architecture:** One mechanical rename across all packages (they share `internal/model`, so it can't be split and still compile), then one task per layer for the names that cross a process or disk boundary: SQLite columns, routes, MCP tool, CLI and runner flags. Compatibility lives in four small places: JSON methods in `internal/model/compat.go`, a second route prefix, a second MCP tool, and a second flag name.

**Tech Stack:** Go 1.27, `net/http` ServeMux, modernc.org/sqlite, modelcontextprotocol/go-sdk v1.9.1.

---

Spec: `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`, gap 1, the "Rename project → app" bullet, Go side only. Swift is plan 2 and the `projects` table is plan 3. The code and scripts below were compiled and tested on a scratch copy of commit `384eb82`; if `main` has moved, keep the intent and adapt.

## Names

| Old | New | Old name kept as an alias? |
|---|---|---|
| `Question.Project`, `Task.Project`, `CreateTaskRequest.Project`, `OrchestrateJob.Project` | `.App` | JSON only: both `app` and `project` are written, either is read |
| `model.ProjectGraph` (`.Project`) | `model.AppGraph` (`.App`) | JSON only, same as above |
| `model.ProjectSummary` (`.Project`) | `model.AppSummary` (`.App`) | No. JSON is `app` only |
| `Store.ListProjects`, `Store.ProjectGraph` | `Store.ListApps`, `Store.AppGraph` | No |
| columns `tasks.project`, `orchestrate_jobs.project` | `.app` | No, migrated on open |
| index `tasks_project_status` | `tasks_app_status` | No |
| `GET /api/projects` | `GET /api/apps` | **No.** Only the iOS app calls it |
| `GET /api/projects/{project}/graph` | `GET /api/apps/{app}/graph` | Yes |
| `POST /api/projects/{project}/orchestrate` | `POST /api/apps/{app}/orchestrate` | Yes |
| `POST /api/projects/{project}/suggestions` | `POST /api/apps/{app}/suggestions` | Yes |
| MCP tool `orchestrate_project` (`project`) | `orchestrate_app` (`app`) | Yes |
| `proxy.Client.OrchestrateProject` | `proxy.Client.OrchestrateApp` | No |
| `runner.Client.ProjectGraph`, `Runner.ProjectsDir` | `runner.Client.AppGraph`, `Runner.AppsDir` | No |
| `-projects-dir`, `CLAUDIO_PROJECTS_DIR` | `-apps-dir`, `CLAUDIO_APPS_DIR` | Yes |

## Compatibility rules

Every merge to `main` restarts the macmini's `claudio-server` (git-sync, then `./activate`). The old `claudio-runner` on the PC runs until M8's deploy task, and `claudio-proxy` processes live as long as their sessions. Both keep calling the new server, so:

- The three `/api/projects/{app}/…` routes they use stay.
- Tasks and jobs carry `app` **and** `project`. The old runner starts a task in `~/c/<task.project>`; with that field empty it would run in `~/c` itself.
- If a body has both fields, `app` wins.
- The iOS app is not a constraint. After this plan its Projects tab fails (`GET /api/projects` is gone). `Question` still carries `project`, which costs nothing and keeps the installed inbox decoding.
- The aliases go after the M8 deploy, not in this plan. This finds them all: `grep -rnE 'LegacyProject|/api/projects|orchestrate_project|projects-dir|PROJECTS_DIR' --include='*.go' internal cmd`.

**The migration is one-way.** A server built before this plan can't read a migrated database. To roll back, stop the server and run this on its database before starting the old build:

```sql
DROP INDEX tasks_app_status;
ALTER TABLE tasks RENAME COLUMN app TO project;
ALTER TABLE orchestrate_jobs RENAME COLUMN app TO project;
```

## Files

| File | Change |
|---|---|
| `internal/model/model.go` | Renamed types and fields, `LegacyProject` fields |
| `internal/model/compat.go`, `compat_test.go` (new) | The `app`/`project` JSON handling, all in one file so it is easy to delete |
| `internal/store/tasks.go`, `tasks_test.go`, `store.go`, `store_test.go` | Column names, `renameProjectToApp`, `columns` |
| `internal/store/migrate_test.go` (new) | Opens a pre-rename database |
| `internal/api/api.go`, `tasks.go` and tests | Routes |
| `internal/api/apps_test.go` (new) | New routes, and the old runner's and proxy's calls as raw JSON |
| `internal/proxy/tools.go`, `client.go`, `proxy_test.go` | `orchestrate_app` and its alias |
| `internal/proxy/orchestrate_test.go` (new) | Both tool names |
| `internal/push/apns.go`, `apns_test.go` | Field rename only |
| `internal/runner/*.go`, `cmd/claudio-runner/main.go` | New routes, `AppsDir`, flags |
| `cmd/claudio-runner/main_test.go` (new) | Flag and env aliases |
| `cmd/claudio/main.go`, `main_test.go` | `claudio add <app>` |
| `docs/ROADMAP.md` | Current names, plan 1 checked off |

## Order

Run the tasks in order; each leaves the tree green. For one subagent per package group: Tasks 1–2 (model, codemod, store), Task 3 (api), Tasks 4–5 (proxy, CLI), Task 6 (runner), Task 7 yourself. Do not run them in parallel, since Task 1 edits every package.

Multi-line scripts are wrapped in `bash <<'EOF'` because the login shell here is zsh, which does not split `$files` into words.

---

### Task 1: Rename the types and keep the `project` JSON field

**Files:**
- Create: `internal/model/compat.go`, `internal/model/compat_test.go`
- Modify: `internal/model/model.go`, and every Go file that uses the renamed identifiers (by script)

- [ ] **Step 1: Write the failing test**

Create `internal/model/compat_test.go`:

```go
package model

import (
	"encoding/json"
	"testing"
)

// The old claudio-runner reads task.project and the proxies in open sessions read
// job.project, so every type that names an app writes both keys and accepts either.
func TestAppJSONKeepsLegacyProjectField(t *testing.T) {
	cases := []struct {
		name string
		in   any
		app  func([]byte) (string, string, error) // decodes, returns App and LegacyProject
	}{
		{"Question", Question{App: "claudio"}, func(b []byte) (string, string, error) {
			var v Question
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
		{"Task", Task{App: "claudio"}, func(b []byte) (string, string, error) {
			var v Task
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
		{"AppGraph", AppGraph{App: "claudio"}, func(b []byte) (string, string, error) {
			var v AppGraph
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
		{"CreateTaskRequest", CreateTaskRequest{App: "claudio"}, func(b []byte) (string, string, error) {
			var v CreateTaskRequest
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
		{"OrchestrateJob", OrchestrateJob{App: "claudio"}, func(b []byte) (string, string, error) {
			var v OrchestrateJob
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			var raw map[string]any
			if err := json.Unmarshal(b, &raw); err != nil {
				t.Fatal(err)
			}
			if raw["app"] != "claudio" || raw["project"] != "claudio" {
				t.Fatalf("want app and project both claudio, got %s", b)
			}
			for body, want := range map[string]string{
				`{"app":"claudio"}`:                   "claudio",
				`{"project":"claudio"}`:               "claudio",
				`{"app":"claudio","project":"other"}`: "claudio",
			} {
				app, legacy, err := tc.app([]byte(body))
				if err != nil || app != want || legacy != "" {
					t.Fatalf("%s: app=%q legacy=%q err=%v", body, app, legacy, err)
				}
			}
		})
	}
}

// RunnerWork is what the old runner polls: the names must survive nesting behind pointers.
func TestRunnerWorkCarriesLegacyProject(t *testing.T) {
	b, err := json.Marshal(RunnerWork{
		Kind:           "run",
		Task:           &Task{ID: 1, App: "claudio"},
		OrchestrateJob: &OrchestrateJob{ID: 2, App: "claudio"},
		UpstreamTasks:  []Task{{ID: 3, App: "claudio"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	type legacy struct {
		Project string `json:"project"`
	}
	var old struct {
		Task           legacy   `json:"task"`
		OrchestrateJob legacy   `json:"orchestrate_job"`
		UpstreamTasks  []legacy `json:"upstream_tasks"`
	}
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	if old.Task.Project != "claudio" || old.OrchestrateJob.Project != "claudio" || old.UpstreamTasks[0].Project != "claudio" {
		t.Fatalf("legacy project missing in %s", b)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/model`
Expected: FAIL to build, with `unknown field App in struct literal of type Question` and `undefined: AppGraph`.

- [ ] **Step 3: Rename the identifiers everywhere**

`git ls-files` leaves out the new, still untracked `compat_test.go`. The last two `sd` lines change the JSON tag in the model only; `tools.go` keeps `json:"project"` until Task 4.

```bash
bash <<'EOF'
set -euo pipefail
files=$(git ls-files 'internal/*.go' 'cmd/*.go')
sd 'ProjectSummary' 'AppSummary' $files
sd 'ProjectGraph' 'AppGraph' $files
sd 'ListProjects' 'ListApps' $files
sd 'OrchestrateProject' 'OrchestrateApp' $files
sd 'ProjectsDir' 'AppsDir' $files
sd 'listProjects' 'listApps' $files
sd 'projectGraph' 'appGraph' $files
sd 'orchestrateProject' 'orchestrateApp' $files
sd 'projectsDir' 'appsDir' $files
sd 'defaultProjects' 'defaultAppsDir' $files
sd '\bProject:' 'App:' $files
sd '\.Project\b' '.App' $files
sd '^(\s+)Project(\s+)string(\s+)`json:"project"`' '${1}App${2}string${3}`json:"app"`' internal/model/model.go
sd '^(\s+)Project(\s+)string' '${1}App${2}string' internal/proxy/tools.go
gofmt -w $files
EOF
```

- [ ] **Step 4: Add the `LegacyProject` fields**

In `internal/model/model.go`, add this line right after the `App` field of **`Question`, `Task`, `AppGraph`, `CreateTaskRequest` and `OrchestrateJob`**. Do not add it to `AppSummary`.

```go
	LegacyProject string `json:"project,omitempty"` // old name of App; see compat.go
```

For example:

```go
// CreateTaskRequest is the body of POST /api/tasks.
type CreateTaskRequest struct {
	App           string `json:"app"`
	LegacyProject string `json:"project,omitempty"` // old name of App; see compat.go
	Title         string `json:"title,omitempty"`
	Prompt        string `json:"prompt"`
}
```

Then fix the comments the script left behind:

```bash
bash <<'EOF'
f=internal/model/model.go
sd -F "// Task is a queued or running prompt for a project." "// Task is a queued or running prompt for an app (a repo, ~/c/<app>)." $f
sd -F "a project's dependency graph (task or question)" "an app's dependency graph (task or question)" $f
sd -F "a directed edge on a project's dependency graph" "a directed edge on an app's dependency graph" $f
sd -F "lists counts for one project on the Projects tab" "lists counts for one app on the Apps tab" $f
sd -F "GET /api/projects/{project}/graph" "GET /api/apps/{app}/graph" $f
sd -F "POST /api/projects/{project}/orchestrate" "POST /api/apps/{app}/orchestrate" $f
sd -F "POST /api/projects/{project}/suggestions" "POST /api/apps/{app}/suggestions" $f
gofmt -w $f
EOF
```

- [ ] **Step 5: Write the JSON methods**

Create `internal/model/compat.go`:

```go
package model

import "encoding/json"

// The JSON API calls an app `app`. Until M8 ships, it also writes and reads the old
// `project` name: the claudio-runner on the PC and the claudio-proxy of sessions that are
// already open predate the rename. The old name is a real struct field, not something
// MarshalJSON adds to the output, because the MCP SDK validates tool results against a
// schema it infers from the struct's fields and rejects unknown ones.

// adoptLegacyApp fills app from the old name when only that was sent, then clears the old one.
func adoptLegacyApp(app, legacy *string) {
	if *app == "" {
		*app = *legacy
	}
	*legacy = ""
}

func (q Question) MarshalJSON() ([]byte, error) {
	type wire Question
	q.LegacyProject = q.App
	return json.Marshal(wire(q))
}

func (q *Question) UnmarshalJSON(b []byte) error {
	type wire Question
	if err := json.Unmarshal(b, (*wire)(q)); err != nil {
		return err
	}
	adoptLegacyApp(&q.App, &q.LegacyProject)
	return nil
}

func (t Task) MarshalJSON() ([]byte, error) {
	type wire Task
	t.LegacyProject = t.App
	return json.Marshal(wire(t))
}

func (t *Task) UnmarshalJSON(b []byte) error {
	type wire Task
	if err := json.Unmarshal(b, (*wire)(t)); err != nil {
		return err
	}
	adoptLegacyApp(&t.App, &t.LegacyProject)
	return nil
}

func (g AppGraph) MarshalJSON() ([]byte, error) {
	type wire AppGraph
	g.LegacyProject = g.App
	return json.Marshal(wire(g))
}

func (g *AppGraph) UnmarshalJSON(b []byte) error {
	type wire AppGraph
	if err := json.Unmarshal(b, (*wire)(g)); err != nil {
		return err
	}
	adoptLegacyApp(&g.App, &g.LegacyProject)
	return nil
}

func (r CreateTaskRequest) MarshalJSON() ([]byte, error) {
	type wire CreateTaskRequest
	r.LegacyProject = r.App
	return json.Marshal(wire(r))
}

func (r *CreateTaskRequest) UnmarshalJSON(b []byte) error {
	type wire CreateTaskRequest
	if err := json.Unmarshal(b, (*wire)(r)); err != nil {
		return err
	}
	adoptLegacyApp(&r.App, &r.LegacyProject)
	return nil
}

func (j OrchestrateJob) MarshalJSON() ([]byte, error) {
	type wire OrchestrateJob
	j.LegacyProject = j.App
	return json.Marshal(wire(j))
}

func (j *OrchestrateJob) UnmarshalJSON(b []byte) error {
	type wire OrchestrateJob
	if err := json.Unmarshal(b, (*wire)(j)); err != nil {
		return err
	}
	adoptLegacyApp(&j.App, &j.LegacyProject)
	return nil
}
```

- [ ] **Step 6: Run all tests**

Run: `go vet ./... && go test ./...`
Expected: PASS in every package. The database still has its `project` columns and the routes are still `/api/projects`; the next tasks change those.

- [ ] **Step 7: Commit**

```bash
git add internal cmd
git commit -m "Rename project to app in the Go types, keeping the project JSON field

The old claudio-runner and open claudio-proxy sessions still read project."
```

---

### Task 2: Migrate the SQLite columns

**Files:**
- Create: `internal/store/migrate_test.go`
- Modify: `internal/store/tasks.go`, `internal/store/tasks_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/store/migrate_test.go`:

```go
package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"claudio/internal/model"
)

// preRenameSchema is the schema claudio-server created before M8, when an app was called a
// project. Keep it as it was: the macmini's live database started out like this.
const preRenameSchema = `
CREATE TABLE sessions (id TEXT PRIMARY KEY, machine TEXT NOT NULL, cwd TEXT NOT NULL, last_heartbeat INTEGER NOT NULL);
CREATE TABLE questions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	machine TEXT NOT NULL,
	cwd TEXT NOT NULL,
	question TEXT NOT NULL,
	header TEXT NOT NULL,
	options_json TEXT NOT NULL,
	multi_select INTEGER NOT NULL,
	summary TEXT NOT NULL,
	attention TEXT NOT NULL,
	status TEXT NOT NULL,
	answer_json TEXT,
	created_at INTEGER NOT NULL,
	answered_at INTEGER,
	task_id INTEGER
);
CREATE TABLE tasks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project TEXT NOT NULL,
	title TEXT NOT NULL,
	prompt TEXT NOT NULL,
	status TEXT NOT NULL,
	orchestrator_needed INTEGER NOT NULL DEFAULT 1,
	orchestrator_error TEXT NOT NULL DEFAULT '',
	runner_machine TEXT NOT NULL DEFAULT '',
	worktree_path TEXT NOT NULL DEFAULT '',
	branch TEXT NOT NULL DEFAULT '',
	tmux_session TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	started_at INTEGER,
	completed_at INTEGER
);
CREATE INDEX tasks_project_status ON tasks(project, status);
CREATE TABLE task_dependencies (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id INTEGER NOT NULL,
	dep_kind TEXT NOT NULL,
	dep_id INTEGER NOT NULL,
	source TEXT NOT NULL,
	reason TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	UNIQUE(task_id, dep_kind, dep_id)
);
CREATE INDEX task_deps_task ON task_dependencies(task_id);
CREATE TABLE orchestrate_jobs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project TEXT NOT NULL,
	document_path TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
INSERT INTO tasks(id, project, title, prompt, status, orchestrator_needed, created_at) VALUES
	(3, 'claudio', 'Plan', 'write it', 'done', 0, 1000),
	(4, 'claudio', 'Execute', 'run it', 'queued', 0, 2000),
	(5, 'mema', 'Other', 'other app', 'draft', 0, 3000);
INSERT INTO task_dependencies(task_id, dep_kind, dep_id, source, created_at) VALUES (4, 'task', 3, 'orchestrator', 2000);
INSERT INTO orchestrate_jobs(id, project, document_path, summary, created_at) VALUES (7, 'claudio', 'docs/plan.md', 'ready', 4000);
`

func TestOpenRenamesProjectToAppInOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(preRenameSchema); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	// Twice: the server reopens the migrated file at every restart.
	for i := 1; i <= 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		checkMigrated(t, s)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func checkMigrated(t *testing.T, s *Store) {
	t.Helper()
	for _, table := range []string{"tasks", "orchestrate_jobs"} {
		cols, err := s.columns(table)
		if err != nil || !cols["app"] || cols["project"] {
			t.Fatalf("%s columns: %v, %v", table, cols, err)
		}
	}
	var indexes int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='tasks_app_status'`).Scan(&indexes); err != nil || indexes != 1 {
		t.Fatalf("tasks_app_status: %d, %v", indexes, err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='tasks_project_status'`).Scan(&indexes); err != nil || indexes != 0 {
		t.Fatalf("tasks_project_status should be gone: %d, %v", indexes, err)
	}

	g, err := s.AppGraph("claudio")
	if err != nil || len(g.Nodes) != 2 || len(g.Edges) != 1 {
		t.Fatalf("graph: %+v, %v", g, err)
	}
	ready, err := s.NextReadyTask()
	if err != nil || ready == nil || ready.ID != 4 || ready.App != "claudio" {
		t.Fatalf("ready task: %+v, %v", ready, err)
	}
	other, err := s.GetTask(5)
	if err != nil || other.App != "mema" || other.Status != model.TaskStatusDraft {
		t.Fatalf("task 5: %+v, %v", other, err)
	}
	job, err := s.NextOrchestrateJob()
	if err != nil || job == nil || job.ID != 7 || job.App != "claudio" || job.DocumentPath != "docs/plan.md" {
		t.Fatalf("job: %+v, %v", job, err)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/store -run TestOpenRenames`
Expected: FAIL to build, with `s.columns undefined`.

- [ ] **Step 3: Rename the columns and variables in the store**

```bash
bash <<'EOF'
set -euo pipefail
files="internal/store/tasks.go internal/store/tasks_test.go"
sd 'tasks_project_status' 'tasks_app_status' $files
sd '\ba project\b' 'an app' $files
sd '\bproject\b' 'app' $files
sd '\bbyProj\b' 'byApp' $files
sd '\bprojs\b' 'apps' $files
gofmt -w $files
EOF
```

- [ ] **Step 4: Write the migration**

In `internal/store/tasks.go`, replace the whole `migrateTasks` function with these three functions:

```go
func (s *Store) migrateTasks() error {
	// First: taskSchema indexes tasks.app, which an old database does not have yet.
	if err := s.renameProjectToApp(); err != nil {
		return err
	}
	if _, err := s.db.Exec(taskSchema); err != nil {
		return fmt.Errorf("task schema: %w", err)
	}
	cols, err := s.columns("questions")
	if err != nil {
		return err
	}
	if !cols["task_id"] {
		if _, err := s.db.Exec(`ALTER TABLE questions ADD COLUMN task_id INTEGER`); err != nil {
			return fmt.Errorf("add questions.task_id: %w", err)
		}
	}
	return nil
}

// renameProjectToApp moves a database from before M8 to the name `app` for a repo. It does
// nothing on a new database (no tables yet) or on one that is already renamed.
func (s *Store) renameProjectToApp() error {
	var old []string
	for _, table := range []string{"tasks", "orchestrate_jobs"} {
		cols, err := s.columns(table)
		if err != nil {
			return err
		}
		if cols["project"] {
			old = append(old, table)
		}
	}
	if len(old) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range old {
		if _, err := tx.Exec(`ALTER TABLE ` + table + ` RENAME COLUMN project TO app`); err != nil {
			return fmt.Errorf("rename %s.project: %w", table, err)
		}
	}
	if _, err := tx.Exec(`DROP INDEX IF EXISTS tasks_project_status`); err != nil { // taskSchema creates tasks_app_status
		return fmt.Errorf("drop tasks_project_status: %w", err)
	}
	return tx.Commit()
}

// columns returns the column names of table; none when the table does not exist.
func (s *Store) columns(table string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}
```

The rename has to run before `taskSchema`: `CREATE TABLE IF NOT EXISTS` leaves an old table alone, and then `CREATE INDEX … ON tasks(app, status)` would fail with "no such column: app", so the server would not start.

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal; go vet ./... && go test ./internal/store ./internal/api`
Expected: PASS, and `gofmt` lists nothing. `TestMigrateTasksIdempotent` still covers a database created with the new names.

- [ ] **Step 6: Commit**

```bash
git add internal/store
git commit -m "Rename the project columns to app when opening an old database"
```

---

### Task 3: Add the /api/apps routes

**Files:**
- Create: `internal/api/apps_test.go`
- Modify: `internal/api/api.go:47-50`, `internal/api/tasks.go`, `internal/api/tasks_test.go`, `internal/api/runner_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/api/apps_test.go`:

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/model"
)

// The new names, end to end: /api/apps routes and the app field.
func TestAppRoutes(t *testing.T) {
	srv := newServer(t)
	orch := post(t, srv.URL+"/api/apps/claudio/orchestrate", model.OrchestrateRequest{Summary: "plan"})
	var job model.OrchestrateJob
	json.NewDecoder(orch.Body).Decode(&job)
	orch.Body.Close()
	if orch.StatusCode != 200 || job.ID == 0 || job.App != "claudio" {
		t.Fatalf("orchestrate: status=%d job=%+v", orch.StatusCode, job)
	}

	sug := post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{
		JobID: job.ID, NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
	})
	sug.Body.Close()
	if sug.StatusCode != 200 {
		t.Fatalf("suggestions: %d", sug.StatusCode)
	}

	var g model.AppGraph
	getJSON(t, srv.URL+"/api/apps/claudio/graph", &g)
	if g.App != "claudio" || len(g.Nodes) != 1 || g.Nodes[0].Task.App != "claudio" {
		t.Fatalf("graph: %+v", g)
	}

	var apps []model.AppSummary
	getJSON(t, srv.URL+"/api/apps", &apps)
	if len(apps) != 1 || apps[0].App != "claudio" || apps[0].Draft != 1 {
		t.Fatalf("apps: %+v", apps)
	}
}

// What the claudio-runner and claudio-proxy built before the rename do: they use the
// /api/projects routes and only know the project field. Raw JSON on purpose, so this test
// does not follow the model types.
func TestLegacyRunnerAndProxyStillWork(t *testing.T) {
	srv := newServer(t)
	postRaw := func(path, body string, out any) {
		t.Helper()
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("POST %s: %d", path, resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	type legacyTask struct {
		ID      int64  `json:"id"`
		Project string `json:"project"`
	}
	type legacyWork struct {
		Kind           string      `json:"kind"`
		Task           *legacyTask `json:"task"`
		OrchestrateJob *legacyTask `json:"orchestrate_job"`
	}

	// Old proxy: orchestrate_project.
	var job legacyTask
	postRaw("/api/projects/claudio/orchestrate", `{"summary":"plan"}`, &job)
	if job.ID == 0 || job.Project != "claudio" {
		t.Fatalf("job: %+v", job)
	}

	// Old runner: polls the job, reads the graph, posts the suggestions.
	var work legacyWork
	getJSON(t, srv.URL+"/api/runner/next?timeout=1", &work)
	if work.Kind != "orchestrate" || work.OrchestrateJob == nil || work.OrchestrateJob.Project != "claudio" {
		t.Fatalf("work: %+v", work)
	}
	var graph struct {
		Project string `json:"project"`
	}
	getJSON(t, srv.URL+"/api/projects/claudio/graph", &graph)
	if graph.Project != "claudio" {
		t.Fatalf("graph: %+v", graph)
	}
	var applied struct {
		Tasks []legacyTask `json:"tasks"`
	}
	postRaw("/api/projects/claudio/suggestions", fmt.Sprintf(`{"job_id":%d,"new_tasks":[{"client_id":"a","title":"A","prompt":"do a"}]}`, job.ID), &applied)
	if len(applied.Tasks) != 1 || applied.Tasks[0].Project != "claudio" {
		t.Fatalf("applied: %+v", applied)
	}

	// Old CLI: creates a task with project; the approved task reaches the old runner with it.
	var created legacyTask
	postRaw("/api/tasks", `{"project":"mema","prompt":"go"}`, &created)
	if created.Project != "mema" {
		t.Fatalf("created: %+v", created)
	}
	postRaw("/api/projects/mema/suggestions", `{}`, &applied) // clears orchestrator_needed
	queued := model.TaskStatusQueued
	doReq(t, http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", srv.URL, created.ID), model.UpdateTaskRequest{Status: &queued}).Body.Close()
	work = legacyWork{}
	getJSON(t, srv.URL+"/api/runner/next?timeout=1", &work)
	if work.Kind != "run" || work.Task == nil || work.Task.ID != created.ID || work.Task.Project != "mema" {
		t.Fatalf("run work: %+v", work)
	}
}

func getJSON(t *testing.T, url string, out any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d", url, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatal(err)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/api -run 'TestAppRoutes|TestLegacy'`
Expected: `TestAppRoutes` FAILS with `orchestrate: status=404`. `TestLegacyRunnerAndProxyStillWork` already passes and must stay that way.

- [ ] **Step 3: Register the routes**

In `internal/api/api.go`:

```diff
--- a/internal/api/api.go
+++ b/internal/api/api.go
@@ -44,10 +44,14 @@ func (s *Server) Handler() http.Handler {
 	mux.HandleFunc("POST /api/questions/{id}/answer", s.answer)
 	mux.HandleFunc("POST /api/devices", s.registerDevice)
 	mux.HandleFunc("DELETE /api/devices/{token}", s.deleteDevice)
-	mux.HandleFunc("GET /api/projects", s.listApps)
-	mux.HandleFunc("GET /api/projects/{project}/graph", s.appGraph)
-	mux.HandleFunc("POST /api/projects/{project}/orchestrate", s.orchestrateApp)
-	mux.HandleFunc("POST /api/projects/{project}/suggestions", s.applySuggestions)
+	mux.HandleFunc("GET /api/apps", s.listApps)
+	// /api/projects/{app}/... is the old name of these routes, for the claudio-runner and
+	// claudio-proxy processes started before M8.
+	for _, app := range []string{"/api/apps/{app}", "/api/projects/{app}"} {
+		mux.HandleFunc("GET "+app+"/graph", s.appGraph)
+		mux.HandleFunc("POST "+app+"/orchestrate", s.orchestrateApp)
+		mux.HandleFunc("POST "+app+"/suggestions", s.applySuggestions)
+	}
 	mux.HandleFunc("GET /api/tasks", s.listTasks)
 	mux.HandleFunc("POST /api/tasks", s.createTask)
 	mux.HandleFunc("PATCH /api/tasks/{id}", s.updateTask)
```

- [ ] **Step 4: Read the new path value, and move the other tests to the new routes**

```bash
bash <<'EOF'
set -euo pipefail
sd 'PathValue\("project"\)' 'PathValue("app")' internal/api/tasks.go
sd '/api/projects' '/api/apps' internal/api/tasks_test.go internal/api/runner_test.go
sd 'in project "claudio"' 'in app "claudio"' internal/api/tasks_test.go
sd 'byProj' 'byApp' internal/api/tasks_test.go
EOF
```

- [ ] **Step 5: Run the tests**

Run: `go vet ./... && go test ./internal/api ./internal/proxy ./internal/runner`
Expected: PASS. The proxy and runner clients still call `/api/projects/…` here, so their tests exercise the aliases.

- [ ] **Step 6: Commit**

```bash
git add internal/api
git commit -m "Serve /api/apps, keeping /api/projects/{app}/... for old clients"
```

---

### Task 4: Add the orchestrate_app MCP tool

**Files:**
- Create: `internal/proxy/orchestrate_test.go`
- Modify: `internal/proxy/tools.go`, `internal/proxy/client.go`, `internal/proxy/proxy_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/proxy/orchestrate_test.go`:

```go
package proxy

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// orchestrate_app is the tool; orchestrate_project is its old name, which skills and prompts
// written before M8 still call. Both must queue the same job and return both app names.
func TestOrchestrateAppAndItsOldName(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	for tool, arg := range map[string]string{"orchestrate_app": "app", "orchestrate_project": "project"} {
		t.Run(tool, func(t *testing.T) {
			res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      tool,
				Arguments: map[string]any{arg: "claudio", "document_path": "docs/plan.md", "summary": "plan ready"},
			})
			if err != nil || res.IsError {
				t.Fatalf("%s failed: %v, %+v", tool, err, res)
			}
			var out struct {
				Job struct {
					ID           int64  `json:"id"`
					App          string `json:"app"`
					Project      string `json:"project"`
					DocumentPath string `json:"document_path"`
					Summary      string `json:"summary"`
				} `json:"job"`
			}
			b, _ := json.Marshal(res.StructuredContent)
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatal(err)
			}
			j := out.Job
			if j.ID == 0 || j.App != "claudio" || j.Project != "claudio" || j.DocumentPath != "docs/plan.md" || j.Summary != "plan ready" {
				t.Fatalf("unexpected job: %s", b)
			}

			res, err = h.session.CallTool(context.Background(), &mcp.CallToolParams{
				Name: tool, Arguments: map[string]any{arg: ""},
			})
			if err == nil && !res.IsError {
				t.Fatalf("%s accepted an empty %s", tool, arg)
			}
		})
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/proxy -run TestOrchestrateApp`
Expected: FAIL with `unknown tool "orchestrate_app"`.

- [ ] **Step 3: Add the tool, its alias and the new route**

The two tools have separate input types because the SDK derives each tool's required arguments from the struct.

```diff
--- a/internal/proxy/client.go
+++ b/internal/proxy/client.go
@@ -142,10 +142,10 @@ func (c *Client) CompleteTask(ctx context.Context, id int64, summary string) (mo
 	return out, err
 }
 
-// OrchestrateApp queues an orchestrator job for a project.
-func (c *Client) OrchestrateApp(ctx context.Context, project, documentPath, summary string) (model.OrchestrateJob, error) {
+// OrchestrateApp queues an orchestrator job for an app.
+func (c *Client) OrchestrateApp(ctx context.Context, app, documentPath, summary string) (model.OrchestrateJob, error) {
 	var out model.OrchestrateJob
-	path := "/api/projects/" + url.PathEscape(project) + "/orchestrate"
+	path := "/api/apps/" + url.PathEscape(app) + "/orchestrate"
 	_, err := c.do(ctx, "POST", path, model.OrchestrateRequest{DocumentPath: documentPath, Summary: summary}, &out)
 	return out, err
 }
--- a/internal/proxy/tools.go
+++ b/internal/proxy/tools.go
@@ -75,14 +75,21 @@ type CompleteTaskOutput struct {
 	Task model.Task `json:"task"`
 }
 
-// OrchestrateInput is the orchestrate_project argument.
+// OrchestrateInput is the orchestrate_app argument.
 type OrchestrateInput struct {
-	App          string `json:"project" jsonschema:"project name to orchestrate"`
+	App          string `json:"app" jsonschema:"app to orchestrate: the name of its repo folder in ~/c"`
 	DocumentPath string `json:"document_path,omitempty" jsonschema:"optional path to a plan or design document to split into draft tasks"`
 	Summary      string `json:"summary,omitempty" jsonschema:"optional summary or context for the orchestrator"`
 }
 
-// OrchestrateOutput is the orchestrate_project result.
+// OrchestrateProjectInput is the argument of orchestrate_project, the old name of orchestrate_app.
+type OrchestrateProjectInput struct {
+	Project      string `json:"project" jsonschema:"app to orchestrate: the name of its repo folder in ~/c"`
+	DocumentPath string `json:"document_path,omitempty" jsonschema:"optional path to a plan or design document to split into draft tasks"`
+	Summary      string `json:"summary,omitempty" jsonschema:"optional summary or context for the orchestrator"`
+}
+
+// OrchestrateOutput is the orchestrate_app result.
 type OrchestrateOutput struct {
 	Job model.OrchestrateJob `json:"job"`
 }
@@ -94,7 +101,7 @@ Each answer has selected option labels, an optional note, or free text instead o
 If the result has pending=true, call ask_question again with exactly the same questions: it reattaches to the same cards.
 After a restart or resume, if an earlier ask_question has no result, call it again with the same questions: answered cards come back at once.`
 
-// Register adds ask_question, record_answer and open_questions to s.
+// Register adds the Claudio tools to s.
 func Register(s *mcp.Server, c *Client, opt Options) {
 	mcp.AddTool(s, &mcp.Tool{Name: "ask_question", Description: askDescription}, func(ctx context.Context, req *mcp.CallToolRequest, in AskInput) (*mcp.CallToolResult, AskOutput, error) {
 		out, err := ask(ctx, req, c, opt, in)
@@ -112,7 +119,7 @@ func Register(s *mcp.Server, c *Client, opt Options) {
 			}
 			return nil, out, nil
 		})
-	mcp.AddTool(s, &mcp.Tool{Name: "open_questions", Description: "List this project's open inbox cards and those answered in the last 24 hours, for this machine. Use after a resume to find questions you were waiting on."},
+	mcp.AddTool(s, &mcp.Tool{Name: "open_questions", Description: "List this app's open inbox cards and those answered in the last 24 hours, for this machine. Use after a resume to find questions you were waiting on."},
 		func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, OpenOutput, error) {
 			qs, err := c.Mine(ctx)
 			if qs == nil {
@@ -135,17 +142,24 @@ func Register(s *mcp.Server, c *Client, opt Options) {
 			}
 			return nil, CompleteTaskOutput{Task: task}, nil
 		})
-	mcp.AddTool(s, &mcp.Tool{Name: "orchestrate_project", Description: "Queue an orchestrator pass for a Claudio project (optionally pointing at a plan/document path) so claudio-runner generates draft tasks and dependencies."},
+	mcp.AddTool(s, &mcp.Tool{Name: "orchestrate_app", Description: "Queue an orchestrator pass for a Claudio app (optionally pointing at a plan/document path) so claudio-runner generates draft tasks and dependencies."},
 		func(ctx context.Context, req *mcp.CallToolRequest, in OrchestrateInput) (*mcp.CallToolResult, OrchestrateOutput, error) {
-			if in.App == "" {
-				return nil, OrchestrateOutput{}, fmt.Errorf("project is required")
-			}
-			job, err := c.OrchestrateApp(ctx, in.App, in.DocumentPath, in.Summary)
-			if err != nil {
-				return nil, OrchestrateOutput{}, err
-			}
-			return nil, OrchestrateOutput{Job: job}, nil
+			out, err := orchestrate(ctx, c, in)
+			return nil, out, err
 		})
+	mcp.AddTool(s, &mcp.Tool{Name: "orchestrate_project", Description: "Deprecated: old name of orchestrate_app. Use orchestrate_app."},
+		func(ctx context.Context, req *mcp.CallToolRequest, in OrchestrateProjectInput) (*mcp.CallToolResult, OrchestrateOutput, error) {
+			out, err := orchestrate(ctx, c, OrchestrateInput{App: in.Project, DocumentPath: in.DocumentPath, Summary: in.Summary})
+			return nil, out, err
+		})
+}
+
+func orchestrate(ctx context.Context, c *Client, in OrchestrateInput) (OrchestrateOutput, error) {
+	if in.App == "" {
+		return OrchestrateOutput{}, fmt.Errorf("app is required")
+	}
+	job, err := c.OrchestrateApp(ctx, in.App, in.DocumentPath, in.Summary)
+	return OrchestrateOutput{Job: job}, err
 }
 
 func ask(ctx context.Context, req *mcp.CallToolRequest, c *Client, opt Options, in AskInput) (AskOutput, error) {
```

- [ ] **Step 4: Remove the old orchestrate check from `proxy_test.go`**

The new test replaces it. In `internal/proxy/proxy_test.go`:

1. Rename `TestCompleteTaskAndOrchestrateAppTools` to `TestCompleteTaskTool`.
2. In that test, delete everything from the `res, err := h.session.CallTool(...)` that calls `orchestrate_project` up to, but not including, the comment `// Missing task_id when Client.TaskID is nil should return an error.`
3. In the call right after that comment, change `res, err =` to `res, err :=`.
4. In `createRunningTask`, rename the parameter `project` to `app`, and `App: project` to `App: app`.

The start of the test then reads:

```go
func TestCompleteTaskTool(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	task := createRunningTask(t, h.srv.URL, "claudio", "T1", "go")

	// Missing task_id when Client.TaskID is nil should return an error.
	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "complete_task",
		Arguments: map[string]any{"summary": "no id"},
	})
```

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal; go vet ./... && go test ./internal/proxy`
Expected: PASS. `complete_task` passing also shows that a task with both JSON fields satisfies the SDK's output schema.

- [ ] **Step 6: Commit**

```bash
git add internal/proxy
git commit -m "Add the orchestrate_app MCP tool, with orchestrate_project as its old name"
```

---

### Task 5: claudio add <app>

**Files:**
- Modify: `cmd/claudio/main.go`, `cmd/claudio/main_test.go`

The argument is positional, so only names and help text change. The CLI sends both JSON fields, so a new CLI also works against a server that has not restarted yet.

- [ ] **Step 1: Make the test expect both fields, and rename the argument**

```diff
--- a/cmd/claudio/main.go
+++ b/cmd/claudio/main.go
@@ -2,7 +2,7 @@
 // Subcommands:
 //
 //	claudio done [--summary "..."] [task-id]
-//	claudio add [--title "..."] <project> "<prompt>"
+//	claudio add [--title "..."] <app> "<prompt>"
 package main
 
 import (
@@ -64,12 +64,12 @@ func run(baseURL string, client *http.Client, args []string, envTaskID string) e
 			return err
 		}
 		if fs.NArg() < 2 {
-			return fmt.Errorf("usage: claudio add [--title ...] <project> <prompt>")
+			return fmt.Errorf("usage: claudio add [--title ...] <app> <prompt>")
 		}
-		project := fs.Arg(0)
+		app := fs.Arg(0)
 		prompt := strings.Join(fs.Args()[1:], " ")
 		var out model.Task
-		if err := postJSON(client, baseURL+"/api/tasks", model.CreateTaskRequest{App: project, Title: *title, Prompt: prompt}, &out); err != nil {
+		if err := postJSON(client, baseURL+"/api/tasks", model.CreateTaskRequest{App: app, Title: *title, Prompt: prompt}, &out); err != nil {
 			return err
 		}
 		fmt.Printf("task #%d (%s) queued for orchestrator in %s\n", out.ID, out.Title, out.App)
--- a/cmd/claudio/main_test.go
+++ b/cmd/claudio/main_test.go
@@ -26,7 +26,7 @@ func TestCLIDoneAndAdd(t *testing.T) {
 	if err := run(srv.URL, srv.Client(), []string{"add", "--title", "My task", "claudio", "do", "thing"}, ""); err != nil {
 		t.Fatal(err)
 	}
-	if gotPath != "/api/tasks" || gotBody["project"] != "claudio" || gotBody["title"] != "My task" || gotBody["prompt"] != "do thing" {
+	if gotPath != "/api/tasks" || gotBody["app"] != "claudio" || gotBody["project"] != "claudio" || gotBody["title"] != "My task" || gotBody["prompt"] != "do thing" {
 		t.Fatalf("unexpected add request: %s %+v", gotPath, gotBody)
 	}
 
```

- [ ] **Step 2: Run the tests**

Run: `go vet ./cmd/claudio && go test ./cmd/claudio`
Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add cmd/claudio
git commit -m "Call the claudio add argument <app>"
```

---

### Task 6: Runner routes and -apps-dir

**Files:**
- Create: `cmd/claudio-runner/main_test.go`
- Modify: `cmd/claudio-runner/main.go`, `internal/runner/client.go`, `internal/runner/orchestrator.go`, `internal/runner/client_test.go`, `internal/runner/runner_test.go`

- [ ] **Step 1: Write the failing flag test**

Create `cmd/claudio-runner/main_test.go`:

```go
package main

import (
	"flag"
	"testing"
)

func TestAppsDirFlag(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		args []string
		want string
	}{
		{"default", nil, nil, "/home/u/c"},
		{"env", map[string]string{"CLAUDIO_APPS_DIR": "/apps"}, nil, "/apps"},
		{"old env", map[string]string{"CLAUDIO_PROJECTS_DIR": "/old"}, nil, "/old"},
		{"new env wins over old", map[string]string{"CLAUDIO_APPS_DIR": "/apps", "CLAUDIO_PROJECTS_DIR": "/old"}, nil, "/apps"},
		{"flag wins over env", map[string]string{"CLAUDIO_APPS_DIR": "/apps"}, []string{"-apps-dir", "/flag"}, "/flag"},
		{"old flag", nil, []string{"-projects-dir", "/flag"}, "/flag"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := flag.NewFlagSet("claudio-runner", flag.ContinueOnError)
			dir := appsDirFlag(fs, func(k string) string { return tc.env[k] }, "/home/u")
			if err := fs.Parse(tc.args); err != nil {
				t.Fatal(err)
			}
			if *dir != tc.want {
				t.Fatalf("got %q, want %q", *dir, tc.want)
			}
		})
	}
}
```

- [ ] **Step 2: Point the runner's tests at the new routes**

```bash
sd '/api/projects' '/api/apps' internal/runner/client_test.go internal/runner/runner_test.go
```

- [ ] **Step 3: Run them and see them fail**

Run: `go test ./cmd/claudio-runner ./internal/runner`
Expected: `cmd/claudio-runner` FAILS to build with `undefined: appsDirFlag`; `TestClientEndpoints` FAILS with `HTTP 404 /api/projects/claudio/graph`.

- [ ] **Step 4: Add the flag and its old name**

```diff
--- a/cmd/claudio-runner/main.go
+++ b/cmd/claudio-runner/main.go
@@ -2,6 +2,7 @@
 package main
 
 import (
+	"cmp"
 	"context"
 	"flag"
 	"log"
@@ -25,16 +26,12 @@ func main() {
 			defaultSlots = n
 		}
 	}
-	defaultAppsDir := os.Getenv("CLAUDIO_PROJECTS_DIR")
-	if defaultAppsDir == "" {
-		home, _ := os.UserHomeDir()
-		defaultAppsDir = filepath.Join(home, "c")
-	}
+	home, _ := os.UserHomeDir()
 	host, _ := os.Hostname()
 
 	serverURL := flag.String("url", defaultURL, "claudio-server base URL")
 	slots := flag.Int("slots", defaultSlots, "maximum concurrent running tasks")
-	appsDir := flag.String("projects-dir", defaultAppsDir, "directory containing <project> repos")
+	appsDir := appsDirFlag(flag.CommandLine, os.Getenv, home)
 	machine := flag.String("machine", host, "runner machine name")
 	clautoBin := flag.String("clauto", "clauto", "path to clauto executable")
 	clautonBin := flag.String("clauton", "clauton", "path to clauton executable")
@@ -52,8 +49,17 @@ func main() {
 		Slots:        *slots,
 		ClautonBin:   *clautonBin,
 	}
-	log.Printf("claudio-runner starting: machine=%s slots=%d projects=%s server=%s", *machine, *slots, *appsDir, *serverURL)
+	log.Printf("claudio-runner starting: machine=%s slots=%d apps=%s server=%s", *machine, *slots, *appsDir, *serverURL)
 	if err := r.Run(ctx); err != nil && ctx.Err() == nil {
 		log.Fatalf("claudio-runner exited: %v", err)
 	}
 }
+
+// appsDirFlag defines -apps-dir and its old name -projects-dir on fs, both setting the
+// returned value. The default is $CLAUDIO_APPS_DIR, then its old name, then <home>/c.
+func appsDirFlag(fs *flag.FlagSet, getenv func(string) string, home string) *string {
+	def := cmp.Or(getenv("CLAUDIO_APPS_DIR"), getenv("CLAUDIO_PROJECTS_DIR"), filepath.Join(home, "c"))
+	dir := fs.String("apps-dir", def, "directory containing <app> repos")
+	fs.StringVar(dir, "projects-dir", def, "deprecated: old name of -apps-dir")
+	return dir
+}
```

- [ ] **Step 5: Use the new routes and wording in the runner**

```diff
--- a/internal/runner/client.go
+++ b/internal/runner/client.go
@@ -56,14 +56,14 @@ func (c *Client) ListRunningTasks(ctx context.Context, runnerMachine string) ([]
 	return out, err
 }
 
-func (c *Client) AppGraph(ctx context.Context, project string) (model.AppGraph, error) {
+func (c *Client) AppGraph(ctx context.Context, app string) (model.AppGraph, error) {
 	var out model.AppGraph
-	err := c.doJSON(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(project)+"/graph", nil, &out)
+	err := c.doJSON(ctx, http.MethodGet, "/api/apps/"+url.PathEscape(app)+"/graph", nil, &out)
 	return out, err
 }
 
-func (c *Client) PostSuggestions(ctx context.Context, project string, req model.SuggestionsRequest) error {
-	return c.doJSON(ctx, http.MethodPost, "/api/projects/"+url.PathEscape(project)+"/suggestions", req, nil)
+func (c *Client) PostSuggestions(ctx context.Context, app string, req model.SuggestionsRequest) error {
+	return c.doJSON(ctx, http.MethodPost, "/api/apps/"+url.PathEscape(app)+"/suggestions", req, nil)
 }
 
 func (c *Client) ClaimTask(ctx context.Context, id int64, req model.ClaimRequest) (model.Task, error) {
```

Then the orchestrator's prompt. Leave "project steps/milestones" in its rule 3; there it means a project in the new sense.

```bash
bash <<'EOF'
f=internal/runner/orchestrator.go
sd -F "Analyze the project's current" "Analyze the app's current" $f
sd -F '## Current Project Graph (JSON)' '## Current App Graph (JSON)' $f
EOF
```

- [ ] **Step 6: Run the tests**

Run: `gofmt -l internal cmd; go vet ./... && go test ./cmd/... ./internal/runner`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/runner cmd/claudio-runner
git commit -m "Point claudio-runner at /api/apps and add -apps-dir"
```

---

### Task 7: Check against the old runner and the live data

**Files:**
- Modify: `docs/ROADMAP.md`

The two scripts are throwaway: keep them in `/tmp` and do not commit them. Run them from the repo root.

- [ ] **Step 1: Run everything with the race detector**

Run: `go vet ./... && go test -race ./...`
Expected: PASS in every package.

- [ ] **Step 2: Check that only the aliases still say project**

Run: `grep -rni project --include='*.go' internal cmd | grep -vE '_test\.go|compat\.go'`
Expected, and nothing else: the `LegacyProject` fields in `model.go`, `renameProjectToApp` in `store/tasks.go`, the alias comment and prefix in `api/api.go`, `OrchestrateProjectInput` and `orchestrate_project` in `proxy/tools.go`, "project steps/milestones" in `runner/orchestrator.go`, and `-projects-dir`/`CLAUDIO_PROJECTS_DIR` in `cmd/claudio-runner/main.go`.

- [ ] **Step 3: Run a runner built before the rename against the new server**

It uses a temporary database, port 4699, and fake `clauto`, `clauton` and `tmux`, so it cannot touch the real queue. Save as `/tmp/m8-old-runner.sh`:

```bash
#!/usr/bin/env bash
# Old claudio-runner (built from the commit before the rename) against the new claudio-server.
set -euo pipefail
repo=$(git rev-parse --show-toplevel)
base=$1 # last commit before the rename
work=$(mktemp -d)
trap 'kill $(jobs -p) 2>/dev/null || true; rm -rf "$work"' EXIT

mkdir -p "$work/old" "$work/bin" "$work/apps/demo"
git -C "$repo" archive "$base" | tar -x -C "$work/old"
(cd "$work/old" && go build -o "$work/old-runner" ./cmd/claudio-runner && go build -o "$work/old-cli" ./cmd/claudio)
(cd "$repo" && go build -o "$work/new-server" ./cmd/claudio-server)

git -C "$work/apps/demo" init -q -b main
git -C "$work/apps/demo" -c user.name=t -c user.email=t@example.com commit -q --allow-empty -m init

# Fakes: clauto returns one suggested task, clauton "launches" a session, tmux always agrees.
cat >"$work/bin/clauto" <<'EOF'
#!/bin/sh
cat >/dev/null
echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"Task A","prompt":"Do A"}],"edges":[]}}'
EOF
printf '#!/bin/sh\necho fake-session\n' >"$work/bin/clauton"
printf '#!/bin/sh\nexit 0\n' >"$work/bin/tmux"
chmod +x "$work/bin/"*

export CLAUDIO_URL=http://127.0.0.1:4699
"$work/new-server" -addr 127.0.0.1:4699 -db "$work/new.db" 2>"$work/server.log" &
until curl -sf "$CLAUDIO_URL/health" >/dev/null; do sleep 0.1; done
PATH="$work/bin:$PATH" "$work/old-runner" -projects-dir "$work/apps" -machine test \
	-clauto "$work/bin/clauto" -clauton "$work/bin/clauton" 2>"$work/runner.log" &

"$work/old-cli" add --title Draft demo "split me"
sleep 2 # the old runner orchestrates the draft through /api/projects/demo/...
id=$(curl -sf "$CLAUDIO_URL/api/tasks" | yq -p json '.[] | select(.title == "Task A") | .id')
curl -sf -X PATCH -d '{"status":"queued"}' "$CLAUDIO_URL/api/tasks/$id" >/dev/null
sleep 2 # and launches it in <projects-dir>/<task.project>
status=$(curl -sf "$CLAUDIO_URL/api/tasks" | yq -p json ".[] | select(.id == $id) | .status")
if [ "$status" = running ] && [ -d "$work/apps/demo/.worktrees/task-$id" ]; then
	echo "PASS: old runner orchestrated and launched task #$id"
else
	echo "FAIL: task #$id is $status"
	cat "$work/runner.log" "$work/server.log"
	exit 1
fi
```

Run it with the last commit before Task 1:

```bash
bash /tmp/m8-old-runner.sh "$(git log --diff-filter=A --format=%H -- internal/model/compat.go | tail -1)^"
```

Expected: `PASS: old runner orchestrated and launched task #2`.

- [ ] **Step 4: Migrate a copy of the live database**

This only reads from the macmini: it dumps the live database and migrates a local copy. Save as `/tmp/m8-live-copy.sh`:

```bash
#!/usr/bin/env bash
set -euo pipefail
work=$(mktemp -d)
trap 'kill $(jobs -p) 2>/dev/null || true; rm -rf "$work"' EXIT
command ssh -o BatchMode=yes -o ConnectTimeout=10 macmini 'sqlite3 -readonly ~/c/claudio/data/claudio.db .dump' >"$work/live.sql"
sqlite3 "$work/copy.db" <"$work/live.sql"
counts() { sqlite3 "$work/copy.db" "SELECT $1, COUNT(*) FROM tasks GROUP BY 1 ORDER BY 1; SELECT $1, COUNT(*) FROM orchestrate_jobs GROUP BY 1 ORDER BY 1;"; }
before=$(counts project)
go build -o "$work/server" ./cmd/claudio-server
for run in 1 2; do # the second start finds the database already migrated
	"$work/server" -addr 127.0.0.1:4698 -db "$work/copy.db" 2>"$work/server.log" &
	pid=$!
	for _ in $(seq 50); do curl -sf http://127.0.0.1:4698/health >/dev/null && break; sleep 0.1; done
	curl -sf http://127.0.0.1:4698/api/apps >/dev/null || { cat "$work/server.log"; exit 1; }
	kill "$pid"
	wait "$pid" 2>/dev/null || true
	[ "$(counts app)" = "$before" ] || { echo "FAIL: rows changed on start $run"; exit 1; }
done
sqlite3 "$work/copy.db" "SELECT name, sql FROM sqlite_master WHERE tbl_name='tasks' AND type='index'"
echo "PASS: tasks per app unchanged:"
echo "$before"
```

Run: `bash /tmp/m8-live-copy.sh`
Expected: the `tasks_app_status` index, then `PASS: tasks per app unchanged:` and one count per app. If the macmini can't be reached, say so in the handoff instead of skipping it silently.

- [ ] **Step 5: Update the roadmap**

Leave the M5–M7 history as it is; it describes what was built then.

```bash
sd -F 'curl -s http://192.168.1.1:4610/api/projects' 'curl -s http://192.168.1.1:4610/api/apps' docs/ROADMAP.md
sd -F '# Live Mac Mini health & projects check' '# Live Mac Mini health & apps check' docs/ROADMAP.md
sd -F '`writing-plans` and `brainstorming` call `orchestrate_project`; they do not' '`writing-plans` and `brainstorming` call `orchestrate_app` (old name: `orchestrate_project`); they do not' docs/ROADMAP.md
sd -F '**Free-form project mapping:** Project name `<name>`' '**Free-form app mapping:** App name `<name>`' docs/ROADMAP.md
sd -F -- '- Next: write the implementation plan(s)' '- [x] **Plan 1, project → app in Go:** `docs/superpowers/plans/2026-12-21-m8-apps-rename-go.md`. The old names (`/api/projects/{app}/…`, JSON `project`, `orchestrate_project`, `-projects-dir`) stay as aliases until the M8 deploy.
- Next: write the implementation plan(s)' docs/ROADMAP.md
```

- [ ] **Step 6: Commit**

```bash
git add docs/ROADMAP.md
git commit -m "Record the Go project to app rename in the roadmap"
git status --short
```

Expected: `git status` prints nothing.
