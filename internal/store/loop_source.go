package store

import (
	"database/sql"
	"errors"
	"fmt"

	"claudio/internal/model"
)

// Which loop run a task or an orchestrator pass belongs to. It follows only from where the work
// came from, which is said when the work is created (a source task, a document's publisher, the
// draft a pass places). Waiting for a loop task, or sharing its project, is not belonging.

// nullID stores a zero id as NULL.
func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// taskLoopRun returns the loop run task id belongs to, 0 when it has none or is gone.
func (s *Store) taskLoopRun(id int64) (int64, error) {
	var run sql.NullInt64
	err := s.db.QueryRow(`SELECT loop_run_id FROM tasks WHERE id=?`, id).Scan(&run)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return run.Int64, nil
}

// loopOfNewTask returns the loop_run_id and loop_part that a new task is stored with.
func (s *Store) loopOfNewTask(req model.CreateTaskRequest) (run any, part string, err error) {
	id, part := req.LoopRunID, req.LoopPart
	if id == 0 {
		source := req.SourceTaskID
		if source == 0 {
			source = req.FixesTaskID
		}
		if id, err = s.taskLoopRun(source); err != nil {
			return nil, "", err
		}
		part = model.LoopPartFollowUp
	}
	if id == 0 {
		part = ""
	}
	return nullID(id), part, nil
}

// linkRunTask marks task id as the own task of the loop run that names it.
func (s *Store) linkRunTask(id int64) error {
	_, err := s.db.Exec(`UPDATE tasks SET loop_part=?,
		loop_run_id=(SELECT r.id FROM loop_runs r WHERE r.task_id=tasks.id) WHERE id=?`, model.LoopPartRun, id)
	return err
}

// backfillLoopRuns marks the tasks of loop runs started before tasks had loop_run_id: each run's
// own task, and what it made with add_loop_task. It changes nothing the second time.
func (s *Store) backfillLoopRuns() error {
	if _, err := s.db.Exec(`UPDATE tasks SET loop_part=?,
		loop_run_id=(SELECT r.id FROM loop_runs r WHERE r.task_id=tasks.id)
		WHERE loop_run_id IS NULL AND id IN (SELECT task_id FROM loop_runs WHERE task_id IS NOT NULL)`, model.LoopPartRun); err != nil {
		return fmt.Errorf("backfill tasks.loop_run_id of runs: %w", err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET loop_part=?,
		loop_run_id=(SELECT lt.loop_run_id FROM loop_tasks lt WHERE tasks.id IN (lt.task_id, lt.deploy_task_id) ORDER BY lt.id DESC LIMIT 1)
		WHERE loop_run_id IS NULL AND id IN (SELECT task_id FROM loop_tasks WHERE task_id IS NOT NULL
			UNION SELECT deploy_task_id FROM loop_tasks WHERE deploy_task_id IS NOT NULL)`, model.LoopPartCreated); err != nil {
		return fmt.Errorf("backfill tasks.loop_run_id of created tasks: %w", err)
	}
	return nil
}
