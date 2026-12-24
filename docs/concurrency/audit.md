# Concurrent edits: code audit

Audit of what happens when the macOS and iOS apps are open at the same time, one of them goes
offline, or the runner and agents write while the user edits. Code read at `a3f49ef`
(2026-12-24). This is an audit only: no app or server code was changed. Live validation and the
fix plans are separate tasks.

## Summary

The server is sound inside one request: one SQLite connection, status changes are compare-and-set,
and the first answer or review decision wins. The gaps are between requests and between devices:

1. **Saving a task can silently undo the other app's edit** (T1). Save sends title and prompt
   together, with no version, and the server takes the last write.
2. **The edit hold has no owner** (T2). When one app leaves the editor, the task is released for
   both, and the runner can start the old prompt while the other app is still typing.
3. **An edit or delete made while the runner is launching a task is missed** (T3, T4). The agent
   works from the old prompt, or keeps running for a task that no longer exists.
4. **Actions are applied to whatever state the task has now, not the one on screen** (T5, T6, T7).
   A stale Cancel or Delete stops a running agent; Approve project queues drafts the user never saw.
5. **A lost response turns Retry into a second task** (T8), and Cancel in New Task does not stop a
   send in progress (E2).
6. **Changes can be missed with the connection shown as healthy** (S1 to S4). Nothing is replayed
   after a reconnect, and a failed follow-up fetch is not retried.
7. **Typed text is discarded when the other device gets there first** (E1, R1, Q2).

## How to read this

**Severity**

- **High:** silent loss, duplicated or wrongly run work, or a screen that stays wrong without
  correcting itself.
- **Medium:** confusing, or wrong until the next refresh.
- **Low:** rare, cosmetic or easy to recover from.

**Confidence**

- **Reproduced:** ran against the real HTTP handlers with a temporary database, in a throwaway Go
  test that was not committed. Covers the server half only, not the apps.
- **Proven:** every step can be followed in the code cited. Not run.
- **Suspected:** depends on something the code does not settle; the row says what.

**Actors:** *Mac* and *iOS* are interchangeable unless a row says otherwise. *A* is the device that
acts first, *B* the other one.

**Paths:** Swift files without a folder are in `ios/Sources/Claudio/`, `Core/` is
`ios/Sources/ClaudioCore/`, and `web/` is `internal/api/reviewui/web/`.

## How sync works today

- The app loops over: fetch everything, open `/ws`, apply events, wait 2 s after an error, repeat
  (`InboxStore.swift:321-339`).
- The server keeps 64 events per client. A client that falls behind is disconnected and refetches
  (`internal/hub/hub.go:30-49`, `internal/api/api.go:357-361`).
- Events have no sequence number, and nothing is replayed.
- Question and review events are applied directly. Task and dependency events only trigger a
  refetch of apps, tasks and the one *active* graph (`InboxStore.swift:424-457, 687-716`).
- Coming to the foreground refetches but does not reopen the socket (`InboxView.swift:121-128`,
  `Mac/MacRootView.swift:29-33`).
- There is no offline queue. A failed write shows an error, and the user has to try again.

## Write semantics

| Write | Semantics | Evidence |
|---|---|---|
| Task title and prompt (`PATCH`) | Last write wins per field; omitted fields are kept; refused with 409 once the task has started | `internal/api/tasks.go:189-206`, `internal/store/tasks.go:478-507` |
| Task transitions | Compare-and-set within the request; the caller cannot say which status it saw; a refused trigger gets 409 and the current task | `internal/store/fire.go:84-164`, `internal/api/transitions.go:112-124` |
| Hold, release | One lease per task, 10 min, no owner; the app renews every 3 min | `internal/store/fire.go:168-181`, `Core/TaskHold.swift:11` |
| Create task | Not idempotent | `internal/store/tasks.go:204-230` |
| Delete task | Any status, no precondition; a repeat gets 404 | `internal/store/tasks.go:603-643` |
| Add dependency | Idempotent, with an atomic cycle check | `internal/store/tasks.go:510` |
| Approve project | Safe to repeat; approves whatever is a draft now | `internal/store/projects.go:115-145` |
| Queue orchestrator pass | Partly deduplicated; a summary-only request always adds a job | `internal/store/orchestrate.go:80-113` |
| Answer question | First answer wins; a second one gets 409 and the stored question | `internal/store/store.go`, `Answer` |
| Delete question | Answered ones only; a repeat gets 404 | `internal/store/store.go`, `DeleteQuestion` |
| Add review annotation | Not idempotent | `internal/store/review_annotations.go:83-116` |
| Edit review annotation | Last write wins while the review is open | `internal/store/review_annotations.go:129-153` |
| Decide review | First decision wins, in one transaction; then 409 | `internal/store/review_decide.go:31-140` |
| Model settings | Merged per field; the app sends only changed fields | `internal/store/settings.go:91-140`, `Core/ModelSettings.swift:83-108` |
| Agent limit | Single value, last write wins | `internal/api/settings.go`, `SettingsView.swift:376-396` |

