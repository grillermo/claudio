import SwiftUI
import ClaudioCore

/// The orchestrator queue across every app: the pass that runs, the ones that wait, the ones
/// that failed (with Retry), and those done in the last day. Opened from the More menu on iOS
/// and the sidebar on Mac.
struct OrchestratorQueueView: View {
    @Environment(InboxStore.self) private var store
    @State private var retrying: Set<Int64> = []
    @State private var errorAlert: String?

    private static let order: [OrchestrateJobStatus] = [.running, .queued, .failed, .done]

    var body: some View {
        List {
            if let queue = store.orchestrateQueue {
                if let error = store.queueError {
                    Section {
                        Label("Couldn't refresh: \(error)", systemImage: "exclamationmark.triangle")
                            .font(.caption)
                            .foregroundStyle(.red)
                            .copyOnTap(CopyOnTap.text(for: error))
                    }
                }
                Section {
                    AgentLoadRow(load: queue.load)
                }
                ForEach(Self.order, id: \.self) { status in
                    let jobs = queue.jobs(status)
                    if !jobs.isEmpty {
                        Section(sectionTitle(status)) {
                            ForEach(jobs) { job in
                                OrchestrateJobRow(job: job, retrying: retrying.contains(job.id)) {
                                    Task { await retry(job.id) }
                                }
                            }
                        }
                    }
                }
            }
        }
        .overlay {
            if let queue = store.orchestrateQueue {
                if queue.jobs.isEmpty {
                    ContentUnavailableView(
                        "Queue is empty",
                        systemImage: "sparkles",
                        description: Text("Orchestrator passes for new tasks and approved specs show up here.")
                    )
                }
            } else if let error = store.queueError {
                ContentUnavailableView(
                    "Queue unavailable",
                    systemImage: "exclamationmark.triangle",
                    description: Text(error)
                )
            } else {
                ProgressView()
            }
        }
        .navigationTitle("Orchestrator")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .statusToolbar()
        .refreshable {
            await store.loadOrchestrateQueue()
        }
        .task {
            await store.loadOrchestrateQueue()
        }
        .watchesQueue(in: store)
        .alert(
            "Retry failed",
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

    private func sectionTitle(_ status: OrchestrateJobStatus) -> String {
        switch status {
        case .running: return "Running"
        case .queued: return "Waiting"
        case .failed: return "Failed"
        case .done: return "Done in the last day"
        }
    }

    private func retry(_ id: Int64) async {
        retrying.insert(id)
        defer { retrying.remove(id) }
        do {
            try await store.retryOrchestrateJob(id)
        } catch {
            errorAlert = error.localizedDescription
        }
    }
}

func orchestrateStatusColor(_ status: OrchestrateJobStatus) -> Color {
    switch status {
    case .queued: return .blue
    case .running: return .indigo
    case .done: return .green
    case .failed: return .red
    }
}

private struct AgentLoadRow: View {
    var load: AgentLoad

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            LabeledContent("Agent slots in use") {
                Text("\(load.used) of \(load.max)")
                    .monospacedDigit()
            }
            if load.orchestrating {
                Text("One of them is the orchestrator.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            if let forced = load.forcedText {
                Text(forced)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }
}

private struct OrchestrateJobRow: View {
    var job: OrchestrateJob
    var retrying: Bool
    var onRetry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text(job.app)
                    .font(.headline)
                StatusPill(text: job.status, color: orchestrateStatusColor(job.jobStatus))
                Spacer(minLength: 4)
                Text("#\(job.id)")
                    .font(.caption2.monospaced())
                    .foregroundStyle(.secondary)
            }
            Text(job.displayTitle)
                .font(.subheadline)
                .lineLimit(2)
            Text(detail)
                .font(.caption)
                .foregroundStyle(.secondary)
            if let error = job.error, !error.isEmpty {
                HStack(alignment: .top, spacing: 6) {
                    Text(error)
                        .font(.caption)
                        .foregroundStyle(.red)
                        .lineLimit(3)
                        .textSelection(.enabled)
                    Spacer(minLength: 0)
                    CopyButton(text: error, compact: true, name: "error")
                }
            }
            if job.canRetry {
                Button(retrying ? "Retrying…" : "Retry", action: onRetry)
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(retrying)
            }
        }
        .padding(.vertical, 2)
    }

    private var detail: String {
        switch job.jobStatus {
        case .queued:
            return "Queued \(relative(job.createdAt))"
        case .running:
            let who = job.claimedBy.map { " by \($0)" } ?? ""
            return "Claimed\(who) \(relative(job.claimedAt ?? job.createdAt))"
        case .done, .failed:
            return "Finished \(relative(job.finishedAt ?? job.createdAt))"
        }
    }

    private func relative(_ date: Date) -> String {
        date.formatted(.relative(presentation: .named))
    }
}
