import Testing
import ClaudioCore

@Test func inboxTabBadgeIsHiddenAtZeroOrBelow() {
    #expect(InboxTabBadge.text(count: 0) == nil)
    #expect(InboxTabBadge.text(count: -3) == nil)
}

@Test func inboxTabBadgeShowsTheCount() {
    #expect(InboxTabBadge.text(count: 1) == "1")
    #expect(InboxTabBadge.text(count: 42) == "42")
    #expect(InboxTabBadge.text(count: 99) == "99")
}

@Test func inboxTabBadgeCapsAt99Plus() {
    #expect(InboxTabBadge.text(count: 100) == "99+")
    #expect(InboxTabBadge.text(count: 1234) == "99+")
}

@Test func subscriptTextIsHiddenAtZeroOrBelow() {
    #expect(InboxTabBadge.subscriptText(count: 0) == nil)
    #expect(InboxTabBadge.subscriptText(count: -5) == nil)
}

@Test func subscriptTextFormatsDigitsAndCapsAt99Plus() {
    #expect(InboxTabBadge.subscriptText(count: 1) == "₁")
    #expect(InboxTabBadge.subscriptText(count: 3) == "₃")
    #expect(InboxTabBadge.subscriptText(count: 10) == "₁₀")
    #expect(InboxTabBadge.subscriptText(count: 42) == "₄₂")
    #expect(InboxTabBadge.subscriptText(count: 56) == "₅₆")
    #expect(InboxTabBadge.subscriptText(count: 78) == "₇₈")
    #expect(InboxTabBadge.subscriptText(count: 99) == "₉₉")
    #expect(InboxTabBadge.subscriptText(count: 100) == "₉₉₊")
    #expect(InboxTabBadge.subscriptText(count: 1234) == "₉₉₊")
}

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
