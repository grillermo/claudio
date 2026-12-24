import SwiftUI
import ClaudioCore
#if os(iOS)
import UIKit
#endif

/// "Open in VVTerm": runs the Shortcut that opens the task's tmux session on its
/// runner machine in VVTerm. Renders nothing for a task without a runner machine
/// and tmux session. On the Mac it also offers to copy the attach command.
struct OpenInVVTermButton: View {
    var task: ClaudioTask

    @Environment(\.openURL) private var openURL
    @State private var problem: String?

    var body: some View {
        if let url = VVTermLink.url(for: task) {
            Button {
                open(url)
            } label: {
                Label("Open in VVTerm", systemImage: "terminal")
            }
            .alert(
                "Can't open VVTerm",
                isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })
            ) {
                Button("OK", role: .cancel) {}
            } message: {
                Text(problem ?? "")
            }
            #if os(macOS)
            CopyAttachCommandButton(task: task)
            #endif
        }
    }

    private func open(_ url: URL) {
        #if os(iOS)
        guard UIApplication.shared.canOpenURL(VVTermLink.appProbeURL) else {
            problem = "VVTerm isn't installed on this device. Install VVTerm to open the task's tmux session."
            return
        }
        #endif
        openURL(url) { accepted in
            if !accepted {
                problem = "Couldn't run the \"\(VVTermLink.shortcutName)\" Shortcut. Check that the Shortcuts app is installed and the Shortcut exists."
            }
        }
    }
}
