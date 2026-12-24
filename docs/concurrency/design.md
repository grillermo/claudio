# Concurrent edits: design

How the iPhone app, the Mac app, the runner and the orchestrator work on the same data without
losing any of it. This is the shared approach behind the plans in [`README.md`](README.md). The
problems are in [`audit.md`](audit.md) and [`live-tests.md`](live-tests.md); ids such as T1 refer
to them.

## Principles

1. **The server decides.** Conflicts are detected in the transaction that writes. The app shows
   what the server says (`ios/AGENTS.md`): no retry after a 409 and no optimistic change.
2. **A client says what it was looking at.** Every write that depends on what was on screen names
   that version. If it is out of date, nothing changes and the user sees the current state.
3. **Typed text is never thrown away.** If it cannot be saved, it stays on the device and can be
   copied or discarded by its author.
4. **Nothing is sent behind the user's back.** Drafts written offline wait for a tap.
5. **Old clients keep working.** Every new field is optional, and leaving it out gives today's
   behaviour. New apps also work with an older server, without the protection.

| Write | How a conflict is prevented |
|---|---|
| Task title, prompt and app | `base_revision`, checked per field |
| Task actions, delete | `expected_revision` for the whole task |
| Approve project | The ids of the drafts on screen |
| Hold and release | One lease per open editor |
| Runner's claim | `expected_revision` of the task that was handed out |
| New task, new comment | `client_key`, so a repeat is the same item |
| Comment edit | `expected_updated_at` |
| Review decision | The list of comments on screen |
| Answer | First answer wins, as today; the app keeps the other text |

## 1. Task revision

Each task has a `revision` number. It goes up when something the user can see and act on changes:
title, prompt, app (moved by the user), status, or a dependency added or removed. Holding and releasing do not change it,
or two editors would constantly invalidate each other. SQL triggers raise it for texts and links,
so no writer can forget; the state machine raises it for the status.

Three more columns remember at which revision the title, the prompt and the app last changed.

## 2. Conditional writes

| Request | New, optional | Refused when |
|---|---|---|
| `PATCH /api/tasks/{id}` | `base_revision` | a text or app sent here was changed after that revision |
| `POST /api/tasks/{id}/transitions/{trigger}` | `expected_revision` | the task is at another revision |
| `DELETE /api/tasks/{id}` | `?expected_revision=` | the same |
| `POST /api/projects/{id}/approve` | `task_ids` | never; other drafts stay drafts and are counted in `left` |

A refusal is the 409 body that exists today (`error`, `status`, `permitted`, `task`) plus
`code: "stale"` and, for an edit, `fields`. The apps already swap in `task` from a 409.

**Edits are checked per field.** The app sends only what the user changed. A title from the Mac and
a prompt from the phone both survive. If both changed the prompt, the second one sees the other
text next to their own and picks one.

**Deleting** a task others wait for moves its queued dependents back to draft, so none starts
without the work it needed. The dialog says so.

**Cancelling** a running task asks first. The server sends the question in `actions[].confirm`.

## 3. Holds, hand-out and orchestrator passes

- A hold belongs to an **editor** (`holder`, an id made by the screen). The task leaves `on_hold`
  when the last one lets go. Older clients share one empty id.
- Approve or Move to draft while somebody else is typing is remembered and takes effect when they
  finish.
- The app holds a task while a field has focus, a mic is recording, or there is **unsaved text**,
  until 10 minutes after the last input. A forgotten cursor cannot block a task, and hiding the
  window does not expose half-typed text.
- A draft the orchestrator has not placed yet ("Not placed yet") is held from the moment its
  details open, with no focus or edit needed and no idle limit. Leaving the screen, or going to the
  background with no unsaved text, releases it; coming back holds it again.
- The runner claims the **revision it was handed**. If the task was edited, held or deleted in
  between, the claim is refused and the runner kills the session it just started. The task is
  handed out again with the new text. A claim lost to the network is retried, then checked.
- An orchestrator pass leaves alone a draft the user edited, or moved to another app, after the pass read it. That draft
  waits for the next pass.

## 4. Creating things once

The client makes a key per request (`client_key`) and sends it again on Retry. The server keeps the
key for 30 days with what it made and a hash of the content:

- same key, same content: the first item again, and no second event;
- same key, other content: 409 `key_reused`. The app makes a new key whenever the app or the text
  changes, so this only points out mistakes.

A fix task names the task it fixes (`fixes_task_id`). The server refuses a second open fix
(`fix_exists`, with the first one) and a fix for something already solved (`nothing_to_fix`).

