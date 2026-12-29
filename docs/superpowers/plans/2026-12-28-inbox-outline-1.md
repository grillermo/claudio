# Inbox Outline (Plan 1: ClaudioCore) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement all pure `ClaudioCore` data, grouping, formatting, tagging, expansion, and Mac reveal/selection rules for the Inbox outline, while keeping the existing SwiftUI app building and behaving identically until Plan 2 switches the views over.

**Architecture:** Split `completing` out of `running` in `InboxSections` (keeping Completing tasks visible in the current `OpenInboxList` and updating `DetailsApproval`), add a structured first-line helper on `TaskDisplay`, and add three focused `ClaudioCore` files (`InboxTags.swift`, `InboxOutline.swift`, `InboxExpansion.swift`) with comprehensive Swift Testing unit tests that run on Linux. `DraftGrouping` and `DraftExpansion` (and their tests) remain untouched for Plan 2 to remove once `OpenInboxList` and `InboxStore` switch to the new types.

**Tech Stack:** Swift 6.0, Foundation, Swift Testing (`Testing`), SwiftUI (minimal compatibility edit in `InboxView.swift`), `xtool` (`ios/build.sh`), SwiftPM Darwin cross-check (`scripts/check-macos-build`).

**Spec:** `docs/superpowers/specs/2026-12-28-inbox-outline-design.md`

**Neighbouring plan:** `docs/superpowers/plans/2026-12-28-inbox-outline-2.md` owns the SwiftUI outline views (`OpenInboxList` and its new row/tag views), `InboxStore.inboxExpansion`, removing `DraftGrouping` / `DraftExpansion` and their tests, and updating `README.md` / `ios/README.md`.

---

## Public API Contract for Plan 2

Plan 2 (`2026-12-28-inbox-outline-2.md`) relies on these exact public names and signatures in `ClaudioCore`:

### 1. `InboxSections` (`ios/Sources/ClaudioCore/InboxGrouping.swift`, `DetailsApproval.swift`)
- `InboxSections.completing: [ClaudioTask]` (default `[]` in `InboxSections.init`)
- `InboxSections.isEmpty` includes `completing.isEmpty`; `InboxSections.attentionCount(reviews:failedSends:)` stays unchanged (completing tasks do not count)
- `NextRunningTasks.select(from tasks: [ClaudioTask], excluding: Set<Int64> = []) -> [ClaudioTask]` (filters `displayStatus == "running"`)
- `NextCompletingTasks.select(from tasks: [ClaudioTask], excluding: Set<Int64> = []) -> [ClaudioTask]` (filters `displayStatus == "completing"`)
- `InboxSections.lists(_ route: InboxRoute) -> Bool` includes `completing`

### 2. First-line heading (`ios/Sources/ClaudioCore/TaskDisplay.swift`)
- `public struct TaskDisplay.InboxHeading: Hashable, Sendable` with `public var project: String?`, `public var title: String`
- `public static func TaskDisplay.inboxHeading(for task: ClaudioTask, projectTitle: String?) -> TaskDisplay.InboxHeading`
- `public static func TaskDisplay.inboxHeading(for group: InboxTaskGroup, projectTitle: String?) -> TaskDisplay.InboxHeading`
- `TaskDisplay.title(for:projectTitle:)` stays unchanged

### 3. Row tags (`ios/Sources/ClaudioCore/InboxTags.swift`, `InboxOutline.swift`)
- `public struct InboxTag: Identifiable, Hashable, Sendable`
  - `public enum Kind: String, Hashable, Sendable` (`.questions`, `.needsApproval`, `.notPlaced`, `.beingPlaced`, `.onHold`, `.forced`, `.version`, `.comments`, `.machine`, `.revising`, `.header`, `.sessionGone`)
  - `public enum Tone: String, Hashable, Sendable` (`.gray`, `.orange`, `.purple`)
  - `public enum Icon: Hashable, Sendable` (`.symbol(String)`, `.spinner`)
  - `public var kind: Kind`, `public var text: String`, `public var tone: Tone`, `public var icon: Icon`, `public var id: Kind`
- `public enum InboxTags`:
  - `public static func forTask(_ task: ClaudioTask?, questionCount: Int = 0) -> [InboxTag]`
  - `public static func forTaskGroup(_ group: InboxTaskGroup) -> [InboxTag]`
  - `public static func forReview(_ review: Review) -> [InboxTag]`
  - `public static func forQuestion(_ question: Question) -> [InboxTag]`
  - `public static func forItem(_ item: InboxOutlineItem) -> [InboxTag]`

### 4. Outline (`ios/Sources/ClaudioCore/InboxOutline.swift`)
- `public enum InboxStatus: String, CaseIterable, Hashable, Sendable`:
  - Cases in display order: `.needsReview`, `.reviews`, `.waitingForAnswer`, `.otherQuestions`, `.running`, `.completing`, `.drafts`
  - `public enum DefaultExpansion: Hashable, Sendable` (`.allOpen`, `.firstOpen`, `.allClosed`)
  - `public var defaultExpansion: DefaultExpansion`
- `public struct InboxAppKey: Hashable, Sendable` (`public var status: InboxStatus`, `public var app: String`)
- `public struct InboxOutlineItem: Identifiable, Hashable, Sendable`:
  - `public enum Payload: Hashable, Sendable` (`.task(ClaudioTask, projectTitle: String?)`, `.taskGroup(InboxTaskGroup, projectTitle: String?)`, `.review(Review)`, `.question(Question)`)
  - `public var status: InboxStatus`, `public var payload: Payload`
  - `public var id: String`, `public var route: InboxRoute`, `public var heading: TaskDisplay.InboxHeading`, `public var tags: [InboxTag]`
- `public struct InboxAppGroup: Identifiable, Hashable, Sendable` (`public var key: InboxAppKey`, `public var name: String`, `public var items: [InboxOutlineItem]`, `public var id: InboxAppKey`, `public var count: Int`)
- `public struct InboxStatusGroup: Identifiable, Hashable, Sendable` (`public var status: InboxStatus`, `public var title: String`, `public var apps: [InboxAppGroup]`, `public var id: InboxStatus`, `public var count: Int`)
- `public struct InboxOutline: Hashable, Sendable`:
  - `public static let noAppName = "No app"`
  - `public struct Location: Hashable, Sendable` (`public var itemID: String`, `public var appKey: InboxAppKey`, `public var rowRoute: InboxRoute`)
  - `public var groups: [InboxStatusGroup]`, `public var isEmpty: Bool`
  - `public init(groups: [InboxStatusGroup] = [])`
  - `public init(sections: InboxSections, pendingReviews: [Review], projectName: (ClaudioTask) -> String?)`
  - `public func group(for status: InboxStatus) -> InboxStatusGroup?`
  - `public func locate(_ route: InboxRoute?) -> Location?`
  - `public func lists(_ route: InboxRoute) -> Bool`

### 5. Expansion (`ios/Sources/ClaudioCore/InboxExpansion.swift`)
- `public struct InboxExpansion: Hashable, Sendable`:
  - `public init()`
  - `public func isExpanded(_ key: InboxAppKey, isFirst: Bool) -> Bool`
  - `public func isExpanded(_ key: InboxAppKey, in outline: InboxOutline) -> Bool`
  - `public mutating func toggle(_ key: InboxAppKey, in outline: InboxOutline)`
  - `public func visibleItems(in app: InboxAppGroup, of group: InboxStatusGroup) -> [InboxOutlineItem]`
  - `public mutating func reveal(_ location: InboxOutline.Location?, in outline: InboxOutline)`
  - `public func selection(from current: InboxRoute?, to proposed: InboxRoute?, in outline: InboxOutline) -> InboxRoute?`

---

## Testing & Verification on Linux

- **`ClaudioCore` unit tests (Linux):**
  ```bash
  cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
  ```
- **`Claudio` SwiftUI target (does not build under Linux `swift test`):**
  Verify the compatibility change in `ios/Sources/Claudio/InboxView.swift` using both cross-platform build checks on the PC:
  - `ios/build.sh` — builds the iOS `Claudio` target with `xtool dev build`.
  - `scripts/check-macos-build` — type-checks `ClaudioCore` + `Claudio` for `arm64-apple-macosx` against xtool's Darwin SDK (also run by `./.claudio/check`).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `ios/Sources/ClaudioCore/InboxGrouping.swift` | Modify | Split `completing` from `running` in `InboxSections` by `displayStatus`; add `NextCompletingTasks`; update `NextRunningTasks` and `isEmpty` |
| `ios/Sources/ClaudioCore/DetailsApproval.swift` | Modify | Include `completing` in `InboxSections.lists(_:)` |
| `ios/Sources/Claudio/InboxView.swift` | Modify | Keep Completing tasks displayed in the existing `"Running"` section of `OpenInboxList` |
| `ios/Tests/ClaudioCoreTests/InboxGroupingTests.swift` | Modify | Update running tests and add completing tests (`displayStatus`, `isEmpty`, open-question precedence) |
| `ios/Tests/ClaudioCoreTests/AttentionCountTests.swift` | Modify | Verify `completing` leaves `attentionCount` unchanged in combined cases |
| `ios/Tests/ClaudioCoreTests/DetailsApprovalTests.swift` | Modify | Verify `InboxSections.lists(_:)` returns `true` for `completing` tasks |
| `ios/Sources/ClaudioCore/TaskDisplay.swift` | Modify | Add `TaskDisplay.InboxHeading` and `TaskDisplay.inboxHeading(for:projectTitle:)` (+ `InboxTaskGroup` overload) |
| `ios/Tests/ClaudioCoreTests/TaskDisplayTests.swift` | Modify | Unit tests for `TaskDisplay.inboxHeading` across all spec cases |
| `ios/Sources/ClaudioCore/InboxTags.swift` | Create | `InboxTag` and `InboxTags` (`forTask`, `forTaskGroup`, `forReview`, `forQuestion`) |
| `ios/Tests/ClaudioCoreTests/InboxTagsTests.swift` | Create | Unit tests for every tag condition, ordering, and absence of session name |
| `ios/Sources/ClaudioCore/InboxOutline.swift` | Create | `InboxStatus`, `InboxAppKey`, `InboxOutlineItem`, `InboxAppGroup`, `InboxStatusGroup`, `InboxOutline`, and `InboxTags.forItem(_:)` |
| `ios/Tests/ClaudioCoreTests/InboxOutlineTests.swift` | Create | Unit tests for status/app/item ordering, project-clustered drafts, `"No app"`, counts, titles, and `locate(_:)` |
| `ios/Sources/ClaudioCore/InboxExpansion.swift` | Create | `InboxExpansion` starting rules, overrides, dynamic first-app shift, reveal, and Mac selection |
| `ios/Tests/ClaudioCoreTests/InboxExpansionTests.swift` | Create | Unit tests for starting states, toggles, empty/return persistence, reveal, and selection across group moves |

**Explicitly untouched in Plan 1:** `DraftGrouping.swift`, `DraftExpansion.swift`, `DraftGroupingTests.swift`, `DraftExpansionTests.swift`, `InboxStore.swift`, `MacRootView.swift`, `TaskDisplay.title(for:projectTitle:)`.

---

### Task 1: Split `completing` from `running` in `InboxSections` and keep current UI intact

