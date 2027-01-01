import Foundation

/// "Fix this problem" on a task that is stuck (needs_review: a merge conflict, a failed check,
/// a stuck session) or failed with an error: composes the prompt for a new task whose agent
/// fixes it. The user's text comes first so a title derived from the prompt stays meaningful.
public enum FixProblemContext {
    public static let maxErrorCharacters = 3000
    public static let maxSummaryCharacters = 1500

    /// Whether a task offers "Fix this problem": a task in needs_review, or any task with a
    /// non-empty error. A done or cancelled task without an error has nothing to fix.
    public static func offersFix(for task: ClaudioTask) -> Bool {
        if task.status == "needs_review" { return true }
        return !(task.error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? "").isEmpty
    }

    /// The prompt for the fix task: the user's text, or a default first line when it is empty,
    /// followed by the context block about `task`.
    public static func compose(userText: String, from task: ClaudioTask) -> String {
        let user = userText.trimmingCharacters(in: .whitespacesAndNewlines)
        let first = user.isEmpty ? "Fix the problem in task #\(task.id)." : user
        return "\(first)\n\n\(contextBlock(from: task))"
    }

    /// The context block: which task, where its work lives, what went wrong, and what to do.
    public static func contextBlock(from task: ClaudioTask) -> String {
        let title = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let displayTitle = title.isEmpty ? "Task #\(task.id)" : title

        var meta = ["app \(task.app)"]
        let branch = nonEmpty(task.branch)
        let worktree = nonEmpty(task.worktreePath)
        if let branch { meta.append("branch \(branch)") }
        if let worktree { meta.append("worktree \(worktree)") }

        var sections = [
            "Fix a problem in task #\(task.id) \"\(displayTitle)\" (\(meta.joined(separator: ", ")))",
            "Status: \(task.status)",
        ]
        if let error = nonEmpty(task.error) {
            sections.append("Error:\n\(FollowUpContext.truncate(error, maxCharacters: maxErrorCharacters))")
        }
        if let summary = nonEmpty(task.summary) {
            sections.append("Task summary:\n\(FollowUpContext.truncate(summary, maxCharacters: maxSummaryCharacters))")
        }
        sections.append(instructions(for: task, branch: branch, worktree: worktree))
        return sections.joined(separator: "\n\n")
    }

    private static func instructions(for task: ClaudioTask, branch: String?, worktree: String?) -> String {
        let place: String
        switch (branch, worktree) {
        case let (b?, w?): place = "the branch \(b) and its worktree \(w)"
        case let (b?, nil): place = "the branch \(b)"
        case let (nil, w?): place = "the worktree \(w)"
        case (nil, nil): place = "the task's work in the \(task.app) app"
        }
        return """
        What to do:
        - Inspect \(place) and find the cause of the problem above.
        - Resolve it (for example, merge main into the branch and resolve the merge conflicts).
        - Run the app's checks and tests, and commit the fix on that branch.
        - Say how to finish task #\(task.id): for example, call complete_task for task #\(task.id) again so the runner retries the merge, or ask the user to retry it.
        """
    }

    private static func nonEmpty(_ s: String?) -> String? {
        guard let t = s?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty else { return nil }
        return t
    }
}

/// Where a voice New Task sheet was opened from: an existing task it continues, or a whole
/// project cluster receiving feedback.
/// ("Fix this problem" has its own sheet; see FixProblemSheetModel.)
public enum NewTaskOrigin: Equatable, Sendable {
    case followUp(ClaudioTask)
    case projectFeedback(ProjectFeedbackTarget)

    public var followUpTask: ClaudioTask? {
        if case .followUp(let t) = self { return t }
        return nil
    }

    public var projectFeedbackTarget: ProjectFeedbackTarget? {
        if case .projectFeedback(let target) = self { return target }
        return nil
    }

    /// The app the sheet starts on, chosen as if by hand.
    public var preselectedApp: String? {
        switch self {
        case .followUp(let t): VoiceAppAutoPick.normalizedApp(t.app)
        case .projectFeedback(let p): VoiceAppAutoPick.normalizedApp(p.app)
        }
    }

    /// Whether the sheet shows the App dropdown and runs app auto-picking.
    /// Project feedback targets a fixed project, so it has no app picker.
    public var showsAppPicker: Bool {
        switch self {
        case .followUp: true
        case .projectFeedback: false
        }
    }

    public var sheetTitle: String {
        switch self {
        case .followUp: "Follow-up Task"
        case .projectFeedback: "Project Feedback"
        }
    }

    public func compose(userText: String) -> String {
        switch self {
        case .followUp(let t): FollowUpContext.compose(userText: userText, from: t)
        case .projectFeedback: userText
        }
    }
}

/// The "Fix problem" sheet's decisions: what it shows about the task and the task it creates.
/// Instructions are optional; with none, the agent works the fix out from the context block.
public enum FixProblemSheetModel {
    public static let title = "Fix problem"
    public static let instructionsLabel = "Instructions (optional)"
    public static let instructionsHint = "Leave empty and the agent will figure it out"
    public static let maxErrorPreviewCharacters = 400

    /// The app the fix task goes to: the problem task's own app.
    public static func app(for task: ClaudioTask) -> String? {
        VoiceAppAutoPick.normalizedApp(task.app)
    }

    /// The task title shown in the sheet, or "Task #id" when it has none.
    public static func displayTitle(for task: ClaudioTask) -> String {
        let title = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        return title.isEmpty ? "Task #\(task.id)" : title
    }

    /// A short, read-only preview of the task's error, or nil when it has none.
    public static func errorPreview(for task: ClaudioTask) -> String? {
        guard let error = task.error?.trimmingCharacters(in: .whitespacesAndNewlines), !error.isEmpty else {
            return nil
        }
        return FollowUpContext.truncate(error, maxCharacters: maxErrorPreviewCharacters)
    }

    /// The instructions as they go into the prompt: trimmed, empty when only whitespace.
    public static func trimmedInstructions(_ text: String) -> String {
        text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// The create request for the fix task; nil only when the task has no app. Empty
    /// instructions are valid and yield the default first line.
    public static func request(instructions: String, for task: ClaudioTask) -> CreateTaskRequest? {
        guard let app = app(for: task) else { return nil }
        let prompt = FixProblemContext.compose(userText: trimmedInstructions(instructions), from: task)
        return CreateTaskRequest(app: app, title: nil, prompt: prompt, fixesTaskId: task.id, sourceTaskId: task.id)
    }
}
