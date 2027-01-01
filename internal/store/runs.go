package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"claudio/internal/model"
)

// ErrInvalidRun is returned by UpsertTaskRuns for a run that fails validation.
var ErrInvalidRun = errors.New("invalid run")

// runSchema holds the per-run statistics. Timestamps are Unix milliseconds. task_runs rows
// reference tasks (DeleteTask removes them first); usage rows go with their run.
const runSchema = `
CREATE TABLE IF NOT EXISTS task_runs (
	id                  INTEGER PRIMARY KEY,
	task_id             INTEGER NOT NULL REFERENCES tasks(id),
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
	UNIQUE(task_id, source_ref)
);
CREATE INDEX IF NOT EXISTS task_runs_started ON task_runs(started_at);

CREATE TABLE IF NOT EXISTS task_run_usage (
	run_id              INTEGER NOT NULL REFERENCES task_runs(id) ON DELETE CASCADE,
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

// taskLaunch returns what the runner recorded at claim: the agent, and the model and effort it
// asked for. Empty for a task claimed by a runner that predates run statistics.
func (s *Store) taskLaunch(id int64) (agent, model, effort string, err error) {
	err = s.db.QueryRow(`SELECT agent, model, effort FROM tasks WHERE id=?`, id).Scan(&agent, &model, &effort)
	return
}

func validateRun(r model.TaskRun, sources []string) error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrInvalidRun, fmt.Sprintf(format, a...))
	}
	if r.Agent != model.AgentClaude && r.Agent != model.AgentAgy {
		return bad("agent must be %s or %s, got %q", model.AgentClaude, model.AgentAgy, r.Agent)
	}
	if !slices.Contains(sources, r.Source) {
		return bad("source must be one of %v, got %q", sources, r.Source)
	}
	if strings.TrimSpace(r.SourceRef) == "" {
		return bad("source_ref required")
	}
	if r.StartedAt.IsZero() || r.EndedAt.Before(r.StartedAt) {
		return bad("started_at is required and ended_at may not be before it")
	}
	counts := []int64{r.InputTokens, r.OutputTokens, r.ThinkingTokens, r.CacheReadTokens, r.CacheWriteTokens,
		int64(r.APICalls), int64(r.Subagents), r.PeakContextTokens, r.ContextWindow}
	seen := map[string]bool{}
	for _, u := range r.Usage {
		if strings.TrimSpace(u.Model) == "" {
			return bad("usage rows need a model")
		}
		if seen[u.Model] {
			return bad("duplicate usage row for model %q", u.Model)
		}
		seen[u.Model] = true
		counts = append(counts, u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens,
			int64(u.APICalls), u.PeakContextTokens)
	}
	for _, c := range counts {
		if c < 0 {
			return bad("counts may not be negative")
		}
	}
	return nil
}

// sumUsage sets a run's token totals to the sums of its usage rows, when it has any.
func sumUsage(r *model.TaskRun) {
	if len(r.Usage) == 0 {
		return
	}
	r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens = 0, 0, 0, 0
	for _, u := range r.Usage {
		r.InputTokens += u.InputTokens
		r.OutputTokens += u.OutputTokens
		r.CacheReadTokens += u.CacheReadTokens
		r.CacheWriteTokens += u.CacheWriteTokens
	}
}

// UpsertTaskRuns stores runs of a task by (task_id, source_ref), replacing their usage rows,
// then renumbers the task's attempts in started_at order and returns all its runs. A run with
// usage rows gets its token totals from them. ModelRequested and EffortRequested default to
// what the task recorded at claim. A "none" mark the task had is dropped. ErrNotFound for an
// unknown task, ErrInvalidRun for a run that fails validation (nothing is stored then).
func (s *Store) UpsertTaskRuns(taskID int64, runs []model.TaskRun) ([]model.TaskRun, error) {
	for _, r := range runs {
		if err := validateRun(r, model.RunSources); err != nil {
			return nil, err
		}
	}
	err := s.inTx(func(tx *Store) error {
		if _, err := tx.GetTask(taskID); err != nil {
			return err
		}
		_, reqModel, reqEffort, err := tx.taskLaunch(taskID)
		if err != nil {
			return err
		}
		now := tx.Now().UnixMilli()
		if _, err := tx.db.Exec(`DELETE FROM task_runs WHERE task_id=? AND source=?`, taskID, model.RunSourceNone); err != nil {
			return err
		}
		for _, r := range runs {
			sumUsage(&r)
			if r.ModelRequested == "" {
				r.ModelRequested = reqModel
			}
			if r.EffortRequested == "" {
				r.EffortRequested = reqEffort
			}
			if _, err := tx.db.Exec(`INSERT INTO task_runs(task_id, attempt, agent, source, source_ref,
				model_requested, effort_requested, model, effort, input_tokens, output_tokens, thinking_tokens,
				cache_read_tokens, cache_write_tokens, api_calls, subagents, peak_context_tokens, context_window,
				cost_usd, cost_source, api_duration_ms, started_at, ended_at, complete, collected_at)
				VALUES(?,0,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
				ON CONFLICT(task_id, source_ref) DO UPDATE SET agent=excluded.agent, source=excluded.source,
				model_requested=excluded.model_requested, effort_requested=excluded.effort_requested,
				model=excluded.model, effort=excluded.effort, input_tokens=excluded.input_tokens,
				output_tokens=excluded.output_tokens, thinking_tokens=excluded.thinking_tokens,
				cache_read_tokens=excluded.cache_read_tokens, cache_write_tokens=excluded.cache_write_tokens,
				api_calls=excluded.api_calls, subagents=excluded.subagents,
				peak_context_tokens=excluded.peak_context_tokens, context_window=excluded.context_window,
				cost_usd=excluded.cost_usd, cost_source=excluded.cost_source, api_duration_ms=excluded.api_duration_ms,
				started_at=excluded.started_at, ended_at=excluded.ended_at, complete=excluded.complete,
				collected_at=excluded.collected_at`,
				taskID, r.Agent, r.Source, r.SourceRef, r.ModelRequested, r.EffortRequested, r.Model, r.Effort,
				r.InputTokens, r.OutputTokens, r.ThinkingTokens, r.CacheReadTokens, r.CacheWriteTokens,
				r.APICalls, r.Subagents, r.PeakContextTokens, r.ContextWindow, r.CostUSD, r.CostSource,
				r.APIDurationMS, r.StartedAt.UnixMilli(), r.EndedAt.UnixMilli(), r.Complete, now); err != nil {
				return err
			}
			var runID int64
			if err := tx.db.QueryRow(`SELECT id FROM task_runs WHERE task_id=? AND source_ref=?`, taskID, r.SourceRef).Scan(&runID); err != nil {
				return err
			}
			if _, err := tx.db.Exec(`DELETE FROM task_run_usage WHERE run_id=?`, runID); err != nil {
				return err
			}
			for _, u := range r.Usage {
				if _, err := tx.db.Exec(`INSERT INTO task_run_usage(run_id, model, input_tokens, output_tokens,
					cache_read_tokens, cache_write_tokens, api_calls, peak_context_tokens, cost_usd)
					VALUES(?,?,?,?,?,?,?,?,?)`, runID, u.Model, u.InputTokens, u.OutputTokens, u.CacheReadTokens,
					u.CacheWriteTokens, u.APICalls, u.PeakContextTokens, u.CostUSD); err != nil {
					return err
				}
			}
		}
		return tx.renumberRuns(taskID)
	})
	if err != nil {
		return nil, err
	}
	return s.ListTaskRuns(taskID)
}

// renumberRuns sets attempt 1, 2… on a task's real runs in started_at order.
func (s *Store) renumberRuns(taskID int64) error {
	rows, err := s.db.Query(`SELECT id FROM task_runs WHERE task_id=? AND source!=? ORDER BY started_at, id`, taskID, model.RunSourceNone)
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
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close() // the database has one connection: free it before writing
	for i, id := range ids {
		if _, err := s.db.Exec(`UPDATE task_runs SET attempt=? WHERE id=?`, i+1, id); err != nil {
			return err
		}
	}
	return nil
}

// MarkRunsNone records that a task's agent files were gone, so it leaves the stats-pending list.
// It does nothing when the task already has a real run. ErrNotFound for an unknown task.
func (s *Store) MarkRunsNone(taskID int64) error {
	return s.inTx(func(tx *Store) error {
		if _, err := tx.GetTask(taskID); err != nil {
			return err
		}
		var real int
		if err := tx.db.QueryRow(`SELECT COUNT(*) FROM task_runs WHERE task_id=? AND source!=?`, taskID, model.RunSourceNone).Scan(&real); err != nil {
			return err
		}
		if real > 0 {
			return nil
		}
		now := tx.Now().UnixMilli()
		_, err := tx.db.Exec(`INSERT INTO task_runs(task_id, attempt, agent, source, source_ref, started_at, ended_at, complete, collected_at)
			VALUES(?,0,'',?,?,?,?,1,?)
			ON CONFLICT(task_id, source_ref) DO UPDATE SET collected_at=excluded.collected_at`,
			taskID, model.RunSourceNone, model.RunSourceNone, now, now, now)
		return err
	})
}

// ListTaskRuns returns a task's runs with their usage rows, oldest first; [] when it has none.
// ErrNotFound when the task does not exist.
func (s *Store) ListTaskRuns(taskID int64) ([]model.TaskRun, error) {
	if _, err := s.GetTask(taskID); err != nil {
		return nil, err
	}
	return s.loadRuns(`WHERE r.task_id=? AND r.source!='none'`, taskID)
}

// loadRuns reads task_runs (alias r) matching where, oldest first, with their usage rows.
// where must be a WHERE clause on r only. The result is never nil.
func (s *Store) loadRuns(where string, args ...any) ([]model.TaskRun, error) {
	rows, err := s.db.Query(`SELECT r.id, r.task_id, r.attempt, r.agent, r.source, r.source_ref, r.model_requested,
		r.effort_requested, r.model, r.effort, r.input_tokens, r.output_tokens, r.thinking_tokens,
		r.cache_read_tokens, r.cache_write_tokens, r.api_calls, r.subagents, r.peak_context_tokens,
		r.context_window, r.cost_usd, r.cost_source, r.api_duration_ms, r.started_at, r.ended_at,
		r.complete, r.collected_at FROM task_runs r `+where+` ORDER BY r.started_at, r.id`, args...)
	if err != nil {
		return nil, err
	}
	out := []model.TaskRun{}
	byID := map[int64]int{}
	for rows.Next() {
		var r model.TaskRun
		var cost sql.NullFloat64
		var apiMS sql.NullInt64
		var started, ended, collected int64
		if err := rows.Scan(&r.ID, &r.TaskID, &r.Attempt, &r.Agent, &r.Source, &r.SourceRef, &r.ModelRequested,
			&r.EffortRequested, &r.Model, &r.Effort, &r.InputTokens, &r.OutputTokens, &r.ThinkingTokens,
			&r.CacheReadTokens, &r.CacheWriteTokens, &r.APICalls, &r.Subagents, &r.PeakContextTokens,
			&r.ContextWindow, &cost, &r.CostSource, &apiMS, &started, &ended, &r.Complete, &collected); err != nil {
			rows.Close()
			return nil, err
		}
		if cost.Valid {
			r.CostUSD = &cost.Float64
		}
		if apiMS.Valid {
			r.APIDurationMS = &apiMS.Int64
		}
		r.StartedAt, r.EndedAt, r.CollectedAt = time.UnixMilli(started), time.UnixMilli(ended), time.UnixMilli(collected)
		r.Usage = []model.TaskRunUsage{}
		byID[r.ID] = len(out)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(out) == 0 {
		return out, nil
	}
	urows, err := s.db.Query(`SELECT u.run_id, u.model, u.input_tokens, u.output_tokens, u.cache_read_tokens,
		u.cache_write_tokens, u.api_calls, u.peak_context_tokens, u.cost_usd
		FROM task_run_usage u JOIN task_runs r ON r.id=u.run_id `+where+` ORDER BY u.run_id, u.model`, args...)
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
		i, ok := byID[runID]
		if !ok {
			continue // its run was stored after the query above
		}
		out[i].Usage = append(out[i].Usage, u)
	}
	if err := urows.Err(); err != nil {
		return nil, err
	}
	urows.Close() // the database has one connection: free it before the next query
	scale, err := s.loadWeeklyScale()
	if err != nil {
		return nil, err
	}
	for i := range out {
		run := &out[i]
		run.WeeklyPct = scale.pct(run.CostUSD, run.StartedAt)
		if run.CostUSD == nil {
			continue // one unpriced model leaves the whole session without a percentage
		}
		for j := range run.Usage {
			run.Usage[j].WeeklyPct = scale.pct(run.Usage[j].CostUSD, run.StartedAt)
		}
	}
	return out, nil
}

// PendingStatsTasks returns up to limit tasks that ran on machine and still need their usage
// collected, in id order: done, cancelled, or needs_review and idle for over an hour, with no
// complete run (a "none" mark counts as complete) and no run collected in the last hour.
func (s *Store) PendingStatsTasks(machine string, limit int) ([]model.Task, error) {
	hourAgo := s.Now().Add(-time.Hour).UnixMilli()
	ts, err := s.queryTasks(`WHERE t.runner_machine=? AND t.status IN ('done','cancelled','needs_review')
		AND (t.status!='needs_review' OR COALESCE((SELECT MAX(x.created_at) FROM task_transitions x WHERE x.task_id=t.id), 0) < ?)
		AND NOT EXISTS (SELECT 1 FROM task_runs r WHERE r.task_id=t.id AND (r.complete=1 OR r.collected_at > ?))
		ORDER BY t.id ASC LIMIT ?`, machine, hourAgo, hourAgo, limit)
	if err != nil {
		return nil, err
	}
	if ts == nil {
		ts = []model.Task{}
	}
	return ts, nil
}

// runStatsByTask returns model.RunStatsOf for each of the tasks that has a real run.
func (s *Store) runStatsByTask(ids []int64) (map[int64]model.RunStats, error) {
	out := map[int64]model.RunStats{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	runs, err := s.loadRuns(`WHERE r.source!='none' AND r.task_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	byTask := map[int64][]model.TaskRun{}
	for _, r := range runs {
		byTask[r.TaskID] = append(byTask[r.TaskID], r)
	}
	for id, rs := range byTask {
		out[id] = model.RunStatsOf(rs)
	}
	return out, nil
}
