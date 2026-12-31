#if os(macOS)
import SwiftUI
import ClaudioCore

/// Shared macOS launcher for opening a task's tmux session in Herdr.
enum HerdrOpener {
    static let alertTitle = "Can't open Herdr"

    /// Opens a Herdr tab for `task` and returns a user-facing error message on failure,
    /// or `nil` on success (or when `task` has no runner machine / tmux session).
    static func open(_ task: ClaudioTask) -> String? {
        guard let command = HerdrLink.attachCommand(for: task) else { return nil }
        let cwd = HerdrLink.cwd(machine: task.runnerMachine, worktreePath: task.worktreePath)
        do {
            try HerdrCLI.openTab(label: task.app, cwd: cwd, command: command)
            return nil
        } catch {
            return error.localizedDescription
        }
    }
}

/// "Open in Herdr": creates a new tab in Herdr, the user's terminal emulator, and types the
/// task's tmux attach command into it directly. Replaces "Open in VVTerm" on the Mac build,
/// since VVTerm has no Mac app. Renders nothing for a task without a runner machine and tmux
/// session.
struct OpenInHerdrButton: View {
    var task: ClaudioTask

    @State private var problem: String?

    var body: some View {
        if HerdrLink.canOpen(for: task) {
            Button {
                problem = HerdrOpener.open(task)
            } label: {
                Label("Open in Herdr", systemImage: "terminal")
            }
            .alert(
                HerdrOpener.alertTitle,
                isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })
            ) {
                Button("OK", role: .cancel) {}
            } message: {
                Text(problem ?? "")
            }
        }
    }
}
#endif
