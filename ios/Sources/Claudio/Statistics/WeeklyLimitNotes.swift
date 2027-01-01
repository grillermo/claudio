import SwiftUI
import ClaudioCore

/// Shown instead of percentages until the size of a week is known.
struct MeasuringLimitRow: View {
    var limit: WeeklyLimitStatus

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Label("Measuring your weekly limit", systemImage: "gauge.with.dots.needle.33percent").font(.subheadline)
            Text(limit.measuringDetail).font(.caption).foregroundStyle(.secondary)
        }
    }
}

/// The note that closes Statistics: what 100 % is, who counts and what has no percentage.
struct EstimateNoteSection: View {
    var unit: StatsUnit
    var limit: WeeklyLimitStatus?
    var tasksWithoutPct: Int?

    var body: some View {
        switch unit {
        case .apiCost:
            note(["Costs are API-equivalent estimates, not a bill: the agents run on subscription logins."])
        case .measuring:
            EmptyView()
        case .weeklyLimit:
            let missing = unit.missingNote(tasksWithoutPct).map { ["\($0). Their tokens still count."] } ?? []
            note(["Percentages are estimates. 100% is one week of all your Claude accounts together."]
                 + missing + (limit?.accountLines() ?? []))
        }
    }

    private func note(_ lines: [String]) -> some View {
        Section {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(lines, id: \.self) { Text($0) }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
    }
}

#Preview {
    let account = WeeklyLimitAccount(account: "one@example.com", lastReadAt: .now, weekSize: 2000)
    List {
        Section { MeasuringLimitRow(limit: WeeklyLimitStatus(measured: false, accounts: [account])) }
        EstimateNoteSection(unit: .weeklyLimit, limit: WeeklyLimitStatus(measured: true, accounts: [account]), tasksWithoutPct: 2)
    }
}
