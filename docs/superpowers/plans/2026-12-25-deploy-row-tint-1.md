# Deploy Row Tint in the Completed List Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give completed deploy task rows (`task.taskKind == .deploy`) an adaptive soft mint-green full-row background wash in Claudio's Completed list on iOS and macOS, with no icon, pill, or layout changes, while preserving macOS's system selection highlight.

**Architecture:** Put the pure wash decision (`CompletedRowWash`: `.none`, `.full`, `.opened`) in `ios/Sources/ClaudioCore/CompletedRowState.swift` with unit tests written first in `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift`. Map `CompletedRowWash` to an adaptive Light/Dark SwiftUI `Color?` via dynamic `UIColor`/`NSColor` providers in a new `ios/Sources/Claudio/CompletedRowWashColor.swift` file in the app target, and attach `.listRowBackground(wash.backgroundColor)` to the `.task` `NavigationLink` inside `CompletedTasksView.itemRow(_:searching:lastTaskRow:)` in `ios/Sources/Claudio/InboxView.swift`.

**Tech Stack:** Swift 6.0, Swift Testing (`Testing`), SwiftUI (iOS 18 / macOS 15), UIKit (`UIColor` dynamic provider), AppKit (`NSColor` dynamic provider), `xtool` (`ios/build.sh`), SwiftPM Darwin cross-check (`scripts/check-macos-build`).

**Spec:** `docs/superpowers/specs/2026-12-25-deploy-row-tint-design.md`

---

## Verified Claims on Current `main` & Guardrails

Checked against `main` (`c860be2`) before planning:

- **`ios/Sources/Claudio/InboxView.swift`:**
  - `SelectableList` (lines 581–592) renders `List(selection: selection)` when `selection` is non-nil (macOS) and `List { content }` when `selection` is `nil` (iOS).
  - `CompletedTasksView` (line 603) holds `var selection: Binding<CompletedRoute?>? = nil` (line 609). On macOS, `MacRootView` (`ios/Sources/Claudio/Mac/MacRootView.swift:100-105`) passes `selection: $window.state.completedSelection`; on iOS, `InboxView` (`ios/Sources/Claudio/InboxView.swift:68-72`) omits `selection` (`nil`).
  - All three Completed list modes — grouped by project (`if let sections`), flat list, and search results (`store.completedSearch.isActive`) — render every row through `CompletedTasksView.itemRow(_:searching:lastTaskRow:)` (lines 646–662, 751–797).
  - `CompletedTaskRow` (lines 873–931) already renders `TaskDisplay.title(for: task, projectTitle: projectTitle)` (producing the `Deploy:` prefix), `CompletedKindTag` (standard `Task` tag in `All`), the leading `.tint` blue dot via `.overlay(alignment: .topLeading)` at `offset(x: -14, y: 8)` fading after `ViewedTasks.dwell` + `ViewedTasks.dotHold`, `.opacity(state.opacity)` (`0.65` for `.opened`, `1` for `.unseen`/`.unopened`), and `.accessibilityValue(state.accessibilityValue ?? "")`. It requires **zero edits**.
- **`ios/Sources/ClaudioCore/CompletedRowState.swift`:**
  - Defines `CompletedRowState` (`.unseen`, `.unopened`, `.opened`, `Equatable`, `Sendable`) and `ViewedTasks`. Both `TaskKind` (`ios/Sources/ClaudioCore/GraphModels.swift:4`) and `CompletedRoute` (`ios/Sources/ClaudioCore/InboxGrouping.swift:205`) are already public `Sendable`/`Hashable` types in `ClaudioCore`.
- **`ios/AGENTS.md`:**
  - The app is a renderer for server task state; comparing task kind and presentation state purely to choose a row background color complies with `ios/AGENTS.md` (no actions, no status mutations, no PATCH).
- **Explicitly untouched:**
  - `CompletedTaskRow` and `CompletedKindTag` (no `shippingbox` icon, no `Deploy` pill, no layout shift).
  - Non-deploy tasks (`.task`, `.plan`, `.execute`), answered questions (`.question`), and reviewed documents (`.review`).
  - `OpenInboxList`, `GraphNodeViews`, `TaskDetailsView`, `ios/Package.swift`, and `ios/project.yml` (SwiftPM automatically compiles new `.swift` files under `ios/Sources/Claudio/` for both `ClaudioiOS` and `ClaudioMac`).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `ios/Sources/ClaudioCore/CompletedRowState.swift` | Modify | Add `CompletedRowWash` (`.none`, `.full`, `.opened`) and pure `CompletedRowWash.of(taskID:kind:state:selection:)` decision function |
