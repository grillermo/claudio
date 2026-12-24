# New Tasks and Answers in the App Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One tap on Send makes one task or one answer, and text that could not be sent stays available.

**Architecture:** A sheet stamps its create request with a key that stays the same for as long as the request does. Cancel stops a send until the create request leaves the device. The question screen compares the stored answer with the user's own to tell "saved, the reply was lost" from "someone else answered".

**Tech Stack:** Swift 6, SwiftUI for iOS and macOS, `ClaudioCore` (pure logic, tested on Linux with Swift Testing)

---

## Before you start

- **Scenarios fixed:** T8, T14, N7, E2, E3, E4 (answers), Q2, Q3, Q4. They are described in `docs/concurrency/audit.md` and `docs/concurrency/live-tests.md`.
- **Design:** `docs/concurrency/design.md`, sections 4 and 7.
- **Depends on:** plan 6 (`KeptDrafts`, `DraftBox`, same files). Plan 3 must be deployed for keys and fix checks to have an effect; an older server ignores them.
- **Can run in parallel with:** plan 4 (server and web page).
- **Files other plans also edit:** `InboxStore.swift` and `APIClient.swift` with plans 5, 6 and 8; `GraphModels.swift` and `TransitionRefusal.swift` with plan 6. Run after plan 6 and before plan 8.

The code below was compiled and tested commit by commit in a scratch clone of `fee6e67`, with the plans this one depends on applied. A `diff` block is a git patch: save it and run `git apply --recount <file>`, or make the same edit by hand when `main` has moved. Line numbers are those before the task.

Never test against the production server or database. `docs/concurrency/audit.md` ("Live test setup") shows how to start a separate one.

## File structure

| File | Change | Responsibility here |
|---|---|---|
| `ios/Sources/Claudio/APIClient.swift` | edit | `code` in errors |
| `ios/Sources/Claudio/FixProblemSheet.swift` | edit | the existing fix |
| `ios/Sources/Claudio/InboxStore.swift` | edit | creates, kept answers, deleted questions |
| `ios/Sources/Claudio/QuestionDetailView.swift` | edit | the unsent answer |
| `ios/Sources/Claudio/VoiceTaskSheet.swift` | edit | one send, Cancel, Retry |
| `ios/Sources/ClaudioCore/AnswerDraft.swift` | edit | what was not sent |
| `ios/Sources/ClaudioCore/FixProblemContext.swift` | edit | names the task it fixes |
| `ios/Sources/ClaudioCore/GraphModels.swift` | edit | `CreateOnce`, `client_key`, `fixes_task_id` |
| `ios/Sources/ClaudioCore/TransitionRefusal.swift` | edit | `code` |
| `ios/Tests/ClaudioCoreTests/CreateOnceTests.swift` | new | tests |
| `ios/Tests/ClaudioCoreTests/UnsentAnswerTests.swift` | new | tests |

### Task 1: Create one task per send, in the app on screen, or none after Cancel

T8, E2 and E3. A changed app or text gives a new key, so `key_reused` never comes up in normal use. Cancel stops the finishing of the dictation and the choice of an app; once the create request is on its way, Cancel is disabled, because closing the sheet would not stop it.

**Files:**
- Modify: `ios/Sources/Claudio/InboxStore.swift:574-589`
- Modify: `ios/Sources/Claudio/VoiceTaskSheet.swift:65-70, 106-111, 642-648, 652-658, 676-682, 698-715, 726-731, 739-745`
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift:362-367, 370-375`
- Test: `ios/Tests/ClaudioCoreTests/CreateOnceTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/CreateOnceTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

/// T8: the reply to a create is lost and the user taps Retry.
@Test func aRetryIsTheSameRequest() throws {
    var once = CreateOnce()
    let first = once.stamp(CreateTaskRequest(app: "alpha", prompt: "go"))
    let retry = once.stamp(CreateTaskRequest(app: "alpha", prompt: "go"))
    #expect(first.clientKey?.isEmpty == false)
    #expect(retry == first)
    let body = String(decoding: try JSON.encoder.encode(retry), as: UTF8.self)
    #expect(body.contains(#""client_key":"#))
}

