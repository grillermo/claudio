import Foundation

/// The tasks approved from their own details screen. Approving takes a draft's row out of the
/// list it was opened from, and a Mac list drops its selection with the row, which would close the
/// screen the user is still on: they want to see the new status there, or add a follow-up.
public struct DetailsApproval: Hashable, Sendable {
    private var approved: Set<Int64> = []
    private var running: Set<Int64> = []

    public init() {}

    /// Call before the approval is sent: the row can leave before its reply is handled here.
    public mutating func begin(taskID: Int64) {
        approved.insert(taskID)
        running.insert(taskID)
    }

    /// The approval ended, also when the server refused it. The task stays remembered, since its
    /// row leaves again later (a queued task that starts, a running one that is done).
    public mutating func end(taskID: Int64) {
        running.remove(taskID)
    }

    /// The Mac list's selection after it reports `proposed`. `isListed` says whether the list has a
    /// row for `current` now. Without one, the row left and the user cleared nothing. With one, the
    /// user cleared it, unless the approval under way just moved the row to another section.
    public func selection(
        from current: InboxRoute?, to proposed: InboxRoute?, in tasks: [ClaudioTask],
        isListed: (InboxRoute) -> Bool
    ) -> InboxRoute? {
        guard proposed == nil, let current, let id = current.taskID, approved.contains(id) else { return proposed }
        guard isListed(current) else { return current }
        let isStillDraft = tasks.first { $0.id == id }?.displayStatus == "draft"
        return running.contains(id) && !isStillDraft ? current : nil
    }
}

extension InboxRoute {
    /// The task whose details screen the route opens.
    public var taskID: Int64? {
        switch self {
        case .task(let id), .taskDetail(let id): id
        case .question, .questionGroup, .review, .appGraph: nil
        }
    }
}

extension InboxSections {
    /// Whether a row of these sections opens `route`. A draft counts also while its project's
    /// section is collapsed. Reviews are not part of the sections.
    public func lists(_ route: InboxRoute) -> Bool {
        switch route {
        case .task(let id): taskGroups.contains { $0.taskId == id }
        case .taskDetail(let id): [needsReview, running, completing, drafts].contains { $0.contains { $0.id == id } }
        case .question(let question): taskless.contains { $0.id == question.id }
        case .questionGroup, .review, .appGraph: false
        }
    }
}
