import Foundation
import Testing
import ClaudioCore

private func question(_ id: Int64, task: Int64? = nil, status: String = "open", app: String = "claudio") -> Question {
    Question(id: id, sessionId: "s\(id)", taskId: task, machine: "pc", cwd: "/c/\(app)", app: app,
             question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
             attention: "silent", status: status, stale: false, answer: nil,
             createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil)
}

@Test func groupsOpenQuestionsByTaskAndKeepsTasklessSeparate() {
    let tasks = [
        ClaudioTask(id: 10, app: "claudio", title: "Build API", prompt: "p", status: "running"),
        ClaudioTask(id: 20, app: "web", title: "Restyle", prompt: "p", status: "queued"),
    ]
    let open = [question(5, task: 20, app: "web"), question(3), question(2, task: 10), question(4, task: 10), question(1)]
    let s = InboxSections.group(open: open, tasks: tasks)
    #expect(s.taskGroups.map(\.taskId) == [10, 20])
    #expect(s.taskGroups[0].questions.map(\.id) == [2, 4])
    #expect(s.taskGroups[0].title == "Build API")
    #expect(s.taskGroups[0].task?.status == "running")
    #expect(s.taskGroups[1].app == "web")
    #expect(s.taskless.map(\.id) == [1, 3])
}

@Test func tasksWithoutOpenQuestionsAreNotListed() {
    let tasks = [
        ClaudioTask(id: 10, app: "claudio", title: "Has none", prompt: "p", status: "done"),
        ClaudioTask(id: 11, app: "claudio", title: "Only answered", prompt: "p", status: "queued"),
        ClaudioTask(id: 13, app: "claudio", title: "Cancelled", prompt: "p", status: "cancelled"),
    ]
    let s = InboxSections.group(open: [question(1, task: 11, status: "answered")], tasks: tasks)
    #expect(s.needsReview.isEmpty)
    #expect(s.taskGroups.isEmpty)
    #expect(s.taskless.isEmpty)
    #expect(s.running.isEmpty)
    #expect(s.drafts.isEmpty)
    #expect(s.isEmpty)
}

@Test func aTaskMissingFromTheListStillGetsAGroupWithAFallbackTitle() {
    let s = InboxSections.group(open: [question(7, task: 99, app: "notes")], tasks: [])
    #expect(s.taskGroups.count == 1)
    #expect(s.taskGroups[0].task == nil)
    #expect(s.taskGroups[0].title == "Task #99")
    #expect(s.taskGroups[0].app == "notes")
}

@Test func anUntitledTaskFallsBackToItsId() {
    let s = InboxSections.group(open: [question(1, task: 3)], tasks: [ClaudioTask(id: 3, app: "claudio", prompt: "p")])
    #expect(s.taskGroups[0].title == "Task #3")
}

@Test func pathToAQuestionGoesThroughItsTask() {
    let nested = question(4, task: 10)
    #expect(InboxRoute.path(to: nested) == [.task(10), .question(nested)])
    let loose = question(5)
    #expect(InboxRoute.path(to: loose) == [.question(loose)])
    let answered = question(6, task: 10, status: "answered")
    #expect(InboxRoute.path(to: answered) == [.question(answered)])
}

@Test func tasksRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.tasks(base).absoluteString == "http://192.168.1.1:4610/api/tasks")
}

@Test func openQuestionsListInTheInboxAndAnsweredOnesInCompleted() {
    #expect(TasksSubtab.listing(question(1)) == .inbox)
    #expect(TasksSubtab.listing(question(2, task: 5)) == .inbox)
    #expect(TasksSubtab.listing(question(3, status: "answered")) == .completed)
    #expect(TasksSubtab.listing(question(4, task: 5, status: "answered")) == .completed)
}

private func task(_ id: Int64, status: String, created: Double, started: Double? = nil) -> ClaudioTask {
    ClaudioTask(id: id, app: "claudio", title: "T\(id)", prompt: "p", status: status,
                createdAt: Date(timeIntervalSince1970: created),
                startedAt: started.map { Date(timeIntervalSince1970: $0) })
}

