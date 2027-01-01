import Foundation
import Testing
import ClaudioCore

private func task(_ id: Int64, _ status: String = "queued", displayStatus: String? = nil) -> GraphNode {
    GraphNode(kind: "task", id: id, task: ClaudioTask(
        id: id, app: "claudio", title: "T\(id)", prompt: "p", status: status,
        createdAt: Date(timeIntervalSince1970: Double(id)), displayStatus: displayStatus))
}

private func question(_ id: Int64) -> GraphNode {
    GraphNode(kind: "question", id: id, question: Question(
        id: id, sessionId: "s", machine: "pc", cwd: "/c/claudio", app: "claudio",
        question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
        attention: "silent", status: "open", stale: false, answer: nil,
        createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil))
}

private func dep(_ id: Int64, _ from: String, _ to: String, source: String = "user") -> GraphEdge {
    func split(_ key: String) -> (String, Int64) {
        let parts = key.split(separator: ":")
        return (String(parts[0]), Int64(parts[1])!)
    }
    let (fromKind, fromId) = split(from), (toKind, toId) = split(to)
    return GraphEdge(id: id, fromKind: fromKind, fromId: fromId, toKind: toKind, toId: toId, source: source)
}

/// done 1 -> queued 2 -> draft 3, a loose queued 4, running 5 and question 9.
private func sampleGraph() -> AppGraph {
    AppGraph(
        app: "claudio",
        nodes: [task(1, "done"), task(2), task(3, "draft"), task(4), task(5, "running"), question(9)],
        edges: [dep(1, "task:1", "task:2"), dep(2, "task:2", "task:3")]
    )
}

// MARK: Anchors

@Test func anchorsSitOnTheCardEdgesClearOfTheMiddle() throws {
    let layout = GraphLayout.column(for: sampleGraph())
    let node = try #require(layout.node(forKey: "task:2"))
    let upstream = try #require(layout.anchor(ofNode: "task:2", side: .upstream))
    let waiting = try #require(layout.anchor(ofNode: "task:2", side: .waiting))
    #expect(upstream.position == GraphPoint(x: node.frame.midX + GraphLayout.anchorInset, y: node.frame.maxY))
    #expect(waiting.position == GraphPoint(x: node.frame.midX - GraphLayout.anchorInset, y: node.frame.minY))
    // At normal size a 44 point target leaves the arrow tip in the middle alone.
    #expect(layout.anchor(near: GraphPoint(x: node.frame.midX, y: node.frame.minY), reach: 22) == nil)
}

@Test func onlyTasksThatHaveNotStartedHaveAWaitingAnchor() {
    let layout = GraphLayout.column(for: sampleGraph())
    let waiting = Set(layout.anchors.filter { $0.side == .waiting }.map(\.nodeKey))
    #expect(waiting == ["task:2", "task:3", "task:4"])
    #expect(layout.anchors.filter { $0.side == .upstream }.count == layout.nodes.count)
    #expect(layout.anchor(ofNode: "question:9", side: .waiting) == nil)
    #expect(layout.anchor(ofNode: "task:404", side: .upstream) == nil)
}

@Test func anchorHitTestTakesTheClosestWithinReach() throws {
    let layout = GraphLayout.column(for: sampleGraph())
    for anchor in layout.anchors {
        let p = anchor.position
        #expect(layout.anchor(near: p, reach: 22) == anchor)
        #expect(layout.anchor(near: GraphPoint(x: p.x + 21, y: p.y - 21), reach: 22) == anchor)
        #expect(layout.anchor(near: GraphPoint(x: p.x + 23, y: p.y), reach: 22) == nil)
        // Zoomed out, targets overlap; the anchor itself still wins.
        #expect(layout.anchor(near: p, reach: 22 / 0.4) == anchor)
    }
}

@Test func anchorHitTestWorksAtAnyZoomAndOffset() throws {
    let layout = GraphLayout.column(for: sampleGraph())
    let anchor = try #require(layout.anchor(ofNode: "task:4", side: .upstream))
    for (scale, offset) in [(0.4, GraphPoint(x: 12, y: -80)), (1, GraphPoint(x: 0, y: 0)), (2, GraphPoint(x: -150, y: -900))] {
        let onScreen = GraphViewport.viewportPoint(of: anchor.position, scale: scale, offset: offset)
        func hit(_ dx: Double) -> GraphAnchor? {
            let point = GraphViewport.layoutPoint(
                at: GraphPoint(x: onScreen.x + dx, y: onScreen.y), scale: scale, offset: offset)
            return layout.anchor(near: point, reach: 22 / scale)
        }
        #expect(hit(0) == anchor)
        #expect(hit(21) == anchor)
        #expect(hit(23) != anchor)
    }
}

// MARK: Drop targets

@Test func dropHitTestFindsTheCardUnderThePoint() throws {
    let layout = GraphLayout.column(for: sampleGraph())
    for node in layout.nodes {
        #expect(layout.node(at: node.center) == node)
        #expect(layout.node(at: GraphPoint(x: node.frame.midX, y: node.frame.maxY + 5)) == nil)
    }
    #expect(layout.node(at: GraphPoint(x: -10, y: -10)) == nil)
}

