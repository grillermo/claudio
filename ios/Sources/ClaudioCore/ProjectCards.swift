import Foundation

/// Semantic color token for Project Cards stages, track segments, and prominent CTA buttons.
/// SwiftUI views in the app target map each case to the matching Inbox / Graph color.
public enum ProjectCardColor: String, CaseIterable, Hashable, Sendable {
    case red
    case orange
    case purple
    case gray
    case blue
    case indigo
    case teal
    case green
}

/// The five milestones of Proposal C's horizontal lifecycle track, left to right.
public enum ProjectTrackStep: Int, CaseIterable, Hashable, Sendable, Comparable {
    case draft = 0
    case plan = 1
    case run = 2
    case deploy = 3
    case done = 4

    public var title: String {
        switch self {
        case .draft: "Draft"
        case .plan: "Plan"
        case .run: "Run"
        case .deploy: "Deploy"
        case .done: "Done"
        }
    }

    public static func < (lhs: Self, rhs: Self) -> Bool {
        lhs.rawValue < rhs.rawValue
    }
}

/// One segment of Proposal C's 5-segment lifecycle track.
public struct ProjectTrackSegment: Identifiable, Hashable, Sendable {
    public enum State: Hashable, Sendable {
        /// Milestone already passed — rendered filled green.
        case completed
        /// Current milestone — rendered in the active page's stage color.
        case active(ProjectCardColor)
        /// Upcoming milestone — rendered in muted track gray.
        case pending
    }

    public var step: ProjectTrackStep
    public var state: State

    public var id: ProjectTrackStep { step }

    public init(step: ProjectTrackStep, state: State) {
        self.step = step
        self.state = state
    }
}

/// Visual lifecycle stage of one carousel page, derived strictly from Claudio's existing task,
/// question, review, and project fields (no new server statuses).
public enum ProjectCardStage: String, CaseIterable, Hashable, Sendable {
    case needsReview
    case question
    case review
    case draft
    case placing
    case deploying
    case planning
    case running
    case merging
    case queued
    case done

    /// Default label for the stage cue (for `.placing`, check `ProjectCardPage.stageLabel`
    /// which swaps to `"Being placed"` while `isBeingPlaced` is true).
    public var label: String {
        switch self {
        case .needsReview: "Needs review"
        case .question: "Question"
        case .review: "Review"
        case .draft: "Draft"
        case .placing: "Placing…"
        case .deploying: "Deploying"
        case .planning: "Planning"
        case .running: "Running"
        case .merging: "Merging…"
        case .queued: "Queued"
        case .done: "Done"
        }
    }

    /// Stage color token matching existing Inbox and Graph colors.
    public var color: ProjectCardColor {
        switch self {
        case .needsReview: .red
        case .question: .orange
        case .review: .purple
        case .draft, .placing: .gray
        case .queued: .blue
        case .planning, .running: .indigo
        case .merging, .deploying: .teal
        case .done: .green
        }
    }

    /// SF Symbol name for the stage cue.
    public var symbol: String {
        switch self {
        case .needsReview: "exclamationmark.triangle.fill"
        case .question: "questionmark.circle.fill"
        case .review: "doc.text.fill"
        case .draft: "pencil"
        case .placing: "sparkles"
        case .deploying: "shippingbox.fill"
        case .planning: "doc.text"
        case .running, .merging: "play.circle.fill"
        case .queued: "clock.fill"
        case .done: "checkmark.circle.fill"
        }
    }

    /// Deterministic carousel urgency tier (lower appears first; Planning and Running share tier 7).
    public var priority: Int {
        switch self {
        case .needsReview: 1
        case .question: 2
        case .review: 3
        case .draft: 4
        case .placing: 5
        case .deploying: 6
        case .planning, .running: 7
        case .merging: 8
        case .queued: 9
        case .done: 10
        }
    }

    /// Whether a page in this stage makes its card active (see `ProjectCard.isActive`).
    public var isActive: Bool {
        switch self {
        case .placing, .queued, .planning, .running, .merging, .deploying: true
        case .needsReview, .question, .review, .draft, .done: false
        }
    }

    /// Opacity applied to a card displaying a page in this stage.
    /// Done cards are slightly translucent so the green recedes and feels archived.
    public var cardOpacity: Double {
        switch self {
        case .done: 0.65
        case .needsReview, .question, .review, .draft, .placing,
             .deploying, .planning, .running, .merging, .queued:
            1.0
        }
    }

    /// Which of the 5 Proposal C lifecycle track segments (`Draft`, `Plan`, `Run`, `Deploy`, `Done`)
    /// this stage highlights. Every earlier segment fills green; every later segment stays pending.
    public var trackStep: ProjectTrackStep {
        switch self {
        case .draft, .placing: .draft
        case .review, .queued, .planning: .plan
        case .running, .merging, .question, .needsReview: .run
        case .deploying: .deploy
        case .done: .done
        }
    }

    /// The five Proposal C track segments from Draft through Done for this stage.
    public var trackSegments: [ProjectTrackSegment] {
        let active = trackStep
        return ProjectTrackStep.allCases.map { step in
            let state: ProjectTrackSegment.State
            if step < active {
                state = .completed
            } else if step == active {
                state = .active(color)
            } else {
                state = .pending
            }
            return ProjectTrackSegment(step: step, state: state)
        }
    }
}

/// Primary button pinned to the bottom of a Proposal C card's inner slide.
/// Transition CTAs are only constructed when the server lists the trigger in `task.actions`.
public enum ProjectCardCTA: Hashable, Sendable {
    public enum Emphasis: Hashable, Sendable {
        /// Solid stage/action-colored button (Needs review, Question, Review, Approve, Force run).
        case prominent(ProjectCardColor)
        /// Neutral bordered button (Open task, Open in VVTerm/Herdr, Follow up).
        case secondary
    }

    /// Fires `POST /api/tasks/{taskID}/transitions/{trigger}` with `expected_revision`.
    case transition(taskID: Int64, trigger: String, title: String, emphasis: Emphasis)
    /// Fires `POST /api/projects/{projectID}/approve` with the visible approvable draft `taskIDs`.
    case approveProject(projectID: Int64, app: String, taskIDs: [Int64])
    /// Opens the question flow for a task with one or more open questions.
    case answerTask(taskID: Int64, questionIDs: [Int64])
    /// Opens `QuestionDetailView` for a taskless open question.
    case answerQuestion(Question)
    /// Opens `QuestionGroupView` for a group of open questions (project-level or same session).
    case answerQuestionGroup(QuestionGroupRoute)
    /// Opens `ReviewScreen` for an open document review.
    case openReview(reviewID: Int64)
    /// Opens `TaskDetailsView` for the task.
    case openTask(taskID: Int64)
    /// Opens the running task's tmux session in VVTerm (iOS) or Herdr (macOS).
    case openInTerminal(taskID: Int64)
    /// Opens the existing Follow-up sheet for a completed project's deploy/latest task or standalone task.
    case followUp(taskID: Int64)

