package store

import (
	"time"

	"claudio/internal/model"
)

// transitionSchema is the status history. created_at is Unix milliseconds, like every other
// timestamp here. "trigger" is quoted because TRIGGER is an SQL keyword. detail keeps the
// error text of merge_failed, session_lost and launch_failed, so the cause survives a later
// retry_merge that clears tasks.error. It only creates what is missing, so an existing
// database with tasks gets an empty history on its first open and keeps it on every reopen.
const transitionSchema = `
CREATE TABLE IF NOT EXISTS task_transitions (
	id          INTEGER PRIMARY KEY,
	task_id     INTEGER NOT NULL REFERENCES tasks(id),
	"trigger"   TEXT NOT NULL,
	from_status TEXT NOT NULL,
	to_status   TEXT NOT NULL,
	actor       TEXT NOT NULL,
	detail      TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS task_transitions_task ON task_transitions(task_id, id);
`

// ListTransitions returns a task's status history, oldest first. Nothing in the app calls it;
// it is for debugging. ErrNotFound when the task does not exist.
func (s *Store) ListTransitions(taskID int64) ([]model.TaskTransition, error) {
	if _, err := s.GetTask(taskID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, task_id, "trigger", from_status, to_status, actor, detail, created_at
		FROM task_transitions WHERE task_id=? ORDER BY id ASC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TaskTransition{}
	for rows.Next() {
		var tr model.TaskTransition
		var created int64
		if err := rows.Scan(&tr.ID, &tr.TaskID, &tr.Trigger, &tr.FromStatus, &tr.ToStatus, &tr.Actor, &tr.Detail, &created); err != nil {
			return nil, err
		}
		tr.CreatedAt = time.UnixMilli(created)
		out = append(out, tr)
	}
	return out, rows.Err()
}
