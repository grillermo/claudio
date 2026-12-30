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

    /// Whether a page in this stage qualifies its card for the "Active" filter chip.
    public var isActive: Bool {
        switch self {
        case .placing, .queued, .planning, .running, .merging, .deploying: true
        case .needsReview, .question, .review, .draft, .done: false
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
        /// Neutral bordered button (Open task, Complete, Follow up).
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
    /// Opens `ReviewScreen` for an open document review.
    case openReview(reviewID: Int64)
    /// Opens `TaskDetailsView` for the task.
    case openTask(taskID: Int64)
    /// Opens the existing Follow-up sheet for a completed project's deploy/latest task or standalone task.
    case followUp(taskID: Int64)

    public var title: String {
        switch self {
        case .transition(_, _, let title, _): title
        case .approveProject: "Approve project"
        case .answerTask, .answerQuestion: "Answer"
        case .openReview: "Open review"
        case .openTask: "Open task"
        case .followUp: "Follow up"
        }
    }

    public var emphasis: Emphasis {
        switch self {
        case .transition(_, _, _, let emphasis): emphasis
        case .approveProject: .prominent(.blue)
        case .answerTask, .answerQuestion: .prominent(.orange)
        case .openReview: .prominent(.purple)
        case .openTask, .followUp: .secondary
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
    /// Server-permitted context-menu actions (`resolve`, `move_to_draft`, `cancel`), preserving
    /// server order and confirmation prompts.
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

    /// True when this page, as page 1 of a card, places the card in the "Needs me" filter.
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
    /// Latest timestamp among project, tasks, open questions, and open reviews for newest-first sorting.
    public var lastActivityAt: Date
    /// Numeric tie-breaker ID (higher first) when `lastActivityAt` matches.
    public var sortID: Int64

    public init(
        id: String,
        appName: String,
        app: String,
        projectId: Int64?,
        projectTitle: String?,
        pages: [ProjectCardPage],
        lastActivityAt: Date,
        sortID: Int64
    ) {
        self.id = id
        self.appName = appName
        self.app = app
        self.projectId = projectId
        self.projectTitle = projectTitle
        self.pages = pages
        self.lastActivityAt = lastActivityAt
        self.sortID = sortID
    }

    public var isStandalone: Bool { projectId == nil }
    public var isMultiPage: Bool { pages.count > 1 }
    public var primaryPage: ProjectCardPage? { pages.first }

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

    /// Updates a view's `[cardID: selectedPageID]` dictionary after `cards` refreshes:
    /// removes gone cards and falls back disappeared page IDs to each card's new first page.
    public static func reconcileSelections(
        _ selections: [String: String],
        for cards: [ProjectCard]
    ) -> [String: String] {
        var next: [String: String] = [:]
        for card in cards {
            guard let previous = selections[card.id],
                  let resolved = card.resolvedPageID(selected: previous) else { continue }
            next[card.id] = resolved
        }
        return next
    }
}

/// Quick filter chips along the top of the Cards grid.
public enum ProjectCardFilter: String, CaseIterable, Identifiable, Hashable, Sendable {
    case all
    case needsMe
    case active
    case done

    public var id: Self { self }

    public var title: String {
        switch self {
        case .all: "All"
        case .needsMe: "Needs me"
        case .active: "Active"
        case .done: "Done"
        }
    }

    public func matches(_ card: ProjectCard) -> Bool {
        switch self {
        case .all:
            return true
        case .needsMe:
            return card.pages.first?.needsUserAttention ?? false
        case .active:
            return card.pages.contains { $0.stage.isActive }
        case .done:
            return card.pages.first?.stage == .done
        }
    }

    /// Returns cards matching this filter, preserving their newest-first order.
    public func filter(_ cards: [ProjectCard]) -> [ProjectCard] {
        self == .all ? cards : cards.filter(matches)
    }

    /// Live chip counts across all four filters from a single pass.
    public static func counts(for cards: [ProjectCard]) -> [ProjectCardFilter: Int] {
        var result: [ProjectCardFilter: Int] = [
            .all: cards.count,
            .needsMe: 0,
            .active: 0,
            .done: 0,
        ]
        for card in cards {
            if ProjectCardFilter.needsMe.matches(card) { result[.needsMe, default: 0] += 1 }
            if ProjectCardFilter.active.matches(card) { result[.active, default: 0] += 1 }
            if ProjectCardFilter.done.matches(card) { result[.done, default: 0] += 1 }
        }
        return result
    }
}

/// Pure builder transforming projects, tasks, open questions, and reviews into sorted `ProjectCard`s.
public enum ProjectCardBuilder {
    static let retryMergeTrigger = "retry_merge"
    static let completeTrigger = "complete"
    static let contextMenuTriggers: Set<String> = ["resolve", "move_to_draft", "cancel"]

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
            if task.displayStatus == "running" && hasAction(task, trigger: completeTrigger) {
                return .transition(taskID: task.id, trigger: completeTrigger, title: "Complete", emphasis: .secondary)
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

    /// Server-permitted context-menu actions (`resolve`, `move_to_draft`, `cancel`) for a task page,
    /// preserving server display order and confirmation prompts and excluding the primary CTA trigger.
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
        return Array(byID.values)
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
        return Project(id: id, app: app, title: resolvedTitle, status: status, createdAt: createdAt)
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
