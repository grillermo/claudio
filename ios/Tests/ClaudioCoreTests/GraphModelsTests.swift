import Foundation
import Testing
import ClaudioCore

@Test func decodesAppGraphWithTasksQuestionsAndEdges() throws {
    let json = """
    {
      "app": "claudio",
      "nodes": [
        {
          "kind": "task",
          "id": 10,
          "task": {
            "id": 10, "app": "claudio", "title": "Build API", "prompt": "Add routes",
            "status": "running", "waiting_for_answer": true, "orchestrator_needed": false,
            "runner_machine": "pc", "branch": "claudio/task-10", "tmux_session": "claude-10",
            "created_at": "2026-12-20T12:00:00Z"
          }
        },
        {
          "kind": "question",
          "id": 4,
          "question": {
            "id": 4, "session_id": "s1", "task_id": 10, "machine": "pc", "cwd": "/home/u/c/claudio",
            "app": "claudio", "question": "Light or dark?", "header": "Theme",
            "options": [{"label": "Dark"}], "multi_select": false, "summary": "",
            "attention": "silent", "status": "open", "stale": false,
            "created_at": "2026-12-20T12:01:00Z"
          }
        }
      ],
      "edges": [
        {"id": 0, "from_kind": "task", "from_id": 10, "to_kind": "question", "to_id": 4, "source": "asked_by"},
        {"id": 7, "from_kind": "question", "from_id": 4, "to_kind": "task", "to_id": 11, "source": "orchestrator", "reason": "Needs theme choice"}
      ]
    }
    """
    let g = try JSON.decoder.decode(AppGraph.self, from: Data(json.utf8))
    #expect(g.app == "claudio")
    #expect(g.nodes.count == 2)
    #expect(g.nodes[0].nodeKey == "task:10")
    #expect(g.nodes[0].task?.waitingForAnswer == true)
    #expect(g.nodes[1].nodeKey == "question:4")
    #expect(g.nodes[1].question?.taskId == 10)
    #expect(g.edges.count == 2)
    #expect(g.edges[1].reason == "Needs theme choice")
}

@Test func decodesServerEventForTaskAndDependencyWithoutQuestion() throws {
    let taskEventJSON = """
    {"type":"task.updated","task":{"id":2,"app":"claudio","title":"T2","prompt":"go","status":"queued","waiting_for_answer":false,"orchestrator_needed":false,"created_at":"2026-12-20T12:00:00Z"}}
    """
    let e1 = try JSON.decoder.decode(ServerEvent.self, from: Data(taskEventJSON.utf8))
    #expect(e1.type == "task.updated")
    #expect(e1.question == nil)
    #expect(e1.task?.id == 2)

    let depEventJSON = """
    {"type":"dependency.deleted","dependency":{"id":9,"task_id":2,"dep_kind":"task","dep_id":1,"source":"user","reason":"order","created_at":"2026-12-20T12:00:00Z"}}
    """
    let e2 = try JSON.decoder.decode(ServerEvent.self, from: Data(depEventJSON.utf8))
    #expect(e2.type == "dependency.deleted")
    #expect(e2.dependency?.id == 9)
}

@Test func decodesAppSummary() throws {
    let json = """
    {"app":"claudio","draft":2,"queued":1,"running":1,"waiting_for_answer":1,"needs_review":0,"open_questions":3}
    """
    let summary = try JSON.decoder.decode(AppSummary.self, from: Data(json.utf8))
    #expect(summary.id == "claudio")
    #expect(summary.draft == 2 && summary.openQuestions == 3 && summary.waitingForAnswer == 1)
}

@Test func taskDisplayStatusAndEdgeHelpers() {
    let running = ClaudioTask(id: 1, app: "p", prompt: "do", status: "running", waitingForAnswer: false)
    let waiting = ClaudioTask(id: 2, app: "p", prompt: "do", status: "running", waitingForAnswer: true)
    let queued = ClaudioTask(id: 3, app: "p", prompt: "do", status: "queued", waitingForAnswer: true)
    #expect(running.badgeStatus == "running")
    #expect(waiting.badgeStatus == "waiting")
    #expect(queued.badgeStatus == "queued")

    let asked = GraphEdge(id: nil, fromKind: "task", fromId: 1, toKind: "question", toId: 4, source: "asked_by")
    #expect(asked.fromKey == "task:1")
    #expect(asked.toKey == "question:4")
    #expect(asked.edgeKey == "task:1->question:4#0")
    #expect(asked.isAskedBy)
    #expect(!asked.isOrchestrator)

    let orch = GraphEdge(id: 7, fromKind: "question", fromId: 4, toKind: "task", toId: 2, source: "orchestrator")
    #expect(orch.edgeKey == "question:4->task:2#7")
    #expect(orch.isOrchestrator)
    #expect(!orch.isAskedBy)
}

@Test func encodesRequestDTOsSnakeCase() throws {
    let addDep = AddDependencyRequest(depKind: "question", depId: 4, reason: "answer first")
    let data = try JSON.encoder.encode(addDep)
    let s = String(decoding: data, as: UTF8.self)
    #expect(s.contains("\"dep_kind\":\"question\""))
    #expect(s.contains("\"dep_id\":4"))
    #expect(s.contains("\"source\":\"user\""))
    #expect(s.contains("\"reason\":\"answer first\""))
}

@Test func decodesAskedByEdgeWithOmittedId() throws {
    let json = """
    {"from_kind":"task","from_id":10,"to_kind":"question","to_id":4,"source":"asked_by"}
    """
    let edge = try JSON.decoder.decode(GraphEdge.self, from: Data(json.utf8))
    #expect(edge.id == nil)
    #expect(edge.isAskedBy)
    #expect(!edge.isOrchestrator)
    #expect(edge.edgeKey == "task:10->question:4#0")
    #expect(edge.edgeKey.hasSuffix("#0"))
}

