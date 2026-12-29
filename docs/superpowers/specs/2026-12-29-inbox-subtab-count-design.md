# Inbox Subtab Count (iOS)

**This is what I think you mean:** add a Unicode subscript count to the **Inbox** segment in the iOS Tasks picker (like `Inbox₆`, matching `Completed₃`), showing the same number as the blue badge on the **Tasks** icon in the bottom bar.

![Before and after mockup of the iOS Tasks tab showing the new Inbox₆ subscript matching the 6 badge on the Tasks tab icon](images/2026-12-29-inbox-subtab-count-design/before-after.png)

*Mockup based on the current iOS Inbox layout (`docs/screenshots/inbox.svg`), since this machine cannot run the iOS simulator.*

## How the number behaves

- **Same count as the Tasks tab badge (`attentionCount`):** counts every task that needs review, every task with open questions (counted once even with multiple questions), every taskless open question, every open document review, every draft you can approve, and every failed new-task send. Running and completing tasks, revising reviews, and drafts waiting on the orchestrator or on hold are listed in the Inbox but not counted.
- **Hidden at 0:** when nothing needs attention, the segment shows plain `Inbox`.
- **Capped at 99+:** counts above 99 render as `Inbox₉₉₊` (via `InboxTabBadge.subscriptText(count:)`).
- **Accessibility label:** VoiceOver reads `Inbox, 6 needing attention` (or `Inbox, 99+ needing attention` above 99, and plain `Inbox` at 0). Comment if you prefer `Inbox, 6 new` or `Inbox, 6`.
- **Updates live:** driven by `store.attentionCount`, so it stays in lockstep with the bottom bar badge as items arrive or are handled.
- **Other segments unchanged:** `Completed₃` keeps its unseen-completed count and `Queued` stays plain.
- **iOS only:** the Mac sidebar (`MacSidebar.swift`) already badges its Inbox row with `attentionCount`, so macOS needs no change.

## Confirm what you want

```radio
Does this match what you had in mind?
- **A. Add `Inbox₆` and keep the bottom bar badge** (recommended)
  Mirrors the Tasks tab badge as a subscript on the Inbox segment, just like `Completed₃`.
  ![Mockup of Option A: Inbox₆ subscript with the blue 6 badge kept on Tasks](images/2026-12-29-inbox-subtab-count-design/option-a-mirror.png)
- **B. Add `Inbox₆` and remove the bottom bar badge**
  Moves the count into the Inbox segment and clears the blue badge from the Tasks tab icon.
  ![Mockup of Option B: Inbox₆ subscript with the blue badge removed from Tasks](images/2026-12-29-inbox-subtab-count-design/option-b-move.png)
```

## Implementation notes

- **`ios/Sources/ClaudioCore/InboxGrouping.swift`:** extend `TasksSubtab.segmentTitle(...)` and `TasksSubtab.segmentAccessibilityLabel(...)` to accept `inboxAttention: Int` alongside `unseenCompleted: Int`. For `.inbox`, format with `InboxTabBadge.subscriptText(count:)` and `InboxTabBadge.text(count:)`.
- **`ios/Sources/Claudio/InboxView.swift`:** in `TasksRootView`, pass `store.attentionCount` alongside `store.unseenCompletedCount` into the segmented `Picker`.
- **`ios/Tests/ClaudioCoreTests/InboxTabBadgeTests.swift`:** update the `TasksSubtab` segment title and accessibility label tests to cover `.inbox` at 0, negative, positive, 99, and 100+, while verifying `.queued` ignores both counts and `.completed` still uses `unseenCompleted`.