    public var title: String {
        switch self {
        case .transition(_, _, let title, _): title
        case .approveProject: "Approve project"
        case .answerTask, .answerQuestion, .answerQuestionGroup: "Answer"
        case .openReview: "Open review"
        case .openTask: "Open task"
        case .openInTerminal:
            #if os(macOS)
            "Open in Herdr"
            #else
            "Open in VVTerm"
            #endif
        case .followUp: "Follow up"
        }
    }

    public var emphasis: Emphasis {
        switch self {
        case .transition(_, _, _, let emphasis): emphasis
        case .approveProject: .prominent(.blue)
        case .answerTask, .answerQuestion, .answerQuestionGroup: .prominent(.orange)
        case .openReview: .prominent(.purple)
        case .openTask, .openInTerminal, .followUp: .secondary
        }
    }

    /// True when tapping this CTA approves a project or standalone draft task.
    public var isApprove: Bool {
        switch self {
        case .approveProject: true
        case .transition(_, let trigger, _, _): trigger == TaskDisplay.approveTrigger
        default: false
        }
    }

    /// The server transition trigger fired by this CTA, if it is a single-task transition.
    public var transitionTrigger: String? {
        if case .transition(_, let trigger, _, _) = self { return trigger }
        return nil
    }
}

/// One swipeable inner slide inside a Proposal C project card carousel.
public struct ProjectCardPage: Identifiable, Hashable, Sendable {
    /// Stable ID preserved across live WebSocket refreshes:
    /// `"task:\(id)"`, `"question-task:\(taskID)"`, `"question:\(id)"`,
    /// `"review:\(id)"`, or `"project-drafts:\(projectID)"`.
    public var id: String
    public var stage: ProjectCardStage
    /// Stage label shown beside the app name (`"Being placed"` when `.placing` and `isBeingPlaced`).
    public var stageLabel: String
    /// Task title (via `TaskDisplay.title`), open review title, or open question text.
    public var title: String
    public var cta: ProjectCardCTA
    /// Navigation destination pushed when tapping the card body outside the CTA button.
    public var route: InboxRoute
    public var task: ClaudioTask?
    public var review: Review?
    public var questions: [Question]
    /// Number of approvable drafts collapsed into this page (for `.draft` pages).
    public var draftCount: Int
    public var isBeingPlaced: Bool
    public var orchestratorError: String?
    public var isForced: Bool
    /// Server-permitted context-menu actions (`complete`, `resolve`, `move_to_draft`, `cancel`),
    /// preserving server order and confirmation prompts.
    public var secondaryActions: [TaskAction]
    /// Non-empty tmux session name for "Copy session" in the context menu when running/needs review.
    public var tmuxSession: String?

    public init(
        id: String,
        stage: ProjectCardStage,
        stageLabel: String? = nil,
        title: String,
        cta: ProjectCardCTA,
        route: InboxRoute,
        task: ClaudioTask? = nil,
        review: Review? = nil,
        questions: [Question] = [],
        draftCount: Int = 0,
        isBeingPlaced: Bool = false,
        orchestratorError: String? = nil,
        isForced: Bool = false,
        secondaryActions: [TaskAction] = [],
        tmuxSession: String? = nil
    ) {
        self.id = id
        self.stage = stage
        self.stageLabel = stageLabel ?? (stage == .placing && isBeingPlaced ? TaskDisplay.beingPlacedText : stage.label)
        self.title = title
        self.cta = cta
        self.route = route
        self.task = task
        self.review = review
        self.questions = questions
        self.draftCount = draftCount
        self.isBeingPlaced = isBeingPlaced
        self.orchestratorError = orchestratorError
        self.isForced = isForced
        self.secondaryActions = secondaryActions
        self.tmuxSession = tmuxSession
    }

    /// True when the card outer border should be dashed (`.placing`).
    public var isDashedBorder: Bool { stage == .placing }

    /// True when the stage indicator should render a `ProgressView` instead of `stage.symbol`.
    public var usesProgressSpinner: Bool { stage == .placing && isBeingPlaced }

    /// The five Proposal C track segments for this page's stage.
    public var trackSegments: [ProjectTrackSegment] { stage.trackSegments }

    /// Opacity applied to the card when this page is displayed.
    public var cardOpacity: Double { stage.cardOpacity }

    /// True when this page, as page 1 of a card, makes the card need the user (see `ProjectCard.needsMe`).
    public var needsUserAttention: Bool {
        switch stage {
        case .needsReview, .question, .review: true
        case .draft: cta.isApprove
        default: false
        }
    }
}

/// One card in the Cards grid: a project cluster, standalone task, taskless question, or taskless review.
public struct ProjectCard: Identifiable, Hashable, Sendable {
    /// Muted label shown under the app name when `projectTitle` is nil.
    public static let standaloneLabel = "Standalone task"

    /// Stable card identifier: `"project:\(id)"`, `"task:\(id)"`, `"question:\(id)"`,
    /// `"question-task:\(taskID)"`, or `"review:\(id)"`.
    public var id: String
    /// Normalized display app name (`InboxOutline.noAppName` when empty).
    public var appName: String
    /// Raw app identifier used for API calls and "Show in app graph".
    public var app: String
    /// Project ID for a project cluster; nil for standalone cards.
    public var projectId: Int64?
    /// Anchored project title; nil for standalone cards (show muted `ProjectCard.standaloneLabel`).
    public var projectTitle: String?
    /// Carousel pages ordered deterministically from highest user urgency (index 0) to lowest.
    public var pages: [ProjectCardPage]
    /// Latest timestamp among project, tasks, open questions, and open reviews. Sorts the unpinned
    /// cards newest-first; pinned cards never use it, so new activity does not move them.
    public var lastActivityAt: Date
    /// Numeric tie-breaker ID when dates match: lower first among pinned cards, higher first among the rest.
    public var sortID: Int64
    /// Since when the card waits on the user: the timestamp of its oldest waiting item. Orders the
    /// needs-me group oldest-first. Nil when nothing waits.
    public var waitingSince: Date?
    /// When the card's current stretch of work began. Orders the active group oldest-first.
    /// Nil for cards without tasks.
    public var activeSince: Date?

    public init(
        id: String,
        appName: String,
        app: String,
        projectId: Int64?,
        projectTitle: String?,
        pages: [ProjectCardPage],
        lastActivityAt: Date,
        sortID: Int64,
        waitingSince: Date? = nil,
        activeSince: Date? = nil
    ) {
        self.id = id
        self.appName = appName
        self.app = app
        self.projectId = projectId
        self.projectTitle = projectTitle
        self.pages = pages
        self.lastActivityAt = lastActivityAt
        self.sortID = sortID
        self.waitingSince = waitingSince
        self.activeSince = activeSince
    }