## Live test setup

Never test on the production server or database. Start a separate one:

```bash
d=$(mktemp -d)
go run ./cmd/claudio-server -addr 0.0.0.0:4699 -db "$d/audit.db"
```

- Leave the `APNS_*` variables unset, so nothing is pushed to the phone.
- `0.0.0.0` exposes an unauthenticated server to the network. Use it only on the home network, or
  use `127.0.0.1` with the simulator.
- Point both apps at it in Settings, and put the original server URL back afterwards.
- Do not start a real runner. Play its part with `curl`:

```bash
api=http://127.0.0.1:4699/api
curl -s "$api/runner/next?timeout=1"          # hand out work
curl -s -X POST -H 'Content-Type: application/json' "$api/tasks/ID/transitions/claim" \
  -d '{"actor":"runner","runner_machine":"audit","tmux_session":"audit-ID"}'
```

"Lose the response" below means: put a proxy in front of the server that forwards the request and
then drops the reply. "Delay" means the same proxy holding a reply for some seconds.

## Scenarios: tasks and runner

| Id | Actors | Steps | Expected | Predicted | Severity | Confidence | Evidence | Live test |
|---|---|---|---|---|---|---|---|---|
| T1 | Mac, iOS (also offline) | Both open the same draft. B changes the title without saving. A changes the prompt and saves. B saves. | Both edits survive, or B is warned | B's screen stops following updates once it has unsaved text, and Save sends title and prompt. A's prompt goes back to the old text, with no message | High | Reproduced (server), proven (app) | `TaskDetailsView.swift:525-541`, `InboxStore.swift:539-542`, `internal/store/tasks.go:478-502` | Follow the steps, then read the task with `GET /api/tasks/ID`. Repeat with B in airplane mode while A saves |
| T2 | Mac, iOS, runner | Both edit a queued task. B saves, cancels, leaves or goes to the background. | The task stays held while A edits | B's release ends the hold for both, and the runner may claim it. A holds it again only at its next beat, up to 3 min later, or finds it started | High | Reproduced (server), proven (app) | `TaskDetailsView.swift:104-107, 564-614`, `internal/store/hold.go:37-52` | Focus the prompt on both, background iOS, then call `runner/next`: it hands out the task |
| T3 | App, runner | The runner receives a queued task and prepares the worktree. The app holds, edits, saves and releases before the claim. | The agent gets the new prompt, or the claim is refused | The claim succeeds because the task is queued again. The agent runs the old prompt while the app shows the new one. A dependency added in that window is ignored too | High | Reproduced (server), proven (runner) | `internal/runner/runner.go:295-325`, `internal/lifecycle/machine.go:50-55` | Call `runner/next` and keep its prompt, edit in the app, claim with `curl`, compare the prompts |
| T4 | App, runner | The app deletes a queued task while the runner launches it. | The launched session is stopped | No kill is queued, because the task has no session yet. The claim answers 404, and the runner stops only on 409. The agent keeps running with no task | High | Reproduced (server), proven (runner) | `internal/store/tasks.go:631-638`, `internal/runner/runner.go:326-333`, `internal/runner/client.go:142-147` | `runner/next`, delete in the app, claim with `curl`: 404, and `runner/next?runner=audit&kills=1` returns no kill |
| T5 | Stale app, runner | B still shows a task as queued, but it is running. B taps Cancel, or Delete in the graph's context menu. | B is told that an agent is running and asked to confirm | Cancel has no confirmation and is allowed from running, so the agent is stopped. The graph menu deletes without asking. The details screen asks, but its text comes from the stale status | High | Reproduced (cancel), proven (delete) | `TaskDetailsView.swift:325-341, 476-501`, `GraphView.swift:580-584, 687-699`, `internal/lifecycle/machine.go:76-79`, `internal/store/fire.go:243-247` | Block B's network, claim the task with `curl`, reconnect B and tap at once. A slower route is to delay its refetch |
| T6 | Mac, iOS | A adds a task to a project. B, still showing the older list, approves the project. | Only the drafts B saw are approved | Every draft is queued, also ones B never saw and ones the orchestrator has not placed yet, which can then run too early | High | Reproduced (server) | `internal/store/projects.go:121-140`, `internal/store/tasks.go:734-746` | Pause B's network, add a task to the project with `curl`, approve from B, list the queued tasks |
| T7 | Mac, iOS, runner | A deletes a task that others depend on. | The dependents stay blocked, or the app warns | The links are removed with the task, so queued dependents can run without the work they needed. The dialog says links are removed, but not that tasks may start | High | Reproduced (server) | `internal/store/tasks.go:613`, `TaskDetailsView.swift:497-501` | Queue X, then Y depending on X. Delete X. `runner/next` hands out Y |
| T8 | One app, bad network | Create a task or a fix task. The server saves it but the response is lost. Tap Retry. | One task | Two tasks. The app says it could not queue the first one. Small projects are approved automatically, so both may run | High | Reproduced (server), proven (app) | `VoiceTaskSheet.swift:706-710, 737-750`, `FixProblemSheet.swift:97-107`, `internal/store/tasks.go:204-230` | Lose the response of `POST /api/tasks`, tap Retry, count the tasks |
| T9 | App, orchestrator | A pass starts and reads a draft. The user edits and saves it before the pass finishes. | The pass uses the new text or is redone | A draft held at that moment is skipped, but one already released is cancelled and replaced by tasks written from the old text | High | Proven | `internal/store/tasks.go:1005-1035`, `internal/store/projects.go:530-559` | Claim a pass with `runner/next`, edit and save the draft, post suggestions with `replace_task_id` |
| T10 | App, orchestrator | The user renames a draft while a pass runs. | The user's title stays | The pass's title replaces it, unless the task is held at that moment | Medium | Proven | `internal/store/tasks.go:1036-1050` | As T9, posting `titles` |
| T11 | Mac, iOS | A moves a task back to draft. B's stale screen taps Approve. Or a retry failed again and B taps Resolve for the earlier failure. | B is told that the state changed | The trigger is valid in the new state, so it applies: the task is queued again, or is marked done with the new failure unseen | Medium | Proven | `internal/api/transitions.go:58-91`, `internal/lifecycle/machine.go:44-93` | Pause B, change the state with `curl`, tap on B |
| T12 | Mac left open | Click into a queued task's prompt on the Mac and walk away. | The hold ends after some idle time | The Mac renews the hold for as long as the editor is open, so the task never runs | Medium | Proven while awake; suspected for a hidden window or sleep (which scene phase macOS reports) | `TaskDetailsView.swift:101-107, 564-575` | Focus the field, wait 15 min, call `runner/next`. Repeat with the window hidden |
| T13 | App, runner | Dictate into a task field without focusing it first. | The task is held, as when typing | Only focus starts the hold; the mic is a separate button. The task can start during dictation | Medium | Proven | `TaskDetailsView.swift:101-103, 240-246`, `MicButton.swift:84-96` | Tap only the mic on a queued task and check its status |
| T14 | Mac, iOS, server | A task fails with a merge conflict and the server creates a fix task. A stale screen also offers "Fix this problem". | One fix task | The server skips its own fix when a manual one exists, but nothing checks the other way round, so two agents may work on the same problem | Medium | Suspected (not checked: whether the sheet warns about an open fix) | `internal/store/autofix.go:150-175`, `FixProblemSheet.swift:91-108` | Report a merge conflict with `curl` as the runner, then submit the fix sheet on the stale app |
| T15 | Runner, bad network | The claim fails with a network error after the agent has started. | The runner stops the session or retries the claim | It returns the error and leaves the session alive. If the server did not record the claim, the task is launched again in the same worktree | Medium | Suspected (not checked: what a second launch does to the live session) | `internal/runner/runner.go:326-333`, `internal/runner/git.go:32-35` | Needs a scratch runner and repo. Drop the claim request once |
| T16 | App, runner | The task is claimed between the editable check and the write of a `PATCH`. | 409 | The check is outside the write's transaction, so the edit returns 200 on a running task | Low | Proven, very small window | `internal/api/tasks.go:189-206` | Hard to hit live; use a Go test with a hook |
| T17 | Mac, iOS | Queue the same orchestrator request twice with only a summary. | One job | Two jobs | Low | Proven | `internal/store/orchestrate.go:85-113` | Post it twice with `curl` |

