import Foundation
import Testing
import ClaudioCore

private func done(_ id: Int64, at seconds: Double, project: Int64? = nil) -> ClaudioTask {
    ClaudioTask(id: id, app: "claudio", projectId: project, title: "T\(id)", prompt: "p", status: "done",
                completedAt: Date(timeIntervalSince1970: seconds))
}

private func answered(_ id: Int64, at seconds: Double) -> Question {
    Question(id: id, sessionId: "s\(id)", machine: "pc", cwd: "/c/claudio", app: "claudio",
             question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
             attention: "silent", status: "answered", stale: false, answer: nil,
             createdAt: Date(timeIntervalSince1970: 1), answeredAt: Date(timeIntervalSince1970: seconds))
}

private func items(_ tasks: [ClaudioTask], questions: [Question] = []) -> [CompletedItem] {
    CompletedList.items(filter: .all, tasks: tasks, tasksHaveMore: false, questions: questions, reviews: [])
}

/// The list without grouping: one section.
private func flat(_ tasks: [ClaudioTask], questions: [Question] = []) -> [CompletedSection] {
    [CompletedSection(id: "flat", title: nil, items: items(tasks, questions: questions))]
}

private func grouped(_ tasks: [ClaudioTask]) -> [CompletedSection] {
    CompletedGrouping.sections(items(tasks)) { _ in nil }
}

private func lines(_ sections: [CompletedSection], new: Set<Int64>) -> [String: String] {
    CompletedNewDivider.boundaries(sections) { new.contains($0.id) }
}

/// The seen marks of a phone, as InboxStore keeps them.
private struct Phone {
    var seen: Set<Int64> = []
    var markedHere: Set<Int64> = []
    var visit = CompletedDividerVisit()

    mutating func view(_ ids: Int64...) {
        seen.formUnion(ids)
        markedHere.formUnion(ids)
    }

    mutating func show(_ sections: [CompletedSection], settled: Bool = true) {
        visit.update(sections, settled: settled, isNew: { [seen] in !seen.contains($0.id) },
                     markedHere: { [markedHere] in markedHere.contains($0.id) })
    }

    /// The rows with a line above them, top to bottom.
    func lines(_ sections: [CompletedSection]) -> [String] {
        sections.flatMap { s in s.items.map(\.id).filter { visit.isLine(above: $0, in: s.id) } }
    }
}

// MARK: Placement

@Test func noDividerWithoutNewTasksAboveSeenOnes() {
    let list = flat([done(1, at: 30), done(2, at: 20)])
    #expect(lines([], new: [1]).isEmpty)
    #expect(lines(list, new: []).isEmpty)
    #expect(lines(list, new: [1, 2]).isEmpty)
    #expect(lines(list, new: [2]).isEmpty)
}

@Test func dividerSitsBelowTheRunOfNewRows() {
    let list = flat([done(1, at: 40), done(2, at: 30), done(3, at: 20), done(4, at: 10)])
    #expect(lines(list, new: [1, 2]) == ["flat": "task-3"])
}

@Test func anAlreadyOpenedTopTaskDoesNotHideTheDivider() {
    let list = flat([done(1, at: 40), done(2, at: 30), done(3, at: 20)])
    #expect(lines(list, new: [2]) == ["flat": "task-3"])
}

@Test func questionsNeitherHideNorCarryTheDivider() {
    let list = flat([done(1, at: 40), done(2, at: 20)], questions: [answered(8, at: 50), answered(9, at: 30)])
    #expect(lines(list, new: [1]) == ["flat": "task-2"])
}

@Test func onlyTheFirstRunOfNewRowsGetsADivider() {
    let list = flat([done(1, at: 40), done(2, at: 30), done(3, at: 20), done(4, at: 10)])
    #expect(lines(list, new: [1, 3]) == ["flat": "task-2"])
}

@Test func eachProjectWithNewTasksGetsItsOwnDivider() {
    let list = grouped([done(1, at: 60, project: 7), done(2, at: 50, project: 8), done(3, at: 40, project: 7),
                        done(4, at: 30, project: 8), done(5, at: 20, project: 9)])
    #expect(lines(list, new: [1, 2]) == ["project-7": "task-3", "project-8": "task-4"])
}

@Test func aProjectOfOnlyNewTasksPutsTheDividerBelowIt() {
    let list = grouped([done(1, at: 60, project: 7), done(2, at: 50, project: 7), done(3, at: 40, project: 8)])
    #expect(lines(list, new: [1, 2]) == ["project-8": "task-3"])
}

