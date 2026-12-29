# Mark All Completed Tasks as Read Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the user mark all unseen completed tasks as read (`.unopened`) in one action from the Completed filter menu (iPhone and Mac) or Mac sidebar right-click menu—clearing the badge and `NEW` divider immediately, handling >2,000-task backlogs without eviction bugs via a monotonic `viewedBefore` watermark, and syncing across devices.

**Architecture:** Extend the Go server (`internal/model`, `internal/store`, `internal/api`) and Swift core models (`SeenTasks`, `CompletedRowState`, `ViewedTasks`, `TaskViews`) with a monotonic-maximum `viewedBefore` (`viewed_before`) watermark and an $O(|ids| + |newIDs|)$ batch `marking` helper so large backlogs stay within the 2,000-ID wire and storage cap. Wire `InboxStore` to persist and sync `completedViewedBefore` per server, guard in-flight dwell timers against watermarked rows, expose `markAllCompletedViewed()` and `markAllViewedGen`, and hook up `CompletedTasksView.filterMenu`, `CompletedTasksView`'s divider reset, and `MacSidebar`'s right-click context menu.

**Tech Stack:** Go 1.24 + SQLite (`internal/model`, `internal/store`, `internal/api`), Swift 6.0 + Swift Testing (`ClaudioCore`), SwiftUI (iOS 18 / macOS 15, `Claudio`), `xtool` (`ios/build.sh`), SwiftPM Darwin cross-check (`scripts/check-macos-build`).

**Spec:** `docs/superpowers/specs/2026-12-29-mark-all-read-design.md`

---

## Verified Claims on Current `main` & Guardrails

Checked against `main` (`b28d4ee`) before planning:

- **`internal/model/model.go` (lines 100–106):** `TaskViews` has `Viewed []int64`, `Opened []int64`, and `Baseline int64` (`json:"baseline,omitempty"`). No `ViewedBefore` field yet.
- **`internal/store/task_views.go` (lines 7–66):** `taskViewSchema` defines `task_views` and `task_view_baseline` (applied via `s.db.Exec(taskViewSchema)` in `internal/store/tasks.go:117`). `taskViewLimit = 2000`. Note: `AddTaskViews` currently returns early on `if v.Baseline <= 0 { return nil }` (lines 33–35); `Baseline` and `ViewedBefore` upserts must be handled independently so a request carrying only `ViewedBefore` (with `Baseline == 0`) still persists the watermark.
- **`internal/api/task_views.go` (lines 19–46):** `maxTaskViewIDs = 2000`. `addTaskViews` rejects `len(v.Viewed) > 2000 || len(v.Opened) > 2000` with `400 "too many task ids"`, normalizes nil slices to `[]int64{}`, clamps `v.Baseline = max(v.Baseline, 0)`, calls `s.Store.AddTaskViews(v)`, and publishes `task_views.updated` over the WebSocket hub (`s.Hub.Publish(...)` — note the spec casually says "SSE", while the server actually uses WebSockets at `/ws`).
- **`ios/Sources/ClaudioCore/SeenTasks.swift` (lines 1–46):** Only single-ID `marking(_ id: Int64, in ids: [Int64], cap: Int = defaultCap)` exists; `decode` already demonstrates the walk-newest-first deduplication + cap pattern.
- **`ios/Sources/ClaudioCore/CompletedRowState.swift` (lines 1–118):**
  - `CompletedRowState.of(opened:viewed:baseline:completedAt:)` and `CompletedRowState.unseenCount(in:opened:viewed:baseline:)` have no `viewedBefore` parameter yet, and `unseenTasks` does not exist yet.
  - `ViewedTasks` defines `storageKey`, `baselineKey`, `dwell`, `defaultCap`, single-ID `marking`, `encode`, `decode`, `baseline(stored:now:)`, and `encodeBaseline(_:)`. No `viewedBeforeKey`, `viewedBefore(stored:)`, or batch `marking` yet.
- **`ios/Sources/ClaudioCore/PerServerKey.swift` (lines 15–28):** `adoptSeenMarks` migrates legacy unkeyed `SeenTasks.storageKey`, `ViewedTasks.storageKey`, and `ViewedTasks.baselineKey`. Leave `adoptSeenMarks` unchanged; `ViewedTasks.viewedBeforeKey` is a new key stored only under `PerServerKey.of(...)`.
- **`ios/Sources/ClaudioCore/TaskViews.swift` (lines 1–41):** `TaskViews` has `viewed`, `opened`, `baseline`, `isEmpty`, `merging(_:)`, and `missing(from:)`. `JSON.decoder` / `JSON.encoder` in `ios/Sources/ClaudioCore/Models.swift` use `.convertFromSnakeCase` / `.convertToSnakeCase`, so `viewedBefore` maps automatically to `viewed_before`.
- **`ios/Sources/ClaudioCore/CompletedNewDivider.swift` (lines 1–142):** `CompletedDividerVisit.begin()` resets `wasNew`, `line`, and `settled` and increments `number`. No code change is needed in `CompletedNewDivider.swift`; only a regression test in `CompletedNewDividerTests.swift`.
- **`ios/Sources/Claudio/InboxStore.swift`:**
  - `loadSeenMarks()` (lines 181–194) loads `seenOrder`, `viewedOrder`, and `completedStatesBaseline` per server; called in `init` and `serverURL.didSet`.
  - `views` (lines 197–200), `merge(_:)` (lines 203–218), `syncViews()` (lines 221–229), `markViewed(_:)` (lines 249–261), `flushViewed()` (lines 264–271), `saveViewed(server:)` (lines 274–279), `completedRowState(_:)` (lines 281–289), and `unseenCompletedCount` (lines 368–375) all match the spec.
  - `markViewed` has exactly one call site in the repo (`ios/Sources/Claudio/InboxView.swift:1069`), so changing `markViewed(_ task: ClaudioTask)` to guard `completedRowState(task) == .unseen` cleanly handles both `viewedTaskIDs` and `completedViewedBefore`.
- **`ios/Sources/Claudio/InboxView.swift`:**
  - `CompletedTasksView` (lines 845–1128) wires `divider.begin()` on `visit` and `store.completed.loaded` (lines 960–967), renders `filterMenu` in `.topBarLeading` (iOS) / `.navigation` (macOS) (lines 982–988, 1018–1035), and calls `store.markViewed(task.id)` inside `itemRow` (line 1069).
- **`ios/Sources/Claudio/Mac/MacSidebar.swift` (lines 1–53):** `Section("Tasks")` loops `ForEach(TasksSubtab.allCases)` with `.badge(badgeText(for: subtab).map { Text($0) })` and `.tag(SidebarItem(subtab))`. `MacRootView` renders `MacSidebar` and `CompletedTasksView` as sibling columns in `NavigationSplitView`.
- **Settled decisions (not up for change):**
  - Placement: inside `CompletedTasksView.filterMenu` (+ `MacSidebar` right-click context menu on `Completed`). No new toolbar button or top banner.
  - Row state: mark unseen done tasks as `.unopened` (not `.opened`); `seenTaskIDs` (`SeenTasks`) is never modified.

### How to Verify App-Target Files (`ios/Sources/Claudio/...`)

`cd ios && CLAUDIO_CORE_ONLY=1 swift test` (with `source ~/.local/share/swiftly/env.sh`) compiles and runs only `ClaudioCore` and `ClaudioCoreTests`; it excludes `ios/Sources/Claudio/...`. Per `ios/README.md`:

