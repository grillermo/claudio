import Foundation
import Testing
import ClaudioCore

@Test func sidebarFixedRowsComeFirstThenAppsInServerOrder() {
    let apps = ["claudio", "lumen-notes"]
    #expect(SidebarItem.rows(apps: apps) == [.inbox, .queued, .completed, .cards, .queue, .loops, .app("claudio"), .app("lumen-notes")])
}

@Test func commandDigitsPickTheFixedRows() {
    #expect(SidebarItem.forShortcut(1) == .inbox)
    #expect(SidebarItem.forShortcut(2) == .queued)
    #expect(SidebarItem.forShortcut(3) == .completed)
    #expect(SidebarItem.forShortcut(4) == .cards)
    #expect(SidebarItem.forShortcut(5) == .queue)
    #expect(SidebarItem.forShortcut(6) == .loops)
    #expect(SidebarItem.forShortcut(7) == nil)
    #expect(SidebarItem.forShortcut(0) == nil)
}

@Test func tasksListsAndLoopsHaveAListColumnWhileCardsQueueAndAppsUseWideColumn() {
    #expect(SidebarItem.inbox.hasListColumn)
    #expect(SidebarItem.queued.hasListColumn)
    #expect(SidebarItem.completed.hasListColumn)
    #expect(SidebarItem.loops.hasListColumn)
    #expect(SidebarItem.cards.hasListColumn == false)
    #expect(SidebarItem.queue.hasListColumn == false)
    #expect(SidebarItem.app("claudio").hasListColumn == false)
}

@Test func openingAndDeletingALoopUpdatesLoopSelection() {
    var w = MacWindowState()
    w.openLoop("app-updates")
    #expect(w.sidebar == .loops)
    #expect(w.loopSelection == "app-updates")
    w.loopDeleted("other")
    #expect(w.loopSelection == "app-updates")
    w.loopDeleted("app-updates")
    #expect(w.loopSelection == nil)
}

@Test func sidebarItemsHaveStableIDs() {
    #expect(SidebarItem.app("x").id == "app:x")
    #expect(SidebarItem.inbox.id == "inbox")
    #expect(SidebarItem.cards.id == "cards")
    // The queued tasks and the Orchestrator Queue are different rows.
    #expect(SidebarItem.queued.id != SidebarItem.queue.id)
}

private func q(_ id: Int64, task: Int64? = nil, status: String = "open") -> Question {
    Question(id: id, sessionId: "s\(id)", taskId: task, machine: "pc", cwd: "/c/claudio", app: "claudio",
             question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
             attention: "silent", status: status, stale: false, answer: nil,
             createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil)
}

@Test func theWindowStartsOnCardsWithNothingSelected() {
    let w = MacWindowState()
    #expect(w.sidebar == .cards)
    #expect(w.inboxSelection == nil && w.queuedSelection == nil && w.completedSelection == nil)
}

@Test func anOpenQuestionWithATaskOpensTheTaskInTheInbox() {
    var w = MacWindowState()
    w.open(question: q(7, task: 3))
    #expect(w.sidebar == .inbox)
    #expect(w.inboxSelection == .task(3))
}

@Test func anOpenQuestionWithoutATaskOpensItself() {
    var w = MacWindowState()
    w.open(question: q(7))
    #expect(w.sidebar == .inbox)
    #expect(w.inboxSelection == .question(q(7)))
}

@Test func anAnsweredQuestionOpensInCompleted() {
    var w = MacWindowState()
    w.open(question: q(7, status: "answered"))
    #expect(w.sidebar == .completed)
    #expect(w.completedSelection == .question(q(7, status: "answered")))
}

@Test func aDoneTaskOpensInCompletedAndAnOpenOneInTheInbox() {
    var w = MacWindowState()
    w.open(taskID: 5, in: .completed)
    #expect(w.sidebar == .completed && w.completedSelection == .taskDetail(5))
    w.open(taskID: 6, in: .inbox)
    #expect(w.sidebar == .inbox && w.inboxSelection == .taskDetail(6))
    #expect(w.completedSelection == .taskDetail(5))
}

