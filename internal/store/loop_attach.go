package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"claudio/internal/model"
)

// ErrTaskInLoop is returned by AttachLoopTasks for a task that already belongs to another loop, or
// to this one as a created or follow-up task.
var ErrTaskInLoop = errors.New("task already belongs to a loop run")

// AttachLoopTasks adds tasks that exist to an active loop as past runs, each with the task's own
// dates. A task that is already a run of this loop is left as it is, so a repeat changes nothing.
// It is all or nothing: ErrNotFound for an unknown loop or task, ErrTaskInLoop for a task of
// another run, ErrInvalidLoop for an empty or repeated list.
func (s *Store) AttachLoopTasks(slug string, req model.AttachLoopTasksRequest) (model.AttachLoopTasksResponse, error) {
	out := model.AttachLoopTasksResponse{Runs: []model.LoopRun{}}
	err := s.inTx(func(tx *Store) error {
		lp, err := tx.GetLoop(slug)
		if err != nil {
			return err
		}
		if len(req.Tasks) == 0 {
			return fmt.Errorf("%w: tasks required", ErrInvalidLoop)
		}
		seen := map[int64]bool{}
		for _, a := range req.Tasks {
			if seen[a.TaskID] {
				return fmt.Errorf("%w: task %d is listed twice", ErrInvalidLoop, a.TaskID)
			}
			seen[a.TaskID] = true
			runID, added, err := tx.attachLoopTask(lp, a)
			if err != nil {
				return err
			}
			run, err := tx.getLoopRunByID(runID)
			if err != nil {
				return err
			}
			if added {
				out.Attached++
			}
			out.Runs = append(out.Runs, run)
		}
		return nil
	})
	if err != nil {
		return model.AttachLoopTasksResponse{}, err
	}
	return out, nil
}

// attachLoopTask returns the run of task a in lp, and whether it was added now.
func (s *Store) attachLoopTask(lp model.Loop, a model.AttachLoopTask) (runID int64, added bool, err error) {
	task, err := s.GetTask(a.TaskID)
	if errors.Is(err, ErrNotFound) {
		return 0, false, fmt.Errorf("%w: task %d", ErrNotFound, a.TaskID)
	}
	if err != nil {
		return 0, false, err
	}
	if task.LoopRunID != nil {
		if task.LoopPart == model.LoopPartRun && task.LoopID != nil && *task.LoopID == lp.ID {
			return *task.LoopRunID, false, nil
		}
		return 0, false, fmt.Errorf("%w: task %d, run %d", ErrTaskInLoop, task.ID, *task.LoopRunID)
	}
	subject, key := strings.TrimSpace(a.Subject), strings.TrimSpace(a.EventKey)
	if key == "" {
		if key, err = s.taskClientKey(task, subject); err != nil {
			return 0, false, err
		}
	}
	cause := model.LoopCauseManual
	var eventKey any
	if lp.Trigger == model.LoopTriggerEvent {
		cause = model.LoopCauseEvent
		if key != "" {
			// The loop may have a run for the event already. Keys are unique, so this one goes without.
			var taken bool
			if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM loop_runs WHERE loop_id=? AND (event_key=?
				OR EXISTS (SELECT 1 FROM json_each(joined_keys_json) WHERE value=?)))`, lp.ID, key, key).Scan(&taken); err != nil {
				return 0, false, err
			}
			if !taken {
				eventKey = key
			}
		}
	}
	created := task.CreatedAt.UnixMilli()
	started := created
	if task.StartedAt != nil {
		started = task.StartedAt.UnixMilli()
	}
	res, err := s.db.Exec(`INSERT INTO loop_runs(loop_id, cause, event_key, subject, occurred_at, status, task_id, created_at, started_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, lp.ID, cause, eventKey, subject, created, model.LoopRunStarted, task.ID, created, started)
	if err != nil {
		return 0, false, err
	}
	if runID, err = res.LastInsertId(); err != nil {
		return 0, false, err
	}
	return runID, true, s.linkRunTask(task.ID)
}

// taskClientKey returns the client_key that the task was created with, or "" when it had none or the
// server has forgotten it (requestKeyTTL). An orchestrator pass replaces a draft with a new task and
// leaves the key on the cancelled draft, so a key that ends in ":<subject>", on the latest cancelled
// task of the same app from before this one, counts too. Sentry alerts are keyed
// "sentry-investigation:<message>:<issue>".
func (s *Store) taskClientKey(task model.Task, subject string) (string, error) {
	var key string
	err := s.db.QueryRow(`SELECT k.key FROM request_keys k JOIN tasks t ON t.id=k.item_id
		WHERE k.key LIKE 'task:%' AND (t.id=? OR (?!='' AND t.app=? AND t.status='cancelled' AND t.id<?
			AND substr(k.key, -length(?)-1)=':'||?))
		ORDER BY t.id DESC LIMIT 1`, task.ID, subject, task.App, task.ID, subject, subject).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return strings.TrimPrefix(key, "task:"), err
}
