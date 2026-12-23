# Task State Machine: Lifecycle Package, Store Fire and History Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace every write of `tasks.status` in the store with named triggers fired through one `qmuntal/stateless` transition table (`internal/lifecycle`), applied by `store.fire` with a compare-and-set `UPDATE` inside `inTx`, and record every status change in a `task_transitions` table.

**Architecture:** `internal/lifecycle` holds the stateless transition table and has no database access. It reaches the world only through a `Hooks` interface. The store implements `Hooks` on the `*Store` that `inTx` hands out (the database has one connection, so a hook must never touch the pool). `store.fire` reads the task, builds a machine, refuses early with `CanFireCtx`, then fires. The mutator is the only `UPDATE tasks SET status`, and it also inserts the history row.

**Tech Stack:** Go 1.27, `github.com/qmuntal/stateless` v1.8.0, `modernc.org/sqlite` (single connection, WAL), `net/http` mux.

**Spec:** `docs/superpowers/specs/2026-12-23-task-state-machine-design.md`. This plan covers sections 3, 4, 6, 7 and phases 1 and 4 of section 14.

**Scope owned by other plans (do not build here):**
- Phase 2: `POST /api/tasks/{id}/transitions/{trigger}`, the `actions`/`display_status`/`holdable` fields, push-by-trigger, the legacy-route log line, PATCH refusing non-holdable edits. This plan only maps the new store errors to 409 on the existing routes (Task 8).
- Phase 3: `runner.Client.Fire`, reaper/reconcile changes, proxy and CLI `retry_merge` fallback.
- Phase 5 (iOS) and phase 6 (cutover).

## Decisions this plan takes (gaps the spec leaves open)

- **P1.** A PATCH whose `status` equals the task's current status is a no-op (no trigger fired). Today's app sends such PATCHes, and a refusal would break them. Any other status without a trigger is refused.
- **P2.** `MarkMerged(ok=false)` picks its trigger from the current status (`completing`→`merge_failed`, `running`→`session_lost`, `queued`→`launch_failed`), as spec section 9 says. Its actor is `runner`. Phase 3 will fire the triggers directly with `reaper` where it applies.
- **P3.** The review decision "approved" fires `approve` only when the task's status is exactly `draft`. A held draft is not approved, which matches today's `WHERE status='draft'`. D2 lets a user approve a held draft, but a review decision must not.
- **P4.** `fire` defaults an empty actor to `user`, and an empty or non-positive lease to `model.DefaultHoldLease`. It does not clamp to `MaxHoldLease`: the API does that.
- **P5.** To tell a lost compare-and-set from a hook failure, `fireHooks` records `conflict=true` in `SetStatus`. `fire` does not depend on whether stateless wraps the error.

## File structure

| File | Responsibility |
|---|---|
| `go.mod`, `go.sum` | add `github.com/qmuntal/stateless v1.8.0` |
| `internal/lifecycle/lifecycle.go` (create) | `Status`, `Trigger`, constants, actors, `Row`, `Args`, `ClaimArgs`, `Hooks`, `NopHooks`, `UserFacing`, `Style`, `Known`, `DisplayStatus` |
| `internal/lifecycle/machine.go` (create) | `New`, `PermittedAll`, `Permitted`: the one place that writes the table |
| `internal/lifecycle/machine_test.go` (create) | exhaustive status × trigger matrix, guards, permitted, display status |
| `internal/lifecycle/diagram_test.go` (create) | Mermaid block in `docs/task-lifecycle.md` equals the machine's edges |
| `docs/task-lifecycle.md` (create) | the diagram and the button table |
| `internal/store/fire.go` (create) | `FireOpts`, `Fire`, `fire`, errors, `fireHooks`, `SetStatus` |
| `internal/store/fire_test.go` (create) | each trigger on a real SQLite file, refusal, conflict, rollback, race |
| `internal/store/hold.go` (modify) | `HoldTask`, `ReleaseTask`, `ReleaseExpiredHolds` over `fire`; delete `release` |
| `internal/store/tasks.go` (modify) | `ClaimTask`, `CompleteTask`, `MarkMerged`, `updateTask`, `insertTask`, `settleDrafts`, `DeleteTask` |
| `internal/store/projects.go` (modify) | `ApproveProject`, `cancelReplaced`, `adoptEdgeProject` |
| `internal/store/review_decide.go` (modify) | approve through `fire`, revision task inserted as `queued` |
| `internal/store/stray_writes_test.go` (create) | no SQL writes `tasks.status` outside `fire.go` |
| `internal/store/transitions.go` (create) | `transitionSchema`, `ListTransitions` |
| `internal/model/model.go` (modify) | `TaskTransition` |
| `internal/api/tasks.go`, `internal/api/api.go` (modify) | 409 mapping on existing routes; `GET /api/tasks/{id}/transitions` |

Existing tests that assert the old permissive behaviour (PATCH un-cancel, silent `/complete`, a bulk status write) are updated in the task that changes the behaviour, with the reason in the commit message.

Run `go vet ./... && go test -race ./...` before each commit that says "run the full suite". Commit messages end with the attribution line from the session's system reminder (`Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`).

---

## Phase 1: lifecycle package, `store.fire`, callers moved

### Task 1: Add stateless and the lifecycle types

**Files:**
- Modify: `go.mod`, `go.sum`
- Create: `internal/lifecycle/lifecycle.go`
- Test: `internal/lifecycle/lifecycle_test.go`

- [ ] **Step 1: Add the dependency**

```bash
go get github.com/qmuntal/stateless@v1.8.0
```

Expected: `go.mod` gains a `require github.com/qmuntal/stateless v1.8.0` line. (It stays "indirect" until the next task imports it. `go mod tidy` in Task 2 fixes that.)

- [ ] **Step 2: Write the failing test**

Create `internal/lifecycle/lifecycle_test.go`:

```go
package lifecycle

import (
	"testing"

	"claudio/internal/model"
)

func TestStatusConstantsMatchModel(t *testing.T) {
	pairs := map[Status]string{
		Draft: model.TaskStatusDraft, Queued: model.TaskStatusQueued, OnHold: model.TaskStatusOnHold,
		Running: model.TaskStatusRunning, Completing: model.TaskStatusCompleting,
		NeedsReview: model.TaskStatusNeedsReview, Done: model.TaskStatusDone, Cancelled: model.TaskStatusCancelled,
	}
	for s, want := range pairs {
		if string(s) != want {
			t.Errorf("%q != %q", s, want)
		}
	}
	if len(AllStatuses) != len(pairs) {
		t.Fatalf("AllStatuses has %d entries, want %d", len(AllStatuses), len(pairs))
	}
}

func TestDisplayStatus(t *testing.T) {
	cases := []struct {
		row  Row
		want Status
	}{
		{Row{Status: Draft}, Draft},
		{Row{Status: Running}, Running},
		{Row{Status: OnHold, PrevStatus: Draft}, Draft},
		{Row{Status: OnHold, PrevStatus: Queued}, Queued},
		{Row{Status: OnHold}, Draft}, // an empty prev_status falls back to draft
	}
	for _, c := range cases {
		if got := DisplayStatus(c.row); got != c.want {
			t.Errorf("DisplayStatus(%+v) = %q, want %q", c.row, got, c.want)
		}
	}
}

func TestKnownStyleAndActors(t *testing.T) {
	if !Known(Approve) || Known(Trigger("explode")) {
		t.Fatal("Known")
	}
	if Style(Cancel) != "destructive" || Style(Approve) != "default" {
		t.Fatal("Style")
	}
	if !ValidActor("runner") || ValidActor("root") {
		t.Fatal("ValidActor")
	}
}
```

- [ ] **Step 3: Run it to see it fail**

Run: `go test ./internal/lifecycle/ -run 'TestStatusConstants|TestDisplayStatus|TestKnown' -v`
Expected: FAIL to compile (`undefined: Status`).

- [ ] **Step 4: Write `internal/lifecycle/lifecycle.go`**

```go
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
var AllTriggers = []Trigger{Approve, MoveToDraft, Cancel, Hold, Release, Claim, LaunchFailed,
	Complete, RetryMerge, Merged, MergeFailed, SessionLost, Resolve}

// UserFacing are the triggers that can show up as a button, in the order the server sends them.
var UserFacing = []Trigger{Approve, MoveToDraft, Complete, RetryMerge, Resolve, Cancel}

// Style is the button style of a user-facing trigger: "destructive" or "default".
func Style(t Trigger) string {
	if t == Cancel {
		return "destructive"
	}
	return "default"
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
}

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
}

// Args is the single argument every trigger is fired with. Fields a trigger does not use are
// ignored.
type Args struct {
	Lease   time.Duration // hold
	Summary string        // complete, retry_merge
	Error   string        // launch_failed, merge_failed, session_lost
	Claim   ClaimArgs     // claim
}

// Hooks are the side effects the machine calls. The store implements them on the transaction
// that is open for the firing, so lifecycle does not import store.
type Hooks interface {
	// SetStatus is the mutator: compare-and-set from -> to. It must fail when the row is no
	// longer in from.
	SetStatus(ctx context.Context, from, to Status) error
	OnHold(ctx context.Context, lease time.Duration) error // entering on_hold, and the lease refresh
	OnExitHold(ctx context.Context) error
	OnClaim(ctx context.Context, a ClaimArgs) error
	OnCompleting(ctx context.Context, summary string) error
	OnNeedsReview(ctx context.Context, errText string) error
	OnDone(ctx context.Context) error
	OnCancelled(ctx context.Context) error
	OnReleased(ctx context.Context, to Status) error
	ClearError(ctx context.Context) error
}

// NopHooks implements Hooks with no effect. Embed it to override a few hooks (tests do).
type NopHooks struct{}

func (NopHooks) SetStatus(context.Context, Status, Status) error   { return nil }
func (NopHooks) OnHold(context.Context, time.Duration) error        { return nil }
func (NopHooks) OnExitHold(context.Context) error                   { return nil }
func (NopHooks) OnClaim(context.Context, ClaimArgs) error           { return nil }
func (NopHooks) OnCompleting(context.Context, string) error         { return nil }
func (NopHooks) OnNeedsReview(context.Context, string) error        { return nil }
func (NopHooks) OnDone(context.Context) error                       { return nil }
func (NopHooks) OnCancelled(context.Context) error                  { return nil }
func (NopHooks) OnReleased(context.Context, Status) error           { return nil }
func (NopHooks) ClearError(context.Context) error                   { return nil }
```