/// E3: another app, or other text, is another task.
@Test func aChangedRequestGetsANewKey() {
    var once = CreateOnce()
    let first = once.stamp(CreateTaskRequest(app: "alpha", prompt: "go"))
    #expect(once.stamp(CreateTaskRequest(app: "beta", prompt: "go")).clientKey != first.clientKey)
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aRetryIsTheSameRequest|aChangedRequestGetsANewKey')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/CreateOnceTests.swift:7:16: error: cannot find 'CreateOnce' in scope
ios/Tests/ClaudioCoreTests/CreateOnceTests.swift:18:16: error: cannot find 'CreateOnce' in scope
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/InboxStore.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxStore.swift b/ios/Sources/Claudio/InboxStore.swift
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -574,16 +574,11 @@ final class InboxStore {
         setGraph(graph, for: app, generation: gGen)
     }
 
-    func createTask(app: String, title: String?, prompt: String) async throws -> ClaudioTask {
-        let t = try await client.createTask(CreateTaskRequest(app: app, title: title, prompt: prompt))
-        await refreshApp(app)
-        return t
-    }
-
     /// Creates a task from a New Task, Follow-up or Fix problem sheet and remembers its app as
     /// the next New Task's default. The sheets share this so they create tasks the same way.
     func createTaskFromSheet(_ request: CreateTaskRequest) async throws -> ClaudioTask {
-        let task = try await createTask(app: request.app, title: request.title, prompt: request.prompt)
+        let task = try await client.createTask(request)
+        await refreshApp(request.app)
         rememberNewTaskApp(request.app)
         return task
     }
```

Change `ios/Sources/Claudio/VoiceTaskSheet.swift`:

```diff
diff --git a/ios/Sources/Claudio/VoiceTaskSheet.swift b/ios/Sources/Claudio/VoiceTaskSheet.swift
--- a/ios/Sources/Claudio/VoiceTaskSheet.swift
+++ b/ios/Sources/Claudio/VoiceTaskSheet.swift
@@ -65,6 +65,9 @@ struct VoiceTaskSheet: View {
     @State private var appPickerOpen = false
     @State private var appQuery = ""
     @State private var lastApp: String?
+    @State private var createOnce = CreateOnce()
+    /// The send under way, so Cancel can stop it before the task is created.
+    @State private var sending: Task<Void, Never>?
     /// The app the task goes to; nil lets Send ask the picker.
     @State private var selectedApp: String?
     @State private var autoPick = VoiceAppAutoPick.State()
@@ -106,6 +109,8 @@ struct VoiceTaskSheet: View {
                 ToolbarItem(placement: .cancellationAction) {
                     Button("Cancel", action: cancel)
                         .keyboardShortcut(.cancelAction)
+                        // The create request is on its way: closing now would not stop it.
+                        .disabled(isCreating)
                 }
                 ToolbarItemGroup(placement: .keyboard) {
                     Spacer()
@@ -642,7 +647,13 @@ struct VoiceTaskSheet: View {
         Task { await startRecording() }
     }
 
+    private var isCreating: Bool {
+        if case .creating = phase { true } else { false }
+    }
+
     private func cancel() {
+        guard !isCreating else { return }
+        sending?.cancel()
         dictation.cancel()
         dismiss()
         onCancel?()
@@ -652,7 +663,7 @@ struct VoiceTaskSheet: View {
         guard phase == .recording else { return }
         focusedSegment = nil
         phase = .transcribing
-        Task {
+        sending = Task {
             do {
                 try await finishDictation()
             } catch {
@@ -676,7 +687,7 @@ struct VoiceTaskSheet: View {
             return
         }
         phase = .transcribing
-        Task {
+        sending = Task {
             do {
                 try await finishDictation()
             } catch {
@@ -698,18 +709,20 @@ struct VoiceTaskSheet: View {
         guard phase != .picking else { return }
         if phase == .paused, !VoiceListening.canSend(.paused, text: text) { return }
         phase = .picking
-        Task { await submit(text) }
+        sending = Task { await submit(text) }
     }
 
-    /// Creates the task again in the app that failed. The phase moves on at once, so a second
+    /// Creates the task again, in the app the menu shows now (the one that failed when it shows
+    /// none). The phase moves on at once, so a second
     /// tap or Cmd+Return can't queue it twice.
     private func retry() {
-        guard case .failed = phase, let app = lastApp else { return }
+        guard case .failed = phase, let app = selectedApp ?? lastApp else { return }
         phase = .creating(app: app)
-        Task { await create(app: app) }
+        sending = Task { await create(app: app) }
     }
 
     private func submit(_ raw: String) async {
+        guard !Task.isCancelled else { return }
         let prompt: String
         switch VoicePrompt.validate(raw) {
         case .success(let p): prompt = p
@@ -726,6 +739,7 @@ struct VoiceTaskSheet: View {
         }
         phase = .picking
         let pick = await store.pickApp(text: prompt)
+        guard !Task.isCancelled else { return }
         if let app = pick.app {
             await create(app: app)
         } else {
@@ -739,7 +753,7 @@ struct VoiceTaskSheet: View {
         phase = .creating(app: app)
         do {
             let prompt = origin?.compose(userText: text) ?? text
-            let task = try await store.createTaskFromSheet(CreateTaskRequest(app: app, prompt: prompt))
+            let task = try await store.createTaskFromSheet(createOnce.stamp(CreateTaskRequest(app: app, prompt: prompt)))
             if case .followUp(let original) = origin {
                 await store.linkFollowUp(task, to: original)
             }
```

Change `ios/Sources/ClaudioCore/GraphModels.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/GraphModels.swift b/ios/Sources/ClaudioCore/GraphModels.swift
--- a/ios/Sources/ClaudioCore/GraphModels.swift
+++ b/ios/Sources/ClaudioCore/GraphModels.swift
@@ -362,6 +362,8 @@ public struct CreateTaskRequest: Codable, Hashable, Sendable {
     public var app: String
     public var title: String?
     public var prompt: String
+    /// Names this request, so sending it again after a lost reply is the same task (CreateOnce).
+    public var clientKey: String?
 
     public init(app: String, title: String? = nil, prompt: String) {
         self.app = app
@@ -370,6 +372,25 @@ public struct CreateTaskRequest: Codable, Hashable, Sendable {
     }
 }
 
+/// Gives a sheet's create requests their client key: the same one for as long as the request
+/// stays the same, a new one when its app or text changed.
+public struct CreateOnce: Sendable {
+    private var last: CreateTaskRequest?
+    private var key = ""
+
+    public init() {}
+
+    public mutating func stamp(_ request: CreateTaskRequest) -> CreateTaskRequest {
+        if request != last {
+            last = request
+            key = UUID().uuidString
+        }
+        var stamped = request
+        stamped.clientKey = key
+        return stamped
+    }
+}
+
 public struct UpdateTaskRequest: Codable, Hashable, Sendable {
     public var title: String?
     public var prompt: String?
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aRetryIsTheSameRequest|aChangedRequestGetsANewKey')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
scripts/check-dictation
```

By hand: delay `POST /api/pick-app` with a proxy, send, tap Cancel and list the tasks: none may appear.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/InboxStore.swift ios/Sources/Claudio/VoiceTaskSheet.swift ios/Sources/ClaudioCore/GraphModels.swift ios/Tests/ClaudioCoreTests/CreateOnceTests.swift
git commit -m "Create one task per send, in the app on screen, or none after Cancel"
```

### Task 2: Show the fix task a problem already has

T14 and N7. The server decides whether a fix is still needed; the sheet shows its message, keeps the instructions, and links to the open fix task.

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift:13-18, 369-375`
- Modify: `ios/Sources/Claudio/FixProblemSheet.swift:14-25, 98-106`
- Modify: `ios/Sources/ClaudioCore/FixProblemContext.swift:135-140`
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift:364-374`
- Modify: `ios/Sources/ClaudioCore/TransitionRefusal.swift:21-26, 28-39`
- Test: `ios/Tests/ClaudioCoreTests/CreateOnceTests.swift`

- [ ] **Step 1: Write the failing tests**

Change `ios/Tests/ClaudioCoreTests/CreateOnceTests.swift`:

```diff
diff --git a/ios/Tests/ClaudioCoreTests/CreateOnceTests.swift b/ios/Tests/ClaudioCoreTests/CreateOnceTests.swift
--- a/ios/Tests/ClaudioCoreTests/CreateOnceTests.swift
+++ b/ios/Tests/ClaudioCoreTests/CreateOnceTests.swift
@@ -19,3 +19,15 @@ import ClaudioCore
     let first = once.stamp(CreateTaskRequest(app: "alpha", prompt: "go"))
     #expect(once.stamp(CreateTaskRequest(app: "beta", prompt: "go")).clientKey != first.clientKey)
 }
+
+/// T14: the server refuses a second fix task and sends the open one.
+@Test func aFixTaskNamesWhatItFixes() throws {
+    let stuck = ClaudioTask(id: 9, app: "alpha", prompt: "p", status: "needs_review")
+    #expect(FixProblemSheetModel.request(instructions: "", for: stuck)?.fixesTaskId == 9)
+    let refusal = TransitionRefusal.decode(Data("""
+    {"error":"task #12 already fixes this problem","code":"fix_exists","task":{"id":12,"app":"alpha",
+     "prompt":"p","status":"queued","created_at":"2026-12-24T12:00:00Z"}}
+    """.utf8))
+    #expect(refusal?.code == TransitionRefusal.fixExists)
+    #expect(refusal?.task?.id == 12)
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aFixTaskNamesWhatItFixes')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/CreateOnceTests.swift:26:73: error: value of type 'CreateTaskRequest' has no member 'fixesTaskId'
ios/Tests/ClaudioCoreTests/CreateOnceTests.swift:31:22: error: value of type 'TransitionRefusal' has no member 'code'
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/APIClient.swift`:

```diff
diff --git a/ios/Sources/Claudio/APIClient.swift b/ios/Sources/Claudio/APIClient.swift
--- a/ios/Sources/Claudio/APIClient.swift
+++ b/ios/Sources/Claudio/APIClient.swift
@@ -13,6 +13,8 @@ struct APIError: LocalizedError {
     var statusCode: Int? = nil
     /// The task as the server holds it, on a refused transition (409).
     var task: ClaudioTask? = nil
+    /// Why it was refused (TransitionRefusal.code).
+    var code = ""
     var errorDescription: String? { message }
 }
 
@@ -369,7 +371,7 @@ struct APIClient: Sendable {
         guard let http = response as? HTTPURLResponse else { throw APIError(message: "no HTTP response") }
         guard (200..<300).contains(http.statusCode) else {
             if http.statusCode == 409, let refusal = TransitionRefusal.decode(data) {
-                throw APIError(message: refusal.error, statusCode: 409, task: refusal.task)
+                throw APIError(message: refusal.error, statusCode: 409, task: refusal.task, code: refusal.code)
             }
             let body = String(data: data, encoding: .utf8) ?? ""
             throw APIError(message: "server \(http.statusCode): \(body)", statusCode: http.statusCode)
```

Change `ios/Sources/Claudio/FixProblemSheet.swift`:

```diff
diff --git a/ios/Sources/Claudio/FixProblemSheet.swift b/ios/Sources/Claudio/FixProblemSheet.swift
--- a/ios/Sources/Claudio/FixProblemSheet.swift
+++ b/ios/Sources/Claudio/FixProblemSheet.swift
@@ -14,12 +14,23 @@ struct FixProblemSheet: View {
     @State private var instructions = ""
     @State private var creating = false
     @State private var errorMessage: String?
+    @State private var createOnce = CreateOnce()
+    /// The fix task this problem already has.
+    @State private var openFix: ClaudioTask?
     @FocusState private var instructionsFocused: Bool
 
     var body: some View {
         NavigationStack {
             Form {
                 ErrorSection(message: errorMessage)
+                if let openFix {
+                    Section {
+                        Button("Show task #\(openFix.id)") {
+                            onCreated(openFix)
+                            dismiss()
+                        }
+                    }
+                }
                 Section("Task") {
                     LabeledContent("Title", value: FixProblemSheetModel.displayTitle(for: task))
                     LabeledContent("Status") {
@@ -98,9 +109,14 @@ struct FixProblemSheet: View {
         errorMessage = nil
         Task {
             do {
-                let created = try await store.createTaskFromSheet(request)
+                let created = try await store.createTaskFromSheet(createOnce.stamp(request))
                 onCreated(created)
                 dismiss()
+            } catch let error as APIError where error.statusCode == 409 {
+                // Someone else dealt with it: the message says how, and the text stays.
+                errorMessage = error.message
+                openFix = error.code == TransitionRefusal.fixExists ? error.task : nil
+                creating = false
             } catch {
                 errorMessage = "Could not create the fix task in \(request.app): \(error.localizedDescription)"
                 creating = false
```

Change `ios/Sources/ClaudioCore/FixProblemContext.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/FixProblemContext.swift b/ios/Sources/ClaudioCore/FixProblemContext.swift
--- a/ios/Sources/ClaudioCore/FixProblemContext.swift
+++ b/ios/Sources/ClaudioCore/FixProblemContext.swift
@@ -135,6 +135,6 @@ public enum FixProblemSheetModel {
     public static func request(instructions: String, for task: ClaudioTask) -> CreateTaskRequest? {
         guard let app = app(for: task) else { return nil }
         let prompt = FixProblemContext.compose(userText: trimmedInstructions(instructions), from: task)
-        return CreateTaskRequest(app: app, title: nil, prompt: prompt)
+        return CreateTaskRequest(app: app, title: nil, prompt: prompt, fixesTaskId: task.id)
     }
 }
```

Change `ios/Sources/ClaudioCore/GraphModels.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/GraphModels.swift b/ios/Sources/ClaudioCore/GraphModels.swift
--- a/ios/Sources/ClaudioCore/GraphModels.swift
+++ b/ios/Sources/ClaudioCore/GraphModels.swift
@@ -364,11 +364,14 @@ public struct CreateTaskRequest: Codable, Hashable, Sendable {
     public var prompt: String
     /// Names this request, so sending it again after a lost reply is the same task (CreateOnce).
     public var clientKey: String?
+    /// The task this one fixes: 409 when it has an open fix task or nothing left to fix.
+    public var fixesTaskId: Int64?
 
-    public init(app: String, title: String? = nil, prompt: String) {
+    public init(app: String, title: String? = nil, prompt: String, fixesTaskId: Int64? = nil) {
         self.app = app
         self.title = title
         self.prompt = prompt
+        self.fixesTaskId = fixesTaskId
     }
 }
 
```

Change `ios/Sources/ClaudioCore/TransitionRefusal.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/TransitionRefusal.swift b/ios/Sources/ClaudioCore/TransitionRefusal.swift
--- a/ios/Sources/ClaudioCore/TransitionRefusal.swift
+++ b/ios/Sources/ClaudioCore/TransitionRefusal.swift
@@ -21,6 +21,11 @@ public struct TransitionRefusal: Decodable, Hashable, Sendable {
     public var error: String
     public var permitted: [String]
     public var task: ClaudioTask?
+    /// Why, for the refusals a screen treats differently ("fix_exists"); empty otherwise.
+    public var code: String
+
+    /// `code` when the problem already has an open fix task; `task` is that fix task.
+    public static let fixExists = "fix_exists"
 
     /// Nil when `data` is not a refusal body (no `error`).
     public static func decode(_ data: Data) -> TransitionRefusal? {
@@ -28,12 +33,13 @@ public struct TransitionRefusal: Decodable, Hashable, Sendable {
         return refusal.error.isEmpty ? nil : refusal
     }
 
-    private enum CodingKeys: String, CodingKey { case error, permitted, task }
+    private enum CodingKeys: String, CodingKey { case error, permitted, task, code }
 
     public init(from decoder: Decoder) throws {
         let c = try decoder.container(keyedBy: CodingKeys.self)
         error = try c.decode(String.self, forKey: .error)
         permitted = try c.decodeIfPresent([String].self, forKey: .permitted) ?? []
         task = try c.decodeIfPresent(ClaudioTask.self, forKey: .task)
+        code = try c.decodeIfPresent(String.self, forKey: .code) ?? ""
     }
 }
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aFixTaskNamesWhatItFixes')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
scripts/check-dictation
```

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/FixProblemSheet.swift ios/Sources/ClaudioCore/FixProblemContext.swift ios/Sources/ClaudioCore/GraphModels.swift ios/Sources/ClaudioCore/TransitionRefusal.swift ios/Tests/ClaudioCoreTests/CreateOnceTests.swift
git commit -m "Show the fix task a problem already has"
```

### Task 3: Say when an answer was not sent, and keep it

Q2, Q3, Q4 and E4 for answers. The draft is kept on the device until it is sent or discarded. When the question already has another answer, or was deleted, the unsent text is shown with Copy. Deleting a question that is already gone counts as done.

**Files:**
- Modify: `ios/Sources/Claudio/InboxStore.swift:52-57, 146-151, 480-486, 502-508`
- Modify: `ios/Sources/Claudio/QuestionDetailView.swift:11-17, 37-43, 109-115, 118-124, 134-145, 166-172, 175-187`
- Modify: `ios/Sources/ClaudioCore/AnswerDraft.swift:2-8, 42-47`
- Test: `ios/Tests/ClaudioCoreTests/UnsentAnswerTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/UnsentAnswerTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

private func question(answer: Answer? = nil) -> Question {
    Question(id: 1, sessionId: "s", machine: "pc", cwd: "/c", app: "a", question: "Which?", header: "H",
             options: [Option(label: "Red", description: nil), Option(label: "Blue", description: nil)],
             multiSelect: false, summary: "", attention: "silent", status: answer == nil ? "open" : "answered",
             stale: false, answer: answer, createdAt: .now, answeredAt: nil)
}

private func draft(_ selected: Set<String> = [], note: String = "", text: String = "") -> AnswerDraft {
    var d = AnswerDraft()
    d.selected = selected
    d.note = note
    d.text = text
    return d
}

/// Q2: another device answered while this one was typing.
@Test func anAnswerFromElsewhereLeavesMyTextToCopy() {
    let theirs = Answer(selected: ["Red"], note: nil, text: nil, source: "app")
    #expect(draft(["Blue"], note: "darker").unsent(for: question(answer: theirs)) == "Blue\n\ndarker")
    #expect(draft().unsent(for: question(answer: theirs)) == nil)
}

/// Q3: the server saved my answer and the reply was lost.
@Test func myOwnStoredAnswerCountsAsSent() {
    let stored = Answer(selected: ["Blue"], note: "darker", text: "", source: "app")
    #expect(draft(["Blue"], note: " darker ").unsent(for: question(answer: stored)) == nil)
}

/// E4: the draft is kept on the device.
@Test func anAnswerDraftSurvivesARestart() {
    var kept = KeptDrafts<AnswerDraft>()
    kept.keep(draft(["Blue"], text: "why"), for: 1)
    #expect(KeptDrafts<AnswerDraft>.decode(kept.encoded())[1] == draft(["Blue"], text: "why"))
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'anAnswerFromElsewhereLeavesMyTextToCopy|myOwnStoredAnswerCountsAsSent|anAnswerDraftSurvivesARestart')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/UnsentAnswerTests.swift:23:45: error: value of type 'AnswerDraft' has no member 'unsent'
ios/Tests/ClaudioCoreTests/UnsentAnswerTests.swift:24:21: error: value of type 'AnswerDraft' has no member 'unsent'
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/InboxStore.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxStore.swift b/ios/Sources/Claudio/InboxStore.swift
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -52,6 +52,8 @@ final class InboxStore {
     var serverURL: URL
     /// The latest published iOS version, as the server announced it (app.version events).
     private(set) var publishedIOSVersion: String?
+    /// Questions deleted while the app runs, so a screen still showing one can say so.
+    private(set) var deletedQuestions: Set<Int64> = []
     /// Tasks fetched one by one because no list has them (cancelled ones), kept current by events.
     private(set) var loadedTasks: [Int64: ClaudioTask] = [:]
     /// Bumped by View › Reconnect to Server (Mac); whoever runs `run()` restarts it on a change,
@@ -146,6 +148,9 @@ final class InboxStore {
     /// Task edits typed and not saved, kept until they are saved or discarded.
     var keptEdits: DraftBox<TaskEdit> { DraftBox("unsavedTaskEdits", server: serverURL) }
 
+    /// Answers chosen or typed and not sent.
+    var keptAnswers: DraftBox<AnswerDraft> { DraftBox("unsentAnswers", server: serverURL) }
+
     /// Loads one task that no list has. False when it does not exist any more.
     func loadTask(_ id: Int64) async throws -> Bool {
         do {
@@ -480,7 +485,11 @@ final class InboxStore {
     }
 
     func deleteQuestion(_ q: Question) async throws {
-        try await client.deleteQuestion(q.id)
+        do {
+            try await client.deleteQuestion(q.id)
+        } catch let error as APIError where error.statusCode == 404 {
+            // Already deleted on another device.
+        }
         receive(.questionDeleted(q.id))
         scheduleAppSync()
         try? await refresh()
@@ -502,7 +511,9 @@ final class InboxStore {
     private func apply(_ change: CardChange) {
         switch change {
         case .question(let q): show(q)
-        case .questionDeleted(let id): remove(questionID: id)
+        case .questionDeleted(let id):
+            deletedQuestions.insert(id)
+            remove(questionID: id)
         case .review(let r, let deleted): reviews = ReviewGrouping.apply(r, deleted: deleted, to: reviews)
         }
     }
```

Change `ios/Sources/Claudio/QuestionDetailView.swift`:

```diff
diff --git a/ios/Sources/Claudio/QuestionDetailView.swift b/ios/Sources/Claudio/QuestionDetailView.swift
--- a/ios/Sources/Claudio/QuestionDetailView.swift
+++ b/ios/Sources/Claudio/QuestionDetailView.swift
@@ -11,7 +11,6 @@ struct QuestionDetailView: View {
     @State private var dictatingNote = false
     @State private var dictatingText = false
     @State private var alert: String?
-    @State private var dismissOnAlert = false
     @State private var confirmingDelete = false
     @State private var deleting = false
     /// True while the note or the free text has the keyboard, so typed digits stay text.
@@ -37,7 +36,26 @@ struct QuestionDetailView: View {
             if !current.summary.isEmpty {
                 Section("Context") { SelectableMarkdownView(source: current.summary) }
             }
-            if let a = current.answer {
+            if let unsent, isDeleted || current.answer != nil {
+                Section("Your answer was not sent") {
+                    Label(isDeleted ? "This question was deleted." : "It was answered on another device first.",
+                          systemImage: "exclamationmark.triangle")
+                        .font(.callout)
+                        .foregroundStyle(.orange)
+                    Text(unsent).textSelection(.enabled)
+                    HStack {
+                        Button("Copy") { Pasteboard.copy(unsent) }
+                        Spacer()
+                        Button("Discard", role: .destructive) { draft = AnswerDraft() }
+                    }
+                    .buttonStyle(.borderless)
+                }
+            }
+            if isDeleted {
+                if unsent == nil {
+                    Label("This question was deleted.", systemImage: "trash").foregroundStyle(.secondary)
+                }
+            } else if let a = current.answer {
                 Section("Answer") { Text(AnswerSummary.text(a)) }
                 if QuestionDeletion.canDelete(current) {
                     Section {
@@ -109,7 +127,11 @@ struct QuestionDetailView: View {
                 }
             }
         }
-        .unsentInput(sending || (current.answer == nil && draft != AnswerDraft()))
+        .unsentInput(sending || unsent != nil)
+        .onAppear { draft = store.keptAnswers[question.id] ?? draft }
+        .onChange(of: question.id) { draft = store.keptAnswers[question.id] ?? AnswerDraft() }
+        .onChange(of: draft) { keepDraft() }
+        .onChange(of: current.answer) { keepDraft() }
         .navigationTitle(current.header)
         .statusToolbar()
         #if os(macOS)
@@ -118,7 +140,7 @@ struct QuestionDetailView: View {
         .focusEffectDisabled()
         // 1–9 pick the matching option, as a click would (not while typing an answer).
         .onKeyPress(characters: .decimalDigits) { press in
-            guard typing == nil, current.answer == nil, press.modifiers.isDisjoint(with: [.command, .control, .option]),
+            guard typing == nil, !isDeleted, current.answer == nil, press.modifiers.isDisjoint(with: [.command, .control, .option]),
                   let index = OptionShortcut.index(for: press.characters, optionCount: current.options.count)
             else { return .ignored }
             tap(current.options[index])
@@ -134,12 +156,18 @@ struct QuestionDetailView: View {
             Text("The question and its answer are removed from Claudio.")
         }
         .alert(alert ?? "", isPresented: Binding(get: { alert != nil }, set: { if !$0 { alert = nil } })) {
-            Button("OK") {
-                if dismissOnAlert { dismiss() }
-            }
+            Button("OK") {}
         }
     }
 
+    private var isDeleted: Bool { store.deletedQuestions.contains(question.id) }
+    private var unsent: String? { draft.unsent(for: current) }
+
+    /// Keeps the draft on the device until it is sent or discarded.
+    private func keepDraft() {
+        store.keptAnswers[question.id] = unsent == nil ? nil : draft
+    }
+
     private var dictating: Bool { dictatingNote || dictatingText }
 
     /// A click, a tap or a digit key on an option; a single-choice question sends at once.
@@ -166,7 +194,6 @@ struct QuestionDetailView: View {
             try await store.deleteQuestion(current)
             dismiss()
         } catch {
-            dismissOnAlert = false
             alert = "Could not delete: \(error.localizedDescription)"
         }
     }
@@ -175,13 +202,15 @@ struct QuestionDetailView: View {
         defer { sending = false }
         do {
             switch try await store.send(draft, for: current) {
-            case .saved: dismiss()
+            case .saved:
+                store.keptAnswers[question.id] = nil
+                dismiss()
             case .alreadyAnswered(let q):
-                dismissOnAlert = true
-                alert = "Already answered (\(q.answer.map(AnswerSummary.text) ?? "")). Your answer was not sent."
+                // Mine, saved by a send whose reply was lost: done. Someone else's: the screen
+                // shows it above the text that was not sent.
+                if draft.unsent(for: q) == nil { dismiss() }
             }
         } catch {
-            dismissOnAlert = false
             alert = error.localizedDescription
         }
     }
```

Change `ios/Sources/ClaudioCore/AnswerDraft.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/AnswerDraft.swift b/ios/Sources/ClaudioCore/AnswerDraft.swift
--- a/ios/Sources/ClaudioCore/AnswerDraft.swift
+++ b/ios/Sources/ClaudioCore/AnswerDraft.swift
@@ -2,7 +2,7 @@ import Foundation
 
 /// What the user is composing on a card, and the rules for sending it.
 /// Matches the server's validation in internal/store/store.go.
-public struct AnswerDraft: Equatable {
+public struct AnswerDraft: Codable, Equatable, Sendable {
     public var selected: Set<String> = []
     public var note = ""
     public var text = ""
@@ -42,6 +42,17 @@ public struct AnswerDraft: Equatable {
         !selected.isEmpty || !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
     }
 
+    /// What was chosen or typed here and is not in the answer the question has: nil when there is
+    /// nothing, or when that answer is this one (the reply to our own send was lost).
+    public func unsent(for question: Question) -> String? {
+        let mine = answer(for: question)
+        let parts = [mine.selected?.joined(separator: ", "), mine.text, mine.note].compactMap(\.self)
+        guard !parts.isEmpty else { return nil }
+        if let stored = question.answer, (stored.selected ?? []) == (mine.selected ?? []),
+           (stored.text ?? "") == (mine.text ?? ""), (stored.note ?? "") == (mine.note ?? "") { return nil }
+        return parts.joined(separator: "\n\n")
+    }
+
     /// The answer to POST, with options in the card's order.
     public func answer(for question: Question) -> Answer {
         let ordered = question.options.map(\.label).filter(selected.contains)
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'anAnswerFromElsewhereLeavesMyTextToCopy|myOwnStoredAnswerCountsAsSent|anAnswerDraftSurvivesARestart')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
scripts/check-dictation
```

By hand: type an answer on B, answer on A: B must show A's answer and B's own text to copy.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/InboxStore.swift ios/Sources/Claudio/QuestionDetailView.swift ios/Sources/ClaudioCore/AnswerDraft.swift ios/Tests/ClaudioCoreTests/UnsentAnswerTests.swift
git commit -m "Say when an answer was not sent, and keep it"
```

## Done when

- Retry after a lost reply makes no second task and uses the app the menu shows.
- Cancel before the create request means no task.
- A second "Fix this problem" shows the fix task that exists.
- An answer typed while another device answered can be copied.
- `.claudio/check` passes.
- `cd ios && ./build.sh` builds the iPhone app on the PC (the macOS check skips `#if os(iOS)` code).
