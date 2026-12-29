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

private func grouped(_ tasks: [ClaudioTask], questions: [Question] = []) -> [CompletedSection] {
    CompletedGrouping.sections(items(tasks, questions: questions)) { _ in nil }
}

private func row(_ items: [CompletedItem], new: Set<Int64>) -> String? {
    CompletedNewDivider.row(in: items) { new.contains($0.id) }
}

private func section(_ sections: [CompletedSection], new: Set<Int64>) -> String? {
    CompletedNewDivider.section(in: sections) { new.contains($0.id) }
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

    mutating func show(_ items: [CompletedItem], settled: Bool = true) {
        visit.update(flat: items, settled: settled, isNew: { [seen] in !seen.contains($0.id) },
                     markedHere: { [markedHere] in markedHere.contains($0.id) })
    }

    mutating func show(_ sections: [CompletedSection], settled: Bool = true) {
        visit.update(grouped: sections, settled: settled, isNew: { [seen] in !seen.contains($0.id) },
                     markedHere: { [markedHere] in markedHere.contains($0.id) })
    }

    /// The rows with a line above them, top to bottom.
    func lines(_ items: [CompletedItem]) -> [String] {
        items.map(\.id).filter { visit.isLine(aboveRow: $0) }
    }

    /// The sections with a line above their name, top to bottom.
    func lines(_ sections: [CompletedSection]) -> [String] {
        sections.map(\.id).filter { visit.isLine(aboveSection: $0) }
    }
}

// MARK: Placement

@Test func noDividerWithoutNewTasksAboveSeenOnes() {
    let list = items([done(1, at: 30), done(2, at: 20)])
    #expect(row([], new: [1]) == nil)
    #expect(row(list, new: []) == nil)
    #expect(row(list, new: [1, 2]) == nil)
    #expect(row(list, new: [2]) == nil)
}

@Test func dividerSitsBelowTheRunOfNewRows() {
    let list = items([done(1, at: 40), done(2, at: 30), done(3, at: 20), done(4, at: 10)])
    #expect(row(list, new: [1, 2]) == "task-3")
}

@Test func anAlreadyOpenedTopTaskDoesNotHideTheDivider() {
    let list = items([done(1, at: 40), done(2, at: 30), done(3, at: 20)])
    #expect(row(list, new: [2]) == "task-3")
}

@Test func questionsNeitherHideNorCarryTheDivider() {
    let list = items([done(1, at: 40), done(2, at: 20)], questions: [answered(8, at: 50), answered(9, at: 30)])
    #expect(row(list, new: [1]) == "task-2")
}

@Test func onlyTheFirstRunOfNewRowsGetsADivider() {
    let list = items([done(1, at: 40), done(2, at: 30), done(3, at: 20), done(4, at: 10)])
    #expect(row(list, new: [1, 3]) == "task-2")
}

@Test func groupedDividerSitsAboveTheFirstProjectWithNothingNew() {
    let list = grouped([done(1, at: 60, project: 7), done(2, at: 50, project: 8), done(3, at: 40, project: 9),
                        done(4, at: 30, project: 10)])
    #expect(section(list, new: [1, 2]) == "project-9")
}

@Test func aProjectWithNewAndSeenTasksStaysWholeAboveTheDivider() {
    let list = grouped([done(1, at: 60, project: 7), done(2, at: 50, project: 7), done(3, at: 40, project: 8),
                        done(4, at: 30, project: 8), done(5, at: 20, project: 9)])
    #expect(section(list, new: [1, 4]) == "project-9")
}

@Test func aSeenProjectOnTopDoesNotGetTheDivider() {
    let list = grouped([done(1, at: 60, project: 7), done(2, at: 50, project: 8), done(3, at: 40, project: 9)])
    #expect(section(list, new: [2]) == "project-9")
}

@Test func groupedListWithoutAQualifyingProjectHasNoDivider() {
    let list = grouped([done(1, at: 60, project: 7), done(2, at: 50, project: 8), done(3, at: 40, project: 8)])
    #expect(section([], new: [1]) == nil)
    #expect(section(list, new: [1, 2, 3]) == nil)
    #expect(section(list, new: []) == nil)
    #expect(section(list, new: [3]) == nil)
    #expect(section(list, new: [1, 3]) == nil) // the last project is mixed
}

@Test func noProjectCountsAsAProject() {
    let list = grouped([done(1, at: 60, project: 7), done(2, at: 50), done(3, at: 40, project: 8)])
    #expect(section(list, new: [1]) == "no-project")
    #expect(section(list, new: [2]) == "project-8")
}

