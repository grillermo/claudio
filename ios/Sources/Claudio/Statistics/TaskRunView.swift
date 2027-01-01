import SwiftUI
import ClaudioCore

/// A task's runs: agent, model, effort, tokens, cost, context bar and subagents (spec option A).
/// Loads on appear; "Open task" goes to the normal task details (no link the other way).
struct TaskRunView: View {
    @Environment(InboxStore.self) private var store
    var task: StatsTaskRef
    var unit: StatsUnit

    @State private var runs: [TaskRun]?
    @State private var errorText: String?

    var body: some View {
        List {
            if let errorText {
                Label(errorText, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
            } else if let runs {
                TaskRunsContent(runs: runs, unit: unit)
            } else {
                ProgressView()
            }
            Section {
                NavigationLink("Open task") {
                    TaskDetailsView(taskID: task.id, context: .list, app: task.app)
                }
            }
        }
        .navigationTitle(task.title)
        .navigationBarTitleDisplayModeInlineIfAvailable()
        .task {
            do { runs = try await store.taskRuns(task.id) } catch { errorText = error.localizedDescription }
        }
        .refreshable {
            do { runs = try await store.taskRuns(task.id); errorText = nil } catch { errorText = error.localizedDescription }
        }
    }
}

/// The sections for each run; split out so a preview can feed it fixture data.
struct TaskRunsContent: View {
    var runs: [TaskRun]
    var unit: StatsUnit

    var body: some View {
        if runs.isEmpty {
            Section { Text("No run data was recorded for this task.").foregroundStyle(.secondary) }
        }
        ForEach(runs) { run in
            Section(runs.count > 1 ? "Run \(run.attempt)" : "Run") {
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(StatsFormat.headline(agent: run.agent, model: run.model, effort: run.effort))
                            .font(.subheadline.weight(.semibold))
                        Spacer()
                        Text("\(StatsFormat.duration(milliseconds: Int64(run.duration * 1000))) · \(run.apiCalls) calls")
                            .font(.caption).foregroundStyle(.secondary).monospacedDigit()
                    }
                    if let note = StatsFormat.requestNote(requested: run.modelRequested, observed: run.model) {
                        Text(note).font(.caption).foregroundStyle(.secondary)
                    }
                    if run.isBestEffort {
                        Text("≈ best-effort: agy's numbers come from an undocumented format.")
                            .font(.caption).foregroundStyle(.orange)
                    }
                    if !run.complete {
                        Text("Partial: the session had not ended when it was read.")
                            .font(.caption).foregroundStyle(.orange)
                    }
                }
                labeled("Tokens", "\(StatsFormat.tokens(run.outputTokens)) out · \(StatsFormat.tokens(run.inputTokens)) in · \(StatsFormat.tokens(run.cacheReadTokens)) cache read · \(StatsFormat.tokens(run.cacheWriteTokens)) cache write")
                labeled(unit.runLabel, unit.runValue(run))
                VStack(alignment: .leading, spacing: 4) {
                    Text("Context").font(.caption).foregroundStyle(.secondary)
                    ContextBar(peak: run.peakContextTokens, window: run.contextWindow)
                    Text(StatsFormat.contextLabel(peak: run.peakContextTokens, window: run.contextWindow))
                        .font(.caption).monospacedDigit()
                }
                if run.subagents > 0 || run.usage.count > 1 {
                    DisclosureGroup("\(run.subagents) subagents · \(run.usage.count) models") {
                        ForEach(run.usage) { usage in
                            VStack(alignment: .leading, spacing: 2) {
                                Text(usage.model).font(.caption)
                                Text(["\(StatsFormat.tokens(usage.outputTokens)) out", "\(StatsFormat.tokens(usage.totalTokens)) total", unit.caption(usage)]
                                    .compactMap { $0 }.joined(separator: " · "))
                                    .font(.caption2).foregroundStyle(.secondary).monospacedDigit()
                            }
                        }
                    }
                    .font(.footnote)
                }
            }
        }
    }

    private func labeled(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(label).font(.caption).foregroundStyle(.secondary).frame(width: 56, alignment: .leading)
            Text(value).font(.footnote).monospacedDigit()
        }
    }
}

private extension View {
    /// Inline title on iOS; macOS has no such modifier.
    @ViewBuilder func navigationBarTitleDisplayModeInlineIfAvailable() -> some View {
        #if canImport(UIKit)
        self.navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }
}

#Preview {
    let start = Date(timeIntervalSince1970: 1_766_400_000)
    List {
        TaskRunsContent(runs: [
            TaskRun(id: 1, taskId: 521, agent: "claude", modelRequested: "opus", model: "claude-opus-5-5", effort: "medium",
                    inputTokens: 56, outputTokens: 15_598, cacheReadTokens: 1_686_771, cacheWriteTokens: 72_708,
                    apiCalls: 27, subagents: 3, peakContextTokens: 85_128, contextWindow: 1_000_000, costUsd: 1.2312, weeklyPct: 0.06,
                    startedAt: start, endedAt: start.addingTimeInterval(452),
                    usage: [RunUsage(model: "claude-opus-5-5", outputTokens: 15_598, costUsd: 1.2312, weeklyPct: 0.06),
                            RunUsage(model: "claude-sonnet-5-5", outputTokens: 23_878)]),
            TaskRun(id: 2, taskId: 197, attempt: 2, agent: "agy", model: "gemini-4-neon", inputTokens: 91_988,
                    outputTokens: 18_162, cacheReadTokens: 904_206, apiCalls: 18, peakContextTokens: 87_160,
                    contextWindow: 512_000, startedAt: start, endedAt: start.addingTimeInterval(90), complete: false),
        ], unit: .weeklyLimit)
    }
}