@Test func nextRunningKeepsOnlyRunningAndCompletingOldestStartedFirst() {
    let tasks = [
        task(1, status: "running", created: 1, started: 30),
        task(2, status: "queued", created: 1, started: 5),
        task(3, status: "cancelled", created: 1, started: 1),
        task(4, status: "completing", created: 100, started: 10),
        task(5, status: "draft", created: 1, started: 2),
        task(6, status: "done", created: 1, started: 3),
        task(7, status: "needs_review", created: 1, started: 4),
        task(8, status: "on_hold", created: 1, started: 6),
        task(9, status: "running", created: 50, started: 10),
        task(10, status: "running", created: 15, started: nil),
    ]
    // 4 (started 10, id 4), 9 (started 10, id 9), 10 (fallback created 15), 1 (started 30)
    #expect(NextRunningTasks.select(from: tasks).map(\.id) == [4, 9, 10, 1])
}

@Test func nextRunningSkipsExcludedTasksAndDeduplicatesById() {
    let tasks = [
        task(1, status: "running", created: 1, started: 10),
        task(2, status: "running", created: 2, started: 20),
        task(2, status: "running", created: 2, started: 20),
        task(3, status: "completing", created: 3, started: 15),
        task(3, status: "completing", created: 3, started: 15),
    ]
    #expect(NextRunningTasks.select(from: tasks, excluding: [1]).map(\.id) == [3, 2])
    #expect(NextRunningTasks.select(from: []).isEmpty)
}

@Test func groupListsARunningTaskWithOpenQuestionsOnlyInItsTaskGroup() {
    let tasks = [
        task(10, status: "running", created: 1, started: 10),
        task(11, status: "running", created: 2, started: 20),
        task(12, status: "completing", created: 3, started: 15),
        task(13, status: "cancelled", created: 0, started: 1),
        task(14, status: "done", created: 0, started: 2),
        task(15, status: "needs_review", created: 0, started: 3),
    ]
    let s = InboxSections.group(open: [question(1, task: 10)], tasks: tasks)
    #expect(s.taskGroups.map(\.taskId) == [10])
    #expect(s.running.map(\.id) == [12, 11])
    #expect(s.needsReview.map(\.id) == [15])
    #expect(!s.isEmpty)
}

@Test func nextReviewKeepsOnlyNeedsReviewOldestFirstDedupedAndExcluded() {
    let tasks = [
        task(1, status: "needs_review", created: 30),
        task(2, status: "running", created: 1),
        task(3, status: "needs_review", created: 10),
        task(3, status: "needs_review", created: 10),
        task(4, status: "done", created: 2),
        task(5, status: "needs_review", created: 10),
        task(6, status: "needs_review", created: 5),
    ]
    #expect(NextReviewTasks.select(from: tasks).map(\.id) == [6, 3, 5, 1])
    #expect(NextReviewTasks.select(from: tasks, excluding: [6]).map(\.id) == [3, 5, 1])
    #expect(NextReviewTasks.select(from: []).isEmpty)
}

@Test func sectionsWithOnlyNeedsReviewAreNotEmptyAndAReviewTaskWithQuestionsStaysInItsGroup() {
    let only = InboxSections.group(open: [], tasks: [task(1, status: "needs_review", created: 1)])
    #expect(only.needsReview.map(\.id) == [1])
    #expect(!only.isEmpty)
    let grouped = InboxSections.group(open: [question(1, task: 1)], tasks: [task(1, status: "needs_review", created: 1)])
    #expect(grouped.needsReview.isEmpty)
    #expect(grouped.taskGroups.map(\.taskId) == [1])
}

@Test func sectionsWithOnlyRunningAreNotEmpty() {
    let onlyRunning = InboxSections.group(open: [], tasks: [task(1, status: "running", created: 1, started: 5)])
    #expect(onlyRunning.running.map(\.id) == [1])
    #expect(onlyRunning.taskGroups.isEmpty)
    #expect(onlyRunning.taskless.isEmpty)
    #expect(onlyRunning.drafts.isEmpty)
    #expect(!onlyRunning.isEmpty)
}