- **On this Linux PC (can be run here):**
  1. `scripts/check-macos-build` (also run automatically by `.claudio/check`): type-checks `ClaudioCore` and the entire SwiftUI `Claudio` module (`InboxStore.swift`, `InboxView.swift`, `Mac/MacSidebar.swift`) against xtool's Darwin macOS SDK (`arm64-apple-macosx`). Does not link, sign, or bundle.
  2. `ios/build.sh` (`xtool dev build`): compiles and builds the iOS app target (`xtool/Claudio.app`) on Linux, verifying `#if os(iOS)` / `#if canImport(UIKit)` paths in `InboxStore.swift` and `InboxView.swift`.
- **Cannot be run on this Linux PC (requires a Mac such as `immunemac` and/or an iPhone):**
  - Linking/signing/bundling `ClaudioMac` via Xcode (`cd ios && xcodegen && xcodebuild -project Claudio.xcodeproj -scheme ClaudioMac -configuration Debug build`, or `./deploy-mac`) and `./deploy` for iOS.
  - Runtime/interactive SwiftUI verification (opening the Completed filter menu on iPhone/Mac, right-clicking `Completed` in `MacSidebar`, visually confirming the badge and `NEW` divider clear in the same frame while row opacity stays `1.0` and deploy wash stays `.full`, and testing live WebSocket sync between two running devices).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/model/model.go` | Modify | Add `ViewedBefore int64` (`json:"viewed_before,omitempty"`) to `TaskViews` |
| `internal/store/task_views.go` | Modify | Add `task_view_watermark` table; upsert `MAX(at, excluded.at)` in `AddTaskViews`; read `COALESCE(MAX(at), 0)` in `TaskViews` |
| `internal/api/task_views.go` | Modify | Clamp `v.ViewedBefore = max(v.ViewedBefore, 0)` in `addTaskViews` before persisting and broadcasting |
| `internal/api/task_views_test.go` | Modify | Test `viewed_before` persistence, monotonic `MAX`, WebSocket event broadcast, negative clamping, and 2,000 vs 2,001 ID limits |
| `ios/Sources/ClaudioCore/SeenTasks.swift` | Modify | Add $O(\|ids\| + \|newIDs\|)$ batch `marking(_ newIDs: [Int64], in ids: [Int64], cap: Int)` |
| `ios/Tests/ClaudioCoreTests/SeenTasksTests.swift` | Modify | Unit tests for batch `SeenTasks.marking(_:in:cap:)` |
| `ios/Sources/ClaudioCore/CompletedRowState.swift` | Modify | Add `viewedBefore` to `CompletedRowState.of` & `unseenCount`, add `unseenTasks(...)`, add `ViewedTasks.viewedBeforeKey`, `ViewedTasks.viewedBefore(stored:)`, and batch `ViewedTasks.marking(_:in:cap:)` |
| `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift` | Modify | Unit tests for `viewedBefore`, `unseenTasks`, >2,000 backlog + eviction behavior, batch `ViewedTasks.marking`, and `ViewedTasks.viewedBefore(stored:)` |
| `ios/Sources/ClaudioCore/TaskViews.swift` | Modify | Add `viewedBefore: Int64?` to `TaskViews`, `isEmpty`, `merging(_:)`, and `missing(from:)` |
| `ios/Tests/ClaudioCoreTests/TaskViewsTests.swift` | Modify | Unit tests for `viewedBefore` in `merging`, `missing`, `isEmpty`, and `ServerEvent` decoding |
| `ios/Tests/ClaudioCoreTests/CompletedNewDividerTests.swift` | Modify | Regression test confirming `visit.begin()` after marking all unseen viewed clears the divider immediately in flat and grouped lists |
| `ios/Sources/Claudio/InboxStore.swift` | Modify | Persist/load `completedViewedBefore` per server, add `markAllViewedGen`, implement `markAllCompletedViewed()`, guard `markViewed(_ task:)`, update `views`, `merge(_:)`, `completedRowState(_:)`, `unseenCompletedCount` |
| `ios/Sources/Claudio/InboxView.swift` | Modify | Pass `task` to `store.markViewed(task)`, add conditional `Divider()` + `"Mark all as read"` button in `CompletedTasksView.filterMenu`, reset `divider.begin()` on `store.markAllViewedGen` |
| `ios/Sources/Claudio/Mac/MacSidebar.swift` | Modify | Add conditional `.contextMenu` with `"Mark all as read"` on the `Completed` sidebar row |

---

### Task 1: Server `viewed_before` watermark (`model`, `store`, `api`)

**Files:**
- Modify: `internal/model/model.go:100-106`
- Modify: `internal/store/task_views.go:7-66`
- Modify: `internal/api/task_views.go:22-46`
- Test: `internal/api/task_views_test.go`

**Interfaces:**
- Produces `model.TaskViews.ViewedBefore int64` serialized as `viewed_before` (`omitempty`).
- Produces SQLite single-row table `task_view_watermark(id INTEGER PRIMARY KEY CHECK (id = 1), at INTEGER NOT NULL)` persisted via `MAX` in `Store.AddTaskViews` and read via `COALESCE(MAX(at), 0)` in `Store.TaskViews`.
- `POST /api/task-views` clamps negative `viewed_before` to `0`, persists it, and publishes it in `task_views.updated`.

- [ ] **Step 1: Write the failing Go tests**

Append two test functions to `internal/api/task_views_test.go`:

```go
// viewed_before advances monotonically (MAX), persists across GET, and broadcasts on task_views.updated.
func TestTaskViewsViewedBeforeWatermark(t *testing.T) {
	e := newReviewEnv(t)
	task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	events := e.events()
	// First post has Baseline == 0 to verify ViewedBefore still persists when Baseline is omitted.
	posts := []model.TaskViews{
		{Viewed: []int64{task.ID}, ViewedBefore: 500},
		{ViewedBefore: 800},
		{ViewedBefore: 600}, // older than 800: must not overwrite
	}
	for _, v := range posts {
		if code := e.call(t, "POST", "/api/task-views", v, nil); code != 204 {
			t.Fatalf("post %+v: %d", v, code)
		}
	}
	var got model.TaskViews
	if code := e.call(t, "GET", "/api/task-views", nil, &got); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if !slices.Equal(got.Viewed, []int64{task.ID}) || got.ViewedBefore != 800 {
		t.Fatalf("got %+v, want viewed=[%d] viewed_before=800", got, task.ID)
	}
	evs := events()
	if len(evs) != 3 {
		t.Fatalf("events: %+v", evs)
	}
	wantWatermarks := []int64{500, 800, 600}
	for i, want := range wantWatermarks {
		if evs[i].Type != "task_views.updated" || evs[i].TaskViews == nil || evs[i].TaskViews.ViewedBefore != want {
			t.Fatalf("event %d: %+v, want viewed_before=%d", i, evs[i], want)
		}
	}
}

