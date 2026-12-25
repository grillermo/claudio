# Deploy Row Tint in the Completed List

> **Approval reading:** Review #23 (`docs/design/deploy-task-colors.md`) was approved with no radio selection and the note *"I want the option too, but without the shipping box"*, read here as **Option 2 (Soft Tinted Row Wash)** with no `shippingbox` icon—if you meant another option, reply in this review to correct it.

## Goal

Give completed deploy tasks (`task.taskKind == .deploy`) a soft mint-green full-row background wash in Claudio's Completed list on iOS and macOS, so shipped project milestones stand out at a glance without adding icons, pills, or layout shifts.

## Scope

- **Applies to:** Deploy task rows (`task.taskKind == .deploy`) in `CompletedTasksView` (`ios/Sources/Claudio/InboxView.swift`).
- **Unchanged:**
  - Row content and layout inside `CompletedTaskRow`: no `shippingbox` icon, no `Deploy` pill, and `CompletedKindTag` stays the standard `Task` tag in the `All` filter.
  - Non-deploy tasks, answered questions, and reviewed documents keep the default system row background.
  - Inbox (`OpenInboxList`), app graph (`GraphNodeViews`), and task details (`TaskDetailsView`) are untouched.

## Visual Treatment & Colors

Apply an adaptive mint-green background wash across the full cell of each deploy task row, paired with `CompletedRowState` (`ios/Sources/ClaudioCore/CompletedRowState.swift`):

| Row state (`CompletedRowState`) | Light mode | Dark mode | Row content opacity |
| --- | --- | --- | --- |
| `.unseen`, `.unopened` | `#EDF7F2` (~8% green over `#FFFFFF`) | `#15251D` (~12% green over `#1C1C1E`) | `1.0` |
| `.opened` | `#F5FBF8` (~4% green over `#FFFFFF`) | `#18211D` (~6% green over `#1C1C1E`) | `0.65` (existing) |

- **Adaptive color resolution:** Provide the light/dark colors via an adaptive `Color` helper (dynamic `UIColor`/`NSColor` provider or asset catalog) keyed by row state (`opened` vs. not opened) so it responds immediately to Light/Dark appearance changes on both iOS and macOS.
- **Softer wash when opened:** `CompletedTaskRow` already applies `.opacity(state.opacity)` (`0.65` for `.opened`) to its foreground content. Because `.listRowBackground` sits outside `CompletedTaskRow`, the background wash must explicitly switch to the softer opened color (`#F5FBF8` / `#18211D`) when `state == .opened` so opened deploy rows do not remain as bright as unseen or unopened ones.
- **Unseen dot:** `CompletedTaskRow` draws the leading `.tint` blue dot via `.overlay(alignment: .topLeading)` at `offset(x: -14, y: 8)`. With the wash applied at the list row level, the blue dot sits cleanly inside the tinted cell without crowding or shifting text, and fades out normally after `ViewedTasks.dwell` + `ViewedTasks.dotHold`.

## List Modes & macOS Selection

- **Grouped, flat, and search lists:** `CompletedTasksView` renders all three modes through `itemRow(_:searching:lastTaskRow:)`:
  - **Grouped by project (`CompletedGrouping`, default):** Each deploy row reads as a softly tinted cap at the top of its project section.
  - **Flat list** (`Group by project` off, in `All` or `Tasks` filters): Deploy rows stand out while scanning chronological history.
  - **Search results** (`store.completedSearch.isActive`, always flat): Deploy rows receive the same tint.
- **Placement:** Apply `.listRowBackground(...)` to the task `NavigationLink` inside `CompletedTasksView.itemRow`—not inside `CompletedTaskRow`—so the wash fills the entire list cell past the row insets.
- **Preserving macOS selection highlight:** On macOS, `MacRootView` passes `selection: $window.state.completedSelection` into `CompletedTasksView`, which backs `SelectableList` with `List(selection:)`. Because `.listRowBackground` overrides SwiftUI's default macOS selection fill, the row background must yield when selected: when `selection?.wrappedValue == .taskDetail(task.id)`, pass `nil` to `.listRowBackground(...)` so macOS draws the standard system selection highlight. On iOS (`selection == nil`), deploy rows always show the wash.

## Accessibility

- **Contrast:** Primary title text keeps **> 14:1** contrast against both the full and opened washes in Light and Dark mode.
- **Non-color cue:** With the `shippingbox` icon omitted, the only non-color cue distinguishing deploy rows in the Completed list is the `Deploy:` title prefix produced by `TaskDisplay.title(for:projectTitle:)` (when the task has a project title or standard deploy prompt). VoiceOver continues to announce the title and `CompletedRowState.accessibilityValue` (`"New"` / `"Opened"`) unchanged.