## Scenarios: live sync, offline and resume

| Id | Actors | Steps | Expected | Predicted | Severity | Confidence | Evidence | Live test |
|---|---|---|---|---|---|---|---|---|
| S1 | Mac, iOS, server | B reconnects. A answers a question after B has fetched the list, but before B's socket subscribes. | B shows the answer | The fetch finishes before the socket opens, so the event is lost. Questions and reviews stay wrong until the next refresh; tasks also until any later task event. The connection shows as healthy | High | Proven | `InboxStore.swift:326-332`, `internal/api/api.go:321-328` | Delay the `/ws` handshake by 10 s and answer from A meanwhile |
| S2 | B on a weak network | A task event arrives, but the fetch it triggers fails. | B retries | Failures are ignored and not retried. The change does not show until another event or refresh | High | Proven | `InboxStore.swift:687-716` | Fail `GET /api/tasks` once after an event |
| S3 | Mac with two windows | Window 1 shows app X's graph, window 2 opens app Y's. | Both stay live | There is one active graph for the whole app, so X stops updating. With both windows on X, leaving the graph in one stops the other | High | Proven in the store; suspected that closing a window has the same effect | `InboxStore.swift:362, 460, 694`, `GraphView.swift:280-284`, `AppEntry.swift:112-117` | Open two windows, change a task of X from iOS |
| S4 | Mac asleep, or a network change | The socket dies without being closed. | Noticed in seconds, then reconnected | The app has no ping or deadline of its own. Foregrounding refetches once but keeps the dead socket, still shown as connected | High | Suspected (not checked: whether `URLSession` times the socket out) | `APIClient.swift:297-329`, `InboxView.swift:121-128`, `Mac/MacRootView.swift:29-33` | Drop packets to port 4699 with a firewall rule, change data, measure how long B stays stale. Repeat with Mac sleep |
| S5 | Mac, iOS | B comes to the foreground and refetches. During the fetch, A answers a question and the event arrives. | The newer state stays | The older list replaces it, so the answered card comes back as open until the next refresh. Tapping it gets 409 and corrects it | Medium | Proven | `InboxStore.swift:341-361`; tasks, apps and graphs do have a guard (`734-756`) | Delay `GET /api/questions`, answer from A, foreground B |
| S6 | App, orchestrator | A pass fails, or a failed job is retried, while B is open. | B shows the draft's new error or state | Drafts change, but only `orchestrate.updated` is sent, which refreshes only the queue screen. A pass that only sets titles, or approves drafts of an approved project, also sends no task event | Medium | Proven | `internal/api/tasks.go:308-324`, `internal/api/orchestrate.go:28-45`, `internal/store/tasks.go:949-982`, `InboxStore.swift:449-456` | Fail a pass by posting suggestions with `error`, watch the draft on B |
| S7 | Mac, iOS | B has a task open in the Inbox. A adds or removes a dependency. | "Depends on" updates | That graph is loaded once when the screen opens; events refresh only the active graph | Medium | Proven | `TaskDetailsView.swift:111-115`, `InboxStore.swift:480-486, 694` | Change a dependency from A while B shows the task |
| S8 | Mac, iOS | B has Settings open. A changes a model or the agent limit. | B updates or says so | The server sends `settings.updated`, but the app has no field for it. B shows the old values until Settings is reopened | Medium | Proven | `internal/api/settings.go:35, 137`, `Core/Models.swift:61-73`, `SettingsView.swift:183, 331` | Open Settings on both, save on A |
| S9 | Agent, app | An agent posts a review linked to a task. | The task shows its approval as pending | The task row changes, but no `task.updated` is sent | Low | Proven | `internal/store/reviews.go:207-209`, `internal/api/reviews.go:262-273` | Create a review with `task_id`, watch the task |
| S10 | iOS offline | Tap a push for a question while offline. | It opens once the app is back online | The refresh fails silently, the app shows the Inbox and forgets the target | Medium | Proven | `InboxView.swift:227-262` | Needs a real push, or set the pending route in a debug build |
| S11 | Mac asleep or disconnected | Questions arrive meanwhile. | A notification on reconnect | Notifications come only from live events. After a refetch only the badge changes | Medium | Proven | `InboxStore.swift:375-379, 424-427` | Block the network, ask a question, unblock |
| S12 | Mac, iOS | B shows Completed search results while disconnected. A deletes one of them. | The row disappears after reconnecting | The refetch updates the Completed list, not the search results | Low | Proven | `InboxStore.swift:445-448, 751-756` | Search on B, block it, delete on A, unblock |
| S13 | Mac with two windows | Both show the orchestrator queue; close it in one. | The other stays live | One shared flag controls queue updates, so the other stops | Low | Proven | `OrchestratorQueueView.swift:68-72`, `InboxStore.swift:454, 677` | Two windows, queue a job from iOS |
| S14 | Two writers | Two changes to one item commit close together. | Events arrive in commit order | Publishing happens after the commit without a shared order, so an older review or question copy could be applied last | Low | Suspected (small window, not reproduced) | `internal/api/transitions.go:96-101`, `InboxStore.swift:432-448` | A stress test with parallel writes, comparing the last event with the database |

