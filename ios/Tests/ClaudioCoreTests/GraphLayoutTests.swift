import Foundation
import Testing
import ClaudioCore

private func sampleGraph() -> AppGraph {
    let t1 = ClaudioTask(id: 1, app: "claudio", title: "Backend", prompt: "API", status: "done")
    let t2 = ClaudioTask(id: 2, app: "claudio", title: "Frontend", prompt: "UI", status: "queued")
    let q1 = Question(id: 5, sessionId: "s1", machine: "pc", cwd: "/c/claudio", app: "claudio",
                      question: "Dark mode?", header: "Theme", options: [], multiSelect: false,
                      summary: "", attention: "silent", status: "open", stale: false,
                      answer: nil, createdAt: .now, answeredAt: nil)
    return AppGraph(
        app: "claudio",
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
    let layout = try GraphLayout.compute(for: AppGraph(app: "empty"))
    #expect(layout.nodes.isEmpty && layout.edges.isEmpty)
    #expect(layout.size == GraphSize(width: 0, height: 0))
}

@Test func askedByEdgesAreSatisfiedAndSkippedByHitTest() throws {
    let t1 = ClaudioTask(id: 1, app: "claudio", title: "Backend", prompt: "API", status: "running")
    let q5 = Question(id: 5, sessionId: "s1", machine: "pc", cwd: "/c/claudio", app: "claudio",
                      question: "Dark mode?", header: "Theme", options: [], multiSelect: false,
                      summary: "", attention: "silent", status: "answered", stale: false,
                      answer: nil, createdAt: .now, answeredAt: .now)
    let t2 = ClaudioTask(id: 2, app: "claudio", title: "Frontend", prompt: "UI", status: "queued")
    let graph = AppGraph(
        app: "claudio",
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
    let reversed = AppGraph(
        app: original.app,
        nodes: original.nodes.reversed(),
        edges: original.edges.reversed()
    )
    let a = try GraphLayout.compute(for: original, direction: .topBottom)
    let b = try GraphLayout.compute(for: reversed, direction: .topBottom)
    #expect(a == b)
}

@Test func hitTestReturnsNilWhenFarAndPicksNearestEdge() throws {
    let layout = try GraphLayout.compute(for: sampleGraph(), direction: .topBottom)

    let farAway = GraphPoint(x: layout.size.width + 500, y: layout.size.height + 500)
    #expect(layout.edge(near: farAway, maxDistance: 18) == nil)

    // Pick a point slightly offset from edge 11's midpoint — must select edge 11 over edge 10.
    let eQuestion = try #require(layout.edges.first { $0.edge.id == 11 })
    let nearQ = GraphPoint(
        x: (eQuestion.points[0].x + eQuestion.points[1].x) / 2 + 2,
        y: (eQuestion.points[0].y + eQuestion.points[1].y) / 2
    )
    let hit = layout.edge(near: nearQ, maxDistance: 18)
    #expect(hit?.edge.id == 11)
}

@Test func handlesCyclesSelfLoopsAndDeduplicatesEdges() throws {
    let t1 = ClaudioTask(id: 1, app: "claudio", title: "A", prompt: "A", status: "queued")
    let t2 = ClaudioTask(id: 2, app: "claudio", title: "B", prompt: "B", status: "queued")
    let dupEdge = GraphEdge(id: 20, fromKind: "task", fromId: 1, toKind: "task", toId: 2, source: "user", reason: "first")
    let dupEdgeLatest = GraphEdge(id: 20, fromKind: "task", fromId: 1, toKind: "task", toId: 2, source: "user", reason: "latest")
    let backEdge = GraphEdge(id: 21, fromKind: "task", fromId: 2, toKind: "task", toId: 1, source: "user", reason: "cycle")
    let selfLoop = GraphEdge(id: 22, fromKind: "task", fromId: 1, toKind: "task", toId: 1, source: "user", reason: "self")

    let graph = AppGraph(
        app: "claudio",
        nodes: [
            GraphNode(kind: "task", id: 1, task: t1),
            GraphNode(kind: "task", id: 2, task: t2),
        ],
        edges: [dupEdge, dupEdgeLatest, backEdge, selfLoop]
    )

    let layout = try GraphLayout.compute(for: graph, direction: .topBottom)
    #expect(layout.nodes.count == 2)
    #expect(layout.edges.count == 3)
    #expect(Set(layout.edges.map(\.id)).count == 3)

    let kept = try #require(layout.edges.first { $0.edge.id == 20 })
    #expect(kept.edge.reason == "latest")
    #expect(layout.edges.allSatisfy { $0.points.count >= 2 })

    // Bounding-box invariant: all node frames and edge polyline points (including self-loop)
    // must lie within 0...layout.size.width and 0...layout.size.height.
    for node in layout.nodes {
        #expect(node.frame.minX >= 0 && node.frame.maxX <= layout.size.width)
        #expect(node.frame.minY >= 0 && node.frame.maxY <= layout.size.height)
    }
    for edge in layout.edges {
        for pt in edge.points {
            #expect(pt.x >= 0 && pt.x <= layout.size.width)
            #expect(pt.y >= 0 && pt.y <= layout.size.height)
        }
    }
}

/// Project 3 has tasks 1 -> 2, project 4 has task 3, task 4 has no project, task 6 names a
/// project the graph does not list, and project 5 has no tasks.
private func projectGraph() -> AppGraph {
    let task = { (id: Int64, project: Int64?, kind: String, status: String) in
        GraphNode(kind: "task", id: id, task: ClaudioTask(
            id: id, app: "claudio", projectId: project, kind: kind, title: "T\(id)", prompt: "p", status: status))
    }
    return AppGraph(
        app: "claudio",
        projects: [
            Project(id: 4, app: "claudio", title: "Fixes", status: "draft"),
            Project(id: 3, app: "claudio", title: "M8", status: "active"),
            Project(id: 5, app: "claudio", title: "Nothing yet"),
        ],
        nodes: [
            task(1, 3, "plan", "done"),
            task(2, 3, "execute", "queued"),
            task(3, 4, "task", "draft"),
            task(4, nil, "task", "draft"),
            task(6, 99, "task", "draft"),
        ],
        edges: [
            GraphEdge(id: 1, fromKind: "task", fromId: 1, toKind: "task", toId: 2, source: "orchestrator"),
            GraphEdge(id: 2, fromKind: "task", fromId: 2, toKind: "task", toId: 3, source: "user"),
        ]
    )
}

@Test func oneClusterPerProjectWithTasksOnTheGraph() throws {
    let layout = try GraphLayout.compute(for: projectGraph())
    #expect(layout.clusters.map(\.project.id) == [3, 4])
    #expect(layout.clusters[0].memberKeys == ["task:1", "task:2"])
    #expect(layout.clusters[1].memberKeys == ["task:3"])
    #expect(layout.clusters[0].project.title == "M8" && layout.clusters[0].project.status == "active")
    let members = Set(layout.clusters.flatMap(\.memberKeys))
    #expect(!members.contains("task:4") && !members.contains("task:6"))
}

@Test func clusterFrameWrapsItsTasksWithATitleBandOnTop() throws {
    for direction in GraphDirection.allCases {
        let layout = try GraphLayout.compute(for: projectGraph(), direction: direction)
        for cluster in layout.clusters {
            let pad = GraphLayout.clusterPadding
            let frames = try cluster.memberKeys.map { try #require(layout.node(forKey: $0)).frame }
            for f in frames {
                #expect(f.minX - cluster.frame.minX >= pad - 0.001)
                #expect(cluster.frame.maxX - f.maxX >= pad - 0.001)
                #expect(cluster.frame.maxY - f.maxY >= pad - 0.001)
                #expect(f.minY - cluster.titleFrame.maxY >= pad - 0.001)
            }
            #expect(cluster.titleFrame.minY == cluster.frame.minY)
            #expect(cluster.titleFrame.minX == cluster.frame.minX)
            #expect(cluster.titleFrame.width == cluster.frame.width)
            #expect(cluster.titleFrame.height == GraphLayout.clusterTitleHeight)
        }
    }
}

@Test func clustersStayInsideTheLayout() throws {
    for direction in GraphDirection.allCases {
        let layout = try GraphLayout.compute(for: projectGraph(), direction: direction)
        for cluster in layout.clusters {
            #expect(cluster.frame.minX >= 0 && cluster.frame.minY >= 0)
            #expect(cluster.frame.maxX <= layout.size.width && cluster.frame.maxY <= layout.size.height)
        }
    }
}

@Test func graphWithoutProjectTasksHasNoClustersAndKeepsItsMargin() throws {
    var graph = sampleGraph()
    graph.projects = [Project(id: 1, app: "claudio", title: "Unused")]
    let layout = try GraphLayout.compute(for: graph)
    let plain = try GraphLayout.compute(for: sampleGraph())
    #expect(layout.clusters.isEmpty)
    #expect(layout.size == plain.size)
    #expect(layout.nodes.map(\.frame) == plain.nodes.map(\.frame))
}

@Test func clustersAreDeterministicAcrossInputOrderings() throws {
    let original = projectGraph()
    let reversed = AppGraph(
        app: original.app,
        projects: original.projects.reversed(),
        nodes: original.nodes.reversed(),
        edges: original.edges.reversed()
    )
    #expect(try GraphLayout.compute(for: original) == GraphLayout.compute(for: reversed))
}

/// Project 3 owns tasks 1, 2 and 5 (1 -> 2); task 4 has no project. Without compound layout,
/// dagre put task 4 between tasks 1 and 5 in the top rank, inside project 3's cluster.
private func looseTaskBesideProjectGraph() -> AppGraph {
    let task = { (id: Int64, project: Int64?) in
        GraphNode(kind: "task", id: id, task: ClaudioTask(
            id: id, app: "claudio", projectId: project, title: "T\(id)", prompt: "p", status: "draft"))
    }
    return AppGraph(
        app: "claudio",
        projects: [Project(id: 3, app: "claudio", title: "M8")],
        nodes: [task(1, 3), task(2, 3), task(4, nil), task(5, 3)],
        edges: [GraphEdge(id: 1, fromKind: "task", fromId: 1, toKind: "task", toId: 2, source: "user")]
    )
}

/// Projects 10 (tasks 1 -> 2) and 20 (tasks 3 -> 4) share both ranks; loose task 5 feeds tasks
/// 2 and 4, loose task 6 hangs off task 1, and question 7 feeds task 4.
private func twoProjectsSharingRanksGraph() -> AppGraph {
    let task = { (id: Int64, project: Int64?) in
        GraphNode(kind: "task", id: id, task: ClaudioTask(
            id: id, app: "claudio", projectId: project, title: "T\(id)", prompt: "p", status: "draft"))
    }
    let q7 = Question(id: 7, sessionId: "s1", machine: "pc", cwd: "/c/claudio", app: "claudio",
                      question: "Which?", header: "Pick", options: [], multiSelect: false,
                      summary: "", attention: "silent", status: "open", stale: false,
                      answer: nil, createdAt: .now, answeredAt: nil)
    let edge = { (id: Int64, fromKind: String, from: Int64, to: Int64) in
        GraphEdge(id: id, fromKind: fromKind, fromId: from, toKind: "task", toId: to, source: "user")
    }
    return AppGraph(
        app: "claudio",
        projects: [
            Project(id: 10, app: "claudio", title: "Left"),
            Project(id: 20, app: "claudio", title: "Right"),
        ],
        nodes: [task(1, 10), task(2, 10), task(3, 20), task(4, 20), task(5, nil), task(6, nil),
                GraphNode(kind: "question", id: 7, question: q7)],
        edges: [
            edge(1, "task", 1, 2), edge(2, "task", 3, 4), edge(3, "task", 5, 2),
            edge(4, "task", 5, 4), edge(5, "task", 1, 6), edge(6, "question", 7, 4),
        ]
    )
}

private func intersects(_ a: GraphRect, _ b: GraphRect) -> Bool {
    a.minX < b.maxX && b.minX < a.maxX && a.minY < b.maxY && b.minY < a.maxY
}

/// Spacings to lay each graph out with: the defaults, and spacings too tight for the cluster
/// padding and title band, which compute raises.
private let clusterSpacings: [(nodeSep: Double, rankSep: Double)] = [(36, 64), (4, 4)]

/// Compound layout keeps other nodes beside a project's tasks within each rank, so in these
/// graphs, where no project skips a rank, nothing else lands in a cluster's frame.
@Test func outsideNodesMissClustersWhenNoProjectSkipsARank() throws {
    let graphs = [looseTaskBesideProjectGraph(), projectGraph(), twoProjectsSharingRanksGraph()]
    for graph in graphs {
        for direction in GraphDirection.allCases {
            for (nodeSep, rankSep) in clusterSpacings {
                let layout = try GraphLayout.compute(
                    for: graph, direction: direction, nodeSep: nodeSep, rankSep: rankSep)
                #expect(!layout.clusters.isEmpty)
                #expect(layout.nodes.count == graph.nodes.count)
                #expect(layout.edges.count == graph.edges.count)
                for cluster in layout.clusters {
                    let members = Set(cluster.memberKeys)
                    for node in layout.nodes where !members.contains(node.id) {
                        #expect(!intersects(node.frame, cluster.frame),
                                "\(node.id) lies in project \(cluster.project.id)'s cluster (\(direction), \(nodeSep))")
                    }
                }
            }
        }
    }
}

@Test func clustersMissEachOtherWhenNoProjectSkipsARank() throws {
    for graph in [projectGraph(), twoProjectsSharingRanksGraph()] {
        for direction in GraphDirection.allCases {
            for (nodeSep, rankSep) in clusterSpacings {
                let layout = try GraphLayout.compute(
                    for: graph, direction: direction, nodeSep: nodeSep, rankSep: rankSep)
                #expect(layout.clusters.count == 2)
                for (i, a) in layout.clusters.enumerated() {
                    for b in layout.clusters[(i + 1)...] {
                        #expect(!intersects(a.frame, b.frame),
                                "projects \(a.project.id) and \(b.project.id) overlap (\(direction), \(nodeSep))")
                    }
                }
            }
        }
    }
}

/// Project 2 owns tasks 1, 4 and 5 and project 1 owns task 2; task 3 has none. Project 2 skips a
/// rank: task 1 feeds tasks 2 and 3, which both feed tasks 4 and 5. Found by a one-off
/// randomized check.
private func projectSkippingARankGraph() -> AppGraph {
    let task = { (id: Int64, project: Int64?) in
        GraphNode(kind: "task", id: id, task: ClaudioTask(
            id: id, app: "claudio", projectId: project, title: "T\(id)", prompt: "p", status: "draft"))
    }
    let q100 = Question(id: 100, sessionId: "s1", machine: "pc", cwd: "/c/claudio", app: "claudio",
                        question: "Which?", header: "Pick", options: [], multiSelect: false,
                        summary: "", attention: "silent", status: "open", stale: false,
                        answer: nil, createdAt: .now, answeredAt: nil)
    let edge = { (id: Int64, fromKind: String, from: Int64, to: Int64) in
        GraphEdge(id: id, fromKind: fromKind, fromId: from, toKind: "task", toId: to, source: "user")
    }
    return AppGraph(
        app: "claudio",
        projects: [
            Project(id: 1, app: "claudio", title: "One"),
            Project(id: 2, app: "claudio", title: "Two"),
        ],
        nodes: [task(1, 2), task(2, 1), task(3, nil), task(4, 2), task(5, 2),
                GraphNode(kind: "question", id: 100, question: q100)],
        edges: [
            edge(1, "question", 100, 1), edge(2, "task", 1, 2), edge(3, "task", 1, 3),
            edge(4, "task", 2, 4), edge(5, "task", 2, 5), edge(6, "task", 3, 4), edge(7, "task", 3, 5),
        ]
    )
}

/// The known limit of clusters. Compound layout keeps outsiders beside a project's tasks only
/// within each rank, and the project's border columns bend between ranks. Project 2 has no task
/// in the middle rank, so its members' box spans that whole rank and covers task 3 there (top to
/// bottom). The no-intrusion check is therefore not asserted here; the layout must still be
/// complete and the clusters must still list the right tasks.
@Test func projectSkippingARankStillLaysOutEverything() throws {
    let graph = projectSkippingARankGraph()
    for direction in GraphDirection.allCases {
        let layout = try GraphLayout.compute(for: graph, direction: direction)
        #expect(Set(layout.nodes.map(\.id)) == Set(graph.nodes.map(\.nodeKey)))
        #expect(layout.edges.count == graph.edges.count)
        #expect(layout.edges.allSatisfy { $0.points.count >= 2 })
        #expect(layout.clusters.map(\.project.id) == [1, 2])
        #expect(layout.clusters.map(\.memberKeys) == [["task:2"], ["task:1", "task:4", "task:5"]])
    }
}

@Test func taskOfAnUnlistedProjectDrawsNoClusterAndKeepsTheMargin() throws {
    let plainTask = { (project: Int64?) in
        AppGraph(app: "claudio", nodes: [GraphNode(kind: "task", id: 1, task: ClaudioTask(
            id: 1, app: "claudio", projectId: project, title: "T1", prompt: "p", status: "draft"))])
    }
    let unlisted = try GraphLayout.compute(for: plainTask(99))
    let plain = try GraphLayout.compute(for: plainTask(nil))
    #expect(unlisted.clusters.isEmpty)
    #expect(unlisted.size == plain.size)
    #expect(unlisted.nodes.map(\.frame) == plain.nodes.map(\.frame))
}
