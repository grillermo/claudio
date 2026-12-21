package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"claudio/internal/model"
)

var (
	ErrCycle          = errors.New("dependency would create a cycle")
	ErrAlreadyClaimed = errors.New("task already claimed")
	ErrInvalidTask    = errors.New("invalid task")
)

const taskSchema = `
CREATE TABLE IF NOT EXISTS tasks (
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
CREATE INDEX IF NOT EXISTS tasks_project_status ON tasks(project, status);

CREATE TABLE IF NOT EXISTS task_dependencies (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id INTEGER NOT NULL,
	dep_kind TEXT NOT NULL,
	dep_id INTEGER NOT NULL,
	source TEXT NOT NULL,
	reason TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	UNIQUE(task_id, dep_kind, dep_id)
);
CREATE INDEX IF NOT EXISTS task_deps_task ON task_dependencies(task_id);

CREATE TABLE IF NOT EXISTS orchestrate_jobs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project TEXT NOT NULL,
	document_path TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
`

func (s *Store) migrateTasks() error {
	if _, err := s.db.Exec(taskSchema); err != nil {
		return fmt.Errorf("task schema: %w", err)
	}
	var hasTaskID bool
	rows, err := s.db.Query(`PRAGMA table_info(questions)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "task_id" {
			hasTaskID = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !hasTaskID {
		if _, err := s.db.Exec(`ALTER TABLE questions ADD COLUMN task_id INTEGER`); err != nil {
			return fmt.Errorf("add questions.task_id: %w", err)
		}
	}
	return nil
}

// CreateTask inserts a draft task and flags it for orchestrator review.
func (s *Store) CreateTask(req model.CreateTaskRequest) (model.Task, error) {
	req.Project = strings.TrimSpace(req.Project)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.Title = strings.TrimSpace(req.Title)
	if req.Project == "" || req.Prompt == "" {
		return model.Task{}, fmt.Errorf("%w: project and prompt required", ErrInvalidTask)
	}
	if req.Title == "" {
		req.Title = defaultTitle(req.Prompt)
	}
	now := s.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT INTO tasks(project, title, prompt, status, orchestrator_needed, created_at)
		VALUES(?,?,?,?,1,?)`, req.Project, req.Title, req.Prompt, model.TaskStatusDraft, now)
	if err != nil {
		return model.Task{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetTask(id)
}

func defaultTitle(prompt string) string {
	line := strings.Split(strings.TrimSpace(prompt), "\n")[0]
	if len(line) > 60 {
		return line[:57] + "..."
	}
	return line
}

// GetTask fetches one task by ID with WaitingForAnswer computed.
func (s *Store) GetTask(id int64) (model.Task, error) {
	ts, err := s.queryTasks(`WHERE t.id=?`, id)
	if err != nil {
		return model.Task{}, err
	}
	if len(ts) == 0 {
		return model.Task{}, ErrNotFound
	}
	return ts[0], nil
}

// UpdateTask edits title, prompt, or status on a task.
func (s *Store) UpdateTask(id int64, req model.UpdateTaskRequest) (model.Task, error) {
	cur, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, err
	}
	title := cur.Title
	if req.Title != nil {
		title = strings.TrimSpace(*req.Title)
	}
	prompt := cur.Prompt
	if req.Prompt != nil {
		prompt = strings.TrimSpace(*req.Prompt)
	}
	status := cur.Status
	if req.Status != nil {
		status = *req.Status
		switch status {
		case model.TaskStatusDraft, model.TaskStatusQueued, model.TaskStatusDone, model.TaskStatusNeedsReview, model.TaskStatusCancelled:
		default:
			return model.Task{}, fmt.Errorf("%w: invalid status %q", ErrInvalidTask, status)
		}
	}
	var completedAt any
	if status == model.TaskStatusDone && cur.CompletedAt == nil {
		completedAt = s.Now().UnixMilli()
	} else if cur.CompletedAt != nil {
		completedAt = cur.CompletedAt.UnixMilli()
	}
	_, err = s.db.Exec(`UPDATE tasks SET title=?, prompt=?, status=?, completed_at=? WHERE id=?`,
		title, prompt, status, completedAt, id)
	if err != nil {
		return model.Task{}, err
	}
	return s.GetTask(id)
}

// AddDependency adds a directed edge (dep_kind, dep_id) -> task_id after checking for cycles.
func (s *Store) AddDependency(taskID int64, req model.AddDependencyRequest) (model.Dependency, error) {
	if _, err := s.GetTask(taskID); err != nil {
		return model.Dependency{}, err
	}
	if req.DepKind != model.DepKindTask && req.DepKind != model.DepKindQuestion {
		return model.Dependency{}, fmt.Errorf("%w: dep_kind must be task or question", ErrInvalidTask)
	}
	if req.DepKind == model.DepKindTask {
		if req.DepID == taskID {
			return model.Dependency{}, ErrCycle
		}
		if _, err := s.GetTask(req.DepID); err != nil {
			return model.Dependency{}, err
		}
		cyclic, err := s.wouldCycle(taskID, req.DepID)
		if err != nil {
			return model.Dependency{}, err
		}
		if cyclic {
			return model.Dependency{}, ErrCycle
		}
	} else {
		qs, err := s.Get([]int64{req.DepID})
		if err != nil {
			return model.Dependency{}, err
		}
		if len(qs) == 0 {
			return model.Dependency{}, ErrNotFound
		}
	}
	source := req.Source
	if source != model.DepSourceOrchestrator {
		source = model.DepSourceUser
	}
	now := s.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT OR IGNORE INTO task_dependencies(task_id, dep_kind, dep_id, source, reason, created_at)
		VALUES(?,?,?,?,?,?)`, taskID, req.DepKind, req.DepID, source, req.Reason, now)
	if err != nil {
		return model.Dependency{}, err
	}
	id, _ := res.LastInsertId()
	if id == 0 {
		_ = s.db.QueryRow(`SELECT id FROM task_dependencies WHERE task_id=? AND dep_kind=? AND dep_id=?`,
			taskID, req.DepKind, req.DepID).Scan(&id)
	}
	return model.Dependency{
		ID: id, TaskID: taskID, DepKind: req.DepKind, DepID: req.DepID,
		Source: source, Reason: req.Reason, CreatedAt: time.UnixMilli(now),
	}, nil
}

// wouldCycle reports whether adding depID -> taskID creates a cycle (i.e. taskID can already reach depID).
func (s *Store) wouldCycle(taskID, depID int64) (bool, error) {
	rows, err := s.db.Query(`SELECT dep_id, task_id FROM task_dependencies WHERE dep_kind='task'`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	adj := map[int64][]int64{}
	for rows.Next() {
		var from, to int64
		if err := rows.Scan(&from, &to); err != nil {
			return false, err
		}
		adj[from] = append(adj[from], to)
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	seen := map[int64]bool{}
	stack := []int64{taskID}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == depID {
			return true, nil
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		stack = append(stack, adj[n]...)
	}
	return false, nil
}

// DeleteDependency removes one edge by id and returns it.
func (s *Store) DeleteDependency(id int64) (model.Dependency, error) {
	var d model.Dependency
	var created int64
	err := s.db.QueryRow(`SELECT id, task_id, dep_kind, dep_id, source, reason, created_at FROM task_dependencies WHERE id=?`, id).
		Scan(&d.ID, &d.TaskID, &d.DepKind, &d.DepID, &d.Source, &d.Reason, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Dependency{}, ErrNotFound
	}
	if err != nil {
		return model.Dependency{}, err
	}
	d.CreatedAt = time.UnixMilli(created)
	if _, err := s.db.Exec(`DELETE FROM task_dependencies WHERE id=?`, id); err != nil {
		return model.Dependency{}, err
	}
	return d, nil
}

func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
	rows, err := s.db.Query(`SELECT t.id, t.project, t.title, t.prompt, t.status, t.orchestrator_needed,
		t.orchestrator_error, t.runner_machine, t.worktree_path, t.branch, t.tmux_session,
		t.summary, t.error, t.created_at, t.started_at, t.completed_at,
		EXISTS(SELECT 1 FROM questions q WHERE q.task_id=t.id AND q.status='open')
		FROM tasks t `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Task
	for rows.Next() {
		var t model.Task
		var created int64
		var started, completed sql.NullInt64
		var waiting bool
		if err := rows.Scan(&t.ID, &t.Project, &t.Title, &t.Prompt, &t.Status, &t.OrchestratorNeeded,
			&t.OrchestratorError, &t.RunnerMachine, &t.WorktreePath, &t.Branch, &t.TmuxSession,
			&t.Summary, &t.Error, &created, &started, &completed, &waiting); err != nil {
			return nil, err
		}
		t.CreatedAt = time.UnixMilli(created)
		if started.Valid {
			tm := time.UnixMilli(started.Int64)
			t.StartedAt = &tm
		}
		if completed.Valid {
			tm := time.UnixMilli(completed.Int64)
			t.CompletedAt = &tm
		}
		t.WaitingForAnswer = t.Status == model.TaskStatusRunning && waiting
		out = append(out, t)
	}
	return out, rows.Err()
}
