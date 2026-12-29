# Mark All Completed Tasks as Read — Design Spec

> **Settled decisions (Review #52, `docs/superpowers/specs/2026-12-29-mark-all-read-placement.md`, version 2, approved with note):**
> - **Placement:** **Option 3 — Inside the filter menu (+ Mac sidebar right-click)** (zero added chrome; two taps on iPhone).
> - **Row state:** **Mark unseen tasks as viewed / unopened** (clears the badge and `NEW` divider; keeps row opacity at `1.0` and deploy wash full so you can still spot tasks you never opened).

## Goal

Let the user clear all unseen completed tasks in one action on iPhone and Mac—dropping the `Completed` badge to zero, dismissing the `NEW` divider immediately, and syncing across devices—without adding persistent toolbar or banner chrome and without dimming rows whose details were never opened.

## Scope

- **In scope:**
  - `"Mark all as read"` action in `CompletedTasksView.filterMenu` (iPhone and Mac) and in the right-click context menu on the `Completed` row in `MacSidebar` (Mac).
  - Marking all currently unseen done tasks as viewed (`.unopened`), updating the badge and `NEW` divider immediately, and persisting per server.
  - Handling large unseen backlogs safely past the 2,000-ID cap (`ViewedTasks.defaultCap`, `maxTaskViewIDs`, `taskViewLimit`) via a monotonic `viewedBefore` (`viewed_before`) watermark on `TaskViews` alongside the capped `viewed` ID list.
  - Cross-device sync over `GET`/`POST /api/task-views` and `task_views.updated` SSE events.
- **Out of scope / unchanged:**
  - No new toolbar button on iPhone or Mac, and no top banner above the Completed list.
  - `SeenTasks` (`seenTaskIDs`) is untouched: already-`.opened` rows stay `.opened` (`0.65` opacity, softer deploy wash), and newly marked rows become `.unopened` (`1.0` opacity, full deploy wash).
  - Answered questions and reviewed documents have no unseen state and are unaffected.

---

## UI Placement & Visibility

### iPhone & Mac — `filterMenu`

In `CompletedTasksView.filterMenu` (`ios/Sources/Claudio/InboxView.swift`), add a `Divider()` and `"Mark all as read"` button below `"Group by project"`, rendered only when `store.unseenCompletedCount > 0`:

```swift
if store.unseenCompletedCount > 0 {
    Divider()
    Button {
        store.markAllCompletedViewed()
    } label: {
        Label("Mark all as read", systemImage: "checkmark.circle")
    }
}
```

- When `store.unseenCompletedCount == 0`, omit both the `Divider()` and the button so the menu has no trailing separator or disabled row.
- The same `filterMenu` backs both `.topBarLeading` on iOS and `.navigation` on macOS, so both platforms get the menu item automatically.
- **Filter & search independence:** `"Mark all as read"` is shown whenever `store.unseenCompletedCount > 0` and always marks **all** unseen completed tasks across all apps (matching the badge count), regardless of the active `CompletedFilter` (`All`, `Tasks`, `Questions`, `Documents`) or whether search is active.

![Option 3 on iPhone: "Mark all as read" inside the top-left filter menu](images/2026-12-29-mark-all-read-placement/option-3-iphone.png)

### Mac — `MacSidebar` Right-Click

In `MacSidebar` (`ios/Sources/Claudio/Mac/MacSidebar.swift`), attach a `.contextMenu` to the `TasksSubtab` rows in the `Tasks` section:

```swift
.contextMenu {
    if subtab == .completed, store.unseenCompletedCount > 0 {
        Button {
            store.markAllCompletedViewed()
        } label: {
            Label("Mark all as read", systemImage: "checkmark.circle")
        }
    }
}
```

- Right-clicking `Completed` when `store.unseenCompletedCount > 0` shows `"Mark all as read"`, letting the user clear the badge from any sidebar destination (Inbox, Queued, Orchestrator Queue, or an app graph) without switching views.
- When `subtab != .completed` or `store.unseenCompletedCount == 0`, the empty `.contextMenu` produces no menu on right-click.

![Option 3 on Mac: right-click context menu on Completed in the sidebar](images/2026-12-29-mark-all-read-placement/option-3-mac.png)

---

## Row State, Badge & `NEW` Divider

### Row State Transitions

`CompletedRowState` (`ios/Sources/ClaudioCore/CompletedRowState.swift`) transitions as follows when `"Mark all as read"` runs:

| Before | After | Counts in badge? | Row opacity | Deploy row wash (`CompletedRowWash`) | VoiceOver (`accessibilityValue`) |
| --- | --- | --- | --- | --- | --- |
| `.unseen` | `.unopened` | Yes → **No** | `1.0` (unchanged) | `.full` (unchanged) | `"New"` → `nil` |
| `.unopened` | `.unopened` | No | `1.0` | `.full` | `nil` |
| `.opened` | `.opened` | No | `0.65` | `.opened` | `"Opened"` |

`seenTaskIDs` (`SeenTasks`) is never modified.

### Badge Update

`InboxStore.unseenCompletedCount` computes `CompletedRowState.unseenCount(in: tasks, opened: seenTaskIDs, viewed: viewedTaskIDs, baseline: completedStatesBaseline, viewedBefore: completedViewedBefore)`.

Because `markAllCompletedViewed()` collects unseen done tasks across both `store.tasks` and `store.completed.tasks` (deduped by `task.id`) and updates `@Observable` state (`viewedTaskIDs` and `completedViewedBefore`) synchronously on the main actor:

- `store.unseenCompletedCount` drops to `0` immediately.
- The iPhone `Completed₃` segmented-control subscript (`TasksSubtab.segmentTitle(unseenCompleted:)`) and the Mac `Completed` sidebar badge (`MacSidebar.badgeText(for:)`) both clear in the same frame.

### `NEW` Divider (`CompletedDividerVisit`)

Normally, `CompletedDividerVisit` (`ios/Sources/ClaudioCore/CompletedNewDivider.swift`) deliberately holds the `NEW` line in place for the rest of a visit once `settled == true`, and keeps tasks marked via `markedHere` treated as new while unsettled, so the divider does not creep downward as the user scrolls past rows.

An explicit `"Mark all as read"` must dismiss the divider immediately, including when triggered from `MacSidebar` while `CompletedTasksView` is currently open in the content column (sibling views inside `MacRootView`'s `NavigationSplitView`).

To handle both entry points—and cross-device `"Mark all as read"`—through one mechanism:

1. Add an observable counter on `InboxStore`:
   ```swift
   private(set) var markAllViewedGen = 0
   ```
2. Increment `markAllViewedGen &+= 1`:
   - In `InboxStore.markAllCompletedViewed()` (whenever at least one unseen task was marked).
   - In `InboxStore.merge(_ others: TaskViews)` whenever `merged.viewedBefore` strictly advances past the previous `completedViewedBefore` (so a `"Mark all as read"` on Mac also clears an open `Completed` screen's divider on iPhone, while individual dwell views on another device leave the divider behavior unchanged).
3. In `CompletedTasksView`, observe the counter:
   ```swift
   .onChange(of: store.markAllViewedGen) { divider.begin() }
   ```
   `divider.begin()` resets `wasNew`, `line`, and `settled` and increments `divider.number`, which changes `dividerInput.visit` and triggers `placeDivider(...)`. With every loaded task now `.unopened` or `.opened`, `CompletedNewDivider.row` / `CompletedNewDivider.section` returns `nil` and the `NEW` line disappears immediately in both flat and grouped-by-project modes.
4. `markAllCompletedViewed()` does **not** insert task IDs into `markedHere` (it is an explicit bulk clear, not a scroll dwell).

### Interaction with Dwell Timers & Pending Flush

- **In-flight dwell tasks:** `CompletedTaskRow` runs `.task(id: task.id)` sleeping for `ViewedTasks.dwell` (`600ms`) before calling `store.markViewed(task.id)`. If a row was mid-dwell when `"Mark all as read"` ran, its `markViewed(id)` callback is already guarded by `guard !viewedTaskIDs.contains(id) else { return }`. To also make it a no-op if a row was covered only by `completedViewedBefore` (evicted past the 2,000-ID cap), `markViewed` should also check `completedRowState(task) == .unseen` (or `guard !viewedTaskIDs.contains(id)` plus skipping tasks at or before `completedViewedBefore`).
- **Pending `viewedUnsent` / `viewedFlush`:** `markAllCompletedViewed()` folds any buffered `viewedUnsent` IDs into the same batch, cancels the pending 2-second `viewedFlush` timer via `saveViewed(server: serverURL)`, clears `viewedUnsent`, and sends a single `POST /api/task-views` request instead of two back-to-back requests.

---

## Handling the 2,000-ID Cap & Large Unseen Backlogs

Both `ViewedTasks.defaultCap` (iOS/Mac), `maxTaskViewIDs` (`internal/api/task_views.go`), and `taskViewLimit` (`internal/store/task_views.go`) enforce a 2,000-ID cap. On a large unseen backlog, storing IDs alone fails in three ways:

1. **HTTP 400 on `POST /api/task-views`:** `addTaskViews` rejects `len(v.Viewed) > 2000` with `400 "too many task ids"`.
2. **Client-side eviction leaves tasks `.unseen`:**
   - If there are > 2,000 unseen tasks (e.g. 2,500), capping `viewedOrder` to 2,000 immediately evicts the 500 oldest unseen IDs. Because their `completedAt > completedStatesBaseline` and they are absent from `viewedTaskIDs`, `CompletedRowState.of` still evaluates them as `.unseen`—the badge stays at 500 and tapping `"Mark all as read"` again loops forever.
   - Even with ≤ 2,000 unseen tasks (e.g. 1,800 already viewed + 500 new unseen), appending 500 IDs evicts 300 older already-viewed IDs whose `completedAt > completedStatesBaseline`, resurrecting previously viewed rows as `.unseen`.
3. **Server-side page cap on `GET /api/task-views`:** `Store.TaskViews()` only returns the 2,000 highest `task_id`s (`ORDER BY task_id DESC LIMIT 2000`). Even if `POST` were chunked, another device (or this device after relaunch) would never receive IDs beyond the newest 2,000.

`baseline` cannot be advanced to solve this because `baseline` is a monotonic **minimum** ("earliest device wins", `MIN(at, excluded.at)`) representing when marks were first kept.

### Solution: Monotonic `viewedBefore` Watermark + Capped `viewed` IDs

Add an optional monotonic-**maximum** watermark `viewedBefore` (`viewed_before`, Unix seconds) to `TaskViews`, `CompletedRowState`, `ViewedTasks`, `InboxStore`, and the server:

#### 1. `CompletedRowState` (`ios/Sources/ClaudioCore/CompletedRowState.swift`)

- Extend `CompletedRowState.of` and `CompletedRowState.unseenCount` with an optional `viewedBefore: Date? = nil` parameter (defaulting to `nil` so existing callers remain source-compatible):
  ```swift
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
  ```
- Add a pure helper `CompletedRowState.unseenTasks(in:opened:viewed:baseline:viewedBefore:) -> [ClaudioTask]` that filters `status == "done"` tasks whose state is `.unseen`, deduplicates by `task.id`, and sorts ascending by `task.id` (so when merged into oldest-first `viewedOrder`, the newest highest-ID tasks sit at the tail and survive capping). `unseenCount` can delegate to the same logic.

#### 2. `ViewedTasks` (`ios/Sources/ClaudioCore/CompletedRowState.swift`)

- Add storage key `public static let viewedBeforeKey = "completedViewedBefore"` (stored per server via `PerServerKey`, not added to `PerServerKey.adoptSeenMarks` since it is a new key).
- Add `public static func viewedBefore(stored: Any?) -> Date?` (returns `Date(timeIntervalSince1970: seconds)` when `stored` is a finite positive `Double`, else `nil`).
- Add a batch marking helper `ViewedTasks.marking(_ newIDs: [Int64], in ids: [Int64], cap: Int = defaultCap) -> [Int64]` (backed by a matching `SeenTasks.marking(_:in:cap:)`):
  - Runs in $O(|ids| + |newIDs|)$ instead of calling single-ID `marking` in a loop.
  - Preserves oldest-first order, moves any duplicate to its latest position in `newIDs`, and trims from the front to `max(cap, 0)`.

#### 3. Watermark Calculation (Avoiding Clock Skew)

In `InboxStore.markAllCompletedViewed()`:

1. Collect `unseen = CompletedRowState.unseenTasks(in: tasks + completed.tasks, opened: seenTaskIDs, viewed: viewedTaskIDs, baseline: completedStatesBaseline, viewedBefore: completedViewedBefore)`. If `unseen.isEmpty`, return early.
2. `let newIDs = unseen.map(\.id)` (already deduped and sorted ascending by `task.id`).
3. Compute `let watermarkSeconds: Int64? = unseen.compactMap(\.completedAt).max().map { Int64($0.timeIntervalSince1970) }` (truncating toward zero / floor, matching how `InboxStore.views` encodes `baseline`).
   - **Why `max(completedAt)` instead of `Date()`:** Using the server-assigned `completedAt` avoids client/server clock skew. A device whose clock is a few seconds ahead of the server will never accidentally swallow tasks that complete right after the user taps `"Mark all as read"`.
   - **Why floor + explicit `viewed` IDs:** Because the newest ≤ 2,000 `newIDs` are **also** recorded in `viewedOrder` and sent in `viewed`, the newest tasks (including any sub-second fractional timestamp on `max(completedAt)`) are explicitly covered by ID, while every older task evicted past the 2,000-ID cap has `completedAt <= floor(maxCompletedAt)` and is covered by `viewedBefore`. Tasks completing even 100ms after `max(completedAt)` remain `.unseen`.
4. Update local state synchronously:
   - `viewedOrder = ViewedTasks.marking(newIDs, in: viewedOrder)`
   - `viewedTaskIDs = Set(viewedOrder)`
   - If `let w = watermarkSeconds`, advance `completedViewedBefore = max(completedViewedBefore, Date(timeIntervalSince1970: TimeInterval(w)))` and persist via `UserDefaults.standard.set(ViewedTasks.encodeBaseline(date), forKey: markKey(ViewedTasks.viewedBeforeKey))`.
   - Build `let toSend = ViewedTasks.marking(newIDs, in: viewedUnsent)` (guaranteed `toSend.count <= ViewedTasks.defaultCap` = 2,000, so `POST /api/task-views` never hits HTTP 400).
   - Clear `viewedUnsent = []` and call `saveViewed(server: serverURL)` (cancels any pending `viewedFlush` and writes `viewedOrder` to `UserDefaults`).
   - Increment `markAllViewedGen &+= 1`.
5. Capture `let c = client` and send:
   ```swift
   Task { try? await c.addTaskViews(TaskViews(viewed: toSend, viewedBefore: watermarkSeconds)) }
   ```

---

## Cross-Device Sync & Persistence

### Wire Format (`TaskViews`)

- **Swift (`ios/Sources/ClaudioCore/TaskViews.swift`):**
  - Add `public var viewedBefore: Int64?` (default `nil` in `init`). `JSON.decoder` / `JSON.encoder` already use `.convertFromSnakeCase` / `.convertToSnakeCase`, mapping `viewedBefore` ↔ `viewed_before`.
  - `isEmpty`: `viewed.isEmpty && opened.isEmpty && baseline == nil && viewedBefore == nil`.
  - `merging(_ other: TaskViews)`:
    - `viewedBefore: [viewedBefore, other.viewedBefore].compactMap(\.self).filter { $0 > 0 }.max()`
  - `missing(from server: TaskViews)`:
    - `viewedBefore: viewedBefore.flatMap { mine in mine > (server.viewedBefore ?? 0) ? mine : nil }`
- **Go server (`internal/model/model.go`, `internal/store/task_views.go`, `internal/api/task_views.go`):**
  - `model.TaskViews`: add `ViewedBefore int64 \`json:"viewed_before,omitempty"\``.
  - `taskViewSchema`: add a single-row table (uses `CREATE TABLE IF NOT EXISTS`, no migration needed):
    ```sql
    CREATE TABLE IF NOT EXISTS task_view_watermark (
        id INTEGER PRIMARY KEY CHECK (id = 1),
        at INTEGER NOT NULL -- unix seconds
    );
    ```
  - `Store.AddTaskViews`: if `v.ViewedBefore > 0`, upsert with `ON CONFLICT(id) DO UPDATE SET at = MAX(at, excluded.at)`.
  - `Store.TaskViews`: scan `SELECT COALESCE(MAX(at), 0) FROM task_view_watermark` into `v.ViewedBefore`.
  - `Server.addTaskViews`: clamp `v.ViewedBefore = max(v.ViewedBefore, 0)` before persisting and publishing `task_views.updated`.

### Sync Flows

- **Live sync (online):** Device A posts `POST /api/task-views` with `viewed` (≤ 2,000 IDs) and `viewed_before`. The server persists both and broadcasts `task_views.updated` over SSE. Device B's `InboxStore.apply(_ event:)` calls `merge(v)`, which merges `viewed`, advances `completedViewedBefore` (persisting to `UserDefaults`), and bumps `markAllViewedGen` if `viewedBefore` advanced—clearing Device B's badge and `NEW` divider immediately.
- **Offline / reconnect sync:** Local `UserDefaults` keeps both `viewedOrder` and `completedViewedBefore` per server (`PerServerKey`). On the next `syncViews()`, `views.missing(from: theirs)` sends any missing recent `viewed` IDs (≤ 2,000) and `viewedBefore` if local is newer than the server's.
- **Server switching:** `InboxStore.loadSeenMarks()` loads `completedViewedBefore` for the active `serverURL` (resetting to `nil` if the new server has none stored), so marks from one server never leak to another.
- **Backwards compatibility with older servers:** Older servers ignore unknown JSON fields on `POST /api/task-views` and omit `viewed_before` on `GET /api/task-views` (decoded as `nil`). Because the client still sends up to 2,000 `viewed` IDs alongside `viewed_before`, backlogs of ≤ 2,000 tasks sync identically against older servers.

---

## Files to Change

| File | Change |
| --- | --- |
| `ios/Sources/ClaudioCore/SeenTasks.swift` | Add batch `marking(_ newIDs: [Int64], in ids: [Int64], cap: Int)` |
| `ios/Sources/ClaudioCore/CompletedRowState.swift` | Add `viewedBefore` to `CompletedRowState.of` & `unseenCount`, add `unseenTasks(...)`, add `ViewedTasks.viewedBeforeKey`, `ViewedTasks.viewedBefore(stored:)`, and batch `ViewedTasks.marking(_:in:cap:)` |
| `ios/Sources/ClaudioCore/TaskViews.swift` | Add `viewedBefore: Int64?` to `TaskViews`, `isEmpty`, `merging(_:)`, and `missing(from:)` |
| `ios/Sources/Claudio/InboxStore.swift` | Persist/load `completedViewedBefore` per server, add `markAllViewedGen`, implement `markAllCompletedViewed()`, update `views`, `merge(_:)`, `completedRowState(_:)`, `unseenCompletedCount` |
| `ios/Sources/Claudio/InboxView.swift` | Add conditional `Divider()` + `"Mark all as read"` button in `CompletedTasksView.filterMenu`; reset `divider.begin()` on `store.markAllViewedGen` |
| `ios/Sources/Claudio/Mac/MacSidebar.swift` | Add conditional `.contextMenu` with `"Mark all as read"` on the `Completed` sidebar row |
| `internal/model/model.go` | Add `ViewedBefore int64` (`json:"viewed_before,omitempty"`) to `TaskViews` |
| `internal/store/task_views.go` | Add `task_view_watermark` table; persist `MAX` in `AddTaskViews` and read in `TaskViews` |
| `internal/api/task_views.go` | Clamp `v.ViewedBefore = max(v.ViewedBefore, 0)` in `addTaskViews` |

---

## Tests Needed

### Swift (`ios/Tests/ClaudioCoreTests/`)

- **`CompletedRowStateTests.swift`:**
  - `CompletedRowState.of`: `viewedBefore` marks tasks with `completedAt <= viewedBefore` as `.unopened` and `completedAt > viewedBefore` as `.unseen`; `.opened` still wins over `viewedBefore`; `nil` `viewedBefore` preserves existing behavior.
  - `CompletedRowState.unseenTasks` & `unseenCount`: excludes tasks at/before `viewedBefore`, deduplicates by `task.id`, sorts ascending by `task.id`, ignores non-`done` tasks.
  - Large backlog (> 2,000 tasks): marking 2,500 unseen tasks with `ViewedTasks.marking(_:in:cap:)` caps `viewedOrder` at 2,000 keeping the highest IDs (`501...2500`), and combining that capped set with `viewedBefore = floor(maxCompletedAt)` brings `unseenCount` to `0` while keeping already-opened tasks `.opened` and newer post-watermark tasks `.unseen`.
  - Eviction of previously viewed tasks: 1,800 viewed + 500 unseen with `viewedBefore` does not resurrect the 300 evicted older tasks as `.unseen`.
  - `ViewedTasks.marking(_:in:cap:)`: batch deduplication, order preservation (re-marked IDs move to the end), empty input, and cap enforcement.
  - `ViewedTasks.viewedBefore(stored:)`: valid `Double` round-trips, `nil` / `0` / negative / junk return `nil`; `viewedBeforeKey` is distinct from `storageKey` and `baselineKey`.
- **`TaskViewsTests.swift`:**
  - `merging(_:)` keeps `max(viewedBefore)` (opposite of `min(baseline)`), ignores `nil` or `0`.
  - `missing(from:)` sends `viewedBefore` only when local is strictly greater than server's, and returns `isEmpty == true` when equal or older.
  - `isEmpty` is `false` when only `viewedBefore` is set.
  - `ServerEvent` decoding of `task_views.updated` with `viewed_before`, and backwards-compatible decoding when `viewed_before` is omitted.
- **`CompletedNewDividerTests.swift`:**
  - Calling `visit.begin()` after marking all unseen tasks viewed clears the divider immediately in both flat and grouped-by-project lists, even when the visit was already `settled == true` and rows had previously been `markedHere`.

### Go (`internal/api/task_views_test.go`)

- `POST /api/task-views` with `viewed_before` persists it, advances only monotonically (`MAX`: an older `viewed_before` does not overwrite a newer one), returns it from `GET /api/task-views`, and publishes it in `task_views.updated`.
- Negative `viewed_before` is clamped to `0` before storing and publishing.
- `POST /api/task-views` with 2,000 `viewed` IDs plus `viewed_before` succeeds (`204`), while 2,001 `viewed` IDs still returns `400`.
