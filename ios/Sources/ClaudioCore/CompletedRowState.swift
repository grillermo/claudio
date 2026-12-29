import Foundation

/// How a completed task row reads in the Completed list:
/// - `unseen`: never on screen long enough to count; the row sits above the "New" divider
///   (CompletedNewDivider).
/// - `unopened`: was in view but its details were never opened; drawn as a plain row.
/// - `opened`: details opened on any device; drawn a little muted.
public enum CompletedRowState: Equatable, Sendable {
    case unseen, unopened, opened

    /// The state of one row. Opened wins over viewed, viewed over the baseline and watermark.
    /// A task completed at or before `baseline` (when marks were first kept for the server) or
    /// at or before `viewedBefore` (set by "Mark all as read") is unopened; so is one with no
    /// baseline or no completion date.
    public static func of(
        opened: Bool,
        viewed: Bool,
        baseline: Date?,
        viewedBefore: Date? = nil,
        completedAt: Date?
    ) -> CompletedRowState {
        if opened { return .opened }
        if viewed { return .unopened }
        guard let baseline, let completedAt, completedAt > baseline else { return .unopened }
        if let viewedBefore, completedAt <= viewedBefore { return .unopened }
        return .unseen
    }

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

    /// Done tasks whose row state is `.unseen`, deduped by id and sorted ascending by id so
    /// merging them into oldest-first `viewedOrder` keeps the newest (highest-id) tasks at the tail.
    public static func unseenTasks(
        in tasks: [ClaudioTask],
        opened: Set<Int64>,
        viewed: Set<Int64>,
        baseline: Date?,
        viewedBefore: Date? = nil
    ) -> [ClaudioTask] {
        var result: [ClaudioTask] = []
        forEachUnseen(in: tasks, opened: opened, viewed: viewed, baseline: baseline, viewedBefore: viewedBefore) {
            result.append($0)
        }
        result.sort { $0.id < $1.id }
        return result
    }

    /// Counts done tasks whose row state is `.unseen`, deduped by id, across all apps.
    public static func unseenCount(
        in tasks: [ClaudioTask],
        opened: Set<Int64>,
        viewed: Set<Int64>,
        baseline: Date?,
        viewedBefore: Date? = nil
    ) -> Int {
        var count = 0
        forEachUnseen(in: tasks, opened: opened, viewed: viewed, baseline: baseline, viewedBefore: viewedBefore) { _ in
            count += 1
        }
        return count
    }

    private static func forEachUnseen(
        in tasks: [ClaudioTask],
        opened: Set<Int64>,
        viewed: Set<Int64>,
        baseline: Date?,
        viewedBefore: Date?,
        _ body: (ClaudioTask) -> Void
    ) {
        var seen = Set<Int64>()
        for task in tasks where task.status == "done" {
            guard seen.insert(task.id).inserted else { continue }
            if of(
                opened: opened.contains(task.id),
                viewed: viewed.contains(task.id),
                baseline: baseline,
                viewedBefore: viewedBefore,
                completedAt: task.completedAt
            ) == .unseen {
                body(task)
            }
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
        selection: InboxRoute?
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

    /// The name, per server (PerServerKey), of the stored `viewedBefore` watermark (seconds since
    /// 1970): tasks completed at or before it count as viewed even when evicted past the ID cap.
    public static let viewedBeforeKey = "completedViewedBefore"

    /// How long a row must stay on screen before it counts as viewed.
    public static let dwell: Duration = .milliseconds(600)

    public static let defaultCap = SeenTasks.defaultCap

    public static func marking(_ id: Int64, in ids: [Int64], cap: Int = defaultCap) -> [Int64] {
        SeenTasks.marking(id, in: ids, cap: cap)
    }

    public static func marking(_ newIDs: [Int64], in ids: [Int64], cap: Int = defaultCap) -> [Int64] {
        SeenTasks.marking(newIDs, in: ids, cap: cap)
    }

    public static func encode(_ ids: [Int64]) -> String { SeenTasks.encode(ids) }

    public static func decode(_ stored: String?, cap: Int = defaultCap) -> [Int64] {
        SeenTasks.decode(stored, cap: cap)
    }

    private static func decodeDate(_ stored: Any?) -> Date? {
        guard let seconds = stored as? Double, seconds.isFinite, seconds > 0 else { return nil }
        return Date(timeIntervalSince1970: seconds)
    }

    /// The baseline from its stored value (anything UserDefaults returned), and whether it has
    /// to be saved: a missing or unreadable value becomes `now`, the first time marks are kept
    /// for the server.
    public static func baseline(stored: Any?, now: Date) -> (date: Date, needsSave: Bool) {
        if let date = decodeDate(stored) {
            return (date, false)
        }
        return (now, true)
    }

    /// The `viewedBefore` watermark from its stored value (anything UserDefaults returned), or
    /// `nil` when unset or unreadable.
    public static func viewedBefore(stored: Any?) -> Date? {
        decodeDate(stored)
    }

    /// The stored form of a baseline.
    public static func encodeBaseline(_ date: Date) -> Double { date.timeIntervalSince1970 }
}
