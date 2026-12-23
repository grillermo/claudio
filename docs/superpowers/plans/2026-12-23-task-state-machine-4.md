# Task State Machine, iOS Renderer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The iOS app stops deciding what a task may do. It renders the server's `actions`, `display_status`, `holdable` and `needs_approval`, and fires every transition through `POST /api/tasks/{id}/transitions/{trigger}`.

**Architecture:** `ClaudioTask` decodes four new server fields. A single `InboxStore.fire(_:trigger:app:)` POSTs a trigger and swaps in the task the server returns (also on a 409, whose body carries the current `task`). The Swift status rules (`TaskDetailsAction`, `TaskDetails.actions(for:)`, `TaskHold.canHold/effectiveStatus`, `TaskApproval`'s fallback, the hold/release/complete/PATCH-status client calls) are deleted. The review rule goes into `ios/AGENTS.md`.

**Tech Stack:** Swift 6, SwiftUI (`Sources/Claudio`, app target, not buildable on Linux), `ClaudioCore` (pure Swift, tested with Swift Testing: `cd ios && CLAUDIO_CORE_ONLY=1 swift test`).

**Scope:** Spec `docs/superpowers/specs/2026-12-23-task-state-machine-design.md` §10 and phase 5 of §14. It needs phase 2 (the new route and the display fields on every task) deployed on the server first. Not in this plan: Go server, runner, proxy, CLI (phases 1-4), legacy-route removal and cutover (phase 6). `FollowUpContext` and other `status == "done"` checks (completed lists, follow-up offers, icon colours) are display or non-transition logic that §10 does not list; they stay.

**Wire contract (from spec §5, what every task below relies on):**

```json
{"status":"on_hold","prev_status":"draft","display_status":"draft","needs_approval":false,"holdable":true,
 "actions":[{"trigger":"approve","style":"default"},{"trigger":"cancel","style":"destructive"}]}
```

- `POST api/tasks/{id}/transitions/{trigger}` body `{"actor":"user"}`; `hold` also takes `lease_seconds` (the app omits it: server default).
- 200 returns the task. 409 returns `{"error":"…","status":"running","permitted":["complete","cancel"],"task":{…}}`. The app shows `error` and re-renders from `task`. No retries, no optimistic change.
- Only `status` comparisons allowed in the app afterwards: choosing an icon, a colour or pill text.

---

## File Structure

| File | Change |
|---|---|
| `ios/Sources/ClaudioCore/GraphModels.swift` | `TaskAction`; `ClaudioTask` gets `displayStatus`, `holdable`, `actions`, non-optional `needsApproval`, custom decoding; `badgeStatus`; `draftTaskIDs` by `displayStatus`; `UpdateTaskRequest.status` removed |
| `ios/Sources/ClaudioCore/TransitionRefusal.swift` (new) | Decodes the 409 body into message + task |
| `ios/Sources/ClaudioCore/APIRoutes.swift` | `transition(base, id:, trigger:)`; `holdTask`/`releaseTask` removed |
| `ios/Sources/ClaudioCore/TaskDetails.swift` | `TaskDetailsAction`, `actions(for:)`, `isEditable(_:)` deleted; layout uses `task.actions`, `task.holdable` |
| `ios/Sources/ClaudioCore/TaskHold.swift` | `canHold`, `effectiveStatus`, `isAlreadyStarted`, `alreadyStartedNotice`, `TaskApproval.isNeeded` fallback deleted; `label` capitalizes |
| `ios/Sources/ClaudioCore/InboxGrouping.swift`, `TaskDisplay.swift` | group by `displayStatus` |
| `ios/Sources/Claudio/APIClient.swift` | `fire`; `holdTask`, `releaseTask`, `completeTask`, `updateTask(status)` removed; `APIError.task` |
| `ios/Sources/Claudio/InboxStore.swift` | `fire`; old hold/release/complete removed; `updateTask` loses `status` |
| `ios/Sources/Claudio/TaskDetailsView.swift` | one button per server action; no summary field; hold through `fire` |
| `ios/Sources/Claudio/GraphNodeViews.swift`, `GraphView.swift`, `InboxView.swift`, `FixProblemSheet.swift` | `badgeStatus` for pills, approve through `fire` |
| `ios/AGENTS.md` (new) | The review rule |
| `ios/Tests/ClaudioCoreTests/*` | Rule tests deleted; decoding, formatter, layout, refusal, route tests added |

---

### Task 1: Decode the server's display fields

**Files:**
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift` (`ClaudioTask`, lines ~11-115)
- Create: `ios/Tests/ClaudioCoreTests/TaskActionsDecodingTests.swift`

- [ ] **Step 1: Write the failing test**

```swift
import Foundation
import Testing
import ClaudioCore

private let base = """
"id":5,"app":"claudio","title":"t","prompt":"p","waiting_for_answer":false,
"orchestrator_needed":false,"created_at":"2026-12-22T12:00:00Z"
"""

@Test func taskDecodesTheServersDisplayFields() throws {
    let json = """
    {\(base),"status":"on_hold","prev_status":"draft","display_status":"draft",
     "needs_approval":true,"holdable":true,
     "actions":[{"trigger":"approve","style":"default"},{"trigger":"cancel","style":"destructive"}]}
    """
    let t = try JSON.decoder.decode(ClaudioTask.self, from: Data(json.utf8))
    #expect(t.status == "on_hold")
    #expect(t.displayStatus == "draft")
    #expect(t.needsApproval)
    #expect(t.holdable)
    #expect(t.actions.map(\.trigger) == ["approve", "cancel"])
    #expect(t.actions.map(\.isDestructive) == [false, true])
}

@Test func taskWithoutTheDisplayFieldsShowsNoActions() throws {
    let json = "{\(base),\"status\":\"draft\"}"
    let t = try JSON.decoder.decode(ClaudioTask.self, from: Data(json.utf8))
    #expect(t.actions.isEmpty)
    #expect(!t.holdable)
    #expect(!t.needsApproval)
    #expect(t.displayStatus == "draft")
}

@Test func badgeStatusOnlyAddsTheWaitingOverlay() {
    var t = ClaudioTask(id: 1, app: "a", prompt: "p", status: "running", waitingForAnswer: true)
    #expect(t.badgeStatus == "waiting")
    t.waitingForAnswer = false
    #expect(t.badgeStatus == "running")
    let held = ClaudioTask(id: 2, app: "a", prompt: "p", status: "on_hold", prevStatus: "queued", displayStatus: "queued")
    #expect(held.badgeStatus == "queued")
}
```

- [ ] **Step 2: Run it, expect FAIL**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter TaskActionsDecodingTests`
Expected: compile error, `value of type 'ClaudioTask' has no member 'actions'`.

- [ ] **Step 3: Implement**

In `GraphModels.swift`, above `ClaudioTask`, add:

```swift
/// One button the server permits on a task (`actions` on every task JSON). The app draws it and
/// fires `trigger` through APIRoutes.transition; it never decides which actions exist.
public struct TaskAction: Codable, Hashable, Sendable, Identifiable {
    public var trigger: String
    /// "default" or "destructive".
    public var style: String

    public var id: String { trigger }
    public var isDestructive: Bool { style == "destructive" }

    public init(trigger: String, style: String = "default") {
        self.trigger = trigger
        self.style = style
    }
}
```

In `ClaudioTask`, replace the `needsApproval: Bool?` property and its doc comment with:

```swift
    /// The server's verdict that the task won't run until the user approves it (or its project).
    public var needsApproval: Bool
    /// The status to show and group by (`display_status`): a held task shows the status its
    /// release restores. Falls back to `status` only when the server sent none.
    public var displayStatus: String
    /// Whether title and prompt may be edited, and `hold` is permitted (`holdable`).
    public var holdable: Bool
    /// The buttons the server permits, in the order to draw them.
    public var actions: [TaskAction]
```

In the memberwise `init`, replace `needsApproval: Bool? = nil` with
`needsApproval: Bool = false, displayStatus: String? = nil, holdable: Bool = false, actions: [TaskAction] = []` and, at the end of the body, replace `self.needsApproval = needsApproval` with:

```swift
        self.needsApproval = needsApproval
        self.displayStatus = displayStatus ?? status
        self.holdable = holdable
        self.actions = actions
```

Replace the old computed `displayStatus` (the `waiting` one) with:

```swift
    /// `displayStatus` plus the "waiting" pill for a running task that asked a question. Pills
    /// and colours only; never use it to decide what the user may do.
    public var badgeStatus: String {
        displayStatus == "running" && waitingForAnswer ? "waiting" : displayStatus
    }
```

Synthesized `Decodable` would now require the new keys, so add a decoder that tolerates their absence (an old server shows no actions). Add inside `ClaudioTask`:

```swift
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        app = try c.decode(String.self, forKey: .app)
        projectId = try c.decodeIfPresent(Int64.self, forKey: .projectId)
        projectTitle = try c.decodeIfPresent(String.self, forKey: .projectTitle)
        kind = try c.decodeIfPresent(String.self, forKey: .kind)
        planPath = try c.decodeIfPresent(String.self, forKey: .planPath)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        prompt = try c.decode(String.self, forKey: .prompt)
        status = try c.decode(String.self, forKey: .status)
        waitingForAnswer = try c.decodeIfPresent(Bool.self, forKey: .waitingForAnswer) ?? false
        orchestratorNeeded = try c.decodeIfPresent(Bool.self, forKey: .orchestratorNeeded) ?? false
        orchestratorError = try c.decodeIfPresent(String.self, forKey: .orchestratorError)
        runnerMachine = try c.decodeIfPresent(String.self, forKey: .runnerMachine)
        worktreePath = try c.decodeIfPresent(String.self, forKey: .worktreePath)
        branch = try c.decodeIfPresent(String.self, forKey: .branch)
        tmuxSession = try c.decodeIfPresent(String.self, forKey: .tmuxSession)
        summary = try c.decodeIfPresent(String.self, forKey: .summary)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        startedAt = try c.decodeIfPresent(Date.self, forKey: .startedAt)
        completedAt = try c.decodeIfPresent(Date.self, forKey: .completedAt)
        prevStatus = try c.decodeIfPresent(String.self, forKey: .prevStatus)
        holdUntil = try c.decodeIfPresent(Date.self, forKey: .holdUntil)
        needsApproval = try c.decodeIfPresent(Bool.self, forKey: .needsApproval) ?? false
        displayStatus = try c.decodeIfPresent(String.self, forKey: .displayStatus) ?? status
        holdable = try c.decodeIfPresent(Bool.self, forKey: .holdable) ?? false
        actions = try c.decodeIfPresent([TaskAction].self, forKey: .actions) ?? []
    }
```

and, because declaring `init(from:)` in the type body drops the synthesized `CodingKeys` only if you declare your own, declare it explicitly (Swift still synthesizes `encode(to:)` from it):

```swift
    private enum CodingKeys: String, CodingKey {
        case id, app, projectId, projectTitle, kind, planPath, title, prompt, status
        case waitingForAnswer, orchestratorNeeded, orchestratorError, runnerMachine, worktreePath
        case branch, tmuxSession, summary, error, createdAt, startedAt, completedAt
        case prevStatus, holdUntil, needsApproval, displayStatus, holdable, actions
    }
```

(Before writing the decoder, diff the field list against the current struct. Every stored property must be in both. If the existing struct declares a field not shown here, add it.)

- [ ] **Step 4: Fix the call sites that break**

`needsApproval: nil`/`== true` in tests and `TaskApproval` stop compiling; leave them for Task 7, but make the package compile now by running `swift build` and fixing only mechanical type errors (`needsApproval: Bool?` → `Bool`). `TaskApproval.isNeeded` becomes `task.needsApproval` right now (its fallback goes away here, test in Task 7).

- [ ] **Step 5: Run the tests**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter TaskActionsDecodingTests`
Expected: PASS (3 tests). Other suites may fail until Task 7; that is expected.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/ClaudioCore/GraphModels.swift ios/Sources/ClaudioCore/TaskHold.swift ios/Tests/ClaudioCoreTests/TaskActionsDecodingTests.swift
git commit -m "ios: decode the server's actions, display_status, holdable and needs_approval"
```

---

### Task 2: The transition route and the 409 body

**Files:**
- Modify: `ios/Sources/ClaudioCore/APIRoutes.swift:63-74`
- Create: `ios/Sources/ClaudioCore/TransitionRefusal.swift`
- Create: `ios/Tests/ClaudioCoreTests/TransitionTests.swift`

- [ ] **Step 1: Write the failing tests**

```swift
import Foundation
import Testing
import ClaudioCore

@Test func transitionRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.transition(base, id: 189, trigger: "move_to_draft").absoluteString
        == "http://192.168.1.1:4610/api/tasks/189/transitions/move_to_draft")
}

@Test func transitionBodyNamesTheUserActor() throws {
    let data = try JSON.encoder.encode(TransitionRequest())
    let text = try #require(String(data: data, encoding: .utf8))
    #expect(text.contains("\"actor\":\"user\""))
}

@Test func refusalCarriesTheServersMessageAndTask() throws {
    let body = """
    {"error":"cannot approve a running task","status":"running","permitted":["complete","cancel"],
     "task":{"id":7,"app":"claudio","title":"t","prompt":"p","status":"running","display_status":"running",
             "needs_approval":false,"holdable":false,"actions":[{"trigger":"complete","style":"default"}],
             "created_at":"2026-12-22T12:00:00Z"}}
    """
    let refusal = try #require(TransitionRefusal.decode(Data(body.utf8)))
    #expect(refusal.error == "cannot approve a running task")
    #expect(refusal.permitted == ["complete", "cancel"])
    #expect(refusal.task?.id == 7)
    #expect(refusal.task?.actions.map(\.trigger) == ["complete"])
}

@Test func refusalIsNilForABodyThatIsNotOne() {
    #expect(TransitionRefusal.decode(Data("not json".utf8)) == nil)
    #expect(TransitionRefusal.decode(Data("{}".utf8)) == nil)
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter TransitionTests`
Expected: compile error, `type 'APIRoutes' has no member 'transition'`.

- [ ] **Step 3: Implement**

In `APIRoutes.swift`, add next to `holdTask` (the old two stay until Task 7):

```swift
    /// POST {"actor":"user"}: fires a trigger on a task (the server's state machine decides).
    /// 200 answers the task; 409 answers a TransitionRefusal.
    public static func transition(_ base: URL, id: Int64, trigger: String) -> URL {
        tasks(base).appending(component: String(id)).appending(path: "transitions").appending(component: trigger)
    }
```

`TransitionRefusal.swift`:

```swift
import Foundation

/// The body of POST .../transitions/{trigger}.
public struct TransitionRequest: Codable, Hashable, Sendable {
    public var actor: String

    public init(actor: String = "user") {
        self.actor = actor
    }
}

/// The server's 409 body when a trigger is not permitted (or lost a race): its message, the
/// triggers that are permitted, and the task as it stands, so the screen can re-render.
public struct TransitionRefusal: Decodable, Hashable, Sendable {
    public var error: String
    public var permitted: [String]
    public var task: ClaudioTask?

    /// Nil when `data` is not a refusal body (no `error`).
    public static func decode(_ data: Data) -> TransitionRefusal? {
        guard let refusal = try? JSON.decoder.decode(TransitionRefusal.self, from: data) else { return nil }
        return refusal.error.isEmpty ? nil : refusal
    }

    private enum CodingKeys: String, CodingKey { case error, permitted, task }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        error = try c.decode(String.self, forKey: .error)
        permitted = try c.decodeIfPresent([String].self, forKey: .permitted) ?? []
        task = try c.decodeIfPresent(ClaudioTask.self, forKey: .task)
    }
}
```

- [ ] **Step 4: Run, expect PASS**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter TransitionTests`
Expected: PASS (4 tests).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/APIRoutes.swift ios/Sources/ClaudioCore/TransitionRefusal.swift ios/Tests/ClaudioCoreTests/TransitionTests.swift
git commit -m "ios: add the transition route and decode the server's 409 body"
```

---

### Task 3: One `fire` in the client and the store

App target (no Linux build). Verification is the compile check in Task 8.

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift` (`APIError` ~10-15, `check` ~311, new `fire` near `updateTask` ~112)
- Modify: `ios/Sources/Claudio/InboxStore.swift` (~473-503)

- [ ] **Step 1: `APIError` carries the refused task, and `check` fills it**

```swift
struct APIError: LocalizedError {
    var message: String
    /// The HTTP status when the server answered with an error status.
    var statusCode: Int? = nil
    /// The task as the server holds it, on a refused transition (409).
    var task: ClaudioTask? = nil
    var errorDescription: String? { message }
}
```

In `check`, replace the throw:

```swift
        guard (200..<300).contains(http.statusCode) else {
            if http.statusCode == 409, let refusal = TransitionRefusal.decode(data) {
                throw APIError(message: refusal.error, statusCode: 409, task: refusal.task)
            }
            let body = String(data: data, encoding: .utf8) ?? ""
            throw APIError(message: "server \(http.statusCode): \(body)", statusCode: http.statusCode)
        }
```

- [ ] **Step 2: `APIClient.fire`**

```swift
    /// Fires a trigger on a task (POST api/tasks/{id}/transitions/{trigger}) and returns the task
    /// as the server holds it afterwards. Throws an APIError with the server's message and,
    /// for a 409, the task as it stands.
    func fire(_ id: Int64, trigger: String) async throws -> ClaudioTask {
        var req = URLRequest(url: APIRoutes.transition(baseURL, id: id, trigger: trigger))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(TransitionRequest())
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
        return try JSON.decoder.decode(ClaudioTask.self, from: data)
    }
```

- [ ] **Step 3: `InboxStore.fire`**

Add (the old `holdTask`, `releaseTask`, `completeTask` are removed in Task 7, after their callers move):

```swift
    /// Fires a trigger and swaps in the server's task. A refused trigger (409) still swaps in
    /// the task the server sent, then rethrows so the screen shows the server's message.
    @discardableResult
    func fire(_ id: Int64, trigger: String, app: String) async throws -> ClaudioTask {
        do {
            let task = try await client.fire(id, trigger: trigger)
            replaceLocal(task)
            try? await refreshApp(app)
            return task
        } catch let error as APIError {
            if let task = error.task {
                replaceLocal(task)
                try? await refreshApp(app)
            }
            throw error
        }
    }
```

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/InboxStore.swift
git commit -m "ios: fire triggers through the transition route and keep the 409's task"
```

---

### Task 4: The details layout renders the server's actions

**Files:**
- Modify: `ios/Sources/ClaudioCore/TaskDetails.swift`
- Modify: `ios/Sources/ClaudioCore/TaskHold.swift` (`TaskStatusText.label`)
- Modify: `ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift`, `TaskHoldTests.swift`

- [ ] **Step 1: Write the failing tests** (append to `TaskDetailsTests.swift`; its private `task(...)` helper builds `ClaudioTask`, so build these directly)

```swift
@Test func layoutRendersExactlyTheActionsItIsGiven() {
    let given = [TaskAction(trigger: "resolve"), TaskAction(trigger: "cancel", style: "destructive")]
    let t = ClaudioTask(id: 1, app: "claudio", prompt: "p", status: "needs_review", actions: given)
    #expect(TaskDetailsLayout(task: t, context: .list).actions == given)
}

@Test func layoutShowsNoActionsForATaskWithNone() {
    let t = ClaudioTask(id: 1, app: "claudio", prompt: "p", status: "draft")
    #expect(TaskDetailsLayout(task: t, context: .list).actions.isEmpty)
}

@Test func layoutIsEditableWhenTheServerSaysHoldable() {
    let yes = ClaudioTask(id: 1, app: "claudio", prompt: "p", status: "on_hold", displayStatus: "queued", holdable: true)
    let no = ClaudioTask(id: 2, app: "claudio", prompt: "p", status: "queued")
    #expect(TaskDetailsLayout(task: yes, context: .list).isEditable)
    #expect(!TaskDetailsLayout(task: no, context: .list).isEditable)
}

@Test func labelsReadStatusesAndTriggersTheSameWay() {
    #expect(TaskStatusText.label("needs_review") == "Needs review")
    #expect(TaskStatusText.label("move_to_draft") == "Move to draft")
    #expect(TaskStatusText.label("retry_merge") == "Retry merge")
    #expect(TaskStatusText.label("approve") == "Approve")
    #expect(TaskStatusText.label("") == "")
}
```

Note: the `status` argument of the memberwise `ClaudioTask.init` precedes `waitingForAnswer`; pass `actions:`/`holdable:`/`displayStatus:` by label as shown.

- [ ] **Step 2: Run, expect FAIL**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter TaskDetailsTests`
Expected: FAIL (`label("needs_review")` gives "needs review"; the layout still computes actions from status).

- [ ] **Step 3: Implement**

`TaskDetails.swift`:
- Delete the `TaskDetailsAction` enum.
- `public var actions: [TaskAction]`.
- In `TaskDetailsLayout.init`: `isEditable = task.holdable` and `actions = task.actions`.
- Delete `TaskDetails.isEditable(_:)` and `TaskDetails.actions(for:)`.

`TaskHold.swift`, `TaskStatusText`:

```swift
    /// A status or a trigger as text: underscores read as spaces, first letter capitalized
    /// ("Needs review", "Move to draft").
    public static func label(_ name: String) -> String {
        let words = name.replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }
```

`detailsPill` keeps keying on `status == "on_hold"` (pill text is display, allowed). Rename its parameter use: `GraphNodeViews.taskStatusLabel` already forwards to `label`.

Update the old tests in `TaskDetailsTests.swift` lines ~33-36 (`TaskDetails.isEditable`) and any `TaskDetails.actions(for:)` assertions: delete them (the new tests above replace them).

- [ ] **Step 4: Run, expect PASS** for `TaskDetailsTests`.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift
git commit -m "ios: details layout renders the server's actions and holdable, delete TaskDetailsAction"
```

---

### Task 5: Details screen draws the actions and holds through `fire`

App target. Do not change behaviour beyond the spec.

**Files:**
- Modify: `ios/Sources/Claudio/TaskDetailsView.swift`

- [ ] **Step 1: Replace `actionsSection` and `actionButton`** (lines ~281-332) with:

```swift
    @ViewBuilder
    private func actionsSection(for task: ClaudioTask, actions: [TaskAction]) -> some View {
        if !actions.isEmpty {
            Section("Actions") {
                ForEach(actions) { action in
                    Button(TaskStatusText.label(action.trigger), role: action.isDestructive ? .destructive : nil) {
                        Task {
                            await runAction {
                                try await store.fire(task.id, trigger: action.trigger, app: task.app)
                                // The transition ended any hold on the server; stop refreshing it.
                                endEditing(release: false)
                            }
                        }
                    }
                    .disabled(busy)
                }
            }
        }
    }
```

- [ ] **Step 2: Remove the Mark Done summary (D5).** Delete `@State private var completionSummary` and every use of it.

- [ ] **Step 3: Hold and release through `fire`.** In `beginEditing`, replace `TaskHold.canHold(status: task.status)` with `task.holdable`. In `hold(_:)`:

```swift
    private func hold(_ id: Int64) async -> Bool {
        do {
            try await store.fire(id, trigger: "hold", app: app ?? task?.app ?? "")
            return true
        } catch let error as APIError where error.statusCode == 409 {
            guard !Task.isCancelled else { return false }
            holdLog.info("task \(id) refused hold; editing locked")
            lockedMessage = error.message
            startedWhileOpen = true
            endEditing(release: false)
            return false
        } catch {
            if !(error is CancellationError) {
                holdLog.error("hold task \(id) failed: \(error.localizedDescription)")
            }
            return true
        }
    }
```

Add `@State private var lockedMessage: String?`. In the read-only Details section replace `Label(TaskHold.alreadyStartedNotice, …)` with `Label(lockedMessage ?? "This task can no longer be edited.", systemImage: "lock.fill")`. In `endEditing`, replace `store.releaseTask(id)` with `store.fire(id, trigger: "release", app: app ?? task?.app ?? "")`. The heartbeat call stays `hold(id)` every `TaskHold.heartbeatInterval`. A failed release is still only logged.

`saveEdits` keeps `store.updateTask(... title:, prompt:)` (its `status` parameter goes in Task 7).

- [ ] **Step 4: Pill text.** Lines ~153-155: `TaskStatusText.detailsPill(task.badgeStatus)` and `taskStatusColor(task.badgeStatus)`. The `detailsPill` param is a status string; with `displayStatus` a held task reads "draft"/"queued", so the "On hold while you edit" pill must key on `task.status`: change the call to `TaskStatusText.detailsPill(task.status == TaskHold.onHoldStatus ? TaskHold.onHoldStatus : task.badgeStatus)`. Do the same at `InboxView.swift:565` and `FixProblemSheet.swift:26`. (Pill text is display, allowed by the review rule.)

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/TaskDetailsView.swift ios/Sources/Claudio/InboxView.swift ios/Sources/Claudio/FixProblemSheet.swift
git commit -m "ios: details screen draws the server's actions and fires hold/release through the new route"
```

---

### Task 6: Group by `displayStatus`, approve through `fire`

**Files:**
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift:335-340`, `InboxGrouping.swift:132`, `TaskDisplay.swift:44`
- Modify: `ios/Sources/Claudio/GraphNodeViews.swift` (~152, 187, 200), `GraphView.swift` (~532), `InboxView.swift` (~501, 538)
- Modify tests: `GraphModelsTests.swift` (`draftTaskIDsListOnlyTheProjectsDrafts`), `InboxGroupingTests.swift` (`NextDraftTasks`), `TaskHoldTests.swift` (`heldDraftStaysInTheNextSegment`), `TaskApprovalTests.swift`

- [ ] **Step 1: Update the tests first.** Wherever a test builds a held task, pass the server's `displayStatus` (a held draft is `status: "on_hold", displayStatus: "draft"`). Add:

```swift
@Test func groupingFollowsTheServersDisplayStatus() {
    let tasks = [
        ClaudioTask(id: 1, app: "a", prompt: "p", status: "draft"),
        ClaudioTask(id: 2, app: "a", prompt: "p", status: "on_hold", prevStatus: "draft", displayStatus: "draft"),
        ClaudioTask(id: 3, app: "a", prompt: "p", status: "on_hold", prevStatus: "queued", displayStatus: "queued"),
    ]
    #expect(NextDraftTasks.select(from: tasks).map(\.id) == [1, 2])
}

@Test func needsApprovalIsTheServersFlagAlone() {
    #expect(TaskApproval.isNeeded(ClaudioTask(id: 1, app: "a", prompt: "p", needsApproval: true)))
    #expect(!TaskApproval.isNeeded(ClaudioTask(id: 2, app: "a", prompt: "p", status: "draft")))
}
```

- [ ] **Step 2: Run, expect FAIL**, then implement.

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter groupingFollowsTheServersDisplayStatus`

- `GraphModels.swift` `draftTaskIDs`: `guard let task = node.task, task.projectId == projectID, task.displayStatus == "draft"`.
- `InboxGrouping.swift` `NextDraftTasks.select`: `.filter { $0.displayStatus == "draft" && … }`.
- `TaskDisplay.isAwaitingOrchestrator`: `task.displayStatus == "draft"` replaces the `draft || on_hold` pair.
- `TaskApproval.isNeeded` is `task.needsApproval` (done in Task 1); its doc comment drops the fallback paragraph.
- Pills and colours (`GraphNodeViews` 152/187, `InboxView` 501/538): `task.badgeStatus`.
- `GraphNodeViews.swift:200`: `if task.actions.contains(where: { $0.trigger == "approve" }), let onApprove`.
- `GraphView.approveTask`: `try await store.fire(taskID, trigger: "approve", app: app)`.

- [ ] **Step 3: Run the full core suite**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test`
Expected: PASS except tests that still touch the Task 7 deletions.

- [ ] **Step 4: Commit**

```bash
git add ios
git commit -m "ios: group by display_status, approve through the transition route"
```

---

### Task 7: Delete the Swift status rules and the old calls

**Files:**
- Modify: `ios/Sources/ClaudioCore/TaskHold.swift`, `APIRoutes.swift`, `GraphModels.swift`
- Modify: `ios/Sources/Claudio/APIClient.swift`, `InboxStore.swift`
- Modify: `ios/Tests/ClaudioCoreTests/TaskHoldTests.swift`, `TaskApprovalTests.swift`

- [ ] **Step 1: Prove nothing still uses them**

Run: `cd ios && grep -rnE "canHold|effectiveStatus|isAlreadyStarted|alreadyStartedNotice|TaskDetailsAction|holdTask|releaseTask|completeTask|status: \"(queued|draft|cancelled|done)\"" Sources Tests | grep -v "^Sources/ClaudioCore/TaskHold.swift"`
Expected: only the definitions being deleted below and the tests deleted in step 3. Anything else is a missed caller; move it to `fire` first.

- [ ] **Step 2: Delete**

- `TaskHold.swift`: remove `canHold(status:)`, `effectiveStatus(of:)`, `isAlreadyStarted(httpStatus:)`, `alreadyStartedNotice`. Keep `onHoldStatus`, `heartbeatInterval`, `pillText` (mechanics and display). Update the enum's doc comment: the server decides who may hold.
- `APIRoutes.swift`: remove `holdTask` and `releaseTask`.
- `GraphModels.swift`: remove `UpdateTaskRequest.status` (property and init parameter).
- `APIClient.swift`: remove `holdTask`, `releaseTask`, `completeTask`, and the private `post(_ url:)` if nothing else calls it (grep).
- `InboxStore.swift`: remove `holdTask`, `releaseTask`, `completeTask`; `updateTask(_:app:title:prompt:)` loses `status`.
- Remove `CompleteTaskRequest` from `GraphModels.swift` if nothing else uses it (grep first).

- [ ] **Step 3: Delete the rule tests, keep what is still true**

In `TaskHoldTests.swift` delete `onlyNotStartedTasksCanBeHeld`, `effectiveStatusOfAHeldTaskIsWhatReleaseRestores`, the `isAlreadyStarted` test and `holdAndReleaseRoutes`; keep `heartbeatRefreshesWellInsideTheServerLease`, `heldTaskIsUnfinishedNotCompleted`, `heldTaskDecodesItsHoldFields`. Rewrite `onHoldLabels` to the capitalized labels (`"On hold"`; `detailsPill("on_hold") == "On hold while you edit"`; `detailsPill("queued") == "Queued"`). In `TaskApprovalTests.swift` delete the fallback cases (draft without orchestrator counts, held draft counts) and keep the decoding test, now asserting `needsApproval == false` for an absent field.

- [ ] **Step 4: Run everything**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test`
Expected: all PASS.

- [ ] **Step 5: Commit**

```bash
git add ios
git commit -m "ios: delete the Swift status rules (hold, effective status, action table) and the old calls"
```

---

### Task 8: Review rule, repo checks, app build, deploy

**Files:**
- Create: `ios/AGENTS.md`

- [ ] **Step 1: Write the review rule**

```markdown
# iOS app rules

The app is a renderer for task state. The server's state machine decides what a user may do.

- Anything that decides what the user may do (which buttons exist, whether text is editable,
  whether a task needs approval, which section a task is grouped in) comes from the server's
  `actions`, `holdable`, `needs_approval` and `display_status`.
- The app may compare `status` only to choose an icon, a colour or pill text.
- Every status change is `InboxStore.fire(_:trigger:app:)`. Do not add a PATCH with `status`, and
  do not add a client-side table of statuses and buttons.
- On a 409 the server's `error` is shown and the task from its body is rendered. No retry, no
  optimistic change.
```

- [ ] **Step 2: Repo checks**

Run: `scripts/check-dictation-test && scripts/check-dictation` (the removed summary field must not leave an allowlist entry dangling: `grep -n -i summary ios/dictation-allowlist.txt`).
Run: `cd ios && grep -rnE "status == \"|\.status ==|\.status !=" Sources/Claudio` and read each hit: only icon, colour or pill choices may remain (`TaskDetailsView` `onChange(of: task?.status)` and `SeenTasks.shouldMark(status:)` are seen-marking, display-side; leave them and note them).
Run: `./.claudio/check` from the repo root. Expected: exit 0 (Go tests plus core Swift tests).

- [ ] **Step 3: Compile the app target.** It cannot build on Linux. Follow `~/c/agents-configs/reference/build-ios-on-pc.md` (xtool on PC-linux first) to build `ios/Sources/Claudio`; fix compile errors in the files touched by Tasks 3, 5 and 6 (most likely: a leftover `completionSummary`, `TaskHold.canHold`, or `store.updateTask(..., status:)`).

- [ ] **Step 4: Commit**

```bash
git add ios/AGENTS.md
git commit -m "ios: write the review rule, status decisions come from the server"
```

- [ ] **Step 5: Deploy.** Per `CLAUDE.local.md`, run the `deploy-ios` skill after the last task, only once the phase-2 server (new route and display fields) is live. Before that the app would show no buttons. Smoke test on the phone: a draft shows Approve and Cancel; a running task shows Complete and Cancel; a needs_review task shows Retry merge and Resolve; focusing the prompt field of a queued task holds it and leaving releases it; tapping Approve on a task that already started shows the server's message.

---

## Self-Review

- **Spec §10 coverage:** Models decode (Task 1); `transition` route and removal of hold/release routes (Tasks 2, 7); `fire` and removal of `completeTask/holdTask/releaseTask`, `updateTask` loses `status` (Tasks 3, 7); `TaskDetails.swift` actions deleted, `isEditable = holdable` (Task 4); view renders one button per action, destructive role, capitalized trigger title, summary removed, 409 shows server error and re-renders from `task` (Tasks 3, 5); `TaskHold` rules deleted, heartbeat kept, hold on `holdable`, release on close (Tasks 5, 7); one formatter `label` (Task 4); `detailsPill` keys on `on_hold` (Task 5); `TaskApproval.isNeeded` returns `needsApproval` (Tasks 1, 6); graph and inbox grouping by `displayStatus` (Task 6); review rule in `ios/AGENTS.md` (Task 8); Swift tests for decoding, formatter, layout (Tasks 1, 2, 4).
- **Decisions the spec left open:** the "waiting" pill is a display overlay (`badgeStatus`, `status == running && waiting_for_answer`) and the server's `display_status` does not cover it; a missing `display_status` falls back to `status` (not a rule, it keeps old decoding total); status labels become capitalized everywhere because `label` serves both statuses and triggers (spec).
- **Names used across tasks:** `TaskAction(trigger:style:)`, `isDestructive`, `ClaudioTask.displayStatus/holdable/actions/needsApproval(Bool)/badgeStatus`, `APIRoutes.transition(_:id:trigger:)`, `TransitionRequest`, `TransitionRefusal.decode`, `APIError.task`, `APIClient.fire(_:trigger:)`, `InboxStore.fire(_:trigger:app:)`. All match between tasks.
- **Risk:** Task 1's hand-written `init(from:)` must list every stored property; the step says to diff against the struct.
