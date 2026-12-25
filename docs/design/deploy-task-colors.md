# Deploy Task Colors in the Completed List

Deploy tasks (`kind == .deploy`, titled `Deploy: <project>`) currently use the exact same visual styling as ordinary tasks in `CompletedTaskRow` (`ios/Sources/Claudio/InboxView.swift`). Because every project ends with a deploy task, adding a subtle visual accent makes shipped milestones stand out at a glance—both in the default project-grouped list (`CompletedGrouping`) and in the flat/search list, on iOS and macOS.

## Interactive Mockup

Open the self-contained mockup to compare all three options side by side in **Light** and **Dark** mode, with invented projects mixing deploy and ordinary rows across **unseen** (blue dot), **unopened**, and **opened** (65% muted) states:

- [Open interactive HTML mockup](https://files.chiq.me/files/deploy-task-colors-mockup.html)

---

## Option 1: Tinted Icon & `Deploy` Pill (Recommended)

Keep the row background and leading margin untouched. On deploy rows, place a small teal `shippingbox.fill` icon right before the `Deploy: <project>` title, and render a tinted **`Deploy`** capsule pill (with `shippingbox`) in the metadata row—replacing the generic gray `Task` tag in the `All` filter and still appearing in the `Tasks` filter.

- **Light mode colors:** Foreground `#0E7490` (deep teal) for the title icon and pill text/icon; pill background `rgba(14, 116, 144, 0.12)`.
- **Dark mode colors:** Foreground `#4CC9D8` (bright teal) for the title icon and pill text/icon; pill background `rgba(76, 201, 216, 0.18)`.
- **Contrast & non-color cues:** `#0E7490` on `#FFFFFF` is **5.4:1** (passes WCAG AA for text and icons); `#4CC9D8` on `#1C1C1E` is **9.2:1**. Does not rely on color alone: pairs the `shippingbox` silhouette (already used in `GraphNodeViews.swift`'s `TaskKindBadge`) with the explicit `Deploy` pill text and `Deploy:` title prefix.
- **Row states (`CompletedRowState`):** Zero conflict with the `.tint` blue unseen dot at `offset(x: -14, y: 8)`. When `opened`, `.opacity(0.65)` dims the icon and pill smoothly with the rest of the row.
- **Pros:**
  - Native iOS/macOS feel; zero interference with macOS `SelectableList(selection:)` highlight backgrounds.
  - Works identically in grouped-by-project, flat, `All`, and `Tasks` views without shifting text alignment.
  - Cleanest separation from the blue unseen dot and existing status colors (`green` done, `orange` waiting, `red` error).
- **Cons:**
  - More restrained than a full-row fill; you scan the title icon and metadata pill rather than the whole cell surface.
- **SwiftUI note:** In `CompletedTaskRow`, wrap the title in an `HStack(spacing: 5)` when `task.taskKind == .deploy` to prepend `Image(systemName: "shippingbox.fill")`, and extend `CompletedKindTag` (or add a small `DeployKindTag`) so deploy rows show the teal `Deploy` capsule whether `kindTag` is `.tasks` or `nil`. Define the light/dark teal via an adaptive `Color` helper (`UIColor`/`NSColor` dynamic provider or asset catalog).

---

## Option 2: Soft Tinted Row Wash

Apply a faint mint-green background wash across the entire deploy row, paired with a small green `shippingbox.fill` icon beside the title. In grouped-by-project mode, each deploy row reads as a softly tinted cap at the top of its project section.

- **Light mode colors:** Row wash `#EDF7F2` (~8% green tint over `#FFFFFF`), softening to `#F5FBF8` (~4%) when `opened`; `shippingbox.fill` icon `#1E7E45`.
- **Dark mode colors:** Row wash `#15251D` (~12% green tint over `#1C1C1E`), softening to `#18211D` (~6%) when `opened`; `shippingbox.fill` icon `#4ADE80`.
- **Contrast & non-color cues:** Primary title text retains **> 14:1** contrast on both washes; the icon achieves **5.0:1** (light) and **10.1:1** (dark). Non-color cues: `shippingbox.fill` icon plus `Deploy:` title prefix.
- **Row states (`CompletedRowState`):** Unseen blue dot sits cleanly inside the tinted cell. Opened rows must explicitly dim the row wash alongside the `.opacity(0.65)` content modifier so opened deploys don't stay as bright as unseen ones.
- **Pros:**
  - Fastest peripheral recognition while scrolling quickly through a long Completed history.
  - Visually caps each project section in the grouped list.
- **Cons:**
  - `.listRowBackground(...)` overrides SwiftUI's default selection fill on macOS `List(selection:)`, requiring custom selection-state handling so selected rows still highlight properly.
  - Can feel slightly busy when several projects finish back-to-back.
- **SwiftUI note:** Apply `.listRowBackground(deployBackground)` on the `NavigationLink` in `CompletedTasksView.itemRow` (not inside `CompletedTaskRow`, which sits inside the cell insets). Pass selection state on macOS so `.listRowBackground` yields to the system selection highlight when selected.

---

## Option 3: Leading Accent Bar

Place a slim `3pt` rounded vertical indigo-purple accent bar inside the leading edge of deploy rows, paired with a matching `shippingbox.fill` icon beside the title, leaving the row background neutral.

- **Light mode colors:** Bar and `shippingbox.fill` icon `#7C3AED` (indigo-purple, echoing the purple `TaskKindBadge` family in `GraphNodeViews.swift`).
- **Dark mode colors:** Bar and `shippingbox.fill` icon `#A78BFA` (soft lavender-purple).
- **Contrast & non-color cues:** `#7C3AED` on `#FFFFFF` is **5.7:1**; `#A78BFA` on `#1C1C1E` is **7.6:1** (both exceed WCAG AA 3:1 for graphical objects and 4.5:1 for small icons). Non-color cues: vertical bar geometry + `shippingbox.fill` icon + `Deploy:` title prefix.
- **Row states (`CompletedRowState`):** Placing the bar inside the row's `HStack` (`8–9pt` before the text stack) keeps the unseen blue dot clearly separated in the outer leading margin (`offset(x: -14, y: 8)`). When `opened`, `.opacity(0.65)` dims the bar naturally with the row.
- **Pros:**
  - Crisp, editorial left-rail scan without tinting the cell surface.
  - Does not interfere with macOS `List(selection:)` row highlight backgrounds.
- **Cons:**
  - Slightly indents deploy row titles (~11pt) relative to sibling ordinary tasks in the same project section (making a flush edge bar without indenting would crowd the unseen blue dot and require fragile `listRowInsets` differences between iOS and macOS).
- **SwiftUI note:** Inside `CompletedTaskRow`, wrap the main `VStack` in an `HStack(alignment: .center, spacing: 9)` and prepend `RoundedRectangle(cornerRadius: 2).fill(deployAccent).frame(width: 3)` stretched to the text stack height (`fixedSize(horizontal: false, vertical: false)` inside an `.overlay` or `HStack` with `alignment: .top` + `frame(maxHeight: .infinity)`).

---

## Recommendation

**Option 1 (Tinted Icon & `Deploy` Pill)** is the best fit for Claudio. It makes deploy rows immediately recognizable in both Light and Dark mode, avoids colliding with the unseen blue dot or macOS selection highlights, degrades gracefully at 65% opacity when opened, and reuses the `shippingbox` vocabulary already established in `GraphNodeViews.swift`.

---

## Choose an Option

```radio
Which visual treatment should we build for deploy tasks in the Completed list?
- Option 1: Tinted Icon & Deploy Pill (recommended)
  Teal shippingbox icon beside the title plus a tinted Deploy pill; neutral row background.
- Option 2: Soft Tinted Row Wash
  Faint mint-green full-row background tint plus green shippingbox icon; softened when opened.
- Option 3: Leading Accent Bar
  Slim 3pt indigo-purple vertical bar inside the leading edge plus matching shippingbox icon.
```

## How to Submit Your Choice

- **To pick an option and have it built:** tap one option above, then tap **Decide → Approve** (or **Decide → Approve with note** if you want to add guidance such as a different hue). Either sends your radio selection to the orchestrator so it queues the implementation.
- **To revise these options first:** add a comment or note and tap **Decide → Send feedback**—that queues a revision of this document rather than starting implementation.
