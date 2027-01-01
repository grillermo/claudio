# Task lifecycle

The only transition table is `internal/lifecycle/machine.go`. This page shows it; a test
(`internal/lifecycle/diagram_test.go`) fails when the two differ. Design:
`docs/superpowers/specs/2026-12-23-task-state-machine-design.md`.

Every edge label is a trigger. `hold` on `on_hold` only moves the lease (no history row).
`force_run` changes no status and writes no history row either (see "Forced tasks").
`approve`, `move_to_draft` and `force_run` from `on_hold` are guarded on `prev_status`. Nothing leaves `done`
or `cancelled`.

```mermaid
stateDiagram-v2
    [*] --> draft
    [*] --> queued
    draft --> queued: approve
    on_hold --> queued: approve
    queued --> queued: force_run
    on_hold --> on_hold: force_run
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

`approve`, `force_run`, `move_to_draft`, `complete`, `retry_merge`, `resolve`, `cancel`.

| Status | Buttons |
|---|---|
| `draft`, `on_hold` (prev `draft`) | Approve · Cancel |
| `queued`, `on_hold` (prev `queued`) | Force run (unless already forced) · Move to draft · Cancel |
| `running` | Complete · Cancel |
| `needs_review` | Retry merge · Resolve |
| `completing`, `done`, `cancelled` | none |

## API

### Firing a trigger

`POST /api/tasks/{id}/transitions/{trigger}` is the one way to change a task's status. The
lifecycle table decides whether the trigger is allowed; the route only maps the request and the
errors. The body is optional JSON (`model.TransitionRequest`):

| Field | Meaning |
|---|---|
| `actor` | `user` (default), `agent`, `runner`, `reaper`, `orchestrator` or `system`. For the history only |
| `summary` | `complete`, `retry_merge`: the handoff summary |
| `error` | `merge_failed`, `session_lost`, `launch_failed`: what went wrong |
| `lease_seconds` | `hold`: lease length (capped at one hour; 0 means the default) |
| `holder` | An id the client makes up for each open editor. `hold` and `release`, and `approve` and `move_to_draft` sent from that editor (see below). Absent: the one holder all older clients share |
| `expected_revision` | The task `revision` the caller acted on. A task that has moved past it answers 409 with `code: "stale"`. Absent: no check |
| `runner_machine`, `tmux_session`, `worktree_path`, `branch` | `claim`: the first two are required |

| Code | When |
|---|---|
| 200 | The trigger was accepted; the body is the task as it is now (still `on_hold` when another editor holds it) |
| 400 | Unknown trigger, bad actor, bad id or bad `lease_seconds` |
| 404 | No such task |
| 409 | The trigger is not allowed from the task's status, another writer won the race, or the task moved past `expected_revision` (`code: "stale"`). The body is `{error, status, permitted, task}`: `permitted` lists the user-facing triggers the task allows now |
| 422 | The trigger lacks arguments it needs (`claim` without `runner_machine` and `tmux_session`) |

A fired trigger publishes `task.updated` on the hub (the hold lease refresh included).

### Forced tasks

`force_run` sets `forced` on a queued task (or a held one that returns to the queue), so it runs
past the agent cap. A second `force_run` answers 409.

- `GET /api/runner/next` hands out a ready forced task before the other queued ones, also when the
  server's cap is full and when the runner sends `can_run=0` (its own `-slots` are full).
- Forcing skips only the cap: the task still waits for its task and question dependencies, and is
  not handed out while it is on hold.
- While it runs it takes no slot, in the server's cap or in the runner's `-slots`. `load` in
  `GET /api/orchestrate/jobs` counts it in `forced`, not in `running`.
- The flag lasts while the task is queued, on hold on its way back to the queue, or running
  (`lifecycle.KeepsForce`). A launch the server refused (the task was edited meanwhile) leaves the
  task queued, so its relaunch is still forced. Moving it to draft, cancelling it, completing it, a
  failed launch and a lost session clear it. A retried merge is not forced; merges have no cap.
- Like `priority`, it does not change `revision`, so a runner launching the task keeps its claim.

### Several editors

Each `holder` has its own lease, and `hold_until` is the latest of them. While another holder's
lease is live, a `release`, `approve` or `move_to_draft` on an `on_hold` task answers 200 with the
task still `on_hold`, and only ends the caller's lease. `approve` and `move_to_draft` also change
`prev_status` (and `revision`), so they take effect when the last editor releases or its lease
runs out. No history row is written until then. `cancel` and delete end every lease. The legacy
routes send no `holder`, so they act as the shared one.

The apps hold a task while its title or prompt is being edited, and a draft that waits for its
orchestrator pass (`orchestrator_needed`, in a project or not) for as long as its details are open
in the foreground (`TaskHold.isNeeded`).

### The first ten seconds of a new task

A task created through `POST /api/tasks` that needs an orchestrator pass starts `on_hold`
(`prev_status` `draft`) for 10 seconds (`model.NewTaskHold`), so the user can still open it and add
what they forgot. This holds for every client; none has to ask for it.

- The lease has a holder of its own, `server:new-task` (`model.NewTaskHolder`), so the rules of
  "Several editors" apply: an editor that opens the task extends the hold, and one that leaves
  early does not end the ten seconds. A transition sent with that holder answers 400.
- Nothing queues a pass until the hold ends, and a pass that is already running leaves the task
  alone. An `approve` during the window takes effect when the hold ends.
- When the last lease ends the task goes back to `draft`, `task.updated` is published and the pass is
  queued. `Server.ReleaseHolds` does this on a timer set to the next `hold_until`, for every hold, and
  the event wakes the runner's long poll. The lease is in the database, so a restart during the
  window changes nothing.
- A repeated `client_key` returns the first task and starts no new window.
- Tasks the server or a pass creates (deploy tasks, conflict fixes, suggestions) and a deploy task
  added to a project get no window.

### Images of a task

A task can carry up to 10 images (`model.MaxTaskImages`), the ones the user attached to the request.
They share the files, limits and sweep of document reviews (`internal/store/review_images.go`).

1. Upload each file with `PUT /api/review-images/{sha256}`, the file as the body and its SHA-256 in
   lowercase hex in the address. PNG or JPEG, 5 MiB and 25 megapixels at most. Repeating it is
   harmless.
2. Create the task within a day, with the hashes in paste order:

   ```json
   {"app": "claudio", "prompt": "Make it look like this", "client_key": "…", "images": ["<sha256>"]}
   ```

   A hash repeated in the list counts once. One that was never uploaded, or more than 10 different
   ones, answers 422 and creates nothing. A repeat with the same `client_key` and `images` returns
   the first task; other `images` under that key answer 409 with code `key_reused`.

Every task in an answer or event then has `images`, in the same order. The field is absent when there
are none. `url` is relative when the server has no `CLAUDIO_PUBLIC_URL`:

```json
"images": [{"sha256": "…", "mime": "image/png", "width": 1290, "height": 2796, "url": "https://claudio.example/api/review-images/…"}]
```

- Every task that replaces a draft (`replace_task_id`) gets the draft's images. So does every task
  that a project revision adds or edits, from the revision's information task, after the images it
  already has. These copies are not limited to 10. The deploy task the server adds by itself gets
  none. Moving a draft to another app keeps its images.
- Deleting a task removes its links. The daily sweep deletes a file once no task or review links it.
- The runner downloads the files to `claudio-task-images/` in the worktree's git dir and lists their
  paths under `## Attached images` in the prompt. An image it cannot download is logged and listed
  with its URL; the task still runs. A pass gets the images of the draft it places the same way, in
  a folder that is deleted when it ends.

