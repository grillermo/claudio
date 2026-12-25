import Foundation

/// The mechanics of holding a task while the user edits it, or has it open before it is placed. The server decides
/// who may hold (the task's `holdable` flag) and which trigger fires (hold, release).
public enum TaskHold {
    /// The status the server gives a held task.
    public static let onHoldStatus = "on_hold"

    /// How often the details screen repeats the hold call while it holds. The server's lease is
    /// 10 minutes (model.DefaultHoldLease), so a missed beat or two does not drop the hold.
    public static let heartbeatInterval: TimeInterval = 3 * 60

    /// How long after the last input an editor still holds its task (see isNeeded). A cursor left in a
    /// field must not keep a queued task from running; the next keystroke holds it again.
    public static let idleLimit: TimeInterval = 10 * 60

    /// Whether having the task's details open is enough to hold it: while a draft waits for its
    /// orchestrator pass, so that the pass does not take the task under the reader. Unlike "Not
    /// placed yet", this includes a new task that already has a project, as a follow-up does.
    public static func appliesWhileOpen(_ task: ClaudioTask?) -> Bool {
        task.map { $0.orchestratorNeeded && $0.displayStatus == "draft" } ?? false
    }

    /// Whether an open details screen keeps its hold. With `whileOpen` (appliesWhileOpen) it does
    /// for as long as it is in the foreground, however idle the user is. Otherwise, and in the
    /// background, it does while the user types or dictates, and after that while it has unsaved
    /// text, until the user has been idle for `idleLimit`. Focus alone is not enough to protect:
    /// dictation, hiding the window and leaving the app all take it away.
    public static func isNeeded(
        whileOpen: Bool, inForeground: Bool, focused: Bool, dictating: Bool, unsaved: Bool, idle: TimeInterval
    ) -> Bool {
        (whileOpen && inForeground) || ((focused || dictating || unsaved) && idle < idleLimit)
    }

    /// The pill shown on a held task.
    public static let pillText = "On hold while you edit"

}

/// Labels for task statuses shown in pills and lists.
public enum TaskStatusText {
    /// A status or a trigger as text: underscores read as spaces, first letter capitalized
    /// ("Needs review", "Move to draft").
    public static func label(_ name: String) -> String {
        let words = name.replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }

    /// The pill text on the task details screen: the long hold notice for a held task.
    public static func detailsPill(_ status: String) -> String {
        status == TaskHold.onHoldStatus ? TaskHold.pillText : label(status)
    }
}

/// Whether a task waits on the user's approval to run (model.Task.AwaitsApproval on the
/// server): a draft the orchestrator placed in a project the user has not approved, or one
/// whose orchestrator pass failed. Rows in the Inbox's Next segment tag it "Needs approval".
public enum TaskApproval {
    /// The tag shown on a task that needs approval.
    public static let tagText = "Needs approval"

    /// True when the server says so (needs_approval); an absent field reads as false.
    public static func isNeeded(_ task: ClaudioTask) -> Bool {
        task.needsApproval
    }
}
