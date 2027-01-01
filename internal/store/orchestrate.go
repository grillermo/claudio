package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"
)

// ErrJobNotFailed is returned by RetryOrchestrateJob for a job that has not failed.
var ErrJobNotFailed = errors.New("orchestrate job has not failed")

// placeTasksSummary is the summary of a job that CreateTask queues. Such a job exists only to
// place draft tasks, so ClaimOrchestrateJob drops it once no draft of its app waits for the
// orchestrator (a pass that ran meanwhile placed them, or they were approved or deleted).
const placeTasksSummary = model.PlaceTasksSummary

// hasWork is true for an orchestrate_jobs row j that still has something to do. It takes
// placeTasksSummary as its one argument.
const hasWork = `NOT (j.document_path='' AND j.project_id IS NULL AND j.summary=? AND NOT EXISTS (
	SELECT 1 FROM tasks t WHERE t.app=j.app AND t.status='draft' AND t.orchestrator_needed=1))`

// hasEdits is true for an orchestrate_jobs row j whose review the user edited.
const hasEdits = `EXISTS(SELECT 1 FROM review_annotations ra WHERE ra.review_id=j.review_id AND ra.kind='` + model.AnnotationKindEdit + `')`

const jobColumns = `j.id, j.app, j.document_path, j.summary, j.status, j.claimed_by, j.claimed_at,
	j.lease_until, j.error, j.finished_at, j.skipped_edges, j.review_id, j.document_kind, j.created_at,
	COALESCE(j.place_task_id, 0),
	COALESCE((SELECT pr.info_task_id FROM project_revisions pr WHERE pr.job_id=j.id), 0),
	COALESCE(j.project_id, 0),
	COALESCE((SELECT pr.review_id FROM project_revisions pr WHERE pr.job_id=j.id), 0), ` + hasEdits + `, j.loop_run_id`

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
		{"skipped_edges", "TEXT NOT NULL DEFAULT ''"}, // JSON []model.SkippedEdge
		{"review_id", "INTEGER"},                      // the approved review that queued it
		{"document_kind", "TEXT NOT NULL DEFAULT ''"}, // model.DocumentKind*
		{"turn", "INTEGER"},                           // place in the queue; NULL is the id (jobTurn)
		{"place_task_id", "INTEGER"},                  // model.OrchestrateJob.PlaceTaskID, set by claimJob
		{"project_id", "INTEGER"},                     // model.OrchestrateJob.ProjectID: feedback on a whole project
		{"loop_run_id", "INTEGER"},                    // model.OrchestrateJob.LoopRunID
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
	// One job per approved review, however often the approval is replayed.
	if _, err := s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS orchestrate_jobs_review ON orchestrate_jobs(review_id) WHERE review_id IS NOT NULL`); err != nil {
		return fmt.Errorf("index orchestrate_jobs.review_id: %w", err)
	}
	// A draft waiting for the orchestrator used to need no job: NextOrchestrateJob made one up.
	// Give each such app a real one, so drafts from before this change still get placed.
	_, err = s.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at)
		SELECT DISTINCT t.app, ?, 'queued', ? FROM tasks t
		WHERE t.status='draft' AND t.orchestrator_needed=1
		AND NOT EXISTS (SELECT 1 FROM orchestrate_jobs j WHERE j.app=t.app
			AND (j.status='running' OR (j.status='queued' AND `+onlyPlaces+`)))`,
		placeTasksSummary, s.Now().UnixMilli(), placeTasksSummary)
	if err != nil {
		return fmt.Errorf("queue jobs for waiting drafts: %w", err)
	}
	return nil
}

