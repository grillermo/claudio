#if os(iOS)
import SwiftUI
import ClaudioCore
import UIKit

/// Shared iOS launcher for opening a task's tmux session in VVTerm via the Shortcuts app.
enum VVTermOpener {
    static let alertTitle = "Can't open VVTerm"

    @MainActor
    static func open(
        _ url: URL,
        using openURL: OpenURLAction,
        onProblem: @escaping @MainActor (String) -> Void
    ) {
        guard UIApplication.shared.canOpenURL(VVTermLink.appProbeURL) else {
            onProblem("VVTerm isn't installed on this device. Install VVTerm to open the task's tmux session.")
            return
        }
        openURL(url) { accepted in
            if !accepted {
                onProblem("Couldn't run the \"\(VVTermLink.shortcutName)\" Shortcut. Check that the Shortcuts app is installed and the Shortcut exists.")
            }
        }
    }

    @MainActor
    @discardableResult
    static func open(
        _ task: ClaudioTask,
        using openURL: OpenURLAction,
        onProblem: @escaping @MainActor (String) -> Void
    ) -> Bool {
        guard let url = VVTermLink.url(for: task) else { return false }
        open(url, using: openURL, onProblem: onProblem)
        return true
    }
}

/// "Open in VVTerm": runs the Shortcut that opens the task's tmux session on its
/// runner machine in VVTerm. Renders nothing for a task without a runner machine
/// and tmux session. iOS only: VVTerm has no Mac app, so the Mac build shows
/// OpenInHerdrButton instead.
struct OpenInVVTermButton: View {
    var task: ClaudioTask

    @Environment(\.openURL) private var openURL
    @State private var problem: String?

    var body: some View {
        if let url = VVTermLink.url(for: task) {
            Button {
                VVTermOpener.open(url, using: openURL) { problem = $0 }
            } label: {
                Label("Open in VVTerm", systemImage: "terminal")
            }
            .alert(
                VVTermOpener.alertTitle,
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
