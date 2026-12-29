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

@Test func tasksSubtabSegmentTitleAddsSubscriptOnlyToCompleted() {
    #expect(TasksSubtab.completed.segmentTitle(unseenCompleted: 0) == "Completed")
    #expect(TasksSubtab.completed.segmentTitle(unseenCompleted: -1) == "Completed")
    #expect(TasksSubtab.completed.segmentTitle(unseenCompleted: 3) == "Completed₃")
    #expect(TasksSubtab.completed.segmentTitle(unseenCompleted: 99) == "Completed₉₉")
    #expect(TasksSubtab.completed.segmentTitle(unseenCompleted: 100) == "Completed₉₉₊")

    #expect(TasksSubtab.inbox.segmentTitle(unseenCompleted: 5) == "Inbox")
    #expect(TasksSubtab.queued.segmentTitle(unseenCompleted: 5) == "Queued")
}

@Test func tasksSubtabSegmentAccessibilityLabelIsReadable() {
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(unseenCompleted: 0) == "Completed")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(unseenCompleted: -2) == "Completed")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(unseenCompleted: 1) == "Completed, 1 new")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(unseenCompleted: 3) == "Completed, 3 new")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(unseenCompleted: 99) == "Completed, 99 new")
    #expect(TasksSubtab.completed.segmentAccessibilityLabel(unseenCompleted: 100) == "Completed, 99+ new")

    #expect(TasksSubtab.inbox.segmentAccessibilityLabel(unseenCompleted: 3) == "Inbox")
    #expect(TasksSubtab.queued.segmentAccessibilityLabel(unseenCompleted: 3) == "Queued")
}
