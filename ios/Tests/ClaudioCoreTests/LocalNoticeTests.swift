import Foundation
import Testing
import ClaudioCore

private func q(_ id: Int64, status: String = "open") -> Question {
    Question(id: id, sessionId: "s", taskId: nil, machine: "pc", cwd: "/c/claudio", app: "claudio",
             question: "Which cache?", header: "Storage", options: [], multiSelect: false, summary: "",
             attention: "silent", status: status, stale: false, answer: nil,
             createdAt: Date(timeIntervalSince1970: 1), answeredAt: nil)
}

@Test func aNewQuestionNotifiesWhenTheAppIsInTheBackground() {
    let n = LocalNotice.notice(for: ServerEvent(type: "question.created", question: q(4)), appIsActive: false)
    #expect(n == LocalNotice(id: "question-4", title: "claudio · Storage", body: "Which cache?", route: .question(4)))
}

@Test func aQuestionWithoutAHeaderIsTitledByItsApp() {
    var question = q(5)
    question.header = "  "
    let n = LocalNotice.notice(for: ServerEvent(type: "question.created", question: question), appIsActive: false)
    #expect(n?.title == "claudio")
}

@Test func nothingWhileTheAppIsFrontmost() {
    #expect(LocalNotice.notice(for: ServerEvent(type: "question.created", question: q(4)), appIsActive: true) == nil)
}

@Test func aQuestionCreatedAlreadyAnsweredDoesNotNotify() {
    #expect(LocalNotice.notice(for: ServerEvent(type: "question.created", question: q(4, status: "answered")), appIsActive: false) == nil)
}

@Test func updatesAndDeletionsDoNotNotify() {
    #expect(LocalNotice.notice(for: ServerEvent(type: "question.updated", question: q(4)), appIsActive: false) == nil)
    #expect(LocalNotice.notice(for: ServerEvent(type: "question.deleted", question: q(4)), appIsActive: false) == nil)
}

@Test func aNewReviewNotifies() throws {
    var r = try JSON.decoder.decode(Review.self, from: Data(ReviewModelTests.listJSON.utf8))
    r.id = 12
    r.title = "Offline sync design"
    let n = LocalNotice.notice(for: ServerEvent(type: "review.created", review: r), appIsActive: false)
    #expect(n?.id == "review-12")
    #expect(n?.title == "claudio · Review ready")
    #expect(n?.route == .review(12))
    #expect(n?.body == "Offline sync design")
}

@Test func aReviewUpdateDoesNotNotify() throws {
    let r = try JSON.decoder.decode(Review.self, from: Data(ReviewModelTests.listJSON.utf8))
    #expect(LocalNotice.notice(for: ServerEvent(type: "review.updated", review: r), appIsActive: false) == nil)
}

/// S11: two questions arrived while the Mac slept; one was already on screen before.
@Test func whatArrivedWhileDisconnectedNotifiesOnce() throws {
    var r = try JSON.decoder.decode(Review.self, from: Data(ReviewModelTests.listJSON.utf8))
    r.id = 12
    r.status = .open
    let known: Set<PushRoute> = [.question(4)]
    let notices = LocalNotice.missed(questions: [q(4), q(5)], reviews: [r], known: known, appIsActive: false)
    #expect(notices.map(\.route) == [.question(5), .review(12)])
    #expect(LocalNotice.missed(questions: [q(5)], reviews: [], known: [], appIsActive: true) == [])
    r.status = .decided
    #expect(LocalNotice.missed(questions: [], reviews: [r], known: [], appIsActive: false) == [])
}
