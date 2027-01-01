package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

var (
	// ErrUnknownTrigger is returned by Fire for a name that is not in the transition table.
	ErrUnknownTrigger = errors.New("unknown trigger")
	// ErrTransitionRefused is returned when the table does not permit the trigger from the
	// task's current status (no permit, or a guard is false). It is a *RefusedError.
	ErrTransitionRefused = errors.New("transition refused")
	// ErrConflict is returned when the compare-and-set lost a race: the status changed under
	// the row fire read. It is also a *RefusedError, so callers can treat both as one 409.
	ErrConflict = errors.New("task changed under the transition")
)

// RefusedError is a refused or conflicted transition. It carries what a 409 body needs.
type RefusedError struct {
	Trigger   lifecycle.Trigger
	Status    string              // the status the task is in
	Permitted []lifecycle.Trigger // user-facing triggers permitted from it
	Conflict  bool
	Why       string // replaces the generic message when set
}

func (e *RefusedError) Error() string {
	if e.Why != "" {
		return e.Why
	}
	return fmt.Sprintf("cannot %s a %s task", strings.ReplaceAll(string(e.Trigger), "_", " "), strings.ReplaceAll(e.Status, "_", " "))
}

func (e *RefusedError) Is(target error) bool {
	return target == ErrTransitionRefused || (e.Conflict && target == ErrConflict)
}

// FireOpts are the caller's choices for one firing.
type FireOpts struct {
	Actor  string         // lifecycle.Actor*; empty means user. History only, not authorization.
	Args   lifecycle.Args // lease, summary, error, claim fields
	NoWire bool           // a pass re-wires its projects itself, so cancel does not
	// ExpectedRevision is the task's revision the caller acted on; 0 skips the check. A permitted
	// trigger on a task that has moved past it is refused with ErrStale.
	ExpectedRevision int64
	// Deleting is a task being deleted in the same transaction, so a cascaded cancel gives it no
	// new waiting edges.
	Deleting int64
	// Holder names the editor behind a hold, a release, or an approve from an editor that has the
	// task on hold (one id per open editor). "" is the one holder all older clients share.
	Holder string
}

// Fire fires trigger t on task id in its own transaction and returns the task as it is after.
func (s *Store) Fire(id int64, t lifecycle.Trigger, o FireOpts) (model.Task, error) {
	out, _, err := s.FireCreated(id, t, o)
	return out, err
}

// FireCreated is Fire, and also returns the tasks the firing created as a side effect: the fix
// task of a merge_failed on a merge conflict (see createConflictFix).
func (s *Store) FireCreated(id int64, t lifecycle.Trigger, o FireOpts) (model.Task, []model.Task, error) {
	var out model.Task
	var created []model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		out, created, err = tx.fireCollect(id, t, o)
		return err
	})
	if err != nil {
		return out, nil, err
	}
	return out, created, nil
}

// fire does the work of Fire. It must run inside inTx: the status compare-and-set, the side
// effects and the history row commit together or not at all. Every write of tasks.status goes
// through here.
//
// A caller that runs fire inside a larger inTx must never swallow an error from it, ErrConflict
// and ErrTransitionRefused included: returning the error from the inTx function is what rolls
// back the writes the hooks already made. Map it to another error if needed, but return one.
func (s *Store) fire(id int64, t lifecycle.Trigger, o FireOpts) (model.Task, error) {
	out, _, err := s.fireCollect(id, t, o)
	return out, err
}

