import Foundation
import Testing
import ClaudioCore

@Test func focusTargetComesFromTheCreatedTask() {
    let task = ClaudioTask(id: 42, app: "narratey", title: "", prompt: "Add a speed control", status: "draft")
    let target = GraphFocusTarget(createdTask: task)
    #expect(target == GraphFocusTarget(app: "narratey", taskID: 42))
    #expect(!target.isolates)
    #expect(target.nodeKey == "task:42")
}

@Test func showInGraphTargetUsesTheTasksAppAndID() throws {
    let task = ClaudioTask(id: 7, app: "claudio", title: "Done thing", prompt: "p", status: "done")
    let target = try #require(GraphFocusTarget(task: task))
    #expect(target == GraphFocusTarget(app: "claudio", taskID: 7, isolates: true))
    #expect(target.nodeKey == "task:7")
}

@Test func showInGraphTargetIsNilWithoutAnApp() {
    for app in ["", "   ", "\n"] {
        let task = ClaudioTask(id: 8, app: app, title: "", prompt: "p", status: "draft")
        #expect(GraphFocusTarget(task: task) == nil)
    }
}

@Test func centeringOffsetPutsThePointMidViewport() {
    let viewport = GraphSize(width: 400, height: 800)
    let point = GraphPoint(x: 300, y: 1000)
    for scale in [0.5, 1.0, 1.7] {
        let offset = GraphViewport.centeringOffset(on: point, scale: scale, viewport: viewport)
        // Where the canvas draws the point: p * scale + offset.
        #expect(abs(point.x * scale + offset.x - 200) < 1e-9)
        #expect(abs(point.y * scale + offset.y - 400) < 1e-9)
    }
}

@Test func focusOffsetCentersTheTaskNode() throws {
    let tasks = (1...3).map { ClaudioTask(id: Int64($0), app: "claudio", title: "T\($0)", prompt: "p", status: "queued") }
    let graph = AppGraph(
        app: "claudio",
        nodes: tasks.map { GraphNode(kind: "task", id: $0.id, task: $0) },
        edges: [
            GraphEdge(id: 1, fromKind: "task", fromId: 1, toKind: "task", toId: 2, source: "user", reason: nil),
            GraphEdge(id: 2, fromKind: "task", fromId: 2, toKind: "task", toId: 3, source: "user", reason: nil),
        ]
    )
    let layout = try GraphLayout.compute(for: graph, direction: .topBottom)
    let viewport = GraphSize(width: 390, height: 700)
    let center = try #require(layout.node(forKey: "task:3")).center
    let offset = try #require(GraphViewport.focusOffset(forTask: 3, in: layout, scale: 1, viewport: viewport))
    #expect(offset == GraphPoint(x: 195 - center.x, y: 350 - center.y))
}

@Test func focusOffsetIsNilForATaskNotDrawn() throws {
    let task = ClaudioTask(id: 1, app: "claudio", title: "T", prompt: "p", status: "queued")
    let graph = AppGraph(app: "claudio", nodes: [GraphNode(kind: "task", id: 1, task: task)], edges: [])
    let layout = try GraphLayout.compute(for: graph, direction: .topBottom)
    #expect(GraphViewport.focusOffset(forTask: 99, in: layout, scale: 1, viewport: GraphSize(width: 300, height: 300)) == nil)
}
