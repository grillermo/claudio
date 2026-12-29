# Inbox Outline (Plan 2: SwiftUI Views, Cleanup & Docs) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Switch the iPhone and Mac Inbox to the three-level status → app → item outline built on Plan 1's `ClaudioCore` types, remove the obsolete draft-grouping code and old Inbox rows while leaving Queued and Completed untouched, and update the README, screenshot mockup, and Mac smoke list.

**Architecture:** Prove and isolate the two SwiftUI `List` risks first (continuous vertical status line inside row content without breaking macOS selection or iOS draft swipes, and hiding the iOS disclosure chevron with `.navigationLinkIndicatorVisibility(.hidden)`) inside a new `InboxOutlineViews.swift` file. Then wire `InboxStore.inboxExpansion` / `inboxOutline`, rewrite `OpenInboxList` (shared by `TasksRootView` on iOS and `MacRootView` on macOS), delete `DraftGrouping`, `DraftExpansion`, their tests, and the obsolete Inbox row views, and refresh docs/screenshots.

**Tech Stack:** Swift 6.0, SwiftUI (iOS 18+ / macOS 15+, Xcode 27 SDK), `ClaudioCore`, `xtool` (`ios/build.sh`), Darwin cross-type-check (`scripts/check-macos-build`), `rsvg-convert` (screenshot mockup).

**Spec:** `docs/superpowers/specs/2026-12-28-inbox-outline-design.md`

**Prerequisite plan:** `docs/superpowers/plans/2026-12-28-inbox-outline-1.md` (owns `InboxSections.completing`, `TaskDisplay.inboxHeading`, `InboxTag` / `InboxTags`, `InboxOutline`, `InboxExpansion`, and their `ClaudioCoreTests`).

**Project rules:** `ios/AGENTS.md` (server `display_status` / `actions` / `needs_approval` drive behavior; never add client-side status tables or PATCHes; `Queued` and `Completed` must not change).

---

## How `Claudio` Is Built and Checked on Linux

The `Claudio` SwiftUI target does **not** build under Linux `swift test` (`Package.swift` omits it when `CLAUDIO_CORE_ONLY=1` is set). Follow `ios/README.md` for automated checks on the PC:

- **Core unit tests (Linux):**
  ```bash
  cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
  ```
- **iOS SwiftUI build check (Linux, `xtool dev build`):**
  ```bash
  ios/build.sh
  ```
- **macOS SwiftUI compile check (Linux, Darwin SDK type-check — catches iOS-only APIs leaking into shared code):**
  ```bash
  scripts/check-macos-build
  ```
- **Full pre-merge gate (dictation check, review UI check, macOS build check, Go tests, Ruby deploy tests, Swift Core tests):**
  ```bash
  ./.claudio/check
  ```

On Linux you cannot launch the iOS Simulator, install to a phone, or run `ClaudioMac`. Building/installing on Apple hardware (`./deploy` for iPhone; `scripts/install-mac` or `cd ios && xcodegen && xcodebuild -project Claudio.xcodeproj -scheme ClaudioMac -configuration Debug build` on `immunemac`) and every visual, gesture, Dynamic Type, contrast, and VoiceOver check are **left for a person to check** (see Task 5).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `ios/Sources/Claudio/InboxOutlineViews.swift` | Create | Outline geometry & visual primitives (`InboxOutlineMetrics`, `InboxStatus.outlineColor`, `InboxOutlineRail`, `InboxStatusHeadingRow`, `InboxAppGroupRow`, `InboxTag.Tone.outlineColor`, `InboxOutlineTagView`, `InboxOutlineItemContent`) |
| `ios/Sources/Claudio/InboxStore.swift` | Modify | Replace `draftExpansion` with `inboxExpansion = InboxExpansion()` (reset in `forgetTasks()`), add `var inboxOutline: InboxOutline` |
| `ios/Sources/Claudio/InboxView.swift` | Modify | Rewrite `OpenInboxList` for `InboxOutline`; update `TasksRootView` call site; delete `DraftProjectHeader`, `TaskGroupRow`, `RunningTaskRow`, and `DraftTaskRow.showApp` |
| `ios/Sources/Claudio/Mac/MacRootView.swift` | Modify | Pass `outline: store.inboxOutline` to `OpenInboxList` |
| `ios/Sources/ClaudioCore/DraftGrouping.swift` | Delete | Superseded by `InboxOutline` |
| `ios/Sources/ClaudioCore/DraftExpansion.swift` | Delete | Superseded by `InboxExpansion` |
| `ios/Tests/ClaudioCoreTests/DraftGroupingTests.swift` | Delete | Superseded by `InboxOutlineTests` |
| `ios/Tests/ClaudioCoreTests/DraftExpansionTests.swift` | Delete | Superseded by `InboxExpansionTests` |
| `docs/screenshots/inbox.svg` | Modify | Update mockup SVG to the new Inbox outline (invented apps/tasks, dark theme) |
| `docs/screenshots/inbox.png` | Modify | Re-render `300x600` PNG from `inbox.svg` via `rsvg-convert` |
| `README.md` | Modify | Update the **Inbox** bullet under Features › iOS app |
| `ios/README.md` | Modify | Update Smoke list item 1 (**Tasks › Inbox**) for the outline |

**Explicitly untouched:** `QueuedTasksList`, `CompletedTasksView`, `CompletedTaskRow` (keeps its `showApp`), `DraftTaskRow` (still used by Queued, minus `showApp`), `ReviewRow`, `QuestionRow`, `StatusPill`, `TaskSessionLabel`, `CopySessionMenuItem`, `ApproveSwipeModifier`, `PillFlowLayout`.

---

### Task 1: Verify Plan 1 APIs & Build the Two *Try Early* Outline Primitives (`InboxOutlineViews.swift`)

