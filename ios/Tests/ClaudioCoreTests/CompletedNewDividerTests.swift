import Foundation
import Testing
import ClaudioCore

private func done(_ id: Int64, at seconds: Double) -> ClaudioTask {
    ClaudioTask(id: id, app: "claudio", title: "T\(id)", prompt: "p", status: "done",
                completedAt: Date(timeIntervalSince1970: seconds))
}

private func answered(_ id: Int64, at seconds: Double) -> Question {
    Question(id: id, sessionId: "s\(id)", machine: "pc", cwd: "/c/claudio", app: "claudio",
             question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
             attention: "silent", status: "answered", stale: false, answer: nil,
             createdAt: Date(timeIntervalSince1970: 1), answeredAt: Date(timeIntervalSince1970: seconds))
}

/// Tasks 1 and 2 are new, the rest are not; questions are never new.
private func isNew(_ item: CompletedItem) -> Bool {
    if case .task(let t) = item { return t.id == 1 || t.id == 2 }
    return false
}

@Test func noDividerWhenNothingIsNew() {
    let items = CompletedList.items(filter: .tasks, tasks: [done(3, at: 30), done(4, at: 20)],
                                     tasksHaveMore: false, questions: [], reviews: [])
    #expect(CompletedNewDivider.boundaryID(items, isNew: isNew) == nil)
}

@Test func noDividerWhenEverythingIsNew() {
    let items = CompletedList.items(filter: .tasks, tasks: [done(1, at: 30), done(2, at: 20)],
                                     tasksHaveMore: false, questions: [], reviews: [])
    #expect(CompletedNewDivider.boundaryID(items, isNew: isNew) == nil)
}

@Test func noDividerWhenTheTopRowIsAlreadySeen() {
    // Not sorted to the top: the newest row (id 3) is already seen, so there is no leading run of
    // new rows to mark the end of, even though id 1 appears later.
    let items = CompletedList.items(filter: .tasks, tasks: [done(3, at: 30), done(1, at: 20)],
                                     tasksHaveMore: false, questions: [], reviews: [])
    #expect(CompletedNewDivider.boundaryID(items, isNew: isNew) == nil)
}

@Test func dividerSitsBelowTheLeadingRunOfNewRows() {
    let items = CompletedList.items(
        filter: .all,
        tasks: [done(1, at: 40), done(2, at: 30), done(3, at: 20), done(4, at: 10)],
        tasksHaveMore: false,
        questions: [answered(9, at: 5)],
        reviews: []
    )
    #expect(CompletedNewDivider.boundaryID(items, isNew: isNew) == "task-3")
}

@Test func emptyListHasNoDivider() {
    #expect(CompletedNewDivider.boundaryID([], isNew: isNew) == nil)
}