    public var isStandalone: Bool { projectId == nil }
    public var isMultiPage: Bool { pages.count > 1 }
    public var primaryPage: ProjectCardPage? { pages.first }

    /// The card's most urgent page waits on the user. These cards are pinned first in the grid.
    public var needsMe: Bool { pages.first?.needsUserAttention ?? false }

    /// Any page is being placed, queued, worked on, merged or deployed. These cards are pinned
    /// right after the ones that need the user.
    public var isActive: Bool { pages.contains { $0.stage.isActive } }

    /// Display order: the cards that need the user (oldest `waitingSince` first), then the other
    /// active cards (oldest `activeSince` first), then the rest (newest `lastActivityAt` first).
    /// Pinned cards therefore keep their place when something newer happens: new entries go after them.
    public static func pinned(_ cards: [ProjectCard]) -> [ProjectCard] {
        var needsMe: [ProjectCard] = []
        var active: [ProjectCard] = []
        var others: [ProjectCard] = []
        for card in cards {
            if card.needsMe {
                needsMe.append(card)
            } else if card.isActive {
                active.append(card)
            } else {
                others.append(card)
            }
        }
        return oldestFirst(needsMe, by: \.waitingSince)
            + oldestFirst(active, by: \.activeSince)
            + others.sorted { lhs, rhs in
                if lhs.lastActivityAt != rhs.lastActivityAt { return lhs.lastActivityAt > rhs.lastActivityAt }
                if lhs.sortID != rhs.sortID { return lhs.sortID > rhs.sortID }
                return lhs.id < rhs.id
            }
    }

    /// Sorts by `date` ascending (a missing date goes last), then by ID ascending.
    private static func oldestFirst(_ cards: [ProjectCard], by date: (ProjectCard) -> Date?) -> [ProjectCard] {
        cards.sorted { lhs, rhs in
            let lDate = date(lhs) ?? .distantFuture
            let rDate = date(rhs) ?? .distantFuture
            if lDate != rDate { return lDate < rDate }
            if lhs.sortID != rhs.sortID { return lhs.sortID < rhs.sortID }
            return lhs.id < rhs.id
        }
    }

    /// Keeps `selectedPageID` if that page still exists on this card after a live update;
    /// otherwise falls back to the first page (highest urgency).
    public func resolvedPageID(selected selectedPageID: String?) -> String? {
        if let selectedPageID, pages.contains(where: { $0.id == selectedPageID }) {
            return selectedPageID
        }
        return pages.first?.id
    }

    /// Resolves the page for `selectedPageID`, falling back to `pages.first`.
    public func resolvedPage(selected selectedPageID: String?) -> ProjectCardPage? {
        guard let targetID = resolvedPageID(selected: selectedPageID) else { return nil }
        return pages.first { $0.id == targetID }
    }

    /// Resolves the 0-based index for `selectedPageID`, falling back to `0` when non-empty.
    public func resolvedPageIndex(selected selectedPageID: String?) -> Int? {
        guard !pages.isEmpty else { return nil }
        if let selectedPageID, let idx = pages.firstIndex(where: { $0.id == selectedPageID }) {
            return idx
        }
        return 0
    }

    /// The page that must take the card over after a live update: the first page of a stuck task
    /// (`.needsReview`) that was not stuck on `previous`, the same card before the update.
    /// Nil when no task newly became stuck, so a page the user swiped to stays put.
    public func takeoverPageID(since previous: ProjectCard?) -> String? {
        let alreadyStuck = Set((previous?.pages ?? []).filter { $0.stage == .needsReview }.map(\.id))
        return pages.first { $0.stage == .needsReview && !alreadyStuck.contains($0.id) }?.id
    }

    /// Updates a view's `[cardID: selectedPageID]` dictionary after the cards refresh from
    /// `oldCards` to `newCards`: a task that newly became stuck takes its card over, gone cards
    /// are removed, and disappeared page IDs fall back to each card's new first page.
    public static func reconcileSelections(
        _ selections: [String: String],
        from oldCards: [ProjectCard],
        to newCards: [ProjectCard]
    ) -> [String: String] {
        let oldByID = Dictionary(oldCards.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
        var next: [String: String] = [:]
        for card in newCards {
            if let takeover = card.takeoverPageID(since: oldByID[card.id]) {
                next[card.id] = takeover
            } else if let previous = selections[card.id],
                      let resolved = card.resolvedPageID(selected: previous) {
                next[card.id] = resolved
            }
        }
        return next
    }

    /// Distinct display app names present in `cards`, sorted alphabetically (case-insensitive).
    public static func availableApps(in cards: [ProjectCard]) -> [String] {
        var seen: Set<String> = []
        var apps: [String] = []
        for card in cards where seen.insert(card.appName).inserted {
            apps.append(card.appName)
        }
        return apps.sorted { lhs, rhs in
            let cmp = lhs.localizedStandardCompare(rhs)
            if cmp != .orderedSame { return cmp == .orderedAscending }
            return lhs < rhs
        }
    }

    /// Returns `selectedApp` when at least one card still has that `appName`; otherwise `nil`
    /// ("All apps").
    public static func resolvedAppFilter(_ selectedApp: String?, in cards: [ProjectCard]) -> String? {
        guard let selectedApp, cards.contains(where: { $0.appName == selectedApp }) else {
            return nil
        }
        return selectedApp
    }

    /// Filters `cards` by an optional `app` (`appName`) and free-text `query`, keeping the input
    /// order (see `pinned`). If `app` no longer matches any card in `cards`, it
    /// falls back to "All apps".
    public static func filter(
        _ cards: [ProjectCard],
        query: String = "",
        app: String? = nil
    ) -> [ProjectCard] {
        let effectiveApp = resolvedAppFilter(app, in: cards)
        let tokens = searchTokens(query)

        guard effectiveApp != nil || !tokens.isEmpty else {
            return cards
        }

        return cards.filter { card in
            if let effectiveApp, card.appName != effectiveApp {
                return false
            }
            if !tokens.isEmpty, !card.matches(searchTokens: tokens) {
                return false
            }
            return true
        }
    }

    private func matches(searchTokens tokens: [String]) -> Bool {
        let fields = searchableFields.map(Self.foldSearchText)
        return tokens.allSatisfy { token in
            fields.contains { $0.contains(token) }
        }
    }

    private var searchableFields: [String] {
        var fields: [String] = [appName]
        if app != appName, !app.isEmpty {
            fields.append(app)
        }
        if let projectTitle, !projectTitle.isEmpty {
            fields.append(projectTitle)
        }
        for page in pages {
            if !page.title.isEmpty {
                fields.append(page.title)
            }
            if let task = page.task {
                if !task.title.isEmpty { fields.append(task.title) }
                if !task.prompt.isEmpty { fields.append(task.prompt) }
                if let summary = task.summary, !summary.isEmpty { fields.append(summary) }
                if let branch = task.branch, !branch.isEmpty { fields.append(branch) }
                if let session = task.tmuxSession, !session.isEmpty { fields.append(session) }
            }
            for question in page.questions {
                if !question.question.isEmpty { fields.append(question.question) }
                if !question.header.isEmpty { fields.append(question.header) }
                if !question.summary.isEmpty { fields.append(question.summary) }
            }
            if let review = page.review {
                if !review.title.isEmpty { fields.append(review.title) }
                if !review.summary.isEmpty { fields.append(review.summary) }
                if let changeSummary = review.changeSummary, !changeSummary.isEmpty { fields.append(changeSummary) }
                if let diffSummary = review.diffSummary, !diffSummary.isEmpty { fields.append(diffSummary) }
                if let path = review.path, !path.isEmpty { fields.append(path) }
            }
        }
        return fields
    }

    private static func searchTokens(_ query: String) -> [String] {
        query.split(whereSeparator: \.isWhitespace).map { foldSearchText(String($0)) }
    }

    private static func foldSearchText(_ text: String) -> String {
        text.folding(options: [.caseInsensitive, .diacriticInsensitive], locale: nil)
    }
}

/// Pure builder transforming projects, tasks, open questions, and reviews into sorted `ProjectCard`s.
public enum ProjectCardBuilder {
    static let retryMergeTrigger = "retry_merge"
    static let completeTrigger = "complete"
    static let contextMenuTriggers: Set<String> = [completeTrigger, "resolve", "move_to_draft", "cancel"]

