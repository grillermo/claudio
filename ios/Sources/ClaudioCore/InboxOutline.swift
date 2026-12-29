import Foundation

/// Top-level status groups in the Inbox outline, in display order from top to bottom.
public enum InboxStatus: String, CaseIterable, Hashable, Sendable {
    case needsReview
    case reviews
    case waitingForAnswer
    case otherQuestions
    case running
    case completing
    case drafts

    /// How a status group's app rows start before the user opens or closes any of them.
    public enum DefaultExpansion: Hashable, Sendable {
        case allOpen
        case allClosed
        case firstOpen
    }

    /// Default expansion rule for apps in this status group.
    public var defaultExpansion: DefaultExpansion {
        switch self {
        case .needsReview, .reviews, .waitingForAnswer, .otherQuestions:
            .allOpen
        case .running:
            .allClosed
        case .completing, .drafts:
            .firstOpen
        }
    }

    func title(hasTaskGroups: Bool) -> String {
        switch self {
        case .needsReview: "Needs review"
        case .reviews: "Documents to review"
        case .waitingForAnswer: "Waiting for your answer"
        case .otherQuestions: InboxSections.tasklessTitle(hasTaskGroups: hasTaskGroups)
        case .running: "Running"
        case .completing: "Completing"
        case .drafts: "Drafts"
        }
    }
}

/// Identifies an app group independently within each status group.
public struct InboxAppKey: Hashable, Sendable {
    public var status: InboxStatus
    public var app: String

    public init(status: InboxStatus, app: String) {
        self.status = status
        self.app = app
    }
}

/// A single leaf row in the Inbox outline.
public struct InboxOutlineItem: Identifiable, Hashable, Sendable {
    /// Underlying model item represented by the row, with any resolved project title.
    public enum Payload: Hashable, Sendable {
        case task(ClaudioTask, projectTitle: String?)
        case taskGroup(InboxTaskGroup, projectTitle: String?)
        case review(Review)
        case question(Question)
    }

    public var status: InboxStatus
    public var payload: Payload

    public init(status: InboxStatus, payload: Payload) {
        self.status = status
        self.payload = payload
    }

    public var id: String {
        switch payload {
        case .task(let task, _): "task-\(task.id)"
        case .taskGroup(let group, _): "task-\(group.taskId)"
        case .review(let review): "review-\(review.id)"
        case .question(let question): "question-\(question.id)"
        }
    }

    public var route: InboxRoute {
        switch payload {
        case .task(let task, _): .taskDetail(task.id)
        case .taskGroup(let group, _): .task(group.taskId)
        case .review(let review): .review(review.id)
        case .question(let question): .question(question)
        }
    }

    public var heading: TaskDisplay.InboxHeading {
        switch payload {
        case .task(let task, let projectTitle):
            TaskDisplay.inboxHeading(for: task, projectTitle: projectTitle)
        case .taskGroup(let group, let projectTitle):
            TaskDisplay.inboxHeading(for: group, projectTitle: projectTitle)
        case .review(let review):
            TaskDisplay.InboxHeading(project: nil, title: review.title)
        case .question(let question):
            TaskDisplay.InboxHeading(project: nil, title: question.question)
        }
    }

    public var tags: [InboxTag] { InboxTags.forItem(self) }

    /// Whether this item represents the task with `taskID` (either directly or via open questions).
    func matchesTaskID(_ taskID: Int64) -> Bool {
        switch payload {
        case .task(let task, _): task.id == taskID
        case .taskGroup(let group, _): group.taskId == taskID
        case .review, .question: false
        }
    }
}

extension InboxTags {
    /// Returns the ordered metadata tags for an Inbox outline item.
    public static func forItem(_ item: InboxOutlineItem) -> [InboxTag] {
        switch item.payload {
        case .task(let task, _): forTask(task)
        case .taskGroup(let group, _): forTaskGroup(group)
        case .review(let review): forReview(review)
        case .question(let question): forQuestion(question)
        }
    }
}

/// Items of one app inside a status group, ordered according to that status group's rules.
public struct InboxAppGroup: Identifiable, Hashable, Sendable {
    public var key: InboxAppKey
    public var name: String
    public var items: [InboxOutlineItem]

    public var id: InboxAppKey { key }
    public var count: Int { items.count }

    public init(key: InboxAppKey, name: String, items: [InboxOutlineItem]) {
        self.key = key
        self.name = name
        self.items = items
    }
}

/// One non-empty status group in the Inbox outline, containing its ordered app groups.
public struct InboxStatusGroup: Identifiable, Hashable, Sendable {
    public var status: InboxStatus
    public var title: String
    public var apps: [InboxAppGroup]

