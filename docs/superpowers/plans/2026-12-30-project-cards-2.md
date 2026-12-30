# Project Cards View (Plan 2: Proposal C Card UI, Grid, Actions & Navigation) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the Proposal C (**Lifecycle Track + Inner Slide**) SwiftUI Project Cards view, adaptive grid with live filter chips, CTA dispatchers, follow-up sheet, confirmation dialogs and `409` notices, long-press/right-click context menu, Mac hover chevrons, and iPhone + Mac navigation wiring (`AppTab.cards`, `SidebarItem.cards`, `⌘4` Cards / `⌘5` Orchestrator Queue) with navigation unit tests and full app build checks.

**Architecture:** Plan 1 (`docs/superpowers/plans/2026-12-30-project-cards-1.md`) already owns `GET /api/projects`, `ClaudioTask.revisionReviewId`, `APIRoutes.allProjects`, `APIClient.allProjects()`, `InboxStore.projects` / `InboxStore.projectCards`, and all pure grouping, Proposal C 5-segment track, stage/CTA derivation, carousel ordering, stability, sorting, and filtering logic in `ios/Sources/ClaudioCore/ProjectCards.swift`. Plan 2 adds the `ClaudioCore` navigation cases (`AppTab.cards`, `SidebarItem.cards`, `PaletteCommand.cards`) with unit tests, then builds the cross-platform SwiftUI views (`ProjectCardColors.swift`, `ProjectCardView.swift`, `ProjectCardsView.swift`) and wires them into `InboxView.swift` (iPhone tab bar) and `MacSidebar.swift` / `MacRootView.swift` / `MacDetailView.swift` / `MacCommands.swift` (Mac split view).

**Tech Stack:** Swift 6 (`ClaudioCore` Foundation + Swift Testing, `Claudio` SwiftUI targeting iOS 18+ and macOS 15+, `xtool` / `swift build` for Darwin cross-compilation checks, `xcodegen` + `xcodebuild` on macOS).

---

## Scope, Prerequisites & Visual Reference

**Prerequisites (owned by Plan 1 — do not re-implement):**
- `docs/superpowers/plans/2026-12-30-project-cards-1.md` must be landed first so `ClaudioCore/ProjectCards.swift`, `APIClient.allProjects()`, `InboxStore.projects`, and `InboxStore.projectCards` exist.
- Plan 2 consumes these Plan 1 symbols directly:
  - `ProjectCardColor`, `ProjectTrackStep`, `ProjectTrackSegment`, `ProjectCardStage`, `ProjectCardCTA`, `ProjectCardPage`, `ProjectCard`, `ProjectCardFilter`, `InboxStore.projectCards`.
- Follow `ios/AGENTS.md`: the app is a renderer for server state; never invent client-side status/action tables; fire transitions through `InboxStore.fire(_:on:holder:)` and project approval through `InboxStore.approveProject(_:app:taskIDs:)`; on a `409` show the server's message in `store.notice` and render the returned task with no retry and no optimistic mutation.

**Chosen Card Arrangement — Proposal C: Lifecycle Track + Inner Slide** (user-approved; inspect `docs/superpowers/specs/images/project-cards/proposal-c.png` and `docs/superpowers/specs/images/project-cards/grid-overview.png`):
- **5-segment progress track across the top** (`Draft`, `Plan`, `Run`, `Deploy`, `Done`): completed segments fill green, the active page's segment uses its stage color, upcoming segments stay muted gray.
- **Anchored App name + Stage cue + Project name** at the top of the outer stage-tinted card (muted italic `Standalone task` when `card.projectTitle == nil`; dashed gray border when `activePage.isDashedBorder`).
- **Only the white inner Task + Action slide swipes horizontally** inside a view-aligned horizontal `ScrollView`, with the adjacent slide peeking in from the edge on multi-page cards, a `1/3` page counter beside the bottom CTA button, subtle edge chevrons, and clickable hover `‹` / `›` chevrons on macOS.
- **Grid, filter chips & iPhone tab bar** follow `grid-overview.png`: large `"Cards"` title with `.statusToolbar()`, horizontal `All (N)` / `Needs me (N)` / `Active (N)` / `Done (N)` capsule chips, 2-column grid on compact iPhone (`12 pt` horizontal padding, `10 pt` spacing -> `178 pt` cards on `390 pt` iPhone), adaptive grid on landscape iPhone / iPad and Mac, and bottom tab order `New Task`, `Cards`, `Tasks`, `Apps` (with `.tasks` remaining the initial default launch tab).

---

## File Map

| File | Responsibility |
|---|---|
| `ios/Sources/ClaudioCore/InboxGrouping.swift` | Add `case cards` to `AppTab` (`[.newTask, .cards, .tasks, .apps]`). |
| `ios/Sources/ClaudioCore/MacNavigation.swift` | Add `case cards` to `SidebarItem` (`id == "cards"`, `hasListColumn == false`, `fixed` puts `.cards` at `⌘4` and `.queue` at `⌘5`). |
| `ios/Sources/ClaudioCore/Palette.swift` | Add `case cards` to `PaletteCommand` (`⌘4`) and shift `.queue` to `⌘5`. |
| `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift` | Update `AppTab` ordering and `AppTab.selecting` tests for `.cards`. |
| `ios/Tests/ClaudioCoreTests/MacNavigationTests.swift` | Update `SidebarItem` fixed rows, `⌘1`–`⌘5` shortcuts, `hasListColumn`, and stable ID tests for `.cards`. |
| `ios/Tests/ClaudioCoreTests/PaletteTests.swift` | Add test covering `PaletteCommand.cards` (`⌘4`) and `.queue` (`⌘5`). |
| `ios/Sources/Claudio/ProjectCardColors.swift` | Map `ProjectCardColor` to Inbox/Graph SwiftUI colors and adaptive light/dark card/chip/track surfaces (UIKit + AppKit safe). |
| `ios/Sources/Claudio/ProjectCardView.swift` | Proposal C card view: 5-segment `ProjectTrackBar`, anchored App/Stage/Project header, inner peeking `ScrollView(.horizontal)` carousel, CTA buttons, Mac hover `‹` / `›` chevrons, tap separation, and long-press/right-click context menu. |
| `ios/Sources/Claudio/ProjectCardsView.swift` | Cards screen: horizontal filter chip strip with live counts, adaptive `LazyVGrid`, pull-to-refresh, empty states, stable page selection reconciliation, CTA action dispatcher, follow-up sheet, confirmation dialog for destructive secondary actions, and `409` notice handling. |
| `ios/Sources/Claudio/InboxView.swift` | Add `cardsPath`, `Tab("Cards", systemImage: "square.grid.2x2", value: AppTab.cards)`, `NavigationStack(path: $cardsPath)`, `InboxRoute` destinations, and `showAppGraph(_:)`. |
| `ios/Sources/Claudio/Mac/MacSidebar.swift` | Add `Cards` sidebar row (`square.grid.2x2`) above `Orchestrator Queue`. |
| `ios/Sources/Claudio/Mac/MacRootView.swift` | Add `cardsPath` to wide-column `NavigationStack`, route `.cards` in `listColumn`, `wideColumn`, and `runCommand(_:)`, and push `InboxRoute` destinations preserving scroll position on pop. |
| `ios/Sources/Claudio/Mac/MacDetailView.swift` | Handle `.cards` in `content` switch. |
| `ios/Sources/Claudio/Mac/MacCommands.swift` | Add `Cards` (`⌘4`) and move `Orchestrator Queue` to `⌘5`. |

---

### Task 1: Add `AppTab.cards`, `SidebarItem.cards` (`⌘4` / `⌘5`), and `PaletteCommand.cards` with Core Navigation Tests

**Files:**
- Modify: `ios/Sources/ClaudioCore/InboxGrouping.swift:458-478`
- Modify: `ios/Sources/ClaudioCore/MacNavigation.swift:1-47`
- Modify: `ios/Sources/ClaudioCore/Palette.swift:3-43`
- Test: `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift:64-105`
- Test: `ios/Tests/ClaudioCoreTests/MacNavigationTests.swift:5-34`
- Test: `ios/Tests/ClaudioCoreTests/PaletteTests.swift:35-66`

- [ ] **Step 1: Update navigation unit tests to assert `.cards` (failing before implementation)**

