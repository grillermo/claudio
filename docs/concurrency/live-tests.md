# Concurrent edits: live tests

Live validation of [audit.md](audit.md), run on 2026-12-24 with the real macOS and iOS apps built
from `4556a6d`, open at the same time against one throwaway server. No app or server code was
changed.

## Summary

- **Confirmed in the apps:** T1, T2, T3, T4, T5, T6, T7, T8, T11, T12, T14, S1, S2, S3, S4, S5, S6,
  S7, S8, E1, E2, E3, E4, E5, E7, Q1, Q2, Q4, R1, R2, R3, R4, R5, R7.
- **Confirmed on the server only:** T9, T10, T17, and S9 (no event reaches the app).
- **Partly refuted:** Q3, and one detail each of R1 and T12.
- **Refuted:** E6. The sheet stays open and keeps its text.
- **Not run:** see [Not tested](#not-tested).
- **New problems:** seven, N1 to N7. The worst are N1 and N2, which break "I will see it in the
  other app" on the Mac even with a perfect network.

For keeping both apps open, these matter most:

1. **The Mac graph is not live when opened from the Inbox** (N1). Refresh does not fix it.
2. **Switching back to the Mac app does not refetch** (N2), so a missed event stays missed.
3. **A dead connection still says "Connected"** (S4).
4. **The second Save wins, silently** (T1), also after being offline.
5. **Leaving the editor on one device lets the agent start** while the other is typing, and the
   typed text disappears (T2, E1).

## How it was run

- **Machine:** immunemac (macOS 27.0.1, Xcode 27.2). iOS 26.3 on a new iPhone 17 simulator.
- **Server:** `claudio-server` from this branch on `127.0.0.1:4699`, with an empty temporary
  database, its own `HOME`, no `APNS_*` variables and no runner.
- **Apps:** built with the bundle ID `com.grillermo.claudio.t642`, so the installed Claudio and its
  settings were never used. The server URL was passed as a launch argument.
- **Fault proxy:** each app had its own port in front of the server. It could delay a request, lose
  a reply, fail a request, cut the network, or make open sockets go silent. It logged every request.
- **Driving:** an XCUITest loop for iOS, the Accessibility API for the Mac, `curl` as the runner,
  the agent and a third client. Server state was read through the API and the database.
- **Shortcut:** orchestrator jobs were removed from the temporary database after creating tasks, so
  `runner/next` handed out tasks and not passes.

**Results:** *confirmed* means the predicted behavior was seen in the app named. *Server* means only
the HTTP side was run.

## Tasks and runner

| Id | What was done | What the apps showed | Server state | Result |
|---|---|---|---|---|
| T1 | Both opened one draft. Mac typed in the title. iOS added to the prompt and saved. Mac saved | Mac kept the old prompt on screen while typing. After its save, iOS switched to the old prompt too. No message on either | Title from Mac, prompt back to the original: the iOS edit was gone | Confirmed |
| T1, offline | iOS typed in the title and lost the network. Mac saved a new prompt. iOS tried to save, came back online and saved | Offline save: "The network connection was lost.", text kept. Back online, iOS showed "Connected" but still the old prompt | The Mac's prompt was overwritten | Confirmed |
| T2 | Both typed in one queued task, then iOS went to the background | Mac still showed its typed text with Save and Cancel, but the state was "Queued" | `on_hold` turned into `queued`, and `runner/next` handed out the old prompt | Confirmed |
| T3 | `runner/next` first, then iOS edited and saved, then the claim | Both showed "Running" with the new prompt | Claim accepted (200). The runner had been given the old prompt | Confirmed |
| T4 | `runner/next`, then Mac deleted the task, then the claim | Dialog: "This removes the task and its dependency links." iOS: "Task not found" | Claim answered 404. No kill was queued for the task | Confirmed. That the runner then leaves the session alive was not run |
| T5, Cancel | One failed refetch left iOS at "Queued" while the task ran. Tapped Cancel | iOS still said "Queued" and "Connected" 10 s later. Cancel asked nothing | `running` to `cancelled`, and a kill was queued for the session | Confirmed |
| T5, graph | Mac graph, right-click a running task, Delete | No confirmation | Task deleted, kill queued | Confirmed, and it needs no stale screen |
| T6 | iOS missed the refetch after a second draft was added, then tapped "Approve all 1 draft tasks" | The button said 1 | Both drafts were queued | Confirmed |
| T7 | Queued X, and Y depending on X. Mac deleted X | The dialog does not say that Y may start | `runner/next` returned nothing for Y before the delete, and Y after it | Confirmed |
| T8 | The reply to `POST /api/tasks` was lost on iOS, then Retry | "Could not queue the task in alpha: The network connection was lost.", while the new task was already listed behind the sheet | Two identical tasks | Confirmed |
| T9 | A pass was claimed, the draft's prompt was edited, then the pass posted a replacement | Not run in the apps | The edited task was cancelled and replaced by one made from the old text | Confirmed (server) |
| T10 | A draft was renamed during a pass that also set a title | Not run in the apps | The pass's title replaced the user's | Confirmed (server) |
| T11 | iOS showed "Draft" while the task was queued and moved back to draft elsewhere, then tapped Approve | No sign that anything had changed | `queued` again | Confirmed |
| T12 | Mac's cursor was left in the prompt, with another app in front | Nothing | The hold was renewed after 3 min (454 s left, then 600 s) | Confirmed. The full 15 min was not waited |
| T12, hidden | The Mac window was hidden | The typed text stayed after unhiding, no longer protected | `on_hold` went back to `draft` at once | Refuted for a hidden window: the hold ends, see N3 |
| T14 | A merge conflict made the server create a fix task. iOS then used "Fix this problem" on the same task | The sheet did not mention the existing fix task | Two fix tasks for one problem | Confirmed |
| T17 | The same summary was sent to `orchestrate` twice | Not run in the apps | Two queued jobs | Confirmed (server) |

## Live sync, offline and resume

| Id | What was done | What the apps showed | Server state | Result |
|---|---|---|---|---|
| S1 | Mac reconnected with its `/ws` handshake delayed 8 s. iOS answered a question meanwhile | Mac said "Connected" before the socket was open, and kept the question as open afterwards | Answered | Confirmed |
| S2 | One `GET /api/tasks` failed on iOS after a claim | "Queued" and "Connected" 10 s later. Mac showed "Running" | `running` | Confirmed |
| S3 | Two Mac windows on alpha and beta. Then both on alpha, and one left it | Only the graph opened last updated. When one left alpha, the other stopped updating | Tasks existed | Confirmed. A second window is only reachable with View › Show Tab Bar and `+` |
| S4 | The open sockets went silent without closing, and new connections kept working. A question was then asked | Mac still said "Connected", without the question, after 10 min 18 s, when the test was stopped. iOS was the same for 3 min. Returning to the foreground fetched the question on iOS, but the next one did not arrive and it still said "Connected" | Question open | Confirmed, see the note below |
| S5 | iOS returned to the foreground with a slow question list. The question was answered while the list was loading | The card went away, came back when the old list arrived, and opened with a working form | Answered | Confirmed |
| S6 | iOS had a draft open when its orchestrator pass failed | Nothing changed, and no task was fetched | The draft had the new error | Confirmed |
| S7 | iOS had a task open while a dependency was added | "No dependencies" | Dependency stored | Confirmed |
| S8 | Settings open on both. Mac saved agent limit 5 | iOS kept showing 6 | 5 | Confirmed |
| S9 | A review was created for a running task that iOS had open | No task was fetched. The app has no code that reads this field, so nothing looked wrong | The task's `approval_status` became `pending` | Confirmed, no visible effect today |

**S4 note.** In an earlier run, View › Reconnect to Server fixed the Mac at once (after 5 min 51 s).
Switching to the Mac app did not. The proxy went silent while the computer's network stack still
acknowledged packets, as when a tunnel or server hangs. A link that drops every packet, or a Mac
waking from sleep, was not tested, and the system may notice those sooner.

## Edit screens

| Id | What was done | What the apps showed | Server state | Result |
|---|---|---|---|---|
| E1 | iOS typed in a task and went to the background, the task was claimed, iOS returned | Read-only prompt from the server. The typed text was nowhere, with no notice | `running` | Confirmed. The Mac lost its text too, while in the foreground |
| E2 | iOS sent a task, then tapped Cancel while the request was held for 9 s | The sheet closed. The task appeared later | No task at the tap, one task after it | Confirmed |
| E3 | A send to alpha failed. The menu was changed to beta, then Retry | The menu said "beta" | Task created in alpha | Confirmed |
| E4 | iOS typed in a draft, went back and opened it again | The typed text was gone, with no warning | Unchanged | Confirmed |
| E5 | iOS typed in a draft, went to the background, returned and saved | The save worked as usual | The hold had been released on leaving and was not taken again before the save | Confirmed |
| E6 | iOS typed in the "Fix this problem" sheet, and the task was resolved elsewhere | The sheet stayed, with its text. "Create fix task" still worked | A fix task for a task already `done` | Refuted, see N7 |
| E7 | As S8, with iOS still showing 6 | Save was disabled, so 6 could not be saved again | 5 | Confirmed |

## Questions

| Id | What was done | What the apps showed | Server state | Result |
|---|---|---|---|---|
| Both answer | iOS tapped Red with its request held 2.5 s, and Mac tapped Blue | iOS: "Already answered (Blue · via app). Your answer was not sent." | Blue | Works as intended |
| Q1 | Two questions asked together. Mac answered the first, iOS deleted it, Mac answered the second | Nothing unusual | `GET /api/wait` for both ids kept answering `done: false` | Confirmed |
| Q2 | iOS was typing an answer, and Mac answered | The fields were replaced by the stored answer. The text was gone, with no notice | Mac's answer | Confirmed |
| Q3 | The reply to iOS's answer was lost | "The network connection was lost.", but the stored answer appeared behind the alert | Answered | Partly refuted: while the socket works, the form goes away and nothing can be sent twice |
| Q4 | iOS had an answered question open, and it was deleted elsewhere | iOS kept its copy. Delete said `server 404: {"error":"not found"}` | Deleted | Confirmed |

## Document reviews

| Id | What was done | What the apps showed | Server state | Result |
|---|---|---|---|---|
| R1 | Mac typed a note, iOS approved, then Mac approved | Mac's page still said "Open". After its approval: "This review was already decided.", and the note was gone | The iOS decision, without the note | Confirmed. One detail refuted: the page then does show the decision ("Approved with note · from ios") |
| R2 | iOS was writing a comment on v1 when v2 was published, then saved | No sign of v2 until Save. Then "This version was replaced." and a link to v2 | v1 superseded. The comment was on neither version | Confirmed. The composer with the text was still on screen right after the refusal, but does not carry over to v2 |
| R3 | Both edited the same comment. iOS saved, then Mac | No warning | Mac's text only | Confirmed |
| R4 | A comment was added while iOS had the page open, then iOS tapped Approve | iOS still counted 1 comment | "Approved with note", with 2 comments | Confirmed |
| R5 | The reply to iOS's new comment was lost, then Save again | "Network error" | Two identical comments | Confirmed |
| R7 | iOS returned to an open review while offline | "Could not load the review." replaced the page | Unchanged | Confirmed, and worse than predicted, see N5 |

## Settings saved from both

- **Agent limit:** last save wins, and the other app keeps the old number (S8, E7).
- **Model settings, different fields:** both survive. iOS saved the plan model after another client
  had set the execute model, and both were kept. iOS then showed the new execute model.
- **Model settings, same field:** last save wins, with no warning.

## New problems

| Id | Problem | Evidence | Severity |
|---|---|---|---|
| N1 | **On the Mac, a graph opened from the Inbox never updates.** New tasks do not appear, and Refresh does not help. Opened from another app's graph or from the Orchestrator Queue, it does update | The graph was fetched twice on opening and never again, while apps and tasks were. Tried three times. Likely cause: the window changes layout, and the first copy of the graph clears `activeApp` as it goes away (`MacRootView.swift:81-105`, `GraphView.swift:280-284`). iOS is not affected | High |
| N2 | **Switching back to the Mac app does not refetch.** Only unhiding or un-minimizing the window does | No requests after switching to Finder and back; two question requests after hiding or minimizing. On the Mac, "until the next refresh" in S1, S2 and S5 can therefore mean never (`MacRootView.swift:29-33`) | High |
| N3 | **Hiding or minimizing the Mac window ends the hold but keeps the unsaved text.** The task can start with the old prompt | `on_hold` became `draft` within 2 s of hiding. The same as T2 and E5, on the Mac | High |
| N4 | **Approve on one device ends the other's edit.** The task is queued while the other is still typing | Mac tapped Approve while iOS was typing: `on_hold` became `queued`, and `runner/next` handed out the old prompt | High |
| N5 | **A review page that failed to load offline does not recover.** It still says "Could not load the review." after reconnecting, and after another trip to the background | Going back and opening the review again fixes it (`web/main.js:12-26, 77-88`) | Medium |
| N6 | **A task cancelled elsewhere shows as "Task not found"**, and any text typed in it is gone | Mac cancelled a task that iOS was editing. The app's task list leaves out cancelled tasks | Medium |
| N7 | **"Create fix task" still works after the problem was resolved elsewhere** | See E6. The sheet does not notice the new status | Low |

Cosmetic, unrelated to concurrency: a review posted without a summary shows the word "null" under
its title.

## Not tested

| Id | Why |
|---|---|
| T13 | Needs a microphone and a speech server |
| T15 | Needs a real runner and a scratch repo. Running one was out of scope |
| T16, R6, S14 | Windows of milliseconds. They need a Go test with a hook |
| S11 | Needs notification permission for the test build |
| S12, S13 | Low severity. Left out in favor of the high-severity rows and the new findings |
| S10 | Needs a real push |
| Mac asleep | It would have cut off the machine running the tests |

## Cleaned up

- **Data:** all test data was in the temporary database, which was deleted. The real server was
  not used, so no throwaway tasks were created there.
- **Processes on immunemac:** the test server, fault proxy, UI driver and test Mac app were stopped.
- **Simulator:** the iPhone 17 simulator made for this was deleted. The existing one was not used.
- **Files on immunemac:** `/tmp/t642` (source copy, builds, database, logs) and the test app's
  preferences, caches and web data were deleted. Go's shared build and module caches were left.
- **Files on the PC:** the temporary scripts were deleted.
- **Settings:** nothing had to be restored. The installed Claudio kept running, its preferences
  were identical before and after, and it has no custom server URL. The checkout on immunemac is
  unchanged.
