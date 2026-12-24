import Foundation

/// Where the shared task details screen (TaskDetailsView) is shown. The screen is the same
/// everywhere; the context only hides what makes no sense there.
public enum TaskDetailsContext: Hashable, Sendable {
    /// A sheet over the task's own app graph, opened by tapping its node. "Show in Graph"
    /// is hidden (the graph is already behind the sheet) and "Depends on…" is offered, since
    /// picking the other node happens on that graph.
    case appGraph
    /// Pushed in the Inbox or Completed tab: a draft row, a task with open questions, a done
    /// task, or a task push notification.
    case list
}

/// One label/value row of the Runtime (or Review Details) section.
public struct TaskDetailsRow: Hashable, Sendable {
    public enum Field: Hashable, Sendable {
        case runner, model, branch, worktree, plan, tmux
    }

    public var field: Field
    public var label: String
    public var value: String

    public init(field: Field, label: String, value: String) {
        self.field = field
        self.label = label
        self.value = value
    }
}

/// One timestamp row of the Status section.
public struct TaskDetailsTime: Hashable, Sendable {
    public var label: String
    public var date: Date

    public init(label: String, date: Date) {
        self.label = label
        self.date = date
    }
}

/// Which sections and actions the task details screen shows for a task in a context.
public struct TaskDetailsLayout: Hashable, Sendable {
    /// Title and prompt are text fields with Save (draft and queued); otherwise read-only text.
    public var isEditable: Bool
    public var actions: [TaskAction]
    /// The runtime section's title: "Review Details" for a task that needs review, else "Runtime".
    public var runtimeTitle: String
    public var showsRuntime: Bool
    public var showsSummary: Bool
    public var showsShowInGraph: Bool
    public var showsFollowUp: Bool
    /// Whether the floating action bar above the tab bar (and the spacer row below the form) shows.
    public var showsFloatingBar: Bool { showsShowInGraph || showsFollowUp }
    public var showsOpenInVVTerm: Bool
    /// The "Depends on…" button, which starts connect mode on the graph.
    public var showsDependsOn: Bool
    public var showsDelete: Bool