@Test func headerlessRunsNeitherGetNorHideTheGroupedDivider() {
    let list = grouped([done(1, at: 60, project: 7), done(2, at: 40, project: 8)],
                       questions: [answered(7, at: 70), answered(8, at: 50), answered(9, at: 30)])
    #expect(list.count == 5)
    #expect(section(list, new: [1]) == "project-8")
    #expect(section(list, new: []) == nil)
}

// MARK: Visits

@Test func dividerHoldsWhileRowsAreViewed() {
    var phone = Phone(seen: [1])
    let list = items([done(3, at: 30), done(2, at: 20), done(1, at: 10)])
    phone.show(list)
    phone.view(3, 2)
    phone.show(list)
    #expect(phone.lines(list) == ["task-1"])
}

/// The reported bug: the iOS tab's first visit found nothing new, and no later one looked again.
@Test func secondVisitShowsTasksThatArrivedSince() {
    var phone = Phone(seen: [1])
    phone.show(items([done(1, at: 10)]))
    #expect(phone.lines(items([done(1, at: 10)])).isEmpty)

    let second = items([done(2, at: 20), done(1, at: 10)])
    phone.visit.begin()
    phone.show(second)
    #expect(phone.lines(second) == ["task-1"])
    phone.view(2)

    let third = items([done(3, at: 30), done(2, at: 20), done(1, at: 10)])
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
    phone.show(items(before), settled: false)
    #expect(phone.lines(items(before)) == ["task-0"])

    let after = items([done(3, at: 30)] + before)
    phone.show(after, settled: false)
    phone.view(3) // on screen before the refresh is over
    phone.show(after, settled: true)
    #expect(phone.lines(after) == ["task-2"])
}

@Test func onceSettledALiveArrivalDoesNotMoveTheDivider() {
    var phone = Phone(seen: [0, 2])
    let before = [done(2, at: 20), done(1, at: 10), done(0, at: 5)]
    phone.show(items(before))
    let after = items([done(3, at: 30)] + before)
    phone.show(after)
    #expect(phone.lines(after) == ["task-0"])
}

/// On a cold launch the list can load before the marks the Mac made.
@Test func marksFromAnotherDeviceMoveTheDividerUntilSettled() {
    var phone = Phone()
    let list = items([done(3, at: 30), done(2, at: 20), done(1, at: 10)])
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
    phone.show(items(firstPage))
    phone.view(3, 2)
    let both = items(firstPage + [done(1, at: 10)])
    phone.show(both)
    #expect(phone.lines(both) == ["task-1"])
}

@Test func dividerMovesOnWhenItsRowIsDeleted() {
    var phone = Phone(seen: [1, 2])
    phone.show(items([done(3, at: 30), done(2, at: 20), done(1, at: 10)]))
    phone.view(3)
    let left = items([done(3, at: 30), done(1, at: 10)])
    phone.show(left)
    #expect(phone.lines(left) == ["task-1"])
}

@Test func switchingGroupingKeepsWhatWasNew() {
    var phone = Phone(seen: [2, 1])
    let tasks = [done(3, at: 30, project: 7), done(2, at: 20, project: 7), done(1, at: 10, project: 8)]
    phone.show(grouped(tasks))
    #expect(phone.lines(grouped(tasks)) == ["project-8"])
    #expect(phone.lines(items(tasks)).isEmpty)
    phone.view(3)
    phone.show(items(tasks))
    #expect(phone.lines(items(tasks)) == ["task-2"])
    phone.show(grouped(tasks))
    #expect(phone.lines(grouped(tasks)) == ["project-8"])
}

// MARK: Visits, grouped by project

@Test func groupedDividerHoldsWhileRowsAreViewedUntilTheNextVisit() {
    var phone = Phone(seen: [1])
    let list = grouped([done(3, at: 30, project: 7), done(2, at: 20, project: 8), done(1, at: 10, project: 9)])
    phone.show(list)
    phone.view(3, 2)
    phone.show(list)
    #expect(phone.lines(list) == ["project-9"])
    phone.visit.begin()
    phone.show(list)
    #expect(phone.lines(list).isEmpty)
}

@Test func groupedDividerFollowsTheRowsUntilSettled() {
    var phone = Phone(seen: [1])
    let before = [done(2, at: 20, project: 8), done(1, at: 10, project: 9)]
    phone.show(grouped(before), settled: false)
    #expect(phone.lines(grouped(before)) == ["project-9"])
    phone.seen.insert(2) // seen on the Mac
    let after = grouped([done(3, at: 30, project: 7)] + before)
    phone.show(after, settled: true)
    #expect(phone.lines(after) == ["project-8"])
}

