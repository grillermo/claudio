import Foundation

extension ClaudioTask {
    /// True while the task can still be resumed: any status but done and cancelled
    /// (draft, queued, on_hold, running, completing, needs_review).
    public var isUnfinished: Bool {
        status != "done" && status != "cancelled"
    }

    /// The tmux session name to show on an unfinished task in lists, so the user can
    /// resume it; nil for finished tasks and tasks with no session yet.
    public var resumeSessionLabel: String? {
        guard isUnfinished,
              let session = tmuxSession?.trimmingCharacters(in: .whitespacesAndNewlines),
              !session.isEmpty
        else { return nil }
        return session
    }
}