Solve the two spec *Try early* risks before touching `OpenInboxList`:
1. **Continuous vertical status line** across rows in `List` on both iOS and macOS — drawn *inside* row content via `.overlay(alignment: .leading)` (not `.listRowBackground`, so macOS selection highlights stay visible), paired with `.listStyle(.plain)`, `.listRowInsets(EdgeInsets())`, `.listRowSeparator(.hidden)`, `.environment(\.defaultMinListRowHeight, 1)`, and `#if os(iOS) .listRowSpacing(0) #endif`. Placing `.approveSwipe(...)` inside the trailing column leaves the status line stationary while a draft slides right on iPhone.
2. **Hiding the disclosure arrow** on iPhone — `.navigationLinkIndicatorVisibility(.hidden)` (available iOS 17+ / macOS 14+ in this SDK) keeps a genuine `NavigationLink(value:)` so iOS tap-to-push, iOS draft swipe, VoiceOver, and macOS `List(selection:)` arrow keys all keep working.

**Files:**
- Check: `ios/Sources/ClaudioCore/{InboxGrouping,TaskDisplay,InboxTags,InboxOutline,InboxExpansion}.swift`
- Create: `ios/Sources/Claudio/InboxOutlineViews.swift`

- [ ] **Step 1: Verify Plan 1's `ClaudioCore` public contract against the checkout**

Run:
```bash
grep -rn "public var completing:\|struct InboxHeading\|func inboxHeading(\|public struct InboxTag:\|public enum InboxTags\|public enum InboxStatus:\|public struct InboxAppKey:\|public struct InboxOutlineItem:\|public struct InboxAppGroup:\|public struct InboxStatusGroup:\|public struct InboxOutline:\|public struct InboxExpansion:" ios/Sources/ClaudioCore/
```
Expected: every symbol listed in Plan 1's Public API Contract (`InboxGrouping.swift`, `TaskDisplay.swift`, `InboxTags.swift`, `InboxOutline.swift`, `InboxExpansion.swift`) is present. If any name differs from Plan 1, update the references in Tasks 1–2 before writing code.

Also verify the Core tests pass as a clean baseline:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```
Expected: PASS with 0 failures.

- [ ] **Step 2: Create `ios/Sources/Claudio/InboxOutlineViews.swift`**

Write `ios/Sources/Claudio/InboxOutlineViews.swift`:

```swift
import ClaudioCore
import SwiftUI
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

/// Shared horizontal alignment constants so the status square, vertical status rail, app chevron,
/// item text, and per-app hairline separator all line up cleanly on iPhone and Mac (down to 300pt).
enum InboxOutlineMetrics {
    static let leadingMargin: CGFloat = 16
    static let trailingMargin: CGFloat = 16
    /// Width of the status square and the leading rail column that centers the 2pt vertical line.
    static let railWidth: CGFloat = 14
    static let railLineWidth: CGFloat = 2
    /// Total leading space reserved for the rail overlay (`leadingMargin + railWidth`).
    static let railColumnWidth: CGFloat = leadingMargin + railWidth
    /// Gap from the square/rail to the status title and app chevron.
    static let railToChevron: CGFloat = 10
    static let chevronWidth: CGFloat = 12
    static let chevronToAppName: CGFloat = 6
    /// Leading inset from the rail's trailing edge to item text and item separators, matching
    /// the app name's leading edge (`railToChevron + chevronWidth + chevronToAppName`).
    static let railToItemText: CGFloat = railToChevron + chevronWidth + chevronToAppName
}

extension InboxStatus {
    /// Status square and vertical rail color for each Inbox status group.
    var outlineColor: Color {
        switch self {
        case .needsReview: .red
        case .reviews: .purple
        case .waitingForAnswer, .otherQuestions: .orange
        case .running: .indigo
        case .completing: .teal
        case .drafts: .gray
        }
    }
}

extension InboxTag.Tone {
    /// Foreground color with at least 4.5:1 contrast in both light and dark mode.
    /// Light orange matches the spec mockup (`#B25E00`, 4.67:1 on white); dark orange is `#FFB340`.
    /// Light purple is `#7A3BB8` (6.66:1 on white); dark purple is `#D09CFF`.
    var outlineColor: Color {
        switch self {
        case .gray: .secondary
        case .orange: Self.orangeText
        case .purple: Self.purpleText
        }
    }

    private static let orangeText = adaptiveColor(lightHex: 0xB25E00, darkHex: 0xFFB340)
    private static let purpleText = adaptiveColor(lightHex: 0x7A3BB8, darkHex: 0xD09CFF)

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

/// The continuous vertical line drawn in `.overlay(alignment: .leading)` inside every app row and
/// item row of a status group. Drawing it in the row's content (never `.listRowBackground`) lets
/// macOS draw its selection highlight behind it and keeps it stationary when an iOS draft slides.
struct InboxOutlineRail: View {
    var color: Color

    var body: some View {
        Rectangle()
            .fill(color)
            .frame(width: InboxOutlineMetrics.railLineWidth)
            // On macOS, a 1pt vertical bleed bridges any 1px intercell seam in plain List.
            #if os(macOS)
            .padding(.vertical, -1)
            #endif
            .frame(width: InboxOutlineMetrics.railWidth)
            .padding(.leading, InboxOutlineMetrics.leadingMargin)
            .accessibilityHidden(true)
    }
}

/// Status group heading row: colored rounded square, bold title, and total row count (including
/// rows inside collapsed apps). Rendered as a plain row rather than a `Section` header so it
/// scrolls away with the list and does not pin at the top.
struct InboxStatusHeadingRow: View {
    var status: InboxStatus
    var title: String
    var count: Int
    var isFirstGroup: Bool

    var body: some View {
        HStack(alignment: .center, spacing: InboxOutlineMetrics.railToChevron) {
            RoundedRectangle(cornerRadius: 4, style: .continuous)
                .fill(status.outlineColor)
                .frame(width: InboxOutlineMetrics.railWidth, height: InboxOutlineMetrics.railWidth)
                .accessibilityHidden(true)
            Text(title)
                .font(.title3.weight(.bold))
                .foregroundStyle(.primary)
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 8)
            Text("\(count)")
                .font(.body)
                .foregroundStyle(.secondary)
                .monospacedDigit()
        }
        .padding(.leading, InboxOutlineMetrics.leadingMargin)
        .padding(.trailing, InboxOutlineMetrics.trailingMargin)
        .padding(.top, isFirstGroup ? 8 : 18)
        .padding(.bottom, 6)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(title), \(count)")
        .accessibilityAddTraits(.isHeader)
    }
}