In `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift` (lines 64–105), update the `AppTab` tests so they cover `.cards` in `[.newTask, .cards, .tasks, .apps]`, `AppTab.selecting(.cards, ...)`, and `AppTab.selecting(.newTask, from: .cards)`:

```swift
    @Test func settingsIsNotABottomTab() {
        // Settings opens from the three-dot menu next to the connection icon; New Task is first.
        #expect(AppTab.allCases == [.newTask, .cards, .tasks, .apps])
    }

    @Test func tasksHasThreeSubtabsStartingWithTheInbox() {
        #expect(TasksSubtab.allCases == [.inbox, .queued, .completed])
        #expect(TasksSubtab.allCases.map(\.title) == ["Inbox", "Queued", "Completed"])
    }

    @Test func appsComesRightAfterTasks() throws {
        let tabs = AppTab.allCases
        let tasks = try #require(tabs.firstIndex(of: .tasks))
        #expect(tabs[tabs.index(after: tasks)] == .apps)
    }

    @Test func onlyNewTaskIsAnActionItem() {
        #expect(AppTab.allCases.filter(\.isAction) == [.newTask])
    }

    @Test func tappingNewTaskPresentsTheSheetAndKeepsTheSelectedTab() {
        for current in [AppTab.cards, .tasks, .apps] {
            let result = AppTab.selecting(.newTask, from: current)
            #expect(result.selection == current)
            #expect(result.presentsNewTask)
        }
    }

    @Test func tappingARealTabSelectsItWithoutTheSheet() {
        for tapped in [AppTab.cards, .tasks, .apps] {
            let result = AppTab.selecting(tapped, from: .tasks)
            #expect(result.selection == tapped)
            #expect(!result.presentsNewTask)
        }
    }

    @Test func anActionItemNeverStaysSelected() {
        let result = AppTab.selecting(.newTask, from: .newTask)
        #expect(result.selection == .tasks)
        #expect(result.presentsNewTask)
    }
```

In `ios/Tests/ClaudioCoreTests/MacNavigationTests.swift` (lines 5–34), update the `SidebarItem` tests for `.cards` (`⌘4` Cards, `⌘5` Orchestrator Queue, `hasListColumn == false`, stable ID `"cards"`):

```swift
@Test func sidebarFixedRowsComeFirstThenAppsInServerOrder() {
    let apps = ["claudio", "lumen-notes"]
    #expect(SidebarItem.rows(apps: apps) == [.inbox, .queued, .completed, .cards, .queue, .app("claudio"), .app("lumen-notes")])
}

@Test func commandDigitsPickTheFixedRows() {
    #expect(SidebarItem.forShortcut(1) == .inbox)
    #expect(SidebarItem.forShortcut(2) == .queued)
    #expect(SidebarItem.forShortcut(3) == .completed)
    #expect(SidebarItem.forShortcut(4) == .cards)
    #expect(SidebarItem.forShortcut(5) == .queue)
    #expect(SidebarItem.forShortcut(6) == nil)
    #expect(SidebarItem.forShortcut(0) == nil)
}

@Test func tasksListsHaveAListColumnWhileCardsQueueAndAppsUseWideColumn() {
    #expect(SidebarItem.inbox.hasListColumn)
    #expect(SidebarItem.queued.hasListColumn)
    #expect(SidebarItem.completed.hasListColumn)
    #expect(SidebarItem.cards.hasListColumn == false)
    #expect(SidebarItem.queue.hasListColumn == false)
    #expect(SidebarItem.app("claudio").hasListColumn == false)
}

@Test func sidebarItemsHaveStableIDs() {
    #expect(SidebarItem.app("x").id == "app:x")
    #expect(SidebarItem.inbox.id == "inbox")
    #expect(SidebarItem.cards.id == "cards")
    // The queued tasks and the Orchestrator Queue are different rows.
    #expect(SidebarItem.queued.id != SidebarItem.queue.id)
}
```

In `ios/Tests/ClaudioCoreTests/PaletteTests.swift`, append a test checking `.cards` (`⌘4`) and `.queue` (`⌘5`):

```swift
@Test func cardsAndQueueCommandsCarryUpdatedShortcuts() {
    #expect(PaletteCommand.cards.shortcut == "⌘4")
    #expect(PaletteCommand.queue.shortcut == "⌘5")
    let groups = Palette.groups(query: "cards", input: PaletteInput())
    #expect(groups.first?.items.first?.target == .command(.cards))
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'PushPayloadTests|MacNavigationTests|PaletteTests'`
Expected: FAIL to compile (`type 'AppTab' has no member 'cards'`, `type 'SidebarItem' has no member 'cards'`, `type 'PaletteCommand' has no member 'cards'`).

- [ ] **Step 3: Implement `AppTab.cards`, `SidebarItem.cards`, and `PaletteCommand.cards`**

In `ios/Sources/ClaudioCore/InboxGrouping.swift` (lines 463–464), update `AppTab`:

```swift
public enum AppTab: Hashable, Sendable, CaseIterable {
    case newTask, cards, tasks, apps
```

In `ios/Sources/ClaudioCore/MacNavigation.swift` (lines 3–47), update `SidebarItem`:

```swift
/// A row in the Mac window's sidebar. The Tasks group (Inbox, Queued, Completed), Cards, and the
/// Orchestrator Queue are fixed rows (⌘1–⌘5); every app from GET /api/apps follows, opening its graph.
public enum SidebarItem: Hashable, Sendable, Identifiable {
    case inbox, queued, completed
    /// Project cards grid across all apps, newest first.
    case cards
    /// The Orchestrator Queue: the orchestrator's jobs, not the queued tasks.
    case queue
    case app(String)

    public var id: String {
        switch self {
        case .inbox: "inbox"
        case .queued: "queued"
        case .completed: "completed"
        case .cards: "cards"
        case .queue: "queue"
        case .app(let name): "app:\(name)"
        }
    }

    /// The row for one of the Tasks group's lists.
    public init(_ subtab: TasksSubtab) {
        switch subtab {
        case .inbox: self = .inbox
        case .queued: self = .queued
        case .completed: self = .completed
        }
    }

    public static let fixed: [SidebarItem] = TasksSubtab.allCases.map { SidebarItem($0) } + [.cards, .queue]

    public static func rows(apps: [String]) -> [SidebarItem] {
        fixed + apps.map(SidebarItem.app)
    }

    /// ⌘1 to ⌘5 (Inbox, Queued, Completed, Cards, Orchestrator Queue).
    public static func forShortcut(_ digit: Int) -> SidebarItem? {
        (1...fixed.count).contains(digit) ? fixed[digit - 1] : nil
    }

    /// The Tasks lists show sidebar · list · detail; Cards, the queue and an app graph take the
    /// list and detail columns together.
    public var hasListColumn: Bool {
        switch self {
        case .inbox, .queued, .completed: true
        case .cards, .queue, .app: false
        }
    }
}
```

In `ios/Sources/ClaudioCore/Palette.swift` (lines 4–42), update `PaletteCommand`:

```swift
public enum PaletteCommand: String, CaseIterable, Hashable, Sendable {
    case newTask, inbox, queued, completed, cards, queue, settings, refresh

    public var title: String {
        switch self {
        case .newTask: "New Task…"
        case .inbox: "Open Inbox"
        case .queued: "Open Queued"
        case .completed: "Open Completed"
        case .cards: "Open Cards"
        case .queue: "Open Orchestrator Queue"
        case .settings: "Settings…"
        case .refresh: "Refresh"
        }
    }

    /// Extra words the command also answers to.
    public var keywords: String {
        switch self {
        case .newTask: "create add prompt dictate"
        case .settings: "preferences prefs options"
        case .inbox, .completed: "tasks"
        case .queued: "tasks waiting"
        case .cards: "projects grid carousel"
        case .queue: "orchestrator jobs"
        case .refresh: "reload"
        }
    }

    public var shortcut: String? {
        switch self {
        case .newTask: "⌘N"
        case .inbox: "⌘1"
        case .queued: "⌘2"
        case .completed: "⌘3"
        case .cards: "⌘4"
        case .queue: "⌘5"
        case .settings: "⌘,"
        case .refresh: "⌘R"
        }
    }
}
```

