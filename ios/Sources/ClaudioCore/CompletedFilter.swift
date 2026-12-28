import Foundation

/// The Completed list's filter, picked from the menu beside the search field and remembered
/// under `storageKey`: everything in one list, or only one kind of finished item.
public enum CompletedFilter: String, CaseIterable, Hashable, Sendable {
    case all, tasks, questions, documents

    /// The UserDefaults key the choice is stored under (its raw value).
    public static let storageKey = "completedFilter"

    /// The stored choice; a missing or unknown value is All.
    public init(stored: String?) {
        self = stored.flatMap(CompletedFilter.init(rawValue:)) ?? .all
    }

    public var title: String {
        switch self {
        case .all: "All"
        case .tasks: "Tasks"
        case .questions: "Questions"
        case .documents: "Documents"
        }
    }

    public var systemImage: String {
        switch self {
        case .all: "tray.full"
        case .tasks: "checkmark.circle"
        case .questions: "questionmark.bubble"
        case .documents: "doc.text"
        }
    }

    /// Whether this filter lists done tasks (and so depends on the paged feed).
    public var showsTasks: Bool { self == .all || self == .tasks }
    public var showsQuestions: Bool { self == .all || self == .questions }
    public var showsDocuments: Bool { self == .all || self == .documents }

    /// The list's empty state title: when searching, that nothing matched.
    public func emptyTitle(searching: Bool) -> String {
        if searching { return "No matches" }
        switch self {
        case .all: return "Nothing completed yet"
        case .tasks: return "No completed tasks"
        case .questions: return "No answered questions"
        case .documents: return "No reviewed documents"
        }
    }

    /// The search field's prompt.
    public var searchPrompt: String {
        switch self {
        case .all: "Search completed"
        case .tasks: "Search completed tasks"
        case .questions: "Search answered questions"
        case .documents: "Search reviewed documents"
        }
    }
}

/// One row of the Completed list: a done task, an answered question or a decided (or
/// superseded) review.
public enum CompletedItem: Identifiable, Hashable, Sendable {
    case task(ClaudioTask)
    case question(Question)
    case review(Review)

    /// Unique across kinds: "task-12", "question-12", "review-12".
    public var id: String {
        switch self {
        case .task(let t): "task-\(t.id)"
        case .question(let q): "question-\(q.id)"
        case .review(let r): "review-\(r.id)"
        }
    }

    /// When the item finished: completed_at, answered_at or decided_at, falling back to
    /// created_at when that is missing (a task with neither counts as the distant past).
    public var date: Date {
        switch self {
        case .task(let t): t.completedAt ?? .distantPast
        case .question(let q): q.answeredAt ?? q.createdAt
        case .review(let r): r.decidedAt ?? r.createdAt
        }
    }

    /// Ties on the date: tasks, then questions, then reviews, each by higher id first.
    fileprivate var tieRank: (Int, Int64) {
        switch self {
        case .task(let t): (0, t.id)
        case .question(let q): (1, q.id)
        case .review(let r): (2, r.id)
        }
    }

    public static func isBefore(_ lhs: CompletedItem, _ rhs: CompletedItem) -> Bool {
        if lhs.date != rhs.date { return lhs.date > rhs.date }
        let l = lhs.tieRank, r = rhs.tieRank
        if l.0 != r.0 { return l.0 < r.0 }
        return l.1 > r.1
    }
}

/// Builds the Completed list for a filter. Pure, so the Linux test run checks it.
public enum CompletedList {
    /// The rows to show.
    ///
    /// - `tasks` is the paged feed's (or the search results') rows, in its own order.
    /// - `questions` and `reviews` are every answered question and decided review the store has;
    ///   they are filtered by kind here (open ones never show).
    /// - Without a search, All mixes the three kinds newest first. While older tasks are still
    ///   to load (`tasksHaveMore`), questions and reviews older than the oldest loaded task wait,
    ///   so the list stays in date order and its last row is a task (which loads the next page).
    /// - With a search (`query` non-blank), tasks keep the server's ranked order; questions and
    ///   reviews are matched locally (`matches`) and, in All, listed first, newest first.
    public static func items(
        filter: CompletedFilter,
        tasks: [ClaudioTask],
        tasksHaveMore: Bool,
        questions: [Question],
        reviews: [Review],
        query: String = ""
    ) -> [CompletedItem] {
        let tokens = tokens(query)
        let searching = !tokens.isEmpty
        let taskItems = filter.showsTasks ? tasks.map(CompletedItem.task) : []
        var others: [CompletedItem] = []
        if filter.showsQuestions {
            others += questions
                .filter { !$0.isOpen && (!searching || matches($0, tokens: tokens)) }
                .map(CompletedItem.question)
        }
        if filter.showsDocuments {
            others += reviews
                .filter { ($0.status == .decided || $0.status == .superseded) && (!searching || matches($0, tokens: tokens)) }
                .map(CompletedItem.review)
        }
        others.sort(by: CompletedItem.isBefore)

        if searching {
            return others + taskItems
        }
        guard filter.showsTasks else { return others }
        if filter == .tasks { return taskItems }
        if tasksHaveMore, let oldest = taskItems.last {
            others = others.filter { $0.date >= oldest.date }
        }
        return (taskItems + others).sorted(by: CompletedItem.isBefore)
    }

    /// Whether an answered question matches every word of the query, ignoring case and
    /// accents, in its question, header, app, machine or answer.
    public static func matches(_ question: Question, query: String) -> Bool {
        let t = tokens(query)
        return !t.isEmpty && matches(question, tokens: t)
    }

    /// Whether a review matches every word of the query, ignoring case and accents, in its
    /// title, summary, app, machine or path.
    public static func matches(_ review: Review, query: String) -> Bool {
        let t = tokens(query)
        return !t.isEmpty && matches(review, tokens: t)
    }

    private static func matches(_ q: Question, tokens: [String]) -> Bool {
        let fields = [q.question, q.header, q.app, q.machine, q.answer.map(AnswerSummary.text)]
        return all(tokens, in: fields, id: q.id)
    }

    private static func matches(_ r: Review, tokens: [String]) -> Bool {
        all(tokens, in: [r.title, r.summary, r.app, r.machine, r.path], id: r.id)
    }

    private static func all(_ tokens: [String], in fields: [String?], id: Int64) -> Bool {
        let folded = fields.compactMap { $0.map(fold) }
        return tokens.allSatisfy { token in
            let bare = token.hasPrefix("#") ? String(token.dropFirst()) : token
            if !bare.isEmpty, bare == String(id) { return true }
            return folded.contains { $0.contains(token) }
        }
    }

    private static func tokens(_ query: String) -> [String] {
        query.split(whereSeparator: \.isWhitespace).map { fold(String($0)) }
    }

    private static func fold(_ s: String) -> String {
        s.folding(options: [.caseInsensitive, .diacriticInsensitive], locale: nil)
    }
}
