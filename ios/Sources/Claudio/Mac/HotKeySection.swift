#if os(macOS)
import ClaudioCore
import SwiftUI

/// Settings › New Task hotkey: the system-wide shortcut that opens the floating New Task panel
/// (NewTaskPanel). Typed as text ("ctrl+opt+space" or "⌃⌥Space"); Return applies it.
struct HotKeySection: View {
    @AppStorage(HotKeySpec.storageKey) private var stored = HotKeySpec.defaultStored
    @State private var draft = ""
    @State private var problem: String?

    var body: some View {
        Section {
            TextField("Shortcut", text: $draft, prompt: Text(HotKeySpec.defaultStored))
                .autocorrectionDisabled()
                .onSubmit(apply)
            if let spec = HotKeySpec(parsing: stored) {
                LabeledContent("Current", value: spec.display)
            }
            if let problem {
                Text(problem).font(.caption).foregroundStyle(.red)
            }
        } header: {
            Text("New Task hotkey")
        } footer: {
            Text("Opens New Task over any app. Modifiers (ctrl, opt, shift, cmd) and one key, then Return.")
        }
        .onAppear { draft = stored }
    }

    private func apply() {
        guard let spec = HotKeySpec(parsing: draft) else {
            problem = "Use modifiers and one key, for example ctrl+opt+space."
            return
        }
        guard GlobalHotKey.shared.register(spec) else {
            problem = "Another app already uses \(spec.display)."
            return
        }
        problem = nil
        stored = spec.stored
        draft = spec.stored
    }
}
#endif
