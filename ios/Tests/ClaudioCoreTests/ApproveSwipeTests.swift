import Testing
@testable import ClaudioCore

@Test(arguments: [
    (-50.0, ApproveSwipeAction.none), (0, .none), (29.9, .none),
    (30, .task), (50, .task), (69.9, .task),
    (70, .project), (100, .project), (140, .project),
])
func approveSwipeWithProject(distance: Double, expected: ApproveSwipeAction) {
    #expect(ApproveSwipe.action(distance: distance, width: 100, hasProject: true) == expected)
}

@Test(arguments: [
    (29.9, ApproveSwipeAction.none), (30, .task), (69.9, .task), (70, .task), (100, .task), (140, .task),
])
func approveSwipeWithoutProjectNeverReachesProject(distance: Double, expected: ApproveSwipeAction) {
    #expect(ApproveSwipe.action(distance: distance, width: 100, hasProject: false) == expected)
}

@Test func approveSwipeScalesWithTheRowWidth() {
    #expect(ApproveSwipe.action(distance: 100, width: 350, hasProject: true) == .none)
    #expect(ApproveSwipe.action(distance: 175, width: 350, hasProject: true) == .task)
    #expect(ApproveSwipe.action(distance: 300, width: 350, hasProject: true) == .project)
}

@Test func approveSwipeDoesNothingBeforeTheRowIsMeasured() {
    #expect(ApproveSwipe.action(distance: 200, width: 0, hasProject: true) == .none)
}

@Test func approveSwipeClaimsOnlyClearlyRightwardDrags() {
    #expect(ApproveSwipe.claims(dx: 10, dy: 0))
    #expect(ApproveSwipe.claims(dx: 15, dy: 10))
    #expect(ApproveSwipe.claims(dx: 15, dy: -10))
    #expect(!ApproveSwipe.claims(dx: 14, dy: 10))
    #expect(!ApproveSwipe.claims(dx: 1, dy: -40))
    #expect(!ApproveSwipe.claims(dx: -30, dy: 0))
    #expect(!ApproveSwipe.claims(dx: 0, dy: 0))
}