**Files:**
- Modify: `ios/Sources/ClaudioCore/InboxGrouping.swift`
- Modify: `ios/Sources/ClaudioCore/DetailsApproval.swift`
- Modify: `ios/Sources/Claudio/InboxView.swift:564-607`
- Test: `ios/Tests/ClaudioCoreTests/InboxGroupingTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/AttentionCountTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/DetailsApprovalTests.swift`

- [ ] **Step 1: Write and update failing unit tests**

1. In `ios/Tests/ClaudioCoreTests/InboxGroupingTests.swift`:
   - Add `#expect(s.completing.isEmpty)` inside `tasksWithoutOpenQuestionsAreNotListed()`.
   - Replace `nextRunningKeepsOnlyRunningAndCompletingOldestStartedFirst()`, `nextRunningSkipsExcludedTasksAndDeduplicatesById()`, `groupListsARunningTaskWithOpenQuestionsOnlyInItsTaskGroup()`, and `sectionsWithOnlyRunningAreNotEmpty()` (currently lines 82–158) with:

```swift
@Test func nextRunningAndCompletingSplitByDisplayStatusOldestStartedFirst() {
    let tasks = [
        task(1, status: "running", created: 1, started: 30),
        task(2, status: "queued", created: 1, started: 5),
        task(3, status: "cancelled", created: 1, started: 1),
        task(4, status: "completing", created: 100, started: 10),
        task(5, status: "draft", created: 1, started: 2),
        task(6, status: "done", created: 1, started: 3),
        task(7, status: "needs_review", created: 1, started: 4),
        task(8, status: "on_hold", created: 1, started: 6),
        task(9, status: "running", created: 50, started: 10),
        task(10, status: "running", created: 15, started: nil),
        task(11, status: "completing", created: 20, started: nil),
        // Server display_status wins over raw status (ios/AGENTS.md).
        ClaudioTask(id: 12, app: "claudio", title: "T12", prompt: "p", status: "running",
                    createdAt: Date(timeIntervalSince1970: 5),
                    startedAt: Date(timeIntervalSince1970: 15), displayStatus: "completing"),
    ]
    #expect(NextRunningTasks.select(from: tasks).map(\.id) == [9, 10, 1])
    #expect(NextCompletingTasks.select(from: tasks).map(\.id) == [4, 12, 11])
}

@Test func nextRunningAndCompletingSkipExcludedTasksAndDeduplicateById() {
    let tasks = [
        task(1, status: "running", created: 1, started: 10),
        task(2, status: "running", created: 2, started: 20),
        task(2, status: "running", created: 2, started: 20),
        task(3, status: "completing", created: 3, started: 15),
        task(3, status: "completing", created: 3, started: 15),
        task(4, status: "completing", created: 4, started: 25),
    ]
    #expect(NextRunningTasks.select(from: tasks, excluding: [1]).map(\.id) == [2])
    #expect(NextRunningTasks.select(from: []).isEmpty)
    #expect(NextCompletingTasks.select(from: tasks, excluding: [3]).map(\.id) == [4])
    #expect(NextCompletingTasks.select(from: []).isEmpty)
}

@Test func groupSeparatesRunningAndCompletingAndKeepsOpenQuestionTasksInTaskGroups() {
    let tasks = [
        task(10, status: "running", created: 1, started: 10),
        task(11, status: "running", created: 2, started: 20),
        task(12, status: "completing", created: 3, started: 15),
        task(16, status: "completing", created: 4, started: 12),
        task(13, status: "cancelled", created: 0, started: 1),
        task(14, status: "done", created: 0, started: 2),
        task(15, status: "needs_review", created: 0, started: 3),
    ]
    let s = InboxSections.group(open: [question(1, task: 10), question(2, task: 16)], tasks: tasks)
    #expect(s.taskGroups.map(\.taskId) == [10, 16])
    #expect(s.running.map(\.id) == [11])
    #expect(s.completing.map(\.id) == [12])
    #expect(s.needsReview.map(\.id) == [15])
    #expect(!s.isEmpty)
}

@Test func nextReviewKeepsOnlyNeedsReviewOldestFirstDedupedAndExcluded() {
    let tasks = [
        task(1, status: "needs_review", created: 30),
        task(2, status: "running", created: 1),
        task(3, status: "needs_review", created: 10),
        task(3, status: "needs_review", created: 10),
        task(4, status: "done", created: 2),
        task(5, status: "needs_review", created: 10),
        task(6, status: "needs_review", created: 5),
    ]
    #expect(NextReviewTasks.select(from: tasks).map(\.id) == [6, 3, 5, 1])
    #expect(NextReviewTasks.select(from: tasks, excluding: [6]).map(\.id) == [3, 5, 1])
    #expect(NextReviewTasks.select(from: []).isEmpty)
}

@Test func sectionsWithOnlyNeedsReviewAreNotEmptyAndAReviewTaskWithQuestionsStaysInItsGroup() {
    let only = InboxSections.group(open: [], tasks: [task(1, status: "needs_review", created: 1)])
    #expect(only.needsReview.map(\.id) == [1])
    #expect(!only.isEmpty)
    let grouped = InboxSections.group(open: [question(1, task: 1)], tasks: [task(1, status: "needs_review", created: 1)])
    #expect(grouped.needsReview.isEmpty)
    #expect(grouped.taskGroups.map(\.taskId) == [1])
}

@Test func sectionsWithOnlyRunningOrOnlyCompletingAreNotEmpty() {
    let onlyRunning = InboxSections.group(open: [], tasks: [task(1, status: "running", created: 1, started: 5)])
    #expect(onlyRunning.running.map(\.id) == [1])
    #expect(onlyRunning.completing.isEmpty)
    #expect(onlyRunning.taskGroups.isEmpty)
    #expect(onlyRunning.taskless.isEmpty)
    #expect(onlyRunning.drafts.isEmpty)
    #expect(!onlyRunning.isEmpty)

    let onlyCompleting = InboxSections.group(open: [], tasks: [task(2, status: "completing", created: 1, started: 5)])
    #expect(onlyCompleting.completing.map(\.id) == [2])
    #expect(onlyCompleting.running.isEmpty)
    #expect(!onlyCompleting.isEmpty)
}
```

2. In `ios/Tests/ClaudioCoreTests/AttentionCountTests.swift`, update `everythingAddsUp()` to also include a completing task (and verify the total stays `6`):

```swift
    @Test func everythingAddsUp() throws {
        let tasks = [
            task(1, "running"), task(2, "needs_review"), approvable(3),
            task(4, "running"), task(5, "draft"), task(6, "completing"),
        ]
        let total = count(
            open: [question(1, task: 1), question(2, task: 1), question(3)],
            tasks: tasks,
            reviews: [try review(1, .open), try review(2, .revising)],
            failedSends: 1
        )
        // Task 1, question 3, task 2, draft 3, review 1 and the failed send.
        #expect(total == 6)
    }
```

3. In `ios/Tests/ClaudioCoreTests/DetailsApprovalTests.swift`, update `inbox(...)` and `inboxSectionsListTheRoutesOfTheirRows()` to include `completing`:

```swift
private func inbox(
    needsReview: [ClaudioTask] = [],
    running: [ClaudioTask] = [],
    completing: [ClaudioTask] = [],
    drafts: [ClaudioTask] = []
) -> InboxSections {
    InboxSections(
        needsReview: needsReview,
        taskGroups: [],
        taskless: [],
        running: running,
        completing: completing,
        drafts: drafts
    )
}
```

and:

```swift
@Test func inboxSectionsListTheRoutesOfTheirRows() {
    let sections = InboxSections(
        needsReview: [task(1, "needs_review")],
        taskGroups: [InboxTaskGroup(taskId: 4, task: nil, questions: [])],
        taskless: [],
        running: [task(2, "running")],
        completing: [task(5, "completing")],
        drafts: [task(3, "draft")]
    )
    #expect([1, 2, 3, 5].allSatisfy { sections.lists(.taskDetail($0)) })
    #expect(sections.lists(.task(4)))
    #expect(!sections.lists(.taskDetail(4)) && !sections.lists(.task(1)) && !sections.lists(.review(1)))
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter "InboxGroupingTests|AttentionCountTests|DetailsApprovalTests"
```

Expected: FAIL to compile (`cannot find 'NextCompletingTasks' in scope`, `value of type 'InboxSections' has no member 'completing'`).

- [ ] **Step 3: Implement the `completing` split in `InboxGrouping.swift` and `DetailsApproval.swift`**

1. In `ios/Sources/ClaudioCore/InboxGrouping.swift`:
   - Update `InboxSections` (lines 29–103) to add `public var completing: [ClaudioTask]`, include `completing: [ClaudioTask] = []` in `init`, include `completing.isEmpty` in `isEmpty`, and populate `completing: NextCompletingTasks.select(from: tasks, excluding: groupedTaskIds)` in `group(open:tasks:)`. Leave `attentionCount(reviews:failedSends:)` untouched.
   - Update `NextRunningTasks` and add `NextCompletingTasks` (lines 120–139):

```swift
/// The Next segment's sections: tasks that need review (stuck: a merge conflict, a failed
/// check, a task that could not start), tasks with open questions, questions with no task,
/// running tasks, completing tasks, then draft tasks (not yet approved or queued) that have no
/// open question.
public struct InboxSections: Hashable, Sendable {
    public var needsReview: [ClaudioTask]
    public var taskGroups: [InboxTaskGroup]
    public var taskless: [Question]
    public var running: [ClaudioTask]
    public var completing: [ClaudioTask]
    public var drafts: [ClaudioTask]

    public init(
        needsReview: [ClaudioTask] = [],
        taskGroups: [InboxTaskGroup],
        taskless: [Question],
        running: [ClaudioTask] = [],
        completing: [ClaudioTask] = [],
        drafts: [ClaudioTask] = []
    ) {
        self.needsReview = needsReview
        self.taskGroups = taskGroups
        self.taskless = taskless
        self.running = running
        self.completing = completing
        self.drafts = drafts
    }
```

```swift
    public var isEmpty: Bool {
        needsReview.isEmpty && taskGroups.isEmpty && taskless.isEmpty
            && running.isEmpty && completing.isEmpty && drafts.isEmpty
    }
```

```swift
        return InboxSections(
            needsReview: NextReviewTasks.select(from: tasks, excluding: groupedTaskIds),
            taskGroups: groups,
            taskless: taskless.sorted { $0.id < $1.id },
            running: NextRunningTasks.select(from: tasks, excluding: groupedTaskIds),
            completing: NextCompletingTasks.select(from: tasks, excluding: groupedTaskIds),
            drafts: NextDraftTasks.select(from: tasks, excluding: groupedTaskIds)
        )
```