- [ ] **Step 4: Run Swift core tests to verify they pass**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test`
Expected: PASS across all tests in `ClaudioCoreTests`.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/InboxGrouping.swift ios/Sources/ClaudioCore/MacNavigation.swift \
        ios/Sources/ClaudioCore/Palette.swift \
        ios/Tests/ClaudioCoreTests/PushPayloadTests.swift \
        ios/Tests/ClaudioCoreTests/MacNavigationTests.swift \
        ios/Tests/ClaudioCoreTests/PaletteTests.swift
git commit -m "core: add AppTab.cards, SidebarItem.cards (Cmd+4) and PaletteCommand.cards"
```

---

### Task 2: Add Proposal C Color Tokens & Adaptive Card Surfaces (`ProjectCardColors.swift`)

**Files:**
- Create: `ios/Sources/Claudio/ProjectCardColors.swift`

- [ ] **Step 1: Create `ios/Sources/Claudio/ProjectCardColors.swift`**

Maps `ProjectCardColor` to existing Inbox/Graph SwiftUI colors (`InboxOutlineViews.swift`, `GraphNodeViews.swift`) with accessible light/dark stage label contrast and cross-platform (`UIKit` / `AppKit`) adaptive card, inner-slide, track, button, and filter-chip colors:

```swift
import ClaudioCore
import SwiftUI
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

extension ProjectCardColor {
    /// Accent color for Proposal C's active track segment, prominent CTA button fill,
    /// and outer card tint/border, matching existing Inbox and Graph colors.
    var swiftUIColor: Color {
        switch self {
        case .red: .red
        case .orange: .orange
        case .purple: .purple
        case .gray: .gray
        case .blue: .blue
        case .indigo: .indigo
        case .teal: .teal
        case .green: .green
        }
    }

    /// High-contrast stage label color for small top-right text on the stage-tinted outer card
    /// in both Light and Dark mode (matching `InboxOutlineViews.swift` orange/purple contrast).
    var stageLabelColor: Color {
        switch self {
        case .red: ProjectCardPalette.adaptive(lightHex: 0xC62828, darkHex: 0xFF6961)
        case .orange: ProjectCardPalette.adaptive(lightHex: 0xB25E00, darkHex: 0xFFB340)
        case .purple: ProjectCardPalette.adaptive(lightHex: 0x7A3BB8, darkHex: 0xD09CFF)
        case .gray: .secondary
        case .blue: ProjectCardPalette.adaptive(lightHex: 0x0060DF, darkHex: 0x64B5FF)
        case .indigo: ProjectCardPalette.adaptive(lightHex: 0x4338CA, darkHex: 0x9FA8FF)
        case .teal: ProjectCardPalette.adaptive(lightHex: 0x0B7285, darkHex: 0x5EEAD4)
        case .green: ProjectCardPalette.adaptive(lightHex: 0x1E7E34, darkHex: 0x5CE17C)
        }
    }

    /// Soft outer card wash matching Proposal C's tinted shell.
    func outerFill(colorScheme: ColorScheme) -> Color {
        if self == .gray {
            return colorScheme == .dark ? Color.white.opacity(0.06) : Color.black.opacity(0.03)
        }
        return swiftUIColor.opacity(colorScheme == .dark ? 0.14 : 0.08)
    }

    /// Outer card stroke matching Proposal C's stage-colored hairline border.
    func outerBorder(colorScheme: ColorScheme) -> Color {
        if self == .gray {
            return Color.primary.opacity(colorScheme == .dark ? 0.20 : 0.16)
        }
        return swiftUIColor.opacity(colorScheme == .dark ? 0.42 : 0.28)
    }
}

/// Shared adaptive surfaces for Proposal C cards, inner slides, 5-segment track, and filter chips.
enum ProjectCardPalette {
    /// Elevated inner Task + Action slide background (crisp white in Light mode, elevated surface in Dark mode).
    static var innerSlideBackground: Color {
        #if canImport(UIKit)
        Color(uiColor: .systemBackground)
        #elseif canImport(AppKit)
        Color(nsColor: .controlBackgroundColor)
        #else
        Color.white
        #endif
    }

    static func innerSlideBorder(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.14 : 0.09)
    }

    /// Unfilled upcoming segment in the 5-segment Proposal C lifecycle track.
    static func pendingTrackFill(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.18 : 0.13)
    }

    /// Neutral secondary CTA button fill (Open task, Complete, Follow up).
    static func secondaryButtonFill(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.10 : 0.05)
    }

    static func secondaryButtonBorder(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.20 : 0.14)
    }

    /// Selected filter chip: high-contrast inverted capsule (matching `grid-overview.png`).
    static func selectedChipBackground(colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? .white : Color(red: 0.11, green: 0.11, blue: 0.12)
    }

    static func selectedChipForeground(colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? .black : .white
    }

    /// Unselected filter chip background.
    static func unselectedChipBackground(colorScheme: ColorScheme) -> Color {
        Color.primary.opacity(colorScheme == .dark ? 0.14 : 0.07)
    }

    /// Mac hover chevron circle backing.
    static func hoverChevronBackground(colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? Color.black.opacity(0.65) : Color.white.opacity(0.92)
    }

    static func adaptive(lightHex: UInt32, darkHex: UInt32) -> Color {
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

- [ ] **Step 2: Commit**

```bash
git add ios/Sources/Claudio/ProjectCardColors.swift
git commit -m "ios: add Proposal C project card color tokens and adaptive surfaces"
```

---

### Task 3: Build Proposal C Card View with 5-Segment Track, Inner Peeking Carousel, Mac Hover Chevrons & Context Menu (`ProjectCardView.swift`)

**Files:**
- Create: `ios/Sources/Claudio/ProjectCardView.swift`

**Key Proposal C layout & interaction invariants:**
1. **5-segment progress track** (`ProjectTrackBar`) sits at the very top of the outer card and reflects the currently displayed slide (`activePage.trackSegments`), animating smoothly as the user swipes between pages.
2. **Anchored header** (App name + Stage cue on one row, Project title or muted italic `Standalone task` below it) stays fixed while only the white inner Task + Action slide swipes horizontally.
3. **Peeking adjacent slide**: `ScrollView(.horizontal)` uses `.scrollTargetLayout()`, `.scrollTargetBehavior(.viewAligned)`, `.scrollPosition(id: scrollPositionBinding)`, `.contentMargins(.horizontal, 10, for: .scrollContent)`, and `.containerRelativeFrame(.horizontal) { length, _ in max(120, length - (card.isMultiPage ? 28 : 20)) }` with an `HStack(spacing: 8)` (not `LazyHStack`, so all slides in a card share uniform height immediately and programmatic stepping via Mac chevrons or WebSocket fallback is always smooth).
4. **Separate tap targets**: The CTA button uses `.buttonStyle(.plain)` and fires only `onCTA(page)`. The anchored header and the inner slide's non-button content area each use a sibling `.buttonStyle(.plain)` `Button` firing `onOpenBody(page)` so SwiftUI `ScrollView` drag gestures never fight tap recognition and tapping the CTA never pushes the detail screen.
5. **Mac hover chevrons**: On `#if os(macOS)`, `.onHover { isHovering = $0 }` reveals clickable `‹` / `›` buttons on multi-page cards so mouse users can step pages directly without a trackpad swipe; on iOS, subtle non-hit-testing edge chevrons match `proposal-c.png` without obstructing horizontal swipes.
6. **Context menu**: Long-press (iOS) / right-click (Mac) offers **Show in app graph**, **Copy session** (when `activePage.tmuxSession != nil`), and server-permitted `activePage.secondaryActions` (`Resolve`, `Move to draft`, destructive `Cancel`).

- [ ] **Step 1: Create `ios/Sources/Claudio/ProjectCardView.swift`**

