import Foundation

/// A row in the Mac window's sidebar. The Tasks group (Inbox, Queued, Completed), Cards, and the
/// Orchestrator Queue and Loops are fixed rows (⌘1–⌘6); every app from GET /api/apps follows, opening its graph.
public enum SidebarItem: Hashable, Sendable, Identifiable {
    case inbox, queued, completed
    /// Project cards grid across all apps (ordered by `ProjectCard.pinned`).
    case cards
    /// The Orchestrator Queue: the orchestrator's jobs, not the queued tasks.
    case queue
    /// Recurring loops: list and one loop's detail.
    case loops
    case app(String)

    public var id: String {
        switch self {
        case .inbox: "inbox"
        case .queued: "queued"
        case .completed: "completed"
        case .cards: "cards"
        case .queue: "queue"
        case .loops: "loops"
        case .app(let name): "app:\(name)"
        }
    }

    /// The row for one of the Tasks group's lists.
    public init(_ subtab: TasksSubtab) {
        switch subtab {
        case .inbox: self = .inbox
        case .queued: self = .queued
        case .completed: self = .completed
        }
    }

    public static let fixed: [SidebarItem] = TasksSubtab.allCases.map { SidebarItem($0) } + [.cards, .queue, .loops]

    public static func rows(apps: [String]) -> [SidebarItem] {
        fixed + apps.map(SidebarItem.app)
    }

    /// ⌘1 to ⌘6 (Inbox, Queued, Completed, Cards, Orchestrator Queue, Loops).
    public static func forShortcut(_ digit: Int) -> SidebarItem? {
        (1...fixed.count).contains(digit) ? fixed[digit - 1] : nil
    }

    /// The Tasks lists and Loops show sidebar · list · detail; Cards, the queue and an app graph take the
    /// list and detail columns together.
    public var hasListColumn: Bool {
        switch self {
        case .inbox, .queued, .completed, .loops: true
        case .cards, .queue, .app: false
        }
    }
}

/// What the Mac window shows: the sidebar row and, for the Tasks lists, the selected row
/// whose screen fills the detail column. Every way of opening something (a row click, a
/// notification, the palette, Show in app graph, a created task) goes through here.
public struct MacWindowState: Hashable, Sendable {
    public var sidebar: SidebarItem = .cards
    public var inboxSelection: InboxRoute?
    public var queuedSelection: InboxRoute?
    public var completedSelection: InboxRoute?
    /// The slug of the loop shown in the detail column.
    public var loopSelection: String?
    /// How many times something was opened into the Inbox, so that opening the item that is
    /// already selected opens its app group again. Row clicks do not count.
    public private(set) var inboxOpenRequests = 0

    public init() {}

    /// An open question lands in the Inbox (on its task's screen when it has one); an answered
    /// one in Completed.
    public mutating func open(question: Question) {
        if question.isOpen {
            sidebar = .inbox
            inboxSelection = question.taskId.map(InboxRoute.task) ?? .question(question)
            inboxOpenRequests += 1
        } else {
            sidebar = .completed
            completedSelection = .question(question)
        }
    }

    /// Opens a task's details in the list that holds it (TasksSubtab.listing).
    public mutating func open(taskID: Int64, in subtab: TasksSubtab) {
        sidebar = SidebarItem(subtab)
        switch subtab {
        case .inbox:
            inboxSelection = .taskDetail(taskID)
            inboxOpenRequests += 1
        case .queued: queuedSelection = .taskDetail(taskID)
        case .completed: completedSelection = .taskDetail(taskID)
        }
    }

    public mutating func open(reviewID: Int64, isDecided: Bool) {
        if isDecided {
            sidebar = .completed
            completedSelection = .review(reviewID)
        } else {
            sidebar = .inbox
            inboxSelection = .review(reviewID)
            inboxOpenRequests += 1
        }
    }

    /// A clicked notification, resolved by PushDestination as on iOS. The window shows one
    /// screen per column, so it opens the path's first screen (a question's task screen when it
    /// has a task, as `open(question:)` does); an empty path shows the list alone.
    public mutating func open(_ destination: PushDestination) {
        switch destination {
        case .inbox(let path):
            sidebar = .inbox
            inboxSelection = path.first
            inboxOpenRequests += 1
        case .completed(let path):
            sidebar = .completed
            completedSelection = path.first
        }
    }

    public mutating func openLoop(_ slug: String) {
        sidebar = .loops
        loopSelection = slug
    }

    public mutating func loopDeleted(_ slug: String) {
        if loopSelection == slug { loopSelection = nil }
    }

    public mutating func showGraph(app: String) {
        sidebar = .app(app)
    }

    /// The review page reported a decision: leave its screen if it is the one shown.
    public mutating func reviewClosed(_ id: Int64) {
        if inboxSelection == .review(id) { inboxSelection = nil }
        if completedSelection == .review(id) { completedSelection = nil }
    }

    /// Task `id` was deleted from its details screen: leave that screen if it is the one shown.
    public mutating func taskDeleted(_ id: Int64) {
        if inboxSelection == .task(id) || inboxSelection == .taskDetail(id) { inboxSelection = nil }
        if queuedSelection == .taskDetail(id) { queuedSelection = nil }
        if completedSelection == .taskDetail(id) { completedSelection = nil }
    }
}
