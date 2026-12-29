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

@Suite struct CompletedRowWashTests {
    private let sampleQuestion = Question(
        id: 42,
        sessionId: "sess-1",
        taskId: 42,
        machine: "pc",
        cwd: "/repo",
        app: "claudio",
        question: "Ship?",
        header: "Deploy",
        options: [],
        multiSelect: false,
        summary: "",
        attention: "normal",
        status: "answered",
        stale: false,
        answer: nil,
        createdAt: base,
        answeredAt: after
    )

    @Test func nonDeployTasksNeverGetAWash() {
        let nonDeployKinds: [TaskKind] = [.task, .plan, .execute, .explainer]
        let states: [CompletedRowState] = [.unseen, .unopened, .opened]
        for kind in nonDeployKinds {
            for state in states {
                #expect(CompletedRowWash.of(taskID: 10, kind: kind, state: state, selection: nil) == .none)
                #expect(CompletedRowWash.of(taskID: 10, kind: kind, state: state, selection: .taskDetail(10)) == .none)
            }
        }
    }

    @Test func unselectedDeployTasksMatchRowStateWash() {
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unseen, selection: nil) == .full)
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unopened, selection: nil) == .full)
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .opened, selection: nil) == .opened)
    }

    @Test func selectedDeployTaskYieldsWashForMacSelectionHighlight() {
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unseen, selection: .taskDetail(42)) == .none)
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unopened, selection: .taskDetail(42)) == .none)
        #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .opened, selection: .taskDetail(42)) == .none)
    }

    @Test func selectingAnotherItemKeepsDeployRowWash() {
        let otherSelections: [InboxRoute] = [
            .taskDetail(99),
            .review(42),
            .question(sampleQuestion),
        ]
        for selection in otherSelections {
            #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unseen, selection: selection) == .full)
            #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .unopened, selection: selection) == .full)
            #expect(CompletedRowWash.of(taskID: 42, kind: .deploy, state: .opened, selection: selection) == .opened)
        }
    }
}

@Suite struct UnseenCompletedCountTests {
    private func task(
        _ id: Int64,
        app: String = "claudio",
        status: String = "done",
        completedAt: Date? = after
    ) -> ClaudioTask {
        ClaudioTask(id: id, app: app, title: "Task \(id)", prompt: "p", status: status, completedAt: completedAt)
    }

    @Test func countsUnseenDoneTasksAcrossApps() {
        let tasks = [
            task(1, app: "claudio"),
            task(2, app: "vvterm"),
            task(3, app: "patatatube"),
        ]
        #expect(CompletedRowState.unseenCount(in: tasks, opened: [], viewed: [], baseline: base) == 3)
    }

    @Test func ignoresNonDoneTasks() {
        let tasks = [
            task(1, status: "done"),
            task(2, status: "running"),
            task(3, status: "queued"),
            task(4, status: "draft"),
            task(5, status: "needs_review"),
            task(6, status: "completing"),
            task(7, status: "cancelled"),
        ]
        #expect(CompletedRowState.unseenCount(in: tasks, opened: [], viewed: [], baseline: base) == 1)
    }

    @Test func excludesOpenedViewedBaselineAndMissingDates() {
        let tasks = [
            task(1, completedAt: after),   // unseen
            task(2, completedAt: after),   // opened
            task(3, completedAt: after),   // viewed
            task(4, completedAt: base),    // at baseline
            task(5, completedAt: before),  // before baseline
            task(6, completedAt: nil),     // no completion date
        ]
        #expect(CompletedRowState.unseenCount(in: tasks, opened: [2], viewed: [3], baseline: base) == 1)
        #expect(CompletedRowState.unseenCount(in: tasks, opened: [], viewed: [], baseline: nil) == 0)
    }

    @Test func deduplicatesByTaskID() {
        let tasks = [
            task(1, app: "claudio"),
            task(1, app: "claudio"),
            task(2, app: "vvterm"),
        ]
        #expect(CompletedRowState.unseenCount(in: tasks, opened: [], viewed: [], baseline: base) == 2)
    }
}

