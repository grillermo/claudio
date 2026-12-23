# State machine libraries for task statuses: alternatives

Status: proposal for review, version 4. Written 2026-12-22. Nothing in the code has changed yet.

Decided in the version 2 review: the library is **qmuntal/stateless**; status changes go only
through `POST /api/tasks/{id}/transitions/{trigger}` and PATCH is limited to title and prompt;
of the odd transitions, **only `running → cancelled`** is allowed (no un-cancel, no reopening
`done`).

Decided in the version 3 review: every transition is recorded in a **`task_transitions` history
table**; there is **no forced-jump command** (no repair path around the machine); the trigger
name is **the one word used everywhere** (API, app button, CLI, history, pushes), with no
per-action labels, only formatting such as capitalization; `needs_review` stays **one status**
and the cause travels in `error`. Sections 5 and 6 are written to all of these decisions.

Goal: replace the task status rules that are spread across the store, the runner and the iOS app
with one formal state machine. It should enforce and validate every transition, and its own
features should handle the "jumps" (hold and release, retry merge, mark resolved). This document
lists the lifecycle as it is today, compares the open source libraries, and recommends one.

**Design rule for this refactor: all business logic lives on the server; the iOS app stays as
dumb as reasonable.** The server owns the status table, the guards, which actions a task offers,
how a held task is displayed and whether it needs approval. The app renders what the server
sends and calls the endpoint behind the button the user tapped. When it is unclear which side a
rule belongs to, it goes on the server.

Every library fact below was read on 2026-12-22 from the library's GitHub repository (API
metadata, README and source files). Star counts are from that day.

---

## 1. Today's task lifecycle

### Statuses

Defined in `internal/model/model.go` (`TaskStatus*`), stored as plain `TEXT` in `tasks.status`
with no `CHECK` constraint.

| Status | Meaning |
|---|---|
| `draft` | Created; waits for the orchestrator to place it and/or for the user to approve it. |
| `queued` | Approved; a runner takes it once its dependencies are done and its questions answered (`NextReadyTask`). |
| `running` | A runner claimed it; an agent works in a worktree and tmux session. |
| `completing` | The agent called `complete_task`; the runner merges its branch (`NextCompletingTask`). |
| `needs_review` | Merge failed, the session died or went idle, or the worktree/launch failed. |
| `done` | Merged, or resolved by hand. |
| `cancelled` | Cancelled by the user. |
| `on_hold` | A draft or queued task being edited in the app. `prev_status` keeps what a release restores; `hold_until` is a lease. |

Side fields that act as state too: `prev_status` and `hold_until` (holds), `orchestrator_needed`
and `orchestrator_error` (whether a draft waits for a pass), `projects.approved` (decides whether a
placed draft becomes queued), `approval_status` (review decisions; not a task status).

### Transitions

