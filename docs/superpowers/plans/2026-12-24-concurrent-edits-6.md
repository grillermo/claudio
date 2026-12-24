# Editing Tasks on Two Devices and Offline Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Typed task text is never lost or silently overwritten, and a task does not run while it has unsaved text.

**Architecture:** `TaskEdit` in `ClaudioCore` holds the text in the fields and the version it started from; it follows the server field by field, sends only what changed and reports conflicts. Unsaved edits are kept on the device and offered back, never sent automatically. The hold follows unsaved text and recent input instead of the cursor.

**Tech Stack:** Swift 6, SwiftUI for iOS and macOS, `ClaudioCore` (pure logic, tested on Linux with Swift Testing)

---

## Before you start

- **Scenarios fixed:** T1, T2, T5, T6, T7, T11, T12, T13, E1, E4 (tasks), E5, N3, N6. They are described in `docs/concurrency/audit.md` and `docs/concurrency/live-tests.md`.
- **Design:** `docs/concurrency/design.md`, sections 1, 2, 3 and 7.
- **Depends on:** plan 5 (same files). Plans 1 and 2 must be deployed for the checks to have an effect; an older server ignores the new fields.
- **Can run in parallel with:** plans 3 and 4 (server only).
- **Files other plans also edit:** `InboxStore.swift` and `APIClient.swift` with plans 5, 7 and 8; `GraphModels.swift` and `TransitionRefusal.swift` with plan 7; `TaskDetailsView.swift`, `GraphView.swift` and `InboxView.swift` with plan 5. Run after plan 5 and before plan 7.

The code below was compiled and tested commit by commit in a scratch clone of `fee6e67`, with the plans this one depends on applied. A `diff` block is a git patch: save it and run `git apply --recount <file>`, or make the same edit by hand when `main` has moved. Line numbers are those before the task.

Never test against the production server or database. `docs/concurrency/audit.md` ("Live test setup") shows how to start a separate one.

## File structure

| File | Change | Responsibility here |
|---|---|---|
| `ios/Sources/Claudio/APIClient.swift` | edit | the new bodies, one task |
| `ios/Sources/Claudio/DraftBox.swift` | new | `KeptDrafts` in `UserDefaults` |
| `ios/Sources/Claudio/GraphView.swift` | edit | delete confirmation, approvals |
| `ios/Sources/Claudio/InboxStore.swift` | edit | conditional writes, kept edits, loaded tasks |
| `ios/Sources/Claudio/InboxView.swift` | edit | approvals |
| `ios/Sources/Claudio/TaskDetailsView.swift` | edit | fields, conflicts, unsaved text, hold |
| `ios/Sources/ClaudioCore/APIRoutes.swift` | edit | delete route |
| `ios/Sources/ClaudioCore/GraphModels.swift` | edit | `revision`, `confirm`, request bodies |
| `ios/Sources/ClaudioCore/KeptDrafts.swift` | new | unsent text by id |
| `ios/Sources/ClaudioCore/TaskDetails.swift` | edit | delete message, task lookup |
| `ios/Sources/ClaudioCore/TaskEdit.swift` | new | text, base, conflicts, request |
| `ios/Sources/ClaudioCore/TaskHold.swift` | edit | when a hold is needed |
| `ios/Sources/ClaudioCore/TransitionRefusal.swift` | edit | `expected_revision`, `holder` |
| `ios/Tests/ClaudioCoreTests/StaleActionTests.swift` | new | tests |
| `ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift` | edit | tests |
| `ios/Tests/ClaudioCoreTests/TaskEditTests.swift` | new | tests |
| `ios/Tests/ClaudioCoreTests/TaskHoldTests.swift` | edit | tests |

### Task 1: Model a task edit that notices changes made elsewhere

T1, E1 and E4, as pure logic. The base only moves forward while there is no conflict, so a save after "Keep mine" replaces exactly the text the user saw. `KeptDrafts` is generic: plan 7 uses it for answers.

**Files:**
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift:67-72, 95-101, 124-129, 136-142, 168-173, 364-373`
- Create: `ios/Sources/ClaudioCore/KeptDrafts.swift`
- Create: `ios/Sources/ClaudioCore/TaskEdit.swift`
- Test: `ios/Tests/ClaudioCoreTests/TaskEditTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/TaskEditTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

private func task(_ title: String, _ prompt: String, revision: Int64? = 1) -> ClaudioTask {
    ClaudioTask(id: 1, app: "claudio", title: title, prompt: prompt, revision: revision)
}

/// T1: B types a title while A saves a new prompt.
@Test func anEditOfOneFieldFollowsTheOther() {
    var edit = TaskEdit(task("old", "prompt"))
    edit.title = " new "
    let theirs = task("old", "their prompt", revision: 2)
    edit.follow(theirs)
    #expect(edit.prompt == "their prompt")
    #expect(edit.conflicts(with: theirs).isEmpty)
    #expect(edit.request == UpdateTaskRequest(title: "new", prompt: nil, baseRevision: 2))
}

@Test func theSameFieldChangedTwiceIsAConflict() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    let theirs = task("t", "theirs", revision: 2)
    edit.follow(theirs)
    #expect(edit.prompt == "mine")
    #expect(edit.conflicts(with: theirs).map(\.field) == [.prompt])
    #expect(edit.conflicts(with: theirs).map(\.theirs) == ["theirs"])
    #expect(!edit.canSave(over: theirs))
    #expect(edit.request.baseRevision == 1)

    var keep = edit
    keep.resolve(.prompt, with: theirs, keepMine: true)
    #expect(keep.canSave(over: theirs))
    #expect(keep.request == UpdateTaskRequest(prompt: "mine", baseRevision: 2))

    edit.resolve(.prompt, with: theirs, keepMine: false)
    #expect(edit.prompt == "theirs")
    #expect(!edit.hasChanges)
}

@Test func theSameTextOnBothSidesIsNoConflict() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "same"
    let theirs = task("t", "same", revision: 2)
    edit.follow(theirs)
    #expect(!edit.hasChanges)
}

@Test func textTypedDuringASaveStaysUnsaved() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "one"
    let sent = edit.request
    edit.prompt = "one two"
    edit.saved(sent, as: task("t", "one", revision: 2))
    #expect(edit.request == UpdateTaskRequest(prompt: "one two", baseRevision: 2))
}

@Test func anEmptyPromptOrNoChangeCannotBeSaved() {
    let t = task("t ", "prompt\n")
    var edit = TaskEdit(t)
    #expect(!edit.hasChanges)
    edit.prompt = "  "
    #expect(!edit.canSave(over: t))
}

/// A server from before revisions sends none, and gets none back.
@Test func revisionIsOptional() throws {
    var edit = TaskEdit(task("t", "p", revision: nil))
    edit.title = "x"
    let body = String(decoding: try JSON.encoder.encode(edit.request), as: UTF8.self)
    #expect(body == #"{"title":"x"}"#)
}

/// E1 and E4: the text comes back with the version it started from, also in a new process.
@Test func keptEditsSurviveARestart() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    var kept = KeptDrafts<TaskEdit>()
    kept.keep(edit, for: 7)
    let restored = KeptDrafts<TaskEdit>.decode(kept.encoded())
    #expect(restored[7] == edit)
    #expect(restored[7]?.conflicts(with: task("t", "theirs", revision: 2)).count == 1)
    #expect(restored[7]?.unsavedText == "mine")
    #expect(restored[8] == nil)
}