- [ ] **Step 5: Run it to see it pass**

Run: `gofmt -l internal/lifecycle; go test ./internal/lifecycle/ -run 'TestStatusConstants|TestDisplayStatus|TestKnown' -v`
Expected: `gofmt` prints nothing; PASS (3 tests). If `gofmt -l` lists the file, run `gofmt -w internal/lifecycle` and re-run.

- [ ] **Step 6: Commit**

```bash
git add go.mod go.sum internal/lifecycle/lifecycle.go internal/lifecycle/lifecycle_test.go
git commit -m "lifecycle: statuses, triggers, hooks and display status for the task state machine"
```

### Task 2: The transition table (`New`, `Permitted`)

**Files:**
- Create: `internal/lifecycle/machine.go`
- Test: `internal/lifecycle/machine_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/lifecycle/machine_test.go`. The expected matrix is written by hand, not derived from the table.

```go
package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// recorder counts the calls the machine makes.
type recorder struct {
	NopHooks
	from, to  Status
	setCalls  int
	holdCalls int
	exitHold  int
	released  []Status
}

func (r *recorder) SetStatus(_ context.Context, from, to Status) error {
	r.setCalls++
	r.from, r.to = from, to
	return nil
}
func (r *recorder) OnHold(context.Context, time.Duration) error { r.holdCalls++; return nil }
func (r *recorder) OnExitHold(context.Context) error           { r.exitHold++; return nil }
func (r *recorder) OnReleased(_ context.Context, to Status) error {
	r.released = append(r.released, to)
	return nil
}

// matrix is the expected table: row key -> trigger -> destination. "on_hold:<prev>" rows are
// keyed by prev_status. Everything not listed must be refused.
var matrix = map[string]map[Trigger]Status{
	"draft":   {Approve: Queued, Cancel: Cancelled, Hold: OnHold},
	"queued":  {MoveToDraft: Draft, Cancel: Cancelled, Hold: OnHold, Claim: Running, LaunchFailed: NeedsReview},
	"on_hold:draft": {Approve: Queued, Cancel: Cancelled, Hold: OnHold, Release: Draft},
	"on_hold:":      {Approve: Queued, Cancel: Cancelled, Hold: OnHold, Release: Draft},
	"on_hold:queued": {MoveToDraft: Draft, Cancel: Cancelled, Hold: OnHold, Release: Queued},
	"on_hold:junk":   {Cancel: Cancelled, Hold: OnHold, Release: Draft},
	"running":     {Complete: Completing, SessionLost: NeedsReview, Cancel: Cancelled},
	"completing":  {Merged: Done, MergeFailed: NeedsReview},
	"needs_review": {RetryMerge: Completing, Resolve: Done},
	"done":        {},
	"cancelled":   {},
}

func rowFor(key string) Row {
	var status, prev string
	for i := range key {
		if key[i] == ':' {
			status, prev = key[:i], key[i+1:]
			break
		}
	}
	if status == "" {
		status = key
	}
	return Row{Status: Status(status), PrevStatus: Status(prev)}
}

func TestMatrixExhaustive(t *testing.T) {
	for key, allowed := range matrix {
		row := rowFor(key)
		for _, trig := range AllTriggers {
			t.Run(fmt.Sprintf("%s/%s", key, trig), func(t *testing.T) {
				rec := &recorder{}
				err := New(row, rec).FireCtx(context.Background(), trig, Args{Lease: time.Minute})
				want, ok := allowed[trig]
				if !ok {
					if err == nil {
						t.Fatalf("%s from %s must be refused", trig, key)
					}
					if rec.setCalls != 0 {
						t.Fatalf("a refused trigger must not call SetStatus")
					}
					return
				}
				if err != nil {
					t.Fatalf("%s from %s: %v", trig, key, err)
				}
				internal := row.Status == OnHold && trig == Hold
				switch {
				case internal && rec.setCalls != 0:
					t.Fatalf("internal hold must not call SetStatus, got %d", rec.setCalls)
				case !internal && (rec.setCalls != 1 || rec.to != want || rec.from != row.Status):
					t.Fatalf("SetStatus calls=%d %s->%s, want 1 %s->%s", rec.setCalls, rec.from, rec.to, row.Status, want)
				}
			})
		}
	}
}

func TestPermittedAllMatchesMatrix(t *testing.T) {
	for key, allowed := range matrix {
		got := PermittedAll(rowFor(key))
		var want []Trigger
		for _, trig := range AllTriggers {
			if _, ok := allowed[trig]; ok {
				want = append(want, trig)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: PermittedAll = %v, want %v", key, got, want)
		}
	}
}

func TestPermittedButtons(t *testing.T) {
	cases := map[string][]Trigger{
		"draft":          {Approve, Cancel},
		"on_hold:draft":  {Approve, Cancel},
		"on_hold:":       {Approve, Cancel},
		"queued":         {MoveToDraft, Cancel},
		"on_hold:queued": {MoveToDraft, Cancel},
		"running":        {Complete, Cancel},
		"needs_review":   {RetryMerge, Resolve},
		"completing":     nil,
		"done":           nil,
		"cancelled":      nil,
		"on_hold:junk":   {Cancel},
	}
	for key, want := range cases {
		if got := Permitted(rowFor(key)); !slices.Equal(got, want) {
			t.Errorf("%s: Permitted = %v, want %v", key, got, want)
		}
	}
}

func TestReleaseRunsExitAndEntryHooks(t *testing.T) {
	rec := &recorder{}
	if err := New(Row{Status: OnHold, PrevStatus: Draft}, rec).FireCtx(context.Background(), Release, Args{}); err != nil {
		t.Fatal(err)
	}
	if rec.exitHold != 1 || len(rec.released) != 1 || rec.released[0] != Draft {
		t.Fatalf("exit=%d released=%v", rec.exitHold, rec.released)
	}
}

func TestHoldRefreshOnHoldCallsOnHoldOnly(t *testing.T) {
	rec := &recorder{}
	if err := New(Row{Status: OnHold, PrevStatus: Queued}, rec).FireCtx(context.Background(), Hold, Args{Lease: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if rec.holdCalls != 1 || rec.setCalls != 0 || rec.exitHold != 0 {
		t.Fatalf("hold=%d set=%d exit=%d", rec.holdCalls, rec.setCalls, rec.exitHold)
	}
}

func TestHookErrorIsReturned(t *testing.T) {
	boom := fmt.Errorf("boom")
	h := &failingDone{err: boom}
	if err := New(Row{Status: Completing}, h).FireCtx(context.Background(), Merged, Args{}); err == nil {
		t.Fatal("an entry hook error must come back from FireCtx")
	}
}

type failingDone struct {
	NopHooks
	err error
}

func (f *failingDone) OnDone(context.Context) error { return f.err }
```

Run `gofmt -w internal/lifecycle/machine_test.go` after pasting (the map literal alignment is not canonical).

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/lifecycle/ -v 2>&1 | tail -5`
Expected: FAIL to compile (`undefined: New`, `undefined: PermittedAll`).

- [ ] **Step 3: Write `internal/lifecycle/machine.go`**

```go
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

	sm.Configure(Draft).
		Permit(Approve, Queued).
		Permit(Cancel, Cancelled).
		Permit(Hold, OnHold).
		OnEntryFrom(Release, func(ctx context.Context, _ ...any) error { return hooks.OnReleased(ctx, Draft) })

	sm.Configure(Queued).
		Permit(MoveToDraft, Draft).
		Permit(Cancel, Cancelled).
		Permit(Hold, OnHold).
		Permit(Claim, Running).
		Permit(LaunchFailed, NeedsReview).
		OnEntryFrom(Release, func(ctx context.Context, _ ...any) error { return hooks.OnReleased(ctx, Queued) })

	holdAction := func(ctx context.Context, a ...any) error { return hooks.OnHold(ctx, argsOf(a).Lease) }
	sm.Configure(OnHold).
		Permit(Approve, Queued, prevIsDraft).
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
		OnEntry(func(ctx context.Context, _ ...any) error { return hooks.OnDone(ctx) })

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

