import Foundation

/// A New Task, Follow-up, or Project Feedback send that left the sheet and runs in the background.
/// Kept on disk until the server accepts it or the user dismisses a failure, so closing
/// or killing the app never loses the prompt. Retries reuse the stamped `request` (and its
/// `clientKey`), so a retry never creates a duplicate task or orchestrator pass.
public struct PendingTaskSend: Codable, Equatable, Identifiable, Sendable {
    public enum State: Codable, Equatable, Sendable {
        case sending
        case failed(String)
    }

    public var id: UUID
    /// The `CreateOnce`-stamped request (`clientKey` is set once at enqueue time and reused on every retry).
    public var request: CreateTaskRequest
    /// The prompt text the user wrote or dictated (without any follow-up context block), for display and copy.
    public var userText: String
    /// When this is a follow-up, the dependency edge to add once the task is created.
    public var followUpEdge: FollowUpEdge?
    /// When this is whole-project feedback, the project target and `client_key`-stamped request.
    /// Nil for New Task and Follow-up sends (backward-compatible with older persisted queues).
    public var projectFeedback: ProjectFeedbackSend?
    /// The attached images, whose files are in `TaskImageFiles` under this send's id. Nil when
    /// there are none, and in queues kept by versions from before images.
    public var images: [TaskImage]?
    public var state: State

    public init(
        id: UUID = UUID(),
        request: CreateTaskRequest,
        userText: String,
        followUpEdge: FollowUpEdge? = nil,
        projectFeedback: ProjectFeedbackSend? = nil,
        images: [TaskImage]? = nil,
        state: State = .sending
    ) {
        self.id = id
        self.request = request
        self.userText = userText
        self.followUpEdge = followUpEdge
        self.projectFeedback = projectFeedback
        self.images = images
        self.state = state
    }

    public var app: String { request.app }

    public var isProjectFeedback: Bool { projectFeedback != nil }

    public var failureHeadline: String {
        if let feedback = projectFeedback {
            return "Couldn't send feedback for \(feedback.projectTitle)"
        }
        return "Couldn't queue task in \(app)"
    }

    /// "2 images", or nil when there are none.
    public var imagesLabel: String? {
        guard let count = images?.count, count > 0 else { return nil }
        return count == 1 ? "1 image" : "\(count) images"
    }

    public var copyItemName: String {
        isProjectFeedback ? "feedback" : "task prompt"
    }

    public var dismissAccessibilityLabel: String {
        isProjectFeedback ? "Dismiss failed feedback" : "Dismiss failed task"
    }

    public var errorMessage: String? {
        if case .failed(let message) = state { return message }
        return nil
    }

    public var isFailed: Bool { errorMessage != nil }
    public var isSending: Bool { state == .sending }
}

/// The queue of in-flight and failed background task sends for one server.
/// Kept separate from `NewTaskDraft` so a failure never overwrites a newer draft and an in-flight
/// send's draft never reappears in the next New Task sheet.
public struct PendingTaskSends: Codable, Equatable, Sendable {
    public static let storageKey = "pendingTaskSends"
    public static let interruptedMessage = "The app closed before the server answered."

    /// Oldest first.
    public private(set) var items: [PendingTaskSend] = []

    public init(items: [PendingTaskSend] = []) {
        self.items = items
    }

    /// Sends currently awaiting the server.
    public var inFlight: [PendingTaskSend] {
        items.filter(\.isSending)
    }

    /// Sends that failed and need the user to Retry, Copy or Dismiss.
    public var failed: [PendingTaskSend] {
        items.filter(\.isFailed)
    }

    public subscript(id: UUID) -> PendingTaskSend? {
        items.first { $0.id == id }
    }

