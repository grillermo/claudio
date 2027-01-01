import ClaudioCore
import SwiftUI

/// "Loop" pill shown on a loop run's own task in Queued, Completed, and Task Details.
/// Nothing for tasks that are not loop runs.
struct LoopTag: View {
    var task: ClaudioTask

    var body: some View {
        if task.isLoopRun {
            Label(TaskDisplay.loopTagText, systemImage: "repeat")
                .labelStyle(.rowTag)
                .font(.caption2.weight(.semibold))
                .foregroundStyle(.secondary)
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(.secondary.opacity(0.14), in: Capsule())
                .lineLimit(1)
                .fixedSize()
                .accessibilityLabel("Recurring loop run")
        }
    }
}

/// Outlined pill matching the Loops list and run detail mockups.
struct LoopBadgeView: View {
    var badge: LoopBadge

    var body: some View {
        Text(badge.text)
            .font(.caption)
            .foregroundStyle(foregroundColor)
            .lineLimit(1)
            .padding(.horizontal, 7)
            .padding(.vertical, 3)
            .overlay {
                RoundedRectangle(cornerRadius: 5, style: .continuous)
                    .strokeBorder(Color.secondary.opacity(0.35), lineWidth: 1)
            }
    }

    private var foregroundColor: Color {
        switch badge.tone {
        case .gray: .secondary
        case .blue: .blue
        case .indigo: .indigo
        case .teal: .teal
        case .green: .green
        case .orange: .orange
        case .red: .red
        }
    }
}
