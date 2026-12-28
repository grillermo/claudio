package store

import (
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// A task is on hold while at least one editor has it open. Each editor (a screen on one device)
// has its own lease here, and so does the server for a task just added (model.NewTaskHolder);
// tasks.hold_until is the latest of them. A lease that ran out no longer counts, so a row left
// by a crashed app does no harm.
const holdSchema = `
CREATE TABLE IF NOT EXISTS task_holds (
	task_id INTEGER NOT NULL,
	holder  TEXT NOT NULL,    -- the client's id for the open editor, '' for older clients, or model.NewTaskHolder
	until   INTEGER NOT NULL, -- Unix ms
	PRIMARY KEY (task_id, holder)
);
`

// addHolder starts or refreshes one editor's lease and returns when the hold as a whole ends.
func (s *Store) addHolder(taskID int64, holder string, lease time.Duration) (int64, error) {
	if _, err := s.db.Exec(`INSERT INTO task_holds(task_id, holder, until) VALUES(?,?,?)
		ON CONFLICT(task_id, holder) DO UPDATE SET until=excluded.until`,
		taskID, holder, s.Now().Add(lease).UnixMilli()); err != nil {
		return 0, err
	}
	var until int64
	err := s.db.QueryRow(`SELECT MAX(until) FROM task_holds WHERE task_id=?`, taskID).Scan(&until)
	return until, err
}

// shareHold handles the triggers that would end a hold other editors still have. A release only
// drops the caller's lease. An approve or move to draft changes what the task goes back to once
// the last editor leaves (as approving its project does), so it cannot start under someone
// typing. It reports false when nobody else holds the task and the trigger should just fire.
func (s *Store) shareHold(t model.Task, trig lifecycle.Trigger, o FireOpts) (bool, error) {
	if t.Status != model.TaskStatusOnHold ||
		(trig != lifecycle.Release && trig != lifecycle.Approve && trig != lifecycle.MoveToDraft) {
		return false, nil
	}
	var others int
	var until int64
	if err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(until), 0) FROM task_holds
		WHERE task_id=? AND holder<>? AND until>?`, t.ID, o.Holder, s.Now().UnixMilli()).Scan(&others, &until); err != nil {
		return false, err
	}
	if others == 0 {
		return false, nil
	}
	if _, err := s.db.Exec(`DELETE FROM task_holds WHERE task_id=? AND holder=?`, t.ID, o.Holder); err != nil {
		return false, err
	}
	if _, err := s.db.Exec(`UPDATE tasks SET hold_until=? WHERE id=?`, until, t.ID); err != nil {
		return false, err
	}
	if trig == lifecycle.Release {
		return true, nil
	}
	back := model.TaskStatusQueued
	if trig == lifecycle.MoveToDraft {
		back = model.TaskStatusDraft
	}
	_, err := s.db.Exec(`UPDATE tasks SET prev_status=?, revision=revision+1, forced=(forced AND ?) WHERE id=?`,
		back, back == model.TaskStatusQueued, t.ID)
	return true, err
}