// Negative viewed_before is clamped to 0, and the 2000-ID cap still holds alongside viewed_before.
func TestTaskViewsViewedBeforeClampAndCap(t *testing.T) {
	e := newReviewEnv(t)
	events := e.events()
	if code := e.call(t, "POST", "/api/task-views", map[string]any{"viewed": []int64{4}, "viewed_before": -42}, nil); code != 204 {
		t.Fatalf("negative post: %d", code)
	}
	var got model.TaskViews
	if code := e.call(t, "GET", "/api/task-views", nil, &got); code != 200 {
		t.Fatalf("get after negative: %d", code)
	}
	if got.ViewedBefore != 0 {
		t.Fatalf("negative viewed_before stored as %d, want 0", got.ViewedBefore)
	}

	many := make([]int64, 2001)
	if code := e.call(t, "POST", "/api/task-views", model.TaskViews{Viewed: many[:2000], ViewedBefore: 1234}, nil); code != 204 {
		t.Fatalf("2000 viewed + viewed_before: %d", code)
	}
	if code := e.call(t, "POST", "/api/task-views", model.TaskViews{Viewed: many, ViewedBefore: 9999}, nil); code != 400 {
		t.Fatalf("2001 viewed + viewed_before: %d, want 400", code)
	}
	if code := e.call(t, "GET", "/api/task-views", nil, &got); code != 200 {
		t.Fatalf("get after cap: %d", code)
	}
	if got.ViewedBefore != 1234 {
		t.Fatalf("got viewed_before=%d, want 1234", got.ViewedBefore)
	}
	evs := events()
	if len(evs) != 2 || evs[0].TaskViews.ViewedBefore != 0 || evs[1].TaskViews.ViewedBefore != 1234 {
		t.Fatalf("events: %+v", evs)
	}
}
```

- [ ] **Step 2: Run the new Go tests to verify they fail**

Run:
```bash
go test -race -run "TestTaskViewsViewedBefore" ./internal/api/...
```

Expected: FAIL to compile with `unknown field ViewedBefore in struct literal of type model.TaskViews`.

- [ ] **Step 3: Implement `ViewedBefore` in `model`, `store`, and `api`**

In `internal/model/model.go` (lines 100–106), update `TaskViews`:

```go
// TaskViews are the done tasks the user has seen, on any device (GET and POST /api/task-views).
type TaskViews struct {
	Viewed []int64 `json:"viewed"` // the row was on screen
	Opened []int64 `json:"opened"` // the details were opened
	// Baseline is when the user began using these marks (unix seconds): older tasks count as viewed.
	Baseline int64 `json:"baseline,omitempty"`
	// ViewedBefore is a monotonic watermark set by "Mark all as read" (unix seconds): tasks
	// completed at or before it count as viewed even if evicted past the ID cap.
	ViewedBefore int64 `json:"viewed_before,omitempty"`
}
```

In `internal/store/task_views.go`, replace the file contents with:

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
CREATE TABLE IF NOT EXISTS task_view_watermark (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	at INTEGER NOT NULL -- unix seconds
);
`

// taskViewLimit is how many of the newest marks are returned; the app keeps as many.
const taskViewLimit = 2000

// AddTaskViews records v on top of what is known. Tasks that no longer exist are skipped, the
// earliest baseline wins, and the latest viewed_before watermark wins.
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
		if v.Baseline > 0 {
			if _, err := tx.db.Exec(`INSERT INTO task_view_baseline (id, at) VALUES (1, ?)
				ON CONFLICT(id) DO UPDATE SET at=MIN(at, excluded.at)`, v.Baseline); err != nil {
				return err
			}
		}
		if v.ViewedBefore > 0 {
			if _, err := tx.db.Exec(`INSERT INTO task_view_watermark (id, at) VALUES (1, ?)
				ON CONFLICT(id) DO UPDATE SET at=MAX(at, excluded.at)`, v.ViewedBefore); err != nil {
				return err
			}
		}
		return nil
	})
}

