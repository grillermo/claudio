#if os(macOS)
import AppKit
import SwiftUI

/// One scroll-wheel event over a view: how far to move its content, and where the pointer is.
struct ScrollPan {
    /// Points to move the content by (natural direction, as an NSScrollView would).
    var delta: CGSize
    /// The pointer, in the view's own coordinates.
    var location: CGPoint
    /// ⌘ was held: zoom instead of pan.
    var zooms: Bool
}

extension View {
    /// Calls `action` for each scroll-wheel or two-finger trackpad scroll while the pointer is
    /// over this view, and swallows the event. SwiftUI has no scroll-wheel callback for a view
    /// that is not a ScrollView, so this listens with an NSEvent local monitor.
    func onScrollPan(_ action: @escaping (ScrollPan) -> Void) -> some View {
        modifier(ScrollPanModifier(action: action))
    }
}

private struct ScrollPanModifier: ViewModifier {
    var action: (ScrollPan) -> Void
    @State private var monitor = ScrollMonitor()

    func body(content: Content) -> some View {
        // The closure captures the view's latest state, so hand the monitor each new one.
        monitor.action = action
        return content
            .onContinuousHover(coordinateSpace: .local) { phase in
                switch phase {
                case .active(let location): monitor.pointer = location
                case .ended: monitor.pointer = nil
                }
            }
            .onAppear { monitor.start() }
            .onDisappear { monitor.stop() }
    }
}

@MainActor
private final class ScrollMonitor {
    var pointer: CGPoint?
    var action: ((ScrollPan) -> Void)?
    private var token: Any?

    func start() {
        guard token == nil else { return }
        token = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { [weak self] event in
            guard let self, let pointer = self.pointer, let action = self.action,
                  // Not a scroll in a sheet over the view, or in a floating panel.
                  let window = event.window, window.attachedSheet == nil, !(window is NSPanel)
            else { return event }
            // A mouse wheel reports lines; a trackpad reports points.
            let factor: CGFloat = event.hasPreciseScrollingDeltas ? 1 : 10
            action(ScrollPan(
                delta: CGSize(width: event.scrollingDeltaX * factor, height: event.scrollingDeltaY * factor),
                location: pointer,
                zooms: event.modifierFlags.contains(.command)
            ))
            return nil
        }
    }

    func stop() {
        if let token { NSEvent.removeMonitor(token) }
        token = nil
        pointer = nil
    }
}
#endif
