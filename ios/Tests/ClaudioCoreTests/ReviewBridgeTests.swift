import Foundation
import Testing
import ClaudioCore

@Suite struct ReviewBridgeTests {
    @Test func decidedMessageParses() {
        let body: [String: Any] = [
            "type": "decided", "review_id": 42, "status": "decided",
            "decision": "approved", "revision_task_id": NSNull(),
        ]
        #expect(ReviewBridgeMessage(body: body) == .decided)
    }

    @Test(arguments: ["approved", "approved_with_note", "changes_requested", "rejected"])
    func everyDecisionTypeParsesAsDecided(decision: String) {
        let body: [String: Any] = ["type": "decided", "review_id": 1, "decision": decision]
        #expect(ReviewBridgeMessage(body: body) == .decided)
    }

    @Test func otherAndMalformedMessagesAreIgnored() {
        #expect(ReviewBridgeMessage(body: ["type": "error"] as [String: Any]) == nil)
        #expect(ReviewBridgeMessage(body: ["type": "DECIDED"] as [String: Any]) == nil)
        #expect(ReviewBridgeMessage(body: ["type": 1] as [String: Any]) == nil)
        #expect(ReviewBridgeMessage(body: ["review_id": 1] as [String: Any]) == nil)
        #expect(ReviewBridgeMessage(body: "decided") == nil)
        #expect(ReviewBridgeMessage(body: NSNull()) == nil)
    }

    @Test func gateClosesOnlyOnceForDecided() {
        var gate = ReviewCloseGate()
        #expect(gate.shouldClose(for: nil) == false)
        #expect(gate.closed == false)
        #expect(gate.shouldClose(for: .decided) == true)
        #expect(gate.shouldClose(for: .decided) == false)
        #expect(gate.closed == true)
    }

    @Test func closingPopsTheReviewOffTheTop() {
        #expect(InboxRoute.path([.review(7)], closingReview: 7) == [])
        #expect(InboxRoute.path([.task(3), .review(7)], closingReview: 7) == [.task(3)])
    }

    @Test func closingIsIdempotentAndLeavesOtherPathsAlone() {
        let once = InboxRoute.path([.task(3), .review(7)], closingReview: 7)
        #expect(InboxRoute.path(once, closingReview: 7) == [.task(3)])
        #expect(InboxRoute.path([], closingReview: 7) == [])
        #expect(InboxRoute.path([.review(8)], closingReview: 7) == [.review(8)])
        #expect(InboxRoute.path([.review(7), .task(3)], closingReview: 7) == [.review(7), .task(3)])
    }

    @Test func closingPopsTheReviewOffTheCompletedPath() {
        #expect(CompletedRoute.path([.review(7)], closingReview: 7) == [])
        #expect(CompletedRoute.path([.taskDetail(3), .review(7)], closingReview: 7) == [.taskDetail(3)])
        let once = CompletedRoute.path([.review(7)], closingReview: 7)
        #expect(CompletedRoute.path(once, closingReview: 7) == [])
        #expect(CompletedRoute.path([.review(8)], closingReview: 7) == [.review(8)])
        #expect(CompletedRoute.path([.review(7), .taskDetail(3)], closingReview: 7) == [.review(7), .taskDetail(3)])
    }
}
