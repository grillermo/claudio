package store

import (
	"fmt"

	"claudio/internal/model"
)

// Which loop run a task or an orchestrator pass belongs to. It follows only from where the work
// came from, which is said when the work is created (a source task, a document's publisher, the
// draft a pass places). Waiting for a loop task, or sharing its project, is not belonging.

// loopOfNewTask returns the loop_run_id and loop_part that a new task is stored with.
func (s *Store) loopOfNewTask(req model.CreateTaskRequest) (run any, part string, err error) {
	if req.LoopRunID == 0 {
		return nil, "", nil
	}
	return req.LoopRunID, req.LoopPart, nil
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
