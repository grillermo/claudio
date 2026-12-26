#if os(macOS)
import SwiftUI
import ClaudioCore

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
                open()
            } label: {
                Label("Open in Herdr", systemImage: "terminal")
            }
            .alert(
                "Can't open Herdr",
                isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })
            ) {
                Button("OK", role: .cancel) {}
            } message: {
                Text(problem ?? "")
            }
        }
    }

    private func open() {
        guard let command = HerdrLink.attachCommand(for: task) else { return }
        let cwd = HerdrLink.cwd(machine: task.runnerMachine, worktreePath: task.worktreePath)
        do {
            try HerdrCLI.openTab(label: task.app, cwd: cwd, command: command)
        } catch {
            problem = error.localizedDescription
        }
    }
}
#endif