// QueueOrchestrate queues an orchestrator pass for app. A request with a document or a
// summary (an approved spec, a plan) gets a job of its own, unless a queued one says exactly the
// same. An empty one joins the app's
// queued job when there is one, since every pass sees the app's whole graph, unless that job has
// edits (an older runner is never handed it) or only writes them. A document the
// server already handed on returns that job instead of a second one: a queued or running job
// for the same app and path, or the job its review's approval queued (unless it failed),
// so a session that calls orchestrate_app after approving does not get the plans twice. A done
// job of a DocumentKindOther document does not count: its pass may have created nothing, and
// asking for the document by name then asks for more. Nor does any DocumentKindEdits job, which
// creates nothing. A job with edits for the path that is not done is returned instead, queued again
// if it failed (unfinishedEditsJob): a new job could plan from the file without them.
func (s *Store) QueueOrchestrate(app string, req model.OrchestrateRequest) (model.OrchestrateJob, error) {
	app = strings.TrimSpace(app)
	if app == "" {
		return model.OrchestrateJob{}, fmt.Errorf("%w: app required", ErrInvalidTask)
	}
	req.DocumentPath = strings.TrimSpace(req.DocumentPath)
	req.Summary = strings.TrimSpace(req.Summary)
	// One transaction, so that of two identical requests arriving together the second finds the
	// first one's job.
	var job model.OrchestrateJob
	err := s.inTx(func(tx *Store) error {
		var err error
		job, err = tx.findOrAddJob(app, req)
		return err
	})
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	return job, nil
}

// findOrAddJob is QueueOrchestrate's lookups and insert. It must run inside inTx.
func (s *Store) findOrAddJob(app string, req model.OrchestrateRequest) (model.OrchestrateJob, error) {
	if req.DocumentPath != "" {
		edits, err := s.unfinishedEditsJob(app, req.DocumentPath)
		switch {
		case err != nil:
			return model.OrchestrateJob{}, err
		case edits != nil && edits.Status == model.OrchestrateFailed:
			return s.RetryOrchestrateJob(edits.ID)
		case edits != nil:
			return *edits, nil
		}
		jobs, err := s.queryJobs(`WHERE j.app=? AND j.document_path=? AND j.document_kind != ? AND (j.status IN ('queued','running')
			OR (j.review_id IS NOT NULL AND j.status != 'failed' AND j.document_kind != ?)) ORDER BY j.id ASC LIMIT 1`,
			app, req.DocumentPath, model.DocumentKindEdits, model.DocumentKindOther)
		if err != nil {
			return model.OrchestrateJob{}, err
		}
		if len(jobs) > 0 {
			return jobs[0], nil
		}
	}
	if req.DocumentPath == "" {
		// A summary joins only a queued job with the same words: a double tap, or a retry.
		jobs, err := s.queryJobs(`WHERE j.app=? AND j.status='queued' AND j.project_id IS NULL AND (?='' OR (j.summary=? AND j.document_path=''))
			AND j.document_kind != ? AND NOT `+hasEdits+` ORDER BY j.id ASC LIMIT 1`,
			app, req.Summary, req.Summary, model.DocumentKindEdits)
		if err != nil {
			return model.OrchestrateJob{}, err
		}
		if len(jobs) > 0 {
			return jobs[0], nil
		}
	}
	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, document_path, summary, status, created_at, loop_run_id)
		VALUES(?,?,?,'queued',?,`+loopRunOfTask+`)`,
		app, req.DocumentPath, req.Summary, s.Now().UnixMilli(), req.SourceTaskID)
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetOrchestrateJob(id)
}

// unfinishedEditsJob returns the job of the latest approval of docPath when the user's edits are
// still to be written by it, or nil. docPath may name the file as the job does or from the repo
// root, as the approval note does.
func (s *Store) unfinishedEditsJob(app, docPath string) (*model.OrchestrateJob, error) {
	jobs, err := s.queryJobs(`WHERE j.app=? AND j.review_id IS NOT NULL ORDER BY j.id DESC`, app)
	if err != nil {
		return nil, err
	}
	want := outsideWorktree(path.Clean(docPath))
	for _, j := range jobs {
		unfinished := j.HasEdits && j.Status != model.OrchestrateDone
		match := j.DocumentPath == docPath || j.DocumentPath == want
		if !match && unfinished {
			r, err := s.GetReview(*j.ReviewID)
			if err != nil {
				return nil, err
			}
			match = reviewfile.DocumentPath(r) == want
		}
		if match {
			if unfinished {
				return &j, nil
			}
			return nil, nil
		}
	}
	return nil, nil
}

// QueueProjectFeedback queues an orchestrator pass carrying the user's feedback on a whole
// project. With ClientKey, a repeat with the same project and text returns the job the first
// request queued and created=false; reusing the key for another project or text returns
// ErrKeyReused and that job.
func (s *Store) QueueProjectFeedback(projectID int64, req model.ProjectFeedbackRequest) (job model.OrchestrateJob, created bool, err error) {
	req.Text = strings.TrimSpace(req.Text)
	req.ClientKey = strings.TrimSpace(req.ClientKey)
	if req.Text == "" {
		return model.OrchestrateJob{}, false, fmt.Errorf("%w: feedback text required", ErrInvalidProject)
	}
	key, hash := "", ""
	if req.ClientKey != "" {
		key = "project_feedback:" + req.ClientKey
		hash = requestHash(struct {
			ProjectID int64
			Text      string
		}{projectID, req.Text})
	}
	err = s.inTx(func(tx *Store) error {
		if key != "" {
			id, err := tx.createdBy(key, hash)
			if id != 0 {
				var gerr error
				if job, gerr = tx.GetOrchestrateJob(id); errors.Is(gerr, ErrNotFound) {
					return ErrCreatedThenDeleted
				} else if gerr != nil {
					return gerr
				}
				return err
			}
			if err != nil {
				return err
			}
		}
		proj, err := tx.GetProject(projectID)
		if err != nil {
			return err
		}
		res, err := tx.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at, project_id, loop_run_id)
			VALUES(?,?,'queued',?,?,`+loopRunOfProject+`)`,
			proj.App, req.Text, tx.Now().UnixMilli(), proj.ID, proj.ID)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if job, err = tx.GetOrchestrateJob(id); err != nil {
			return err
		}
		created = true
		if key != "" {
			return tx.rememberKey(key, hash, job.ID)
		}
		return nil
	})
	return job, created && err == nil, err
}

