import Foundation
import Testing
import ClaudioCore

private func task(_ id: Int64, _ status: String, project: Int64? = nil, waiting: Bool = false) -> GraphNode {
    GraphNode(kind: "task", id: id, task: ClaudioTask(
        id: id, app: "a", projectId: project, title: "T\(id)", prompt: "", status: status,
        waitingForAnswer: waiting, orchestratorNeeded: false
    ))
}

private func question(_ id: Int64, _ status: String = "open") -> GraphNode {
    GraphNode(kind: "question", id: id, question: Question(
        id: id, sessionId: "s", machine: "pc", cwd: "/c/a", app: "a", question: "?", header: "H",
        options: [], multiSelect: false, summary: "", attention: "silent", status: status,
        stale: false, answer: nil, createdAt: .now, answeredAt: nil
    ))
}

private func edge(_ from: String, _ fromID: Int64, _ to: String, _ toID: Int64, _ source: String = "orchestrator") -> GraphEdge {
    GraphEdge(fromKind: from, fromId: fromID, toKind: to, toId: toID, source: source)
}

private func keys(_ g: AppGraph) -> [String] { g.nodes.map(\.nodeKey).sorted() }

@Test func hidingDoneTasksDropsDoneTasksAndTheirEdges() {
    let g = AppGraph(app: "a", nodes: [task(1, "done"), task(2, "queued"), task(3, "running", waiting: true)],
                     edges: [edge("task", 1, "task", 2), edge("task", 2, "task", 3)])
    let f = g.hidingDoneTasks()
    #expect(keys(f) == ["task:2", "task:3"])
    #expect(f.edges.map(\.edgeKey) == [edge("task", 2, "task", 3).edgeKey])
}

@Test func hidingDoneTasksKeepsQuestionsOfVisibleTasksAndLooseOnes() {
    let g = AppGraph(app: "a",
                     nodes: [task(1, "done"), task(2, "running"), question(10), question(11), question(12), question(13)],
                     edges: [
                        edge("task", 1, "question", 10, "asked_by"), // only a done task: hidden
                        edge("task", 2, "question", 11, "asked_by"), // visible task: kept
                        edge("task", 1, "question", 12, "asked_by"), // done and visible: kept
                        edge("question", 12, "task", 2),
                     ]) // question 13 has no task: kept
    let f = g.hidingDoneTasks()
    #expect(keys(f) == ["question:11", "question:12", "question:13", "task:2"])
    #expect(f.edges.count == 2)
}

@Test func hidingDoneTasksDropsProjectsWithNoVisibleTask() {
    let g = AppGraph(app: "a",
                     projects: [Project(id: 1, app: "a", title: "Done one"), Project(id: 2, app: "a", title: "Live")],
                     nodes: [task(1, "done", project: 1), task(2, "done", project: 2), task(3, "draft", project: 2)])
    let f = g.hidingDoneTasks()
    #expect(f.projects.map(\.id) == [2])
    #expect(keys(f) == ["task:2", "task:3"])
}

@Test func hidingDoneTasksKeepsTheDoneTasksOfAClusterWithAnUnfinishedTask() {
    let g = AppGraph(app: "a",
                     projects: [Project(id: 1, app: "a", title: "Live")],
                     nodes: [task(1, "done", project: 1), task(2, "done", project: 1), task(3, "queued", project: 1)],
                     edges: [edge("task", 1, "task", 2), edge("task", 2, "task", 3)])
    let f = g.hidingDoneTasks()
    #expect(keys(f) == ["task:1", "task:2", "task:3"])
    #expect(f.projects.map(\.id) == [1])
    #expect(f.edges.map(\.edgeKey) == g.edges.map(\.edgeKey))
}