```swift
import ClaudioCore
import SwiftUI

/// Proposal C — Lifecycle Track + Inner Slide.
///
/// Renders one project cluster (or standalone task/question/review) card:
/// 1. Anchored 5-segment progress track (`Draft → Plan → Run → Deploy → Done`) across the top
/// 2. Anchored uppercase App name + stage label (spinner/error cue when placing)
/// 3. Anchored Project name (or muted italic `Standalone task`)
/// 4. Horizontally swipeable white inner Task + Action slide with adjacent slide peeking in,
///    page fraction (`1/3`) beside the CTA, and clickable hover `‹`/`›` chevrons on macOS.
struct ProjectCardView: View {
    var card: ProjectCard
    @Binding var selectedPageID: String?
    var isBusy: Bool
    var onCTA: (ProjectCardPage) -> Void
    var onOpenBody: (ProjectCardPage) -> Void
    var onShowInGraph: (ProjectCardPage) -> Void
    var onSecondaryAction: (TaskAction, ClaudioTask) -> Void

    @Environment(\.colorScheme) private var colorScheme
    #if os(macOS)
    @State private var isHovering = false
    #endif

    private var activePage: ProjectCardPage? {
        card.resolvedPage(selected: selectedPageID) ?? card.pages.first
    }

    private var activeIndex: Int {
        card.resolvedPageIndex(selected: selectedPageID) ?? 0
    }

    private var scrollPositionBinding: Binding<String?> {
        Binding(
            get: { card.resolvedPageID(selected: selectedPageID) },
            set: { newValue in
                // Ignore transient nil reports during layout/resize so the user's page stays pinned.
                guard let newValue, newValue != selectedPageID else { return }
                selectedPageID = newValue
            }
        )
    }

    var body: some View {
        if let page = activePage {
            let stageColor = page.stage.color

            VStack(alignment: .leading, spacing: 8) {
                anchoredHeader(for: page)
                innerCarousel
            }
            .padding(.top, 10)
            .padding(.bottom, 10)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            .background(
                RoundedRectangle(cornerRadius: 16, style: .continuous)
                    .fill(stageColor.outerFill(colorScheme: colorScheme))
            )
            .overlay {
                outerBorder(for: page)
            }
            .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
            .animation(.snappy(duration: 0.22), value: page.id)
            #if os(macOS)
            .onHover { hovering in
                withAnimation(.easeInOut(duration: 0.15)) {
                    isHovering = hovering
                }
            }
            #endif
            .contextMenu {
                cardContextMenu(for: page)
            }
            .accessibilityElement(children: .contain)
            .accessibilityAdjustableAction { direction in
                guard card.isMultiPage else { return }
                switch direction {
                case .increment: stepPage(by: 1)
                case .decrement: stepPage(by: -1)
                @unknown default: break
                }
            }
        }
    }

    // MARK: - Outer Border

    @ViewBuilder
    private func outerBorder(for page: ProjectCardPage) -> some View {
        let borderColor = page.stage.color.outerBorder(colorScheme: colorScheme)
        if page.isDashedBorder {
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(
                    borderColor,
                    style: StrokeStyle(lineWidth: 1.25, dash: [4, 3])
                )
        } else {
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(borderColor, lineWidth: 1)
        }
    }

    // MARK: - Anchored Header (Track + App/Stage + Project Title)

    private func anchoredHeader(for page: ProjectCardPage) -> some View {
        Button {
            onOpenBody(page)
        } label: {
            VStack(alignment: .leading, spacing: 6) {
                ProjectTrackBar(segments: page.trackSegments)

                HStack(alignment: .firstTextBaseline, spacing: 4) {
                    Text(card.appName.uppercased())
                        .font(.caption2.weight(.semibold))
                        .tracking(0.35)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    Spacer(minLength: 4)
                    stageCue(for: page)
                }

                if let projectTitle = card.projectTitle {
                    Text(projectTitle)
                        .font(.subheadline.weight(.bold))
                        .foregroundStyle(.primary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    Text(ProjectCard.standaloneLabel)
                        .font(.subheadline.weight(.semibold).italic())
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            .padding(.horizontal, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private func stageCue(for page: ProjectCardPage) -> some View {
        HStack(spacing: 3) {
            if page.orchestratorError != nil {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.caption2)
                    .foregroundStyle(.orange)
                    .accessibilityLabel("Orchestrator error")
            }
            if page.usesProgressSpinner {
                ProgressView()
                    .controlSize(.mini)
                    .scaleEffect(0.75)
            }
            Text(page.stageLabel)
                .font(.caption2.weight(.semibold))
                .foregroundStyle(page.stage.color.stageLabelColor)
                .lineLimit(1)
                .fixedSize(horizontal: true, vertical: false)
        }
    }

    // MARK: - Inner Peeking Slide Carousel

    private var innerCarousel: some View {
        let peekReduction: CGFloat = card.isMultiPage ? 28 : 20

        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(alignment: .top, spacing: 8) {
                ForEach(Array(card.pages.enumerated()), id: \.element.id) { index, page in
                    innerSlide(page, index: index)
                        .containerRelativeFrame(.horizontal) { length, _ in
                            max(120, length - peekReduction)
                        }
                        .id(page.id)
                }
            }
            .scrollTargetLayout()
            .fixedSize(horizontal: false, vertical: true)
        }
        .scrollTargetBehavior(.viewAligned)
        .scrollPosition(id: scrollPositionBinding)
        .contentMargins(.horizontal, 10, for: .scrollContent)
        .scrollDisabled(!card.isMultiPage)
        .overlay {
            if card.isMultiPage {
                carouselEdgeChevrons
            }
        }
    }

    private func innerSlide(_ page: ProjectCardPage, index: Int) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            // Tapping the slide body above the CTA pushes this page's detail screen.
            Button {
                onOpenBody(page)
            } label: {
                VStack(alignment: .leading, spacing: 5) {
                    Text(page.title)
                        .font(.caption)
                        .foregroundStyle(.primary)
                        .lineLimit(3)
                        .multilineTextAlignment(.leading)
                        .frame(maxWidth: .infinity, alignment: .leading)

                    if page.isForced {
                        Text(TaskDisplay.forcedText)
                            .font(.caption2.weight(.semibold))
                            .foregroundStyle(ProjectCardColor.blue.stageLabelColor)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(Color.blue.opacity(0.14), in: Capsule())
                    }

                    if let error = page.orchestratorError {
                        Label(error, systemImage: "exclamationmark.triangle.fill")
                            .font(.caption2)
                            .foregroundStyle(ProjectCardColor.orange.stageLabelColor)
                            .lineLimit(2)
                    }

                    Spacer(minLength: 6)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            HStack(alignment: .center, spacing: 6) {
                ctaButton(for: page)
                if card.isMultiPage {
                    Text("\(index + 1)/\(card.pages.count)")
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.secondary)
                        .fixedSize()
                        .accessibilityLabel("Page \(index + 1) of \(card.pages.count)")
                }
            }
        }
        .padding(10)
        .frame(minHeight: 112, maxHeight: .infinity, alignment: .top)
        .background(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .fill(ProjectCardPalette.innerSlideBackground)
        )
        .overlay {
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .strokeBorder(ProjectCardPalette.innerSlideBorder(colorScheme: colorScheme), lineWidth: 1)
        }
        .shadow(color: .black.opacity(colorScheme == .dark ? 0.22 : 0.05), radius: 2, y: 1)
    }

    // MARK: - CTA Button

    private func ctaButton(for page: ProjectCardPage) -> some View {
        let isProminent: Bool
        let backgroundColor: Color
        let foregroundColor: Color
        let borderColor: Color

        switch page.cta.emphasis {
        case .prominent(let token):
            isProminent = true
            backgroundColor = token.swiftUIColor
            foregroundColor = .white
            borderColor = .clear
        case .secondary:
            isProminent = false
            backgroundColor = ProjectCardPalette.secondaryButtonFill(colorScheme: colorScheme)
            foregroundColor = .primary
            borderColor = ProjectCardPalette.secondaryButtonBorder(colorScheme: colorScheme)
        }

        return Button {
            onCTA(page)
        } label: {
            HStack(spacing: 4) {
                if isBusy {
                    ProgressView()
                        .controlSize(.mini)
                        .tint(isProminent ? .white : .secondary)
                }
                Text(page.cta.title)
                    .font(.caption.weight(.semibold))
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
            }
            .foregroundStyle(foregroundColor)
            .frame(maxWidth: .infinity)
            .padding(.horizontal, 8)
            .padding(.vertical, 7)
            .background(
                RoundedRectangle(cornerRadius: 9, style: .continuous)
                    .fill(backgroundColor)
            )
            .overlay {
                if !isProminent {
                    RoundedRectangle(cornerRadius: 9, style: .continuous)
                        .strokeBorder(borderColor, lineWidth: 1)
                }
            }
            .contentShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(isBusy)
        .opacity(isBusy ? 0.7 : 1)
    }

    // MARK: - Peeking Edge Cues & Mac Hover Chevrons

    @ViewBuilder
    private var carouselEdgeChevrons: some View {
        let canStepBack = activeIndex > 0
        let canStepForward = activeIndex < card.pages.count - 1

        #if os(macOS)
        HStack {
            if canStepBack {
                macChevronButton(systemImage: "chevron.left", label: "Previous card page") {
                    stepPage(by: -1)
                }
            }
            Spacer(minLength: 0)
            if canStepForward {
                macChevronButton(systemImage: "chevron.right", label: "Next card page") {
                    stepPage(by: 1)
                }
            }
        }
        .padding(.horizontal, 3)
        .opacity(isHovering ? 1 : 0.45)
        #else
        HStack {
            if canStepBack {
                Image(systemName: "chevron.left")
                    .font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(.secondary.opacity(0.65))
                    .padding(.leading, 2)
            }
            Spacer(minLength: 0)
            if canStepForward {
                Image(systemName: "chevron.right")
                    .font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(.secondary.opacity(0.65))
                    .padding(.trailing, 2)
            }
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
        #endif
    }

    #if os(macOS)
    private func macChevronButton(
        systemImage: String,
        label: String,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(.caption2.weight(.bold))
                .foregroundStyle(.primary)
                .frame(width: 22, height: 22)
                .background(
                    Circle()
                        .fill(ProjectCardPalette.hoverChevronBackground(colorScheme: colorScheme))
                        .shadow(color: .black.opacity(0.16), radius: 2, y: 1)
                )
        }
        .buttonStyle(.plain)
        .help(label)
        .accessibilityLabel(label)
    }
    #endif

    private func stepPage(by delta: Int) {
        let next = activeIndex + delta
        guard card.pages.indices.contains(next) else { return }
        withAnimation(.snappy(duration: 0.25)) {
            selectedPageID = card.pages[next].id
        }
    }

    // MARK: - Context Menu (Long-Press on iOS, Right-Click on Mac)

    @ViewBuilder
    private func cardContextMenu(for page: ProjectCardPage) -> some View {
        if !card.app.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            Button {
                onShowInGraph(page)
            } label: {
                Label("Show in app graph", systemImage: "point.3.connected.trianglepath.dotted")
            }
        }

        if let session = page.tmuxSession {
            Button {
                copySessionName(session)
            } label: {
                Label("Copy session", systemImage: "doc.on.doc")
            }
        }

        if let task = page.task, !page.secondaryActions.isEmpty {
            Divider()
            ForEach(page.secondaryActions) { action in
                Button(
                    TaskStatusText.label(action.trigger),
                    role: action.isDestructive ? .destructive : nil
                ) {
                    onSecondaryAction(action, task)
                }
            }
        }
    }
}

/// Proposal C's 5-segment horizontal lifecycle progress track (`Draft`, `Plan`, `Run`, `Deploy`, `Done`).
/// Completed milestones fill green, the active milestone uses the active page's stage color, and
/// upcoming milestones remain muted gray.
struct ProjectTrackBar: View {
    var segments: [ProjectTrackSegment]

    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        HStack(spacing: 4) {
            ForEach(segments) { segment in
                Capsule()
                    .fill(fillColor(for: segment.state))
                    .frame(maxWidth: .infinity)
                    .frame(height: 4)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilitySummary)
    }

    private func fillColor(for state: ProjectTrackSegment.State) -> Color {
        switch state {
        case .completed:
            return .green
        case .active(let token):
            return token.swiftUIColor
        case .pending:
            return ProjectCardPalette.pendingTrackFill(colorScheme: colorScheme)
        }
    }

    private var accessibilitySummary: String {
        if let current = segments.first(where: {
            if case .active = $0.state { return true }
            return false
        }) {
            return "Lifecycle step: \(current.step.title)"
        }
        return "Lifecycle progress"
    }
}
```