## Scenarios: edit screens

| Id | Actors | Steps | Expected | Predicted | Severity | Confidence | Evidence | Live test |
|---|---|---|---|---|---|---|---|---|
| E1 | iOS in background, runner | Type in a task, switch apps, and the runner starts the task. | The typed text can still be recovered | Going to the background releases the hold but keeps the text. Once the task starts, the form turns read-only with the server's prompt, and the typed text cannot be seen or copied | High | Proven | `TaskDetailsView.swift:104-106, 128, 234-280` | Type, background, claim with `curl`, return |
| E2 | One app | Send a new task, then tap Cancel while it says it is finding the app or queueing. | Nothing is created | Cancel stays enabled and closes the sheet, but the send continues and creates the task | High | Proven | `VoiceTaskSheet.swift:106-109, 645-649, 697-750` | Delay `POST /api/pick-app`, tap Cancel, list the tasks |
| E3 | One app | A send fails. Choose another app in the menu, then tap Retry. | It goes to the new app | Retry uses the app that failed | Medium | Proven | `VoiceTaskSheet.swift:396-402, 706-710` | Fail the first `POST`, change the app, Retry |
| E4 | One app | Type a draft or an answer, then go back, pick another row on the Mac, or have the app killed. | A warning, or the draft is kept | Drafts live only in the screen and are lost. Only the review page keeps them | Medium | Proven | `TaskDetailsView.swift:511-532`, `QuestionDetailView.swift:8`, `Mac/MacDetailView.swift:23-27` | Type, change row, come back |
| E5 | iOS, resumed | Type in a task, background the app, return and save without focusing the field again. | The save is protected | The save runs without a hold. It works while the task is still editable, with the overwrite risk of T1 | Medium | Proven | `TaskDetailsView.swift:104-106, 534-548, 600-606` | Check the task's status between returning and saving |
| E6 | Mac, iOS | B has the Fix or Follow-up sheet open. The task changes so that the button is no longer offered. | The sheet stays open | The sheet belongs to the hidden section and may close, losing the text | Medium | Suspected (depends on SwiftUI) | `FixProblemButton.swift:16-40` | Open the sheet, resolve the task from A |
| E7 | Mac, iOS | B opens the agent limit at 4. A sets 6. B wants 4 again and taps Save. | It saves 4 | Save is disabled, because B still believes 4 is the saved value | Low | Proven | `Core/AgentSettings.swift:114-116`, `SettingsView.swift:342` | Follow the steps |