// queueForApp makes sure app has a queued job that only places tasks, so that a task just added gets
// placed. A new job is added only when there is none. A job that is already running does not
// count: its pass read the graph before the task existed. Nor does one with a document or a
// summary of its own: it keeps its turn, which would hold back a draft the user moved to the top.
// When that pass places the last draft, claimJob drops the job queued here.
func (s *Store) queueForApp(app string) error {
	_, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at)
		SELECT ?, ?, 'queued', ? WHERE NOT EXISTS (SELECT 1 FROM orchestrate_jobs j WHERE j.app=? AND j.status='queued' AND `+onlyPlaces+`)`,
		app, placeTasksSummary, s.Now().UnixMilli(), app, placeTasksSummary)
	return err
}

// queueSpecReview queues the orchestrator pass that turns an approved spec review into plans:
// one job per review (the unique index on review_id makes a replay a no-op), for the review's
// app with document_path set to the repo-relative spec path. The approval note, if any, is
// guidance for the plans and travels in the job's summary.
func (s *Store) queueSpecReview(r model.Review, docPath, note string) error {
	summary := fmt.Sprintf("Spec review #%d (%s) approved: turn the spec into plans", r.ID, r.Title)
	if note = strings.TrimSpace(note); note != "" {
		summary += ". The user's approval note, guidance for the plans:\n" + note
	}
	return s.queueReviewJob(r, model.DocumentKindSpec, docPath, summary)
}

// queueDocumentReview queues the orchestrator pass that decides what follows from an approved
// document that is neither a spec nor a plan, once per review. The pass reads the approved text
// from the review, so the document needs no file: docPath may be empty, or name a file that only
// exists on another branch.
func (s *Store) queueDocumentReview(r model.Review, note string) error {
	docPath := strings.TrimSpace(r.Path)
	if docPath != "" {
		docPath = outsideWorktree(path.Clean(docPath))
	}
	summary := fmt.Sprintf("Document review #%d (%s) approved: decide what comes next", r.ID, r.Title)
	if r.TaskID != nil {
		summary += fmt.Sprintf(". It was published by task #%d", *r.TaskID)
	}
	if note = strings.TrimSpace(note); note != "" {
		summary += ". The user's approval note, guidance for what comes next:\n" + note
	}
	return s.queueReviewJob(r, model.DocumentKindOther, docPath, summary)
}

// queueReviewJob queues the job of an approved review; a second one for the same review is a no-op.
func (s *Store) queueReviewJob(r model.Review, kind, docPath, summary string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO orchestrate_jobs(app, document_kind, document_path, summary, status, created_at, review_id, loop_run_id)
		VALUES(?,?,?,?,'queued',?,?,`+loopRunOfTask+`)`,
		r.App, kind, docPath, summary, s.Now().UnixMilli(), r.ID, r.TaskID)
	return err
}

