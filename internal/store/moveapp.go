package store

import (
	"errors"
	"slices"

	"claudio/internal/model"
)

// ErrAppLocked is returned by EditTask for a new app on a task that is not an unplaced draft
// (model.Task.Unplaced).
var ErrAppLocked = errors.New("the app can only change while the task is a draft the orchestrator has not placed yet")

// MoveEffects is what moving a task to another app changed besides the task itself.
type MoveEffects struct {
	Removed []model.Dependency // the edges that would have crossed apps
	Tasks   []model.Task       // the tasks that waited for the moved one, as they are now
}

// moveUnplaced moves an unplaced draft to app, where the next pass places it: it queues that pass,
// or, when the draft is held, leaves it to the release (OnReleased). It must run inside inTx.
//
// The orchestrator never links tasks of two apps, and would drop such a link when it replaces the
// draft. So the edges whose other end is not in the new app are removed now, where the user can
// see it. As when a task is deleted, an approved task that waited for the draft goes back to
// draft, so it does not start without that work.
//
// The app is settled from then on (app_confirmed): no pass moves the draft again.
func (s *Store) moveUnplaced(cur model.Task, app string) (MoveEffects, error) {
	var out MoveEffects
	edges, err := s.edgesOf(cur.ID)
	if err != nil {
		return out, err
	}
	approved, err := s.queuedDependents(cur)
	if err != nil {
		return out, err
	}
	if _, err := s.db.Exec(`UPDATE tasks SET app=?, app_confirmed=1, revision=revision+1, app_rev=revision+1 WHERE id=?`, app, cur.ID); err != nil {
		return out, err
	}
	var dependents []int64
	for _, d := range edges {
		inApp, err := s.otherEndIn(d, cur.ID, app)
		if err != nil {
			return out, err
		}
		if inApp {
			continue
		}
		if _, err := s.db.Exec(`DELETE FROM task_dependencies WHERE id=?`, d.ID); err != nil {
			return out, err
		}
		out.Removed = append(out.Removed, d)
		if d.TaskID != cur.ID {
			dependents = append(dependents, d.TaskID)
		}
	}
	approved = slices.DeleteFunc(approved, func(t model.Task) bool { return !slices.Contains(dependents, t.ID) })
	if _, err := s.demote(approved); err != nil {
		return out, err
	}
	for _, id := range dependents {
		t, err := s.GetTask(id)
		if err != nil {
			return out, err
		}
		out.Tasks = append(out.Tasks, t)
	}
	if cur.Status == model.TaskStatusDraft {
		return out, s.queueForApp(app)
	}
	return out, nil
}

// otherEndIn reports whether the end of edge d that is not task id belongs to app. An end that no
// longer exists does not.
func (s *Store) otherEndIn(d model.Dependency, id int64, app string) (bool, error) {
	if d.DepKind == model.DepKindQuestion {
		qs, err := s.Get([]int64{d.DepID})
		return err == nil && len(qs) > 0 && qs[0].App == app, err
	}
	other := d.TaskID
	if other == id {
		other = d.DepID
	}
	t, err := s.GetTask(other)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil && t.App == app, err
}
