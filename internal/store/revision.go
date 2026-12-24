package store

import (
	"errors"
	"fmt"
	"strings"

	"claudio/internal/model"
)

// A task's revision counts the changes a user could have been looking at: its title, its
// prompt, its status (holds and releases left out, they do not change what is shown) and the
// edges into it. A client sends back the revision it had on screen, and a write made from an
// older one is refused instead of applied to a state nobody looked at. title_rev and prompt_rev
// are the revisions at which each text last changed, so an edit of one field never conflicts
// with an edit of the other. app_rev is the same for the app a user, or a pass the user agreed with, moved the task to (moveapp.go
// bumps both; the runner's RenameTaskApp does not, so its claim stays valid). See
// docs/concurrency/design.md.
//
// Triggers bump it for texts and edges, so every writer is covered, the orchestrator's passes
// included. SetStatus (fire.go) bumps it for the status. Three places bump it for a held
// task themselves, because its status stays on_hold while what the release will do changes:
// ApproveProject (projects.go), where a held draft will now be queued, demote (tasks.go), where
// a held queued task will now return to draft, and shareHold (holders.go), where an approve or
// move to draft waits for the other editors.
const revisionTriggers = `
CREATE TRIGGER IF NOT EXISTS tasks_rev_title AFTER UPDATE OF title ON tasks WHEN NEW.title IS NOT OLD.title
BEGIN UPDATE tasks SET revision=revision+1, title_rev=revision+1 WHERE id=NEW.id; END;
CREATE TRIGGER IF NOT EXISTS tasks_rev_prompt AFTER UPDATE OF prompt ON tasks WHEN NEW.prompt IS NOT OLD.prompt
BEGIN UPDATE tasks SET revision=revision+1, prompt_rev=revision+1 WHERE id=NEW.id; END;
CREATE TRIGGER IF NOT EXISTS task_deps_rev_add AFTER INSERT ON task_dependencies
BEGIN UPDATE tasks SET revision=revision+1 WHERE id=NEW.task_id; END;
CREATE TRIGGER IF NOT EXISTS task_deps_rev_del AFTER DELETE ON task_dependencies
BEGIN UPDATE tasks SET revision=revision+1 WHERE id=OLD.task_id; END;
`

// ErrStale is returned for a write that names a revision the task has moved past. It is a
// *StaleError.
var ErrStale = errors.New("task changed since it was read")

// ErrNotEditable is returned by EditTask for a new title or prompt on a task that has started.
var ErrNotEditable = errors.New("task cannot be edited")

// StaleError is a write refused because the task changed after the caller read it.
type StaleError struct {
	Fields []string   // the edited fields that changed: "title", "prompt", "app"; empty for a trigger or a delete
	Task   model.Task // the task as the refusing transaction read it
}

func (e *StaleError) Error() string {
	if len(e.Fields) == 0 {
		return "this task changed on another device; check it and try again"
	}
	return fmt.Sprintf("the %s changed on another device after you opened this task", strings.Join(e.Fields, " and "))
}

func (e *StaleError) Is(target error) bool { return target == ErrStale }

// checkRevision refuses expected when it is set and is not the task's revision. 0 is a client
// that sends none.
func checkRevision(t model.Task, expected int64) error {
	if expected > 0 && expected != t.Revision {
		return &StaleError{Task: t}
	}
	return nil
}

// editedDuring reports whether a user edited the task's texts, or moved it to another app, after job was claimed, so the
// pass worked from the old ones. A pass without a job (an old runner) is never told so.
func (s *Store) editedDuring(id int64, job model.OrchestrateJob) (bool, error) {
	if job.ClaimedAt == nil {
		return false, nil
	}
	var edited bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id=? AND edited_at>=?)`, id, job.ClaimedAt.UnixMilli()).Scan(&edited)
	return edited, err
}

// EditTask is EditTaskEffects for a caller that needs only the task.
func (s *Store) EditTask(id int64, req model.UpdateTaskRequest) (model.Task, error) {
	out, _, err := s.EditTaskEffects(id, req)
	return out, err
}

// EditTaskEffects is a user's PATCH: UpdateTask plus the checks that need the same transaction. A new
// text on a task that has started is ErrNotEditable. With BaseRevision set, a text that someone
// else changed after that revision is not overwritten (ErrStale), unless it already equals the
// one sent. A new app moves the task (moveUnplaced), or is ErrAppLocked when the task is not an
// unplaced draft. It also returns what the move changed besides the task.
func (s *Store) EditTaskEffects(id int64, req model.UpdateTaskRequest) (model.Task, MoveEffects, error) {
	var out model.Task
	var effects MoveEffects
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetTask(id)
		if err != nil {
			return err
		}
		newTitle := req.Title != nil && strings.TrimSpace(*req.Title) != cur.Title
		newPrompt := req.Prompt != nil && strings.TrimSpace(*req.Prompt) != cur.Prompt
		if (newTitle || newPrompt) && !cur.Holdable {
			return ErrNotEditable
		}
		app := cur.App
		if req.App != nil {
			if app, err = normalizeApp(*req.App); err != nil {
				return err
			}
		}
		newApp := app != cur.App
		if newApp && !cur.Unplaced() {
			return ErrAppLocked
		}
		if req.BaseRevision > 0 {
			var titleRev, promptRev, appRev int64
			if err := tx.db.QueryRow(`SELECT title_rev, prompt_rev, app_rev FROM tasks WHERE id=?`, id).Scan(&titleRev, &promptRev, &appRev); err != nil {
				return err
			}
			var fields []string
			if newTitle && titleRev > req.BaseRevision {
				fields = append(fields, "title")
			}
			if newPrompt && promptRev > req.BaseRevision {
				fields = append(fields, "prompt")
			}
			if newApp && appRev > req.BaseRevision {
				fields = append(fields, "app")
			}
			if len(fields) > 0 {
				return &StaleError{Fields: fields, Task: cur}
			}
		}
		// A move counts as an edit: a pass that read the task before it leaves the task alone.
		if newTitle || newPrompt || newApp {
			if _, err := tx.db.Exec(`UPDATE tasks SET edited_at=? WHERE id=?`, tx.Now().UnixMilli(), id); err != nil {
				return err
			}
		}
		if newApp {
			if effects, err = tx.moveUnplaced(cur, app); err != nil {
				return err
			}
		}
		out, err = tx.updateTask(id, req)
		return err
	})
	if err != nil {
		return model.Task{}, MoveEffects{}, err
	}
	return out, effects, nil
}
