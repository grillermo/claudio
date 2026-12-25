import Foundation
import Testing
import ClaudioCore

private func done(_ id: Int64, at seconds: Double, app: String = "claudio", project: Int64? = nil, projectTitle: String? = nil) -> ClaudioTask {
    ClaudioTask(id: id, app: app, projectId: project, projectTitle: projectTitle, title: "T\(id)",
                prompt: "p", status: "done", completedAt: Date(timeIntervalSince1970: seconds))
}

private func answered(_ id: Int64, at seconds: Double) -> Question {
    Question(id: id, sessionId: "s\(id)", machine: "pc", cwd: "/c/claudio", app: "claudio",
             question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
             attention: "silent", status: "answered", stale: false, answer: nil,
             createdAt: Date(timeIntervalSince1970: 1), answeredAt: Date(timeIntervalSince1970: seconds))
}

private let names: [Int64: String] = [1: "Alpha", 2: "Beta", 3: "Gamma"]
private func name(_ t: ClaudioTask) -> String? {
    TaskDisplay.projectName(for: t, fallback: t.projectId.flatMap { names[$0] })
}

private func grouped(_ tasks: [ClaudioTask], questions: [Question] = [], hasMore: Bool = false) -> [CompletedSection] {
    let items = CompletedList.items(filter: .all, tasks: tasks.sorted(by: CompletedPaging.isBefore),
                                    tasksHaveMore: hasMore, questions: questions, reviews: [])
    return CompletedGrouping.sections(items, projectName: name)
}

private func ids(_ s: CompletedSection) -> [String] { s.items.map(\.id) }

@Test func groupingStoredSwitchDefaultsToOn() {
    #expect(CompletedGrouping.storageKey == "completedGroupByProject")
    #expect(CompletedGrouping.isOn(stored: nil))
    #expect(CompletedGrouping.isOn(stored: true))
    #expect(!CompletedGrouping.isOn(stored: false))

    let defaults = UserDefaults(suiteName: "CompletedGroupingTests-\(UUID().uuidString)")!
    #expect(CompletedGrouping.isOn(in: defaults))
    defaults.set(false, forKey: CompletedGrouping.storageKey)
    #expect(!CompletedGrouping.isOn(in: defaults))
    defaults.set(true, forKey: CompletedGrouping.storageKey)
    #expect(CompletedGrouping.isOn(in: defaults))
    defaults.set("nonsense", forKey: CompletedGrouping.storageKey)
    #expect(CompletedGrouping.isOn(in: defaults))
}

@Test func groupingAppliesOnlyWithoutSearchToListsWithTasks() {
    #expect(CompletedGrouping.applies(isOn: true, filter: .all, searching: false))
    #expect(CompletedGrouping.applies(isOn: true, filter: .tasks, searching: false))
    #expect(!CompletedGrouping.applies(isOn: true, filter: .all, searching: true))
    #expect(!CompletedGrouping.applies(isOn: false, filter: .all, searching: false))
    #expect(!CompletedGrouping.applies(isOn: true, filter: .questions, searching: false))
    #expect(!CompletedGrouping.applies(isOn: true, filter: .documents, searching: false))
}

@Test func groupsTasksByProjectOrderedByNewestTask() {
    let sections = grouped([
        done(10, at: 100, app: "disk-space-differ", project: 1),
        done(11, at: 90, app: "vvterm", project: 2),
        done(12, at: 80, app: "disk-space-differ", project: 1),
        done(13, at: 70, app: "claudio", project: 3),
        done(14, at: 60, app: "vvterm", project: 2),
    ])
    #expect(sections.map(\.title) == ["disk-space-differ · Alpha", "vvterm · Beta", "claudio · Gamma"])
    #expect(sections.map(\.app) == ["disk-space-differ", "vvterm", "claudio"])
    #expect(sections.map(\.showsAppOnRows) == [false, false, false])
    #expect(sections.map(\.id) == ["project-1", "project-2", "project-3"])
    #expect(ids(sections[0]) == ["task-10", "task-12"])
    #expect(ids(sections[1]) == ["task-11", "task-14"])
    #expect(ids(sections[2]) == ["task-13"])
    #expect(CompletedGrouping.lastTaskID(in: sections) == 13)
}