    public init(task: ClaudioTask, context: TaskDetailsContext) {
        isEditable = task.holdable
        actions = task.actions
        runtimeTitle = task.status == "needs_review" ? "Review Details" : "Runtime"
        let hasError = !(task.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        showsRuntime = task.status == "needs_review" || hasError || !TaskDetails.runtimeRows(for: task).isEmpty
        showsSummary = !(task.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        showsShowInGraph = context == .list && GraphFocusTarget(task: task) != nil
        showsFollowUp = FollowUpContext.offersFollowUp(for: task)
        showsOpenInVVTerm = VVTermLink.url(for: task) != nil
        showsDependsOn = context == .appGraph
        showsDelete = true
    }
}

/// Pure decisions behind TaskDetailsView.
public enum TaskDetails {
    /// The Model row's value until the runner has seen the session call a model.
    public static let unknownModel = "Not known yet"

    /// The model a running task is executing on: the one its session was last seen using, else
    /// the one the runner asked for, else `unknownModel`. Nil when the task is not running.
    public static func runningModel(for task: ClaudioTask) -> String? {
        guard task.displayStatus == "running" else { return nil }
        return [task.modelObserved, task.modelRequested]
            .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
            .first { !$0.isEmpty } ?? unknownModel
    }

    /// The runner machine, model (while running), branch, worktree, plan and tmux session rows, leaving out empty values.
    public static func runtimeRows(for task: ClaudioTask) -> [TaskDetailsRow] {
        let candidates: [(TaskDetailsRow.Field, String, String?)] = [
            (.runner, "Runner", task.runnerMachine),
            (.model, "Model", runningModel(for: task)),
            (.branch, "Branch", task.branch),
            (.worktree, "Worktree", task.worktreePath),
            (.plan, "Plan", task.planPath),
            (.tmux, "tmux", task.tmuxSession),
        ]
        return candidates.compactMap { field, label, raw in
            guard let value = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !value.isEmpty else { return nil }
            return TaskDetailsRow(field: field, label: label, value: value)
        }
    }

    /// Created, then started and completed when they happened.
    public static func times(for task: ClaudioTask) -> [TaskDetailsTime] {
        var times = [TaskDetailsTime(label: "Created", date: task.createdAt)]
        if let started = task.startedAt { times.append(TaskDetailsTime(label: "Started", date: started)) }
        if let completed = task.completedAt { times.append(TaskDetailsTime(label: "Completed", date: completed)) }
        return times
    }

    /// The screen's title, the same as the task's row (TaskDisplay.title: "Deploy: <project>"
    /// for a deploy task), or "Task #id" when the task is not loaded.
    public static func navigationTitle(for task: ClaudioTask?, id: Int64, projectTitle: String? = nil) -> String {
        guard let task else { return "Task #\(id)" }
        return TaskDisplay.title(for: task, projectTitle: projectTitle)
    }

    /// Finds the task among the store's lists: the live task list first, then the app's graph
    /// (which also holds cancelled tasks), then the Completed tab's pages, then the copy loaded
    /// by itself because no list has it (a task cancelled elsewhere).
    public static func task(
        id: Int64,
        tasks: [ClaudioTask],
        graph: AppGraph?,
        completed: [ClaudioTask],
        loaded: ClaudioTask? = nil
    ) -> ClaudioTask? {
        tasks.first { $0.id == id }
            ?? graph?.nodes.first { $0.kind == "task" && $0.id == id }?.task
            ?? completed.first { $0.id == id }
            ?? loaded
    }

    /// The task's open questions, oldest first.
    public static func openQuestions(forTask id: Int64, in questions: [Question]) -> [Question] {
        questions.filter { $0.isOpen && $0.taskId == id }.sorted { $0.id < $1.id }
    }

    /// The edges into the task that it depends on (not the questions it asked).
    public static func dependencies(ofTask id: Int64, in graph: AppGraph?) -> [GraphEdge] {
        (graph?.edges ?? []).filter { $0.toKind == "task" && $0.toId == id && !$0.isAskedBy }
    }

    /// The task a dependency row opens: the edge's source when it is a task with a known id.
    /// Question dependencies (and edges without an id) open nothing.
    public static func dependencyTaskID(for edge: GraphEdge) -> Int64? {
        edge.fromKind == "task" && edge.fromId > 0 ? edge.fromId : nil
    }

    /// The edges from the task to the tasks that wait directly on it (not the questions it asked).
    /// The app graph only has edges into its own app's tasks, so a dependent in another app is
    /// not among them.
    public static func dependents(ofTask id: Int64, in graph: AppGraph?) -> [GraphEdge] {
        (graph?.edges ?? []).filter {
            $0.fromKind == "task" && $0.fromId == id && $0.toKind == "task" && !$0.isAskedBy
        }
    }

    /// The task a dependent row opens: the edge's target when it is a task with a known id.
    public static func dependentTaskID(for edge: GraphEdge) -> Int64? {
        edge.toKind == "task" && edge.toId > 0 ? edge.toId : nil
    }

    /// What the delete confirmation says. Tasks that wait on this one are named, because without
    /// it they could start: the server moves the queued ones back to draft.
    public static func deleteMessage(for task: ClaudioTask, in graph: AppGraph?) -> String {
        let first = deleteStopsAgent(task)
            ? "This stops the agent and kills its tmux session. Its worktree and branch are kept."
            : "This removes the task and its dependency links."
        let waiting = task.status == "done" ? 0 : dependents(ofTask: task.id, in: graph).count
        guard waiting > 0 else { return first }
        return first + (waiting == 1
            ? " One task depends on it; if it is queued, it goes back to draft."
            : " \(waiting) tasks depend on it; the queued ones go back to draft.")
    }

    /// Deleting a task whose agent is live also stops it: the runner kills its tmux session.
    public static func deleteStopsAgent(_ task: ClaudioTask) -> Bool {
        !(task.tmuxSession ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && task.status != "done"
    }
}
