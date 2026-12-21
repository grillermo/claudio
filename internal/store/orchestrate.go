package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"claudio/internal/model"
)

// placeTasksSummary is the summary of a job that CreateTask queues. Such a job exists only to
// place draft tasks, so ClaimOrchestrateJob drops it once no draft of its app waits for the
// orchestrator (a pass that ran meanwhile placed them, or they were approved or deleted).
const placeTasksSummary = "Place new tasks"

// hasWork is true for an orchestrate_jobs row j that still has something to do. It takes
// placeTasksSummary as its one argument.
const hasWork = `NOT (j.document_path='' AND j.summary=? AND NOT EXISTS (
	SELECT 1 FROM tasks t WHERE t.app=j.app AND t.status='draft' AND t.orchestrator_needed=1))`

const jobColumns = `j.id, j.app, j.document_path, j.summary, j.status, j.claimed_by, j.claimed_at,
	j.lease_until, j.error, j.finished_at, j.created_at`

// addOrchestrateColumns gives orchestrate_jobs its status and lease. It runs at every Open and
// changes nothing the second time.
func (s *Store) addOrchestrateColumns() error {
	cols, err := s.columns("orchestrate_jobs")
	if err != nil {
		return err
	}
	for _, c := range []struct{ name, def string }{
		{"status", "TEXT NOT NULL DEFAULT 'queued'"},
		{"claimed_by", "TEXT NOT NULL DEFAULT ''"},
		{"claimed_at", "INTEGER"},
		{"lease_until", "INTEGER"},
		{"error", "TEXT NOT NULL DEFAULT ''"},
		{"finished_at", "INTEGER"},
	} {
		if cols[c.name] {
			continue
		}
		if _, err := s.db.Exec(`ALTER TABLE orchestrate_jobs ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
			return fmt.Errorf("add orchestrate_jobs.%s: %w", c.name, err)
		}
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS orchestrate_jobs_status ON orchestrate_jobs(status, app)`); err != nil {
		return fmt.Errorf("index orchestrate_jobs.status: %w", err)
	}
	// A draft waiting for the orchestrator used to need no job: NextOrchestrateJob made one up.
	// Give each such app a real one, so drafts from before this change still get placed.
	_, err = s.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at)
		SELECT DISTINCT t.app, ?, 'queued', ? FROM tasks t
		WHERE t.status='draft' AND t.orchestrator_needed=1
		AND NOT EXISTS (SELECT 1 FROM orchestrate_jobs j WHERE j.app=t.app AND j.status IN ('queued','running'))`,
		placeTasksSummary, s.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("queue jobs for waiting drafts: %w", err)
	}
	return nil
}

// QueueOrchestrate queues an orchestrator pass for app. A request with a document or a
// summary (an approved spec, a plan) gets a job of its own. An empty one joins the app's
// queued job when there is one, since every pass sees the app's whole graph.
func (s *Store) QueueOrchestrate(app string, req model.OrchestrateRequest) (model.OrchestrateJob, error) {
	app = strings.TrimSpace(app)
	if app == "" {
		return model.OrchestrateJob{}, fmt.Errorf("%w: app required", ErrInvalidTask)
	}
	req.DocumentPath = strings.TrimSpace(req.DocumentPath)
	req.Summary = strings.TrimSpace(req.Summary)
	if req.DocumentPath == "" && req.Summary == "" {
		jobs, err := s.queryJobs(`WHERE j.app=? AND j.status='queued' ORDER BY j.id ASC LIMIT 1`, app)
		if err != nil {
			return model.OrchestrateJob{}, err
		}
		if len(jobs) > 0 {
			return jobs[0], nil
		}
	}
	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, document_path, summary, status, created_at) VALUES(?,?,?,'queued',?)`,
		app, req.DocumentPath, req.Summary, s.Now().UnixMilli())
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetOrchestrateJob(id)
}

// queueForApp makes sure app has a queued job, so that a task just added gets placed. The
// task joins any queued job of its app; a new job is added only when there is none. A job
// that is already running does not count: its pass read the graph before the task existed.
func (s *Store) queueForApp(app string) error {
	_, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at)
		SELECT ?, ?, 'queued', ? WHERE NOT EXISTS (SELECT 1 FROM orchestrate_jobs WHERE app=? AND status='queued')`,
		app, placeTasksSummary, s.Now().UnixMilli(), app)
	return err
}

// NextOrchestrateJob returns the queued job that ClaimOrchestrateJob would hand out next, or
// nil. It changes nothing.
func (s *Store) NextOrchestrateJob() (*model.OrchestrateJob, error) {
	jobs, err := s.queryJobs(`WHERE j.status='queued' AND `+hasWork+` ORDER BY j.id ASC LIMIT 1`, placeTasksSummary)
	if err != nil || len(jobs) == 0 {
		return nil, err
	}
	return &jobs[0], nil
}

// FinishOrchestrateJob ends a job: done when errText is empty, failed with errText otherwise.
// A job that already ended is returned unchanged.
func (s *Store) FinishOrchestrateJob(id int64, errText string) (model.OrchestrateJob, error) {
	status := model.OrchestrateDone
	if errText != "" {
		status = model.OrchestrateFailed
	}
	if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET status=?, error=?, finished_at=?, lease_until=NULL
		WHERE id=? AND status IN ('queued','running')`, status, errText, s.Now().UnixMilli(), id); err != nil {
		return model.OrchestrateJob{}, err
	}
	return s.GetOrchestrateJob(id)
}

// GetOrchestrateJob returns one job, or ErrNotFound.
func (s *Store) GetOrchestrateJob(id int64) (model.OrchestrateJob, error) {
	jobs, err := s.queryJobs(`WHERE j.id=?`, id)
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	if len(jobs) == 0 {
		return model.OrchestrateJob{}, ErrNotFound
	}
	return jobs[0], nil
}

// ListOrchestrateJobs returns the queue oldest first: every job that is queued, running or
// failed, and the ones done in the last 24 hours.
func (s *Store) ListOrchestrateJobs() ([]model.OrchestrateJob, error) {
	now := s.Now()
	jobs, err := s.queryJobs(`WHERE j.status != 'done' OR j.finished_at >= ? ORDER BY j.id ASC`,
		now.Add(-24*time.Hour).UnixMilli())
	if jobs == nil && err == nil {
		jobs = []model.OrchestrateJob{}
	}
	return jobs, err
}

func (s *Store) queryJobs(where string, args ...any) ([]model.OrchestrateJob, error) {
	rows, err := s.db.Query(`SELECT `+jobColumns+` FROM orchestrate_jobs j `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.OrchestrateJob
	for rows.Next() {
		var j model.OrchestrateJob
		var claimed, lease, finished sql.NullInt64
		var created int64
		if err := rows.Scan(&j.ID, &j.App, &j.DocumentPath, &j.Summary, &j.Status, &j.ClaimedBy, &claimed,
			&lease, &j.Error, &finished, &created); err != nil {
			return nil, err
		}
		j.ClaimedAt, j.LeaseUntil, j.FinishedAt = millis(claimed), millis(lease), millis(finished)
		j.CreatedAt = time.UnixMilli(created)
		out = append(out, j)
	}
	return out, rows.Err()
}

func millis(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64)
	return &t
}
