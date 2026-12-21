import Foundation
import Testing
import ClaudioCore

private func sampleGraph() -> ProjectGraph {
    let t1 = ClaudioTask(id: 1, project: "claudio", title: "Backend", prompt: "API", status: "done")
    let t2 = ClaudioTask(id: 2, project: "claudio", title: "Frontend", prompt: "UI", status: "queued")
    let q1 = Question(id: 5, sessionId: "s1", machine: "pc", cwd: "/c/claudio", project: "claudio",
                      question: "Dark mode?", header: "Theme", options: [], multiSelect: false,
                      summary: "", attention: "silent", status: "open", stale: false,
                      answer: nil, createdAt: .now, answeredAt: nil)
    return ProjectGraph(
        project: "claudio",
        nodes: [
            GraphNode(kind: "task", id: 1, task: t1),
            GraphNode(kind: "task", id: 2, task: t2),
            GraphNode(kind: "question", id: 5, question: q1),
        ],
        edges: [
            GraphEdge(id: 10, fromKind: "task", fromId: 1, toKind: "task", toId: 2, source: "user", reason: "UI uses API"),
            GraphEdge(id: 11, fromKind: "question", fromId: 5, toKind: "task", toId: 2, source: "orchestrator", reason: "Needs theme"),
        ]
    )
}

@Test func topBottomLayoutPlacesUpstreamAboveDownstream() throws {
    let layout = try GraphLayout.compute(for: sampleGraph(), direction: .topBottom)
    let n1 = try #require(layout.node(forKey: "task:1"))
    let n2 = try #require(layout.node(forKey: "task:2"))
    let q5 = try #require(layout.node(forKey: "question:5"))
    #expect(n1.center.y < n2.center.y)
    #expect(q5.center.y < n2.center.y)
    #expect(layout.size.width > 0 && layout.size.height > 0)
    #expect(layout.edges.count == 2)
    #expect(layout.edges.allSatisfy { $0.points.count >= 2 })
}

@Test func leftRightLayoutPlacesUpstreamLeftOfDownstream() throws {
    let layout = try GraphLayout.compute(for: sampleGraph(), direction: .leftRight)
    let n1 = try #require(layout.node(forKey: "task:1"))
    let n2 = try #require(layout.node(forKey: "task:2"))
    #expect(n1.center.x < n2.center.x)
}

@Test func computesEdgeSatisfactionAndHitTestsEdge() throws {
    let layout = try GraphLayout.compute(for: sampleGraph(), direction: .topBottom)
    let eTask = try #require(layout.edges.first { $0.edge.id == 10 })
    let eQuestion = try #require(layout.edges.first { $0.edge.id == 11 })
    #expect(eTask.satisfied == true)      // task 1 is "done"
    #expect(eQuestion.satisfied == false) // question 5 is "open"

    // Midpoint of first segment of eTask must hit eTask within tolerance.
    let mid = GraphPoint(
        x: (eTask.points[0].x + eTask.points[1].x) / 2,
        y: (eTask.points[0].y + eTask.points[1].y) / 2
    )
    let hit = layout.edge(near: mid, maxDistance: 12)
    #expect(hit?.edge.id == 10)
}

@Test func emptyGraphProducesEmptyLayout() throws {
    let layout = try GraphLayout.compute(for: ProjectGraph(project: "empty"))
    #expect(layout.nodes.isEmpty && layout.edges.isEmpty)
    #expect(layout.size == GraphSize(width: 0, height: 0))
}

@Test func askedByEdgesAreSatisfiedAndSkippedByHitTest() throws {
    let t1 = ClaudioTask(id: 1, project: "claudio", title: "Backend", prompt: "API", status: "running")
    let q5 = Question(id: 5, sessionId: "s1", machine: "pc", cwd: "/c/claudio", project: "claudio",
                      question: "Dark mode?", header: "Theme", options: [], multiSelect: false,
                      summary: "", attention: "silent", status: "answered", stale: false,
                      answer: nil, createdAt: .now, answeredAt: .now)
    let t2 = ClaudioTask(id: 2, project: "claudio", title: "Frontend", prompt: "UI", status: "queued")
    let graph = ProjectGraph(
        project: "claudio",
        nodes: [
            GraphNode(kind: "task", id: 1, task: t1),
            GraphNode(kind: "question", id: 5, question: q5),
            GraphNode(kind: "task", id: 2, task: t2),
        ],
        edges: [
            GraphEdge(id: nil, fromKind: "task", fromId: 1, toKind: "question", toId: 5, source: "asked_by"),
            GraphEdge(id: 12, fromKind: "question", fromId: 5, toKind: "task", toId: 2, source: "user"),
            GraphEdge(id: 99, fromKind: "task", fromId: 999, toKind: "task", toId: 2, source: "user"), // dangling endpoint
        ]
    )

    let layout = try GraphLayout.compute(for: graph, direction: .topBottom)
    #expect(layout.edges.count == 2)

    let askedBy = try #require(layout.edges.first { $0.edge.isAskedBy })
    let answeredQ = try #require(layout.edges.first { $0.edge.id == 12 })
    #expect(askedBy.satisfied == true)
    #expect(answeredQ.satisfied == true)

    let askedMid = GraphPoint(
        x: (askedBy.points[0].x + askedBy.points[1].x) / 2,
        y: (askedBy.points[0].y + askedBy.points[1].y) / 2
    )
    let hit = layout.edge(near: askedMid, maxDistance: 12)
    #expect(hit?.edge.isAskedBy != true)
}

@Test func layoutIsDeterministicAcrossInputOrderings() throws {
    let original = sampleGraph()
    let reversed = ProjectGraph(
        project: original.project,
        nodes: original.nodes.reversed(),
        edges: original.edges.reversed()
    )
    let a = try GraphLayout.compute(for: original, direction: .topBottom)
    let b = try GraphLayout.compute(for: reversed, direction: .topBottom)
    #expect(a == b)
}
