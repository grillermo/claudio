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
    var state: ReviewMicState = .hidden
    @ObservationIgnored weak var webView: WKWebView?

    func send(_ script: String) {
        webView?.evaluateJavaScript(script, completionHandler: nil)
    }
}

/// The mic in the review screen's navigation bar (the window's toolbar on the Mac), where the
/// comment box and the keyboard never cover it. Tap to start and to stop; while recording, hold
/// to discard, and slide off before letting go to keep recording. Its touches are read by a
/// platform view, not a SwiftUI Button, which reports neither the hold nor the slide, and that
/// view never takes the focus from the page's text box.
struct ReviewMicButton: View {
    var mic: ReviewMic

    var body: some View {
        icon
            .frame(width: 36, height: 36)
            .contentShape(Rectangle())
            .overlay { PressReader(onPress: { mic.send($0) }) }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(mic.state.accessibilityLabel)
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { mic.send(ReviewMicScript.tap) }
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
    var send: (String) -> Void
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
    var onPress: (String) -> Void

    func makeUIView(context: Context) -> PressControl { PressControl(send: onPress) }
    func updateUIView(_ view: PressControl, context: Context) { view.tracker.send = onPress }

    final class PressControl: UIControl {
        var tracker: PressTracker

        init(send: @escaping (String) -> Void) {
            tracker = PressTracker(send: send)
            super.init(frame: .zero)
            isAccessibilityElement = false
        }

        @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not used") }

        private func isInside(_ touch: UITouch) -> Bool {
            bounds.insetBy(dx: -pressSlop, dy: -pressSlop).contains(touch.location(in: self))
        }

        override func beginTracking(_ touch: UITouch, with event: UIEvent?) -> Bool {
            tracker.began(at: touch.timestamp)
            return true
        }

        override func continueTracking(_ touch: UITouch, with event: UIEvent?) -> Bool {
            tracker.moved(inside: isInside(touch))
            return true
        }

        override func endTracking(_ touch: UITouch?, with event: UIEvent?) {
            guard let touch else { return tracker.cancelled() }
            tracker.ended(at: touch.timestamp, inside: isInside(touch))
        }

        override func cancelTracking(with event: UIEvent?) { tracker.cancelled() }
    }
}
#elseif canImport(AppKit)
private struct PressReader: NSViewRepresentable {
    var onPress: (String) -> Void

    func makeNSView(context: Context) -> PressView { PressView(send: onPress) }
    func updateNSView(_ view: PressView, context: Context) { view.tracker.send = onPress }

    final class PressView: NSView {
        var tracker: PressTracker

        init(send: @escaping (String) -> Void) {
            tracker = PressTracker(send: send)
            super.init(frame: .zero)
            setAccessibilityElement(false)
        }

        @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not used") }

        override var mouseDownCanMoveWindow: Bool { false }

        private func isInside(_ event: NSEvent) -> Bool {
            bounds.insetBy(dx: -pressSlop, dy: -pressSlop).contains(convert(event.locationInWindow, from: nil))
        }

        override func mouseDown(with event: NSEvent) { tracker.began(at: event.timestamp) }
        override func mouseDragged(with event: NSEvent) { tracker.moved(inside: isInside(event)) }
        override func mouseUp(with event: NSEvent) { tracker.ended(at: event.timestamp, inside: isInside(event)) }
    }
}
#endif
