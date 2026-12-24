#if os(macOS)
import SwiftUI

/// Claudio › Check for Updates…, under About.
struct MacUpdateCommands: Commands {
    var updateChecker: UpdateChecker
    var store: InboxStore

    var body: some Commands {
        CommandGroup(after: .appInfo) {
            Button("Check for Updates…") {
                Task {
                    switch await updateChecker.checkNow() {
                    case .updateAvailable: break // the banner says so
                    case .upToDate: store.notice = "Claudio is up to date."
                    case .unavailable: store.notice = "Couldn't check for updates."
                    }
                }
            }
        }
    }
}
#endif