@Test func nextDraftsKeepOnlyDraftTasksOldestFirst() {
    let tasks = [
        task(1, status: "draft", created: 30),
        task(2, status: "queued", created: 5),
        task(3, status: "cancelled", created: 1),
        task(4, status: "draft", created: 10),
        task(5, status: "running", created: 2),
        task(6, status: "done", created: 3),
        task(7, status: "draft", created: 10),
    ]
    #expect(NextDraftTasks.select(from: tasks).map(\.id) == [4, 7, 1])
}

@Test func groupingFollowsTheServersDisplayStatus() {
    let tasks = [
        ClaudioTask(id: 1, app: "a", prompt: "p", status: "draft"),
        ClaudioTask(id: 2, app: "a", prompt: "p", status: "on_hold", prevStatus: "draft", displayStatus: "draft"),
        ClaudioTask(id: 3, app: "a", prompt: "p", status: "on_hold", prevStatus: "queued", displayStatus: "queued"),
    ]
    #expect(NextDraftTasks.select(from: tasks).map(\.id) == [1, 2])
}

@Test func queuedKeepsQueuedTasksAlsoWhileHeldForAnEdit() {
    let tasks = [
        task(1, status: "draft", created: 1),
        task(2, status: "queued", created: 2),
        ClaudioTask(id: 3, app: "a", prompt: "p", status: "on_hold", prevStatus: "queued", displayStatus: "queued"),
        ClaudioTask(id: 4, app: "a", prompt: "p", status: "on_hold", prevStatus: "draft", displayStatus: "draft"),
        task(5, status: "running", created: 3),
        task(6, status: "needs_review", created: 4),
        task(7, status: "done", created: 5),
        task(8, status: "cancelled", created: 6),
        task(2, status: "queued", created: 2),
    ]
    #expect(QueuedTasks.select(from: tasks).map(\.id) == [2, 3])
    #expect(QueuedTasks.select(from: []).isEmpty)
}

@Test func queuedListsTheHighestPriorityFirstThenTheOldest() {
    func queued(_ id: Int64, priority: Int = 0) -> ClaudioTask {
        ClaudioTask(id: id, app: "a", prompt: "p", status: "queued", priority: priority)
    }
    let tasks = [queued(4, priority: -1), queued(3), queued(5, priority: 2), queued(1)]
    #expect(QueuedTasks.select(from: tasks).map(\.id) == [5, 1, 3, 4])
}

@Test func aDraggedOrderShowsAtOnceWithNewTasksAfterIt() {
    let tasks = [1, 2, 3, 4].map { ClaudioTask(id: $0, app: "a", prompt: "p", status: $0 == 2 ? "running" : "queued") }
    // 2 started to run meanwhile and 9 is gone; 4 was queued after the drag.
    #expect(QueuedTasks.select(from: tasks, order: [9, 3, 2, 1]).map(\.id) == [3, 1, 4])
    #expect(QueuedTasks.select(from: tasks, order: nil).map(\.id) == [1, 3, 4])
}

@Test func movingQueuedRowsGivesTheNewOrder() {
    let tasks = [1, 2, 3, 4].map { ClaudioTask(id: $0, app: "a", prompt: "p", status: "queued") }
    func order(_ source: IndexSet, _ destination: Int) -> [Int64]? {
        QueuedTasks.order(of: tasks, moving: source, to: destination)
    }
    #expect(order([3], 0) == [4, 1, 2, 3])
    #expect(order([0], 4) == [2, 3, 4, 1])
    #expect(order([0], 2) == [2, 1, 3, 4])
    #expect(order([0, 2], 4) == [2, 4, 1, 3])
    // Dropped where it was, or offsets of another list.
    #expect(order([1], 1) == nil)
    #expect(order([1], 2) == nil)
    #expect(order([], 0) == nil)
    #expect(order([4], 0) == nil)
    #expect(order([0], 5) == nil)
}

