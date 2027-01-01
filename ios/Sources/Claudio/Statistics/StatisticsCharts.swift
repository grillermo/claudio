import Charts
import SwiftUI
import ClaudioCore

/// Tokens or weekly limit (cost on older servers) per day (per hour for the hour ranges, per week for All), stacked by model.
struct UsageChartSection: View {
    @Bindable var model: StatisticsModel

    var body: some View {
        Section {
            if model.unit.metrics.count > 1 {
                Picker("Metric", selection: $model.metric) {
                    ForEach(model.unit.metrics, id: \.self) { Text($0.title).tag($0) }
                }
                .pickerStyle(.segmented)
            }
            if model.chartPoints.isEmpty {
                Text(model.metric == .weeklyLimit && model.totals.totalTokens > 0 ? "Nothing in this range has a percentage." : "No runs in this range.")
                    .foregroundStyle(.secondary)
            } else {
                UsageBarChart(points: model.chartPoints, metric: model.metric, range: model.chartRange,
                              domain: model.chartDomain, seriesName: "Model")
            }
        } header: {
            Text(model.metric.chartTitle(per: model.chartRange.chartUnitName))
        }
    }
}

/// The stacked bars of the usage chart and of the Loops section: one colour per model or loop.
struct UsageBarChart: View {
    var points: [StatsChartPoint]
    var metric: StatsMetric
    var range: StatsRange
    var domain: ClosedRange<Date>?
    /// What the colours stand for, read by VoiceOver.
    var seriesName: String
    /// Fixes each label's colour by its place here; empty lets the chart choose.
    var labels: [String] = []

    private static let palette: [Color] = [.blue, .orange, .purple, .green, .pink, .teal]

    /// The hour ranges show their whole window with local hour labels; the others fit the data.
    var body: some View {
        if let domain {
            colouredBars
                .chartXScale(domain: domain)
                .chartXAxis {
                    // Every second hour, so the labels fit a narrow iPhone.
                    AxisMarks(values: .stride(by: .hour, count: 2)) { _ in
                        AxisGridLine()
                        AxisTick()
                        AxisValueLabel(format: .dateTime.hour())
                    }
                }
        } else {
            colouredBars
        }
    }

    @ViewBuilder private var colouredBars: some View {
        let present = Set(points.map(\.label))
        let scale = labels.enumerated().filter { present.contains($0.element) }
        if scale.isEmpty {
            bars
        } else {
            bars.chartForegroundStyleScale(
                domain: scale.map(\.element),
                range: scale.map { Self.palette[$0.offset % Self.palette.count] }
            )
        }
    }

    private var bars: some View {
        Chart(points) { point in
            BarMark(
                x: .value(range.chartUnitName.capitalized, point.day, unit: range.chartUnit),
                y: .value(metric.title, point.value)
            )
            .foregroundStyle(by: .value(seriesName, point.label))
        }
        .chartYAxis {
            AxisMarks { value in
                AxisGridLine()
                AxisValueLabel {
                    if let v = value.as(Double.self) { Text(metric.axisLabel(v)) }
                }
            }
        }
        .frame(height: 200)
    }
}

/// Claude vs agy: one split bar, then a line per agent.
struct AgentSplitSection: View {
    var shares: [AgentShare]

    var body: some View {
        Section("Agents") {
            if shares.isEmpty {
                Text("No runs in this range.").foregroundStyle(.secondary)
            } else {
                Chart(shares) { share in
                    BarMark(x: .value("Tokens", share.tokens), stacking: .normalized)
                        .foregroundStyle(by: .value("Agent", share.name))
                }
                .chartXAxis(.hidden)
                .frame(height: 28)
                ForEach(shares) { share in
                    HStack {
                        Text(share.name)
                        Spacer()
                        Text("\(share.tasks) tasks · \(StatsFormat.tokens(share.tokens)) tokens")
                            .foregroundStyle(.secondary)
                            .monospacedDigit()
                    }
                    .font(.footnote)
                }
            }
        }
    }
}

/// One line per model: tasks, tokens, and unit caption. Tapping a model pushes the tasks that used it.
struct ModelTableSection: View {
    var rows: [StatsGroup]
    var filters: StatsFilters
    var now: Date
    var unit: StatsUnit

    var body: some View {
        Section("Models") {
            if rows.isEmpty {
                Text("No runs in this range.").foregroundStyle(.secondary)
            }
            ForEach(rows) { row in
                if let modelName = row.key, !modelName.isEmpty {
                    NavigationLink {
                        ModelTasksView(modelName: modelName, filters: filters.forModel(modelName), now: now, unit: unit)
                    } label: {
                        HStack {
                            rowSummary(name: modelName, row: row)
                            Spacer(minLength: 8)
                            MacRowChevron()
                        }
                        .contentShape(Rectangle())
                    }
                } else {
                    rowSummary(name: "unknown", row: row)
                }
            }
        }
    }

    private func rowSummary(name: String, row: StatsGroup) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(name).font(.subheadline)
            Text(["\(row.tasks) tasks", StatsUnit.tokens(row), unit.caption(row)].compactMap { $0 }.joined(separator: " · "))
                .font(.caption)
                .foregroundStyle(.secondary)
                .monospacedDigit()
        }
    }
}

/// How many tasks peaked in each 50k band, with the window as a rule line when it is in range.
struct ContextHistogramSection: View {
    var bins: [ContextBin]
    var rule: Int64?
    var window: Int64
    var sampled: Int
    var total: Int

    var body: some View {
        Section {
            if bins.isEmpty {
                Text("No context data in this range.").foregroundStyle(.secondary)
            } else {
                Chart {
                    ForEach(bins) { bin in
                        BarMark(
                            xStart: .value("From", bin.lower),
                            xEnd: .value("To", bin.upper),
                            y: .value("Tasks", bin.count)
                        )
                    }
                    if let rule {
                        RuleMark(x: .value("Window", rule))
                            .foregroundStyle(.red)
                            .annotation(position: .top, alignment: .trailing) {
                                Text("window \(StatsFormat.window(rule))").font(.caption2).foregroundStyle(.red)
                            }
                    }
                }
                .chartXAxis {
                    AxisMarks { value in
                        AxisGridLine()
                        AxisValueLabel {
                            if let v = value.as(Int64.self) { Text(StatsFormat.tokens(v)) }
                        }
                    }
                }
                .frame(height: 160)
                if rule == nil, window > 0 {
                    Text("Window: \(StatsFormat.window(window)), beyond the largest peak.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            }
        } header: {
            Text("Peak context per task")
        } footer: {
            if total > sampled { Text("Latest \(sampled) of \(total) tasks.") }
        }
    }
}
