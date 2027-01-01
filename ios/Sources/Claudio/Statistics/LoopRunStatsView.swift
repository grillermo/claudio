import SwiftUI
import ClaudioCore

/// What one run of a loop used: each of its tasks and the planning. A task opens its run page,
/// which has the tokens by model.
struct LoopRunStatsView: View {
    var run: StatsLoopRun
    var unit: StatsUnit

    var body: some View {
        List {
            Section {
                StatsUsageRow(title: "This run", detail: StatsLoopDisplay.runDetail(run, unit: unit), value: unit.headline(run))
            } footer: {
                if let note = unit.missingNote(run.tasksWithoutPct) { Text(note) }
            }
            Section("Tasks") {
                if run.tasks.isEmpty && run.planning == nil {
                    Text("No tasks in this run.").foregroundStyle(.secondary)
                }
                ForEach(run.tasks) { item in
                    NavigationLink {
                        TaskRunView(task: item.task, unit: unit)
                    } label: {
                        HStack {
                            StatsUsageRow(title: item.task.title, detail: StatsLoopDisplay.taskDetail(item, unit: unit),
                                          value: unit.headline(item))
                            MacRowChevron()
                        }
                        .contentShape(Rectangle())
                    }
                }
                if let planning = run.planning {
                    StatsUsageRow(title: "Planning", detail: StatsLoopDisplay.planningDetail(planning, unit: unit),
                                  value: unit.headline(planning))
                }
            }
        }
        .navigationTitle(StatsLoopDisplay.runTitle(run))
        #if canImport(UIKit)
        .navigationBarTitleDisplayMode(.inline)
        #endif
    }
}

#Preview {
    NavigationStack {
        LoopRunStatsView(run: StatsLoopRun(
            id: 42, cause: "schedule", startedAt: .now, tasksCount: 2, tasksWithoutPct: 1, totalTokens: 3_400_000, weeklyPct: 0.58,
            planning: StatsLoopPlanning(passes: 1, totalTokens: 117_000, weeklyPct: 0.02),
            tasks: [StatsLoopTask(task: StatsTaskRef(id: 450, title: "App updates", app: "server"), loopPart: "run",
                                  totalTokens: 1_650_000, weeklyPct: 0.28),
                    StatsLoopTask(task: StatsTaskRef(id: 451, title: "Update Rails", app: "readitsoon"), loopPart: "created",
                                  totalTokens: 1_633_000)]), unit: .weeklyLimit)
    }
}
