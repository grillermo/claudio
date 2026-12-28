import Foundation

/// The Completed list's search: the active query and its results, kept apart from the normal
/// feed so clearing the query brings that list back as it was.
public struct CompletedSearchState: Hashable, Sendable {
    /// The trimmed query the results are for; "" while the normal list shows.
    public var query = ""
    /// The results, best match first, paged like the normal feed. `legacy` means the server
    /// does not support q and the results are the loaded rows filtered locally.
    public var results = CompletedFeed()

    public init() {}

    /// True while a non-blank query is set: the list shows `results`, not the normal feed.
    public var isActive: Bool { !query.isEmpty }
}

/// What a change of the search field's text should do.
public enum CompletedSearchAction: Hashable, Sendable {
    /// The trimmed query did not change (e.g. a space typed at the end): keep what shows.
    case none
    /// The field became blank: drop the results and show the normal list.
    case clear
    /// Search for this trimmed query after the debounce.
    case search(String)
}

/// Pure logic for searching completed tasks (GET /api/tasks?status=done&q=...).
public enum CompletedSearch {
    /// Typing waits this long before a request goes out; a new keystroke restarts it.
    public static let debounce: Duration = .milliseconds(300)

    /// The query to send: the text trimmed, nil when blank (the normal list shows).
    public static func normalizedQuery(_ text: String) -> String? {
        let q = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return q.isEmpty ? nil : q
    }

    /// What the field's new text means, given the query the results are for ("" when none).
    public static func action(forText text: String, activeQuery: String) -> CompletedSearchAction {
        guard let q = normalizedQuery(text) else {
            return activeQuery.isEmpty ? .none : .clear
        }
        return q == activeQuery ? .none : .search(q)
    }

    /// A search cursor ("s<score>:<ms>:<id>"); a server without q sends a done-list one.
    public static func isSearchCursor(_ cursor: String) -> Bool {
        cursor.hasPrefix("s")
    }

    /// Whether a response came from a server that ignored q: a plain list, or a page whose
    /// cursor is a done-list one. A last page with no cursor cannot tell; it counts as results.
    public static func ignoredQuery(_ response: TaskPageResponse) -> Bool {
        switch response {
        case .legacy:
            return true
        case .page(let page):
            if let c = page.nextCursor { return !isSearchCursor(c) }
            return false
        }
    }

    /// Adds a page of ranked hits after the list, keeping the server's order (no re-sorting by
    /// date) and skipping ids already listed.
    public static func merge(_ list: [ClaudioTask], with page: [ClaudioTask]) -> [ClaudioTask] {
        var seen = Set(list.map(\.id))
        var out = list
        for t in page where t.status == "done" && seen.insert(t.id).inserted {
            out.append(t)
        }
        return out
    }

    /// Applies a first page (`replacing`) or a later page of results for `query`. A server
    /// that ignored q falls back to `localMatches` over `loaded` (the normal feed's rows) plus
    /// whatever it answered, with no further pages.
    public static func apply(
        _ response: TaskPageResponse,
        query: String,
        to state: CompletedSearchState,
        replacing: Bool,
        loaded: [ClaudioTask],
        projectTitle: (ClaudioTask) -> String? = { _ in nil }
    ) -> CompletedSearchState {
        var s = state
        s.query = query
        var f = s.results
        f.isLoading = false
        f.error = nil
        f.loaded = true
        if ignoredQuery(response) {
            let answered: [ClaudioTask]
            switch response {
            case .legacy(let all): answered = all
            case .page(let page): answered = page.tasks
            }
            let pool = CompletedPaging.merge(loaded, with: answered)
            f.legacy = true
            f.hasMore = false
            f.cursor = nil
            f.tasks = localMatches(pool, query: query, projectTitle: projectTitle)
        } else if case .page(let page) = response {
            f.legacy = false
            f.tasks = merge(replacing ? [] : f.tasks, with: page.tasks)
            f.cursor = page.hasMore ? page.nextCursor : nil
            f.hasMore = f.cursor != nil
        }
        s.results = f
        return s
    }

    /// A task event: a listed result takes the new copy, or leaves when it is no longer done
    /// or was deleted. New tasks do not join (they were not ranked by the server).
    public static func apply(event task: ClaudioTask, deleted: Bool, to state: CompletedSearchState) -> CompletedSearchState {
        guard state.results.loaded, let i = state.results.tasks.firstIndex(where: { $0.id == task.id }) else { return state }
        var s = state
        if deleted || task.status != "done" {
            s.results.tasks.remove(at: i)
        } else {
            s.results.tasks[i] = task
        }
        return s
    }

    /// The local fallback: tasks where every word of the query appears, ignoring case and
    /// accents, in the title, project title, tmux session, app, branch, summary or prompt, or
    /// is the task id ("203" or "#203"). Keeps the input order.
    public static func localMatches(
        _ tasks: [ClaudioTask],
        query: String,
        projectTitle: (ClaudioTask) -> String? = { _ in nil }
    ) -> [ClaudioTask] {
        let tokens = query.split(whereSeparator: \.isWhitespace).map { fold(String($0)) }
        guard !tokens.isEmpty else { return tasks }
        return tasks.filter { matches($0, tokens: tokens, projectTitle: projectTitle($0)) }
    }

    /// Whether one task matches the query (see localMatches).
    public static func matches(_ task: ClaudioTask, query: String, projectTitle: String? = nil) -> Bool {
        let tokens = query.split(whereSeparator: \.isWhitespace).map { fold(String($0)) }
        return !tokens.isEmpty && matches(task, tokens: tokens, projectTitle: projectTitle)
    }

    /// The first row of `list` among the visible ids: where to scroll back when the search is cleared.
    public static func topVisible(in list: [ClaudioTask], visible: Set<Int64>) -> Int64? {
        list.first { visible.contains($0.id) }?.id
    }

    private static func matches(_ task: ClaudioTask, tokens: [String], projectTitle: String?) -> Bool {
        let fields = [
            task.title, TaskDisplay.title(for: task, projectTitle: projectTitle), projectTitle,
            task.tmuxSession, task.app, task.branch, task.summary, task.prompt,
        ].compactMap { $0.map(fold) }
        return tokens.allSatisfy { token in
            let bare = token.hasPrefix("#") ? String(token.dropFirst()) : token
            if !bare.isEmpty, bare == String(task.id) { return true }
            return fields.contains { $0.contains(token) }
        }
    }

    private static func fold(_ s: String) -> String {
        s.folding(options: [.caseInsensitive, .diacriticInsensitive], locale: nil)
    }
}