```

- [ ] **Step 4: Tidy and run**

```bash
go mod tidy
gofmt -w internal/lifecycle
go vet ./internal/lifecycle/
go test -race ./internal/lifecycle/ -v 2>&1 | tail -15
```

Expected: PASS for `TestMatrixExhaustive` (every subtest), `TestPermittedAllMatchesMatrix`, `TestPermittedButtons`, `TestReleaseRunsExitAndEntryHooks`, `TestHoldRefreshOnHoldCallsOnHoldOnly`, `TestHookErrorIsReturned`. If `TestMatrixExhaustive/on_hold:*/approve` fails, check the guards read `r.PrevStatus` (the copy), not the argument.

- [ ] **Step 5: Commit**

```bash
git add go.mod go.sum internal/lifecycle
git commit -m "lifecycle: the stateless transition table, with PermittedAll and Permitted"
```

### Task 3: The diagram document and its test

**Files:**
- Create: `docs/task-lifecycle.md`
- Test: `internal/lifecycle/diagram_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/lifecycle/diagram_test.go`. It builds the edge set by walking the machine (every status × prev_status × trigger) and compares it with the Mermaid block.

```go
package lifecycle

import (
	"context"
	"os"
	"regexp"
	"sort"
	"testing"
	"time"
)

var edgeLine = regexp.MustCompile(`^\s*(\w+) --> (\w+): (\w+)\s*$`)

func machineEdges(t *testing.T) map[string]bool {
	t.Helper()
	edges := map[string]bool{}
	for _, status := range AllStatuses {
		for _, prev := range []Status{"", Draft, Queued} {
			if status != OnHold && prev != "" {
				continue
			}
			row := Row{Status: status, PrevStatus: prev}
			for _, trig := range AllTriggers {
				rec := &recorder{}
				if err := New(row, rec).FireCtx(context.Background(), trig, Args{Lease: time.Minute}); err != nil {
					continue
				}
				to := status // an internal transition stays put
				if rec.setCalls > 0 {
					to = rec.to
				}
				edges[string(status)+" --> "+string(to)+": "+string(trig)] = true
			}
		}
	}
	return edges
}

func TestDiagramMatchesMachine(t *testing.T) {
	raw, err := os.ReadFile("../../docs/task-lifecycle.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]bool{}
	for _, line := range regexp.MustCompile("\r?\n").Split(string(raw), -1) {
		if m := edgeLine.FindStringSubmatch(line); m != nil {
			doc[m[1]+" --> "+m[2]+": "+m[3]] = true
		}
	}
	code := machineEdges(t)
	var missing, extra []string
	for e := range code {
		if !doc[e] {
			missing = append(missing, e)
		}
	}
	for e := range doc {
		if !code[e] {
			extra = append(extra, e)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("docs/task-lifecycle.md and the machine differ.\nin the machine, not the doc: %v\nin the doc, not the machine: %v", missing, extra)
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/lifecycle/ -run TestDiagram -v`
Expected: FAIL: `open ../../docs/task-lifecycle.md: no such file or directory`.

- [ ] **Step 3: Write `docs/task-lifecycle.md`**

````markdown
# Task lifecycle

The only transition table is `internal/lifecycle/machine.go`. This page shows it; a test
(`internal/lifecycle/diagram_test.go`) fails when the two differ. Design:
`docs/superpowers/specs/2026-12-23-task-state-machine-design.md`.

Every edge label is a trigger. `hold` on `on_hold` only moves the lease (no history row).
`approve` and `move_to_draft` from `on_hold` are guarded on `prev_status`. Nothing leaves `done`
or `cancelled`.

```mermaid
stateDiagram-v2
    [*] --> draft
    [*] --> queued
    draft --> queued: approve
    on_hold --> queued: approve
    queued --> draft: move_to_draft
    on_hold --> draft: move_to_draft
    draft --> cancelled: cancel
    queued --> cancelled: cancel
    on_hold --> cancelled: cancel
    running --> cancelled: cancel
    draft --> on_hold: hold
    queued --> on_hold: hold
    on_hold --> on_hold: hold
    on_hold --> draft: release
    on_hold --> queued: release
    queued --> running: claim
    queued --> needs_review: launch_failed
    running --> completing: complete
    needs_review --> completing: retry_merge
    completing --> done: merged
    completing --> needs_review: merge_failed
    running --> needs_review: session_lost
    needs_review --> done: resolve
    done --> [*]
    cancelled --> [*]
```

## Buttons by status (user-facing triggers, in this order)

`approve`, `move_to_draft`, `complete`, `retry_merge`, `resolve`, `cancel`.

| Status | Buttons |
|---|---|
| `draft`, `on_hold` (prev `draft`) | Approve · Cancel |
| `queued`, `on_hold` (prev `queued`) | Move to draft · Cancel |
| `running` | Complete · Cancel |
| `needs_review` | Retry merge · Resolve |
| `completing`, `done`, `cancelled` | none |
````

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/lifecycle/ -run TestDiagram -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add docs/task-lifecycle.md internal/lifecycle/diagram_test.go
git commit -m "docs: task lifecycle diagram, checked against the transition table by a test"
```

### Task 4: `store.Fire`, hooks and the compare-and-set mutator

**Files:**
- Create: `internal/store/fire.go`
- Test: `internal/store/fire_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/store/fire_test.go`. `setStatus` and `newStore` already exist in the package's tests. `claimedTask` is a new helper local to this file.

```go
package store

import (
	"errors"
	"sync"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// taskIn creates a task and forces it into status (and prev for on_hold) the way tests do.
func taskIn(t *testing.T, s *Store, status, prev string) model.Task {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, task.ID, status)
	if prev != "" {
		if _, err := s.db.Exec(`UPDATE tasks SET prev_status=? WHERE id=?`, prev, task.ID); err != nil {
			t.Fatal(err)
		}
	}
	out, err := s.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFireApproveDraft(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	out, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorUser})
	if err != nil || out.Status != model.TaskStatusQueued {
		t.Fatalf("%+v, %v", out, err)
	}
}

func TestFireUnknownTrigger(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, "explode", FireOpts{}); !errors.Is(err, ErrUnknownTrigger) {
		t.Fatalf("got %v", err)
	}
}

func TestFireMissingTask(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Fire(999, lifecycle.Approve, FireOpts{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestFireRefusedChangesNothingAndCarriesPermitted(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	_, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{})
	var refused *RefusedError
	if !errors.Is(err, ErrTransitionRefused) || !errors.As(err, &refused) {
		t.Fatalf("got %v", err)
	}
	if refused.Status != "running" || refused.Trigger != lifecycle.Approve ||
		len(refused.Permitted) != 2 || refused.Permitted[0] != lifecycle.Complete || refused.Permitted[1] != lifecycle.Cancel {
		t.Fatalf("%+v", refused)
	}
	if refused.Error() != "cannot approve a running task" {
		t.Fatalf("message %q", refused.Error())
	}
	if got, _ := s.GetTask(task.ID); got.Status != "running" {
		t.Fatalf("status changed to %s", got.Status)
	}
}

func TestFireClaimWritesSideColumns(t *testing.T) {
	s, now := newStore(t)
	task := taskIn(t, s, "queued", "")
	out, err := s.Fire(task.ID, lifecycle.Claim, FireOpts{Actor: lifecycle.ActorRunner, Args: lifecycle.Args{
		Claim: lifecycle.ClaimArgs{RunnerMachine: "pc", WorktreePath: "/wt", Branch: "b", TmuxSession: "claude-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != "running" || out.RunnerMachine != "pc" || out.WorktreePath != "/wt" || out.Branch != "b" ||
		out.TmuxSession != "claude-1" || out.StartedAt == nil || !out.StartedAt.Equal(*now) {
		t.Fatalf("%+v", out)
	}
}

func TestFireCompleteAndRetryKeepSummary(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	out, _ := s.Fire(task.ID, lifecycle.Complete, FireOpts{Args: lifecycle.Args{Summary: " done it "}})
	if out.Status != "completing" || out.Summary != "done it" {
		t.Fatalf("%+v", out)
	}
	out, _ = s.Fire(task.ID, lifecycle.MergeFailed, FireOpts{Args: lifecycle.Args{Error: "conflict"}})
	if out.Status != "needs_review" || out.Error != "conflict" {
		t.Fatalf("%+v", out)
	}
	out, err := s.Fire(task.ID, lifecycle.RetryMerge, FireOpts{})
	if err != nil || out.Status != "completing" || out.Summary != "done it" || out.Error != "" {
		t.Fatalf("an empty summary keeps the stored one and leaving needs_review clears the error: %+v, %v", out, err)
	}
	out, _ = s.Fire(task.ID, lifecycle.Merged, FireOpts{})
	if out.Status != "done" || out.CompletedAt == nil {
		t.Fatalf("%+v", out)
	}
}

func TestFireCancelRunningQueuesSessionKill(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	if _, err := s.db.Exec(`UPDATE tasks SET runner_machine='pc', tmux_session='claude-9' WHERE id=?`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fire(task.ID, lifecycle.Cancel, FireOpts{Actor: lifecycle.ActorUser}); err != nil {
		t.Fatal(err)
	}
	kill, err := s.NextSessionKill("pc")
	if err != nil || kill == nil || kill.TmuxSession != "claude-9" || kill.TaskID != task.ID {
		t.Fatalf("%+v, %v", kill, err)
	}
}

func TestFireCancelDraftQueuesNoKill(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, lifecycle.Cancel, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if kill, _ := s.NextSessionKill("pc"); kill != nil {
		t.Fatalf("unexpected kill %+v", kill)
	}
}

func TestFireHoldReleaseAndHeldApprove(t *testing.T) {
	s, now := newStore(t)
	task := taskIn(t, s, "draft", "")
	held, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{Args: lifecycle.Args{Lease: time.Minute}})
	if err != nil || held.Status != "on_hold" || held.PrevStatus != "draft" || !held.HoldUntil.Equal(now.Add(time.Minute)) {
		t.Fatalf("%+v, %v", held, err)
	}
	*now = now.Add(30 * time.Second)
	refreshed, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{Args: lifecycle.Args{Lease: time.Minute}})
	if err != nil || refreshed.PrevStatus != "draft" || !refreshed.HoldUntil.Equal(now.Add(time.Minute)) {
		t.Fatalf("refresh must keep prev_status and move the lease: %+v, %v", refreshed, err)
	}
	out, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{})
	if err != nil || out.Status != "queued" || out.PrevStatus != "" || out.HoldUntil != nil {
		t.Fatalf("approving a held draft ends the hold: %+v, %v", out, err)
	}
}

func TestFireReleaseOfHeldDraftQueuesOrchestratorPass(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs`); err != nil {
		t.Fatal(err)
	}
	out, err := s.Fire(task.ID, lifecycle.Release, FireOpts{Actor: lifecycle.ActorSystem})
	if err != nil || out.Status != "draft" || !out.OrchestratorNeeded {
		t.Fatalf("%+v, %v", out, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM orchestrate_jobs WHERE app='claudio'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("jobs=%d err=%v", n, err)
	}
}

func TestFireConflictRollsBackSideEffects(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "queued", "")
	// A hook that moves the row under the compare-and-set: the status UPDATE then matches nothing.
	h := &fireHooks{tx: s, before: task, trigger: lifecycle.Claim}
	if _, err := s.db.Exec(`UPDATE tasks SET status='cancelled' WHERE id=?`, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.SetStatus(nil, lifecycle.Queued, lifecycle.Running); !errors.Is(err, ErrConflict) || !h.conflict {
		t.Fatalf("got %v conflict=%v", err, h.conflict)
	}
}

func TestFireRaceExactlyOneWins(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i, trig := range []lifecycle.Trigger{lifecycle.SessionLost, lifecycle.Complete} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = s.Fire(task.ID, trig, FireOpts{})
		}()
	}
	wg.Wait()
	wins := 0
	for _, err := range results {
		switch {
		case err == nil:
			wins++
		case !errors.Is(err, ErrTransitionRefused):
			t.Fatalf("a loser gets ErrTransitionRefused, got %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("wins=%d results=%v", wins, results)
	}
}
```

The conflict test passes a nil context to `SetStatus`; the real `SetStatus` must not use the context. (The race test relies on `SetMaxOpenConns(1)` serialising the two transactions; the loser then reads the winner's status and is refused. A conflict from the compare-and-set can only happen when something writes outside `fire`.)

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/store/ -run 'TestFire' 2>&1 | head -5`
Expected: FAIL to compile (`undefined: FireOpts`, `Fire`, `fireHooks`, ...).

- [ ] **Step 3: Write `internal/store/fire.go`**

```go
package store

import (
	"context"
	"errors"
	"fmt"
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
}

func (e *RefusedError) Error() string {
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
}

// Fire fires trigger t on task id in its own transaction and returns the task as it is after.
func (s *Store) Fire(id int64, t lifecycle.Trigger, o FireOpts) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		out, err = tx.fire(id, t, o)
		return err
	})
	return out, err
}

// fire does the work of Fire. It must run inside inTx: the status compare-and-set, the side
// effects and the history row commit together or not at all. Every write of tasks.status goes
// through here.
func (s *Store) fire(id int64, t lifecycle.Trigger, o FireOpts) (model.Task, error) {
	if !lifecycle.Known(t) {
		return model.Task{}, fmt.Errorf("%w: %q", ErrUnknownTrigger, string(t))
	}
	before, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, err
	}
	if o.Actor == "" {
		o.Actor = lifecycle.ActorUser
	}
	if o.Args.Lease <= 0 {
		o.Args.Lease = model.DefaultHoldLease
	}
	row := lifecycle.Row{Status: lifecycle.Status(before.Status), PrevStatus: lifecycle.Status(before.PrevStatus)}
	refused := func(conflict bool, status string, row lifecycle.Row) error {
		return &RefusedError{Trigger: t, Status: status, Permitted: lifecycle.Permitted(row), Conflict: conflict}
	}
	h := &fireHooks{tx: s, before: before, trigger: t, opts: o}
	sm := lifecycle.New(row, h)
	ctx := context.Background()
	ok, err := sm.CanFireCtx(ctx, t, o.Args)
	if err != nil {
		return model.Task{}, err
	}
	if !ok {
		return model.Task{}, refused(false, before.Status, row)
	}
	if err := sm.FireCtx(ctx, t, o.Args); err != nil {
		if h.conflict {
			// Read the row again so the caller sees what beat it. The error rolls the
			// transaction back, so none of this firing's side effects stay.
			cur, gerr := s.GetTask(id)
			if gerr != nil {
				return model.Task{}, gerr
			}
			return model.Task{}, refused(true, cur.Status, lifecycle.Row{Status: lifecycle.Status(cur.Status), PrevStatus: lifecycle.Status(cur.PrevStatus)})
		}
		return model.Task{}, err
	}
	return s.GetTask(id)
}

// fireHooks implements lifecycle.Hooks on the Store that inTx handed out (never the pool: the
// database has one connection, so a second query outside the transaction would deadlock).
type fireHooks struct {
	tx       *Store
	before   model.Task // the task as fire read it, before any hook ran
	trigger  lifecycle.Trigger
	opts     FireOpts
	conflict bool // set by SetStatus when the compare-and-set matched no row
}

// SetStatus is the mutator and the only SQL that writes tasks.status.
func (h *fireHooks) SetStatus(_ context.Context, from, to lifecycle.Status) error {
	res, err := h.tx.db.Exec(`UPDATE tasks SET status=? WHERE id=? AND status=?`, string(to), h.before.ID, string(from))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		h.conflict = true
		return ErrConflict
	}
	return nil
}

// OnHold records the lease. Entering the hold also remembers the status to go back to; a
// refresh of a task already on hold leaves prev_status alone.
func (h *fireHooks) OnHold(_ context.Context, lease time.Duration) error {
	until := h.tx.Now().Add(lease).UnixMilli()
	if h.before.Status == model.TaskStatusOnHold {
		_, err := h.tx.db.Exec(`UPDATE tasks SET hold_until=? WHERE id=?`, until, h.before.ID)
		return err
	}
	_, err := h.tx.db.Exec(`UPDATE tasks SET prev_status=?, hold_until=? WHERE id=?`, h.before.Status, until, h.before.ID)
	return err
}

func (h *fireHooks) OnExitHold(context.Context) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET prev_status='', hold_until=NULL WHERE id=?`, h.before.ID)
	return err
}

func (h *fireHooks) OnClaim(_ context.Context, a lifecycle.ClaimArgs) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET runner_machine=?, worktree_path=?, branch=?, tmux_session=?, started_at=? WHERE id=?`,
		a.RunnerMachine, a.WorktreePath, a.Branch, a.TmuxSession, h.tx.Now().UnixMilli(), h.before.ID)
	return err
}

// OnCompleting keeps the stored summary when the new one is empty, so retrying a failed merge
// does not erase the agent's handoff.
func (h *fireHooks) OnCompleting(_ context.Context, summary string) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET summary=COALESCE(NULLIF(?, ''), summary) WHERE id=?`, summary, h.before.ID)
	return err
}

