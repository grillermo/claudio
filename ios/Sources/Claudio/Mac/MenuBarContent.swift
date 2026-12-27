#if os(macOS)
import AppKit
import ClaudioCore
import SwiftUI

/// The menu bar item's menu: New Task (the floating panel), the open questions, how many
/// agents run, and Open / Quit. It stays while the main window is closed.
struct MenuBarContent: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.openWindow) private var openWindow
    @AppStorage(HotKeySpec.storageKey) private var hotKey = HotKeySpec.defaultStored

    var body: some View {
        Button(newTaskTitle) { NewTaskPanel.shared.showFromMenuBar(store: store) }
        if !store.failedTaskSends.isEmpty {
            let count = store.failedTaskSends.count
            Button(count == 1 ? "1 failed task send…" : "\(count) failed task sends…") { open() }
        }
        Divider()
        if store.open.isEmpty {
            Text("No open questions")
        } else {
            ForEach(MenuBarSummary.questions(store.open)) { q in
                Button(MenuBarSummary.questionTitle(q)) { route(.question(q)) }
            }
            if let more = MenuBarSummary.moreQuestionsLine(store.open) {
                Button(more) { open() }
            }
        }
        Divider()
        Text(MenuBarSummary.runningLine(apps: store.apps))
        if !store.connected {
            Text("Disconnected")
        }
        Button("Open Claudio") { open() }
        Divider()
        Button("Quit Claudio") { NSApp.terminate(nil) }
            .keyboardShortcut("q")
    }

    private var newTaskTitle: String {
        guard let spec = HotKeySpec(parsing: hotKey) else { return "New Task…" }
        return "New Task…  \(spec.display)"
    }

    private func open() {
        remember()
        MacRouter.shared.showMainWindow()
    }

    private func route(_ route: MacRoute) {
        remember()
        MacRouter.shared.show(route)
    }

    /// The menu's openWindow works even before the main window has ever appeared.
    private func remember() {
        if MacRouter.shared.openWindow == nil { MacRouter.shared.openWindow = openWindow }
    }
}

/// The status item: a tray that fills while questions or reviews wait, with their count.
struct MenuBarLabel: View {
    var store: InboxStore

    var body: some View {
        let count = store.badgeCount
        Label(count > 0 ? "\(count)" : "Claudio", systemImage: MenuBarSummary.symbol(badgeCount: count))
            .labelStyle(.titleAndIcon)
    }
}

extension NewTaskPanel {
    /// The panel for the menu bar item and the hotkey: sending runs in the background and
    /// closes the panel without activating or navigating the main window.
    func showFromMenuBar(store: InboxStore) {
        show(store: store)
    }
}
#endif