| `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift` | Modify | Unit tests (`CompletedRowWashTests`) for all task kinds, row states, and selection cases (written first, TDD) |
| `ios/Sources/Claudio/CompletedRowWashColor.swift` | Create | Adaptive Light/Dark `Color?` mapping (`CompletedRowWash.backgroundColor`) using dynamic `UIColor`/`NSColor` providers for `#EDF7F2`/`#15251D` (`.full`) and `#F5FBF8`/`#18211D` (`.opened`) |
| `ios/Sources/Claudio/InboxView.swift` | Modify | Apply `.listRowBackground(wash.backgroundColor)` to the `.task` `NavigationLink` inside `CompletedTasksView.itemRow(_:searching:lastTaskRow:)` |
| `docs/ROADMAP.md` | Modify | Add one checklist bullet recording the Completed list deploy row tint |

---

### Task 1: Pure wash decision (`CompletedRowWash`) in `ClaudioCore`

**Files:**
- Modify: `ios/Sources/ClaudioCore/CompletedRowState.swift`
- Test: `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift`

**Interfaces:**
- Produces `public enum CompletedRowWash: Equatable, Sendable` with cases `.none`, `.full`, `.opened`.
- Produces `public static func of(taskID: Int64, kind: TaskKind, state: CompletedRowState, selection: CompletedRoute?) -> CompletedRowWash`.

- [ ] **Step 1: Write the failing tests**

Append the following suite to the end of `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift`:

```swift
@Suite struct CompletedRowWashTests {
    private let sampleQuestion = Question(
        id: 42,
        sessionId: "sess-1",
        taskId: 42,
        machine: "pc",
        cwd: "/repo",
        app: "claudio",
        question: "Ship?",
        header: "Deploy",
        options: [],
        multiSelect: false,
        summary: "",
        attention: "normal",
        status: "answered",
        stale: false,
        answer: nil,
        createdAt: base,
        answeredAt: after
    )

    @Test func nonDeployTasksNeverGetAWash() {
        let nonDeployKinds: [TaskKind] = [.task, .plan, .execute]
        let states: [CompletedRowState] = [.unseen, .unopened, .opened]
        for kind in nonDeployKinds {
            for state in states {
                #expect(CompletedRowWash.of(taskID: 10, kind: kind, state: state, selection: nil) == .none)
                #expect(CompletedRowWash.of(taskID: 10, kind: kind, state: state, selection: .taskDetail(10)) == .none)
            }
        }
    }

    @Test func unselectedDeployTasksMatchRowStateWash() {
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unseen, selection: nil) == .full)
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unopened, selection: nil) == .full)
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .opened, selection: nil) == .opened)
    }

    @Test func selectedDeployTaskYieldsWashForMacSelectionHighlight() {
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unseen, selection: .taskDetail(42)) == .none)
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unopened, selection: .taskDetail(42)) == .none)
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .opened, selection: .taskDetail(42)) == .none)
    }

    @Test func selectingAnotherItemKeepsDeployRowWash() {
        let otherSelections: [CompletedRoute] = [
            .taskDetail(99),
            .review(42),
            .question(sampleQuestion),
        ]
        for selection in otherSelections {
            #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unseen, selection: selection) == .full)
            #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unopened, selection: selection) == .full)
            #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .opened, selection: selection) == .opened)
        }
    }
}
```

- [ ] **Step 2: Run the new tests to verify they fail**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter CompletedRowWashTests
```

Expected: FAIL to compile with `cannot find 'CompletedRowWash' in scope`.

- [ ] **Step 3: Implement `CompletedRowWash` in `ios/Sources/ClaudioCore/CompletedRowState.swift`**

Add `CompletedRowWash` right after `CompletedRowState` (before `public enum ViewedTasks`) in `ios/Sources/ClaudioCore/CompletedRowState.swift`:

```swift
/// Which background wash a completed task row receives in the Completed list:
/// - `none`: non-deploy tasks, or a deploy row currently selected on macOS (where a custom
///   `.listRowBackground` would cover the system selection highlight).
/// - `full`: unseen or unopened deploy rows.
/// - `opened`: opened deploy rows, softened to match `CompletedRowState.opened`'s muted content.
public enum CompletedRowWash: Equatable, Sendable {
    case none
    case full
    case opened

