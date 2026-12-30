import Foundation

/// Identifies a project cluster for whole-project feedback (`POST /api/projects/{id}/feedback`).
public struct ProjectFeedbackTarget: Identifiable, Codable, Hashable, Sendable {
    public var id: Int64
    public var app: String
    public var title: String

    public init(id: Int64, app: String, title: String) {
        self.id = id
        self.app = app
        self.title = title
    }

    public init(project: Project) {
        self.init(id: project.id, app: project.app, title: project.title)
    }

    /// Trimmed project title, falling back to `"Project #\(id)"` when blank.
    public var displayTitle: String {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "Project #\(id)" : trimmed
    }
}

/// The body of `POST /api/projects/{id}/feedback` (`internal/model.ProjectFeedbackRequest`).
public struct ProjectFeedbackRequest: Codable, Hashable, Sendable {
    public var text: String
    /// Idempotency key stamped once at enqueue time and reused on retry so a lost reply never
    /// queues a second orchestrator pass.
    public var clientKey: String?

    public init(text: String, clientKey: String? = nil) {
        self.text = text
        self.clientKey = clientKey
    }
}

/// Payload stored on a `PendingTaskSend` when it represents a whole-project feedback submission
/// rather than a `POST /api/tasks` creation.
public struct ProjectFeedbackSend: Codable, Equatable, Hashable, Sendable {
    public var projectId: Int64
    public var projectTitle: String
    public var request: ProjectFeedbackRequest

    public init(projectId: Int64, projectTitle: String, request: ProjectFeedbackRequest) {
        self.projectId = projectId
        self.projectTitle = projectTitle
        self.request = request
    }
}

/// Classifies responses from `POST /api/projects/{id}/feedback`, distinguishing an older server
/// that lacks the route from a current server reporting that the project does not exist.
public enum ProjectFeedbackError {
    public static let unsupportedMessage = "This server doesn't support project feedback yet. Update claudio-server."

    /// True when the server does not implement `POST /api/projects/{id}/feedback`:
    /// `405 Method Not Allowed`, or `404 Not Found` whose body is not a JSON `{"error": "..."}`
    /// produced by the handler (Go's ServeMux answers plain-text `"404 page not found\n"` for
    /// unknown routes, whereas the feedback handler returns JSON `{"error": "..."}`).
    public static func isMissingEndpoint(statusCode: Int, body: Data) -> Bool {
        if statusCode == 405 { return true }
        guard statusCode == 404 else { return false }
        guard let parsed = try? JSON.decoder.decode(ServerErrorBody.self, from: body) else {
            return true
        }
        return parsed.error.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private struct ServerErrorBody: Decodable {
        var error: String
    }
}

/// Unsent text of a project feedback sheet (`VoiceTaskSheet` with `.projectFeedback`), kept per
/// project ID on this device so closing, crashing or freezing the app does not lose it.
public enum ProjectFeedbackDraft {
    public static let storageKey = "projectFeedbackDrafts"

    public static func restore(for projectID: Int64, from store: KeyValueStore) -> String {
        let drafts = KeptDrafts<String>.decode(store.object(forKey: storageKey) as? Data)
        return drafts[projectID] ?? ""
    }

    public static func write(_ text: String, for projectID: Int64, to store: KeyValueStore) {
        var drafts = KeptDrafts<String>.decode(store.object(forKey: storageKey) as? Data)
        drafts.keep(text.isEmpty ? nil : text, for: projectID)
        if let data = drafts.encoded() {
            store.set(data, forKey: storageKey)
        }
    }

    public static func clear(for projectID: Int64, in store: KeyValueStore) {
        write("", for: projectID, to: store)
    }
}

public extension ProjectCard {
    /// Target for whole-project feedback, or nil for standalone cards (no project).
    var feedbackTarget: ProjectFeedbackTarget? {
        guard let projectId else { return nil }
        return ProjectFeedbackTarget(
            id: projectId,
            app: app,
            title: projectTitle ?? ""
        )
    }
}

public extension InboxOutlineItem {
    /// Target for whole-project feedback, or nil when this row does not belong to a project.
    func projectFeedbackTarget(
        projectForTaskID: (Int64) -> ProjectFeedbackTarget? = { _ in nil }
    ) -> ProjectFeedbackTarget? {
        switch payload {
        case .task(let task, let projectTitle):
            guard let projectId = task.projectId else { return nil }
            return ProjectFeedbackTarget(id: projectId, app: task.app, title: projectTitle ?? "")
        case .taskGroup(let group, let projectTitle):
            guard let task = group.task, let projectId = task.projectId else { return nil }
            return ProjectFeedbackTarget(id: projectId, app: task.app, title: projectTitle ?? "")
        case .review(let review):
            guard let taskId = review.taskId else { return nil }
            return projectForTaskID(taskId)
        case .question:
            return nil
        }
    }
}
