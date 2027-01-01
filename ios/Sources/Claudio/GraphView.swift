import SwiftUI
import ClaudioCore

struct GraphView: View {
    private struct TaskSelection: Identifiable {
        let id: Int64
    }

    /// An arrow being dragged: a new one out of a card's anchor, or the tip of an existing one.
    /// It keeps the pointer in viewport coordinates, so the canvas can pan under it.
    private struct ConnectDrag {
        enum Source {
            case anchor(nodeKey: String, side: GraphAnchorSide)
            /// `grabbedAt` is where the drag started, in layout coordinates.
            case tip(edgeKey: String, grabbedAt: GraphPoint)
        }

        let id = UUID()
        let source: Source
        var pointer: CGPoint
    }

    /// What letting go of a ConnectDrag does.
    private enum ConnectDrop {
        case connect(GraphConnection, targetKey: String)
        case moveTip(GraphTipDrop)

        /// The card that takes the drop.
        var targetKey: String? {
            switch self {
            case .connect(_, let key), .moveTip(.repoint(_, _, let key)): key
            case .moveTip(.detach): nil
            }
        }
    }

    /// What the one-finger (or mouse) drag in progress does, decided where it starts.
    private enum CanvasDrag {
        case pan
        case connect(ConnectDrag)
        /// A connect that a pinch interrupted: the rest of the drag does nothing.
        case abandoned
    }

    #if os(iOS)
    /// Half the side of an anchor's or arrow tip's touch target, in screen points.
    private static let handleReach: CGFloat = 22
    #else
    private static let handleReach: CGFloat = 14
    #endif

    @Environment(InboxStore.self) private var store

    var app: String
    /// Gets a follow-up task created from the task details sheet, once that sheet has closed.
    var onCreated: (ClaudioTask) -> Void = { _ in }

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
    @State private var canvasDrag: CanvasDrag?
    /// Goes back to false also when the system cancels the drag, which never calls onEnded.
    @GestureState private var isDragging = false
    /// The canvas's on-screen size, for centering a node.
    @State private var viewportSize: CGSize = .zero
    /// A focus taken from the store once the graph is refreshed, waiting for the canvas to
    /// have a size.
    @State private var pendingFocus: GraphFocusTarget?
    /// Set by a task's "Show in app graph": only that task's graph is drawn, until Show all or
    /// a focus that does not isolate.
    @State private var isolation: GraphFocusTarget?
    /// The task node flashed after it was brought into view.
    @State private var highlightedTaskID: Int64?

    /// The task whose delete, picked in a node's menu, waits for confirmation.
    @State private var deletingTask: ClaudioTask?
    @State private var selectedTask: TaskSelection?
    /// A follow-up task created from the task details sheet, handed to onCreated once the sheet is gone.
    @State private var createdFollowUp: ClaudioTask?
    @State private var selectedQuestion: Question?
    @State private var selectedEdge: PositionedEdge?
    @State private var feedbackTarget: ProjectFeedbackTarget?
    @State private var connectingForTaskID: Int64?
    @State private var loading = false
    @State private var errorAlert: String?

    private var graph: AppGraph {
        store.graphs[app] ?? AppGraph(app: app)
    }

    /// The isolated task's own graph, or nil when nothing is isolated or its task is not on the
    /// graph (then the full graph shows).
    private var isolatedGraph: AppGraph? {
        guard let isolation, isolation.app == app else { return nil }
        return graph.hidingAnsweredQuestions().isolated(toTask: isolation.taskID)
    }