// TaskViews returns the newest marks, oldest task first. An opened task counts as viewed too.
func (s *Store) TaskViews() (model.TaskViews, error) {
	v := model.TaskViews{Viewed: []int64{}, Opened: []int64{}}
	if err := s.db.QueryRow(`SELECT COALESCE(MIN(at), 0) FROM task_view_baseline`).Scan(&v.Baseline); err != nil {
		return v, err
	}
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(at), 0) FROM task_view_watermark`).Scan(&v.ViewedBefore); err != nil {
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

In `internal/api/task_views.go` (lines 38–42), clamp `v.ViewedBefore` right after `v.Baseline`:

```go
	v.Baseline = max(v.Baseline, 0)
	v.ViewedBefore = max(v.ViewedBefore, 0)
	if err := s.Store.AddTaskViews(v); err != nil {
```

- [ ] **Step 4: Run Go tests and vet to verify they pass**

Run:
```bash
go vet ./... && go test -race ./internal/api/... ./internal/store/...
```

Expected: PASS (all existing `TestTaskViews*` tests and both new `TestTaskViewsViewedBefore*` tests pass with `-race`).

- [ ] **Step 5: Commit**

```bash
git add internal/model/model.go internal/store/task_views.go internal/api/task_views.go internal/api/task_views_test.go
git commit -m "feat(api): persist and broadcast task_views viewed_before watermark"
```

---

### Task 2: Batch `marking(_:in:cap:)` and `ViewedTasks.viewedBefore` helpers (`ClaudioCore`)

**Files:**
- Modify: `ios/Sources/ClaudioCore/SeenTasks.swift`
- Modify: `ios/Sources/ClaudioCore/CompletedRowState.swift`
- Test: `ios/Tests/ClaudioCoreTests/SeenTasksTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift`

**Interfaces:**
- Produces `SeenTasks.marking(_ newIDs: [Int64], in ids: [Int64], cap: Int = defaultCap) -> [Int64]`.
- Produces `ViewedTasks.marking(_ newIDs: [Int64], in ids: [Int64], cap: Int = defaultCap) -> [Int64]`.
- Produces `ViewedTasks.viewedBeforeKey = "completedViewedBefore"` and `ViewedTasks.viewedBefore(stored: Any?) -> Date?`.

- [ ] **Step 1: Write the failing Swift tests**

Append to `ios/Tests/ClaudioCoreTests/SeenTasksTests.swift`:

```swift
@Test func batchMarkingAppendsDedupesMovesToEndAndCaps() {
    #expect(SeenTasks.marking([3, 4], in: [1, 2]) == [1, 2, 3, 4])
    #expect(SeenTasks.marking([], in: [1, 2, 3]) == [1, 2, 3])
    #expect(SeenTasks.marking([], in: [1, 2, 3], cap: 2) == [2, 3])
    #expect(SeenTasks.marking([2, 4, 2, 5], in: [1, 2, 3], cap: 4) == [3, 4, 2, 5])
    #expect(SeenTasks.marking([1, 2], in: [3, 4], cap: 0) == [])
    #expect(SeenTasks.marking([1, 2], in: [3, 4], cap: -1) == [])
    let batch = SeenTasks.marking(Array(Int64(1)...2500), in: [])
    #expect(batch.count == SeenTasks.defaultCap)
    #expect(batch.first == 501)
    #expect(batch.last == 2500)
}
```

Append to `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift`:

```swift
@Test func viewedTasksBatchMarkingDedupesPreservesOrderAndCaps() {
    #expect(ViewedTasks.marking([2, 4, 2, 5], in: [1, 2, 3]) == [1, 3, 4, 2, 5])
    #expect(ViewedTasks.marking([], in: [1, 2, 3]) == [1, 2, 3])
    #expect(ViewedTasks.marking([4, 5], in: [1, 2, 3], cap: 3) == [3, 4, 5])
    #expect(ViewedTasks.marking([1, 2], in: [3, 4], cap: 0) == [])
    let large = ViewedTasks.marking(Array(Int64(1)...2500), in: [])
    #expect(large.count == ViewedTasks.defaultCap)
    #expect(large.first == 501)
    #expect(large.last == 2500)
}

@Test func viewedBeforeKeyAndStorageRoundTrip() {
    #expect(ViewedTasks.viewedBeforeKey == "completedViewedBefore")
    #expect(ViewedTasks.viewedBeforeKey != ViewedTasks.storageKey)
    #expect(ViewedTasks.viewedBeforeKey != ViewedTasks.baselineKey)

    let encoded = ViewedTasks.encodeBaseline(base)
    #expect(ViewedTasks.viewedBefore(stored: encoded) == base)
    #expect(ViewedTasks.viewedBefore(stored: nil) == nil)
    #expect(ViewedTasks.viewedBefore(stored: 0.0) == nil)
    #expect(ViewedTasks.viewedBefore(stored: -10.0) == nil)
    #expect(ViewedTasks.viewedBefore(stored: Double.nan) == nil)
    #expect(ViewedTasks.viewedBefore(stored: Double.infinity) == nil)
    #expect(ViewedTasks.viewedBefore(stored: "junk") == nil)
}
```

- [ ] **Step 2: Run the new tests to verify they fail**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter "batchMarking|viewedTasksBatchMarking|viewedBeforeKey"
```

Expected: FAIL to compile (`cannot convert value of type '[Int64]' to expected argument type 'Int64'` and `type 'ViewedTasks' has no member 'viewedBeforeKey'`).

- [ ] **Step 3: Implement batch `marking` and `ViewedTasks.viewedBefore` helpers**

In `ios/Sources/ClaudioCore/SeenTasks.swift`, right after single-ID `marking(_ id:in:cap:)` (lines 18–24), add:

```swift
    /// Appends `newIDs` in order (oldest first) in O(|ids| + |newIDs|), moving any duplicate
    /// to its latest position in `newIDs`, then trims from the front to `max(cap, 0)`.
    public static func marking(_ newIDs: [Int64], in ids: [Int64], cap: Int = defaultCap) -> [Int64] {
        let limit = max(cap, 0)
        guard limit > 0 else { return [] }
        var kept: Set<Int64> = []
        var newestFirst: [Int64] = []
        newestFirst.reserveCapacity(min(ids.count + newIDs.count, limit))
        for id in newIDs.reversed() where newestFirst.count < limit && kept.insert(id).inserted {
            newestFirst.append(id)
        }
        for id in ids.reversed() where newestFirst.count < limit && kept.insert(id).inserted {
            newestFirst.append(id)
        }
        return newestFirst.reversed()
    }
```

In `ios/Sources/ClaudioCore/CompletedRowState.swift`, update `ViewedTasks` (lines 83–118) by adding `viewedBeforeKey`, batch `marking(_:in:cap:)`, and `viewedBefore(stored:)`:

```swift
    /// The name, per server (PerServerKey), of the stored `viewedBefore` watermark (seconds since
    /// 1970): tasks completed at or before it count as viewed even when evicted past the ID cap.
    public static let viewedBeforeKey = "completedViewedBefore"
```

```swift
    public static func marking(_ newIDs: [Int64], in ids: [Int64], cap: Int = defaultCap) -> [Int64] {
        SeenTasks.marking(newIDs, in: ids, cap: cap)
    }
```

```swift
    /// The `viewedBefore` watermark from its stored value (anything UserDefaults returned), or
    /// `nil` when unset or unreadable.
    public static func viewedBefore(stored: Any?) -> Date? {
        guard let seconds = stored as? Double, seconds.isFinite, seconds > 0 else { return nil }
        return Date(timeIntervalSince1970: seconds)
    }
```

- [ ] **Step 4: Run `ClaudioCoreTests` to verify they pass**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: PASS with 0 failures.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/SeenTasks.swift ios/Sources/ClaudioCore/CompletedRowState.swift ios/Tests/ClaudioCoreTests/SeenTasksTests.swift ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift
git commit -m "feat(core): add batch marking and ViewedTasks.viewedBefore helpers"
```

---

### Task 3: `viewedBefore` watermark & `unseenTasks` in `CompletedRowState` (`ClaudioCore`)

**Files:**
- Modify: `ios/Sources/ClaudioCore/CompletedRowState.swift:14-54`
- Test: `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift`

**Interfaces:**
- Extends `CompletedRowState.of(opened:viewed:baseline:viewedBefore:completedAt:)` with `viewedBefore: Date? = nil`.
- Produces `CompletedRowState.unseenTasks(in:opened:viewed:baseline:viewedBefore:) -> [ClaudioTask]` (filters `status == "done"` and `.unseen`, dedupes by `task.id`, sorts ascending by `task.id`).
- Extends `CompletedRowState.unseenCount(in:opened:viewed:baseline:viewedBefore:)` with `viewedBefore: Date? = nil`.

- [ ] **Step 1: Write the failing Swift tests**

Append the following tests to `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift` (inside `UnseenCompletedCountTests` or as a new `@Suite struct ViewedBeforeTests`):

```swift
@Suite struct ViewedBeforeTests {
    private func done(_ id: Int64, at seconds: TimeInterval, status: String = "done") -> ClaudioTask {
        ClaudioTask(
            id: id,
            app: "claudio",
            title: "Task \(id)",
            prompt: "p",
            status: status,
            completedAt: Date(timeIntervalSince1970: seconds)
        )
    }

    @Test func ofAppliesViewedBeforeWatermark() {
        let watermark = base.addingTimeInterval(30)
        // Completed at or before viewedBefore -> unopened.
        #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, viewedBefore: watermark, completedAt: watermark) == .unopened)
        #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, viewedBefore: watermark, completedAt: base.addingTimeInterval(10)) == .unopened)
        // Completed after viewedBefore -> unseen.
        #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, viewedBefore: watermark, completedAt: watermark.addingTimeInterval(0.1)) == .unseen)
        // Opened still wins over viewedBefore.
        #expect(CompletedRowState.of(opened: true, viewed: false, baseline: base, viewedBefore: watermark, completedAt: watermark) == .opened)
        // nil viewedBefore preserves existing behavior.
        #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, viewedBefore: nil, completedAt: after) == .unseen)
    }

    @Test func unseenTasksFiltersDedupesAndSortsAscendingByID() {
        let t0 = base.timeIntervalSince1970
        let watermark = Date(timeIntervalSince1970: t0 + 20)
        let list = [
            done(30, at: t0 + 40),
            done(10, at: t0 + 30),
            done(20, at: t0 + 20), // at watermark -> excluded
            done(10, at: t0 + 30), // duplicate id -> deduped
            done(40, at: t0 + 50, status: "running"), // non-done -> excluded
            done(50, at: t0 + 60), // opened -> excluded
            done(60, at: t0 + 70), // viewed -> excluded
        ]
        let unseen = CompletedRowState.unseenTasks(
            in: list,
            opened: [50],
            viewed: [60],
            baseline: base,
            viewedBefore: watermark
        )
        #expect(unseen.map(\.id) == [10, 30])
        #expect(
            CompletedRowState.unseenCount(
                in: list,
                opened: [50],
                viewed: [60],
                baseline: base,
                viewedBefore: watermark
            ) == 2
        )
    }

    @Test func largeBacklogPastCapClearsToZeroWithoutDisturbingOpenedOrNewerTasks() {
        let t0 = base.timeIntervalSince1970
        // 2,500 unseen done tasks plus 1 already-opened task (#2501).
        // Give the newest unseen task (#2500) a sub-second fractional timestamp.
        var tasks: [ClaudioTask] = (Int64(1)...2500).map { id in
            let offset = id == 2500 ? Double(id) + 0.6 : Double(id)
            return done(id, at: t0 + offset)
        }
        let alreadyOpened = done(2501, at: t0 + 100)
        tasks.append(alreadyOpened)

        let opened: Set<Int64> = [alreadyOpened.id]
        let unseen = CompletedRowState.unseenTasks(in: tasks, opened: opened, viewed: [], baseline: base)
        #expect(unseen.count == 2500)
        #expect(unseen.first?.id == 1)
        #expect(unseen.last?.id == 2500)

        let viewedOrder = ViewedTasks.marking(unseen.map(\.id), in: [])
        #expect(viewedOrder.count == ViewedTasks.defaultCap)
        #expect(viewedOrder.first == 501)
        #expect(viewedOrder.last == 2500)

        let maxCompleted = unseen.compactMap(\.completedAt).max()!
        let watermark = Date(timeIntervalSince1970: TimeInterval(Int64(maxCompleted.timeIntervalSince1970)))
        let viewedSet = Set(viewedOrder)

        #expect(
            CompletedRowState.unseenCount(
                in: tasks,
                opened: opened,
                viewed: viewedSet,
                baseline: base,
                viewedBefore: watermark
            ) == 0
        )
        // Already-opened task remains .opened.
        #expect(
            CompletedRowState.of(
                opened: opened.contains(alreadyOpened.id),
                viewed: viewedSet.contains(alreadyOpened.id),
                baseline: base,
                viewedBefore: watermark,
                completedAt: alreadyOpened.completedAt
            ) == .opened
        )
        // A task completing 100ms after maxCompleted remains .unseen.
        let newer = done(2502, at: maxCompleted.timeIntervalSince1970 + 0.1)
        #expect(
            CompletedRowState.of(
                opened: false,
                viewed: viewedSet.contains(newer.id),
                baseline: base,
                viewedBefore: watermark,
                completedAt: newer.completedAt
            ) == .unseen
        )
    }

    @Test func evictingPreviouslyViewedIDsDoesNotResurrectThemWhenWatermarkIsSet() {
        let t0 = base.timeIntervalSince1970
        let previouslyViewed = (Int64(1)...1800).map { done($0, at: t0 + Double($0)) }
        let newlyUnseen = (Int64(1801)...2300).map { done($0, at: t0 + Double($0)) }
        let allTasks = previouslyViewed + newlyUnseen

        var viewedOrder = previouslyViewed.map(\.id)
        let unseen = CompletedRowState.unseenTasks(
            in: allTasks,
            opened: [],
            viewed: Set(viewedOrder),
            baseline: base
        )
        #expect(unseen.count == 500)

        // Marking 500 new IDs on top of 1,800 viewed IDs evicts IDs 1...300 from viewedOrder.
        viewedOrder = ViewedTasks.marking(unseen.map(\.id), in: viewedOrder)
        #expect(viewedOrder.count == 2000)
        #expect(viewedOrder.first == 301)

        let maxCompleted = unseen.compactMap(\.completedAt).max()!
        let watermark = Date(timeIntervalSince1970: TimeInterval(Int64(maxCompleted.timeIntervalSince1970)))
        #expect(
            CompletedRowState.unseenCount(
                in: allTasks,
                opened: [],
                viewed: Set(viewedOrder),
                baseline: base,
                viewedBefore: watermark
            ) == 0
        )
    }
}
```

- [ ] **Step 2: Run the new tests to verify they fail**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter ViewedBeforeTests
```