@Test func bothSidesMakeTheSameEdge() {
    let graph = sampleGraph()
    let expected = GraphConnection(taskID: 4, depKind: "task", depID: 2)
    #expect(graph.connection(fromNode: "task:2", side: .upstream, to: "task:4") == expected)
    #expect(graph.connection(fromNode: "task:4", side: .waiting, to: "task:2") == expected)
}

@Test func questionsConnectOnlyAsUpstream() {
    let graph = sampleGraph()
    #expect(graph.connection(upstream: "question:9", waiting: "task:4")
        == GraphConnection(taskID: 4, depKind: "question", depID: 9))
    #expect(graph.connection(upstream: "task:4", waiting: "question:9") == nil)
}

@Test func rejectsItselfExistingEdgesAndMissingNodes() {
    let graph = sampleGraph()
    #expect(graph.connection(upstream: "task:4", waiting: "task:4") == nil)
    #expect(graph.connection(upstream: "task:2", waiting: "task:3") == nil)
    #expect(graph.connection(upstream: "task:404", waiting: "task:4") == nil)
    #expect(graph.connection(upstream: "task:4", waiting: "task:404") == nil)
}

@Test func rejectsCyclesButAllowsShortcuts() {
    var graph = sampleGraph()
    graph.edges.append(dep(3, "task:3", "task:4"))
    #expect(graph.connection(upstream: "task:3", waiting: "task:2") == nil)
    #expect(graph.connection(upstream: "task:4", waiting: "task:2") == nil)
    #expect(graph.connection(upstream: "task:2", waiting: "task:4") != nil)
    // A cycle already in the data does not hang the search.
    graph.edges.append(dep(4, "task:4", "task:2"))
    #expect(graph.connection(upstream: "task:1", waiting: "task:4") != nil)
}

@Test func askedByEdgesDoNotBlockAConnection() {
    var graph = sampleGraph()
    graph.edges.append(dep(3, "task:4", "question:9", source: "asked_by"))
    #expect(graph.connection(upstream: "question:9", waiting: "task:4") != nil)
}

@Test(arguments: ["draft", "queued", "on_hold"])
func aTaskThatHasNotStartedCanWait(status: String) {
    let graph = AppGraph(app: "claudio", nodes: [task(1, "done"), task(2, status)])
    #expect(graph.connection(upstream: "task:1", waiting: "task:2") != nil)
}

@Test(arguments: ["running", "completing", "done", "needs_review", "cancelled"])
func aStartedTaskCannotWait(status: String) {
    let graph = AppGraph(app: "claudio", nodes: [task(1), task(2, status)])
    #expect(graph.connection(upstream: "task:1", waiting: "task:2") == nil)
    // It can still be waited on.
    #expect(graph.connection(upstream: "task:2", waiting: "task:1") != nil)
}

@Test func aHeldTaskShownAsQueuedCanWait() {
    let graph = AppGraph(app: "claudio", nodes: [task(1), task(2, "on_hold", displayStatus: "queued")])
    #expect(graph.connection(upstream: "task:1", waiting: "task:2") != nil)
}

// MARK: Auto-pan

private func autoPan(_ offsetY: Double, pointerY: Double, contentHeight: Double = 3000, scale: Double = 1) -> Double {
    GraphViewport.autoPannedOffsetY(
        offsetY, pointerY: pointerY, viewportHeight: 600, contentHeight: contentHeight, scale: scale, elapsed: 0.1)
}

@Test func autoPanMovesOnlyNearTheEdgesAndFasterCloserToThem() {
    #expect(autoPan(-500, pointerY: 300) == -500)
    #expect(autoPan(-500, pointerY: 65) == -500)
    #expect(autoPan(-500, pointerY: 40) > -500)
    #expect(autoPan(-500, pointerY: 5) > autoPan(-500, pointerY: 40))
    #expect(autoPan(-500, pointerY: 560) < -500)
    #expect(autoPan(-500, pointerY: 595) < autoPan(-500, pointerY: 560))
    // Past the edge it goes at full speed, no faster.
    #expect(autoPan(-500, pointerY: -200) == autoPan(-500, pointerY: 0))
    #expect(autoPan(-500, pointerY: 900) == autoPan(-500, pointerY: 600))
}

@Test func autoPanStopsAtTheEndsOfTheContent() {
    let zone = GraphViewport.autoPanZone
    #expect(autoPan(zone - 1, pointerY: 0) == zone)
    #expect(autoPan(600 - zone - 1500 + 1, pointerY: 600, scale: 0.5) == 600 - zone - 1500)
    // Content already panned past the limit, or shorter than the viewport, stays put.
    #expect(autoPan(200, pointerY: 0) == 200)
    #expect(autoPan(0, pointerY: 600, contentHeight: 300) == 0)
}
