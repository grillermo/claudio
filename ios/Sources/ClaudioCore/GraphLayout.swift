import Foundation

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
    /// Extra margin beyond a cluster's padding and title band, so the band does not touch the
    /// edge of the canvas.
    static let clusterMarginSlack: Double = 8

    /// Key of the group standing for a project in columnOrder; it cannot clash with "task:" or
    /// "question:" node keys.
    static func clusterNodeKey(_ projectID: Int64) -> String { "project:\(projectID)" }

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

    /// One cluster per project that has tasks on the graph, ordered by project id. A cluster is
    /// the bounding box of its task nodes, padded by clusterPadding, with a title band of
    /// clusterTitleHeight on top. The column keeps a project's tasks together, so the box holds
    /// only them, except when the project has to split around an outside node that sits between
    /// its own tasks (see columnOrder): then the box covers that node too.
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