// OrchestrateJobForReview returns the job an approved review queued, or ErrNotFound.
func (s *Store) OrchestrateJobForReview(reviewID int64) (model.OrchestrateJob, error) {
	jobs, err := s.queryJobs(`WHERE j.review_id=?`, reviewID)
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	if len(jobs) == 0 {
		return model.OrchestrateJob{}, ErrNotFound
	}
	return jobs[0], nil
}

// NextOrchestrateJob returns the queued job that ClaimOrchestrateJob would hand out next, or
// nil. It changes nothing.
func (s *Store) NextOrchestrateJob() (*model.OrchestrateJob, error) {
	queue, err := queueOrder(s.db, supportsAll)
	if err != nil {
		return nil, err
	}
	for _, q := range queue {
		if q.hasWork {
			job, err := s.GetOrchestrateJob(q.id)
			return &job, err
		}
	}
	return nil, nil
}

// ClaimOrchestrateJob hands the first queued job (queueOrder) to runner, with a lease of the given
// length, and records the draft its pass places.
// It returns nil when a job is already running with a live lease (one pass at a time, across
// every app) or when nothing is queued. A running job whose lease has run out goes back to
// queued first, so a runner that died mid-pass does not block the queue.
func (s *Store) ClaimOrchestrateJob(runner string, lease time.Duration) (*model.OrchestrateJob, error) {
	return s.claimJob(runner, lease, supportsAll)
}

// JobSupport is what the polling runner knows how to do. A job that needs something else stays
// queued for a newer runner.
type JobSupport struct {
	Documents       bool // DocumentKindOther jobs
	ProjectFeedback bool // jobs with ProjectID
	ReviewEdits     bool // jobs with HasEdits: an older runner would go on with the text before the edits
}

var supportsAll = JobSupport{Documents: true, ProjectFeedback: true, ReviewEdits: true}

// ClaimOrchestrateJobFor is ClaimOrchestrateJob filtered by what the polling runner supports.
func (s *Store) ClaimOrchestrateJobFor(runner string, lease time.Duration, supports JobSupport) (*model.OrchestrateJob, error) {
	return s.claimJob(runner, lease, supports)
}

// ClaimSpecOrPlanJob is ClaimOrchestrateJob for a runner from before DocumentKindOther, which
// would implement such a document as if it were a plan. Those jobs stay queued.
func (s *Store) ClaimSpecOrPlanJob(runner string, lease time.Duration) (*model.OrchestrateJob, error) {
	return s.claimJob(runner, lease, JobSupport{})
}