@Test func keptDraftsDropTheOldestAndJunk() {
    var kept = KeptDrafts<String>()
    for id in 1...4 { kept.keep("\(id)", for: Int64(id), cap: 3) }
    kept.keep("2 again", for: 2, cap: 3)
    kept.keep("5", for: 5, cap: 3)
    #expect((1...5).map { kept[$0] } == [nil, "2 again", nil, "4", "5"])
    kept.keep(nil, for: 4)
    #expect(kept[4] == nil)
    #expect(KeptDrafts<String>.decode(Data("junk".utf8)) == KeptDrafts())
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'anEditOfOneFieldFollowsTheOther|theSameFieldChangedTwiceIsAConflict|theSameTextOnBothSidesIsNoConflict|textTypedDuringASaveStaysUnsaved|anEmptyPromptOrNoChangeCannotBeSaved|revisionIsOptional|keptEditsSurviveARestart|keptDraftsDropTheOldestAndJunk')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/TaskEditTests.swift:6:80: error: extra argument 'revision' in call
ios/Tests/ClaudioCoreTests/TaskEditTests.swift:11:16: error: cannot find 'TaskEdit' in scope
```


- [ ] **Step 3: Implement**

Change `ios/Sources/ClaudioCore/GraphModels.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/GraphModels.swift b/ios/Sources/ClaudioCore/GraphModels.swift
--- a/ios/Sources/ClaudioCore/GraphModels.swift
+++ b/ios/Sources/ClaudioCore/GraphModels.swift
@@ -67,6 +67,9 @@ public struct ClaudioTask: Codable, Identifiable, Hashable, Sendable {
     public var holdable: Bool
     /// The buttons the server permits, in the order to draw them.
     public var actions: [TaskAction]
+    /// Counts the changes a stale screen must not act on; sent back with edits, actions and
+    /// deletes. nil from a server that has none.
+    public var revision: Int64?
 
     public init(
         id: Int64,
@@ -95,7 +98,8 @@ public struct ClaudioTask: Codable, Identifiable, Hashable, Sendable {
         needsApproval: Bool = false,
         displayStatus: String? = nil,
         holdable: Bool = false,
-        actions: [TaskAction] = []
+        actions: [TaskAction] = [],
+        revision: Int64? = nil
     ) {
         self.id = id
         self.app = app
@@ -124,6 +128,7 @@ public struct ClaudioTask: Codable, Identifiable, Hashable, Sendable {
         self.displayStatus = displayStatus ?? status
         self.holdable = holdable
         self.actions = actions
+        self.revision = revision
     }
 
     /// `displayStatus` plus the "waiting" pill for a running task that asked a question. Pills
@@ -136,7 +141,7 @@ public struct ClaudioTask: Codable, Identifiable, Hashable, Sendable {
         case id, app, projectId, projectTitle, kind, planPath, title, prompt, status
         case waitingForAnswer, orchestratorNeeded, orchestratorError, runnerMachine, worktreePath
         case branch, tmuxSession, summary, error, createdAt, startedAt, completedAt
-        case prevStatus, holdUntil, needsApproval, displayStatus, holdable, actions
+        case prevStatus, holdUntil, needsApproval, displayStatus, holdable, actions, revision
     }
 
     public init(from decoder: Decoder) throws {
@@ -168,6 +173,7 @@ public struct ClaudioTask: Codable, Identifiable, Hashable, Sendable {
         displayStatus = try c.decodeIfPresent(String.self, forKey: .displayStatus) ?? status
         holdable = try c.decodeIfPresent(Bool.self, forKey: .holdable) ?? false
         actions = try c.decodeIfPresent([TaskAction].self, forKey: .actions) ?? []
+        revision = try c.decodeIfPresent(Int64.self, forKey: .revision)
     }
 
     /// The kind, with a missing or unknown value read as a plain task.
@@ -364,10 +370,13 @@ public struct CreateTaskRequest: Codable, Hashable, Sendable {
 public struct UpdateTaskRequest: Codable, Hashable, Sendable {
     public var title: String?
     public var prompt: String?
+    /// The revision the edit started from: 409 when a field sent here changed since.
+    public var baseRevision: Int64?
 
-    public init(title: String? = nil, prompt: String? = nil) {
+    public init(title: String? = nil, prompt: String? = nil, baseRevision: Int64? = nil) {
         self.title = title
         self.prompt = prompt
+        self.baseRevision = baseRevision
     }
 }
 
```

Create `ios/Sources/ClaudioCore/KeptDrafts.swift`:

```swift
import Foundation

/// Text the user typed and has not sent, kept on this device by item id so it survives leaving
/// the screen or the app being killed. It is offered back on the item's screen, never sent by
/// itself. The oldest drafts drop off past `cap`.
public struct KeptDrafts<Value: Codable & Equatable & Sendable>: Codable, Equatable, Sendable {
    private struct Entry: Codable, Equatable, Sendable {
        var id: Int64
        var value: Value
    }

    /// Oldest first.
    private var entries: [Entry] = []

    public init() {}

    public subscript(id: Int64) -> Value? { entries.last { $0.id == id }?.value }

    /// Keeps `value` for `id`; nil forgets it.
    public mutating func keep(_ value: Value?, for id: Int64, cap: Int = 100) {
        entries.removeAll { $0.id == id }
        if let value { entries.append(Entry(id: id, value: value)) }
        if entries.count > cap { entries.removeFirst(entries.count - cap) }
    }

    /// The stored form. Data this version cannot read counts as no drafts.
    public static func decode(_ data: Data?) -> KeptDrafts {
        data.flatMap { try? JSONDecoder().decode(KeptDrafts.self, from: $0) } ?? KeptDrafts()
    }

    public func encoded() -> Data? { try? JSONEncoder().encode(self) }
}
```

Create `ios/Sources/ClaudioCore/TaskEdit.swift`:

```swift
import Foundation

/// A task's title and prompt while the user edits them: the text in the fields, and the server's
/// text and revision it started from. A field the user has not changed follows the server; only
/// changed fields are sent, so a title typed here and a prompt typed on another device both stay.
public struct TaskEdit: Codable, Equatable, Sendable {
    public enum Field: String, CaseIterable, Identifiable, Sendable {
        case title, prompt
        public var id: String { rawValue }
        public var label: String { self == .title ? "Title" : "Prompt" }
    }

    /// A field changed both here and on the server.
    public struct Conflict: Equatable, Identifiable, Sendable {
        public var field: Field
        public var theirs: String
        public var id: Field { field }
    }

    public var title = ""
    public var prompt = ""
    private var baseTitle = ""
    private var basePrompt = ""
    /// nil when the server is from before revisions: it then saves without checking.
    private var baseRevision: Int64?

    public init() {}

    public init(_ task: ClaudioTask) {
        title = task.title
        prompt = task.prompt
        setBase(task)
    }

    public var changedFields: [Field] { Field.allCases.filter { Self.clean(text($0)) != Self.clean(base($0)) } }
    public var hasChanges: Bool { !changedFields.isEmpty }

    public func text(_ field: Field) -> String { field == .title ? title : prompt }

    /// The changed fields whose text on the server is no longer the one the edit started from.
    public func conflicts(with task: ClaudioTask) -> [Conflict] {
        changedFields.compactMap { field in
            let theirs = Self.text(field, of: task)
            guard Self.clean(theirs) != Self.clean(base(field)), Self.clean(theirs) != Self.clean(text(field)) else { return nil }
            return Conflict(field: field, theirs: theirs)
        }
    }

    public func canSave(over task: ClaudioTask) -> Bool {
        hasChanges && !Self.clean(prompt).isEmpty && conflicts(with: task).isEmpty
    }

    /// The server's task changed: unchanged fields show its text. The base moves along unless a
    /// field is in conflict, which the user resolves first.
    public mutating func follow(_ task: ClaudioTask) {
        let changed = changedFields
        if !changed.contains(.title) { title = task.title; baseTitle = task.title }
        if !changed.contains(.prompt) { prompt = task.prompt; basePrompt = task.prompt }
        if conflicts(with: task).isEmpty { setBase(task) }
    }

    /// Resolves a conflict: the server's text goes in the field, or this text will replace it.
    public mutating func resolve(_ field: Field, with task: ClaudioTask, keepMine: Bool) {
        let theirs = Self.text(field, of: task)
        switch field {
        case .title:
            baseTitle = theirs
            if !keepMine { title = theirs }
        case .prompt:
            basePrompt = theirs
            if !keepMine { prompt = theirs }
        }
        if conflicts(with: task).isEmpty { setBase(task) }
    }

    /// The PATCH body: only the changed fields.
    public var request: UpdateTaskRequest {
        let changed = changedFields
        return UpdateTaskRequest(
            title: changed.contains(.title) ? Self.clean(title) : nil,
            prompt: changed.contains(.prompt) ? Self.clean(prompt) : nil,
            baseRevision: baseRevision
        )
    }

    /// The server saved `sent` as `task`. Text typed while it was on its way stays unsaved.
    public mutating func saved(_ sent: UpdateTaskRequest, as task: ClaudioTask) {
        if Self.clean(title) == sent.title { title = task.title }
        if Self.clean(prompt) == sent.prompt { prompt = task.prompt }
        setBase(task)
    }

    /// Everything unsaved, for Copy when the task can no longer be edited.
    public var unsavedText: String { changedFields.map { Self.clean(text($0)) }.joined(separator: "\n\n") }

    private mutating func setBase(_ task: ClaudioTask) {
        baseTitle = task.title
        basePrompt = task.prompt
        baseRevision = task.revision
    }

    private func base(_ field: Field) -> String { field == .title ? baseTitle : basePrompt }

    private static func text(_ field: Field, of task: ClaudioTask) -> String { field == .title ? task.title : task.prompt }

    private static func clean(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }
}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'anEditOfOneFieldFollowsTheOther|theSameFieldChangedTwiceIsAConflict|theSameTextOnBothSidesIsNoConflict|textTypedDuringASaveStaysUnsaved|anEmptyPromptOrNoChangeCannotBeSaved|revisionIsOptional|keptEditsSurviveARestart|keptDraftsDropTheOldestAndJunk')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
scripts/check-dictation
```

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/GraphModels.swift ios/Sources/ClaudioCore/KeptDrafts.swift ios/Sources/ClaudioCore/TaskEdit.swift ios/Tests/ClaudioCoreTests/TaskEditTests.swift
git commit -m "Model a task edit that notices changes made elsewhere"
```

### Task 2: Act only on the task the user is looking at

T5, T6, T7 and T11 in the app. `fire`, `deleteTask` and `approveProject` take what is on screen, so a call site cannot leave out the revision. The graph's Delete asks first, with the same words as the details screen. An action with `confirm` asks the server's question. As `ios/AGENTS.md` demands, a 409 shows the server's message and its task: no retry, no optimistic change.

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift:118-128, 136-143, 155-163`
- Modify: `ios/Sources/Claudio/GraphView.swift:38-43, 316-321, 538-554, 561-567, 576-582, 666-696`
- Modify: `ios/Sources/Claudio/InboxStore.swift:608-624, 638-646, 666-673`
- Modify: `ios/Sources/Claudio/InboxView.swift:417-425, 431-437`
- Modify: `ios/Sources/Claudio/TaskDetailsView.swift:36-42, 324-332, 335-341, 488-494, 496-504, 539-545, 579-585, 607-613`
- Modify: `ios/Sources/ClaudioCore/APIRoutes.swift:93-98`
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift:14-26, 380-385, 394-408`
- Modify: `ios/Sources/ClaudioCore/TaskDetails.swift:146-151`
- Modify: `ios/Sources/ClaudioCore/TransitionRefusal.swift:3-11`
- Test: `ios/Tests/ClaudioCoreTests/StaleActionTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/StaleActionTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

private func json(_ body: some Encodable) throws -> String {
    let e = JSONEncoder()
    e.keyEncodingStrategy = .convertToSnakeCase
    e.outputFormatting = .sortedKeys
    return String(decoding: try e.encode(body), as: UTF8.self)
}

/// T5 and T11: the server compares the revision with the task it has now.
@Test func actionsNameTheRevisionOnScreen() throws {
    #expect(try json(TransitionRequest(expectedRevision: 4)) == #"{"actor":"user","expected_revision":4}"#)
    #expect(try json(TransitionRequest(holder: "h")) == #"{"actor":"user","holder":"h"}"#)
    #expect(try json(TransitionRequest()) == #"{"actor":"user"}"#)
    let base = URL(string: "http://server:1/")!
    #expect(APIRoutes.deleteTask(base, id: 9, expectedRevision: 4).absoluteString == "http://server:1/api/tasks/9?expected_revision=4")
    #expect(APIRoutes.deleteTask(base, id: 9, expectedRevision: nil).absoluteString == "http://server:1/api/tasks/9")
}

/// T5: cancelling a running task asks first, with the server's words.
@Test func anActionCanAskForConfirmation() throws {
    let a = try JSON.decoder.decode(TaskAction.self, from: Data(#"{"trigger":"cancel","style":"destructive","confirm":"This stops the running agent."}"#.utf8))
    #expect(a.confirm == "This stops the running agent.")
    let b = try JSON.decoder.decode(TaskAction.self, from: Data(#"{"trigger":"approve","style":"default"}"#.utf8))
    #expect(b.confirm == nil)
}

/// T6: only the drafts on screen are approved.
@Test func approvingAProjectNamesTheDraftsOnScreen() throws {
    let tasks = [
        ClaudioTask(id: 1, app: "a", projectId: 3, prompt: "p"),
        ClaudioTask(id: 2, app: "a", projectId: 3, prompt: "p", status: "queued"),
        ClaudioTask(id: 4, app: "a", projectId: 3, prompt: "p", status: "on_hold", displayStatus: "draft"),
        ClaudioTask(id: 5, app: "a", projectId: 8, prompt: "p"),
    ]
    #expect(tasks.draftTaskIDs(inProject: 3) == [1, 4])
    #expect(try json(ApproveProjectRequest(taskIds: [1, 4])) == #"{"task_ids":[1,4]}"#)
}

/// T7: the dialog says what happens to the tasks that wait on this one.
@Test func deletingSaysWhatHappensToDependents() {
    let x = ClaudioTask(id: 1, app: "a", prompt: "p", status: "queued")
    let edges = [2, 3].map { GraphEdge(fromKind: "task", fromId: 1, toKind: "task", toId: $0, source: "user") }
    func graph(_ n: Int) -> AppGraph { AppGraph(app: "a", nodes: [], edges: Array(edges.prefix(n))) }
    #expect(TaskDetails.deleteMessage(for: x, in: nil) == "This removes the task and its dependency links.")
    #expect(TaskDetails.deleteMessage(for: x, in: graph(1)).hasSuffix("One task depends on it; if it is queued, it goes back to draft."))
    #expect(TaskDetails.deleteMessage(for: x, in: graph(2)).hasSuffix("2 tasks depend on it; the queued ones go back to draft."))
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'actionsNameTheRevisionOnScreen|anActionCanAskForConfirmation|approvingAProjectNamesTheDraftsOnScreen|deletingSaysWhatHappensToDependents')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/StaleActionTests.swift:14:58: error: extra argument 'expectedRevision' in call
ios/Tests/ClaudioCoreTests/StaleActionTests.swift:15:48: error: extra argument 'holder' in call
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/APIClient.swift`:

```diff
diff --git a/ios/Sources/Claudio/APIClient.swift b/ios/Sources/Claudio/APIClient.swift
--- a/ios/Sources/Claudio/APIClient.swift
+++ b/ios/Sources/Claudio/APIClient.swift
@@ -118,11 +118,11 @@ struct APIClient: Sendable {
     /// Fires a trigger on a task (POST api/tasks/{id}/transitions/{trigger}) and returns the task
     /// as the server holds it afterwards. Throws an APIError with the server's message and,
     /// for a 409, the task as it stands.
-    func fire(_ id: Int64, trigger: String) async throws -> ClaudioTask {
+    func fire(_ id: Int64, trigger: String, _ body: TransitionRequest) async throws -> ClaudioTask {
         var req = URLRequest(url: APIRoutes.transition(baseURL, id: id, trigger: trigger))
         req.httpMethod = "POST"
         req.setValue("application/json", forHTTPHeaderField: "Content-Type")
-        req.httpBody = try JSON.encoder.encode(TransitionRequest())
+        req.httpBody = try JSON.encoder.encode(body)
         let (data, response) = try await send(req)
         try check(response, data)
         return try JSON.decoder.decode(ClaudioTask.self, from: data)
@@ -136,8 +136,8 @@ struct APIClient: Sendable {
         try check(response, data)
     }
 
-    func deleteTask(_ id: Int64) async throws {
-        var req = URLRequest(url: baseURL.appending(path: "api/tasks/\(id)"))
+    func deleteTask(_ id: Int64, expectedRevision: Int64?) async throws {
+        var req = URLRequest(url: APIRoutes.deleteTask(baseURL, id: id, expectedRevision: expectedRevision))
         req.httpMethod = "DELETE"
         let (data, response) = try await send(req)
         try check(response, data)
@@ -155,9 +155,12 @@ struct APIClient: Sendable {
     }
 
     /// Approves every draft task of a project.
-    func approveProject(_ id: Int64) async throws {
+    /// Queues the project's drafts in `taskIDs`; a server from before task_ids queues them all.
+    func approveProject(_ id: Int64, taskIDs: [Int64]) async throws {
         var req = URLRequest(url: APIRoutes.approveProject(baseURL, id: id))
         req.httpMethod = "POST"
+        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
+        req.httpBody = try JSON.encoder.encode(ApproveProjectRequest(taskIds: taskIDs))
         let (data, response) = try await send(req)
         try check(response, data)
     }
```

Change `ios/Sources/Claudio/GraphView.swift`:

```diff
diff --git a/ios/Sources/Claudio/GraphView.swift b/ios/Sources/Claudio/GraphView.swift
--- a/ios/Sources/Claudio/GraphView.swift
+++ b/ios/Sources/Claudio/GraphView.swift
@@ -38,6 +38,8 @@ struct GraphView: View {
     /// The task node flashed after it was brought into view.
     @State private var highlightedTaskID: Int64?
 
+    /// The task whose delete, picked in a node's menu, waits for confirmation.
+    @State private var deletingTask: ClaudioTask?
     @State private var selectedTask: TaskSelection?
     /// A follow-up task created from the task details sheet, handed to onCreated once the sheet is gone.
     @State private var createdFollowUp: ClaudioTask?
@@ -316,6 +318,16 @@ struct GraphView: View {
             }
             .sheetScreens()
         }
+        .confirmationDialog(
+            deletingTask.map { "Delete task #\($0.id)?" } ?? "",
+            isPresented: Binding(get: { deletingTask != nil }, set: { if !$0 { deletingTask = nil } }),
+            titleVisibility: .visible,
+            presenting: deletingTask
+        ) { task in
+            Button("Delete", role: .destructive) { Task { await deleteTask(task) } }
+        } message: { task in
+            Text(TaskDetails.deleteMessage(for: task, in: graph))
+        }
         .sheet(item: $selectedEdge) { edge in
             EdgeDetailSheet(app: app, positionedEdge: edge, graph: graph)
         }
@@ -538,17 +550,18 @@ struct GraphView: View {
         ]) { a, _ in a })
     }
 
-    private func approveHandler(for taskID: Int64) -> (@MainActor () -> Void)? {
+    private func approveHandler(for task: ClaudioTask) -> (@MainActor () -> Void)? {
         guard connectingForTaskID == nil else { return nil }
         return {
-            Task { await approveTask(taskID) }
+            Task { await approveTask(task) }
         }
     }
 
     private func projectApproveHandler(for projectID: Int64) -> (@MainActor () -> Void)? {
         guard connectingForTaskID == nil else { return nil }
+        let shown = graph.draftTaskIDs(inProject: projectID)
         return {
-            Task { await approveProject(projectID) }
+            Task { await approveProject(projectID, taskIDs: shown) }
         }
     }
 
@@ -561,7 +574,7 @@ struct GraphView: View {
                 isSelected: selectedTask?.id == task.id || connectingForTaskID == task.id,
                 isConnectTarget: connectingForTaskID != nil && connectingForTaskID != task.id,
                 isHighlighted: highlightedTaskID == task.id,
-                onApprove: approveHandler(for: task.id)
+                onApprove: approveHandler(for: task)
             )
             .onTapGesture {
                 handleNodeTap(kind: "task", id: task.id, question: nil)
@@ -576,7 +589,7 @@ struct GraphView: View {
                 #endif
                 CopySessionMenuItem(task: task)
                 Button(role: .destructive) {
-                    Task { await deleteTask(task.id) }
+                    deletingTask = task
                 } label: {
                     Label("Delete", systemImage: "trash")
                 }
@@ -666,31 +679,31 @@ struct GraphView: View {
         }
     }
 
-    private func approveTask(_ taskID: Int64) async {
+    private func approveTask(_ task: ClaudioTask) async {
         do {
-            try await store.fire(taskID, trigger: "approve", app: app)
+            try await store.fire(TaskDisplay.approveTrigger, on: task)
         } catch {
             errorAlert = error.localizedDescription
         }
     }
 
-    private func approveProject(_ projectID: Int64) async {
+    private func approveProject(_ projectID: Int64, taskIDs: [Int64]) async {
         do {
-            try await store.approveProject(projectID, app: app)
+            try await store.approveProject(projectID, app: app, taskIDs: taskIDs)
         } catch {
             errorAlert = error.localizedDescription
         }
     }
 
-    private func deleteTask(_ taskID: Int64) async {
-        if connectingForTaskID == taskID {
+    private func deleteTask(_ task: ClaudioTask) async {
+        if connectingForTaskID == task.id {
             connectingForTaskID = nil
         }
-        if selectedTask?.id == taskID {
+        if selectedTask?.id == task.id {
             selectedTask = nil
         }
         do {
-            try await store.deleteTask(taskID, app: app)
+            try await store.deleteTask(task)
         } catch {
             errorAlert = error.localizedDescription
         }
```

Change `ios/Sources/Claudio/InboxStore.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxStore.swift b/ios/Sources/Claudio/InboxStore.swift
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -608,17 +608,29 @@ final class InboxStore {
         }
     }
 
-    func updateTask(_ id: Int64, app: String, title: String? = nil, prompt: String? = nil) async throws {
-        _ = try await client.updateTask(id, UpdateTaskRequest(title: title, prompt: prompt))
-        await refreshApp(app)
+    @discardableResult
+    func updateTask(_ id: Int64, app: String, _ update: UpdateTaskRequest) async throws -> ClaudioTask {
+        try await change(app) { try await self.client.updateTask(id, update) }
     }
 
-    /// Fires a trigger and swaps in the server's task. A refused trigger (409) still swaps in
-    /// the task the server sent, then rethrows so the screen shows the server's message.
+    /// Fires a trigger on `task` as it is on screen: the server refuses when it changed since.
     @discardableResult
-    func fire(_ id: Int64, trigger: String, app: String) async throws -> ClaudioTask {
+    func fire(_ trigger: String, on task: ClaudioTask, holder: String? = nil) async throws -> ClaudioTask {
+        let body = TransitionRequest(expectedRevision: task.revision, holder: holder)
+        return try await change(task.app) { try await self.client.fire(task.id, trigger: trigger, body) }
+    }
+
+    /// Holds or releases a task for one editor, whatever changed on it meanwhile.
+    func fireHold(_ trigger: String, _ id: Int64, app: String, holder: String) async throws {
+        try await change(app) { try await self.client.fire(id, trigger: trigger, TransitionRequest(holder: holder)) }
+    }
+
+    /// Runs a request that changes a task and swaps in the server's copy. A refusal (409) also
+    /// swaps in the task the server sent, then rethrows so the screen shows the server's message.
+    @discardableResult
+    private func change(_ app: String, _ request: () async throws -> ClaudioTask) async throws -> ClaudioTask {
         do {
-            let task = try await client.fire(id, trigger: trigger)
+            let task = try await request()
             replaceLocal(task)
             await refreshApp(app)
             return task
@@ -638,9 +650,16 @@ final class InboxStore {
         tasks[index] = task
     }
 
-    func deleteTask(_ id: Int64, app: String) async throws {
-        try await client.deleteTask(id)
-        await refreshApp(app)
+    /// Deletes `task` as it is on screen; refused when it changed since (it started, say).
+    func deleteTask(_ task: ClaudioTask) async throws {
+        do {
+            try await client.deleteTask(task.id, expectedRevision: task.revision)
+        } catch let error as APIError {
+            if let current = error.task { replaceLocal(current) }
+            await refreshApp(task.app)
+            throw error
+        }
+        await refreshApp(task.app)
     }
 
     func addDependency(taskId: Int64, app: String, depKind: String, depId: Int64, reason: String? = nil) async throws {
@@ -666,8 +685,9 @@ final class InboxStore {
         await refreshApp(app)
     }
 
-    func approveProject(_ id: Int64, app: String) async throws {
-        try await client.approveProject(id)
+    /// Approves the project's drafts that were on screen.
+    func approveProject(_ id: Int64, app: String, taskIDs: [Int64]) async throws {
+        try await client.approveProject(id, taskIDs: taskIDs)
         await refreshApp(app)
     }
 
```

Change `ios/Sources/Claudio/InboxView.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxView.swift b/ios/Sources/Claudio/InboxView.swift
--- a/ios/Sources/Claudio/InboxView.swift
+++ b/ios/Sources/Claudio/InboxView.swift
@@ -417,9 +417,10 @@ struct OpenInboxList: View {
     /// Approves every draft of the project; the store then refetches the tasks, so the whole
     /// cluster leaves Drafts. A failure shows in the notice banner.
     private func approveProject(_ projectID: Int64, app: String) {
+        let shown = store.tasks.draftTaskIDs(inProject: projectID)
         Task {
             do {
-                try await store.approveProject(projectID, app: app)
+                try await store.approveProject(projectID, app: app, taskIDs: shown)
             } catch {
                 store.notice = error.localizedDescription
             }
@@ -431,7 +432,7 @@ struct OpenInboxList: View {
     private func approve(_ task: ClaudioTask) {
         Task {
             do {
-                try await store.fire(task.id, trigger: TaskDisplay.approveTrigger, app: task.app)
+                try await store.fire(TaskDisplay.approveTrigger, on: task)
             } catch {
                 store.notice = error.localizedDescription
             }
```

Change `ios/Sources/Claudio/TaskDetailsView.swift`:

```diff
diff --git a/ios/Sources/Claudio/TaskDetailsView.swift b/ios/Sources/Claudio/TaskDetailsView.swift
--- a/ios/Sources/Claudio/TaskDetailsView.swift
+++ b/ios/Sources/Claudio/TaskDetailsView.swift
@@ -36,7 +36,11 @@ struct TaskDetailsView: View {
     @State private var saving = false
     @State private var errorMessage: String?
     @State private var confirmingDelete = false
+    /// The action waiting for the user's confirmation.
+    @State private var confirmingAction: TaskAction?
     @State private var showingFollowUp = false
+    /// Names this editor's hold on the server.
+    @State private var holder = UUID().uuidString
     /// Which editable field has the keyboard; focusing one starts an edit session.
     @FocusState private var focusedField: EditField?
     /// A field's mic is recording into it; the field gives up its focus meanwhile.
@@ -324,9 +328,20 @@ struct TaskDetailsView: View {
             Section("Actions") {
                 ForEach(actions) { action in
                     Button(TaskStatusText.label(action.trigger), role: action.isDestructive ? .destructive : nil) {
-                        fire(action.trigger, on: task)
+                        if action.confirm == nil { fire(action.trigger, on: task) } else { confirmingAction = action }
                     }
                     .disabled(busy)
+                    .confirmationDialog(
+                        "\(TaskStatusText.label(action.trigger)) task #\(task.id)?",
+                        isPresented: Binding(get: { confirmingAction == action }, set: { if !$0 { confirmingAction = nil } }),
+                        titleVisibility: .visible
+                    ) {
+                        Button(TaskStatusText.label(action.trigger), role: action.isDestructive ? .destructive : nil) {
+                            fire(action.trigger, on: task)
+                        }
+                    } message: {
+                        Text(action.confirm ?? "")
+                    }
                 }
             }
         }
@@ -335,7 +350,7 @@ struct TaskDetailsView: View {
     private func fire(_ trigger: String, on task: ClaudioTask) {
         Task {
             await runAction {
-                try await store.fire(task.id, trigger: trigger, app: task.app)
+                try await store.fire(trigger, on: task, holder: holder)
                 // The transition ended any hold on the server; stop refreshing it.
                 endEditing(release: false)
             }
@@ -488,7 +503,7 @@ struct TaskDetailsView: View {
                 Button("Delete", role: .destructive) {
                     Task {
                         await runAction {
-                            try await store.deleteTask(task.id, app: task.app)
+                            try await store.deleteTask(task)
                             endEditing(release: false)
                             dismiss()
                             onDelete(task.id)
@@ -496,9 +511,7 @@ struct TaskDetailsView: View {
                     }
                 }
             } message: {
-                Text(stopsAgent
-                    ? "This stops the agent and kills its tmux session. Its worktree and branch are kept."
-                    : "This removes the task and its dependency links.")
+                Text(TaskDetails.deleteMessage(for: task, in: graph))
             }
         } footer: {
             if stopsAgent {
@@ -539,7 +552,7 @@ struct TaskDetailsView: View {
         saving = true
         defer { saving = false }
         await runAction {
-            try await store.updateTask(task.id, app: task.app, title: trimmedTitle, prompt: trimmedPrompt)
+            try await store.updateTask(task.id, app: task.app, UpdateTaskRequest(title: trimmedTitle, prompt: trimmedPrompt))
             title = trimmedTitle
             prompt = trimmedPrompt
             lastSyncedTitle = trimmedTitle
@@ -579,7 +592,7 @@ struct TaskDetailsView: View {
     /// session and turns the fields read-only.
     private func hold(_ id: Int64) async -> Bool {
         do {
-            try await store.fire(id, trigger: "hold", app: app ?? task?.app ?? "")
+            try await store.fireHold("hold", id, app: app ?? task?.app ?? "", holder: holder)
             return true
         } catch let error as APIError where error.statusCode == 409 {
             guard !Task.isCancelled else { return false }
@@ -607,7 +620,7 @@ struct TaskDetailsView: View {
         guard release, let id = loadedTaskID else { return }
         Task {
             do {
-                try await store.fire(id, trigger: "release", app: app ?? task?.app ?? "")
+                try await store.fireHold("release", id, app: app ?? task?.app ?? "", holder: holder)
             } catch {
                 holdLog.error("release task \(id) failed: \(error.localizedDescription)")
             }
```

Change `ios/Sources/ClaudioCore/APIRoutes.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/APIRoutes.swift b/ios/Sources/ClaudioCore/APIRoutes.swift
--- a/ios/Sources/ClaudioCore/APIRoutes.swift
+++ b/ios/Sources/ClaudioCore/APIRoutes.swift
@@ -93,6 +93,13 @@ public enum APIRoutes {
         base.appending(path: "api/questions").appending(component: String(id))
     }
 
+    /// DELETE: the task, refused with 409 when it is no longer at `expectedRevision`.
+    public static func deleteTask(_ base: URL, id: Int64, expectedRevision: Int64?) -> URL {
+        let url = base.appending(path: "api/tasks").appending(component: String(id))
+        guard let expectedRevision else { return url }
+        return url.appending(queryItems: [URLQueryItem(name: "expected_revision", value: String(expectedRevision))])
+    }
+
     /// POST: approve every draft task of a project (draft -> queued).
     public static func approveProject(_ base: URL, id: Int64) -> URL {
         base.appending(path: "api/projects").appending(component: String(id)).appending(path: "approve")
```

Change `ios/Sources/ClaudioCore/GraphModels.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/GraphModels.swift b/ios/Sources/ClaudioCore/GraphModels.swift
--- a/ios/Sources/ClaudioCore/GraphModels.swift
+++ b/ios/Sources/ClaudioCore/GraphModels.swift
@@ -14,13 +14,16 @@ public struct TaskAction: Codable, Hashable, Sendable, Identifiable {
     public var trigger: String
     /// "default" or "destructive".
     public var style: String
+    /// What to ask before firing, when the server wants the user to confirm.
+    public var confirm: String?
 
     public var id: String { trigger }
     public var isDestructive: Bool { style == "destructive" }
 
-    public init(trigger: String, style: String = "default") {
+    public init(trigger: String, style: String = "default", confirm: String? = nil) {
         self.trigger = trigger
         self.style = style
+        self.confirm = confirm
     }
 }
 
@@ -380,6 +383,13 @@ public struct UpdateTaskRequest: Codable, Hashable, Sendable {
     }
 }
 
+/// The body of POST /api/projects/{id}/approve: only the drafts the user saw.
+public struct ApproveProjectRequest: Codable, Hashable, Sendable {
+    public var taskIds: [Int64]
+
+    public init(taskIds: [Int64]) { self.taskIds = taskIds }
+}
+
 public struct AddDependencyRequest: Codable, Hashable, Sendable {
     public var depKind: String
     public var depId: Int64
@@ -394,15 +404,18 @@ public struct AddDependencyRequest: Codable, Hashable, Sendable {
     }
 }
 
+extension Sequence where Element == ClaudioTask {
+    /// Ids of a project's draft tasks in this list, as AppGraph.draftTaskIDs(inProject:).
+    public func draftTaskIDs(inProject projectID: Int64) -> [Int64] {
+        filter { $0.projectId == projectID && $0.displayStatus == "draft" }.map(\.id)
+    }
+}
+
 extension AppGraph {
     /// Ids of a project's draft tasks: the ones approving the project queues. A draft on hold
     /// while it is edited counts (the server queues it when the hold ends).
     public func draftTaskIDs(inProject projectID: Int64) -> [Int64] {
-        nodes.compactMap { node in
-            guard let task = node.task, task.projectId == projectID,
-                  task.displayStatus == "draft" else { return nil }
-            return task.id
-        }
+        nodes.compactMap(\.task).draftTaskIDs(inProject: projectID)
     }
 }
 
```

Change `ios/Sources/ClaudioCore/TaskDetails.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/TaskDetails.swift b/ios/Sources/ClaudioCore/TaskDetails.swift
--- a/ios/Sources/ClaudioCore/TaskDetails.swift
+++ b/ios/Sources/ClaudioCore/TaskDetails.swift
@@ -146,6 +146,19 @@ public enum TaskDetails {
         edge.toKind == "task" && edge.toId > 0 ? edge.toId : nil
     }
 
+    /// What the delete confirmation says. Tasks that wait on this one are named, because without
+    /// it they could start: the server moves the queued ones back to draft.
+    public static func deleteMessage(for task: ClaudioTask, in graph: AppGraph?) -> String {
+        let first = deleteStopsAgent(task)
+            ? "This stops the agent and kills its tmux session. Its worktree and branch are kept."
+            : "This removes the task and its dependency links."
+        let waiting = task.status == "done" ? 0 : dependents(ofTask: task.id, in: graph).count
+        guard waiting > 0 else { return first }
+        return first + (waiting == 1
+            ? " One task depends on it; if it is queued, it goes back to draft."
+            : " \(waiting) tasks depend on it; the queued ones go back to draft.")
+    }
+
     /// Deleting a task whose agent is live also stops it: the runner kills its tmux session.
     public static func deleteStopsAgent(_ task: ClaudioTask) -> Bool {
         !(task.tmuxSession ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && task.status != "done"
```

Change `ios/Sources/ClaudioCore/TransitionRefusal.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/TransitionRefusal.swift b/ios/Sources/ClaudioCore/TransitionRefusal.swift
--- a/ios/Sources/ClaudioCore/TransitionRefusal.swift
+++ b/ios/Sources/ClaudioCore/TransitionRefusal.swift
@@ -3,9 +3,15 @@ import Foundation
 /// The body of POST .../transitions/{trigger}.
 public struct TransitionRequest: Codable, Hashable, Sendable {
     public var actor: String
+    /// The revision of the task on screen: 409 when it changed since. nil skips the check.
+    public var expectedRevision: Int64?
+    /// Which open editor holds or releases the task; every editor has its own hold.
+    public var holder: String?
 
-    public init(actor: String = "user") {
+    public init(actor: String = "user", expectedRevision: Int64? = nil, holder: String? = nil) {
         self.actor = actor
+        self.expectedRevision = expectedRevision
+        self.holder = holder
     }
 }
 
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'actionsNameTheRevisionOnScreen|anActionCanAskForConfirmation|approvingAProjectNamesTheDraftsOnScreen|deletingSaysWhatHappensToDependents')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
scripts/check-dictation
```

By hand: on the Mac, right-click a running task in the graph and choose Delete. It must ask.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/GraphView.swift ios/Sources/Claudio/InboxStore.swift ios/Sources/Claudio/InboxView.swift ios/Sources/Claudio/TaskDetailsView.swift ios/Sources/ClaudioCore/APIRoutes.swift ios/Sources/ClaudioCore/GraphModels.swift ios/Sources/ClaudioCore/TaskDetails.swift ios/Sources/ClaudioCore/TransitionRefusal.swift ios/Tests/ClaudioCoreTests/StaleActionTests.swift
git commit -m "Act only on the task the user is looking at"
```

### Task 3: Keep unsaved task text and hold the task for as long as it exists

T1, T2, T12, T13, E1, E4, E5, N3 and N6 on the screen. The hold starts with focus, dictation or unsaved text, and ends 10 minutes after the last input; the next keystroke takes it again. In the background, a task with unsaved text keeps its lease, which runs out on the server by itself. Leaving the screen releases it, and the text is offered when the task is opened again.

Holds and releases wait for each other, so they arrive in order. A task that no list has is loaded by itself, because the task list leaves out cancelled ones.

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift:98-103`
- Create: `ios/Sources/Claudio/DraftBox.swift`
- Modify: `ios/Sources/Claudio/InboxStore.swift:52-57, 141-146, 516-521, 646-651`
- Modify: `ios/Sources/Claudio/TaskDetailsView.swift:27-36, 41-62, 67-73, 86-93, 95-114, 130-136, 238-274, 285-290, 351-358, 504-510, 522-595, 598-605, 609-626, 639-644`
- Modify: `ios/Sources/ClaudioCore/TaskDetails.swift:104-119`
- Modify: `ios/Sources/ClaudioCore/TaskHold.swift:10-15`
- Test: `ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/TaskHoldTests.swift`

- [ ] **Step 1: Write the failing tests**

Change `ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift`:

```diff
diff --git a/ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift b/ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift
--- a/ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift
+++ b/ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift
@@ -235,3 +235,11 @@ private let bothSides = AppGraph(app: "claudio", edges: [
     #expect(TaskStatusText.label("approve") == "Approve")
     #expect(TaskStatusText.label("") == "")
 }
+
+/// N6: a task cancelled on another device leaves the task list; its own copy is shown.
+@Test func aTaskInNoListIsShownFromItsOwnCopy() {
+    let cancelled = ClaudioTask(id: 9, app: "a", prompt: "p", status: "cancelled")
+    let live = ClaudioTask(id: 9, app: "a", prompt: "p", status: "draft")
+    #expect(TaskDetails.task(id: 9, tasks: [], graph: nil, completed: [], loaded: cancelled)?.status == "cancelled")
+    #expect(TaskDetails.task(id: 9, tasks: [live], graph: nil, completed: [], loaded: cancelled)?.status == "draft")
+}
```

Change `ios/Tests/ClaudioCoreTests/TaskHoldTests.swift`:

```diff
diff --git a/ios/Tests/ClaudioCoreTests/TaskHoldTests.swift b/ios/Tests/ClaudioCoreTests/TaskHoldTests.swift
--- a/ios/Tests/ClaudioCoreTests/TaskHoldTests.swift
+++ b/ios/Tests/ClaudioCoreTests/TaskHoldTests.swift
@@ -46,3 +46,16 @@ private func task(id: Int64 = 1, status: String, prev: String? = nil, display: S
     #expect(t.prevStatus == "draft")
     #expect(t.holdUntil == ISO8601DateFormatter().date(from: "2026-12-22T12:10:00Z"))
 }
+
+/// T13 (only the mic), N3, T2 and E5 (unsaved text without focus), T12 (a forgotten cursor).
+@Test func theHoldFollowsTheUnsavedTextNotTheCursor() {
+    func needed(focused: Bool = false, dictating: Bool = false, unsaved: Bool = false, idle: TimeInterval = 0) -> Bool {
+        TaskHold.isNeeded(focused: focused, dictating: dictating, unsaved: unsaved, idle: idle)
+    }
+    #expect(needed(focused: true))
+    #expect(needed(dictating: true))
+    #expect(needed(unsaved: true, idle: 9 * 60))
+    #expect(!needed())
+    #expect(!needed(focused: true, idle: 10 * 60))
+    #expect(!needed(unsaved: true, idle: 10 * 60))
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aTaskInNoListIsShownFromItsOwnCopy|theHoldFollowsTheUnsavedTextNotTheCursor')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift:243:83: error: extra argument 'loaded' in call
ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift:244:87: error: extra argument 'loaded' in call
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/APIClient.swift`:

```diff
diff --git a/ios/Sources/Claudio/APIClient.swift b/ios/Sources/Claudio/APIClient.swift
--- a/ios/Sources/Claudio/APIClient.swift
+++ b/ios/Sources/Claudio/APIClient.swift
@@ -98,6 +98,13 @@ struct APIClient: Sendable {
         return try JSON.decoder.decode([ClaudioTask].self, from: data)
     }
 
+    /// One task in any status, also cancelled; an APIError with status 404 when it was deleted.
+    func task(_ id: Int64) async throws -> ClaudioTask {
+        let (data, response) = try await URLSession.shared.data(from: baseURL.appending(path: "api/tasks/\(id)"))
+        try check(response, data)
+        return try JSON.decoder.decode(ClaudioTask.self, from: data)
+    }
+
     /// A page of done tasks, newest first; a server without paging answers its plain list.
     /// One page of done tasks, or of ranked search hits when `query` is non-blank.
     func doneTasksPage(limit: Int, before: String?, query: String? = nil) async throws -> TaskPageResponse {
```

Create `ios/Sources/Claudio/DraftBox.swift`:

```swift
import ClaudioCore
import Foundation

/// KeptDrafts in UserDefaults: unsent text by item id, for one server.
@MainActor
struct DraftBox<Value: Codable & Equatable & Sendable> {
    private let key: String

    init(_ name: String, server: URL) { key = "\(name)@\(server.absoluteString)" }

    subscript(id: Int64) -> Value? {
        get { read()[id] }
        nonmutating set {
            var kept = read()
            guard kept[id] != newValue else { return }
            kept.keep(newValue, for: id)
            UserDefaults.standard.set(kept.encoded(), forKey: key)
        }
    }

    private func read() -> KeptDrafts<Value> { .decode(UserDefaults.standard.data(forKey: key)) }
}
```

Change `ios/Sources/Claudio/InboxStore.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxStore.swift b/ios/Sources/Claudio/InboxStore.swift
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -52,6 +52,8 @@ final class InboxStore {
     var serverURL: URL
     /// The latest published iOS version, as the server announced it (app.version events).
     private(set) var publishedIOSVersion: String?
+    /// Tasks fetched one by one because no list has them (cancelled ones), kept current by events.
+    private(set) var loadedTasks: [Int64: ClaudioTask] = [:]
     /// Bumped by View › Reconnect to Server (Mac); whoever runs `run()` restarts it on a change,
     /// as for a new serverURL.
     private(set) var reconnectToken = 0
@@ -141,6 +143,20 @@ final class InboxStore {
         )
     }
 
+    /// Task edits typed and not saved, kept until they are saved or discarded.
+    var keptEdits: DraftBox<TaskEdit> { DraftBox("unsavedTaskEdits", server: serverURL) }
+
+    /// Loads one task that no list has. False when it does not exist any more.
+    func loadTask(_ id: Int64) async throws -> Bool {
+        do {
+            loadedTasks[id] = try await client.task(id)
+            return true
+        } catch let error as APIError where error.statusCode == 404 {
+            loadedTasks[id] = nil
+            return false
+        }
+    }
+
     private var client: APIClient { APIClient(baseURL: serverURL) }
 
     /// The name of the task's project: its own project_title, else the title from its app's
@@ -516,6 +532,7 @@ final class InboxStore {
             receive(.question(q))
         }
         if let t = event.task {
+            if loadedTasks[t.id] != nil { loadedTasks[t.id] = event.type == "task.deleted" ? nil : t }
             completed = CompletedPaging.apply(event: t, deleted: event.type == "task.deleted", to: completed)
             completedSearch = CompletedSearch.apply(event: t, deleted: event.type == "task.deleted", to: completedSearch)
         }
@@ -646,6 +663,7 @@ final class InboxStore {
     /// Swaps in the server's copy of a task already in the task list, so the screen shows the
     /// new status before the next sync.
     private func replaceLocal(_ task: ClaudioTask) {
+        if loadedTasks[task.id] != nil { loadedTasks[task.id] = task }
         guard let index = tasks.firstIndex(where: { $0.id == task.id }) else { return }
         tasks[index] = task
     }
```

Change `ios/Sources/Claudio/TaskDetailsView.swift`:

```diff
diff --git a/ios/Sources/Claudio/TaskDetailsView.swift b/ios/Sources/Claudio/TaskDetailsView.swift
--- a/ios/Sources/Claudio/TaskDetailsView.swift
+++ b/ios/Sources/Claudio/TaskDetailsView.swift
@@ -27,10 +27,8 @@ struct TaskDetailsView: View {
     /// "Depends on…": starts connect mode on the graph for this task (graph context only).
     var onStartConnect: (Int64) -> Void = { _ in }
 
-    @State private var title = ""
-    @State private var prompt = ""
-    @State private var lastSyncedTitle = ""
-    @State private var lastSyncedPrompt = ""
+    /// The title and prompt fields, and the server's version they started from.
+    @State private var edit = TaskEdit()
     @State private var loadedTaskID: Int64?
     @State private var busy = false
     @State private var saving = false
@@ -41,22 +39,24 @@ struct TaskDetailsView: View {
     @State private var showingFollowUp = false
     /// Names this editor's hold on the server.
     @State private var holder = UUID().uuidString
-    /// Which editable field has the keyboard; focusing one starts an edit session.
+    /// Which editable field has the keyboard.
     @FocusState private var focusedField: EditField?
     /// A field's mic is recording into it; the field gives up its focus meanwhile.
     @State private var dictatingTitle = false
     @State private var dictatingPrompt = false
     /// The floating "Show in app graph" button's height with its padding, reserved below the last row.
     @State private var showInGraphHeight: CGFloat = 66
-    /// True from the first focus on the title or prompt until Save, Cancel, leaving the screen
-    /// or the app going to the background. The task is held on the server meanwhile.
-    @State private var editing = false
-    /// Repeats the hold every TaskHold.heartbeatInterval while editing.
+    /// Repeats the hold every TaskHold.heartbeatInterval; set exactly while this editor holds
+    /// the task on the server.
     @State private var heartbeat: Task<Void, Never>?
-    /// The hold was refused with 409: the task started, so its fields turn read-only.
-    @State private var startedWhileOpen = false
-    /// The server's message when it refused the hold.
+    /// The release under way; the next hold waits for it, so they reach the server in order.
+    @State private var releasing: Task<Void, Never>?
+    /// When the user last typed, dictated, focused a field or came back to the app.
+    @State private var lastInput = Date.now
+    /// The server's message when it refused the hold: the task started.
     @State private var lockedMessage: String?
+    /// No list has the task, and the server says it does not exist.
+    @State private var isGone = false
 
     private enum EditField: Hashable {
         case title, prompt
@@ -67,7 +67,8 @@ struct TaskDetailsView: View {
             id: taskID,
             tasks: store.tasks,
             graph: app.flatMap { store.graphs[$0] },
-            completed: store.completed.tasks
+            completed: store.completed.tasks,
+            loaded: store.loadedTasks[taskID]
         )
     }
 
@@ -86,8 +87,12 @@ struct TaskDetailsView: View {
             } else if !questions.isEmpty {
                 // The task list has not caught up yet; its questions can still be answered.
                 Form { questionsSection }
+            } else if edit.hasChanges, isGone {
+                Form { unsavedSection(why: "This task was deleted.") }
+            } else if isGone {
+                ContentUnavailableView("This task was deleted", systemImage: "trash")
             } else {
-                ContentUnavailableView("Task not found", systemImage: "exclamationmark.triangle")
+                ProgressView()
             }
         }
         .navigationTitle(TaskDetails.navigationTitle(for: task, id: taskID, projectTitle: task.flatMap(store.projectTitle(for:))))
@@ -95,20 +100,50 @@ struct TaskDetailsView: View {
         .navigationBarTitleDisplayMode(.inline)
         #endif
         .statusToolbar()
-        .unsentInput(busy || title != lastSyncedTitle || prompt != lastSyncedPrompt)
-        .onAppear { syncFields() }
+        .unsentInput(busy || edit.hasChanges)
+        .onAppear {
+            syncFields()
+            updateHold()
+        }
         .onChange(of: task) { syncFields() }
+        .onChange(of: edit) {
+            if let id = loadedTaskID { store.keptEdits[id] = edit.hasChanges ? edit : nil }
+            userWasHere()
+        }
+        // Cancelled or deleted elsewhere: no list has the task any more.
+        .task(id: MissingTaskKey(id: taskID, missing: task == nil, connected: store.connected)) {
+            guard task == nil else {
+                isGone = false
+                return
+            }
+            isGone = (try? await store.loadTask(taskID)) == false
+            if isGone, loadedTaskID != taskID {
+                endHold()
+                loadedTaskID = taskID
+                edit = store.keptEdits[taskID] ?? TaskEdit()
+            }
+        }
         .onChange(of: task?.status, initial: true) {
             // A push can open this before the task loads, so mark once it shows as done.
             if let status = task?.status, SeenTasks.shouldMark(status: status) { store.markSeen(taskID) }
         }
-        .onChange(of: focusedField) {
-            if focusedField != nil { beginEditing() }
-        }
+        .onChange(of: focusedField) { userWasHere() }
+        .onChange(of: dictatingTitle || dictatingPrompt) { userWasHere() }
         .onChange(of: scenePhase) {
-            if scenePhase == .background { endEditing(release: true) }
+            switch scenePhase {
+            case .active:
+                // The lease may have lapsed meanwhile, so hold again before the next Save.
+                heartbeat?.cancel()
+                heartbeat = nil
+                userWasHere()
+            case .background where !edit.hasChanges:
+                focusedField = nil
+                endHold()
+            default:
+                break // unsaved text keeps its lease
+            }
         }
-        .onDisappear { endEditing(release: true) }
+        .onDisappear { endHold() }
         #if os(macOS)
         .focusedSceneValue(\.focusedTask, menuActions)
         #endif
@@ -130,7 +165,7 @@ struct TaskDetailsView: View {
             if !questions.isEmpty {
                 questionsSection
             }
-            detailsSection(for: task, editable: layout.isEditable && !startedWhileOpen)
+            detailsSection(for: task, editable: layout.isEditable)
             if layout.showsSummary, let summary = task.summary {
                 Section("Summary") {
                     MarkdownTextView(source: summary)
@@ -238,37 +273,38 @@ struct TaskDetailsView: View {
     @ViewBuilder
     private func detailsSection(for task: ClaudioTask, editable: Bool) -> some View {
         if editable {
-            let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
-            let trimmedPrompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
-            let hasChanges = trimmedTitle != task.title || trimmedPrompt != task.prompt
+            conflictSections(for: task)
             Section("Details") {
-                TextField("Title", text: $title)
+                TextField("Title", text: $edit.title)
                     .focused($focusedField, equals: .title)
-                    .dictation($title, isRecording: $dictatingTitle)
-                TextField("Prompt", text: $prompt, axis: .vertical)
+                    .dictation($edit.title, isRecording: $dictatingTitle)
+                TextField("Prompt", text: $edit.prompt, axis: .vertical)
                     .lineLimit(3...10)
                     .focused($focusedField, equals: .prompt)
-                    .dictation($prompt, isRecording: $dictatingPrompt)
+                    .dictation($edit.prompt, isRecording: $dictatingPrompt)
                 HStack {
                     Button(saving ? "Saving…" : "Save") {
                         Task { await saveEdits(for: task) }
                     }
-                    .disabled(busy || !hasChanges || trimmedPrompt.isEmpty)
-                    if editing {
+                    .disabled(busy || !edit.canSave(over: task))
+                    if edit.hasChanges || heartbeat != nil {
                         Spacer()
                         Button("Cancel", role: .cancel) { cancelEdits(for: task) }
                             .disabled(busy)
                     }
                 }
                 .buttonStyle(.borderless)
+                if edit.hasChanges {
+                    Text("Not saved. Your text stays on this device until you save or cancel.")
+                        .font(.caption)
+                        .foregroundStyle(.secondary)
+                }
             }
         } else {
+            if edit.hasChanges {
+                unsavedSection(why: lockedMessage ?? "This task can no longer be edited.")
+            }
             Section("Details") {
-                if startedWhileOpen {
-                    Label(lockedMessage ?? "This task can no longer be edited.", systemImage: "lock.fill")
-                        .font(.callout)
-                        .foregroundStyle(.orange)
-                }
                 let trimmedTitle = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
                 if !trimmedTitle.isEmpty {
                     Text(trimmedTitle)
@@ -285,6 +321,41 @@ struct TaskDetailsView: View {
         }
     }
 
+    /// One section per field that another device changed since this edit began.
+    private func conflictSections(for task: ClaudioTask) -> some View {
+        ForEach(edit.conflicts(with: task)) { conflict in
+            Section("\(conflict.field.label) changed on another device") {
+                Text(conflict.theirs)
+                    .textSelection(.enabled)
+                HStack {
+                    Button("Use this") { edit.resolve(conflict.field, with: task, keepMine: false) }
+                    Spacer()
+                    Button("Keep mine") { edit.resolve(conflict.field, with: task, keepMine: true) }
+                }
+                .buttonStyle(.borderless)
+            }
+        }
+    }
+
+    /// Text typed in a task that can no longer take it.
+    private func unsavedSection(why: String) -> some View {
+        Section("Your unsaved text") {
+            Label(why, systemImage: "lock.fill")
+                .font(.callout)
+                .foregroundStyle(.orange)
+            Text(edit.unsavedText)
+                .textSelection(.enabled)
+            HStack {
+                Button("Copy") { Pasteboard.copy(edit.unsavedText) }
+                Spacer()
+                Button("Discard", role: .destructive) {
+                    if let task { edit = TaskEdit(task) } else { edit = TaskEdit() }
+                }
+            }
+            .buttonStyle(.borderless)
+        }
+    }
+
     private func runtimeSection(for task: ClaudioTask, layout: TaskDetailsLayout) -> some View {
         Section(layout.runtimeTitle) {
             if let err = task.error, !err.isEmpty {
@@ -351,8 +422,9 @@ struct TaskDetailsView: View {
         Task {
             await runAction {
                 try await store.fire(trigger, on: task, holder: holder)
-                // The transition ended any hold on the server; stop refreshing it.
-                endEditing(release: false)
+                // The transition ended this editor's hold; unsaved text needs a new one.
+                endHold(release: false)
+                updateHold()
             }
         }
     }
@@ -504,7 +576,8 @@ struct TaskDetailsView: View {
                     Task {
                         await runAction {
                             try await store.deleteTask(task)
-                            endEditing(release: false)
+                            endHold(release: false)
+                            store.keptEdits[task.id] = nil
                             dismiss()
                             onDelete(task.id)
                         }
@@ -522,74 +595,78 @@ struct TaskDetailsView: View {
 
     // MARK: Editing
 
+    /// Shows the task's text: on opening, what was typed and not saved before, if anything.
     private func syncFields() {
         guard let task else { return }
         if loadedTaskID != task.id {
-            title = task.title
-            prompt = task.prompt
-            lastSyncedTitle = task.title
-            lastSyncedPrompt = task.prompt
+            if loadedTaskID != nil { endHold() }
             errorMessage = nil
-            if loadedTaskID != nil { endEditing(release: true) }
-            startedWhileOpen = false
             lockedMessage = nil
             loadedTaskID = task.id
-            return
-        }
-        // Sync external updates only when the user has not edited locally.
-        if title == lastSyncedTitle && prompt == lastSyncedPrompt {
-            title = task.title
-            prompt = task.prompt
-            lastSyncedTitle = task.title
-            lastSyncedPrompt = task.prompt
+            edit = store.keptEdits[task.id] ?? TaskEdit(task)
         }
+        edit.follow(task)
     }
 
     private func saveEdits(for task: ClaudioTask) async {
-        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
-        let trimmedPrompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
-        guard !trimmedPrompt.isEmpty else { return }
+        let sent = edit.request
         saving = true
         defer { saving = false }
         await runAction {
-            try await store.updateTask(task.id, app: task.app, UpdateTaskRequest(title: trimmedTitle, prompt: trimmedPrompt))
-            title = trimmedTitle
-            prompt = trimmedPrompt
-            lastSyncedTitle = trimmedTitle
-            lastSyncedPrompt = trimmedPrompt
-            endEditing(release: true)
+            let saved = try await store.updateTask(task.id, app: task.app, sent)
+            edit.saved(sent, as: saved)
+            if !edit.hasChanges { focusedField = nil }
+            updateHold()
         }
     }
 
-    /// Cancel: drops the local edits and ends the edit session.
+    /// Cancel: drops the local edits and lets the task go.
     private func cancelEdits(for task: ClaudioTask) {
-        title = task.title
-        prompt = task.prompt
-        lastSyncedTitle = task.title
-        lastSyncedPrompt = task.prompt
-        endEditing(release: true)
+        focusedField = nil
+        edit = TaskEdit(task)
+        endHold()
     }
 
     // MARK: Hold while editing
 
-    /// Starts an edit session on the first focus: holds the task on the server so the
-    /// orchestrator and runner leave it alone, and refreshes the hold until editing ends.
-    /// Hold failures never block editing; they are only logged.
-    private func beginEditing() {
-        guard !editing, !startedWhileOpen, let task, task.holdable else { return }
-        editing = true
+    /// Something the user did in the editor.
+    private func userWasHere() {
+        lastInput = .now
+        updateHold()
+    }
+
+    private var needsHold: Bool {
+        TaskHold.isNeeded(
+            focused: focusedField != nil,
+            dictating: dictatingTitle || dictatingPrompt,
+            unsaved: edit.hasChanges,
+            idle: Date.now.timeIntervalSince(lastInput)
+        )
+    }
+
+    /// Holds the task on the server while it is being edited, so the orchestrator and runner
+    /// leave it alone, and lets it go when it is not. Hold failures never block editing; they
+    /// are only logged.
+    private func updateHold() {
+        guard needsHold, let task, task.holdable else {
+            endHold()
+            return
+        }
+        guard heartbeat == nil else { return }
         let id = task.id
-        heartbeat?.cancel()
+        let previous = releasing
         heartbeat = Task {
-            while !Task.isCancelled {
+            await previous?.value
+            while !Task.isCancelled, needsHold {
                 guard await hold(id) else { return }
                 try? await Task.sleep(for: .seconds(TaskHold.heartbeatInterval))
             }
+            if !Task.isCancelled { endHold() }
         }
     }
 
-    /// One hold call. Returns false when the task already started (409), which ends the
-    /// session and turns the fields read-only.
+    /// One hold call. Returns false when the task already started (409); the task the server
+    /// sent back then turns the fields read-only.
     private func hold(_ id: Int64) async -> Bool {
         do {
             try await store.fireHold("hold", id, app: app ?? task?.app ?? "", holder: holder)
@@ -598,8 +675,7 @@ struct TaskDetailsView: View {
             guard !Task.isCancelled else { return false }
             holdLog.info("task \(id) refused hold; editing locked")
             lockedMessage = error.message
-            startedWhileOpen = true
-            endEditing(release: false)
+            endHold(release: false)
             return false
         } catch {
             if !(error is CancellationError) {
@@ -609,18 +685,18 @@ struct TaskDetailsView: View {
         }
     }
 
-    /// Ends the edit session: stops the heartbeat and, when `release`, lets the task go back
-    /// to its previous status. A failed release is only logged; the lease lapses by itself.
-    private func endEditing(release: Bool) {
-        heartbeat?.cancel()
+    /// Stops the heartbeat and, when `release`, lets the task go back to its previous status.
+    /// A failed release is only logged; the lease lapses by itself.
+    private func endHold(release: Bool = true) {
+        guard let beat = heartbeat else { return }
+        beat.cancel()
         heartbeat = nil
-        guard editing else { return }
-        editing = false
-        focusedField = nil
         guard release, let id = loadedTaskID else { return }
-        Task {
+        let app = app ?? task?.app ?? ""
+        releasing = Task {
+            await beat.value
             do {
-                try await store.fireHold("release", id, app: app ?? task?.app ?? "", holder: holder)
+                try await store.fireHold("release", id, app: app, holder: holder)
             } catch {
                 holdLog.error("release task \(id) failed: \(error.localizedDescription)")
             }
@@ -639,6 +715,13 @@ struct TaskDetailsView: View {
     }
 }
 
+/// When to load the task by itself: it is in no list, and again on reconnecting.
+private struct MissingTaskKey: Equatable {
+    var id: Int64
+    var missing: Bool
+    var connected: Bool
+}
+
 /// TaskDetailsView as a sheet over the app graph: its own navigation stack and a Done button.
 struct TaskDetailsSheet: View {
     @Environment(\.dismiss) private var dismiss
```

Change `ios/Sources/ClaudioCore/TaskDetails.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/TaskDetails.swift b/ios/Sources/ClaudioCore/TaskDetails.swift
--- a/ios/Sources/ClaudioCore/TaskDetails.swift
+++ b/ios/Sources/ClaudioCore/TaskDetails.swift
@@ -104,16 +104,19 @@ public enum TaskDetails {
     }
 
     /// Finds the task among the store's lists: the live task list first, then the app's graph
-    /// (which also holds cancelled tasks), then the Completed tab's pages.
+    /// (which also holds cancelled tasks), then the Completed tab's pages, then the copy loaded
+    /// by itself because no list has it (a task cancelled elsewhere).
     public static func task(
         id: Int64,
         tasks: [ClaudioTask],
         graph: AppGraph?,
-        completed: [ClaudioTask]
+        completed: [ClaudioTask],
+        loaded: ClaudioTask? = nil
     ) -> ClaudioTask? {
         tasks.first { $0.id == id }
             ?? graph?.nodes.first { $0.kind == "task" && $0.id == id }?.task
             ?? completed.first { $0.id == id }
+            ?? loaded
     }
 
     /// The task's open questions, oldest first.
```

Change `ios/Sources/ClaudioCore/TaskHold.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/TaskHold.swift b/ios/Sources/ClaudioCore/TaskHold.swift
--- a/ios/Sources/ClaudioCore/TaskHold.swift
+++ b/ios/Sources/ClaudioCore/TaskHold.swift
@@ -10,6 +10,17 @@ public enum TaskHold {
     /// 10 minutes (model.DefaultHoldLease), so a missed beat or two does not drop the hold.
     public static let heartbeatInterval: TimeInterval = 3 * 60
 
+    /// How long after the last input an open editor still holds its task. A cursor left in a
+    /// field must not keep a queued task from running; the next keystroke holds it again.
+    public static let idleLimit: TimeInterval = 10 * 60
+
+    /// Whether an editor keeps its hold: while the user types or dictates, and after that while
+    /// it has unsaved text, until the user has been idle for `idleLimit`. Focus alone is not
+    /// enough to protect: dictation, hiding the window and leaving the app all take it away.
+    public static func isNeeded(focused: Bool, dictating: Bool, unsaved: Bool, idle: TimeInterval) -> Bool {
+        (focused || dictating || unsaved) && idle < idleLimit
+    }
+
     /// The pill shown on a held task.
     public static let pillText = "On hold while you edit"
 
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aTaskInNoListIsShownFromItsOwnCopy|theHoldFollowsTheUnsavedTextNotTheCursor')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
scripts/check-dictation
```

By hand: type in a queued task on both devices, save on A, and look at B: the other field follows, and the same field shows "changed on another device". Then type on the phone, kill the app and open the task again: the text must be there.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/DraftBox.swift ios/Sources/Claudio/InboxStore.swift ios/Sources/Claudio/TaskDetailsView.swift ios/Sources/ClaudioCore/TaskDetails.swift ios/Sources/ClaudioCore/TaskHold.swift ios/Tests/ClaudioCoreTests/TaskDetailsTests.swift ios/Tests/ClaudioCoreTests/TaskHoldTests.swift
git commit -m "Keep unsaved task text and hold the task for as long as it exists"
```

## Done when

- Title on one device and prompt on the other: both survive.
- The same field on both: the second one sees both texts and chooses.
- Text typed in a task that started, was cancelled or deleted can still be copied, also after a restart.
- No action, delete or approval affects something the user was not shown.
- `.claudio/check` passes.
- `cd ios && ./build.sh` builds the iPhone app on the PC (the macOS check skips `#if os(iOS)` code).