| # | From → To | Trigger | Who | Where | Source status enforced? |
|---|---|---|---|---|---|
| 1 | ∅ → `draft` | create task | user / agent (POST `/api/tasks`) | `store.insertTask` | n/a |
| 2 | ∅ → `queued` | create a placed task in an approved project (a deploy task, or a task the orchestrator suggests) | API / orchestrator | `insertTask` | n/a |
| 3 | ∅ → `queued` | review "changes requested" creates a revision task | user (review decision) | `review_decide.go` (insert, then `UPDATE … status='queued'`) | n/a |
| 4 | `draft` → `queued` | pass settled the draft in an approved project | orchestrator | `settleDrafts` | yes, `WHERE status='draft'` |
| 5 | `draft` → `queued` | approve project | user (POST `/api/projects/{id}/approve`) | `ApproveProject` → `updateTask` | selects drafts first, same tx |
| 6 | `draft` → `queued` | review approved | user (review decision) | `review_decide.go` | yes, `WHERE status='draft'` |
| 7 | `draft` → `queued` | task joins an approved project | user drawing an edge | `projects.go` (`adoptEdgeProject` path) | Go check `status == draft` |
| 8 | `draft` → `queued` | Approve (Queue) | user (iOS, PATCH) | `updateTask` | **no** (target only) |
| 9 | `queued` → `draft` | Move to Draft | user (iOS, PATCH) | `updateTask` | **no** |
| 10 | `draft`/`queued` → `cancelled` | Cancel | user (iOS, PATCH) | `updateTask` | **no** |
| 11 | `draft`/`queued` → `on_hold` | hold | iOS edit screen (POST `/hold`) | `HoldTask` | yes, `WHERE status IN ('draft','queued')`, else 409 |
| 12 | `on_hold` → `on_hold` | hold heartbeat (lease refresh) | iOS | `HoldTask` | yes |
| 13 | `on_hold` → `prev_status` | release | iOS (POST `/release`) | `ReleaseTask` → `release` | yes, `WHERE status='on_hold'`; no-op otherwise |
| 14 | `on_hold` → `prev_status` | lease expired | lazily on reads and `runner/next` | `ReleaseExpiredHolds` | yes |
| 15 | `on_hold`(draft) → `on_hold`(queued) | approve project while held | user | `ApproveProject` rewrites `prev_status` | yes |
| 16 | `queued` → `running` | claim | runner | `ClaimTask` | yes, `WHERE status='queued'`, else `ErrAlreadyClaimed` (409) |
| 17 | `queued` → `needs_review` | worktree or tmux launch failed before claim | runner (`handleRun`) | `MarkMerged(ok=false)` | **no** |
| 18 | `running` → `completing` | `complete_task` / `claudio done` / iOS Mark Done | agent / user | `CompleteTask` | yes in SQL, but a wrong source is a **silent no-op** (200 with the unchanged task) |
| 19 | `needs_review` → `completing` | Retry Merge | user (iOS → POST `/complete`) or agent | `CompleteTask` | same as 18 |
| 20 | `completing` → `done` | merge ok | runner (`handleMerge`) | `MarkMerged(ok=true)`, sets `completed_at` | **no** |
| 21 | `completing` → `needs_review` | merge failed | runner | `MarkMerged(ok=false)` | **no** |
| 22 | `running` → `needs_review` | tmux session gone or idle | reaper (`Reap`), runner startup (`Reconcile`) | `MarkMerged(ok=false)` | **no**; the reaper re-reads the task first (`stillRunning`), a check-then-act race window |
| 23 | `needs_review` → `done` | Mark Resolved | user (iOS, PATCH) | `updateTask` | **no** |
| 24 | any → {`draft`,`queued`,`done`,`needs_review`,`cancelled`} | PATCH `status` | any API client | `updateTask` | **no**: only the target is validated. A PATCH also ends a hold. A cancelled deploy task can only leave `cancelled` if its project has no other deploy task. |

Effects tied to transitions today (they would become entry/exit actions):

- Entering or leaving `cancelled` in a project re-wires the project's deploy task (`wireFinalTask`).
- Entering `done` sets `completed_at` (`updateTask`, `MarkMerged`).
- Releasing a held draft that still needs the orchestrator queues a pass (`release` → `queueForApp`).
- Pushes (`internal/api/notify.go`, `taskEvent`): `completing → needs_review` is
  `merge_failed`; any other `→ needs_review` is `needs_review`; `→ done` of a deploy task is
  `project_done`. `taskEvent` is only called from the `/complete` and `/merged` handlers, so a
  PATCH never pushes.

### Where the rules live on iOS

`ios/Sources/ClaudioCore`:

- `TaskDetails.actions(for:)` maps the effective status to buttons: draft → Approve, Cancel;
  queued → Move to Draft, Cancel; running → Mark Done; needs_review → Retry Merge, Mark
  Resolved. `TaskDetailsView` turns them into PATCH `queued`/`draft`/`cancelled`/`done` or
  POST `/complete`.
- `TaskHold.canHold` (draft, queued, on_hold) and `effectiveStatus` (prev_status of a held task,
  `draft` when empty) duplicate the server's hold rules.
- `TaskStatusText` only formats labels. `TaskApproval.isNeeded` trusts the server's
  `needs_approval` but falls back to its own copy of `Task.AwaitsApproval` when the field is absent.
- `effectiveStatus` is also used to group tasks: `AppGraph.draftTaskIDs` (GraphModels) and
  `NextDraftTasks.select` (InboxGrouping) each decide on their own that a held draft counts as a
  draft.

So the iOS app and the server each hold a copy of the rules, and the server's PATCH accepts more
than the app offers. Under the design rule above, every item in this list moves to the server.

### Diagram (today)