func (s *Store) claimJob(runner string, lease time.Duration, supports JobSupport) (*model.OrchestrateJob, error) {
	now := s.Now().UnixMilli()
	tx, err := s.begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := expireLeases(tx, now); err != nil {
		return nil, err
	}
	var busy bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM orchestrate_jobs WHERE status='running')`).Scan(&busy); err != nil {
		return nil, err
	}
	if busy {
		return nil, nil
	}
	if _, err := tx.Exec(`DELETE FROM orchestrate_jobs WHERE id IN (
		SELECT j.id FROM orchestrate_jobs j WHERE j.status='queued' AND NOT `+hasWork+`)`, placeTasksSummary); err != nil {
		return nil, err
	}
	queue, err := queueOrder(tx, supports)
	if err != nil {
		return nil, err
	}
	if len(queue) == 0 {
		return nil, tx.Commit() // keep the deletes
	}
	id := queue[0].id
	if err := takeTurn(tx, queue); err != nil {
		return nil, err
	}
	// The pass that carries feedback on a revision or a whole project leaves every draft alone, and
	// so does the one that only writes edits.
	if _, err := tx.Exec(`UPDATE orchestrate_jobs SET status='running', claimed_by=?, claimed_at=?, lease_until=?,
		place_task_id=CASE WHEN orchestrate_jobs.project_id IS NOT NULL OR orchestrate_jobs.document_kind=?
			OR EXISTS(SELECT 1 FROM project_revisions pr WHERE pr.job_id=orchestrate_jobs.id) THEN NULL
			ELSE (SELECT t.id FROM tasks t WHERE t.app=orchestrate_jobs.app AND `+awaitsPlacement+`
				ORDER BY `+placementOrder+` LIMIT 1) END
		WHERE id=?`, runner, now, now+lease.Milliseconds(), model.DocumentKindEdits, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	job, err := s.GetOrchestrateJob(id)
	return &job, err
}

// requeueJob puts a running job back in the queue, to be run again from the start.
func (s *Store) requeueJob(id int64) error {
	_, err := s.db.Exec(`UPDATE orchestrate_jobs SET status='queued', claimed_by='', claimed_at=NULL, lease_until=NULL
		WHERE id=? AND status='running'`, id)
	return err
}

// RequeueRunnerJobs puts the jobs runner has claimed back in the queue and returns them. It is
// for a runner that has just started: a pass it claimed earlier died with its old process, and
// would otherwise hold the one orchestrator slot until its lease runs out.
func (s *Store) RequeueRunnerJobs(runner string) ([]model.OrchestrateJob, error) {
	var out []model.OrchestrateJob
	err := s.inTx(func(tx *Store) error {
		jobs, err := tx.queryJobs(`WHERE j.status='running' AND j.claimed_by=? ORDER BY j.id ASC`, runner)
		if err != nil {
			return err
		}
		for _, j := range jobs {
			if err := tx.requeueJob(j.ID); err != nil {
				return err
			}
			if j, err = tx.GetOrchestrateJob(j.ID); err != nil {
				return err
			}
			out = append(out, j)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// expireLeases puts every running job whose lease has run out back in the queue.
func expireLeases(ex interface {
	Exec(string, ...any) (sql.Result, error)
}, now int64) error {
	_, err := ex.Exec(`UPDATE orchestrate_jobs SET status='queued', claimed_by='', claimed_at=NULL, lease_until=NULL
		WHERE status='running' AND lease_until <= ?`, now)
	return err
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

// RetryOrchestrateJob puts a failed job back in the queue. The failure had marked its app's
// drafts as done with the orchestrator, with the error; they wait for it again. So does one
// that is on hold: its release then queues a pass. A DocumentKindEdits job settled no drafts,
// so retrying it leaves them as they are. A job that lost its edits (editsLostError) is not
// retried, and ErrJobNotFailed returns it: it would go on with the text before them.
func (s *Store) RetryOrchestrateJob(id int64) (model.OrchestrateJob, error) {
	var out model.OrchestrateJob
	err := s.inTx(func(tx *Store) error {
		var err error
		out, err = tx.retryJob(id)
		return err
	})
	if err != nil && !errors.Is(err, ErrJobNotFailed) {
		return model.OrchestrateJob{}, err
	}
	return out, err
}

// retryJob is RetryOrchestrateJob inside inTx.
func (s *Store) retryJob(id int64) (model.OrchestrateJob, error) {
	job, err := s.GetOrchestrateJob(id)
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	var lost string // matches no failed job when no review queued this one
	if job.ReviewID != nil {
		lost = editsLostError(*job.ReviewID)
	}
	res, err := s.db.Exec(`UPDATE orchestrate_jobs SET status='queued', claimed_by='', claimed_at=NULL, lease_until=NULL,
		error='', finished_at=NULL WHERE id=? AND status='failed' AND error != ?`, id, lost)
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return model.OrchestrateJob{}, err
	} else if n == 0 {
		current, gerr := s.GetOrchestrateJob(id)
		if gerr != nil {
			return model.OrchestrateJob{}, gerr
		}
		return current, ErrJobNotFailed
	}
	if job.DocumentKind != model.DocumentKindEdits {
		if _, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=1, orchestrator_error=''
			WHERE app=? AND (status='draft' OR (status='on_hold' AND prev_status='draft')) AND orchestrator_error != ''`, job.App); err != nil {
			return model.OrchestrateJob{}, err
		}
	}
	// The drafts that wait again need a job that only places tasks; the retried one may not be.
	var waits bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE app=? AND status='draft' AND orchestrator_needed=1)`, job.App).Scan(&waits); err != nil {
		return model.OrchestrateJob{}, err
	}
	if waits && job.DocumentKind != model.DocumentKindEdits {
		if err := s.queueForApp(job.App); err != nil {
			return model.OrchestrateJob{}, err
		}
	}
	return s.GetOrchestrateJob(id)
}

// recordSkippedEdges keeps on the job the edges its pass suggested and the server left out.
func (s *Store) recordSkippedEdges(id int64, skipped []model.SkippedEdge) error {
	if id == 0 || len(skipped) == 0 {
		return nil
	}
	b, err := json.Marshal(skipped)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE orchestrate_jobs SET skipped_edges=? WHERE id=?`, string(b), id)
	return err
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

