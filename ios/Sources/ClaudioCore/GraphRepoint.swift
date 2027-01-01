import Foundation

/// What a drag that starts on the canvas can take hold of.
public enum GraphDragHandle: Hashable, Sendable {
    /// Connects two cards.
    case anchor(GraphAnchor)
    /// Moves or removes the edge that ends there.
    case tip(PositionedEdge)
}

/// What dropping an arrow's tip does to its dependency.
public enum GraphTipDrop: Hashable, Sendable {
    /// `taskID`, the task `targetKey`, waits on the edge's upstream node from now on.
    case repoint(dependencyID: Int64, taskID: Int64, targetKey: String)
    /// The dependency is deleted.
    case detach(dependencyID: Int64)
}

extension GraphLayout {
    /// The edges whose tip can be dragged, with the tip: dependencies (not asked_by edges) of a
    /// task that has not started.
    private var movableTips: [(edge: PositionedEdge, tip: GraphPoint)] {
        edges.compactMap { positioned in
            guard let tip = positioned.points.last,
                  positioned.edge.canMoveTip(waiting: node(forKey: positioned.edge.toKey)?.node)
            else { return nil }
            return (positioned, tip)
        }
    }

    /// The anchor or movable arrow tip closest to the point, among those whose square touch
    /// target, `reach` to each side, holds it. An anchor wins a tie.
    public func dragHandle(near point: GraphPoint, reach: Double) -> GraphDragHandle? {
        let anchor = anchor(near: point, reach: reach)
        let tip = movableTips
            .filter { $0.tip.isWithin(reach, of: point) }
            .min { $0.tip.distance(to: point) < $1.tip.distance(to: point) }
        switch (anchor, tip) {
        case (let anchor?, let tip?):
            return tip.tip.distance(to: point) < anchor.position.distance(to: point) ? .tip(tip.edge) : .anchor(anchor)
        case (let anchor?, nil): return .anchor(anchor)
        case (nil, let tip?): return .tip(tip.edge)
        case (nil, nil): return nil
        }
    }

    /// What dropping the tip of edge `edgeKey` at `point` does; nil when nothing changes: on a
    /// card that is no valid target, back on the edge's own card, or within `reach` of where the
    /// tip was or was `grabbedAt`, so a slip of the finger next to the card does not delete the
    /// edge. `graph` is the whole graph, not the filtered one on screen (see
    /// AppGraph.connection).
    public func tipDrop(
        ofEdge edgeKey: String,
        grabbedAt: GraphPoint,
        at point: GraphPoint,
        reach: Double,
        in graph: AppGraph
    ) -> GraphTipDrop? {
        guard let tip = edges.first(where: { $0.edge.edgeKey == edgeKey })?.points.last else { return nil }
        if let target = node(at: point) {
            return graph.tipDrop(ofEdge: edgeKey, onto: target.node.nodeKey)
        }
        guard !tip.isWithin(reach, of: point), !grabbedAt.isWithin(reach, of: point) else { return nil }
        return graph.tipDrop(ofEdge: edgeKey, onto: nil)
    }
}

extension AppGraph {
    /// What dropping the tip of edge `edgeKey` on the card `targetKey`, or on empty space (nil),
    /// does; nil when nothing changes.
    public func tipDrop(ofEdge edgeKey: String, onto targetKey: String?) -> GraphTipDrop? {
        guard let edge = edges.first(where: { $0.edgeKey == edgeKey }),
              let id = edge.id,
              edge.canMoveTip(waiting: nodes.first { $0.nodeKey == edge.toKey })
        else { return nil }
        guard let targetKey else { return .detach(dependencyID: id) }
        guard targetKey != edge.toKey else { return nil }
        var rest = self
        rest.edges.removeAll { $0.edgeKey == edgeKey }
        return rest.connection(upstream: edge.fromKey, waiting: targetKey).map {
            .repoint(dependencyID: id, taskID: $0.taskID, targetKey: targetKey)
        }
    }
}

extension GraphEdge {
    /// Whether the edge can be moved off `waiting`, the node it points at.
    func canMoveTip(waiting: GraphNode?) -> Bool {
        id != nil && !isAskedBy && waiting?.task?.canGainDependency == true
    }
}

extension GraphPoint {
    func distance(to other: GraphPoint) -> Double { hypot(x - other.x, y - other.y) }

    /// Whether `other` is in the square that reaches `reach` to each side of this point.
    func isWithin(_ reach: Double, of other: GraphPoint) -> Bool {
        abs(x - other.x) <= reach && abs(y - other.y) <= reach
    }
}
