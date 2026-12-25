#if os(macOS)
import AppKit
import ClaudioCore
import SwiftUI

/// The New Task composer in a floating panel over any app, like Spotlight: opened by the menu
/// bar item or the global hotkey (GlobalHotKey). It hosts the same VoiceTaskSheet as ⌘N. The
/// panel does not activate Claudio, so the app you were in stays where it was.
@MainActor
final class NewTaskPanel: NSObject, NSWindowDelegate {
    static let shared = NewTaskPanel()
    private var panel: NSPanel?

    /// Shows the panel, or brings it forward when it is already open (a second press keeps
    /// whatever was dictated so far).
    func show(store: InboxStore, onCreated: @escaping (ClaudioTask) -> Void) {
        if let panel {
            panel.makeKeyAndOrderFront(nil)
            return
        }
        let p = KeyablePanel(
            contentRect: NSRect(x: 0, y: 0, width: NewTaskLayout.panelSize.width,
                               height: NewTaskLayout.panelSize.height),
            styleMask: [.titled, .closable, .resizable, .fullSizeContentView, .nonactivatingPanel],
            backing: .buffered,
            defer: false
        )
        p.isFloatingPanel = true
        p.level = .floating
        p.hidesOnDeactivate = false
        p.becomesKeyOnlyIfNeeded = false
        // Over full-screen apps and on whichever Space is current.
        p.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        p.titleVisibility = .hidden
        p.titlebarAppearsTransparent = true
        p.isReleasedWhenClosed = false
        p.delegate = self
        let escapeHandler = NewTaskEscapeHandler()
        p.handleEscape = { escapeHandler.dismissIfOpen?() ?? false }
        let host = NSHostingView(rootView:
            VoiceTaskSheet(origin: nil, onCancel: { [weak self] in self?.close() }, escapeHandler: escapeHandler) { [weak self] task in
                self?.close()
                onCreated(task)
            }
            .environment(store)
        )
        // VoiceTaskSheet's Cancel and Create live in its toolbar; outside a SwiftUI scene the
        // hosting view only draws them when asked to bridge toolbars into its window.
        host.sceneBridgingOptions = .all
        p.contentView = host
        p.center()
        panel = p
        p.makeKeyAndOrderFront(nil)
    }

    func close() {
        guard let panel else { return }
        self.panel = nil
        panel.close()
        // Dropping the hosting view runs VoiceTaskSheet's onDisappear, which stops dictation.
        panel.contentView = nil
    }

    /// The close button or Esc: the same as Cancel.
    func windowWillClose(_ notification: Notification) {
        guard let closing = notification.object as? NSPanel, closing === panel else { return }
        panel = nil
        DispatchQueue.main.async { closing.contentView = nil }
    }
}

/// A non-activating panel that still takes the keyboard, so the composer's field gets typing
/// and Esc closes it.
private final class KeyablePanel: NSPanel {
    var handleEscape: (() -> Bool)?

    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { true }

    override func cancelOperation(_ sender: Any?) {
        if handleEscape?() == true { return }
        close()
    }
}
#endif
