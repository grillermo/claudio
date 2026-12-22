import Foundation

/// Pure decisions behind tap-to-copy on the task details screen: tapping a read-only value
/// puts its text on the clipboard.
public enum CopyOnTap {
    /// A value shown on the task details screen.
    public enum Field: Hashable, Sendable, CaseIterable {
        case title, prompt, summary, status, app, kind, time, orchestratorError, error
        case runner, branch, worktree, plan, tmux
    }

    /// Values that stand for "nothing here" and are not worth copying.
    public static let placeholders: Set<String> = ["-", "–", "—", "…", "...", "n/a", "N/A"]

    /// The text to copy for a value: trimmed, or nil when it is empty or a placeholder.
    public static func text(for value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines),
              !trimmed.isEmpty, !placeholders.contains(trimmed) else { return nil }
        return trimmed
    }

    /// Whether tapping a field copies it. The title and prompt are text fields while the task
    /// is editable, and tapping those must focus them, so they copy only when read-only.
    public static func isCopyable(_ field: Field, editable: Bool) -> Bool {
        switch field {
        case .title, .prompt: !editable
        default: true
        }
    }

    /// The text to copy for a field, or nil when the tap should not copy.
    public static func text(for value: String?, field: Field, editable: Bool) -> String? {
        isCopyable(field, editable: editable) ? text(for: value) : nil
    }

    /// A time row copies the full date (the row shows it relative, which goes stale), as
    /// ISO 8601 in the given time zone, e.g. "2026-12-22T15:03:43-06:00".
    public static func text(for date: Date, timeZone: TimeZone = .current) -> String {
        let formatter = ISO8601DateFormatter()
        formatter.timeZone = timeZone
        return formatter.string(from: date)
    }

    /// The runtime row field a CopyOnTap field corresponds to.
    public static func field(for row: TaskDetailsRow.Field) -> Field {
        switch row {
        case .runner: .runner
        case .branch: .branch
        case .worktree: .worktree
        case .plan: .plan
        case .tmux: .tmux
        }
    }
}
