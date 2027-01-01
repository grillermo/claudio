import Foundation

/// Mirrors claudio-server's JSON (internal/model/model.go). Keys are snake_case on the wire.
public struct Option: Codable, Hashable, Sendable {
    public var label: String
    public var description: String?

    public init(label: String, description: String? = nil) {
        self.label = label
        self.description = description
    }
}

public struct Answer: Codable, Hashable, Sendable {
    public var selected: [String]?
    public var note: String?
    public var text: String?
    public var source: String

    public init(selected: [String]?, note: String?, text: String?, source: String) {
        self.selected = selected
        self.note = note
        self.text = text
        self.source = source
    }
}

public struct Question: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var sessionId: String
    public var taskId: Int64?
    public var projectId: Int64?
    public var machine: String
    public var cwd: String
    public var app: String
    public var question: String
    public var header: String
    public var options: [Option]
    public var multiSelect: Bool
    public var summary: String
    public var attention: String
    public var status: String
    public var stale: Bool
    public var answer: Answer?
    public var createdAt: Date
    public var answeredAt: Date?

    public init(id: Int64, sessionId: String, taskId: Int64? = nil, projectId: Int64? = nil, machine: String, cwd: String, app: String, question: String,
                header: String, options: [Option], multiSelect: Bool, summary: String, attention: String,
                status: String, stale: Bool, answer: Answer?, createdAt: Date, answeredAt: Date?) {
        self.id = id; self.sessionId = sessionId; self.taskId = taskId; self.projectId = projectId; self.machine = machine; self.cwd = cwd; self.app = app
        self.question = question; self.header = header; self.options = options; self.multiSelect = multiSelect
        self.summary = summary; self.attention = attention; self.status = status; self.stale = stale
        self.answer = answer; self.createdAt = createdAt; self.answeredAt = answeredAt
    }

    public var isOpen: Bool { status == "open" }
    /// "claudio · pc"
    public var label: String { "\(app) · \(machine)" }
}

public struct ServerEvent: Codable, Sendable {
    public var type: String
    public var question: Question?
    public var task: ClaudioTask?
    public var dependency: TaskDependency?
    /// Set on orchestrate.queued and orchestrate.updated.
    public var orchestrateJob: OrchestrateJob?
    /// Set on review.created, review.updated and review.deleted.
    public var review: Review?
    /// Set on review.annotation.*. The app ignores these: the web page owns annotations.
    public var reviewAnnotation: ReviewAnnotation?
    /// settings.updated sets one of these three: what was saved, possibly on another device.
    public var settings: ModelSettings?
    public var availableModels: AvailableModels?
    public var agentSettings: AgentSettings?
    /// Set on task_views.updated: done tasks just seen on some device.
    public var taskViews: TaskViews?
    /// Set on notification.created and notification.updated.
    public var notification: BellNotification?
    /// Set on notification.created, notification.updated and notifications.read_all.
    public var unreadCount: Int?
    /// Set on app.version: the latest published iOS version. Repeated on every heartbeat.
    public var iosVersion: String?
    /// Set on loop.updated and loop.deleted.
    public var loop: ClaudioLoop?

    public init(
        type: String,
        question: Question? = nil,
        task: ClaudioTask? = nil,
        dependency: TaskDependency? = nil,
        orchestrateJob: OrchestrateJob? = nil,
        review: Review? = nil,
        reviewAnnotation: ReviewAnnotation? = nil,
        iosVersion: String? = nil,
        settings: ModelSettings? = nil,
        availableModels: AvailableModels? = nil,
        agentSettings: AgentSettings? = nil,
        taskViews: TaskViews? = nil,
        notification: BellNotification? = nil,
        unreadCount: Int? = nil,
        loop: ClaudioLoop? = nil
    ) {
        self.type = type
        self.question = question
        self.task = task
        self.dependency = dependency
        self.orchestrateJob = orchestrateJob
        self.review = review
        self.reviewAnnotation = reviewAnnotation
        self.iosVersion = iosVersion
        self.settings = settings
        self.availableModels = availableModels
        self.agentSettings = agentSettings
        self.taskViews = taskViews
        self.notification = notification
        self.unreadCount = unreadCount
        self.loop = loop
    }
}

public enum JSON {
    public static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        d.dateDecodingStrategy = .custom { decoder in
            let s = try decoder.singleValueContainer().decode(String.self)
            if let date = parseDate(s) { return date }
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "bad date \(s)"))
        }
        return d
    }()

    public static let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.keyEncodingStrategy = .convertToSnakeCase
        return e
    }()

    /// Go writes RFC 3339 with nanoseconds ("2026-12-20T12:00:00.123456789Z") or without.
    public static func parseDate(_ s: String) -> Date? {
        if let date = RFC3339.parse(s) { return date }
        // Creating a formatter is slow (most of the decoding time of a long task list), so it is
        // left for the forms the parser does not take.
        let withFraction = ISO8601DateFormatter()
        withFraction.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = withFraction.date(from: s) { return d }
        return ISO8601DateFormatter().date(from: s)
    }
}
