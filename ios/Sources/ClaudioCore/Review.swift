import Foundation

/// Lifecycle of a review (internal/model: ReviewStatus*). Anything a newer server adds
/// decodes as .unknown so one new value never fails a whole list.
public enum ReviewStatus: String, Codable, Hashable, Sendable {
    case draft, open, decided, revising, superseded, unknown

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = ReviewStatus(rawValue: raw) ?? .unknown
    }
}

/// The four decisions (internal/model: ReviewDecision*).
public enum ReviewDecision: String, Codable, Hashable, Sendable {
    case approved
    case approvedWithNote = "approved_with_note"
    case changesRequested = "changes_requested"
    case rejected
    case unknown

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = ReviewDecision(rawValue: raw) ?? .unknown
    }

    /// Short label for the Answered rows.
    public var title: String {
        switch self {
        case .approved: "Approved"
        case .approvedWithNote: "Approved with note"
        case .changesRequested: "Feedback sent"
        case .rejected: "Rejected"
        case .unknown: "Decided"
        }
    }
}

/// A text-range comment or deletion (internal/model: ReviewAnnotation). The app only reads
/// these (the web page edits them), so `kind` and `source` stay plain strings.
public struct ReviewAnnotation: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var reviewId: Int64
    public var kind: String // "comment" | "deletion"
    public var startBlock: String
    public var endBlock: String
    public var startOffset: Int
    public var endOffset: Int
    public var quote: String
    public var prefix: String?
    public var suffix: String?
    public var lineStart: Int
    public var lineEnd: Int
    public var body: String?
    public var source: String
    public var createdAt: Date
    public var updatedAt: Date
}

/// A review as GET /api/reviews and the review.* events send it (internal/model: Review).
/// `content` and `blocks` are left out on purpose: the web view loads the page itself.
public struct Review: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var rootReviewId: Int64?
    public var previousReviewId: Int64?
    public var nextReviewId: Int64?
    public var version: Int
    public var sessionId: String?
    public var taskId: Int64?
    public var revisionTaskId: Int64?
    public var machine: String?
    public var cwd: String?
    public var app: String
    public var path: String?
    public var title: String
    public var summary: String
    public var changeSummary: String?
    public var diffSummary: String?
    public var attention: String
    public var status: ReviewStatus
    public var decision: ReviewDecision?
    public var note: String?
    public var decidedSource: String?
    public var annotationCount: Int
    public var url: String
    public var createdAt: Date
    public var decidedAt: Date?
    public var annotations: [ReviewAnnotation]?

    /// "claudio · pc", or just the app when the machine is unknown.
    public var label: String {
        guard let machine, !machine.isEmpty else { return app }
        return "\(app) · \(machine)"
    }
}