    /// Derives the card stage for a single task (ignoring open questions/reviews, which produce
    /// their own `.question` / `.review` pages during card assembly).
    public static func stage(for task: ClaudioTask) -> ProjectCardStage {
        if task.displayStatus == "needs_review" {
            return .needsReview
        }
        if TaskDisplay.isAwaitingOrchestrator(task) {
            return .placing
        }
        switch task.displayStatus {
        case "draft":
            return .draft
        case "queued":
            return .queued
        case "running":
            switch task.taskKind {
            case .deploy: return .deploying
            case .plan: return .planning
            case .task, .execute, .explainer: return .running
            }
        case "completing":
            switch task.taskKind {
            case .deploy: return .deploying
            case .plan: return .planning
            case .task, .execute, .explainer: return .merging
            }
        case "done":
            return .done
        default:
            return .draft
        }
    }

    /// Selects the primary CTA for a single-task page, strictly honoring server-permitted `task.actions`.
    public static func cta(for task: ClaudioTask, stage: ProjectCardStage) -> ProjectCardCTA {
        switch stage {
        case .needsReview:
            if hasAction(task, trigger: retryMergeTrigger) {
                return .transition(taskID: task.id, trigger: retryMergeTrigger, title: "Retry merge", emphasis: .prominent(.red))
            }
            return .openTask(taskID: task.id)
        case .draft:
            if task.revisionReviewId == nil && TaskDisplay.canSwipeApprove(task) {
                return .transition(taskID: task.id, trigger: TaskDisplay.approveTrigger, title: "Approve", emphasis: .prominent(.blue))
            }
            return .openTask(taskID: task.id)
        case .placing:
            // Never expose Approve on an unplaced draft (prevents races with the orchestrator).
            return .openTask(taskID: task.id)
        case .queued:
            if TaskDisplay.canForceRun(task) {
                return .transition(taskID: task.id, trigger: TaskDisplay.forceRunTrigger, title: TaskDisplay.forceRunText, emphasis: .prominent(.blue))
            }
            return .openTask(taskID: task.id)
        case .planning, .running, .deploying:
            if task.displayStatus == "running" && canOpenInTerminal(task) {
                return .openInTerminal(taskID: task.id)
            }
            return .openTask(taskID: task.id)
        case .merging:
            return .openTask(taskID: task.id)
        case .done:
            return .followUp(taskID: task.id)
        case .question, .review:
            return .openTask(taskID: task.id)
        }
    }

    static func canOpenInTerminal(_ task: ClaudioTask) -> Bool {
        #if os(macOS)
        HerdrLink.canOpen(for: task)
        #else
        VVTermLink.url(for: task) != nil
        #endif
    }

    /// Server-permitted context-menu actions (`complete`, `resolve`, `move_to_draft`, `cancel`) for
    /// a task page, preserving server display order and confirmation prompts and excluding the
    /// primary CTA trigger.
    public static func secondaryActions(for task: ClaudioTask, primaryCTA: ProjectCardCTA) -> [TaskAction] {
        let primaryTrigger = primaryCTA.transitionTrigger
        return task.actions.filter { action in
            contextMenuTriggers.contains(action.trigger) && action.trigger != primaryTrigger
        }
    }

    /// Synthesizes `[Project]` metadata from live tasks when an older server answers 404 to
    /// `GET /api/projects`. Mirrors `internal/store/projects.go`'s `projectStatus` derivation.
    public static func fallbackProjects(
        from tasks: [ClaudioTask],
        titles: [Int64: String] = [:]
    ) -> [Project] {
        let live = deduplicatedLiveTasks(tasks)
        var byProject: [Int64: [ClaudioTask]] = [:]
        for task in live {
            guard let pid = task.projectId else { continue }
            byProject[pid, default: []].append(task)
        }
        return byProject.keys.sorted(by: >).compactMap { pid in
            guard let group = byProject[pid], !group.isEmpty else { return nil }
            return synthesizeProject(id: pid, tasks: group, titles: titles)
        }
    }

    static func hasAction(_ task: ClaudioTask, trigger: String) -> Bool {
        task.actions.contains { $0.trigger == trigger }
    }

    static func deduplicatedLiveTasks(_ tasks: [ClaudioTask]) -> [ClaudioTask] {
        var byID: [Int64: ClaudioTask] = [:]
        for task in tasks where task.status != "cancelled" && task.displayStatus != "cancelled" {
            byID[task.id] = task
        }
        return byID.values.sorted { $0.id < $1.id }
    }

    static func synthesizeProject(
        id: Int64,
        tasks: [ClaudioTask],
        titles: [Int64: String]
    ) -> Project {
        let sorted = tasks.sorted {
            if $0.createdAt != $1.createdAt { return $0.createdAt < $1.createdAt }
            return $0.id < $1.id
        }
        let app = sorted.first?.app ?? ""
        let resolvedTitle = sorted.compactMap { task -> String? in
            if let name = TaskDisplay.projectName(for: task, fallback: titles[id]) {
                return name
            }
            if task.taskKind == .deploy {
                return TaskDisplay.projectTitleInPrompt(task.prompt)
            }
            return nil
        }.first ?? "Project #\(id)"
        let status = derivedProjectStatus(for: sorted)
        let createdAt = sorted.map(\.createdAt).min() ?? .distantPast
        return Project(
            id: id,
            app: app,
            title: resolvedTitle,
            status: status,
            createdAt: createdAt,
            loopId: sorted.compactMap(\.loopId).first
        )
    }