- [ ] **Step 2: Commit**

```bash
git add ios/Sources/Claudio/ProjectCardView.swift
git commit -m "ios: add Proposal C ProjectCardView with 5-segment track and peeking inner slide"
```

---

### Task 4: Build `ProjectCardsView` — Filter Chips, Adaptive Grid, CTA Dispatcher, Sheets, Confirmation Dialog & `409` Notice (`ProjectCardsView.swift`)

**Files:**
- Create: `ios/Sources/Claudio/ProjectCardsView.swift`

**Behavioural checklist covered by this file:**
- **Filter chips** (Spec §5, `grid-overview.png`): `All (N)`, `Needs me (N)`, `Active (N)`, `Done (N)` using `ProjectCardFilter.allCases` and `ProjectCardFilter.counts(for: allCards)`.
- **Adaptive grid** (Spec §6):
  - Compact iOS (`horizontalSizeClass == .compact`): 2 flexible columns, `10 pt` column & row spacing, `12 pt` horizontal padding (`178 pt` cards on `390 pt` iPhone).
  - Regular iOS (landscape iPhone / iPad): `GridItem(.adaptive(minimum: 175, maximum: 220), spacing: 12)` with `12 pt` horizontal padding.
  - Mac (`#if os(macOS)`): `GridItem(.adaptive(minimum: 220, maximum: 260), spacing: 12)` with `16 pt` padding (3–5 columns as the window resizes).
- **Pull-to-refresh**: `.refreshable { try? await store.refresh() }`.
- **Stable carousel selection**: `@State private var selectedPages: [String: String] = [:]` reconciled on `.onChange(of: allCards)` via `ProjectCard.reconcileSelections(_:for:)` inside `withAnimation(.snappy(duration: 0.25))` so page 2 stays pinned during background refreshes and animates smoothly to page 1 when resolved.
- **CTA actions** (Spec §§3–4, `ios/AGENTS.md`):
  - `.transition(taskID, trigger, _, _)` -> `store.fire(trigger, on: liveTask)`; `409` displays server error in `store.notice` and re-renders from server's returned task (`InboxStore.fire` already swaps in `error.task` and refreshes apps).
  - `.approveProject(projectID, app, taskIDs)` -> `store.approveProject(projectID, app: app, taskIDs: taskIDs)`; on error sets `store.notice = error.localizedDescription` and refreshes on `409` so stale cards update immediately.
  - `.answerTask(taskID, _)` -> pushes `.question(q)` (`QuestionDetailView`) when the task has 1 open question, or `.task(taskID)` (`TaskDetailsView` question flow) when it has multiple open questions.
  - `.answerQuestion(q)` -> pushes `.question(liveQuestion)` (`QuestionDetailView`).
  - `.openReview(reviewID)` -> pushes `.review(reviewID)` (`ReviewScreen`).
  - `.openTask(taskID)` -> pushes `.taskDetail(taskID)` (`TaskDetailsView`).
  - `.followUp(taskID)` -> presents `VoiceTaskSheet(followUpTo: liveTask)` in `.sheet(item: $followUpTask)`.
- **Context-menu secondary actions**: If `action.confirm != nil` (e.g. `cancel` while running -> `"This stops the running agent."`), presents a `.confirmationDialog` with `"Cancel task"` / `"Keep it"` before firing `store.fire(action.trigger, on: task)`.
- **Show in app graph**: Uses `GraphFocusTarget(task:)` when the page (or another page on the card) has a task; falls back to `onShowAppGraph(card.app)` for taskless questions/reviews that name an app.

- [ ] **Step 1: Create `ios/Sources/Claudio/ProjectCardsView.swift`**