## Scenarios: questions

| Id | Actors | Steps | Expected | Predicted | Severity | Confidence | Evidence | Live test |
|---|---|---|---|---|---|---|---|---|
| Q1 | App, agent | An agent asks two questions together. The user answers the first and deletes it, then answers the second. | The agent gets both answers | The wait counts questions found against questions asked, so it never completes. The agent waits until its limit; if it asks again, the first question comes back as a new card | High | Reproduced (server), proven (proxy) | `internal/api/api.go:278-317`, `internal/store/store.go` (`Get`, `DeleteQuestion`), `internal/proxy/tools.go:229-241` | Ask two with `curl`, answer and delete one, answer the other, then `GET /api/wait?ids=1,2` |
| Q2 | Mac, iOS | B is typing an answer. A answers first. | B is told, and the text can be copied | The fields disappear and the stored answer is shown, with no notice. If B sends at the same moment, an alert says it was not sent, then the screen closes | Medium | Proven | `QuestionDetailView.swift:23-52, 156-187` | Type on B, answer on A |
| Q3 | One app, bad network | The answer is saved but the response is lost. Send again. | "Your answer was saved" | "Already answered (your own answer). Your answer was not sent." The answer is safe | Low | Proven | `QuestionDetailView.swift:174-187` | Lose the response of the answer request |
| Q4 | Mac, iOS | B has an answered question open. A deletes it. | B says it was deleted | B keeps showing its old copy, and Delete fails with a raw 404 | Low | Proven | `QuestionDetailView.swift:22-25, 162-172` | Follow the steps |

