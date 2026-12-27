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
    private var throttle = NewTaskDraft.Throttle()
    private var flushTask: Task<Void, Never>?

    /// The saved draft, or "" when there is none.
    func restore() -> String {
        NewTaskDraft.restore(from: UserDefaults.standard)
    }

    /// Notes `text` as the latest to save; schedules a flush after `NewTaskDraft.throttle` only
    /// when none is already pending (a burst of updates shares one timer).
    func note(_ text: String) {
        guard throttle.note(text) else { return }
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
        guard let text = throttle.takePending() else { return }
        NewTaskDraft.write(text, to: UserDefaults.standard)
    }

    /// The task was created, or the user cancelled: forgets the draft and any pending write, so
    /// a flush already scheduled can't bring it back.
    func clear() {
        flushTask?.cancel()
        flushTask = nil
        throttle.cancelPending()
        NewTaskDraft.clear(in: UserDefaults.standard)
    }
}
