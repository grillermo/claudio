import Foundation

/// A task that has at least one open question, with those questions (oldest first).
public struct InboxTaskGroup: Identifiable, Hashable, Sendable {
    public var taskId: Int64
    /// The task as GET /api/tasks returned it; nil when it is not in that list
    /// (cancelled tasks are left out of it, or the list has not loaded yet).
    public var task: ClaudioTask?
    public var questions: [Question]

    public var id: Int64 { taskId }

    public init(taskId: Int64, task: ClaudioTask?, questions: [Question]) {
        self.taskId = taskId
        self.task = task
        self.questions = questions
    }

    /// The task's title, or "Task #id" when the task or its title is missing.
    public var title: String {
        if let t = task?.title, !t.isEmpty { return t }
        return "Task #\(taskId)"
    }

    /// The task's app, falling back to the app of its first question.
    public var app: String { task?.app ?? questions.first?.app ?? "" }
}

/// The Open tab's two sections: tasks with open questions, then questions with no task.
public struct InboxSections: Hashable, Sendable {
    public var taskGroups: [InboxTaskGroup]
    public var taskless: [Question]

    public init(taskGroups: [InboxTaskGroup], taskless: [Question]) {
        self.taskGroups = taskGroups
        self.taskless = taskless
    }

    public var isEmpty: Bool { taskGroups.isEmpty && taskless.isEmpty }

    /// Groups the open questions by task_id. Answered questions are dropped, so a task with
    /// no open question gets no group. Groups are ordered by their oldest open question, and
    /// questions inside each group and in the taskless list by id.
    public static func group(open: [Question], tasks: [ClaudioTask]) -> InboxSections {
        let byId = Dictionary(tasks.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
        var buckets: [Int64: [Question]] = [:]
        var taskless: [Question] = []
        for q in open where q.isOpen {
            if let tid = q.taskId {
                buckets[tid, default: []].append(q)
            } else {
                taskless.append(q)
            }
        }
        let groups = buckets.map { tid, qs in
            InboxTaskGroup(taskId: tid, task: byId[tid], questions: qs.sorted { $0.id < $1.id })
        }
        .sorted { ($0.questions.first?.id ?? 0) < ($1.questions.first?.id ?? 0) }
        return InboxSections(taskGroups: groups, taskless: taskless.sorted { $0.id < $1.id })
    }
}

/// Where a tap or a push notification lands in the Open tab's navigation stack.
public enum InboxRoute: Hashable, Sendable {
    case task(Int64)
    case question(Question)

    /// The path that opens a question: through its task's screen when it has a task.
    public static func path(to question: Question) -> [InboxRoute] {
        if let tid = question.taskId, question.isOpen {
            return [.task(tid), .question(question)]
        }
        return [.question(question)]
    }
}