@Test func viewedTasksBatchMarkingDedupesPreservesOrderAndCaps() {
    #expect(ViewedTasks.marking([2, 4, 2, 5], in: [1, 2, 3]) == [1, 3, 4, 2, 5])
    #expect(ViewedTasks.marking([], in: [1, 2, 3]) == [1, 2, 3])
    #expect(ViewedTasks.marking([4, 5], in: [1, 2, 3], cap: 3) == [3, 4, 5])
    #expect(ViewedTasks.marking([1, 2], in: [3, 4], cap: 0) == [])
    let large = ViewedTasks.marking(Array(Int64(1)...2500), in: [])
    #expect(large.count == ViewedTasks.defaultCap)
    #expect(large.first == 501)
    #expect(large.last == 2500)
}

@Test func viewedBeforeKeyAndStorageRoundTrip() {
    #expect(ViewedTasks.viewedBeforeKey == "completedViewedBefore")
    #expect(ViewedTasks.viewedBeforeKey != ViewedTasks.storageKey)
    #expect(ViewedTasks.viewedBeforeKey != ViewedTasks.baselineKey)

    let encoded = ViewedTasks.encodeBaseline(base)
    #expect(ViewedTasks.viewedBefore(stored: encoded) == base)
    #expect(ViewedTasks.viewedBefore(stored: nil) == nil)
    #expect(ViewedTasks.viewedBefore(stored: 0.0) == nil)
    #expect(ViewedTasks.viewedBefore(stored: -10.0) == nil)
    #expect(ViewedTasks.viewedBefore(stored: Double.nan) == nil)
    #expect(ViewedTasks.viewedBefore(stored: Double.infinity) == nil)
    #expect(ViewedTasks.viewedBefore(stored: "junk") == nil)
}

@Suite struct ViewedBeforeTests {
    private func done(_ id: Int64, at seconds: TimeInterval, status: String = "done") -> ClaudioTask {
        ClaudioTask(
            id: id,
            app: "claudio",
            title: "Task \(id)",
            prompt: "p",
            status: status,
            completedAt: Date(timeIntervalSince1970: seconds)
        )
    }

    @Test func ofAppliesViewedBeforeWatermark() {
        let watermark = base.addingTimeInterval(30)
        // Completed at or before viewedBefore -> unopened.
        #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, viewedBefore: watermark, completedAt: watermark) == .unopened)
        #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, viewedBefore: watermark, completedAt: base.addingTimeInterval(10)) == .unopened)
        // Completed after viewedBefore -> unseen.
        #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, viewedBefore: watermark, completedAt: watermark.addingTimeInterval(0.1)) == .unseen)
        // Opened still wins over viewedBefore.
        #expect(CompletedRowState.of(opened: true, viewed: false, baseline: base, viewedBefore: watermark, completedAt: watermark) == .opened)
        // nil viewedBefore preserves existing behavior.
        #expect(CompletedRowState.of(opened: false, viewed: false, baseline: base, viewedBefore: nil, completedAt: after) == .unseen)
    }