## Scenarios: document reviews

| Id | Actors | Steps | Expected | Predicted | Severity | Confidence | Evidence | Live test |
|---|---|---|---|---|---|---|---|---|
| R1 | Mac, iOS | B has typed a note or a comment. A decides. B returns to the page, or also decides. | B's text can still be recovered | The page deletes the saved drafts and hides the note. The message says only that the review was already decided, not what was decided | High | Proven | `web/main.js:28-36, 77-88`, `web/panel.js:328-341` | Type a note on B, approve on A, foreground B |
| R2 | App, agent | The user is commenting on v1. The agent publishes v2. | Comments move to v2 or reach the agent | v1 is closed with its annotations. They are not copied, and no revision task is created from them. B's next save gets 409, and the drafts are cleared | High | Reproduced (server), proven (page) | `internal/store/reviews.go:180-211`, `web/doc.js:48-55`, `web/main.js:69-75` | Annotate v1, post v2 with `previous_review_id`, read both |
| R3 | Mac, iOS | Both edit the same annotation. | A warning, or both versions kept | The last save wins. A page with the composer open does not refetch, and a restored draft can bring back old text | Medium | Proven | `internal/store/review_annotations.go:129-153`, `web/main.js:80`, `web/select.js:151-160` | Edit it on both, save A, then B |
| R4 | Mac, iOS | B's page is open. A adds annotations. B approves. | B sees them before deciding | The page has no live updates. The approval includes annotations B never saw and becomes "approved with note" | Medium | Proven | `web/main.js:77-88`, `internal/store/review_decide.go:42-58`, `internal/api/review_decide.go:53-63` | Keep both visible, annotate on A, approve on B, read the task's approval note |
| R5 | One app, bad network | An annotation is saved but the response is lost. Save again. | One annotation | Two identical ones, and both reach the agent | Medium | Reproduced (server), proven (page) | `web/select.js:125-133, 178-187`, `internal/store/review_annotations.go:83-116` | Lose the response, save again |
| R6 | Mac, iOS | A adds an annotation at the moment B approves. | The task's note includes it | The note is built before the decision's transaction, so an annotation saved in between can be missing from it | Low | Proven, very small window | `internal/api/review_decide.go:53-74` | Use a Go test with a hook |
| R7 | iOS offline | Return to an open review page while offline. | The page stays readable | The refetch fails and an error replaces the whole page. The drafts survive on the device | Medium | Proven in the page; suspected that the app's web view fires `visibilitychange` | `web/main.js:12-26, 77-88` | Open a review, go offline, background and return |