    /// Stamps the request with `CreateOnce` and appends a new `.sending` entry.
    @discardableResult
    public mutating func enqueue(
        app: String,
        prompt: String,
        userText: String,
        images: [TaskImage] = [],
        followUpEdge: FollowUpEdge? = nil,
        id: UUID = UUID()
    ) -> PendingTaskSend {
        var once = CreateOnce()
        let stamped = once.stamp(CreateTaskRequest(
            app: app, prompt: prompt,
            sourceTaskId: followUpEdge.flatMap { $0.depKind == "task" ? $0.depId : nil },
            images: images.isEmpty ? nil : images.map(\.sha256)))
        let send = PendingTaskSend(
            id: id,
            request: stamped,
            userText: userText,
            followUpEdge: followUpEdge,
            images: images.isEmpty ? nil : images,
            state: .sending
        )
        items.append(send)
        return send
    }

    /// Stamps a `ProjectFeedbackRequest` with a one-time `clientKey` and appends a `.sending` entry.
    @discardableResult
    public mutating func enqueueProjectFeedback(
        project: ProjectFeedbackTarget,
        text: String,
        id: UUID = UUID(),
        clientKey: String = UUID().uuidString
    ) -> PendingTaskSend {
        let feedback = ProjectFeedbackSend(
            projectId: project.id,
            projectTitle: project.displayTitle,
            request: ProjectFeedbackRequest(text: text, clientKey: clientKey)
        )
        let send = PendingTaskSend(
            id: id,
            request: CreateTaskRequest(app: project.app, prompt: text),
            userText: text,
            followUpEdge: nil,
            projectFeedback: feedback,
            state: .sending
        )
        items.append(send)
        return send
    }

    /// Marks `id` as failed with `error`. No-op if `id` is no longer in the queue.
    public mutating func markFailed(id: UUID, error: String) {
        guard let index = items.firstIndex(where: { $0.id == id }) else { return }
        items[index].state = .failed(error)
    }

    /// Moves a failed send back to `.sending` and returns it (preserving its stamped `request`
    /// and `clientKey`). Returns nil if `id` is missing or already `.sending`.
    public mutating func beginRetry(id: UUID) -> PendingTaskSend? {
        guard let index = items.firstIndex(where: { $0.id == id }),
              items[index].isFailed else { return nil }
        items[index].state = .sending
        return items[index]
    }

    /// Removes `id` after it succeeds or the user dismisses a failure.
    public mutating func remove(id: UUID) {
        items.removeAll { $0.id == id }
    }

    /// Any `.sending` entry loaded from disk without a live task was interrupted when the app
    /// closed or crashed before the server answered; mark it `.failed` so the user sees it and
    /// can Retry (with the same `clientKey`) or Copy without losing the prompt.
    public mutating func recoverInterrupted(
        excluding activeIDs: Set<UUID> = [],
        message: String = interruptedMessage
    ) {
        for index in items.indices where items[index].isSending && !activeIDs.contains(items[index].id) {
            items[index].state = .failed(message)
        }
    }

    /// Reads the queue for `server` from `store` and marks any interrupted `.sending` entries failed.
    public static func load(
        for server: URL,
        from store: KeyValueStore,
        activeIDs: Set<UUID> = []
    ) -> PendingTaskSends {
        let key = PerServerKey.of(storageKey, server: server)
        var queue = decode(store.object(forKey: key) as? Data)
        queue.recoverInterrupted(excluding: activeIDs)
        return queue
    }

    /// Persists the queue for `server` into `store`, or removes the key when empty.
    public func save(for server: URL, to store: KeyValueStore) {
        let key = PerServerKey.of(Self.storageKey, server: server)
        if items.isEmpty {
            store.removeObject(forKey: key)
        } else if let data = encoded() {
            store.set(data, forKey: key)
        }
    }

    public static func decode(_ data: Data?) -> PendingTaskSends {
        data.flatMap { try? JSONDecoder().decode(PendingTaskSends.self, from: $0) } ?? PendingTaskSends()
    }

    public func encoded() -> Data? {
        try? JSONEncoder().encode(self)
    }
}
