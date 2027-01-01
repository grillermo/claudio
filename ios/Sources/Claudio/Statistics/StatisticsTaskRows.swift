import SwiftUI
import ClaudioCore

/// A task row of the leaderboard or the task search: title, where it lives, one headline number,
/// and the context bar. A tap opens the task's run page.
struct StatsTaskRow: View {
    var task: StatsTaskRef
    var stats: RunStats
    var trailing: String
    var unit: StatsUnit

    var body: some View {
        NavigationLink {
            TaskRunView(task: task, unit: unit)
        } label: {
            VStack(alignment: .leading, spacing: 4) {
                HStack(alignment: .firstTextBaseline) {
                    Text(task.title).font(.subheadline).lineLimit(2)
                    Spacer(minLength: 8)
                    Text(trailing).font(.subheadline.weight(.semibold)).monospacedDigit()
                }
                HStack(spacing: 6) {
                    let subtitle = [task.app, task.projectTitle].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
                    if !subtitle.isEmpty {
                        Text(subtitle).font(.caption).foregroundStyle(.secondary)
                    }
                    if let status = task.unfinishedStatus {
                        StatusPill(text: taskStatusLabel(status), color: taskStatusColor(status))
                    }
                }
                ContextBar(peak: stats.peakContextTokens, window: stats.contextWindow)
                Text(StatsFormat.contextLabel(peak: stats.peakContextTokens, window: stats.contextWindow))
                    .font(.caption2).foregroundStyle(.secondary).monospacedDigit()
            }
            .padding(.vertical, 2)
        }
    }
}

extension StatsTopMetric {
    /// The number a leaderboard row shows for this metric.
    func value(of stats: RunStats) -> String {
        switch self {
        case .weeklyPct: StatsUnit.weeklyLimit.headline(stats)
        case .cost: StatsUnit.apiCost.headline(stats)
        case .tokens: StatsFormat.tokens(stats.totalTokens)
        case .output: StatsFormat.tokens(stats.outputTokens)
        case .peakContext: StatsFormat.tokens(stats.peakContextTokens)
        case .duration: StatsFormat.duration(milliseconds: stats.durationMs)
        }
    }
}

/// The leaderboard (option C): the top 20 tasks for a metric.
struct LeaderboardSection: View {
    @Environment(InboxStore.self) private var store
    @Bindable var model: StatisticsModel

    var body: some View {
        Section {
            Picker("Rank by", selection: $model.topMetric) {
                ForEach(model.unit.topMetrics, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.menu)
            .onChange(of: model.topMetric) { Task { await model.reloadTop(store) } }
            if model.top.isEmpty {
                Text("No finished tasks with runs in this range.").foregroundStyle(.secondary)
            }
            ForEach(model.top) { row in
                StatsTaskRow(task: row.task, stats: row.runStats, trailing: model.topMetric.value(of: row.runStats), unit: model.unit)
            }
        } header: {
            Text(model.topMetric.leaderboardTitle)
        }
    }
}

/// The task search (option B): finished tasks with their usage and context, newest first.
struct TaskSearchSection: View {
    @Environment(InboxStore.self) private var store
    var model: StatisticsModel

    var body: some View {
        Section {
            if model.tasks.isEmpty {
                Text(model.searchText.isEmpty ? "No finished tasks with runs." : "No task matches.")
                    .foregroundStyle(.secondary)
            }
            ForEach(model.tasks) { row in
                StatsTaskRow(task: row.task, stats: row.runStats, trailing: model.unit.headline(row.runStats), unit: model.unit)
            }
            if model.hasMoreTasks {
                Button("Load more (\(model.tasks.count) of \(model.tasksTotal))") {
                    Task { await model.loadMoreTasks(store) }
                }
            }
        } header: {
            Text("Tasks")
        }
    }
}
