import SwiftUI
import ClaudioCore

struct AppsView: View {
    @Environment(InboxStore.self) private var store
    @State private var showingAddTask = false
    @State private var showingVoiceTask = false
    @State private var queued: ClaudioTask?

    var body: some View {
        List(store.apps) { summary in
            NavigationLink(value: summary.app) {
                AppSummaryRow(summary: summary)
            }
        }
        .overlay {
            if store.apps.isEmpty {
                ContentUnavailableView {
                    Label("No apps yet", systemImage: "point.3.connected.trianglepath.dotted")
                } description: {
                    Text("Add a task to an app to build its dependency graph.")
                } actions: {
                    Button("Add Task") {
                        showingAddTask = true
                    }
                    .buttonStyle(.borderedProminent)
                }
            }
        }
        .safeAreaInset(edge: .bottom) {
            Button {
                showingVoiceTask = true
            } label: {
                Label("New Task", systemImage: "mic.fill")
                    .font(.headline)
                    .frame(maxWidth: .infinity, minHeight: 44)
            }
            .buttonStyle(.borderedProminent)
            .buttonBorderShape(.capsule)
            .padding(.horizontal)
            .padding(.bottom, 8)
        }
        .overlay(alignment: .bottom) {
            if let queued {
                QueuedNotice(task: queued)
                    .padding(.bottom, 72)
                    .transition(.move(edge: .bottom).combined(with: .opacity))
                    .task(id: queued.id) {
                        try? await Task.sleep(for: .seconds(4))
                        withAnimation { self.queued = nil }
                    }
            }
        }
        .sheet(isPresented: $showingVoiceTask) {
            VoiceTaskSheet { task in
                withAnimation { queued = task }
            }
        }
        .navigationTitle("Apps")
        .navigationDestination(for: String.self) { app in
            GraphView(app: app)
        }
        .refreshable {
            try? await store.refresh()
        }
        .toolbar {
            ToolbarItem(placement: .navigation) {
                NavigationLink {
                    OrchestratorQueueView()
                } label: {
                    Label("Orchestrator Queue", systemImage: "list.bullet.rectangle")
                }
            }
            ToolbarItem(placement: .primaryAction) {
                Button {
                    showingAddTask = true
                } label: {
                    Label("Add Task", systemImage: "plus")
                }
            }
        }
        .sheet(isPresented: $showingAddTask) {
            AddTaskSheet()
        }
    }
}

/// Names the app a voice task was queued in, for a few seconds after the sheet closes.
private struct QueuedNotice: View {
    var task: ClaudioTask

    var body: some View {
        VStack(spacing: 2) {
            Text(task.app).font(.title2.bold())
            Text("Task #\(task.id) queued; the orchestrator places it").font(.caption).foregroundStyle(.secondary)
        }
        .padding(.horizontal, 20)
        .padding(.vertical, 12)
        .background(.regularMaterial, in: .rect(cornerRadius: 16))
        .shadow(radius: 4)
    }
}

private struct AppSummaryRow: View {
    var summary: AppSummary

    private var pills: [(text: String, color: Color)] {
        var result: [(String, Color)] = []
        if summary.draft > 0 {
            result.append(("\(summary.draft) draft", taskStatusColor("draft")))
        }
        if summary.queued > 0 {
            result.append(("\(summary.queued) queued", taskStatusColor("queued")))
        }
        if summary.running > 0 {
            result.append(("\(summary.running) running", taskStatusColor("running")))
        }
        if summary.waitingForAnswer > 0 {
            result.append(("\(summary.waitingForAnswer) waiting", taskStatusColor("waiting")))
        }
        if summary.needsReview > 0 {
            result.append(("\(summary.needsReview) review", taskStatusColor("needs_review")))
        }
        if summary.openQuestions > 0 {
            result.append(("\(summary.openQuestions) open Qs", .orange))
        }
        return result
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(summary.app)
                .font(.headline)

            if !pills.isEmpty {
                PillFlowLayout(spacing: 6) {
                    ForEach(Array(pills.enumerated()), id: \.offset) { _, pill in
                        StatusPill(text: pill.text, color: pill.color)
                    }
                }
            }
        }
        .padding(.vertical, 2)
    }
}

private struct PillFlowLayout: Layout {
    var spacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let maxWidth = proposal.width ?? .infinity
        var currentX: CGFloat = 0
        var currentY: CGFloat = 0
        var rowHeight: CGFloat = 0
        var usedWidth: CGFloat = 0

        for subview in subviews {
            let size = subview.sizeThatFits(.unspecified)
            if currentX > 0 && currentX + size.width > maxWidth {
                currentX = 0
                currentY += rowHeight + spacing
                rowHeight = 0
            }
            usedWidth = max(usedWidth, currentX + size.width)
            rowHeight = max(rowHeight, size.height)
            currentX += size.width + spacing
        }

        return CGSize(width: usedWidth, height: currentY + rowHeight)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var currentX = bounds.minX
        var currentY = bounds.minY
        var rowHeight: CGFloat = 0

        for subview in subviews {
            let size = subview.sizeThatFits(.unspecified)
            if currentX > bounds.minX && currentX + size.width > bounds.maxX {
                currentX = bounds.minX
                currentY += rowHeight + spacing
                rowHeight = 0
            }
            subview.place(
                at: CGPoint(x: currentX, y: currentY),
                anchor: .topLeading,
                proposal: ProposedViewSize(size)
            )
            rowHeight = max(rowHeight, size.height)
            currentX += size.width + spacing
        }
    }
}
