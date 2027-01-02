import Foundation

/// A task that has at least one open question, with those questions (oldest first).
public struct InboxTaskGroup: Identifiable, Hashable, Sendable {
    public var taskId: Int64
    /// The task as GET /api/tasks returned it; nil when it is not in that list
    /// (cancelled tasks are left out of it, or the list has not loaded yet).
    public var task: ClaudioTask?
    public var questions: [Question]

    public var id: Int64 { taskId }

    public init(taskId: Int64, task: ClaudioTask?, questions: [Question]) {
        self.taskId = taskId
        self.task = task
        self.questions = questions
    }

    /// The task's title, or "Task #id" when the task or its title is missing.
    public var title: String {
        if let t = task?.title, !t.isEmpty { return t }
        return "Task #\(taskId)"
    }

    /// The task's app, falling back to the app of its first question.
    public var app: String { task?.app ?? questions.first?.app ?? "" }
}

/// The Next segment's sections: tasks that need review (stuck: a merge conflict, a failed
/// check, a task that could not start), tasks with open questions, questions with no task,
/// running tasks, completing tasks, then draft tasks (not yet approved or queued) that have no
/// open question.
public struct InboxSections: Hashable, Sendable {
    public var needsReview: [ClaudioTask]
    public var taskGroups: [InboxTaskGroup]
    public var taskless: [Question]
    public var running: [ClaudioTask]
    public var completing: [ClaudioTask]
    public var drafts: [ClaudioTask]

    public init(
        needsReview: [ClaudioTask] = [],
        taskGroups: [InboxTaskGroup],
        taskless: [Question],
        running: [ClaudioTask] = [],
        completing: [ClaudioTask] = [],
        drafts: [ClaudioTask] = []
    ) {
        self.needsReview = needsReview
        self.taskGroups = taskGroups
        self.taskless = taskless
        self.running = running
        self.completing = completing
        self.drafts = drafts
    }

    /// How many things need the user's attention, the number on the Tasks tab: each task with
    /// open questions (however many it has) or that needs review, each draft the user can
    /// approve, each taskless question, each open review (a revising one waits on an agent) and
    /// each new-task send that failed. A task counts once even if it is in more than one
    /// section. Running tasks and drafts that cannot be approved yet are listed but not counted.
    public func attentionCount(reviews: [Review], failedSends: Int) -> Int {
        let approvable = drafts.filter { $0.displayStatus == "draft" && TaskDisplay.canSwipeApprove($0) }
        let taskIds = Set(taskGroups.map(\.taskId) + (needsReview + approvable).map(\.id))
        return taskIds.count + taskless.count + reviews.filter { $0.status == .open }.count + failedSends
    }

    public var isEmpty: Bool {
        needsReview.isEmpty && taskGroups.isEmpty && taskless.isEmpty && running.isEmpty && completing.isEmpty && drafts.isEmpty
    }

    /// The title of the taskless questions section: "Other questions" when tasks with open
    /// questions are listed above it, else "Questions".
    public static func tasklessTitle(hasTaskGroups: Bool) -> String {
        hasTaskGroups ? "Other questions" : "Questions"
    }

