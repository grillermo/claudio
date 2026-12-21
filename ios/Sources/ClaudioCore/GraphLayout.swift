import Foundation
import SwiftDagre

public struct GraphPoint: Equatable, Hashable, Sendable {
    public var x: Double
    public var y: Double

    public init(x: Double, y: Double) {
        self.x = x
        self.y = y
    }
}

public struct GraphSize: Equatable, Hashable, Sendable {
    public var width: Double
    public var height: Double

    public init(width: Double, height: Double) {
        self.width = width
        self.height = height
    }
}

public struct GraphRect: Equatable, Hashable, Sendable {
    public var x: Double
    public var y: Double
    public var width: Double
    public var height: Double

    public init(x: Double, y: Double, width: Double, height: Double) {
        self.x = x
        self.y = y
        self.width = width
        self.height = height
    }

    public var minX: Double { x }
    public var minY: Double { y }
    public var maxX: Double { x + width }
    public var maxY: Double { y + height }
    public var midX: Double { x + width / 2 }
    public var midY: Double { y + height / 2 }
    public var center: GraphPoint { GraphPoint(x: midX, y: midY) }
    public var size: GraphSize { GraphSize(width: width, height: height) }

    public func contains(_ point: GraphPoint) -> Bool {
        point.x >= minX && point.x <= maxX && point.y >= minY && point.y <= maxY
    }
}

public enum GraphDirection: String, CaseIterable, Equatable, Hashable, Sendable {
    case topBottom = "TB"
    case leftRight = "LR"

    var dagreRankDir: LayoutOptions.RankDirection {
        switch self {
        case .topBottom: return .topBottom
        case .leftRight: return .leftRight
        }
    }
}

public struct PositionedNode: Identifiable, Equatable, Hashable, Sendable {
    public var id: String { node.nodeKey }
    public let node: GraphNode
    public let frame: GraphRect

    public var center: GraphPoint { frame.center }

    public init(node: GraphNode, frame: GraphRect) {
        self.node = node
        self.frame = frame
    }
}

public struct PositionedEdge: Identifiable, Equatable, Hashable, Sendable {
    public var id: String { edge.edgeKey }
    public let edge: GraphEdge
    public let points: [GraphPoint]
    public let satisfied: Bool

    public init(edge: GraphEdge, points: [GraphPoint], satisfied: Bool) {
        self.edge = edge
        self.points = points
        self.satisfied = satisfied
    }
}

/// A project drawn around its tasks on the graph.
public struct ProjectCluster: Identifiable, Equatable, Hashable, Sendable {
    public var id: Int64 { project.id }
    public let project: Project
    /// The whole cluster, title band included.
    public let frame: GraphRect
    /// The band along the top of frame that holds the title and status.
    public let titleFrame: GraphRect
    /// Node keys ("task:12") of the project's tasks on the graph, sorted.
    public let memberKeys: [String]

    public init(project: Project, frame: GraphRect, titleFrame: GraphRect, memberKeys: [String]) {
        self.project = project
        self.frame = frame
        self.titleFrame = titleFrame
        self.memberKeys = memberKeys
    }
}

public struct GraphLayout: Hashable, Sendable {
    public static let taskNodeSize = GraphSize(width: 210, height: 88)
    public static let questionNodeSize = GraphSize(width: 200, height: 76)
    /// Space between a cluster's border and its outermost task nodes.
    public static let clusterPadding: Double = 14
    /// Height of the title band along the top of a cluster.
    public static let clusterTitleHeight: Double = 26

    public let size: GraphSize
    public let nodes: [PositionedNode]
    public let edges: [PositionedEdge]
    public let clusters: [ProjectCluster]
    private let nodesByKey: [String: PositionedNode]

