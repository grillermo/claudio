# Concurrent edits between the macOS and iOS apps

Eight plans that make an edit in one app show up in the other, also after one of them was offline
or in the background, without silently losing anything.

- [`audit.md`](audit.md): what can go wrong, from reading the code
- [`live-tests.md`](live-tests.md): what did go wrong with both apps running
- [`design.md`](design.md): the shared approach, and what was rejected

**State:** planned, not implemented.

## What changes for you

- Two devices can edit one task. Different fields both survive. For the same field, the second
  device sees both texts and you choose.
- A task does not start while it has unsaved text, and an agent that got an old prompt is stopped.
- Text you typed is kept on the device until you send or discard it. It is **never sent by itself**
  after coming back online.
- "Connected" means it. A dead connection is noticed within 30 seconds.
- Cancelling a running task, and deleting from the graph, ask first.
- Approving a project approves the drafts you saw. New ones wait.
- A second tap on Retry does not create a second task.

## Plans and order

There are two lanes that can run at the same time, one on the server and one in the app. Inside a
lane the plans edit the same files, so they run one after the other.

| Order | Server lane | App lane |
|---|---|---|
| 1 | [1. Task revisions and conditional writes](../superpowers/plans/2026-12-24-concurrent-edits-1.md) | [5. Live sync](../superpowers/plans/2026-12-24-concurrent-edits-5.md) |
| 2 | [2. Holds, hand-out and passes](../superpowers/plans/2026-12-24-concurrent-edits-2.md) | [6. Editing tasks, offline drafts](../superpowers/plans/2026-12-24-concurrent-edits-6.md) |
| 3 | [3. One create per request, complete events](../superpowers/plans/2026-12-24-concurrent-edits-3.md) | [7. New tasks and answers](../superpowers/plans/2026-12-24-concurrent-edits-7.md) |
| 4 | [4. Document reviews](../superpowers/plans/2026-12-24-concurrent-edits-4.md) | |
| 5 | [8. Seen marks on every device](../superpowers/plans/2026-12-24-concurrent-edits-8.md), server and app, after both lanes | |

**With only one agent at a time:** 1, 2, 5, 6, 3, 7, 4, 8. That puts the ways to lose an edit first.

**Release the server before the app** for plans 6 and 7. The other order breaks nothing, but the
app's checks have no effect until the server knows them.

| Plan | Depends on | Files shared with other plans |
|---|---|---|
| 1 | nothing | `model.go`, `store/tasks.go` (2, 3, 8); `store/fire.go`, `api/transitions.go` (2); `api/tasks.go` (3) |
| 2 | 1 | `model.go`, `store/tasks.go` (1, 3, 8); `store/fire.go`, `store/revision.go`, `api/transitions.go` (1) |
| 3 | 1, 2 | `model.go`, `store/tasks.go` (1, 2, 8); `api/tasks.go` (1); `api/reviews.go` (4); `api/api.go` (8) |
| 4 | 1, 3 | `api/reviews.go` (3) |
| 5 | nothing | `InboxStore.swift`, `APIClient.swift` (6, 7, 8); `TaskDetailsView.swift`, `GraphView.swift`, `InboxView.swift` (6); `Models.swift` (8) |
| 6 | 5; 1 and 2 to take effect | `InboxStore.swift`, `APIClient.swift` (5, 7, 8); `TaskDetailsView.swift`, `GraphView.swift`, `InboxView.swift` (5); `GraphModels.swift`, `TransitionRefusal.swift` (7) |
| 7 | 6; 3 to take effect | `InboxStore.swift`, `APIClient.swift` (5, 6, 8); `GraphModels.swift`, `TransitionRefusal.swift` (6) |
| 8 | 4 and 7 | `model.go`, `store/tasks.go`, `api/api.go`, `InboxStore.swift`, `APIClient.swift`, `Models.swift` |

Every plan was tried out in a scratch copy of the repo: its tests fail before the change and pass
after it, and the code in the plans is that code. The apps themselves were compiled, not run.
Each app plan lists what to try by hand.

