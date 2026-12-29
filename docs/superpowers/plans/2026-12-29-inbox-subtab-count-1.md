# Inbox Subtab Count (iOS) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Show the Tasks tab's attention count as a subscript on the iOS picker's Inbox segment (`Inbox₆`), and keep the blue badge on the Tasks tab icon.

**Architecture:** `TasksSubtab.segmentTitle` and `TasksSubtab.segmentAccessibilityLabel` in `ClaudioCore` take a second count, `inboxAttention`, and each subtab picks the count it shows. `TasksRootView` passes `store.attentionCount`, the same value the tab bar badge reads, so the two numbers always match. `InboxTabBadge` already does the hiding at 0, the `99+` cap and the subscript digits.

**Tech Stack:** Swift 6, Swift Testing (`ClaudioCore`), SwiftUI (`Claudio`), `xtool` for the iOS build on Linux.

**Spec:** `docs/superpowers/specs/2026-12-29-inbox-subtab-count-design.md`, approved as **Option A** (add the subscript, keep the tab badge).

---

## Facts checked in the code

- `segmentTitle` and `segmentAccessibilityLabel` have one caller outside the tests: the segmented `Picker` in `TasksRootView` (`ios/Sources/Claudio/InboxView.swift:401-404`). Nothing under `ios/Sources/Claudio/Mac/` calls them.
- `MacSidebar.badgeText(for:)` already badges the Mac's Inbox row with `store.attentionCount`. Leave it alone.
- The Tasks tab badge is `.badge(InboxTabBadge.text(count: store.attentionCount)...)` at `InboxView.swift:72`, tinted by `TabBarBadgeTint` at line 85. Leave both alone.
- What `attentionCount` counts is already covered by `ios/Tests/ClaudioCoreTests/AttentionCountTests.swift`. This plan does not change it.
- `CLAUDIO_CORE_ONLY=1 swift test` does not compile `InboxView.swift`. `ios/build.sh` (iOS) and `scripts/check-macos-build` (macOS) do.
- On the PC, `swift` is on the `PATH` only after `source ~/.local/share/swiftly/env.sh`.

## Files

| File | Change |
| --- | --- |
| `ios/Sources/ClaudioCore/InboxGrouping.swift` | Both functions take `inboxAttention` and format the Inbox |
| `ios/Sources/Claudio/InboxView.swift` | The picker passes `store.attentionCount` |
| `ios/Sources/Claudio/InboxStore.swift` | Doc comment of `attentionCount` names the new place it shows |
| `ios/Tests/ClaudioCoreTests/InboxTabBadgeTests.swift` | Tests for the new signatures |
| `README.md` | The Inbox feature bullet mentions the count |

The signature change and its caller go in one commit, so every commit builds. The new parameter has no default value: a caller that forgets it must not compile.

---

### Task 1: Attention count on the Inbox segment

**Files:**
- Modify: `ios/Sources/ClaudioCore/InboxGrouping.swift:339-355`
- Modify: `ios/Sources/Claudio/InboxView.swift:400-407`
- Modify: `ios/Sources/Claudio/InboxStore.swift:421`
- Modify: `README.md` (the **Inbox** bullet under "iOS app")
- Test: `ios/Tests/ClaudioCoreTests/InboxTabBadgeTests.swift:37-58`

- [ ] **Step 1: Write the failing tests**

In `ios/Tests/ClaudioCoreTests/InboxTabBadgeTests.swift`, replace the last two tests (`tasksSubtabSegmentTitleAddsSubscriptOnlyToCompleted` and `tasksSubtabSegmentAccessibilityLabelIsReadable`) with the six below. The other count is always a different non-zero number, so a test fails if a segment reads the wrong one.