    public init(size: GraphSize, nodes: [PositionedNode], edges: [PositionedEdge], clusters: [ProjectCluster] = []) {
        self.size = size
        self.nodes = nodes
        self.edges = edges
        self.clusters = clusters
        self.nodesByKey = Dictionary(
            nodes.map { ($0.node.nodeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
    }

    public func node(forKey key: String) -> PositionedNode? {
        nodesByKey[key]
    }

    public static func compute(
        for graph: AppGraph,
        direction: GraphDirection = .topBottom,
        nodeSep: Double = 36,
        rankSep: Double = 64,
        margin requestedMargin: Double = 32
    ) throws -> GraphLayout {
        guard !graph.nodes.isEmpty else {
            return GraphLayout(size: GraphSize(width: 0, height: 0), nodes: [], edges: [])
        }

        // Leave room above the top row for a cluster's padding and title band.
        let clustered = graph.nodes.contains { $0.task?.projectId != nil }
        let margin = clustered
            ? max(requestedMargin, clusterPadding + clusterTitleHeight + 8)
            : requestedMargin

        let nodeByKey = Dictionary(
            graph.nodes.map { ($0.nodeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
        let sortedNodes = nodeByKey.values.sorted { $0.nodeKey < $1.nodeKey }

        let dagre = DagreGraph(options: GraphOptions(directed: true, multigraph: true, compound: false))
        let opts = LayoutOptions()
        opts.rankdir = direction.dagreRankDir
        opts.nodesep = nodeSep
        opts.ranksep = rankSep
        opts.edgesep = 20
        opts.marginx = margin
        opts.marginy = margin

        for node in sortedNodes {
            let nodeSize = node.kind == "task" ? taskNodeSize : questionNodeSize
            dagre.setNode(node.nodeKey, label: DagreNodeLabel(width: nodeSize.width, height: nodeSize.height))
        }

        let edgeByKey = Dictionary(
            graph.edges
                .filter { nodeByKey[$0.fromKey] != nil && nodeByKey[$0.toKey] != nil }
                .map { ($0.edgeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
        let validEdges = edgeByKey.values.sorted { $0.edgeKey < $1.edgeKey }

        for edge in validEdges {
            try dagre.setEdge(edge.fromKey, edge.toKey, label: DagreEdgeLabel(), name: edge.edgeKey)
        }

        try SwiftDagreLayout.layout(dagre, options: opts)

        var maxX = opts.width
        var maxY = opts.height
        var positionedNodes: [PositionedNode] = []
        positionedNodes.reserveCapacity(sortedNodes.count)

        for node in sortedNodes {
            guard let lbl = dagre.node(node.nodeKey) else { continue }
            let rect = GraphRect(
                x: lbl.x - lbl.width / 2,
                y: lbl.y - lbl.height / 2,
                width: lbl.width,
                height: lbl.height
            )
            maxX = max(maxX, rect.x + rect.width + margin)
            maxY = max(maxY, rect.y + rect.height + margin)
            positionedNodes.append(PositionedNode(node: node, frame: rect))
        }

        let positionedByKey = Dictionary(
            positionedNodes.map { ($0.node.nodeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        )

        var positionedEdges: [PositionedEdge] = []
        positionedEdges.reserveCapacity(validEdges.count)

        for edge in validEdges {
            let dagrePoints = dagre.edge(edge.fromKey, edge.toKey, name: edge.edgeKey)?.points
                .map { GraphPoint(x: $0.x, y: $0.y) } ?? []

            let points: [GraphPoint]
            if dagrePoints.count >= 2 {
                points = dagrePoints
            } else if let from = positionedByKey[edge.fromKey], let to = positionedByKey[edge.toKey] {
                points = [from.center, to.center]
            } else {
                points = dagrePoints
            }

            for pt in points {
                maxX = max(maxX, pt.x + margin)
                maxY = max(maxY, pt.y + margin)
            }

            let satisfied = isSatisfied(edge: edge, nodesByKey: nodeByKey)
            positionedEdges.append(PositionedEdge(edge: edge, points: points, satisfied: satisfied))
        }

        let clusters = projectClusters(projects: graph.projects, nodes: positionedNodes)
        for cluster in clusters {
            maxX = max(maxX, cluster.frame.maxX + clusterPadding)
            maxY = max(maxY, cluster.frame.maxY + clusterPadding)
        }

        return GraphLayout(
            size: GraphSize(width: maxX, height: maxY),
            nodes: positionedNodes,
            edges: positionedEdges,
            clusters: clusters
        )
    }

    /// One cluster per project that has tasks on the graph, ordered by project id. SwiftDagre has
    /// no compound graphs, so a cluster is the bounding box of its task nodes, padded by
    /// clusterPadding, with a title band of clusterTitleHeight on top. Projects whose tasks
    /// interleave on the graph get overlapping clusters.
    static func projectClusters(projects: [Project], nodes: [PositionedNode]) -> [ProjectCluster] {
        var members: [Int64: [PositionedNode]] = [:]
        for positioned in nodes {
            guard let projectID = positioned.node.task?.projectId else { continue }
            members[projectID, default: []].append(positioned)
        }
        let uniqueProjects = Dictionary(
            projects.map { ($0.id, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
        return uniqueProjects.values.sorted { $0.id < $1.id }.compactMap { project in
            guard let mine = members[project.id],
                  let minX = mine.map(\.frame.minX).min(),
                  let minY = mine.map(\.frame.minY).min(),
                  let maxX = mine.map(\.frame.maxX).max(),
                  let maxY = mine.map(\.frame.maxY).max()
            else { return nil }
            let left = minX - clusterPadding
            let top = minY - clusterPadding - clusterTitleHeight
            let width = maxX + clusterPadding - left
            return ProjectCluster(
                project: project,
                frame: GraphRect(x: left, y: top, width: width, height: maxY + clusterPadding - top),
                titleFrame: GraphRect(x: left, y: top, width: width, height: clusterTitleHeight),
                memberKeys: mine.map(\.node.nodeKey).sorted()
            )
        }
    }

    public static func isSatisfied(edge: GraphEdge, nodesByKey: [String: GraphNode]) -> Bool {
        if edge.isAskedBy {
            return true
        }
        guard let upstream = nodesByKey[edge.fromKey] else {
            return false
        }
        switch upstream.kind {
        case "task":
            return upstream.task?.status == "done"
        case "question":
            return upstream.question?.status == "answered"
        default:
            return false
        }
    }

    public func edge(near point: GraphPoint, maxDistance: Double = 18) -> PositionedEdge? {
        var bestEdge: PositionedEdge?
        var bestDistance = maxDistance

        for candidate in edges {
            if candidate.edge.isAskedBy { continue }
            guard candidate.points.count >= 2 else { continue }

            for idx in 0..<(candidate.points.count - 1) {
                let d = Self.distance(from: point, toSegment: (candidate.points[idx], candidate.points[idx + 1]))
                if d <= bestDistance {
                    bestDistance = d
                    bestEdge = candidate
                }
            }
        }

        return bestEdge
    }

    private static func distance(from point: GraphPoint, toSegment segment: (GraphPoint, GraphPoint)) -> Double {
        let (a, b) = segment
        let dx = b.x - a.x
        let dy = b.y - a.y
        let lenSq = dx * dx + dy * dy
        if lenSq == 0 {
            return hypot(point.x - a.x, point.y - a.y)
        }
        let t = max(0, min(1, ((point.x - a.x) * dx + (point.y - a.y) * dy) / lenSq))
        let projX = a.x + t * dx
        let projY = a.y + t * dy
        return hypot(point.x - projX, point.y - projY)
    }
}