```swift
/// Selects the running tasks listed in the Next segment's Running section.
public enum NextRunningTasks {
    /// Returns tasks whose server display_status is "running", deduped by id, excluding any
    /// id in `excluding` (tasks already listed under their open questions), oldest started first
    /// (falling back to createdAt when startedAt is nil, and by id on ties).
    public static func select(from tasks: [ClaudioTask], excluding: Set<Int64> = []) -> [ClaudioTask] {
        selectByStart(from: tasks, displayStatus: "running", excluding: excluding)
    }

    fileprivate static func selectByStart(
        from tasks: [ClaudioTask], displayStatus: String, excluding: Set<Int64>
    ) -> [ClaudioTask] {
        var seen = Set<Int64>()
        return tasks
            .filter {
                $0.displayStatus == displayStatus
                    && !excluding.contains($0.id)
                    && seen.insert($0.id).inserted
            }
            .sorted { lhs, rhs in
                let lDate = lhs.startedAt ?? lhs.createdAt
                let rDate = rhs.startedAt ?? rhs.createdAt
                if lDate != rDate { return lDate < rDate }
                return lhs.id < rhs.id
            }
    }
}

/// Selects the completing tasks listed in the Next segment's Completing section.
public enum NextCompletingTasks {
    /// Returns tasks whose server display_status is "completing", deduped by id, excluding any
    /// id in `excluding` (tasks already listed under their open questions), oldest started first
    /// (falling back to createdAt when startedAt is nil, and by id on ties).
    public static func select(from tasks: [ClaudioTask], excluding: Set<Int64> = []) -> [ClaudioTask] {
        NextRunningTasks.selectByStart(from: tasks, displayStatus: "completing", excluding: excluding)
    }
}
```

2. In `ios/Sources/ClaudioCore/DetailsApproval.swift` (line 54), add `completing` to `InboxSections.lists(_:)`:

```swift
extension InboxSections {
    /// Whether a row of these sections opens `route`. A draft counts also while its project's
    /// section is collapsed. Reviews are not part of the sections.
    public func lists(_ route: InboxRoute) -> Bool {
        switch route {
        case .task(let id): taskGroups.contains { $0.taskId == id }
        case .taskDetail(let id): [needsReview, running, completing, drafts].contains { $0.contains { $0.id == id } }
        case .question(let question): taskless.contains { $0.id == question.id }
        case .review: false
        }
    }
}
```

- [ ] **Step 4: Keep Completing tasks shown in the current `OpenInboxList` (`InboxView.swift`)**

Every caller of `InboxSections.running` was checked: only `DetailsApproval.swift` (updated above) and `OpenInboxList` in `ios/Sources/Claudio/InboxView.swift` read it (`AppSummary.running` and `OrchestrateQueue.running` are unrelated).

In `ios/Sources/Claudio/InboxView.swift` inside `OpenInboxList.body` (around lines 564–607), compute `runningTasks` combining `sections.running` and `sections.completing` in the same oldest-started-first order so the current UI keeps showing Completing tasks until Plan 2 replaces `OpenInboxList`:

```swift
    var body: some View {
        let draftSections = DraftGrouping.sections(sections.drafts, projectName: store.projectTitle(for:))
        let runningTasks = (sections.running + sections.completing).sorted { lhs, rhs in
            let lDate = lhs.startedAt ?? lhs.createdAt
            let rDate = rhs.startedAt ?? rhs.createdAt
            return lDate != rDate ? lDate < rDate : lhs.id < rhs.id
        }
        SelectableList(selection: listSelection(draftSections)) {
```

And replace the `if !sections.running.isEmpty` block (lines 597–605) with:

```swift
            if !runningTasks.isEmpty {
                Section("Running") {
                    ForEach(runningTasks) { task in
                        NavigationLink(value: InboxRoute.taskDetail(task.id)) {
                            RunningTaskRow(task: task, projectTitle: store.projectTitle(for: task))
                        }
                    }
                }
            }
```

- [ ] **Step 5: Run Core tests and SwiftUI compile checks**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```
Expected: PASS with 0 failures.

Verify the `Claudio` SwiftUI target (which does not build under Linux `swift test`):
```bash
ios/build.sh && scripts/check-macos-build
```
Expected: both exit 0 cleanly.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/ClaudioCore/InboxGrouping.swift \
        ios/Sources/ClaudioCore/DetailsApproval.swift \
        ios/Sources/Claudio/InboxView.swift \
        ios/Tests/ClaudioCoreTests/InboxGroupingTests.swift \
        ios/Tests/ClaudioCoreTests/AttentionCountTests.swift \
        ios/Tests/ClaudioCoreTests/DetailsApprovalTests.swift
git commit -m "feat(core): split completing tasks from running in InboxSections"
```

---

### Task 2: Add `TaskDisplay.inboxHeading` for Inbox row first lines

**Files:**
- Modify: `ios/Sources/ClaudioCore/TaskDisplay.swift`
- Test: `ios/Tests/ClaudioCoreTests/TaskDisplayTests.swift`

- [ ] **Step 1: Write failing unit tests**

Append these tests to `ios/Tests/ClaudioCoreTests/TaskDisplayTests.swift`:

```swift
@Test func inboxHeadingSeparatesProjectAndTitle() {
    let task = ClaudioTask(
        id: 12, app: "claudio", projectId: 3, projectTitle: "Tele playback",
        title: "Execute plan 6: downloads", prompt: "p"
    )
    #expect(
        TaskDisplay.inboxHeading(for: task, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: "Tele playback", title: "Execute plan 6: downloads")
    )

    let fromStore = ClaudioTask(id: 13, app: "claudio", projectId: 3, title: "Add a month picker", prompt: "p")
    #expect(
        TaskDisplay.inboxHeading(for: fromStore, projectTitle: "  Statistics by month ")
            == TaskDisplay.InboxHeading(project: "Statistics by month", title: "Add a month picker")
    )
}

@Test func inboxHeadingOmitsProjectWhenNoneIsKnown() {
    let task = ClaudioTask(id: 14, app: "claudio", title: "Shake the phone to report a bug", prompt: "p")
    #expect(
        TaskDisplay.inboxHeading(for: task, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: nil, title: "Shake the phone to report a bug")
    )
    #expect(
        TaskDisplay.inboxHeading(for: task, projectTitle: "  ")
            == TaskDisplay.InboxHeading(project: nil, title: "Shake the phone to report a bug")
    )
}

@Test func inboxHeadingFormatsDeployTasksWithProjectOrFallsBackToOwnTitle() {
    let withTaskProject = ClaudioTask(
        id: 7, app: "media-server", projectId: 3, projectTitle: "Tele playback",
        kind: "deploy", title: "Integrate, deploy and notify", prompt: "Ship it."
    )
    #expect(
        TaskDisplay.inboxHeading(for: withTaskProject, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: "Tele playback", title: "Deploy")
    )

    let fromStore = deployTask(prompt: "Ship it.")
    #expect(
        TaskDisplay.inboxHeading(for: fromStore, projectTitle: "Voice input")
            == TaskDisplay.InboxHeading(project: "Voice input", title: "Deploy")
    )

    let fromPrompt = deployTask()
    #expect(
        TaskDisplay.inboxHeading(for: fromPrompt, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: "App graph: follow-up button", title: "Deploy")
    )

    let noProject = deployTask(prompt: "Ship it.")
    #expect(
        TaskDisplay.inboxHeading(for: noProject, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: nil, title: "Integrate, deploy and notify")
    )

    let untitledDeploy = ClaudioTask(
        id: 1244, app: "claudio", kind: "deploy", title: "  ", prompt: "Ship it."
    )
    #expect(
        TaskDisplay.inboxHeading(for: untitledDeploy, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: nil, title: "Task #1244")
    )
}

@Test func inboxHeadingFallsBackToTaskNumberWhenTitleIsMissing() {
    let untitled = ClaudioTask(id: 1244, app: "claudio", title: " \n ", prompt: "p")
    #expect(
        TaskDisplay.inboxHeading(for: untitled, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: nil, title: "Task #1244")
    )

    let untitledInProject = ClaudioTask(
        id: 1244, app: "claudio", projectId: 3, projectTitle: "Alpha", title: "", prompt: "p"
    )
    #expect(
        TaskDisplay.inboxHeading(for: untitledInProject, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: "Alpha", title: "Task #1244")
    )

    let missingTaskGroup = InboxTaskGroup(taskId: 99, task: nil, questions: [])
    #expect(
        TaskDisplay.inboxHeading(for: missingTaskGroup, projectTitle: "Ignored")
            == TaskDisplay.InboxHeading(project: nil, title: "Task #99")
    )
}
```

- [ ] **Step 2: Run the new tests to verify they fail**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter "inboxHeading"
```

Expected: FAIL to compile (`type 'TaskDisplay' has no member 'inboxHeading'`, `'InboxHeading' is not a member type of enum 'ClaudioCore.TaskDisplay'`).

- [ ] **Step 3: Implement `TaskDisplay.InboxHeading` and `TaskDisplay.inboxHeading`**

In `ios/Sources/ClaudioCore/TaskDisplay.swift`, add the following directly after `projectName(for:fallback:)` (leaving `title(for:projectTitle:)` untouched):

```swift
    /// The two parts of an Inbox task row's first line: an optional project name (shown before a
    /// colon in secondary gray) and the task title (shown in heavier primary text).
    public struct InboxHeading: Hashable, Sendable {
        public var project: String?
        public var title: String

        public init(project: String?, title: String) {
            self.project = project
            self.title = title
        }
    }

    /// Returns the project and title separately for an Inbox row.
    ///
    /// - Deploy tasks show `project: "Deploy"` using the task's project name or, failing that,
    ///   the project name parsed from its prompt. If neither has one, `project` is nil and `title`
    ///   is the task's own title (or `"Task #id"` when empty).
    /// - All other tasks show their project name (when known) and their own title (or `"Task #id"`).
    public static func inboxHeading(for task: ClaudioTask, projectTitle: String?) -> InboxHeading {
        let own = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let fallbackTitle = own.isEmpty ? "Task #\(task.id)" : own
        let resolvedProject = projectName(for: task, fallback: projectTitle)
        if task.taskKind == .deploy {
            if let name = resolvedProject ?? projectTitleInPrompt(task.prompt) {
                return InboxHeading(project: name, title: "Deploy")
            }
            return InboxHeading(project: nil, title: fallbackTitle)
        }
        return InboxHeading(project: resolvedProject, title: fallbackTitle)
    }

    /// Returns the project and title separately for a task group in "Waiting for your answer".
    /// Falls back to `group.title` (`"Task #id"`) with no project when the task is not loaded.
    public static func inboxHeading(for group: InboxTaskGroup, projectTitle: String?) -> InboxHeading {
        if let task = group.task {
            return inboxHeading(for: task, projectTitle: projectTitle)
        }
        return InboxHeading(project: nil, title: group.title)
    }
```

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter TaskDisplayTests
```

