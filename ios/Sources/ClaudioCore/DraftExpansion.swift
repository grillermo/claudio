import Foundation

/// Which project sections of the Inbox's drafts are open. They start collapsed; the state is
/// kept by project id, so it outlives list refreshes and visits to other screens.
public struct DraftExpansion: Hashable, Sendable {
    /// A draft listed in a project's section.
    public struct Draft: Hashable, Sendable {
        public var taskID: Int64
        public var projectID: Int64

        public init(taskID: Int64, projectID: Int64) {
            self.taskID = taskID
            self.projectID = projectID
        }
    }

    private var expanded: Set<Int64> = []
    /// The selected draft last passed to `reveal`.
    private var revealed: Draft?

    public init() {}

    public func isExpanded(projectID: Int64) -> Bool { expanded.contains(projectID) }

    public mutating func toggle(projectID: Int64) {
        if expanded.remove(projectID) == nil { expanded.insert(projectID) }
    }

    /// The rows a section shows: all of them for plain drafts, none for a collapsed project.
    public func visibleTasks(in section: DraftSection) -> [ClaudioTask] {
        guard let project = section.project else { return section.tasks }
        return isExpanded(projectID: project.id) ? section.tasks : []
    }

    /// Opens the section of a newly selected draft, so its row can show the selection (the Mac
    /// list). The same draft again changes nothing: the user may have collapsed its section.
    public mutating func reveal(_ selected: Draft?) {
        guard selected != revealed else { return }
        revealed = selected
        if let selected { expanded.insert(selected.projectID) }
    }

    /// The selection after the list reports `proposed`. A list drops the selection when its row
    /// goes away; collapsing the section around the selected draft must not close its screen.
    public func selection(
        from current: InboxRoute?, to proposed: InboxRoute?, in sections: [DraftSection]
    ) -> InboxRoute? {
        guard proposed == nil, let draft = Self.draft(for: current, in: sections),
              !isExpanded(projectID: draft.projectID) else { return proposed }
        return current
    }

    /// The draft `route` opens, when it is listed in a project's section.
    public static func draft(for route: InboxRoute?, in sections: [DraftSection]) -> Draft? {
        let taskID: Int64
        switch route {
        case .task(let id), .taskDetail(let id): taskID = id
        case .question, .review, nil: return nil
        }
        for section in sections {
            if let project = section.project, section.tasks.contains(where: { $0.id == taskID }) {
                return Draft(taskID: taskID, projectID: project.id)
            }
        }
        return nil
    }
}