// fireCollect is fire, and also returns the tasks its hooks created.
func (s *Store) fireCollect(id int64, t lifecycle.Trigger, o FireOpts) (model.Task, []model.Task, error) {
	if !lifecycle.Known(t) {
		return model.Task{}, nil, fmt.Errorf("%w: %q", ErrUnknownTrigger, string(t))
	}
	before, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, nil, err
	}
	if o.Actor == "" {
		o.Actor = lifecycle.ActorUser
	}
	if o.Args.Lease <= 0 {
		o.Args.Lease = model.DefaultHoldLease
	}
	row := rowOf(before)
	refused := func(conflict bool, status string, row lifecycle.Row) error {
		return &RefusedError{Trigger: t, Status: status, Permitted: lifecycle.Permitted(row), Conflict: conflict}
	}
	h := &fireHooks{tx: s, before: before, trigger: t, opts: o}
	var hooks lifecycle.Hooks = h
	if wrapFireHooks != nil {
		hooks = wrapFireHooks(h)
	}
	sm := lifecycle.New(row, hooks)
	ctx := context.Background()
	ok, err := sm.CanFireCtx(ctx, t, o.Args)
	if err != nil {
		return model.Task{}, nil, err
	}
	if !ok {
		return model.Task{}, nil, refused(false, before.Status, row)
	}
	if t == lifecycle.Approve && before.RevisionReviewID != nil {
		return model.Task{}, nil, &RefusedError{Trigger: t, Status: before.Status, Permitted: lifecycle.Permitted(row),
			Why: RevisionPending(before)}
	}
	if err := checkRevision(before, o.ExpectedRevision); err != nil {
		return model.Task{}, nil, err
	}
	if done, err := s.shareHold(before, t, o); err != nil {
		return model.Task{}, nil, err
	} else if done {
		after, err := s.GetTask(id)
		return after, nil, err
	}
	if err := sm.FireCtx(ctx, t, o.Args); err != nil {
		if h.conflict {
			// Read the row again so the caller sees what beat it. The error rolls the
			// transaction back, so none of this firing's side effects stay.
			cur, gerr := s.GetTask(id)
			if gerr != nil {
				return model.Task{}, nil, gerr
			}
			return model.Task{}, nil, refused(true, cur.Status, rowOf(cur))
		}
		return model.Task{}, nil, err
	}
	after, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, nil, err
	}
	if (t == lifecycle.Approve || t == lifecycle.Release) && after.Status == model.TaskStatusQueued {
		deps, err := s.wireOpenLoopSiblings(id)
		if err != nil {
			return model.Task{}, nil, err
		}
		if len(deps) > 0 { // the new edges raised its revision
			s.loopDeps.added = append(s.loopDeps.added, deps...)
			if after, err = s.GetTask(id); err != nil {
				return model.Task{}, nil, err
			}
		}
	}
	return after, h.created, nil
}

// wrapFireHooks is a test seam, nil in production: a test sets it to wrap the hooks of every
// firing, for example to move the row inside an exit action so the compare-and-set loses.
var wrapFireHooks func(*fireHooks) lifecycle.Hooks

// fireHooks implements lifecycle.Hooks on the Store that inTx handed out (never the pool: the
// database has one connection, so a second query outside the transaction would deadlock).
type fireHooks struct {
	tx       *Store
	before   model.Task // the task as fire read it, before any hook ran
	trigger  lifecycle.Trigger
	opts     FireOpts
	conflict bool         // set by SetStatus when the compare-and-set matched no row
	created  []model.Task // tasks the hooks created (a merge conflict's fix task)
}

// SetStatus is the mutator and the only SQL that writes tasks.status. It also clears the forced
// flag of a task that leaves the queue and does not run (lifecycle.KeepsForce).
func (h *fireHooks) SetStatus(_ context.Context, from, to lifecycle.Status) error {
	bump := 1
	if h.trigger == lifecycle.Hold || h.trigger == lifecycle.Release {
		bump = 0 // the status a user sees stays the same
	}
	res, err := h.tx.db.Exec(`UPDATE tasks SET status=?, revision=revision+?, forced=(forced AND ?) WHERE id=? AND status=?`,
		string(to), bump, lifecycle.KeepsForce(to), h.before.ID, string(from))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		h.conflict = true
		return ErrConflict
	}
	// The history row commits with the status change; a later hook error rolls both back.
	_, err = h.tx.db.Exec(`INSERT INTO task_transitions(task_id, "trigger", from_status, to_status, actor, detail, created_at)
		VALUES(?,?,?,?,?,?,?)`, h.before.ID, string(h.trigger), string(from), string(to), h.opts.Actor, h.opts.Args.Error, h.tx.Now().UnixMilli())
	return err
}

// OnHold records the lease. Entering the hold also remembers the status to go back to; a
// refresh of a task already on hold leaves prev_status alone.
func (h *fireHooks) OnHold(_ context.Context, lease time.Duration) error {
	until, err := h.tx.addHolder(h.before.ID, h.opts.Holder, lease)
	if err != nil {
		return err
	}
	if h.before.Status == model.TaskStatusOnHold {
		_, err := h.tx.db.Exec(`UPDATE tasks SET hold_until=? WHERE id=?`, until, h.before.ID)
		return err
	}
	_, err = h.tx.db.Exec(`UPDATE tasks SET prev_status=?, hold_until=? WHERE id=?`, h.before.Status, until, h.before.ID)
	return err
}