func (h *fireHooks) OnNeedsReview(_ context.Context, errText string) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET error=? WHERE id=?`, errText, h.before.ID)
	return err
}

func (h *fireHooks) ClearError(context.Context) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET error='' WHERE id=?`, h.before.ID)
	return err
}

func (h *fireHooks) OnDone(context.Context) error {
	_, err := h.tx.db.Exec(`UPDATE tasks SET completed_at=COALESCE(completed_at, ?) WHERE id=?`, h.tx.Now().UnixMilli(), h.before.ID)
	return err
}

// OnCancelled re-wires the project's final task (it waits for everything not cancelled), and
// queues the agent's tmux session for a kill when the task was running (what DeleteTask does).
func (h *fireHooks) OnCancelled(context.Context) error {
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
```

- [ ] **Step 4: Run to see it pass**

```bash
gofmt -l internal/store; go vet ./internal/store/ && go test -race ./internal/store/ -run 'TestFire' -v 2>&1 | tail -30
```

Expected: PASS for all `TestFire*`. If `TestFireConflictRollsBackSideEffects` panics on the nil context, the real `SetStatus` is using `ctx`; it must not.

- [ ] **Step 5: Run the whole store suite to prove nothing else moved**

Run: `go test -race ./internal/store/`
Expected: PASS (nothing calls `fire` yet).

- [ ] **Step 6: Commit**

```bash
git add internal/store/fire.go internal/store/fire_test.go
git commit -m "store: Fire, the one writer of tasks.status, with compare-and-set and hooks"
```

### Task 5: Hold, release and lease expiry through `fire`

**Files:**
- Modify: `internal/store/hold.go`
- Test: `internal/store/hold_test.go` (existing, must keep passing), `internal/store/fire_test.go`

- [ ] **Step 1: Add the failing test**

Append to `internal/store/fire_test.go`:

```go
func TestHoldOfStartedTaskStillReturnsErrTaskStarted(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	if _, err := s.HoldTask(task.ID, 0); !errors.Is(err, ErrTaskStarted) {
		t.Fatalf("got %v", err)
	}
}

func TestReleaseOfTaskNotOnHoldIsUnchanged(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	out, err := s.ReleaseTask(task.ID)
	if err != nil || out.Status != "running" {
		t.Fatalf("%+v, %v", out, err)
	}
}
```

- [ ] **Step 2: Run, expecting the existing behaviour to pass already**

Run: `go test ./internal/store/ -run 'TestHoldOfStarted|TestReleaseOfTaskNot' -v`
Expected: PASS (both are behaviour to keep; they guard the rewrite).

- [ ] **Step 3: Rewrite `HoldTask`, `ReleaseTask`, `ReleaseExpiredHolds`; delete `release`**

Replace the bodies in `internal/store/hold.go`. Imports become `errors`, `fmt`, `time`, `claudio/internal/lifecycle`, `claudio/internal/model`.

```go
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
```

Keep the existing doc comments above each function. Delete the old `release` function and the other methods in the file that are not shown here (`ErrTaskStarted` and the apps-with-held-drafts query at `hold.go:99` stay only if still used: run `go build ./...` and delete what the compiler reports as unused, but keep `ErrTaskStarted`).

- [ ] **Step 4: Run the hold tests**

Run: `go vet ./internal/store/ && go test -race ./internal/store/ -run 'Hold|Release' -v 2>&1 | tail -20`
Expected: PASS, including the unchanged `hold_test.go` suite.

- [ ] **Step 5: Commit**

```bash
git add internal/store
git commit -m "store: hold, release and lease expiry fire triggers instead of writing status"
```

### Task 6: Claim, complete and merged through `fire`

**Files:**
- Modify: `internal/store/tasks.go` (`ClaimTask`, `CompleteTask`, `MarkMerged`)
- Test: `internal/store/fire_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/store/fire_test.go`:

```go
func TestClaimTaskLosesToRefusedAndReturnsCurrentTask(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "queued", "")
	req := model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-1"}
	if _, err := s.ClaimTask(task.ID, req); err != nil {
		t.Fatal(err)
	}
	got, err := s.ClaimTask(task.ID, req)
	if !errors.Is(err, ErrAlreadyClaimed) || got.Status != "running" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestCompleteTaskPicksTriggerFromStatusAndRefusesTheRest(t *testing.T) {
	s, _ := newStore(t)
	running := taskIn(t, s, "running", "")
	if out, err := s.CompleteTask(running.ID, "ok"); err != nil || out.Status != "completing" {
		t.Fatalf("%+v, %v", out, err)
	}
	review := taskIn(t, s, "needs_review", "")
	if out, err := s.CompleteTask(review.ID, ""); err != nil || out.Status != "completing" {
		t.Fatalf("%+v, %v", out, err)
	}
	draft := taskIn(t, s, "draft", "")
	if _, err := s.CompleteTask(draft.ID, ""); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("completing a draft must be refused, got %v", err)
	}
}

