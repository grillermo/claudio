package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"claudio/internal/apppicker"
	"claudio/internal/lifecycle"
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
	app TEXT NOT NULL,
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
CREATE INDEX IF NOT EXISTS tasks_app_status ON tasks(app, status);
-- Pages of the Completed list (ListDoneTasksPage): done tasks newest first, id breaking ties.
CREATE INDEX IF NOT EXISTS tasks_done_completed ON tasks(COALESCE(completed_at, 0), id) WHERE status='done';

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

-- A tmux session a runner must kill: the session of a task deleted while its agent was live.
CREATE TABLE IF NOT EXISTS session_kills (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id INTEGER NOT NULL,
	runner_machine TEXT NOT NULL,
	tmux_session TEXT NOT NULL,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS orchestrate_jobs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	app TEXT NOT NULL,
	document_path TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
`

func (s *Store) migrateTasks() error {
	// First: taskSchema indexes tasks.app, which an old database does not have yet.
	if err := s.renameProjectToApp(); err != nil {
		return err
	}
	if _, err := s.db.Exec(taskSchema); err != nil {
		return fmt.Errorf("task schema: %w", err)
	}
	if _, err := s.db.Exec(projectSchema); err != nil {
		return fmt.Errorf("project schema: %w", err)
	}
	if _, err := s.db.Exec(transitionSchema); err != nil {
		return fmt.Errorf("transition schema: %w", err)
	}
	if _, err := s.db.Exec(fixSchema); err != nil {
		return fmt.Errorf("fix schema: %w", err)
	}
	if _, err := s.db.Exec(orchestratorRunSchema); err != nil {
		return fmt.Errorf("orchestrator run schema: %w", err)
	}
	if _, err := s.db.Exec(runSchema); err != nil {
		return fmt.Errorf("run schema: %w", err)
	}
	if _, err := s.db.Exec(checkSchema); err != nil {
		return fmt.Errorf("check schema: %w", err)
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
	if !cols["deleted_at"] { // hidden by DeleteQuestion, still readable by the agent that asked
		if _, err := s.db.Exec(`ALTER TABLE questions ADD COLUMN deleted_at INTEGER`); err != nil {
			return fmt.Errorf("add questions.deleted_at: %w", err)
		}
	}
	if !cols["project_id"] {
		if _, err := s.db.Exec(`ALTER TABLE questions ADD COLUMN project_id INTEGER`); err != nil {
			return fmt.Errorf("add questions.project_id: %w", err)
		}
	}
	if _, err := s.db.Exec(requestKeySchema); err != nil {
		return fmt.Errorf("request key schema: %w", err)
	}
	if _, err := s.db.Exec(taskViewSchema); err != nil {
		return fmt.Errorf("task view schema: %w", err)
	}
	if _, err := s.db.Exec(holdSchema); err != nil {
		return fmt.Errorf("hold schema: %w", err)
	}
	if _, err := s.db.Exec(taskImageSchema); err != nil {
		return fmt.Errorf("task image schema: %w", err)
	}
	if err := s.addTaskColumns(); err != nil {
		return err
	}
	pcols, err := s.columns("projects")
	if err != nil {
		return err
	}
	if !pcols["approved"] {
		if _, err := s.db.Exec(`ALTER TABLE projects ADD COLUMN approved INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("add projects.approved: %w", err)
		}
	}
	return s.addOrchestrateColumns()
}

