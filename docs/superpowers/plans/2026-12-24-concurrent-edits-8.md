# Seen Marks on Every Device Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A completed task read on one device no longer looks new on the other.

**Architecture:** The server keeps which done tasks were on screen and which were opened. Marks are only ever added, so devices merge them in any order, and a device sends whatever the server lacks when it connects. That also uploads the marks from before this change.

**Tech Stack:** Go standard library, SQLite; tests with `go test`. Swift 6, SwiftUI for iOS and macOS, `ClaudioCore` (pure logic, tested on Linux with Swift Testing)

---

## Before you start

- **Scenarios fixed:** the "Yes" rows of the audit's "State kept on one device" (called D1 in `README.md`). They are described in `docs/concurrency/audit.md` and `docs/concurrency/live-tests.md`.
- **Design:** `docs/concurrency/design.md`, section 8.
- **Depends on:** plans 4 and 7, only because it edits the same files.
- **Can run in parallel with:** nothing. It is the last plan and the least urgent one.
- **Files other plans also edit:** `internal/model/model.go`, `internal/store/tasks.go`, `internal/api/api.go`, `InboxStore.swift`, `APIClient.swift`, `Models.swift`.

The code below was compiled and tested commit by commit in a scratch clone of `fee6e67`, with the plans this one depends on applied. A `diff` block is a git patch: save it and run `git apply --recount <file>`, or make the same edit by hand when `main` has moved. Line numbers are those before the task.

Never test against the production server or database. `docs/concurrency/audit.md` ("Live test setup") shows how to start a separate one.

## File structure

| File | Change | Responsibility here |
|---|---|---|
| `internal/api/api.go` | edit | routes |
| `internal/api/task_views.go` | new | handlers and event |
| `internal/api/task_views_test.go` | new | tests |
| `internal/model/model.go` | edit | `TaskViews` |
| `internal/store/task_views.go` | new | stores and merges marks |
| `internal/store/tasks.go` | edit | opens the schema |
| `ios/Sources/Claudio/APIClient.swift` | edit | two requests |
| `ios/Sources/Claudio/InboxStore.swift` | edit | merges and uploads |
| `ios/Sources/ClaudioCore/CompletedRowState.swift` | edit | comments only |
| `ios/Sources/ClaudioCore/Models.swift` | edit | the event |
| `ios/Sources/ClaudioCore/SeenTasks.swift` | edit | comment only |
| `ios/Sources/ClaudioCore/TaskViews.swift` | new | merge and difference |
| `ios/Tests/ClaudioCoreTests/TaskViewsTests.swift` | new | tests |

### Task 1: Keep on the server which done tasks were seen

D1, server. `GET` and `POST /api/task-views`, one table and an event that carries only the new marks. The earliest baseline wins, so all devices agree on which old tasks never get a dot.

**Files:**
- Modify: `internal/api/api.go:87-92`
- Create: `internal/api/task_views.go`
- Modify: `internal/model/model.go:90-99`
- Create: `internal/store/task_views.go`
- Modify: `internal/store/tasks.go:109-114`
- Test: `internal/api/task_views_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Create `internal/api/task_views_test.go`:

```go
package api

import (
	"slices"
	"testing"

	"claudio/internal/model"
)

