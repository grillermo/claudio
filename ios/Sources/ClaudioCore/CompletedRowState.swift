import Foundation

/// How a completed task row reads in the Completed list:
/// - `unseen`: never on screen long enough to count; the row shows an accent dot.
/// - `unopened`: was in view but its details were never opened; drawn as a plain row.
/// - `opened`: details opened on any device; drawn a little muted.
public enum CompletedRowState: Equatable, Sendable {
    case unseen, unopened, opened

    /// The state of one row. Opened wins over viewed, viewed over the baseline. A task completed
    /// at or before `baseline` (when marks were first kept for the server) starts as unopened,
    /// so old history gets no dots; so does one with no baseline or no completion date.
    public static func of(opened: Bool, viewed: Bool, baseline: Date?, completedAt: Date?) -> CompletedRowState {
        if opened { return .opened }
        if viewed { return .unopened }
        guard let baseline, let completedAt, completedAt > baseline else { return .unopened }
        return .unseen
    }

    /// The row's leading accent dot is drawn only while unseen.
    public var showsDot: Bool { self == .unseen }

    /// Opened rows are muted, as before this state existed.
    public var opacity: Double { self == .opened ? 0.65 : 1 }

    /// What VoiceOver reads after the row's label; nil for a plain unopened row.
    public var accessibilityValue: String? {
        switch self {
        case .unseen: "New"
        case .unopened: nil
        case .opened: "Opened"
        }
    }
}

/// Which background wash a completed task row receives in the Completed list:
/// - `none`: non-deploy tasks, or a deploy row currently selected on macOS (where a custom
///   `.listRowBackground` would cover the system selection highlight).
/// - `full`: unseen or unopened deploy rows.
/// - `opened`: opened deploy rows, softened to match `CompletedRowState.opened`'s muted content.
public enum CompletedRowWash: Equatable, Sendable {
    case none
    case full
    case opened

    /// Decides the wash for one completed task row. Pass `selection?.wrappedValue` (`nil` on iOS).
    public static func of(
        taskID: Int64,
        kind: TaskKind,
        state: CompletedRowState,
        selection: CompletedRoute?
    ) -> CompletedRowWash {
        guard kind == .deploy else { return .none }
        if selection == .taskDetail(taskID) { return .none }
        return state == .opened ? .opened : .full
    }
}

/// The completed tasks whose rows have been on screen long enough to count as seen, kept in
/// UserDefaults per server and shared through TaskViews, in the same oldest-first, capped form
/// as `SeenTasks`.
public enum ViewedTasks {
    /// The name the encoded ids are stored under, per server (PerServerKey).
    public static let storageKey = "viewedCompletedTaskIDs"

    /// The name, per server (PerServerKey), of the stored baseline (seconds since 1970): tasks
    /// completed at or before it start as unopened.
    public static let baselineKey = "completedRowStatesBaseline"

    /// How long a row must stay on screen before it counts as viewed.
    public static let dwell: Duration = .milliseconds(600)

    /// How long the dot of a just-viewed row stays before it fades.
    public static let dotHold: Duration = .milliseconds(1500)

    public static let defaultCap = SeenTasks.defaultCap

    public static func marking(_ id: Int64, in ids: [Int64], cap: Int = defaultCap) -> [Int64] {
        SeenTasks.marking(id, in: ids, cap: cap)
    }

    public static func encode(_ ids: [Int64]) -> String { SeenTasks.encode(ids) }

    public static func decode(_ stored: String?, cap: Int = defaultCap) -> [Int64] {
        SeenTasks.decode(stored, cap: cap)
    }

    /// The baseline from its stored value (anything UserDefaults returned), and whether it has
    /// to be saved: a missing or unreadable value becomes `now`, the first time marks are kept
    /// for the server.
    public static func baseline(stored: Any?, now: Date) -> (date: Date, needsSave: Bool) {
        if let seconds = stored as? Double, seconds.isFinite, seconds > 0 {
            return (Date(timeIntervalSince1970: seconds), false)
        }
        return (now, true)
    }

    /// The stored form of a baseline.
    public static func encodeBaseline(_ date: Date) -> Double { date.timeIntervalSince1970 }
}
