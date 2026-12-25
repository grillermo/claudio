import ClaudioCore
import Observation
import SwiftUI

/// Coordinates Cmd+Return across all `.dictation()` fields on one screen so the shortcut is
/// registered once, finishes every recording mic before sending, and never fires twice.
@MainActor @Observable
final class DictationSubmitCoordinator {
    struct Handler {
        var canSendNow: () -> Bool
        var canSendAfterDictation: () -> Bool
        var isSending: () -> Bool
        var send: () -> Void
    }

    private struct Entry {
        var phase: DictationMicPhase
        var finish: () async -> Bool
    }

    private var entries: [UUID: Entry] = [:]
    private(set) var isFinishingToSend = false
    /// Updated on each render by `.dictationSubmit(...)`; ignored by Observation so updating it
    /// in `body` never triggers a redraw loop.
    @ObservationIgnored var handler: Handler?

    func register(_ id: UUID, phase: DictationMicPhase, finish: @escaping () async -> Bool) {
        entries[id] = Entry(phase: phase, finish: finish)
    }

    func setPhase(_ phase: DictationMicPhase, for id: UUID) {
        entries[id]?.phase = phase
    }

    func unregister(_ id: UUID) {
        entries.removeValue(forKey: id)
    }

    func currentAction(canSend: Bool, isSending: Bool) -> DictationSubmitAction {
        DictationSubmit.action(
            micPhases: entries.values.map(\.phase),
            canSend: canSend,
            isSending: isSending,
            isFinishingToSend: isFinishingToSend
        )
    }

    /// Handles Cmd+Return. Returns `true` when the key was acted on.
    @discardableResult
    func trigger() -> Bool {
        guard let handler else { return false }
        switch currentAction(canSend: handler.canSendNow(), isSending: handler.isSending()) {
        case .ignore:
            return false
        case .sendNow:
            handler.send()
            return true
        case .finishThenSend:
            isFinishingToSend = true
            let active = entries.values.filter { $0.phase.needsFinish }
            Task { @MainActor in
                defer { isFinishingToSend = false }
                let tasks = active.map { entry in
                    Task { @MainActor in await entry.finish() }
                }
                var results: [Bool] = []
                results.reserveCapacity(tasks.count)
                for task in tasks {
                    results.append(await task.value)
                }
                guard let latest = self.handler else { return }
                if DictationSubmit.shouldSendAfterFinish(
                    results: results,
                    canSend: latest.canSendAfterDictation(),
                    isSending: latest.isSending()
                ) {
                    latest.send()
                }
            }
            return true
        }
    }
}

/// A small mic for a text field: tap to record, tap again to stop. What is said is written into
/// the field live, after the text it held when recording started; `isRecording` is true from
/// the tap until the last words are in, so the field can be read-only meanwhile.
struct MicButton: View {
    @Binding var text: String
    @Binding var isRecording: Bool

    @Environment(InboxStore.self) private var store
    @Environment(DictationSubmitCoordinator.self) private var submitCoordinator: DictationSubmitCoordinator?
    @State private var dictation = LiveDictation()
    @State private var phase: DictationMicPhase = .idle
    @State private var error: String?
    @State private var micID = UUID()
    @State private var finishTask: Task<Bool, Never>?
    @State private var cancelled = false