    /// Groups the open questions by task_id. Answered questions are dropped, so a task with
    /// no open question gets no group. Groups are ordered by their oldest open question, and
    /// questions inside each group and in the taskless list by id. Tasks that need review and
    /// have no open question come first (picked by NextReviewTasks.select). Running tasks without
    /// an open question follow (picked by NextRunningTasks.select), then completing tasks without
    /// an open question (picked by NextCompletingTasks.select), then draft tasks without an open
    /// question (picked by NextDraftTasks.select).
    public static func group(open: [Question], tasks: [ClaudioTask]) -> InboxSections {
        let byId = Dictionary(tasks.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
        var buckets: [Int64: [Question]] = [:]
        var taskless: [Question] = []
        for q in open where q.isOpen {
            if let tid = q.taskId {
                buckets[tid, default: []].append(q)
            } else {
                taskless.append(q)
            }
        }
        let groups = buckets.map { tid, qs in
            InboxTaskGroup(taskId: tid, task: byId[tid], questions: qs.sorted { $0.id < $1.id })
        }
        .sorted { ($0.questions.first?.id ?? 0) < ($1.questions.first?.id ?? 0) }
        let groupedTaskIds = Set(groups.map(\.taskId))
        return InboxSections(
            needsReview: NextReviewTasks.select(from: tasks, excluding: groupedTaskIds),
            taskGroups: groups,
            taskless: taskless.sorted { $0.id < $1.id },
            running: NextRunningTasks.select(from: tasks, excluding: groupedTaskIds),
            completing: NextCompletingTasks.select(from: tasks, excluding: groupedTaskIds),
            drafts: NextDraftTasks.select(from: tasks, excluding: groupedTaskIds)
        )
    }
}

/// Selects the tasks listed in the Next segment's Needs review section, at the top of the list.
public enum NextReviewTasks {
    /// Returns tasks whose status is "needs_review", deduped by id, excluding any id in
    /// `excluding` (tasks already listed under their open questions), oldest first, by id on ties.
    public static func select(from tasks: [ClaudioTask], excluding: Set<Int64> = []) -> [ClaudioTask] {
        var seen = Set<Int64>()
        return tasks
            .filter { $0.status == "needs_review" && !excluding.contains($0.id) && seen.insert($0.id).inserted }
            .sorted { lhs, rhs in
                if lhs.createdAt != rhs.createdAt { return lhs.createdAt < rhs.createdAt }
                return lhs.id < rhs.id
            }
    }
}

/// Selects the running tasks listed in the Next segment's Running section.
public enum NextRunningTasks {
    /// Returns tasks whose server `display_status` is "running", deduped by id, excluding any
    /// id in `excluding` (tasks already listed under their open questions), oldest started first
    /// (falling back to createdAt when startedAt is nil, and by id on ties).
    public static func select(from tasks: [ClaudioTask], excluding: Set<Int64> = []) -> [ClaudioTask] {
        selectByStart(from: tasks, displayStatus: "running", excluding: excluding)
    }
}

/// Selects the completing tasks listed in the Next segment's Completing section.
public enum NextCompletingTasks {
    /// Returns tasks whose server `display_status` is "completing", deduped by id, excluding any
    /// id in `excluding` (tasks already listed under their open questions), oldest started first
    /// (falling back to createdAt when startedAt is nil, and by id on ties).
    public static func select(from tasks: [ClaudioTask], excluding: Set<Int64> = []) -> [ClaudioTask] {
        selectByStart(from: tasks, displayStatus: "completing", excluding: excluding)
    }
}

private func selectByStart(from tasks: [ClaudioTask], displayStatus: String, excluding: Set<Int64>) -> [ClaudioTask] {
    var seen = Set<Int64>()
    return tasks
        .filter {
            $0.displayStatus == displayStatus
                && !excluding.contains($0.id)
                && seen.insert($0.id).inserted
        }
        .sorted { lhs, rhs in
            let lDate = lhs.startedAt ?? lhs.createdAt
            let rDate = rhs.startedAt ?? rhs.createdAt
            if lDate != rDate { return lDate < rDate }
            return lhs.id < rhs.id
        }
}

/// Selects the draft tasks listed in the Next segment's Drafts section.
public enum NextDraftTasks {
    /// Returns tasks whose server display_status is "draft" (a draft being edited is on hold
    /// but still displays as a draft, so it keeps its row), never cancelled ones, and whose id is not in `excluding` (tasks already listed under their open questions), oldest first, by id on ties.
    public static func select(from tasks: [ClaudioTask], excluding: Set<Int64> = []) -> [ClaudioTask] {
        var seen = Set<Int64>()
        return tasks
            .filter { $0.displayStatus == "draft" && !excluding.contains($0.id) && seen.insert($0.id).inserted }
            .sorted { lhs, rhs in
                if lhs.createdAt != rhs.createdAt { return lhs.createdAt < rhs.createdAt }
                return lhs.id < rhs.id
            }
    }
}

/// Selects the tasks listed in the Queued subtab: approved, and waiting for their turn to run.
public enum QueuedTasks {
    /// By the server's display_status, so a queued task held while it is edited still counts.
    public static func isQueued(_ task: ClaudioTask) -> Bool { task.displayStatus == "queued" }

