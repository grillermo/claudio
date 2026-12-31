import Foundation
import Testing
import ClaudioCore

private func task(
    id: Int64 = 1,
    app: String = "claudio",
    status: String,
    title: String = "",
    runner: String? = nil,
    branch: String? = nil,
    worktree: String? = nil,
    plan: String? = nil,
    tmux: String? = nil,
    summary: String? = nil,
    error: String? = nil
) -> ClaudioTask {
    ClaudioTask(
        id: id, app: app, planPath: plan, title: title, prompt: "p", status: status,
        runnerMachine: runner, worktreePath: worktree, branch: branch, tmuxSession: tmux,
        summary: summary, error: error
    )
}

private func question(id: Int64, taskId: Int64?, status: String = "open") -> Question {
    Question(id: id, sessionId: "s", taskId: taskId, machine: "pc", cwd: "/c/x", app: "claudio", question: "?",
             header: "H", options: [], multiSelect: false, summary: "", attention: "silent",
             status: status, stale: false, answer: nil, createdAt: .now, answeredAt: nil)
}

@Test func showInGraphIsHiddenWhenOpenedFromTheGraph() {
    let done = task(status: "done")
    #expect(TaskDetailsLayout(task: done, context: .list).showsShowInGraph)
    #expect(!TaskDetailsLayout(task: done, context: .appGraph).showsShowInGraph)
    #expect(!TaskDetailsLayout(task: task(app: " ", status: "done"), context: .list).showsShowInGraph)
}

@Test func dependsOnIsOfferedOnlyOnTheGraph() {
    let queued = task(status: "queued")
    #expect(TaskDetailsLayout(task: queued, context: .appGraph).showsDependsOn)
    #expect(!TaskDetailsLayout(task: queued, context: .list).showsDependsOn)
}

@Test func followUpAndDeleteAreTheSameInEveryContext() {
    for context in [TaskDetailsContext.appGraph, .list] {
        #expect(TaskDetailsLayout(task: task(status: "done"), context: context).showsFollowUp)
        for status in ["draft", "queued", "on_hold", "running", "completing", "needs_review"] {
            #expect(TaskDetailsLayout(task: task(status: status), context: context).showsFollowUp, "status \(status)")
        }
        #expect(!TaskDetailsLayout(task: task(status: "cancelled"), context: context).showsFollowUp)
        #expect(TaskDetailsLayout(task: task(status: "running"), context: context).showsDelete)
        #expect(TaskDetailsLayout(task: task(status: "done"), context: context).showsDelete)
    }
}

@Test func floatingBarShowsWhenEitherFloatingButtonApplies() {
    // Both Show in Graph and Follow-up task.
    let both = TaskDetailsLayout(task: task(status: "done"), context: .list)
    #expect(both.showsShowInGraph)
    #expect(both.showsFollowUp)
    #expect(both.showsFloatingBar)

    // Show in Graph alone (cancelled task opened from a list).
    let graphOnly = TaskDetailsLayout(task: task(status: "cancelled"), context: .list)
    #expect(graphOnly.showsShowInGraph)
    #expect(!graphOnly.showsFollowUp)
    #expect(graphOnly.showsFloatingBar)

    // Follow-up task alone (sheet opened from the app graph).
    let followUpOnly = TaskDetailsLayout(task: task(status: "done"), context: .appGraph)
    #expect(!followUpOnly.showsShowInGraph)
    #expect(followUpOnly.showsFollowUp)
    #expect(followUpOnly.showsFloatingBar)

    // Neither (cancelled task on the app graph, or cancelled task without an app).
    let neitherFromGraph = TaskDetailsLayout(task: task(status: "cancelled"), context: .appGraph)
    #expect(!neitherFromGraph.showsShowInGraph)
    #expect(!neitherFromGraph.showsFollowUp)
    #expect(!neitherFromGraph.showsFloatingBar)

    let neitherNoApp = TaskDetailsLayout(task: task(app: " ", status: "cancelled"), context: .list)
    #expect(!neitherNoApp.showsShowInGraph)
    #expect(!neitherNoApp.showsFollowUp)
    #expect(!neitherNoApp.showsFloatingBar)
}

@Test func runtimeRowsSkipEmptyValues() {
    let t = task(status: "running", runner: "pc", worktree: "/w", plan: " ", tmux: "claudio-1")
    #expect(TaskDetails.runtimeRows(for: t).map(\.field) == [.runner, .model, .worktree, .tmux])
    #expect(TaskDetails.runtimeRows(for: t).last?.value == "claudio-1")
    #expect(TaskDetails.runtimeRows(for: task(status: "draft")).isEmpty)
}

