import Foundation

/// One section of the Inbox's drafts, or of the Queued list: the listed drafts of one project under a header that can
/// approve the project, or a run of plain drafts (`project` nil).
public struct DraftSection: Identifiable, Hashable, Sendable {
    public struct Project: Hashable, Sendable {
        public var id: Int64
        /// The project's short name, or "Project #id"; never empty.
        public var title: String
        public var app: String

        public init(id: Int64, title: String, app: String) {
            self.id = id
            self.title = title
            self.app = app
        }

        /// The header title: "<app> · <title>" when `app` is non-empty, else `title`.
        public var headerTitle: String {
            let trimmed = app.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? title : "\(trimmed) · \(title)"
        }
    }

    public var project: Project?
    /// Oldest first (the Queued list: in running order), never empty.
    public var tasks: [ClaudioTask]

    public init(project: Project?, tasks: [ClaudioTask]) {
        self.project = project
        self.tasks = tasks
    }

    /// "project-<id>", or "drafts-<first task id>" for a run of plain drafts.
    public var id: String {
        project.map { "project-\($0.id)" } ?? "drafts-\(tasks.first?.id ?? 0)"
    }

    /// Whether each draft row should show its app name: false when the section header already
    /// carries it (a project group with a non-empty app), true for plain drafts.
    public var showsAppOnRows: Bool {
        guard let project else { return true }
        return project.app.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// Whether the header offers "Approve project": the server permits approving at least one
    /// of the drafts shown. The server still decides which ones the project approval queues.
    public var canApproveProject: Bool {
        project != nil && tasks.contains(where: TaskDisplay.canSwipeApprove)
    }
}

/// Groups the Inbox's drafts by project. Pure, so the Linux test run checks it.
public enum DraftGrouping {
    /// - Two or more drafts sharing a project get their own section, oldest first inside it.
    /// - Drafts with no project, or alone in theirs, stay plain; consecutive ones share a section.
    /// - Groups and plain drafts are ordered by their oldest draft, by id on ties.
    /// - `projectName` names a task's project (the store's projectTitle(for:)); a group takes
    ///   the first name found among its drafts, else "Project #id".
    public static func sections(
        _ drafts: [ClaudioTask],
        projectName: (ClaudioTask) -> String?
    ) -> [DraftSection] {
        sections(inOrder: drafts.sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }, projectName: projectName)
    }

    /// The same grouping for tasks already in the order to show (QueuedTasks.select): it is kept
    /// inside each section, and a group sits where its first task is.
    public static func sections(
        inOrder sorted: [ClaudioTask],
        projectName: (ClaudioTask) -> String?
    ) -> [DraftSection] {
        let byProject = Dictionary(grouping: sorted.filter { $0.projectId != nil }) { $0.projectId ?? 0 }
        var sections: [DraftSection] = []
        var placed = Set<Int64>()
        for task in sorted {
            if let pid = task.projectId, let group = byProject[pid], group.count > 1 {
                // The whole group sits where its first task is.
                guard placed.insert(pid).inserted else { continue }
                let title = group.lazy.compactMap(projectName).first ?? "Project #\(pid)"
                let app = group.lazy
                    .map { $0.app.trimmingCharacters(in: .whitespacesAndNewlines) }
                    .first { !$0.isEmpty } ?? ""
                sections.append(DraftSection(project: .init(id: pid, title: title, app: app), tasks: group))
            } else if let last = sections.indices.last, sections[last].project == nil {
                sections[last].tasks.append(task)
            } else {
                sections.append(DraftSection(project: nil, tasks: [task]))
            }
        }
        return sections
    }
}
