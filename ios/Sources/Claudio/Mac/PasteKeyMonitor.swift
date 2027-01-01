#if os(macOS)
import AppKit
import SwiftUI

/// Offers ⌘V to `onPaste` before the window gets it, and passes it on untouched when that
/// answers false. A key monitor rather than `onPasteCommand` or a menu item, because it works the
/// same whether a text field has the caret, nothing does, or the window is the New Task panel,
/// whose app is not active.
struct PasteKeyMonitor: NSViewRepresentable {
    var onPaste: () -> Bool

    func makeNSView(context: Context) -> MonitorView { MonitorView() }

    func updateNSView(_ view: MonitorView, context: Context) { view.onPaste = onPaste }

    static func dismantleNSView(_ view: MonitorView, coordinator: ()) { view.stop() }

    final class MonitorView: NSView {
        var onPaste: (() -> Bool)?
        private var token: Any?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            stop()
            guard window != nil else { return }
            token = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
                // Only this window's: a popover over it or another sheet has its own fields.
                guard let self, let window = self.window, event.window === window,
                      event.modifierFlags.intersection([.command, .shift, .option, .control]) == .command,
                      event.characters?.lowercased() == "v",
                      self.onPaste?() == true
                else { return event }
                return nil
            }
        }

        func stop() {
            if let token { NSEvent.removeMonitor(token) }
            token = nil
        }
    }
}
#endif