    /// Returns the queued tasks, deduped by id, in the order the runner takes the ones that are
    /// ready: forced ones first, then the highest priority, then the oldest (by id, as the server does).
    public static func select(from tasks: [ClaudioTask]) -> [ClaudioTask] {
        var seen = Set<Int64>()
        return tasks
            .filter { isQueued($0) && seen.insert($0.id).inserted }
            .sorted { lhs, rhs in
                if lhs.forced != rhs.forced { return lhs.forced }
                if lhs.priority != rhs.priority { return lhs.priority > rhs.priority }
                return lhs.id < rhs.id
            }
    }

    /// The same tasks in the order the user just dragged them into, while the server saves it.
    /// Tasks `order` does not name (queued since) follow, in running order; nil is running order.
    /// Forced tasks stay on top, since no drag puts another task before them.
    public static func select(from tasks: [ClaudioTask], order: [Int64]?) -> [ClaudioTask] {
        let running = select(from: tasks)
        guard let order else { return running }
        let place = Dictionary(order.enumerated().map { ($1, $0) }, uniquingKeysWith: { first, _ in first })
        let dragged = running.filter { place[$0.id] != nil }.sorted { place[$0.id, default: 0] < place[$1.id, default: 0] }
        let shown = dragged + running.filter { place[$0.id] == nil }
        return shown.filter(\.forced) + shown.filter { !$0.forced }
    }

    /// The ids of `tasks` after a List's onMove: the rows at `source` go before the row that was
    /// at `destination` (tasks.count: to the end). nil when nothing moves, or when the offsets are
    /// not of this list.
    public static func order(of tasks: [ClaudioTask], moving source: IndexSet, to destination: Int) -> [Int64]? {
        let ids = tasks.map(\.id)
        guard !source.isEmpty, source.allSatisfy(ids.indices.contains), (0...ids.count).contains(destination) else {
            return nil
        }
        let moved = source.map { ids[$0] }
        let before = ids.indices.filter { $0 < destination && !source.contains($0) }.map { ids[$0] }
        let after = ids.indices.filter { $0 >= destination && !source.contains($0) }.map { ids[$0] }
        let result = before + moved + after
        return result == ids ? nil : result
    }
}

/// Selects the drafts listed above the queued tasks in the Queued subtab: the ones the orchestrator
/// has yet to place in a project, in the order it will.
public enum PlacementQueue {
    /// The server's model.Task.AwaitsPlacement: not one on hold, nor one the orchestrator gave up on.
    public static func isWaiting(_ task: ClaudioTask) -> Bool {
        task.status == "draft" && TaskDisplay.isAwaitingOrchestrator(task)
    }

    /// The waiting drafts of every app, deduped by id: the one being placed now, then by the server's
    /// order. A server without one places the oldest first. `order` is the one the user just dragged
    /// them into, while the server saves it; drafts it does not name follow.
    public static func select(from tasks: [ClaudioTask], order: [Int64]? = nil) -> [ClaudioTask] {
        let dragged = Dictionary((order ?? []).enumerated().map { ($1, $0) }, uniquingKeysWith: { first, _ in first })
        var seen = Set<Int64>()
        return tasks
            .filter { isWaiting($0) && seen.insert($0.id).inserted }
            .sorted { key($0, dragged) < key($1, dragged) }
    }

    private static func key(_ task: ClaudioTask, _ dragged: [Int64: Int]) -> (Int, Int, Int64, Int64) {
        (task.beingPlaced ? 0 : 1, dragged[task.id] ?? .max, task.placementOrder ?? task.id, task.id)
    }

    /// Whether dragging may change the order of `tasks`: the server keeps one, and at least two of
    /// them still wait for their pass.
    public static func canReorder(_ tasks: [ClaudioTask]) -> Bool {
        tasks.allSatisfy { $0.placementOrder != nil } && tasks.count { !$0.beingPlaced } > 1
    }

    /// The ids to send after a List's onMove, as QueuedTasks.order gives them. The draft being placed
    /// is left out: it stays on top, and its pass no longer depends on the order.
    public static func order(of tasks: [ClaudioTask], moving source: IndexSet, to destination: Int) -> [Int64]? {
        guard let moved = QueuedTasks.order(of: tasks, moving: source, to: destination) else { return nil }
        let placed = Set(tasks.filter(\.beingPlaced).map(\.id))
        let result = moved.filter { !placed.contains($0) }
        return result == tasks.map(\.id).filter { !placed.contains($0) } ? nil : result
    }