```swift
import ClaudioCore
import SwiftUI

/// The Cards screen shared by iPhone (`InboxView`) and Mac (`MacRootView`):
/// live filter chips (`All`, `Needs me`, `Active`, `Done`), newest-first adaptive grid of
/// Proposal C cards, CTA execution with `409` notice handling, Follow-up sheet, and confirmation
/// dialog for destructive context-menu actions.
struct ProjectCardsView: View {
    var onNavigate: (InboxRoute) -> Void
    var onShowInGraph: (GraphFocusTarget) -> Void
    var onShowAppGraph: (String) -> Void

    @Environment(InboxStore.self) private var store
    @Environment(\.colorScheme) private var colorScheme
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    #endif

    @State private var filter: ProjectCardFilter = .all
    /// Stable displayed page ID per card ID, preserved across live WebSocket refreshes.
    @State private var selectedPages: [String: String] = [:]
    /// Card IDs with an in-flight transition or project approval (guards double-taps).
    @State private var busyCards: Set<String> = []
    /// Task opened in `VoiceTaskSheet(followUpTo:)` from a Done card's Follow up CTA.
    @State private var followUpTask: ClaudioTask?
    /// Context-menu secondary action waiting on user confirmation (e.g. Cancel while running).
    @State private var confirmingAction: PendingCardAction?

    private struct PendingCardAction {
        var cardID: String
        var action: TaskAction
        var task: ClaudioTask
    }

    var body: some View {
        let allCards = store.projectCards
        let counts = ProjectCardFilter.counts(for: allCards)
        let filteredCards = filter.filter(allCards)

        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                filterStrip(counts: counts)

                if filteredCards.isEmpty {
                    emptyState(hasAnyCards: !allCards.isEmpty)
                        .frame(maxWidth: .infinity)
                        .padding(.top, 48)
                } else {
                    LazyVGrid(columns: gridColumns, spacing: gridSpacing) {
                        ForEach(filteredCards) { card in
                            ProjectCardView(
                                card: card,
                                selectedPageID: selectedPageBinding(for: card),
                                isBusy: busyCards.contains(card.id),
                                onCTA: { page in handleCTA(page.cta, card: card, page: page) },
                                onOpenBody: { page in onNavigate(page.route) },
                                onShowInGraph: { page in handleShowInGraph(card: card, page: page) },
                                onSecondaryAction: { action, task in
                                    handleSecondaryAction(action, on: task, cardID: card.id)
                                }
                            )
                        }
                    }
                    .padding(.horizontal, gridHorizontalPadding)
                    .padding(.bottom, 16)
                }
            }
            .padding(.top, 4)
        }
        .refreshable { try? await store.refresh() }
        .navigationTitle("Cards")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.large)
        #endif
        .statusToolbar()
        .onChange(of: allCards) { _, updated in
            withAnimation(.snappy(duration: 0.25)) {
                selectedPages = ProjectCard.reconcileSelections(selectedPages, for: updated)
            }
        }
        .sheet(item: $followUpTask) { task in
            VoiceTaskSheet(followUpTo: task)
        }
        .confirmationDialog(
            confirmingTitle,
            isPresented: Binding(
                get: { confirmingAction != nil },
                set: { if !$0 { confirmingAction = nil } }
            ),
            titleVisibility: .visible,
            presenting: confirmingAction
        ) { pending in
            let cancelsTask = pending.action.trigger == "cancel"
            Button(
                cancelsTask ? "Cancel task" : TaskStatusText.label(pending.action.trigger),
                role: pending.action.isDestructive ? .destructive : nil
            ) {
                fireTransition(pending.action.trigger, on: pending.task, cardID: pending.cardID)
            }
            if cancelsTask {
                Button("Keep it", role: .cancel) {}
            }
        } message: { pending in
            Text(pending.action.confirm ?? "")
        }
    }

    // MARK: - Grid Metrics (iPhone Compact, iPhone Landscape / iPad, Mac)

    private var gridColumns: [GridItem] {
        #if os(macOS)
        [GridItem(.adaptive(minimum: 220, maximum: 260), spacing: 12)]
        #else
        if horizontalSizeClass == .compact {
            [
                GridItem(.flexible(), spacing: 10),
                GridItem(.flexible(), spacing: 10),
            ]
        } else {
            [GridItem(.adaptive(minimum: 175, maximum: 220), spacing: 12)]
        }
        #endif
    }

    private var gridSpacing: CGFloat {
        #if os(macOS)
        12
        #else
        horizontalSizeClass == .compact ? 10 : 12
        #endif
    }

    private var gridHorizontalPadding: CGFloat {
        #if os(macOS)
        16
        #else
        12
        #endif
    }

    // MARK: - Filter Chips

    private func filterStrip(counts: [ProjectCardFilter: Int]) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(ProjectCardFilter.allCases) { chip in
                    let isSelected = filter == chip
                    let count = counts[chip, default: 0]
                    Button {
                        withAnimation(.snappy(duration: 0.2)) {
                            filter = chip
                        }
                    } label: {
                        Text("\(chip.title) (\(count))")
                            .font(.subheadline.weight(.semibold))
                            .monospacedDigit()
                            .foregroundStyle(
                                isSelected
                                    ? ProjectCardPalette.selectedChipForeground(colorScheme: colorScheme)
                                    : .primary
                            )
                            .padding(.horizontal, 12)
                            .padding(.vertical, 6)
                            .background(
                                Capsule()
                                    .fill(
                                        isSelected
                                            ? ProjectCardPalette.selectedChipBackground(colorScheme: colorScheme)
                                            : ProjectCardPalette.unselectedChipBackground(colorScheme: colorScheme)
                                    )
                            )
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
                }
            }
            .padding(.horizontal, gridHorizontalPadding)
            .padding(.vertical, 2)
        }
    }

    // MARK: - Empty States

    @ViewBuilder
    private func emptyState(hasAnyCards: Bool) -> some View {
        if !hasAnyCards {
            ContentUnavailableView(
                "No projects yet",
                systemImage: "square.grid.2x2",
                description: Text("Project clusters and standalone tasks appear here newest first.")
            )
        } else {
            ContentUnavailableView {
                Label("Nothing in \(filter.title)", systemImage: "square.grid.2x2")
            } description: {
                Text("No cards match the \(filter.title) filter right now.")
            } actions: {
                Button("Show all") {
                    withAnimation(.snappy(duration: 0.2)) {
                        filter = .all
                    }
                }
                .buttonStyle(.borderedProminent)
            }
        }
    }

    // MARK: - Selection Binding

    private func selectedPageBinding(for card: ProjectCard) -> Binding<String?> {
        Binding(
            get: { card.resolvedPageID(selected: selectedPages[card.id]) },
            set: { newID in
                if let newID {
                    selectedPages[card.id] = newID
                }
            }
        )
    }

    // MARK: - CTA, Context Menu & 409 Handling

    private func handleCTA(_ cta: ProjectCardCTA, card: ProjectCard, page: ProjectCardPage) {
        switch cta {
        case .transition(let taskID, let trigger, _, _):
            guard let task = liveTask(id: taskID, fallback: page.task) else {
                onNavigate(.taskDetail(taskID))
                return
            }
            fireTransition(trigger, on: task, cardID: card.id)

        case .approveProject(let projectID, let app, let taskIDs):
            approveProject(projectID, app: app, taskIDs: taskIDs, cardID: card.id)

        case .answerTask(let taskID, _):
            let openForTask = store.open
                .filter { $0.isOpen && $0.taskId == taskID }
                .sorted { $0.id < $1.id }
            let questions = openForTask.isEmpty ? page.questions : openForTask
            if questions.count == 1, let only = questions.first {
                onNavigate(.question(only))
            } else {
                onNavigate(.task(taskID))
            }

        case .answerQuestion(let question):
            let live = store.open.first(where: { $0.id == question.id }) ?? question
            onNavigate(.question(live))

        case .openReview(let reviewID):
            onNavigate(.review(reviewID))

        case .openTask(let taskID):
            onNavigate(.taskDetail(taskID))

        case .followUp(let taskID):
            guard let task = liveTask(id: taskID, fallback: page.task) else {
                onNavigate(.taskDetail(taskID))
                return
            }
            followUpTask = task
        }
    }

    private func handleShowInGraph(card: ProjectCard, page: ProjectCardPage) {
        if let task = page.task ?? card.pages.compactMap(\.task).first,
           let target = GraphFocusTarget(task: task) {
            onShowInGraph(target)
            return
        }
        onShowAppGraph(card.app)
    }

    private func handleSecondaryAction(_ action: TaskAction, on task: ClaudioTask, cardID: String) {
        let live = liveTask(id: task.id, fallback: task) ?? task
        if action.confirm != nil {
            confirmingAction = PendingCardAction(cardID: cardID, action: action, task: live)
        } else {
            fireTransition(action.trigger, on: live, cardID: cardID)
        }
    }

    /// Fires a single-task transition via `InboxStore.fire`. On a `409`, `store.fire` swaps in the
    /// server's returned task and refreshes the app before rethrowing; this shows the server's
    /// refusal message in `store.notice` without retrying or mutating optimistically.
    private func fireTransition(_ trigger: String, on task: ClaudioTask, cardID: String) {
        guard busyCards.insert(cardID).inserted else { return }
        Task {
            defer { busyCards.remove(cardID) }
            do {
                try await store.fire(trigger, on: task)
            } catch {
                store.notice = error.localizedDescription
            }
        }
    }

    /// Approves the project's visible drafts via `InboxStore.approveProject`. On a `409`, shows
    /// the server's message in `store.notice` and refreshes from the server so the card updates.
    private func approveProject(_ projectID: Int64, app: String, taskIDs: [Int64], cardID: String) {
        guard busyCards.insert(cardID).inserted else { return }
        Task {
            defer { busyCards.remove(cardID) }
            do {
                try await store.approveProject(projectID, app: app, taskIDs: taskIDs)
            } catch {
                store.notice = error.localizedDescription
                if (error as? APIError)?.statusCode == 409 {
                    try? await store.refresh()
                }
            }
        }
    }

    private func liveTask(id: Int64, fallback: ClaudioTask?) -> ClaudioTask? {
        store.tasks.first(where: { $0.id == id }) ?? fallback
    }

    private var confirmingTitle: String {
        guard let pending = confirmingAction else { return "" }
        return "\(TaskStatusText.label(pending.action.trigger)) task #\(pending.task.id)?"
    }
}
```

