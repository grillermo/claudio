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
	if other.Kind != model.TaskKindTask || other.PlanPath != "" || other.ProjectID != nil {
		t.Fatalf("task 5 should be a plain task outside any project: %+v", other)
	}
	job, err := s.NextOrchestrateJob()
	if err != nil || job == nil || job.ID != 7 || job.App != "claudio" || job.DocumentPath != "docs/plan.md" || job.Status != model.OrchestrateQueued {
		t.Fatalf("job: %+v, %v", job, err)
	}
}
