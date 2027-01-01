import SwiftUI
import ClaudioCore

/// The headline numbers as tiles, for the whole screen or for one loop.
struct StatisticsKPIGrid: View {
    var tiles: [KPITile]

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 140), spacing: 10)], spacing: 10) {
            ForEach(tiles) { tile in
                VStack(alignment: .leading, spacing: 2) {
                    Text(tile.value)
                        .font(.title3.weight(.semibold))
                        .monospacedDigit()
                        .minimumScaleFactor(0.7)
                        .lineLimit(1)
                    Text(tile.title)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(10)
                .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 10))
            }
        }
        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
    }
}

#Preview {
    StatisticsKPIGrid(tiles: StatsAggregation.kpiTiles(totals: StatsGroup(
        tasks: 243, inputTokens: 40_000, outputTokens: 3_475_607, cacheReadTokens: 90_000_000,
        cacheWriteTokens: 4_000_000, costUsd: 334.13, weeklyPct: 7.1, medianPeakContext: 68_046, maxPeakContext: 262_012),
        unit: .weeklyLimit))
        .padding()
}
