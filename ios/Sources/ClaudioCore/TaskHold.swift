import Foundation

/// The rules for holding a draft or queued task while the user edits it in the app
/// (POST /api/tasks/{id}/hold and /release, model.TaskStatusOnHold on the server).
public enum TaskHold {
    /// The status the server gives a held task.
    public static let onHoldStatus = "on_hold"

    /// How often the edit screen repeats the hold call while editing. The server's lease is
    /// 10 minutes (model.DefaultHoldLease), so a missed beat or two does not drop the hold.
    public static let heartbeatInterval: TimeInterval = 3 * 60

    /// The pill shown on a held task.
    public static let pillText = "On hold while you edit"

    /// The notice shown when the hold is refused because the task already started.
    public static let alreadyStartedNotice = "This task already started, so it can no longer be edited."

    /// Only a task that has not started can be held: draft or queued. A task already on hold
    /// can be held again, which only refreshes its lease.
    public static func canHold(status: String) -> Bool {
        status == "draft" || status == "queued" || status == onHoldStatus
    }

    /// The status the task had before the hold (what a release restores): its prev_status
    /// while on hold, else its status. A held task with no prev_status reads as a draft.
    public static func effectiveStatus(of task: ClaudioTask) -> String {
        guard task.status == onHoldStatus else { return task.status }
        let prev = task.prevStatus?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return prev.isEmpty ? "draft" : prev
    }

    /// True when the hold call failed because the task already started (HTTP 409).
    public static func isAlreadyStarted(httpStatus: Int?) -> Bool {
        httpStatus == 409
    }
}

/// Labels for task statuses shown in pills and lists.
public enum TaskStatusText {
    /// The short label of a status: underscores read as spaces ("needs review", "on hold").
    public static func label(_ status: String) -> String {
        status.replacingOccurrences(of: "_", with: " ")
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

    /// True when the server says so (needs_approval). The server leaves the field out when
    /// false, and an older server never sends it, so without it a draft (or a held draft) that
    /// no orchestrator pass is waiting on counts: the server always reports those as needing
    /// approval, so the fallback never contradicts it.
    public static func isNeeded(_ task: ClaudioTask) -> Bool {
        if task.needsApproval == true { return true }
        return TaskHold.effectiveStatus(of: task) == "draft" && !task.orchestratorNeeded
    }
}