@Test func modelRowPrefersTheObservedModelThenTheRequestedOne() {
    var t = task(status: "running", runner: "pc")
    func model() -> TaskDetailsRow? { TaskDetails.runtimeRows(for: t).first { $0.field == .model } }
    #expect(model()?.label == "Model")
    #expect(model()?.value == "Not known yet")
    t.modelRequested = "opusplan"
    #expect(model()?.value == "opusplan")
    t.modelObserved = "  "
    #expect(model()?.value == "opusplan")
    t.modelObserved = " claude-opus-5-5 "
    #expect(model()?.value == "claude-opus-5-5")
}

@Test func modelRowShowsOnlyWhileTheTaskRuns() {
    for status in ["draft", "queued", "on_hold", "completing", "needs_review", "done", "cancelled"] {
        var t = task(status: status, runner: "pc")
        t.modelRequested = "opus"
        t.modelObserved = "claude-opus-5-5"
        #expect(TaskDetails.runningModel(for: t) == nil, "status \(status)")
        #expect(!TaskDetails.runtimeRows(for: t).contains { $0.field == .model }, "status \(status)")
    }
}

@Test func accountRowShowsWheneverTheAccountIsKnown() {
    for status in ["running", "completing", "needs_review", "done", "cancelled"] {
        var t = task(status: status, runner: "pc")
        func account() -> TaskDetailsRow? { TaskDetails.runtimeRows(for: t).first { $0.field == .account } }
        #expect(account() == nil, "status \(status)")
        t.account = "  "
        #expect(account() == nil, "status \(status)")
        t.account = "ana@example.com"
        #expect(account() == TaskDetailsRow(field: .account, label: "Account", value: "ana@example.com"), "status \(status)")
    }
}

@Test func taskDecodesTheModelFieldsAndWorksWithoutThem() throws {
    let decoder = JSON.decoder
    let base = #""id":1,"app":"a","prompt":"p","status":"running","created_at":"2026-12-24T10:00:00Z""#
    let new = try decoder.decode(ClaudioTask.self, from: Data("{\(base),\"agent\":\"claude\",\"model_requested\":\"opus\",\"model_observed\":\"claude-opus-5-5\",\"account\":\"ana@example.com\"}".utf8))
    #expect(new.agent == "claude")
    #expect(new.modelRequested == "opus")
    #expect(new.modelObserved == "claude-opus-5-5")
    #expect(new.account == "ana@example.com")
    let old = try decoder.decode(ClaudioTask.self, from: Data("{\(base)}".utf8))
    #expect(old.agent == nil)
    #expect(old.modelObserved == nil)
    #expect(old.account == nil)
}

@Test func openInVVTermNeedsARunnerAndASession() {
    #expect(TaskDetailsLayout(task: task(status: "running", runner: "pc", tmux: "claudio-1"), context: .list).showsOpenInVVTerm)
    #expect(!TaskDetailsLayout(task: task(status: "running", tmux: "claudio-1"), context: .list).showsOpenInVVTerm)
}

@Test func openInHerdrNeedsARunnerAndASession() {
    #expect(TaskDetailsLayout(task: task(status: "running", runner: "pc", tmux: "claudio-1"), context: .list).showsOpenInHerdr)
    #expect(!TaskDetailsLayout(task: task(status: "running", tmux: "claudio-1"), context: .list).showsOpenInHerdr)
}

@Test func summaryShowsWhenPresentInAnyStatus() {
    #expect(TaskDetailsLayout(task: task(status: "done", summary: "did it"), context: .list).showsSummary)
    #expect(TaskDetailsLayout(task: task(status: "needs_review", summary: "did it"), context: .appGraph).showsSummary)
    #expect(!TaskDetailsLayout(task: task(status: "done", summary: "  "), context: .list).showsSummary)
}

@Test func timesListCreatedThenStartedAndCompleted() {
    var t = task(status: "draft")
    #expect(TaskDetails.times(for: t).map(\.label) == ["Created"])
    t.startedAt = .now
    t.completedAt = .now
    #expect(TaskDetails.times(for: t).map(\.label) == ["Created", "Started", "Completed"])
}

@Test func navigationTitleFallsBackToTheID() {
    #expect(TaskDetails.navigationTitle(for: task(id: 4, status: "done", title: " Fix it "), id: 4) == "Fix it")
    #expect(TaskDetails.navigationTitle(for: task(id: 4, status: "done"), id: 4) == "Task #4")
    #expect(TaskDetails.navigationTitle(for: nil, id: 9) == "Task #9")
}