@Test func aQueuedTaskOpensInQueuedAndClearsWhenDeleted() {
    var w = MacWindowState()
    w.open(taskID: 8, in: .queued)
    #expect(w.sidebar == .queued && w.queuedSelection == .taskDetail(8))
    #expect(w.inboxSelection == nil)
    w.taskDeleted(9)
    #expect(w.queuedSelection == .taskDetail(8))
    w.taskDeleted(8)
    #expect(w.queuedSelection == nil)
}

@Test func reviewsFollowTheirStatus() {
    var w = MacWindowState()
    w.open(reviewID: 9, isDecided: false)
    #expect(w.sidebar == .inbox && w.inboxSelection == .review(9))
    w.open(reviewID: 9, isDecided: true)
    #expect(w.sidebar == .completed && w.completedSelection == .review(9))
}

@Test func showInGraphSelectsTheAppRow() {
    var w = MacWindowState()
    w.showGraph(app: "lumen-notes")
    #expect(w.sidebar == .app("lumen-notes"))
}

@Test func closingAReviewClearsItsSelectionOnly() {
    var w = MacWindowState()
    w.open(reviewID: 9, isDecided: false)
    w.reviewClosed(9)
    #expect(w.inboxSelection == nil)
    w.open(taskID: 1, in: .inbox)
    w.reviewClosed(9)
    #expect(w.inboxSelection == .taskDetail(1))
}

@Test func closingAReviewAlsoClearsItInCompleted() {
    var w = MacWindowState()
    w.open(reviewID: 4, isDecided: true)
    w.reviewClosed(4)
    #expect(w.completedSelection == nil)
}

@Test func deletingTheShownTaskClearsItsSelection() {
    var w = MacWindowState()
    w.open(question: q(7, task: 3))
    w.taskDeleted(3)
    #expect(w.inboxSelection == nil)
    w.open(taskID: 5, in: .completed)
    w.taskDeleted(5)
    #expect(w.completedSelection == nil)
}

@Test func deletingAnotherTaskKeepsTheSelection() {
    var w = MacWindowState()
    w.open(taskID: 6, in: .inbox)
    w.open(reviewID: 2, isDecided: true)
    w.taskDeleted(9)
    #expect(w.inboxSelection == .taskDetail(6))
    #expect(w.completedSelection == .review(2))
}

@Test func aClickedNotificationOpensItsInboxScreen() {
    var s = MacWindowState()
    s.sidebar = .app("claudio")
    s.open(PushDestination.resolve(.question(4), question: q(4, task: 10), review: nil))
    #expect(s.sidebar == .inbox)
    #expect(s.inboxSelection == .task(10))
}

@Test func aClickedNotificationForAnAnsweredQuestionOpensCompleted() {
    var s = MacWindowState()
    let answered = q(4, status: "answered")
    s.open(PushDestination.resolve(.question(4), question: answered, review: nil))
    #expect(s.sidebar == .completed)
    #expect(s.completedSelection == .question(answered))
}

@Test func aClickedNotificationForAQuestionTheStoreLostShowsTheInbox() {
    var s = MacWindowState()
    s.inboxSelection = .review(3)
    s.open(PushDestination.resolve(.question(4), question: nil, review: nil))
    #expect(s.sidebar == .inbox)
    #expect(s.inboxSelection == nil)
}

@Test func aClickedReviewNotificationOpensTheReview() {
    var s = MacWindowState()
    s.open(PushDestination.resolve(.review(12), question: nil, review: nil))
    #expect(s.sidebar == .inbox)
    #expect(s.inboxSelection == .review(12))
}

@Test func everyOpenIntoTheInboxCountsAsARequest() {
    var w = MacWindowState()
    w.open(taskID: 6, in: .inbox)
    w.open(taskID: 6, in: .inbox)
    #expect(w.inboxOpenRequests == 2)
    w.open(question: q(7, task: 3))
    w.open(question: q(8))
    w.open(reviewID: 9, isDecided: false)
    w.open(.inbox([.review(9)]))
    #expect(w.inboxOpenRequests == 6)

    // Opening elsewhere, and a row click setting the selection, do not count.
    w.open(question: q(7, status: "answered"))
    w.open(taskID: 5, in: .completed)
    w.open(taskID: 8, in: .queued)
    w.open(reviewID: 9, isDecided: true)
    w.open(.completed([.review(9)]))
    w.inboxSelection = .taskDetail(1)
    #expect(w.inboxOpenRequests == 6)
}