Expected: FAIL to compile (`extra argument 'viewedBefore' in call` and `type 'CompletedRowState' has no member 'unseenTasks'`).

- [ ] **Step 3: Implement `viewedBefore` and `unseenTasks` in `ios/Sources/ClaudioCore/CompletedRowState.swift`**

Update `CompletedRowState` (lines 11–55 of `ios/Sources/ClaudioCore/CompletedRowState.swift`):

```swift
    /// The state of one row. Opened wins over viewed, viewed over the baseline and watermark.
    /// A task completed at or before `baseline` (when marks were first kept for the server) or
    /// at or before `viewedBefore` (set by "Mark all as read") is unopened; so is one with no
    /// baseline or no completion date.
    public static func of(
        opened: Bool,
        viewed: Bool,
        baseline: Date?,
        viewedBefore: Date? = nil,
        completedAt: Date?
    ) -> CompletedRowState {
        if opened { return .opened }
        if viewed { return .unopened }
        guard let baseline, let completedAt, completedAt > baseline else { return .unopened }
        if let viewedBefore, completedAt <= viewedBefore { return .unopened }
        return .unseen
    }

    /// Opened rows are muted, as before this state existed.
    public var opacity: Double { self == .opened ? 0.65 : 1 }

    /// What VoiceOver reads after the row's label; nil for a plain unopened row.
    public var accessibilityValue: String? {
        switch self {
        case .unseen: "New"
        case .unopened: nil
        case .opened: "Opened"
        }
    }

    /// Done tasks whose row state is `.unseen`, deduped by id and sorted ascending by id so
    /// merging them into oldest-first `viewedOrder` keeps the newest (highest-id) tasks at the tail.
    public static func unseenTasks(
        in tasks: [ClaudioTask],
        opened: Set<Int64>,
        viewed: Set<Int64>,
        baseline: Date?,
        viewedBefore: Date? = nil
    ) -> [ClaudioTask] {
        var seen = Set<Int64>()
        var result: [ClaudioTask] = []
        for task in tasks where task.status == "done" {
            guard seen.insert(task.id).inserted else { continue }
            if of(
                opened: opened.contains(task.id),
                viewed: viewed.contains(task.id),
                baseline: baseline,
                viewedBefore: viewedBefore,
                completedAt: task.completedAt
            ) == .unseen {
                result.append(task)
            }
        }
        result.sort { $0.id < $1.id }
        return result
    }

    /// Counts done tasks whose row state is `.unseen`, deduped by id, across all apps.
    public static func unseenCount(
        in tasks: [ClaudioTask],
        opened: Set<Int64>,
        viewed: Set<Int64>,
        baseline: Date?,
        viewedBefore: Date? = nil
    ) -> Int {
        var counted = Set<Int64>()
        var count = 0
        for task in tasks where task.status == "done" {
            guard counted.insert(task.id).inserted else { continue }
            if of(
                opened: opened.contains(task.id),
                viewed: viewed.contains(task.id),
                baseline: baseline,
                viewedBefore: viewedBefore,
                completedAt: task.completedAt
            ) == .unseen {
                count += 1
            }
        }
        return count
    }
```

