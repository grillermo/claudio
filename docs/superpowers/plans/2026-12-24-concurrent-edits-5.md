# Live Sync in the App Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** What the other app changes shows up in seconds, also after a dead connection, a failed request, a second window or time in the background.

**Architecture:** The app opens the socket first and fetches once a ping was answered, so nothing falls between the two. It pings every 20 s, retries failed fetches with growing delays, and applies events that arrive during a fetch again on top of it. Screens register what they show in a counter instead of a single `activeApp`. The rules are pure code in `ClaudioCore`; `InboxStore` only wires them.

**Tech Stack:** Swift 6, SwiftUI for iOS and macOS, `ClaudioCore` (pure logic, tested on Linux with Swift Testing)

---

## Before you start

- **Scenarios fixed:** S1, S2, S3, S4, S5, S7, S8, S10, S11, S12, S13, N1, N2, E7. They are described in `docs/concurrency/audit.md` and `docs/concurrency/live-tests.md`.
- **Design:** `docs/concurrency/design.md`, section 5.
- **Depends on:** nothing; it works with today's server.
- **Can run in parallel with:** plans 1, 2, 3 and 4 (server only).
- **Files other plans also edit:** `InboxStore.swift` and `APIClient.swift` with plans 6, 7 and 8; `InboxView.swift`, `GraphView.swift` and `TaskDetailsView.swift` with plan 6; `Models.swift` with plan 8. Run 5, 6, 7, 8 in that order, one at a time.

The code below was compiled and tested commit by commit in a scratch clone of `fee6e67`, with the plans this one depends on applied. A `diff` block is a git patch: save it and run `git apply --recount <file>`, or make the same edit by hand when `main` has moved. Line numbers are those before the task.

Never test against the production server or database. `docs/concurrency/audit.md` ("Live test setup") shows how to start a separate one.

## File structure

| File | Change | Responsibility here |
|---|---|---|
| `ios/Sources/Claudio/APIClient.swift` | edit | socket with pings, `.connected` |
| `ios/Sources/Claudio/GraphView.swift` | edit | watches its graph |
| `ios/Sources/Claudio/InboxStore.swift` | edit | connect, fetch, retry, watch |
| `ios/Sources/Claudio/InboxView.swift` | edit | pending push |
| `ios/Sources/Claudio/LiveWatch.swift` | new | `watchesGraph`, `watchesQueue` |
| `ios/Sources/Claudio/Mac/MacNotifier.swift` | edit | posts missed notices |
| `ios/Sources/Claudio/Mac/MacRootView.swift` | edit | refetches on becoming active |
| `ios/Sources/Claudio/OrchestratorQueueView.swift` | edit | watches the queue |
| `ios/Sources/Claudio/SettingsView.swift` | edit | follows other devices |
| `ios/Sources/Claudio/TaskDetailsView.swift` | edit | watches the task's graph |
| `ios/Sources/ClaudioCore/AgentSettings.swift` | edit | the limit follows the server |
| `ios/Sources/ClaudioCore/LiveSync.swift` | new | retry delays, ping, changes during a fetch, watch counter |
| `ios/Sources/ClaudioCore/LocalNotice.swift` | edit | notices missed while disconnected |
| `ios/Sources/ClaudioCore/ModelSettings.swift` | edit | untouched fields follow the server |
| `ios/Sources/ClaudioCore/Models.swift` | edit | settings in `ServerEvent` |
| `ios/Tests/ClaudioCoreTests/LiveSyncTests.swift` | new | tests |
| `ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift` | edit | tests |
| `ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift` | new | tests |

### Task 1: Notice a dead connection and never miss a change while reconnecting

S1, S2, S4 and S5. `events()` yields `.connected` after the first pong: the server subscribes the socket before it reads from it, so a pong proves that events are flowing. The fetch runs beside the event loop, and `ChangesDuringFetch` keeps the question and review events that arrive meanwhile. `Ping.once` lives in Core because `URLSession` may call its handler late, twice or never.

A write that succeeded stays successful when the refetch after it fails; the refetch is retried in the background.

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift:293-300, 315-321, 323-328`
- Modify: `ios/Sources/Claudio/InboxStore.swift:61-66, 317-345, 350-363, 402-408, 411-426, 430-436, 438-446, 487-493, 538-544, 548-559, 568-579, 591-602, 689-734, 782-788`
- Create: `ios/Sources/ClaudioCore/LiveSync.swift`
- Test: `ios/Tests/ClaudioCoreTests/LiveSyncTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/LiveSyncTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Test func retriesSlowDownToFifteenSeconds() {
    #expect((0...7).map { RetryDelay.after(failures: $0) } == [1, 1, 2, 4, 8, 15, 15, 15].map { .seconds($0) })
}

@Test func aPongEndsThePing() async throws {
    try await Ping.once(deadline: .seconds(5)) { answer in
        answer(nil)
        answer(nil) // URLSession may call back twice
    }
}

/// S4: the socket is gone, but nothing says so.
@Test func aSilentSocketFailsAtTheDeadline() async {
    await #expect(throws: Ping.NoPong.self) {
        try await Ping.once(deadline: .milliseconds(20)) { _ in }
    }
}

@Test func aFailedPingThrowsItsError() async {
    await #expect(throws: URLError.self) {
        try await Ping.once(deadline: .seconds(5)) { $0(URLError(.networkConnectionLost)) }
    }
}

/// S5: the question is answered while the list that still shows it as open is on its way.
@Test func changesDuringAFetchAreReturnedWhenItEnds() {
    var log = ChangesDuringFetch<String>()
    log.record("before any fetch")
    let first = log.begin()
    log.record("a")
    let second = log.begin()
    log.record("b")
    #expect(log.end(first) == ["a", "b"])
    #expect(log.end(second) == ["b"])
    let third = log.begin()
    #expect(log.end(third) == [])
    #expect(log.end(third) == [])
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'retriesSlowDownToFifteenSeconds|aPongEndsThePing|aSilentSocketFailsAtTheDeadline|aFailedPingThrowsItsError|changesDuringAFetchAreReturnedWhenItEnds')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/LiveSyncTests.swift:6:27: error: cannot find 'RetryDelay' in scope
ios/Tests/ClaudioCoreTests/LiveSyncTests.swift:6:60: error: binary operator '==' cannot be applied to two '[T]' operands
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/APIClient.swift`:

```diff
diff --git a/ios/Sources/Claudio/APIClient.swift b/ios/Sources/Claudio/APIClient.swift
--- a/ios/Sources/Claudio/APIClient.swift
+++ b/ios/Sources/Claudio/APIClient.swift
@@ -293,8 +293,16 @@ struct APIClient: Sendable {
         return try JSON.decoder.decode(Resp.self, from: data)
     }
 