// MARK: Visits

@Test func dividerHoldsWhileRowsAreViewed() {
    var phone = Phone(seen: [1])
    let list = flat([done(3, at: 30), done(2, at: 20), done(1, at: 10)])
    phone.show(list)
    phone.view(3, 2)
    phone.show(list)
    #expect(phone.lines(list) == ["task-1"])
}

/// The reported bug: the iOS tab's first visit found nothing new, and no later one looked again.
@Test func secondVisitShowsTasksThatArrivedSince() {
    var phone = Phone(seen: [1])
    phone.show(flat([done(1, at: 10)]))
    #expect(phone.lines(flat([done(1, at: 10)])).isEmpty)

    let second = flat([done(2, at: 20), done(1, at: 10)])
    phone.visit.begin()
    phone.show(second)
    #expect(phone.lines(second) == ["task-1"])
    phone.view(2)

    let third = flat([done(3, at: 30), done(2, at: 20), done(1, at: 10)])
    phone.visit.begin()
    phone.show(third)
    #expect(phone.lines(third) == ["task-2"])

    phone.view(3)
    phone.visit.begin()
    phone.show(third)
    #expect(phone.lines(third).isEmpty)
}

@Test func everyVisitHasItsOwnNumber() {
    var visit = CompletedDividerVisit()
    let first = visit.number
    visit.begin()
    let second = visit.number
    visit.begin()
    #expect(Set([first, second, visit.number]).count == 3)
}

/// Back in the foreground, the old rows are listed until the refresh brings the new ones. An old
/// task never scrolled to (1) must not pin the line down there.
@Test func dividerWaitsForTheReloadedRows() {
    var phone = Phone(seen: [0, 2])
    let before = [done(2, at: 20), done(1, at: 10), done(0, at: 5)]
    phone.show(flat(before), settled: false)
    #expect(phone.lines(flat(before)) == ["task-0"])

    let after = flat([done(3, at: 30)] + before)
    phone.show(after, settled: false)
    phone.view(3) // on screen before the refresh is over
    phone.show(after, settled: true)
    #expect(phone.lines(after) == ["task-2"])
}

@Test func onceSettledALiveArrivalDoesNotMoveTheDivider() {
    var phone = Phone(seen: [0, 2])
    let before = [done(2, at: 20), done(1, at: 10), done(0, at: 5)]
    phone.show(flat(before))
    let after = flat([done(3, at: 30)] + before)
    phone.show(after)
    #expect(phone.lines(after) == ["task-0"])
}

/// On a cold launch the list can load before the marks the Mac made.
@Test func marksFromAnotherDeviceMoveTheDividerUntilSettled() {
    var phone = Phone()
    let list = flat([done(3, at: 30), done(2, at: 20), done(1, at: 10)])
    phone.show(list, settled: false)
    #expect(phone.lines(list).isEmpty)
    phone.view(3)
    phone.seen.formUnion([2, 1])
    phone.show(list, settled: true)
    #expect(phone.lines(list) == ["task-2"])

    phone.seen.insert(3)
    phone.show(list)
    #expect(phone.lines(list) == ["task-2"])
}

@Test func dividerAppearsWhenALaterPageBringsTheFirstSeenRow() {
    var phone = Phone(seen: [1])
    let firstPage = [done(3, at: 30), done(2, at: 20)]
    phone.show(flat(firstPage))
    phone.view(3, 2)
    let both = flat(firstPage + [done(1, at: 10)])
    phone.show(both)
    #expect(phone.lines(both) == ["task-1"])
}

@Test func dividerMovesOnWhenItsRowIsDeleted() {
    var phone = Phone(seen: [1, 2])
    phone.show(flat([done(3, at: 30), done(2, at: 20), done(1, at: 10)]))
    phone.view(3)
    let left = flat([done(3, at: 30), done(1, at: 10)])
    phone.show(left)
    #expect(phone.lines(left) == ["task-1"])
}

@Test func switchingGroupingKeepsWhatWasNew() {
    var phone = Phone(seen: [2, 1])
    let tasks = [done(3, at: 30, project: 7), done(2, at: 20, project: 8), done(1, at: 10, project: 7)]
    phone.show(grouped(tasks))
    #expect(phone.lines(grouped(tasks)) == ["task-1"])
    phone.view(3)
    phone.show(flat(tasks))
    #expect(phone.lines(flat(tasks)) == ["task-2"])
}