Expected: PASS (all existing and new `TaskDisplayTests` pass).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/TaskDisplay.swift ios/Tests/ClaudioCoreTests/TaskDisplayTests.swift
git commit -m "feat(core): add TaskDisplay.inboxHeading for Inbox outline rows"
```

---

### Task 3: Add `InboxTag` and `InboxTags` for tasks, documents, and questions

**Files:**
- Create: `ios/Sources/ClaudioCore/InboxTags.swift`
- Test: `ios/Tests/ClaudioCoreTests/InboxTagsTests.swift`

- [ ] **Step 1: Write failing unit tests**

Create `ios/Tests/ClaudioCoreTests/InboxTagsTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct InboxTagsTests {
    private static let reviewJSON = """
    {"id":42,"version":2,"app":"claudio","title":"Mint wash on deploy rows","summary":"",
     "attention":"silent","status":"open","annotation_count":3,"url":"http://h/r/42",
     "created_at":"2026-12-28T10:00:00Z","machine":"pc"}
    """

    private func makeReview(
        id: Int64 = 42,
        version: Int = 2,
        annotationCount: Int = 0,
        machine: String? = nil,
        status: ReviewStatus = .open,
        revisionTaskId: Int64? = nil
    ) -> Review {
        var r = try! JSON.decoder.decode(Review.self, from: Data(Self.reviewJSON.utf8))
        r.id = id
        r.version = version
        r.annotationCount = annotationCount
        r.machine = machine
        r.status = status
        r.revisionTaskId = revisionTaskId
        return r
    }

    private func makeQuestion(
        id: Int64 = 1,
        header: String = "Colors",
        machine: String = "pc",
        stale: Bool = false
    ) -> Question {
        Question(
            id: id, sessionId: "s\(id)", taskId: nil, machine: machine, cwd: "/c/vvterm",
            app: "vvterm", question: "Which color scheme?", header: header, options: [],
            multiSelect: false, summary: "", attention: "silent", status: "open",
            stale: stale, answer: nil, createdAt: Date(timeIntervalSince1970: Double(id)),
            answeredAt: nil
        )
    }

    @Test func plainTaskHasNoTags() {
        let task = ClaudioTask(id: 1, app: "claudio", title: "Run", prompt: "p", status: "running")
        #expect(InboxTags.forTask(task).isEmpty)
    }

    @Test func taskTagsFollowExactSpecOrderAndColors() {
        let unplacedHeld = ClaudioTask(
            id: 1, app: "claudio", projectId: nil, title: "Held draft", prompt: "p",
            status: "on_hold", orchestratorNeeded: true, tmuxSession: "claudio-task-1",
            prevStatus: "draft", needsApproval: true, displayStatus: "draft", forced: true
        )
        let tags = InboxTags.forTask(unplacedHeld, questionCount: 2)
        #expect(tags == [
            InboxTag(kind: .questions, text: "2 questions", tone: .orange, icon: .symbol("text.bubble")),
            InboxTag(kind: .needsApproval, text: "Needs approval", tone: .orange, icon: .symbol("hand.raised.fill")),
            InboxTag(kind: .notPlaced, text: "Not placed yet", tone: .gray, icon: .symbol("hourglass")),
            InboxTag(kind: .onHold, text: "On hold while you edit", tone: .gray, icon: .symbol("lock")),
            InboxTag(kind: .forced, text: "Forced", tone: .orange, icon: .symbol("bolt.fill")),
        ])
    }

    @Test func singularQuestionAndBeingPlacedTag() {
        let placing = ClaudioTask(
            id: 2, app: "claudio", projectId: nil, title: "Placing", prompt: "p",
            status: "draft", orchestratorNeeded: true, beingPlaced: true
        )
        let tags = InboxTags.forTask(placing, questionCount: 1)
        #expect(tags == [
            InboxTag(kind: .questions, text: "1 question", tone: .orange, icon: .symbol("text.bubble")),
            InboxTag(kind: .beingPlaced, text: "Being placed", tone: .purple, icon: .symbol("sparkles")),
        ])
    }

    @Test func taskGroupWithMissingTaskStillShowsQuestionCountTag() {
        let group = InboxTaskGroup(taskId: 99, task: nil, questions: [makeQuestion(id: 1), makeQuestion(id: 2)])
        #expect(InboxTags.forTaskGroup(group) == [
            InboxTag(kind: .questions, text: "2 questions", tone: .orange, icon: .symbol("text.bubble")),
        ])
    }

    @Test func noTagEverContainsTheSessionName() {
        let session = "claudio-media-server-42"
        let task = ClaudioTask(
            id: 42, app: "media-server", title: "Work", prompt: "p", status: "running",
            tmuxSession: session, needsApproval: false, forced: true
        )
        let tags = InboxTags.forTask(task, questionCount: 1)
        #expect(tags.map(\.kind) == [.questions, .forced])
        #expect(tags.allSatisfy { !$0.text.contains(session) })
    }

    @Test func documentTagsIncludeVersionCommentsMachineAndRevisingSpinner() {
        let minimal = makeReview(version: 1, annotationCount: 0, machine: "  ", status: .open)
        #expect(InboxTags.forReview(minimal) == [
            InboxTag(kind: .version, text: "Version 1", tone: .gray, icon: .symbol("doc.text")),
        ])

        let oneComment = makeReview(version: 2, annotationCount: 1, machine: "pc", status: .open)
        #expect(InboxTags.forReview(oneComment) == [
            InboxTag(kind: .version, text: "Version 2", tone: .gray, icon: .symbol("doc.text")),
            InboxTag(kind: .comments, text: "1 comment", tone: .gray, icon: .symbol("text.bubble")),
            InboxTag(kind: .machine, text: "pc", tone: .gray, icon: .symbol("terminal")),
        ])

        let revising = makeReview(
            version: 3, annotationCount: 4, machine: "macmini",
            status: .revising, revisionTaskId: 1250
        )
        #expect(InboxTags.forReview(revising) == [
            InboxTag(kind: .version, text: "Version 3", tone: .gray, icon: .symbol("doc.text")),
            InboxTag(kind: .comments, text: "4 comments", tone: .gray, icon: .symbol("text.bubble")),
            InboxTag(kind: .machine, text: "macmini", tone: .gray, icon: .symbol("terminal")),
            InboxTag(kind: .revising, text: "Revising · task #1250", tone: .gray, icon: .spinner),
        ])

        let revisingNoTask = makeReview(version: 1, annotationCount: 0, machine: nil, status: .revising, revisionTaskId: nil)
        #expect(InboxTags.forReview(revisingNoTask).last == InboxTag(kind: .revising, text: "Revising", tone: .gray, icon: .spinner))
    }

    @Test func otherQuestionTagsIncludeHeaderMachineAndSessionGone() {
        let fresh = makeQuestion(header: "Colors", machine: "pc", stale: false)
        #expect(InboxTags.forQuestion(fresh) == [
            InboxTag(kind: .header, text: "Colors", tone: .gray, icon: .symbol("text.bubble")),
            InboxTag(kind: .machine, text: "pc", tone: .gray, icon: .symbol("terminal")),
        ])

        let stale = makeQuestion(header: " ", machine: "macmini", stale: true)
        #expect(InboxTags.forQuestion(stale) == [
            InboxTag(kind: .machine, text: "macmini", tone: .gray, icon: .symbol("terminal")),
            InboxTag(kind: .sessionGone, text: "session gone", tone: .orange, icon: .symbol("exclamationmark.triangle")),
        ])
    }
}
```

- [ ] **Step 2: Run the new tests to verify they fail**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter InboxTagsTests
```

Expected: FAIL to compile (`cannot find 'InboxTags' in scope`, `cannot find 'InboxTag' in scope`).

- [ ] **Step 3: Create `ios/Sources/ClaudioCore/InboxTags.swift`**

Write `ios/Sources/ClaudioCore/InboxTags.swift`:

