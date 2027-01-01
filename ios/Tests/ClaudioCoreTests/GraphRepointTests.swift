import Foundation
import Testing
import ClaudioCore

private func task(_ id: Int64, _ status: String = "queued") -> GraphNode {
    GraphNode(kind: "task", id: id, task: ClaudioTask(
        id: id, app: "claudio", title: "T\(id)", prompt: "p", status: status,
        createdAt: Date(timeIntervalSince1970: Double(id))))
}

private func question(_ id: Int64) -> GraphNode {
    GraphNode(kind: "question", id: id, question: Question(
        id: id, sessionId: "s", machine: "pc", cwd: "/c/claudio", app: "claudio",
        question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
        attention: "silent", status: "open", stale: false, answer: nil,
        createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil))
}

private func dep(_ id: Int64?, _ from: String, _ to: Int64, toKind: String = "task", source: String = "user") -> GraphEdge {
    let parts = from.split(separator: ":")
    return GraphEdge(id: id, fromKind: String(parts[0]), fromId: Int64(parts[1])!, toKind: toKind, toId: to, source: source)
}

/// 1 -> 2 -> 3 -> 4 down the column, and bowed edges 1 -> 3, 1 -> 4 and 2 -> 4. Task 5 is loose,
/// 6 runs and waits on 1, and question 9 is open.
private func sampleGraph() -> AppGraph {
    AppGraph(
        app: "claudio",
        nodes: [task(1), task(2), task(3), task(4), task(5), task(6, "running"), question(9)],
        edges: [
            dep(12, "task:1", 2), dep(23, "task:2", 3), dep(34, "task:3", 4),
            dep(13, "task:1", 3), dep(14, "task:1", 4), dep(24, "task:2", 4),
            dep(16, "task:1", 6), dep(nil, "task:5", 9, toKind: "question", source: "asked_by"),
        ]
    )
}

private func edge(_ id: Int64, in layout: GraphLayout) throws -> PositionedEdge {
    try #require(layout.edges.first { $0.edge.id == id })
}

private func grabbed(_ layout: GraphLayout, _ point: GraphPoint, reach: Double = 22) -> Int64? {
    if case .tip(let edge) = layout.dragHandle(near: point, reach: reach) { return edge.edge.id }
    return nil
}

// MARK: Grabbing

@Test func everyMovableTipCanBeGrabbedAtAnyZoom() throws {
    let layout = GraphLayout.column(for: sampleGraph())
    for id: Int64 in [12, 23, 34, 13, 14, 24] {
        let tip = try #require(try edge(id, in: layout).points.last)
        for scale in [0.4, 1, 2.5] {
            #expect(grabbed(layout, tip, reach: 22 / scale) == id)
        }
    }
}

@Test func tipsOfStartedTasksAndQuestionsCannotBeGrabbed() throws {
    let layout = GraphLayout.column(for: sampleGraph())
    for positioned in layout.edges where positioned.edge.isAskedBy || positioned.edge.toId == 6 {
        let tip = try #require(positioned.points.last)
        #expect(layout.dragHandle(near: tip, reach: 5) == nil)
    }
    #expect(layout.edges.contains { $0.edge.isAskedBy })
}

@Test func theNearestTipWinsWithinReach() throws {
    let layout = GraphLayout.column(for: sampleGraph())
    let card = try #require(layout.node(forKey: "task:4")).frame
    let near = try #require(try edge(24, in: layout).points.last)
    let far = try #require(try edge(14, in: layout).points.last)
    // Both enter the card's right side, apart; the nearer source ends higher.
    #expect(near.x == card.maxX && far.x == card.maxX)
    #expect(far.y - near.y >= 16)
    #expect(grabbed(layout, GraphPoint(x: near.x + 20, y: near.y - 3)) == 24)
    #expect(grabbed(layout, GraphPoint(x: far.x + 20, y: far.y + 3)) == 14)
    #expect(grabbed(layout, GraphPoint(x: card.midX, y: card.minY - 10)) == 34)
    #expect(layout.dragHandle(near: GraphPoint(x: near.x + 23, y: near.y), reach: 22) == nil)
}

@Test func anchorsKeepTheirOwnTarget() throws {
    let layout = GraphLayout.column(for: sampleGraph())
    for anchor in layout.anchors {
        for reach in [22, 22 / 0.4] {
            #expect(layout.dragHandle(near: anchor.position, reach: reach) == .anchor(anchor))
        }
    }
}