// addTaskColumns adds the columns tasks gained with projects. New databases get them here
// too, so each is defined once.
func (s *Store) addTaskColumns() error {
	cols, err := s.columns("tasks")
	if err != nil {
		return err
	}
	for _, c := range []struct{ name, def string }{
		{"revision", "INTEGER NOT NULL DEFAULT 1"}, // this and the next three: see revision.go
		{"title_rev", "INTEGER NOT NULL DEFAULT 1"},
		{"prompt_rev", "INTEGER NOT NULL DEFAULT 1"},
		{"app_rev", "INTEGER NOT NULL DEFAULT 1"},
		{"edited_at", "INTEGER NOT NULL DEFAULT 0"},     // Unix ms of the user's last title, prompt or app edit
		{"app_confirmed", "INTEGER NOT NULL DEFAULT 0"}, // model.Task.AppConfirmed
		{"project_id", "INTEGER"},
		{"kind", "TEXT NOT NULL DEFAULT 'task'"},
		{"plan_path", "TEXT NOT NULL DEFAULT ''"},
		{"prev_status", "TEXT NOT NULL DEFAULT ''"},     // on_hold: the status ReleaseTask restores
		{"hold_until", "INTEGER"},                       // on_hold: Unix ms when the hold lapses
		{"approval_status", "TEXT NOT NULL DEFAULT ''"}, // '' | pending | approved | rejected (a review's verdict)
		{"approval_note", "TEXT NOT NULL DEFAULT ''"},
		{"approved_at", "INTEGER"},
		{"agent", "TEXT NOT NULL DEFAULT ''"},          // claim: claude | agy
		{"model", "TEXT NOT NULL DEFAULT ''"},          // claim: the --model the runner passed
		{"effort", "TEXT NOT NULL DEFAULT ''"},         // claim: the effort the runner passed
		{"model_observed", "TEXT NOT NULL DEFAULT ''"}, // the model the live session uses (ReportTaskModel)
		{"account", "TEXT NOT NULL DEFAULT ''"},        // model.Task.Account (ReportTaskModel)
		{"priority", "INTEGER NOT NULL DEFAULT 0"},     // model.Task.Priority
		{"forced", "INTEGER NOT NULL DEFAULT 0"},       // model.Task.Forced
		{"placement_order", "INTEGER"},                 // model.Task.PlacementOrder; see placement_order.go
		{"commits", "TEXT NOT NULL DEFAULT '[]'"},      // JSON []string; model.Task.Commits, set by OnDone
		{"task_model", "TEXT NOT NULL DEFAULT ''"},     // model.Task.Model: configured per-task Claude model override
		{"task_effort", "TEXT NOT NULL DEFAULT ''"},    // model.Task.Effort: configured per-task effort override
		{"loop_run_id", "INTEGER"},                     // model.Task.LoopRunID; see loop_source.go
		{"loop_part", "TEXT NOT NULL DEFAULT ''"},      // model.LoopPart*
	} {
		if cols[c.name] {
			continue
		}
		if _, err := s.db.Exec(`ALTER TABLE tasks ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
			return fmt.Errorf("add tasks.%s: %w", c.name, err)
		}
	}
	// Not in taskSchema: that runs before the column exists.
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS tasks_project_id ON tasks(project_id)`); err != nil {
		return fmt.Errorf("index tasks.project_id: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS tasks_loop_run_id ON tasks(loop_run_id) WHERE loop_run_id IS NOT NULL`); err != nil {
		return fmt.Errorf("index tasks.loop_run_id: %w", err)
	}
	if _, err := s.db.Exec(revisionTriggers); err != nil {
		return fmt.Errorf("revision triggers: %w", err)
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
	tx, err := s.begin()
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

// CreateTask adds a draft task and queues an orchestrator pass to place it. A client's request
// goes through CreateTaskOnce, which holds the task first.
func (s *Store) CreateTask(req model.CreateTaskRequest) (model.Task, error) {
	images, err := s.useTaskImages(req.Images)
	if err != nil {
		return model.Task{}, err
	}
	return s.createTask(req, images, 0)
}

// createTask is CreateTask with the files of req.Images looked up (useTaskImages), and with the task on hold for the first window when it needs a pass: its
// release then queues the pass (OnReleased).
func (s *Store) createTask(req model.CreateTaskRequest, images []model.ReviewImage, window time.Duration) (model.Task, error) {
	var task model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		if req.ProjectID != nil {
			if req.ProjectID, err = tx.outsideLoopRun(*req.ProjectID, req.App); err != nil {
				return err
			}
		}
		// A deploy task added to a project is already placed: it needs no orchestrator pass.
		needsPass := req.Kind != model.TaskKindDeploy || req.ProjectID == nil
		if task, err = tx.insertTask(req, needsPass); err != nil {
			return err
		}
		if len(images) > 0 {
			if err := tx.linkTaskImages(task.ID, images); err != nil {
				return err
			}
			if task, err = tx.GetTask(task.ID); err != nil {
				return err
			}
		}
		switch {
		case needsPass && window > 0:
			if task, err = tx.fire(task.ID, lifecycle.Hold, FireOpts{Actor: lifecycle.ActorSystem,
				Holder: model.NewTaskHolder, Args: lifecycle.Args{Lease: window}}); err != nil {
				return fmt.Errorf("hold new task: %w", err)
			}
		case needsPass:
			if err := tx.queueForApp(task.App); err != nil {
				return fmt.Errorf("queue orchestrator for task %d: %w", task.ID, err)
			}
		}
		if task.ProjectID == nil {
			return nil
		}
		// Edges that would close a cycle are dropped silently: edges added by hand are not
		// guarded (a known limit).
		if _, _, err = tx.wireFinalTask(*task.ProjectID, nil); err != nil {
			return err
		}
		task, err = tx.GetTask(task.ID) // an edge into it raised its revision
		return err
	})
	if err != nil {
		return model.Task{}, err
	}
	return task, nil
}

// outsideLoopRun returns the project a client's new task of app goes to when it names project id:
// id itself, or, when that is a loop run's, a follow-up project linked to it. An unknown project
// or one of another app is returned as it is, for insertTask to refuse.
func (s *Store) outsideLoopRun(id int64, app string) (*int64, error) {
	if run, err := s.isLoopRunProject(id); err != nil || !run {
		return &id, err
	}
	proj, err := s.GetProject(id)
	if err != nil {
		return nil, err
	}
	if app, err = normalizeApp(app); err != nil || app != proj.App {
		return &id, err
	}
	next, err := s.JoinOrStartFollowUp(proj)
	return &next, err
}

// insertTask validates and inserts a draft task. needsOrchestrator is false for a task the
// orchestrator suggested itself: the pass that suggested it also placed it. It does not link
// req.Images: createTask and copyTaskImages do.
func (s *Store) insertTask(req model.CreateTaskRequest, needsOrchestrator bool) (model.Task, error) {
	return s.insertTaskWithStatus(req, needsOrchestrator, "")
}

// insertTaskWithStatus is insertTask with the first status chosen by the caller; "" means the
// default (draft, or queued for a placed task in an approved project).
func (s *Store) insertTaskWithStatus(req model.CreateTaskRequest, needsOrchestrator bool, first string) (model.Task, error) {
	req.App = strings.TrimSpace(req.App)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.Title = strings.TrimSpace(req.Title)
	req.PlanPath = strings.TrimSpace(req.PlanPath)
	req.Model = strings.TrimSpace(req.Model)
	req.Effort = strings.TrimSpace(req.Effort)
	if !model.ValidModelName(req.Model) {
		return model.Task{}, fmt.Errorf("%w: invalid model %q", ErrInvalidTask, req.Model)
	}
	if !isValidEffort(req.Effort) {
		return model.Task{}, fmt.Errorf("%w: effort must be empty or one of none, low, medium, high, xhigh, max (got %q)", ErrInvalidTask, req.Effort)
	}
	if req.App == "" || req.Prompt == "" {
		return model.Task{}, fmt.Errorf("%w: app and prompt required", ErrInvalidTask)
	}
	var err error
	if req.App, err = normalizeApp(req.App); err != nil {
		return model.Task{}, err
	}
	if req.Title == "" {
		req.Title = defaultTitle(req.Prompt)
	}
	switch req.Kind {
	case "":
		req.Kind = model.TaskKindTask
	case model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy, model.TaskKindExplainer:
	default:
		return model.Task{}, fmt.Errorf("%w: kind must be task, plan, execute, deploy or explainer, got %q", ErrInvalidTask, req.Kind)
	}
	if req.Kind == model.TaskKindDeploy && req.ProjectID == nil {
		return model.Task{}, fmt.Errorf("%w: a deploy task belongs to a project", ErrInvalidTask)
	}
	if req.ProjectID != nil {
		if err := s.checkProjectInApp(*req.ProjectID, req.App); err != nil {
			return model.Task{}, fmt.Errorf("%w: project_id: %v", ErrInvalidTask, err)
		}
		if req.Kind == model.TaskKindDeploy {
			final, err := s.finalTask(*req.ProjectID)
			if err != nil {
				return model.Task{}, err
			}
			if final != nil {
				return model.Task{}, fmt.Errorf("%w: project %d already has a deploy task, %d", ErrInvalidTask, *req.ProjectID, final.ID)
			}
		}
	}
	// A task that is already placed in an approved project is approved with it. One that still
	// waits for the orchestrator stays a draft until its pass settles (settleDrafts), so it
	// can't run before its edges are wired.
	status := model.TaskStatusDraft
	if req.ProjectID != nil && !needsOrchestrator {
		approved, err := s.projectApproved(*req.ProjectID)
		if err != nil {
			return model.Task{}, err
		}
		if approved {
			status = model.TaskStatusQueued
		}
	}
	if first != "" {
		status = first
	}
	loopRun, loopPart, err := s.loopOfNewTask(req)
	if err != nil {
		return model.Task{}, err
	}
	now := s.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT INTO tasks(app, project_id, kind, plan_path, title, prompt, status, orchestrator_needed, task_model, task_effort, loop_run_id, loop_part, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, req.App, req.ProjectID, req.Kind, req.PlanPath, req.Title, req.Prompt, status, needsOrchestrator, req.Model, req.Effort, loopRun, loopPart, now)
	if err != nil {
		return model.Task{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetTask(id)
}

// normalizeApp is how a task's app is stored: trimmed, not empty, and with every spelling of the
// New App entry ("new-app", "new app") as the one the app list shows.
func normalizeApp(app string) (string, error) {
	app = strings.TrimSpace(app)
	if app == "" {
		return "", fmt.Errorf("%w: app required", ErrInvalidTask)
	}
	if apppicker.IsNewApp(app) {
		return apppicker.NewAppName, nil
	}
	return app, nil
}

// RenameTaskApp moves a New App task to the app the runner just created for it (a folder
// name that ValidateAppName accepts). The task's project moves with it, and so do the
// project's other New App tasks, so later work and the graph use the new app. Only the app
// changes, never the status. It returns every task it moved, the given one first. Renaming
// a task already in app is a no-op; a task in another app, or one that is done or cancelled,
// is refused (ErrTransitionRefused).
func (s *Store) RenameTaskApp(id int64, app string) ([]model.Task, error) {
	app = strings.TrimSpace(app)
	if err := apppicker.ValidateAppName(app); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidTask, err)
	}
	var moved []model.Task
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetTask(id)
		if err != nil {
			return err
		}
		if cur.App == app {
			moved = []model.Task{cur}
			return nil
		}
		if cur.App != apppicker.NewAppName {
			return fmt.Errorf("%w: task %d is in app %q, not %q", ErrTransitionRefused, id, cur.App, apppicker.NewAppName)
		}
		if cur.Status == model.TaskStatusDone || cur.Status == model.TaskStatusCancelled {
			return fmt.Errorf("%w: task %d is %s", ErrTransitionRefused, id, cur.Status)
		}
		ids := []int64{id}
		if cur.ProjectID != nil {
			if _, err := tx.db.Exec(`UPDATE projects SET app=? WHERE id=? AND app=?`, app, *cur.ProjectID, apppicker.NewAppName); err != nil {
				return err
			}
			rows, err := tx.db.Query(`SELECT id FROM tasks WHERE project_id=? AND app=? AND id!=? ORDER BY id`, *cur.ProjectID, apppicker.NewAppName, id)
			if err != nil {
				return err
			}
			for rows.Next() {
				var other int64
				if err := rows.Scan(&other); err != nil {
					rows.Close()
					return err
				}
				ids = append(ids, other)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
		for _, tid := range ids {
			if _, err := tx.db.Exec(`UPDATE tasks SET app=? WHERE id=?`, app, tid); err != nil {
				return err
			}
			t, err := tx.GetTask(tid)
			if err != nil {
				return err
			}
			moved = append(moved, t)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return moved, nil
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

// ListTasks returns non-cancelled tasks optionally filtered by status and runner_machine.
func (s *Store) ListTasks(status, runnerMachine string) ([]model.Task, error) {
	var conds []string
	var args []any
	if status != "" {
		conds = append(conds, "t.status=?")
		args = append(args, status)
	} else {
		conds = append(conds, "t.status != 'cancelled'")
	}
	if runnerMachine != "" {
		conds = append(conds, "t.runner_machine=?")
		args = append(args, runnerMachine)
	}
	where := "WHERE " + strings.Join(conds, " AND ") + " ORDER BY t.id ASC"
	ts, err := s.queryTasks(where, args...)
	if err != nil {
		return nil, err
	}
	if ts == nil {
		ts = []model.Task{}
	}
	return ts, nil
}

// ListDoneTasksPage returns up to limit done tasks, newest first by completed_at (id breaks
// ties; a missing completed_at counts as 0), that come after before in that order (nil: from the
// newest). The page's NextCursor is set when older done tasks remain.
func (s *Store) ListDoneTasksPage(limit int, before *model.TaskCursor) (model.TaskPage, error) {
	if limit <= 0 {
		return model.TaskPage{}, fmt.Errorf("%w: limit must be positive", ErrInvalidTask)
	}
	where := "WHERE t.status='done'"
	var args []any
	if before != nil {
		where += " AND (COALESCE(t.completed_at, 0), t.id) < (?, ?)"
		args = append(args, before.CompletedAt, before.ID)
	}
	where += " ORDER BY COALESCE(t.completed_at, 0) DESC, t.id DESC LIMIT ?"
	args = append(args, limit+1)
	ts, err := s.queryTasks(where, args...)
	if err != nil {
		return model.TaskPage{}, err
	}
	page := model.TaskPage{Tasks: ts}
	if len(ts) > limit {
		page.Tasks = ts[:limit]
		page.HasMore = true
		page.NextCursor = model.CursorAfter(page.Tasks[limit-1]).String()
	}
	if page.Tasks == nil {
		page.Tasks = []model.Task{}
	}
	return page, nil
}

// UpdateTask edits title and prompt, and maps a status to a trigger (the PATCH mapping of the
// spec, kept until the legacy route is deleted). Title, prompt and trigger commit together.
func (s *Store) UpdateTask(id int64, req model.UpdateTaskRequest) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		out, err = tx.updateTask(id, req)
		return err
	})
	return out, err
}

// triggerForStatus is the PATCH mapping: the trigger that moves a task to status. A status
// that is valid but has no trigger from the app (needs_review) is refused.
func triggerForStatus(status string) (lifecycle.Trigger, error) {
	switch status {
	case model.TaskStatusQueued:
		return lifecycle.Approve, nil
	case model.TaskStatusDraft:
		return lifecycle.MoveToDraft, nil
	case model.TaskStatusCancelled:
		return lifecycle.Cancel, nil
	case model.TaskStatusDone:
		return lifecycle.Resolve, nil
	case model.TaskStatusNeedsReview:
		return "", fmt.Errorf("%w: no trigger moves a task to needs_review from the app", ErrTransitionRefused)
	}
	return "", fmt.Errorf("%w: invalid status %q", ErrInvalidTask, status)
}

// updateTask does the work of UpdateTask. It must run inside inTx.
func (s *Store) updateTask(id int64, req model.UpdateTaskRequest) (model.Task, error) {
	cur, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, err
	}
	title, prompt := cur.Title, cur.Prompt
	if req.Title != nil {
		title = strings.TrimSpace(*req.Title)
	}
	if req.Prompt != nil {
		prompt = strings.TrimSpace(*req.Prompt)
	}
	var trig lifecycle.Trigger
	if req.Status != nil && *req.Status != cur.Status { // the same status is a no-op (plan decision P1)
		if trig, err = triggerForStatus(*req.Status); err != nil {
			return model.Task{}, err
		}
	} else if req.Status != nil {
		if _, err := triggerForStatus(*req.Status); err != nil && !errors.Is(err, ErrTransitionRefused) {
			return model.Task{}, err // an invalid status is still invalid
		}
	}
	if _, err := s.db.Exec(`UPDATE tasks SET title=?, prompt=? WHERE id=?`, title, prompt, id); err != nil {
		return model.Task{}, err
	}
	if trig == "" {
		return s.GetTask(id)
	}
	return s.fire(id, trig, FireOpts{Actor: lifecycle.ActorUser})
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
	if n, _ := res.RowsAffected(); n == 0 { // the edge exists; LastInsertId is some earlier row
		var created int64
		dep := model.Dependency{TaskID: taskID, DepKind: req.DepKind, DepID: req.DepID}
		if err := s.db.QueryRow(`SELECT id, source, reason, created_at FROM task_dependencies WHERE task_id=? AND dep_kind=? AND dep_id=?`,
			taskID, req.DepKind, req.DepID).Scan(&dep.ID, &dep.Source, &dep.Reason, &created); err != nil {
			return model.Dependency{}, err
		}
		dep.CreatedAt = time.UnixMilli(created)
		return dep, nil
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

// DeleteEffects is what deleting a task changed besides the task itself.
type DeleteEffects struct {
	Demoted          []model.Task
	DeletedQuestions []model.Question
	WaitingTaskIDs   []int64
}

// DeleteTask removes a task, its dependency edges, and soft-deletes its questions.
func (s *Store) DeleteTask(id int64) (model.Task, error) {
	task, _, err := s.DeleteTaskEffects(id, 0)
	return task, err
}

// DeleteTaskAt is DeleteTaskEffects for a caller that only needs the demoted tasks.
func (s *Store) DeleteTaskAt(id, expected int64) (model.Task, []model.Task, error) {
	task, effects, err := s.DeleteTaskEffects(id, expected)
	return task, effects.Demoted, err
}

// DeleteTaskEffects is DeleteTask for a caller that saw the task at revision expected: a task
// that has moved past it is kept (ErrStale). 0 skips the check. It also returns the queued
// tasks that waited for an unfinished task (demoted back to draft), the task's questions that
// were soft-deleted, and the ids of tasks whose dependency edges were removed.
func (s *Store) DeleteTaskEffects(id, expected int64) (model.Task, DeleteEffects, error) {
	var task model.Task
	var effects DeleteEffects
	err := s.inTx(func(tx *Store) error {
		var err error
		if task, err = tx.GetTask(id); err != nil {
			return err
		}
		if err := checkRevision(task, expected); err != nil {
			return err
		}
		waiting, err := tx.queuedDependents(task)
		if err != nil {
			return err
		}
		deletedQs, waitingIDs, err := tx.deleteTask(task)
		if err != nil {
			return err
		}
		demoted, err := tx.demote(waiting)
		if err != nil {
			return err
		}
		effects = DeleteEffects{
			Demoted:          demoted,
			DeletedQuestions: deletedQs,
			WaitingTaskIDs:   waitingIDs,
		}
		return nil
	})
	if err != nil {
		return model.Task{}, DeleteEffects{}, err
	}
	return task, effects, nil
}

// queuedDependents are the approved tasks that wait on task and would lose its work if it were
// deleted. A done task's work is already there. The deploy task of the same project only waits
// for whatever is left in it, as after a cancel.
func (s *Store) queuedDependents(task model.Task) ([]model.Task, error) {
	if task.Status == model.TaskStatusDone {
		return nil, nil
	}
	return s.queryTasks(`WHERE t.id IN (SELECT task_id FROM task_dependencies WHERE dep_kind='task' AND dep_id=?)
		AND (t.status='queued' OR (t.status='on_hold' AND t.prev_status='queued'))
		AND NOT (t.kind='deploy' AND COALESCE(t.project_id = ?, 0))
		ORDER BY t.id ASC`, task.ID, task.ProjectID)
}

// demote moves approved tasks back to draft and returns them. One that is held for editing
// stays held and becomes a draft on release. It must run inside inTx.
func (s *Store) demote(ts []model.Task) ([]model.Task, error) {
	var out []model.Task
	for _, t := range ts {
		var err error
		if t.Status == model.TaskStatusOnHold {
			_, err = s.db.Exec(`UPDATE tasks SET prev_status='draft', revision=revision+1, forced=0 WHERE id=?`, t.ID)
		} else {
			_, err = s.fire(t.ID, lifecycle.MoveToDraft, FireOpts{Actor: lifecycle.ActorSystem})
		}
		if err != nil {
			return nil, err
		}
		if t, err = s.GetTask(t.ID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// deleteTask does the work of DeleteTaskEffects. It must run inside inTx.
func (s *Store) deleteTask(task model.Task) ([]model.Question, []int64, error) {
	id := task.ID
	qs, err := s.query(`WHERE q.task_id=? AND q.deleted_at IS NULL ORDER BY q.id ASC`, id)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.db.Query(`SELECT DISTINCT task_id FROM task_dependencies
		WHERE task_id != ? AND (
			(dep_kind='task' AND dep_id=?)
			OR (dep_kind='question' AND dep_id IN (SELECT id FROM questions WHERE task_id=?))
		) ORDER BY task_id ASC`, id, id, id)
	if err != nil {
		return nil, nil, err
	}
	var waitingIDs []int64
	for rows.Next() {
		var wid int64
		if err := rows.Scan(&wid); err != nil {
			rows.Close()
			return nil, nil, err
		}
		waitingIDs = append(waitingIDs, wid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	// A loop update task that never merged takes its idle deploy task with it.
	if task.Status != model.TaskStatusDone {
		if err := s.cancelIdleLoopDeploy(id, id); err != nil {
			return nil, nil, err
		}
	}
	if _, err := s.db.Exec(`DELETE FROM task_dependencies
		WHERE task_id=?
		   OR (dep_kind='task' AND dep_id=?)
		   OR (dep_kind='question' AND dep_id IN (SELECT id FROM questions WHERE task_id=?))`, id, id, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`UPDATE questions SET deleted_at=? WHERE task_id=? AND deleted_at IS NULL`, s.Now().UnixMilli(), id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM task_run_usage WHERE run_id IN (SELECT id FROM task_runs WHERE task_id=?)`, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM task_runs WHERE task_id=?`, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM task_checks WHERE task_id=?`, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM task_transitions WHERE task_id=?`, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM task_holds WHERE task_id=?`, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM task_images WHERE task_id=?`, id); err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM notifications WHERE task_id=?`, id); err != nil {
		return nil, nil, err
	}
	// The loop run outlives its tasks; only the references to this one go.
	for _, q := range []string{
		`UPDATE loop_runs SET task_id=NULL WHERE task_id=?`,
		`UPDATE loop_tasks SET deploy_task_id=NULL WHERE deploy_task_id=?`,
		`UPDATE loop_tasks SET prior_task_id=NULL WHERE prior_task_id=?`,
		`DELETE FROM loop_tasks WHERE task_id=?`,
	} {
		if _, err := s.db.Exec(q, id); err != nil {
			return nil, nil, err
		}
	}
	if _, err := s.db.Exec(`DELETE FROM tasks WHERE id=?`, id); err != nil {
		return nil, nil, err
	}
	// A deleted task's agent must stop: queue its session for the runner that owns it. A done
	// task's session was killed by its merge, and one never claimed has none.
	if task.TmuxSession != "" && task.RunnerMachine != "" && task.Status != model.TaskStatusDone {
		if _, err := s.db.Exec(`INSERT INTO session_kills(task_id, runner_machine, tmux_session, created_at) VALUES(?,?,?,?)`,
			id, task.RunnerMachine, task.TmuxSession, s.Now().UnixMilli()); err != nil {
			return nil, nil, err
		}
	}
	return qs, waitingIDs, nil
}

// PruneOrphanedTaskQuestions soft-deletes questions left behind by earlier task deletes
// (before deleteTask hid them), and removes any dependency edges waiting on them. A question
// is considered orphaned when it is not yet deleted and either:
//   - its task_id references a task that no longer exists, or
//   - its task_id is NULL and its cwd ends in /.worktrees/task-N where task N no longer exists.
//
// Questions that never belonged to a task (orchestrator passes, interactive chats in the main
// checkout, etc.) and worktree questions whose task still exists are never touched. Safe to
// run on every server start.
func (s *Store) PruneOrphanedTaskQuestions() (int, error) {
	var pruned int
	err := s.inTx(func(tx *Store) error {
		tRows, err := tx.db.Query(`SELECT id FROM tasks`)
		if err != nil {
			return err
		}
		existingTasks := map[int64]bool{}
		for tRows.Next() {
			var tid int64
			if err := tRows.Scan(&tid); err != nil {
				tRows.Close()
				return err
			}
			existingTasks[tid] = true
		}
		tRows.Close()
		if err := tRows.Err(); err != nil {
			return err
		}

		qRows, err := tx.db.Query(`SELECT id, task_id, cwd FROM questions WHERE deleted_at IS NULL`)
		if err != nil {
			return err
		}
		var orphanIDs []int64
		for qRows.Next() {
			var qid int64
			var taskID sql.NullInt64
			var cwd string
			if err := qRows.Scan(&qid, &taskID, &cwd); err != nil {
				qRows.Close()
				return err
			}
			if taskID.Valid {
				if !existingTasks[taskID.Int64] {
					orphanIDs = append(orphanIDs, qid)
				}
			} else if tid, ok := worktreeTaskID(cwd); ok && !existingTasks[tid] {
				orphanIDs = append(orphanIDs, qid)
			}
		}
		qRows.Close()
		if err := qRows.Err(); err != nil {
			return err
		}

		now := tx.Now().UnixMilli()
		for _, qid := range orphanIDs {
			if _, err := tx.db.Exec(`DELETE FROM task_dependencies WHERE dep_kind='question' AND dep_id=?`, qid); err != nil {
				return err
			}
			if _, err := tx.db.Exec(`UPDATE questions SET deleted_at=? WHERE id=? AND deleted_at IS NULL`, now, qid); err != nil {
				return err
			}
		}
		pruned = len(orphanIDs)
		return nil
	})
	return pruned, err
}

// worktreeTaskID extracts N from a path ending in <repo>/.worktrees/task-N.
func worktreeTaskID(cwd string) (int64, bool) {
	parts := strings.Split(strings.TrimRight(filepath.ToSlash(cwd), "/"), "/")
	if len(parts) < 3 || parts[len(parts)-3] == "" || parts[len(parts)-2] != ".worktrees" {
		return 0, false
	}
	rest, ok := strings.CutPrefix(parts[len(parts)-1], "task-")
	if !ok || rest == "" {
		return 0, false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// NextSessionKill takes the oldest session queued for runner to kill, or returns nil when
// there is none. Taking it removes it: killing a tmux session either works or finds it gone.
func (s *Store) NextSessionKill(runner string) (*model.SessionKill, error) {
	var k model.SessionKill
	err := s.inTx(func(tx *Store) error {
		err := tx.db.QueryRow(`SELECT id, task_id, runner_machine, tmux_session FROM session_kills
			WHERE runner_machine=? ORDER BY id ASC LIMIT 1`, runner).
			Scan(&k.ID, &k.TaskID, &k.RunnerMachine, &k.TmuxSession)
		if err != nil {
			return err
		}
		_, err = tx.db.Exec(`DELETE FROM session_kills WHERE id=?`, k.ID)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &k, nil
}

func (s *Store) getDependency(id int64) (model.Dependency, error) {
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
	return d, nil
}

// DeleteDependency removes one edge by id and returns it.
func (s *Store) DeleteDependency(id int64) (model.Dependency, error) {
	d, err := s.getDependency(id)
	if err != nil {
		return model.Dependency{}, err
	}
	if _, err := s.db.Exec(`DELETE FROM task_dependencies WHERE id=?`, id); err != nil {
		return model.Dependency{}, err
	}
	return d, nil
}

func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
	rows, err := s.db.Query(`SELECT t.id, t.revision, t.app, t.project_id, COALESCE(tp.title, ''), t.kind, t.plan_path, t.title, t.prompt, t.status, t.prev_status, t.hold_until, t.orchestrator_needed, t.app_confirmed,
		t.orchestrator_error, t.runner_machine, t.worktree_path, t.branch, t.tmux_session,
		t.summary, t.error, t.created_at, t.started_at, t.completed_at,
		t.approval_status, t.approval_note, t.approved_at, t.task_model, t.task_effort, t.loop_run_id, t.loop_part, t.agent, t.model, t.model_observed, t.account, t.priority, t.forced, `+placementOrder+`, `+beingPlaced+`, t.commits, `+taskImagesJSON+`,
		EXISTS(SELECT 1 FROM questions q WHERE q.task_id=t.id AND q.status='open' AND q.deleted_at IS NULL),
		COALESCE(tp.approved, 0), `+revisionReviewOf("t.id")+`,
		(SELECT lr.loop_id FROM loop_runs lr WHERE lr.task_id=t.id),
		COALESCE((SELECT lp.slug FROM loop_runs lr JOIN loops lp ON lp.id=lr.loop_id WHERE lr.task_id=t.id), '')
		FROM tasks t LEFT JOIN projects tp ON tp.id=t.project_id `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Task
	for rows.Next() {
		var t model.Task
		var created int64
		var commits, images string
		var projectID, started, completed, holdUntil, approved, revisionReview, loopID, loopRunID sql.NullInt64
		var waiting, projectApproved bool
		if err := rows.Scan(&t.ID, &t.Revision, &t.App, &projectID, &t.ProjectTitle, &t.Kind, &t.PlanPath, &t.Title, &t.Prompt, &t.Status, &t.PrevStatus, &holdUntil, &t.OrchestratorNeeded, &t.AppConfirmed,
			&t.OrchestratorError, &t.RunnerMachine, &t.WorktreePath, &t.Branch, &t.TmuxSession,
			&t.Summary, &t.Error, &created, &started, &completed, &t.ApprovalStatus, &t.ApprovalNote, &approved,
			&t.Model, &t.Effort, &loopRunID, &t.LoopPart, &t.Agent, &t.ModelRequested, &t.ModelObserved, &t.Account, &t.Priority, &t.Forced, &t.PlacementOrder, &t.BeingPlaced, &commits, &images, &waiting, &projectApproved, &revisionReview, &loopID, &t.LoopSlug); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(commits), &t.Commits); err != nil {
			return nil, fmt.Errorf("task %d: bad commits column: %w", t.ID, err)
		}
		if t.Images, err = s.decodeTaskImages(images); err != nil {
			return nil, fmt.Errorf("task %d: images: %w", t.ID, err)
		}
		if projectID.Valid {
			t.ProjectID = &projectID.Int64
		}
		t.LoopID = nullPtr(loopID)
		t.LoopRunID = nullPtr(loopRunID)
		t.CreatedAt = time.UnixMilli(created)
		t.HoldUntil = millis(holdUntil)
		t.ApprovedAt = millis(approved)
		if started.Valid {
			tm := time.UnixMilli(started.Int64)
			t.StartedAt = &tm
		}
		if completed.Valid {
			tm := time.UnixMilli(completed.Int64)
			t.CompletedAt = &tm
		}
		t.WaitingForAnswer = t.Status == model.TaskStatusRunning && waiting
		if t.Status == model.TaskStatusDraft || (t.Status == model.TaskStatusOnHold && t.PrevStatus == model.TaskStatusDraft) {
			t.RevisionReviewID = nullPtr(revisionReview)
		}
		if !t.AwaitsPlacement() {
			t.PlacementOrder, t.BeingPlaced = 0, false
		}
		t.NeedsApproval = t.AwaitsApproval(projectApproved)
		decorate(&t)
		out = append(out, t)
	}
	return out, rows.Err()
}

// ReportTaskModel stores the model a running task's session is using now, apart from the
// requested one, and the account it runs on, and says whether either changed. An empty account
// means the runner does not know it and keeps the stored one. It returns ErrConflict when the task is not
// running tmuxSession (it finished, or was claimed again).
func (s *Store) ReportTaskModel(id int64, tmuxSession, mdl, account string) (task model.Task, changed bool, err error) {
	err = s.inTx(func(tx *Store) error {
		if task, err = tx.GetTask(id); err != nil {
			return err
		}
		if task.Status != model.TaskStatusRunning || task.TmuxSession != tmuxSession {
			return ErrConflict
		}
		if account == "" {
			account = task.Account
		}
		if task.ModelObserved == mdl && task.Account == account {
			return nil
		}
		if _, err := tx.db.Exec(`UPDATE tasks SET model_observed=?, account=? WHERE id=?`, mdl, account, id); err != nil {
			return err
		}
		task.ModelObserved, task.Account, changed = mdl, account, true
		return nil
	})
	return task, changed, err
}

// UnfinishedTasks returns the app's tasks that may still change by themselves.
func (s *Store) UnfinishedTasks(app string) ([]model.Task, error) {
	return s.queryTasks(`WHERE t.app=? AND t.status NOT IN ('done','cancelled') ORDER BY t.id ASC`, app)
}

// Waiting returns the ids of the tasks, of any app, with an edge to the task or question depID.
func (s *Store) Waiting(depKind string, depID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT task_id FROM task_dependencies WHERE dep_kind=? AND dep_id=? ORDER BY task_id`, depKind, depID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SetTaskPriority stores the task's priority (model.Task.Priority) and says whether it changed.
// It applies in any status, and is not an edit: the task's revision stays the same.
func (s *Store) SetTaskPriority(id int64, priority int) (task model.Task, changed bool, err error) {
	err = s.inTx(func(tx *Store) error {
		if task, err = tx.GetTask(id); err != nil || task.Priority == priority {
			return err
		}
		if _, err := tx.db.Exec(`UPDATE tasks SET priority=? WHERE id=?`, priority, id); err != nil {
			return err
		}
		task.Priority, changed = priority, true
		return nil
	})
	return task, changed, err
}

// SetTaskOrder makes the queued tasks in ids run in that order, by priority (NextReadyTask). It
// returns them in that order, and the ones whose priority changed.
//
// Ids that are no longer queued (claimed or deleted since the list was drawn) are left out. From
// the last task up, each one keeps its priority when that already puts it before the next, and
// otherwise is raised just enough. So a move rewrites few tasks, and a task queued later, with
// the default priority 0, still runs after the ones arranged here.
func (s *Store) SetTaskOrder(ids []int64) (ordered, changed []model.Task, err error) {
	err = s.inTx(func(tx *Store) error {
		queued, err := tx.queryTasks(`WHERE t.status='queued' OR (t.status='on_hold' AND t.prev_status='queued')`)
		if err != nil {
			return err
		}
		byID := make(map[int64]model.Task, len(queued))
		for _, t := range queued {
			byID[t.ID] = t
		}
		ordered = make([]model.Task, 0, len(ids))
		for _, id := range ids {
			if t, ok := byID[id]; ok {
				ordered = append(ordered, t)
			}
		}
		for i := len(ordered) - 2; i >= 0; i-- {
			t, next := &ordered[i], ordered[i+1]
			lowest := next.Priority
			if t.ID > next.ID { // among equals the older one runs first
				lowest++
			}
			if t.Priority >= lowest {
				continue
			}
			t.Priority = lowest
			if _, err := tx.db.Exec(`UPDATE tasks SET priority=? WHERE id=?`, t.Priority, t.ID); err != nil {
				return err
			}
			changed = append(changed, *t)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return ordered, changed, nil
}

// NextReadyTask returns the queued task to run next when a slot is free: a forced one first, then
// the one with the highest priority, the oldest among equals. Its incoming task dependencies are
// all done and its incoming question dependencies all answered. A task that waits for a review's
// edits to be written is left out (heldForEdits).
func (s *Store) NextReadyTask() (*model.Task, error) { return s.nextReady(false) }

// NextForcedTask is NextReadyTask among the forced tasks only: what may run when no slot is free.
func (s *Store) NextForcedTask() (*model.Task, error) { return s.nextReady(true) }

func (s *Store) nextReady(forcedOnly bool) (*model.Task, error) {
	held, err := s.heldForEdits()
	if err != nil {
		return nil, err
	}
	args := []any{forcedOnly}
	for _, id := range held {
		args = append(args, id)
	}
	// The 0 keeps the list non-empty; no task has that id.
	ts, err := s.queryTasks(`WHERE t.status='queued' AND (t.forced OR NOT ?)
		AND t.id NOT IN (0`+strings.Repeat(",?", len(held))+`)
		AND NOT EXISTS (
			SELECT 1 FROM task_dependencies d
			JOIN tasks up ON d.dep_kind='task' AND up.id=d.dep_id
			WHERE d.task_id=t.id AND up.status != 'done'
		)
		AND NOT EXISTS (
			SELECT 1 FROM task_dependencies d
			JOIN questions q ON d.dep_kind='question' AND q.id=d.dep_id
			WHERE d.task_id=t.id AND q.status != 'answered' AND q.deleted_at IS NULL
		)
		ORDER BY t.forced DESC, t.priority DESC, t.id ASC LIMIT 1`, args...)
	if err != nil || len(ts) == 0 {
		return nil, err
	}
	return &ts[0], nil
}

// NextCompletingTask returns the oldest task waiting to be merged by the runner.
func (s *Store) NextCompletingTask() (*model.Task, error) {
	ts, err := s.queryTasks(`WHERE t.status='completing' ORDER BY t.id ASC LIMIT 1`)
	if err != nil || len(ts) == 0 {
		return nil, err
	}
	return &ts[0], nil
}

// UpstreamForTask returns all upstream tasks and questions feeding taskID.
func (s *Store) UpstreamForTask(taskID int64) ([]model.Task, []model.Question, error) {
	tasks, err := s.queryTasks(`WHERE t.id IN (SELECT dep_id FROM task_dependencies WHERE task_id=? AND dep_kind='task') ORDER BY t.id ASC`, taskID)
	if err != nil {
		return nil, nil, err
	}
	qs, err := s.query(`WHERE q.id IN (SELECT dep_id FROM task_dependencies WHERE task_id=? AND dep_kind='question') AND q.deleted_at IS NULL ORDER BY q.id ASC`, taskID)
	return tasks, qs, err
}

// ClaimTask atomically transitions a queued task to running. A task that is not queued (a
// runner lost the race, or the user moved it) comes back with ErrAlreadyClaimed.
func (s *Store) ClaimTask(id int64, req model.ClaimRequest) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		out, err = tx.fire(id, lifecycle.Claim, FireOpts{Actor: lifecycle.ActorRunner,
			Args: lifecycle.Args{Claim: lifecycle.ClaimArgs(req)}})
		if errors.Is(err, ErrTransitionRefused) {
			if out, err = tx.GetTask(id); err != nil {
				return err
			}
			return ErrAlreadyClaimed
		}
		return err
	})
	return out, err
}

// CompleteTask fires complete on a running task, or retry_merge on a needs_review one, with an
// optional handoff summary. An empty summary keeps the stored one. A task in any other status
// is refused (ErrTransitionRefused), no longer a silent no-op.
func (s *Store) CompleteTask(id int64, summary string) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetTask(id)
		if err != nil {
			return err
		}
		trig := lifecycle.Complete
		if cur.Status == model.TaskStatusNeedsReview {
			trig = lifecycle.RetryMerge
		}
		out, err = tx.fire(id, trig, FireOpts{Actor: lifecycle.ActorAgent,
			Args: lifecycle.Args{Summary: strings.TrimSpace(summary)}})
		return err
	})
	return out, err
}

// MarkMerged fires merged (ok), or the failure trigger that fits the task's status: merge_failed
// from completing, session_lost from running, launch_failed from queued. Any other status is
// refused.
func (s *Store) MarkMerged(id int64, req model.MergedRequest) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetTask(id)
		if err != nil {
			return err
		}
		trig := lifecycle.Merged
		if !req.OK {
			switch cur.Status {
			case model.TaskStatusRunning:
				trig = lifecycle.SessionLost
			case model.TaskStatusQueued:
				trig = lifecycle.LaunchFailed
			default:
				trig = lifecycle.MergeFailed
			}
		}
		out, err = tx.fire(id, trig, FireOpts{Actor: lifecycle.ActorRunner, Args: lifecycle.Args{Error: req.Error}})
		return err
	})
	return out, err
}

// ApplySuggestions applies one orchestrator pass in a single transaction and finishes its
// job. A pass that reports an error, or that fails for any reason (invalid suggestions
// included), changes nothing else but fails the job and settles the app's waiting drafts
// with the error. Invalid suggestions also return ErrInvalidTask or ErrInvalidProject. A pass
// whose job is not running (ended, or back in the queue after its lease ran out) is stale: it
// changes nothing and returns ErrStalePass.
func (s *Store) ApplySuggestions(app string, req model.SuggestionsRequest) (model.SuggestionsResult, error) {
	var res model.SuggestionsResult
	err := s.inTx(func(tx *Store) error {
		if stale, err := tx.jobStale(req.JobID); err != nil {
			return err
		} else if stale {
			return ErrStalePass
		}
		if req.Error != "" {
			return tx.failPass(app, req.JobID, req.Error)
		}
		var err error
		res, err = tx.applyPass(app, req)
		return err
	})
	if err != nil && !errors.Is(err, ErrStalePass) && req.Error == "" {
		// The transaction rolled back. Without this the job would run again when its lease expires.
		if failErr := s.failPass(app, req.JobID, err.Error()); failErr != nil {
			// Not wrapped: the client must not read an invalid-suggestions error (422) when the job did not fail.
			err = fmt.Errorf("%v; and failing the job: %v", err, failErr)
		}
	}
	if err != nil {
		return emptyResult(), err
	}
	return res, nil
}

func emptyResult() model.SuggestionsResult {
	return model.SuggestionsResult{Projects: []model.Project{}, Tasks: []model.Task{}, Dependencies: []model.Dependency{}, SkippedEdges: []model.SkippedEdge{}}
}

// jobStale reports whether the job exists and is not running: it is done or failed, or its
// lease ran out and it went back to the queue, to be run again. A zero id (an old runner that
// sends no job_id) or an unknown one is not stale.
func (s *Store) jobStale(jobID int64) (bool, error) {
	if jobID == 0 {
		return false, nil
	}
	job, err := s.GetOrchestrateJob(jobID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return job.Status != model.OrchestrateRunning, nil
}

// failPass fails the pass's job and records why on the drafts that waited for it. When the
// job is no longer running it does nothing: those drafts belong to a newer job.
func (s *Store) failPass(app string, jobID int64, errText string) error {
	return s.inTx(func(tx *Store) error {
		if stale, err := tx.jobStale(jobID); err != nil || stale {
			return err
		}
		job, err := tx.passJob(jobID)
		if err != nil {
			return err
		}
		if job.ProjectID == 0 && job.DocumentKind != model.DocumentKindEdits {
			if err := tx.settleDrafts(app, job, errText, false, nil); err != nil {
				return err
			}
		}
		return tx.finishPass(jobID, errText)
	})
}

// finishPass ends the pass's job. An old runner may send no job_id, and a job may be gone.
func (s *Store) finishPass(jobID int64, errText string) error {
	if jobID == 0 {
		return nil
	}
	if _, err := s.FinishOrchestrateJob(jobID, errText); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

// passJob returns the pass's job, or an empty one when there is none.
func (s *Store) passJob(id int64) (model.OrchestrateJob, error) {
	if id == 0 {
		return model.OrchestrateJob{}, nil
	}
	job, err := s.GetOrchestrateJob(id)
	if errors.Is(err, ErrNotFound) {
		return model.OrchestrateJob{}, nil
	}
	return job, err
}

// settleDrafts marks the app's waiting drafts as seen by the orchestrator, with errText when
// the pass failed. Drafts added or edited after the job was claimed were not in the graph the
// pass read, and one on hold at that time was not the pass's to place, so they keep waiting. With keepUnplaced, so do drafts that have no project yet, and
// so do the ones in waiting, which the pass left for a later one. A job is queued when any draft
// still waits.
func (s *Store) settleDrafts(app string, job model.OrchestrateJob, errText string, keepUnplaced bool, waiting []int64) error {
	where := ` WHERE app=? AND status='draft' AND orchestrator_needed=1`
	args := []any{app}
	if job.ClaimedAt != nil {
		where += ` AND created_at<=? AND edited_at<? AND COALESCE((SELECT to_status FROM task_transitions
			WHERE task_id=tasks.id AND created_at<=? ORDER BY id DESC LIMIT 1), '')!='on_hold'`
		claimed := job.ClaimedAt.UnixMilli()
		args = append(args, claimed, claimed, claimed)
	}
	if keepUnplaced {
		where += ` AND project_id IS NOT NULL`
	}
	for _, id := range waiting {
		where += ` AND id!=?`
		args = append(args, id)
	}
	if errText == "" {
		// A pass placed and wired these drafts: those in an approved project are approved with it.
		rows, err := s.db.Query(`SELECT id FROM tasks`+where+
			` AND project_id IN (SELECT id FROM projects WHERE approved=1)
			AND `+revisionReviewOf("tasks.id")+` IS NULL ORDER BY id ASC`, args...)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			// The UPDATE below only reaches drafts, so clear the pass flags here: once approved
			// the task is no longer a draft.
			if _, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error='' WHERE id=?`, id); err != nil {
				return err
			}
			if _, err := s.fire(id, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorOrchestrator, NoWire: true}); err != nil {
				return err
			}
		}
	}
	if _, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error=?`+where, append([]any{errText}, args...)...); err != nil {
		return err
	}
	var more bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE app=? AND status='draft' AND orchestrator_needed=1)`, app).Scan(&more); err != nil {
		return err
	}
	if more {
		return s.queueForApp(app)
	}
	return nil
}

// awaitPass marks a draft, or a held one that will return to draft, as waiting for the
// orchestrator again: an earlier pass may have given up on it.
func (s *Store) awaitPass(id int64) error {
	_, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=1, orchestrator_error=''
		WHERE id=? AND (status='draft' OR (status='on_hold' AND prev_status='draft'))`, id)
	return err
}

// applyPass does the work of ApplySuggestions. It must run inside inTx.
func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.SuggestionsResult, error) {
	p := newPass(s, app)
	job, err := s.passJob(req.JobID)
	if err != nil {
		return p.res, err
	}
	p.job = job
	// Before the rest: a document's job that runs again must not ask about these drafts again.
	if err := p.applyMoves(req, job); err != nil {
		return p.res, err
	}
	if req.Revision != nil {
		// Written from texts the user has changed since: the pass runs again and reads the new ones.
		if edited, err := s.revisionEdited(*req.Revision, job); err != nil {
			return p.res, err
		} else if edited {
			if req.Revision.InfoTaskID != 0 {
				if err := s.awaitPass(req.Revision.InfoTaskID); err != nil {
					return p.res, err
				}
			}
			return p.res, s.requeueJob(job.ID)
		}
	}
	if req.ReplaceTaskID != nil && len(req.NewTasks) > 0 {
		if err := s.checkNotInRevision(*req.ReplaceTaskID, job); err != nil {
			return p.res, err
		}
	}
	// A held draft is being edited in the app, and one edited since the job was claimed was read
	// with its old text: its replacement cannot be applied. The draft waits for another pass. One
	// moved to another app since the claim belongs to that app's passes now.
	heldSkipped := false
	if req.ReplaceTaskID != nil && len(req.NewTasks) > 0 {
		if t, err := s.GetTask(*req.ReplaceTaskID); err == nil {
			edited, err := s.editedDuring(t.ID, job)
			if err != nil {
				return p.res, err
			}
			here := t.App == app
			if edited || (here && t.Status == model.TaskStatusOnHold) {
				if here {
					if err := s.awaitPass(t.ID); err != nil {
						return p.res, err
					}
				}
				// A document's new tasks mix its own with the draft's replacement and cannot be
				// told apart, so none is applied and the same job runs again.
				if job.AttachesDocument() {
					return p.res, s.requeueJob(job.ID)
				}
				// Otherwise they are all the replacement: they are dropped, and settleDrafts,
				// the draft's release or its move queues the next pass.
				req.NewTasks, heldSkipped = nil, true
			}
		}
	}
	if req.Project != nil {
		if err := p.startSpecProject(*req.Project); err != nil {
			return p.res, err
		}
	}
	if req.ReplaceTaskID != nil && len(req.NewTasks) > 0 { // with nothing to place there is nothing to replace
		if err := p.loadReplaced(*req.ReplaceTaskID); err != nil {
			return p.res, err
		}
	}
	// The replaced draft is cancelled first, so that it no longer counts as its project's
	// deploy task when the new tasks are placed.
	if p.replaced != nil && len(req.NewTasks) > 0 {
		if err := p.cancelReplaced(); err != nil {
			return p.res, err
		}
	}
	for _, st := range req.NewTasks {
		if err := p.addTask(st); err != nil {
			return p.res, err
		}
	}
	if p.replaced != nil && len(req.NewTasks) > 0 {
		if err := s.repointLoopTask(p.replaced.ID, p.replacements()); err != nil {
			return p.res, err
		}
		for _, t := range p.res.Tasks { // what this pass created in the draft's place
			if err := s.copyTaskImages(p.replaced.ID, t.ID); err != nil {
				return p.res, err
			}
		}
		if err := p.handOverEdges(); err != nil {
			return p.res, err
		}
	}
	for id, title := range req.Titles {
		title = strings.TrimSpace(title)
		if title == "" {
			continue
		}
		// A held task is being edited in the app: its title is the user's.
		if t, err := s.GetTask(id); errors.Is(err, ErrNotFound) || (err == nil && (t.App != app || t.Status == model.TaskStatusOnHold)) {
			continue
		} else if err != nil {
			return p.res, err
		}
		// So is the title of one edited while the pass ran.
		if edited, err := s.editedDuring(id, job); err != nil {
			return p.res, err
		} else if edited {
			continue
		}
		if _, err := s.UpdateTask(id, model.UpdateTaskRequest{Title: &title}); err != nil && !errors.Is(err, ErrNotFound) {
			return p.res, err
		}
	}
	for _, e := range req.Edges {
		if err := p.addSuggestedEdge(e); err != nil {
			return p.res, err
		}
	}
	for _, st := range req.NewTasks {
		if err := p.addPlanEdge(st); err != nil {
			return p.res, err
		}
	}
	if err := p.adoptEdgeProjects(); err != nil {
		return p.res, err
	}
	if err := p.wireFinalTasks(); err != nil {
		return p.res, err
	}
	if err := p.moveOrphanedEdges(); err != nil {
		return p.res, err
	}
	if err := p.approveSmallProjects(); err != nil {
		return p.res, err
	}
	if req.Revision != nil {
		if err := p.proposeRevision(*req.Revision, job); err != nil {
			return p.res, err
		}
	}
	if err := s.recordSkippedEdges(req.JobID, p.res.SkippedEdges); err != nil {
		return p.res, err
	}
	if err := p.loadProjects(); err != nil {
		return p.res, err
	}
	// A project feedback pass places no unrelated drafts, so it never settles them. Nor does one
	// that only writes edits.
	if job.ProjectID == 0 && job.DocumentKind != model.DocumentKindEdits {
		// The orchestrator places one draft per pass, and a spec's pass may place none. The app's
		// other drafts without a project then wait for the next pass. Only a pass that placed a
		// draft that had no project (placedOne) keeps the others waiting: replacing a draft that
		// already had a project, or placing nothing, settles them, so passes end.
		placedOne := p.replaced != nil && p.replaced.ProjectID == nil && p.replaced.OrchestratorNeeded && len(p.joined) > 0
		// Skipping a held draft, or moving one, placed nothing, so the app's other unplaced drafts wait too.
		// Nor did proposing a revision. One that an open review already covers does not count, so passes end.
		keepWaiting := job.AttachesDocument() || placedOne || heldSkipped || len(req.MoveTasks) > 0 || p.res.ReviewCreated
		if err := s.settleDrafts(app, job, "", keepWaiting, req.WaitingTaskIDs); err != nil {
			return p.res, err
		}
	}
	if err := p.reloadTasks(); err != nil {
		return p.res, err
	}
	if p.res.ClosedReview, err = s.closeRevised(req.JobID); err != nil {
		return p.res, err
	}
	return p.res, s.finishPass(req.JobID, "")
}

// ListApps returns every app that has tasks or questions, with status counts.
func (s *Store) ListApps() ([]model.AppSummary, error) {
	byApp := map[string]*model.AppSummary{}
	get := func(p string) *model.AppSummary {
		if ps, ok := byApp[p]; ok {
			return ps
		}
		ps := &model.AppSummary{App: p}
		byApp[p] = ps
		return ps
	}
	ts, err := s.queryTasks(`WHERE t.status != 'cancelled' ORDER BY t.id ASC`)
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		ps := get(t.App)
		// a hold does not change what the task is waiting to become: count the display status
		switch t.DisplayStatus {
		case model.TaskStatusDraft:
			ps.Draft++
		case model.TaskStatusQueued:
			ps.Queued++
		case model.TaskStatusRunning:
			ps.Running++
			if t.WaitingForAnswer {
				ps.WaitingForAnswer++
			}
		case model.TaskStatusNeedsReview:
			ps.NeedsReview++
		}
	}
	qs, err := s.List(model.StatusOpen, 500)
	if err != nil {
		return nil, err
	}
	for _, q := range qs {
		get(q.App).OpenQuestions++
	}
	out := make([]model.AppSummary, 0, len(byApp))
	for _, ps := range byApp {
		out = append(out, *ps)
	}
	return out, nil
}

// AppGraph returns the app's projects, all non-cancelled tasks and open/recent (24 h) questions for an app,
// along with both explicit dependency edges and asking_task -> question links.
func (s *Store) AppGraph(app string) (model.AppGraph, error) {
	ts, err := s.queryTasks(`WHERE t.app=? AND t.status != 'cancelled' ORDER BY t.id ASC`, app)
	if err != nil {
		return model.AppGraph{}, err
	}
	allQs, err := s.query(`WHERE (q.status='open' OR q.answered_at >= ?) AND q.deleted_at IS NULL ORDER BY q.id ASC`,
		s.Now().Add(-model.ReattachWindow).UnixMilli())
	if err != nil {
		return model.AppGraph{}, err
	}
	projects, err := s.ListProjects(app)
	if err != nil {
		return model.AppGraph{}, err
	}
	g := model.AppGraph{App: app, Projects: projects, Nodes: []model.GraphNode{}, Edges: []model.GraphEdge{}}
	taskIDs := map[int64]bool{}
	for i := range ts {
		taskIDs[ts[i].ID] = true
		t := ts[i]
		g.Nodes = append(g.Nodes, model.GraphNode{Kind: "task", ID: t.ID, Task: &t})
	}
	for i := range allQs {
		if filepath.Base(allQs[i].Cwd) != app {
			continue
		}
		q := allQs[i]
		g.Nodes = append(g.Nodes, model.GraphNode{Kind: "question", ID: q.ID, Question: &q})
		if q.TaskID != nil && taskIDs[*q.TaskID] {
			g.Edges = append(g.Edges, model.GraphEdge{
				FromKind: "task", FromID: *q.TaskID, ToKind: "question", ToID: q.ID, Source: "asked_by",
			})
		}
	}
	rows, err := s.db.Query(`SELECT d.id, d.task_id, d.dep_kind, d.dep_id, d.source, d.reason
		FROM task_dependencies d JOIN tasks t ON t.id=d.task_id
		WHERE t.app=? AND t.status != 'cancelled' ORDER BY d.id ASC`, app)
	if err != nil {
		return model.AppGraph{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var e model.GraphEdge
		e.ToKind = "task"
		if err := rows.Scan(&e.ID, &e.ToID, &e.FromKind, &e.FromID, &e.Source, &e.Reason); err != nil {
			return model.AppGraph{}, err
		}
		g.Edges = append(g.Edges, e)
	}
	return g, rows.Err()
}
