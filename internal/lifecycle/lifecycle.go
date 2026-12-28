// Package lifecycle is the one transition table for a task's status. It knows nothing about
// SQLite: side effects go through Hooks, which the store implements on its open transaction.
package lifecycle

import (
	"context"
	"time"

	"claudio/internal/model"
)

// Status is a task status. The constants are built from model.TaskStatus*, so the two cannot drift.
type Status string

// Trigger names a status change. It is the only wording: the API, buttons, CLI, history and
// pushes all use it.
type Trigger string

const (
	Draft       = Status(model.TaskStatusDraft)
	Queued      = Status(model.TaskStatusQueued)
	OnHold      = Status(model.TaskStatusOnHold)
	Running     = Status(model.TaskStatusRunning)
	Completing  = Status(model.TaskStatusCompleting)
	NeedsReview = Status(model.TaskStatusNeedsReview)
	Done        = Status(model.TaskStatusDone)
	Cancelled   = Status(model.TaskStatusCancelled)
)

// AllStatuses lists every status, in lifecycle order.
var AllStatuses = []Status{Draft, Queued, OnHold, Running, Completing, NeedsReview, Done, Cancelled}

const (
	Approve      Trigger = "approve"
	ForceRun     Trigger = "force_run" // skip the agent cap; the status stays the same
	MoveToDraft  Trigger = "move_to_draft"
	Cancel       Trigger = "cancel"
	Hold         Trigger = "hold"
	Release      Trigger = "release"
	Claim        Trigger = "claim"
	LaunchFailed Trigger = "launch_failed"
	Complete     Trigger = "complete"
	RetryMerge   Trigger = "retry_merge"
	Merged       Trigger = "merged"
	MergeFailed  Trigger = "merge_failed"
	SessionLost  Trigger = "session_lost"
	Resolve      Trigger = "resolve"
)

// AllTriggers lists every trigger, in spec order.
var AllTriggers = []Trigger{Approve, ForceRun, MoveToDraft, Cancel, Hold, Release, Claim, LaunchFailed,
	Complete, RetryMerge, Merged, MergeFailed, SessionLost, Resolve}

// UserFacing are the triggers that can show up as a button, in the order the server sends them.
var UserFacing = []Trigger{Approve, ForceRun, MoveToDraft, Complete, RetryMerge, Resolve, Cancel}

// Style is the button style of a user-facing trigger: "destructive" or "default".
func Style(t Trigger) string {
	if t == Cancel {
		return "destructive"
	}
	return "default"
}

// Confirm is what the app must ask before it fires a user-facing trigger from status, or "" when
// a tap is enough. Cancelling a running task stops its agent.
func Confirm(t Trigger, status Status) string {
	if t == Cancel && status == Running {
		return "This stops the running agent."
	}
	return ""
}

// Known reports whether t is a trigger of the table.
func Known(t Trigger) bool {
	for _, k := range AllTriggers {
		if k == t {
			return true
		}
	}
	return false
}

// Actors a caller may declare. An actor is for history only; it is not authorization.
const (
	ActorUser         = "user"
	ActorAgent        = "agent"
	ActorRunner       = "runner"
	ActorReaper       = "reaper"
	ActorOrchestrator = "orchestrator"
	ActorSystem       = "system"
)

// ValidActor reports whether a is one of the allowed actors.
func ValidActor(a string) bool {
	switch a {
	case ActorUser, ActorAgent, ActorRunner, ActorReaper, ActorOrchestrator, ActorSystem:
		return true
	}
	return false
}

// Row is what the guards and the accessor read.
type Row struct {
	Status     Status
	PrevStatus Status // on_hold only: the status release goes back to
	Forced     bool   // the user already forced it past the agent cap
}

// KeepsForce reports whether a forced task that enters status to stays forced: only on its way to
// running and while it runs. Every other status forgets it, so a task that comes back to the
// queue counts against the agent cap until the user forces it again.
func KeepsForce(to Status) bool { return to == Queued || to == OnHold || to == Running }

// DisplayStatus is the status to show: prev_status for a held task (draft when empty), else
// the status itself.
func DisplayStatus(r Row) Status {
	if r.Status != OnHold {
		return r.Status
	}
	if r.PrevStatus == "" {
		return Draft
	}
	return r.PrevStatus
}

// ClaimArgs are the fields a runner records when it claims a task.
type ClaimArgs struct {
	RunnerMachine string
	WorktreePath  string
	Branch        string
	TmuxSession   string
	Agent         string
	Model         string
	Effort        string
}

// Args is the single argument every trigger is fired with. Fields a trigger does not use are
// ignored.
type Args struct {
	Lease   time.Duration // hold
	Summary string        // complete, retry_merge
	Error   string        // launch_failed, merge_failed, session_lost
	Claim   ClaimArgs     // claim
	Commits []string      // merged: the commit hashes the merge added to main, oldest first
}

// Hooks are the side effects the machine calls. The store implements them on the transaction
// that is open for the firing, so lifecycle does not import store.
type Hooks interface {
	// SetStatus is the mutator: compare-and-set from -> to. It must fail when the row is no
	// longer in from.
	SetStatus(ctx context.Context, from, to Status) error
	OnHold(ctx context.Context, lease time.Duration) error // entering on_hold, and the lease refresh
	OnExitHold(ctx context.Context) error
	OnForceRun(ctx context.Context) error
	OnClaim(ctx context.Context, a ClaimArgs) error
	OnCompleting(ctx context.Context, summary string) error
	OnNeedsReview(ctx context.Context, errText string) error
	OnDone(ctx context.Context, commits []string) error
	OnCancelled(ctx context.Context) error
	OnReleased(ctx context.Context, to Status) error
	ClearError(ctx context.Context) error
}

// NopHooks implements Hooks with no effect. Embed it to override a few hooks (tests do).
type NopHooks struct{}

func (NopHooks) SetStatus(context.Context, Status, Status) error { return nil }
func (NopHooks) OnHold(context.Context, time.Duration) error     { return nil }
func (NopHooks) OnExitHold(context.Context) error                { return nil }
func (NopHooks) OnForceRun(context.Context) error                { return nil }
func (NopHooks) OnClaim(context.Context, ClaimArgs) error        { return nil }
func (NopHooks) OnCompleting(context.Context, string) error      { return nil }
func (NopHooks) OnNeedsReview(context.Context, string) error     { return nil }
func (NopHooks) OnDone(context.Context, []string) error          { return nil }
func (NopHooks) OnCancelled(context.Context) error               { return nil }
func (NopHooks) OnReleased(context.Context, Status) error        { return nil }
func (NopHooks) ClearError(context.Context) error                { return nil }
