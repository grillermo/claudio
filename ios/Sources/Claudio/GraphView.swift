import SwiftUI
import ClaudioCore

struct GraphView: View {
    private struct TaskSelection: Identifiable {
        let id: Int64
    }

    @Environment(InboxStore.self) private var store

    var app: String
    /// Gets a follow-up task created from the task details sheet, once that sheet has closed.
    var onCreated: (ClaudioTask) -> Void = { _ in }

    /// Column by default; the branching (dagre) graph is a toolbar choice, kept across launches.
    @AppStorage(GraphLayoutMode.userDefaultsKey) private var layoutMode: GraphLayoutMode = .defaultMode
    /// Only used by the branching layout.
    @State private var direction: GraphDirection = .topBottom
    /// Off by default: the graph shows only tasks that are not done.
    @State private var showDoneTasks = false
    @State private var cachedLayout = GraphLayout(
        size: GraphSize(width: 0, height: 0),
        nodes: [],
        edges: []
    )
    @State private var scale: CGFloat = 1.0
    @State private var lastScale: CGFloat = 1.0
    @State private var offset: CGSize = .zero
    @State private var lastOffset: CGSize = .zero
    /// The canvas's on-screen size, for centering a node.
    @State private var viewportSize: CGSize = .zero
    /// A focus taken from the store once the graph is refreshed, waiting for the canvas to
    /// have a size.
    @State private var pendingFocus: GraphFocusTarget?
    /// The task node flashed after it was brought into view.
    @State private var highlightedTaskID: Int64?

    @State private var selectedTask: TaskSelection?
    /// A follow-up task created from the task details sheet, handed to onCreated once the sheet is gone.
    @State private var createdFollowUp: ClaudioTask?
    @State private var selectedQuestion: Question?
    @State private var selectedEdge: PositionedEdge?
    @State private var connectingForTaskID: Int64?
    @State private var loading = false
    @State private var errorAlert: String?

    private var graph: AppGraph {
        store.graphs[app] ?? AppGraph(app: app)
    }

    /// The graph as drawn: never with answered questions, and without done tasks unless the
    /// filter shows them.
    private var visibleGraph: AppGraph {
        let shown = graph.hidingAnsweredQuestions()
        return showDoneTasks ? shown : shown.hidingDoneTasks()
    }

    /// Which of the body's branches is on screen, for DevLog.
    private var contentState: String {
        if loading && store.graphs[app] == nil { return "spinner" }
        if graph.nodes.isEmpty { return store.graphs[app] == nil ? "empty(unloaded)" : "empty(noTasks)" }
        if visibleGraph.nodes.isEmpty { return "allDone" }
        return cachedLayout.nodes.isEmpty ? "canvas(emptyLayout)" : "canvas"
    }

    /// The state a DevLog record of this graph carries.
    private var logFields: [String: String] {
        [
            "app": app,
            "content": contentState,
            "graph": DevLog.graphState(store, app: app),
            "visibleNodes": String(visibleGraph.nodes.count),
            "layoutNodes": String(cachedLayout.nodes.count),
            "layoutSize": "\(Int(cachedLayout.size.width))x\(Int(cachedLayout.size.height))",
            "viewport": "\(Int(viewportSize.width))x\(Int(viewportSize.height))",
            "offset": "\(Int(offset.width)),\(Int(offset.height))",
            "scale": String(format: "%.2f", Double(scale)),
            "loading": String(loading),
            "focus": DevLog.describe(store.graphFocus),
            "pending": DevLog.describe(pendingFocus),
        ]
    }