@Test func hidingDoneTasksHidesAFullyDoneClusterAndDoneTasksWithoutAProject() {
    let g = AppGraph(app: "a",
                     projects: [Project(id: 1, app: "a", title: "Done"), Project(id: 2, app: "a", title: "Live")],
                     nodes: [task(1, "done", project: 1), task(2, "done", project: 1), task(3, "done"),
                             task(4, "done", project: 2), task(5, "running", project: 2)],
                     edges: [edge("task", 1, "task", 2), edge("task", 3, "task", 5), edge("task", 4, "task", 5)])
    let f = g.hidingDoneTasks()
    #expect(keys(f) == ["task:4", "task:5"])
    #expect(f.projects.map(\.id) == [2])
    #expect(f.edges.map(\.edgeKey) == [edge("task", 4, "task", 5).edgeKey])
}

@Test func hidingDoneTasksDoesNotCountCancelledTasksAsUnfinished() {
    let g = AppGraph(app: "a",
                     projects: [Project(id: 1, app: "a", title: "P")],
                     nodes: [task(1, "done", project: 1), task(2, "cancelled", project: 1)],
                     edges: [edge("task", 1, "task", 2)])
    let f = g.hidingDoneTasks()
    #expect(keys(f) == ["task:2"])
    #expect(f.edges.isEmpty)
}

@Test func hidingDoneTasksIgnoresUnfinishedTasksOfOtherProjectsAndLooseOnes() {
    // An unfinished task with no project, or in another project, keeps no done task alive;
    // a project with no task at all is dropped.
    let g = AppGraph(app: "a",
                     projects: [Project(id: 1, app: "a", title: "Done"), Project(id: 2, app: "a", title: "Live"),
                                Project(id: 3, app: "a", title: "Empty")],
                     nodes: [task(1, "done", project: 1), task(2, "queued", project: 2), task(3, "draft")])
    let f = g.hidingDoneTasks()
    #expect(keys(f) == ["task:2", "task:3"])
    #expect(f.projects.map(\.id) == [2])
}

@Test func hidingDoneTasksKeepsQuestionsOfDoneTasksKeptByTheirCluster() {
    let g = AppGraph(app: "a",
                     nodes: [task(1, "done", project: 1), task(2, "queued", project: 1), question(10)],
                     edges: [edge("task", 1, "question", 10, "asked_by")])
    let f = g.hidingDoneTasks()
    #expect(keys(f) == ["question:10", "task:1", "task:2"])
    #expect(f.edges.count == 1)
}

@Test func hidingDoneTasksKeepsTheDoneOriginatorOfALiveFollowUp() {
    var followUp = edge("task", 1, "task", 2, "user")
    followUp.reason = "Follow-up to task #1"
    var finished = edge("task", 3, "task", 4, "user")
    finished.reason = "Follow-up to task #3"
    let g = AppGraph(app: "a",
                     nodes: [task(1, "done"), task(2, "queued"), task(3, "done"), task(4, "done"), task(5, "done")],
                     edges: [followUp, finished, edge("task", 5, "task", 2)]) // 5 is a plain dependency
    let f = g.hidingDoneTasks()
    #expect(keys(f) == ["task:1", "task:2"])
    #expect(f.edges.map(\.edgeKey) == [followUp.edgeKey])
}

@Test func hidingDoneTasksLeavesAGraphWithoutDoneTasksAlone() {
    let g = AppGraph(app: "a", projects: [Project(id: 1, app: "a", title: "P")],
                     nodes: [task(1, "queued", project: 1), question(5)], edges: [edge("question", 5, "task", 1)])
    #expect(g.hidingDoneTasks() == g)
}

@Test func hidingAnsweredQuestionsDropsThemAndTheirEdges() {
    let g = AppGraph(app: "a",
                     nodes: [task(1, "running"), question(10, "answered"), question(11)],
                     edges: [edge("task", 1, "question", 10, "asked_by"), edge("task", 1, "question", 11, "asked_by")])
    let f = g.hidingAnsweredQuestions()
    #expect(keys(f) == ["question:11", "task:1"])
    #expect(f.edges.map(\.edgeKey) == [edge("task", 1, "question", 11, "asked_by").edgeKey])
}

@Test func hidingAnsweredQuestionsLeavesAGraphWithOnlyOpenOnesAlone() {
    let g = AppGraph(app: "a", nodes: [task(1, "queued"), question(5)], edges: [edge("question", 5, "task", 1)])
    #expect(g.hidingAnsweredQuestions() == g)
}