    var body: some View {
        Button(action: tap) {
            switch phase {
            case .idle:
                Image(systemName: "mic")
            case .recording:
                Image(systemName: "stop.circle.fill").foregroundStyle(.red).symbolEffect(.pulse)
            case .starting, .finishing:
                ProgressView().controlSize(.small)
            }
        }
        .buttonStyle(.borderless)
        .disabled(phase == .starting || phase == .finishing)
        .accessibilityLabel(phase == .recording ? "Stop dictation" : "Dictate")
        .alert("Dictation", isPresented: Binding(get: { error != nil }, set: { if !$0 { error = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(error ?? "")
        }
        .onAppear {
            cancelled = false
            submitCoordinator?.register(micID, phase: phase, finish: finishDictation)
        }
        .onDisappear {
            cancelled = true
            dictation.cancel()
            setPhase(.idle)
            isRecording = false
            submitCoordinator?.unregister(micID)
        }
    }

    private func setPhase(_ next: DictationMicPhase) {
        phase = next
        submitCoordinator?.setPhase(next, for: micID)
    }

    private func tap() {
        switch phase {
        case .idle:
            cancelled = false
            setPhase(.starting)
            isRecording = true
            Task {
                do {
                    try await dictation.start(into: $text) { await store.appFolders() }
                    guard !cancelled else {
                        dictation.cancel()
                        setPhase(.idle)
                        isRecording = false
                        return
                    }
                    setPhase(.recording)
                } catch {
                    setPhase(.idle)
                    isRecording = false
                    if !cancelled { self.error = error.localizedDescription }
                }
            }
        case .recording:
            Task { _ = await finishDictation() }
        case .starting, .finishing:
            break
        }
    }

    /// Stops recording (or awaits an in-flight stop), writes the final words into `text`, and
    /// returns whether dictation finished without error.
    @MainActor
    private func finishDictation() async -> Bool {
        if let existing = finishTask {
            return await existing.value
        }
        guard phase == .recording else { return true }
        setPhase(.finishing)
        let task = Task<Bool, Never> { @MainActor in
            defer {
                finishTask = nil
                setPhase(.idle)
                isRecording = false
            }
            do {
                let finished = try await dictation.finish()
                guard !cancelled else { return false }
                text = finished
                return true
            } catch {
                if !cancelled { self.error = error.localizedDescription }
                return false
            }
        }
        finishTask = task
        return await task.value
    }
}

extension View {
    /// Puts a MicButton at the trailing edge of a text field, writing into `text`. The field is
    /// read-only while the mic records. Pass `isRecording` to know when that is: it is true from
    /// the tap on the mic until the last words are in `text`.
    func dictation(_ text: Binding<String>, isRecording: Binding<Bool>? = nil) -> some View {
        modifier(DictationField(text: text, sharedRecording: isRecording))
    }

    /// Gives a screen with `.dictation()` fields one shared Cmd+Return shortcut: if any mic is
    /// recording or finishing, it finishes every active mic first, waits for the last words, and
    /// then sends if still allowed; otherwise it sends immediately when `canSendNow` is true.
    func dictationSubmit(
        label: String = "Send",
        canSendNow: Bool,
        canSendAfterDictation: @escaping () -> Bool,
        isSending: @escaping () -> Bool,
        send: @escaping () -> Void
    ) -> some View {
        modifier(DictationSubmitModifier(
            label: label,
            canSendNow: canSendNow,
            canSendAfterDictation: canSendAfterDictation,
            isSending: isSending,
            send: send
        ))
    }

    /// Convenience when the sendability rule is the same whether or not a mic just finished.
    func dictationSubmit(
        label: String = "Send",
        canSend: @escaping () -> Bool,
        isSending: @escaping () -> Bool,
        send: @escaping () -> Void
    ) -> some View {
        dictationSubmit(
            label: label,
            canSendNow: canSend(),
            canSendAfterDictation: canSend,
            isSending: isSending,
            send: send
        )
    }
}

private struct DictationField: ViewModifier {
    @Binding var text: String
    /// The caller's flag, used instead of `ownRecording` when given.
    var sharedRecording: Binding<Bool>?
    @Environment(DictationSubmitCoordinator.self) private var submitCoordinator: DictationSubmitCoordinator?
    @State private var ownRecording = false

    func body(content: Content) -> some View {
        let isRecording = sharedRecording ?? $ownRecording
        HStack(alignment: .firstTextBaseline) {
            content
                .disabled(isRecording.wrappedValue)
                // A focused multiline field can swallow Cmd+Return before the screen's shortcut
                // button sees it; route through the shared coordinator so it fires once.
                .onKeyPress(.return, phases: .down) { press in
                    guard press.modifiers.contains(.command), let submitCoordinator else { return .ignored }
                    return submitCoordinator.trigger() ? .handled : .ignored
                }
            MicButton(text: $text, isRecording: isRecording)
        }
    }
}

private struct DictationSubmitModifier: ViewModifier {
    var label: String
    var canSendNow: Bool
    var canSendAfterDictation: () -> Bool
    var isSending: () -> Bool
    var send: () -> Void

    @State private var coordinator = DictationSubmitCoordinator()

    func body(content: Content) -> some View {
        coordinator.handler = DictationSubmitCoordinator.Handler(
            canSendNow: { canSendNow },
            canSendAfterDictation: canSendAfterDictation,
            isSending: isSending,
            send: send
        )
        let action = coordinator.currentAction(canSend: canSendNow, isSending: isSending())
        return content
            .environment(coordinator)
            .background {
                Button(label) { coordinator.trigger() }
                    .keyboardShortcut(.return, modifiers: .command)
                    .disabled(action == .ignore)
                    .opacity(0)
                    .frame(width: 0, height: 0)
                    .accessibilityHidden(true)
            }
    }
}