## 5. Live sync

Events stay what they are: a hint that something changed, with the changed item. There is no
history of events. Instead, the app makes sure it never has a gap it does not know about:

- **Connect, then fetch.** The socket opens first. Once the server answers a ping, everything is
  fetched. Only then does the app say "Connected".
- **Events during a fetch** are applied again on top of the fetched lists.
- **Ping every 20 s**, with 10 s to answer. A silent connection is closed and opened again.
- **Failed fetches are retried** after 1, 2, 4, 8, then 15 s.
- **Coming to the front** always refetches, also when switching apps on the Mac.
- **Screens are counted.** Each window says which graph or queue it shows, and all of them are
  kept current.
- **Every change has an event.** Passes, job retries and new reviews now also announce the tasks
  they changed. Settings events are read by the app.

A question the user deletes from the inbox stays readable for the agent that waits for its answer.

## 6. Document reviews

- A comment is created with a `client_key` and edited with `expected_updated_at`.
- A decision lists the comments that were on screen (`seen`). If there are others, it is refused,
  the page shows them, and the user decides again.
- When an agent publishes a new version over one that is still open, the old version's comments are
  returned to that agent in the answer to `create_review`.
- The page keeps the note and the open comment on the device until this page has sent them. If the
  review was closed elsewhere, they are shown with **Copy** and **Discard**.
- The page looks for news every 15 s while visible. It stays readable when the network goes away.

## 7. Offline

| Situation | What happens |
|---|---|
| Typing in a task or an answer without a network | The text is kept on the device, also when the app is closed |
| Coming back online | The screen updates around the text. The user taps Save or Send |
| The other device changed the same field meanwhile | Both texts are shown; the user picks |
| The task started, was cancelled or deleted meanwhile | The text is shown with Copy and Discard |
| A create whose reply was lost | Retry returns the task that was made |
| A push tapped offline | It opens after reconnecting |

A half-typed **new** task is not kept when the app is closed. See the open items.

## 8. Seen marks

Which completed tasks were seen is shared through the server. Marks are only added, never removed,
so two devices can be merged in any order without conflicts.

## Rejected alternatives

| Alternative | Why not |
|---|---|
| Send offline edits automatically on reconnect | Text written an hour ago could start or change an agent's work with nobody looking. It also needs a persistent queue in an app that is meant to stay simple |
| Merge texts automatically (CRDT, three-way merge) | A prompt merged from two edits may say what neither meant. With one user on two devices, conflicts are rare and picking takes a second |
| One version for the whole task, also for edits | Any status change would refuse a harmless title edit |
| `updated_at` instead of a counter for tasks | Two changes in the same millisecond look equal, and there are several writers. For comments, which have one writer path and already carry it, it is enough |
| Numbered events with replay after a reconnect | Needs stored history and rules for gaps. Fetching everything takes a few small requests on a home network and cannot drift |
| Polling instead of events in the app | Slower to show changes and more traffic. The review page polls because it has no socket and is open briefly |
| Locking a task for one device | The other device would be blocked whenever the first is forgotten with a field open |
| Let the runner reserve a task before launching | Adds a state every client must understand. Refusing the claim gives the same guarantee |
| Accept a repeated claim in the state machine | Hides the case of two runners. The runner checks for its own session instead |
| Refuse to approve a project when its drafts changed | The user would have to approve again for a task that has nothing to do with the ones they read |
| Move comments to the new version of a document | The text they refer to may be gone or changed |
| `Idempotency-Key` header with stored responses | Stores whole replies; a column with the created id is enough |
| Refuse old clients | The phone and the Mac are updated at different times |

## Open items

Not planned, because the problem is not proven or needs something the tests did not have:

- **S14**, events of two writers arriving in the wrong order. The window is a few milliseconds and
  it was not reproduced. The next refetch corrects it.
- **Mac asleep.** Not tested. The ping and the refetch on becoming active should cover it. Check it
  by hand after plan 5.
- **S4 on a link that drops packets.** The live test used sockets that went silent. The ping does
  not care about the reason, but this case was not seen.
- **T15, second part:** what a second launch does to a session that is still alive. Plan 2 stops
  that session, so it should no longer happen.
- **A refused claim.** The killed agent may have worked for a few seconds and left files in the
  worktree, which the next launch uses again. Suspected, not seen.
- **A half-typed new task** is lost if the app is killed. The audit's E4 covers drafts and answers.
- **E6** was refuted in the live tests. **Q3** is partly refuted; what remains is in plan 7.
- The word "null" under a review without a summary is cosmetic and has nothing to do with this.
