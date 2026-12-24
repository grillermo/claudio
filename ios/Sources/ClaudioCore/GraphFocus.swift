import Foundation

/// Where the app goes after a task is created: that task's app graph, with its node in view.
public struct GraphFocusTarget: Hashable, Sendable {
    public var app: String
    public var taskID: Int64

    public init(app: String, taskID: Int64) {
        self.app = app
        self.taskID = taskID
    }

    /// The task as the server returned it from the create call.
    public init(createdTask task: ClaudioTask) {
        self.init(app: task.app, taskID: task.id)
    }

    /// The "Show in app graph" link on a task's details: nil when the task names no app,
    /// since there is no graph to open then.
    public init?(task: ClaudioTask) {
        let app = task.app.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !app.isEmpty else { return nil }
        self.init(app: app, taskID: task.id)
    }

    /// The task's node key on the graph ("task:12").
    public var nodeKey: String { GraphNode(kind: "task", id: taskID).nodeKey }
}

/// Pan math for the graph canvas. The canvas draws the layout at its top-left corner, scales it
/// by `scale` around that corner and then moves it by `offset`, so a layout point p lands at
/// `p * scale + offset` in the viewport.
public enum GraphViewport {
    /// The offset that puts `point` (layout coordinates) at the middle of the viewport.
    public static func centeringOffset(on point: GraphPoint, scale: Double, viewport: GraphSize) -> GraphPoint {
        GraphPoint(
            x: viewport.width / 2 - point.x * scale,
            y: viewport.height / 2 - point.y * scale
        )
    }

    /// The offset that centers the task's node, or nil when the layout does not draw it.
    public static func focusOffset(
        forTask taskID: Int64,
        in layout: GraphLayout,
        scale: Double,
        viewport: GraphSize
    ) -> GraphPoint? {
        guard let node = layout.node(forKey: GraphNode(kind: "task", id: taskID).nodeKey) else { return nil }
        return centeringOffset(on: node.center, scale: scale, viewport: viewport)
    }

    /// The zoom range of the pinch gesture and the Mac Graph menu.
    public static let scaleRange: ClosedRange<Double> = 0.4...2.0

    /// Multiplies `scale` by `factor` (clamped to scaleRange) and moves the offset so the
    /// layout point under `anchor` (viewport coordinates) stays under it.
    public static func zoomed(
        scale: Double,
        offset: GraphPoint,
        by factor: Double,
        around anchor: GraphPoint
    ) -> (scale: Double, offset: GraphPoint) {
        let newScale = min(max(scale * factor, scaleRange.lowerBound), scaleRange.upperBound)
        let ratio = newScale / scale
        return (
            newScale,
            GraphPoint(
                x: anchor.x - ratio * (anchor.x - offset.x),
                y: anchor.y - ratio * (anchor.y - offset.y)
            )
        )
    }
}