func TestMarkMergedPicksTriggerFromStatus(t *testing.T) {
	s, _ := newStore(t)
	cases := []struct {
		from string
		req  model.MergedRequest
		want string
	}{
		{"completing", model.MergedRequest{OK: true}, "done"},
		{"completing", model.MergedRequest{Error: "conflict"}, "needs_review"},
		{"running", model.MergedRequest{Error: "session gone"}, "needs_review"},
		{"queued", model.MergedRequest{Error: "no worktree"}, "needs_review"},
	}
	for _, c := range cases {
		task := taskIn(t, s, c.from, "")
		out, err := s.MarkMerged(task.ID, c.req)
		if err != nil || out.Status != c.want || (!c.req.OK && out.Error != c.req.Error) {
			t.Fatalf("%s %+v: %+v, %v", c.from, c.req, out, err)
		}
	}
	draft := taskIn(t, s, "draft", "")
	if _, err := s.MarkMerged(draft.ID, model.MergedRequest{OK: true}); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("merging a draft must be refused, got %v", err)
	}
	done := taskIn(t, s, "done", "")
	if _, err := s.MarkMerged(done.ID, model.MergedRequest{Error: "late"}); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("a late failure on a done task must be refused, got %v", err)
	}
}
```

- [ ] **Step 2: Run to see the new behaviour fail**

Run: `go test ./internal/store/ -run 'TestCompleteTaskPicks|TestMarkMergedPicks' 2>&1 | tail -8`
Expected: FAIL (the old code silently succeeds from any status).

- [ ] **Step 3: Replace the three functions in `internal/store/tasks.go`**

Add `"claudio/internal/lifecycle"` to the imports.

```go
// ClaimTask atomically transitions a queued task to running. A task that is not queued (a
// runner lost the race, or the user moved it) comes back with ErrAlreadyClaimed.
func (s *Store) ClaimTask(id int64, req model.ClaimRequest) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		out, err = tx.fire(id, lifecycle.Claim, FireOpts{Actor: lifecycle.ActorRunner,
			Args: lifecycle.Args{Claim: lifecycle.ClaimArgs(req)}})
		if errors.Is(err, ErrTransitionRefused) {
			if out, err = tx.GetTask(id); err != nil {
				return err
			}
			return ErrAlreadyClaimed
		}
		return err
	})
	return out, err
}

// CompleteTask fires complete on a running task, or retry_merge on a needs_review one, with an
// optional handoff summary. An empty summary keeps the stored one. A task in any other status
// is refused (ErrTransitionRefused), no longer a silent no-op.
func (s *Store) CompleteTask(id int64, summary string) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetTask(id)
		if err != nil {
			return err
		}
		trig := lifecycle.Complete
		if cur.Status == model.TaskStatusNeedsReview {
			trig = lifecycle.RetryMerge
		}
		out, err = tx.fire(id, trig, FireOpts{Actor: lifecycle.ActorAgent, Args: lifecycle.Args{Summary: summary}})
		return err
	})
	return out, err
}

// MarkMerged fires merged (ok), or the failure trigger that fits the task's status: merge_failed
// from completing, session_lost from running, launch_failed from queued. Any other status is
// refused.
func (s *Store) MarkMerged(id int64, req model.MergedRequest) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetTask(id)
		if err != nil {
			return err
		}
		trig := lifecycle.Merged
		if !req.OK {
			switch cur.Status {
			case model.TaskStatusRunning:
				trig = lifecycle.SessionLost
			case model.TaskStatusQueued:
				trig = lifecycle.LaunchFailed
			default:
				trig = lifecycle.MergeFailed
			}
		}
		out, err = tx.fire(id, trig, FireOpts{Actor: lifecycle.ActorRunner, Args: lifecycle.Args{Error: req.Error}})
		return err
	})
	return out, err
}
```

- [ ] **Step 4: Run the store suite**

Run: `go vet ./internal/store/ && go test -race ./internal/store/ 2>&1 | tail -20`
Expected: the new tests PASS. If an older test fails because it completed or merged from a wrong status, it asserted the old permissive behaviour: fix the test's setup (put the task in the right status with `setStatus`) and say why in the commit message.

- [ ] **Step 5: Commit**

```bash
git add internal/store
git commit -m "store: claim, complete and merged fire triggers; a wrong-status call is refused, not a silent write"
```

### Task 7: PATCH status, projects, drafts, reviews and passes through `fire`

**Files:**
- Modify: `internal/store/tasks.go` (`UpdateTask`, `updateTask`, `insertTask`, `settleDrafts`, `DeleteTask` untouched in this task)
- Modify: `internal/store/projects.go` (`ApproveProject`, `cancelReplaced`, `adoptEdgeProject`)
- Modify: `internal/store/review_decide.go`
- Test: `internal/store/fire_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/store/fire_test.go`:

```go
func ptr[T any](v T) *T { return &v }

func TestUpdateTaskStatusMapsToTriggers(t *testing.T) {
	s, _ := newStore(t)
	cases := []struct{ from, to, want string }{
		{"draft", "queued", "queued"},
		{"queued", "draft", "draft"},
		{"draft", "cancelled", "cancelled"},
		{"needs_review", "done", "done"},
		{"queued", "queued", "queued"}, // the same status is a no-op (plan decision P1)
	}
	for _, c := range cases {
		task := taskIn(t, s, c.from, "")
		out, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: ptr(c.to)})
		if err != nil || out.Status != c.want {
			t.Fatalf("%s -> %s: %+v, %v", c.from, c.to, out, err)
		}
	}
}

func TestUpdateTaskRefusesWhatThePatchMappingForbids(t *testing.T) {
	s, _ := newStore(t)
	cases := []struct{ from, to string }{
		{"cancelled", "queued"}, // no un-cancel
		{"done", "queued"},      // no reopening done
		{"running", "draft"},
		{"draft", "needs_review"}, // no trigger targets needs_review from the app
	}
	for _, c := range cases {
		task := taskIn(t, s, c.from, "")
		if _, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: ptr(c.to)}); !errors.Is(err, ErrTransitionRefused) {
			t.Fatalf("%s -> %s: got %v", c.from, c.to, err)
		}
		if got, _ := s.GetTask(task.ID); got.Status != c.from {
			t.Fatalf("%s -> %s changed the status to %s", c.from, c.to, got.Status)
		}
	}
	task := taskIn(t, s, "draft", "")
	if _, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: ptr("bogus")}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("got %v", err)
	}
}

func TestUpdateTaskSavesTitleAndFiresInOneTransaction(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	// The title is saved first; the refused status then rolls the title back with it.
	if _, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Title: ptr("new"), Status: ptr("draft")}); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("got %v", err)
	}
	if got, _ := s.GetTask(task.ID); got.Title == "new" {
		t.Fatal("title must roll back with the refused status")
	}
}