@Test func navigationTitleNamesADeployTasksProject() {
    let deploy = ClaudioTask(id: 5, app: "claudio", projectId: 2, kind: "deploy",
                             title: "Integrate, deploy and notify", prompt: "Ship it.")
    #expect(TaskDetails.navigationTitle(for: deploy, id: 5, projectTitle: "Voice input") == "Deploy: Voice input")
    #expect(TaskDetails.navigationTitle(for: deploy, id: 5) == "Integrate, deploy and notify")
}

@Test func taskLookupPrefersTheLiveListThenGraphThenCompleted() {
    let live = task(id: 1, status: "running", title: "live")
    let inGraph = task(id: 1, status: "running", title: "graph")
    let cancelled = task(id: 2, status: "cancelled")
    let done = task(id: 3, status: "done")
    let graph = AppGraph(app: "claudio", nodes: [
        GraphNode(kind: "task", id: 1, task: inGraph),
        GraphNode(kind: "task", id: 2, task: cancelled),
    ])
    #expect(TaskDetails.task(id: 1, tasks: [live], graph: graph, completed: [])?.title == "live")
    #expect(TaskDetails.task(id: 2, tasks: [live], graph: graph, completed: [done]) == cancelled)
    #expect(TaskDetails.task(id: 3, tasks: [live], graph: graph, completed: [done]) == done)
    #expect(TaskDetails.task(id: 4, tasks: [live], graph: nil, completed: [done]) == nil)
}

@Test func openQuestionsAreTheTasksOpenOnesOldestFirst() {
    let questions = [
        question(id: 5, taskId: 1),
        question(id: 2, taskId: 1),
        question(id: 3, taskId: 1, status: "answered"),
        question(id: 4, taskId: 2),
        question(id: 6, taskId: nil),
    ]
    #expect(TaskDetails.openQuestions(forTask: 1, in: questions).map(\.id) == [2, 5])
}

@Test func dependenciesLeaveOutAskedByEdges() {
    let graph = AppGraph(app: "claudio", edges: [
        GraphEdge(id: 1, fromKind: "task", fromId: 2, toKind: "task", toId: 1, source: "user"),
        GraphEdge(id: 2, fromKind: "question", fromId: 9, toKind: "task", toId: 1, source: "asked_by"),
        GraphEdge(id: 3, fromKind: "task", fromId: 1, toKind: "task", toId: 3, source: "orchestrator"),
    ])
    #expect(TaskDetails.dependencies(ofTask: 1, in: graph).compactMap(\.id) == [1])
    #expect(TaskDetails.dependencies(ofTask: 1, in: nil).isEmpty)
}

private let bothSides = AppGraph(app: "claudio", edges: [
    GraphEdge(id: 1, fromKind: "task", fromId: 2, toKind: "task", toId: 1, source: "user"),
    GraphEdge(id: 2, fromKind: "task", fromId: 1, toKind: "task", toId: 3, source: "orchestrator"),
    GraphEdge(id: 3, fromKind: "task", fromId: 1, toKind: "task", toId: 4, source: "user"),
    // Not direct: 5 waits on 3, which waits on 1.
    GraphEdge(id: 4, fromKind: "task", fromId: 3, toKind: "task", toId: 5, source: "user"),
])

@Test func dependentsAreTheTasksWaitingDirectlyOnThisOne() {
    let edges = TaskDetails.dependents(ofTask: 1, in: bothSides)
    #expect(edges.compactMap(\.id) == [2, 3])
    #expect(edges.map(TaskDetails.dependentTaskID(for:)) == [3, 4])
}

@Test func dependentsAndDependenciesDoNotMix() {
    #expect(TaskDetails.dependencies(ofTask: 1, in: bothSides).compactMap(\.id) == [1])
    #expect(TaskDetails.dependents(ofTask: 2, in: bothSides).compactMap(\.id) == [1])
    #expect(TaskDetails.dependents(ofTask: 5, in: bothSides).isEmpty)
}

@Test func dependentsLeaveOutQuestionAndAskedByEdges() {
    let graph = AppGraph(app: "claudio", edges: [
        GraphEdge(fromKind: "task", fromId: 1, toKind: "question", toId: 9, source: "asked_by"),
        GraphEdge(id: 2, fromKind: "task", fromId: 1, toKind: "question", toId: 8, source: "user"),
        // Question 1 shares the task's number but is not the task.
        GraphEdge(id: 3, fromKind: "question", fromId: 1, toKind: "task", toId: 6, source: "user"),
        GraphEdge(id: 4, fromKind: "task", fromId: 1, toKind: "task", toId: 7, source: "asked_by"),
    ])
    #expect(TaskDetails.dependents(ofTask: 1, in: graph).isEmpty)
}