@Test func groupedDividerIsPlacedAgainWhenItsProjectGetsANewTask() {
    var phone = Phone(seen: [2, 1])
    let before = [done(3, at: 30, project: 7), done(2, at: 20, project: 8), done(1, at: 10, project: 9)]
    phone.show(grouped(before))
    #expect(phone.lines(grouped(before)) == ["project-8"])

    let after = grouped([done(4, at: 40, project: 8)] + before)
    phone.show(after)
    #expect(after.first?.id == "project-8")
    #expect(phone.lines(after) == ["project-9"])
}

/// The arriving task can already be seen, on another device: its project still moves to the top.
@Test func groupedDividerDoesNotTravelWithASeenArrival() {
    var phone = Phone(seen: [4, 2, 1])
    let before = [done(3, at: 30, project: 7), done(2, at: 20, project: 8), done(1, at: 10, project: 9)]
    phone.show(grouped(before))
    let after = grouped([done(4, at: 40, project: 8)] + before)
    phone.show(after)
    #expect(phone.lines(after) == ["project-9"])
}

@Test func groupedDividerGoesAwayWhenItsProjectWasTheLastSeenOne() {
    var phone = Phone(seen: [2])
    let before = [done(3, at: 30, project: 7), done(2, at: 20, project: 8)]
    phone.show(grouped(before))
    let after = grouped([done(4, at: 40, project: 8)] + before)
    phone.show(after)
    #expect(phone.lines(after).isEmpty)
}

@Test func groupedDividerHoldsWhenAnotherProjectGetsANewTask() {
    var phone = Phone(seen: [2, 1])
    let before = [done(3, at: 30, project: 7), done(2, at: 20, project: 8), done(1, at: 10, project: 9)]
    phone.show(grouped(before))
    let after = grouped([done(4, at: 40, project: 9)] + before)
    phone.show(after)
    #expect(phone.lines(after) == ["project-8"])
}

/// Even when the page holds an old task of the line's project that was never viewed.
@Test func olderPagesDoNotMoveTheGroupedDivider() {
    var phone = Phone(seen: [4, 3])
    let firstPage = [done(5, at: 50, project: 7), done(4, at: 40, project: 8), done(3, at: 30, project: 9)]
    phone.show(grouped(firstPage))
    let both = grouped(firstPage + [done(2, at: 20, project: 8), done(1, at: 10, project: 10)])
    phone.show(both)
    #expect(phone.lines(both) == ["project-8"])
}

@Test func groupedDividerAppearsWhenALaterPageBringsTheFirstSeenProject() {
    var phone = Phone(seen: [1])
    let firstPage = [done(3, at: 30, project: 7), done(2, at: 20, project: 8)]
    phone.show(grouped(firstPage))
    #expect(phone.lines(grouped(firstPage)).isEmpty)
    let both = grouped(firstPage + [done(1, at: 10, project: 9)])
    phone.show(both)
    #expect(phone.lines(both) == ["project-9"])
}

@Test func groupedDividerMovesOnWhenItsProjectIsGone() {
    var phone = Phone(seen: [2, 1])
    phone.show(grouped([done(3, at: 30, project: 7), done(2, at: 20, project: 8), done(1, at: 10, project: 9)]))
    let left = grouped([done(3, at: 30, project: 7), done(1, at: 10, project: 9)])
    phone.show(left)
    #expect(phone.lines(left) == ["project-9"])
}

@Test func markAllAsReadClearsSettledDividerImmediatelyInFlatAndGroupedLists() {
    // Flat list: settled visit with a row previously markedHere.
    var flatPhone = Phone(seen: [1])
    let flatList = items([done(3, at: 30), done(2, at: 20), done(1, at: 10)])
    flatPhone.show(flatList, settled: true)
    flatPhone.view(3) // markedHere contains 3; divider still holds above task-1.
    flatPhone.show(flatList, settled: true)
    #expect(flatPhone.lines(flatList) == ["task-1"])

    // "Mark all as read" marks remaining unseen tasks viewed (without adding to markedHere)
    // and triggers visit.begin().
    flatPhone.seen.formUnion([2, 3])
    flatPhone.visit.begin()
    flatPhone.show(flatList, settled: true)
    #expect(flatPhone.lines(flatList).isEmpty)

    // Grouped-by-project list: settled visit with a row previously markedHere.
    var groupedPhone = Phone(seen: [1])
    let groupedList = grouped([
        done(3, at: 30, project: 7),
        done(2, at: 20, project: 8),
        done(1, at: 10, project: 9),
    ])
    groupedPhone.show(groupedList, settled: true)
    groupedPhone.view(3)
    groupedPhone.show(groupedList, settled: true)
    #expect(groupedPhone.lines(groupedList) == ["project-9"])

    groupedPhone.seen.formUnion([2, 3])
    groupedPhone.visit.begin()
    groupedPhone.show(groupedList, settled: true)
    #expect(groupedPhone.lines(groupedList).isEmpty)
}