/// Collapsible app row inside a status group: stationary vertical status rail, disclosure chevron,
/// app name, and item count. Tapping anywhere on the row toggles disclosure.
struct InboxAppGroupRow: View {
    var statusColor: Color
    var name: String
    var count: Int
    var isExpanded: Bool
    var onToggle: () -> Void

    var body: some View {
        Button(action: onToggle) {
            HStack(alignment: .firstTextBaseline, spacing: InboxOutlineMetrics.chevronToAppName) {
                Image(systemName: "chevron.right")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .rotationEffect(.degrees(isExpanded ? 90 : 0))
                    .frame(width: InboxOutlineMetrics.chevronWidth, alignment: .center)
                    .accessibilityHidden(true)
                Text(name)
                    .font(.headline)
                    .foregroundStyle(.primary)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 8)
                Text("\(count)")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
            .padding(.leading, InboxOutlineMetrics.railColumnWidth + InboxOutlineMetrics.railToChevron)
            .padding(.trailing, InboxOutlineMetrics.trailingMargin)
            .padding(.vertical, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .overlay(alignment: .leading) {
            InboxOutlineRail(color: statusColor)
        }
        .accessibilityLabel("\(name), \(count)")
        .accessibilityValue(isExpanded ? "Expanded" : "Collapsed")
        .accessibilityHint(isExpanded ? "Collapses app group" : "Expands app group")
    }
}

/// One outlined tag box (thin gray border, no fill) holding an icon or mini spinner and wrapping
/// text. Never truncates: a tag wider than the row wraps inside itself.
struct InboxOutlineTagView: View {
    var tag: InboxTag

    var body: some View {
        HStack(alignment: tag.icon == .spinner ? .center : .firstTextBaseline, spacing: 4) {
            iconView
                .accessibilityHidden(true)
            Text(tag.text)
                .font(.caption)
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
        }
        .foregroundStyle(tag.tone.outlineColor)
        .padding(.horizontal, 7)
        .padding(.vertical, 3)
        .overlay {
            RoundedRectangle(cornerRadius: 5, style: .continuous)
                .strokeBorder(Color.secondary.opacity(0.35), lineWidth: 1)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(tag.text)
    }

    @ViewBuilder private var iconView: some View {
        switch tag.icon {
        case .symbol(let name):
            Image(systemName: name)
                .font(.caption)
        case .spinner:
            ProgressView()
                .controlSize(.mini)
        }
    }
}

/// The content column of an Inbox outline item (task, document, or taskless question):
/// one wrapping first line (`Project: Title` or `Title`), followed by outlined tags wrapped via
/// `PillFlowLayout`. Applied to the right of `InboxOutlineRail`, so iOS `.approveSwipe` slides
/// only this content while the status line and hairline separator stay still.
struct InboxOutlineItemContent: View {
    var item: InboxOutlineItem

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            headingView
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
            let tags = item.tags
            if !tags.isEmpty {
                PillFlowLayout(spacing: 6) {
                    ForEach(tags) { tag in
                        InboxOutlineTagView(tag: tag)
                    }
                }
            }
        }
        .padding(.leading, InboxOutlineMetrics.railToItemText)
        .padding(.trailing, InboxOutlineMetrics.trailingMargin)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var headingView: some View {
        if let project = item.heading.project {
            Text("\(Text("\(project): ").font(.body).foregroundStyle(.secondary))\(Text(item.heading.title).font(.body.weight(.semibold)).foregroundStyle(.primary))")
        } else {
            Text(item.heading.title)
                .font(.body.weight(.semibold))
                .foregroundStyle(.primary)
        }
    }
}
```

- [ ] **Step 3: Compile-check `InboxOutlineViews.swift` for both iOS and macOS**

Run:
```bash
ios/build.sh && scripts/check-macos-build
```
Expected: both commands exit 0 with no errors.

> **Early visual-risk notes for the human check (Task 5):**
> - **Continuous line:** If `NSTableView` on macOS still shows a 1px gap or clipping around `InboxOutlineRail`, adjust the `#if os(macOS) .padding(.vertical, -1) #endif` bleed in `InboxOutlineRail` (or test `.listRowBackground(Color.clear)` only for non-selectable rows).
> - **Hidden arrow:** If `.navigationLinkIndicatorVisibility(.hidden)` on iPhone hides the chevron graphic but still reserves trailing empty space in `.listStyle(.plain)`, fall back on `#if os(iOS)` to `ZStack` with a zero-opacity `NavigationLink(value: item.route) { EmptyView() }.opacity(0)` behind the visible row (or a `Button` appending to `tasksPath` so VoiceOver sees a single element).

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/InboxOutlineViews.swift
git commit -m "feat(ios): add Inbox outline row, rail, heading and tag views"
```

---

### Task 2: Wire `InboxStore`, Rewrite `OpenInboxList`, and Update `MacRootView`

Switch `InboxStore` to `InboxExpansion` and `InboxOutline`, replace `OpenInboxList`'s sections with the flat `.plain` outline `List` (including hidden arrows, stationary status rails, per-app hairline separators, draft swipe/context-menu/VoiceOver approvals, Copy Session Name context menus, and Mac reveal/selection), and pass `store.inboxOutline` from `TasksRootView` and `MacRootView`.

**Files:**
- Modify: `ios/Sources/Claudio/InboxStore.swift:22-26`, `ios/Sources/Claudio/InboxStore.swift:98-105`, `ios/Sources/Claudio/InboxStore.swift:346-358`
- Modify: `ios/Sources/Claudio/InboxView.swift:425-431`, `ios/Sources/Claudio/InboxView.swift:553-733`
- Modify: `ios/Sources/Claudio/Mac/MacRootView.swift:106-112`

- [ ] **Step 1: Update `ios/Sources/Claudio/InboxStore.swift`**

Make three edits in `ios/Sources/Claudio/InboxStore.swift`:

1. Replace line 23–24 (`draftExpansion`):
```swift
    /// Which app groups of the Inbox outline are open, kept until the app quits or the server changes.
    var inboxExpansion = InboxExpansion()
```

2. In `forgetTasks()` (around line 101), replace `draftExpansion = DraftExpansion()` with:
```swift
        inboxExpansion = InboxExpansion()
```

3. Right after `var inboxSections: InboxSections` (around line 350), add `inboxOutline`:
```swift
    /// The Inbox's three-level outline: status groups, app groups and items, all ordered.
    var inboxOutline: InboxOutline {
        InboxOutline(
            sections: inboxSections,
            pendingReviews: pendingReviews,
            projectName: projectTitle(for:)
        )
    }
```

- [ ] **Step 2: Rewrite `OpenInboxList` and update `TasksRootView` in `ios/Sources/Claudio/InboxView.swift`**

1. In `TasksRootView.list` (around line 427), replace `OpenInboxList(sections: store.inboxSections)` with:
```swift
        case .inbox: OpenInboxList(outline: store.inboxOutline)
```

2. Replace `OpenInboxList` (currently lines 553–733, including Plan 1's temporary `runningTasks` lines) with:

```swift
/// The Inbox outline: status groups, collapsible app groups beside a vertical status line,
/// and item rows (tasks, documents, taskless questions). Shared by iPhone (`TasksRootView`) and
/// Mac (`MacRootView`); stays a `List` so swiping, selection and keyboard navigation keep working.
struct OpenInboxList: View {
    var outline: InboxOutline
    /// The Mac split view's selection: rows set it instead of pushing. iOS passes none.
    var selection: Binding<InboxRoute?>? = nil
    @Environment(InboxStore.self) private var store
    /// Projects whose approval is running: a second approval is ignored until the first finishes.
    @State private var approvingProjects: Set<Int64> = []

    var body: some View {
        SelectableList(selection: listSelection) {
            ForEach(outline.groups) { group in
                InboxStatusHeadingRow(
                    status: group.status,
                    title: group.title,
                    count: group.count,
                    isFirstGroup: group.status == outline.groups.first?.status
                )
                .id("status-\(group.status.rawValue)")
                .listRowInsets(EdgeInsets())
                .listRowSeparator(.hidden)
                .selectionDisabled(true)

                ForEach(group.apps) { app in
                    let isExpanded = store.inboxExpansion.isExpanded(
                        app.key,
                        isFirst: group.apps.first?.key == app.key
                    )
                    let visibleItems = store.inboxExpansion.visibleItems(in: app, of: group)
                    let lastItemID = visibleItems.last?.id

                    InboxAppGroupRow(
                        statusColor: group.status.outlineColor,
                        name: app.name,
                        count: app.count,
                        isExpanded: isExpanded,
                        onToggle: {
                            withAnimation(.snappy(duration: 0.2)) {
                                store.inboxExpansion.toggle(app.key, in: outline)
                            }
                        }
                    )
                    .id("app-\(app.key.status.rawValue)-\(app.key.app)")
                    .listRowInsets(EdgeInsets())
                    .listRowSeparator(.hidden)
                    .selectionDisabled(true)

                    ForEach(visibleItems) { item in
                        itemRow(
                            item,
                            statusColor: group.status.outlineColor,
                            showsSeparator: item.id != lastItemID
                        )
                    }
                }
            }
        }
        .listStyle(.plain)
        #if os(iOS)
        .listRowSpacing(0)
        #endif
        .environment(\.defaultMinListRowHeight, 1)
        .overlay {
            if outline.isEmpty {
                ContentUnavailableView("Nothing next", systemImage: "tray")
            }
        }
        // Opening an item from elsewhere (notification, menu bar, command palette) or an already-
        // selected item moving to another group opens its app group so its row is highlighted.
        .onChange(of: outline.locate(selection?.wrappedValue), initial: true) { _, location in
            store.inboxExpansion.reveal(location, in: outline)
        }
    }

    /// `selection`, keeping the detail screen open when its app group closes, when the selected
    /// item moves between groups, or when a task is approved from its details screen.
    private var listSelection: Binding<InboxRoute?>? {
        guard let selection else { return nil }
        return Binding {
            // Map to the row's actual route in this outline so `.taskDetail` vs `.task` (and
            // refreshed question values) highlights the row immediately.
            outline.locate(selection.wrappedValue)?.rowRoute ?? selection.wrappedValue
        } set: { proposed in
            let current = selection.wrappedValue
            // Use the store's live outline, not this view's snapshot: the row may have moved or
            // left since it was drawn.
            let liveOutline = store.inboxOutline
            let kept = store.inboxExpansion.selection(from: current, to: proposed, in: liveOutline)
            selection.wrappedValue = store.detailsApproval.selection(
                from: current, to: kept, in: store.tasks, isListed: liveOutline.lists
            )
        }
    }

    @ViewBuilder
    private func itemRow(
        _ item: InboxOutlineItem,
        statusColor: Color,
        showsSeparator: Bool
    ) -> some View {
        let draftInfo = draftApprovalInfo(for: item)
        let sessionTask = sessionTask(for: item)

        NavigationLink(value: item.route) {
            VStack(alignment: .leading, spacing: 0) {
                itemBody(item, draftInfo: draftInfo)
                if showsSeparator {
                    Divider()
                        .padding(.leading, InboxOutlineMetrics.railToItemText)
                        .padding(.trailing, InboxOutlineMetrics.trailingMargin)
                        .accessibilityHidden(true)
                }
            }
            .padding(.leading, InboxOutlineMetrics.railColumnWidth)
            .overlay(alignment: .leading) {
                InboxOutlineRail(color: statusColor)
            }
        }
        .navigationLinkIndicatorVisibility(.hidden)
        .listRowInsets(EdgeInsets())
        .listRowSeparator(.hidden)
        #if os(macOS)
        .swipeActions(edge: .leading, allowsFullSwipe: true) {
            if let draftInfo, draftInfo.canApprove {
                Button("Approve", systemImage: "checkmark.circle") { approve(draftInfo.task) }
                    .tint(.green)
            }
        }
        .contextMenu {
            if let draftInfo, draftInfo.canApprove {
                approvalButtons(draftInfo.task, projectTitle: draftInfo.projectTitle)
            } else if let sessionTask {
                CopySessionMenuItem(task: sessionTask)
            }
        }
        #else
        .contextMenu {
            if let sessionTask {
                CopySessionMenuItem(task: sessionTask)
            }
        }
        .accessibilityActions {
            if let draftInfo, draftInfo.canApprove {
                approvalButtons(draftInfo.task, projectTitle: draftInfo.projectTitle)
            }
        }
        #endif
    }

    /// Item body placed to the right of `InboxOutlineRail`. On iOS, `.approveSwipe` wraps only
    /// this view so the status line and hairline separator stay still while a draft slides right.
    @ViewBuilder
    private func itemBody(_ item: InboxOutlineItem, draftInfo: DraftApprovalInfo?) -> some View {
        let content = InboxOutlineItemContent(item: item)
        #if os(iOS)
        if let draftInfo {
            content.approveSwipe(
                isEnabled: draftInfo.canApprove,
                projectName: draftInfo.projectTitle,
                onApproveTask: { approve(draftInfo.task) },
                onApproveProject: draftInfo.task.projectId.map { id in
                    { approveProject(id, app: draftInfo.task.app) }
                }
            )
        } else {
            content
        }
        #else
        content
        #endif
    }

    private struct DraftApprovalInfo {
        var task: ClaudioTask
        var projectTitle: String?
        var canApprove: Bool
    }

    private func draftApprovalInfo(for item: InboxOutlineItem) -> DraftApprovalInfo? {
        guard item.status == .drafts, case .task(let task, let projectTitle) = item.payload else {
            return nil
        }
        return DraftApprovalInfo(
            task: task,
            projectTitle: projectTitle,
            canApprove: TaskDisplay.canSwipeApprove(task)
        )
    }

    /// The task whose session name can be copied from the context menu: Needs review, Waiting for
    /// your answer, Running, and Completing tasks with a session.
    private func sessionTask(for item: InboxOutlineItem) -> ClaudioTask? {
        switch (item.status, item.payload) {
        case (.needsReview, .task(let task, _)),
             (.running, .task(let task, _)),
             (.completing, .task(let task, _)):
            return task.resumeSessionLabel != nil ? task : nil
        case (.waitingForAnswer, .taskGroup(let group, _)):
            guard let task = group.task, task.resumeSessionLabel != nil else { return nil }
            return task
        default:
            return nil
        }
    }

    /// "Approve", and "Approve project" when the task has one: the Mac's right-click menu and
    /// the iPhone's VoiceOver actions.
    @ViewBuilder
    private func approvalButtons(_ task: ClaudioTask, projectTitle: String?) -> some View {
        Button("Approve", systemImage: "checkmark.circle") { approve(task) }
        if let projectID = task.projectId {
            Button(
                projectTitle.map { "Approve project \($0)" } ?? "Approve project",
                systemImage: "checkmark.rectangle.stack"
            ) { approveProject(projectID, app: task.app) }
        }
    }

    /// Approves every draft of the project the Inbox holds, also one listed under its open
    /// questions; the store then refetches the tasks, so the whole cluster leaves Drafts. A failure
    /// shows in the notice banner. Does nothing while the project's approval is already running.
    private func approveProject(_ projectID: Int64, app: String) {
        guard approvingProjects.insert(projectID).inserted else { return }
        let shown = store.tasks.draftTaskIDs(inProject: projectID)
        Task {
            defer { approvingProjects.remove(projectID) }
            do {
                try await store.approveProject(projectID, app: app, taskIDs: shown)
            } catch {
                store.notice = error.localizedDescription
            }
        }
    }

    /// Fires `approve` for one task; a refusal shows the server's message in the
    /// notice banner (the store has already rendered the task the server sent back).
    private func approve(_ task: ClaudioTask) {
        Task {
            do {
                try await store.fire(TaskDisplay.approveTrigger, on: task)
            } catch {
                store.notice = error.localizedDescription
            }
        }
    }
}
```

- [ ] **Step 3: Update `ios/Sources/Claudio/Mac/MacRootView.swift`**

In `MacRootView.listColumn` (line 108), replace:
```swift
        case .inbox:
            OpenInboxList(sections: store.inboxSections, selection: $window.state.inboxSelection)
                .navigationTitle("Inbox")
                .refreshable { try? await store.refresh() }
```
with:
```swift
        case .inbox:
            OpenInboxList(outline: store.inboxOutline, selection: $window.state.inboxSelection)
                .navigationTitle("Inbox")
                .refreshable { try? await store.refresh() }
```

- [ ] **Step 4: Compile-check both iOS and macOS, and verify Queued/Completed are untouched**

Run:
```bash
ios/build.sh && scripts/check-macos-build
```
Expected: both exit 0 cleanly.

Confirm `QueuedTasksList` and `CompletedTasksView` have zero diff:
```bash
git diff ios/Sources/Claudio/InboxView.swift | grep -n "QueuedTasksList\|CompletedTasksView" || true
```
Expected: no matches inside the diff hunks (only `TasksRootView` and `OpenInboxList` changed).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/InboxStore.swift ios/Sources/Claudio/InboxView.swift ios/Sources/Claudio/Mac/MacRootView.swift
git commit -m "feat(ios): switch OpenInboxList, InboxStore and MacRootView to InboxOutline"
```

---

### Task 3: Remove Obsolete Draft Grouping, Expansion, and Row Types

Remove every symbol superseded by the Inbox outline: `DraftGrouping`, `DraftExpansion`, their two test suites, `DraftProjectHeader`, `TaskGroupRow`, `RunningTaskRow`, and `DraftTaskRow`'s `showApp` parameter. Keep `DraftTaskRow` (used by Queued), `CompletedTaskRow` (keeps its `showApp`), `ReviewRow`, `QuestionRow`, `StatusPill`, and `TaskSessionLabel` intact.

**Files:**
- Delete: `ios/Sources/ClaudioCore/DraftGrouping.swift`
- Delete: `ios/Sources/ClaudioCore/DraftExpansion.swift`
- Delete: `ios/Tests/ClaudioCoreTests/DraftGroupingTests.swift`
- Delete: `ios/Tests/ClaudioCoreTests/DraftExpansionTests.swift`
- Modify: `ios/Sources/Claudio/InboxView.swift`

- [ ] **Step 1: Delete the obsolete `ClaudioCore` files and their tests**

```bash
git rm ios/Sources/ClaudioCore/DraftGrouping.swift \
       ios/Sources/ClaudioCore/DraftExpansion.swift \
       ios/Tests/ClaudioCoreTests/DraftGroupingTests.swift \
       ios/Tests/ClaudioCoreTests/DraftExpansionTests.swift
```

- [ ] **Step 2: Remove `DraftProjectHeader`, `TaskGroupRow`, `RunningTaskRow`, and `DraftTaskRow.showApp` from `ios/Sources/Claudio/InboxView.swift`**

1. Delete the entire `struct DraftProjectHeader: View { ... }` block (immediately after `OpenInboxList`).
2. Delete the entire `struct TaskGroupRow: View { ... }` and `struct RunningTaskRow: View { ... }` blocks (immediately above `DraftTaskRow`).
3. Simplify `DraftTaskRow` (now used exclusively by `QueuedTasksList`) by removing `var showApp: Bool = true` and the `if showApp` check:

```swift
/// A queued task (or draft waiting to be placed): its title, subtitle, app and status, tagged when
/// it waits for the user's approval.
struct DraftTaskRow: View {
    var task: ClaudioTask
    var projectTitle: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(TaskDisplay.title(for: task, projectTitle: projectTitle)).font(.headline).lineLimit(2)
            TaskSubtitle(task: task, projectTitle: projectTitle)
            HStack(spacing: 6) {
                Text(task.app).font(.caption).foregroundStyle(.secondary)
                ProjectNameLabel(name: projectTitle)
                AwaitingOrchestratorTag(task: task)
                StatusPill(text: TaskStatusText.detailsPill(task.status == TaskHold.onHoldStatus ? TaskHold.onHoldStatus : task.badgeStatus), color: taskStatusColor(task.badgeStatus))
                ForcedTag(task: task)
                NeedsApprovalTag(task: task)
                Spacer()
            }
        }
        .padding(.vertical, 2)
    }
}
```

- [ ] **Step 3: Verify no stray references remain and run Core tests + iOS/macOS builds**

Run:
```bash
grep -rn "DraftGrouping\|DraftExpansion\|draftExpansion\|DraftProjectHeader\|TaskGroupRow\|RunningTaskRow" ios/Sources/ ios/Tests/ || true
```
Expected: empty output.

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```
Expected: PASS (0 failures; `InboxOutlineTests` and `InboxExpansionTests` pass, deleted tests are gone).

Run:
```bash
ios/build.sh && scripts/check-macos-build
```
Expected: both exit 0 cleanly.

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/InboxView.swift
git commit -m "refactor(ios): remove obsolete DraftGrouping, DraftExpansion and old Inbox rows"
```

---

### Task 4: Update `README.md`, `docs/screenshots/inbox.{svg,png}`, and `ios/README.md` Smoke List

Refresh the user-facing docs and README screenshot mockup to match the new Inbox outline (using invented apps and tasks, matching the dark `#0b0b0d` phone mockup style of `graph.svg` and `task-details.svg`), and update the Mac smoke list in `ios/README.md`.

**Files:**
- Modify: `docs/screenshots/inbox.svg`
- Modify: `docs/screenshots/inbox.png`
- Modify: `README.md:9-15`, `README.md:78-82`
- Modify: `ios/README.md:224-225`

- [ ] **Step 1: Replace `docs/screenshots/inbox.svg` and render `docs/screenshots/inbox.png`**

Write `docs/screenshots/inbox.svg` (`390x780`, dark plain background, invented apps `pebble-notes`, `lumen-api`, `tidepool`, `drift-cli`, showing the new status → app → item outline, continuous colored status lines, colon project/title headings, outlined tags with WCAG-safe dark-mode colors, `Inbox / Queued / Completed` segmented control, and `New Task / Tasks (6) / Apps` tab bar):

```xml
<svg xmlns="http://www.w3.org/2000/svg" width="390" height="780" viewBox="0 0 390 780" font-family="Inter, Helvetica, Arial, sans-serif">
  <rect width="390" height="780" rx="36" fill="#0b0b0d"/>
  <!-- status bar -->
  <text x="28" y="36" fill="#f2f2f7" font-size="15" font-weight="600">9:41</text>
  <text x="362" y="36" fill="#f2f2f7" font-size="13" font-weight="600" text-anchor="end">5G  82%</text>
  <!-- toolbar icons (connection + more) -->
  <circle cx="316" cy="70" r="5" fill="#30d158"/>
  <circle cx="352" cy="70" r="11" fill="none" stroke="#0a84ff" stroke-width="1.8"/>
  <circle cx="347" cy="70" r="1.4" fill="#0a84ff"/><circle cx="352" cy="70" r="1.4" fill="#0a84ff"/><circle cx="357" cy="70" r="1.4" fill="#0a84ff"/>
  <!-- segmented control -->
  <rect x="16" y="94" width="358" height="32" rx="9" fill="#1c1c1f"/>
  <rect x="19" y="97" width="117" height="26" rx="7" fill="#3a3a3f"/>
  <text x="77" y="114" fill="#f2f2f7" font-size="13" font-weight="600" text-anchor="middle">Inbox</text>
  <text x="195" y="114" fill="#8e8e93" font-size="13" text-anchor="middle">Queued</text>
  <text x="313" y="114" fill="#8e8e93" font-size="13" text-anchor="middle">Completed</text>
  <line x1="0" y1="136" x2="390" y2="136" stroke="#2c2c30"/>

  <!-- Needs review (red) -->
  <rect x="16" y="152" width="14" height="14" rx="4" fill="#ff453a"/>
  <text x="40" y="165" fill="#f2f2f7" font-size="17" font-weight="700">Needs review</text>
  <text x="374" y="165" fill="#8e8e93" font-size="15" text-anchor="end">1</text>
  <rect x="22" y="176" width="2" height="76" fill="#ff453a"/>
  <path d="M41 187l4 4 4-4" fill="none" stroke="#8e8e93" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>
  <text x="58" y="193" fill="#f2f2f7" font-size="15" font-weight="600">pebble-notes</text>
  <text x="374" y="193" fill="#8e8e93" font-size="14" text-anchor="end">1</text>
  <text x="58" y="218" font-size="14"><tspan fill="#8e8e93">Offline sync: </tspan><tspan fill="#f2f2f7" font-weight="600">Fix conflict merge test</tspan></text>
  <rect x="58" y="228" width="66" height="21" rx="5" fill="none" stroke="#48484a"/>
  <text x="91" y="242" fill="#ffb340" font-size="11" text-anchor="middle">⚡ Forced</text>

  <!-- Documents to review (purple) -->
  <rect x="16" y="272" width="14" height="14" rx="4" fill="#bf5af2"/>
  <text x="40" y="285" fill="#f2f2f7" font-size="17" font-weight="700">Documents to review</text>
  <text x="374" y="285" fill="#8e8e93" font-size="15" text-anchor="end">1</text>
  <rect x="22" y="296" width="2" height="76" fill="#bf5af2"/>
  <path d="M41 307l4 4 4-4" fill="none" stroke="#8e8e93" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>
  <text x="58" y="313" fill="#f2f2f7" font-size="15" font-weight="600">lumen-api</text>
  <text x="374" y="313" fill="#8e8e93" font-size="14" text-anchor="end">1</text>
  <text x="58" y="338" fill="#f2f2f7" font-size="14" font-weight="600">Rate limiter design</text>
  <rect x="58" y="348" width="68" height="21" rx="5" fill="none" stroke="#48484a"/>
  <text x="92" y="362" fill="#aeaeb2" font-size="11" text-anchor="middle">Version 2</text>
  <rect x="132" y="348" width="84" height="21" rx="5" fill="none" stroke="#48484a"/>
  <text x="174" y="362" fill="#aeaeb2" font-size="11" text-anchor="middle">3 comments</text>

  <!-- Waiting for your answer (orange) -->
  <rect x="16" y="392" width="14" height="14" rx="4" fill="#ff9f0a"/>
  <text x="40" y="405" fill="#f2f2f7" font-size="17" font-weight="700">Waiting for your answer</text>
  <text x="374" y="405" fill="#8e8e93" font-size="15" text-anchor="end">1</text>
  <rect x="22" y="416" width="2" height="76" fill="#ff9f0a"/>
  <path d="M41 427l4 4 4-4" fill="none" stroke="#8e8e93" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>
  <text x="58" y="433" fill="#f2f2f7" font-size="15" font-weight="600">tidepool</text>
  <text x="374" y="433" fill="#8e8e93" font-size="14" text-anchor="end">1</text>
  <text x="58" y="458" font-size="14"><tspan fill="#8e8e93">Export v2: </tspan><tspan fill="#f2f2f7" font-weight="600">Keep legacy CSV export?</tspan></text>
  <rect x="58" y="468" width="84" height="21" rx="5" fill="none" stroke="#48484a"/>
  <text x="100" y="482" fill="#ffb340" font-size="11" text-anchor="middle">2 questions</text>

  <!-- Running (indigo, closed) -->
  <rect x="16" y="512" width="14" height="14" rx="4" fill="#5e5ce6"/>
  <text x="40" y="525" fill="#f2f2f7" font-size="17" font-weight="700">Running</text>
  <text x="374" y="525" fill="#8e8e93" font-size="15" text-anchor="end">2</text>
  <rect x="22" y="536" width="2" height="26" fill="#5e5ce6"/>
  <path d="M43 544l4 4-4 4" fill="none" stroke="#8e8e93" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>
  <text x="58" y="553" fill="#f2f2f7" font-size="15" font-weight="600">tidepool</text>
  <text x="374" y="553" fill="#8e8e93" font-size="14" text-anchor="end">2</text>

  <!-- Drafts (gray, first app open) -->
  <rect x="16" y="582" width="14" height="14" rx="4" fill="#8e8e93"/>
  <text x="40" y="595" fill="#f2f2f7" font-size="17" font-weight="700">Drafts</text>
  <text x="374" y="595" fill="#8e8e93" font-size="15" text-anchor="end">3</text>
  <rect x="22" y="606" width="2" height="74" fill="#8e8e93"/>
  <path d="M41 617l4 4 4-4" fill="none" stroke="#8e8e93" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>
  <text x="58" y="623" fill="#f2f2f7" font-size="15" font-weight="600">pebble-notes</text>
  <text x="374" y="623" fill="#8e8e93" font-size="14" text-anchor="end">2</text>
  <text x="58" y="648" font-size="14"><tspan fill="#8e8e93">Theme polish: </tspan><tspan fill="#f2f2f7" font-weight="600">Add a month picker</tspan></text>
  <rect x="58" y="658" width="96" height="21" rx="5" fill="none" stroke="#48484a"/>
  <text x="106" y="672" fill="#ffb340" font-size="11" text-anchor="middle">Needs approval</text>

  <!-- tab bar (New Task, Tasks, Apps) -->
  <rect x="0" y="694" width="390" height="86" fill="#151517"/>
  <line x1="0" y1="694" x2="390" y2="694" stroke="#2c2c30"/>
  <g font-size="11" text-anchor="middle">
    <circle cx="65" cy="716" r="10" fill="none" stroke="#8e8e93" stroke-width="2"/>
    <path d="M65 711v10M60 716h10" stroke="#8e8e93" stroke-width="2" stroke-linecap="round"/>
    <text x="65" y="744" fill="#8e8e93">New Task</text>
    <path d="M185 710h20M185 716h20M185 722h20" stroke="#0a84ff" stroke-width="2" stroke-linecap="round"/>
    <circle cx="209" cy="708" r="8" fill="#0a84ff"/>
    <text x="209" y="712" fill="#ffffff" font-size="10" font-weight="700">6</text>
    <text x="195" y="744" fill="#0a84ff">Tasks</text>
    <circle cx="325" cy="709" r="3.5" fill="#8e8e93"/><circle cx="317" cy="723" r="3.5" fill="#8e8e93"/><circle cx="333" cy="723" r="3.5" fill="#8e8e93"/>
    <line x1="325" y1="712" x2="318" y2="720" stroke="#8e8e93" stroke-width="1.5"/>
    <line x1="325" y1="712" x2="332" y2="720" stroke="#8e8e93" stroke-width="1.5"/>
    <text x="325" y="744" fill="#8e8e93">Apps</text>
  </g>
</svg>
```

Render the PNG at the existing `300x600` size:
```bash
rsvg-convert -w 300 -o docs/screenshots/inbox.png docs/screenshots/inbox.svg
file docs/screenshots/inbox.png
```
Expected: `docs/screenshots/inbox.png: PNG image data, 300 x 600, 8-bit/color RGBA, non-interlaced`.

- [ ] **Step 2: Update `README.md`**

1. In `README.md` line 10, update the `alt` attribute of `docs/screenshots/inbox.png`:
```html
  <img src="docs/screenshots/inbox.png" width="220" alt="Inbox outline grouped by status and app">
```

2. In `README.md` lines 78–82, replace the **Inbox** bullet with:
```markdown
- **Inbox**, an outline of what needs you next: status groups (*Needs review*, *Documents to
  review*, *Waiting for your answer*, *Other questions*, *Running*, *Completing*, and *Drafts*)
  each split into collapsible app groups beside a colored status line. Rows show `Project: Title`
  followed by outlined tags (*Needs approval*, *Not placed yet*, *Being placed*, *On hold while
  you edit*, *Forced*, question/comment counts, and revision spinners). Swipe right on a draft
  halfway on iPhone to approve the task or all the way to approve its project (swipe right or
  right-click on the Mac).
```

- [ ] **Step 3: Update the Smoke list in `ios/README.md`**

In `ios/README.md` lines 224–225, replace smoke list item 1 with:
```markdown
1. **Tasks › Inbox:** outline shows status groups (including Running split from Completing) and
   collapsible app groups beside a continuous status line with no trailing arrows; Running starts
   closed, Completing and Drafts start with the first app open, the rest start open; ⌘1 to ⌘4;
   arrow keys skip headings and app rows; collapsing an app group keeps the open item on screen;
   narrowing the list column to 300 pt wraps titles and tags with no clipping or horizontal scroll;
   opening an item from a notification, the menu bar or ⌘K expands its app group and highlights it;
   select a question, answer with option digits and ⌘↩; swipe right on a draft approves it and
   right-click offers Approve and Approve project; right-click Copy Session Name works on Needs
   review, Waiting for your answer, Running and Completing tasks; delete with ⌫.
```

- [ ] **Step 4: Commit**

```bash
git add docs/screenshots/inbox.svg docs/screenshots/inbox.png README.md ios/README.md
git commit -m "docs: update README, Inbox screenshot mockup and Mac smoke list for outline"
```

---

### Task 5: Full Automated Verification & Human Check Handoff

**Files:** none (verification only)

- [ ] **Step 1: Run every automated check on Linux**

Run:
```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```
Expected: PASS with 0 failures.

Run:
```bash
ios/build.sh && scripts/check-macos-build
```
Expected: both exit 0 cleanly.

Run:
```bash
./.claudio/check
```
Expected: exit 0 (dictation check, review UI check, macOS compile check, Go vet & tests, Ruby deploy tests, Swift Core tests all pass).

Run:
```bash
git status --short
```
Expected: empty output.

- [ ] **Step 2: List what is left for a person to check on iPhone and Mac**

Include this checklist in the completion summary for manual verification after `./deploy` (iPhone) and `scripts/install-mac` (Mac):

- **Try early visual risks (both platforms):**
  - Continuous vertical status line runs cleanly from the first app row to the last visible row of each status group with no gaps or seams, and on Mac does not obscure the selection highlight.
  - Item rows on iPhone show no trailing chevron and reclaim the right-edge width; tapping still opens Task Details / Question Details / Review.
- **Draft actions & context menus:**
  - iPhone draft swipe right halfway approves the task and all the way approves its project (unchanged thresholds and haptics), while the vertical status line stays stationary.
  - Mac draft swipe right approves one task; Mac right-click offers *Approve* and *Approve project \<name\>*; a second project approval while one is running is ignored.
  - Long-press (iPhone) / right-click (Mac) shows *Copy Session Name* on tasks in Needs review, Waiting for your answer, Running, and Completing (and no session name is visible on rows).
- **Layout, wrapping, themes & accessibility:**
  - Long titles and tags wrap cleanly (including inside tags wider than the row) in a 300 pt Mac list column and at the largest iOS Dynamic Type sizes; nothing is cut or scrolls sideways.
  - Plain white background (light) / black background (dark) on iPhone; orange and purple tags are comfortably readable in both modes; thin separators appear only between items of the same app, starting under the item text.
  - VoiceOver on iPhone reads status headings as headings, app rows as buttons with name/count/Expanded|Collapsed, task rows with project/title/tags, and offers both draft approvals as actions.
- **Mac navigation & persistence:**
  - Arrow keys skip headings and app rows; collapsing an app group does not close the open detail item; opening a task, question, or document from a notification, menu bar, or ⌘K expands its app group and highlights its row; a selected task moving between groups (e.g. Running → Completing) stays open and opens its new group (and stays closed if you then close it).
- **Regression check:**
  - Queued and Completed look and behave identically to before; empty Inbox shows *"Nothing next"*; Tasks tab badge and Mac sidebar count are unchanged.