func TestReviewApprovalIgnoresAHeldDraft(t *testing.T) {
	// Plan decision P3: only a task whose status is exactly draft is approved by a review.
	s, _ := newStore(t)
	held := taskIn(t, s, "on_hold", "draft")
	tx := func(fn func(*Store) error) error { return s.inTx(fn) }
	if err := tx(func(tx *Store) error { return tx.approveForReview(held.ID) }); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(held.ID); got.Status != "on_hold" {
		t.Fatalf("a held draft stays held, got %s", got.Status)
	}
	draft := taskIn(t, s, "draft", "")
	if err := tx(func(tx *Store) error { return tx.approveForReview(draft.ID) }); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(draft.ID); got.Status != "queued" {
		t.Fatalf("got %s", got.Status)
	}
}

func TestApproveProjectQueuesDraftsAndKeepsHeldDraftsHeld(t *testing.T) {
	s, _ := newStore(t)
	proj, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "p"})
	if err != nil {
		t.Fatal(err)
	}
	a := taskIn(t, s, "draft", "")
	b := taskIn(t, s, "on_hold", "draft")
	for _, id := range []int64{a.ID, b.ID} {
		if _, err := s.db.Exec(`UPDATE tasks SET project_id=? WHERE id=?`, proj.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	res, err := s.ApproveProject(proj.ID)
	if err != nil || len(res.Tasks) != 1 || res.Tasks[0].ID != a.ID || res.Tasks[0].Status != "queued" {
		t.Fatalf("%+v, %v", res, err)
	}
	if got, _ := s.GetTask(b.ID); got.Status != "on_hold" || got.PrevStatus != "queued" {
		t.Fatalf("a held draft stays held and goes back to queued: %+v", got)
	}
}
```

`approveForReview` is the small helper this task adds to `review_decide.go` (Step 4); `CreateProject`'s request type name must be checked with `grep -n "func (s \*Store) CreateProject" internal/store/projects.go` and the test adjusted to its real signature.

- [ ] **Step 2: Run to see them fail**

Run: `go test ./internal/store/ -run 'TestUpdateTaskStatusMaps|TestUpdateTaskRefuses|TestReviewApprovalIgnores|TestApproveProjectQueues' 2>&1 | head`
Expected: FAIL to compile (`approveForReview` undefined).

- [ ] **Step 3: Rewrite `updateTask` in `internal/store/tasks.go`**

New signature drops `wire`. Callers: `UpdateTask` (this file), and the two in `projects.go` that Step 4 removes.

```go
// UpdateTask edits title and prompt, and maps a status to a trigger (the PATCH mapping of the
// spec, kept until the legacy route is deleted). Title, prompt and trigger commit together.
func (s *Store) UpdateTask(id int64, req model.UpdateTaskRequest) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		out, err = tx.updateTask(id, req)
		return err
	})
	return out, err
}

// triggerForStatus is the PATCH mapping: the trigger that moves a task to status. A status
// that is valid but has no trigger from the app (needs_review) is refused.
func triggerForStatus(status string) (lifecycle.Trigger, error) {
	switch status {
	case model.TaskStatusQueued:
		return lifecycle.Approve, nil
	case model.TaskStatusDraft:
		return lifecycle.MoveToDraft, nil
	case model.TaskStatusCancelled:
		return lifecycle.Cancel, nil
	case model.TaskStatusDone:
		return lifecycle.Resolve, nil
	case model.TaskStatusNeedsReview:
		return "", fmt.Errorf("%w: no trigger moves a task to needs_review from the app", ErrTransitionRefused)
	}
	return "", fmt.Errorf("%w: invalid status %q", ErrInvalidTask, status)
}

func (s *Store) updateTask(id int64, req model.UpdateTaskRequest) (model.Task, error) {
	cur, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, err
	}
	title, prompt := cur.Title, cur.Prompt
	if req.Title != nil {
		title = strings.TrimSpace(*req.Title)
	}
	if req.Prompt != nil {
		prompt = strings.TrimSpace(*req.Prompt)
	}
	var trig lifecycle.Trigger
	if req.Status != nil && *req.Status != cur.Status { // the same status is a no-op (plan decision P1)
		if trig, err = triggerForStatus(*req.Status); err != nil {
			return model.Task{}, err
		}
	} else if req.Status != nil {
		if _, err := triggerForStatus(*req.Status); err != nil && !errors.Is(err, ErrTransitionRefused) {
			return model.Task{}, err // an invalid status is still invalid
		}
	}
	if _, err := s.db.Exec(`UPDATE tasks SET title=?, prompt=? WHERE id=?`, title, prompt, id); err != nil {
		return model.Task{}, err
	}
	if trig == "" {
		return s.GetTask(id)
	}
	return s.fire(id, trig, FireOpts{Actor: lifecycle.ActorUser})
}
```

Also change `insertTask` so a caller can pick the first status (decision D4, used by the review revision task). Split it: the existing function keeps its signature and body up to the status computation, then calls a new function.

```go
func (s *Store) insertTask(req model.CreateTaskRequest, needsOrchestrator bool) (model.Task, error) {
	return s.insertTaskWithStatus(req, needsOrchestrator, "")
}

// insertTaskWithStatus is insertTask with the first status chosen by the caller; "" means the
// default (draft, or queued for a placed task in an approved project).
func (s *Store) insertTaskWithStatus(req model.CreateTaskRequest, needsOrchestrator bool, first string) (model.Task, error) {
	// ... the existing body of insertTask, unchanged, down to
	//     status := model.TaskStatusDraft
	//     if req.ProjectID != nil && !needsOrchestrator { ... }
	// then, right before `now := s.Now().UnixMilli()`:
	if first != "" {
		status = first
	}
	// ... the rest unchanged (INSERT INTO tasks ...)
}
```

Rewrite `settleDrafts`' first branch (`errText == ""`): select the ids, then fire.

```go
	if errText == "" {
		// A pass placed and wired these drafts: those in an approved project are approved with it.
		rows, err := s.db.Query(`SELECT id FROM tasks`+where+
			` AND project_id IN (SELECT id FROM projects WHERE approved=1) ORDER BY id ASC`, args...)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := s.fire(id, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorOrchestrator, NoWire: true}); err != nil {
				return err
			}
		}
	}
```

The next statement in `settleDrafts` (`UPDATE tasks SET orchestrator_needed=0, orchestrator_error=?`) stays: it is not a status write. The `orchestrator_needed=0` and `orchestrator_error=''` that the old queued UPDATE also set are covered by it (same `where`; the errText is empty in this branch).

- [ ] **Step 4: Rewrite the callers in `projects.go` and `review_decide.go`**

`ApproveProject` (`projects.go`): replace the `updateTask` call.

```go
		out.Tasks = []model.Task{}
		for _, d := range drafts {
			t, err := tx.fire(d.ID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorUser})
			if err != nil {
				return err
			}
			out.Tasks = append(out.Tasks, t)
		}
```

Delete the `queued := model.TaskStatusQueued` line. The `UPDATE tasks SET prev_status='queued' ...` data update above it stays (not a status write, no history).

`cancelReplaced` (`projects.go`):

```go
func (p *pass) cancelReplaced() error {
	if p.replaced.ProjectID != nil {
		p.rewire = append(p.rewire, *p.replaced.ProjectID)
	}
	_, err := p.s.fire(p.replaced.ID, lifecycle.Cancel, FireOpts{Actor: lifecycle.ActorOrchestrator, NoWire: true})
	return err
}
```

`adoptEdgeProject` (`projects.go` near line 1032): the project is set by a plain UPDATE, then a draft is approved through `fire`.

```go
	if _, err := s.db.Exec(`UPDATE tasks SET project_id=? WHERE id=? AND project_id IS NULL`, projectID, taskID); err != nil {
		return nil, err
	}
	if t.Status == model.TaskStatusDraft && !t.OrchestratorNeeded {
		approved, err := s.projectApproved(projectID)
		if err != nil {
			return nil, err
		}
		if approved {
			if _, err := s.fire(taskID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorUser}); err != nil {
				return nil, err
			}
		}
	}
	return &projectID, nil
```

Delete the old `status := t.Status` block above it.

`review_decide.go`: add the helper and use it; and insert the revision task as queued.

```go
// approveForReview queues the review's task when it is exactly a draft. A held draft, or a
// task that already left draft, is left as it is: the decision is recorded either way.
func (s *Store) approveForReview(taskID int64) error {
	t, err := s.GetTask(taskID)
	if err != nil || t.Status != model.TaskStatusDraft {
		return err
	}
	_, err = s.fire(taskID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorUser})
	return err
}
```

In the approved case replace the `UPDATE tasks SET status=? WHERE id=? AND status=?` block with:

```go
				if err := tx.approveForReview(*r.TaskID); err != nil {
					return err
				}
```

In the changes-requested case replace `insertTask` plus the follow-up `UPDATE tasks SET status=?, orchestrator_needed=0` with:

```go
			// Straight to queued, bypassing the orchestrator (spec D2/D4): not a transition.
			task, err := tx.insertTaskWithStatus(req, false, model.TaskStatusQueued)
			if err != nil {
				return err
			}