```mermaid
stateDiagram-v2
    [*] --> draft: create
    [*] --> queued: create placed in approved project / revision task
    draft --> queued: approve (pass, project, review, PATCH)
    queued --> draft: move to draft (PATCH)
    draft --> cancelled: cancel (PATCH)
    queued --> cancelled: cancel (PATCH)
    draft --> on_hold: hold
    queued --> on_hold: hold
    on_hold --> on_hold: heartbeat
    on_hold --> draft: release / lease expired (prev=draft)
    on_hold --> queued: release / lease expired (prev=queued)
    queued --> running: claim (runner)
    queued --> needs_review: launch failed (runner)
    running --> completing: complete_task
    running --> needs_review: reaper / reconcile
    completing --> done: merged
    completing --> needs_review: merge failed
    needs_review --> completing: retry merge
    needs_review --> done: mark resolved (PATCH)
    done --> [*]
    cancelled --> [*]
```

Not drawn: the PATCH escape hatch (row 24), which allows any of five targets from any status.

### Gaps a state machine would close

1. PATCH `/api/tasks/{id}` checks only the target. `running → draft`, `done → queued`,
   `completing → cancelled` are all accepted.
2. `MarkMerged` has no source check. A late reaper or a duplicate call can overwrite `done`
   or `completing`.
3. `CompleteTask` answers 200 when nothing changed, so a caller can't tell a rejected
   transition from a successful one.
4. The rules are copied in Go SQL strings, Go switches and Swift switches, with no single table
   to read, test or draw. The Swift copies can drift from the server and need an app deploy to fix.

---

## 2. Evaluation criteria

Ordered by weight for this codebase:

1. **External state.** The truth is the `tasks.status` row in SQLite, read and written through one
   connection (`SetMaxOpenConns(1)`) inside `inTx`. The machine must load a status from a row and
   hand back the new one; it must not be the owner of state.
2. **Atomic writes.** The race-free guards today are `UPDATE … WHERE id=? AND status IN (…)`.
   The library must let us keep that compare-and-set inside the same transaction.