    public var id: InboxStatus { status }
    public var count: Int { apps.reduce(0) { $0 + $1.count } }

    /// Whether `key` is this group's first app, which some groups open by default.
    public func isFirst(_ key: InboxAppKey) -> Bool { apps.first?.key == key }

    public init(status: InboxStatus, title: String, apps: [InboxAppGroup]) {
        self.status = status
        self.title = title
        self.apps = apps
    }
}

/// Ordered status -> app -> item outline for the Inbox, plus route lookup across item types.
public struct InboxOutline: Hashable, Sendable {
    /// Display name used for items whose app name is empty or whitespace-only.
    public static let noAppName = "No app"

    /// Resolved position and canonical row route of an item inside the outline.
    public struct Location: Hashable, Sendable {
        public var itemID: String
        public var appKey: InboxAppKey
        public var rowRoute: InboxRoute

        public init(itemID: String, appKey: InboxAppKey, rowRoute: InboxRoute) {
            self.itemID = itemID
            self.appKey = appKey
            self.rowRoute = rowRoute
        }
    }

    public var groups: [InboxStatusGroup]

    public var isEmpty: Bool { groups.isEmpty }

    public init(groups: [InboxStatusGroup] = []) {
        self.groups = groups
    }

    /// Builds the ordered Inbox outline from grouped sections, pending reviews, and project names.
    public init(
        sections: InboxSections,
        pendingReviews: [Review],
        projectName: (ClaudioTask) -> String?
    ) {
        let hasTaskGroups = !sections.taskGroups.isEmpty
        let pending = ReviewGrouping.pending(pendingReviews)

        let candidateGroups: [(InboxStatus, [InboxAppGroup])] = [
            (.needsReview, Self.taskAppGroups(
                status: .needsReview,
                tasks: sections.needsReview,
                date: \.createdAt,
                projectName: projectName
            )),
            (.reviews, Self.appGroups(
                status: .reviews,
                elements: pending,
                app: { Self.normalizeApp($0.app) },
                oldestKey: { DateIDKey(date: $0.createdAt, id: $0.id) },
                orderInApp: { $0.sorted { DateIDKey(date: $0.createdAt, id: $0.id) > DateIDKey(date: $1.createdAt, id: $1.id) } },
                makeItem: { InboxOutlineItem(status: .reviews, payload: .review($0)) }
            )),
            (.waitingForAnswer, Self.appGroups(
                status: .waitingForAnswer,
                elements: sections.taskGroups,
                app: Self.taskGroupApp,
                oldestKey: { TaskGroupKey(questionID: $0.questions.map(\.id).min() ?? 0, taskID: $0.taskId) },
                orderInApp: { $0.sorted { TaskGroupKey(questionID: $0.questions.map(\.id).min() ?? 0, taskID: $0.taskId) < TaskGroupKey(questionID: $1.questions.map(\.id).min() ?? 0, taskID: $1.taskId) } },
                makeItem: { group in
                    InboxOutlineItem(
                        status: .waitingForAnswer,
                        payload: .taskGroup(group, projectTitle: group.task.flatMap(projectName))
                    )
                }
            )),
            (.otherQuestions, Self.appGroups(
                status: .otherQuestions,
                elements: sections.taskless,
                app: { Self.normalizeApp($0.app) },
                oldestKey: \.id,
                orderInApp: { $0.sorted { $0.id < $1.id } },
                makeItem: { InboxOutlineItem(status: .otherQuestions, payload: .question($0)) }
            )),
            (.running, Self.taskAppGroups(
                status: .running,
                tasks: sections.running,
                date: { $0.startedAt ?? $0.createdAt },
                projectName: projectName
            )),
            (.completing, Self.taskAppGroups(
                status: .completing,
                tasks: sections.completing,
                date: { $0.startedAt ?? $0.createdAt },
                projectName: projectName
            )),
            (.drafts, Self.appGroups(
                status: .drafts,
                elements: sections.drafts,
                app: { Self.normalizeApp($0.app) },
                oldestKey: { DateIDKey(date: $0.createdAt, id: $0.id) },
                orderInApp: Self.orderDraftsKeepingProjectsTogether,
                makeItem: { InboxOutlineItem(status: .drafts, payload: .task($0, projectTitle: projectName($0))) }
            )),
        ]

        self.groups = candidateGroups.compactMap { status, apps in
            guard !apps.isEmpty else { return nil }
            return InboxStatusGroup(
                status: status,
                title: status.title(hasTaskGroups: hasTaskGroups),
                apps: apps
            )
        }
    }

    /// Returns the status group for `status`, or nil if that group is empty and omitted.
    public func group(for status: InboxStatus) -> InboxStatusGroup? {
        groups.first { $0.status == status }
    }

