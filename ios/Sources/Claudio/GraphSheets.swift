import SwiftUI
import ClaudioCore

/// A graph node's short label ("#12 Title", "Q#3 Header"), for dependency rows.
func graphNodeLabel(for node: GraphNode?, kind: String, id: Int64) -> String {
    if let task = node?.task {
        let title = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        return title.isEmpty ? "Task #\(task.id)" : "#\(task.id) \(title)"
    }
    if let question = node?.question {
        let header = question.header.trimmingCharacters(in: .whitespacesAndNewlines)
        if !header.isEmpty {
            return "Q#\(question.id) \(header)"
        }
        let snippet = question.question.trimmingCharacters(in: .whitespacesAndNewlines)
        return snippet.isEmpty ? "Question #\(question.id)" : "Q#\(question.id) \(snippet)"
    }
    switch kind {
    case "task": return "Task #\(id)"
    case "question": return "Question #\(id)"
    default: return "\(kind) #\(id)"
    }
}

/// An error message as a red section at the top of a form; nothing when there is none.
struct ErrorSection: View {
    var message: String?

    var body: some View {
        if let message {
            Section {
                Label(message, systemImage: "exclamationmark.triangle.fill")
                    .font(.callout)
                    .foregroundStyle(.red)
                    .textSelection(.enabled)
                    .copyOnTap(CopyOnTap.text(for: message))
            }
        }
    }
}

struct EdgeDetailSheet: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var app: String
    var positionedEdge: PositionedEdge
    var graph: AppGraph

    @State private var removing = false
    @State private var errorMessage: String?

    private var liveGraph: AppGraph {
        store.graphs[app] ?? graph
    }

    private var nodesByKey: [String: GraphNode] {
        Dictionary(
            liveGraph.nodes.map { ($0.nodeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
    }

    private var edge: GraphEdge {
        positionedEdge.edge
    }

    private var isSatisfied: Bool {
        GraphLayout.isSatisfied(edge: edge, nodesByKey: nodesByKey)
    }

    var body: some View {
        NavigationStack {
            Form {
                ErrorSection(message: errorMessage)

                Section("Dependency") {
                    LabeledContent(
                        "From",
                        value: graphNodeLabel(for: nodesByKey[edge.fromKey], kind: edge.fromKind, id: edge.fromId)
                    )
                    LabeledContent(
                        "To",
                        value: graphNodeLabel(for: nodesByKey[edge.toKey], kind: edge.toKind, id: edge.toId)
                    )
                    LabeledContent("State") {
                        StatusPill(
                            text: isSatisfied ? "Satisfied" : "Blocking",
                            color: isSatisfied ? .green : .orange
                        )
                    }
                    LabeledContent("Source") {
                        StatusPill(
                            text: edge.source,
                            color: edge.isOrchestrator ? .purple : .blue
                        )
                    }
                }

                if let reason = edge.reason, !reason.isEmpty {
                    Section("Reason") {
                        Text(reason)
                            .textSelection(.enabled)
                        CopyChips(source: reason, includesCode: true, all: reason)
                    }
                }

                if let edgeID = edge.id {
                    Section {
                        Button(removing ? "Removing…" : "Remove Dependency", role: .destructive) {
                            Task { await remove(edgeID) }
                        }
                        .disabled(removing)
                    }
                }
            }
            #if os(macOS)
            .formStyle(.grouped)
            #endif
            .navigationTitle("Dependency")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 400, idealWidth: 480, minHeight: 260, idealHeight: 360)
        #endif
    }

    private func remove(_ edgeID: Int64) async {
        removing = true
        errorMessage = nil
        defer { removing = false }
        do {
            try await store.deleteDependency(edgeID, app: app)
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
