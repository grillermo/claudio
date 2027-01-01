import Foundation

extension GraphLayout {
    /// Space between two nodes in the column that share a cluster, or that are both outside one.
    public static let columnNodeGap: Double = 36
    /// Space between two nodes in the column when a cluster border runs between them: room for
    /// the lower cluster's padding and title band plus the upper one's padding.
    public static let columnClusterGap: Double = 64
    /// How far an edge between non-neighbouring nodes bows out to the right of the column, at
    /// least, and how much further it goes for each node it skips (so nested edges do not overlap).
    static let columnEdgeBow: Double = 22
    static let columnEdgeBowStep: Double = 12
    static let columnEdgeBowMaxSteps = 10
    /// Space between the arrow tips of bowed edges that enter the same card, so each can be
    /// grabbed, and the most of the card's side they may take up together.
    static let columnTipGap: Double = 16
    static let columnTipSpan: Double = 64

    /// Every task and question in one column: the same center x for all, y growing down the
    /// list. A node comes below the nodes it depends on, and a project's tasks sit together so
    /// its cluster box stays tight (see columnOrder). Edges between neighbours are straight
    /// lines; longer ones bow out to the right of the column instead of crossing the nodes in
    /// between. Cycles and edges to missing nodes are tolerated.
    public static func column(
        for graph: AppGraph,
        margin requestedMargin: Double = 32
    ) -> GraphLayout {
        guard !graph.nodes.isEmpty else {
            return GraphLayout(size: GraphSize(width: 0, height: 0), nodes: [], edges: [])
        }
        let nodeByKey = Dictionary(
            graph.nodes.map { ($0.nodeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
        let projectOfNode = listedProjectOfNode(graph: graph, nodeByKey: nodeByKey)
        let validEdges = Dictionary(
            graph.edges
                .filter { nodeByKey[$0.fromKey] != nil && nodeByKey[$0.toKey] != nil }
                .map { ($0.edgeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        ).values.sorted { $0.edgeKey < $1.edgeKey }

        let order = columnOrder(nodes: Array(nodeByKey.values), edges: validEdges, projectOfNode: projectOfNode)

        let margin = projectOfNode.isEmpty
            ? requestedMargin
            : max(requestedMargin, clusterPadding + clusterTitleHeight + clusterMarginSlack)
        let columnWidth = max(taskNodeSize.width, questionNodeSize.width)
        let centerX = margin + columnWidth / 2

        var positioned: [PositionedNode] = []
        positioned.reserveCapacity(order.count)
        var y = margin
        var previousProject: Int64??
        for node in order {
            let size = node.kind == "task" ? taskNodeSize : questionNodeSize
            let project = projectOfNode[node.nodeKey]
            if let previous = previousProject {
                y += previous != project ? columnClusterGap : columnNodeGap
            }
            positioned.append(PositionedNode(
                node: node,
                frame: GraphRect(x: centerX - size.width / 2, y: y, width: size.width, height: size.height)
            ))
            y += size.height
            previousProject = .some(project)
        }

        let indexByKey = Dictionary(
            positioned.enumerated().map { ($1.node.nodeKey, $0) },
            uniquingKeysWith: { first, _ in first }
        )
        let tipOffsets = bowedTipOffsets(edges: validEdges, indexByKey: indexByKey)
        let columnRight = centerX + columnWidth / 2
        var maxX = columnRight + margin
        var positionedEdges: [PositionedEdge] = []
        positionedEdges.reserveCapacity(validEdges.count)
        for edge in validEdges {
            guard let fromIndex = indexByKey[edge.fromKey], let toIndex = indexByKey[edge.toKey] else { continue }
            let from = positioned[fromIndex].frame
            let to = positioned[toIndex].frame
            let points: [GraphPoint]
            if toIndex == fromIndex + 1 {
                points = [GraphPoint(x: centerX, y: from.maxY), GraphPoint(x: centerX, y: to.minY)]
            } else if toIndex == fromIndex - 1 {
                points = [GraphPoint(x: centerX, y: from.minY), GraphPoint(x: centerX, y: to.maxY)]
            } else {
                let skipped = min(max(abs(toIndex - fromIndex) - 1, 0), columnEdgeBowMaxSteps)
                let bowX = columnRight + columnEdgeBow + Double(skipped) * columnEdgeBowStep
                let tipY = to.midY + (tipOffsets[edge.edgeKey] ?? 0)
                points = [
                    GraphPoint(x: from.maxX, y: from.midY),
                    GraphPoint(x: bowX, y: from.midY),
                    GraphPoint(x: bowX, y: tipY),
                    GraphPoint(x: to.maxX, y: tipY),
                ]
                maxX = max(maxX, bowX + margin)
            }
            positionedEdges.append(PositionedEdge(
                edge: edge,
                points: points,
                satisfied: isSatisfied(edge: edge, nodesByKey: nodeByKey)
            ))
        }

        return GraphLayout(
            size: GraphSize(width: maxX, height: y + margin),
            nodes: positioned,
            edges: positionedEdges,
            clusters: projectClusters(projects: graph.projects, nodes: positioned)
        )
    }

    /// How far above or below the middle of its card each bowed edge ends, by edge key. A lone
    /// one ends in the middle. Edges from above come first, the nearest source on top, then the
    /// ones from below, the nearest source last: that way they do not cross on the way in.
    private static func bowedTipOffsets(edges: [GraphEdge], indexByKey: [String: Int]) -> [String: Double] {
        var incoming: [Int: [(key: String, from: Int)]] = [:]
        for edge in edges {
            guard let from = indexByKey[edge.fromKey], let to = indexByKey[edge.toKey], abs(to - from) != 1 else { continue }
            incoming[to, default: []].append((edge.edgeKey, from))
        }
        var offsets: [String: Double] = [:]
        for (to, tips) in incoming where tips.count > 1 {
            let sorted = tips.sorted { a, b in
                let aAbove = a.from < to, bAbove = b.from < to
                if aAbove != bAbove { return aAbove }
                return a.from != b.from ? a.from > b.from : a.key < b.key
            }
            let gap = min(columnTipGap, columnTipSpan / Double(sorted.count - 1))
            for (index, tip) in sorted.enumerated() {
                offsets[tip.key] = (Double(index) - Double(sorted.count - 1) / 2) * gap
            }
        }
        return offsets
    }

    /// Node key to project id, for tasks whose project the graph lists. A task naming an
    /// unlisted project counts as having none.
    static func listedProjectOfNode(graph: AppGraph, nodeByKey: [String: GraphNode]) -> [String: Int64] {
        let listed = Set(graph.projects.map(\.id))
        var result: [String: Int64] = [:]
        for (key, node) in nodeByKey {
            if let id = node.task?.projectId, listed.contains(id) { result[key] = id }
        }
        return result
    }

    /// The column's top-to-bottom order. Each project, and each node outside a project, is a
    /// group; when the groups' dependencies have no cycle they are sorted topologically and a
    /// project's tasks come out together, sorted topologically among themselves. When they do
    /// (a project depends on an outside node that depends on the project), the nodes are sorted
    /// one by one, staying in the current project while one of its tasks is ready, so the
    /// order stays topological and projects split only where they must. Ties go by project id
    /// (projectless last), then created time, then node key; a cycle among nodes is broken at
    /// the first remaining node in that order.
    static func columnOrder(
        nodes: [GraphNode],
        edges: [GraphEdge],
        projectOfNode: [String: Int64]
    ) -> [GraphNode] {
        let nodeByKey = Dictionary(nodes.map { ($0.nodeKey, $0) }, uniquingKeysWith: { _, latest in latest })
        let nodeLess: (GraphNode, GraphNode) -> Bool = { a, b in
            let pa = projectOfNode[a.nodeKey] ?? .max
            let pb = projectOfNode[b.nodeKey] ?? .max
            if pa != pb { return pa < pb }
            let ca = createdAt(a), cb = createdAt(b)
            if ca != cb { return ca < cb }
            return a.nodeKey < b.nodeKey
        }
        let sortedNodes = nodeByKey.values.sorted(by: nodeLess)
        let edgePairs = edges
            .filter { nodeByKey[$0.fromKey] != nil && nodeByKey[$0.toKey] != nil && $0.fromKey != $0.toKey }
            .map { ($0.fromKey, $0.toKey) }

        func groupKey(_ nodeKey: String) -> String {
            projectOfNode[nodeKey].map { clusterNodeKey($0) } ?? nodeKey
        }
        // Groups in tie-break order: their first member in sortedNodes.
        var groupMembers: [String: [GraphNode]] = [:]
        var groupOrder: [String] = []
        for node in sortedNodes {
            let key = groupKey(node.nodeKey)
            if groupMembers[key] == nil { groupOrder.append(key) }
            groupMembers[key, default: []].append(node)
        }
        let groupRank = Dictionary(uniqueKeysWithValues: groupOrder.enumerated().map { ($1, $0) })
        let groupEdges = edgePairs
            .map { (groupKey($0.0), groupKey($0.1)) }
            .filter { $0.0 != $0.1 }

        if let groups = kahn(items: groupOrder, rank: groupRank, edges: groupEdges, breakCycles: false) {
            let nodeRank = Dictionary(uniqueKeysWithValues: sortedNodes.enumerated().map { ($1.nodeKey, $0) })
            return groups.flatMap { group -> [GraphNode] in
                let members = groupMembers[group] ?? []
                let memberKeys = Set(members.map(\.nodeKey))
                let inner = edgePairs.filter { memberKeys.contains($0.0) && memberKeys.contains($0.1) }
                let keys = kahn(items: members.map(\.nodeKey), rank: nodeRank, edges: inner, breakCycles: true) ?? []
                return keys.compactMap { nodeByKey[$0] }
            }
        }
        return stickyOrder(sortedNodes: sortedNodes, edges: edgePairs, projectOfNode: projectOfNode)
    }

    /// Kahn's sort, taking the lowest-ranked ready item each step. Without breakCycles it gives
    /// nil on a cycle; with it, it frees the lowest-ranked remaining item and goes on.
    private static func kahn(
        items: [String],
        rank: [String: Int],
        edges: [(String, String)],
        breakCycles: Bool
    ) -> [String]? {
        var indegree = Dictionary(uniqueKeysWithValues: items.map { ($0, 0) })
        var out: [String: [String]] = [:]
        for (from, to) in edges where indegree[from] != nil && indegree[to] != nil {
            indegree[to, default: 0] += 1
            out[from, default: []].append(to)
        }
        var remaining = Set(items)
        var result: [String] = []
        result.reserveCapacity(items.count)
        let byRank = items.sorted { (rank[$0] ?? .max) < (rank[$1] ?? .max) }
        while !remaining.isEmpty {
            let next = byRank.first { remaining.contains($0) && indegree[$0] == 0 }
                ?? (breakCycles ? byRank.first { remaining.contains($0) } : nil)
            guard let item = next else { return nil }
            remaining.remove(item)
            result.append(item)
            for child in out[item] ?? [] { indegree[child, default: 0] -= 1 }
        }
        return result
    }

    /// Node-by-node topological order that prefers a ready task of the project just placed.
    private static func stickyOrder(
        sortedNodes: [GraphNode],
        edges: [(String, String)],
        projectOfNode: [String: Int64]
    ) -> [GraphNode] {
        var indegree = Dictionary(uniqueKeysWithValues: sortedNodes.map { ($0.nodeKey, 0) })
        var out: [String: [String]] = [:]
        for (from, to) in edges {
            indegree[to, default: 0] += 1
            out[from, default: []].append(to)
        }
        var placed = Set<String>()
        var result: [GraphNode] = []
        result.reserveCapacity(sortedNodes.count)
        var currentProject: Int64?
        while result.count < sortedNodes.count {
            let ready = sortedNodes.filter { !placed.contains($0.nodeKey) && indegree[$0.nodeKey] == 0 }
            let next = currentProject.flatMap { project in
                ready.first { projectOfNode[$0.nodeKey] == project }
            } ?? ready.first ?? sortedNodes.first { !placed.contains($0.nodeKey) }
            guard let node = next else { break }
            placed.insert(node.nodeKey)
            result.append(node)
            currentProject = projectOfNode[node.nodeKey]
            for child in out[node.nodeKey] ?? [] { indegree[child, default: 0] -= 1 }
        }
        return result
    }

    private static func createdAt(_ node: GraphNode) -> Date {
        node.task?.createdAt ?? node.question?.createdAt ?? .distantPast
    }
}
