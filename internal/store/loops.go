package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"claudio/internal/apppicker"
	"claudio/internal/lifecycle"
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

func (e *LoopOpenError) Error() string   { return ErrLoopOpen.Error() }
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
	return s.backfillLoopRuns()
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
		if req.Name != nil {
			name = strings.TrimSpace(*req.Name)
		}
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		if req.Trigger != nil {
			trigger = *req.Trigger
			if trigger != cur.Trigger && trigger == model.LoopTriggerEvent {
				sched = nil
			}
		}
		if req.Schedule != nil {
			sched = req.Schedule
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
		// Only a real change recomputes next_run_at: a client that resends the same schedule
		// must not silently drop a run that is due but not ticked yet.
		switch {
		case !enabled || normSched == nil:
			nextRun = sql.NullInt64{}
		case !cur.Enabled || cur.NextRunAt == nil || !reflect.DeepEqual(cur.Schedule, normSched):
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
	out, err := s.queryLoopRuns(`WHERE r.loop_id=? ORDER BY r.created_at DESC, r.id DESC LIMIT ?`, loopID, limit)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Tasks, out[i].Skipped, err = s.listLoopRunTasks(out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) getLoopRunByID(id int64) (model.LoopRun, error) {
	runs, err := s.queryLoopRuns(`WHERE r.id=?`, id)
	if err != nil {
		return model.LoopRun{}, err
	}
	if len(runs) == 0 {
		return model.LoopRun{}, ErrNotFound
	}
	return runs[0], nil
}

// queryLoopRuns loads run rows without the tasks they created.
func (s *Store) queryLoopRuns(where string, args ...any) ([]model.LoopRun, error) {
	rows, err := s.db.Query(`SELECT r.id, r.loop_id, r.cause, r.scheduled_at, COALESCE(r.event_key, ''),
		r.subject, r.vars_json, r.occurred_at, r.status, r.reason, r.task_id,
		`+liveTaskStatusExpr+`, COALESCE(t.summary, ''), COALESCE(t.error, ''),
		r.created_at, r.started_at
		FROM loop_runs r LEFT JOIN tasks t ON t.id = r.task_id `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.LoopRun{}
	for rows.Next() {
		var r model.LoopRun
		var schedAt, occAt, taskID, startedAt sql.NullInt64
		var varsJSON string
		var createdAt int64
		if err := rows.Scan(&r.ID, &r.LoopID, &r.Cause, &schedAt, &r.EventKey,
			&r.Subject, &varsJSON, &occAt, &r.Status, &r.Reason, &taskID,
			&r.TaskStatus, &r.TaskSummary, &r.TaskError, &createdAt, &startedAt); err != nil {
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
	return out, rows.Err()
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
	if subject != "" {
		title = fmt.Sprintf("%s (%s)", lp.Name, subject)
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
			err = model.ValidateLoopVars(lp.Prompt, req.Vars)
		} else {
			err = model.ValidateLoopVarValues(req.Vars)
		}
		if err == nil {
			// The subject ends up in the task title, so it follows the same limits.
			err = model.ValidateLoopVarValues(map[string]string{"subject": req.Subject})
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidLoop, err)
		}
		open, err := tx.openLoopRunBrief(lp.ID, lp.Trigger)
		if err != nil {
			return err
		}
		if open != nil {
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
			b, err := json.Marshal(req.Vars)
			if err != nil {
				return err
			}
			varsJSON = string(b)
		}
		now := tx.Now().UnixMilli()
		res, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, subject, vars_json, status, task_id, created_at, started_at)
			VALUES(?,?,?,?,?,?,?,?)`,
			lp.ID, model.LoopCauseManual, subject, varsJSON, model.LoopRunStarted, task.ID, now, now)
		if err != nil {
			return err
		}
		runID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err := tx.linkRunTask(task.ID); err != nil {
			return err
		}
		// Re-read the task so the read-only LoopID and LoopSlug are populated.
		if out.Task, err = tx.GetTask(task.ID); err != nil {
			return err
		}
		out.Run, err = tx.getLoopRunByID(runID)
		return err
	})
	if err != nil {
		return model.RunLoopResponse{}, err
	}
	return out, nil
}

// TickLoops fires any due schedule loops (recording missed or skipped: still_open as needed)
// and drains waiting events on event loops whose open run passed the 24-hour blocking window.
// A loop that fails does not stop the others: the result lists everything that was committed,
// also when the returned error is not nil.
func (s *Store) TickLoops() (TickResult, error) {
	var res TickResult
	var errs []error
	tick := func(query string, args []any, one func(int64) (*model.Task, bool, error)) {
		ids, err := s.queryIDs(query, args...)
		if err != nil {
			errs = append(errs, err)
			return
		}
		for _, id := range ids {
			task, changed, err := one(id)
			if err != nil {
				errs = append(errs, fmt.Errorf("loop %d: %w", id, err))
				continue
			}
			if task != nil {
				res.CreatedTasks = append(res.CreatedTasks, *task)
			}
			if changed {
				res.UpdatedLoopIDs = append(res.UpdatedLoopIDs, id)
			}
		}
	}
	tick(`SELECT id FROM loops
		WHERE deleted_at IS NULL AND enabled=1 AND trigger='schedule'
		  AND next_run_at IS NOT NULL AND next_run_at <= ?
		ORDER BY next_run_at ASC, id ASC`, []any{s.Now().UnixMilli()}, s.tickOneScheduleLoop)
	// Also drain event loops with waiting runs (handles a blocker crossing the 24h limit).
	tick(`SELECT DISTINCT l.id FROM loops l
		JOIN loop_runs r ON r.loop_id = l.id
		WHERE l.deleted_at IS NULL AND l.enabled=1 AND l.trigger='event' AND r.status='waiting'
		ORDER BY l.id ASC`, nil, s.DrainWaitingRuns)
	return res, errors.Join(errs...)
}

// queryIDs returns the single id column of a query, with its rows closed.
func (s *Store) queryIDs(query string, args ...any) ([]int64, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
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
		due := lp.NextRunAt.In(now.Location())
		nowMS := now.UnixMilli()
		if now.Sub(due) > model.LoopGraceWindow {
			if _, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, scheduled_at, status, created_at) VALUES(?,?,?,?,?)`,
				lp.ID, model.LoopCauseSchedule, due.UnixMilli(), model.LoopRunMissed, nowMS); err != nil {
				return err
			}
			// The first occurrence still on time or ahead: after days off, today's run may
			// be inside the grace window and must not be lost with the old one.
			due = model.NextScheduleTime(*lp.Schedule, now.Add(-model.LoopGraceWindow-time.Nanosecond))
		}
		next := due
		if !due.After(now) {
			open, err := tx.openLoopRunBrief(lp.ID, lp.Trigger)
			if err != nil {
				return err
			}
			if open != nil {
				if _, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, scheduled_at, status, reason, created_at) VALUES(?,?,?,?,?,?)`,
					lp.ID, model.LoopCauseSchedule, due.UnixMilli(), model.LoopRunSkipped, model.LoopSkipStillOpen, nowMS); err != nil {
					return err
				}
			} else {
				task, err := tx.startRunTask(lp, "", lp.Prompt)
				if err != nil {
					return err
				}
				if _, err := tx.db.Exec(`INSERT INTO loop_runs(loop_id, cause, scheduled_at, status, task_id, created_at, started_at) VALUES(?,?,?,?,?,?,?)`,
					lp.ID, model.LoopCauseSchedule, due.UnixMilli(), model.LoopRunStarted, task.ID, nowMS, nowMS); err != nil {
					return err
				}
				if err := tx.linkRunTask(task.ID); err != nil {
					return err
				}
				if task, err = tx.GetTask(task.ID); err != nil {
					return err
				}
				created = &task
			}
			next = model.NextScheduleTime(*lp.Schedule, now)
		}
		if _, err := tx.db.Exec(`UPDATE loops SET next_run_at=?, updated_at=? WHERE id=?`, next.UnixMilli(), nowMS, lp.ID); err != nil {
			return err
		}
		changed = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return created, changed, nil
}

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
		err = model.ValidateLoopVarValues(req.Vars)
		if err == nil {
			// The subject ends up in the task title, so it follows the same limits.
			err = model.ValidateLoopVarValues(map[string]string{"subject": req.Subject})
		}
		if err != nil {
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
		if err := tx.linkRunTask(task.ID); err != nil {
			return err
		}
		task, err = tx.GetTask(task.ID)
		if err != nil {
			return err
		}
		createdTask = &task
		resp = model.LoopEventResponse{Result: model.LoopEventResultStarted, RunID: id, TaskID: &task.ID}
		return nil
	})
	if err != nil {
		return model.LoopEventResponse{}, nil, err
	}
	return resp, createdTask, nil
}

// DrainWaitingRuns starts the oldest waiting run of an active, enabled event loop when no run
// is blocking it, re-checking Rule 3 (covered) for each waiting run in FIFO order.
func (s *Store) DrainWaitingRuns(loopID int64) (*model.Task, bool, error) {
	var started *model.Task
	var changed bool
	err := s.inTx(func(tx *Store) error {
		lp, err := tx.getLoopByID(loopID, false)
		if errors.Is(err, ErrNotFound) { // deleted loops keep their waiting runs
			return nil
		}
		if err != nil {
			return err
		}
		if !lp.Enabled || lp.Trigger != model.LoopTriggerEvent {
			return nil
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
			if err := tx.linkRunTask(task.ID); err != nil {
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
	if err != nil {
		return nil, false, err
	}
	return started, changed, nil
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
		if err != nil {
			return err
		}
		return tx.refreshLoopEffects(&fx)
	})
	if err != nil {
		return model.AddLoopTaskResponse{}, AddLoopTaskEffects{}, err
	}
	return resp, fx, nil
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
		return tx.refreshLoopEffects(&fx)
	})
	if err != nil {
		return model.AddLoopTaskResponse{}, AddLoopTaskEffects{}, err
	}
	return resp, fx, nil
}

// refreshLoopEffects reads the effect tasks again: edges added after a task was read raised
// its revision.
func (s *Store) refreshLoopEffects(fx *AddLoopTaskEffects) error {
	for _, tasks := range [][]model.Task{fx.CreatedTasks, fx.UpdatedTasks} {
		for i := range tasks {
			t, err := s.GetTask(tasks[i].ID)
			if err != nil {
				return err
			}
			tasks[i] = t
		}
	}
	return nil
}

func (s *Store) addLoopTaskInTx(lp model.Loop, runID int64, req model.AddLoopTaskRequest, force bool, replaceSkippedID int64, fx *AddLoopTaskEffects) (model.AddLoopTaskResponse, error) {
	// 1. Look for any open loop_tasks row for (loop_id, subject). Open means the update task
	// is not done or cancelled, or its deploy task still has work to do: the update is done,
	// or the deploy already started. The unstarted deploy task left by a cancelled update
	// does not count, or cancelling would block every later version.
	rows, err := s.db.Query(`SELECT lt.id, lt.task_id, lt.deploy_task_id, lt.fingerprint
		FROM loop_tasks lt
		LEFT JOIN tasks t ON t.id = lt.task_id
		LEFT JOIN tasks dt ON dt.id = lt.deploy_task_id
		WHERE lt.loop_id=? AND lt.subject=? AND lt.task_id IS NOT NULL
		  AND (COALESCE(t.status,'cancelled') NOT IN ('done','cancelled')
		       OR (COALESCE(dt.status,'cancelled') NOT IN ('done','cancelled')
		           AND (t.status='done' OR dt.started_at IS NOT NULL)))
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

	var mainTask model.Task
	var deployPtr *int64
	if hasOpen {
		mainTask, err = s.GetTask(openTaskID)
		if err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		deployPtr = nullPtr(openDeployID)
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
	}

	// 2. Check already_tried, before creating a task or updating the open one:
	// any closed loop_tasks row with the same (loop_id, subject, fingerprint).
	if !force {
		var priorTaskID int64
		err := s.db.QueryRow(`SELECT task_id FROM loop_tasks
			WHERE loop_id=? AND subject=? AND fingerprint=? AND task_id IS NOT NULL
			ORDER BY id DESC LIMIT 1`, lp.ID, req.Subject, req.Fingerprint).Scan(&priorTaskID)
		if err == nil {
			reqBytes, err := json.Marshal(req)
			if err != nil {
				return model.AddLoopTaskResponse{}, err
			}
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

	if hasOpen {
		// Open, unstarted, different fingerprint -> update prompt & fingerprint in place.
		if err := s.updateLoopTask(lp, runID, req, mainTask, &deployPtr, fx); err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		if _, err := s.db.Exec(`UPDATE loop_tasks SET fingerprint=?, loop_run_id=?, deploy_task_id=? WHERE id=?`,
			req.Fingerprint, runID, deployPtr, openLTID); err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		mainTask, err = s.GetTask(mainTask.ID)
		if err != nil {
			return model.AddLoopTaskResponse{}, err
		}
		if mainTask.Status == model.TaskStatusQueued {
			deps, err := s.wireOpenLoopSiblings(mainTask.ID)
			if err != nil {
				return model.AddLoopTaskResponse{}, err
			}
			fx.CreatedDeps = append(fx.CreatedDeps, deps...)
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
	mainTask, err = s.insertTaskWithStatus(model.CreateTaskRequest{
		App:       req.App,
		ProjectID: &proj.ID,
		Kind:      model.TaskKindTask,
		Title:     req.Title,
		Prompt:    formatLoopTaskPrompt(req.Prompt, req.NeedsApproval, req.ApprovalReason),
		Model:     lp.TaskModel,
		LoopRunID: runID,
		LoopPart:  model.LoopPartCreated,
	}, false, firstStatus)
	if err != nil {
		return model.AddLoopTaskResponse{}, err
	}
	fx.CreatedTasks = append(fx.CreatedTasks, mainTask)

	deployPtr = nil // an open task's deploy pointer never carries over to a new one
	if req.DeployPrompt != "" {
		dt, err := s.insertTaskWithStatus(model.CreateTaskRequest{
			App:       req.App,
			ProjectID: &proj.ID,
			Kind:      model.TaskKindDeploy,
			Title:     finalTaskTitle,
			Prompt:    req.DeployPrompt,
			Model:     lp.TaskModel,
			LoopRunID: runID,
			LoopPart:  model.LoopPartCreated,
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

// updateLoopTask replaces the proposal of an open, unstarted loop task. deployPtr is its
// deploy task, and is changed when one is added or dropped. It must run inside inTx.
func (s *Store) updateLoopTask(lp model.Loop, runID int64, req model.AddLoopTaskRequest, main model.Task, deployPtr **int64, fx *AddLoopTaskEffects) error {
	// A draft in an approved project was parked by the user (or demoted): only one that was
	// waiting for the proposal's own approval is approved by a proposal that needs none.
	var wasApproved bool
	if main.ProjectID != nil {
		var err error
		if wasApproved, err = s.projectApproved(*main.ProjectID); err != nil {
			return err
		}
		if _, err := s.db.Exec(`UPDATE projects SET title=?, approved=? WHERE id=?`, req.Title, !req.NeedsApproval, *main.ProjectID); err != nil {
			return err
		}
	}
	// takeOver makes a task this update changes the work of run runID.
	takeOver := func(id int64) error {
		_, err := s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, runID, model.LoopPartCreated, id)
		return err
	}
	// replace writes the new text, bumping the revision so an editor with the old one is
	// refused, and moves the task to the status the new proposal asks for.
	replace := func(t model.Task, title, prompt string) error {
		if _, err := s.db.Exec(`UPDATE tasks SET title=?, prompt=?, revision=revision+1 WHERE id=?`, title, prompt, t.ID); err != nil {
			return err
		}
		var err error
		switch {
		case req.NeedsApproval && t.Status == model.TaskStatusQueued:
			_, err = s.fire(t.ID, lifecycle.MoveToDraft, FireOpts{Actor: lifecycle.ActorSystem})
		case !req.NeedsApproval && !wasApproved && t.Status == model.TaskStatusDraft && t.RevisionReviewID == nil:
			_, err = s.fire(t.ID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorSystem})
		}
		return err
	}
	if err := takeOver(main.ID); err != nil {
		return err
	}
	if err := replace(main, req.Title, formatLoopTaskPrompt(req.Prompt, req.NeedsApproval, req.ApprovalReason)); err != nil {
		return err
	}

	switch {
	case *deployPtr != nil:
		dt, err := s.GetTask(**deployPtr)
		if err != nil {
			return err
		}
		if dt.StartedAt != nil || (dt.Status != model.TaskStatusDraft && dt.Status != model.TaskStatusQueued) {
			break
		}
		if err := takeOver(dt.ID); err != nil {
			return err
		}
		if req.DeployPrompt != "" {
			err = replace(dt, dt.Title, req.DeployPrompt)
		} else {
			_, err = s.fire(dt.ID, lifecycle.Cancel, FireOpts{Actor: lifecycle.ActorSystem})
			*deployPtr = nil
		}
		if err != nil {
			return err
		}
		fx.UpdatedTasks = append(fx.UpdatedTasks, dt)
	case req.DeployPrompt != "" && main.ProjectID != nil:
		// The user may have given the project a deploy task of their own.
		final, err := s.finalTask(*main.ProjectID)
		if err != nil || final != nil {
			return err
		}
		status := model.TaskStatusQueued
		if req.NeedsApproval {
			status = model.TaskStatusDraft
		}
		dt, err := s.insertTaskWithStatus(model.CreateTaskRequest{
			App: main.App, ProjectID: main.ProjectID, Kind: model.TaskKindDeploy,
			Title: finalTaskTitle, Prompt: req.DeployPrompt, Model: lp.TaskModel,
			LoopRunID: runID, LoopPart: model.LoopPartCreated,
		}, false, status)
		if err != nil {
			return err
		}
		added, _, err := s.wireFinalTask(*main.ProjectID, nil)
		if err != nil {
			return err
		}
		fx.CreatedTasks = append(fx.CreatedTasks, dt)
		fx.CreatedDeps = append(fx.CreatedDeps, added...)
		*deployPtr = &dt.ID
	}
	return nil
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

// cancelIdleLoopDeploy cancels the deploy task of a cancelled loop update task when it has not
// started and its project holds no other work for it to ship. deleting is the update task when it
// is being deleted instead, else 0. It must run inside inTx.
func (s *Store) cancelIdleLoopDeploy(updateID, deleting int64) error {
	var deployID int64
	err := s.db.QueryRow(`SELECT dt.id FROM loop_tasks lt JOIN tasks dt ON dt.id = lt.deploy_task_id
		WHERE lt.task_id=? AND dt.status IN ('draft','queued','on_hold') AND dt.started_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM tasks w
		                  WHERE w.project_id=dt.project_id AND w.kind!='deploy' AND w.status!='cancelled' AND w.id!=lt.task_id)`,
		updateID).Scan(&deployID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.fire(deployID, lifecycle.Cancel, FireOpts{Actor: lifecycle.ActorSystem, Deleting: deleting})
	return err
}

// removeCrossProjectLoopDeps drops the server's edges from a cancelled loop task to other
// projects' loop tasks so cancelling readitsoon does not leave readitsoon/major blocked
// forever. When only the deploy task is cancelled and its update task is still open, the
// waiting tasks wait on the update task instead: both work in the same repo.
func (s *Store) removeCrossProjectLoopDeps(cancelledTaskID, deleting int64) error {
	const edges = `FROM task_dependencies
		WHERE dep_kind='task' AND dep_id=? AND source=?
		  AND EXISTS (SELECT 1 FROM loop_tasks WHERE task_id=? OR deploy_task_id=?)
		  AND task_id IN (SELECT task_id FROM loop_tasks WHERE task_id IS NOT NULL)
		  AND COALESCE((SELECT project_id FROM tasks WHERE id=task_dependencies.task_id), -1) !=
		      COALESCE((SELECT project_id FROM tasks WHERE id=?), -2)`
	args := []any{cancelledTaskID, model.DepSourceOrchestrator, cancelledTaskID, cancelledTaskID, cancelledTaskID}
	var updateID int64
	err := s.db.QueryRow(`SELECT t.id FROM loop_tasks lt JOIN tasks t ON t.id = lt.task_id
		WHERE lt.deploy_task_id=? AND t.status NOT IN ('done','cancelled') AND t.id!=?`, cancelledTaskID, deleting).Scan(&updateID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	rows, err := s.db.Query(`SELECT id, task_id, dep_kind, dep_id, source, reason, created_at `+edges, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var removed []model.Dependency
	for rows.Next() {
		var d model.Dependency
		var created int64
		if err := rows.Scan(&d.ID, &d.TaskID, &d.DepKind, &d.DepID, &d.Source, &d.Reason, &created); err != nil {
			return err
		}
		d.CreatedAt = time.UnixMilli(created)
		removed = append(removed, d)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close() // the database has one connection
	if _, err := s.db.Exec(`DELETE `+edges, args...); err != nil {
		return err
	}
	s.loopDeps.removed = append(s.loopDeps.removed, removed...)
	if updateID == 0 {
		return nil
	}
	for _, d := range removed {
		dep, err := s.AddDependency(d.TaskID, model.AddDependencyRequest{
			DepKind: model.DepKindTask, DepID: updateID, Source: model.DepSourceOrchestrator, Reason: d.Reason,
		})
		if errors.Is(err, ErrCycle) {
			continue
		}
		if err != nil {
			return err
		}
		s.loopDeps.added = append(s.loopDeps.added, dep)
	}
	return nil
}

// repointLoopTask keeps the subject of a replaced loop update task covered: its loop_tasks row
// moves to the last task of created that is not a deploy task, and a replacement with no loop run
// gets the replaced task's. It does nothing for other tasks, or when nothing replaces it. It must
// run inside inTx.
func (s *Store) repointLoopTask(oldID int64, created []model.Task) error {
	var next int64
	for _, t := range created {
		if t.Kind != model.TaskKindDeploy {
			next = t.ID
		}
	}
	if next == 0 {
		return nil
	}
	res, err := s.db.Exec(`UPDATE loop_tasks SET task_id=? WHERE task_id=?`, next, oldID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	// Left without one, the next start's backfill would give it the row's run as "created".
	if _, err := s.db.Exec(`UPDATE tasks SET loop_part=?, loop_run_id=`+loopRunOfTask+`
		WHERE id=? AND loop_run_id IS NULL AND `+loopRunOfTask+` IS NOT NULL`,
		model.LoopPartFollowUp, oldID, next, oldID); err != nil {
		return err
	}
	t, err := s.GetTask(next)
	if err != nil || t.Status != model.TaskStatusQueued {
		return err
	}
	_, err = s.wireOpenLoopSiblings(next)
	return err
}
