import Foundation

/// Where the Completed list's "New" divider goes: Slack's new-messages line, adapted to a list
/// with the newest rows on top. The line sits above the first row the user already saw that has
/// new rows above it. Pure, so the Linux test run checks it.
public enum CompletedNewDivider {
    /// The rows that get a line above them, by section id: at most one per section.
    ///
    /// - In each section it is the first seen task below a new one. A list that is not grouped
    ///   is one section, so it has one line; grouped by project, every project with new tasks
    ///   shows where they end.
    /// - New tasks that end a section (or fill it) count for the next one: the line then goes
    ///   above its first task, if that one was seen.
    /// - Seen tasks above the first new one do not matter, and neither do questions and
    ///   documents, which are never new nor seen.
    public static func boundaries(
        _ sections: [CompletedSection], isNew: (ClaudioTask) -> Bool
    ) -> [String: String] {
        var result: [String: String] = [:]
        var newAbove = false
        for section in sections {
            for item in section.items {
                guard case .task(let task) = item else { continue }
                if isNew(task) {
                    newAbove = true
                } else if newAbove {
                    newAbove = false
                    if result[section.id] == nil { result[section.id] = item.id }
                }
            }
        }
        return result
    }
}

/// The "New" divider during one visit to the Completed list. A visit starts when the list is
/// opened, when the app returns to the foreground and on pull to refresh (`begin`); the view
/// calls `update` whenever the rows change.
///
/// What was new when the visit found it stays new until the next visit, so the line does not
/// creep as rows get viewed. While the visit still waits for the server (`settled` false), the
/// line follows the rows and the marks other devices made; after that it holds its place.
public struct CompletedDividerVisit: Equatable, Sendable {
    /// Changes with every visit.
    public private(set) var number = 0
    /// The line's row (a CompletedItem.id) in each section, by section id.
    private var lines: [String: String] = [:]
    /// Whether each task was new when this visit first listed it.
    private var wasNew: [Int64: Bool] = [:]
    private var settled = false

    public init() {}

    /// Starts a new visit: everything is judged afresh at the next `update`.
    public mutating func begin() {
        let next = number &+ 1
        self = CompletedDividerVisit()
        number = next
    }

    /// Whether the line goes above this row of this section.
    public func isLine(above itemID: String, in sectionID: String) -> Bool {
        lines[sectionID] == itemID
    }

    /// Places the line for the rows now listed.
    ///
    /// - `settled`: the rows and the seen marks are up to date with the server.
    /// - `isNew`: the task counts as unseen right now.
    /// - `markedHere`: this device itself marked the task seen. A task that was new on this
    ///   visit stays new after that, but not when another device turns out to have seen it.
    public mutating func update(
        _ sections: [CompletedSection],
        settled nowSettled: Bool,
        isNew: (ClaudioTask) -> Bool,
        markedHere: (ClaudioTask) -> Bool
    ) {
        for section in sections {
            for case .task(let task) in section.items {
                guard let before = wasNew[task.id] else {
                    wasNew[task.id] = isNew(task)
                    continue
                }
                if !settled { wasNew[task.id] = isNew(task) || (before && markedHere(task)) }
            }
        }
        var next = CompletedNewDivider.boundaries(sections) { wasNew[$0.id] ?? false }
        if settled {
            for section in sections {
                if let held = lines[section.id], section.items.contains(where: { $0.id == held }) {
                    next[section.id] = held
                }
            }
        }
        lines = next
        if nowSettled { settled = true }
    }
}