@Test func dependentsAreEmptyWithoutAGraphOrForAnUnknownTask() {
    #expect(TaskDetails.dependents(ofTask: 1, in: nil).isEmpty)
    #expect(TaskDetails.dependents(ofTask: 99, in: bothSides).isEmpty)
}

@Test func onlyTaskDependentsWithAKnownIDOpenATask() {
    let onQuestion = GraphEdge(id: 1, fromKind: "task", fromId: 1, toKind: "question", toId: 9, source: "user")
    let unknownID = GraphEdge(fromKind: "task", fromId: 1, toKind: "task", toId: 0, source: "orchestrator")
    #expect(TaskDetails.dependentTaskID(for: onQuestion) == nil)
    #expect(TaskDetails.dependentTaskID(for: unknownID) == nil)
}

@Test func deleteStopsTheAgentOnlyForALiveSession() {
    #expect(TaskDetails.deleteStopsAgent(task(status: "running", tmux: "claudio-1")))
    #expect(!TaskDetails.deleteStopsAgent(task(status: "done", tmux: "claudio-1")))
    #expect(!TaskDetails.deleteStopsAgent(task(status: "queued")))
}

@Test func onlyTaskDependenciesWithAKnownIDOpenATask() {
    let onTask = GraphEdge(id: 1, fromKind: "task", fromId: 2, toKind: "task", toId: 1, source: "user")
    let onQuestion = GraphEdge(id: 2, fromKind: "question", fromId: 9, toKind: "task", toId: 1, source: "user")
    let unknownID = GraphEdge(id: nil, fromKind: "task", fromId: 0, toKind: "task", toId: 1, source: "orchestrator")
    #expect(TaskDetails.dependencyTaskID(for: onTask) == 2)
    #expect(TaskDetails.dependencyTaskID(for: onQuestion) == nil)
    #expect(TaskDetails.dependencyTaskID(for: unknownID) == nil)
}

@Test func deployTaskDependencyOnItsFeatureOpensTheFeature() {
    // The screenshot case: a deploy task's details list the feature it waits on (an
    // orchestrator edge, removable), and tapping that row opens the feature task.
    let feature = GraphEdge(
        id: 57, fromKind: "task", fromId: 241, toKind: "task", toId: 243,
        source: "orchestrator", reason: "The deploy runs last, after the feature has merged."
    )
    let graph = AppGraph(app: "claudio", nodes: [], edges: [feature])
    let edges = TaskDetails.dependencies(ofTask: 243, in: graph)
    #expect(edges == [feature])
    #expect(edges.map(TaskDetails.dependencyTaskID(for:)) == [241])
}

@Test func layoutRendersExactlyTheActionsItIsGiven() {
    let given = [TaskAction(trigger: "resolve"), TaskAction(trigger: "cancel", style: "destructive")]
    let t = ClaudioTask(id: 1, app: "claudio", prompt: "p", status: "needs_review", actions: given)
    #expect(TaskDetailsLayout(task: t, context: .list).actions == given)
}

@Test func layoutShowsNoActionsForATaskWithNone() {
    let t = ClaudioTask(id: 1, app: "claudio", prompt: "p", status: "draft")
    #expect(TaskDetailsLayout(task: t, context: .list).actions.isEmpty)
}

@Test func layoutIsEditableWhenTheServerSaysHoldable() {
    let yes = ClaudioTask(id: 1, app: "claudio", prompt: "p", status: "on_hold", displayStatus: "queued", holdable: true)
    let no = ClaudioTask(id: 2, app: "claudio", prompt: "p", status: "queued")
    #expect(TaskDetailsLayout(task: yes, context: .list).isEditable)
    #expect(!TaskDetailsLayout(task: no, context: .list).isEditable)
}

@Test func labelsReadStatusesAndTriggersTheSameWay() {
    #expect(TaskStatusText.label("needs_review") == "Needs review")
    #expect(TaskStatusText.label("move_to_draft") == "Move to draft")
    #expect(TaskStatusText.label("retry_merge") == "Retry merge")
    #expect(TaskStatusText.label("approve") == "Approve")
    #expect(TaskStatusText.label("") == "")
}

/// N6: a task cancelled on another device leaves the task list; its own copy is shown.
@Test func aTaskInNoListIsShownFromItsOwnCopy() {
    let cancelled = ClaudioTask(id: 9, app: "a", prompt: "p", status: "cancelled")
    let live = ClaudioTask(id: 9, app: "a", prompt: "p", status: "draft")
    #expect(TaskDetails.task(id: 9, tasks: [], graph: nil, completed: [], loaded: cancelled)?.status == "cancelled")
    #expect(TaskDetails.task(id: 9, tasks: [live], graph: nil, completed: [], loaded: cancelled)?.status == "draft")
}