- [ ] **Step 4: Run `ClaudioCoreTests` to verify they pass**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: PASS with 0 failures (all existing callers continue compiling because `viewedBefore` defaults to `nil`).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/CompletedRowState.swift ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift
git commit -m "feat(core): support viewedBefore watermark and unseenTasks in CompletedRowState"
```

---

### Task 4: `TaskViews.viewedBefore` sync model and `CompletedDividerVisit` bulk-clear test (`ClaudioCore`)

**Files:**
- Modify: `ios/Sources/ClaudioCore/TaskViews.swift`
- Test: `ios/Tests/ClaudioCoreTests/TaskViewsTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/CompletedNewDividerTests.swift`

**Interfaces:**
- Extends `TaskViews` with `public var viewedBefore: Int64?` (default `nil` in `init`).
- Updates `TaskViews.isEmpty`, `TaskViews.merging(_:)` (monotonic `max`, ignoring `nil` / `<= 0`), and `TaskViews.missing(from:)` (only sends `viewedBefore` when strictly greater than server's).

- [ ] **Step 1: Write the failing `TaskViews` tests and the divider bulk-clear test**

Append to `ios/Tests/ClaudioCoreTests/TaskViewsTests.swift`:

```swift
@Test func mergingKeepsMaxViewedBeforeAndIgnoresNilOrZero() {
    let a = TaskViews(viewed: [1], baseline: 200, viewedBefore: 500)
    let b = TaskViews(viewed: [2], baseline: 100, viewedBefore: 800)
    #expect(a.merging(b) == TaskViews(viewed: [1, 2], baseline: 100, viewedBefore: 800))
    #expect(b.merging(a).viewedBefore == 800)
    #expect(TaskViews(viewedBefore: 0).merging(TaskViews(viewedBefore: nil)).viewedBefore == nil)
    #expect(TaskViews(viewedBefore: 0).merging(TaskViews(viewedBefore: 300)).viewedBefore == 300)
}

@Test func missingSendsViewedBeforeOnlyWhenStrictlyNewer() {
    let local = TaskViews(viewedBefore: 500)
    #expect(!local.isEmpty)
    #expect(local.missing(from: TaskViews()) == TaskViews(viewedBefore: 500))
    #expect(local.missing(from: TaskViews(viewedBefore: 400)) == TaskViews(viewedBefore: 500))
    #expect(local.missing(from: TaskViews(viewedBefore: 500)).isEmpty)
    #expect(local.missing(from: TaskViews(viewedBefore: 600)).isEmpty)
}