    /// The Mac list's selection after it reports `proposed`. A list drops the selection when its row
    /// goes away. Opening a waiting draft puts it on hold, which takes its row out of the section;
    /// that must not close the screen that was just opened.
    public static func selection(
        from current: InboxRoute?, to proposed: InboxRoute?, in tasks: [ClaudioTask]
    ) -> InboxRoute? {
        guard proposed == nil, case .taskDetail(let id) = current,
              let task = tasks.first(where: { $0.id == id }),
              TaskDisplay.isAwaitingOrchestrator(task), !isWaiting(task) else { return proposed }
        return current
    }
}

/// Selects the tasks listed in the Completed subtab.
public enum RecentlyCompletedTasks {
    public static let defaultLimit = 10
    public static let defaultMaxAge: TimeInterval = 7 * 24 * 60 * 60

    /// Returns done tasks completed within `maxAge` of `now`, newest first, capped at `limit`.
    public static func select(
        from tasks: [ClaudioTask],
        now: Date = .now,
        limit: Int = defaultLimit,
        maxAge: TimeInterval = defaultMaxAge
    ) -> [ClaudioTask] {
        guard limit > 0 else { return [] }
        let cutoff = now.addingTimeInterval(-maxAge)
        return tasks
            .filter { task in
                guard task.status == "done", let completedAt = task.completedAt else { return false }
                return completedAt >= cutoff
            }
            .sorted { lhs, rhs in
                let lDate = lhs.completedAt ?? .distantPast
                let rDate = rhs.completedAt ?? .distantPast
                if lDate != rDate { return lDate > rDate }
                return lhs.id > rhs.id
            }
            .prefix(limit)
            .map { $0 }
    }
}

/// Identifies which open questions belong to a multi-question card screen.
public enum QuestionGroupScope: Hashable, Sendable {
    case project(Int64)
    case session(String)
}

/// Destination for a card with multiple open questions that are not owned by a single task
/// (e.g. orchestrator questions for a project, or standalone questions asked in one session).
public struct QuestionGroupRoute: Hashable, Sendable {
    public var scope: QuestionGroupScope
    public var title: String
    public var questionIDs: [Int64]

    public init(scope: QuestionGroupScope, title: String, questionIDs: [Int64] = []) {
        self.scope = scope
        self.title = title
        self.questionIDs = questionIDs
    }

    /// Open questions currently matching this group's scope, oldest first.
    public func openQuestions(in open: [Question], tasks: [ClaudioTask]) -> [Question] {
        let result: [Question]
        switch scope {
        case .project(let projectID):
            let projectTaskIDs = Set(tasks.lazy.filter { $0.projectId == projectID }.map(\.id))
            result = open.filter { q in
                guard q.isOpen else { return false }
                if q.projectId == projectID { return true }
                if let tid = q.taskId, projectTaskIDs.contains(tid) { return true }
                return false
            }
        case .session(let sessionID):
            result = open.filter { q in
                q.isOpen && q.sessionId == sessionID && q.taskId == nil && q.projectId == nil
            }
        }
        return result.sorted { $0.id < $1.id }
    }
}

/// A screen on the Tasks tab's navigation stack, which its three subtabs share: where a row's tap
/// or a push notification lands.
public enum InboxRoute: Hashable, Sendable {
    case task(Int64)
    case question(Question)
    /// A list of open questions that share a card (a project's or session's questions).
    case questionGroup(QuestionGroupRoute)
    /// A task's details screen, opened from a row that lists the task itself.
    case taskDetail(Int64)
    /// A review, opened in the web view from a row or a push.
    case review(Int64)
    /// An app's dependency graph, pushed onto the current tab's stack on iOS.
    case appGraph(String)

    /// The path that opens a question: through its task's screen when it has a task.
    public static func path(to question: Question) -> [InboxRoute] {
        if let tid = question.taskId, question.isOpen {
            return [.task(tid), .question(question)]
        }
        return [.question(question)]
    }

