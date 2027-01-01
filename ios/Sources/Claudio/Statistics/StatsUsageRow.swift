import SwiftUI
import ClaudioCore

/// A loop, a run or a task with what it used: title and caption on the left, the number on the right.
struct StatsUsageRow: View {
    var title: String
    var detail: String
    var value: String
    var badge: String?

    var body: some View {
        HStack(spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(title).font(.subheadline).lineLimit(2)
                    if let badge { StatusPill(text: badge, color: .gray) }
                }
                Text(detail).font(.caption).foregroundStyle(.secondary).monospacedDigit()
            }
            Spacer(minLength: 8)
            Text(value).font(.subheadline.weight(.semibold)).monospacedDigit()
        }
    }
}

/// The chevron macOS lists do not draw on a navigation row.
struct MacRowChevron: View {
    var body: some View {
        #if os(macOS)
        Image(systemName: "chevron.right")
            .font(.caption.weight(.semibold))
            .foregroundStyle(.tertiary)
        #endif
    }
}

#Preview {
    List {
        StatsUsageRow(title: "App updates", detail: "7 runs · 18.7M tokens · 0.46% per run", value: "3.2%")
        StatsUsageRow(title: "Sentry investigations", detail: "2 runs · 1.45M tokens per run", value: "2.90M tokens", badge: "Paused")
    }
}
