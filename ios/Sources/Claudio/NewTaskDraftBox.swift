import ClaudioCore
import Foundation

/// `NewTaskDraft` in `UserDefaults.standard`: throttles writes so a burst of dictation updates
/// costs one write every `NewTaskDraft.throttle`, not one per update, and the crash/freeze case
/// never depends on a graceful callback (`flush` is also called when the app leaves the
/// foreground and when the sheet disappears, but the throttled write has usually already landed
/// by then). Held by `VoiceTaskSheet` as a `@State` reference so noting text only mutates this
/// instance, never the view's own state, and so it draws no extra render.
@MainActor
final class NewTaskDraftBox {
    enum Target: Equatable {
        case newTask
        case projectFeedback(Int64)
    }

    private let target: Target?
    private var throttle = NewTaskDraft.Throttle()
    private var flushTask: Task<Void, Never>?

    init(origin: NewTaskOrigin? = nil) {
        switch origin {
        case nil:
            target = .newTask
        case .projectFeedback(let project):
            target = .projectFeedback(project.id)
        case .followUp:
            target = nil
        }
    }

    /// The saved draft, or "" when there is none (or drafts don't apply to this origin).
    func restore() -> String {
        switch target {
        case .newTask:
            NewTaskDraft.restore(from: UserDefaults.standard)
        case .projectFeedback(let projectID):
            ProjectFeedbackDraft.restore(for: projectID, from: UserDefaults.standard)
        case nil:
            ""
        }
    }

    /// The draft's images; only a plain New Task keeps any.
    func restoreImages() -> [AttachedTaskImage] {
        guard target == .newTask else { return [] }
        return NewTaskDraft.restoreImages(from: UserDefaults.standard, files: .app)
    }

    func saveImages(_ images: [AttachedTaskImage]) throws {
        guard target == .newTask else { return }
        try NewTaskDraft.writeImages(images, to: UserDefaults.standard, files: .app)
    }

    /// Notes `text` as the latest to save; schedules a flush after `NewTaskDraft.throttle` only
    /// when none is already pending (a burst of updates shares one timer).
    func note(_ text: String) {
        guard target != nil, throttle.note(text) else { return }
        flushTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: NewTaskDraft.throttle)
            guard !Task.isCancelled else { return }
            self?.flush()
        }
    }

    /// Writes whatever is pending right now, synchronously.
    func flush() {
        flushTask?.cancel()
        flushTask = nil
        guard let target, let text = throttle.takePending() else { return }
        switch target {
        case .newTask:
            NewTaskDraft.write(text, to: UserDefaults.standard)
        case .projectFeedback(let projectID):
            ProjectFeedbackDraft.write(text, for: projectID, to: UserDefaults.standard)
        }
    }

    /// The send was queued, or the user cancelled: forgets the draft and any pending write, so
    /// a flush already scheduled can't bring it back.
    func clear() {
        flushTask?.cancel()
        flushTask = nil
        throttle.cancelPending()
        guard let target else { return }
        switch target {
        case .newTask:
            NewTaskDraft.clear(in: UserDefaults.standard)
            NewTaskDraft.clearImages(in: UserDefaults.standard, files: .app)
        case .projectFeedback(let projectID):
            ProjectFeedbackDraft.clear(for: projectID, in: UserDefaults.standard)
        }
    }
}