    /// The path after opening `app`'s dependency graph: replaces a graph already on top of the
    /// stack (for example, a follow-up task created from a graph's task details sheet) instead of
    /// stacking a second graph on top of it.
    public static func path(_ path: [InboxRoute], openingGraph app: String) -> [InboxRoute] {
        if case .appGraph = path.last {
            var updated = path
            updated[updated.count - 1] = .appGraph(app)
            return updated
        }
        return path + [.appGraph(app)]
    }
}

/// The Tasks tab's subtabs, in the order they are shown: what needs the user next, the approved
/// tasks waiting to run, and what is finished. The Mac sidebar's Tasks group has the same three.
public enum TasksSubtab: String, Hashable, Sendable, CaseIterable, Identifiable {
    case inbox, queued, completed

    public var id: Self { self }

    public var title: String {
        switch self {
        case .inbox: "Inbox"
        case .queued: "Queued"
        case .completed: "Completed"
        }
    }

    /// The label shown in the iOS segmented picker, with a Unicode subscript count: on Inbox what
    /// needs attention (the Tasks tab badge's number, for example "Inbox₆"), on Completed the
    /// unseen done tasks ("Completed₃"). No count at 0, "₉₉₊" above 99; Queued never has one.
    public func segmentTitle(inboxAttention: Int, unseenCompleted: Int) -> String {
        let count = switch self {
        case .inbox: inboxAttention
        case .queued: 0
        case .completed: unseenCompleted
        }
        return title + (InboxTabBadge.subscriptText(count: count) ?? "")
    }

    /// The readable accessibility label for the iOS segmented picker (for example
    /// "Inbox, 6 needing attention" or "Completed, 99+ new").
    public func segmentAccessibilityLabel(inboxAttention: Int, unseenCompleted: Int) -> String {
        switch self {
        case .inbox:
            InboxTabBadge.text(count: inboxAttention).map { "\(title), \($0) needing attention" } ?? title
        case .queued:
            title
        case .completed:
            InboxTabBadge.text(count: unseenCompleted).map { "\(title), \($0) new" } ?? title
        }
    }

    public var systemImage: String {
        switch self {
        case .inbox: "tray"
        case .queued: "clock"
        case .completed: "checkmark.circle"
        }
    }

    /// The subtab that lists a question: the Inbox while it is open, Completed once answered.
    public static func listing(_ question: Question) -> TasksSubtab {
        question.isOpen ? .inbox : .completed
    }

    /// The subtab that lists a review: the Inbox while it is open or revising, Completed once
    /// decided or superseded.
    public static func listing(_ review: Review) -> TasksSubtab {
        review.status == .open || review.status == .revising ? .inbox : .completed
    }

    /// The subtab that lists a task: Completed once done, Queued while it waits to run (also
    /// while held for an edit), else the Inbox.
    public static func listing(_ task: ClaudioTask) -> TasksSubtab {
        if task.status == "done" { return .completed }
        return QueuedTasks.isQueued(task) ? .queued : .inbox
    }
}

/// The rules for switching between Tasks subtabs by swiping from the left or right screen edge:
/// a swipe from the left edge moves right to the previous subtab; one from the right edge moves
/// left to the next, wrapping around at the ends.
public enum TasksSubtabSwipe {
    /// Which horizontal screen edge a swipe started from.
    public enum Edge: Hashable, Sendable {
        case left
        case right
    }

    /// Minimum horizontal travel (in points) in the edge's inward direction to switch on release.
    public static let distanceThreshold: Double = 60
    /// Minimum inward horizontal velocity (points/second) to switch on a quick flick, even if
    /// the drag was shorter than `distanceThreshold`.
    public static let velocityThreshold: Double = 350
    /// A flick still needs at least this much inward travel (in points), so a tap or tiny jitter
    /// at the edge never switches lists.
    public static let flickMinDistance: Double = 16
    /// A drag is a horizontal edge swipe only when it moves inward at least this many times
    /// faster than vertically; otherwise vertical scrolling keeps it.
    public static let horizontalBias: Double = 1.25

    /// The subtab a swipe starting at `edge` leads to from `current`, wrapping around at the ends
    /// (Inbox wraps left to Completed; Completed wraps right to Inbox).
    public static func target(from current: TasksSubtab, edge: Edge) -> TasksSubtab {
        let all = TasksSubtab.allCases
        let index = all.firstIndex(of: current) ?? 0
        let count = all.count
        let nextIndex = switch edge {
        case .left: (index - 1 + count) % count
        case .right: (index + 1) % count
        }
        return all[nextIndex]
    }