// MARK: isolated(toTask:)

/// Two project clusters joined by an edge, plus loose tasks: 20 → 21 → 22, 23 → 21 and 30 alone.
private let mixed = AppGraph(
    app: "a",
    projects: [Project(id: 1, app: "a", title: "One"), Project(id: 2, app: "a", title: "Two")],
    nodes: [
        task(1, "done", project: 1), task(2, "queued", project: 1), task(3, "cancelled", project: 1),
        task(10, "queued", project: 2),
        task(20, "done"), task(21, "running"), task(22, "queued"), task(23, "done"), task(30, "done"),
    ],
    edges: [
        edge("task", 1, "task", 2), edge("task", 2, "task", 10),
        edge("task", 20, "task", 21), edge("task", 21, "task", 22), edge("task", 23, "task", 21),
    ]
)

@Test func isolatingAProjectTaskKeepsOnlyItsClusterWithDoneTasks() throws {
    for id in [Int64(1), 2, 3] {
        let g = try #require(mixed.isolated(toTask: id))
        #expect(keys(g) == ["task:1", "task:2", "task:3"])
        #expect(g.projects.map(\.id) == [1])
        #expect(g.edges.map(\.edgeKey) == [edge("task", 1, "task", 2).edgeKey])
    }
}

@Test func isolatingAFinishedProjectKeepsItsDoneTasks() throws {
    let g = AppGraph(app: "a", projects: [Project(id: 1, app: "a", title: "Done")],
                     nodes: [task(1, "done", project: 1), task(2, "done", project: 1), task(3, "queued")])
    #expect(keys(g.hidingDoneTasks()) == ["task:3"])
    #expect(keys(try #require(g.isolated(toTask: 1))) == ["task:1", "task:2"])
}

@Test func isolatingATaskWithoutProjectKeepsItsConnectedTasksBothWays() throws {
    for id in [Int64(20), 21, 22, 23] {
        let g = try #require(mixed.isolated(toTask: id))
        #expect(keys(g) == ["task:20", "task:21", "task:22", "task:23"])
        #expect(g.edges.count == 3)
        #expect(g.projects.isEmpty)
    }
}

@Test func isolatingATaskWithNoEdgesKeepsItAlone() throws {
    let g = try #require(mixed.isolated(toTask: 30))
    #expect(keys(g) == ["task:30"])
    #expect(g.edges.isEmpty)
    #expect(try !GraphLayout.compute(for: g).nodes.isEmpty)
}

@Test func isolatingAnUnknownTaskGivesNoGraph() {
    #expect(mixed.isolated(toTask: 99) == nil)
    #expect(AppGraph(app: "a").isolated(toTask: 1) == nil)
    // A question's id is not a task's.
    #expect(AppGraph(app: "a", nodes: [question(5)]).isolated(toTask: 5) == nil)
}

@Test func isolatingKeepsTheQuestionsOfKeptTasksOnly() throws {
    let g = AppGraph(
        app: "a",
        nodes: [
            task(1, "running", project: 1), task(2, "queued", project: 1), task(3, "running"), task(4, "queued"),
            question(10), question(11), question(12), question(13),
        ],
        edges: [
            edge("task", 1, "question", 10, "asked_by"),
            edge("question", 11, "task", 2), // waited on by a kept task, asked by another
            edge("task", 3, "question", 11, "asked_by"),
            edge("task", 3, "question", 12, "asked_by"),
            edge("question", 12, "task", 4),
        ]
    ) // question 13 has no task
    let project = try #require(g.isolated(toTask: 1))
    #expect(keys(project) == ["question:10", "question:11", "task:1", "task:2"])
    #expect(project.edges.count == 2)
    // Asking a question is no dependency, so it does not join task 4 to task 3.
    #expect(keys(try #require(g.isolated(toTask: 3))) == ["question:11", "question:12", "task:3"])
    #expect(keys(try #require(g.isolated(toTask: 4))) == ["question:12", "task:4"])
}
