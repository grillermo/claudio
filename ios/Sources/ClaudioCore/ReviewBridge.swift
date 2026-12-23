import Foundation

/// A message the review page (/r/{id}?client=ios) posts to webkit.messageHandlers.claudio.
/// The page posts {type: "decided", ...} only after the server accepted a decision
/// (Approve, Approve with note, Send feedback, Reject); anything else is ignored.
public enum ReviewBridgeMessage: Equatable, Sendable {
    case decided

    /// Parses a WKScriptMessage body. Returns nil for any other type or a malformed body.
    public init?(body: Any) {
        guard let dict = body as? [String: Any], let type = dict["type"] as? String else { return nil }
        switch type {
        case "decided": self = .decided
        default: return nil
        }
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