@Test func encodesCreateTaskRequestWithAppKey() throws {
    let data = try JSON.encoder.encode(CreateTaskRequest(app: "claudio", title: "T", prompt: "go"))
    let s = String(decoding: data, as: UTF8.self)
    #expect(s.contains("\"app\":\"claudio\""))
    #expect(!s.contains("project"))
}

/// The server writes both "app" and "project" during M8; the app reads "app" only.
@Test func taskWithoutAppKeyDoesNotDecode() {
    let json = """
    {"id":1,"project":"claudio","title":"T","prompt":"go","status":"queued","waiting_for_answer":false,"orchestrator_needed":false,"created_at":"2026-12-20T12:00:00Z"}
    """
    #expect(throws: DecodingError.self) {
        try JSON.decoder.decode(ClaudioTask.self, from: Data(json.utf8))
    }
}

@Test func decodesProjectsTaskKindsAndPlanPaths() throws {
    let json = """
    {
      "app": "claudio",
      "projects": [
        {"id": 3, "app": "claudio", "title": "M8", "spec_path": "docs/specs/m8.md", "status": "active", "created_at": "2026-12-21T12:00:00Z"},
        {"id": 4, "app": "claudio", "title": "M8 fixes", "status": "draft", "linked_project_id": 3, "created_at": "2026-12-21T13:00:00Z"}
      ],
      "nodes": [
        {"kind": "task", "id": 10, "task": {
          "id": 10, "app": "claudio", "project_id": 3, "kind": "plan", "plan_path": "docs/plans/m8-1.md",
          "title": "Write plan 1", "prompt": "write it", "status": "done",
          "waiting_for_answer": false, "orchestrator_needed": false, "created_at": "2026-12-21T12:00:00Z"}},
        {"kind": "task", "id": 11, "task": {
          "id": 11, "app": "claudio", "kind": "task", "title": "Loose", "prompt": "do it", "status": "draft",
          "waiting_for_answer": false, "orchestrator_needed": false, "created_at": "2026-12-21T12:00:00Z"}}
      ],
      "edges": []
    }
    """
    let g = try JSON.decoder.decode(AppGraph.self, from: Data(json.utf8))
    #expect(g.projects.map(\.id) == [3, 4])
    #expect(g.projects[0].title == "M8" && g.projects[0].status == "active")
    #expect(g.projects[0].specPath == "docs/specs/m8.md" && g.projects[0].linkedProjectId == nil)
    #expect(g.projects[1].specPath == nil && g.projects[1].linkedProjectId == 3)

    let plan = try #require(g.nodes[0].task)
    #expect(plan.projectId == 3)
    #expect(plan.taskKind == .plan)
    #expect(plan.planPath == "docs/plans/m8-1.md")

    let loose = try #require(g.nodes[1].task)
    #expect(loose.projectId == nil && loose.taskKind == .task && loose.planPath == nil)
}

@Test func decodesAnExplainerTask() throws {
    let json = """
    {"id":12,"app":"claudio","kind":"explainer","title":"Explain the picker","prompt":"explain it","status":"queued","created_at":"2026-12-25T12:00:00Z"}
    """
    let task = try JSON.decoder.decode(ClaudioTask.self, from: Data(json.utf8))
    #expect(task.taskKind == .explainer)
}

@Test func graphWithoutProjectsKeyDecodesWithNone() throws {
    let json = """
    {"app":"claudio","nodes":[],"edges":[]}
    """
    let g = try JSON.decoder.decode(AppGraph.self, from: Data(json.utf8))
    #expect(g.projects.isEmpty)
}

@Test func taskKindReadsMissingOrUnknownAsTask() {
    #expect(ClaudioTask(id: 1, app: "a", prompt: "p").taskKind == .task)
    #expect(ClaudioTask(id: 1, app: "a", kind: "deploy", prompt: "p").taskKind == .deploy)
    #expect(ClaudioTask(id: 1, app: "a", kind: "explainer", prompt: "p").taskKind == .explainer)
    #expect(ClaudioTask(id: 1, app: "a", kind: "review", prompt: "p").taskKind == .task)
}

@Test func draftTaskIDsListOnlyTheProjectsDrafts() {
    func task(_ id: Int64, project: Int64?, status: String) -> GraphNode {
        GraphNode(kind: "task", id: id, task: ClaudioTask(
            id: id, app: "claudio", projectId: project, title: "t", prompt: "p", status: status,
            waitingForAnswer: false, orchestratorNeeded: false, createdAt: .now))
    }
    let g = AppGraph(app: "claudio", nodes: [
        task(1, project: 5, status: "draft"),
        task(2, project: 5, status: "queued"),
        task(3, project: 6, status: "draft"),
        task(4, project: nil, status: "draft"),
        task(5, project: 5, status: "draft"),
    ])
    #expect(g.draftTaskIDs(inProject: 5) == [1, 5])
    #expect(g.draftTaskIDs(inProject: 9).isEmpty)
}

@Test func projectApprovedDecodesAndDefaultsToFalse() throws {
    let approved = #"{"id":1,"app":"claudio","title":"M9","status":"active","approved":true,"created_at":"2026-12-21T12:00:00Z"}"#
    let old = #"{"id":2,"app":"claudio","title":"M8","status":"done","created_at":"2026-12-21T12:00:00Z"}"#
    #expect(try JSON.decoder.decode(Project.self, from: Data(approved.utf8)).isApproved)
    #expect(try !JSON.decoder.decode(Project.self, from: Data(old.utf8)).isApproved)
}