### The runner's claim

The runner claims with `expected_revision` set to the revision its prompt was built from. A claim
answered 409 or 404 (the task was edited, held, taken or deleted) stops the session it just
started. When the server cannot be reached it retries, and stops the session if the claim never
gets through. A 409 on a retry counts as claimed when the task already has that session.

### Orchestrator passes

One pass runs at a time, across every app. The drafts that wait for one to place them
(`model.Task.AwaitsPlacement`: `draft`, `orchestrator_needed`, no `project_id`) stand in one order
for all apps, `placement_order`, the lowest first. The Queued list of the apps shows them that way.

- A new draft goes last. A held draft leaves the list and comes back to its place.
- `PUT /api/tasks/placement-order` changes the order (see "History and edits"). It has nothing to do
  with `priority`, which orders the queued tasks.
- Each queued job has a turn, by age. The jobs that only place drafts share their turns: the one for
  the app of the top draft takes the first (`queueOrder` in `internal/store/placement_order.go`). A job
  for an approved spec, plan or document, for feedback on a revision, or with a summary of its own
  keeps its turn. `GET /api/orchestrate/jobs` lists the queued jobs in this order.
- When a job is claimed, the server records the first draft of its app in the job's
  `place_task_id`, and the pass places that one, also a document's pass after its document. Until the
  pass ends that draft has `being_placed: true`. A reorder does not change a pass that has started;
  one that goes back to the queue takes the draft that is first when it is claimed again.