@Test func viewEventDecodesWithAndWithoutViewedBefore() throws {
    let withWatermark = try JSON.decoder.decode(
        ServerEvent.self,
        from: Data(#"{"type":"task_views.updated","task_views":{"viewed":[4],"opened":[],"viewed_before":1700000000}}"#.utf8)
    )
    #expect(withWatermark.taskViews == TaskViews(viewed: [4], viewedBefore: 1_700_000_000))

    let legacy = try JSON.decoder.decode(
        ServerEvent.self,
        from: Data(#"{"type":"task_views.updated","task_views":{"viewed":[4],"opened":[]}}"#.utf8)
    )
    #expect(legacy.taskViews == TaskViews(viewed: [4], viewedBefore: nil))

    let encoded = try JSON.encoder.encode(TaskViews(viewed: [4], viewedBefore: 1_700_000_000))
    let json = String(decoding: encoded, as: UTF8.self)
    #expect(json.contains(#""viewed_before":1700000000"#))
}
```

Append to `ios/Tests/ClaudioCoreTests/CompletedNewDividerTests.swift`:

```swift
@Test func markAllAsReadClearsSettledDividerImmediatelyInFlatAndGroupedLists() {
    // Flat list: settled visit with a row previously markedHere.
    var flatPhone = Phone(seen: [1])
    let flatList = items([done(3, at: 30), done(2, at: 20), done(1, at: 10)])
    flatPhone.show(flatList, settled: true)
    flatPhone.view(3) // markedHere contains 3; divider still holds above task-1.
    flatPhone.show(flatList, settled: true)
    #expect(flatPhone.lines(flatList) == ["task-1"])

    // "Mark all as read" marks remaining unseen tasks viewed (without adding to markedHere)
    // and triggers visit.begin().
    flatPhone.seen.formUnion([2, 3])
    flatPhone.visit.begin()
    flatPhone.show(flatList, settled: true)
    #expect(flatPhone.lines(flatList).isEmpty)

    // Grouped-by-project list: settled visit with a row previously markedHere.
    var groupedPhone = Phone(seen: [1])
    let groupedList = grouped([
        done(3, at: 30, project: 7),
        done(2, at: 20, project: 8),
        done(1, at: 10, project: 9),
    ])
    groupedPhone.show(groupedList, settled: true)
    groupedPhone.view(3)
    groupedPhone.show(groupedList, settled: true)
    #expect(groupedPhone.lines(groupedList) == ["project-9"])

    groupedPhone.seen.formUnion([2, 3])
    groupedPhone.visit.begin()
    groupedPhone.show(groupedList, settled: true)
    #expect(groupedPhone.lines(groupedList).isEmpty)
}
```

- [ ] **Step 2: Run the new tests to verify `TaskViewsTests` fail**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter "TaskViewsTests|markAllAsReadClearsSettledDivider"
```

Expected: FAIL to compile (`extra argument 'viewedBefore' in call`).

- [ ] **Step 3: Implement `viewedBefore` in `ios/Sources/ClaudioCore/TaskViews.swift`**

Replace `ios/Sources/ClaudioCore/TaskViews.swift` with:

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
    /// Unix seconds; tasks completed at or before it count as viewed (set by "Mark all as read").
    /// The latest device's wins.
    public var viewedBefore: Int64?

    public init(
        viewed: [Int64] = [],
        opened: [Int64] = [],
        baseline: Int64? = nil,
        viewedBefore: Int64? = nil
    ) {
        self.viewed = viewed
        self.opened = opened
        self.baseline = baseline
        self.viewedBefore = viewedBefore
    }

    public var isEmpty: Bool {
        viewed.isEmpty && opened.isEmpty && baseline == nil && viewedBefore == nil
    }

    /// These marks with `other`'s added, each list capped like SeenTasks.
    public func merging(_ other: TaskViews) -> TaskViews {
        func union(_ a: [Int64], _ b: [Int64]) -> [Int64] {
            let have = Set(a)
            return Array((a + b.filter { !have.contains($0) }).suffix(SeenTasks.defaultCap))
        }
        return TaskViews(
            viewed: union(viewed, other.viewed),
            opened: union(opened, other.opened),
            baseline: [baseline, other.baseline].compactMap(\.self).min(),
            viewedBefore: [viewedBefore, other.viewedBefore].compactMap(\.self).filter { $0 > 0 }.max()
        )
    }

    /// What `server` does not have yet, also marks made offline or before the server kept any.
    /// Only the newest ones: the server returns no more than that.
    public func missing(from server: TaskViews) -> TaskViews {
        let viewed = Set(server.viewed), opened = Set(server.opened)
        let oldest = server.viewed.count >= SeenTasks.defaultCap ? server.viewed.min() ?? 0 : 0
        return TaskViews(
            viewed: self.viewed.filter { $0 > oldest && !viewed.contains($0) },
            opened: self.opened.filter { $0 > oldest && !opened.contains($0) },
            baseline: baseline.flatMap { mine in mine < (server.baseline ?? .max) ? mine : nil },
            viewedBefore: viewedBefore.flatMap { mine in mine > (server.viewedBefore ?? 0) ? mine : nil }
        )
    }
}
```

- [ ] **Step 4: Run `ClaudioCoreTests` to verify they pass**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: PASS with 0 failures.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/TaskViews.swift ios/Tests/ClaudioCoreTests/TaskViewsTests.swift ios/Tests/ClaudioCoreTests/CompletedNewDividerTests.swift
git commit -m "feat(core): sync viewedBefore watermark in TaskViews and test divider reset"
```

---

### Task 5: `InboxStore` bulk mark-all-viewed, `completedViewedBefore` persistence/sync, and dwell guard

**Files:**
- Modify: `ios/Sources/Claudio/InboxStore.swift:31-42,181-290,366-376`
- Modify: `ios/Sources/Claudio/InboxView.swift:1060-1071`

**Interfaces:**
- Produces `InboxStore.completedViewedBefore: Date?` (loaded/saved per server via `ViewedTasks.viewedBeforeKey`).
- Produces `InboxStore.markAllViewedGen: Int` (incremented on local `markAllCompletedViewed()` and on remote `merge(_:)` whenever `merged.viewedBefore` strictly advances).
- Produces `InboxStore.markAllCompletedViewed()` (collects unseen done tasks across `tasks + completed.tasks`, updates `viewedOrder`/`viewedTaskIDs`/`completedViewedBefore`, cancels pending `viewedFlush` and folds `viewedUnsent` into one capped `POST /api/task-views` batch, bumps `markAllViewedGen`, leaves `seenTaskIDs` and `markedHere` untouched).
- Updates `InboxStore.markViewed(_ task: ClaudioTask)` to guard `completedRowState(task) == .unseen`, and updates its sole call site in `CompletedTasksView.itemRow`.

- [ ] **Step 1: Add `completedViewedBefore` and `markAllViewedGen` state to `InboxStore`**

In `ios/Sources/Claudio/InboxStore.swift` (lines 35–42), right after `private(set) var completedStatesBaseline: Date?`, add:

```swift
    /// Tasks completed at or before this count as viewed (set by "Mark all as read"), so a
    /// backlog past the 2,000-ID cap stays marked across evictions and devices.
    private(set) var completedViewedBefore: Date?
    /// Incremented by "Mark all as read" (local or synced via `viewedBefore`) so an open
    /// `CompletedTasksView` resets its `NEW` divider immediately.
    private(set) var markAllViewedGen = 0
```

- [ ] **Step 2: Load, encode, and merge `completedViewedBefore` in `InboxStore`**

In `ios/Sources/Claudio/InboxStore.swift`, update `loadSeenMarks()`, `views`, and `merge(_:)` (lines 181–218):

```swift
    /// Shows the current server's marks, as kept on this device.
    private func loadSeenMarks() {
        let defaults = UserDefaults.standard
        seenOrder = SeenTasks.decode(defaults.string(forKey: markKey(SeenTasks.storageKey)))
        seenTaskIDs = Set(seenOrder)
        viewedOrder = ViewedTasks.decode(defaults.string(forKey: markKey(ViewedTasks.storageKey)))
        viewedTaskIDs = Set(viewedOrder)
        let baseline = ViewedTasks.baseline(
            stored: defaults.object(forKey: markKey(ViewedTasks.baselineKey)), now: Date()
        )
        completedStatesBaseline = baseline.date
        if baseline.needsSave {
            defaults.set(ViewedTasks.encodeBaseline(baseline.date), forKey: markKey(ViewedTasks.baselineKey))
        }
        completedViewedBefore = ViewedTasks.viewedBefore(
            stored: defaults.object(forKey: markKey(ViewedTasks.viewedBeforeKey))
        )
    }

    /// This device's marks, as the server takes them.
    private var views: TaskViews {
        TaskViews(
            viewed: viewedOrder,
            opened: seenOrder,
            baseline: completedStatesBaseline.map { Int64($0.timeIntervalSince1970) },
            viewedBefore: completedViewedBefore.map { Int64($0.timeIntervalSince1970) }
        )
    }

    /// Adds the marks other devices made, and keeps them for the next launch.
    private func merge(_ others: TaskViews) {
        let current = views
        let merged = current.merging(others)
        guard merged != current else { return }
        let previousViewedBefore = current.viewedBefore ?? 0
        viewedOrder = merged.viewed
        viewedTaskIDs = Set(viewedOrder)
        seenOrder = merged.opened
        seenTaskIDs = Set(seenOrder)
        let defaults = UserDefaults.standard
        defaults.set(ViewedTasks.encode(viewedOrder), forKey: markKey(ViewedTasks.storageKey))
        defaults.set(SeenTasks.encode(seenOrder), forKey: markKey(SeenTasks.storageKey))
        if let baseline = merged.baseline {
            let date = Date(timeIntervalSince1970: TimeInterval(baseline))
            completedStatesBaseline = date
            defaults.set(ViewedTasks.encodeBaseline(date), forKey: markKey(ViewedTasks.baselineKey))
        }
        if let viewedBefore = merged.viewedBefore {
            let date = Date(timeIntervalSince1970: TimeInterval(viewedBefore))
            completedViewedBefore = date
            defaults.set(ViewedTasks.encodeBaseline(date), forKey: markKey(ViewedTasks.viewedBeforeKey))
            if viewedBefore > previousViewedBefore {
                markAllViewedGen &+= 1
            }
        }
    }
```

- [ ] **Step 3: Implement `markAllCompletedViewed()`, update `markViewed(_:)`, `completedRowState(_:)`, and `unseenCompletedCount`**

In `ios/Sources/Claudio/InboxStore.swift`, update `markViewed` (lines 247–261), add `markAllCompletedViewed()` right after `flushViewed()`, and update `completedRowState(_:)` (lines 281–289):

```swift
    /// Remembers that this done task's Completed row was on screen for the dwell. The set
    /// changes right away; the UserDefaults write is batched (flushViewed).
    func markViewed(_ task: ClaudioTask) {
        guard completedRowState(task) == .unseen else { return }
        markedHere.insert(task.id)
        viewedOrder = ViewedTasks.marking(task.id, in: viewedOrder)
        viewedTaskIDs = Set(viewedOrder)
        viewedUnsent.append(task.id)
        guard viewedFlush == nil else { return }
        viewedFlush = Task { [weak self] in
            try? await Task.sleep(for: .seconds(2))
            self?.flushViewed()
        }
    }

    /// Marks every unseen done task across all apps as viewed (`.unopened`), advances
    /// `completedViewedBefore`, clears the `NEW` divider via `markAllViewedGen`, and sends one
    /// capped batch to the server. Does not touch `seenTaskIDs` or `markedHere`.
    func markAllCompletedViewed() {
        let unseen = CompletedRowState.unseenTasks(
            in: tasks + completed.tasks,
            opened: seenTaskIDs,
            viewed: viewedTaskIDs,
            baseline: completedStatesBaseline,
            viewedBefore: completedViewedBefore
        )
        guard !unseen.isEmpty else { return }
        let newIDs = unseen.map(\.id)
        let watermarkSeconds = unseen.compactMap(\.completedAt)
            .max()
            .map { Int64($0.timeIntervalSince1970) }
            .flatMap { $0 > 0 ? $0 : nil }

        viewedOrder = ViewedTasks.marking(newIDs, in: viewedOrder)
        viewedTaskIDs = Set(viewedOrder)
        if let watermarkSeconds {
            let candidate = Date(timeIntervalSince1970: TimeInterval(watermarkSeconds))
            let updated = completedViewedBefore.map { max($0, candidate) } ?? candidate
            completedViewedBefore = updated
            UserDefaults.standard.set(
                ViewedTasks.encodeBaseline(updated),
                forKey: markKey(ViewedTasks.viewedBeforeKey)
            )
        }
        let toSend = ViewedTasks.marking(newIDs, in: viewedUnsent)
        viewedUnsent = []
        saveViewed(server: serverURL)
        markAllViewedGen &+= 1
        let c = client
        Task { try? await c.addTaskViews(TaskViews(viewed: toSend, viewedBefore: watermarkSeconds)) }
    }
```

Update `completedRowState(_:)` (lines 281–289):

```swift
    /// The Completed row state of a done task: unseen, unopened or opened.
    func completedRowState(_ task: ClaudioTask) -> CompletedRowState {
        CompletedRowState.of(
            opened: seenTaskIDs.contains(task.id),
            viewed: viewedTaskIDs.contains(task.id),
            baseline: completedStatesBaseline,
            viewedBefore: completedViewedBefore,
            completedAt: task.completedAt
        )
    }
```

Update `unseenCompletedCount` (lines 368–375):

```swift
    /// Done tasks across all apps whose Completed row has not been seen or opened yet:
    /// the subindex on the iOS Completed subtab and the badge on the Mac sidebar's Completed row.
    var unseenCompletedCount: Int {
        CompletedRowState.unseenCount(
            in: tasks,
            opened: seenTaskIDs,
            viewed: viewedTaskIDs,
            baseline: completedStatesBaseline,
            viewedBefore: completedViewedBefore
        )
    }
```

- [ ] **Step 4: Update the single `markViewed` call site in `ios/Sources/Claudio/InboxView.swift`**

In `ios/Sources/Claudio/InboxView.swift` (line 1069), change:

```swift
                    onViewed: { store.markViewed(task.id) }
```

to:

```swift
                    onViewed: { store.markViewed(task) }
```

- [ ] **Step 5: Verify both iOS and macOS app-target builds compile cleanly**

Run:
```bash
ios/build.sh && scripts/check-macos-build
```

Expected: both commands exit 0 with no Swift compiler errors.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/Claudio/InboxStore.swift ios/Sources/Claudio/InboxView.swift
git commit -m "feat(ios): implement markAllCompletedViewed and viewedBefore sync in InboxStore"
```

---

### Task 6: UI entry points (`filterMenu`, `MacSidebar` context menu) & `NEW` divider reset

**Files:**
- Modify: `ios/Sources/Claudio/InboxView.swift:960-970,1018-1036`
- Modify: `ios/Sources/Claudio/Mac/MacSidebar.swift:14-21`

**Interfaces:**
- Consumes `InboxStore.unseenCompletedCount`, `InboxStore.markAllCompletedViewed()`, and `InboxStore.markAllViewedGen`.

- [ ] **Step 1: Wire `markAllViewedGen` divider reset and `"Mark all as read"` in `CompletedTasksView`**

In `ios/Sources/Claudio/InboxView.swift` (lines 960–967), add `.onChange(of: store.markAllViewedGen)` right after the `store.completed.loaded` observer:

```swift
            .onChange(of: visit) { divider.begin() }
            // Another server's list starts over.
            .onChange(of: store.completed.loaded) { _, loaded in
                if !loaded { divider.begin() }
            }
            .onChange(of: store.markAllViewedGen) { divider.begin() }
            .onChange(of: dividerInput, initial: true) { _, input in
                placeDivider(input, items: items, sections: sections)
            }
```

In `ios/Sources/Claudio/InboxView.swift` (lines 1018–1035), update `filterMenu` to render `Divider()` and `"Mark all as read"` only when `store.unseenCompletedCount > 0`:

```swift
    /// The filter picker: a filter icon (filled while a filter other than All is on).
    private var filterMenu: some View {
        Menu {
            Picker("Show", selection: $storedFilter) {
                ForEach(CompletedFilter.allCases, id: \.self) { f in
                    Label(f.title, systemImage: f.systemImage).tag(f.rawValue)
                }
            }
            Toggle(isOn: $groupByProject) {
                Label("Group by project", systemImage: "folder")
            }
            if store.unseenCompletedCount > 0 {
                Divider()
                Button {
                    store.markAllCompletedViewed()
                } label: {
                    Label("Mark all as read", systemImage: "checkmark.circle")
                }
            }
        } label: {
            Image(systemName: filter == .all
                ? "line.3.horizontal.decrease.circle"
                : "line.3.horizontal.decrease.circle.fill")
                .accessibilityLabel("Filter")
                .accessibilityValue(filter.title)
        }
    }
```

- [ ] **Step 2: Add right-click context menu on `Completed` in `MacSidebar`**

In `ios/Sources/Claudio/Mac/MacSidebar.swift` (lines 14–20), attach `.contextMenu` to the `TasksSubtab` rows:

```swift
            Section("Tasks") {
                ForEach(TasksSubtab.allCases) { subtab in
                    Label(subtab.title, systemImage: subtab.systemImage)
                        .badge(badgeText(for: subtab).map { Text($0) })
                        .contextMenu {
                            if subtab == .completed, store.unseenCompletedCount > 0 {
                                Button {
                                    store.markAllCompletedViewed()
                                } label: {
                                    Label("Mark all as read", systemImage: "checkmark.circle")
                                }
                            }
                        }
                        .tag(SidebarItem(subtab))
                }
            }
```

- [ ] **Step 3: Verify iOS build, macOS compile check, core Swift tests, and full Go + pre-merge checks**

Run each check and confirm exit 0:

```bash
ios/build.sh && scripts/check-macos-build
```
Expected: both exit 0 cleanly (verifies both iOS and macOS SwiftUI code paths in `InboxStore.swift`, `InboxView.swift`, and `Mac/MacSidebar.swift`).

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```
Expected: PASS with 0 failures.

```bash
go vet ./... && go test -race ./... && ./.claudio/check
```
Expected: PASS with exit 0 (dictation checks, review UI bundle check, `scripts/check-macos-build`, Go vet & tests with `-race`, Ruby deploy script tests, and Swift core tests).

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/InboxView.swift ios/Sources/Claudio/Mac/MacSidebar.swift
git commit -m "feat(ios): add Mark all as read to Completed filter menu and Mac sidebar"
```

- [ ] **Step 5: Confirm clean tree and note manual verification for Mac/iPhone**

Run:
```bash
git status --short
```
Expected: empty output.

> **Manual verification (requires Mac + iPhone; cannot run on Linux):**
> 1. On Mac (`immunemac`): build with `cd ios && xcodegen && xcodebuild -project Claudio.xcodeproj -scheme ClaudioMac -configuration Debug build` (or `scripts/install-mac`), then verify:
>    - With unseen completed tasks, right-clicking `Completed` in `MacSidebar` from another tab shows `"Mark all as read"`, clears the sidebar badge, and hides the menu item once count is 0; right-clicking `Inbox` or `Queued` shows no menu.
>    - Opening `Completed` with unseen tasks shows `"Mark all as read"` below `"Group by project"` in `filterMenu` (even under a narrow filter or search); tapping it clears the badge and dismisses the `NEW` divider in the same frame in both flat and grouped modes, keeps `.unopened` rows at full `1.0` opacity and deploy wash `.full`, and keeps `.opened` rows muted.
> 2. On iPhone + Mac simultaneously: triggering `"Mark all as read"` on one device clears the badge and open `NEW` divider on the other device live via `task_views.updated`.
