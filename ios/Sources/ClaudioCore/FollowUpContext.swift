import Foundation

/// The dependency edge a follow-up task gets: it waits on `depId` (the original task).
public struct FollowUpEdge: Codable, Equatable, Sendable {
    public var depKind: String
    public var depId: Int64
    public var reason: String

    public init(depKind: String = "task", depId: Int64, reason: String) {
        self.depKind = depKind
        self.depId = depId
        self.reason = reason
    }
}

/// Composes the prompt for a follow-up task so the orchestrator and runner receive context
/// about the task that came before it, while keeping the user's text first so any title
/// derived from the prompt stays meaningful. Every follow-up also gets a dependency edge from
/// the original, so the graph always connects the two: a follow-up to a task that is not done
/// yet waits until it completes, and one to a done task is ready at once (a done dependency is
/// already satisfied).
public enum FollowUpContext {
    public static let maxSummaryCharacters = 3000
    public static let maxPromptCharacters = 1500
    public static let truncationMarker = "… [truncated]"
    public static let summaryNotAvailable = "summary not available yet"

    /// Whether a task in `status` offers "Follow-up task": every status but cancelled.
    public static func offersFollowUp(status: String) -> Bool {
        status != "cancelled"
    }

    public static func offersFollowUp(for task: ClaudioTask) -> Bool {
        offersFollowUp(status: task.status)
    }

    /// Whether a follow-up to a task in `status` gets an edge from it: always, for every status
    /// that offers a follow-up, so the follow-up is connected to its originator on the graph.
    public static func needsDependencyEdge(originalStatus status: String) -> Bool {
        offersFollowUp(status: status)
    }

    /// The reason stored on the follow-up's dependency edge.
    public static func dependencyReason(originalID id: Int64) -> String {
        "Follow-up to task #\(id)"
    }

    /// Whether `edge` is the one a follow-up got from its originator, judged by its reason.
    public static func isFollowUpEdge(_ edge: GraphEdge) -> Bool {
        edge.fromKind == "task" && edge.toKind == "task"
            && edge.reason == dependencyReason(originalID: edge.fromId)
    }

    /// The edge the follow-up to `original` gets, or nil when the original offers no follow-up.
    public static func dependencyEdge(for original: ClaudioTask) -> FollowUpEdge? {
        guard needsDependencyEdge(originalStatus: original.status) else { return nil }
        return FollowUpEdge(depId: original.id, reason: dependencyReason(originalID: original.id))
    }

    /// The short notice shown when the follow-up was created but its edge could not be added.
    public static func edgeFailedNotice(originalID id: Int64) -> String {
        "Follow-up created, but it could not be linked to task #\(id)."
    }

    /// Builds the full prompt for a follow-up task: the user's text first (if non-empty),
    /// followed by a context block with the previous task's metadata, summary (if present),
    /// and original prompt (if present).
    public static func compose(userText: String, from task: ClaudioTask) -> String {
        let trimmedUser = userText.trimmingCharacters(in: .whitespacesAndNewlines)
        let block = contextBlock(from: task)
        if trimmedUser.isEmpty {
            return block
        }
        return "\(trimmedUser)\n\n\(block)"
    }

    /// Formats the context block describing `task`. A task that is not done also shows its
    /// status, and says its summary is not available yet when it has none.
    public static func contextBlock(from task: ClaudioTask) -> String {
        let done = task.status == "done"
        let trimmedTitle = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let displayTitle = trimmedTitle.isEmpty ? "Task #\(task.id)" : trimmedTitle

        var meta = "app \(task.app)"
        if let branch = task.branch?.trimmingCharacters(in: .whitespacesAndNewlines), !branch.isEmpty {
            meta += ", branch \(branch)"
        }
        if !done {
            meta += ", status \(task.status)"
        }

        var sections: [String] = [
            "Follow-up to task #\(task.id) \"\(displayTitle)\" (\(meta))"
        ]

        if let rawSummary = task.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !rawSummary.isEmpty {
            let summary = truncate(rawSummary, maxCharacters: maxSummaryCharacters)
            sections.append("Previous task summary:\n\(summary)")
        } else if !done {
            sections.append("Previous task summary:\n\(summaryNotAvailable)")
        }

        let rawPrompt = task.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        if !rawPrompt.isEmpty {
            let prompt = truncate(rawPrompt, maxCharacters: maxPromptCharacters)
            sections.append("Original task prompt:\n\(prompt)")
        }

        return sections.joined(separator: "\n\n")
    }

    /// Trims whitespace and caps `text` at `maxCharacters`, appending `truncationMarker` when cut.
    public static func truncate(_ text: String, maxCharacters: Int) -> String {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard maxCharacters > 0, trimmed.count > maxCharacters else { return trimmed }
        return String(trimmed.prefix(maxCharacters)) + truncationMarker
    }
}
