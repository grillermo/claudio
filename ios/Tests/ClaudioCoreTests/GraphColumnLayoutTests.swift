import Foundation
import Testing
import ClaudioCore

private let base = Date(timeIntervalSince1970: 1_700_000_000)

private func task(_ id: Int64, project: Int64? = nil, status: String = "queued", minute: Double? = nil) -> GraphNode {
    GraphNode(kind: "task", id: id, task: ClaudioTask(
        id: id, app: "claudio", projectId: project, title: "T\(id)", prompt: "p", status: status,
        createdAt: base.addingTimeInterval((minute ?? Double(id)) * 60)))
}

private func question(_ id: Int64, status: String = "open") -> GraphNode {
    GraphNode(kind: "question", id: id, question: Question(
        id: id, sessionId: "s", machine: "pc", cwd: "/c/claudio", app: "claudio",
        question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
        attention: "silent", status: status, stale: false, answer: nil,
        createdAt: base.addingTimeInterval(Double(id) * 60), answeredAt: nil))
}

private func dep(_ id: Int64, _ from: GraphNode, _ to: GraphNode, source: String = "user") -> GraphEdge {
    GraphEdge(id: id, fromKind: from.kind, fromId: from.id, toKind: to.kind, toId: to.id, source: source)
}

private func keysTopToBottom(_ layout: GraphLayout) -> [String] {
    layout.nodes.sorted { $0.frame.minY < $1.frame.minY }.map(\.node.nodeKey)
}

/// Projects 1 (tasks 1, 3) and 2 (tasks 2, 4), interleaved by id and creation, a loose task 5
/// and a question 6. Task 4 depends on task 3, task 3 on task 1, task 5 on question 6.
private func mixedGraph() -> AppGraph {
    let t1 = task(1, project: 1), t2 = task(2, project: 2), t3 = task(3, project: 1)
    let t4 = task(4, project: 2), t5 = task(5), q6 = question(6)
    return AppGraph(
        app: "claudio",
        projects: [Project(id: 1, app: "claudio", title: "P1"), Project(id: 2, app: "claudio", title: "P2")],
        nodes: [t5, t4, q6, t3, t2, t1],
        edges: [dep(1, t1, t3), dep(2, t3, t4), dep(3, q6, t5), dep(4, t2, t4)]
    )
}

@Test func columnIsTheDefaultMode() {
    #expect(GraphLayoutMode.defaultMode == .column)
    #expect(GraphLayoutMode.userDefaultsKey == "graphLayoutMode")
    #expect(GraphLayoutMode(rawValue: "branching") == .branching)
}

@Test func columnPutsEveryNodeOnTheSameCenterX() throws {
    let layout = try GraphLayout.compute(for: mixedGraph(), mode: .column)
    #expect(layout.nodes.count == 6)
    let xs = Set(layout.nodes.map(\.center.x))
    #expect(xs.count == 1)
    // Stacked without overlap, and the canvas holds them.
    let frames = layout.nodes.map(\.frame).sorted { $0.minY < $1.minY }
    for (upper, lower) in zip(frames, frames.dropFirst()) {
        #expect(upper.maxY < lower.minY)
    }
    #expect(layout.size.height >= frames.last!.maxY)
    #expect(layout.size.width >= frames.last!.maxX)
}

@Test func columnRespectsTopologicalOrder() throws {
    let graph = mixedGraph()
    let layout = try GraphLayout.compute(for: graph, mode: .column)
    let y = Dictionary(uniqueKeysWithValues: layout.nodes.map { ($0.node.nodeKey, $0.center.y) })
    for edge in graph.edges {
        #expect(try #require(y[edge.fromKey]) < (try #require(y[edge.toKey])), "\(edge.edgeKey)")
    }
}

@Test func columnKeepsProjectMembersContiguous() throws {
    let layout = try GraphLayout.compute(for: mixedGraph(), mode: .column)
    #expect(keysTopToBottom(layout) == ["task:1", "task:3", "task:2", "task:4", "question:6", "task:5"])
    // Each cluster box holds its own tasks and no other node.
    #expect(layout.clusters.count == 2)
    for cluster in layout.clusters {
        for node in layout.nodes {
            let inside = cluster.frame.contains(node.center)
            #expect(inside == cluster.memberKeys.contains(node.node.nodeKey), "\(node.node.nodeKey) in \(cluster.id)")
        }
    }
    let p1 = try #require(layout.clusters.first { $0.id == 1 })
    let p2 = try #require(layout.clusters.first { $0.id == 2 })
    #expect(p1.frame.maxY < p2.frame.minY)
    #expect(p1.frame.minY >= 0)
}

