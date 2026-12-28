import Foundation

/// One page of GET /api/tasks?status=done&limit=N[&before=cursor]: done tasks, newest first.
public struct TaskPage: Codable, Hashable, Sendable {
    public var tasks: [ClaudioTask]
    /// The `before` value of the next page; nil on the last page.
    public var nextCursor: String?
    public var hasMore: Bool

    public init(tasks: [ClaudioTask], nextCursor: String? = nil, hasMore: Bool = false) {
        self.tasks = tasks
        self.nextCursor = nextCursor
        self.hasMore = hasMore
    }
}

/// What a paged request got back: a page, or the plain list a server from before paging sends
/// when it ignores limit and before.
public enum TaskPageResponse: Hashable, Sendable {
    case page(TaskPage)
    case legacy([ClaudioTask])

    public static func decode(_ data: Data, decoder: JSONDecoder = JSON.decoder) throws -> TaskPageResponse {
        if let list = try? decoder.decode([ClaudioTask].self, from: data) {
            return .legacy(list)
        }
        return .page(try decoder.decode(TaskPage.self, from: data))
    }
}

/// The Completed list's list and paging state.
public struct CompletedFeed: Hashable, Sendable {
    /// Done tasks, newest first, no id twice.
    public var tasks: [ClaudioTask] = []
    /// The `before` of the next page.
    public var cursor: String?
    /// False once the server said there is nothing older (or on a server without paging).
    public var hasMore = true
    public var isLoading = false
    /// The last failed load; the list shows a retry row instead of blocking.
    public var error: String?
    /// True once a first page loaded.
    public var loaded = false
    /// The server ignored paging: the list is RecentlyCompletedTasks over every task.
    public var legacy = false

    public init() {}
}

/// Pure paging logic for the Completed list.
public enum CompletedPaging {
    public static let pageSize = 20

    /// The server's order: newest completed_at first (a missing one counts as 0), id breaking ties.
    public static func isBefore(_ lhs: ClaudioTask, _ rhs: ClaudioTask) -> Bool {
        let l = millis(lhs.completedAt), r = millis(rhs.completedAt)
        if l != r { return l > r }
        return lhs.id > rhs.id
    }

    /// Adds a page to the list: a task already listed is replaced by the page's copy, tasks that
    /// are no longer done are dropped, and the result is in the server's order.
    public static func merge(_ list: [ClaudioTask], with page: [ClaudioTask]) -> [ClaudioTask] {
        var byId: [Int64: ClaudioTask] = [:]
        for t in list { byId[t.id] = t }
        for t in page { byId[t.id] = t }
        return byId.values.filter { $0.status == "done" }.sorted(by: isBefore)
    }

    /// The cursor that continues the list after `task`: "<completed_at ms>:<id>", as the server writes it.
    public static func cursor(after task: ClaudioTask) -> String {
        "\(millis(task.completedAt)):\(task.id)"
    }

    /// The next page's cursor: the server's when it sent one, else the one after the list's oldest task.
    public static func nextCursor(page: TaskPage, list: [ClaudioTask]) -> String? {
        guard page.hasMore else { return nil }
        return page.nextCursor ?? list.last.map(cursor(after:))
    }

    /// Whether the row that just appeared should load the next page: it is the last row, more
    /// exist, nothing is loading, and the last load did not fail (that shows a retry row).
    /// `lastRow` is the last task row the list shows when it differs from the oldest task (the
    /// list grouped by project); nil means the oldest task's row.
    public static func shouldLoadMore(appeared id: Int64, lastRow: Int64? = nil, feed: CompletedFeed) -> Bool {
        feed.loaded && feed.hasMore && !feed.isLoading && feed.error == nil && (lastRow ?? feed.tasks.last?.id) == id
    }

    /// Applies a first page (`replacing`) or a later page to the feed.
    public static func apply(_ response: TaskPageResponse, to feed: CompletedFeed, replacing: Bool, now: Date = .now) -> CompletedFeed {
        var f = feed
        f.isLoading = false
        f.error = nil
        f.loaded = true
        switch response {
        case .legacy(let all):
            f.legacy = true
            f.hasMore = false
            f.cursor = nil
            f.tasks = RecentlyCompletedTasks.select(from: all, now: now)
        case .page(let page):
            f.legacy = false
            f.tasks = merge(replacing ? [] : feed.tasks, with: page.tasks)
            f.hasMore = page.hasMore
            f.cursor = nextCursor(page: page, list: f.tasks)
            if f.cursor == nil { f.hasMore = false }
        }
        return f
    }

    /// A task event: a done task joins the list (a newly done one lands at the top); a task
    /// that is no longer done, or is deleted, leaves it.
    public static func upsert(_ task: ClaudioTask, deleted: Bool = false, in list: [ClaudioTask]) -> [ClaudioTask] {
        let rest = list.filter { $0.id != task.id }
        guard !deleted, task.status == "done" else { return rest }
        return merge(rest, with: [task])
    }

    /// Reconciles the list with every task the app knows (GET /api/tasks, which leaves out
    /// cancelled ones): listed tasks take their fresh copy or leave when no longer done or gone,
    /// and done tasks inside the loaded range (all of them once nothing older remains) join.
    public static func sync(_ list: [ClaudioTask], with all: [ClaudioTask], hasMore: Bool) -> [ClaudioTask] {
        let byId = Dictionary(all.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
        let kept = list.compactMap { byId[$0.id] }
        let oldest = list.last
        let joining = all.filter { t in
            guard t.status == "done" else { return false }
            if !hasMore { return true }
            guard let oldest else { return false }
            return isBefore(t, oldest)
        }
        return merge(kept, with: joining)
    }

    /// A task event applied to the feed. Before the first page, and on a server without paging
    /// (its list is rebuilt from every task), the feed is left alone.
    public static func apply(event task: ClaudioTask, deleted: Bool, to feed: CompletedFeed) -> CompletedFeed {
        guard feed.loaded, !feed.legacy else { return feed }
        var f = feed
        f.tasks = upsert(task, deleted: deleted, in: feed.tasks)
        return f
    }

    /// A fresh list of every task applied to the feed (see sync).
    public static func apply(allTasks all: [ClaudioTask], to feed: CompletedFeed, now: Date = .now) -> CompletedFeed {
        guard feed.loaded else { return feed }
        var f = feed
        f.tasks = feed.legacy
            ? RecentlyCompletedTasks.select(from: all, now: now)
            : sync(feed.tasks, with: all, hasMore: feed.hasMore)
        return f
    }

    static func millis(_ date: Date?) -> Int64 {
        guard let date else { return 0 }
        return Int64((date.timeIntervalSince1970 * 1000).rounded())
    }
}