```

`insertTask(req, false)` already stores `orchestrator_needed=0` (its `needsOrchestrator` argument), which is why the old second UPDATE can go.

Add `"claudio/internal/lifecycle"` to the imports of `projects.go`, `review_decide.go` and `tasks.go` where missing.

- [ ] **Step 5: Run the suite and fix tests that asserted the old behaviour**

Run: `go vet ./... && go test -race ./... 2>&1 | tail -40`
Expected: the new tests PASS. Failing older tests are the ones that PATCHed `cancelled`→`queued` or a similar un-cancel; there is one such rule, "un-cancelling a deploy task", whose test (`grep -rn "already has a deploy task" internal/store/*_test.go`) must be changed to expect `ErrTransitionRefused`. Update each with the reason in the commit message. Do not edit a test that fails for any other reason: investigate it first.

- [ ] **Step 6: Commit**

```bash
git add internal/store
git commit -m "store: PATCH status, approve, passes and review decisions fire triggers; un-cancel and reopen are gone"
```

### Task 8: Existing API routes map the new refusals to 409

**Files:**
- Modify: `internal/api/tasks.go`
- Test: `internal/api/tasks_refusal_test.go` (create)

The legacy routes call the store functions rewritten above, so a refused transition now reaches them as an error. Phase 2 owns the rest of the API; this task only keeps these routes from answering 500.

- [ ] **Step 1: Write the failing test**

Create `internal/api/tasks_refusal_test.go`:

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/model"
)

func newTask(t *testing.T, srv string) model.Task {
	t.Helper()
	resp := post(t, srv+"/api/tasks", model.CreateTaskRequest{App: "claudio", Prompt: "x"})
	defer resp.Body.Close()
	var task model.Task
	if err := json.NewDecoder(resp.Body).Decode(&task); err != nil || resp.StatusCode != 200 {
		t.Fatalf("create: %d %v", resp.StatusCode, err)
	}
	return task
}

func TestRefusedTransitionsAnswer409OnTheLegacyRoutes(t *testing.T) {
	srv := newServer(t)
	task := newTask(t, srv.URL) // a draft

	resp := post(t, fmt.Sprintf("%s/api/tasks/%d/complete", srv.URL, task.ID), model.CompleteRequest{Summary: "x"})
	resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("/complete on a draft: %d", resp.StatusCode)
	}
	resp = post(t, fmt.Sprintf("%s/api/tasks/%d/merged", srv.URL, task.ID), model.MergedRequest{OK: true})
	resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("/merged on a draft: %d", resp.StatusCode)
	}

	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), strings.NewReader(`{"status":"needs_review"}`))
	req.Header.Set("Content-Type", "application/json")
	patch, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	patch.Body.Close()
	if patch.StatusCode != 409 {
		t.Fatalf("PATCH needs_review: %d", patch.StatusCode)
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/api/ -run TestRefusedTransitions -v`
Expected: FAIL (500 instead of 409).

- [ ] **Step 3: Add the mapping**

In `internal/api/tasks.go`, in `updateTask`, `completeTask` and `markMerged`, add this case before the `err != nil` case of each `switch`:

```go
	case errors.Is(err, store.ErrTransitionRefused):
		writeErr(w, 409, err.Error())
```

`holdTask`, `claimTask` and `releaseTask` already keep their old mapping through `ErrTaskStarted` and `ErrAlreadyClaimed`.

- [ ] **Step 4: Run, then the full suite**

Run: `go vet ./... && go test -race ./... 2>&1 | tail -20`
Expected: PASS. Tests in `internal/api` that expected `/complete` or `/merged` to answer 200 from a wrong status asserted the old behaviour: fix their setup (put the task in the right status through the store) and note it in the commit.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "api: a refused transition on the existing routes answers 409, not 500"
```

### Task 9: The stray-write test

**Files:**
- Create: `internal/store/stray_writes_test.go`

- [ ] **Step 1: Write the test**

```go
package store

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// writesStatus matches an UPDATE of the tasks table that sets its status column. A word
// boundary keeps prev_status and approval_status out; the lazy gap stays inside one statement.
var writesStatus = regexp.MustCompile("(?is)UPDATE\\s+tasks\\s+SET\\b[^`;]*?(?:^|[\\s,])status\\s*=")

func TestOnlyFireWritesTaskStatus(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "fire.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := writesStatus.FindString(string(src)); m != "" {
			t.Errorf("%s writes tasks.status outside fire.go: %q", f, m)
		}
		if f != "tasks.go" && strings.Contains(string(src), "INSERT INTO tasks") {
			t.Errorf("%s inserts into tasks; only insertTask in tasks.go may", f)
		}
	}
}
```

- [ ] **Step 2: Run it**

Run: `go test ./internal/store/ -run TestOnlyFireWritesTaskStatus -v`
Expected: PASS. If it reports a file, that is a status write Tasks 5 to 7 missed: move it to `fire`. If it reports a false positive (for example `SET title=?, status=?` in another table's statement), the regex matched across a statement boundary: tighten the `[^`;]*?` gap, do not add an allow-list entry. To prove the test works, temporarily add `// UPDATE tasks SET status='x'` inside a Go string in `hold.go`, see it fail, then remove it.

- [ ] **Step 3: Run the full gate and commit**

```bash
go vet ./... && go test -race ./... && ./.claudio/check
git add internal/store/stray_writes_test.go
git commit -m "store: a test that fails when SQL writes tasks.status outside fire"
```

Expected: all PASS. `./.claudio/check` also runs repo scripts and Swift tests where available; if it fails for a reason unrelated to this change (for example no Swift toolchain), say so in the final summary and do not skip the Go checks.

---

## Phase 4: the history table

### Task 10: `task_transitions` and a row per status change

**Files:**
- Create: `internal/store/transitions.go`
- Modify: `internal/store/tasks.go` (`migrateTasks`), `internal/store/fire.go` (`SetStatus`)
- Test: `internal/store/transitions_test.go` (create)

- [ ] **Step 1: Write the failing tests**

Create `internal/store/transitions_test.go`:

```go
package store

import (
	"testing"
	"time"

	"claudio/internal/lifecycle"
)

type historyRow struct {
	trigger, from, to, actor, detail string
}

func history(t *testing.T, s *Store, id int64) []historyRow {
	t.Helper()
	rows, err := s.db.Query(`SELECT "trigger", from_status, to_status, actor, detail FROM task_transitions WHERE task_id=? ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []historyRow
	for rows.Next() {
		var r historyRow
		if err := rows.Scan(&r.trigger, &r.from, &r.to, &r.actor, &r.detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestEveryStatusChangeWritesOneHistoryRow(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "queued", "")
	steps := []struct {
		trig  lifecycle.Trigger
		actor string
		args  lifecycle.Args
		want  historyRow
	}{
		{lifecycle.Claim, "runner", lifecycle.Args{Claim: lifecycle.ClaimArgs{RunnerMachine: "pc", TmuxSession: "c"}}, historyRow{"claim", "queued", "running", "runner", ""}},
		{lifecycle.SessionLost, "reaper", lifecycle.Args{Error: "tmux gone"}, historyRow{"session_lost", "running", "needs_review", "reaper", "tmux gone"}},
		{lifecycle.RetryMerge, "user", lifecycle.Args{}, historyRow{"retry_merge", "needs_review", "completing", "user", ""}},
		{lifecycle.MergeFailed, "runner", lifecycle.Args{Error: "conflict"}, historyRow{"merge_failed", "completing", "needs_review", "runner", "conflict"}},
		{lifecycle.Resolve, "user", lifecycle.Args{}, historyRow{"resolve", "needs_review", "done", "user", ""}},
	}
	for i, st := range steps {
		if _, err := s.Fire(task.ID, st.trig, FireOpts{Actor: st.actor, Args: st.args}); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		got := history(t, s, task.ID)
		if len(got) != i+1 || got[i] != st.want {
			t.Fatalf("step %d: history = %+v, want last %+v", i, got, st.want)
		}
	}
}

func TestRefusedAndRolledBackFiringsWriteNoRow(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "running", "")
	if _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{}); err == nil {
		t.Fatal("expected a refusal")
	}
	if h := history(t, s, task.ID); len(h) != 0 {
		t.Fatalf("a refused trigger wrote %+v", h)
	}
}

func TestHoldRefreshApproveProjectRewriteAndCreationWriteNoRow(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if h := history(t, s, task.ID); len(h) != 0 {
		t.Fatalf("creation wrote %+v", h)
	}
	if _, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{Args: lifecycle.Args{Lease: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fire(task.ID, lifecycle.Hold, FireOpts{Args: lifecycle.Args{Lease: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	if h := history(t, s, task.ID); len(h) != 1 || h[0].trigger != "hold" {
		t.Fatalf("one row for the hold, none for the lease refresh: %+v", h)
	}
}

func TestExpiredHoldWritesAReleaseRowBySystem(t *testing.T) {
	s, now := newStore(t)
	task := taskIn(t, s, "queued", "")
	if _, err := s.HoldTask(task.ID, time.Minute); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Minute)
	if out, err := s.ReleaseExpiredHolds(); err != nil || len(out) != 1 {
		t.Fatalf("%+v, %v", out, err)
	}
	h := history(t, s, task.ID)
	if len(h) != 2 || h[1] != (historyRow{"release", "on_hold", "queued", "system", ""}) {
		t.Fatalf("%+v", h)
	}
}

func TestDeleteTaskRemovesItsHistory(t *testing.T) {
	s, _ := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTask(task.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM task_transitions WHERE task_id=?`, task.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestListTransitionsOldestFirst(t *testing.T) {
	s, now := newStore(t)
	task := taskIn(t, s, "draft", "")
	if _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{Actor: "user"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	if _, err := s.Fire(task.ID, lifecycle.Cancel, FireOpts{Actor: "user"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTransitions(task.ID)
	if err != nil || len(got) != 2 || got[0].Trigger != "approve" || got[1].Trigger != "cancel" ||
		got[0].TaskID != task.ID || !got[1].CreatedAt.After(got[0].CreatedAt) {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := s.ListTransitions(999); err == nil {
		t.Fatal("an unknown task must be ErrNotFound")
	}
}
```

- [ ] **Step 2: Run to see them fail**

Run: `go test ./internal/store/ -run 'History|Transitions|WritesNoRow|WritesAReleaseRow' 2>&1 | head -5`
Expected: FAIL to compile (`ListTransitions` undefined) or `no such table: task_transitions`.

- [ ] **Step 3: Add the model type**

In `internal/model/model.go`, after `MergedRequest`:

```go
// TaskTransition is one row of a task's status history: what fired, from and to which status,
// who declared it, and the cause (the error text of merge_failed, session_lost, launch_failed).
type TaskTransition struct {
	ID         int64     `json:"id"`
	TaskID     int64     `json:"task_id"`
	Trigger    string    `json:"trigger"`
	FromStatus string    `json:"from_status"`
	ToStatus   string    `json:"to_status"`
	Actor      string    `json:"actor"`
	Detail     string    `json:"detail"`
	CreatedAt  time.Time `json:"created_at"`
}
```

- [ ] **Step 4: Create `internal/store/transitions.go`**

```go
package store

import (
	"time"

	"claudio/internal/model"
)

// transitionSchema is the status history. created_at is Unix milliseconds, like every other
// timestamp here. "trigger" is quoted because TRIGGER is an SQL keyword. detail keeps the
// error text of merge_failed, session_lost and launch_failed, so the cause survives a later
// retry_merge that clears tasks.error.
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
```

- [ ] **Step 5: Run the migration from `migrateTasks`, and write the row from `SetStatus`**

In `internal/store/tasks.go`, in `migrateTasks`, after the `projectSchema` Exec:

```go
	if _, err := s.db.Exec(transitionSchema); err != nil {
		return fmt.Errorf("transition schema: %w", err)
	}
```

In `internal/store/fire.go`, replace the tail of `SetStatus` (after the conflict check) with the insert:

```go
	if n, _ := res.RowsAffected(); n == 0 {
		h.conflict = true
		return ErrConflict
	}
	// The history row commits with the status change; a later hook error rolls both back.
	_, err = h.tx.db.Exec(`INSERT INTO task_transitions(task_id, "trigger", from_status, to_status, actor, detail, created_at)
		VALUES(?,?,?,?,?,?,?)`, h.before.ID, string(h.trigger), string(from), string(to), h.opts.Actor, h.opts.Args.Error, h.tx.Now().UnixMilli())
	return err
```

The internal `hold` on `on_hold` never reaches `SetStatus`, so it writes no row. `ApproveProject`'s `prev_status` rewrite and task creation are plain statements and write none either.

In `DeleteTask` (`tasks.go`), before `DELETE FROM tasks`:

```go
	if _, err := tx.Exec(`DELETE FROM task_transitions WHERE task_id=?`, id); err != nil {
		return model.Task{}, err
	}
```

(With `foreign_keys(1)` the later `DELETE FROM tasks` would fail without this, so the order matters.)

- [ ] **Step 6: Run the tests**

Run: `gofmt -l internal; go vet ./... && go test -race ./internal/store/ 2>&1 | tail -20`
Expected: PASS, including the new history tests, `TestOnlyFireWritesTaskStatus`, and the hold, project and review suites. If `task_transitions` rows appear with `actor=""`, `fire` is not defaulting the actor: check the `o.Actor == ""` line in `fire`.

- [ ] **Step 7: Commit**

```bash
git add internal/model internal/store
git commit -m "store: task_transitions history, one row per status change, written in the same transaction"
```

### Task 11: `GET /api/tasks/{id}/transitions`

**Files:**
- Modify: `internal/api/api.go`, `internal/api/tasks.go`
- Test: `internal/api/transitions_test.go` (create)

- [ ] **Step 1: Write the failing test**

Create `internal/api/transitions_test.go`:

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"claudio/internal/model"
)

func TestGetTransitionsListsHistoryOldestFirst(t *testing.T) {
	srv := newServer(t)
	task := newTask(t, srv.URL) // draft

	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), bytesBody(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("patch: %v %v", resp, err)
	}

	resp, err := http.Get(fmt.Sprintf("%s/api/tasks/%d/transitions", srv.URL, task.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got []model.TaskTransition
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != 200 {
		t.Fatalf("%d %v", resp.StatusCode, err)
	}
	if len(got) != 1 || got[0].Trigger != "approve" || got[0].FromStatus != "draft" || got[0].ToStatus != "queued" {
		t.Fatalf("%+v", got)
	}

	missing, err := http.Get(srv.URL + "/api/tasks/999/transitions")
	if err != nil {
		t.Fatal(err)
	}
	missing.Body.Close()
	if missing.StatusCode != 404 {
		t.Fatalf("missing task: %d", missing.StatusCode)
	}
}
```

Add the small helper to the same file (the package has no such helper yet; `grep -n "func bytesBody" internal/api/*_test.go` first and skip if it exists):

```go
func bytesBody(s string) *strings.Reader { return strings.NewReader(s) }
```

and add `"strings"` to the imports.

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/api/ -run TestGetTransitions -v`
Expected: FAIL (404 from the mux for the missing route, or a decode error).

- [ ] **Step 3: Add the route and handler**

In `internal/api/api.go`, next to the other task routes:

```go
	mux.HandleFunc("GET /api/tasks/{id}/transitions", s.listTransitions)
```

In `internal/api/tasks.go`:

```go
// listTransitions serves GET /api/tasks/{id}/transitions: the task's status history, oldest
// first. For debugging; nothing in the app calls it.
func (s *Server) listTransitions(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	out, err := s.Store.ListTransitions(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, out)
	}
}
```

- [ ] **Step 4: Run, then the whole gate**

```bash
go vet ./... && go test -race ./... && ./.claudio/check
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "api: GET /api/tasks/{id}/transitions, the task's status history for debugging"
```

### Task 12: Final verification

- [ ] **Step 1: Prove no status write is left outside `fire`**

```bash
grep -rnE "UPDATE tasks SET[^\`]*[ ,]status ?=" internal --include=*.go | grep -v _test.go
```

Expected: only `internal/store/fire.go` in the output. (`TestOnlyFireWritesTaskStatus` is the enforced version of this.)

- [ ] **Step 2: Check the callers table of spec section 4 one by one**

Confirm each of these now ends in `fire`: `HoldTask`, `ReleaseTask`, `ReleaseExpiredHolds`, `ClaimTask`, `CompleteTask`, `MarkMerged`, `settleDrafts`, `ApproveProject`, the review decision, `adoptEdgeProject`, `cancelReplaced`, and `updateTask`. Confirm the review revision task and task creation do not fire. Run `grep -rn "\.fire(\|\.Fire(" internal --include=*.go | grep -v _test.go`.

- [ ] **Step 3: Full gate and a clean tree**

```bash
go vet ./... && go test -race ./... && ./.claudio/check
git status --short
```

Expected: all PASS and `git status --short` prints nothing. Do not merge, push or deploy; the iOS app is unchanged by this plan, so there is nothing to deploy.

---

## Self-review

**Spec coverage.** Section 3 (states, table, guards, button order, diagram): Tasks 1 to 3. Section 4 (accessor, mutator, hooks table, `fire`, `FireOpts`, error kinds, callers table, stray-write test): Tasks 2, 4 to 9. Section 6 (table, rules, `detail`, read path): Tasks 10, 11. Section 7 (hold, refresh, release, `PermitDynamic`, expiry, D2 from-hold triggers, `ApproveProject` rewrite): Tasks 2, 4, 5, 7. Phase 1 "behaviour change: refused PATCH/complete/merged now error" is Tasks 6 to 8. Phase 4 items (migration, `SetStatus` row with actor and detail, `DeleteTask` cleanup, GET route, one-row-per-change tests): Tasks 10, 11. Hook table rows all covered in `fireHooks`: `OnHold`, `OnExitHold`, `OnReleased`, `OnClaim`, `OnCompleting`, `OnNeedsReview`, `ClearError`, `OnDone`, `OnCancelled` (D3 kill row included).

**Known gaps, on purpose.** The legacy `/release` no-op is kept by `ReleaseTask`; the new route's 409 is phase 2. `NoWire` is honoured by `OnCancelled`; no other trigger wires. The race test in Task 4 covers `session_lost` against `complete`; a true compare-and-set loss is covered by calling the mutator directly, since `SetMaxOpenConns(1)` serialises transactions.

**Placeholder scan.** No TBDs. The two spots where a name must be checked against the repo are called out with the command to run (`CreateProject`'s request type in Task 7 Step 1, `bytesBody` in Task 11 Step 1).

**Type consistency.** `lifecycle.Args{Lease, Summary, Error, Claim}`, `lifecycle.ClaimArgs`, `lifecycle.Row{Status, PrevStatus}`, `FireOpts{Actor, Args, NoWire}`, `RefusedError{Trigger, Status, Permitted, Conflict}`, `store.Fire`/`fire`, `ListTransitions`, `model.TaskTransition` are used with the same names in every task. `updateTask` has the signature `(id, req)` from Task 7 on; its three old callers are all rewritten in that task.
