import Foundation

/// The completed tasks the user has opened, on this device or another (TaskViews), so the Completed list can draw
/// them a little muted. Kept in UserDefaults per server, oldest first, capped so the
/// list cannot grow forever.
public enum SeenTasks {
    /// The name the encoded ids are stored under, per server (PerServerKey).
    public static let storageKey = "seenCompletedTaskIDs"

    /// How many ids are kept; the oldest seen ones drop off first.
    public static let defaultCap = 2000

    /// Only a done task is marked seen when its details open.
    public static func shouldMark(status: String) -> Bool { status == "done" }

    /// The ids with `id` as the most recently seen one: moved to the end if it was there
    /// already, then trimmed from the front to `cap`.
    public static func marking(_ id: Int64, in ids: [Int64], cap: Int = defaultCap) -> [Int64] {
        var out = ids.filter { $0 != id }
        out.append(id)
        let limit = max(cap, 0)
        if out.count > limit { out.removeFirst(out.count - limit) }
        return out
    }

    /// Appends `newIDs` in order (oldest first) in O(|ids| + |newIDs|), moving any duplicate
    /// to its latest position in `newIDs`, then trims from the front to `max(cap, 0)`.
    public static func marking(_ newIDs: [Int64], in ids: [Int64], cap: Int = defaultCap) -> [Int64] {
        let limit = max(cap, 0)
        guard limit > 0 else { return [] }
        var kept: Set<Int64> = []
        var newestFirst: [Int64] = []
        newestFirst.reserveCapacity(min(ids.count + newIDs.count, limit))
        for id in newIDs.reversed() where newestFirst.count < limit && kept.insert(id).inserted {
            newestFirst.append(id)
        }
        for id in ids.reversed() where newestFirst.count < limit && kept.insert(id).inserted {
            newestFirst.append(id)
        }
        return newestFirst.reversed()
    }

    public static func isSeen(_ id: Int64, in ids: Set<Int64>) -> Bool { ids.contains(id) }

    /// The stored form: ids comma-separated, oldest first.
    public static func encode(_ ids: [Int64]) -> String {
        ids.map(String.init).joined(separator: ",")
    }

    /// The ids in a stored value, oldest first. Junk entries are skipped, a repeated id keeps
    /// its latest place, and the result is capped like `marking`.
    public static func decode(_ stored: String?, cap: Int = defaultCap) -> [Int64] {
        guard let stored else { return [] }
        let parsed = stored.split(separator: ",").compactMap { Int64($0.trimmingCharacters(in: .whitespaces)) }
        // Walk newest first so a repeated id keeps its latest place, stopping at the cap.
        var kept: Set<Int64> = []
        var newestFirst: [Int64] = []
        for id in parsed.reversed() where newestFirst.count < max(cap, 0) && kept.insert(id).inserted {
            newestFirst.append(id)
        }
        return newestFirst.reversed()
    }
}
