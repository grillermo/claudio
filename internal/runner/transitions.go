package runner

import (
	"context"
	"errors"
	"log"

	"claudio/internal/model"
)

// Trigger names on the wire (spec §3). The server owns which status each may leave; the runner
// only says what happened.
const (
	triggerClaim        = "claim"
	triggerLaunchFailed = "launch_failed"
	triggerMerged       = "merged"
	triggerMergeFailed  = "merge_failed"
	triggerSessionLost  = "session_lost"
)

// Actors, recorded in the task's history. They are declared by the caller and are not authorization.
const (
	actorRunner = "runner"
	actorReaper = "reaper"
)

// fireOrMoved fires a trigger. A 409 means another actor already moved the task (the user
// cancelled or resolved it, or the agent completed in the reaper's window): that is logged and
// reported as moved=true, never as an error, and nothing is retried. Any other failure is returned.
func (r *Runner) fireOrMoved(ctx context.Context, id int64, trigger string, req model.TransitionRequest) (moved bool, err error) {
	_, err = r.Client.Fire(ctx, id, trigger, req)
	if errors.Is(err, ErrConflict) {
		log.Printf("task #%d: %s refused, it has already moved on: %v", id, trigger, err)
		return true, nil
	}
	return false, err
}