- A follow-up that waits for a pass but is in its project already is not in this order. It is decided
  when no draft of its app waits to be placed.

A pass works from the drafts as they were when its job was claimed. A draft whose title or prompt
the user edited since then is not retitled or replaced, and, if it was waiting for the orchestrator, keeps waiting. A held
draft is not retitled or replaced either. When the draft to replace was held or edited:

- A job with a document (an approved spec, plan or other document) applies nothing and goes back to `queued`, to
  run again.
  Its moves to another app (below) are kept.
- Any other job drops the replacement tasks and applies the rest; a later pass places the draft.

The same happens, in the old app, when the draft was moved to another app meanwhile. In both cases
the app's other unplaced drafts keep waiting for the next pass.

A draft that is the information task of a proposed project revision (`revision_review_id` is set)
refuses `approve` with 409, is skipped when its project is approved, and cannot be replaced by a pass,
until the review is decided. See "Changes to a project" in [document-review-guide.md](document-review-guide.md).
When the user edited that draft, or a task the revision changes, after the job was claimed, the pass
applies nothing and its job goes back to `queued`.

A follow-up of a project task that has not started is decided by a pass of its own: it either becomes
the information task of a revision or stays a normal task. The runner lists the drafts that pass left
alone in `waiting_task_ids`, and so does a pass over a document for the follow-ups it did not look at.
Those drafts keep waiting, and a job is queued for them.

While a draft is held, a pass never gives it a project or approves it. It may still add an edge to
or from it: an edge is not a placement, and the pass that later replaces the draft hands it on. A
release (or a lease that runs out) queues a pass for a draft that still waits for one. A draft that
was on hold when a pass was claimed keeps waiting for the next one, even if it was released before
that pass ended. Retrying a
failed pass makes the held drafts it failed wait again too.

### Moving an unplaced draft to another app

`PATCH /api/tasks/{id}` with `app` moves a task while it is *unplaced* (`model.Task.Unplaced`, "Not
placed yet" in the apps): `orchestrator_needed`, no `project_id`, and `draft`, or `on_hold` with
`prev_status` `draft`. The task may be held or not.

- The name is treated as in task creation: trimmed, not empty (422), and `new-app` or `new app` in
  any case is stored as `New App`. `GET /api/app-folders` lists the choices.
- In any other state a different app answers 409 with `code: "app_locked"` and the current `task`,
  and nothing in the request is saved. The task's own app is never a change.
- With `base_revision`, an app that someone else changed after that revision answers 409 with
  `code: "stale"` and `"app"` in `fields`. An edit of the title or prompt does not conflict with it.
- The new app's pass is queued at once, or by the release when the draft is held. A pass of either
  app that was already running leaves the task alone.
- Edges whose other end is not in the new app are removed, as the orchestrator never links two
  apps. An approved task that waited for the draft goes back to `draft`, as when a task is deleted.
  Moving the draft back does not restore them.
- The apps offer the move as the app dropdown in the task's details. They read the `app` of the
  answer, since an older server ignores the field and answers 200.
- It publishes `task.updated` for the task and for each task that waited for it, and
  `dependency.deleted` for each edge removed.

#### Moves by the orchestrator

A pass that finds a misfiled unplaced draft asks the user (`ask_question`) and returns the answer in
its result; there is no tool for it:

```json
{"move_tasks": [{"task_id": 40, "app": "mema", "reason": "..."}], "keep_app_task_ids": [41]}
```

- The server applies a move as the `PATCH` above does (`store.applyMoves`): the draft stays unplaced,
  the new app's pass is queued, and the old app's other unplaced drafts wait for their own pass.
- Either answer, and a move by the user, sets the task's `app_confirmed`. No pass asks about such a
  draft or moves it again; the user still can.
- The runner sends the `revision` the pass read. A draft that was held, edited, moved, started or
  deleted since is left alone, and the rest of the pass is applied.
- The pass fails (422, checked in the runner first) when a move names an app that is not a folder of
  the apps directory, the same app or New App, a task that is not an unplaced draft or has
  `app_confirmed`, or a task the result also keeps, replaces or names in an edge.
- The answer lists `moved_tasks` and `removed_dependencies`, published like those of a `PATCH`.

`POST /api/tasks/{id}/app` is something else: the runner's, for a New App task whose folder it has
just created.

### Task fields

Every task the API returns carries `status` and `prev_status` (set while `on_hold`), plus the
fields the app renders from:

- `display_status`: `prev_status` while on hold (`draft` when empty), else `status`.
- `needs_approval`: always present.
- `holdable`: whether the task may be held and its title and prompt edited.
- `actions`: `[{trigger, style, confirm}]`, the buttons to show, in display order (the table
  above). `confirm`, when present, is the text to ask before posting the trigger.
- `forced`: always present; see "Forced tasks".
- `placement_order` and `being_placed`: only on a draft that waits to be placed; see "Orchestrator
  passes".
- `revision`: counts the changes to the title, prompt, app (moved by the user), shown status and incoming edges. Holds and
  releases do not change it. Clients send it back to act only on what they had on screen.

### History and edits

- `GET /api/tasks/{id}/transitions` lists the task's status history, oldest first (404 for an
  unknown task).
