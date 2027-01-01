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