    /// True when a drag starting at `edge` with this direction (right and down are positive) is
    /// moving inward and mostly horizontally.
    public static func claims(edge: Edge, dx: Double, dy: Double) -> Bool {
        let inward = inwardAmount(dx, from: edge)
        return inward > 0 && inward >= abs(dy) * horizontalBias
    }

    /// The subtab to switch to when an edge swipe from `edge` ends with horizontal translation
    /// `translationX` (points) and velocity `velocityX` (points/second), or nil if the swipe was
    /// too short or slow, went the wrong way, or was flicked back to cancel.
    public static func destination(
        from current: TasksSubtab,
        edge: Edge,
        translationX: Double,
        velocityX: Double
    ) -> TasksSubtab? {
        let next = target(from: current, edge: edge)
        let distance = inwardAmount(translationX, from: edge)
        let speed = inwardAmount(velocityX, from: edge)
        if distance >= distanceThreshold && speed > -velocityThreshold { return next }
        if distance >= flickMinDistance && speed >= velocityThreshold { return next }
        return nil
    }

    private static func inwardAmount(_ value: Double, from edge: Edge) -> Double {
        switch edge {
        case .left: value
        case .right: -value
        }
    }
}

/// The app's bottom tab bar items, in the order they are shown. Settings and Orchestrator Queue
/// are not tabs: they open from the three-dot menu next to the connection icon.
///
/// `newTask` is an action item, not a real tab: tapping it opens the New Task sheet and the
/// tab that was selected stays selected (see `selecting(_:from:)`).
public enum AppTab: Hashable, Sendable, CaseIterable {
    case newTask, cards, tasks, loops

    /// Whether tapping this item runs an action instead of showing a tab's content.
    public var isAction: Bool { self == .newTask }

    /// What a tap on `tapped` does while `current` is selected: the tab that ends up selected
    /// and whether to present the New Task sheet. Action items never become the selection.
    public static func selecting(_ tapped: AppTab, from current: AppTab) -> (selection: AppTab, presentsNewTask: Bool) {
        if tapped.isAction {
            return (current.isAction ? .tasks : current, tapped == .newTask)
        }
        return (tapped, false)
    }
}

/// Where a tapped push lands: a subtab of Tasks and the path to set on the Tasks tab's stack.
public enum PushDestination: Hashable, Sendable {
    case inbox([InboxRoute])
    case completed([InboxRoute])

    public var subtab: TasksSubtab {
        switch self {
        case .inbox: .inbox
        case .completed: .completed
        }
    }

    /// Resolves a push route against the question or review the store has for it (nil when
    /// the store does not know it, even after a refresh).
    ///
    /// - A known open question opens in the Inbox, through its task's screen when it has one;
    ///   an answered one opens on its own in Completed. An unknown question lands on the Inbox root.
    /// - An open or revising review opens in the Inbox, a decided or superseded one in
    ///   Completed. An unknown review opens in the Inbox anyway: the page loads by id.
    /// - A task push opens the task's details in Completed.
    public static func resolve(_ route: PushRoute, question: Question?, review: Review?) -> PushDestination {
        switch route {
        case .question(let id):
            guard let question, question.id == id else { return .inbox([]) }
            return TasksSubtab.listing(question) == .inbox
                ? .inbox(InboxRoute.path(to: question))
                : .completed([.question(question)])
        case .review(let id):
            if let review, review.id == id, TasksSubtab.listing(review) == .completed {
                return .completed([.review(id)])
            }
            return .inbox([.review(id)])
        case .taskDetail(let id):
            return .completed([.taskDetail(id)])
        }
    }

    /// Whether a tapped push had to wait, by the time since it was first tried.
    public static func hadToWait(_ elapsed: Duration) -> Bool { elapsed > .seconds(3) }

    /// What to say instead of opening a tapped push, or nil to open it. One that had to wait for
    /// the server comes when the user may be writing something that opening would throw away.
    /// A request in flight alone loses nothing (reconnecting itself registers the device).
    public func heldNotice(for route: PushRoute, waited: Bool, blockers: UpdateBlockers) -> String? {
        guard waited, !blockers.subtracting(.sending).isEmpty else { return nil }
        let item = switch route {
        case .question: "question"
        case .review: "review"
        case .taskDetail: "task"
        }
        let place = subtab == .completed ? "Completed" : "the Inbox"
        return "The \(item) you tapped is in \(place)."
    }
}
