#if os(macOS)
import SwiftUI
import ClaudioCore

/// "Copy attach command": next to Open in VVTerm on the Mac, so the user can paste
/// `tmux attach -t '<session>'` into any terminal (the Shortcut only reaches VVTerm).
/// Renders nothing for a task without a tmux session.
struct CopyAttachCommandButton: View {
    var task: ClaudioTask

    var body: some View {
        if let session = task.tmuxSession?.trimmingCharacters(in: .whitespacesAndNewlines), !session.isEmpty {
            Button {
                Pasteboard.copy(VVTermLink.attachCommand(session: session))
            } label: {
                Label("Copy attach command", systemImage: "doc.on.doc")
            }
        }
    }
}
#endif