## Which plan fixes what

### Tasks and runner

| Id | Problem | Plan |
|---|---|---|
| T1 | Saving undoes the other app's edit | 1, 6 |
| T2 | One app leaving ends the other's hold | 2, 6 |
| T3 | An edit while the runner launches is missed | 2 |
| T4 | A deleted task keeps its agent | 2 |
| T5 | A stale Cancel or Delete stops an agent | 1, 6 |
| T6 | Approve project queues unseen drafts | 1, 6 |
| T7 | Deleting a task lets its dependents start | 1, 6 |
| T8 | Retry makes a second task | 3, 7 |
| T9 | A pass replaces an edited draft | 2 |
| T10 | A pass overwrites a renamed title | 2 |
| T11 | An action applies to a state nobody saw | 1, 6 |
| T12 | A forgotten cursor holds a task forever | 6 |
| T13 | Dictating does not hold the task | 6 |
| T14 | Two fix tasks for one problem | 3, 7 |
| T15 | A lost claim leaves the agent running | 2; the rest is an open item |
| T16 | An edit lands on a task that just started | 1 |
| T17 | The same orchestrator request twice | 3 |

### Live sync

| Id | Problem | Plan |
|---|---|---|
| S1 | A change during a reconnect is missed | 5 |
| S2 | A failed refetch is not retried | 5 |
| S3 | Only one graph stays live | 5 |
| S4 | A dead connection looks connected | 5 |
| S5 | A slow list brings back old state | 5 |
| S6 | Changes by a pass are not announced | 3 |
| S7 | Dependencies in task details are not live | 5 |
| S8 | Settings are not live | 5 |
| S9 | A new review does not announce its task | 3 |
| S10 | A push tapped offline is forgotten | 5 |
| S11 | No notification for what arrived while disconnected | 5 |
| S12 | Search results stay old after a reconnect | 5 |
| S13 | Closing one queue view stops the other | 5 |
| S14 | Events of two writers in the wrong order | open item |

### Edit screens and questions

| Id | Problem | Plan |
|---|---|---|
| E1 | Text is lost when the task starts | 6 |
| E2 | Cancel does not stop a send | 7 |
| E3 | Retry ignores the chosen app | 7 |
| E4 | Leaving the screen loses the text | 6 (tasks), 7 (answers) |
| E5 | Saving after a return runs without a hold | 6 |
| E6 | The fix sheet closes by itself | none, refuted |
| E7 | An old agent limit cannot be saved again | 5 |
| Q1 | A deleted answer never reaches the agent | 3 |
| Q2 | Typed text disappears when the other app answers | 7 |
| Q3 | "Not sent" for an answer that was saved | 7 |
| Q4 | Deleting a deleted question shows a raw error | 7 |

### Document reviews

| Id | Problem | Plan |
|---|---|---|
| R1 | A note is lost when the other device decides | 4 |
| R2 | Comments are lost when a new version arrives | 4 |
| R3 | One comment edit overwrites the other | 4 |
| R4 | Approving includes comments nobody saw | 4 |
| R5 | Saving again makes a second comment | 4 |
| R6 | A comment is missing from the approval note | 4 |
| R7 | Offline, an error replaces the page | 4 |

### Found in the live tests, and state on one device

| Id | Problem | Plan |
|---|---|---|
| N1 | A graph opened from the Mac's Inbox never updates | 5 |
| N2 | Switching back to the Mac app does not refetch | 5 |
| N3 | Hiding the Mac window ends the hold | 6 |
| N4 | Approve on one device ends the other's edit | 2 |
| N5 | A review page that failed to load stays broken | 4 |
| N6 | A task cancelled elsewhere shows as "not found" | 6 |
| N7 | A fix task can be made for a solved problem | 3, 7 |
| D1 | A task read on one device looks unread on the other | 8 |

The open items, with reasons, are at the end of [`design.md`](design.md#open-items).