## State kept on one device

| State | Key | Should it sync? |
|---|---|---|
| Completed tasks opened | `seenCompletedTaskIDs` (`Core/SeenTasks.swift:8`) | **Yes.** A task read on the Mac still looks unread on iOS |
| Completed tasks viewed in the list | `viewedCompletedTaskIDs` (`Core/CompletedRowState.swift:40`) | **Yes**, with the one above |
| Date from which tasks count as unseen | `completedRowStatesBaseline` (`Core/CompletedRowState.swift:44`) | **Yes**, with the two above |
| Review note and open comment | `rv:<id>:note`, `rv:<id>:editor` (`web/drafts.js:7-11`) | Useful, not essential |
| Unsaved task, answer and new task text | Memory only | Keep on the device at least (E1, E4) |
| Last app used for a new task | `VoiceAppAutoPick.lastAppStorageKey` (`InboxStore.swift:510-518`) | Optional |
| Completed filter and grouping, graph layout | `completedFilter`, `completedGroupByProject`, `graphLayoutMode` | No, a per-device preference |
| Review scroll position | `rv:<id>:v<n>:scroll` | No |
| Server, speech and DevLog addresses, speech token | `@AppStorage`, Keychain | No |
| Mac shortcut, dismissed updates, app folder cache | `UserDefaults` | No |

## Checked and found safe

- Two runners cannot both claim a task. The loser gets 409 and stops its session
  (`internal/runner/runner.go:326-330`).
- A status change, its side effects and its history row commit together (`internal/store/fire.go`).
- A started task refuses title and prompt edits, apart from the small window in T16.
- A refused transition returns the current task, and the app shows it and the reason
  (`InboxStore.swift:547-560`).
- A second answer or review decision never replaces the first.
- Deciding a superseded review is refused, so an old version cannot be approved by mistake.
- A decision and its follow-up work (revision task, approval, orchestrator job) are one transaction.
- Adding the same dependency twice returns the existing one, and concurrent adds cannot form a cycle.
- Saving model settings from a stale form does not revert fields changed elsewhere.
- Double taps on Send, Save and Retry are blocked while the first request runs.
- Late responses for tasks, apps, graphs and the queue are discarded.
- An expired hold is released by the server, so a crashed app blocks a task for 10 minutes at most.

## Common causes, for the fix plans

- **No version on writes** (T1, T5, T6, T11, R3): the client cannot say which state it acted on.
- **A hold without an owner** (T2, T12, E5).
- **The hand-out and the claim are not tied together** (T3, T4).
- **No idempotency key on creates** (T8, R5).
- **Fetch before subscribe, no replay, no retry, no liveness check** (S1, S2, S4, S5).
- **State changes without a matching event** (S6, S8, S9).
- **Drafts are dropped instead of offered back** (E1, E4, Q2, R1, R2).

## Suggested order for live validation

1. T1, T2, T3: the most likely ways to lose an edit.
2. S1, S2, S4: whether "see it in the other app" can be relied on. S4 also settles the main unknown.
3. T4, T5, T6, T7: agents stopped, orphaned or started by mistake.
4. T8, E2, Q1, R1, R2: duplicates and lost input.
5. The suspected parts of the rest: T12, T14, T15, S3, S14, E6, R7.

## Limits of this audit

- The apps were not run. App behavior comes from reading the code.
- Reproduced rows cover the HTTP server only.
- Not examined: the Statistics screens, the APNs delivery path, and more than one runner at a time
  beyond the claim itself.
