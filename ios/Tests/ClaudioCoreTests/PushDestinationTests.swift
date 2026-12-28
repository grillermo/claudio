import Foundation
import Testing
import ClaudioCore

/// Where a tapped push lands now that answered questions and decided reviews live in
/// Tasks › Completed.
struct PushDestinationTests {
    private func question(_ id: Int64, task: Int64? = nil, status: String = "open") -> Question {
        Question(id: id, sessionId: "s\(id)", taskId: task, machine: "pc", cwd: "/c/claudio", app: "claudio",
                 question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
                 attention: "silent", status: status, stale: false, answer: nil,
                 createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil)
    }

    private func review(_ id: Int64, _ status: ReviewStatus) throws -> Review {
        var r = try JSON.decoder.decode(Review.self, from: Data(ReviewModelTests.listJSON.utf8))
        r.id = id
        r.status = status
        return r
    }

    @Test func openQuestionsOpenInTheInboxThroughTheirTask() {
        let nested = question(4, task: 10)
        #expect(PushDestination.resolve(.question(4), question: nested, review: nil) == .inbox([.task(10), .question(nested)]))
        let loose = question(5)
        #expect(PushDestination.resolve(.question(5), question: loose, review: nil) == .inbox([.question(loose)]))
        #expect(PushDestination.resolve(.question(5), question: loose, review: nil).subtab == .inbox)
    }

    @Test func answeredQuestionsOpenOnTheirOwnInCompleted() {
        let answered = question(6, task: 10, status: "answered")
        #expect(PushDestination.resolve(.question(6), question: answered, review: nil) == .completed([.question(answered)]))
        #expect(PushDestination.resolve(.question(6), question: answered, review: nil).subtab == .completed)
    }

    @Test func unknownQuestionsLandOnTheInboxRoot() {
        #expect(PushDestination.resolve(.question(7), question: nil, review: nil) == .inbox([]))
        // A question for another id is not the one the push named.
        #expect(PushDestination.resolve(.question(7), question: question(8, status: "answered"), review: nil) == .inbox([]))
    }

    @Test func openAndRevisingReviewsOpenInTheInbox() throws {
        #expect(PushDestination.resolve(.review(42), question: nil, review: try review(42, .open)) == .inbox([.review(42)]))
        #expect(PushDestination.resolve(.review(42), question: nil, review: try review(42, .revising)) == .inbox([.review(42)]))
        #expect(TasksSubtab.listing(try review(42, .open)) == .inbox)
        #expect(TasksSubtab.listing(try review(42, .revising)) == .inbox)
    }

    @Test func decidedAndSupersededReviewsOpenInCompleted() throws {
        #expect(PushDestination.resolve(.review(42), question: nil, review: try review(42, .decided)) == .completed([.review(42)]))
        #expect(PushDestination.resolve(.review(42), question: nil, review: try review(42, .superseded)) == .completed([.review(42)]))
        #expect(PushDestination.resolve(.review(42), question: nil, review: try review(42, .decided)).subtab == .completed)
        #expect(TasksSubtab.listing(try review(42, .superseded)) == .completed)
    }

    @Test func unknownReviewsStillOpenTheirPageInTheInbox() throws {
        #expect(PushDestination.resolve(.review(42), question: nil, review: nil) == .inbox([.review(42)]))
        #expect(PushDestination.resolve(.review(42), question: nil, review: try review(9, .decided)) == .inbox([.review(42)]))
    }

    @Test func taskPushesOpenTheTaskInCompleted() {
        #expect(PushDestination.resolve(.taskDetail(15), question: nil, review: nil) == .completed([.taskDetail(15)]))
        #expect(PushDestination.resolve(.taskDetail(15), question: nil, review: nil).subtab == .completed)
    }
}

/// A push that had to wait must not replace a screen someone is writing on.
@Test func aPushThatWaitedDoesNotInterruptWhatIsBeingWritten() {
    func held(_ route: PushRoute, _ destination: PushDestination, waited: Bool = true, _ blockers: UpdateBlockers) -> String? {
        destination.heldNotice(for: route, waited: waited, blockers: blockers)
    }
    for blocker: UpdateBlockers in [.typing, .dictating, .modal, .unsentInput] {
        #expect(held(.question(4), .inbox([]), blocker) == "The question you tapped is in the Inbox.")
    }
    #expect(held(.review(2), .completed([.review(2)]), .typing) == "The review you tapped is in Completed.")
    #expect(held(.taskDetail(3), .completed([.taskDetail(3)]), .typing) == "The task you tapped is in Completed.")
    #expect(held(.question(4), .inbox([]), []) == nil)
    // The first attempt opens as a tap always did.
    #expect(held(.question(4), .inbox([]), waited: false, .typing) == nil)
    // Reconnecting registers the device, which is a request in flight: nothing would be lost.
    #expect(held(.question(4), .inbox([]), .sending) == nil)
}