```swift
@Test func inboxSegmentTitleShowsTheAttentionCount() {
    #expect(TasksSubtab.inbox.segmentTitle(inboxAttention: 0, unseenCompleted: 5) == "Inbox")
    #expect(TasksSubtab.inbox.segmentTitle(inboxAttention: -1, unseenCompleted: 5) == "Inbox")
    #expect(TasksSubtab.inbox.segmentTitle(inboxAttention: 6, unseenCompleted: 5) == "Inbox₆")
    #expect(TasksSubtab.inbox.segmentTitle(inboxAttention: 99, unseenCompleted: 5) == "Inbox₉₉")
    #expect(TasksSubtab.inbox.segmentTitle(inboxAttention: 100, unseenCompleted: 5) == "Inbox₉₉₊")
}

@Test func completedSegmentTitleShowsTheUnseenCount() {
    #expect(TasksSubtab.completed.segmentTitle(inboxAttention: 6, unseenCompleted: 0) == "Completed")
    #expect(TasksSubtab.completed.segmentTitle(inboxAttention: 6, unseenCompleted: -1) == "Completed")
    #expect(TasksSubtab.completed.segmentTitle(inboxAttention: 6, unseenCompleted: 3) == "Completed₃")
    #expect(TasksSubtab.completed.segmentTitle(inboxAttention: 6, unseenCompleted: 99) == "Completed₉₉")
    #expect(TasksSubtab.completed.segmentTitle(inboxAttention: 6, unseenCompleted: 100) == "Completed₉₉₊")
}

@Test func queuedSegmentTitleIgnoresBothCounts() {
    #expect(TasksSubtab.queued.segmentTitle(inboxAttention: 6, unseenCompleted: 5) == "Queued")
}

@Test func inboxSegmentAccessibilityLabelSaysWhatNeedsAttention() {
    #expect(TasksSubtab.inbox.segmentAccessibilityLabel(inboxAttention: 0, unseenCompleted: 5) == "Inbox")
    #expect(TasksSubtab.inbox.segmentAccessibilityLabel(inboxAttention: -2, unseenCompleted: 5) == "Inbox")
    #expect(TasksSubtab.inbox.segmentAccessibilityLabel(inboxAttention: 1, unseenCompleted: 5) == "Inbox, 1 needing attention")
    #expect(TasksSubtab.inbox.segmentAccessibilityLabel(inboxAttention: 6, unseenCompleted: 5) == "Inbox, 6 needing attention")
    #expect(TasksSubtab.inbox.segmentAccessibilityLabel(inboxAttention: 99, unseenCompleted: 5) == "Inbox, 99 needing attention")
    #expect(TasksSubtab.inbox.segmentAccessibilityLabel(inboxAttention: 100, unseenCompleted: 5) == "Inbox, 99+ needing attention")
}

@Test func completedSegmentAccessibilityLabelSaysWhatIsNew() {
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(inboxAttention: 6, unseenCompleted: 0) == "Completed")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(inboxAttention: 6, unseenCompleted: -2) == "Completed")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(inboxAttention: 6, unseenCompleted: 1) == "Completed, 1 new")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(inboxAttention: 6, unseenCompleted: 3) == "Completed, 3 new")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(inboxAttention: 6, unseenCompleted: 99) == "Completed, 99 new")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(inboxAttention: 6, unseenCompleted: 100) == "Completed, 99+ new")
}

@Test func queuedSegmentAccessibilityLabelIgnoresBothCounts() {
    #expect(TasksSubtab.queued.segmentAccessibilityLabel(inboxAttention: 6, unseenCompleted: 5) == "Queued")
}
```

- [ ] **Step 2: Run the tests to verify they fail**

From the repo root:

```bash
(source ~/.local/share/swiftly/env.sh && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter Segment)
```

Expected: the test target does not compile, with `extra argument 'inboxAttention' in call`.

- [ ] **Step 3: Implement both functions**

In `ios/Sources/ClaudioCore/InboxGrouping.swift`, replace `segmentTitle(unseenCompleted:)` and `segmentAccessibilityLabel(unseenCompleted:)`, with their doc comments, by:

