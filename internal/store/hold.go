package store

import (
	"errors"
	"fmt"
	"time"

	"claudio/internal/model"
)

// ErrTaskStarted is returned by HoldTask for a task that has started (running, completing,
// needs_review, done or cancelled): only a draft or queued task can be held.
var ErrTaskStarted = errors.New("task has started")

// HoldTask puts a draft or queued task on hold while the user edits it in the app, for lease
// (model.DefaultHoldLease when not positive). It stores the status to go back to in
// prev_status. A task already on hold only gets its lease refreshed: the app calls this as a
// heartbeat. A task that has started is refused with ErrTaskStarted. Such a task has no live
// session to pause, since a draft or queued task was never handed to a runner.
func (s *Store) HoldTask(id int64, lease time.Duration) (model.Task, error) {
	if lease <= 0 {
		lease = model.DefaultHoldLease
	}
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetTask(id)
		if err != nil {
			return err
		}
		until := tx.Now().Add(lease).UnixMilli()
		switch cur.Status {
		case model.TaskStatusOnHold:
			_, err = tx.db.Exec(`UPDATE tasks SET hold_until=? WHERE id=?`, until, id)
		case model.TaskStatusDraft, model.TaskStatusQueued:
			// The status guard keeps a runner's claim, which needs queued, from racing the hold.
			_, err = tx.db.Exec(`UPDATE tasks SET status='on_hold', prev_status=status, hold_until=?
				WHERE id=? AND status IN ('draft','queued')`, until, id)
		default:
			return fmt.Errorf("%w: task %d is %s; only a draft or queued task can be held", ErrTaskStarted, id, cur.Status)
		}
		if err != nil {
			return err
		}
		out, err = tx.GetTask(id)
		return err
	})
	return out, err
}

// ReleaseTask ends a hold: the task goes back to its prev_status. A task that is not on hold
// is returned unchanged.
func (s *Store) ReleaseTask(id int64) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		if _, err := tx.GetTask(id); err != nil {
			return err
		}
		if err := tx.release(`id=?`, id); err != nil {
			return err
		}
		var err error
		out, err = tx.GetTask(id)
		return err
	})
	return out, err
}

// ReleaseExpiredHolds releases every hold whose lease has run out, so an app that crashed or
// closed never leaves a task stuck, and returns the released tasks. It is called lazily: on
// reads and when a runner asks for work.
func (s *Store) ReleaseExpiredHolds() ([]model.Task, error) {
	var expired bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE status='on_hold' AND hold_until <= ?)`,
		s.Now().UnixMilli()).Scan(&expired); err != nil || !expired {
		return nil, err // the common case, on every read: no write transaction
	}
	var out []model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		if out, err = tx.queryTasks(`WHERE t.status='on_hold' AND t.hold_until <= ? ORDER BY t.id ASC`, tx.Now().UnixMilli()); err != nil {
			return err
		}
		for i, t := range out {
			if err := tx.release(`id=?`, t.ID); err != nil {
				return err
			}
			if out[i], err = tx.GetTask(t.ID); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// release restores prev_status on the held tasks matching where. A released draft that still
// waits for the orchestrator gets a queued job: the passes during the hold skipped it.
func (s *Store) release(where string, args ...any) error {
	rows, err := s.db.Query(`SELECT DISTINCT app FROM tasks WHERE status='on_hold' AND prev_status='draft' AND orchestrator_needed=1 AND `+where, args...)
	if err != nil {
		return err
	}
	var apps []string
	for rows.Next() {
		var app string
		if err := rows.Scan(&app); err != nil {
			rows.Close()
			return err
		}
		apps = append(apps, app)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// An empty prev_status (never written by HoldTask) falls back to draft, which runs nothing.
	if _, err := s.db.Exec(`UPDATE tasks SET status=COALESCE(NULLIF(prev_status, ''), 'draft'), prev_status='', hold_until=NULL
		WHERE status='on_hold' AND `+where, args...); err != nil {
		return err
	}
	for _, app := range apps {
		if err := s.queueForApp(app); err != nil {
			return err
		}
	}
	return nil
}