    /// Decides the wash for one completed task row. Pass `selection?.wrappedValue` (`nil` on iOS).
    public static func of(
        taskID: Int64,
        kind: TaskKind,
        state: CompletedRowState,
        selection: CompletedRoute?
    ) -> CompletedRowWash {
        guard kind == .deploy else { return .none }
        if selection == .taskDetail(taskID) { return .none }
        return state == .opened ? .opened : .full
    }
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter CompletedRowWashTests
```

Expected: PASS (`Test run with 4 tests in 1 suite passed`).

Then run the full `ClaudioCoreTests` suite:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: PASS with 0 failures.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/CompletedRowState.swift ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift
git commit -m "feat(core): decide CompletedRowWash for completed deploy rows"
```

---

### Task 2: Adaptive mint-green `Color` helper in the `Claudio` app target

**Files:**
- Create: `ios/Sources/Claudio/CompletedRowWashColor.swift`

**Interfaces:**
- Consumes `CompletedRowWash` from `ClaudioCore`.
- Produces `extension CompletedRowWash { var backgroundColor: Color? }` in the `Claudio` target.
- Exact colors from the spec:
  - `.full`: Light `#EDF7F2`, Dark `#15251D`
  - `.opened`: Light `#F5FBF8`, Dark `#18211D`
  - `.none`: `nil`

- [ ] **Step 1: Create `ios/Sources/Claudio/CompletedRowWashColor.swift`**

Write `ios/Sources/Claudio/CompletedRowWashColor.swift` with the exact contents:

```swift
import SwiftUI
import ClaudioCore
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

extension CompletedRowWash {
    /// Adaptive mint-green row wash color for completed deploy tasks, or `nil` when no wash
    /// applies (so `.listRowBackground(nil)` keeps the default row fill and macOS selection highlight).
    var backgroundColor: Color? {
        switch self {
        case .none: nil
        case .full: Self.fullWashColor
        case .opened: Self.openedWashColor
        }
    }

    // Spec palette (docs/superpowers/specs/2026-12-25-deploy-row-tint-design.md):
    // - full (.unseen, .unopened): Light #EDF7F2, Dark #15251D
    // - opened (.opened):          Light #F5FBF8, Dark #18211D
    private static let fullWashColor = adaptiveColor(lightHex: 0xEDF7F2, darkHex: 0x15251D)
    private static let openedWashColor = adaptiveColor(lightHex: 0xF5FBF8, darkHex: 0x18211D)

    private static func adaptiveColor(lightHex: UInt32, darkHex: UInt32) -> Color {
        let lr = CGFloat((lightHex >> 16) & 0xFF) / 255
        let lg = CGFloat((lightHex >> 8) & 0xFF) / 255
        let lb = CGFloat(lightHex & 0xFF) / 255
        let dr = CGFloat((darkHex >> 16) & 0xFF) / 255
        let dg = CGFloat((darkHex >> 8) & 0xFF) / 255
        let db = CGFloat(darkHex & 0xFF) / 255
        #if canImport(UIKit)
        return Color(uiColor: UIColor { traits in
            traits.userInterfaceStyle == .dark
                ? UIColor(red: dr, green: dg, blue: db, alpha: 1)
                : UIColor(red: lr, green: lg, blue: lb, alpha: 1)
        })
        #elseif canImport(AppKit)
        return Color(nsColor: NSColor(name: nil) { appearance in
            appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
                ? NSColor(srgbRed: dr, green: dg, blue: db, alpha: 1)
                : NSColor(srgbRed: lr, green: lg, blue: lb, alpha: 1)
        })
        #else
        return Color(red: Double(lr), green: Double(lg), blue: Double(lb))
        #endif
    }
}
```

- [ ] **Step 2: Verify both iOS and macOS targets compile**

Run:
```bash
ios/build.sh && scripts/check-macos-build
```

Expected: both commands exit 0 cleanly (no Swift 6 concurrency or platform API errors).

- [ ] **Step 3: Commit**

```bash
git add ios/Sources/Claudio/CompletedRowWashColor.swift
git commit -m "feat(ios): add adaptive mint-green CompletedRowWash colors"
```

---

### Task 3: Apply the row wash in `CompletedTasksView.itemRow`

**Files:**
- Modify: `ios/Sources/Claudio/InboxView.swift:750-775`

**Interfaces:**
- Consumes `CompletedRowWash.of(taskID:kind:state:selection:)` and `CompletedRowWash.backgroundColor`.
- Leaves `CompletedTaskRow`, `CompletedKindTag`, `.question` rows, `.review` rows, `OpenInboxList`, `GraphNodeViews`, and `TaskDetailsView` untouched.

- [ ] **Step 1: Wire `.listRowBackground(wash.backgroundColor)` into `CompletedTasksView.itemRow(_:searching:lastTaskRow:)`**

In `ios/Sources/Claudio/InboxView.swift`, replace the `.task` branch inside `itemRow(_:searching:lastTaskRow:)` (currently lines 751–774):

```swift
    @ViewBuilder
    private func itemRow(_ item: CompletedItem, searching: Bool, lastTaskRow: Int64? = nil) -> some View {
        let tagged = filter == .all
        switch item {
        case .task(let task):
            NavigationLink(value: CompletedRoute.taskDetail(task.id)) {
                CompletedTaskRow(
                    task: task,
                    projectTitle: store.projectTitle(for: task),
                    state: store.completedRowState(task),
                    kindTag: tagged ? .tasks : nil,
                    onViewed: { store.markViewed(task.id) }
                )
            }
            .id(item.id)
```

with:

```swift
    @ViewBuilder
    private func itemRow(_ item: CompletedItem, searching: Bool, lastTaskRow: Int64? = nil) -> some View {
        let tagged = filter == .all
        switch item {
        case .task(let task):
            let rowState = store.completedRowState(task)
            let wash = CompletedRowWash.of(
                taskID: task.id,
                kind: task.taskKind,
                state: rowState,
                selection: selection?.wrappedValue
            )
            NavigationLink(value: CompletedRoute.taskDetail(task.id)) {
                CompletedTaskRow(
                    task: task,
                    projectTitle: store.projectTitle(for: task),
                    state: rowState,
                    kindTag: tagged ? .tasks : nil,
                    onViewed: { store.markViewed(task.id) }
                )
            }
            .listRowBackground(wash.backgroundColor)
            .id(item.id)
```

Keep the `.onAppear`, `.onDisappear`, `case .question(let q):`, and `case .review(let review):` code immediately below unchanged.

- [ ] **Step 2: Review diff and verify both iOS and macOS builds**

Run:
```bash
git diff ios/Sources/Claudio/InboxView.swift
```

Expected: only the `.task` branch inside `CompletedTasksView.itemRow(_:searching:lastTaskRow:)` changed; `CompletedTaskRow` and `CompletedKindTag` are untouched.

Run:
```bash
ios/build.sh && scripts/check-macos-build
```

Expected: both commands exit 0 cleanly.

- [ ] **Step 3: Commit**

```bash
git add ios/Sources/Claudio/InboxView.swift
git commit -m "feat(ios): tint completed deploy rows with adaptive mint wash"
```

---

### Task 4: Update `docs/ROADMAP.md` and run final verification

**Files:**
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Add one line to `docs/ROADMAP.md`**

In `docs/ROADMAP.md`, under `### Independent / Optional Inbox Milestones`, append one bullet directly after the `Claude /model picker options in Settings` line (just before `---` and `## 4. Orchestrator Prompt & Schema (M8)`):

```markdown
- [x] **Deploy row tint in Completed list (not deployed yet):** completed deploy rows (`task.taskKind == .deploy`) get an adaptive soft mint-green full-row background wash (`CompletedRowWash` in `ClaudioCore` + `CompletedRowWash.backgroundColor` in `Claudio`, softer when `.opened`, yielding to `nil` when selected on macOS), with no icon or pill.
```

- [ ] **Step 2: Commit the roadmap update**

```bash
git add docs/ROADMAP.md
git commit -m "docs: record Completed list deploy row tint on roadmap"
```

- [ ] **Step 3: Run all required verification checks**

Run each check and confirm exit 0:

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```
Expected: PASS (all `ClaudioCoreTests`, including the 4 new `CompletedRowWashTests`, pass with 0 failures).

```bash
ios/build.sh
```
Expected: exit 0 (`xtool dev build` builds `Claudio.app` cleanly).

```bash
scripts/check-macos-build
```
Expected: exit 0 (`Claudio` SwiftUI module compiles cleanly against `arm64-apple-macosx`).

```bash
go vet ./... && go test -race ./... && ./.claudio/check
```
Expected: exit 0 (Go vet, race tests, dictation check, review UI check, macOS build check, Ruby deploy script tests, and Swift core tests all pass).

- [ ] **Step 4: Confirm a clean git working tree**

```bash
git status --short
```

Expected: empty output.