    @Test func unseenTasksFiltersDedupesAndSortsAscendingByID() {
        let t0 = base.timeIntervalSince1970
        let watermark = Date(timeIntervalSince1970: t0 + 20)
        let list = [
            done(30, at: t0 + 40),
            done(10, at: t0 + 30),
            done(20, at: t0 + 20), // at watermark -> excluded
            done(10, at: t0 + 30), // duplicate id -> deduped
            done(40, at: t0 + 50, status: "running"), // non-done -> excluded
            done(50, at: t0 + 60), // opened -> excluded
            done(60, at: t0 + 70), // viewed -> excluded
        ]
        let unseen = CompletedRowState.unseenTasks(
            in: list,
            opened: [50],
            viewed: [60],
            baseline: base,
            viewedBefore: watermark
        )
        #expect(unseen.map(\.id) == [10, 30])
        #expect(
            CompletedRowState.unseenCount(
                in: list,
                opened: [50],
                viewed: [60],
                baseline: base,
                viewedBefore: watermark
            ) == 2
        )
    }

    @Test func largeBacklogPastCapClearsToZeroWithoutDisturbingOpenedOrNewerTasks() {
        let t0 = base.timeIntervalSince1970
        // 2,500 unseen done tasks plus 1 already-opened task (#2501).
        // Give the newest unseen task (#2500) a sub-second fractional timestamp.
        var tasks: [ClaudioTask] = (Int64(1)...2500).map { id in
            let offset = id == 2500 ? Double(id) + 0.6 : Double(id)
            return done(id, at: t0 + offset)
        }
        let alreadyOpened = done(2501, at: t0 + 100)
        tasks.append(alreadyOpened)

        let opened: Set<Int64> = [alreadyOpened.id]
        let unseen = CompletedRowState.unseenTasks(in: tasks, opened: opened, viewed: [], baseline: base)
        #expect(unseen.count == 2500)
        #expect(unseen.first?.id == 1)
        #expect(unseen.last?.id == 2500)

        let viewedOrder = ViewedTasks.marking(unseen.map(\.id), in: [])
        #expect(viewedOrder.count == ViewedTasks.defaultCap)
        #expect(viewedOrder.first == 501)
        #expect(viewedOrder.last == 2500)

        let maxCompleted = unseen.compactMap(\.completedAt).max()!
        let watermark = Date(timeIntervalSince1970: TimeInterval(Int64(maxCompleted.timeIntervalSince1970)))
        let viewedSet = Set(viewedOrder)

        #expect(
            CompletedRowState.unseenCount(
                in: tasks,
                opened: opened,
                viewed: viewedSet,
                baseline: base,
                viewedBefore: watermark
            ) == 0
        )
        // Already-opened task remains .opened.
        #expect(
            CompletedRowState.of(
                opened: opened.contains(alreadyOpened.id),
                viewed: viewedSet.contains(alreadyOpened.id),
                baseline: base,
                viewedBefore: watermark,
                completedAt: alreadyOpened.completedAt
            ) == .opened
        )
        // A task completing 100ms after maxCompleted remains .unseen.
        let newer = done(2502, at: maxCompleted.timeIntervalSince1970 + 0.1)
        #expect(
            CompletedRowState.of(
                opened: false,
                viewed: viewedSet.contains(newer.id),
                baseline: base,
                viewedBefore: watermark,
                completedAt: newer.completedAt
            ) == .unseen
        )
    }

    @Test func evictingPreviouslyViewedIDsDoesNotResurrectThemWhenWatermarkIsSet() {
        let t0 = base.timeIntervalSince1970
        let previouslyViewed = (Int64(1)...1800).map { done($0, at: t0 + Double($0)) }
        let newlyUnseen = (Int64(1801)...2300).map { done($0, at: t0 + Double($0)) }
        let allTasks = previouslyViewed + newlyUnseen

        var viewedOrder = previouslyViewed.map(\.id)
        let unseen = CompletedRowState.unseenTasks(
            in: allTasks,
            opened: [],
            viewed: Set(viewedOrder),
            baseline: base
        )
        #expect(unseen.count == 500)

        // Marking 500 new IDs on top of 1,800 viewed IDs evicts IDs 1...300 from viewedOrder.
        viewedOrder = ViewedTasks.marking(unseen.map(\.id), in: viewedOrder)
        #expect(viewedOrder.count == 2000)
        #expect(viewedOrder.first == 301)

        let maxCompleted = unseen.compactMap(\.completedAt).max()!
        let watermark = Date(timeIntervalSince1970: TimeInterval(Int64(maxCompleted.timeIntervalSince1970)))
        #expect(
            CompletedRowState.unseenCount(
                in: allTasks,
                opened: [],
                viewed: Set(viewedOrder),
                baseline: base,
                viewedBefore: watermark
            ) == 0
        )
    }
}
