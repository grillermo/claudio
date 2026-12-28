import Foundation

/// One section of the Completed list when it is grouped by project: the done tasks of one
/// project (or of no project) under a header, or a run of questions and documents with no
/// header, which keep their place in the list.
public struct CompletedSection: Identifiable, Hashable, Sendable {
    /// "project-<id>", "no-project", or "items-<first item id>" for a headerless run.
    public var id: String
    /// The header: "<app> · <project name>" (or just the project name if app is blank) for a
    /// project section, "No project" for tasks without a project, or nil for a headerless run.
    public var title: String?
    /// The project's app for a project section; nil for "No project", headerless runs, or when
    /// the app name is blank.
    public var app: String?
    /// Newest first.
    public var items: [CompletedItem]

    public init(id: String, title: String?, app: String? = nil, items: [CompletedItem]) {
        self.id = id
        self.title = title
        self.app = app
        self.items = items
    }

    /// Whether each task row should show its app name: false when the section header already
    /// carries it, true for "No project" and headerless runs.
    public var showsAppOnRows: Bool { app == nil }
}

/// The Completed list's "Group by project" switch (in the filter menu, stored under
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
    ///   header is "<app> · <name>" using the first name found among the section's tasks, else
    ///   "<app> · Project #id" (omitting the app prefix when app is blank).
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
            let app = trimmedApp(task.app)
            if let i = index[key] {
                sections[i].items.append(item)
                if let pid = task.projectId {
                    if sections[i].app == nil, let app {
                        sections[i].app = app
                        if let existing = sections[i].title {
                            sections[i].title = projectHeaderTitle(app: app, projectTitle: existing)
                        }
                    }
                    if sections[i].title == projectHeaderTitle(app: sections[i].app, projectTitle: fallbackTitle(pid)),
                       let name = projectName(task) {
                        sections[i].title = projectHeaderTitle(app: sections[i].app, projectTitle: name)
                    }
                }
            } else {
                let sectionApp = task.projectId == nil ? nil : app
                let baseTitle = task.projectId == nil ? noProjectTitle : (projectName(task) ?? fallbackTitle(task.projectId))
                let title = task.projectId == nil ? baseTitle : projectHeaderTitle(app: sectionApp, projectTitle: baseTitle)
                index[key] = sections.count
                sections.append(CompletedSection(id: key, title: title, app: sectionApp, items: [item]))
            }
        }
        return sections
    }

    /// Formats a project section's header title: "<app> · <projectTitle>" when `app` is
    /// non-empty, else `projectTitle`.
    public static func projectHeaderTitle(app: String?, projectTitle: String) -> String {
        guard let app = trimmedApp(app) else { return projectTitle }
        return "\(app) · \(projectTitle)"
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

    private static func trimmedApp(_ raw: String?) -> String? {
        guard let raw else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private static func fallbackTitle(_ projectId: Int64?) -> String {
        projectId.map { "Project #\($0)" } ?? noProjectTitle
    }
}