// ListOrchestrateJobs returns the queue: the jobs that are running or failed and the ones done in
// the last 24 hours, oldest first, then the queued ones in the order they are claimed. Expired
// leases are put back in the queue first, so the list shows what a runner would see.
func (s *Store) ListOrchestrateJobs() ([]model.OrchestrateJob, error) {
	now := s.Now()
	if err := expireLeases(s.db, now.UnixMilli()); err != nil {
		return nil, err
	}
	jobs, err := s.queryJobs(`WHERE j.status != 'done' OR j.finished_at >= ? ORDER BY j.id ASC`,
		now.Add(-24*time.Hour).UnixMilli())
	if err != nil {
		return nil, err
	}
	queue, err := queueOrder(s.db, supportsAll)
	if err != nil {
		return nil, err
	}
	place := make(map[int64]int, len(queue))
	for i, q := range queue {
		place[q.id] = i + 1
	}
	slices.SortStableFunc(jobs, func(a, b model.OrchestrateJob) int { return place[a.ID] - place[b.ID] })
	if jobs == nil {
		jobs = []model.OrchestrateJob{}
	}
	return jobs, nil
}

// AgentLoad counts what runs against max: tasks in running (a task waiting for an answer is
// running too), the forced ones apart since they take no slot, and whether an orchestrate job is
// claimed with a live lease.
func (s *Store) AgentLoad(max int) (model.AgentLoad, error) {
	load := model.AgentLoad{Max: max}
	err := s.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM tasks WHERE status='running' AND NOT forced),
		(SELECT COUNT(*) FROM tasks WHERE status='running' AND forced),
		EXISTS(SELECT 1 FROM orchestrate_jobs WHERE status='running' AND lease_until > ?)`,
		s.Now().UnixMilli()).Scan(&load.Running, &load.Forced, &load.Orchestrating)
	return load, err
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
		var claimed, lease, finished, review, loopRun sql.NullInt64
		var skipped string
		var created int64
		if err := rows.Scan(&j.ID, &j.App, &j.DocumentPath, &j.Summary, &j.Status, &j.ClaimedBy, &claimed,
			&lease, &j.Error, &finished, &skipped, &review, &j.DocumentKind, &created, &j.PlaceTaskID, &j.InfoTaskID,
			&j.ProjectID, &j.RevisionReviewID, &j.HasEdits, &loopRun); err != nil {
			return nil, err
		}
		if skipped != "" {
			if err := json.Unmarshal([]byte(skipped), &j.SkippedEdges); err != nil {
				return nil, fmt.Errorf("orchestrate job %d: skipped_edges: %w", j.ID, err)
			}
		}
		j.ClaimedAt, j.LeaseUntil, j.FinishedAt = millis(claimed), millis(lease), millis(finished)
		j.LoopRunID = nullPtr(loopRun)
		if review.Valid {
			j.ReviewID = &review.Int64
		}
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