@Test func tasksWithoutProjectShareNoProjectSection() {
    let sections = grouped([
        done(1, at: 50, app: "vvterm"),
        done(2, at: 40, app: "claudio", project: 1),
        done(3, at: 30, app: "claudio"),
    ])
    #expect(sections.map(\.title) == ["No project", "claudio · Alpha"])
    #expect(sections.map(\.app) == [nil, "claudio"])
    #expect(sections.map(\.showsAppOnRows) == [true, false])
    #expect(sections[0].id == "no-project")
    #expect(ids(sections[0]) == ["task-1", "task-3"])
}

@Test func headerPrefersTaskTitleAndFallsBackToProjectNumber() {
    let sections = grouped([
        done(1, at: 50, project: 9),
        done(2, at: 40, project: 8),
        done(3, at: 30, project: 8, projectTitle: " Delta "),
        done(4, at: 20, project: 1, projectTitle: "Own title"),
    ])
    #expect(sections.map(\.title) == ["claudio · Project #9", "claudio · Delta", "claudio · Own title"])
}

@Test func blankAppOmitsPrefixAndKeepsAppOnRows() {
    let sections = grouped([
        done(1, at: 50, app: "   ", project: 1),
        done(2, at: 40, app: "", project: 2),
        done(3, at: 30, app: "vvterm", project: 2),
    ])
    #expect(sections.map(\.title) == ["Alpha", "vvterm · Beta"])
    #expect(sections.map(\.app) == [nil, "vvterm"])
    #expect(sections.map(\.showsAppOnRows) == [true, false])
}

@Test func singleProjectIsOneSection() {
    let sections = grouped([done(1, at: 30, project: 2), done(2, at: 20, project: 2), done(3, at: 10, project: 2)])
    #expect(sections.count == 1)
    #expect(sections[0].title == "claudio · Beta")
    #expect(sections[0].showsAppOnRows == false)
    #expect(ids(sections[0]) == ["task-1", "task-2", "task-3"])
}

@Test func emptyListHasNoSections() {
    #expect(CompletedGrouping.sections([], projectName: name).isEmpty)
    #expect(CompletedGrouping.lastTaskID(in: []) == nil)
}

@Test func questionsKeepTheirPlaceInHeaderlessSections() {
    let sections = grouped(
        [done(1, at: 100, project: 1), done(2, at: 80, project: 2), done(3, at: 50, project: 1)],
        questions: [answered(7, at: 90), answered(8, at: 85), answered(9, at: 40)]
    )
    #expect(sections.map(\.title) == ["claudio · Alpha", nil, "claudio · Beta", nil])
    #expect(sections.map(\.showsAppOnRows) == [false, true, false, true])
    #expect(ids(sections[0]) == ["task-1", "task-3"])
    #expect(ids(sections[1]) == ["question-7", "question-8"])
    #expect(sections[1].id == "items-question-7")
    #expect(ids(sections[2]) == ["task-2"])
    #expect(ids(sections[3]) == ["question-9"])
    #expect(CompletedGrouping.lastTaskID(in: sections) == 2)
}

@Test func olderPageKeepsExistingSectionOrder() {
    let first = [done(1, at: 100, project: 1), done(2, at: 90, project: 2), done(3, at: 80, project: 3)]
    let before = grouped(first, hasMore: true)
    #expect(before.map(\.id) == ["project-1", "project-2", "project-3"])

    let page2 = [done(4, at: 70, project: 3), done(5, at: 60, project: 1), done(6, at: 50), done(7, at: 40, project: 2)]
    let after = grouped(CompletedPaging.merge(first, with: page2))
    #expect(after.map(\.id) == ["project-1", "project-2", "project-3", "no-project"])
    #expect(ids(after[0]) == ["task-1", "task-5"])
    #expect(ids(after[1]) == ["task-2", "task-7"])
    #expect(ids(after[2]) == ["task-3", "task-4"])
    #expect(ids(after[3]) == ["task-6"])
    #expect(CompletedGrouping.lastTaskID(in: after) == 6)
}

@Test func loadMoreFollowsTheLastShownRowWhenGrouped() {
    var feed = CompletedFeed()
    feed.loaded = true
    feed.tasks = [done(1, at: 100, project: 1), done(2, at: 90, project: 2), done(3, at: 80, project: 1)]
    #expect(CompletedPaging.shouldLoadMore(appeared: 3, feed: feed))
    #expect(!CompletedPaging.shouldLoadMore(appeared: 3, lastRow: 2, feed: feed))
    #expect(CompletedPaging.shouldLoadMore(appeared: 2, lastRow: 2, feed: feed))
}