@Test func queuedTasksAreNeitherListedNorCountedInTheInbox() {
    let s = InboxSections.group(open: [], tasks: [task(1, status: "queued", created: 1)])
    #expect(s.isEmpty)
    #expect(s.itemCount == 0)
}

@Test func tasksListWhereTheirStatusPutsThem() {
    #expect(TasksSubtab.listing(task(1, status: "done", created: 1)) == .completed)
    #expect(TasksSubtab.listing(task(1, status: "queued", created: 1)) == .queued)
    for status in ["draft", "running", "completing", "needs_review"] {
        #expect(TasksSubtab.listing(task(1, status: status, created: 1)) == .inbox)
    }
    let held = ClaudioTask(id: 3, app: "a", prompt: "p", status: "on_hold", prevStatus: "queued", displayStatus: "queued")
    #expect(TasksSubtab.listing(held) == .queued)
}

@Test func priorityDecodesAndDefaultsToZero() throws {
    let with = #"{"id":1,"app":"a","prompt":"p","status":"queued","created_at":"2026-12-27T10:00:00Z","priority":3}"#
    let without = with.replacingOccurrences(of: #","priority":3"#, with: "")
    #expect(try JSON.decoder.decode(ClaudioTask.self, from: Data(with.utf8)).priority == 3)
    #expect(try JSON.decoder.decode(ClaudioTask.self, from: Data(without.utf8)).priority == 0)
}

@Test func nextDraftsSkipTasksAlreadyGroupedUnderOpenQuestions() {
    let tasks = [task(1, status: "draft", created: 1), task(2, status: "draft", created: 2)]
    #expect(NextDraftTasks.select(from: tasks, excluding: [1]).map(\.id) == [2])
    #expect(NextDraftTasks.select(from: []).isEmpty)
}

@Test func groupListsADraftWithOpenQuestionsOnlyInItsTaskGroup() {
    let tasks = [
        task(10, status: "draft", created: 1),
        task(11, status: "draft", created: 2),
        task(12, status: "cancelled", created: 0),
    ]
    let s = InboxSections.group(open: [question(1, task: 10)], tasks: tasks)
    #expect(s.taskGroups.map(\.taskId) == [10])
    #expect(s.drafts.map(\.id) == [11])
    #expect(!s.isEmpty)
}

@Test func sectionsWithOnlyDraftsAreNotEmptyAndNoDraftsLeavesTheSectionEmpty() {
    let onlyDrafts = InboxSections.group(open: [], tasks: [task(1, status: "draft", created: 1)])
    #expect(onlyDrafts.drafts.map(\.id) == [1])
    #expect(!onlyDrafts.isEmpty)
    let none = InboxSections.group(open: [], tasks: [task(2, status: "queued", created: 1)])
    #expect(none.drafts.isEmpty)
    #expect(none.isEmpty)
}

@Test func draftDetailRouteIsDistinctFromTaskQuestionsRoute() {
    #expect(InboxRoute.taskDetail(5) != InboxRoute.task(5))
}

@Test func recentlyCompletedSelectsOnlyDoneTasksWithinWindowSortedNewestFirst() {
    let now = Date(timeIntervalSince1970: 1_700_000_000)
    let tasks = [
        ClaudioTask(id: 1, app: "claudio", title: "Older done", prompt: "p", status: "done",
                    completedAt: now.addingTimeInterval(-3600)),
        ClaudioTask(id: 2, app: "claudio", title: "Newest done", prompt: "p", status: "done",
                    completedAt: now.addingTimeInterval(-60)),
        ClaudioTask(id: 3, app: "claudio", title: "Still running", prompt: "p", status: "running",
                    completedAt: now.addingTimeInterval(-30)),
        ClaudioTask(id: 4, app: "claudio", title: "Needs review", prompt: "p", status: "needs_review",
                    completedAt: now.addingTimeInterval(-30)),
        ClaudioTask(id: 5, app: "claudio", title: "Done without date", prompt: "p", status: "done",
                    completedAt: nil),
        ClaudioTask(id: 6, app: "claudio", title: "Too old", prompt: "p", status: "done",
                    completedAt: now.addingTimeInterval(-(7 * 24 * 60 * 60 + 1))),
        ClaudioTask(id: 7, app: "claudio", title: "Exactly at cutoff", prompt: "p", status: "done",
                    completedAt: now.addingTimeInterval(-(7 * 24 * 60 * 60))),
    ]
    let recent = RecentlyCompletedTasks.select(from: tasks, now: now)
    #expect(recent.map(\.id) == [2, 1, 7])
}

@Test func recentlyCompletedCapsAtLimitAndBreaksTiesByIdDescending() {
    let now = Date(timeIntervalSince1970: 1_700_000_000)
    let tasks = (1...15).map { i in
        ClaudioTask(
            id: Int64(i),
            app: "claudio",
            title: "Task \(i)",
            prompt: "p",
            status: "done",
            completedAt: now.addingTimeInterval(-Double(15 - i) * 60)
        )
    }
    let recent = RecentlyCompletedTasks.select(from: tasks, now: now)
    #expect(recent.count == 10)
    #expect(recent.map(\.id) == [15, 14, 13, 12, 11, 10, 9, 8, 7, 6])

    let tied = [
        ClaudioTask(id: 3, app: "claudio", title: "A", prompt: "p", status: "done", completedAt: now),
        ClaudioTask(id: 9, app: "claudio", title: "B", prompt: "p", status: "done", completedAt: now),
    ]
    #expect(RecentlyCompletedTasks.select(from: tied, now: now).map(\.id) == [9, 3])
    #expect(RecentlyCompletedTasks.select(from: tied, now: now, limit: 0).isEmpty)
}

@Test func itemCountIsZeroForAnEmptyInbox() {
    let s = InboxSections.group(open: [], tasks: [task(1, status: "done", created: 1)])
    #expect(s.itemCount == 0)
}

@Test func itemCountCountsEachSection() {
    let tasks = [
        task(1, status: "needs_review", created: 1),
        task(2, status: "queued", created: 2),
        task(3, status: "running", created: 3, started: 3),
        task(4, status: "completing", created: 4, started: 4),
        task(5, status: "draft", created: 5),
        task(6, status: "done", created: 6),
    ]
    // Task 2 has two open questions: one row. Questions 12 and 13 have no task: two rows.
    let open = [question(10, task: 2), question(11, task: 2), question(12), question(13)]
    let s = InboxSections.group(open: open, tasks: tasks)
    #expect(s.needsReview.count == 1)
    #expect(s.taskGroups.count == 1)
    #expect(s.taskless.count == 2)
    #expect(s.running.count == 2)
    #expect(s.drafts.count == 1)
    #expect(s.itemCount == 7)
    #expect(InboxSections(needsReview: [tasks[0]], taskGroups: [], taskless: []).itemCount == 1)
    #expect(InboxSections(taskGroups: [], taskless: [question(1)]).itemCount == 1)
    #expect(InboxSections(taskGroups: [], taskless: [], running: [tasks[2]]).itemCount == 1)
    #expect(InboxSections(taskGroups: [], taskless: [], drafts: [tasks[4]]).itemCount == 1)
}

@Test func itemCountCountsARunningTaskWithOpenQuestionsOnce() {
    let running = task(1, status: "running", created: 1, started: 1)
    let s = InboxSections.group(open: [question(5, task: 1), question(6, task: 1)], tasks: [running])
    #expect(s.itemCount == 1)
    // Even when a task is listed in two sections, it counts once.
    let both = InboxSections(
        taskGroups: [InboxTaskGroup(taskId: 1, task: running, questions: [question(5, task: 1)])],
        taskless: [],
        running: [running]
    )
    #expect(both.itemCount == 1)
}

@Test func tasklessSectionIsTitledQuestionsWhenItStandsAlone() {
    #expect(InboxSections.tasklessTitle(hasTaskGroups: false) == "Questions")
}

@Test func tasklessSectionIsTitledOtherQuestionsBelowTasks() {
    #expect(InboxSections.tasklessTitle(hasTaskGroups: true) == "Other questions")
}