    /// Finds the item matching `route` by task id (`.task` or `.taskDetail`), question id, or review id.
    public func locate(_ route: InboxRoute?) -> Location? {
        guard let route else { return nil }
        for group in groups {
            for app in group.apps {
                for item in app.items {
                    if Self.matches(item: item, route: route) {
                        return Location(itemID: item.id, appKey: app.key, rowRoute: item.route)
                    }
                }
            }
        }
        return nil
    }

    /// Whether the outline contains a row representing `route`.
    public func lists(_ route: InboxRoute) -> Bool {
        locate(route) != nil
    }

    private static func matches(item: InboxOutlineItem, route: InboxRoute) -> Bool {
        switch route {
        case .task(let id), .taskDetail(let id):
            return item.matchesTaskID(id)
        case .question(let question):
            if case .question(let listed) = item.payload {
                return listed.id == question.id
            }
            return false
        case .review(let id):
            if case .review(let review) = item.payload {
                return review.id == id
            }
            return false
        }
    }

    private static func taskAppGroups(
        status: InboxStatus,
        tasks: [ClaudioTask],
        date: (ClaudioTask) -> Date,
        projectName: (ClaudioTask) -> String?
    ) -> [InboxAppGroup] {
        appGroups(
            status: status,
            elements: tasks,
            app: { normalizeApp($0.app) },
            oldestKey: { DateIDKey(date: date($0), id: $0.id) },
            orderInApp: { $0.sorted { DateIDKey(date: date($0), id: $0.id) < DateIDKey(date: date($1), id: $1.id) } },
            makeItem: { InboxOutlineItem(status: status, payload: .task($0, projectTitle: projectName($0))) }
        )
    }

    private static func appGroups<Element, Key: Comparable>(
        status: InboxStatus,
        elements: [Element],
        app: (Element) -> String,
        oldestKey: (Element) -> Key,
        orderInApp: ([Element]) -> [Element],
        makeItem: (Element) -> InboxOutlineItem
    ) -> [InboxAppGroup] {
        var byApp: [String: [Element]] = [:]
        for element in elements {
            byApp[app(element), default: []].append(element)
        }
        return byApp
            .compactMap { normalized, group -> (key: Key, app: InboxAppGroup)? in
                let ordered = orderInApp(group)
                guard let oldest = ordered.map(oldestKey).min() else { return nil }
                let appGroup = InboxAppGroup(
                    key: InboxAppKey(status: status, app: normalized),
                    name: normalized.isEmpty ? noAppName : normalized,
                    items: ordered.map(makeItem)
                )
                return (oldest, appGroup)
            }
            .sorted { lhs, rhs in
                if lhs.key != rhs.key { return lhs.key < rhs.key }
                return lhs.app.key.app < rhs.app.key.app
            }
            .map(\.app)
    }

    /// Clusters drafts sharing a non-nil `projectId` together at the position of the project's oldest draft.
    private static func orderDraftsKeepingProjectsTogether(_ drafts: [ClaudioTask]) -> [ClaudioTask] {
        let sorted = drafts.sorted {
            DateIDKey(date: $0.createdAt, id: $0.id) < DateIDKey(date: $1.createdAt, id: $1.id)
        }
        var byProject: [Int64: [ClaudioTask]] = [:]
        for task in sorted {
            if let pid = task.projectId {
                byProject[pid, default: []].append(task)
            }
        }
        var placed = Set<Int64>()
        var result: [ClaudioTask] = []
        result.reserveCapacity(sorted.count)
        for task in sorted {
            if let pid = task.projectId {
                guard placed.insert(pid).inserted else { continue }
                result.append(contentsOf: byProject[pid] ?? [])
            } else {
                result.append(task)
            }
        }
        return result
    }

    private static func taskGroupApp(_ group: InboxTaskGroup) -> String {
        let fromTask = normalizeApp(group.task?.app)
        return fromTask.isEmpty ? normalizeApp(group.questions.first?.app) : fromTask
    }

    private static func normalizeApp(_ raw: String?) -> String {
        raw?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    }

    private struct DateIDKey: Comparable {
        let date: Date
        let id: Int64

        static func < (lhs: Self, rhs: Self) -> Bool {
            if lhs.date != rhs.date { return lhs.date < rhs.date }
            return lhs.id < rhs.id
        }
    }

    private struct TaskGroupKey: Comparable {
        let questionID: Int64
        let taskID: Int64

        static func < (lhs: Self, rhs: Self) -> Bool {
            if lhs.questionID != rhs.questionID { return lhs.questionID < rhs.questionID }
            return lhs.taskID < rhs.taskID
        }
    }
}
