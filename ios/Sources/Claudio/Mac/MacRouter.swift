#if os(macOS)
import AppKit
import ClaudioCore
import Observation
import SwiftUI

/// Where something outside the main window (the menu bar item, the hotkey panel, a
/// notification) wants the
/// window to go. MacRootView applies the pending route and clears it.
enum MacRoute: Hashable, Sendable {
    case question(Question)
    /// A clicked local notification (MacNotifier).
    case notification(PushRoute)
}

@MainActor @Observable
final class MacRouter {
    static let shared = MacRouter()
    var pending: MacRoute?
    /// Bell notification IDs from clicked system notifications, until marked read on the server.
    var pendingReadNotificationIDs: [Int64] = []
    /// Set by the main window; SwiftUI's openWindow keeps working after that window closes.
    @ObservationIgnored var openWindow: OpenWindowAction?

    func enqueueReadNotification(_ id: Int64) {
        if !pendingReadNotificationIDs.contains(id) {
            pendingReadNotificationIDs.append(id)
        }
    }

    /// Shows the route in the main window, opening it when none is open.
    func show(_ route: MacRoute) {
        pending = route
        showMainWindow()
    }

    /// Brings the main window forward, or opens one when every main window is closed.
    /// openWindow alone would open a second window when one is already up.
    func showMainWindow() {
        NSApp.activate()
        if let window = NSApp.windows.first(where: Self.isMainWindow) {
            if window.isMiniaturized { window.deminiaturize(nil) }
            window.makeKeyAndOrderFront(nil)
        } else {
            openWindow?(id: "main")
        }
    }

    /// SwiftUI names a WindowGroup's windows after its id ("main-AppWindow-1").
    private static func isMainWindow(_ window: NSWindow) -> Bool {
        window.identifier?.rawValue.hasPrefix("main") == true && (window.isVisible || window.isMiniaturized)
    }
}
#endif
