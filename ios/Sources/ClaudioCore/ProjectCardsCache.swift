import Foundation

/// Keeps the last built and the last filtered cards, so evaluating the Cards screen again (a page
/// swipe, a busy button, another batch) does not redo work on unchanged data.
///
/// Comparing inputs is O(1) while they are the same arrays, because Swift compares their storage
/// first. An equal list refetched from the server is compared by value and keeps the built cards.
public struct ProjectCardsCache {
    private struct Input: Equatable {
        var projects: [Project]
        var tasks: [ClaudioTask]
        var openQuestions: [Question]
        var reviews: [Review]
        var projectTitles: [Int64: String]
    }

    private var input: Input?
    private var cards: [ProjectCard] = []
    private var filterInput: (cards: [ProjectCard], query: String, app: String?)?
    private var filtered: [ProjectCard] = []
    /// Times the cards were really built and filtered, for tests.
    private(set) var builds = 0
    private(set) var filters = 0

    public init() {}

    /// `ProjectCardBuilder.build`, or its last result if nothing changed.
    public mutating func build(
        projects: [Project],
        tasks: [ClaudioTask],
        openQuestions: [Question],
        reviews: [Review],
        projectTitles: [Int64: String]
    ) -> [ProjectCard] {
        let new = Input(
            projects: projects, tasks: tasks, openQuestions: openQuestions,
            reviews: reviews, projectTitles: projectTitles
        )
        if input == new {
            // Keep the newest arrays, so the next comparison is O(1) again.
            input = new
            return cards
        }
        input = new
        builds += 1
        cards = ProjectCardBuilder.build(
            projects: projects, tasks: tasks, openQuestions: openQuestions,
            reviews: reviews, projectTitles: projectTitles
        )
        return cards
    }

    /// `ProjectCard.filter`, or its last result for the same cards, query and app.
    public mutating func filter(_ cards: [ProjectCard], query: String, app: String?) -> [ProjectCard] {
        if let last = filterInput, last.query == query, last.app == app, last.cards == cards {
            return filtered
        }
        filters += 1
        filterInput = (cards, query, app)
        filtered = ProjectCard.filter(cards, query: query, app: app)
        return filtered
    }
}