- `PATCH /api/tasks/{id}` takes `title` and `prompt`. A task that is not holdable answers 409
  when the edit changes either. With `base_revision`, a text that someone else changed after that
  revision is not overwritten: 409 with `code: "stale"`, `fields` and the current `task`. Without
  it (older clients) the last write wins. It also takes `app` (see "Moving an unplaced draft to
  another app"). A `status` in the body still works as a legacy mapping (below).
- `PUT /api/tasks/{id}/priority` takes `{"priority": N}` and publishes `task.updated`. Among the
  queued tasks that are ready, the runner gets the highest `priority` first, then the oldest.
  The default is 0. It never overrides a dependency and does not change `revision`.
- `PUT /api/tasks/order` takes `{"task_ids": [...]}`, the queued tasks in the order they should run
  (the app's Queued list after a drag). In one transaction it raises only the priorities that
  order needs, publishes `task.updated` for each task changed, and answers the listed tasks in
  that order. Ids that are no longer queued are left out. A task queued later has priority 0, so it
  runs after them. An empty list or a repeated id answers 422.
- `PUT /api/tasks/placement-order` takes the same body: the drafts that wait for the orchestrator,
  in the order it should place them. The listed drafts exchange their places among them, so drafts
  that are not listed stay where they are. It publishes `task.updated` for each draft that changed
  and answers the listed ones in that order; ids that no longer wait are left out. It does not
  change `revision`.
- `DELETE /api/tasks/{id}?expected_revision=N` answers the same 409 when the task has changed.
  Queued tasks that waited for a deleted unfinished task go back to `draft`, except the deploy task of the same project.
  The task's open and answered questions are soft-deleted in the same transaction, their dependency edges removed, and `question.deleted` published for each (refreshing the badge when any was open); waiting callers on `/api/wait` return immediately with `done: true, deleted: true`.
- `POST /api/projects/{id}/approve` queues the project's drafts. With `task_ids`, only the listed
  ones: `left` in the answer counts the others, and the project is marked approved only when it
  is 0. An empty list approves none; without the field every draft is approved.

### Pushes by trigger

The push follows the trigger fired, not a comparison of statuses:

| Trigger | Push |
|---|---|
| `merge_failed` | `merge_failed` |
| `session_lost`, `launch_failed` | `needs_review` |
| `merged` on a deploy task | `project_done` |
| anything else | none |

### Legacy routes (deleted at the cutover)

These stay so old runners, proxies and apps keep working. Each logs `legacy route ... used by ...`;
they go once a day passes without a line.

| Legacy call | Fires |
|---|---|
| `POST /claim` | `claim` (actor runner); a refusal answers 409 with the bare task |
| `POST /complete` | `complete` from `running`, `retry_merge` from `needs_review` (actor agent); else 409 |
| `POST /merged {ok:true}` | `merged` |
| `POST /merged {ok:false}` | `merge_failed` from `completing`, `session_lost` from `running`, `launch_failed` from `queued`; else 409 |
| `POST /hold` | `hold` (a second call refreshes the lease) |
| `POST /release` | `release`; a task not on hold is returned unchanged with 200 |
| `PATCH {status:"queued"}` | `approve` |
| `PATCH {status:"draft"}` | `move_to_draft` |
| `PATCH {status:"cancelled"}` | `cancel` |
| `PATCH {status:"done"}` | `resolve` |
| `PATCH {status:"needs_review"}` | refused with 409 |