@Test func manyTipsStayOnTheCard() throws {
    let graph = AppGraph(
        app: "claudio",
        nodes: (1...12).map { task($0) },
        edges: (1...11).map { (id: Int64) in dep(id, "task:\(id)", 12) }
    )
    let layout = GraphLayout.column(for: graph)
    let card = try #require(layout.node(forKey: "task:12")).frame
    let bowed = layout.edges.filter { $0.points.count == 4 }.compactMap(\.points.last)
    #expect(bowed.count == 10)
    #expect(Set(bowed.map(\.y)).count == 10)
    #expect(bowed.allSatisfy { $0.x == card.maxX && $0.y > card.minY && $0.y < card.maxY })
}

// MARK: Dropping

private func drop(_ id: Int64, from: String, to waiting: Int64, onto target: String?, in graph: AppGraph = sampleGraph()) -> GraphTipDrop? {
    graph.tipDrop(ofEdge: dep(id, from, waiting).edgeKey, onto: target)
}

@Test func droppingOnAnotherTaskRepoints() {
    #expect(drop(12, from: "task:1", to: 2, onto: "task:5")
        == .repoint(dependencyID: 12, taskID: 5, targetKey: "task:5"))
    var graph = sampleGraph()
    graph.edges.append(dep(95, "question:9", 5))
    #expect(drop(95, from: "question:9", to: 5, onto: "task:2", in: graph)
        == .repoint(dependencyID: 95, taskID: 2, targetKey: "task:2"))
}

@Test func droppingOnEmptySpaceDetaches() {
    #expect(drop(12, from: "task:1", to: 2, onto: nil) == .detach(dependencyID: 12))
}

@Test func droppingOnAnInvalidCardChangesNothing() {
    #expect(drop(12, from: "task:1", to: 2, onto: "task:2") == nil) // its own card
    #expect(drop(12, from: "task:1", to: 2, onto: "task:1") == nil) // the upstream node
    #expect(drop(12, from: "task:1", to: 2, onto: "question:9") == nil)
    #expect(drop(12, from: "task:1", to: 2, onto: "task:3") == nil) // 1 -> 3 exists
    #expect(drop(34, from: "task:3", to: 4, onto: "task:1") == nil) // cycle
    #expect(drop(12, from: "task:1", to: 2, onto: "task:6") == nil) // started
    #expect(drop(12, from: "task:1", to: 2, onto: "task:404") == nil)
}

@Test func anEdgeThatCannotMoveDropsNowhere() {
    let graph = sampleGraph()
    for target in [nil, "task:5"] {
        #expect(drop(16, from: "task:1", to: 6, onto: target) == nil) // its task runs
        #expect(drop(77, from: "task:1", to: 2, onto: target) == nil) // gone meanwhile
        let askedBy = graph.edges.first { $0.isAskedBy }
        #expect(graph.tipDrop(ofEdge: askedBy?.edgeKey ?? "", onto: target) == nil)
    }
}

@Test func aDropPointIsACardOrEmptySpaceAwayFromTheTip() throws {
    let graph = sampleGraph()
    let layout = GraphLayout.column(for: graph)
    let positioned = try edge(12, in: layout)
    let tip = try #require(positioned.points.last)
    func drop(_ point: GraphPoint, grabbedAt: GraphPoint? = nil) -> GraphTipDrop? {
        layout.tipDrop(ofEdge: positioned.edge.edgeKey, grabbedAt: grabbedAt ?? tip, at: point, reach: 22, in: graph)
    }
    let loose = try #require(layout.node(forKey: "task:5"))
    #expect(drop(loose.center) == .repoint(dependencyID: 12, taskID: 5, targetKey: "task:5"))
    #expect(drop(try #require(layout.node(forKey: "question:9")).center) == nil)
    #expect(drop(GraphPoint(x: loose.frame.minX - 20, y: loose.frame.midY)) == .detach(dependencyID: 12))
    // A slip just off the card, or just away from where the finger came down, is no detach.
    #expect(drop(GraphPoint(x: tip.x, y: tip.y - 10)) == nil)
    let grabbedAt = GraphPoint(x: tip.x, y: tip.y - 20)
    #expect(drop(GraphPoint(x: tip.x, y: tip.y - 30), grabbedAt: grabbedAt) == nil)
    #expect(layout.tipDrop(ofEdge: "gone", grabbedAt: tip, at: loose.center, reach: 22, in: graph) == nil)
}

@Test func repointRequestEncodesTheTask() throws {
    let data = try JSON.encoder.encode(RepointDependencyRequest(taskId: 7))
    #expect(String(decoding: data, as: UTF8.self) == #"{"task_id":7}"#)
}