@Test func columnSplitsAProjectOnlyWhenItMust() throws {
    // Project 1 has tasks 1 -> 3, but task 3 also waits on loose task 2, which waits on task 1.
    let t1 = task(1, project: 1), t2 = task(2), t3 = task(3, project: 1), t4 = task(4, project: 1)
    let graph = AppGraph(
        app: "claudio",
        projects: [Project(id: 1, app: "claudio", title: "P1")],
        nodes: [t1, t2, t3, t4],
        edges: [dep(1, t1, t2), dep(2, t2, t3)]
    )
    let order = keysTopToBottom(GraphLayout.column(for: graph))
    // Topological, and task 4 (ready at once) stays with task 1.
    #expect(order == ["task:1", "task:4", "task:2", "task:3"])
}

@Test func columnEmptyGraph() throws {
    let layout = try GraphLayout.compute(for: AppGraph(app: "empty"), mode: .column)
    #expect(layout.nodes.isEmpty && layout.edges.isEmpty && layout.clusters.isEmpty)
    #expect(layout.size == GraphSize(width: 0, height: 0))
}

@Test func columnSurvivesCyclesAndMissingEdgeEnds() throws {
    let t1 = task(1), t2 = task(2), t3 = task(3, project: 7), t4 = task(4, project: 7)
    let graph = AppGraph(
        app: "claudio",
        projects: [Project(id: 7, app: "claudio", title: "P7")],
        nodes: [t1, t2, t3, t4],
        edges: [
            dep(1, t1, t2), dep(2, t2, t1),       // loose cycle
            dep(3, t3, t4), dep(4, t4, t3),       // cycle inside a project
            dep(5, t2, t3), dep(6, t4, t1),       // cycle across groups
            dep(7, t1, t1),                       // self loop
            GraphEdge(id: 8, fromKind: "task", fromId: 99, toKind: "task", toId: 1, source: "user"),
            GraphEdge(id: 9, fromKind: "task", fromId: 2, toKind: "question", toId: 42, source: "user"),
        ]
    )
    let layout = GraphLayout.column(for: graph)
    #expect(Set(layout.nodes.map(\.node.nodeKey)) == ["task:1", "task:2", "task:3", "task:4"])
    #expect(Set(layout.nodes.map(\.center.x)).count == 1)
    #expect(layout.edges.count == 7)
    #expect(layout.edges.allSatisfy { $0.points.count >= 2 })
    #expect(layout == GraphLayout.column(for: graph))
}

@Test func columnIsDeterministicAcrossInputOrderings() {
    let graph = mixedGraph()
    let reversed = AppGraph(app: graph.app, projects: graph.projects.reversed(),
                            nodes: graph.nodes.reversed(), edges: graph.edges.reversed())
    #expect(GraphLayout.column(for: graph) == GraphLayout.column(for: reversed))
}

@Test func columnEdgesJoinNeighboursAndBowAroundOthers() throws {
    let layout = GraphLayout.column(for: mixedGraph())
    // task:1 -> task:3 are neighbours: a straight vertical line.
    let near = try #require(layout.edges.first { $0.edge.id == 1 })
    #expect(near.points.count == 2)
    #expect(near.points[0].x == near.points[1].x)
    // task:2 -> task:4 are neighbours too; task:3 -> task:4 skips task:2 and bows right.
    let far = try #require(layout.edges.first { $0.edge.id == 2 })
    #expect(far.points.count == 4)
    let columnRight = try #require(layout.nodes.map(\.frame.maxX).max())
    #expect(far.points[1].x > columnRight)
    #expect(layout.size.width > far.points[1].x)
    #expect(layout.edge(near: far.points[1], maxDistance: 4)?.edge.id == 2)
}

@Test func columnKeepsEdgeSatisfaction() {
    let t1 = task(1, status: "done"), t2 = task(2)
    let layout = GraphLayout.column(for: AppGraph(app: "claudio", nodes: [t1, t2], edges: [dep(1, t1, t2)]))
    #expect(layout.edges.first?.satisfied == true)
}

@Test func columnWorksWithTheDoneAndAnsweredFilters() {
    let t1 = task(1, status: "done"), t2 = task(2), q3 = question(3, status: "answered")
    let graph = AppGraph(app: "claudio", nodes: [t1, t2, q3], edges: [dep(1, t1, t2), dep(2, q3, t2)])
    let layout = GraphLayout.column(for: graph.hidingAnsweredQuestions().hidingDoneTasks())
    #expect(layout.nodes.map(\.node.nodeKey) == ["task:2"])
    #expect(layout.edges.isEmpty)
}

@Test func focusOffsetCentersATaskInTheColumn() throws {
    let layout = GraphLayout.column(for: mixedGraph())
    let viewport = GraphSize(width: 390, height: 700)
    let node = try #require(layout.node(forKey: "task:4"))
    for scale in [0.6, 1.0, 1.5] {
        let offset = try #require(GraphViewport.focusOffset(forTask: 4, in: layout, scale: scale, viewport: viewport))
        #expect(abs(node.center.x * scale + offset.x - 195) < 1e-9)
        #expect(abs(node.center.y * scale + offset.y - 350) < 1e-9)
    }
    #expect(GraphViewport.focusOffset(forTask: 404, in: layout, scale: 1, viewport: viewport) == nil)
}