```swift
    /// The label shown in the iOS segmented picker, with a Unicode subscript count: on Inbox what
    /// needs attention (the Tasks tab badge's number, for example "Inbox₆"), on Completed the
    /// unseen done tasks ("Completed₃"). No count at 0, "₉₉₊" above 99; Queued never has one.
    public func segmentTitle(inboxAttention: Int, unseenCompleted: Int) -> String {
        let count = switch self {
        case .inbox: inboxAttention
        case .queued: 0
        case .completed: unseenCompleted
        }
        return title + (InboxTabBadge.subscriptText(count: count) ?? "")
    }

    /// The readable accessibility label for the iOS segmented picker (for example
    /// "Inbox, 6 needing attention" or "Completed, 99+ new").
    public func segmentAccessibilityLabel(inboxAttention: Int, unseenCompleted: Int) -> String {
        switch self {
        case .inbox:
            InboxTabBadge.text(count: inboxAttention).map { "\(title), \($0) needing attention" } ?? title
        case .queued:
            title
        case .completed:
            InboxTabBadge.text(count: unseenCompleted).map { "\(title), \($0) new" } ?? title
        }
    }
```

- [ ] **Step 4: Run the core tests to verify they pass**

```bash
(source ~/.local/share/swiftly/env.sh && cd ios && CLAUDIO_CORE_ONLY=1 swift test)
```

Expected: PASS, 0 failures.

- [ ] **Step 5: Pass the count from the picker**

In `ios/Sources/Claudio/InboxView.swift`, in `TasksRootView.body`, replace the `ForEach` inside `Picker("Tasks", selection: $subtab)` by:

```swift
                    ForEach(TasksSubtab.allCases) { item in
                        Text(item.segmentTitle(
                            inboxAttention: store.attentionCount,
                            unseenCompleted: store.unseenCompletedCount
                        ))
                        .accessibilityLabel(item.segmentAccessibilityLabel(
                            inboxAttention: store.attentionCount,
                            unseenCompleted: store.unseenCompletedCount
                        ))
                        .tag(item)
                    }
```

`store` is the observed `InboxStore`, so the segment updates in the same pass as the tab badge. Do not touch `.badge(...)` or `TabBarBadgeTint` in `InboxView`.

- [ ] **Step 6: Update the doc comment and the README**

In `ios/Sources/Claudio/InboxStore.swift`, replace the doc comment above `var attentionCount: Int` by:

```swift
    /// What needs the user's attention: the number on the Tasks tab, the subindex on the iOS
    /// Inbox subtab and the badge on the Mac sidebar's Inbox.
```

In `README.md`, replace the first line of the Inbox bullet:

```markdown
- **Inbox**, an outline of what needs you next: status groups (*Needs review*, *Documents to
```

by:

```markdown
- **Inbox** with a count of what needs your attention (subscript on iOS, sidebar badge on macOS),
  an outline of what needs you next: status groups (*Needs review*, *Documents to
```

- [ ] **Step 7: Build the app for iOS and type-check it for macOS**

```bash
ios/build.sh && scripts/check-macos-build
```

Expected: both exit 0. `check-macos-build` printing "skipped" means this machine lacks the toolchain, so the SwiftUI change is still unchecked: run it on the PC.

- [ ] **Step 8: Check that no old call is left**

```bash
grep -rnE "segment(Title|AccessibilityLabel)\(unseenCompleted" ios/Sources ios/Tests
```

Expected: no output (exit 1).

- [ ] **Step 9: Commit**

```bash
git add README.md ios/Sources/ClaudioCore/InboxGrouping.swift ios/Sources/Claudio/InboxView.swift \
  ios/Sources/Claudio/InboxStore.swift ios/Tests/ClaudioCoreTests/InboxTabBadgeTests.swift
git commit -m "feat(ios): show the attention count on the Inbox subtab"
git status --short
```

Expected: `git status --short` prints nothing. End the commit message with your session's attribution line, if it has one.

---

## Check on the phone

This needs an installed build, so it happens after the feature is deployed. Report it as not done if you only ran the steps above.

- With items waiting, the Inbox segment and the blue Tasks badge show the same number.
- Answering a question or approving a draft lowers both together; at 0 the segment reads `Inbox` and the badge is gone.
- `Completed₃` and `Queued` look as before, and no segment is truncated.
- VoiceOver reads the segment as "Inbox, 6 needing attention".
