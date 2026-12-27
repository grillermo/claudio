import Foundation

/// Where the Completed list's "New" divider goes: Slack's new-messages line, adapted to a list
/// with the newest rows on top. There is at most one line in the whole list. Questions and
/// documents are never new nor seen, so they do not affect it. Pure, so the Linux test run
/// checks it.
public enum CompletedNewDivider {
    /// The flat list: the CompletedItem.id of the row the line sits above, which is the first
    /// seen task with a new one above it. Seen tasks above the first new one do not matter.
    public static func row(in items: [CompletedItem], isNew: (ClaudioTask) -> Bool) -> String? {
        var newAbove = false
        for item in items {
            guard case .task(let task) = item else { continue }
            if isNew(task) {
                newAbove = true
            } else if newAbove {
                return item.id
            }
        }
        return nil
    }

    /// The list grouped by project: the id of the section whose name the line sits above, which
    /// is the first project ("No project" counts as one) with nothing new and a new task
    /// somewhere above it. A project with both new and seen tasks stays whole above the line.
    public static func section(in sections: [CompletedSection], isNew: (ClaudioTask) -> Bool) -> String? {
        var newAbove = false
        for section in sections where section.title != nil {
            if section.tasks.contains(where: isNew) {
                newAbove = true
            } else if newAbove {
                return section.id
            }
        }
        return nil
    }
}

extension CompletedSection {
    fileprivate var tasks: [ClaudioTask] {
        items.compactMap { if case .task(let task) = $0 { task } else { nil } }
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
    private enum Line: Equatable, Sendable {
        /// Above a row of the flat list (a CompletedItem.id).
        case row(String)
        /// Above the name of a project section (a CompletedSection.id).
        case section(String)
    }

    private var line: Line?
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

    /// Whether the line goes above this row of the flat list.
    public func isLine(aboveRow itemID: String) -> Bool { line == .row(itemID) }

    /// Whether the line goes above this section's name in the grouped list.
    public func isLine(aboveSection sectionID: String) -> Bool { line == .section(sectionID) }

    /// Places the line in the flat list now shown.
    ///
    /// - `settled`: the rows and the seen marks are up to date with the server.
    /// - `isNew`: the task counts as unseen right now.
    /// - `markedHere`: this device itself marked the task seen. A task that was new on this
    ///   visit stays new after that, but not when another device turns out to have seen it.
    public mutating func update(
        flat items: [CompletedItem],
        settled nowSettled: Bool,
        isNew: (ClaudioTask) -> Bool,
        markedHere: (ClaudioTask) -> Bool
    ) {
        judge(items, isNew: isNew, markedHere: markedHere)
        if !(settled && items.contains { line == .row($0.id) }) {
            line = CompletedNewDivider.row(in: items) { wasNew[$0.id] ?? false }.map(Line.row)
        }
        if nowSettled { settled = true }
    }

    /// Places the line in the list grouped by project; the parameters are those of
    /// `update(flat:)`.
    ///
    /// A task that arrives for the project under a held line moves that project to the top. The
    /// line does not go with it: it is placed again.
    public mutating func update(
        grouped sections: [CompletedSection],
        settled nowSettled: Bool,
        isNew: (ClaudioTask) -> Bool,
        markedHere: (ClaudioTask) -> Bool
    ) {
        // Before judging, so a task listed for the first time is still unknown to `wasNew`.
        let holds = settled && holdsSection(in: sections)
        judge(sections.flatMap(\.items), isNew: isNew, markedHere: markedHere)
        if !holds {
            line = CompletedNewDivider.section(in: sections) { wasNew[$0.id] ?? false }.map(Line.section)
        }
        if nowSettled { settled = true }
    }

    /// Whether the line's section is still where it was: its newest task was listed before, so
    /// nothing arrived on top of it (an older page only adds below), and new tasks remain above.
    private func holdsSection(in sections: [CompletedSection]) -> Bool {
        guard let index = sections.firstIndex(where: { line == .section($0.id) }),
              let newest = sections[index].tasks.first, wasNew[newest.id] != nil
        else { return false }
        return sections[..<index].contains { $0.tasks.contains { wasNew[$0.id] == true } }
    }

    /// Records which tasks are new: once settled, only those listed for the first time.
    private mutating func judge(
        _ items: [CompletedItem], isNew: (ClaudioTask) -> Bool, markedHere: (ClaudioTask) -> Bool
    ) {
        for case .task(let task) in items {
            guard let before = wasNew[task.id] else {
                wasNew[task.id] = isNew(task)
                continue
            }
            if !settled { wasNew[task.id] = isNew(task) || (before && markedHere(task)) }
        }
    }
}
