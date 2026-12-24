package store

import (
	"errors"
	"fmt"

	"claudio/internal/model"
)

// applyMoves records which drafts the user kept in this app, and moves the ones the user agreed
// belong to another, as EditTask does for the user. A draft that changed after the pass read it, or
// that is on hold, is left alone.
func (p *pass) applyMoves(req model.SuggestionsRequest, job model.OrchestrateJob) error {
	if len(req.MoveTasks) > 0 {
		if p.s.AppFolders == nil {
			return fmt.Errorf("%w: move_tasks: this server has no list of apps", ErrInvalidTask)
		}
		apps, err := p.s.AppFolders()
		if err != nil {
			return fmt.Errorf("list the apps for move_tasks: %w", err)
		}
		if errs := req.CheckMoves(p.app, apps); len(errs) > 0 {
			return fmt.Errorf("%w: %w", ErrInvalidTask, errors.Join(errs...))
		}
	}
	for _, id := range req.KeepAppTaskIDs {
		if _, err := p.s.db.Exec(`UPDATE tasks SET app_confirmed=1 WHERE id=? AND app=?`, id, p.app); err != nil {
			return err
		}
	}
	// Check them all first: a move changes the revision of the drafts it was linked to.
	var movable []model.SuggestedMove
	for _, m := range req.MoveTasks {
		ok, err := p.canMove(m, job)
		if err != nil {
			return err
		}
		if ok {
			movable = append(movable, m)
		}
	}
	for _, m := range movable {
		moved, effects, err := p.s.EditTaskEffects(m.TaskID, model.UpdateTaskRequest{App: &m.App})
		if err != nil {
			return err
		}
		p.res.MovedTasks = append(p.res.MovedTasks, moved)
		p.res.RemovedDependencies = append(p.res.RemovedDependencies, effects.Removed...)
	}
	return nil
}

// canMove reports whether the draft is still as the pass read it. A task that no pass may move is
// an error.
func (p *pass) canMove(m model.SuggestedMove, job model.OrchestrateJob) (bool, error) {
	t, err := p.s.GetTask(m.TaskID)
	if errors.Is(err, ErrNotFound) {
		return false, nil // deleted
	}
	if err != nil {
		return false, err
	}
	changed := t.Revision != m.Revision
	if m.Revision == 0 { // not sent
		if changed, err = p.s.editedDuring(t.ID, job); err != nil {
			return false, err
		}
	}
	switch {
	case changed:
		return false, nil
	case t.App != p.app || !t.Unplaced():
		return false, fmt.Errorf("%w: move_tasks: task %d is not an unplaced draft of %s", ErrInvalidTask, t.ID, p.app)
	case t.AppConfirmed:
		return false, fmt.Errorf("%w: move_tasks: the app of task %d is settled", ErrInvalidTask, t.ID)
	case t.Status == model.TaskStatusOnHold:
		return false, nil // open in the app; its release queues another pass
	}
	return true, nil
}