// A task read on the Mac must not look unread on the phone.
func TestTaskViewsMergeAcrossDevices(t *testing.T) {
	e := newReviewEnv(t)
	var ids []int64
	for range 3 {
		task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "p"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	events := e.events()
	mac := model.TaskViews{Viewed: ids[:1], Opened: ids[1:2], Baseline: 200}
	phone := model.TaskViews{Viewed: []int64{ids[1], ids[2], 999}, Baseline: 100}
	for _, v := range []model.TaskViews{mac, phone, {Viewed: ids[:1], Baseline: 300}} {
		if code := e.call(t, "POST", "/api/task-views", v, nil); code != 204 {
			t.Fatalf("post: %d", code)
		}
	}
	var got model.TaskViews
	if code := e.call(t, "GET", "/api/task-views", nil, &got); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if !slices.Equal(got.Viewed, ids) || !slices.Equal(got.Opened, ids[1:2]) || got.Baseline != 100 {
		t.Fatalf("%+v", got)
	}
	if evs := events(); len(evs) != 3 || evs[0].Type != "task_views.updated" || !slices.Equal(evs[0].TaskViews.Opened, ids[1:2]) {
		t.Fatalf("events: %+v", evs)
	}
	if _, err := e.st.DeleteTask(ids[0]); err != nil {
		t.Fatal(err)
	}
	if v, err := e.st.TaskViews(); err != nil || len(v.Viewed) != 2 {
		t.Fatalf("a deleted task keeps its mark: %+v, %v", v, err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/api/ -run '^(TestTaskViewsMergeAcrossDevices)$'
```

Expected: FAIL. The output includes:

```text
internal/api/task_views_test.go:22:15: undefined: model.TaskViews
internal/api/task_views_test.go:23:17: undefined: model.TaskViews
```


- [ ] **Step 3: Implement**

Change `internal/api/api.go`:

```diff
diff --git a/internal/api/api.go b/internal/api/api.go
--- a/internal/api/api.go
+++ b/internal/api/api.go
@@ -87,6 +87,8 @@ func (s *Server) Handler() http.Handler {
 	// all have one more path segment (graph, orchestrate, suggestions).
 	mux.HandleFunc("GET /api/projects/{id}", s.getProject)
 	mux.HandleFunc("POST /api/projects/{id}/approve", s.approveProject)
+	mux.HandleFunc("GET /api/task-views", s.getTaskViews)
+	mux.HandleFunc("POST /api/task-views", s.addTaskViews)
 	mux.HandleFunc("GET /api/tasks", s.listTasks)
 	mux.HandleFunc("POST /api/tasks", s.createTask)
 	mux.HandleFunc("GET /api/tasks/{id}", s.getTask)
```

Create `internal/api/task_views.go`:

```go
package api

import (
	"net/http"

	"claudio/internal/model"
)

// getTaskViews lists the done tasks seen on any device.
func (s *Server) getTaskViews(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.TaskViews()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, v)
}

// addTaskViews adds one device's marks and tells the others about them.
func (s *Server) addTaskViews(w http.ResponseWriter, r *http.Request) {
	var v model.TaskViews
	if !readJSON(w, r, &v) {
		return
	}
	if err := s.Store.AddTaskViews(v); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.Hub.Publish(model.Event{Type: "task_views.updated", TaskViews: &v})
	w.WriteHeader(204)
}
```

Change `internal/model/model.go`:

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -90,10 +90,20 @@ type Event struct {
 	Review *Review `json:"review,omitempty"`
 	// ReviewAnnotation is set on review.annotation.created, .updated and .deleted.
 	ReviewAnnotation *ReviewAnnotation `json:"review_annotation,omitempty"`
+	// TaskViews is set on task_views.updated: the marks one device just added.
+	TaskViews *TaskViews `json:"task_views,omitempty"`
 	// IOSVersion is set on app.version: the latest published iOS version, e.g. "0.47.0".
 	IOSVersion string `json:"ios_version,omitempty"`
 }
 
+// TaskViews are the done tasks the user has seen, on any device (GET and POST /api/task-views).
+type TaskViews struct {
+	Viewed []int64 `json:"viewed"` // the row was on screen
+	Opened []int64 `json:"opened"` // the details were opened
+	// Baseline is when the user began using these marks (unix seconds): older tasks count as viewed.
+	Baseline int64 `json:"baseline,omitempty"`
+}
+
 // Agent names used in AvailableModels and ModelWarning.
 const (
 	AgentClaude = "claude"
```

Create `internal/store/task_views.go`:

```go
package store

import "claudio/internal/model"

// Which done tasks the user has seen, for every device: a row that was on screen (viewed) and
// details that were opened. Marks are only ever added, so merging two devices needs no order.
const taskViewSchema = `
CREATE TABLE IF NOT EXISTS task_views (
	task_id INTEGER PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
	opened  INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS task_view_baseline (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	at INTEGER NOT NULL -- unix seconds
);
`

// taskViewLimit is how many of the newest marks are returned; the app keeps as many.
const taskViewLimit = 2000

// AddTaskViews records v on top of what is known. Tasks that no longer exist are skipped, and
// the earliest baseline wins.
func (s *Store) AddTaskViews(v model.TaskViews) error {
	return s.inTx(func(tx *Store) error {
		for opened, ids := range map[int][]int64{0: v.Viewed, 1: v.Opened} {
			for _, id := range ids {
				if _, err := tx.db.Exec(`INSERT INTO task_views (task_id, opened) SELECT id, ? FROM tasks WHERE id=?
					ON CONFLICT(task_id) DO UPDATE SET opened=MAX(opened, excluded.opened)`, opened, id); err != nil {
					return err
				}
			}
		}
		if v.Baseline <= 0 {
			return nil
		}
		_, err := tx.db.Exec(`INSERT INTO task_view_baseline (id, at) VALUES (1, ?)
			ON CONFLICT(id) DO UPDATE SET at=MIN(at, excluded.at)`, v.Baseline)
		return err
	})
}

// TaskViews returns the newest marks, oldest task first. An opened task counts as viewed too.
func (s *Store) TaskViews() (model.TaskViews, error) {
	v := model.TaskViews{Viewed: []int64{}, Opened: []int64{}}
	if err := s.db.QueryRow(`SELECT COALESCE(MIN(at), 0) FROM task_view_baseline`).Scan(&v.Baseline); err != nil {
		return v, err
	}
	rows, err := s.db.Query(`SELECT task_id, opened FROM
		(SELECT task_id, opened FROM task_views ORDER BY task_id DESC LIMIT ?) ORDER BY task_id`, taskViewLimit)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var opened bool
		if err := rows.Scan(&id, &opened); err != nil {
			return v, err
		}
		v.Viewed = append(v.Viewed, id)
		if opened {
			v.Opened = append(v.Opened, id)
		}
	}
	return v, rows.Err()
}
```

Change `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -109,6 +109,9 @@ func (s *Store) migrateTasks() error {
 	if _, err := s.db.Exec(requestKeySchema); err != nil {
 		return fmt.Errorf("request key schema: %w", err)
 	}
+	if _, err := s.db.Exec(taskViewSchema); err != nil {
+		return err
+	}
 	if _, err := s.db.Exec(holdSchema); err != nil {
 		return fmt.Errorf("hold schema: %w", err)
 	}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/api/ -run '^(TestTaskViewsMergeAcrossDevices)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/api.go internal/api/task_views.go internal/api/task_views_test.go internal/model/model.go internal/store/task_views.go internal/store/tasks.go
git commit -m "Keep on the server which done tasks were seen"
```

### Task 2: Share which done tasks were seen between devices

D1, app. The marks stay in `UserDefaults` as well, so the list looks right before the first fetch and with an older server, which answers 404.

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift:100-105`
- Modify: `ios/Sources/Claudio/InboxStore.swift:80-85, 105-116, 121-126, 133-138, 382-387, 542-547`
- Modify: `ios/Sources/ClaudioCore/CompletedRowState.swift:3-9, 33-40`
- Modify: `ios/Sources/ClaudioCore/Models.swift:73-78, 87-93, 100-105`
- Modify: `ios/Sources/ClaudioCore/SeenTasks.swift:1-7`
- Create: `ios/Sources/ClaudioCore/TaskViews.swift`
- Test: `ios/Tests/ClaudioCoreTests/TaskViewsTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/TaskViewsTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Test func aTaskReadOnTheMacIsReadOnThePhone() {
    let phone = TaskViews(viewed: [1, 2], opened: [1], baseline: 200)
    let server = TaskViews(viewed: [2, 3], opened: [3], baseline: 100)
    #expect(phone.merging(server) == TaskViews(viewed: [1, 2, 3], opened: [1, 3], baseline: 100))
}

/// Marks made offline, and the ones from before the server kept any.
@Test func onlyWhatTheServerLacksIsSent() {
    let phone = TaskViews(viewed: [1, 2], opened: [1], baseline: 200)
    #expect(phone.missing(from: TaskViews()) == phone)
    #expect(phone.missing(from: TaskViews(viewed: [1, 2], opened: [1], baseline: 100)).isEmpty)
    #expect(phone.missing(from: TaskViews(viewed: [1], baseline: 200)) == TaskViews(viewed: [2], opened: [1]))
}

/// Marks older than the server's page would otherwise be sent on every connection.
@Test func marksOlderThanTheServersPageAreNotSent() {
    let full = TaskViews(viewed: Array(1001...3000))
    #expect(TaskViews(viewed: [5, 3001]).missing(from: full).viewed == [3001])
}

@Test func theViewEventDecodes() throws {
    let e = try JSON.decoder.decode(ServerEvent.self, from: Data(#"{"type":"task_views.updated","task_views":{"viewed":[4],"opened":[]}}"#.utf8))
    #expect(e.taskViews == TaskViews(viewed: [4]))
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aTaskReadOnTheMacIsReadOnThePhone|onlyWhatTheServerLacksIsSent|marksOlderThanTheServersPageAreNotSent|theViewEventDecodes')
```

Expected: FAIL. The output includes:

```text
ios/Tests/ClaudioCoreTests/TaskViewsTests.swift:6:17: error: cannot find 'TaskViews' in scope
ios/Tests/ClaudioCoreTests/TaskViewsTests.swift:7:18: error: cannot find 'TaskViews' in scope
```


- [ ] **Step 3: Implement**

Change `ios/Sources/Claudio/APIClient.swift`:

```diff
diff --git a/ios/Sources/Claudio/APIClient.swift b/ios/Sources/Claudio/APIClient.swift
--- a/ios/Sources/Claudio/APIClient.swift
+++ b/ios/Sources/Claudio/APIClient.swift
@@ -100,6 +100,23 @@ struct APIClient: Sendable {
         return try JSON.decoder.decode([ClaudioTask].self, from: data)
     }
 
+    /// The done tasks seen on any device; nil from a server that does not keep them.
+    func taskViews() async throws -> TaskViews? {
+        let (data, response) = try await URLSession.shared.data(from: baseURL.appending(path: "api/task-views"))
+        if (response as? HTTPURLResponse)?.statusCode == 404 { return nil }
+        try check(response, data)
+        return try JSON.decoder.decode(TaskViews.self, from: data)
+    }
+
+    func addTaskViews(_ views: TaskViews) async throws {
+        var req = URLRequest(url: baseURL.appending(path: "api/task-views"))
+        req.httpMethod = "POST"
+        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
+        req.httpBody = try JSON.encoder.encode(views)
+        let (data, response) = try await send(req)
+        try check(response, data)
+    }
+
     /// One task in any status, also cancelled; an APIError with status 404 when it was deleted.
     func task(_ id: Int64) async throws -> ClaudioTask {
         let (data, response) = try await URLSession.shared.data(from: baseURL.appending(path: "api/tasks/\(id)"))
```

Change `ios/Sources/Claudio/InboxStore.swift`:

```diff
diff --git a/ios/Sources/Claudio/InboxStore.swift b/ios/Sources/Claudio/InboxStore.swift
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -80,6 +80,8 @@ final class InboxStore {
     @ObservationIgnored private var seenOrder: [Int64] = []
     /// viewedTaskIDs oldest first, as stored in UserDefaults.
     @ObservationIgnored private var viewedOrder: [Int64] = []
+    /// Rows viewed since the last flush, for the server.
+    @ObservationIgnored private var viewedUnsent: [Int64] = []
     /// The pending UserDefaults write of viewedOrder; rows scrolled past in a burst share one.
     @ObservationIgnored private var viewedFlush: Task<Void, Never>?
     @ObservationIgnored private var graphGen: [String: UInt64] = [:]
@@ -105,12 +107,45 @@ final class InboxStore {
         }
     }
 
-    /// Remembers that the user opened this done task's details, on this phone only.
+    /// This device's marks, as the server takes them.
+    private var views: TaskViews {
+        TaskViews(viewed: viewedOrder, opened: seenOrder,
+                  baseline: completedStatesBaseline.map { Int64($0.timeIntervalSince1970) })
+    }
+
+    /// Adds the marks other devices made, and keeps them for the next launch.
+    private func merge(_ others: TaskViews) {
+        let merged = views.merging(others)
+        guard merged != views else { return }
+        viewedOrder = merged.viewed
+        viewedTaskIDs = Set(viewedOrder)
+        seenOrder = merged.opened
+        seenTaskIDs = Set(seenOrder)
+        let defaults = UserDefaults.standard
+        defaults.set(ViewedTasks.encode(viewedOrder), forKey: ViewedTasks.storageKey)
+        defaults.set(SeenTasks.encode(seenOrder), forKey: SeenTasks.storageKey)
+        if let baseline = merged.baseline {
+            let date = Date(timeIntervalSince1970: TimeInterval(baseline))
+            completedStatesBaseline = date
+            defaults.set(ViewedTasks.encodeBaseline(date), forKey: ViewedTasks.baselineKey)
+        }
+    }
+
+    /// Merges both ways with the server. A failure waits for the next connection.
+    private func syncViews() async {
+        guard let server = try? await client.taskViews() else { return }
+        merge(server)
+        let missing = views.missing(from: server)
+        if !missing.isEmpty { try? await client.addTaskViews(missing) }
+    }
+
+    /// Remembers that the user opened this done task's details.
     func markSeen(_ id: Int64) {
         guard seenOrder.last != id else { return }
         seenOrder = SeenTasks.marking(id, in: seenOrder)
         seenTaskIDs = Set(seenOrder)
         UserDefaults.standard.set(SeenTasks.encode(seenOrder), forKey: SeenTasks.storageKey)
+        Task { try? await client.addTaskViews(TaskViews(opened: [id])) }
     }
 
     func isSeen(_ id: Int64) -> Bool { SeenTasks.isSeen(id, in: seenTaskIDs) }
@@ -121,6 +156,7 @@ final class InboxStore {
         guard !viewedTaskIDs.contains(id) else { return }
         viewedOrder = ViewedTasks.marking(id, in: viewedOrder)
         viewedTaskIDs = Set(viewedOrder)
+        viewedUnsent.append(id)
         guard viewedFlush == nil else { return }
         viewedFlush = Task { [weak self] in
             try? await Task.sleep(for: .seconds(2))
@@ -133,6 +169,10 @@ final class InboxStore {
         viewedFlush?.cancel()
         viewedFlush = nil
         UserDefaults.standard.set(ViewedTasks.encode(viewedOrder), forKey: ViewedTasks.storageKey)
+        guard !viewedUnsent.isEmpty else { return }
+        let ids = viewedUnsent
+        viewedUnsent = []
+        Task { try? await client.addTaskViews(TaskViews(viewed: ids)) }
     }
 
     /// The Completed row state of a done task: unseen, unopened or opened.
@@ -382,6 +422,7 @@ final class InboxStore {
                 try await refresh()
                 guard !Task.isCancelled else { return }
                 connected = true
+                await syncViews()
                 // Its rows may have been deleted or renamed meanwhile.
                 if completedSearch.isActive { await reloadCompletedSearch() }
                 return
@@ -542,6 +583,7 @@ final class InboxStore {
         } else if let q = event.question {
             receive(.question(q))
         }
+        if let v = event.taskViews { merge(v) }
         if let t = event.task {
             if loadedTasks[t.id] != nil { loadedTasks[t.id] = event.type == "task.deleted" ? nil : t }
             completed = CompletedPaging.apply(event: t, deleted: event.type == "task.deleted", to: completed)
```

Change `ios/Sources/ClaudioCore/CompletedRowState.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/CompletedRowState.swift b/ios/Sources/ClaudioCore/CompletedRowState.swift
--- a/ios/Sources/ClaudioCore/CompletedRowState.swift
+++ b/ios/Sources/ClaudioCore/CompletedRowState.swift
@@ -3,7 +3,7 @@ import Foundation
 /// How a completed task row reads in the Completed list:
 /// - `unseen`: never on screen long enough to count; the row shows an accent dot.
 /// - `unopened`: was in view but its details were never opened; drawn as a plain row.
-/// - `opened`: details opened on this phone; drawn a little muted.
+/// - `opened`: details opened on any device; drawn a little muted.
 public enum CompletedRowState: Equatable, Sendable {
     case unseen, unopened, opened
 
@@ -33,8 +33,8 @@ public enum CompletedRowState: Equatable, Sendable {
     }
 }
 
-/// The completed tasks whose rows have been on screen long enough to count as seen, kept on
-/// this phone only (UserDefaults) in the same oldest-first, capped form as `SeenTasks`.
+/// The completed tasks whose rows have been on screen long enough to count as seen, kept in
+/// UserDefaults and shared through TaskViews, in the same oldest-first, capped form as `SeenTasks`.
 public enum ViewedTasks {
     /// The UserDefaults key holding the encoded ids.
     public static let storageKey = "viewedCompletedTaskIDs"
```

Change `ios/Sources/ClaudioCore/Models.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/Models.swift b/ios/Sources/ClaudioCore/Models.swift
--- a/ios/Sources/ClaudioCore/Models.swift
+++ b/ios/Sources/ClaudioCore/Models.swift
@@ -73,6 +73,8 @@ public struct ServerEvent: Codable, Sendable {
     public var settings: ModelSettings?
     public var availableModels: AvailableModels?
     public var agentSettings: AgentSettings?
+    /// Set on task_views.updated: done tasks just seen on some device.
+    public var taskViews: TaskViews?
     /// Set on app.version: the latest published iOS version. Repeated on every heartbeat.
     public var iosVersion: String?
 
@@ -87,7 +89,8 @@ public struct ServerEvent: Codable, Sendable {
         iosVersion: String? = nil,
         settings: ModelSettings? = nil,
         availableModels: AvailableModels? = nil,
-        agentSettings: AgentSettings? = nil
+        agentSettings: AgentSettings? = nil,
+        taskViews: TaskViews? = nil
     ) {
         self.type = type
         self.question = question
@@ -100,6 +103,7 @@ public struct ServerEvent: Codable, Sendable {
         self.settings = settings
         self.availableModels = availableModels
         self.agentSettings = agentSettings
+        self.taskViews = taskViews
     }
 }
 
```

Change `ios/Sources/ClaudioCore/SeenTasks.swift`:

```diff
diff --git a/ios/Sources/ClaudioCore/SeenTasks.swift b/ios/Sources/ClaudioCore/SeenTasks.swift
--- a/ios/Sources/ClaudioCore/SeenTasks.swift
+++ b/ios/Sources/ClaudioCore/SeenTasks.swift
@@ -1,7 +1,7 @@
 import Foundation
 
-/// The completed tasks the user has opened on this phone, so the Completed list can draw
-/// them a little muted. Kept only on the device (UserDefaults), oldest first, capped so the
+/// The completed tasks the user has opened, on this device or another (TaskViews), so the Completed list can draw
+/// them a little muted. Kept in UserDefaults, oldest first, capped so the
 /// list cannot grow forever.
 public enum SeenTasks {
     /// The UserDefaults key holding the encoded ids.
```

Create `ios/Sources/ClaudioCore/TaskViews.swift`:

```swift
import Foundation

/// Which done tasks the user has seen, on any device (GET and POST /api/task-views). Marks are
/// only ever added, so a device merges what it gets and sends what the server lacks.
public struct TaskViews: Codable, Equatable, Sendable {
    /// Task ids whose row was on screen, and whose details were opened; oldest first.
    public var viewed: [Int64]
    public var opened: [Int64]
    /// Unix seconds; tasks completed before it start as viewed. The earliest device's wins.
    public var baseline: Int64?

    public init(viewed: [Int64] = [], opened: [Int64] = [], baseline: Int64? = nil) {
        self.viewed = viewed
        self.opened = opened
        self.baseline = baseline
    }

    public var isEmpty: Bool { viewed.isEmpty && opened.isEmpty && baseline == nil }

    /// These marks with `other`'s added, each list capped like SeenTasks.
    public func merging(_ other: TaskViews) -> TaskViews {
        func union(_ a: [Int64], _ b: [Int64]) -> [Int64] {
            let have = Set(a)
            return Array((a + b.filter { !have.contains($0) }).suffix(SeenTasks.defaultCap))
        }
        return TaskViews(viewed: union(viewed, other.viewed), opened: union(opened, other.opened),
                         baseline: [baseline, other.baseline].compactMap(\.self).min())
    }

    /// What `server` does not have yet, also marks made offline or before the server kept any.
    /// Only the newest ones: the server returns no more than that.
    public func missing(from server: TaskViews) -> TaskViews {
        let viewed = Set(server.viewed), opened = Set(server.opened)
        let oldest = server.viewed.count >= SeenTasks.defaultCap ? server.viewed.min() ?? 0 : 0
        return TaskViews(
            viewed: self.viewed.filter { $0 > oldest && !viewed.contains($0) },
            opened: self.opened.filter { $0 > oldest && !opened.contains($0) },
            baseline: baseline.flatMap { mine in mine < (server.baseline ?? .max) ? mine : nil }
        )
    }
}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
(. ~/.local/share/swiftly/env.sh; cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'aTaskReadOnTheMacIsReadOnThePhone|onlyWhatTheServerLacksIsSent|marksOlderThanTheServersPageAreNotSent|theViewEventDecodes')
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
(cd ios && . ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-macos-build
```

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/InboxStore.swift ios/Sources/ClaudioCore/CompletedRowState.swift ios/Sources/ClaudioCore/Models.swift ios/Sources/ClaudioCore/SeenTasks.swift ios/Sources/ClaudioCore/TaskViews.swift ios/Tests/ClaudioCoreTests/TaskViewsTests.swift
git commit -m "Share which done tasks were seen between devices"
```

## Done when

- A task opened on the Mac is muted on the phone within seconds.
- Marks made offline arrive after reconnecting.
- `.claudio/check` passes.
- `cd ios && ./build.sh` builds the iPhone app on the PC (the macOS check skips `#if os(iOS)` code).
