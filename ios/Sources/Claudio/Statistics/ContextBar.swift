import SwiftUI
import ClaudioCore

extension ContextLevel {
    /// green below 25 %, amber below 60 %, red above, grey when the window is unknown.
    var color: Color {
        switch self {
        case .low: .green
        case .medium: .orange
        case .high: .red
        case .unknown: .gray
        }
    }
}

/// A thin bar of peak context over the model's window. Used only on Statistics rows (spec D9).
struct ContextBar: View {
    var peak: Int64
    var window: Int64

    var body: some View {
        let fraction = StatsFormat.contextFraction(peak: peak, window: window) ?? 0
        let level = StatsFormat.contextLevel(peak: peak, window: window)
        GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule().fill(.quaternary)
                Capsule().fill(level.color).frame(width: max(2, geo.size.width * fraction))
            }
        }
        .frame(height: 4)
        .accessibilityElement()
        .accessibilityLabel("Peak context")
        .accessibilityValue(StatsFormat.contextLabel(peak: peak, window: window))
    }
}

#Preview {
    VStack(alignment: .leading, spacing: 12) {
        ContextBar(peak: 85_128, window: 1_000_000)
        ContextBar(peak: 262_012, window: 512_000)
        ContextBar(peak: 450_000, window: 512_000)
        ContextBar(peak: 85_128, window: 0)
    }
    .padding()
}
