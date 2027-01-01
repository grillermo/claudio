import Foundation

/// How full a run's context window got (spec option D): the colour of a context bar.
public enum ContextLevel: Hashable, Sendable {
    /// Below 25 % of the window.
    case low
    /// 25 % up to 60 %.
    case medium
    /// 60 % and above.
    case high
    /// The window is not known.
    case unknown
}

/// Pure formatting for the Statistics screen. All numbers use "." decimals whatever the locale,
/// like the rest of the app's technical readouts.
public enum StatsFormat {
    /// 56, 15.6k, 262k, 1.69M, 12.5M.
    public static func tokens(_ n: Int64) -> String {
        if n < 1000 { return String(n) }
        if n < 999_500 {
            let k = Double(n) / 1000
            return k < 99.95 ? String(format: "%.1fk", k) : String(format: "%.0fk", k)
        }
        let m = Double(n) / 1_000_000
        return m < 10 ? String(format: "%.2fM", m) : String(format: "%.1fM", m)
    }

    /// A context window: 1M, 512k, or "unknown" for 0.
    public static func window(_ n: Int64) -> String {
        if n <= 0 { return "unknown" }
        if n % 1_000_000 == 0 { return "\(n / 1_000_000)M" }
        if n % 1000 == 0 { return "\(n / 1000)k" }
        return tokens(n)
    }

    /// An API-equivalent dollar figure; "–" when unknown.
    public static func cost(_ usd: Double?) -> String {
        guard let usd else { return "–" }
        if usd > 0, usd < 0.01 { return "<$0.01" }
        return String(format: "$%.2f", usd)
    }

    /// Percentage points of the weekly limit: 0%, <0.01%, 0.45%, 3.7%, 142%.
    public static func percent(_ points: Double) -> String {
        if points <= 0 { return "0%" }
        if points < 0.01 { return "<0.01%" }
        if points < 0.995 { return String(format: "%.2f%%", points) }
        return points < 99.95 ? String(format: "%.1f%%", points) : String(format: "%.0f%%", points)
    }

    /// 42 s, 7 m 32 s, 1 h 5 m.
    public static func duration(milliseconds: Int64) -> String {
        let total = max(0, milliseconds) / 1000
        if total < 60 { return "\(total) s" }
        if total < 3600 { return "\(total / 60) m \(total % 60) s" }
        return "\(total / 3600) h \((total % 3600) / 60) m"
    }

    /// peak / window clamped to 0...1; nil when the window is unknown.
    public static func contextFraction(peak: Int64, window: Int64) -> Double? {
        guard window > 0 else { return nil }
        return min(1, max(0, Double(peak) / Double(window)))
    }

    /// "85.1k / 1M (8.5%)", or "85.1k (window unknown)".
    public static func contextLabel(peak: Int64, window: Int64) -> String {
        guard window > 0 else { return "\(tokens(peak)) (window unknown)" }
        // The percentage is unclamped on purpose: a peak above the table's window shows as >100 %.
        let percent = Double(peak) / Double(window) * 100
        return "\(tokens(peak)) / \(StatsFormat.window(window)) (\(String(format: "%.1f", percent))%)"
    }

    public static func contextLevel(peak: Int64, window: Int64) -> ContextLevel {
        guard window > 0 else { return .unknown }
        if peak * 4 < window { return .low }
        if peak * 100 < window * 60 { return .medium }
        return .high
    }

    /// Claude, agy, or Unknown for an empty value.
    public static func agentName(_ agent: String) -> String {
        switch agent {
        case "claude": "Claude"
        case "": "Unknown"
        default: agent
        }
    }

    /// "Claude · claude-opus-5-5 · medium", leaving out what is empty.
    public static func headline(agent: String, model: String, effort: String) -> String {
        [agent.isEmpty ? "" : agentName(agent), model, effort].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// "asked opus, ran claude-opus-5-5" when the runner asked for something else; nil otherwise.
    public static func requestNote(requested: String, observed: String) -> String? {
        guard !requested.isEmpty, !observed.isEmpty, requested != observed else { return nil }
        return "asked \(requested), ran \(observed)"
    }
}
