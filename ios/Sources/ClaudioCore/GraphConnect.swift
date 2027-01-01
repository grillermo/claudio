import Foundation

/// Which end of a new edge an anchor stands for. Edges run down the column, from the upstream
/// node to the task that waits on it.
public enum GraphAnchorSide: Hashable, Sendable {
    /// On the card's bottom edge: this node is upstream, drag to the task that should wait on it.
    case upstream
    /// On the card's top edge: this task waits, drag to the node it should wait on.
    case waiting
}

/// A point on a card where a drag-to-connect starts.
public struct GraphAnchor: Hashable, Identifiable, Sendable {
    public let nodeKey: String
    public let side: GraphAnchorSide
    /// Layout coordinates.
    public let position: GraphPoint

    public var id: String { "\(nodeKey)/\(side)" }

    public init(nodeKey: String, side: GraphAnchorSide, position: GraphPoint) {
        self.nodeKey = nodeKey
        self.side = side
        self.position = position
    }
}

/// A dependency to create: `taskID` waits on the `depKind`/`depID` node.
public struct GraphConnection: Hashable, Sendable {
    public let taskID: Int64
    public let depKind: String
    public let depID: Int64

    public init(taskID: Int64, depKind: String, depID: Int64) {
        self.taskID = taskID
        self.depKind = depKind
        self.depID = depID
    }
}

extension ClaudioTask {
    /// Whether the task can still be made to wait on something: it has not started. A held task
    /// counts, since a hold only pauses a draft or queued one.
    public var canGainDependency: Bool {
        ["draft", "queued", TaskHold.onHoldStatus].contains(displayStatus)
    }
}

extension GraphLayout {
    /// How far an anchor sits from the middle of its card: waiting anchors to the left, upstream
    /// ones to the right. The middle stays free for the edges between neighbours and their arrow
    /// tips, and one card's anchor does not cover the next card's.
    public static let anchorInset: Double = 56

    /// The card's anchors. Every node can be upstream; only a task that has not started can wait.
    public static func anchors(of positioned: PositionedNode) -> [GraphAnchor] {
        let frame = positioned.frame
        let key = positioned.node.nodeKey
        var result = [GraphAnchor(
            nodeKey: key, side: .upstream,
            position: GraphPoint(x: frame.midX + anchorInset, y: frame.maxY)
        )]
        if positioned.node.kind == "task", positioned.node.task?.canGainDependency == true {
            result.append(GraphAnchor(
                nodeKey: key, side: .waiting,
                position: GraphPoint(x: frame.midX - anchorInset, y: frame.minY)
            ))
        }
        return result
    }

    public var anchors: [GraphAnchor] { nodes.flatMap(Self.anchors(of:)) }

    /// The anchor of that node and side as laid out now; nil once the node is gone or lost it.
    public func anchor(ofNode key: String, side: GraphAnchorSide) -> GraphAnchor? {
        node(forKey: key).flatMap { Self.anchors(of: $0).first { $0.side == side } }
    }

    /// The closest anchor whose square touch target, `reach` to each side, holds the point.
    public func anchor(near point: GraphPoint, reach: Double) -> GraphAnchor? {
        anchors
            .filter { abs($0.position.x - point.x) <= reach && abs($0.position.y - point.y) <= reach }
            .min { distance($0.position, point) < distance($1.position, point) }
    }

    /// The node whose card is under the point.
    public func node(at point: GraphPoint) -> PositionedNode? {
        nodes.last { $0.frame.contains(point) }
    }

    private func distance(_ a: GraphPoint, _ b: GraphPoint) -> Double { hypot(a.x - b.x, a.y - b.y) }
}

extension AppGraph {
    /// The dependency that makes `waitingKey` wait on `upstreamKey`, or nil when it may not be
    /// added: a node that is gone, the same node, a question or a started task as the waiting
    /// end, an edge that exists, or one that would close a cycle. Ask the whole graph, not the
    /// filtered one on screen: hidden tasks can be part of a cycle too.
    public func connection(upstream upstreamKey: String, waiting waitingKey: String) -> GraphConnection? {
        guard upstreamKey != waitingKey,
              let upstream = nodes.first(where: { $0.nodeKey == upstreamKey }),
              let task = nodes.first(where: { $0.nodeKey == waitingKey })?.task,
              task.canGainDependency
        else { return nil }
        // asked_by edges only show who asked a question; nothing waits on them.
        let dependencies = edges.filter { !$0.isAskedBy }
        guard !dependencies.contains(where: { $0.fromKey == upstreamKey && $0.toKey == waitingKey }) else {
            return nil
        }
        let downstream = Dictionary(grouping: dependencies, by: \.fromKey)
        var seen: Set<String> = [waitingKey]
        var stack = [waitingKey]
        while let key = stack.popLast() {
            if key == upstreamKey { return nil }
            for edge in downstream[key] ?? [] where seen.insert(edge.toKey).inserted {
                stack.append(edge.toKey)
            }
        }
        return GraphConnection(taskID: task.id, depKind: upstream.kind, depID: upstream.id)
    }

    /// The dependency made by dragging from an anchor to the node `targetKey`, or nil when that
    /// node is not a valid target.
    public func connection(
        fromNode key: String,
        side: GraphAnchorSide,
        to targetKey: String
    ) -> GraphConnection? {
        switch side {
        case .upstream: connection(upstream: key, waiting: targetKey)
        case .waiting: connection(upstream: targetKey, waiting: key)
        }
    }
}

extension GraphViewport {
    /// The layout point drawn at a viewport point.
    public static func layoutPoint(at point: GraphPoint, scale: Double, offset: GraphPoint) -> GraphPoint {
        GraphPoint(x: (point.x - offset.x) / scale, y: (point.y - offset.y) / scale)
    }

    /// Where a layout point is drawn in the viewport.
    public static func viewportPoint(of point: GraphPoint, scale: Double, offset: GraphPoint) -> GraphPoint {
        GraphPoint(x: point.x * scale + offset.x, y: point.y * scale + offset.y)
    }

    /// How close to the viewport's top or bottom edge a drag starts to auto-pan.
    public static let autoPanZone: Double = 64
    /// Auto-pan speed at the edge itself, in points per second.
    public static let autoPanMaxSpeed: Double = 700

    /// The vertical offset after auto-panning for `elapsed` seconds with the pointer at
    /// `pointerY` (viewport coordinates). It moves only inside autoPanZone, faster towards the
    /// edge, and stops once the end of the content has come autoPanZone into view.
    public static func autoPannedOffsetY(
        _ offsetY: Double,
        pointerY: Double,
        viewportHeight: Double,
        contentHeight: Double,
        scale: Double,
        elapsed: Double
    ) -> Double {
        // A short viewport keeps a still band in the middle.
        let zone = min(autoPanZone, viewportHeight / 3)
        guard zone > 0 else { return offsetY }
        let top = min(max((zone - pointerY) / zone, 0), 1)
        let bottom = min(max((pointerY - (viewportHeight - zone)) / zone, 0), 1)
        if top > 0 {
            return max(offsetY, min(offsetY + top * autoPanMaxSpeed * elapsed, zone))
        }
        if bottom > 0 {
            let limit = viewportHeight - zone - contentHeight * scale
            return min(offsetY, max(offsetY - bottom * autoPanMaxSpeed * elapsed, limit))
        }
        return offsetY
    }
}
