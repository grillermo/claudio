import Foundation

/// One URL of a notification, with an optional name for it.
public struct NotificationLink: Codable, Hashable, Sendable {
    public var url: String
    public var label: String?

    public init(url: String, label: String? = nil) {
        self.url = url
        self.label = label
    }

    /// Nil when the app will not open it.
    public var destination: URL? { PushPayload.openableURL(url) }

    public var title: String {
        if let label, !label.isEmpty { return label }
        if destination?.scheme?.lowercased() == "itms-services" { return "Install" }
        return destination?.host ?? url
    }
}

/// What an agent sent with `claudio notify`, as GET /api/tasks/{id}/notifications lists it.
public struct TaskNotification: Codable, Hashable, Identifiable, Sendable {
    public var id: Int64
    public var taskId: Int64?
    public var app: String
    public var machine: String
    public var title: String
    public var body: String
    public var links: [NotificationLink]
    public var failed: Bool
    public var status: String // sent, attached, review_link or undelivered
    public var createdAt: Date

    /// What to flag on it, or nil.
    public var note: String? {
        switch (failed, status == "undelivered") {
        case (true, true): "Failed, not delivered"
        case (true, false): "Failed"
        case (false, true): "Not delivered"
        case (false, false): nil
        }
    }
}
