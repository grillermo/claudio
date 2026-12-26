import ClaudioCore
import SwiftUI

/// The paragraphs about the user that explainer tasks get, stored on the server. Its own section,
/// away from Models: it is personal text, not a model knob. Shared with the Mac Settings window.
struct ExplainerProfileSection: View {
    @Environment(InboxStore.self) private var store

    private enum Load { case loading, loaded, unsupported, failed(String) }

    @State private var load = Load.loading
    /// The server `saved` and `draft` belong to.
    @State private var loadedFrom: URL?
    @State private var saved = ExplainerSettings()
    @State private var draft = ""
    @State private var dictating = false
    @State private var saving = false
    @State private var message: String?
    @State private var saveError: String?

    private var hasChanges: Bool { ExplainerProfileEdit.hasChanges(draft, from: saved) }

    var body: some View {
        Section {
            switch load {
            case .loading:
                ProgressView()
            case .unsupported:
                Text("This server doesn't support an explainer profile yet. Update claudio-server to set it here.")
                    .font(.caption).foregroundStyle(.secondary)
            case .failed(let error):
                Text(error).font(.caption).foregroundStyle(.red)
                Button("Retry") { Task { await reload() } }
            case .loaded:
                fields
            }
        } header: {
            Text("Explainer Profile")
        } footer: {
            Text("A few paragraphs about you: what you know well and how you like things explained. Only explainer tasks get it.")
        }
        .unsentInput(saving || hasChanges)
        .task(id: store.serverURL) { await appeared() }
        .task(id: store.connected) { await reconnected() }
    }

    @ViewBuilder private var fields: some View {
        TextEditor(text: $draft)
            .frame(minHeight: 160, maxHeight: 320)
            .accessibilityLabel("Explainer profile")
            .dictation($draft, isRecording: $dictating)
            .disabled(saving)
        Button(saving ? "Saving…" : "Save") { Task { await save() } }
            .disabled(saving || dictating || !hasChanges)
        if let saveError {
            Text(saveError).font(.caption).foregroundStyle(.red)
        }
        if let message {
            Text(message).font(.caption).foregroundStyle(.secondary)
        }
    }

    /// Runs again each time the section comes back on screen, where an unsaved draft must survive.
    private func appeared() async {
        if case .loaded = load, loadedFrom == store.serverURL {
            await refresh()
        } else {
            await reload()
        }
    }

    private func reload() async {
        let server = store.serverURL
        load = .loading
        // Another server's profile, or a draft for it, must not be saved to this one.
        saved = ExplainerSettings()
        draft = ""
        message = nil
        saveError = nil
        do {
            let settings = try await store.explainerSettings()
            guard server == store.serverURL else { return }
            guard let settings else {
                load = .unsupported
                return
            }
            saved = settings
            draft = settings.profile
            loadedFrom = server
            load = .loaded
        } catch {
            // Cancelled by leaving the screen: stay .loading, so appeared() loads again.
            guard !Task.isCancelled, server == store.serverURL else { return }
            load = .failed("Couldn't load the explainer profile: \(error.localizedDescription)")
        }
    }

    /// The server may have been updated while the connection was down.
    private func reconnected() async {
        guard store.connected else { return }
        switch load {
        case .loading:
            return
        case .failed, .unsupported:
            // Not cancelled with this task, which would leave "cancelled" as the load error.
            Task { await reload() }
        case .loaded:
            await refresh()
        }
    }

    /// Picks up a profile saved on another device. No event reports one, so this runs when the
    /// section appears and when the connection returns; a failure keeps what is shown.
    private func refresh() async {
        let server = store.serverURL
        let before = saved
        // Not while dictating or saving: both write the draft themselves. After a save meanwhile
        // `saved` differs from `before`, and its answer is the newer one.
        guard let fresh = try? await store.explainerSettings(),
              server == store.serverURL, !saving, !dictating, saved == before, fresh != saved
        else { return }
        draft = ExplainerProfileEdit.following(draft, from: saved, to: fresh)
        saved = fresh
        // Still changed means the edited draft was kept, and differs from the newer profile.
        message = hasChanges
            ? "Changed on another device. Saving replaces it with your text."
            : "Changed on another device."
    }

    private func save() async {
        let server = store.serverURL
        message = nil
        saveError = nil
        saving = true
        defer { saving = false }
        do {
            let answer = try await store.updateExplainerSettings(ExplainerProfileEdit.update(for: draft))
            guard server == store.serverURL else { return }
            saved = answer
            draft = answer.profile
            message = "Saved. The next explainer task uses it."
        } catch {
            guard server == store.serverURL else { return }
            saveError = "Couldn't save: \(error.localizedDescription)"
        }
    }
}