- [ ] **Step 2: Commit**

```bash
git add ios/Sources/Claudio/ProjectCardsView.swift
git commit -m "ios: add ProjectCardsView grid, filter chips, CTAs, sheets and 409 notice"
```

---

### Task 5: Wire iPhone Cards Tab & Navigation Stack in `InboxView.swift`

**Files:**
- Modify: `ios/Sources/Claudio/InboxView.swift:8-82` and `ios/Sources/Claudio/InboxView.swift:260-285`

- [ ] **Step 1: Add `cardsPath`, the `Cards` tab, `InboxRoute` destination, and `showAppGraph(_:)` to `InboxView.swift`**

1. In `ios/Sources/Claudio/InboxView.swift`, right after `@State private var tasksPath: [InboxRoute] = []` (line 11), add `cardsPath`:

```swift
    /// The Cards tab's stack: tapping a card body or non-sheet CTA pushes here.
    @State private var cardsPath: [InboxRoute] = []
```

(Keep `@State private var selectedTab: AppTab = .tasks` unchanged per Spec §6.)

2. In `InboxView.body`'s `TabView(selection: tabSelection)` (lines 46–78), insert `Tab("Cards", systemImage: "square.grid.2x2", value: AppTab.cards)` between `New Task` and `Tasks` (matching `grid-overview.png` and `AppTab.allCases == [.newTask, .cards, .tasks, .apps]`):

```swift
            TabView(selection: tabSelection) {
                // An action item, not a tab: tabSelection opens the sheet and keeps the
                // previous tab selected, so this content is never shown.
                Tab("New Task", systemImage: "plus.circle.fill", value: AppTab.newTask) {
                    Color.clear
                }
                Tab("Cards", systemImage: "square.grid.2x2", value: AppTab.cards) {
                    NavigationStack(path: $cardsPath) {
                        ProjectCardsView(
                            onNavigate: { cardsPath.append($0) },
                            onShowInGraph: showInGraph,
                            onShowAppGraph: showAppGraph
                        )
                        .navigationDestination(for: InboxRoute.self) { route in
                            switch route {
                            case .task(let id), .taskDetail(let id):
                                TaskDetailsView(
                                    taskID: id,
                                    context: .list,
                                    onShowInGraph: showInGraph,
                                    onFollowUpCreated: showCreatedTask,
                                    onDelete: { deletedID in
                                        cardsPath.removeAll { $0 == .task(deletedID) || $0 == .taskDetail(deletedID) }
                                    }
                                )
                            case .question(let q):
                                QuestionDetailView(question: q)
                            case .review(let id):
                                ReviewScreen(reviewID: id) {
                                    cardsPath = InboxRoute.path(cardsPath, closingReview: id)
                                }
                            }
                        }
                    }
                }
                Tab("Tasks", systemImage: "checklist", value: AppTab.tasks) {
```

3. Right below `showInGraph(_ target: GraphFocusTarget)` (around line 280), add `showAppGraph(_ app: String)` for taskless cards whose context menu triggers "Show in app graph":

```swift
    /// Opens an app's graph in the Apps tab without isolating a single task node
    /// (used by taskless question/review cards' "Show in app graph" context menu).
    private func showAppGraph(_ app: String) {
        let trimmed = app.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        store.graphFocus = nil
        selectedTab = .apps
        appsPath = [trimmed]
    }
```

- [ ] **Step 2: Commit**

```bash
git add ios/Sources/Claudio/InboxView.swift
git commit -m "ios: add Cards tab and navigation stack to InboxView"
```

---

### Task 6: Wire Mac Sidebar, Wide-Column `NavigationStack`, `⌘4`/`⌘5` Shortcuts & Command Palette

**Files:**
- Modify: `ios/Sources/Claudio/Mac/MacSidebar.swift:28-35`
- Modify: `ios/Sources/Claudio/Mac/MacRootView.swift:12-23, 80-145, 175-188`
- Modify: `ios/Sources/Claudio/Mac/MacDetailView.swift:30-42`
- Modify: `ios/Sources/Claudio/Mac/MacCommands.swift:18-36`

- [ ] **Step 1: Add `Cards` row to `ios/Sources/Claudio/Mac/MacSidebar.swift`**

In `ios/Sources/Claudio/Mac/MacSidebar.swift` (lines 30–34), put `Cards` right above `Orchestrator Queue` so the sidebar order matches `SidebarItem.fixed` (`⌘1` Inbox, `⌘2` Queued, `⌘3` Completed, `⌘4` Cards, `⌘5` Orchestrator Queue):

```swift
            Section {
                Label("Cards", systemImage: "square.grid.2x2")
                    .tag(SidebarItem.cards)
                Label("Orchestrator Queue", systemImage: "list.bullet.rectangle")
                    .tag(SidebarItem.queue)
            }
```

- [ ] **Step 2: Wire `Cards` wide column, `cardsPath` stack, and `.cards` command in `ios/Sources/Claudio/Mac/MacRootView.swift`**

1. Add `@State private var cardsPath: [InboxRoute] = []` right below `@State private var showingChangeLog = false` (line 18):

```swift
    /// The three-dot menu's Change Log item.
    @State private var showingChangeLog = false
    /// Navigation stack for screens pushed from the Cards wide column; popping restores scroll position.
    @State private var cardsPath: [InboxRoute] = []
```

2. In `body` (around line 40), clear `cardsPath` when switching away from `.cards` so Queue and App Graph views never inherit stale pushed routes:

```swift
            .onChange(of: window.state.sidebar) { old, new in
                if old == .cards && new != .cards {
                    cardsPath = []
                }
            }
```

3. Update `splitView` (lines 80–99) so the wide-column `NavigationStack` binds `$cardsPath` and resolves `InboxRoute` destinations:

```swift
    @ViewBuilder private var splitView: some View {
        if window.state.sidebar.hasListColumn {
            NavigationSplitView {
                sidebar
            } content: {
                listColumn
                    .navigationSplitViewColumnWidth(min: 300, ideal: 380)
                    // ⌫ on the selected task's row: the same confirmation as Task › Delete Task….
                    .onDeleteCommand(perform: focusedTask?.delete)
            } detail: {
                MacDetailView(window: window)
            }
        } else {
            NavigationSplitView {
                sidebar
            } detail: {
                NavigationStack(path: $cardsPath) {
                    wideColumn
                        .navigationDestination(for: InboxRoute.self) { route in
                            wideColumnDestination(route)
                        }
                }
            }
        }
    }
```

4. Update `listColumn` (lines 108–126) and `wideColumn` (lines 128–141), and add `wideColumnDestination(_:)`:

