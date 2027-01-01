package store

import (
	"database/sql"
	"fmt"
	"time"

	"claudio/internal/model"
)

// orchestratorRunSchema holds the usage of orchestrator passes: the columns of task_runs and
// task_run_usage, with the pass's job, its app and its loop run in place of the task. job_id has no
// foreign key, because claimJob deletes jobs that have nothing left to do and their usage stays.
const orchestratorRunSchema = `
CREATE TABLE IF NOT EXISTS orchestrator_runs (
	id                  INTEGER PRIMARY KEY,
	job_id              INTEGER NOT NULL,
	app                 TEXT NOT NULL,
	loop_run_id         INTEGER,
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
	UNIQUE(job_id, source_ref)
);
CREATE INDEX IF NOT EXISTS orchestrator_runs_started ON orchestrator_runs(started_at);
CREATE INDEX IF NOT EXISTS orchestrator_runs_loop_run ON orchestrator_runs(loop_run_id) WHERE loop_run_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS orchestrator_run_usage (
	run_id              INTEGER NOT NULL REFERENCES orchestrator_runs(id) ON DELETE CASCADE,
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

// passLoopRun returns the loop run a job's pass belongs to, 0 for none. A pass that only places
// drafts belongs to that of its draft. Any other belongs to that of its document, request or
// feedback and, when that has none, to that of the draft it also places.
func (s *Store) passLoopRun(job model.OrchestrateJob) (int64, error) {
	if job.LoopRunID != nil && (job.PlaceTaskID == 0 || !job.OnlyPlaces()) {
		return *job.LoopRunID, nil
	}
	return s.taskLoopRun(job.PlaceTaskID)
}

// UpsertOrchestratorRuns stores the agent sessions of a job's pass by (job, source_ref), replacing
// their usage rows, and returns all the job's sessions. A session with usage rows gets its token
// totals from them. The job may have ended already. A session keeps the loop run it was first stored
// with, since a job that runs again may place another draft. ErrNotFound for an unknown job,
// ErrInvalidRun for a session that fails validation (nothing is stored then).
func (s *Store) UpsertOrchestratorRuns(jobID int64, runs []model.TaskRun) ([]model.OrchestratorRun, error) {
	for _, r := range runs {
		if err := validateRun(r, model.PassSources); err != nil {
			return nil, err
		}
	}
	err := s.inTx(func(tx *Store) error {
		job, err := tx.GetOrchestrateJob(jobID)
		if err != nil {
			return err
		}
		loopRun, err := tx.passLoopRun(job)
		if err != nil {
			return err
		}
		now := tx.Now().UnixMilli()
		for _, r := range runs {
			sumUsage(&r)
			var runID int64
			if err := tx.db.QueryRow(`INSERT INTO orchestrator_runs(job_id, app, loop_run_id, attempt, agent, source, source_ref,
				model_requested, effort_requested, model, effort, input_tokens, output_tokens, thinking_tokens,
				cache_read_tokens, cache_write_tokens, api_calls, subagents, peak_context_tokens, context_window,
				cost_usd, cost_source, api_duration_ms, started_at, ended_at, complete, collected_at)
				VALUES(?,?,?,0,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
				ON CONFLICT(job_id, source_ref) DO UPDATE SET agent=excluded.agent, source=excluded.source,
				model_requested=excluded.model_requested, effort_requested=excluded.effort_requested,
				model=excluded.model, effort=excluded.effort, input_tokens=excluded.input_tokens,
				output_tokens=excluded.output_tokens, thinking_tokens=excluded.thinking_tokens,
				cache_read_tokens=excluded.cache_read_tokens, cache_write_tokens=excluded.cache_write_tokens,
				api_calls=excluded.api_calls, subagents=excluded.subagents,
				peak_context_tokens=excluded.peak_context_tokens, context_window=excluded.context_window,
				cost_usd=excluded.cost_usd, cost_source=excluded.cost_source, api_duration_ms=excluded.api_duration_ms,
				started_at=excluded.started_at, ended_at=excluded.ended_at, complete=excluded.complete,
				collected_at=excluded.collected_at
				RETURNING id`,
				job.ID, job.App, nullID(loopRun), r.Agent, r.Source, r.SourceRef, r.ModelRequested, r.EffortRequested, r.Model, r.Effort,
				r.InputTokens, r.OutputTokens, r.ThinkingTokens, r.CacheReadTokens, r.CacheWriteTokens,
				r.APICalls, r.Subagents, r.PeakContextTokens, r.ContextWindow, r.CostUSD, r.CostSource,
				r.APIDurationMS, r.StartedAt.UnixMilli(), r.EndedAt.UnixMilli(), r.Complete, now).Scan(&runID); err != nil {
				return fmt.Errorf("store orchestrator run: %w", err)
			}
			if _, err := tx.db.Exec(`DELETE FROM orchestrator_run_usage WHERE run_id=?`, runID); err != nil {
				return err
			}
			for _, u := range r.Usage {
				if _, err := tx.db.Exec(`INSERT INTO orchestrator_run_usage(run_id, model, input_tokens, output_tokens,
					cache_read_tokens, cache_write_tokens, api_calls, peak_context_tokens, cost_usd)
					VALUES(?,?,?,?,?,?,?,?,?)`, runID, u.Model, u.InputTokens, u.OutputTokens, u.CacheReadTokens,
					u.CacheWriteTokens, u.APICalls, u.PeakContextTokens, u.CostUSD); err != nil {
					return err
				}
			}
		}
		// Sessions are numbered in the order they started.
		_, err = tx.db.Exec(`UPDATE orchestrator_runs SET attempt=(SELECT COUNT(*) FROM orchestrator_runs o
			WHERE o.job_id=orchestrator_runs.job_id AND (o.started_at, o.id) <= (orchestrator_runs.started_at, orchestrator_runs.id))
			WHERE job_id=?`, job.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.ListOrchestratorRuns(jobID)
}

// ListOrchestratorRuns returns the sessions of a job with their usage rows, oldest first; [] when it
// has none or the job is gone.
func (s *Store) ListOrchestratorRuns(jobID int64) ([]model.OrchestratorRun, error) {
	rows, err := s.db.Query(`SELECT id, job_id, app, loop_run_id, attempt, agent, source, source_ref, model_requested,
		effort_requested, model, effort, input_tokens, output_tokens, thinking_tokens, cache_read_tokens,
		cache_write_tokens, api_calls, subagents, peak_context_tokens, context_window, cost_usd, cost_source,
		api_duration_ms, started_at, ended_at, complete, collected_at
		FROM orchestrator_runs WHERE job_id=? ORDER BY attempt`, jobID)
	if err != nil {
		return nil, err
	}
	out := []model.OrchestratorRun{}
	byID := map[int64]int{}
	for rows.Next() {
		var r model.OrchestratorRun
		var loopRun, apiMS sql.NullInt64
		var cost sql.NullFloat64
		var started, ended, collected int64
		if err := rows.Scan(&r.ID, &r.JobID, &r.App, &loopRun, &r.Attempt, &r.Agent, &r.Source, &r.SourceRef, &r.ModelRequested,
			&r.EffortRequested, &r.Model, &r.Effort, &r.InputTokens, &r.OutputTokens, &r.ThinkingTokens, &r.CacheReadTokens,
			&r.CacheWriteTokens, &r.APICalls, &r.Subagents, &r.PeakContextTokens, &r.ContextWindow, &cost, &r.CostSource,
			&apiMS, &started, &ended, &r.Complete, &collected); err != nil {
			rows.Close()
			return nil, err
		}
		r.LoopRunID, r.APIDurationMS = nullPtr(loopRun), nullPtr(apiMS)
		if cost.Valid {
			r.CostUSD = &cost.Float64
		}
		r.StartedAt, r.EndedAt, r.CollectedAt = time.UnixMilli(started), time.UnixMilli(ended), time.UnixMilli(collected)
		r.Usage = []model.TaskRunUsage{}
		byID[r.ID] = len(out)
		out = append(out, r)
	}
	rows.Close() // the database has one connection: free it before the next query
	if err := rows.Err(); err != nil {
		return nil, err
	}
	urows, err := s.db.Query(`SELECT u.run_id, u.model, u.input_tokens, u.output_tokens, u.cache_read_tokens,
		u.cache_write_tokens, u.api_calls, u.peak_context_tokens, u.cost_usd
		FROM orchestrator_run_usage u JOIN orchestrator_runs r ON r.id=u.run_id
		WHERE r.job_id=? ORDER BY u.run_id, u.model`, jobID)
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
		i := byID[runID]
		out[i].Usage = append(out[i].Usage, u)
	}
	return out, urows.Err()
}