```swift
import Foundation

/// One outlined tag shown beneath an Inbox row's first line.
public struct InboxTag: Identifiable, Hashable, Sendable {
    public enum Kind: String, Hashable, Sendable {
        case questions
        case needsApproval
        case notPlaced
        case beingPlaced
        case onHold
        case forced
        case version
        case comments
        case machine
        case revising
        case header
        case sessionGone
    }

    public enum Tone: String, Hashable, Sendable {
        case gray
        case orange
        case purple
    }

    public enum Icon: Hashable, Sendable {
        case symbol(String)
        case spinner
    }

    public var kind: Kind
    public var text: String
    public var tone: Tone
    public var icon: Icon

    public var id: Kind { kind }

    public init(kind: Kind, text: String, tone: Tone, icon: Icon) {
        self.kind = kind
        self.text = text
        self.tone = tone
        self.icon = icon
    }
}

/// Computes the ordered tags shown on Inbox rows (tasks, documents, and taskless questions).
/// Session names are intentionally never shown as tags.
public enum InboxTags {
    /// Ordered tags for a task row (or a task in "Waiting for your answer" with `questionCount > 0`):
    /// 1. `N questions` (orange)
    /// 2. `Needs approval` (orange)
    /// 3. `Not placed yet` (gray) or `Being placed` (purple)
    /// 4. `On hold while you edit` (gray)
    /// 5. `Forced` (orange)
    public static func forTask(_ task: ClaudioTask?, questionCount: Int = 0) -> [InboxTag] {
        var tags: [InboxTag] = []
        if questionCount > 0 {
            let text = questionCount == 1 ? "1 question" : "\(questionCount) questions"
            tags.append(InboxTag(kind: .questions, text: text, tone: .orange, icon: .symbol("text.bubble")))
        }
        guard let task else { return tags }
        if TaskApproval.isNeeded(task) {
            tags.append(InboxTag(
                kind: .needsApproval,
                text: TaskApproval.tagText,
                tone: .orange,
                icon: .symbol("hand.raised.fill")
            ))
        }
        if TaskDisplay.isAwaitingOrchestrator(task) {
            if task.beingPlaced {
                tags.append(InboxTag(
                    kind: .beingPlaced,
                    text: TaskDisplay.beingPlacedText,
                    tone: .purple,
                    icon: .symbol("sparkles")
                ))
            } else {
                tags.append(InboxTag(
                    kind: .notPlaced,
                    text: TaskDisplay.awaitingOrchestratorText,
                    tone: .gray,
                    icon: .symbol("hourglass")
                ))
            }
        }
        if task.status == TaskHold.onHoldStatus {
            tags.append(InboxTag(
                kind: .onHold,
                text: TaskHold.pillText,
                tone: .gray,
                icon: .symbol("lock")
            ))
        }
        if task.forced {
            tags.append(InboxTag(
                kind: .forced,
                text: TaskDisplay.forcedText,
                tone: .orange,
                icon: .symbol("bolt.fill")
            ))
        }
        return tags
    }

    /// Ordered tags for a task group in "Waiting for your answer".
    public static func forTaskGroup(_ group: InboxTaskGroup) -> [InboxTag] {
        forTask(group.task, questionCount: group.questions.count)
    }

    /// Ordered tags for a document in "Documents to review":
    /// `Version N`, `N comments` (when > 0), machine name (when known), and `Revising · task #id`
    /// with a spinner while an agent revises it.
    public static func forReview(_ review: Review) -> [InboxTag] {
        var tags: [InboxTag] = [
            InboxTag(kind: .version, text: "Version \(review.version)", tone: .gray, icon: .symbol("doc.text")),
        ]
        if review.annotationCount > 0 {
            let text = review.annotationCount == 1 ? "1 comment" : "\(review.annotationCount) comments"
            tags.append(InboxTag(kind: .comments, text: text, tone: .gray, icon: .symbol("text.bubble")))
        }
        if let machine = trimmedNonEmpty(review.machine) {
            tags.append(InboxTag(kind: .machine, text: machine, tone: .gray, icon: .symbol("terminal")))
        }
        if review.status == .revising {
            let text = review.revisionTaskId.map { "Revising · task #\($0)" } ?? "Revising"
            tags.append(InboxTag(kind: .revising, text: text, tone: .gray, icon: .spinner))
        }
        return tags
    }

    /// Ordered tags for a taskless question in "Other questions":
    /// the short header, machine name, and orange `session gone` when stale.
    public static func forQuestion(_ question: Question) -> [InboxTag] {
        var tags: [InboxTag] = []
        if let header = trimmedNonEmpty(question.header) {
            tags.append(InboxTag(kind: .header, text: header, tone: .gray, icon: .symbol("text.bubble")))
        }
        if let machine = trimmedNonEmpty(question.machine) {
            tags.append(InboxTag(kind: .machine, text: machine, tone: .gray, icon: .symbol("terminal")))
        }
        if question.stale {
            tags.append(InboxTag(
                kind: .sessionGone,
                text: "session gone",
                tone: .orange,
                icon: .symbol("exclamationmark.triangle")
            ))
        }
        return tags
    }

    private static func trimmedNonEmpty(_ text: String?) -> String? {
        guard let trimmed = text?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter InboxTagsTests
```

Expected: PASS (7 tests in 1 suite passed).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/InboxTags.swift ios/Tests/ClaudioCoreTests/InboxTagsTests.swift
git commit -m "feat(core): add InboxTag and InboxTags rules for Inbox outline rows"
```

---

### Task 4: Add `InboxOutline` (status groups, app groups, ordering, and route lookup)

**Files:**
- Create: `ios/Sources/ClaudioCore/InboxOutline.swift`
- Test: `ios/Tests/ClaudioCoreTests/InboxOutlineTests.swift`

- [ ] **Step 1: Write failing unit tests**

Create `ios/Tests/ClaudioCoreTests/InboxOutlineTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct InboxOutlineTests {
    private static let reviewJSON = """
    {"id":1,"version":1,"app":"claudio","title":"Spec","summary":"","attention":"silent",
     "status":"open","annotation_count":0,"url":"http://h/r/1","created_at":"2026-12-28T10:00:00Z"}
    """

    private func task(
        _ id: Int64,
        app: String = "claudio",
        status: String = "draft",
        project: Int64? = nil,
        projectTitle: String? = nil,
        title: String = "",
        created: Double,
        started: Double? = nil
    ) -> ClaudioTask {
        ClaudioTask(
            id: id, app: app, projectId: project, projectTitle: projectTitle,
            title: title.isEmpty ? "T\(id)" : title, prompt: "p", status: status,
            createdAt: Date(timeIntervalSince1970: created),
            startedAt: started.map { Date(timeIntervalSince1970: $0) }
        )
    }

    private func question(_ id: Int64, task: Int64? = nil, app: String = "claudio", stale: Bool = false) -> Question {
        Question(
            id: id, sessionId: "s\(id)", taskId: task, machine: "pc", cwd: "/c/\(app)",
            app: app, question: "Q\(id)?", header: "H", options: [], multiSelect: false,
            summary: "", attention: "silent", status: "open", stale: stale, answer: nil,
            createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil
        )
    }

    private func review(_ id: Int64, app: String = "claudio", status: ReviewStatus = .open, created: Double) -> Review {
        var r = try! JSON.decoder.decode(Review.self, from: Data(Self.reviewJSON.utf8))
        r.id = id
        r.app = app
        r.title = "R\(id)"
        r.status = status
        r.createdAt = Date(timeIntervalSince1970: created)
        return r
    }

    @Test func statusGroupsAppearInSpecOrderAndEmptyGroupsAreOmitted() {
        let tasks = [
            task(1, status: "needs_review", created: 1),
            task(2, status: "running", created: 2, started: 2),
            task(3, status: "running", created: 3, started: 3),
            task(4, status: "completing", created: 4, started: 4),
            task(5, status: "draft", created: 5),
        ]
        let open = [
            question(10, task: 2),
            question(11, task: 2),
            question(12, task: nil),
        ]
        let reviews = [
            review(20, status: .open, created: 10),
            review(21, status: .decided, created: 20), // ignored
        ]
        let sections = InboxSections.group(open: open, tasks: tasks)
        let outline = InboxOutline(sections: sections, pendingReviews: reviews, projectName: { $0.projectTitle })

        #expect(outline.groups.map(\.status) == [
            .needsReview, .reviews, .waitingForAnswer, .otherQuestions, .running, .completing, .drafts,
        ])
        #expect(outline.groups.map(\.title) == [
            "Needs review", "Documents to review", "Waiting for your answer",
            "Other questions", "Running", "Completing", "Drafts",
        ])
        // Waiting for your answer counts tasks (1), not questions (2).
        #expect(outline.group(for: .waitingForAnswer)?.count == 1)
        #expect(!outline.isEmpty)

        // Empty inputs produce an empty outline.
        let empty = InboxOutline(
            sections: InboxSections.group(open: [], tasks: []),
            pendingReviews: [review(21, status: .decided, created: 20)],
            projectName: { _ in nil }
        )
        #expect(empty.isEmpty)
        #expect(empty.groups.isEmpty)
    }

    @Test func otherQuestionsIsTitledQuestionsWhenWaitingForAnswerIsEmpty() {
        let sections = InboxSections.group(open: [question(1, task: nil)], tasks: [])
        let outline = InboxOutline(sections: sections, pendingReviews: [], projectName: { _ in nil })
        #expect(outline.groups.map(\.status) == [.otherQuestions])
        #expect(outline.groups.first?.title == "Questions")
    }

    @Test func appsOrderByOldestItemAndDocumentsOrderNewestFirstInsideEachApp() {
        // Running & Completing: oldest startedAt first.
        let tasks = [
            task(1, app: "claudio", status: "running", created: 1, started: 50),
            task(2, app: "media-server", status: "running", created: 100, started: 10),
            task(3, app: "media-server", status: "running", created: 100, started: 30),
            task(4, app: "zeta", status: "completing", created: 1, started: 40),
            task(5, app: "alpha", status: "completing", created: 10, started: 20),
            // Waiting for your answer: oldest open question id first.
            task(6, app: "late-q", status: "running", created: 1),
            task(7, app: "early-q", status: "running", created: 99),
        ]
        let open = [
            question(20, task: 6, app: "late-q"),
            question(5, task: 7, app: "early-q"),
            question(30, task: nil, app: "q-late"),
            question(10, task: nil, app: "q-early"),
            question(40, task: nil, app: "q-early"),
        ]
        // Documents: "beta" has oldest doc (10) AND newest doc (30); "alpha" has (20).
        // Apps must order ["beta", "alpha"] by oldest doc, while items inside "beta" are newest first [30, 10].
        let reviews = [
            review(101, app: "alpha", status: .open, created: 20),
            review(102, app: "beta", status: .open, created: 10),
            review(103, app: "beta", status: .revising, created: 30),
        ]
        let sections = InboxSections.group(open: open, tasks: tasks)
        let outline = InboxOutline(sections: sections, pendingReviews: reviews, projectName: { _ in nil })

        let running = outline.group(for: .running)
        #expect(running?.apps.map(\.name) == ["media-server", "claudio"])
        #expect(running?.apps.first?.items.map(\.id) == ["task-2", "task-3"])
        #expect(running?.count == 3)

        let completing = outline.group(for: .completing)
        #expect(completing?.apps.map(\.name) == ["alpha", "zeta"])

        let waiting = outline.group(for: .waitingForAnswer)
        #expect(waiting?.apps.map(\.name) == ["early-q", "late-q"])

        let other = outline.group(for: .otherQuestions)
        #expect(other?.apps.map(\.name) == ["q-early", "q-late"])
        #expect(other?.apps.first?.items.map(\.id) == ["question-10", "question-40"])

        let docs = outline.group(for: .reviews)
        #expect(docs?.apps.map(\.name) == ["beta", "alpha"])
        #expect(docs?.apps.first?.items.map(\.id) == ["review-103", "review-102"])
    }

    @Test func draftsOfOneProjectStayTogetherAtTheirOldestDraftInsideEachApp() {
        let drafts = [
            task(1, app: "claudio", status: "draft", project: nil, created: 1),
            task(2, app: "claudio", status: "draft", project: 5, projectTitle: "Stats", created: 2),
            task(3, app: "claudio", status: "draft", project: 9, created: 3),
            task(4, app: "claudio", status: "draft", project: nil, created: 4),
            task(5, app: "claudio", status: "draft", project: 5, projectTitle: "Stats", created: 5),
            task(6, app: "claudio", status: "draft", project: 6, created: 6),
            task(7, app: "claudio", status: "draft", project: 6, created: 7),
            task(8, app: "vvterm", status: "draft", project: nil, created: 10),
        ]
        let sections = InboxSections.group(open: [], tasks: drafts)
        let outline = InboxOutline(sections: sections, pendingReviews: [], projectName: { $0.projectTitle })

        let group = outline.group(for: .drafts)
        #expect(group?.apps.map(\.name) == ["claudio", "vvterm"])
        #expect(group?.apps.first?.items.map(\.id) == [
            "task-1", "task-2", "task-5", "task-3", "task-4", "task-6", "task-7",
        ])
        #expect(group?.count == 8)
    }

    @Test func blankAppNamesGoIntoNoAppGroup() {
        let tasks = [
            task(1, app: "", status: "draft", created: 1),
            task(2, app: "   ", status: "draft", created: 2),
        ]
        let sections = InboxSections.group(open: [question(3, task: nil, app: " ")], tasks: tasks)
        let outline = InboxOutline(
            sections: sections,
            pendingReviews: [review(4, app: "", status: .open, created: 1)],
            projectName: { _ in nil }
        )

        let draftApp = outline.group(for: .drafts)?.apps.first
        #expect(draftApp?.name == InboxOutline.noAppName)
        #expect(draftApp?.key == InboxAppKey(status: .drafts, app: ""))
        #expect(draftApp?.count == 2)
        #expect(outline.group(for: .otherQuestions)?.apps.first?.name == "No app")
        #expect(outline.group(for: .reviews)?.apps.first?.name == "No app")
    }

    @Test func locateMatchesByTaskQuestionOrReviewIdAcrossRouteVariants() {
        let tasks = [
            task(10, app: "claudio", status: "running", created: 1),
            task(20, app: "media-server", status: "completing", created: 2),
        ]
        let qTask = question(1, task: 10, app: "claudio")
        let qLoose = question(2, task: nil, app: "vvterm", stale: false)
        let qLooseStale = question(2, task: nil, app: "vvterm", stale: true)
        let doc = review(42, app: "claudio", status: .open, created: 5)

        let sections = InboxSections.group(open: [qTask, qLooseStale], tasks: tasks)
        let outline = InboxOutline(sections: sections, pendingReviews: [doc], projectName: { _ in nil })

        // Task 10 is in Waiting for your answer (.task(10)), matched by both .task(10) and .taskDetail(10).
        let expectedWaiting = InboxOutline.Location(
            itemID: "task-10",
            appKey: InboxAppKey(status: .waitingForAnswer, app: "claudio"),
            rowRoute: .task(10)
        )
        #expect(outline.locate(.task(10)) == expectedWaiting)
        #expect(outline.locate(.taskDetail(10)) == expectedWaiting)

        // Task 20 is in Completing (.taskDetail(20)), matched by both .taskDetail(20) and .task(20).
        let expectedCompleting = InboxOutline.Location(
            itemID: "task-20",
            appKey: InboxAppKey(status: .completing, app: "media-server"),
            rowRoute: .taskDetail(20)
        )
        #expect(outline.locate(.taskDetail(20)) == expectedCompleting)
        #expect(outline.locate(.task(20)) == expectedCompleting)

        // Taskless question matches by id even when its stale flag changed.
        #expect(outline.locate(.question(qLoose)) == InboxOutline.Location(
            itemID: "question-2",
            appKey: InboxAppKey(status: .otherQuestions, app: "vvterm"),
            rowRoute: .question(qLooseStale)
        ))

        // Document matches by review id.
        #expect(outline.locate(.review(42)) == InboxOutline.Location(
            itemID: "review-42",
            appKey: InboxAppKey(status: .reviews, app: "claudio"),
            rowRoute: .review(42)
        ))

        #expect(outline.lists(.taskDetail(10)))
        #expect(outline.lists(.review(42)))
        #expect(outline.locate(.taskDetail(999)) == nil)
        #expect(outline.locate(.review(999)) == nil)
        #expect(outline.locate(nil) == nil)
    }

    @Test func outlineItemExposesHeadingAndTagsUsingProjectLookup() {
        let deploy = ClaudioTask(
            id: 7, app: "media-server", projectId: 3, kind: "deploy",
            title: "Integrate, deploy and notify", prompt: "Ship it.",
            status: "completing", forced: true
        )
        let sections = InboxSections.group(open: [], tasks: [deploy])
        let outline = InboxOutline(sections: sections, pendingReviews: []) { task in
            task.projectId == 3 ? "Tele playback" : nil
        }

        let item = outline.group(for: .completing)?.apps.first?.items.first
        #expect(item?.heading == TaskDisplay.InboxHeading(project: "Tele playback", title: "Deploy"))
        #expect(item?.tags == [
            InboxTag(kind: .forced, text: "Forced", tone: .orange, icon: .symbol("bolt.fill")),
        ])
    }
}
```

- [ ] **Step 2: Run the new tests to verify they fail**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter InboxOutlineTests
```

Expected: FAIL to compile (`cannot find 'InboxOutline' in scope`).

- [ ] **Step 3: Create `ios/Sources/ClaudioCore/InboxOutline.swift`**

Write `ios/Sources/ClaudioCore/InboxOutline.swift`:

```swift
import Foundation

/// The seven top-to-bottom status groups of the Inbox outline.
public enum InboxStatus: String, CaseIterable, Hashable, Sendable {
    case needsReview
    case reviews
    case waitingForAnswer
    case otherQuestions
    case running
    case completing
    case drafts

    /// How untouched app groups in this status start when the Inbox opens.
    public enum DefaultExpansion: Hashable, Sendable {
        case allOpen
        case firstOpen
        case allClosed
    }

    public var defaultExpansion: DefaultExpansion {
        switch self {
        case .needsReview, .reviews, .waitingForAnswer, .otherQuestions: .allOpen
        case .completing, .drafts: .firstOpen
        case .running: .allClosed
        }
    }
}

/// Identifies one app group inside one status group: expansion state is kept per status and app.
public struct InboxAppKey: Hashable, Sendable {
    public var status: InboxStatus
    /// Trimmed app name, or `""` for items with no app name ("No app").
    public var app: String

    public init(status: InboxStatus, app: String) {
        self.status = status
        self.app = app
    }
}

/// One selectable row inside an app group of the Inbox outline.
public struct InboxOutlineItem: Identifiable, Hashable, Sendable {
    public enum Payload: Hashable, Sendable {
        case task(ClaudioTask, projectTitle: String?)
        case taskGroup(InboxTaskGroup, projectTitle: String?)
        case review(Review)
        case question(Question)
    }

    public var status: InboxStatus
    public var payload: Payload

    public init(status: InboxStatus, payload: Payload) {
        self.status = status
        self.payload = payload
    }

    /// Unique across the whole outline (a task never appears in more than one status group).
    public var id: String {
        switch payload {
        case .task(let task, _): "task-\(task.id)"
        case .taskGroup(let group, _): "task-\(group.taskId)"
        case .review(let review): "review-\(review.id)"
        case .question(let question): "question-\(question.id)"
        }
    }

    /// The route this row opens when tapped or selected.
    public var route: InboxRoute {
        switch payload {
        case .task(let task, _): .taskDetail(task.id)
        case .taskGroup(let group, _): .task(group.taskId)
        case .review(let review): .review(review.id)
        case .question(let question): .question(question)
        }
    }

    /// The first line (optional project and title) for this row.
    public var heading: TaskDisplay.InboxHeading {
        switch payload {
        case .task(let task, let projectTitle):
            TaskDisplay.inboxHeading(for: task, projectTitle: projectTitle)
        case .taskGroup(let group, let projectTitle):
            TaskDisplay.inboxHeading(for: group, projectTitle: projectTitle)
        case .review(let review):
            TaskDisplay.InboxHeading(project: nil, title: review.title)
        case .question(let question):
            TaskDisplay.InboxHeading(project: nil, title: question.question)
        }
    }

    /// The ordered tags shown below this row's first line.
    public var tags: [InboxTag] {
        InboxTags.forItem(self)
    }
}

extension InboxTags {
    /// Ordered tags for any row in the Inbox outline.
    public static func forItem(_ item: InboxOutlineItem) -> [InboxTag] {
        switch item.payload {
        case .task(let task, _): forTask(task)
        case .taskGroup(let group, _): forTaskGroup(group)
        case .review(let review): forReview(review)
        case .question(let question): forQuestion(question)
        }
    }
}

/// One app row and its ordered items inside a status group.
public struct InboxAppGroup: Identifiable, Hashable, Sendable {
    public var key: InboxAppKey
    /// Trimmed app name, or `InboxOutline.noAppName` ("No app") when empty.
    public var name: String
    public var items: [InboxOutlineItem]

    public var id: InboxAppKey { key }
    public var count: Int { items.count }

    public init(key: InboxAppKey, name: String, items: [InboxOutlineItem]) {
        self.key = key
        self.name = name
        self.items = items
    }
}

/// One non-empty status group of the Inbox outline.
public struct InboxStatusGroup: Identifiable, Hashable, Sendable {
    public var status: InboxStatus
    public var title: String
    public var apps: [InboxAppGroup]

    public var id: InboxStatus { status }
    /// Total rows in this status group, counting those in closed apps.
    /// In "Waiting for your answer" this counts tasks, not questions.
    public var count: Int { apps.reduce(0) { $0 + $1.count } }

    public init(status: InboxStatus, title: String, apps: [InboxAppGroup]) {
        self.status = status
        self.title = title
        self.apps = apps
    }
}

/// The Inbox's three-level outline: status groups, their app groups, and their items, all ordered.
public struct InboxOutline: Hashable, Sendable {
    public static let noAppName = "No app"

    /// Where an `InboxRoute` sits in the outline.
    public struct Location: Hashable, Sendable {
        public var itemID: String
        public var appKey: InboxAppKey
        /// The row's actual route in this outline (may differ from the queried route when a task
        /// uses `.task` vs `.taskDetail`, or when a question's fields updated).
        public var rowRoute: InboxRoute

        public init(itemID: String, appKey: InboxAppKey, rowRoute: InboxRoute) {
            self.itemID = itemID
            self.appKey = appKey
            self.rowRoute = rowRoute
        }
    }

    public var groups: [InboxStatusGroup]

    public var isEmpty: Bool { groups.isEmpty }

    public init(groups: [InboxStatusGroup] = []) {
        self.groups = groups
    }

    /// Builds the ordered Inbox outline from `sections`, `pendingReviews` (open and revising),
    /// and a `projectName` lookup for tasks. Empty status groups are omitted.
    public init(
        sections: InboxSections,
        pendingReviews: [Review],
        projectName: (ClaudioTask) -> String?
    ) {
        var built: [InboxStatusGroup] = []
        let resolveProject: (ClaudioTask) -> String? = { task in
            TaskDisplay.projectName(for: task, fallback: projectName(task))
        }

        let needsReviewApps = Self.taskApps(
            sections.needsReview,
            status: .needsReview,
            date: \.createdAt,
            clusterByProject: false,
            projectName: resolveProject
        )
        if !needsReviewApps.isEmpty {
            built.append(InboxStatusGroup(status: .needsReview, title: "Needs review", apps: needsReviewApps))
        }

        let reviewApps = Self.reviewApps(ReviewGrouping.pending(pendingReviews))
        if !reviewApps.isEmpty {
            built.append(InboxStatusGroup(status: .reviews, title: "Documents to review", apps: reviewApps))
        }

        let waitingApps = Self.taskGroupApps(sections.taskGroups, projectName: resolveProject)
        if !waitingApps.isEmpty {
            built.append(InboxStatusGroup(status: .waitingForAnswer, title: "Waiting for your answer", apps: waitingApps))
        }

        let otherApps = Self.questionApps(sections.taskless)
        if !otherApps.isEmpty {
            let title = InboxSections.tasklessTitle(hasTaskGroups: !waitingApps.isEmpty)
            built.append(InboxStatusGroup(status: .otherQuestions, title: title, apps: otherApps))
        }

        let runningApps = Self.taskApps(
            sections.running,
            status: .running,
            date: { $0.startedAt ?? $0.createdAt },
            clusterByProject: false,
            projectName: resolveProject
        )
        if !runningApps.isEmpty {
            built.append(InboxStatusGroup(status: .running, title: "Running", apps: runningApps))
        }

        let completingApps = Self.taskApps(
            sections.completing,
            status: .completing,
            date: { $0.startedAt ?? $0.createdAt },
            clusterByProject: false,
            projectName: resolveProject
        )
        if !completingApps.isEmpty {
            built.append(InboxStatusGroup(status: .completing, title: "Completing", apps: completingApps))
        }

        let draftApps = Self.taskApps(
            sections.drafts,
            status: .drafts,
            date: \.createdAt,
            clusterByProject: true,
            projectName: resolveProject
        )
        if !draftApps.isEmpty {
            built.append(InboxStatusGroup(status: .drafts, title: "Drafts", apps: draftApps))
        }

        self.groups = built
    }

    public func group(for status: InboxStatus) -> InboxStatusGroup? {
        groups.first { $0.status == status }
    }

    /// Finds the item `route` points to, matching by task, question or review id (a task row
    /// uses `.task` in "Waiting for your answer" and `.taskDetail` in every other group).
    public func locate(_ route: InboxRoute?) -> Location? {
        guard let route else { return nil }
        for group in groups {
            for app in group.apps {
                for item in app.items where Self.matches(item: item, route: route) {
                    return Location(itemID: item.id, appKey: app.key, rowRoute: item.route)
                }
            }
        }
        return nil
    }

    /// Whether any row in this outline opens `route` (matched by task, question or review id).
    public func lists(_ route: InboxRoute) -> Bool {
        locate(route) != nil
    }

    private static func matches(item: InboxOutlineItem, route: InboxRoute) -> Bool {
        switch (route, item.payload) {
        case (.task(let id), .task(let task, _)), (.taskDetail(let id), .task(let task, _)):
            task.id == id
        case (.task(let id), .taskGroup(let group, _)), (.taskDetail(let id), .taskGroup(let group, _)):
            group.taskId == id
        case (.question(let q), .question(let listed)):
            listed.id == q.id
        case (.review(let id), .review(let review)):
            review.id == id
        default:
            false
        }
    }

    private static func normalizeApp(_ raw: String?) -> String {
        raw?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    }

    private static func displayName(for appKey: String) -> String {
        appKey.isEmpty ? noAppName : appKey
    }

    private static func taskApps(
        _ tasks: [ClaudioTask],
        status: InboxStatus,
        date: (ClaudioTask) -> Date,
        clusterByProject: Bool,
        projectName: (ClaudioTask) -> String?
    ) -> [InboxAppGroup] {
        let grouped = Dictionary(grouping: tasks) { normalizeApp($0.app) }
        return grouped
            .compactMap { app, bucket -> (Date, Int64, String, InboxAppGroup)? in
                let sorted = bucket.sorted { (date($0), $0.id) < (date($1), $1.id) }
                guard let oldest = sorted.first else { return nil }
                let ordered = clusterByProject ? clusterDraftsByProject(sorted) : sorted
                let items = ordered.map { task in
                    InboxOutlineItem(status: status, payload: .task(task, projectTitle: projectName(task)))
                }
                let group = InboxAppGroup(
                    key: InboxAppKey(status: status, app: app),
                    name: displayName(for: app),
                    items: items
                )
                return (date(oldest), oldest.id, app, group)
            }
            .sorted { ($0.0, $0.1, $0.2) < ($1.0, $1.1, $1.2) }
            .map(\.3)
    }

    /// Keeps drafts sharing a non-nil `projectId` together at the position of the project's
    /// oldest draft inside the app, preserving oldest-first order. Input must be sorted oldest first.
    private static func clusterDraftsByProject(_ sorted: [ClaudioTask]) -> [ClaudioTask] {
        var byProject: [Int64: [ClaudioTask]] = [:]
        for task in sorted {
            if let pid = task.projectId {
                byProject[pid, default: []].append(task)
            }
        }
        var result: [ClaudioTask] = []
        var placed: Set<Int64> = []
        for task in sorted {
            if let pid = task.projectId {
                guard placed.insert(pid).inserted else { continue }
                result.append(contentsOf: byProject[pid] ?? [task])
            } else {
                result.append(task)
            }
        }
        return result
    }

    private static func reviewApps(_ reviews: [Review]) -> [InboxAppGroup] {
        let grouped = Dictionary(grouping: reviews) { normalizeApp($0.app) }
        return grouped
            .compactMap { app, bucket -> (Date, Int64, String, InboxAppGroup)? in
                // Apps order by their oldest review; items inside each app order newest first.
                guard let oldest = bucket.min(by: { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }) else {
                    return nil
                }
                let newestFirst = bucket.sorted { ($0.createdAt, $0.id) > ($1.createdAt, $1.id) }
                let items = newestFirst.map { InboxOutlineItem(status: .reviews, payload: .review($0)) }
                let group = InboxAppGroup(
                    key: InboxAppKey(status: .reviews, app: app),
                    name: displayName(for: app),
                    items: items
                )
                return (oldest.createdAt, oldest.id, app, group)
            }
            .sorted { ($0.0, $0.1, $0.2) < ($1.0, $1.1, $1.2) }
            .map(\.3)
    }

    private static func taskGroupApps(
        _ taskGroups: [InboxTaskGroup],
        projectName: (ClaudioTask) -> String?
    ) -> [InboxAppGroup] {
        let grouped = Dictionary(grouping: taskGroups) { group -> String in
            let fromTask = normalizeApp(group.task?.app)
            return fromTask.isEmpty ? normalizeApp(group.questions.first?.app) : fromTask
        }
        return grouped
            .compactMap { app, bucket -> (Int64, Int64, String, InboxAppGroup)? in
                let sorted = bucket.sorted {
                    ($0.questions.first?.id ?? 0, $0.taskId) < ($1.questions.first?.id ?? 0, $1.taskId)
                }
                guard let oldest = sorted.first else { return nil }
                let items = sorted.map { group in
                    InboxOutlineItem(
                        status: .waitingForAnswer,
                        payload: .taskGroup(group, projectTitle: group.task.flatMap(projectName))
                    )
                }
                let appGroup = InboxAppGroup(
                    key: InboxAppKey(status: .waitingForAnswer, app: app),
                    name: displayName(for: app),
                    items: items
                )
                return (oldest.questions.first?.id ?? 0, oldest.taskId, app, appGroup)
            }
            .sorted { ($0.0, $0.1, $0.2) < ($1.0, $1.1, $1.2) }
            .map(\.3)
    }

    private static func questionApps(_ questions: [Question]) -> [InboxAppGroup] {
        let grouped = Dictionary(grouping: questions) { normalizeApp($0.app) }
        return grouped
            .compactMap { app, bucket -> (Int64, String, InboxAppGroup)? in
                let sorted = bucket.sorted { $0.id < $1.id }
                guard let oldest = sorted.first else { return nil }
                let items = sorted.map { InboxOutlineItem(status: .otherQuestions, payload: .question($0)) }
                let appGroup = InboxAppGroup(
                    key: InboxAppKey(status: .otherQuestions, app: app),
                    name: displayName(for: app),
                    items: items
                )
                return (oldest.id, app, appGroup)
            }
            .sorted { ($0.0, $0.1) < ($1.0, $1.1) }
            .map(\.2)
    }
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter InboxOutlineTests
```

Expected: PASS (6 tests in 1 suite passed).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/InboxOutline.swift ios/Tests/ClaudioCoreTests/InboxOutlineTests.swift
git commit -m "feat(core): add InboxOutline status/app grouping and route lookup"
```

---

### Task 5: Add `InboxExpansion` (starting rules, persistence, reveal, and Mac selection) + full verification

**Files:**
- Create: `ios/Sources/ClaudioCore/InboxExpansion.swift`
- Test: `ios/Tests/ClaudioCoreTests/InboxExpansionTests.swift`

- [ ] **Step 1: Write failing unit tests**

Create `ios/Tests/ClaudioCoreTests/InboxExpansionTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct InboxExpansionTests {
    private static let reviewJSON = """
    {"id":1,"version":1,"app":"claudio","title":"Spec","summary":"","attention":"silent",
     "status":"open","annotation_count":0,"url":"http://h/r/1","created_at":"2026-12-28T10:00:00Z"}
    """

    private func task(
        _ id: Int64,
        app: String,
        status: String,
        created: Double = 1,
        started: Double? = nil
    ) -> ClaudioTask {
        ClaudioTask(
            id: id, app: app, title: "T\(id)", prompt: "p", status: status,
            createdAt: Date(timeIntervalSince1970: created),
            startedAt: started.map { Date(timeIntervalSince1970: $0) }
        )
    }

    private func question(_ id: Int64, task: Int64? = nil, app: String, stale: Bool = false) -> Question {
        Question(
            id: id, sessionId: "s\(id)", taskId: task, machine: "pc", cwd: "/c/\(app)",
            app: app, question: "Q\(id)?", header: "H", options: [], multiSelect: false,
            summary: "", attention: "silent", status: "open", stale: stale, answer: nil,
            createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil
        )
    }

    private func review(_ id: Int64, app: String, created: Double = 1) -> Review {
        var r = try! JSON.decoder.decode(Review.self, from: Data(Self.reviewJSON.utf8))
        r.id = id
        r.app = app
        r.createdAt = Date(timeIntervalSince1970: created)
        return r
    }

    private func build(
        open: [Question] = [],
        tasks: [ClaudioTask] = [],
        reviews: [Review] = []
    ) -> InboxOutline {
        InboxOutline(
            sections: InboxSections.group(open: open, tasks: tasks),
            pendingReviews: reviews,
            projectName: { $0.projectTitle }
        )
    }

    @Test func untouchedAppsFollowStartingRulesPerStatusGroup() throws {
        let outline = build(
            open: [
                question(1, task: 3, app: "a"),
                question(2, task: 4, app: "b"),
                question(3, task: nil, app: "a"),
                question(4, task: nil, app: "b"),
            ],
            tasks: [
                task(1, app: "a", status: "needs_review", created: 1),
                task(2, app: "b", status: "needs_review", created: 2),
                task(3, app: "a", status: "running", created: 1),
                task(4, app: "b", status: "running", created: 2),
                task(5, app: "a", status: "running", created: 1, started: 1),
                task(6, app: "b", status: "running", created: 2, started: 2),
                task(7, app: "a", status: "completing", created: 1, started: 1),
                task(8, app: "b", status: "completing", created: 2, started: 2),
                task(9, app: "a", status: "draft", created: 1),
                task(10, app: "b", status: "draft", created: 2),
            ],
            reviews: [
                review(1, app: "a", created: 1),
                review(2, app: "b", created: 2),
            ]
        )
        let e = InboxExpansion()

        for status in [InboxStatus.needsReview, .reviews, .waitingForAnswer, .otherQuestions] {
            #expect(e.isExpanded(InboxAppKey(status: status, app: "a"), in: outline))
            #expect(e.isExpanded(InboxAppKey(status: status, app: "b"), in: outline))
        }
        #expect(!e.isExpanded(InboxAppKey(status: .running, app: "a"), in: outline))
        #expect(!e.isExpanded(InboxAppKey(status: .running, app: "b"), in: outline))
        for status in [InboxStatus.completing, .drafts] {
            #expect(e.isExpanded(InboxAppKey(status: status, app: "a"), in: outline))
            #expect(!e.isExpanded(InboxAppKey(status: status, app: "b"), in: outline))
        }

        // visibleItems returns items only for open app groups.
        let drafts = try #require(outline.group(for: .drafts))
        #expect(e.visibleItems(in: drafts.apps[0], of: drafts).map(\.id) == ["task-9"])
        #expect(e.visibleItems(in: drafts.apps[1], of: drafts).isEmpty)
    }

    @Test func togglingOneAppDoesNotAffectAnotherStatusAndOutlivesEmptying() {
        let initial = build(tasks: [
            task(1, app: "claudio", status: "needs_review", created: 1),
            task(2, app: "claudio", status: "draft", created: 1),
            task(3, app: "claudio", status: "running", created: 1, started: 1),
        ])
        var e = InboxExpansion()

        // Closing claudio in Drafts leaves claudio open in Needs review.
        let draftKey = InboxAppKey(status: .drafts, app: "claudio")
        let reviewKey = InboxAppKey(status: .needsReview, app: "claudio")
        let runningKey = InboxAppKey(status: .running, app: "claudio")

        e.toggle(draftKey, in: initial)
        e.toggle(runningKey, in: initial)
        #expect(!e.isExpanded(draftKey, in: initial))
        #expect(e.isExpanded(reviewKey, in: initial))
        #expect(e.isExpanded(runningKey, in: initial))

        // Both choices survive the group emptying and returning later.
        let empty = build()
        #expect(empty.isEmpty)
        let returned = build(tasks: [
            task(10, app: "claudio", status: "draft", created: 10),
            task(11, app: "claudio", status: "running", created: 11, started: 11),
        ])
        #expect(!e.isExpanded(draftKey, in: returned))
        #expect(e.isExpanded(runningKey, in: returned))
    }

    @Test func whenFirstAppInDraftsEmptiesTheNextUntouchedAppOpens() {
        let first = build(tasks: [
            task(1, app: "alpha", status: "draft", created: 1),
            task(2, app: "beta", status: "draft", created: 2),
        ])
        var e = InboxExpansion()
        let betaKey = InboxAppKey(status: .drafts, app: "beta")
        #expect(!e.isExpanded(betaKey, in: first))

        // Alpha empties -> beta becomes first and opens automatically.
        let afterAlphaEmpties = build(tasks: [
            task(2, app: "beta", status: "draft", created: 2),
        ])
        #expect(e.isExpanded(betaKey, in: afterAlphaEmpties))

        // If the user explicitly closed beta, their choice wins even when beta is first.
        e.toggle(betaKey, in: afterAlphaEmpties)
        #expect(!e.isExpanded(betaKey, in: afterAlphaEmpties))
    }

    @Test func revealOpensClosedGroupForTaskQuestionAndDocumentAndRespectsLaterClose() {
        let q = question(5, task: nil, app: "vvterm")
        let doc = review(42, app: "claudio", created: 1)
        let outline = build(
            open: [q],
            tasks: [task(10, app: "media-server", status: "running", created: 1, started: 1)],
            reviews: [doc]
        )
        var e = InboxExpansion()
        // Close the open-by-default groups so reveal must open them too.
        let questionKey = InboxAppKey(status: .otherQuestions, app: "vvterm")
        let reviewKey = InboxAppKey(status: .reviews, app: "claudio")
        let runningKey = InboxAppKey(status: .running, app: "media-server")
        e.toggle(questionKey, in: outline)
        e.toggle(reviewKey, in: outline)

        // Reveal task in Running (closed by default).
        let taskLoc = outline.locate(.taskDetail(10))
        e.reveal(taskLoc, in: outline)
        #expect(e.isExpanded(runningKey, in: outline))
        // Closing it afterwards keeps it closed on repeated reveal of the same item.
        e.toggle(runningKey, in: outline)
        e.reveal(taskLoc, in: outline)
        #expect(!e.isExpanded(runningKey, in: outline))

        // Reveal taskless question.
        e.reveal(outline.locate(.question(q)), in: outline)
        #expect(e.isExpanded(questionKey, in: outline))

        // Reveal document.
        e.reveal(outline.locate(.review(42)), in: outline)
        #expect(e.isExpanded(reviewKey, in: outline))

        // Reveal a task in Waiting for your answer when opened via .taskDetail (e.g. Command Palette).
        let waitingOutline = build(
            open: [question(8, task: 30, app: "claudio")],
            tasks: [task(30, app: "claudio", status: "running", created: 1, started: 1)]
        )
        let waitingKey = InboxAppKey(status: .waitingForAnswer, app: "claudio")
        e.toggle(waitingKey, in: waitingOutline)
        #expect(!e.isExpanded(waitingKey, in: waitingOutline))
        e.reveal(waitingOutline.locate(.taskDetail(30)), in: waitingOutline)
        #expect(e.isExpanded(waitingKey, in: waitingOutline))
    }

    @Test func closingAGroupKeepsSelectionAndClearingInOpenGroupClearsIt() {
        let q = question(5, task: nil, app: "vvterm")
        let doc = review(42, app: "claudio", created: 1)
        let outline = build(
            open: [q],
            tasks: [task(10, app: "claudio", status: "running", created: 1, started: 1)],
            reviews: [doc]
        )
        var e = InboxExpansion()

        // Running starts closed: List proposing nil keeps the selected task open.
        #expect(e.selection(from: .taskDetail(10), to: nil, in: outline) == .taskDetail(10))
        // Picking another row always takes effect.
        #expect(e.selection(from: .taskDetail(10), to: .review(42), in: outline) == .review(42))
        // In an open group, clearing selection clears it.
        #expect(e.selection(from: .review(42), to: nil, in: outline) == nil)
        // After closing the document's group, clearing keeps it open.
        e.toggle(InboxAppKey(status: .reviews, app: "claudio"), in: outline)
        #expect(e.selection(from: .review(42), to: nil, in: outline) == .review(42))
        // Same for a taskless question.
        e.toggle(InboxAppKey(status: .otherQuestions, app: "vvterm"), in: outline)
        #expect(e.selection(from: .question(q), to: nil, in: outline) == .question(q))
        // An item that left the Inbox altogether drops selection as today.
        #expect(e.selection(from: .taskDetail(999), to: nil, in: outline) == nil)
    }

    @Test func taskMovingToAnotherGroupStaysSelectedOpensNewGroupAndRespectsLaterClose() {
        let before = build(tasks: [
            task(10, app: "claudio", status: "running", created: 1, started: 1),
        ])
        var e = InboxExpansion()
        e.reveal(before.locate(.taskDetail(10)), in: before)
        #expect(e.isExpanded(InboxAppKey(status: .running, app: "claudio"), in: before))

        // Task 10 moves from Running to Completing behind another app so claudio starts closed there.
        let afterMove = build(tasks: [
            task(1, app: "alpha", status: "completing", created: 1, started: 1),
            task(10, app: "claudio", status: "completing", created: 2, started: 2),
        ])
        let completingKey = InboxAppKey(status: .completing, app: "claudio")
        #expect(!e.isExpanded(completingKey, in: afterMove))

        // Before reveal runs, SwiftUI proposing nil must not close the task.
        #expect(e.selection(from: .taskDetail(10), to: nil, in: afterMove) == .taskDetail(10))

        // Reveal notices the task's group changed and opens its new app group.
        let movedLoc = afterMove.locate(.taskDetail(10))
        e.reveal(movedLoc, in: afterMove)
        #expect(e.isExpanded(completingKey, in: afterMove))

        // If the user then closes the new group, it stays closed and the task stays selected.
        e.toggle(completingKey, in: afterMove)
        e.reveal(movedLoc, in: afterMove)
        #expect(!e.isExpanded(completingKey, in: afterMove))
        #expect(e.selection(from: .taskDetail(10), to: nil, in: afterMove) == .taskDetail(10))

        // Moving into Waiting for your answer switches the row route from .taskDetail to .task:
        // selection stays open and updates to the matching row route.
        let inWaiting = build(
            open: [question(9, task: 10, app: "claudio")],
            tasks: [task(10, app: "claudio", status: "completing", created: 2, started: 2)]
        )
        #expect(e.selection(from: .taskDetail(10), to: nil, in: inWaiting) == .task(10))
    }

    @Test func revealingAnAlreadyOpenDefaultGroupDoesNotLockItOpen() {
        let initial = build(tasks: [
            task(1, app: "alpha", status: "draft", created: 1),
            task(2, app: "beta", status: "draft", created: 2),
        ])
        var e = InboxExpansion()
        // Alpha is first (open by default); selecting a task in it must not record a user override.
        e.reveal(initial.locate(.taskDetail(1)), in: initial)

        // When an older app arrives ahead of alpha, alpha becomes second and follows the default (closed).
        let withOlder = build(tasks: [
            task(0, app: "aardvark", status: "draft", created: 0),
            task(1, app: "alpha", status: "draft", created: 1),
            task(2, app: "beta", status: "draft", created: 2),
        ])
        #expect(!e.isExpanded(InboxAppKey(status: .drafts, app: "alpha"), in: withOlder))
    }
}
```

- [ ] **Step 2: Run the new tests to verify they fail**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter InboxExpansionTests
```

Expected: FAIL to compile (`cannot find 'InboxExpansion' in scope`).

- [ ] **Step 3: Create `ios/Sources/ClaudioCore/InboxExpansion.swift`**

Write `ios/Sources/ClaudioCore/InboxExpansion.swift`:

```swift
import Foundation

/// Which app groups of the Inbox outline are open.
///
/// - Untouched apps follow their status group's starting rule (`InboxStatus.defaultExpansion`).
/// - User open/close choices are stored by `(status, app)` and outlive refreshes and emptying
///   until the app quits or the server changes.
/// - Selecting or moving an item on the Mac reveals its app group without locking open groups
///   the user never toggled, and closing a group never closes the item being read.
public struct InboxExpansion: Hashable, Sendable {
    private struct Target: Hashable, Sendable {
        var itemID: String
        var appKey: InboxAppKey
    }

    private var overrides: [InboxAppKey: Bool] = [:]
    private var revealed: Target?

    public init() {}

    /// Whether `key` is expanded, given whether it is currently the first app in its status group.
    public func isExpanded(_ key: InboxAppKey, isFirst: Bool) -> Bool {
        if let choice = overrides[key] { return choice }
        switch key.status.defaultExpansion {
        case .allOpen: return true
        case .firstOpen: return isFirst
        case .allClosed: return false
        }
    }

    /// Whether `key` is expanded in `outline`.
    public func isExpanded(_ key: InboxAppKey, in outline: InboxOutline) -> Bool {
        let isFirst = outline.group(for: key.status)?.apps.first?.key == key
        return isExpanded(key, isFirst: isFirst)
    }

    /// Toggles `key` and remembers the user's choice.
    public mutating func toggle(_ key: InboxAppKey, in outline: InboxOutline) {
        overrides[key] = !isExpanded(key, in: outline)
    }

    /// The items to show for `app` inside `group`: all of them when open, none when closed.
    public func visibleItems(in app: InboxAppGroup, of group: InboxStatusGroup) -> [InboxOutlineItem] {
        isExpanded(app.key, isFirst: group.apps.first?.key == app.key) ? app.items : []
    }

    /// Opens the app group of a newly selected item — or of an already-selected item that moved
    /// into a different status/app group — when that group is currently closed. Repeating the same
    /// item in the same group does nothing so a user who closes the group keeps it closed.
    public mutating func reveal(_ location: InboxOutline.Location?, in outline: InboxOutline) {
        let target = location.map { Target(itemID: $0.itemID, appKey: $0.appKey) }
        guard target != revealed else { return }
        revealed = target
        if let location, !isExpanded(location.appKey, in: outline) {
            overrides[location.appKey] = true
        }
    }

    /// The Mac list's selection after it reports `proposed`. A list drops its selection when the
    /// selected row leaves the visible rows:
    /// - Closing the app group around the selected item keeps it open.
    /// - Moving the selected item to a closed app group or a group with a different row route
    ///   (`.task` vs `.taskDetail`, or an updated `Question`) keeps it open and aligned to the
    ///   row's current route.
    /// - Leaving the Inbox altogether returns `nil` (letting `DetailsApproval` run next).
    public func selection(
        from current: InboxRoute?,
        to proposed: InboxRoute?,
        in outline: InboxOutline
    ) -> InboxRoute? {
        guard proposed == nil, let location = outline.locate(current) else { return proposed }
        if !isExpanded(location.appKey, in: outline) || location.rowRoute != current {
            return location.rowRoute
        }
        return nil
    }
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter InboxExpansionTests
```

Expected: PASS (7 tests in 1 suite passed).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/InboxExpansion.swift ios/Tests/ClaudioCoreTests/InboxExpansionTests.swift
git commit -m "feat(core): add InboxExpansion rules for outline disclosure and Mac reveal"
```

- [ ] **Step 6: Run full verification suite**

Run every check and confirm exit 0:

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```
Expected: PASS (all `ClaudioCoreTests`, including existing `DraftGroupingTests` and `DraftExpansionTests` plus all new suites, pass with 0 failures).

```bash
ios/build.sh && scripts/check-macos-build
```
Expected: both exit 0 cleanly (`Claudio` SwiftUI target compiles for iOS and macOS with the `InboxView.swift` change).

```bash
./.claudio/check
```
Expected: exit 0.

```bash
git status --short
```
Expected: empty output.