-    /// Streams server events until the socket closes or fails.
-    func events() -> AsyncThrowingStream<ServerEvent, Error> {
+    /// One step of the live connection.
+    enum LiveUpdate: Sendable {
+        /// The server answered a ping, so it is sending this socket every event from now on.
+        /// Fetch the lists after this: a change made earlier is in them, a later one arrives here.
+        case connected
+        case event(ServerEvent)
+    }
+
+    /// Streams server events until the socket closes, fails or stops answering pings.
+    func events() -> AsyncThrowingStream<LiveUpdate, Error> {
         guard var comps = URLComponents(url: baseURL.appending(path: "ws"), resolvingAgainstBaseURL: false) else {
             return AsyncThrowingStream { $0.finish(throwing: APIError(message: "invalid server URL")) }
         }
@@ -315,7 +323,19 @@ struct APIClient: Sendable {
                         case .data(let d): data = d
                         @unknown default: continue
                         }
-                        continuation.yield(try JSON.decoder.decode(ServerEvent.self, from: data))
+                        continuation.yield(.event(try JSON.decoder.decode(ServerEvent.self, from: data)))
+                    }
+                } catch {
+                    continuation.finish(throwing: error)
+                }
+            }
+            let pinger = Task {
+                do {
+                    try await Ping.once { task.sendPing(pongReceiveHandler: $0) }
+                    continuation.yield(.connected)
+                    while true {
+                        try await Task.sleep(for: Ping.interval)
+                        try await Ping.once { task.sendPing(pongReceiveHandler: $0) }
                     }
                 } catch {
                     continuation.finish(throwing: error)
@@ -323,6 +343,7 @@ struct APIClient: Sendable {
             }
             continuation.onTermination = { _ in
                 reader.cancel()
+                pinger.cancel()
                 task.cancel(with: .goingAway, reason: nil)
             }
         }
```

Change `ios/Sources/Claudio/InboxStore.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxStore.swift b/ios/Sources/Claudio/InboxStore.swift
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -61,6 +61,9 @@ final class InboxStore {
 
     @ObservationIgnored private var appSyncTask: Task<Void, Never>?
     @ObservationIgnored private var appsGen: UInt64 = 0
+    /// Bumped by every refresh, so the questions and reviews of an older one are dropped.
+    @ObservationIgnored private var listsGen: UInt64 = 0
+    @ObservationIgnored private var changesDuringFetch = ChangesDuringFetch<CardChange>()
     @ObservationIgnored private var tasksGen: UInt64 = 0
     /// Bumped by a first-page reload, so a page that was in flight is dropped.
     @ObservationIgnored private var completedGen: UInt64 = 0
@@ -317,29 +320,63 @@ final class InboxStore {
         }
     }
 
-    /// Runs until the task is cancelled: fetch everything, follow events, reconnect after 2 s.
+    /// Runs until the task is cancelled: open the socket, fetch everything once the server is
+    /// sending events, follow them, and reconnect when the socket fails.
     func run() async {
+        var catchUp: Task<Void, Never>?
         defer {
+            catchUp?.cancel()
             appSyncTask?.cancel()
             queueSyncTask?.cancel()
         }
+        var failures = 0
         while !Task.isCancelled {
             do {
-                try await refresh()
-                connected = true
-                for try await event in client.events() {
-                    apply(event)
+                for try await update in client.events() {
+                    switch update {
+                    case .connected:
+                        failures = 0
+                        // Beside the loop, so events that arrive during the fetch are applied.
+                        catchUp = Task { [weak self] in await self?.catchUpWithServer() }
+                    case .event(let event):
+                        apply(event)
+                    }
                 }
             } catch {
                 lastError = error.localizedDescription
             }
+            catchUp?.cancel()
             connected = false
-            try? await Task.sleep(for: .seconds(2))
+            failures += 1
+            try? await Task.sleep(for: RetryDelay.after(failures: failures))
+        }
+    }
+
+    /// Fetches everything after a (re)connection, until it works. Only then is the app "Connected".
+    private func catchUpWithServer() async {
+        var failures = 0
+        while !Task.isCancelled {
+            do {
+                try await refresh()
+                guard !Task.isCancelled else { return }
+                connected = true
+                return
+            } catch {
+                guard !Task.isCancelled else { return }
+                lastError = error.localizedDescription
+                failures += 1
+                try? await Task.sleep(for: RetryDelay.after(failures: failures))
+            }
         }
     }
 
     func refresh() async throws {
         appSyncTask?.cancel()
+        listsGen &+= 1
+        let cardsGen = listsGen
+        let fetch = changesDuringFetch.begin()
+        var ended = false
+        defer { if !ended { _ = changesDuringFetch.end(fetch) } }
         let listGen = nextAppsGen()
         async let o = client.questions(status: "open")
         async let a = client.questions(status: "answered")
@@ -350,14 +387,21 @@ final class InboxStore {
         // Optional too: an old server or a failed fetch never costs the questions.
         async let fetchedReviews: [Review]? = try? client.reviews()
         let (openList, answeredList, appList) = try await (o, a, fetchedApps)
-        open = openList
-        answered = answeredList
+        let (taskList, reviewList) = await (fetchedTasks, fetchedReviews)
+        try Task.checkCancellation()
         setApps(appList, generation: listGen)
-        if let taskList = await fetchedTasks {
+        if let taskList {
             setTasks(taskList, generation: tGen)
+        } else {
+            scheduleAppSync()
         }
-        if let reviewList = await fetchedReviews {
-            reviews = reviewList
+        ended = true
+        let missed = changesDuringFetch.end(fetch)
+        if cardsGen == listsGen { // else a newer refresh brings newer lists
+            open = openList
+            answered = answeredList
+            if let reviewList { reviews = reviewList }
+            for change in missed { apply(change) }
         }
         if let app = activeApp {
             let gGen = nextGraphGen(for: app)
@@ -402,7 +446,7 @@ final class InboxStore {
     func send(_ draft: AnswerDraft, for question: Question) async throws -> AnswerResult {
         let result = try await client.answer(question.id, draft.answer(for: question))
         switch result {
-        case .saved(let q), .alreadyAnswered(let q): apply(q)
+        case .saved(let q), .alreadyAnswered(let q): receive(.question(q))
         }
         return result
     }
@@ -411,16 +455,37 @@ final class InboxStore {
     func deleteReview(_ r: Review) async throws {
         guard ReviewGrouping.canDelete(r) else { return }
         try await client.deleteReview(r.id)
-        reviews = ReviewGrouping.apply(r, deleted: true, to: reviews)
+        receive(.review(r, deleted: true))
     }
 
     func deleteQuestion(_ q: Question) async throws {
         try await client.deleteQuestion(q.id)
-        remove(questionID: q.id)
+        receive(.questionDeleted(q.id))
         scheduleAppSync()
         try? await refresh()
     }
 
+    /// A question or review that changed, by an event or by this app's own request.
+    private enum CardChange {
+        case question(Question)
+        case questionDeleted(Int64)
+        case review(Review, deleted: Bool)
+    }
+
+    /// Records the change for a list fetch in flight, then shows it.
+    private func receive(_ change: CardChange) {
+        changesDuringFetch.record(change)
+        apply(change)
+    }
+
+    private func apply(_ change: CardChange) {
+        switch change {
+        case .question(let q): show(q)
+        case .questionDeleted(let id): remove(questionID: id)
+        case .review(let r, let deleted): reviews = ReviewGrouping.apply(r, deleted: deleted, to: reviews)
+        }
+    }
+
     func apply(_ event: ServerEvent) {
         #if os(macOS)
         MacNotifier.shared.handle(event)
@@ -430,7 +495,7 @@ final class InboxStore {
             publishedIOSVersion = version
         }
         if let r = event.review {
-            reviews = ReviewGrouping.apply(r, deleted: ReviewGrouping.isDeletion(event), to: reviews)
+            receive(.review(r, deleted: ReviewGrouping.isDeletion(event)))
             #if canImport(UIKit)
             PushManager.shared.syncBadge(badgeCount)
             #elseif os(macOS)
@@ -438,9 +503,9 @@ final class InboxStore {
             #endif
         }
         if QuestionDeletion.isDeletion(event), let q = event.question {
-            remove(questionID: q.id)
+            receive(.questionDeleted(q.id))
         } else if let q = event.question {
-            apply(q)
+            receive(.question(q))
         }
         if let t = event.task {
             completed = CompletedPaging.apply(event: t, deleted: event.type == "task.deleted", to: completed)
@@ -487,7 +552,7 @@ final class InboxStore {
 
     func createTask(app: String, title: String?, prompt: String) async throws -> ClaudioTask {
         let t = try await client.createTask(CreateTaskRequest(app: app, title: title, prompt: prompt))
-        try? await refreshApp(app)
+        await refreshApp(app)
         return t
     }
 
@@ -538,7 +603,7 @@ final class InboxStore {
 
     func updateTask(_ id: Int64, app: String, title: String? = nil, prompt: String? = nil) async throws {
         _ = try await client.updateTask(id, UpdateTaskRequest(title: title, prompt: prompt))
-        try? await refreshApp(app)
+        await refreshApp(app)
     }
 
     /// Fires a trigger and swaps in the server's task. A refused trigger (409) still swaps in
@@ -548,12 +613,12 @@ final class InboxStore {
         do {
             let task = try await client.fire(id, trigger: trigger)
             replaceLocal(task)
-            try? await refreshApp(app)
+            await refreshApp(app)
             return task
         } catch let error as APIError {
             if let task = error.task {
                 replaceLocal(task)
-                try? await refreshApp(app)
+                await refreshApp(app)
             }
             throw error
         }
@@ -568,12 +633,12 @@ final class InboxStore {
 
     func deleteTask(_ id: Int64, app: String) async throws {
         try await client.deleteTask(id)
-        try? await refreshApp(app)
+        await refreshApp(app)
     }
 
     func addDependency(taskId: Int64, app: String, depKind: String, depId: Int64, reason: String? = nil) async throws {
         _ = try await client.addDependency(taskId: taskId, AddDependencyRequest(depKind: depKind, depId: depId, source: "user", reason: reason))
-        try? await refreshApp(app)
+        await refreshApp(app)
     }
 
     /// Adds the edge from `original` to the follow-up `created`, whatever the original's status,
@@ -591,12 +656,12 @@ final class InboxStore {
 
     func deleteDependency(_ id: Int64, app: String) async throws {
         try await client.deleteDependency(id)
-        try? await refreshApp(app)
+        await refreshApp(app)
     }
 
     func approveProject(_ id: Int64, app: String) async throws {
         try await client.approveProject(id)
-        try? await refreshApp(app)
+        await refreshApp(app)
     }
 
     /// Fetches the orchestrator queue. Errors go to queueError, not lastError: a server without
@@ -689,46 +754,58 @@ final class InboxStore {
         appSyncTask = Task { [weak self] in
             // Coalesce rapid event bursts into a single parallel refresh.
             try? await Task.sleep(for: .milliseconds(100))
-            guard let self, !Task.isCancelled else { return }
-            let c = self.client
-            let app = self.activeApp
-            let listGen = self.nextAppsGen()
-            let tGen = self.nextTasksGen()
-            let gGen = app.map { self.nextGraphGen(for: $0) }
-            async let refreshedApps: [AppSummary]? = try? c.apps()
-            async let refreshedTasks: [ClaudioTask]? = try? c.tasks()
-            async let refreshedGraph: AppGraph? = {
-                guard let app else { return nil }
-                return try? await c.appGraph(app: app)
-            }()
-            let (list, taskList, graph) = await (refreshedApps, refreshedTasks, refreshedGraph)
-            guard !Task.isCancelled else { return }
-            if let list {
-                self.setApps(list, generation: listGen)
-            }
-            if let taskList {
-                self.setTasks(taskList, generation: tGen)
-            }
-            if let app, let graph, let gGen {
-                self.setGraph(graph, for: app, generation: gGen)
+            var failures = 0
+            while let self, !Task.isCancelled {
+                if await self.syncApps() { return }
+                failures += 1
+                try? await Task.sleep(for: RetryDelay.after(failures: failures))
             }
         }
     }
 
-    private func refreshApp(_ app: String) async throws {
+    /// Fetches the app counts, the tasks and the open graph; false when one of them failed.
+    private func syncApps() async -> Bool {
+        let c = client
+        let app = activeApp
+        let listGen = nextAppsGen()
+        let tGen = nextTasksGen()
+        let gGen = app.map { nextGraphGen(for: $0) }
+        async let refreshedApps: [AppSummary]? = try? c.apps()
+        async let refreshedTasks: [ClaudioTask]? = try? c.tasks()
+        async let refreshedGraph: AppGraph? = {
+            guard let app else { return nil }
+            return try? await c.appGraph(app: app)
+        }()
+        let (list, taskList, graph) = await (refreshedApps, refreshedTasks, refreshedGraph)
+        guard !Task.isCancelled else { return true }
+        if let list {
+            setApps(list, generation: listGen)
+        }
+        if let taskList {
+            setTasks(taskList, generation: tGen)
+        }
+        if let app, let graph, let gGen {
+            setGraph(graph, for: app, generation: gGen)
+        }
+        return list != nil && taskList != nil && (app == nil || graph != nil)
+    }
+
+    /// The app's counts, graph and tasks right after this app changed something. The change is
+    /// saved whatever happens here, so a failure is retried in the background.
+    private func refreshApp(_ app: String) async {
         appSyncTask?.cancel()
+        let c = client
         let listGen = nextAppsGen()
         let gGen = nextGraphGen(for: app)
         let tGen = nextTasksGen()
-        async let fetchedApps = client.apps()
-        async let g = client.appGraph(app: app)
-        async let fetchedTasks: [ClaudioTask]? = try? client.tasks()
-        let (list, graph) = try await (fetchedApps, g)
-        setApps(list, generation: listGen)
-        setGraph(graph, for: app, generation: gGen)
-        if let taskList = await fetchedTasks {
-            setTasks(taskList, generation: tGen)
-        }
+        async let fetchedApps: [AppSummary]? = try? c.apps()
+        async let fetchedGraph: AppGraph? = try? c.appGraph(app: app)
+        async let fetchedTasks: [ClaudioTask]? = try? c.tasks()
+        let (list, graph, taskList) = await (fetchedApps, fetchedGraph, fetchedTasks)
+        if let list { setApps(list, generation: listGen) }
+        if let graph { setGraph(graph, for: app, generation: gGen) }
+        if let taskList { setTasks(taskList, generation: tGen) }
+        if list == nil || graph == nil || taskList == nil { scheduleAppSync() }
     }
 
     private func setApps(_ list: [AppSummary], generation: UInt64) {
@@ -782,7 +859,7 @@ final class InboxStore {
         #endif
     }
 
-    func apply(_ q: Question) {
+    private func show(_ q: Question) {
         open.removeAll { $0.id == q.id }
         answered.removeAll { $0.id == q.id }
         if q.isOpen {
```

Create `ios/Sources/ClaudioCore/LiveSync.swift`:

```swift
import Foundation

/// The rules that keep the app's copy of the server's state current: when to retry, how to notice
/// a dead socket, and how a slow list fetch and the events that arrive meanwhile fit together.

/// How long to wait before trying the server again.
public enum RetryDelay {
    /// 1, 2, 4, 8, then 15 s. `failures` counts the attempts that failed in a row.
    public static func after(failures: Int) -> Duration {
        let steps = [1, 2, 4, 8, 15]
        return .seconds(steps[min(max(failures, 1), steps.count) - 1])
    }
}

/// A WebSocket whose network went away can look open for many minutes, so the app asks.
public enum Ping {
    public static let interval = Duration.seconds(20)
    public static let deadline = Duration.seconds(10)

    public struct NoPong: Error, LocalizedError {
        public init() {}
        public var errorDescription: String? { "The server stopped answering." }
    }

    /// Sends one ping and returns when its pong arrives; throws NoPong after `deadline`. `send`
    /// may call back late, twice or never.
    public static func once(
        deadline: Duration = Ping.deadline,
        send: (@escaping @Sendable (Error?) -> Void) -> Void
    ) async throws {
        let (answers, answer) = AsyncThrowingStream<Never, Error>.makeStream()
        let timer = Task {
            try await Task.sleep(for: deadline)
            answer.finish(throwing: NoPong())
        }
        defer { timer.cancel() }
        send { error in answer.finish(throwing: error) }
        for try await _ in answers {}
        try Task.checkCancellation()
    }
}

/// Changes that arrive while a list is being fetched. The fetched list may have been read before
/// them, so they are applied again on top of it.
public struct ChangesDuringFetch<Change> {
    private var changes: [Change] = []
    /// Where each fetch in flight started in `changes`.
    private var starts: [Int: Int] = [:]
    private var lastFetch = 0

    public init() {}

    public mutating func begin() -> Int {
        lastFetch += 1
        starts[lastFetch] = changes.count
        return lastFetch
    }

    public mutating func record(_ change: Change) {
        if !starts.isEmpty { changes.append(change) }
    }

    /// Ends a fetch, successful or not, and returns the changes recorded since it began.
    public mutating func end(_ fetch: Int) -> [Change] {
        guard let start = starts.removeValue(forKey: fetch) else { return [] }
        let missed = Array(changes[start...])
        if starts.isEmpty { changes = [] }
        return missed
    }
}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'retriesSlowDownToFifteenSeconds|aPongEndsThePing|aSilentSocketFailsAtTheDeadline|aFailedPingThrowsItsError|changesDuringAFetchAreReturnedWhenItEnds')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
```

By hand: against a test server, stop its process with `kill -STOP`. The badge must leave "Connected" within 30 s, and return after `kill -CONT`.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/InboxStore.swift ios/Sources/ClaudioCore/LiveSync.swift ios/Tests/ClaudioCoreTests/LiveSyncTests.swift
git commit -m "Notice a dead connection and never miss a change while reconnecting"
```

### Task 2: Keep every graph and queue on screen live, not just the last one opened

S3, S7, S13 and N1. One `activeApp` cannot describe two windows, and on the Mac the first copy of a graph cleared it as it went away. `WatchCounter` counts screens per app. The `watchesGraph(of:in:)` modifier uses `.task`, which SwiftUI cancels exactly when the screen goes. Task details in a list watch their app's graph too, so "Depends on" updates.

**Files:**
- Modify: `ios/Sources/Claudio/GraphView.swift:256-261, 279-287`
- Modify: `ios/Sources/Claudio/InboxStore.swift:28-40, 44-51, 403-415, 516-528, 543-549, 739-745, 763-782, 784-793`
- Modify: `ios/Sources/Claudio/InboxView.swift:212-218`
- Create: `ios/Sources/Claudio/LiveWatch.swift`
- Modify: `ios/Sources/Claudio/OrchestratorQueueView.swift:65-76`
- Modify: `ios/Sources/Claudio/TaskDetailsView.swift:113-118`
- Modify: `ios/Sources/ClaudioCore/LiveSync.swift:68-70`
- Test: `ios/Tests/ClaudioCoreTests/LiveSyncTests.swift`

- [ ] **Step 1: Write the failing tests**

Change `ios/Tests/ClaudioCoreTests/LiveSyncTests.swift`:

```diff
diff --git a/ios/Tests/ClaudioCoreTests/LiveSyncTests.swift b/ios/Tests/ClaudioCoreTests/LiveSyncTests.swift
--- a/ios/Tests/ClaudioCoreTests/LiveSyncTests.swift
+++ b/ios/Tests/ClaudioCoreTests/LiveSyncTests.swift
@@ -40,3 +40,18 @@ import ClaudioCore
     #expect(log.end(third) == [])
     #expect(log.end(third) == [])
 }
+
+/// S3 and N1: one copy of a graph goes away while another shows the same app.
+@Test func aThingIsWatchedUntilItsLastScreenCloses() {
+    var watched = WatchCounter<String>()
+    watched.add("beta")
+    watched.add("alpha")
+    watched.add("alpha")
+    #expect(watched.keys == ["alpha", "beta"])
+    watched.remove("alpha")
+    #expect(watched.contains("alpha"))
+    watched.remove("alpha")
+    #expect(!watched.contains("alpha"))
+    watched.remove("alpha")
+    #expect(watched.keys == ["beta"])
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aThingIsWatchedUntilItsLastScreenCloses')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/LiveSyncTests.swift:46:19: error: cannot find 'WatchCounter' in scope
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/GraphView.swift`:

```diff
diff --git a/ios/Sources/Claudio/GraphView.swift b/ios/Sources/Claudio/GraphView.swift
--- a/ios/Sources/Claudio/GraphView.swift
+++ b/ios/Sources/Claudio/GraphView.swift
@@ -256,6 +256,7 @@ struct GraphView: View {
             recomputeLayout()
         }
         .task(id: app) { await loadAppGraph() }
+        .watchesGraph(of: app, in: store)
         #if os(macOS)
         .focusedSceneValue(\.focusedGraph, menuActions)
         #endif
@@ -279,9 +280,6 @@ struct GraphView: View {
         }
         .onDisappear {
             DevLog.event("graph.disappear", logFields)
-            if store.activeApp == app {
-                store.activeApp = nil
-            }
         }
         .sheet(item: $selectedTask, onDismiss: {
             guard let created = createdFollowUp else { return }
```

Change `ios/Sources/Claudio/InboxStore.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxStore.swift b/ios/Sources/Claudio/InboxStore.swift
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -28,13 +28,8 @@ final class InboxStore {
     /// Project titles by id, from loaded graphs and GET /api/apps/{app}/projects. Task rows
     /// use them to name a project's deploy task.
     var projectTitles: [Int64: String] = [:]
-    var activeApp: String? {
-        didSet {
-            if oldValue != activeApp {
-                DevLog.event("store.activeApp", ["from": oldValue ?? "nil", "to": activeApp ?? "nil"])
-            }
-        }
-    }
+    /// The apps whose graph is on screen somewhere; events refetch these (watchesGraph).
+    @ObservationIgnored var watchedApps = WatchCounter<String>()
     /// A task node to bring into view (one just created); GraphView for its app takes it.
     var graphFocus: GraphFocusTarget? {
         didSet {
@@ -44,8 +39,8 @@ final class InboxStore {
     /// The orchestrator queue, loaded by OrchestratorQueueView; nil until its first load.
     var orchestrateQueue: OrchestrateQueue?
     var queueError: String?
-    /// True while OrchestratorQueueView is on screen. Events refetch the queue only then.
-    var queueVisible = false
+    /// How many screens show the orchestrator queue. Events refetch it only while one does.
+    @ObservationIgnored var queueWatchers = 0
     var connected = false
     var lastError: String?
     /// A short, non-blocking message shown in a banner over the tabs until dismissed or it times out.
@@ -403,13 +398,8 @@ final class InboxStore {
             if let reviewList { reviews = reviewList }
             for change in missed { apply(change) }
         }
-        if let app = activeApp {
-            let gGen = nextGraphGen(for: app)
-            if let g = try? await client.appGraph(app: app) {
-                setGraph(g, for: app, generation: gGen)
-            }
-        }
-        if queueVisible {
+        if await !fetchGraphs(watchedApps.keys) { scheduleAppSync() }
+        if queueWatchers > 0 {
             scheduleQueueSync()
         }
         if !completed.loaded, !completed.isLoading {
@@ -516,13 +506,12 @@ final class InboxStore {
             scheduleAppSync()
         }
         // orchestrate.* events change the queue; a new task can join a queued job.
-        if queueVisible, event.orchestrateJob != nil || event.task != nil {
+        if queueWatchers > 0, event.orchestrateJob != nil || event.task != nil {
             scheduleQueueSync()
         }
     }
 
     func loadGraph(app: String) async throws {
-        activeApp = app
         let gGen = nextGraphGen(for: app)
         DevLog.event("loadGraph.start", ["app": app, "gen": String(gGen), "graph": DevLog.graphState(self, app: app)])
         let graph: AppGraph
@@ -543,7 +532,7 @@ final class InboxStore {
     }
 
     /// Loads an app's graph for a screen outside the graph (task details in the Inbox or
-    /// Completed tab), without making it the active app the event sync keeps refreshing.
+    /// Completed tab).
     func loadGraphInBackground(app: String) async {
         let gGen = nextGraphGen(for: app)
         guard let graph = try? await client.appGraph(app: app) else { return }
@@ -739,7 +728,7 @@ final class InboxStore {
         queueSyncTask = Task { [weak self] in
             // Coalesce bursts (a pass that adds many tasks) into one fetch.
             try? await Task.sleep(for: .milliseconds(100))
-            guard let self, !Task.isCancelled, self.queueVisible else { return }
+            guard let self, !Task.isCancelled, self.queueWatchers > 0 else { return }
             await self.loadOrchestrateQueue()
         }
     }
@@ -763,20 +752,16 @@ final class InboxStore {
         }
     }
 
-    /// Fetches the app counts, the tasks and the open graph; false when one of them failed.
+    /// Fetches the app counts, the tasks and the graphs on screen; false when one of them failed.
     private func syncApps() async -> Bool {
         let c = client
-        let app = activeApp
+        let shown = watchedApps.keys
         let listGen = nextAppsGen()
         let tGen = nextTasksGen()
-        let gGen = app.map { nextGraphGen(for: $0) }
         async let refreshedApps: [AppSummary]? = try? c.apps()
         async let refreshedTasks: [ClaudioTask]? = try? c.tasks()
-        async let refreshedGraph: AppGraph? = {
-            guard let app else { return nil }
-            return try? await c.appGraph(app: app)
-        }()
-        let (list, taskList, graph) = await (refreshedApps, refreshedTasks, refreshedGraph)
+        async let graphsFetched = fetchGraphs(shown)
+        let (list, taskList, gotGraphs) = await (refreshedApps, refreshedTasks, graphsFetched)
         guard !Task.isCancelled else { return true }
         if let list {
             setApps(list, generation: listGen)
@@ -784,10 +769,23 @@ final class InboxStore {
         if let taskList {
             setTasks(taskList, generation: tGen)
         }
-        if let app, let graph, let gGen {
-            setGraph(graph, for: app, generation: gGen)
+        return list != nil && taskList != nil && gotGraphs
+    }
+
+    /// Fetches the graphs of `apps` at once; false when one failed.
+    private func fetchGraphs(_ apps: [String]) async -> Bool {
+        let c = client
+        let gens = apps.map { ($0, nextGraphGen(for: $0)) }
+        return await withTaskGroup(of: (String, UInt64, AppGraph?).self) { group in
+            for (app, gen) in gens {
+                group.addTask { (app, gen, try? await c.appGraph(app: app)) }
+            }
+            var all = true
+            for await (app, gen, graph) in group {
+                if let graph { setGraph(graph, for: app, generation: gen) } else { all = false }
+            }
+            return all
         }
-        return list != nil && taskList != nil && (app == nil || graph != nil)
     }
 
     /// The app's counts, graph and tasks right after this app changed something. The change is
```

Change `ios/Sources/Claudio/InboxView.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxView.swift b/ios/Sources/Claudio/InboxView.swift
--- a/ios/Sources/Claudio/InboxView.swift
+++ b/ios/Sources/Claudio/InboxView.swift
@@ -212,7 +212,7 @@ struct InboxView: View {
             "target": DevLog.describe(target), "tab": DevLog.describe(selectedTab),
             "appsPath": DevLog.describe(appsPath), "focus": DevLog.describe(store.graphFocus),
             "apps": String(store.apps.count), "appListed": String(store.apps.contains { $0.app == target.app }),
-            "graph": DevLog.graphState(store, app: target.app), "activeApp": store.activeApp ?? "nil",
+            "graph": DevLog.graphState(store, app: target.app), "watched": store.watchedApps.keys.joined(separator: ","),
         ])
         store.graphFocus = target
         selectedTab = .apps
```

Create `ios/Sources/Claudio/LiveWatch.swift`:

```swift
import SwiftUI

/// Keeps something on this screen live: the store counts the screens that show it, and refetches
/// it on events while there is at least one. Several windows can show the same thing.
extension View {
    /// The app's graph (nil: none yet).
    func watchesGraph(of app: String?, in store: InboxStore) -> some View {
        task(id: app) {
            guard let app else { return }
            store.watchedApps.add(app)
            defer { store.watchedApps.remove(app) }
            await untilCancelled()
        }
    }

    /// The orchestrator queue.
    func watchesQueue(in store: InboxStore) -> some View {
        task {
            store.queueWatchers += 1
            defer { store.queueWatchers -= 1 }
            await untilCancelled()
        }
    }
}

private func untilCancelled() async {
    while !Task.isCancelled {
        try? await Task.sleep(for: .seconds(3600))
    }
}
```

Change `ios/Sources/Claudio/OrchestratorQueueView.swift`:

```diff
diff --git a/ios/Sources/Claudio/OrchestratorQueueView.swift b/ios/Sources/Claudio/OrchestratorQueueView.swift
--- a/ios/Sources/Claudio/OrchestratorQueueView.swift
+++ b/ios/Sources/Claudio/OrchestratorQueueView.swift
@@ -65,12 +65,9 @@ struct OrchestratorQueueView: View {
             await store.loadOrchestrateQueue()
         }
         .task {
-            store.queueVisible = true
             await store.loadOrchestrateQueue()
         }
-        .onDisappear {
-            store.queueVisible = false
-        }
+        .watchesQueue(in: store)
         .alert(
             "Retry failed",
             isPresented: Binding(
```

Change `ios/Sources/Claudio/TaskDetailsView.swift`:

```diff
diff --git a/ios/Sources/Claudio/TaskDetailsView.swift b/ios/Sources/Claudio/TaskDetailsView.swift
--- a/ios/Sources/Claudio/TaskDetailsView.swift
+++ b/ios/Sources/Claudio/TaskDetailsView.swift
@@ -113,6 +113,7 @@ struct TaskDetailsView: View {
             guard context == .list, let app = task?.app else { return }
             await store.loadGraphInBackground(app: app)
         }
+        .watchesGraph(of: context == .list ? task?.app : nil, in: store)
     }
 
     @ViewBuilder
```

Change `ios/Sources/ClaudioCore/LiveSync.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/LiveSync.swift b/ios/Sources/ClaudioCore/LiveSync.swift
--- a/ios/Sources/ClaudioCore/LiveSync.swift
+++ b/ios/Sources/ClaudioCore/LiveSync.swift
@@ -68,3 +68,21 @@ public struct ChangesDuringFetch<Change> {
         return missed
     }
 }
+
+/// Which things are on screen, when the same one can be on several screens or windows at once.
+public struct WatchCounter<Key: Hashable & Comparable> {
+    private var counts: [Key: Int] = [:]
+
+    public init() {}
+
+    public var keys: [Key] { counts.keys.sorted() }
+
+    public func contains(_ key: Key) -> Bool { counts[key] != nil }
+
+    public mutating func add(_ key: Key) { counts[key, default: 0] += 1 }
+
+    public mutating func remove(_ key: Key) {
+        guard let count = counts[key] else { return }
+        counts[key] = count > 1 ? count - 1 : nil
+    }
+}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aThingIsWatchedUntilItsLastScreenCloses')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
```

By hand: on the Mac, open a graph from the Inbox and create a task on the phone; it must appear.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/GraphView.swift ios/Sources/Claudio/InboxStore.swift ios/Sources/Claudio/InboxView.swift ios/Sources/Claudio/LiveWatch.swift ios/Sources/Claudio/OrchestratorQueueView.swift ios/Sources/Claudio/TaskDetailsView.swift ios/Sources/ClaudioCore/LiveSync.swift ios/Tests/ClaudioCoreTests/LiveSyncTests.swift
git commit -m "Keep every graph and queue on screen live, not just the last one opened"
```

### Task 3: Catch up on notifications, pushes and searches after being offline

N2, S10, S11 and S12. On the Mac, switching apps does not change the scene phase, so the app listens for `didBecomeActiveNotification`. After a refetch, the Mac notifies about cards it did not have before, except in the first lists after launch. A push tapped offline stays pending until the server answers. A search on screen is run again after a reconnection.

**Files:**
- Modify: `ios/Sources/Claudio/InboxStore.swift:58-63, 355-360, 393-398`
- Modify: `ios/Sources/Claudio/InboxView.swift:129-135, 224-229, 231-247`
- Modify: `ios/Sources/Claudio/Mac/MacNotifier.swift:32-37`
- Modify: `ios/Sources/Claudio/Mac/MacRootView.swift:26-31`
- Modify: `ios/Sources/ClaudioCore/LocalNotice.swift:35-40`
- Test: `ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift`

- [ ] **Step 1: Write the failing tests**

Change `ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift`:

```diff
diff --git a/ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift b/ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift
--- a/ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift
+++ b/ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift
@@ -49,3 +49,16 @@ private func q(_ id: Int64, status: String = "open") -> Question {
     let r = try JSON.decoder.decode(Review.self, from: Data(ReviewModelTests.listJSON.utf8))
     #expect(LocalNotice.notice(for: ServerEvent(type: "review.updated", review: r), appIsActive: false) == nil)
 }
+
+/// S11: two questions arrived while the Mac slept; one was already on screen before.
+@Test func whatArrivedWhileDisconnectedNotifiesOnce() throws {
+    var r = try JSON.decoder.decode(Review.self, from: Data(ReviewModelTests.listJSON.utf8))
+    r.id = 12
+    r.status = .open
+    let known: Set<PushRoute> = [.question(4)]
+    let notices = LocalNotice.missed(questions: [q(4), q(5)], reviews: [r], known: known, appIsActive: false)
+    #expect(notices.map(\.route) == [.question(5), .review(12)])
+    #expect(LocalNotice.missed(questions: [q(5)], reviews: [], known: [], appIsActive: true) == [])
+    r.status = .decided
+    #expect(LocalNotice.missed(questions: [], reviews: [r], known: [], appIsActive: false) == [])
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'whatArrivedWhileDisconnectedNotifiesOnce')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift:59:31: error: type 'LocalNotice' has no member 'missed'
ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift:60:25: error: cannot infer key path type from context; consider explicitly specifying a root type
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/InboxStore.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxStore.swift b/ios/Sources/Claudio/InboxStore.swift
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -58,6 +58,8 @@ final class InboxStore {
     @ObservationIgnored private var appsGen: UInt64 = 0
     /// Bumped by every refresh, so the questions and reviews of an older one are dropped.
     @ObservationIgnored private var listsGen: UInt64 = 0
+    /// False until the first lists arrive: what is in those is not news.
+    @ObservationIgnored private var cardsLoaded = false
     @ObservationIgnored private var changesDuringFetch = ChangesDuringFetch<CardChange>()
     @ObservationIgnored private var tasksGen: UInt64 = 0
     /// Bumped by a first-page reload, so a page that was in flight is dropped.
@@ -355,6 +357,8 @@ final class InboxStore {
                 try await refresh()
                 guard !Task.isCancelled else { return }
                 connected = true
+                // Its rows may have been deleted or renamed meanwhile.
+                if completedSearch.isActive { await reloadCompletedSearch() }
                 return
             } catch {
                 guard !Task.isCancelled else { return }
@@ -393,6 +397,13 @@ final class InboxStore {
         ended = true
         let missed = changesDuringFetch.end(fetch)
         if cardsGen == listsGen { // else a newer refresh brings newer lists
+            #if os(macOS)
+            if cardsLoaded {
+                let known = Set((open + answered).map { PushRoute.question($0.id) } + reviews.map { .review($0.id) })
+                MacNotifier.shared.postMissed(questions: openList, reviews: reviewList ?? [], known: known)
+            }
+            #endif
+            cardsLoaded = true
             open = openList
             answered = answeredList
             if let reviewList { reviews = reviewList }
```

Change `ios/Sources/Claudio/InboxView.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxView.swift b/ios/Sources/Claudio/InboxView.swift
--- a/ios/Sources/Claudio/InboxView.swift
+++ b/ios/Sources/Claudio/InboxView.swift
@@ -129,7 +129,8 @@ struct InboxView: View {
             }
         }
         #if canImport(UIKit)
-        .task(id: PushManager.shared.pendingRoute) {
+        // Again on reconnecting: a push tapped while offline opens once the server answers.
+        .task(id: PendingPushKey(route: PushManager.shared.pendingRoute, connected: store.connected)) {
             await openPendingPush()
         }
         #endif
@@ -224,6 +225,13 @@ struct InboxView: View {
     }
 
     #if canImport(UIKit)
+    private struct PendingPushKey: Equatable {
+        var route: PushRoute?
+        var connected: Bool
+    }
+
+    /// Opens the tapped push. When its item is not here and the server cannot be reached, the
+    /// route stays pending.
     private func openPendingPush() async {
         guard let route = PushManager.shared.pendingRoute else { return }
         var question: Question?
@@ -231,17 +239,17 @@ struct InboxView: View {
         switch route {
         case .question(let id):
             if !store.open.contains(where: { $0.id == id }) && !store.answered.contains(where: { $0.id == id }) {
-                try? await store.refresh()
+                do { try await store.refresh() } catch { return }
             }
             question = store.open.first(where: { $0.id == id }) ?? store.answered.first(where: { $0.id == id })
         case .review(let id):
             if store.review(id: id) == nil {
-                try? await store.refresh()
+                do { try await store.refresh() } catch { return }
             }
             review = store.review(id: id)
         case .taskDetail(let id):
             if !store.tasks.contains(where: { $0.id == id }) {
-                try? await store.refresh()
+                do { try await store.refresh() } catch { return }
             }
         }
         guard !Task.isCancelled else { return }
```

Change `ios/Sources/Claudio/Mac/MacNotifier.swift`:

```diff
diff --git a/ios/Sources/Claudio/Mac/MacNotifier.swift b/ios/Sources/Claudio/Mac/MacNotifier.swift
--- a/ios/Sources/Claudio/Mac/MacNotifier.swift
+++ b/ios/Sources/Claudio/Mac/MacNotifier.swift
@@ -32,6 +32,16 @@ final class MacNotifier: NSObject, UNUserNotificationCenterDelegate {
 
     func handle(_ event: ServerEvent) {
         guard let notice = LocalNotice.notice(for: event, appIsActive: NSApp.isActive) else { return }
+        post(notice)
+    }
+
+    /// What arrived while the connection was down.
+    func postMissed(questions: [Question], reviews: [Review], known: Set<PushRoute>) {
+        LocalNotice.missed(questions: questions, reviews: reviews, known: known, appIsActive: NSApp.isActive)
+            .forEach(post)
+    }
+
+    private func post(_ notice: LocalNotice) {
         let content = UNMutableNotificationContent()
         content.title = notice.title
         content.body = notice.body
```

Change `ios/Sources/Claudio/Mac/MacRootView.swift`:

```diff
diff --git a/ios/Sources/Claudio/Mac/MacRootView.swift b/ios/Sources/Claudio/Mac/MacRootView.swift
--- a/ios/Sources/Claudio/Mac/MacRootView.swift
+++ b/ios/Sources/Claudio/Mac/MacRootView.swift
@@ -26,6 +26,10 @@ struct MacRootView: View {
             .task { await updateChecker.checkIfNeeded() }
             .onAppear { MacRouter.shared.openWindow = openWindow }
             .onChange(of: MacRouter.shared.pending, initial: true) { applyPendingRoute() }
+            // Switching back from another app does not change the scene phase on the Mac.
+            .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
+                Task { try? await store.refresh() }
+            }
             .onChange(of: scenePhase) {
                 guard scenePhase == .active else { return }
                 Task { await updateChecker.checkIfNeeded() }
```

Change `ios/Sources/ClaudioCore/LocalNotice.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/LocalNotice.swift b/ios/Sources/ClaudioCore/LocalNotice.swift
--- a/ios/Sources/ClaudioCore/LocalNotice.swift
+++ b/ios/Sources/ClaudioCore/LocalNotice.swift
@@ -35,6 +35,14 @@ public struct LocalNotice: Hashable, Sendable {
         }
     }
 
+    /// The notices for what arrived while the connection was down: every open question and review
+    /// in the lists just fetched whose card is not one the app already had.
+    public static func missed(questions: [Question], reviews: [Review], known: Set<PushRoute>, appIsActive: Bool) -> [LocalNotice] {
+        let events = questions.map { ServerEvent(type: "question.created", question: $0) }
+            + reviews.filter { $0.status == .open }.map { ServerEvent(type: "review.created", review: $0) }
+        return events.compactMap { notice(for: $0, appIsActive: appIsActive) }.filter { !known.contains($0.route) }
+    }
+
     private static func title(app: String, _ detail: String) -> String {
         let detail = detail.trimmingCharacters(in: .whitespacesAndNewlines)
         return detail.isEmpty ? app : "\(app) · \(detail)"
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'whatArrivedWhileDisconnectedNotifiesOnce')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
```

By hand: on the Mac, disconnect the network, ask a question, reconnect with another app in front. One notification must appear.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/InboxStore.swift ios/Sources/Claudio/InboxView.swift ios/Sources/Claudio/Mac/MacNotifier.swift ios/Sources/Claudio/Mac/MacRootView.swift ios/Sources/ClaudioCore/LocalNotice.swift ios/Tests/ClaudioCoreTests/LocalNoticeTests.swift
git commit -m "Catch up on notifications, pushes and searches after being offline"
```

### Task 4: Show settings changed on another device

S8 and E7. The server already sends `settings.updated`; the app had no fields for it. A value the user has not touched follows the server, one they changed stays, and Save compares with what is stored now.

**Files:**
- Modify: `ios/Sources/Claudio/InboxStore.swift:42-47, 495-500`
- Modify: `ios/Sources/Claudio/SettingsView.swift:181-186, 265-270, 329-334, 368-373`
- Modify: `ios/Sources/ClaudioCore/AgentSettings.swift:109-114`
- Modify: `ios/Sources/ClaudioCore/ModelSettings.swift:107-112`
- Modify: `ios/Sources/ClaudioCore/Models.swift:69-74, 80-86, 90-95`
- Test: `ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

/// S8: what `settings.updated` carries (internal/model Event).
@Test func settingsEventsDecode() throws {
    let agents = try JSON.decoder.decode(ServerEvent.self, from: Data("""
    {"type":"settings.updated","agent_settings":{"max_agents":6,"effective":6,"source":"setting"}}
    """.utf8))
    #expect(agents.agentSettings?.maxAgents == 6)
    let models = try JSON.decoder.decode(ServerEvent.self, from: Data("""
    {"type":"settings.updated","settings":{"plan_model":"opus"}}
    """.utf8))
    #expect(models.settings?.planModel == "opus")
}

/// E7: B opened the limit at 4 and A set 6. B sees 6 and can save 4 again.
@Test func theAgentLimitFollowsTheServerUntilItIsMoved() {
    let four = AgentSettings(maxAgents: 4, effective: 4, source: "setting")
    let six = AgentSettings(maxAgents: 6, effective: 6, source: "setting")
    #expect(AgentSettingsEdit.following(4, from: four, to: six) == 6)
    #expect(AgentSettingsEdit.following(8, from: four, to: six) == 8)
    #expect(AgentSettingsEdit.canSave(six, value: 4, saving: false))
}

@Test func untouchedModelFieldsFollowTheServer() {
    var original = ModelSettings()
    original.planModel = "opus"
    var edited = original
    edited.executeModel = "haiku"
    var saved = original
    saved.planModel = "sonnet"
    saved.executeModel = "opus"
    let form = ModelSettingsEdit.following(edited, from: original, to: saved)
    #expect(form.planModel == "sonnet")
    #expect(form.executeModel == "haiku")
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'settingsEventsDecode|theAgentLimitFollowsTheServerUntilItIsMoved|untouchedModelFieldsFollowTheServer')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift:10:20: error: value of type 'ServerEvent' has no member 'agentSettings'
ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift:14:20: error: value of type 'ServerEvent' has no member 'settings'
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/InboxStore.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxStore.swift b/ios/Sources/Claudio/InboxStore.swift
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -42,6 +42,10 @@ final class InboxStore {
     /// How many screens show the orchestrator queue. Events refetch it only while one does.
     @ObservationIgnored var queueWatchers = 0
     var connected = false
+    /// The settings as last saved on any device, from settings.updated; nil until one arrives.
+    private(set) var savedModelSettings: ModelSettings?
+    private(set) var savedAvailableModels: AvailableModels?
+    private(set) var savedAgentSettings: AgentSettings?
     var lastError: String?
     /// A short, non-blocking message shown in a banner over the tabs until dismissed or it times out.
     var notice: String?
@@ -495,6 +499,9 @@ final class InboxStore {
         if let version = event.iosVersion, version != publishedIOSVersion {
             publishedIOSVersion = version
         }
+        if let s = event.settings { savedModelSettings = s }
+        if let m = event.availableModels { savedAvailableModels = m }
+        if let a = event.agentSettings { savedAgentSettings = a }
         if let r = event.review {
             receive(.review(r, deleted: ReviewGrouping.isDeletion(event)))
             #if canImport(UIKit)
```

Change `ios/Sources/Claudio/SettingsView.swift`:

```diff
diff --git a/ios/Sources/Claudio/SettingsView.swift b/ios/Sources/Claudio/SettingsView.swift
--- a/ios/Sources/Claudio/SettingsView.swift
+++ b/ios/Sources/Claudio/SettingsView.swift
@@ -181,6 +181,13 @@ struct ModelsSection: View {
             Text("Leave a field empty to use the runner's default. Changes apply to the next launched task.")
         }
         .task(id: store.serverURL) { await reload() }
+        // Saved on another device while this is open, or while the connection was down.
+        .onChange(of: store.savedModelSettings) { if let s = store.savedModelSettings { follow(s) } }
+        .onChange(of: store.savedAvailableModels) { if let m = store.savedAvailableModels { available = m } }
+        .task(id: store.connected) {
+            guard store.connected, case .loaded = load, let s = try? await store.modelSettings() else { return }
+            follow(s)
+        }
     }
 
     @ViewBuilder private var fields: some View {
@@ -265,6 +272,13 @@ struct ModelsSection: View {
         }
     }
 
+    private func follow(_ saved: ModelSettings) {
+        guard case .loaded = load, !saving, saved != original else { return }
+        edited = ModelSettingsEdit.following(edited, from: original, to: saved)
+        original = saved
+        message = "Changed on another device."
+    }
+
     private func save() async {
         message = nil
         saveError = nil
@@ -329,6 +343,12 @@ struct AgentsSection: View {
             Text("The server enforces this limit. Running agents keep running; a change applies to the next launch.")
         }
         .task(id: store.serverURL) { await reload() }
+        // Saved on another device while this is open, or while the connection was down.
+        .onChange(of: store.savedAgentSettings) { if let s = store.savedAgentSettings { follow(s) } }
+        .task(id: store.connected) {
+            guard store.connected, case .loaded = load, let s = try? await store.agentSettings() else { return }
+            follow(s)
+        }
     }
 
     @ViewBuilder private var fields: some View {
@@ -368,6 +388,13 @@ struct AgentsSection: View {
         }
     }
 
+    private func follow(_ saved: AgentSettings) {
+        guard case .loaded = load, !saving, saved != settings else { return }
+        value = AgentSettingsEdit.following(value, from: settings, to: saved)
+        settings = saved
+        message = "Changed on another device."
+    }
+
     private func apply(_ s: AgentSettings) {
         settings = s
         value = AgentSettingsEdit.initialValue(s)
```

Change `ios/Sources/ClaudioCore/AgentSettings.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/AgentSettings.swift b/ios/Sources/ClaudioCore/AgentSettings.swift
--- a/ios/Sources/ClaudioCore/AgentSettings.swift
+++ b/ios/Sources/ClaudioCore/AgentSettings.swift
@@ -109,6 +109,12 @@ public enum AgentSettingsEdit {
         clamp(settings.isSet ? settings.maxAgents : settings.effective)
     }
 
+    /// The stepper's value after the saved setting changed elsewhere from `old` to `new`: it
+    /// follows the server until the user moves it.
+    public static func following(_ value: Int, from old: AgentSettings, to new: AgentSettings) -> Int {
+        value == initialValue(old) ? initialValue(new) : value
+    }
+
     /// Save is enabled for a valid value that isn't already the saved setting. With no
     /// setting saved, any valid value can be saved (pinning it even if env gives the same).
     public static func canSave(_ settings: AgentSettings, value: Int, saving: Bool) -> Bool {
```

Change `ios/Sources/ClaudioCore/ModelSettings.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/ModelSettings.swift b/ios/Sources/ClaudioCore/ModelSettings.swift
--- a/ios/Sources/ClaudioCore/ModelSettings.swift
+++ b/ios/Sources/ClaudioCore/ModelSettings.swift
@@ -107,6 +107,20 @@ public enum ModelSettingsEdit {
         return .success(u)
     }
 
+    /// The form after the settings changed elsewhere to `saved`: fields the user changed keep
+    /// their value, the others follow the server.
+    public static func following(_ edited: ModelSettings, from original: ModelSettings, to saved: ModelSettings) -> ModelSettings {
+        let fields: [WritableKeyPath<ModelSettings, String>] = [
+            \.planModel, \.planEffort, \.executeModel, \.executeEffort, \.agyPlanModel,
+            \.agyPlanEffort, \.agyExecuteModel, \.agyExecuteEffort, \.agyTaskModel,
+        ]
+        var result = saved
+        for field in fields where edited[keyPath: field] != original[keyPath: field] {
+            result[keyPath: field] = edited[keyPath: field]
+        }
+        return result
+    }
+
     /// True for the status a server without the settings endpoint answers (an older build):
     /// Go's mux gives 404 for an unknown path and 405 for a known path with another method.
     public static func isMissingEndpoint(statusCode: Int) -> Bool {
```

Change `ios/Sources/ClaudioCore/Models.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/Models.swift b/ios/Sources/ClaudioCore/Models.swift
--- a/ios/Sources/ClaudioCore/Models.swift
+++ b/ios/Sources/ClaudioCore/Models.swift
@@ -69,6 +69,10 @@ public struct ServerEvent: Codable, Sendable {
     public var review: Review?
     /// Set on review.annotation.*. The app ignores these: the web page owns annotations.
     public var reviewAnnotation: ReviewAnnotation?
+    /// settings.updated sets one of these three: what was saved, possibly on another device.
+    public var settings: ModelSettings?
+    public var availableModels: AvailableModels?
+    public var agentSettings: AgentSettings?
     /// Set on app.version: the latest published iOS version. Repeated on every heartbeat.
     public var iosVersion: String?
 
@@ -80,7 +84,10 @@ public struct ServerEvent: Codable, Sendable {
         orchestrateJob: OrchestrateJob? = nil,
         review: Review? = nil,
         reviewAnnotation: ReviewAnnotation? = nil,
-        iosVersion: String? = nil
+        iosVersion: String? = nil,
+        settings: ModelSettings? = nil,
+        availableModels: AvailableModels? = nil,
+        agentSettings: AgentSettings? = nil
     ) {
         self.type = type
         self.question = question
@@ -90,6 +97,9 @@ public struct ServerEvent: Codable, Sendable {
         self.review = review
         self.reviewAnnotation = reviewAnnotation
         self.iosVersion = iosVersion
+        self.settings = settings
+        self.availableModels = availableModels
+        self.agentSettings = agentSettings
     }
 }
 
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'settingsEventsDecode|theAgentLimitFollowsTheServerUntilItIsMoved|untouchedModelFieldsFollowTheServer')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
```

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/InboxStore.swift ios/Sources/Claudio/SettingsView.swift ios/Sources/ClaudioCore/AgentSettings.swift ios/Sources/ClaudioCore/ModelSettings.swift ios/Sources/ClaudioCore/Models.swift ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift
git commit -m "Show settings changed on another device"
```

## Done when

- "Connected" means the socket answered and everything was fetched after that.
- A silent connection is noticed within 30 s.
- Two windows on two graphs both stay live, and so does a graph opened from the Mac's Inbox.
- Settings open on two devices show the same values.
- `.claudio/check` passes.
- `cd ios && ./build.sh` builds the iPhone app on the PC (the macOS check skips `#if os(iOS)` code).
