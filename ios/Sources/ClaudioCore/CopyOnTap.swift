import Foundation

/// Pure decisions behind tap-to-copy on the task details screen: tapping a read-only value
/// puts its text on the clipboard.
public enum CopyOnTap {
    /// A value shown on the task details screen.
    public enum Field: Hashable, Sendable, CaseIterable {
        case title, prompt, summary, status, app, kind, time, orchestratorError, error
        case runner, model, account, worktree, plan, tmux
    }

    /// Values that stand for "nothing here" and are not worth copying.
    public static let placeholders: Set<String> = ["-", "–", "—", "…", "...", "n/a", "N/A", TaskDetails.unknownModel]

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
        case .model: .model
        case .account: .account
        case .worktree: .worktree
        case .plan: .plan
        case .tmux: .tmux
        }
    }
}

extension CopyOnTap {
    /// How long a tap on text with links waits before copying, so a link opened by the same
    /// tap (whichever handler fires first) can cancel the copy.
    public static let linkTapSettleDelay: TimeInterval = 0.3

    /// Whether a tap at `tappedAt` should copy, given when a link was last opened: a link
    /// opened within twice `linkTapSettleDelay` either side of the tap was that tap, so no copy.
    public static func shouldCopy(tappedAt: Date, lastLinkOpenedAt: Date?) -> Bool {
        guard let lastLinkOpenedAt else { return true }
        return abs(tappedAt.timeIntervalSince(lastLinkOpenedAt)) > linkTapSettleDelay * 2
    }
}
