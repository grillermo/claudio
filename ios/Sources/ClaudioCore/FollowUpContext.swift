import Foundation

/// Composes the prompt for a follow-up task so the orchestrator and runner receive context
/// about the completed task that came before it, while keeping the user's text first so any
/// title derived from the prompt stays meaningful.
public enum FollowUpContext {
    public static let maxSummaryCharacters = 3000
    public static let maxPromptCharacters = 1500
    public static let truncationMarker = "… [truncated]"

    /// Whether a task offers "Add follow-up task": only a done task does.
    public static func offersFollowUp(for task: ClaudioTask) -> Bool {
        task.status == "done"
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

    /// Formats the context block describing `task`.
    public static func contextBlock(from task: ClaudioTask) -> String {
        let trimmedTitle = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let displayTitle = trimmedTitle.isEmpty ? "Task #\(task.id)" : trimmedTitle

        let meta: String
        if let branch = task.branch?.trimmingCharacters(in: .whitespacesAndNewlines), !branch.isEmpty {
            meta = "app \(task.app), branch \(branch)"
        } else {
            meta = "app \(task.app)"
        }

        var sections: [String] = [
            "Follow-up to task #\(task.id) \"\(displayTitle)\" (\(meta))"
        ]

        if let rawSummary = task.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !rawSummary.isEmpty {
            let summary = truncate(rawSummary, maxCharacters: maxSummaryCharacters)
            sections.append("Previous task summary:\n\(summary)")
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