    /// The graph, or a placeholder while it loads or has nothing to show.
    /// Kept out of `body` so the Release build type-checks it in time.
    @ViewBuilder
    private var graphContent: some View {
        Group {
            if loading && store.graphs[app] == nil {
                ProgressView()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if graph.nodes.isEmpty {
                ContentUnavailableView {
                    Label("No tasks yet", systemImage: "point.3.connected.trianglepath.dotted")
                } description: {
                    Text("Create a task with New Task in the Inbox to start building the graph for \(app).")
                }
            } else if visibleGraph.nodes.isEmpty {
                ContentUnavailableView {
                    Label("All tasks done", systemImage: "checkmark.circle")
                } description: {
                    Text("Every task in \(app) is done.")
                } actions: {
                    Button("Show Done Tasks") {
                        showDoneTasks = true
                    }
                    .buttonStyle(.borderedProminent)
                }
            } else {
                graphCanvas
            }
        }
    }

    @ToolbarContentBuilder
    private var graphToolbar: some ToolbarContent {
        ToolbarItemGroup(placement: .primaryAction) {
            Menu {
                Picker("Layout", selection: $layoutMode) {
                    Label("Column", systemImage: "list.bullet.rectangle").tag(GraphLayoutMode.column)
                    Label("Graph", systemImage: "point.3.connected.trianglepath.dotted").tag(GraphLayoutMode.branching)
                }
                if layoutMode == .branching {
                    Picker("Direction", selection: $direction) {
                        Label("Top-Bottom", systemImage: "arrow.down.square").tag(GraphDirection.topBottom)
                        Label("Left-Right", systemImage: "arrow.right.square").tag(GraphDirection.leftRight)
                    }
                }
            } label: {
                Label(
                    "Layout: \(layoutMode.title)",
                    systemImage: layoutMode == .column
                        ? "list.bullet.rectangle"
                        : "point.3.connected.trianglepath.dotted"
                )
            }

            Menu {
                Toggle("Show done tasks", isOn: $showDoneTasks)
            } label: {
                Label(
                    "Filter",
                    systemImage: showDoneTasks
                        ? "line.3.horizontal.decrease.circle"
                        : "line.3.horizontal.decrease.circle.fill"
                )
            }

            Button {
                resetViewport()
            } label: {
                Label("Reset Zoom", systemImage: "viewfinder")
            }
        }
    }

    /// Loads this app's graph, with a spinner only when nothing is cached yet.
    private func loadAppGraph() async {
        let needsSpinner = store.graphs[app] == nil
        DevLog.event("graph.appTask.start", logFields.merging(["spinner": String(needsSpinner)]) { a, _ in a })
        if needsSpinner { loading = true }
        defer { if needsSpinner { loading = false } }
        do {
            try await store.loadGraph(app: app)
            DevLog.event("graph.appTask.end", logFields)
        } catch is CancellationError {
            DevLog.event("graph.appTask.cancelled", logFields)
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            DevLog.event("graph.appTask.cancelled", logFields.merging(["error": "URLError.cancelled"]) { a, _ in a })
            return
        } catch {
            DevLog.event("graph.appTask.error", logFields.merging(["error": String(describing: error)]) { a, _ in a })
            errorAlert = error.localizedDescription
        }
    }

    /// The graph with its chrome and lifecycle hooks; `body` adds the sheets and alerts.
    /// Split from `body` so the Release build type-checks each half in time.
    private var graphScreen: some View {
        graphContent
        .safeAreaInset(edge: .top, spacing: 0) {
            if let connectID = connectingForTaskID {
                connectBanner(for: connectID)
            }
        }
        .navigationTitle(app)
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .toolbar { graphToolbar }
        .onAppear {
            DevLog.event("graph.appear", logFields)
            recomputeLayout()
        }
        .onChange(of: contentState) { old, new in
            DevLog.event("graph.content", logFields.merging(["from": old]) { a, _ in a })
        }
        .onChange(of: graph) {
            recomputeLayout()
        }
        .onChange(of: direction) {
            recomputeLayout()
        }
        .onChange(of: layoutMode) {
            recomputeLayout()
        }
        .onChange(of: showDoneTasks) {
            recomputeLayout()
        }
        .task(id: app) { await loadAppGraph() }
    }

    var body: some View {
        graphScreen
        .task(id: store.graphFocus) {
            await takeFocus()
        }
        .onChange(of: viewportSize) {
            DevLog.event("graph.viewport", logFields)
            applyPendingFocus()
        }
        .task(id: highlightedTaskID) {
            guard highlightedTaskID != nil else { return }
            try? await Task.sleep(for: .seconds(2.5))
            guard !Task.isCancelled else { return }
            DevLog.event("graph.highlight.cleared", ["app": app, "task": highlightedTaskID.map { String($0) } ?? "nil"])
            withAnimation(.easeOut(duration: 0.4)) { highlightedTaskID = nil }
        }
        .onDisappear {
            DevLog.event("graph.disappear", logFields)
            if store.activeApp == app {
                store.activeApp = nil
            }
        }
        .sheet(item: $selectedTask, onDismiss: {
            guard let created = createdFollowUp else { return }
            createdFollowUp = nil
            onCreated(created)
        }) { selection in
            TaskDetailsSheet(
                app: app,
                taskID: selection.id,
                onFollowUpCreated: { created in
                    createdFollowUp = created
                    selectedTask = nil
                },
                onDelete: { _ in
                    selectedTask = nil
                },
                onStartConnect: { taskID in
                    // From a dependency pushed inside the sheet, dismiss() only pops it.
                    selectedTask = nil
                    connectingForTaskID = taskID
                }
            )
        }
        .sheet(item: $selectedQuestion) { question in
            NavigationStack {
                QuestionDetailView(question: question)
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("Done") {
                                selectedQuestion = nil
                            }
                        }
                    }
            }
        }
        .sheet(item: $selectedEdge) { edge in
            EdgeDetailSheet(app: app, positionedEdge: edge, graph: graph)
        }
        .alert(
            "Error",
            isPresented: Binding(
                get: { errorAlert != nil },
                set: { if !$0 { errorAlert = nil } }
            )
        ) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(errorAlert ?? "")
        }
    }

    private var graphCanvas: some View {
        let currentLayout = cachedLayout
        let contentWidth = max(CGFloat(currentLayout.size.width), 1)
        let contentHeight = max(CGFloat(currentLayout.size.height), 1)

        return GeometryReader { proxy in
            ZStack(alignment: .topLeading) {
                Canvas { context, _ in
                    drawClusters(in: &context, clusters: currentLayout.clusters)
                    drawEdges(in: &context, edges: currentLayout.edges)
                }
                .frame(width: contentWidth, height: contentHeight)
                .contentShape(Rectangle())
                .onTapGesture { location in
                    guard connectingForTaskID == nil else { return }
                    if let hit = currentLayout.edge(
                        near: GraphPoint(x: location.x, y: location.y),
                        maxDistance: 18 / Double(scale)
                    ) {
                        selectedEdge = hit
                    }
                }

                ForEach(currentLayout.clusters) { cluster in
                    let draftCount = graph.draftTaskIDs(inProject: cluster.project.id).count
                    let approve = projectApproveHandler(for: cluster.project.id)
                    ProjectClusterHeader(project: cluster.project, draftCount: draftCount, onApprove: approve)
                        .frame(
                            width: CGFloat(cluster.titleFrame.width),
                            height: CGFloat(cluster.titleFrame.height)
                        )
                        .position(
                            x: CGFloat(cluster.titleFrame.midX),
                            y: CGFloat(cluster.titleFrame.midY)
                        )
                        // Only the Approve button takes taps; the rest of the band is see-through.
                        .allowsHitTesting(draftCount > 0 && approve != nil)
                }

                ForEach(currentLayout.nodes) { positionedNode in
                    nodeCard(for: positionedNode)
                        .position(
                            x: CGFloat(positionedNode.center.x),
                            y: CGFloat(positionedNode.center.y)
                        )
                }
            }
            .frame(width: contentWidth, height: contentHeight, alignment: .topLeading)
            .scaleEffect(scale, anchor: .topLeading)
            .offset(offset)
            .frame(width: proxy.size.width, height: proxy.size.height, alignment: .topLeading)
            .contentShape(Rectangle())
            .clipped()
            .gesture(panGesture)
            .simultaneousGesture(zoomGesture(viewportSize: proxy.size))
            .onGeometryChange(for: CGSize.self, of: { $0.size }) { size in
                viewportSize = size
            }
        }
    }

    /// Takes the store's focus when it is for this app: refreshes the graph so the new node is
    /// in it, then centers it once the canvas has a size.
    private func takeFocus() async {
        guard let focus = store.graphFocus, focus.app == app else {
            if store.graphFocus != nil {
                DevLog.event("graph.takeFocus.otherApp", logFields)
            }
            return
        }
        DevLog.event("graph.takeFocus.start", logFields)
        try? await store.loadGraph(app: app)
        guard !Task.isCancelled else {
            DevLog.event("graph.takeFocus.cancelled", logFields.merging(["target": DevLog.describe(focus)]) { a, _ in a })
            return
        }
        // A done task is hidden by default; show done tasks rather than miss the node.
        let inGraph = graph.nodes.contains(where: { $0.nodeKey == focus.nodeKey })
        if !showDoneTasks, inGraph,
           !visibleGraph.nodes.contains(where: { $0.nodeKey == focus.nodeKey }) {
            DevLog.event("graph.takeFocus.showDone", ["app": app, "target": DevLog.describe(focus)])
            showDoneTasks = true
        }
        recomputeLayout()
        pendingFocus = focus
        DevLog.event("graph.takeFocus.pending", logFields.merging(["nodeInGraph": String(inGraph)]) { a, _ in a })
        applyPendingFocus()
        // Last: clearing it changes this task's id, which cancels it.
        if store.graphFocus == focus { store.graphFocus = nil }
        DevLog.event("graph.takeFocus.end", logFields)
    }

    /// Centers and highlights the pending task node. Without a node on the graph it just stays
    /// on the graph as it is.
    private func applyPendingFocus() {
        guard let focus = pendingFocus else { return }
        guard viewportSize.width > 0, viewportSize.height > 0 else {
            DevLog.event("graph.focus.waitViewport", logFields)
            return
        }
        pendingFocus = nil
        guard let target = GraphViewport.focusOffset(
            forTask: focus.taskID,
            in: cachedLayout,
            scale: Double(scale),
            viewport: GraphSize(width: Double(viewportSize.width), height: Double(viewportSize.height))
        ) else {
            DevLog.event("graph.focus.noNode", logFields.merging(["target": DevLog.describe(focus)]) { a, _ in a })
            return
        }
        withAnimation(.easeInOut(duration: 0.35)) {
            offset = CGSize(width: target.x, height: target.y)
            highlightedTaskID = focus.taskID
        }
        lastOffset = offset
        DevLog.event("graph.focus.applied", logFields.merging([
            "target": DevLog.describe(focus), "highlight": String(focus.taskID),
        ]) { a, _ in a })
    }

    private var panGesture: some Gesture {
        DragGesture(minimumDistance: 6)
            .onChanged { value in
                offset = CGSize(
                    width: lastOffset.width + value.translation.width,
                    height: lastOffset.height + value.translation.height
                )
            }
            .onEnded { _ in
                lastOffset = offset
            }
    }

    private func zoomGesture(viewportSize: CGSize) -> some Gesture {
        MagnifyGesture()
            .onChanged { value in
                let newScale = min(max(lastScale * value.magnification, 0.4), 2.0)
                let ratio = newScale / lastScale
                let centerX = viewportSize.width / 2
                let centerY = viewportSize.height / 2
                scale = newScale
                offset = CGSize(
                    width: centerX - ratio * (centerX - lastOffset.width),
                    height: centerY - ratio * (centerY - lastOffset.height)
                )
            }
            .onEnded { _ in
                lastScale = scale
                lastOffset = offset
            }
    }

    private func recomputeLayout() {
        do {
            cachedLayout = try GraphLayout.compute(for: visibleGraph, mode: layoutMode, direction: direction)
        } catch {
            DevLog.event("graph.layout.error", ["app": app, "error": String(describing: error)])
            cachedLayout = GraphLayout(size: GraphSize(width: 0, height: 0), nodes: [], edges: [])
        }
        DevLog.event("graph.layout", logFields.merging([
            "edges": String(cachedLayout.edges.count), "empty": String(cachedLayout.nodes.isEmpty),
            "mode": String(describing: layoutMode),
        ]) { a, _ in a })
    }

    private func approveHandler(for taskID: Int64) -> (@MainActor () -> Void)? {
        guard connectingForTaskID == nil else { return nil }
        return {
            Task { await approveTask(taskID) }
        }
    }

    private func projectApproveHandler(for projectID: Int64) -> (@MainActor () -> Void)? {
        guard connectingForTaskID == nil else { return nil }
        return {
            Task { await approveProject(projectID) }
        }
    }

    @ViewBuilder
    private func nodeCard(for positionedNode: PositionedNode) -> some View {
        switch (positionedNode.node.kind, positionedNode.node.task, positionedNode.node.question) {
        case ("task", let task?, _):
            TaskNodeCard(
                task: task,
                isSelected: selectedTask?.id == task.id || connectingForTaskID == task.id,
                isConnectTarget: connectingForTaskID != nil && connectingForTaskID != task.id,
                isHighlighted: highlightedTaskID == task.id,
                onApprove: approveHandler(for: task.id)
            )
            .onTapGesture {
                handleNodeTap(kind: "task", id: task.id, question: nil)
            }
            .contextMenu {
                CopySessionMenuItem(task: task)
                Button(role: .destructive) {
                    Task { await deleteTask(task.id) }
                } label: {
                    Label("Delete", systemImage: "trash")
                }
            }
        case ("question", _, let question?):
            QuestionNodeCard(
                question: question,
                isSelected: selectedQuestion?.id == question.id,
                isConnectTarget: connectingForTaskID != nil
            )
            .onTapGesture {
                handleNodeTap(kind: "question", id: question.id, question: question)
            }
        default:
            EmptyView()
        }
    }

    private func connectBanner(for taskID: Int64) -> some View {
        HStack(spacing: 12) {
            Image(systemName: "link.badge.plus")
                .foregroundStyle(.tint)
            Text("Tap an upstream task or question for #\(taskID)")
                .font(.subheadline.weight(.medium))
                .lineLimit(2)
            Spacer(minLength: 8)
            Button("Cancel") {
                connectingForTaskID = nil
            }
            .buttonStyle(.bordered)
            .controlSize(.small)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(.regularMaterial)
        .overlay(alignment: .bottom) {
            Divider()
        }
    }

    private func handleNodeTap(kind: String, id: Int64, question: Question?) {
        if let targetTaskID = connectingForTaskID {
            guard !(kind == "task" && id == targetTaskID) else { return }
            connectingForTaskID = nil
            Task {
                do {
                    try await store.addDependency(
                        taskId: targetTaskID,
                        app: app,
                        depKind: kind,
                        depId: id
                    )
                } catch {
                    errorAlert = error.localizedDescription
                }
            }
            return
        }

        if kind == "task" {
            selectedTask = TaskSelection(id: id)
        } else if kind == "question", let question {
            selectedQuestion = question
        }
    }

    private func approveTask(_ taskID: Int64) async {
        do {
            try await store.updateTask(taskID, app: app, status: "queued")
        } catch {
            errorAlert = error.localizedDescription
        }
    }

    private func approveProject(_ projectID: Int64) async {
        do {
            try await store.approveProject(projectID, app: app)
        } catch {
            errorAlert = error.localizedDescription
        }
    }

    private func deleteTask(_ taskID: Int64) async {
        if connectingForTaskID == taskID {
            connectingForTaskID = nil
        }
        if selectedTask?.id == taskID {
            selectedTask = nil
        }
        do {
            try await store.deleteTask(taskID, app: app)
        } catch {
            errorAlert = error.localizedDescription
        }
    }

    private func resetViewport() {
        scale = 1.0
        lastScale = 1.0
        offset = .zero
        lastOffset = .zero
    }

    private func drawClusters(in context: inout GraphicsContext, clusters: [ProjectCluster]) {
        for cluster in clusters {
            let f = cluster.frame
            let shape = Path(
                roundedRect: CGRect(x: f.x, y: f.y, width: f.width, height: f.height),
                cornerRadius: 16,
                style: .continuous
            )
            let color = projectStatusColor(cluster.project.status)
            context.fill(shape, with: .color(color.opacity(0.06)))
            context.stroke(shape, with: .color(color.opacity(0.45)), style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
        }
    }

    private func drawEdges(in context: inout GraphicsContext, edges: [PositionedEdge]) {
        for positionedEdge in edges {
            let pts = positionedEdge.points.map { CGPoint(x: $0.x, y: $0.y) }
            guard pts.count >= 2 else { continue }

            let color = edgeColor(for: positionedEdge)
            let style = edgeStrokeStyle(for: positionedEdge.edge)

            var path = Path()
            path.move(to: pts[0])
            if pts.count == 2 {
                path.addLine(to: pts[1])
            } else if pts.count == 3 {
                path.addQuadCurve(to: pts[2], control: pts[1])
            } else {
                for index in 1..<(pts.count - 1) {
                    let control = pts[index]
                    if index < pts.count - 2 {
                        let next = pts[index + 1]
                        let mid = CGPoint(x: (control.x + next.x) / 2, y: (control.y + next.y) / 2)
                        path.addQuadCurve(to: mid, control: control)
                    } else {
                        path.addQuadCurve(to: pts[pts.count - 1], control: control)
                    }
                }
            }

            context.stroke(path, with: .color(color), style: style)

            if let arrow = arrowheadPath(points: pts, length: positionedEdge.edge.isAskedBy ? 7 : 9) {
                context.fill(arrow, with: .color(color))
            }
        }
    }

    private func edgeColor(for positionedEdge: PositionedEdge) -> Color {
        if positionedEdge.edge.isAskedBy {
            return .secondary.opacity(0.6)
        }
        if positionedEdge.satisfied {
            return .green
        }
        if positionedEdge.edge.fromKind == "question" {
            return .orange
        }
        return .secondary
    }

    private func edgeStrokeStyle(for edge: GraphEdge) -> StrokeStyle {
        if edge.isAskedBy {
            return StrokeStyle(lineWidth: 1.25, lineCap: .round, lineJoin: .round, dash: [2, 4])
        }
        if edge.isOrchestrator {
            return StrokeStyle(lineWidth: 2, lineCap: .round, lineJoin: .round, dash: [6, 4])
        }
        return StrokeStyle(lineWidth: 2, lineCap: .round, lineJoin: .round)
    }

    private func arrowheadPath(points: [CGPoint], length: CGFloat) -> Path? {
        guard let tip = points.last else { return nil }
        guard let prev = points.dropLast().last(where: { hypot(tip.x - $0.x, tip.y - $0.y) > 0.001 }) else {
            return nil
        }

        let angle = atan2(tip.y - prev.y, tip.x - prev.x)
        let spread: CGFloat = .pi / 6
        let left = CGPoint(
            x: tip.x - length * cos(angle - spread),
            y: tip.y - length * sin(angle - spread)
        )
        let right = CGPoint(
            x: tip.x - length * cos(angle + spread),
            y: tip.y - length * sin(angle + spread)
        )

        var path = Path()
        path.move(to: tip)
        path.addLine(to: left)
        path.addLine(to: right)
        path.closeSubpath()
        return path
    }
}
