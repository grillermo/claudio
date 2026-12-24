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
