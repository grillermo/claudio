import Foundation
import Testing
import ClaudioCore

private func draft(
    app: String = "claudio", status: String = "draft", project: Int64? = nil, revision: Int64? = 7
) -> ClaudioTask {
    ClaudioTask(id: 4, app: app, projectId: project, title: "t", prompt: "p", status: status,
                orchestratorNeeded: true, displayStatus: status == "on_hold" ? "draft" : status, revision: revision)
}

@Test func theAppChangesOnlyWhileTheTaskIsUnplaced() {
    #expect(TaskAppChange.isOffered(for: draft()))
    #expect(TaskAppChange.isOffered(for: draft(status: "on_hold")))
    #expect(!TaskAppChange.isOffered(for: draft(project: 2)))
    #expect(!TaskAppChange.isOffered(for: draft(status: "queued")))
}

@Test func anAppChangeSendsOnlyTheAppAndTheRevisionOnScreen() throws {
    let request = try #require(TaskAppChange.request(moving: draft(), to: "mema"))
    let json = try #require(try JSONSerialization.jsonObject(with: JSON.encoder.encode(request)) as? [String: Any])
    #expect(Set(json.keys) == ["app", "base_revision"])
    #expect(json["app"] as? String == "mema")
    #expect(json["base_revision"] as? Int == 7)
}

@Test func pickingTheSameAppSendsNothing() {
    #expect(TaskAppChange.request(moving: draft(), to: "claudio") == nil)
}

@Test func anEditOfTheTextNeverSendsTheApp() throws {
    let json = String(decoding: try JSON.encoder.encode(UpdateTaskRequest(title: "x", baseRevision: 1)), as: UTF8.self)
    #expect(!json.contains("app"))
}

/// A server from before the route ignores "app" and answers 200 with the task where it was.
@Test func aReplyStillInTheOldAppIsAnOldServer() {
    #expect(TaskAppChange.wasIgnored(moving: draft(), reply: draft()))
    #expect(!TaskAppChange.wasIgnored(moving: draft(), reply: draft(app: "mema")))
    // The server may spell the app its own way ("new-app" is stored as "New App").
    #expect(!TaskAppChange.wasIgnored(moving: draft(), reply: draft(app: "New App")))
}

@Test func aMovedTaskLeavesItsOldGraphWithItsEdges() {
    func edge(_ from: Int64, _ to: Int64) -> GraphEdge {
        GraphEdge(id: from * 10 + to, fromKind: "task", fromId: from, toKind: "task", toId: to, source: "user")
    }
    let other = GraphNode(kind: "task", id: 1), last = GraphNode(kind: "task", id: 5)
    // A question may have the task's number.
    let question = GraphNode(kind: "question", id: 4)
    let graph = AppGraph(app: "claudio", nodes: [other, GraphNode(kind: "task", id: 4, task: draft()), last, question],
                         edges: [edge(1, 4), edge(4, 5), edge(1, 5)])
    let left = graph.removingTask(4)
    #expect(left.nodes == [other, last, question])
    #expect(left.edges == [edge(1, 5)])
}

@Test func unsavedTextSurvivesAMove() {
    var edit = TaskEdit(draft())
    edit.prompt = "mine"
    let moved = draft(app: "mema", revision: 8)
    edit.follow(moved)
    #expect(edit.prompt == "mine")
    #expect(edit.canSave(over: moved))
    #expect(edit.request(over: moved) == UpdateTaskRequest(prompt: "mine", baseRevision: 8))
}

@Test func theRefusedMoveCarriesTheTaskAsItStands() throws {
    let body = #"{"error":"the app can only change while the task is a draft the orchestrator has not placed yet","status":"queued","permitted":["cancel"],"code":"app_locked","task":{"id":4,"app":"claudio","prompt":"p","status":"queued","created_at":"2026-12-24T12:00:00Z"}}"#
    let refusal = try #require(TransitionRefusal.decode(Data(body.utf8)))
    #expect(refusal.code == "app_locked")
    #expect(try !TaskAppChange.isOffered(for: #require(refusal.task)))
}