3. **Guards** with access to the task (e.g. "draft in an approved project", "deploy task with no
   sibling deploy").
4. **Dynamic destination** for release (`on_hold → prev_status`) and merge results.
5. **Introspection**: list the permitted triggers for a task, guards applied, so the server can
   tell the app exactly which buttons to show and the app never computes it.
6. **Entry/exit actions** for `completed_at`, deploy re-wiring, orchestrator queuing and pushes.
7. **Visualization** (Mermaid preferred, since docs render it; Graphviz DOT acceptable).
8. **Forcing a state** for repair and migration. Kept in the comparison for completeness, but
   no longer a requirement: the version 3 review decided there is no forced-jump path.
9. Maintenance, license, dependencies, Go version (ours is `go 1.27`), thread safety.

---

## 3. Go libraries

| | looplab/fsm | qmuntal/stateless | cocoonspace/fsm | hishamk/statetrooper | qor/transition | pancsta/asyncmachine-go |
|---|---|---|---|---|---|---|
| License | Apache-2.0 | BSD-2-Clause | MIT | MIT | MIT | MIT |
| Stars | 3,434 | 1,407 | 88 | 221 | 435 | 201 |
| Last release | v1.0.4, 2026-08-27 | v1.8.0, 2026-02-10 | v1.0.1, 2021-10-12 | none (README: pre-1.0) | v1.1, 2019-04-23 | v0.19.10, 2026-12-16 |
| Last commit | 2026-08-27 | 2026-02-10 | 2021-10-12 | 2025-07-27 | 2026-12-21 (dependency bump) | 2026-12-16 |
| Third-party deps | none | none (empty `go.sum`) | none | none | GORM v1, qor/admin, sqlite3, mysql, pq… | (not checked) |
| Min Go | 1.16 | 1.24 | 1.16 | 1.20 | — | — |
| States/events typed as | `string` | `any` (State, Trigger) | `int` consts | generic `T comparable` | `string` | — |
| Guards | via `before_<event>` / `leave_<state>` callbacks calling `e.Cancel()` | yes, `GuardFunc` per `Permit`, with descriptions | `Check` / `NotCheck` | no | `Before` callback returning an error (README) | — |
| Entry/exit actions | `enter_*`, `leave_*`, `before_*`, `after_*` | `OnEntry`, `OnEntryFrom`, `OnExit`, `OnExitWith`, `OnTransitioning`/`OnTransitioned` | `Enter`/`Exit`, `EnterState`/`ExitState`, `Call` | no (README: "no triggers/events or actions/callbacks") | `Before`/`After` per event | — |
| Hierarchical states | no | yes (`SubstateOf`, `InitialTransition`) | no | no | no | — |
| External state storage | no; construct with the stored state as `initial`, or `SetState` | yes, `NewStateMachineWithExternalStorage(accessor, mutator, mode)` | no; `New(stored)` | JSON `MarshalJSON` / `UnmarshalJSON` of state + history | stored on a GORM model | — |
| Dynamic destination | no (one `Dst` per event+source) | yes, `PermitDynamic` | no | n/a | no | — |
| Force a state | `SetState` (skips callbacks) | none in the API; write through the mutator / store | `Reset` to initial only | `Transition` to any allowed target only | — | — |
| Introspection | `Can`, `Cannot`, `AvailableTransitions`, `Is` | `PermittedTriggers`, `CanFire`, `IsInState` | `Current` | `CanTransition`, `Rules`, `Transitions` (history) | — | — |
| Visualization | Graphviz DOT and Mermaid (state diagram and flowchart) | Graphviz DOT (`ToGraph`) | no | Mermaid (rules and history) | no | — |
| Thread safety | `sync` mutexes in `FSM` | `sync` mutex; README says thread-safe | no locking in `fsm.go` | README says thread-safe | — | — |
| Unhandled trigger | returns an error | returns an error (default `OnUnhandledTrigger`; the README still says panic, the code returns an error) | `Event` returns `false` | returns an error | — | — |

"—" means not evaluated: the library was ruled out before that point (see below).

### looplab/fsm

The most starred Go FSM, maintained (release in August 2026), no dependencies.

- Pros: simple event table (`{Name, Src: []string, Dst}`) that reads like our transition table;
  string states match our `TEXT` column; native Mermaid export; `SetState` for explicit repairs;
  `AvailableTransitions` for the app.
- Cons: the machine owns its current state, so each request builds one from the row and copies
  the result back. One destination per (event, source): release would need an event per prior
  status (`release_to_draft`, `release_to_queued`) or `SetState`. Guards are cancel-in-callback,
  so they are not visible in introspection or diagrams. `Can` does not run guards.

### qmuntal/stateless

A port of .NET Stateless (UML statecharts). Maintained (release February 2026), no dependencies.

- Pros: external storage is built in (accessor/mutator closures), which is exactly our shape:
  the accessor returns the row's status, the mutator does the conditional `UPDATE` inside the
  transaction. First-class guards with descriptions; `PermitDynamic` covers release to
  `prev_status`; `PermittedTriggers` gives the app its buttons; `OnEntry`/`OnExit` host the side
  effects; `FiringQueued` gives run-to-completion. Hierarchical states could model "not started"
  (`draft`, `queued`, `on_hold`) as a superstate for cancel and hold.
- Cons: `State` and `Trigger` are `any`, not generics, so type safety comes from our own named
  types and a test. DOT only; Mermaid would need a small converter or a hand-kept diagram checked
  by a test. No "set state" API: forced jumps must be explicit triggers or direct store writes.
  The README is partly stale (it says unhandled triggers panic; the code returns an error).
  Fewer stars than looplab.

### cocoonspace/fsm

Small and fast (its README benchmarks about 12× faster than looplab), but no release or commit
since 2021, no locking, int-only states, no introspection or export. Not maintained enough.

### hishamk/statetrooper

Generic, Mermaid export, JSON-serializable history. But it is a transition-rule checker only (no
events, no callbacks), has no tagged release and calls itself pre-1.0. It is close to what a
hand-written table gives us, with less control.

### qor/transition

Tied to GORM v1 (and pulls qor/admin, MySQL and Postgres drivers through `go.mod`). We use
`database/sql` directly. Ruled out.

### pancsta/asyncmachine-go

Active, but a different model ("state machine which runs code": many states active at once,
relations between them). Too much for an eight-status lifecycle. Ruled out.

### Not a library: a hand-written table

A `map[status][]transition` in `internal/model` plus a test. Zero dependencies and fully typed,
but it gives up guards, dynamic targets, callbacks and diagrams unless we write them. Listed as the
baseline the libraries have to beat. The request was for a library, so it is not the
recommendation.

---

## 4. Swift options

The iOS app does not own task state: it reads tasks from the server and calls endpoints. Under the
design rule it should not even decide which buttons to offer: the server tells it. So it needs no
state machine at all, and this section only confirms that no Swift library would change that.

| | Tinder/StateMachine | ReactKit/SwiftState | DenTelezhkin/Transporter | albertodebortoli/Stateful | square/workflow-swift |
|---|---|---|---|---|---|
| License | BSD-3-Clause style (Match Group) | MIT | MIT | MIT | Apache-2.0 |
| Stars | 2,075 | 907 | 278 | 112 | 374 |
| Last release | 0.3.0, 2021-11-19 | 6.0.0, 2019-06-16 | 3.2.0, 2019-05-27 | 3.0.0, 2026-01-21 | v7.0.0, 2026-10-09 |
| Last commit | 2024-03-25 | 2020-12-09 | 2026-04-09 (dependency bump) | 2026-01-20 | 2026-12-16 |
| Notes | Kotlin + Swift, events and side effects, SPM | dormant | dormant | actor-based (async), swift-tools 6.2, iOS 13 | UI architecture framework, not an FSM |

The ReactiveCocoa/Rx-based options (inamiy/RxAutomaton, ReactiveAutomaton, Harvest) are archived.

None is a good fit: the maintained ones (Stateful, workflow-swift) solve a different problem, and
the best known one (Tinder) has had no release since 2021. Recommendation for iOS: **no library,
and no status rules either**. The server sends the allowed actions; the app's `actions(for:)`
switch and the other Swift rule copies are deleted, not kept as a fallback (a fallback is a second
copy of the rules, which is what this refactor removes). See step 7 below.

---

## 5. Recommendation

**Use `qmuntal/stateless` on the server**, with external storage over the `tasks` row, and make
the server the only owner of the transition table. iOS gets only the result: per task, the
actions it may offer and the status to display.

Why stateless over looplab: our state lives in SQLite and our writes are compare-and-set
updates. Stateless is designed for external storage, and it has the two features our lifecycle
needs that looplab lacks: real guards and dynamic destinations (release). looplab's advantages
don't matter here: Mermaid export is covered by a test that checks the hand-kept Mermaid against
`ToGraph`, and `SetState` is not wanted, since there is no forced jump.

Decided in review: stateless. looplab/fsm is not a fallback.

### Shape of the refactor

1. **`internal/lifecycle` (new package).** Named types `Status` and `Trigger`, and one
   `Configure` function that builds the table:

   | Trigger | From | To | Guard |
   |---|---|---|---|
   | `approve` | draft | queued | — |
   | `move_to_draft` | queued | draft | — |
   | `cancel` | draft, queued (superstate "not started"), running | cancelled | — |
   | `hold` | draft, queued | on_hold | — |
   | `refresh_hold` | on_hold | on_hold (internal transition) | — |
   | `release` | on_hold | `prev_status` (`PermitDynamic`) | — |
   | `claim` | queued | running | — |
   | `launch_failed` | queued | needs_review | — |
   | `complete` | running | completing | — |
   | `retry_merge` | needs_review | completing | — |
   | `merged` | completing | done | — |
   | `merge_failed` | completing | needs_review | — |
   | `session_lost` | running | needs_review | — |
   | `resolve` | needs_review | done | — |

   `cancelled` and `done` are final: no trigger leaves them. Un-cancel (`cancelled → draft/queued`)
   and reopening `done`, both possible through PATCH today, go away. The only odd transition kept
   is `running → cancelled`, through `cancel`.

   **The trigger name is the word.** It is what the API path takes, what the app's button says,
   what the CLI prints, what the history table stores and what pushes refer to. There is no
   separate label anywhere; the only change allowed on display is formatting (underscores to
   spaces, capitalization): `move_to_draft` shows as "Move to draft", `retry_merge` as "Retry
   merge". So today's "Mark Done" becomes "Complete" and "Mark Resolved" becomes "Resolve". A
   trigger is named for how it should read to the user; renaming one is a server change plus a
   history migration, never a label tweak.

2. **Store.** A `fire(tx, id, trigger, args)` helper builds a machine per call with
   `NewStateMachineWithExternalStorage`: the accessor returns the status read in the tx; the
   mutator runs `UPDATE tasks SET status=? … WHERE id=? AND status=?` and fails with a conflict if
   no row changed. That keeps today's race safety, and it is fine with the single connection
   because everything runs inside one `inTx`. `HoldTask`, `ReleaseTask`, `ClaimTask`,
   `CompleteTask`, `MarkMerged` and the new transitions handler call `fire`; `updateTask` no
   longer touches `status`. Bulk paths (`settleDrafts`, `ApproveProject`, `ReleaseExpiredHolds`)
   loop over rows and fire per task, so each change gets its history row (a set-based `UPDATE`
   would skip it). `fire` also takes the actor, for the history.

3. **History table.** A new migration adds:

   ```sql
   CREATE TABLE task_transitions (
     id          INTEGER PRIMARY KEY,
     task_id     INTEGER NOT NULL REFERENCES tasks(id),
     trigger     TEXT NOT NULL,
     from_status TEXT NOT NULL,
     to_status   TEXT NOT NULL,
     actor       TEXT NOT NULL,  -- user, agent, runner, reaper, orchestrator, system
     created_at  DATETIME NOT NULL
   );
   CREATE INDEX task_transitions_task ON task_transitions(task_id, id);
   ```

   The mutator inserts the row in the same transaction as the status `UPDATE`, so a change and
   its record commit or roll back together. A lease expiry is `release` with actor `system`; a
   `refresh_hold` heartbeat is not recorded (it changes no status and would flood the table).
   `ApproveProject` rewriting a held task's `prev_status` is not a transition either, so it is
   not recorded. The table is for debugging the reaper and merges; nothing reads it in the normal
   flow, and the app does not need it.

4. **Side effects as entry actions.** `completed_at` on entering `done`, deploy re-wiring on
   entering `cancelled` (nothing leaves it any more), and orchestrator queuing on release.
   Cancelling a running task also has to stop its agent: the store only writes the status, and
   the runner's reaper, which already lists tmux sessions, kills the session of any task that is
   now `cancelled`. The worktree and branch are left as they are. If the agent calls
   `complete_task` before the reaper gets there, `/complete` answers 409 and nothing merges. Pushes stay out of the
   machine: the API compares before and after as `taskEvent` does now, or reads the trigger
   (`merge_failed` → push), which is clearer.

5. **API.** Every status change goes through `POST /api/tasks/{id}/transitions/{trigger}`,
   which answers **409** with the permitted triggers when the trigger isn't allowed. PATCH
   `/api/tasks/{id}` is limited to title and prompt and answers 400 when the body has `status`.
   `MarkMerged` takes `merged`, `merge_failed`, `session_lost` or
   `launch_failed` as distinct triggers, so the reaper can't overwrite a `completing` task.
   `/complete` answers 409 instead of a silent no-op.

   `needs_review` stays one status. The three ways in (`merge_failed`, `session_lost`,
   `launch_failed`) write their cause as a message in the task's existing `error` field, and the
   history row keeps the trigger itself, so the cause is never lost and no status is added. Leaving
   `needs_review` (`retry_merge`, `resolve`) clears `error`.

6. **Jumps:**
   - Hold/release: `hold` and `release` triggers; release uses `PermitDynamic` reading
     `prev_status`. `ApproveProject` rewriting a held task's `prev_status` stays a data update
     (not a transition), done in the same tx.
   - Retry merge: `retry_merge` (needs_review → completing); the runner merges as now.
   - Mark resolved: `resolve` (needs_review → done), skipping the merge on purpose.
   - No forced jump. There is no repair command and no status write outside the machine; every
     change, the CLI's included, is a trigger the table permits.

7. **iOS becomes a renderer.** The server computes everything the app shows, in each task of
   every API response:

   - `actions`: an ordered list of `{trigger, style}` (style is `default` or `destructive`),
     built from `PermittedTriggers` with guards applied. The server decides the order. There is
     no `label`: the button shows the trigger, formatted.
   - `display_status`: what a list shows, so a held draft reads as `draft` (today's
     `effectiveStatus`, including the empty-`prev_status` fallback, moves to Go).
   - `needs_approval`: always sent, true or false (today it is left out when false).
   - `holdable`: true when `hold` is permitted.

   The app then:

   - draws one button per entry in `actions`, titled with the trigger run through one generic
     formatter (underscores to spaces, first letter capitalized; no per-trigger wording), and,
     on tap, calls
     `POST /api/tasks/{id}/transitions/{trigger}` with the trigger string it was given. It has no
     trigger→endpoint map and no per-status switch.
   - takes the hold when `holdable` is true and keeps refreshing it on its timer; when to hold is a
     server answer, the timer is just mechanics.
   - groups and filters by `display_status` and `needs_approval` (`draftTaskIDs`,
     `NextDraftTasks`, the approval tag) instead of reading `status` and `prev_status`.
   - on a 409, shows the server's message and reloads the task; no retries, no optimistic
     status change.

   Deleted from `ClaudioCore`: `TaskDetails.actions(for:)`, `TaskHold.canHold` and
   `effectiveStatus`, and `TaskApproval.isNeeded`'s fallback. `TaskStatusText` keeps only that
   generic formatter, used for statuses and triggers alike. There is no `GET /api/task-lifecycle` for the app: it never needs the table.
   The only Swift tests left are decoding and "renders what it is given".

8. **Tests and docs.** A table-driven test that fires every trigger from every status and checks
   allowed or refused, and that each allowed one writes exactly one history row (none for
   `refresh_hold`); a test that the Mermaid diagram in the docs matches `ToGraph()`'s edges;
   existing store and runner tests keep passing unchanged where behaviour is unchanged.

Touches: `internal/model` (types), new `internal/lifecycle`, `internal/store` (`tasks.go`,
`hold.go`, `projects.go`, `review_decide.go`, a migration for `task_transitions`), `internal/api` (`tasks.go`, `notify.go`),
`internal/runner` (`runner.go`, `reaper.go`, `client.go`), and on iOS, mostly deletions:
`ios/Sources/ClaudioCore` (`TaskDetails.swift`, `TaskHold.swift`, `GraphModels.swift`,
`InboxGrouping.swift`, `APIRoutes.swift`), `TaskDetailsView.swift` and `InboxView.swift`.

### Risks

- **Behaviour change for clients.** Requests that succeed today start failing: PATCH with
  `status` (400), duplicate `/merged` and `/complete` from the wrong state (409). The runner must treat a
  conflict on `merged`/`session_lost` as "someone else already moved it", not as an error to retry.
- **Two layers of truth.** The machine decides; the conditional `UPDATE` must still guard races.
  If they disagree (e.g. a bulk `UPDATE` not built from the table), the table stops being the
  single source. Mitigated by building every `WHERE status IN` from the table.
- **`any`-typed states** in stateless: a typo in a status compiles. Mitigated by named constants
  and the exhaustive test.
- **Per-request machines.** Building the configured machine on every call is cheap but should be
  done from one immutable config to avoid drift; measure if the runner's polling path gets hot.
- **Old data.** Rows already in odd states (e.g. `on_hold` with an empty `prev_status`, handled
  today by falling back to `draft`) must stay readable; the dynamic release keeps that fallback.
  With no forced jump, a row stuck in a state the table cannot leave can only be fixed by a
  one-off migration, reviewed like any other change. Rows that predate the history table have
  no history; that is expected, not an error.
- **iOS versions.** The installed app still sends PATCH `status`. Ship the server first with the
  new fields, the transitions endpoint and a temporary PATCH `status` → trigger mapping for the
  deploy window only; then ship the app, which uses the transitions endpoint and the new fields
  only; then remove the mapping, so PATCH takes title and prompt only as decided. The mapping is
  not a supported API, and the app has no fallback for an older server: with one server and one
  phone that we deploy ourselves, neither is worth a second copy of the rules.
- **Cancelling a running task.** Between the status write and the reaper's next pass the agent
  keeps working in its session. That is harmless (its `complete_task` gets 409), but the session
  lingers for up to one reaper interval.
- **Logic creeping back into the app.** A new button or filter is tempting to write as a Swift
  `switch` on `status`. Rule for reviews: the app may compare `status` only to pick an icon or
  colour; anything that decides what the user may do comes from the server.

---

## 6. Open questions

None. Everything this document asked has been decided:

- Version 2 review: the library (stateless), PATCH `status` (replaced by
  `POST /transitions/{trigger}`, PATCH limited to title and prompt) and the odd transitions
  (only `running → cancelled`).
- Version 3 review:
  1. Transitions are recorded in a `task_transitions` history table (step 3).
  2. No forced-jump command for repairs, CLI or otherwise (step 6).
  3. No per-action labels: the trigger name is the word everywhere, and only formatting such as
     capitalization is applied (step 1 and step 7).
  4. `needs_review` stays one status; the cause goes in `error`, and the trigger in the history
     (step 5).
