package lifecycle

import (
	"context"
	"strings"

	"github.com/qmuntal/stateless"
)

// argsOf reads the Args a trigger was fired with. Permitted and the guards fire nothing, so
// the zero Args is the default.
func argsOf(a []any) Args {
	if len(a) > 0 {
		if v, ok := a[0].(Args); ok {
			return v
		}
	}
	return Args{}
}

// New builds the machine for one task. It is the single place that writes the table; every
// machine comes from here. Stateless keeps its configuration per machine, so a machine is
// built per call (a few map inserts).
//
// The accessor returns row.Status, which the caller read inside its transaction: it does not
// query again. The mutator calls hooks.SetStatus, then remembers the new status.
func New(row Row, hooks Hooks) *stateless.StateMachine {
	r := row // the closures own their copy
	sm := stateless.NewStateMachineWithExternalStorage(
		func(context.Context) (stateless.State, error) { return r.Status, nil },
		func(ctx context.Context, s stateless.State) error {
			to := s.(Status)
			if err := hooks.SetStatus(ctx, r.Status, to); err != nil {
				return err
			}
			r.Status = to
			return nil
		},
		stateless.FiringImmediate,
	)
	prevIsDraft := func(context.Context, ...any) bool { return r.PrevStatus == Draft || r.PrevStatus == "" }
	prevIsQueued := func(context.Context, ...any) bool { return r.PrevStatus == Queued }

	notForced := func(context.Context, ...any) bool { return !r.Forced }
	// force_run keeps the status (an internal transition), so no mutator call and no history row.
	forceAction := func(ctx context.Context, _ ...any) error { return hooks.OnForceRun(ctx) }

	sm.Configure(Draft).
		Permit(Approve, Queued).
		Permit(Cancel, Cancelled).
		Permit(Hold, OnHold).
		OnEntryFrom(Release, func(ctx context.Context, _ ...any) error { return hooks.OnReleased(ctx, Draft) })

	sm.Configure(Queued).
		InternalTransition(ForceRun, forceAction, notForced).
		Permit(MoveToDraft, Draft).
		Permit(Cancel, Cancelled).
		Permit(Hold, OnHold).
		Permit(Claim, Running).
		Permit(LaunchFailed, NeedsReview).
		OnEntryFrom(Release, func(ctx context.Context, _ ...any) error { return hooks.OnReleased(ctx, Queued) })

	holdAction := func(ctx context.Context, a ...any) error { return hooks.OnHold(ctx, argsOf(a).Lease) }
	sm.Configure(OnHold).
		Permit(Approve, Queued, prevIsDraft).
		InternalTransition(ForceRun, forceAction, prevIsQueued, notForced).
		Permit(MoveToDraft, Draft, prevIsQueued).
		Permit(Cancel, Cancelled).
		// A hold on a held task only moves the lease: an internal transition, so no mutator
		// call and no history row.
		InternalTransition(Hold, holdAction).
		// release goes back to prev_status; an empty or unknown one falls back to draft.
		PermitDynamic(Release, func(context.Context, ...any) (stateless.State, error) {
			if r.PrevStatus == Queued {
				return Queued, nil
			}
			return Draft, nil
		}).
		OnEntryFrom(Hold, holdAction).
		OnExit(func(ctx context.Context, _ ...any) error { return hooks.OnExitHold(ctx) })

	sm.Configure(Running).
		Permit(Complete, Completing).
		Permit(SessionLost, NeedsReview).
		Permit(Cancel, Cancelled).
		OnEntryFrom(Claim, func(ctx context.Context, a ...any) error { return hooks.OnClaim(ctx, argsOf(a).Claim) })

	sm.Configure(Completing).
		Permit(Merged, Done).
		Permit(MergeFailed, NeedsReview).
		OnEntry(func(ctx context.Context, a ...any) error {
			return hooks.OnCompleting(ctx, strings.TrimSpace(argsOf(a).Summary))
		})

	sm.Configure(NeedsReview).
		Permit(RetryMerge, Completing).
		Permit(Resolve, Done).
		OnEntry(func(ctx context.Context, a ...any) error { return hooks.OnNeedsReview(ctx, argsOf(a).Error) }).
		OnExit(func(ctx context.Context, _ ...any) error { return hooks.ClearError(ctx) })

	sm.Configure(Done).
		OnEntry(func(ctx context.Context, a ...any) error { return hooks.OnDone(ctx, argsOf(a).Commits) })

	sm.Configure(Cancelled).
		OnEntry(func(ctx context.Context, _ ...any) error { return hooks.OnCancelled(ctx) })
	return sm
}

// PermittedAll is every trigger the task may fire now, in AllTriggers order.
func PermittedAll(row Row) []Trigger {
	got, err := New(row, NopHooks{}).PermittedTriggersCtx(context.Background())
	if err != nil {
		return nil
	}
	have := map[Trigger]bool{}
	for _, g := range got {
		have[g.(Trigger)] = true
	}
	var out []Trigger
	for _, t := range AllTriggers {
		if have[t] {
			out = append(out, t)
		}
	}
	return out
}

// Permitted is the user-facing triggers the task may fire now (the buttons), in UserFacing order.
func Permitted(row Row) []Trigger {
	all := PermittedAll(row)
	var out []Trigger
	for _, t := range UserFacing {
		for _, a := range all {
			if a == t {
				out = append(out, t)
				break
			}
		}
	}
	return out
}
