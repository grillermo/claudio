import Foundation

/// One section of the Completed list when it is grouped by project: the done tasks of one
/// project (or of no project) under a header, or a run of questions and documents with no
/// header, which keep their place in the list.
public struct CompletedSection: Identifiable, Hashable, Sendable {
    /// "project-<id>", "no-project", or "items-<first item id>" for a headerless run.
    public var id: String
    /// The header: the project's short name, or "No project"; nil for a headerless run.
    public var title: String?
    /// Newest first.
    public var items: [CompletedItem]

    public init(id: String, title: String?, items: [CompletedItem]) {
        self.id = id
        self.title = title
        self.items = items
    }
}

/// The Completed tab's "Group by project" switch (in the filter menu, stored under
/// `storageKey`, on by default) and the grouping it turns on. Pure, so the Linux test run
/// checks it.
public enum CompletedGrouping {
    /// The UserDefaults key the switch is stored under.
    public static let storageKey = "completedGroupByProject"

    /// The header of the section for tasks with no project.
    public static let noProjectTitle = "No project"

    /// The stored switch; missing (never touched) means on.
    public static func isOn(stored: Bool?) -> Bool { stored ?? true }

    /// The stored switch read from `defaults`; missing or not a Bool means on.
    public static func isOn(in defaults: UserDefaults) -> Bool {
        isOn(stored: defaults.object(forKey: storageKey) as? Bool)
    }

    /// Whether the list is grouped: the switch is on, the filter lists tasks, and no search is
    /// active (a search shows the server-ranked list flat).
    public static func applies(isOn: Bool, filter: CompletedFilter, searching: Bool) -> Bool {
        isOn && filter.showsTasks && !searching
    }

    /// Groups `items` (CompletedList.items without a search: newest first) into sections.
    ///
    /// - Done tasks gather into one section per project (tasks without one share "No
    ///   project"), keyed by project id, newest first inside the section.
    /// - A section sits where its newest task was, so sections are ordered by their newest
    ///   task's completion, newest first. A page of older tasks only adds to sections or
    ///   appends new ones at the end; it never moves a section already shown.
    /// - Questions and documents are not grouped: each stays where it was relative to the
    ///   sections, consecutive ones sharing one headerless section.
    /// - `projectName` names a task's project (TaskDisplay.projectName via the store); the
    ///   header is the first name found among the section's tasks, else "Project #id".
    public static func sections(
        _ items: [CompletedItem],
        projectName: (ClaudioTask) -> String?
    ) -> [CompletedSection] {
        var sections: [CompletedSection] = []
        var index: [String: Int] = [:]
        for item in items {
            guard case .task(let task) = item else {
                if let last = sections.indices.last, sections[last].title == nil {
                    sections[last].items.append(item)
                } else {
                    sections.append(CompletedSection(id: "items-\(item.id)", title: nil, items: [item]))
                }
                continue
            }
            let key = task.projectId.map { "project-\($0)" } ?? "no-project"
            if let i = index[key] {
                sections[i].items.append(item)
                if sections[i].title == fallbackTitle(task.projectId), let name = projectName(task) {
                    sections[i].title = name
                }
            } else {
                let title = task.projectId == nil ? noProjectTitle : (projectName(task) ?? fallbackTitle(task.projectId))
                index[key] = sections.count
                sections.append(CompletedSection(id: key, title: title, items: [item]))
            }
        }
        return sections
    }

    /// The id of the last task row the grouped list shows: the row whose appearance loads the
    /// next page (the oldest loaded task may sit in an earlier section).
    public static func lastTaskID(in sections: [CompletedSection]) -> Int64? {
        for section in sections.reversed() {
            for item in section.items.reversed() {
                if case .task(let t) = item { return t.id }
            }
        }
        return nil
    }

    private static func fallbackTitle(_ projectId: Int64?) -> String {
        projectId.map { "Project #\($0)" } ?? noProjectTitle
    }
}