    private static func derivedProjectStatus(for tasks: [ClaudioTask]) -> String {
        guard !tasks.isEmpty else { return "draft" }
        if tasks.contains(where: { $0.taskKind == .deploy && $0.displayStatus == "done" }) {
            return "done"
        }
        if tasks.allSatisfy({ $0.displayStatus == "draft" }) {
            return "draft"
        }
        let work = tasks.filter { $0.taskKind != .deploy }
        if work.allSatisfy({ $0.displayStatus == "done" }) {
            return "done"
        }
        return "active"
    }
}

extension ProjectCardBuilder {
    /// Builds all project and standalone cards across all apps in display order
    /// (`ProjectCard.pinned`): needs-me and active cards oldest-first, then the rest newest-first.
    public static func build(
        projects: [Project],
        tasks: [ClaudioTask],
        openQuestions: [Question],
        reviews: [Review],
        projectTitles: [Int64: String] = [:]
    ) -> [ProjectCard] {
        let liveTasks = deduplicatedLiveTasks(tasks)
        let tasksByID = Dictionary(uniqueKeysWithValues: liveTasks.map { ($0.id, $0) })

        var tasksByProject: [Int64: [ClaudioTask]] = [:]
        var standaloneTasks: [ClaudioTask] = []
        for task in liveTasks {
            if let pid = task.projectId {
                tasksByProject[pid, default: []].append(task)
            } else {
                standaloneTasks.append(task)
            }
        }

        // Index known projects; synthesize fallback metadata for any projectId only seen on tasks.
        var projectsByID = Dictionary(projects.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
        for (pid, group) in tasksByProject where projectsByID[pid] == nil {
            projectsByID[pid] = synthesizeProject(id: pid, tasks: group, titles: projectTitles)
        }

        // Group open questions:
        // 1. Bound to a live task -> questionsByTaskID (attaches to its project or standalone task card).
        // 2. Otherwise with projectId -> projectQuestions (attaches to that project's single card).
        // 3. Otherwise with taskId (not in liveTasks) -> orphanedTaskQuestions (one card per task).
        // 4. Otherwise (no task, no project) -> grouped by sessionId so questions asked together share one card.
        var questionsByTaskID: [Int64: [Question]] = [:]
        var projectQuestions: [Int64: [Question]] = [:]
        var orphanedTaskQuestions: [Int64: [Question]] = [:]
        var tasklessQuestions: [Question] = []
        for q in openQuestions where q.isOpen {
            if let tid = q.taskId, tasksByID[tid] != nil {
                questionsByTaskID[tid, default: []].append(q)
            } else if let pid = q.projectId {
                projectQuestions[pid, default: []].append(q)
            } else if let tid = q.taskId {
                orphanedTaskQuestions[tid, default: []].append(q)
            } else {
                tasklessQuestions.append(q)
            }
        }
        for tid in questionsByTaskID.keys {
            questionsByTaskID[tid]?.sort { $0.id < $1.id }
        }
        for pid in projectQuestions.keys {
            projectQuestions[pid]?.sort { $0.id < $1.id }
        }
        for tid in orphanedTaskQuestions.keys {
            orphanedTaskQuestions[tid]?.sort { $0.id < $1.id }
        }
        for (pid, qs) in projectQuestions where projectsByID[pid] == nil && !qs.isEmpty {
            let title = nonEmptyTrimmed(projectTitles[pid]) ?? "Project #\(pid)"
            let createdAt = qs.map(\.createdAt).min() ?? .distantPast
            projectsByID[pid] = Project(id: pid, app: qs[0].app, title: title, status: "draft", createdAt: createdAt)
        }

        // Map open reviews to project clusters, standalone tasks, or taskless cards.
        // Revising reviews wait on an agent, not the user, so they never create Review pages.
        var revisionReviewToProject: [Int64: Int64] = [:]
        var revisionReviewToStandaloneTask: [Int64: Int64] = [:]
        for task in liveTasks {
            guard let rid = task.revisionReviewId else { continue }
            if let pid = task.projectId {
                revisionReviewToProject[rid] = pid
            } else {
                revisionReviewToStandaloneTask[rid] = task.id
            }
        }

        var reviewsByProject: [Int64: [Review]] = [:]
        var reviewsByStandaloneTask: [Int64: [Review]] = [:]
        var tasklessReviews: [Review] = []
        var seenReviewIDs = Set<Int64>()
        for review in reviews where review.status == .open && seenReviewIDs.insert(review.id).inserted {
            if let pid = revisionReviewToProject[review.id] {
                reviewsByProject[pid, default: []].append(review)
            } else if let tid = review.taskId, let task = tasksByID[tid] {
                if let pid = task.projectId {
                    reviewsByProject[pid, default: []].append(review)
                } else {
                    reviewsByStandaloneTask[task.id, default: []].append(review)
                }
            } else if let tid = revisionReviewToStandaloneTask[review.id] {
                reviewsByStandaloneTask[tid, default: []].append(review)
            } else {
                tasklessReviews.append(review)
            }
        }

        var cards: [ProjectCard] = []

        // 1. Project cluster cards (projects with >= 1 non-cancelled task or >= 1 open project question).
        let activeProjectIDs = Set(tasksByProject.keys).union(projectQuestions.keys)
        for pid in activeProjectIDs {
            let clusterTasks = tasksByProject[pid] ?? []
            let clusterProjectQuestions = projectQuestions[pid] ?? []
            guard (!clusterTasks.isEmpty || !clusterProjectQuestions.isEmpty), let project = projectsByID[pid] else { continue }
            var clusterQuestions: [Int64: [Question]] = [:]
            for task in clusterTasks {
                if let qs = questionsByTaskID.removeValue(forKey: task.id) {
                    clusterQuestions[task.id] = qs
                }
            }
            let clusterReviews = reviewsByProject[pid] ?? []
            // A loop run's own project leaves Cards once it finishes with nothing left for the
            // user. The tasks it created are in projects of their own, which have no loop id.
            let isLoopRunProject = project.loopId != nil || clusterTasks.contains(where: \.isLoopRun)
            let isQuietFinishedLoopProject = isLoopRunProject
                && !clusterTasks.isEmpty
                && clusterTasks.allSatisfy { $0.displayStatus == "done" }
                && clusterQuestions.isEmpty
                && clusterProjectQuestions.isEmpty
                && clusterReviews.isEmpty
            if isQuietFinishedLoopProject { continue }
            if let card = buildProjectCard(
                project: project,
                tasks: clusterTasks,
                questionsByTask: clusterQuestions,
                projectQuestions: clusterProjectQuestions,
                reviews: clusterReviews,
                projectTitles: projectTitles
            ) {
                cards.append(card)
            }
        }

        // 2. Standalone task cards.
        for task in standaloneTasks {
            let qs = questionsByTaskID.removeValue(forKey: task.id) ?? []
            let rs = reviewsByStandaloneTask[task.id] ?? []
            if let card = buildStandaloneTaskCard(task: task, questions: qs, reviews: rs) {
                cards.append(card)
            }
        }

        // 3. Orphaned open questions whose taskId is not in liveTasks (and no projectId).
        for (tid, qs) in orphanedTaskQuestions where !qs.isEmpty {
            let app = qs[0].app
            let lastActivity = qs.map(\.createdAt).max() ?? .distantPast
            let page = ProjectCardPage(
                id: "question-task:\(tid)",
                stage: .question,
                stageLabel: questionStageLabel(count: qs.count),
                title: "Task #\(tid)",
                cta: .answerTask(taskID: tid, questionIDs: qs.map(\.id)),
                route: .task(tid),
                questions: qs
            )
            cards.append(ProjectCard(
                id: "question-task:\(tid)",
                appName: displayAppName(app),
                app: app,
                projectId: nil,
                projectTitle: nil,
                pages: [page],
                lastActivityAt: lastActivity,
                sortID: tid,
                waitingSince: waitingSince(questions: qs)
            ))
        }

        // 4. Taskless, projectless open question cards (grouped by sessionId when asked together).
        var questionsBySession: [String: [Question]] = [:]
        var sessionOrder: [String] = []
        for q in tasklessQuestions.sorted(by: { $0.id < $1.id }) {
            let sessionKey = nonEmptyTrimmed(q.sessionId) ?? "question:\(q.id)"
            if questionsBySession[sessionKey] == nil {
                sessionOrder.append(sessionKey)
            }
            questionsBySession[sessionKey, default: []].append(q)
        }
        for sessionKey in sessionOrder {
            guard let qs = questionsBySession[sessionKey], !qs.isEmpty else { continue }
            if qs.count == 1, let q = qs.first {
                let title = questionTitle(for: q)
                let page = ProjectCardPage(
                    id: "question:\(q.id)",
                    stage: .question,
                    title: title,
                    cta: .answerQuestion(q),
                    route: .question(q),
                    questions: [q]
                )
                cards.append(ProjectCard(
                    id: "question:\(q.id)",
                    appName: displayAppName(q.app),
                    app: q.app,
                    projectId: nil,
                    projectTitle: nil,
                    pages: [page],
                    lastActivityAt: q.createdAt,
                    sortID: q.id,
                    waitingSince: waitingSince(questions: qs)
                ))
            } else {
                let app = qs[0].app
                let appName = displayAppName(app)
                let cardID = "question-session:\(sessionKey)"
                let group = QuestionGroupRoute(
                    scope: .session(qs[0].sessionId),
                    title: appName,
                    questionIDs: qs.map(\.id)
                )
                let page = ProjectCardPage(
                    id: cardID,
                    stage: .question,
                    stageLabel: questionStageLabel(count: qs.count),
                    title: questionTitle(for: qs[0]),
                    cta: .answerQuestionGroup(group),
                    route: .questionGroup(group),
                    questions: qs
                )
                cards.append(ProjectCard(
                    id: cardID,
                    appName: appName,
                    app: app,
                    projectId: nil,
                    projectTitle: nil,
                    pages: [page],
                    lastActivityAt: qs.map(\.createdAt).max() ?? .distantPast,
                    // The oldest question's ID (`qs` is sorted), so one more question keeps it.
                    sortID: qs[0].id,
                    waitingSince: waitingSince(questions: qs)
                ))
            }
        }

        // 5. Taskless open review cards.
        for review in tasklessReviews {
            let title = nonEmptyTrimmed(review.title) ?? "Review #\(review.id)"
            let page = ProjectCardPage(
                id: "review:\(review.id)",
                stage: .review,
                title: title,
                cta: .openReview(reviewID: review.id),
                route: .review(review.id),
                review: review
            )
            cards.append(ProjectCard(
                id: "review:\(review.id)",
                appName: displayAppName(review.app),
                app: review.app,
                projectId: nil,
                projectTitle: nil,
                pages: [page],
                lastActivityAt: review.createdAt,
                sortID: review.id,
                waitingSince: waitingSince(reviews: [review])
            ))
        }

        return ProjectCard.pinned(cards)
    }

    // MARK: - Project Cluster Card

    private static func buildProjectCard(
        project: Project,
        tasks: [ClaudioTask],
        questionsByTask: [Int64: [Question]],
        projectQuestions: [Question] = [],
        reviews: [Review],
        projectTitles: [Int64: String]
    ) -> ProjectCard? {
        let resolvedTitle = nonEmptyTrimmed(project.title)
            ?? nonEmptyTrimmed(projectTitles[project.id])
            ?? "Project #\(project.id)"
        let tasksByID = Dictionary(uniqueKeysWithValues: tasks.map { ($0.id, $0) })
        let questionTaskIDs = Set(questionsByTask.keys)
        let allTasksDone = !tasks.isEmpty && tasks.allSatisfy { $0.displayStatus == "done" }

        var pages: [ProjectCardPage] = []

        // 1. Needs review (oldest createdAt, then id asc).
        let needsReview = tasks
            .filter { $0.displayStatus == "needs_review" }
            .sorted(by: oldestCreated)
        for task in needsReview {
            pages.append(makeTaskPage(task, stage: .needsReview, projectTitle: resolvedTitle))
        }

        // 2. Question (oldest open question.id asc across task-bound and project-level questions).
        var questionPages: [(oldestQuestionID: Int64, tieBreaker: Int64, page: ProjectCardPage)] = []
        for (tid, qs) in questionsByTask where !qs.isEmpty {
            let task = tasksByID[tid]
            let title = task.map { TaskDisplay.title(for: $0, projectTitle: resolvedTitle) } ?? "Task #\(tid)"
            let cta = ProjectCardCTA.answerTask(taskID: tid, questionIDs: qs.map(\.id))
            let page = ProjectCardPage(
                id: "question-task:\(tid)",
                stage: .question,
                stageLabel: questionStageLabel(count: qs.count),
                title: title,
                cta: cta,
                route: .task(tid),
                task: task,
                questions: qs,
                secondaryActions: task.map { secondaryActions(for: $0, primaryCTA: cta) } ?? [],
                tmuxSession: task.flatMap { sessionIfActive($0, stage: .question) }
            )
            questionPages.append((qs[0].id, tid, page))
        }
        if !projectQuestions.isEmpty {
            let page: ProjectCardPage
            if projectQuestions.count == 1, let only = projectQuestions.first {
                page = ProjectCardPage(
                    id: "question-project:\(project.id)",
                    stage: .question,
                    title: questionTitle(for: only),
                    cta: .answerQuestion(only),
                    route: .question(only),
                    questions: [only]
                )
            } else {
                let group = QuestionGroupRoute(
                    scope: .project(project.id),
                    title: resolvedTitle,
                    questionIDs: projectQuestions.map(\.id)
                )
                page = ProjectCardPage(
                    id: "question-project:\(project.id)",
                    stage: .question,
                    stageLabel: questionStageLabel(count: projectQuestions.count),
                    title: questionTitle(for: projectQuestions[0]),
                    cta: .answerQuestionGroup(group),
                    route: .questionGroup(group),
                    questions: projectQuestions
                )
            }
            questionPages.append((projectQuestions[0].id, 0, page))
        }
        questionPages.sort { lhs, rhs in
            if lhs.oldestQuestionID != rhs.oldestQuestionID { return lhs.oldestQuestionID < rhs.oldestQuestionID }
            return lhs.tieBreaker < rhs.tieBreaker
        }
        pages.append(contentsOf: questionPages.map(\.page))

        // 3. Review (newest review.createdAt desc, then id desc).
        let sortedReviews = reviews.sorted { lhs, rhs in
            if lhs.createdAt != rhs.createdAt { return lhs.createdAt > rhs.createdAt }
            return lhs.id > rhs.id
        }
        for review in sortedReviews {
            let title = nonEmptyTrimmed(review.title) ?? "Review #\(review.id)"
            pages.append(ProjectCardPage(
                id: "review:\(review.id)",
                stage: .review,
                title: title,
                cta: .openReview(reviewID: review.id),
                route: .review(review.id),
                review: review
            ))
        }

        // 4. Draft (collapse non-revision drafts into one project approval page).
        let eligibleDrafts = tasks
            .filter { $0.displayStatus == "draft" && !TaskDisplay.isAwaitingOrchestrator($0) && $0.revisionReviewId == nil }
            .sorted(by: oldestCreated)
        if let firstDraft = eligibleDrafts.first {
            let approvableIDs = eligibleDrafts
                .filter { hasAction($0, trigger: TaskDisplay.approveTrigger) }
                .map(\.id)
            let draftCTA: ProjectCardCTA = approvableIDs.isEmpty
                ? .openTask(taskID: firstDraft.id)
                : .approveProject(projectID: project.id, app: project.app, taskIDs: approvableIDs)
            pages.append(ProjectCardPage(
                id: "project-drafts:\(project.id)",
                stage: .draft,
                title: TaskDisplay.title(for: firstDraft, projectTitle: resolvedTitle),
                cta: draftCTA,
                route: .taskDetail(firstDraft.id),
                task: firstDraft,
                draftCount: eligibleDrafts.count,
                secondaryActions: secondaryActions(for: firstDraft, primaryCTA: draftCTA)
            ))
        }

        // 6. Deploying (running or completing deploy tasks without an open question).
        let runningOrCompleting = tasks.filter {
            ($0.displayStatus == "running" || $0.displayStatus == "completing") && !questionTaskIDs.contains($0.id)
        }
        let deploying = runningOrCompleting
            .filter { $0.taskKind == .deploy }
            .sorted(by: oldestStarted)
        for task in deploying {
            pages.append(makeTaskPage(task, stage: .deploying, projectTitle: resolvedTitle))
        }

        // 7. Planning / Running (shared tier, oldest startedAt ?? createdAt asc, then id asc).
        let planningAndRunning = runningOrCompleting
            .filter { task in
                let s = stage(for: task)
                return s == .planning || s == .running
            }
            .sorted(by: oldestStarted)
        for task in planningAndRunning {
            pages.append(makeTaskPage(task, stage: stage(for: task), projectTitle: resolvedTitle))
        }

        // 8. Merging (completing non-deploy, non-plan tasks).
        let merging = runningOrCompleting
            .filter { stage(for: $0) == .merging }
            .sorted(by: oldestStarted)
        for task in merging {
            pages.append(makeTaskPage(task, stage: .merging, projectTitle: resolvedTitle))
        }

        // 9. Queued (collapse to the next task in QueuedTasks running order).
        if let nextQueued = QueuedTasks.select(from: tasks).first {
            pages.append(makeTaskPage(nextQueued, stage: .queued, projectTitle: resolvedTitle))
        }

        // 10. Done (all non-cancelled tasks are done; prefer deploy task else latest completed).
        if allTasksDone, let representative = doneRepresentative(from: tasks) {
            pages.append(makeTaskPage(representative, stage: .done, projectTitle: resolvedTitle))
        }

        // Safety fallback: if a project only has revision-blocked drafts whose review is revising
        // (possibly alongside older done tasks), emit a non-approvable Draft page so a non-empty
        // project card never has zero pages or mislabels a done task as a draft.
        if pages.isEmpty {
            let draftTasks = tasks.filter { $0.displayStatus == "draft" }.sorted(by: oldestCreated)
            if let first = draftTasks.first {
                let fallbackCTA = ProjectCardCTA.openTask(taskID: first.id)
                pages.append(ProjectCardPage(
                    id: "project-drafts:\(project.id)",
                    stage: .draft,
                    title: TaskDisplay.title(for: first, projectTitle: resolvedTitle),
                    cta: fallbackCTA,
                    route: .taskDetail(first.id),
                    task: first,
                    draftCount: draftTasks.count,
                    secondaryActions: secondaryActions(for: first, primaryCTA: fallbackCTA)
                ))
            } else if let first = tasks.sorted(by: oldestCreated).first {
                pages.append(makeTaskPage(first, stage: stage(for: first), projectTitle: resolvedTitle))
            }
        }

        let questions = Array(questionsByTask.values.joined()) + projectQuestions
        let lastActivity = latestActivity(
            projectCreatedAt: project.createdAt,
            tasks: tasks,
            questions: questions,
            reviews: reviews
        )

        return ProjectCard(
            id: "project:\(project.id)",
            appName: displayAppName(project.app),
            app: project.app,
            projectId: project.id,
            projectTitle: resolvedTitle,
            pages: pages,
            lastActivityAt: lastActivity,
            sortID: project.id,
            waitingSince: waitingSince(tasks: tasks, questions: questions, reviews: reviews),
            activeSince: activeSince(tasks: tasks)
        )
    }

    // MARK: - Standalone Task Card

    private static func buildStandaloneTaskCard(
        task: ClaudioTask,
        questions: [Question],
        reviews: [Review]
    ) -> ProjectCard? {
        var pages: [ProjectCardPage] = []
        let taskStage = stage(for: task)

        if taskStage == .needsReview {
            pages.append(makeTaskPage(task, stage: .needsReview, projectTitle: nil))
        }

        if !questions.isEmpty {
            let cta = ProjectCardCTA.answerTask(taskID: task.id, questionIDs: questions.map(\.id))
            pages.append(ProjectCardPage(
                id: "question-task:\(task.id)",
                stage: .question,
                stageLabel: questionStageLabel(count: questions.count),
                title: TaskDisplay.title(for: task, projectTitle: nil),
                cta: cta,
                route: .task(task.id),
                task: task,
                questions: questions,
                secondaryActions: secondaryActions(for: task, primaryCTA: cta),
                tmuxSession: sessionIfActive(task, stage: .question)
            ))
        }

        let sortedReviews = reviews.sorted { lhs, rhs in
            if lhs.createdAt != rhs.createdAt { return lhs.createdAt > rhs.createdAt }
            return lhs.id > rhs.id
        }
        for review in sortedReviews {
            let title = nonEmptyTrimmed(review.title) ?? "Review #\(review.id)"
            pages.append(ProjectCardPage(
                id: "review:\(review.id)",
                stage: .review,
                title: title,
                cta: .openReview(reviewID: review.id),
                route: .review(review.id),
                review: review
            ))
        }

        let suppressRunningForQuestion = !questions.isEmpty
            && (task.displayStatus == "running" || task.displayStatus == "completing")
        let suppressDraftForRevisionReview = taskStage == .draft
            && task.revisionReviewId != nil
            && !sortedReviews.isEmpty

        if taskStage != .needsReview && !suppressRunningForQuestion && !suppressDraftForRevisionReview {
            pages.append(makeTaskPage(task, stage: taskStage, projectTitle: nil))
        }

        guard !pages.isEmpty else { return nil }

        let lastActivity = latestActivity(
            projectCreatedAt: nil,
            tasks: [task],
            questions: questions,
            reviews: reviews
        )

        return ProjectCard(
            id: "task:\(task.id)",
            appName: displayAppName(task.app),
            app: task.app,
            projectId: nil,
            projectTitle: nil,
            pages: pages,
            lastActivityAt: lastActivity,
            sortID: task.id,
            waitingSince: waitingSince(tasks: [task], questions: questions, reviews: reviews),
            activeSince: activeSince(tasks: [task])
        )
    }

    // MARK: - Page & Activity Helpers

    private static func makeTaskPage(
        _ task: ClaudioTask,
        stage: ProjectCardStage,
        projectTitle: String?
    ) -> ProjectCardPage {
        let primaryCTA = cta(for: task, stage: stage)
        return ProjectCardPage(
            id: "task:\(task.id)",
            stage: stage,
            title: TaskDisplay.title(for: task, projectTitle: projectTitle),
            cta: primaryCTA,
            route: .taskDetail(task.id),
            task: task,
            draftCount: stage == .draft ? 1 : 0,
            isBeingPlaced: stage == .placing && task.beingPlaced,
            orchestratorError: stage == .placing ? nonEmptyTrimmed(task.orchestratorError) : nil,
            isForced: stage == .queued && task.forced,
            secondaryActions: secondaryActions(for: task, primaryCTA: primaryCTA),
            tmuxSession: sessionIfActive(task, stage: stage)
        )
    }

    private static func sessionIfActive(_ task: ClaudioTask, stage: ProjectCardStage) -> String? {
        switch stage {
        case .needsReview, .question, .planning, .running, .merging, .deploying:
            return nonEmptyTrimmed(task.tmuxSession)
        default:
            return nil
        }
    }

    private static func doneRepresentative(from tasks: [ClaudioTask]) -> ClaudioTask? {
        let deploys = tasks.filter { $0.taskKind == .deploy }
        let pool = deploys.isEmpty ? tasks : deploys
        return pool.max { lhs, rhs in
            let lDate = lhs.completedAt ?? lhs.createdAt
            let rDate = rhs.completedAt ?? rhs.createdAt
            if lDate != rDate { return lDate < rDate }
            return lhs.id < rhs.id
        }
    }

    private static func latestActivity(
        projectCreatedAt: Date?,
        tasks: [ClaudioTask],
        questions: [Question],
        reviews: [Review]
    ) -> Date {
        var latest = projectCreatedAt ?? .distantPast
        for task in tasks {
            latest = max(latest, task.createdAt)
            if let started = task.startedAt { latest = max(latest, started) }
            if let completed = task.completedAt { latest = max(latest, completed) }
        }
        for q in questions {
            latest = max(latest, q.createdAt)
        }
        for r in reviews {
            latest = max(latest, r.createdAt)
        }
        return latest
    }

    /// The timestamp of the oldest item that waits on the user now: an open question's, open
    /// review's or approvable draft's creation, or a stuck task's start (its creation if it never
    /// started), the closest the server sends to when it got stuck.
    private static func waitingSince(
        tasks: [ClaudioTask] = [],
        questions: [Question] = [],
        reviews: [Review] = []
    ) -> Date? {
        let taskDates = tasks.compactMap { task -> Date? in
            switch stage(for: task) {
            case .needsReview: task.startedAt ?? task.createdAt
            case .draft where cta(for: task, stage: .draft).isApprove: task.createdAt
            default: nil
            }
        }
        return (taskDates + questions.map(\.createdAt) + reviews.map(\.createdAt)).min()
    }

    /// When the current unbroken stretch of work began: the creation of its first task, where a
    /// stretch lasts while any task is unfinished. Adding or finishing a task never changes it,
    /// and a finished project that gets a new task starts a new stretch, so it goes last.
    private static func activeSince(tasks: [ClaudioTask]) -> Date? {
        var start: Date?
        var busyUntil = Date.distantPast
        for task in tasks.sorted(by: oldestCreated) {
            if start == nil || task.createdAt > busyUntil { start = task.createdAt }
            let end = task.displayStatus == "done" ? task.completedAt ?? task.createdAt : .distantFuture
            busyUntil = max(busyUntil, end)
        }
        return start
    }

    private static func oldestCreated(_ lhs: ClaudioTask, _ rhs: ClaudioTask) -> Bool {
        if lhs.createdAt != rhs.createdAt { return lhs.createdAt < rhs.createdAt }
        return lhs.id < rhs.id
    }

    private static func oldestStarted(_ lhs: ClaudioTask, _ rhs: ClaudioTask) -> Bool {
        let lDate = lhs.startedAt ?? lhs.createdAt
        let rDate = rhs.startedAt ?? rhs.createdAt
        if lDate != rDate { return lDate < rDate }
        return lhs.id < rhs.id
    }

    private static func questionStageLabel(count: Int) -> String? {
        count > 1 ? "\(count) questions" : nil
    }

    private static func questionTitle(for q: Question) -> String {
        nonEmptyTrimmed(q.question) ?? nonEmptyTrimmed(q.header) ?? "Question #\(q.id)"
    }

    private static func displayAppName(_ raw: String) -> String {
        nonEmptyTrimmed(raw) ?? InboxOutline.noAppName
    }

    private static func nonEmptyTrimmed(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines),
              !trimmed.isEmpty else { return nil }
        return trimmed
    }
}
