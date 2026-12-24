import Foundation
import Testing
import ClaudioCore

private let base = Date(timeIntervalSince1970: 1_800_000_000)
private let after = base.addingTimeInterval(60)
private let before = base.addingTimeInterval(-60)

@Test func openedWinsOverEverything() {
    #expect(CompletedRowState.of(opened: true, viewed: false, baseline: base, completedAt: after) == .opened)
    #expect(CompletedRowState.of(opened: true, viewed: true, baseline: base, completedAt: after) == .opened)
    #expect(CompletedRowState.of(opened: true, viewed: false, baseline: base, completedAt: before) == .opened)
}

@Test func viewedWinsOverTheBaseline() {
    #expect(CompletedRowState.of(opened: false, viewed: true, baseline: base, completedAt: after) == .unopened)
}

@Test func taskCompletedAfterTheBaselineStartsUnseen() {
    #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, completedAt: after) == .unseen)
}

@Test func taskCompletedAtOrBeforeTheBaselineStartsUnopened() {
    #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, completedAt: before) == .unopened)
    #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, completedAt: base) == .unopened)
}

@Test func missingBaselineOrCompletionDateMeansNoDot() {
    #expect(CompletedRowState.of(opened: false, viewed: false, baseline: nil, completedAt: after) == .unopened)
    #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, completedAt: nil) == .unopened)
}

@Test func rowStateLooks() {
    #expect(CompletedRowState.unseen.showsDot)
    #expect(!CompletedRowState.unopened.showsDot)
    #expect(!CompletedRowState.opened.showsDot)
    #expect(CompletedRowState.opened.opacity == 0.65)
    #expect(CompletedRowState.unseen.opacity == 1)
    #expect(CompletedRowState.unopened.opacity == 1)
    #expect(CompletedRowState.unseen.accessibilityValue == "New")
    #expect(CompletedRowState.unopened.accessibilityValue == nil)
    #expect(CompletedRowState.opened.accessibilityValue == "Opened")
}

@Test func viewedTasksUsesItsOwnKey() {
    #expect(ViewedTasks.storageKey == "viewedCompletedTaskIDs")
    #expect(ViewedTasks.storageKey != SeenTasks.storageKey)
    #expect(ViewedTasks.baselineKey != ViewedTasks.storageKey)
}

@Test func viewedTasksRoundTrips() {
    let ids: [Int64] = [5, 1, 9]
    #expect(ViewedTasks.encode(ids) == "5,1,9")
    #expect(ViewedTasks.decode(ViewedTasks.encode(ids)) == ids)
    #expect(ViewedTasks.decode(nil) == [])
    #expect(ViewedTasks.decode("1,x,2,1") == [2, 1])
}

@Test func viewedTasksCaps() {
    #expect(ViewedTasks.marking(4, in: [1, 2, 3], cap: 3) == [2, 3, 4])
    #expect(ViewedTasks.decode("1,2,3,4", cap: 2) == [3, 4])
    var ids: [Int64] = []
    for id in Int64(1)...2100 { ids = ViewedTasks.marking(id, in: ids) }
    #expect(ids.count == ViewedTasks.defaultCap)
    #expect(ids.first == 101)
}

@Test func baselineIsSavedOnTheFirstRunOnly() {
    let now = Date(timeIntervalSince1970: 1_900_000_000)
    let first = ViewedTasks.baseline(stored: nil, now: now)
    #expect(first.date == now)
    #expect(first.needsSave)

    let stored = ViewedTasks.encodeBaseline(base)
    let later = ViewedTasks.baseline(stored: stored, now: now)
    #expect(later.date == base)
    #expect(!later.needsSave)

    #expect(ViewedTasks.baseline(stored: "junk", now: now).needsSave)
    #expect(ViewedTasks.baseline(stored: 0.0, now: now).needsSave)
}
