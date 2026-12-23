# Task State Machine (qmuntal/stateless) — Design

Date: 2026-12-23 · Status: proposed · Task: #410 (follows #327) · Source:
[`docs/state-machine-alternatives.md`](../../state-machine-alternatives.md) v4

## 1. Summary

Task statuses are written today from a dozen places: a PATCH that accepts any of five targets
from any status, `HoldTask`/`ReleaseTask`, `ClaimTask`, `CompleteTask`, `MarkMerged` (no source
check), `settleDrafts`, `ApproveProject`, the review decision, `adoptEdgeProject` and the
orchestrator's `replace_task_id`. The iOS app keeps its own copy of which buttons each status
gets. This spec replaces all of it with one transition table built with
[`qmuntal/stateless`](https://github.com/qmuntal/stateless) in a new `internal/lifecycle`
package, wired to the `tasks` row through stateless's external storage. Every status change
becomes a named trigger, fired in one SQLite transaction that also writes a `task_transitions`
history row. The API exposes `POST /api/tasks/{id}/transitions/{trigger}`, and every task the
server sends carries the actions the app may offer, so the iOS app only renders them.

The decisions already taken in the alternatives document (v2 and v3 reviews) are inputs here, not
open questions:

- The library is `qmuntal/stateless`, on the server only. No Swift state machine library.
- All lifecycle logic lives on the server; the iOS app renders what the server sends.
- Status changes go only through `POST /api/tasks/{id}/transitions/{trigger}`. PATCH takes title
  and prompt only.
- Every transition is recorded in a `task_transitions` table.
- There is no forced-jump or repair command.
- The trigger name is the only wording (API, button, CLI, history, pushes). Display changes only
  the formatting: underscores become spaces and the first letter is capitalized.
- `needs_review` is one status; its cause goes in `error`, and the history keeps the trigger.
- Of the odd transitions, only `running → cancelled` stays. Nothing leaves `cancelled` or `done`.

Decisions this spec takes on its own (the simplest option, each listed again in §13 so a reviewer
can overturn it):

- **D1.** `refresh_hold` is folded into `hold`. `hold` on an `on_hold` task is a stateless
  internal transition that only moves the lease. It matches today's `HoldTask`, and the app does
  not have to choose between two triggers.
- **D2.** A held task offers the buttons of the status it will be released to. `approve`,
  `move_to_draft` and `cancel` are also permitted from `on_hold`, guarded on `prev_status`.
  Today a held draft shows Approve on the edit screen, which is exactly when the hold is active.
- **D3.** A cancelled running task's agent is stopped through the existing `session_kills` queue
  (what `DeleteTask` already uses), as an entry action of `cancelled`. The reaper is not
  changed for this.
- **D4.** Creating a task is not a transition and writes no history row. The review's revision
  task is inserted as `queued` directly instead of insert-then-UPDATE.
- **D5.** The app's **Complete** button sends no summary. The summary field on today's
  "Mark Done" goes away: a summary is the agent's handoff, and a per-trigger input field would
  be per-trigger logic in the app.
- **D6.** `actor` is declared by the caller and used for history only. It is not
  authorization: the API has one bearer token and one user.
- **D7.** The legacy routes (`/claim`, `/complete`, `/merged`, `/hold`, `/release`, PATCH
  `status`) become thin wrappers over `fire` during the migration and are deleted in the cutover
  phase.

## 2. Goals and non-goals

### Goals

1. One transition table in Go (`internal/lifecycle`), the only place that says which status a
   trigger may leave and enter.
2. Every write of `tasks.status` goes through `store.fire`. No other SQL writes the column, except
   the `INSERT` that creates a task.
3. Race safety as good as today's: a compare-and-set `UPDATE … WHERE id=? AND status=?` inside
   the store's `inTx`, so a reaper, a runner and the app cannot overwrite each other.
4. A refused transition is an error the caller sees: **409** with the permitted triggers, never
   a silent 200.
5. A history row for every status change, written in the same transaction as the change.
6. The server sends `actions`, `display_status`, `needs_approval` and `holdable` on every task,
   and the iOS app deletes its status rules.
7. Rolling out on one server, several runners and one phone without a broken window.

### Non-goals

- No change to which task runs next (`NextReadyTask`'s dependency and question checks stay SQL;
  they decide readiness, not whether `claim` is a legal transition).
- No change to project status (it stays derived from task statuses on read).
- No change to `approval_status` (a review verdict, not a task status).
- No forced-jump, repair or "set status" command, in the API, the CLI or the MCP tools.
- No reading of history in the normal flow. The app does not show it in this spec.
- No Swift state machine, no `GET /api/task-lifecycle` for the app.
- No change to the worktree and branch of a cancelled task. They stay as they are.

## 3. States and transitions

### States

Unchanged from today (`model.TaskStatus*`): `draft`, `queued`, `on_hold`, `running`,
`completing`, `needs_review`, `done`, `cancelled`. `done` and `cancelled` are final.

`internal/lifecycle` declares `type Status string` and `type Trigger string` with one constant
each. `model.TaskStatus*` stay as the string constants the rest of the code uses. Lifecycle's
constants are defined from them (`lifecycle.Draft = Status(model.TaskStatusDraft)`), so the two
cannot drift.

### Transition table

"Who" is the actor the callers pass. A **user-facing** trigger can show up as a button in
`actions`; the others are fired by machines only.

| Trigger | From | To | Guard | Who | User-facing | Args |
|---|---|---|---|---|---|---|
| `approve` | `draft` | `queued` | — | user, orchestrator | yes | — |
| `approve` | `on_hold` | `queued` | `prev_status` is `draft` (or empty) | user | yes | — |
| `move_to_draft` | `queued` | `draft` | — | user | yes | — |
| `move_to_draft` | `on_hold` | `draft` | `prev_status` is `queued` | user | yes | — |
| `cancel` | `draft`, `queued`, `on_hold`, `running` | `cancelled` | — | user, orchestrator | yes (destructive) | — |
| `hold` | `draft`, `queued` | `on_hold` | — | user (app) | no | `lease` |
| `hold` | `on_hold` | `on_hold` (internal, lease only) | — | user (app) | no | `lease` |
| `release` | `on_hold` | `prev_status`, `draft` when empty (`PermitDynamic`) | — | user (app), system (lease expired) | no | — |
| `claim` | `queued` | `running` | — | runner | no | `ClaimRequest` |
| `launch_failed` | `queued` | `needs_review` | — | runner | no | `error` |
| `complete` | `running` | `completing` | — | agent (MCP/CLI), user | yes | `summary` (optional) |
| `retry_merge` | `needs_review` | `completing` | — | user, agent | yes | `summary` (optional) |
| `merged` | `completing` | `done` | — | runner | no | — |
| `merge_failed` | `completing` | `needs_review` | — | runner | no | `error` |
| `session_lost` | `running` | `needs_review` | — | reaper, runner startup | no | `error` |
| `resolve` | `needs_review` | `done` | — | user | yes | — |

Nothing leaves `done` or `cancelled`. Un-cancel and reopening `done`, both possible through PATCH
today, are gone, and so is the special rule for un-cancelling a deploy task.

There are no business guards beyond `prev_status`. "Draft in an approved project" (today's
`settleDrafts` and `adoptEdgeProject` conditions) stays in the caller's choice of which tasks to
fire `approve` on, not in a guard. Such a guard would hide the user's Approve button on drafts
in unapproved projects, which today it shows.

### Order and style of `actions`

The server sends user-facing permitted triggers in this fixed order: `approve`,
`move_to_draft`, `complete`, `retry_merge`, `resolve`, `cancel`. `cancel` has style
`destructive`; every other has `default`. Resulting buttons:

| Status | Actions |
|---|---|
| `draft`, `on_hold` (prev `draft`) | Approve · Cancel |
| `queued`, `on_hold` (prev `queued`) | Move to draft · Cancel |
| `running` | Complete · Cancel |
| `needs_review` | Retry merge · Resolve |
| `completing`, `done`, `cancelled` | none |

New compared to today: **Cancel** on a running task (the decided `running → cancelled`). Renamed:
"Mark Done" is **Complete**, "Mark Resolved" is **Resolve**, "Approve (Queue)" is **Approve**.

### Diagram

Kept in `docs/task-lifecycle.md` and checked by a test against `ToGraph()` (§11):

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

## 4. Wiring stateless to the SQLite row

### Package `internal/lifecycle`

- `Status`, `Trigger`, their constants, and `UserFacing []Trigger` (the order above) with
  `Style(Trigger) string`.
- `type Hooks interface` with the side effects the machine calls (implemented by the store, so
  `lifecycle` does not import `store`):
  `SetStatus(ctx, from, to Status) error`, `OnHold(ctx, lease) error`,
  `OnExitHold(ctx) error`, `OnClaim(ctx, ClaimArgs) error`,
  `OnCompleting(ctx, summary) error`, `OnNeedsReview(ctx, errText) error`,
  `OnDone(ctx) error`, `OnCancelled(ctx) error`, `OnReleased(ctx, to Status) error`,
  `ClearError(ctx) error`.
- `func New(row Row, hooks Hooks) *stateless.StateMachine` builds the configured machine for one
  task. `Row` holds what the accessor and guards read: `Status`, `PrevStatus`.
- `func Permitted(row Row) []Trigger`: user-facing permitted triggers, in order. It builds a
  machine with no-op hooks and calls `PermittedTriggers`.
- `func DisplayStatus(row Row) Status`: `prev_status` for `on_hold`, `draft` when empty, else
  the status. Moved from Swift's `effectiveStatus` and the Go copies in `ListApps` and
  `AwaitsApproval`, which call it.

A machine is built per call. Stateless keeps the configuration inside each `StateMachine`, so
there is no shared immutable config object. Instead, `New` is the single function that writes
the table, and every machine comes from it. Building one is a few map inserts. The runner's
polling path does not fire triggers, so this is not on a hot path.

### Accessor and mutator

```go
sm := stateless.NewStateMachineWithExternalStorage(
    func(ctx context.Context) (stateless.State, error) { return row.Status, nil },
    func(ctx context.Context, s stateless.State) error {
        from, to := row.Status, s.(Status)
        if err := hooks.SetStatus(ctx, from, to); err != nil { return err }
        row.Status = to
        return nil
    },
    stateless.FiringImmediate,
)
```

- The **accessor** returns the status the store read in the open transaction. It does not query
  again: the read and the write share one transaction on one connection.
- The **mutator** (`store`'s `SetStatus`) runs
  `UPDATE tasks SET status=? WHERE id=? AND status=?`. When no row changed, it returns
  `ErrConflict` and the transaction rolls back. It then inserts the `task_transitions` row
  (§6) in the same transaction.
- `FiringImmediate`: no action fires another trigger, so there is no queue to run.
- An internal transition (`hold` on `on_hold`) does not call the mutator. Its action calls
  `OnHold` (lease update) and writes no history.

Entry and exit actions (all on the same transaction, through `Hooks`):

| Hook | Configured as | Writes |
|---|---|---|
| `OnHold` | `OnEntryFrom(hold)` on `on_hold`, and the internal `hold` action | `prev_status=<from>` (entry only), `hold_until=now+lease` |
| `OnExitHold` | `OnExit` of `on_hold` | `prev_status=''`, `hold_until=NULL` |
| `OnReleased` | `OnEntryFrom(release)` on `draft` and `queued` | `queueForApp` when the task is now a draft with `orchestrator_needed` |
| `OnClaim` | `OnEntryFrom(claim)` on `running` | `runner_machine`, `worktree_path`, `branch`, `tmux_session`, `started_at` |
| `OnCompleting` | `OnEntry` of `completing` | `summary=COALESCE(NULLIF(?, ''), summary)` |
| `OnNeedsReview` | `OnEntry` of `needs_review` | `error=?` (the cause) |
| `ClearError` | `OnExit` of `needs_review` | `error=''` |
| `OnDone` | `OnEntry` of `done` | `completed_at=now` when unset |
| `OnCancelled` | `OnEntry` of `cancelled` | `wireFinalTask` of its project (skipped when the caller passes `NoWire`, as a pass does today); a `session_kills` row when it left `running` with a tmux session (D3) |

`release`'s destination is computed by `PermitDynamic` from `row.PrevStatus`. When it is empty
the destination is `draft`, which runs nothing (today's fallback). A `prev_status` that is
neither `draft` nor `queued` (not produced by today's code) also falls back to `draft`.

### `store.fire`

```go
type FireOpts struct {
    Actor  string           // user, agent, runner, reaper, orchestrator, system
    Args   lifecycle.Args   // lease, summary, error, claim fields
    NoWire bool             // a pass re-wires projects itself
}

func (s *Store) Fire(id int64, t lifecycle.Trigger, o FireOpts) (model.Task, error) // own inTx
func (s *Store) fire(id int64, t lifecycle.Trigger, o FireOpts) (model.Task, error) // inside an inTx
```

`fire` reads the row (`GetTask`; `ErrNotFound` → 404), builds the machine with `New`, calls
`FireCtx(ctx, t, o.Args)` and returns the task as read again after the change. Errors:

- `ErrUnknownTrigger`: the name is not in the table (400).
- `ErrTransitionRefused`: stateless refused it (no permit from this status, or guard false). It
  carries the current status and `Permitted(row)` (409).
- `ErrConflict`: the compare-and-set lost a race (409, same body, built from the row as read
  again).

Single connection: `SetMaxOpenConns(1)` means a second query outside the transaction would
deadlock. Every hook therefore uses the `*Store` that `inTx` handed out (captured in the hooks
value), never `s.pool`. Stateless's own `sync` mutex is per machine, and machines are per call,
so it never contends.

### Callers moved to `fire`

| Today | Becomes | Actor |
|---|---|---|
| `updateTask` with `Status` (PATCH) | removed; PATCH has no status | — |
| `HoldTask` | `fire(hold, lease)` | user |
| `ReleaseTask` | `fire(release)` | user |
| `ReleaseExpiredHolds` | loop: `fire(release)` per expired row | system |
| `ClaimTask` | `fire(claim, ClaimArgs)`; `ErrConflict` / refused keeps mapping to `ErrAlreadyClaimed` | runner |
| `CompleteTask` | `fire(complete \| retry_merge, summary)` (§9, legacy route) | agent / user |
| `MarkMerged(ok)` | split into `merged`, `merge_failed`, `session_lost`, `launch_failed` | runner / reaper |
| `settleDrafts` | select matching draft ids, then `fire(approve)` each; the `orchestrator_needed`/`orchestrator_error` UPDATE stays (not a status) | orchestrator |
| `ApproveProject` | `fire(approve)` per draft; the `prev_status='queued'` rewrite of held drafts stays a data update and writes no history | user |
| review decision "approved" | `fire(approve)` when the task is a draft; refused → ignored, as `WHERE status='draft'` is today | user |
| review revision task | `insertTask` with `status=queued` directly (D4) | — |
| `adoptEdgeProject` | `UPDATE … project_id` only, then `fire(approve)` when it was a draft without `orchestrator_needed` and the project is approved | user |
| pass `replace_task_id` | `fire(cancel, NoWire)` | orchestrator |
| `DeleteTask` | unchanged (not a transition); also `DELETE FROM task_transitions WHERE task_id=?` | — |

A test (§11) greps `internal/store` for `SET status` / `status=` writes on `tasks` outside
`SetStatus` and `insertTask`, so a bulk UPDATE cannot creep back in.

## 5. API

### `POST /api/tasks/{id}/transitions/{trigger}`

Body (optional, JSON; fields the trigger does not use are ignored):

```json
{
  "actor": "user",
  "summary": "…",
  "error": "…",
  "lease_seconds": 600,
  "runner_machine": "pc", "worktree_path": "…", "branch": "…", "tmux_session": "…"
}
```

- `actor` defaults to `user`. Allowed values: `user`, `agent`, `runner`, `reaper`,
  `orchestrator`, `system`; anything else is 400 (D6).
- `lease_seconds` is clamped to `model.MaxHoldLease` as today; a negative value is 400.
- `claim` without `runner_machine` and `tmux_session` is 422.

Responses:

| Code | When | Body |
|---|---|---|
| 200 | fired | the task, with the display fields below |
| 400 | bad id, unknown trigger, bad `actor` or `lease_seconds` | `{"error": "…"}` |
| 404 | no such task | `{"error": "…"}` |
| 409 | trigger not permitted from the current status, or lost a race | `{"error": "cannot approve a running task", "status": "running", "permitted": ["complete", "cancel"], "task": {…}}` |
| 422 | missing args | `{"error": "…"}` |

The 409 message is built from the trigger and status words only (formatted, no labels). The
`task` field lets the app re-render without another GET.

After a 200 the handler publishes `task.updated` on the hub (all triggers, including the `hold`
lease refresh, as today) and sends the push decided by the trigger (replacing `taskEvent`'s
before/after comparison):

| Trigger | Push |
|---|---|
| `merge_failed` | `merge_failed` |
| `session_lost`, `launch_failed` | `needs_review` |
| `merged` of a deploy task | `project_done` |
| others | none |

`resolve` of a deploy task does not push: the user did it.

### Display fields on every task

Set where `NeedsApproval` is set today (`queryTasks` / `GetTask`), so every response that holds a
task carries them: lists, the graph, `/api/wait`, websocket events, 409 bodies.

```json
{
  "status": "on_hold",
  "prev_status": "draft",
  "display_status": "draft",
  "needs_approval": false,
  "holdable": true,
  "actions": [
    {"trigger": "approve", "style": "default"},
    {"trigger": "cancel", "style": "destructive"}
  ]
}
```

- `actions`: `lifecycle.Permitted(row)` with styles, in the fixed order.
- `display_status`: `lifecycle.DisplayStatus(row)`.
- `needs_approval`: always present (drop `omitempty`).
- `holdable`: `hold` is permitted (draft, queued, on_hold). It also means title and prompt may
  be edited.

`status` and `prev_status` stay in the JSON. The app may use `status` only to pick an icon or a
colour (§10).

### PATCH `/api/tasks/{id}`

Takes `title` and `prompt` only. A body with `status` is 400 `"status changes go through POST
/api/tasks/{id}/transitions/{trigger}"` (after the cutover; see §9 for the window). Editing a task
that is not `holdable` is 409: a started task's prompt was already handed to its agent, so
editing it would misinform the user. `UpdateTaskRequest.Status` is removed from the model once
the window closes.

### CLI and MCP

`claudio done <id>` and the MCP `complete_task` fire `complete` through the new route (actor
`agent`). Their error output on 409 prints the server's message. No other trigger is exposed in
the CLI or MCP in this spec (no repair command).

## 6. `task_transitions`

Migration (in `migrateTasks`, `CREATE TABLE IF NOT EXISTS`, like the other tables):

```sql
CREATE TABLE IF NOT EXISTS task_transitions (
  id          INTEGER PRIMARY KEY,
  task_id     INTEGER NOT NULL REFERENCES tasks(id),
  trigger     TEXT NOT NULL,
  from_status TEXT NOT NULL,
  to_status   TEXT NOT NULL,
  actor       TEXT NOT NULL,
  detail      TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS task_transitions_task ON task_transitions(task_id, id);
```

Changes from the alternatives doc: `created_at` is an `INTEGER` of Unix milliseconds, as every
other timestamp in this database; `detail` keeps the `error` text of `merge_failed`,
`session_lost` and `launch_failed`, so the cause survives a later `retry_merge` that clears
`error`.

Rules:

- One row per status change, written by the mutator in the status `UPDATE`'s transaction.
- No row for the `hold` lease refresh (no status change), for `ApproveProject`'s `prev_status`
  rewrite, or for task creation.
- `DeleteTask` deletes the task's rows. Rows from before the migration do not exist, which is
  expected.

Read path, for debugging only (nothing in the app calls it):
`GET /api/tasks/{id}/transitions` returns, oldest first:

```json
[
  {"id": 12, "task_id": 410, "trigger": "claim", "from_status": "queued", "to_status": "running",
   "actor": "runner", "detail": "", "created_at": "2026-12-23T10:00:00Z"},
  {"id": 15, "task_id": 410, "trigger": "complete", "from_status": "running", "to_status": "completing",
   "actor": "agent", "detail": "", "created_at": "2026-12-23T10:40:00Z"}
]
```

`created_at` is serialized as RFC 3339, as the task's own times are.

## 7. Hold and release

- The app fires `hold` when the edit screen opens on a `holdable` task, fires `hold` again on its
  heartbeat timer (D1), and fires `release` when the screen closes.
- `hold` from `draft`/`queued`: `prev_status=<from>`, `hold_until=now+lease`, history row.
- `hold` on `on_hold`: internal transition, lease only, no history row.
- `hold` from any other status: 409. The app shows the server's message (today's "already
  started" notice comes from the 409 body now).
- `release`: `PermitDynamic` to `prev_status` (empty → `draft`). `OnExit(on_hold)` clears the
  hold fields; `OnEntryFrom(release)` queues an orchestrator pass for a released draft that
  still needs one.
- `release` on a task that is not on hold: 409 with the new route. The legacy `/release` route
  keeps today's 200 no-op during the window (§9).
- Lease expiry: `ReleaseExpiredHolds` keeps its cheap `EXISTS` pre-check, then fires `release`
  with actor `system` per row in one transaction, and returns the released tasks for the hub.
- `approve`, `move_to_draft` and `cancel` from `on_hold` (D2) leave through `on_hold`'s exit
  action, so the hold ends. The app's edit screen then sees `holdable` change and stops its
  timer.
- `ApproveProject` keeps rewriting held drafts' `prev_status` to `queued` as a data update in
  the same transaction, without history.

## 8. Runner, reaper, orchestrator and agents

`internal/runner/client.go` gets `Fire(ctx, id, trigger, body) (model.Task, error)`, mapping
409 to the existing `ErrConflict`. Then:

| Path | Today | Becomes |
|---|---|---|
| `handleRun`, worktree or launch failed | `MarkMerged(ok=false)` | `Fire(launch_failed, error)`, actor `runner` |
| `handleRun`, claim | `ClaimTask` | `Fire(claim, ClaimArgs)`; `ErrConflict` kills the session as now |
| `handleMerge`, failed | `MarkMerged(ok=false)` | `Fire(merge_failed, error)` |
| `handleMerge`, ok | `MarkMerged(ok=true)` | `Fire(merged)` |
| `Reap`, session gone or idle | `stillRunning` then `MarkMerged(ok=false)` | `Fire(session_lost, error)`, actor `reaper`; `stillRunning` is deleted, a 409 is "already moved" |
| `Reconcile`, session missing | `MarkMerged(ok=false)` | `Fire(session_lost, error)`, actor `runner` |
| orchestrator pass | server-side (`settleDrafts`, `replace_task_id`) | server-side `fire`, actor `orchestrator` |
| proxy `complete_task`, `claudio done` | `POST /complete` | `Fire(complete)`; from `needs_review` the agent's call fires `retry_merge` (see below) |

**Conflicts are not errors to retry.** A 409 on `merged`, `merge_failed` or `session_lost` means
another actor already moved the task (the user cancelled or resolved it, or the agent completed
in the reaper's window). The runner logs it at info level, frees the slot and moves on. This
replaces the `stillRunning` re-read and closes its check-then-act race: the compare-and-set in
the mutator is the check.

**Agents completing from `needs_review`.** Today an agent's `complete_task` on a `needs_review`
task moves it to `completing`. The client sends `complete`; the server's `complete` handler for
actor `agent` does not guess. Instead the proxy and CLI read the 409's `permitted` list and, when
it holds `retry_merge`, fire that. That keeps "which trigger" explicit and in the table, at the cost of
one extra request in a rare case.

**Cancelled running tasks.** `OnCancelled` queues a `session_kills` row for the task's runner
(D3). `runner/next` already hands kills out, and the runner already kills them. If the agent
calls `complete_task` first, it gets 409 and nothing merges. The worktree and branch stay.

## 9. Migration and backward compatibility

Clients deployed today, and what each sends:

| Client | Calls | Where it runs |
|---|---|---|
| `claudio-runner` | `/claim`, `/merged {ok, error}`, `GET /tasks?status=running` | every runner machine; restarts itself when its binary is replaced |
| `claudio-proxy` (MCP) | `/complete`, `POST /tasks` | every machine an agent runs on |
| `claudio` CLI | `/complete`, `POST /tasks` | same |
| iOS app | PATCH `status`, `/complete`, `/hold`, `/release` | the phone |

During the window (phases 2 to 5), every legacy route is a thin wrapper that maps the request to
a trigger and calls the same `Store.Fire` as the new route, so the table still decides:

| Legacy request | Trigger | Notes |
|---|---|---|
| `POST /claim` | `claim` | refused → 409 with the task, as today |
| `POST /complete` | `complete` from `running`, `retry_merge` from `needs_review` | refused → **409** (was a silent 200) |
| `POST /merged {ok:true}` | `merged` | |
| `POST /merged {ok:false}` | by current status: `completing` → `merge_failed`, `running` → `session_lost`, `queued` → `launch_failed` | other status → 409 |
| `POST /hold` | `hold` | refused → 409 as today |
| `POST /release` | `release` | not on hold → 200 with the unchanged task, as today |
| PATCH `status: queued` | `approve` | |
| PATCH `status: draft` | `move_to_draft` | |
| PATCH `status: cancelled` | `cancel` | |
| PATCH `status: done` | `resolve` | from other statuses → 409 |
| PATCH `status: needs_review` | — | 409; no trigger targets it from the app |
| PATCH `status` with `title`/`prompt` | title and prompt are saved first, then the trigger fires, in one transaction | |

The wrappers log one line per call (`legacy route /merged used by <remote addr>`), so the
cutover phase can check that nothing still uses them.

Behaviour changes old clients see during the window, all accepted:

- `/complete` and `/merged` from a wrong status answer 409 instead of 200 or a silent
  overwrite. The old runner logs it as an error and carries on (the reaper's `fail` and
  `handleMerge`'s returned error are both log-only).
- PATCH can no longer un-cancel, reopen `done`, or move `running`/`completing` anywhere.
- The old app's buttons work through the PATCH mapping; its own rules may show a button the
  server refuses (none today: its button set is a subset of the table).

Cutover order:

1. Deploy the server with the machine, the new route, the display fields, history and the
   wrappers (phases 1, 2 and 4). Old clients keep working.
2. Rebuild runners, proxy and CLI on every machine (phase 3). Runners restart on their own when
   their binary is replaced; the proxy restarts with its next agent session.
3. Deploy the iOS app that renders the server's fields (phase 5).
4. Phase 6: after a day with no "legacy route" log lines, delete the wrappers and
   `UpdateTaskRequest.Status`. PATCH with `status` becomes 400.

Old data: rows in `on_hold` with an empty `prev_status` release to `draft` as today. Every other
status in the database today is a state of the table. A test opens a database with every status
and checks `Permitted` and `DisplayStatus` answer for each without error.

## 10. iOS

The app becomes a renderer. Changes, mostly deletions:

- `Models.swift`: `ClaudioTask` decodes `actions` (`[TaskAction]` with `trigger`, `style`),
  `displayStatus`, `holdable`; `needsApproval` becomes non-optional. Decoding tolerates their
  absence only to the extent of showing no actions (no fallback rules).
- `APIRoutes.swift`: `transition(base, id:, trigger:)`. `holdTask`/`releaseTask` routes are
  deleted.
- `APIClient.swift` / `InboxStore.swift`: one `fire(_ id:, trigger:)` that POSTs and replaces the
  local task with the response. `updateTask` loses `status`. `completeTask`, `holdTask`,
  `releaseTask` are deleted.
- `TaskDetails.swift`: `TaskDetailsAction` and `actions(for:)` are deleted.
  `TaskDetailsLayout.actions` is `task.actions`; `isEditable` is `task.holdable`.
- `TaskDetailsView.swift`: one button per action, title
  `TaskStatusText.label(trigger)` capitalized, role `.destructive` for that style, tap →
  `fire`. The Mark Done summary field is removed (D5). On 409 it shows the server's `error` and
  re-renders from the body's `task`. No retries, no optimistic change.
- `TaskHold.swift`: `canHold` and `effectiveStatus` are deleted; the heartbeat interval stays
  (mechanics). The edit screen fires `hold` when `holdable`, on its timer, and `release` on
  close.
- `TaskStatusText`: keeps one formatter, `label(_:)` (underscores to spaces, first letter
  capitalized), used for statuses and triggers. `detailsPill` keys on `status == "on_hold"` only
  to pick the pill text, which counts as display.
- `TaskApproval.isNeeded` returns `task.needsApproval`; its fallback is deleted.
- `GraphModels.swift` (`AppGraph.draftTaskIDs`) and `InboxGrouping.swift`
  (`NextDraftTasks.select`) group by `displayStatus`.

Review rule, written into `ios/AGENTS.md` (or the app's CLAUDE.md): the app may compare `status`
only to choose an icon, colour or pill text. Anything that decides what the user may do comes
from the server.

Swift tests: the deleted rule tests go; new tests cover decoding the new fields, the formatter,
and that the details layout renders exactly the actions it is given.

## 11. Testing strategy

Go (all run by `go test -race ./...` and `.claudio/check`):

1. **Exhaustive table test** (`internal/lifecycle`): for every status × every trigger, fire on
   an in-memory row with recording hooks; assert allowed or refused against an explicit expected
   matrix in the test (not derived from the table), the destination, and that `SetStatus` is
   called exactly once for each allowed external transition and never for `hold` on `on_hold`.
2. **Guards**: `approve`/`move_to_draft` from `on_hold` with each `prev_status` (`draft`,
   `queued`, empty, junk).
3. **Permitted and display**: `Permitted` gives the documented button table, in order;
   `DisplayStatus` for every status, held with each `prev_status`.
4. **Diagram test**: parse the Mermaid block in `docs/task-lifecycle.md` and compare its edge set
   with the machine's (built from `ToGraph()`'s DOT output, or from walking `New` over every
   status and trigger). A change to one without the other fails.
5. **Store**: each `fire` path on a real SQLite file: the status, the side columns, exactly one
   history row with the right trigger/actor/detail; a refused trigger changes nothing and writes
   no row; a mutator conflict (status changed under the row read) rolls back side effects;
   `hold` refresh writes no row; `ReleaseExpiredHolds` writes `release`/`system` rows;
   `DeleteTask` removes history.
6. **Races**: two goroutines firing `session_lost` and `complete` on one running task: exactly one
   wins, the other gets `ErrTransitionRefused` or `ErrConflict`, one history row.
7. **No stray writes**: a test that scans `internal/store/*.go` for SQL that writes
   `tasks.status` outside `SetStatus` and `insertTask`.
8. **API**: the new route's codes (200/400/404/409/422), the 409 body, push per trigger, hub
   publish; display fields on list, graph and websocket payloads; PATCH with `status` (mapped in
   the window, 400 after phase 6); each legacy wrapper's mapping.
9. **Runner**: client fires the right trigger on each path; a 409 on `merged`/`session_lost` is
   not returned as an error; `Reap` without `stillRunning`.
10. Existing store, API and runner tests keep passing unchanged where behaviour is unchanged;
    those asserting the old permissive behaviour (PATCH un-cancel, silent `/complete`) are
    updated in the same phase as the change, with the reason in the commit.

Swift: `CLAUDIO_CORE_ONLY=1 swift test` covers decoding, the formatter and the layout.

## 12. Risks

- **Old clients get 409s they never saw.** Mitigated by the wrappers, by the runner change that
  treats conflicts as "already moved", and by the cutover order. A 409 to an old runner is
  logged, not retried in a loop.
- **A status write outside the machine.** Mitigated by the stray-write test and by the mutator
  being the only `UPDATE … SET status`.
- **`any`-typed states and triggers.** A typo compiles. Mitigated by named constants, the
  exhaustive test with its hand-written matrix, and `ErrUnknownTrigger` for names from the API.
- **Hooks and the single connection.** A hook that used the pool instead of the transaction
  would deadlock. Mitigated by giving hooks only the transaction's `*Store`, and by the race test
  running every path.
- **Stateless's action order.** Entry actions run after the mutator; an entry action error
  rolls the whole transaction back, which is what we want, but it must be returned, not logged.
  Covered by the store test that fails a hook on purpose.
- **Losing Mark Done's summary (D5).** A user who completed by hand could add a note; they no
  longer can. Low use; reversible by adding an input to the action schema later.
- **Cancel on a running task.** The agent keeps running until the runner's next poll takes the
  session kill (seconds). Harmless: its `complete_task` gets 409.
- **Rows stuck in a state the table cannot leave.** None today. With no repair command, any
  future one is fixed by a reviewed one-off migration.
- **Logic creeping back into the app.** The review rule in §10.

## 13. Decisions recorded in this spec

| # | Decision | Simplest alternative rejected |
|---|---|---|
| D1 | `refresh_hold` folded into `hold` (internal transition on `on_hold`) | a separate trigger, which makes the app pick one |
| D2 | `approve`, `move_to_draft`, `cancel` permitted from `on_hold` with `prev_status` guards | hierarchical "not started" superstate: `on_hold`'s parent would have to change per row |
| D3 | cancelling a running task queues a `session_kills` row | a new reaper rule for cancelled tasks |
| D4 | creation is not a transition; revision tasks insert as `queued` | a `create` trigger from a pseudo-state |
| D5 | Complete sends no summary from the app | per-action input schema |
| D6 | `actor` is self-declared, history only | per-trigger authorization |
| D7 | legacy routes become wrappers, deleted at cutover | keeping them forever |
| D8 | `created_at` is Unix ms; history has a `detail` column for the cause | `DATETIME` and no cause, as in the alternatives doc |
| D9 | PATCH refuses edits to tasks that are not `holdable` (409) | today's unchecked PATCH |
| D10 | an agent's `complete_task` on `needs_review` reads `permitted` and fires `retry_merge` | the server guessing the trigger from the status on the new route |
| D11 | `GET /api/tasks/{id}/transitions` for debugging | SQL only |

## 14. Phases

Each phase is one task, leaves `main` green (`go vet ./... && go test -race ./... &&
./.claudio/check`), and is deployable on its own.

1. **Store and state machine.** Add `github.com/qmuntal/stateless`. Create `internal/lifecycle`
   (types, `New`, `Permitted`, `DisplayStatus`, table test, diagram test, `docs/task-lifecycle.md`).
   Add `store.Fire`/`fire` and the hooks (no history table yet: `SetStatus` only updates).
   Move every store caller in §4 to `fire`. `UpdateTask` with a status maps to a trigger
   internally (the PATCH mapping of §9 lives here). `CompleteTask` and `MarkMerged` stay as
   functions that pick the trigger, so the API is unchanged. Stray-write test. Behaviour
   change: refused PATCH/complete/merged now error; tests updated.
2. **API.** `POST /api/tasks/{id}/transitions/{trigger}` with codes and 409 body; display fields
   on every task (`actions`, `display_status`, `holdable`, `needs_approval` always); push by
   trigger (replaces `taskEvent`); legacy routes become wrappers with their log line; PATCH
   refuses edits to non-holdable tasks.
3. **Runner, orchestrator and agent callers.** `Client.Fire`; `handleRun`, `handleMerge`,
   `Reap` (drop `stillRunning`), `Reconcile` fire triggers; conflicts are not errors; proxy
   `complete_task` and `claudio done` use the new route with the `retry_merge` fallback (D10).
4. **History table.** Migration for `task_transitions`; `SetStatus` inserts the row with actor and
   detail; `DeleteTask` cleans up; `GET /api/tasks/{id}/transitions`; store tests for one row per
   change.
5. **iOS.** §10: decode the new fields, render `actions`, fire triggers, group by
   `display_status`, delete the Swift rules, Swift tests. Shipped with `deploy-ios`.
6. **Deploy and cutover.** Deploy the server (phases 1, 2, 4), rebuild runners/proxy/CLI on every
   machine (phase 3), confirm the app (phase 5) is installed, wait for a day with no legacy-route
   log lines, then delete the wrappers, `UpdateTaskRequest.Status`, `MergedRequest` and the
   `/claim`, `/complete`, `/merged`, `/hold`, `/release` routes; PATCH with `status` is 400.
   Update `docs/state-machine-alternatives.md` to point at this spec as implemented.

Phases 1 → 2 → 3 are ordered. Phase 4 needs phase 1 only. Phase 5 needs phase 2 deployed.
Phase 6 needs all of them.
