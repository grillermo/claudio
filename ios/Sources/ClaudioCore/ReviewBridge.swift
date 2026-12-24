import Foundation

/// A message the review page (/r/{id}?client=ios) posts to webkit.messageHandlers.claudio.
/// The page posts {type: "decided", ...} only after the server accepted a decision
/// (Approve, Approve with note, Send feedback, Reject). Its dictation posts the `mic.*`
/// messages (web/mic.js); anything else is ignored.
public enum ReviewBridgeMessage: Equatable, Sendable {
    case decided
    case mic(ReviewMicMessage)
    /// What the mic in the navigation bar shows now: `mic.state {state}`.
    case micState(ReviewMicState)

    /// Parses a WKScriptMessage body. Returns nil for any other type or a malformed body.
    public init?(body: Any) {
        guard let dict = body as? [String: Any], let type = dict["type"] as? String else { return nil }
        if type == "decided" {
            self = .decided
        } else if type == "mic.state" {
            guard let state = (dict["state"] as? String).flatMap(ReviewMicState.init(rawValue:)) else { return nil }
            self = .micState(state)
        } else if let mic = ReviewMicMessage(type: type, body: dict) {
            self = .mic(mic)
        } else {
            return nil
        }
    }
}

/// The review page's mic, as bridge messages. Each recording has a `session` number the page
/// picks; every script sent back carries it, so the page drops writes from a recording it
/// already cancelled or finished.
///
/// - `mic.start {session, text}`: record into the page's target field, whose text is `text`.
/// - `mic.text {session, text}`: the user typed; the field's text is now `text`.
/// - `mic.stop {session}`: stop and write the rest of what was said.
/// - `mic.cancel {session}`: stop and discard (the page already put the field back).
public enum ReviewMicMessage: Equatable, Sendable {
    case start(session: Int, text: String)
    case text(session: Int, text: String)
    case stop(session: Int)
    case cancel(session: Int)

    init?(type: String, body: [String: Any]) {
        guard let session = Self.int(body["session"]) else { return nil }
        let text = body["text"] as? String
        switch type {
        case "mic.start": self = .start(session: session, text: text ?? "")
        case "mic.text":
            guard let text else { return nil }
            self = .text(session: session, text: text)
        case "mic.stop": self = .stop(session: session)
        case "mic.cancel": self = .cancel(session: session)
        default: return nil
        }
    }

    public var session: Int {
        switch self {
        case .start(let s, _), .text(let s, _), .stop(let s), .cancel(let s): return s
        }
    }

    /// JS numbers arrive as NSNumber (Int or Double); a bool or a fraction is not a session.
    private static func int(_ value: Any?) -> Int? {
        // Not `value is Bool`: that is also true of an NSNumber holding 0 or 1, and sessions start
        // at 1. A boolean from WebKit is an NSNumber too, told apart by its Objective-C type.
        guard let value, type(of: value) != Bool.self else { return nil }
        if let number = value as? NSNumber, String(cString: number.objCType) == "c" { return nil }
        if let i = value as? Int { return i }
        if let d = value as? Double, d.rounded() == d, abs(d) < 1e15 { return Int(d) }
        return nil
    }
}

/// What the navigation bar's mic shows. The page decides it (web/mic.js, `shown`) and says so with
/// `mic.state`: it is hidden unless the review is open for a decision.
public enum ReviewMicState: String, CaseIterable, Equatable, Sendable {
    case hidden, idle, starting, recording
    /// Held long enough that letting go discards the recording.
    case arming
    case finishing

    /// The same words as the footer button older apps get (web/mic.js, LABELS).
    public var accessibilityLabel: String {
        switch self {
        case .hidden, .idle: "Dictate"
        case .starting: "Starting dictation"
        case .recording: "Stop dictation. Hold to discard it"
        case .arming: "Release to discard dictation, slide off to keep recording"
        case .finishing: "Finishing dictation"
        }
    }
}

/// The scripts the app runs in the review page (evaluateJavaScript) to drive its mic: calls
/// into window.RVMic (web/mic.js). Every string goes in as a JSON string literal.
public enum ReviewMicScript {
    /// Runs before the page's own scripts: this app has a mic in its navigation bar, so the page
    /// leaves its footer mic out. Older apps don't say it and keep the footer mic; an older
    /// server ignores it and never sends `mic.state`, so there the footer mic is the only one.
    public static let announce = "window.claudioNativeMic = true;"

    /// A finger went down on the native mic. The page notes which field has the focus.
    public static let press = call("press")

    /// The finger slid off the button, or back onto it.
    public static func move(inside: Bool) -> String { call("move", "\(inside)") }

    /// The finger went up after `heldFor` seconds, on the button or off it.
    public static func release(heldFor: TimeInterval, inside: Bool) -> String {
        call("release", "\(Int((max(0, heldFor) * 1000).rounded()))", "\(inside)")
    }

    /// The system took the touch away: the press means nothing.
    public static let abort = call("abort")

    /// Activated without a finger on it (VoiceOver).
    public static let tap = call("tap")

    /// Dictation changed the field from `base` (what the app last knew it held) to `next`.
    /// The page splices that change onto the field's current text, so typing the app has not
    /// heard about yet is kept (web/dictate.js, `splice`).
    public static func apply(session: Int, base: String, next: String) -> String {
        call("apply", "\(session)", literal(base), literal(next))
    }

    /// Recording is under way.
    public static func started(session: Int) -> String { call("started", "\(session)") }

    /// The recording ended and its last words are written.
    public static func finished(session: Int) -> String { call("finished", "\(session)") }

    /// Starting or finishing failed; the page shows `message`.
    public static func failed(session: Int, message: String) -> String {
        call("failed", "\(session)", literal(message))
    }

    /// `s` as a JavaScript string literal: JSON, with U+2028 and U+2029 escaped too.
    public static func literal(_ s: String) -> String {
        let data = (try? JSONSerialization.data(withJSONObject: [s], options: [.fragmentsAllowed])) ?? Data("[\"\"]".utf8)
        var json = String(decoding: data, as: UTF8.self)
        json = String(json.dropFirst().dropLast()) // the one string out of its array
        return json.replacingOccurrences(of: "\u{2028}", with: "\\u2028")
            .replacingOccurrences(of: "\u{2029}", with: "\\u2029")
    }

    private static func call(_ name: String, _ args: String...) -> String {
        "window.RVMic && window.RVMic.\(name)(\(args.joined(separator: ", ")))"
    }
}

/// Decides whether a review screen should close for a page message: the first "decided"
/// closes it, later ones (the page posting twice) and every other message do not.
public struct ReviewCloseGate: Equatable, Sendable {
    public private(set) var closed = false

    public init() {}

    /// True exactly once: for the first `.decided` message.
    public mutating func shouldClose(for message: ReviewBridgeMessage?) -> Bool {
        guard message == .decided, !closed else { return false }
        closed = true
        return true
    }
}

extension InboxRoute {
    /// The Inbox path after review `id` closes: drops the review when it is the top screen,
    /// so it returns to where the review was opened from. Any other path (the user already
    /// went back, or something else is on top) is returned unchanged, so a repeat never
    /// pops a second screen.
    public static func path(_ path: [InboxRoute], closingReview id: Int64) -> [InboxRoute] {
        guard path.last == .review(id) else { return path }
        return Array(path.dropLast())
    }
}
