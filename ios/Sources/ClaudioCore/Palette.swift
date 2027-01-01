import Foundation

/// The palette's commands, in the order an empty query lists them.
public enum PaletteCommand: String, CaseIterable, Hashable, Sendable {
    case newTask, inbox, queued, completed, cards, queue, loops, settings, refresh

    public var title: String {
        switch self {
        case .newTask: "New Task…"
        case .inbox: "Open Inbox"
        case .queued: "Open Queued"
        case .completed: "Open Completed"
        case .cards: "Open Cards"
        case .queue: "Open Orchestrator Queue"
        case .loops: "Open Loops"
        case .settings: "Settings…"
        case .refresh: "Refresh"
        }
    }

    /// Extra words the command also answers to.
    public var keywords: String {
        switch self {
        case .newTask: "create add prompt dictate"
        case .settings: "preferences prefs options"
        case .inbox, .completed: "tasks"
        case .queued: "tasks waiting"
        case .cards: "projects grid carousel"
        case .queue: "orchestrator jobs"
        case .loops: "recurring schedule event"
        case .refresh: "reload"
        }
    }

    public var shortcut: String? {
        switch self {
        case .newTask: "⌘N"
        case .inbox: "⌘1"
        case .queued: "⌘2"
        case .completed: "⌘3"
        case .cards: "⌘4"
        case .queue: "⌘5"
        case .loops: "⌘6"
        case .settings: "⌘,"
        case .refresh: "⌘R"
        }
    }
}

public enum PaletteTarget: Hashable, Sendable {
    case command(PaletteCommand)
    case app(String)
    case task(Int64)
    case question(Int64)
    case review(Int64)
}

public struct PaletteItem: Hashable, Sendable, Identifiable {
    public var target: PaletteTarget
    public var title: String
    public var subtitle: String?
    /// Matched character offsets in `title` (FuzzyMatch), to highlight; empty when the match
    /// was in the subtitle or keywords.
    public var ranges: [Range<Int>]
    public var id: PaletteTarget { target }

    public init(target: PaletteTarget, title: String, subtitle: String? = nil, ranges: [Range<Int>] = []) {
        self.target = target
        self.title = title
        self.subtitle = subtitle
        self.ranges = ranges
    }
}

public struct PaletteGroup: Hashable, Sendable, Identifiable {
    public enum Kind: String, Hashable, Sendable { case commands, apps, questions, tasks, done, answered, reviews }
    public var kind: Kind
    public var items: [PaletteItem]
    public var id: Kind { kind }

    public var title: String {
        switch kind {
        case .commands: "Commands"
        case .apps: "Apps"
        case .questions: "Open questions"
        case .tasks: "Tasks"
        case .done: "Done tasks"
        case .answered: "Answered questions"
        case .reviews: "Reviewed documents"
        }
    }
}

/// What the palette searches, gathered by the view from InboxStore.
public struct PaletteInput: Sendable {
    public var apps: [String] = []
    public var openQuestions: [Question] = []
    public var openTasks: [ClaudioTask] = []
    /// The server's fuzzy search results for the query (InboxStore.completedSearch), best first.
    public var doneTasks: [ClaudioTask] = []
    public var answered: [Question] = []
    public var reviews: [Review] = []
    public init() {}
}

/// The ⌘K palette's result groups for a query, in display order.
public enum Palette {
    /// Rows per locally ranked group. Done tasks are not capped: the server pages them and the
    /// palette's last row loads the next page, as in the Completed list.
    public static let perGroupLimit = 8

    public static func groups(query: String, input: PaletteInput) -> [PaletteGroup] {
        let trimmed = query.trimmingCharacters(in: .whitespaces)
        if trimmed.isEmpty {
            return [PaletteGroup(kind: .commands, items: PaletteCommand.allCases.map {
                PaletteItem(target: .command($0), title: $0.title, subtitle: $0.shortcut, ranges: [])
            })]
        }
        var out: [PaletteGroup] = []
        func add(_ kind: PaletteGroup.Kind, _ items: [PaletteItem], limit: Int = perGroupLimit) {
            if !items.isEmpty { out.append(PaletteGroup(kind: kind, items: Array(items.prefix(limit)))) }
        }
        add(.commands, ranked(PaletteCommand.allCases, trimmed, title: \.title, extra: \.keywords) {
            PaletteItem(target: .command($0), title: $0.title, subtitle: $0.shortcut, ranges: $1)
        })
        add(.apps, ranked(input.apps, trimmed, title: { $0 }) {
            PaletteItem(target: .app($0), title: $0, subtitle: nil, ranges: $1)
        })
        add(.questions, ranked(input.openQuestions, trimmed, title: \.question, extra: \.app) {
            PaletteItem(target: .question($0.id), title: $0.question, subtitle: $0.app, ranges: $1)
        })
        add(.tasks, ranked(input.openTasks, trimmed, title: \.title, extra: \.app) {
            PaletteItem(target: .task($0.id), title: $0.title, subtitle: "#\($0.id) · \($0.app)", ranges: $1)
        })
        // The server already matched and ranked these (title, project, session, app, branch).
        add(.done, input.doneTasks.map {
            PaletteItem(target: .task($0.id), title: $0.title, subtitle: "#\($0.id) · \($0.app)",
                        ranges: FuzzyMatch.match(trimmed, in: $0.title)?.ranges ?? [])
        }, limit: .max)
        add(.answered, input.answered.filter { CompletedList.matches($0, query: trimmed) }.map {
            PaletteItem(target: .question($0.id), title: $0.question, subtitle: $0.app,
                        ranges: FuzzyMatch.match(trimmed, in: $0.question)?.ranges ?? [])
        })
        add(.reviews, input.reviews.filter { CompletedList.matches($0, query: trimmed) }.map {
            PaletteItem(target: .review($0.id), title: $0.title, subtitle: nil,
                        ranges: FuzzyMatch.match(trimmed, in: $0.title)?.ranges ?? [])
        })
        return out
    }

    private static func ranked<T>(
        _ items: [T], _ query: String, title: (T) -> String, extra: (T) -> String = { _ in "" },
        make: (T, [Range<Int>]) -> PaletteItem
    ) -> [PaletteItem] {
        items.enumerated().compactMap { i, item -> (Int, Int, PaletteItem)? in
            let t = title(item)
            if let m = FuzzyMatch.match(query, in: t) { return (m.score + 1, i, make(item, m.ranges)) }
            if let m = FuzzyMatch.match(query, in: t + " " + extra(item)) { return (m.score, i, make(item, [])) }
            return nil
        }
        .sorted { $0.0 != $1.0 ? $0.0 > $1.0 : $0.1 < $1.1 }
        .map(\.2)
    }
}
