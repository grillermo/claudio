import ClaudioCore
import Observation
import SwiftUI
import WebKit
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

/// The review screen's mic, between the navigation bar's button and the page. The page
/// (internal/api/reviewui/web/mic.js) decides everything: what a press means, which field is
/// dictated into, and the `state` shown here. The button only sends it the presses.
@MainActor @Observable
final class ReviewMic {
    private(set) var state: ReviewMicState = .hidden
    /// Whether there is a mic at all. Its own property, so that the screen redraws its toolbar only
    /// when the mic comes or goes: a redraw under the finger would end the press.
    private(set) var isShown = false
    @ObservationIgnored weak var webView: WKWebView?

    func show(_ next: ReviewMicState) {
        if state != next { state = next }
        if isShown != (next != .hidden) { isShown.toggle() }
    }

    func send(_ script: String) {
        webView?.evaluateJavaScript(script, completionHandler: nil)
    }
}

/// The mic in the review screen's navigation bar (the window's toolbar on the Mac), where the
/// comment box and the keyboard never cover it. Tap to start and to stop; while recording, hold
/// to discard, and slide off before letting go to keep recording.
///
/// It is one platform view (PressView) that reads the presses, draws the state (ReviewMicIcon,
/// hosted inside it) and speaks for itself to VoiceOver. `body` must not read `mic.state`:
/// SwiftUI rebuilds a toolbar item whose content changes, which ends the press under the finger,
/// and the look does change during a hold.
struct ReviewMicButton: View {
    var mic: ReviewMic

    var body: some View {
        PressReader(mic: mic).frame(width: 36, height: 36)
    }
}

private struct ReviewMicIcon: View {
    var mic: ReviewMic

    var body: some View {
        icon.frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ViewBuilder private var icon: some View {
        switch mic.state {
        case .hidden, .idle:
            Image(systemName: "mic").foregroundStyle(.tint)
        case .recording:
            Image(systemName: "stop.circle.fill").foregroundStyle(.red).symbolEffect(.pulse)
        case .arming:
            Image(systemName: "xmark.circle.fill").foregroundStyle(.red)
        case .starting, .finishing:
            ProgressView().controlSize(.small)
        }
    }
}

/// How far outside the button a finger still counts as on it.
private let pressSlop: CGFloat = 8

/// One press, turned into the page's calls: down, on and off the button, up.
@MainActor
private struct PressTracker {
    private let send: (String) -> Void
    private var start: TimeInterval?
    private var inside = true

    init(send: @escaping (String) -> Void) { self.send = send }

    mutating func began(at time: TimeInterval) {
        start = time
        inside = true
        send(ReviewMicScript.press)
    }

    mutating func moved(inside now: Bool) {
        guard start != nil, now != inside else { return }
        inside = now
        send(ReviewMicScript.move(inside: now))
    }

    mutating func ended(at time: TimeInterval, inside: Bool) {
        guard let start else { return }
        self.start = nil
        send(ReviewMicScript.release(heldFor: time - start, inside: inside))
    }

    mutating func cancelled() {
        guard start != nil else { return }
        start = nil
        send(ReviewMicScript.abort)
    }
}

#if canImport(UIKit)
private struct PressReader: UIViewRepresentable {
    var mic: ReviewMic

    func makeUIView(context: Context) -> PressView { PressView(mic: mic) }
    func updateUIView(_ view: PressView, context: Context) {}

    final class PressView: UIView, UIGestureRecognizerDelegate {
        private let mic: ReviewMic
        private let icon: UIHostingController<ReviewMicIcon>
        private var tracker: PressTracker

        init(mic: ReviewMic) {
            self.mic = mic
            icon = UIHostingController(rootView: ReviewMicIcon(mic: mic))
            tracker = PressTracker(send: { mic.send($0) })
            super.init(frame: .zero)
            icon.view.backgroundColor = .clear
            icon.view.isUserInteractionEnabled = false
            icon.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            addSubview(icon.view)
            // A press of any length, wherever the finger goes, next to the bar's own gestures.
            let press = UILongPressGestureRecognizer(target: self, action: #selector(pressed))
            press.minimumPressDuration = 0
            press.allowableMovement = .greatestFiniteMagnitude
            press.delegate = self
            addGestureRecognizer(press)
            isAccessibilityElement = true
            accessibilityTraits = .button
        }

        @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not used") }

        override var accessibilityLabel: String? {
            get { mic.state.accessibilityLabel }
            set {}
        }

        override func accessibilityActivate() -> Bool {
            mic.send(ReviewMicScript.tap)
            return true
        }

        func gestureRecognizer(
            _ gesture: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer
        ) -> Bool { true }

        @objc private func pressed(_ gesture: UILongPressGestureRecognizer) {
            let now = ProcessInfo.processInfo.systemUptime
            let inside = bounds.insetBy(dx: -pressSlop, dy: -pressSlop).contains(gesture.location(in: self))
            switch gesture.state {
            case .began: tracker.began(at: now)
            case .changed: tracker.moved(inside: inside)
            case .ended: tracker.ended(at: now, inside: inside)
            case .cancelled, .failed: tracker.cancelled()
            default: break
            }
        }
    }
}
#elseif canImport(AppKit)
private struct PressReader: NSViewRepresentable {
    var mic: ReviewMic

    func makeNSView(context: Context) -> PressView { PressView(mic: mic) }
    func updateNSView(_ view: PressView, context: Context) {}

    final class PressView: NSView {
        private let mic: ReviewMic
        private var tracker: PressTracker

        init(mic: ReviewMic) {
            self.mic = mic
            tracker = PressTracker(send: { mic.send($0) })
            super.init(frame: .zero)
            let icon = NSHostingView(rootView: ReviewMicIcon(mic: mic))
            icon.autoresizingMask = [.width, .height]
            addSubview(icon)
            setAccessibilityElement(true)
            setAccessibilityRole(.button)
        }

        @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not used") }

        override func accessibilityLabel() -> String? { mic.state.accessibilityLabel }

        override func accessibilityPerformPress() -> Bool {
            mic.send(ReviewMicScript.tap)
            return true
        }

        override var mouseDownCanMoveWindow: Bool { false }

        /// The icon draws; every click is this view's.
        override func hitTest(_ point: NSPoint) -> NSView? { super.hitTest(point) == nil ? nil : self }

        private func isInside(_ event: NSEvent) -> Bool {
            bounds.insetBy(dx: -pressSlop, dy: -pressSlop).contains(convert(event.locationInWindow, from: nil))
        }

        override func mouseDown(with event: NSEvent) { tracker.began(at: event.timestamp) }
        override func mouseDragged(with event: NSEvent) { tracker.moved(inside: isInside(event)) }
        override func mouseUp(with event: NSEvent) { tracker.ended(at: event.timestamp, inside: isInside(event)) }
    }
}
#endif
