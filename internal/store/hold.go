package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"claudio/internal/lifecycle"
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
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		out, err = tx.fire(id, lifecycle.Hold, FireOpts{Actor: lifecycle.ActorUser, Args: lifecycle.Args{Lease: lease}})
		var refused *RefusedError
		if errors.As(err, &refused) {
			return fmt.Errorf("%w: task %d is %s; only a draft or queued task can be held", ErrTaskStarted, id, refused.Status)
		}
		return err
	})
	return out, err
}

// ReleaseTask ends a hold: the task goes back to its prev_status. A task that is not on hold is
// returned unchanged (the legacy route keeps this no-op; the new route answers 409).
func (s *Store) ReleaseTask(id int64) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetTask(id)
		if err != nil {
			return err
		}
		if cur.Status != model.TaskStatusOnHold {
			out = cur
			return nil
		}
		out, err = tx.fire(id, lifecycle.Release, FireOpts{Actor: lifecycle.ActorUser})
		return err
	})
	return out, err
}

// ReleaseExpiredHolds releases every hold whose lease has run out, so an app that crashed or
// closed never leaves a task stuck, and returns the released tasks. The server calls it when the
// next lease ends (NextHoldExpiry), and also on reads and when a runner asks for work.
func (s *Store) ReleaseExpiredHolds() ([]model.Task, error) {
	var expired bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE status='on_hold' AND hold_until <= ?)`,
		s.Now().UnixMilli()).Scan(&expired); err != nil || !expired {
		return nil, err // the common case, on every read: no write transaction
	}
	var out []model.Task
	err := s.inTx(func(tx *Store) error {
		held, err := tx.queryTasks(`WHERE t.status='on_hold' AND t.hold_until <= ? ORDER BY t.id ASC`, tx.Now().UnixMilli())
		if err != nil {
			return err
		}
		out = out[:0]
		for _, t := range held {
			released, err := tx.fire(t.ID, lifecycle.Release, FireOpts{Actor: lifecycle.ActorSystem})
			if err != nil {
				return err
			}
			out = append(out, released)
		}
		return nil
	})
	return out, err
}

// NextHoldExpiry returns when the first hold runs out, or nil when no task is on hold.
func (s *Store) NextHoldExpiry() (*time.Time, error) {
	var until sql.NullInt64
	err := s.db.QueryRow(`SELECT MIN(hold_until) FROM tasks WHERE status='on_hold'`).Scan(&until)
	return millis(until), err
}