```swift
    /// The Inbox, Queued and Completed lists; their rows set the selection MacDetailView shows.
    @ViewBuilder private var listColumn: some View {
        switch window.state.sidebar {
        case .inbox:
            OpenInboxList(
                outline: store.inboxOutline,
                selection: $window.state.inboxSelection,
                openRequests: window.state.inboxOpenRequests
            )
                .navigationTitle("Inbox")
                .refreshable { try? await store.refresh() }
        case .queued:
            QueuedTasksList(selection: $window.state.queuedSelection)
                .navigationTitle("Queued")
        case .completed:
            CompletedTasksView(selection: $window.state.completedSelection)
                .navigationTitle("Completed")
        case .cards, .queue, .app:
            EmptyView()
        }
    }

    /// Cards, the Orchestrator Queue, or an app's graph, across the list and detail columns.
    @ViewBuilder private var wideColumn: some View {
        switch window.state.sidebar {
        case .cards:
            ProjectCardsView(
                onNavigate: { cardsPath.append($0) },
                onShowInGraph: { window.showInGraph($0, store: store) },
                onShowAppGraph: { window.state.showGraph(app: $0) }
            )
        case .queue:
            OrchestratorQueueView()
        case .app(let name):
            GraphView(app: name, onCreated: { window.showCreated($0, store: store) })
                .navigationTitle(name)
                .id(name)
        case .inbox, .queued, .completed:
            EmptyView()
        }
    }

    @ViewBuilder private func wideColumnDestination(_ route: InboxRoute) -> some View {
        switch route {
        case .task(let id), .taskDetail(let id):
            TaskDetailsView(
                taskID: id,
                context: .list,
                onShowInGraph: { window.showInGraph($0, store: store) },
                onFollowUpCreated: { window.showCreated($0, store: store) },
                onDelete: { deletedID in
                    cardsPath.removeAll { $0 == .task(deletedID) || $0 == .taskDetail(deletedID) }
                }
            )
            .id(id)
        case .question(let q):
            QuestionDetailView(question: q)
        case .review(let id):
            ReviewScreen(reviewID: id) {
                cardsPath = InboxRoute.path(cardsPath, closingReview: id)
            }
        }
    }
```

5. In `runCommand(_ command: PaletteCommand)` (lines 178–187), handle `.cards`:

```swift
    private func runCommand(_ command: PaletteCommand) {
        switch command {
        case .newTask: window.showingNewTask = true
        case .inbox: window.state.sidebar = .inbox
        case .queued: window.state.sidebar = .queued
        case .completed: window.state.sidebar = .completed
        case .cards: window.state.sidebar = .cards
        case .queue: window.state.sidebar = .queue
        case .settings: openSettings()
        case .refresh: Task { try? await store.refresh() }
        }
    }
```

- [ ] **Step 3: Handle `.cards` in `ios/Sources/Claudio/Mac/MacDetailView.swift`**

In `ios/Sources/Claudio/Mac/MacDetailView.swift` (lines 36–39), update the wide-column case:

```swift
        case .cards, .queue, .app:
            // MacRootView shows these in a two-column split view, never here.
            EmptyView()
```

- [ ] **Step 4: Add `⌘4` Cards and shift `⌘5` Orchestrator Queue in `ios/Sources/Claudio/Mac/MacCommands.swift`**

In `ios/Sources/Claudio/Mac/MacCommands.swift` (lines 18–33), update the View menu shortcuts:

```swift
        CommandGroup(before: .sidebar) {
            Button("Inbox") { window?.state.sidebar = .inbox }
                .keyboardShortcut("1")
                .disabled(window == nil)
            Button("Queued") { window?.state.sidebar = .queued }
                .keyboardShortcut("2")
                .disabled(window == nil)
            Button("Completed") { window?.state.sidebar = .completed }
                .keyboardShortcut("3")
                .disabled(window == nil)
            Button("Cards") { window?.state.sidebar = .cards }
                .keyboardShortcut("4")
                .disabled(window == nil)
            Button("Orchestrator Queue") { window?.state.sidebar = .queue }
                .keyboardShortcut("5")
                .disabled(window == nil)
            Button("Command Palette") { window?.showingPalette.toggle() }
                .keyboardShortcut("k")
                .disabled(window == nil)
```

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/Mac/MacSidebar.swift ios/Sources/Claudio/Mac/MacRootView.swift \
        ios/Sources/Claudio/Mac/MacDetailView.swift ios/Sources/Claudio/Mac/MacCommands.swift
git commit -m "macos: wire Cards sidebar row, wide-column stack and Cmd+4/Cmd+5 shortcuts"
```

---

### Task 7: Run Core Tests, Dictation Gate, and iOS + macOS App Target Build Checks

**Files:**
- Verify all files from Tasks 1–6 (no new code unless a compiler/check error must be fixed)

- [ ] **Step 1: Run the Swift core test suite**

Run:
```bash
cd ios && CLAUDIO_CORE_ONLY=1 swift test
```
Expected: PASS across all tests in `ClaudioCoreTests` (including `ProjectCardsTests`, `PushPayloadTests`, `MacNavigationTests`, and `PaletteTests`).

- [ ] **Step 2: Run the dictation check gate (`ios/README.md`, `.claudio/check`)**

Run:
```bash
scripts/check-dictation-test && scripts/check-dictation
```
Expected: Exit 0 with no un-allowed `TextField` / `TextEditor` findings.

- [ ] **Step 3: Type-check the macOS SwiftUI module (`scripts/check-macos-build`, `ios/README.md`)**

Run:
```bash
scripts/check-macos-build
```
Expected: Exits 0 (on the PC with swiftly + xtool's Darwin SDK, `swift build --build-system native --swift-sdk arm64-apple-macosx --scratch-path .build/macos --target Claudio` compiles `ClaudioCore` and the entire SwiftUI `Claudio` module with zero errors; on a machine without the SDK, prints `skipped` and exits 0).

- [ ] **Step 4: Build-check the iOS app target (`ios/README.md`, `ios/build.sh`)**

On Linux PC (with `xtool` installed):
```bash
cd ios && ./build.sh
```
Expected: `xtool dev build` succeeds and writes `ios/xtool/Claudio.app` with zero errors.

On a Mac (e.g. `immunemac`, with Xcode and `xcodegen`):
```bash
cd ios && xcodegen \
  && xcodebuild -project Claudio.xcodeproj -scheme ClaudioMac -configuration Debug build \
  && xcodebuild -project Claudio.xcodeproj -scheme Claudio -configuration Debug -destination 'generic/platform=iOS' CODE_SIGNING_ALLOWED=NO build
```
Expected: Both `ClaudioMac` and `ClaudioiOS` targets compile with `BUILD SUCCEEDED`.

- [ ] **Step 5: Verify clean git tree (and commit any build-fix adjustments if needed)**

Run:
```bash
git status --short
```
Expected: Empty output (clean working tree; do not commit generated `ios/xtool/` or `ios/Claudio.xcodeproj` artifacts if untracked/gitignored).

---

## Manual Verification Checklist (iPhone & Mac, Spec §8)

After deploying (`./deploy` / `./deploy-mac` or `scripts/install-mac` — outside this plan):
- **Proposal C layout:** Confirm 5-segment progress track, anchored App + Project header, white inner slide, peeking adjacent slide, `1/3` page indicator, dashed border on `Placing…` / `Being placed`, and `Forced` tag on forced queued tasks in both Light and Dark mode and at larger Dynamic Type sizes with no clipped text or buttons.
- **Gestures & Mac hover:** Swipe carousels horizontally while scrolling the grid vertically on iPhone; on Mac, hover multi-page cards and click `‹` / `›` chevrons to step pages without trackpad swipe.
- **CTAs, sheets, context menu & `409`:** Tap `Approve project`, `Approve`, `Answer` (1 question -> `QuestionDetailView`, multiple questions -> `TaskDetailsView`), `Open review`, `Retry merge`, `Force run`, `Complete`, and `Follow up` (opens `VoiceTaskSheet`); test long-press/right-click **Show in app graph**, **Copy session**, **Resolve**, **Move to draft**, and **Cancel** (shows `"This stops the running agent."` confirmation); trigger a stale transition to verify the `409` notice banner and live card re-render.
- **Navigation:** Verify iPhone tab order (`New Task`, `Cards`, `Tasks`, `Apps`), default launch tab `.tasks`, Mac sidebar **Cards** (`⌘4`) and **Orchestrator Queue** (`⌘5`), ⌘K palette **Open Cards** (`⌘4`), window resizing across 2–5 columns, and back navigation restoring exact grid scroll position.
