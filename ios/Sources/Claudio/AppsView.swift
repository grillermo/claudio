import SwiftUI
import ClaudioCore

struct AppsView: View {
    @Environment(InboxStore.self) private var store
    @State private var showingAddTask = false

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