// OnForceRun marks the task forced (model.Task.Forced). Like a priority it is not an edit, so the
// revision stays: a runner that is launching the task meanwhile still gets its claim.
func (h *fireHooks) OnForceRun(context.Context) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET forced=1 WHERE id=?`, h.before.ID)
	return err
}

func (h *fireHooks) OnExitHold(context.Context) error {
	if _, err := h.tx.db.Exec(`DELETE FROM task_holds WHERE task_id=?`, h.before.ID); err != nil {
		return err
	}
	_, err := h.tx.db.Exec(`UPDATE tasks SET prev_status='', hold_until=NULL WHERE id=?`, h.before.ID)
	return err
}

// OnClaim records who runs the task and what it asked for, and forgets the model and
// account an earlier attempt was seen using. A claim that names its agent replaces the requested model and effort
// even when they are empty (the agent's default); one that does not comes from a runner that
// predates run statistics, and keeps the stored values.
func (h *fireHooks) OnClaim(_ context.Context, a lifecycle.ClaimArgs) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET runner_machine=?, worktree_path=?, branch=?, tmux_session=?, model_observed='', account='', started_at=? WHERE id=?`,
		a.RunnerMachine, a.WorktreePath, a.Branch, a.TmuxSession, h.tx.Now().UnixMilli(), h.before.ID)
	if err != nil || a.Agent == "" {
		return err
	}
	_, err = h.tx.db.Exec(`UPDATE tasks SET agent=?, model=?, effort=? WHERE id=?`, a.Agent, a.Model, a.Effort, h.before.ID)
	return err
}

// OnCompleting keeps the stored summary when the new one is empty, so retrying a failed merge
// does not erase the agent's handoff.
func (h *fireHooks) OnCompleting(_ context.Context, summary string) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET summary=COALESCE(NULLIF(?, ''), summary) WHERE id=?`, summary, h.before.ID)
	return err
}

// OnNeedsReview records the error. A merge that failed on a merge conflict also queues a fix
// task for it, in this transaction (createConflictFix has the safety rules); a failed check,
// a lost session or a failed launch never does.
func (h *fireHooks) OnNeedsReview(_ context.Context, errText string) error {
	if _, err := h.tx.db.Exec(`UPDATE tasks SET error=? WHERE id=?`, errText, h.before.ID); err != nil {
		return err
	}
	if h.trigger != lifecycle.MergeFailed || !mergeConflictError(errText) {
		return nil
	}
	orig, err := h.tx.GetTask(h.before.ID)
	if err != nil {
		return err
	}
	orig.Status = model.TaskStatusNeedsReview
	fix, why, err := h.tx.createConflictFix(orig, false)
	if err != nil {
		return fmt.Errorf("create fix task for task %d: %w", orig.ID, err)
	}
	if fix != nil {
		h.created = append(h.created, *fix)
	} else {
		log.Printf("task %d: merge conflict, no fix task: %s", orig.ID, why)
	}
	return nil
}

func (h *fireHooks) ClearError(context.Context) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET error='' WHERE id=?`, h.before.ID)
	return err
}

// OnDone records when the task finished and, for one reached by merging (as opposed to a
// needs_review resolved by hand), the commit hashes the merge added to main: so a follow-up
// task can point an agent at exactly what changed, instead of a fuzzy summary.
func (h *fireHooks) OnDone(_ context.Context, commits []string) error {
	if _, err := h.tx.db.Exec(`UPDATE tasks SET completed_at=COALESCE(completed_at, ?) WHERE id=?`, h.tx.Now().UnixMilli(), h.before.ID); err != nil {
		return err
	}
	if commits == nil {
		commits = []string{}
	}
	encoded, err := json.Marshal(commits)
	if err != nil {
		return err
	}
	_, err = h.tx.db.Exec(`UPDATE tasks SET commits=? WHERE id=?`, string(encoded), h.before.ID)
	return err
}

// OnCancelled re-wires the project's final task (it waits for everything not cancelled), and
// queues the agent's tmux session for a kill when the task was running (what DeleteTask does).
func (h *fireHooks) OnCancelled(context.Context) error {
	if !h.opts.NoWire { // a pass hands a replaced task's edges over itself
		if err := h.tx.cancelIdleLoopDeploy(h.before.ID, 0); err != nil {
			return err
		}
		if err := h.tx.removeCrossProjectLoopDeps(h.before.ID, h.opts.Deleting); err != nil {
			return err
		}
	}
	if h.before.ProjectID != nil && !h.opts.NoWire {
		// Edges that would close a cycle are dropped silently: edges added by hand are not
		// guarded (a known limit).
		if _, _, err := h.tx.wireFinalTask(*h.before.ProjectID, nil); err != nil {
			return err
		}
	}
	if h.before.Status == model.TaskStatusRunning && h.before.TmuxSession != "" && h.before.RunnerMachine != "" {
		_, err := h.tx.db.Exec(`INSERT INTO session_kills(task_id, runner_machine, tmux_session, created_at) VALUES(?,?,?,?)`,
			h.before.ID, h.before.RunnerMachine, h.before.TmuxSession, h.tx.Now().UnixMilli())
		return err
	}
	return nil
}

// OnReleased queues an orchestrator pass for a released draft that still needs one: the passes
// during the hold skipped it.
func (h *fireHooks) OnReleased(_ context.Context, to lifecycle.Status) error {
	if to == lifecycle.Draft && h.before.PrevStatus == model.TaskStatusDraft && h.before.OrchestratorNeeded {
		return h.tx.queueForApp(h.before.App)
	}
	return nil
}
