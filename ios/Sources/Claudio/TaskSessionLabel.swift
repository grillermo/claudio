import SwiftUI
import ClaudioCore
#if os(iOS)
import UIKit
#endif

/// Copies a task's tmux session name to the clipboard.
func copySessionName(_ session: String) {
    #if os(iOS)
    UIPasteboard.general.string = session
    #endif
}

/// An unfinished task's tmux session name, as small secondary monospaced text, so the
/// user can resume it. Renders nothing for done or cancelled tasks and tasks with no
/// session. `selectable` turns on text selection (off inside tappable rows and cards).
struct TaskSessionLabel: View {
    var task: ClaudioTask
    var selectable: Bool = false

    var body: some View {
        if let session = task.resumeSessionLabel {
            let label = Label(session, systemImage: "terminal")
                .font(.caption2.monospaced())
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .truncationMode(.middle)
                .accessibilityLabel("tmux session \(session)")
            if selectable {
                label.textSelection(.enabled)
            } else {
                label
            }
        }
    }
}

/// A "Copy Session Name" context-menu button for an unfinished task with a session.
struct CopySessionMenuItem: View {
    var task: ClaudioTask

    var body: some View {
        if let session = task.resumeSessionLabel {
            Button {
                copySessionName(session)
            } label: {
                Label("Copy Session Name", systemImage: "doc.on.doc")
            }
        }
    }
}
