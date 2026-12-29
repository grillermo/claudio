import Testing
import ClaudioCore

@Test(arguments: [
    (TasksSubtab.inbox, TasksSubtabSwipe.Edge.left, TasksSubtab.completed),
    (.inbox, .right, .queued),
    (.queued, .left, .inbox),
    (.queued, .right, .completed),
    (.completed, .left, .queued),
    (.completed, .right, .inbox),
])
func targetWrapsAroundTasksSubtabOrder(
    current: TasksSubtab, edge: TasksSubtabSwipe.Edge, expected: TasksSubtab
) {
    #expect(TasksSubtabSwipe.target(from: current, edge: edge) == expected)
}

@Test func claimsOnlyInwardHorizontalDragsFromLeftEdge() {
    #expect(TasksSubtabSwipe.claims(edge: .left, dx: 20, dy: 0))
    #expect(TasksSubtabSwipe.claims(edge: .left, dx: 25, dy: 20))
    #expect(TasksSubtabSwipe.claims(edge: .left, dx: 25, dy: -20))
    #expect(!TasksSubtabSwipe.claims(edge: .left, dx: 24, dy: 20))
    #expect(!TasksSubtabSwipe.claims(edge: .left, dx: 5, dy: 40))
    #expect(!TasksSubtabSwipe.claims(edge: .left, dx: -30, dy: 0))
    #expect(!TasksSubtabSwipe.claims(edge: .left, dx: 0, dy: 0))
}

@Test func claimsOnlyInwardHorizontalDragsFromRightEdge() {
    #expect(TasksSubtabSwipe.claims(edge: .right, dx: -20, dy: 0))
    #expect(TasksSubtabSwipe.claims(edge: .right, dx: -25, dy: 20))
    #expect(TasksSubtabSwipe.claims(edge: .right, dx: -25, dy: -20))
    #expect(!TasksSubtabSwipe.claims(edge: .right, dx: -24, dy: 20))
    #expect(!TasksSubtabSwipe.claims(edge: .right, dx: -5, dy: -40))
    #expect(!TasksSubtabSwipe.claims(edge: .right, dx: 30, dy: 0))
    #expect(!TasksSubtabSwipe.claims(edge: .right, dx: 0, dy: 0))
}

@Test(arguments: [
    // Right edge (Inbox -> Queued): negative translation and velocity are inward.
    (TasksSubtab.inbox, TasksSubtabSwipe.Edge.right, -60.0, 0.0, TasksSubtab.queued as TasksSubtab?),
    (.inbox, .right, -59.9, 0.0, nil),
    (.inbox, .right, -16.0, -350.0, .queued),
    (.inbox, .right, -15.9, -500.0, nil),
    (.inbox, .right, -30.0, -349.9, nil),
    (.inbox, .right, -80.0, 350.0, nil),
    (.inbox, .right, -80.0, 100.0, .queued),
    (.inbox, .right, 80.0, 500.0, nil),
    // Left edge (Completed -> Queued): positive translation and velocity are inward.
    (.completed, .left, 60.0, 0.0, .queued),
    (.completed, .left, 59.9, 0.0, nil),
    (.completed, .left, 16.0, 350.0, .queued),
    (.completed, .left, 15.9, 500.0, nil),
    (.completed, .left, 30.0, 349.9, nil),
    (.completed, .left, 80.0, -350.0, nil),
    (.completed, .left, 80.0, -100.0, .queued),
    (.completed, .left, -80.0, -500.0, nil),
    // Middle subtab goes both ways.
    (.queued, .left, 60.0, 0.0, .inbox),
    (.queued, .right, -60.0, 0.0, .completed),
    // Ends wrap around in both directions (and still respect distance/velocity thresholds).
    (.inbox, .left, 60.0, 0.0, .completed),
    (.inbox, .left, 16.0, 350.0, .completed),
    (.inbox, .left, 59.9, 0.0, nil),
    (.completed, .right, -60.0, 0.0, .inbox),
    (.completed, .right, -16.0, -350.0, .inbox),
    (.completed, .right, -59.9, 0.0, nil),
])
func destinationDecision(
    current: TasksSubtab,
    edge: TasksSubtabSwipe.Edge,
    translationX: Double,
    velocityX: Double,
    expected: TasksSubtab?
) {
    #expect(
        TasksSubtabSwipe.destination(
            from: current,
            edge: edge,
            translationX: translationX,
            velocityX: velocityX
        ) == expected
    )
}