    /// The graph as drawn: never with answered questions, and without done tasks unless the
    /// filter shows them. An isolated graph keeps its done tasks.
    private var visibleGraph: AppGraph {
        if let isolatedGraph { return isolatedGraph }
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
            "isolation": DevLog.describe(isolation),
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
                    Text("Create a task with New Task to start building the graph for \(app).")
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

    #if os(iOS)
    /// The graph's own controls in one menu, so the plug and the three-dot menu fit beside it
    /// on a narrow iPhone.
    private var graphMenu: some View {
        Menu {
            doneTasksToggle
            Button("Reset Zoom", systemImage: "viewfinder") { resetViewport() }
        } label: {
            Label("Graph options", systemImage: "slider.horizontal.3")
        }
    }
    #else
    @ToolbarContentBuilder
    private var graphToolbar: some ToolbarContent {
        ToolbarItemGroup(placement: .primaryAction) {
            Menu {
                doneTasksToggle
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
    #endif

    /// Off limits while one task's graph is isolated: that always shows its done tasks.
    private var doneTasksToggle: some View {
        Toggle("Show done tasks", isOn: $showDoneTasks)
            .disabled(isolatedGraph != nil)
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
            VStack(spacing: 0) {
                if let isolatedGraph {
                    isolationBanner(for: isolatedGraph)
                }
                if let connectID = connectingForTaskID {
                    connectBanner(for: connectID)
                }
            }
        }
        .navigationTitle(app)
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        .statusToolbar { graphMenu }
        #else
        .toolbar { graphToolbar }
        #endif
        .onAppear {
            DevLog.event("graph.appear", logFields)
            recomputeLayout()
        }
        .onChange(of: contentState) { old, new in
            DevLog.event("graph.content", logFields.merging(["from": old]) { a, _ in a })
        }
        .onChange(of: graph) {
            graphChanged()
        }
        .onChange(of: app) {
            isolation = nil
            canvasDrag = nil
        }
        .onChange(of: showDoneTasks) {
            recomputeLayout()
        }
        .task(id: app) { await loadAppGraph() }
        .watchesGraph(of: app, in: store)
        #if os(macOS)
        .focusedSceneValue(\.focusedGraph, menuActions)
        #endif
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
            .sheetScreens()
            #if os(macOS)
            .frame(minWidth: 440, idealWidth: 540, minHeight: 320, idealHeight: 540)
            #endif
        }
        .confirmationDialog(
            deletingTask.map { "Delete task #\($0.id)?" } ?? "",
            isPresented: Binding(get: { deletingTask != nil }, set: { if !$0 { deletingTask = nil } }),
            titleVisibility: .visible,
            presenting: deletingTask
        ) { task in
            Button("Delete", role: .destructive) { Task { await deleteTask(task) } }
        } message: { task in
            Text(TaskDetails.deleteMessage(for: task, in: graph))
        }
        .sheet(item: $selectedEdge) { edge in
            EdgeDetailSheet(app: app, positionedEdge: edge, graph: graph)
        }
        .sheet(item: $feedbackTarget) { target in
            VoiceTaskSheet(origin: .projectFeedback(target))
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
        let drop = connectDrag.flatMap { connectDrop(for: $0) }
        let dropKey = drop?.targetKey
        // The live arrow stands in for an edge whose tip is being dragged.
        let drawnEdges = currentLayout.edges.filter { $0.edge.edgeKey != draggedEdgeKey }

        return GeometryReader { proxy in
            ZStack(alignment: .topLeading) {
                Canvas { context, _ in
                    drawClusters(in: &context, clusters: currentLayout.clusters)
                    drawEdges(in: &context, edges: drawnEdges)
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
                    let giveFeedback = projectFeedbackHandler(for: cluster.project)
                    ProjectClusterHeader(
                        project: cluster.project,
                        draftCount: draftCount,
                        onApprove: approve,
                        onGiveFeedback: giveFeedback
                    )
                        .frame(
                            width: CGFloat(cluster.titleFrame.width),
                            height: CGFloat(cluster.titleFrame.height)
                        )
                        .position(
                            x: CGFloat(cluster.titleFrame.midX),
                            y: CGFloat(cluster.titleFrame.midY)
                        )
                        // Only the header's buttons take taps; the rest of the band is see-through.
                        .allowsHitTesting((draftCount > 0 && approve != nil) || giveFeedback != nil)
                }

                ForEach(currentLayout.nodes) { positionedNode in
                    nodeCard(for: positionedNode, isDropTarget: positionedNode.node.nodeKey == dropKey)
                        .position(
                            x: CGFloat(positionedNode.center.x),
                            y: CGFloat(positionedNode.center.y)
                        )
                }

                // Tap-to-connect takes taps on whole cards; no anchors meanwhile.
                if connectingForTaskID == nil {
                    ForEach(currentLayout.anchors) { anchor in
                        GraphAnchorDot(isActive: isDragSource(anchor))
                            .position(x: CGFloat(anchor.position.x), y: CGFloat(anchor.position.y))
                    }
                }
            }
            .frame(width: contentWidth, height: contentHeight, alignment: .topLeading)
            .scaleEffect(scale, anchor: .topLeading)
            .offset(offset)
            .frame(width: proxy.size.width, height: proxy.size.height, alignment: .topLeading)
            .overlay { connectorOverlay(drop: drop) }
            .contentShape(Rectangle())
            .clipped()
            .gesture(dragGesture)
            .simultaneousGesture(zoomGesture(viewportSize: proxy.size))
            #if os(macOS)
            .onScrollPan(scrolled)
            #endif
            .onGeometryChange(for: CGSize.self, of: { $0.size }) { size in
                viewportSize = size
            }
            .onChange(of: isDragging) { _, dragging in
                if !dragging { Task { clearCancelledDrag() } }
            }
            .task(id: connectDrag?.id) { await autoPanWhileConnecting() }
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
        // Before the refresh, so the previous filter never shows meanwhile.
        setIsolation(focus.isolates ? focus : nil, revealing: focus.taskID)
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

    /// Isolates a task's graph, or shows the full one again (nil), and moves the canvas to
    /// `taskID`: the layout changes size, so the old offset could leave it off screen.
    private func setIsolation(_ target: GraphFocusTarget?, revealing taskID: Int64) {
        guard isolation != target else { return }
        isolation = target
        recomputeLayout()
        if !center(onTask: taskID) { resetViewport() }
        DevLog.event("graph.isolation", logFields.merging([
            "isolated": String(isolatedGraph != nil), "totalNodes": String(graph.nodes.count),
        ]) { a, _ in a })
    }

    /// The store has a new graph for this app: lay it out, drop an isolation whose task is gone
    /// from it, and center a focus that was waiting for the graph.
    private func graphChanged() {
        if let isolation, store.graphs[app] != nil, isolatedGraph == nil {
            setIsolation(nil, revealing: isolation.taskID)
        } else {
            recomputeLayout()
        }
        applyPendingFocus()
    }

    /// Pans so the task's node is mid-viewport; false when it is not drawn or there is no size yet.
    private func center(onTask taskID: Int64) -> Bool {
        guard viewportSize.width > 0, viewportSize.height > 0,
              let target = GraphViewport.focusOffset(
                forTask: taskID,
                in: cachedLayout,
                scale: Double(scale),
                viewport: GraphSize(width: Double(viewportSize.width), height: Double(viewportSize.height))
              ) else { return false }
        offset = CGSize(width: target.x, height: target.y)
        lastOffset = offset
        return true
    }

    /// Centers and highlights the pending task node. Without a node on the graph it just stays
    /// on the graph as it is.
    private func applyPendingFocus() {
        guard let focus = pendingFocus else { return }
        guard viewportSize.width > 0, viewportSize.height > 0 else {
            DevLog.event("graph.focus.waitViewport", logFields)
            return
        }
        // takeFocus's own load is dropped when a newer one started; that one brings the graph.
        guard store.graphs[app] != nil else {
            DevLog.event("graph.focus.waitGraph", logFields)
            return
        }
        pendingFocus = nil
        let centered = withAnimation(.easeInOut(duration: 0.35)) {
            guard center(onTask: focus.taskID) else { return false }
            highlightedTaskID = focus.taskID
            return true
        }
        guard centered else {
            DevLog.event("graph.focus.noNode", logFields.merging(["target": DevLog.describe(focus)]) { a, _ in a })
            return
        }
        DevLog.event("graph.focus.applied", logFields.merging([
            "target": DevLog.describe(focus), "highlight": String(focus.taskID),
        ]) { a, _ in a })
    }

    /// Pans the canvas, connects two cards when it starts on an anchor, or moves an edge when it
    /// starts on an arrow tip. One gesture decides for all, so they never compete, and taps near
    /// an anchor or tip still reach the card or edge.
    private var dragGesture: some Gesture {
        DragGesture(minimumDistance: 6)
            .updating($isDragging) { _, dragging, _ in dragging = true }
            .onChanged { value in
                switch canvasDrag ?? startDrag(at: value.startLocation) {
                case .pan:
                    canvasDrag = .pan
                    offset = CGSize(
                        width: lastOffset.width + value.translation.width,
                        height: lastOffset.height + value.translation.height
                    )
                case .connect(var drag):
                    drag.pointer = value.location
                    canvasDrag = .connect(drag)
                case .abandoned:
                    break
                }
            }
            .onEnded { value in
                if case .connect(var drag) = canvasDrag {
                    drag.pointer = value.location
                    switch connectDrop(for: drag) {
                    case .connect(let connection, _): connect(connection)
                    case .moveTip(let tipDrop): moveTip(tipDrop)
                    case nil: break
                    }
                }
                canvasDrag = nil
                lastOffset = offset
            }
    }

    private func startDrag(at location: CGPoint) -> CanvasDrag {
        let point = layoutPoint(at: location)
        guard connectingForTaskID == nil,
              let handle = cachedLayout.dragHandle(near: point, reach: Double(Self.handleReach / scale))
        else { return .pan }
        switch handle {
        case .anchor(let anchor):
            return .connect(ConnectDrag(source: .anchor(nodeKey: anchor.nodeKey, side: anchor.side), pointer: location))
        case .tip(let edge):
            return .connect(ConnectDrag(source: .tip(edgeKey: edge.edge.edgeKey, grabbedAt: point), pointer: location))
        }
    }

    /// Ends a drag the system cancelled. Runs after onEnded, which has already cleared a drag
    /// that ended normally.
    private func clearCancelledDrag() {
        guard !isDragging, canvasDrag != nil else { return }
        canvasDrag = nil
        lastOffset = offset
    }

    private var connectDrag: ConnectDrag? {
        if case .connect(let drag) = canvasDrag { return drag }
        return nil
    }

    private func isDragSource(_ anchor: GraphAnchor) -> Bool {
        guard case .anchor(let nodeKey, let side) = connectDrag?.source else { return false }
        return nodeKey == anchor.nodeKey && side == anchor.side
    }

    /// The edge whose tip is being dragged.
    private var draggedEdgeKey: String? {
        if case .tip(let edgeKey, _) = connectDrag?.source { return edgeKey }
        return nil
    }

    private var canvasOffset: GraphPoint {
        GraphPoint(x: Double(offset.width), y: Double(offset.height))
    }

    private func layoutPoint(at location: CGPoint) -> GraphPoint {
        GraphViewport.layoutPoint(
            at: GraphPoint(x: Double(location.x), y: Double(location.y)),
            scale: Double(scale),
            offset: canvasOffset
        )
    }

    /// What a drop of the drag would do where it is now; nil when it would change nothing.
    private func connectDrop(for drag: ConnectDrag) -> ConnectDrop? {
        let point = layoutPoint(at: drag.pointer)
        switch drag.source {
        case .anchor(let nodeKey, let side):
            guard let target = cachedLayout.node(at: point)?.node.nodeKey,
                  let connection = graph.connection(fromNode: nodeKey, side: side, to: target)
            else { return nil }
            return .connect(connection, targetKey: target)
        case .tip(let edgeKey, let grabbedAt):
            // Let go over the bars around the canvas: nothing was aimed at, so keep the edge.
            guard CGRect(origin: .zero, size: viewportSize).contains(drag.pointer) else { return nil }
            return cachedLayout.tipDrop(
                ofEdge: edgeKey,
                grabbedAt: grabbedAt,
                at: point,
                reach: Double(Self.handleReach / scale),
                in: graph
            ).map { .moveTip($0) }
        }
    }

    /// Pans up or down while a connect drag is held near the top or bottom of the viewport.
    private func autoPanWhileConnecting() async {
        guard connectDrag != nil else { return }
        let clock = ContinuousClock()
        var last = clock.now
        while !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(16))
            guard !Task.isCancelled, let drag = connectDrag else { return }
            let now = clock.now
            let elapsed = (now - last) / .seconds(1)
            last = now
            let y = CGFloat(GraphViewport.autoPannedOffsetY(
                Double(offset.height),
                pointerY: Double(drag.pointer.y),
                viewportHeight: Double(viewportSize.height),
                contentHeight: cachedLayout.size.height,
                scale: Double(scale),
                elapsed: elapsed
            ))
            guard y != offset.height else { continue }
            offset.height = y
            lastOffset = offset
        }
    }

    /// The ends of a drag's live arrow in viewport coordinates, the waiting task's last; nil once
    /// what it was dragged from is gone.
    private func connectorPoints(for drag: ConnectDrag) -> [CGPoint]? {
        func onScreen(_ point: GraphPoint) -> CGPoint {
            let p = GraphViewport.viewportPoint(of: point, scale: Double(scale), offset: canvasOffset)
            return CGPoint(x: p.x, y: p.y)
        }
        switch drag.source {
        case .anchor(let nodeKey, let side):
            guard let anchor = cachedLayout.anchor(ofNode: nodeKey, side: side) else { return nil }
            let start = onScreen(anchor.position)
            return side == .upstream ? [start, drag.pointer] : [drag.pointer, start]
        case .tip(let edgeKey, _):
            guard let start = cachedLayout.edges.first(where: { $0.edge.edgeKey == edgeKey })?.points.first else { return nil }
            return [onScreen(start), drag.pointer]
        }
    }

    /// The live arrow of a connect drag, drawn over the viewport so it can leave the layout's
    /// bounds. Solid over a valid target, dashed elsewhere, and red where letting go deletes the
    /// edge. It points at the task that waits.
    @ViewBuilder
    private func connectorOverlay(drop: ConnectDrop?) -> some View {
        if let drag = connectDrag, let points = connectorPoints(for: drag) {
            let color: Color = if case .moveTip(.detach) = drop { .red } else { .accentColor }
            Canvas { context, _ in
                var line = Path()
                line.addLines(points)
                context.stroke(line, with: .color(color), style: StrokeStyle(
                    lineWidth: 2.5, lineCap: .round, dash: drop?.targetKey != nil ? [] : [6, 5]
                ))
                if let arrow = arrowheadPath(points: points, length: 12) {
                    context.fill(arrow, with: .color(color))
                }
            }
            .allowsHitTesting(false)
        }
    }

    private func zoomGesture(viewportSize: CGSize) -> some Gesture {
        MagnifyGesture()
            .onChanged { value in
                if connectDrag != nil {
                    // A second finger came down: this is a pinch, not a connect. Auto-pan may
                    // have moved the canvas since the last gesture ended.
                    canvasDrag = .abandoned
                    lastOffset = offset
                }
                let zoomed = GraphViewport.zoomed(
                    scale: Double(lastScale),
                    offset: GraphPoint(x: Double(lastOffset.width), y: Double(lastOffset.height)),
                    by: Double(value.magnification),
                    around: GraphPoint(x: Double(viewportSize.width / 2), y: Double(viewportSize.height / 2))
                )
                scale = CGFloat(zoomed.scale)
                offset = CGSize(width: zoomed.offset.x, height: zoomed.offset.y)
            }
            .onEnded { _ in
                lastScale = scale
                lastOffset = offset
            }
    }

    private func recomputeLayout() {
        cachedLayout = GraphLayout.column(for: visibleGraph)
        DevLog.event("graph.layout", logFields.merging([
            "edges": String(cachedLayout.edges.count), "empty": String(cachedLayout.nodes.isEmpty),
        ]) { a, _ in a })
    }

    private func approveHandler(for task: ClaudioTask) -> (@MainActor () -> Void)? {
        guard connectingForTaskID == nil else { return nil }
        return {
            Task { await approveTask(task) }
        }
    }

    private func projectApproveHandler(for projectID: Int64) -> (@MainActor () -> Void)? {
        guard connectingForTaskID == nil else { return nil }
        let shown = graph.draftTaskIDs(inProject: projectID)
        return {
            Task { await approveProject(projectID, taskIDs: shown) }
        }
    }

    private func projectFeedbackHandler(for project: Project) -> (@MainActor () -> Void)? {
        guard connectingForTaskID == nil else { return nil }
        return {
            feedbackTarget = ProjectFeedbackTarget(project: project)
        }
    }

    @ViewBuilder
    private func nodeCard(for positionedNode: PositionedNode, isDropTarget: Bool) -> some View {
        switch (positionedNode.node.kind, positionedNode.node.task, positionedNode.node.question) {
        case ("task", let task?, _):
            TaskNodeCard(
                task: task,
                isSelected: selectedTask?.id == task.id || connectingForTaskID == task.id,
                isConnectTarget: isDropTarget || (connectingForTaskID != nil && connectingForTaskID != task.id),
                isHighlighted: highlightedTaskID == task.id,
                onApprove: approveHandler(for: task)
            )
            .onTapGesture {
                handleNodeTap(kind: "task", id: task.id, question: nil)
            }
            .contextMenu {
                #if os(macOS)
                // A click opens the details too; the menu says so on the Mac.
                Button("Open Details", systemImage: "info.circle") {
                    handleNodeTap(kind: "task", id: task.id, question: nil)
                }
                .disabled(connectingForTaskID != nil)
                #endif
                CopySessionMenuItem(task: task)
                Button(role: .destructive) {
                    deletingTask = task
                } label: {
                    Label("Delete", systemImage: "trash")
                }
            }
        case ("question", _, let question?):
            QuestionNodeCard(
                question: question,
                isSelected: selectedQuestion?.id == question.id,
                isConnectTarget: isDropTarget || connectingForTaskID != nil
            )
            .onTapGesture {
                handleNodeTap(kind: "question", id: question.id, question: question)
            }
        default:
            EmptyView()
        }
    }

    /// Says the graph is filtered to one task's graph, with the way back to the full one.
    private func isolationBanner(for shown: AppGraph) -> some View {
        let hasProject = shown.nodes.contains { $0.task?.id == isolation?.taskID && $0.task?.projectId != nil }
        return HStack(spacing: 12) {
            Image(systemName: "line.3.horizontal.decrease.circle.fill")
                .foregroundStyle(.tint)
            Text(hasProject ? "Showing one project" : "Showing linked tasks only")
                .font(.subheadline.weight(.medium))
            Spacer(minLength: 8)
            Button("Show all") {
                if let isolation { setIsolation(nil, revealing: isolation.taskID) }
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
            connect(GraphConnection(taskID: targetTaskID, depKind: kind, depID: id))
            return
        }

        if kind == "task" {
            selectedTask = TaskSelection(id: id)
        } else if kind == "question", let question {
            selectedQuestion = question
        }
    }

    private func connect(_ connection: GraphConnection) {
        Task {
            do {
                try await store.addDependency(
                    taskId: connection.taskID,
                    app: app,
                    depKind: connection.depKind,
                    depId: connection.depID
                )
            } catch {
                errorAlert = error.localizedDescription
            }
        }
    }

    private func moveTip(_ drop: GraphTipDrop) {
        Task {
            do {
                switch drop {
                case .repoint(let id, let taskID, _):
                    try await store.repointDependency(id, to: taskID, app: app)
                case .detach(let id):
                    try await store.deleteDependency(id, app: app)
                }
            } catch {
                errorAlert = error.localizedDescription
            }
        }
    }

    private func approveTask(_ task: ClaudioTask) async {
        do {
            try await store.fire(TaskDisplay.approveTrigger, on: task)
        } catch {
            errorAlert = error.localizedDescription
        }
    }

    private func approveProject(_ projectID: Int64, taskIDs: [Int64]) async {
        do {
            try await store.approveProject(projectID, app: app, taskIDs: taskIDs)
        } catch {
            errorAlert = error.localizedDescription
        }
    }

    private func deleteTask(_ task: ClaudioTask) async {
        if connectingForTaskID == task.id {
            connectingForTaskID = nil
        }
        if selectedTask?.id == task.id {
            selectedTask = nil
        }
        do {
            try await store.deleteTask(task)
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

    /// Zooms by `factor` around `anchor` (viewport coordinates; the middle when nil), within
    /// the pinch gesture's range. The Mac Graph menu and ⌘-scroll.
    private func zoom(by factor: CGFloat, around anchor: CGPoint? = nil) {
        let point = anchor ?? CGPoint(x: viewportSize.width / 2, y: viewportSize.height / 2)
        let zoomed = GraphViewport.zoomed(
            scale: Double(scale),
            offset: GraphPoint(x: Double(offset.width), y: Double(offset.height)),
            by: Double(factor),
            around: GraphPoint(x: Double(point.x), y: Double(point.y))
        )
        scale = CGFloat(zoomed.scale)
        offset = CGSize(width: zoomed.offset.x, height: zoomed.offset.y)
        lastScale = scale
        lastOffset = offset
    }

    #if os(macOS)
    /// What the Graph menu does to this graph.
    private var menuActions: FocusedGraphActions {
        FocusedGraphActions(
            resetZoom: {
                withAnimation(.easeInOut(duration: 0.2)) { resetViewport() }
            },
            zoomIn: {
                withAnimation(.easeInOut(duration: 0.15)) { zoom(by: 1.25) }
            },
            zoomOut: {
                withAnimation(.easeInOut(duration: 0.15)) { zoom(by: 0.8) }
            },
            showDoneTasks: showDoneTasks,
            toggleShowDone: isolatedGraph == nil ? { showDoneTasks.toggle() } : nil
        )
    }

    /// A two-finger scroll pans the canvas; with ⌘ held it zooms around the pointer.
    private func scrolled(_ scroll: ScrollPan) {
        if scroll.zooms {
            // About 10% per notch of a mouse wheel; trackpad deltas are smaller and smoother.
            zoom(by: exp(scroll.delta.height / 100), around: scroll.location)
        } else {
            offset = CGSize(width: offset.width + scroll.delta.width, height: offset.height + scroll.delta.height)
            lastOffset = offset
        }
    }
    #endif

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
