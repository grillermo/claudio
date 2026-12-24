import Foundation

/// The body of POST .../transitions/{trigger}.
public struct TransitionRequest: Codable, Hashable, Sendable {
    public var actor: String
    /// The revision of the task on screen: 409 when it changed since. nil skips the check.
    public var expectedRevision: Int64?
    /// Which open editor holds or releases the task; every editor has its own hold.
    public var holder: String?

    public init(actor: String = "user", expectedRevision: Int64? = nil, holder: String? = nil) {
        self.actor = actor
        self.expectedRevision = expectedRevision
        self.holder = holder
    }
}

/// The server's 409 body when a trigger is not permitted (or lost a race): its message, the
/// triggers that are permitted, and the task as it stands, so the screen can re-render.
public struct TransitionRefusal: Decodable, Hashable, Sendable {
    public var error: String
    public var permitted: [String]
    public var task: ClaudioTask?
    /// Why, for the refusals a screen treats differently ("fix_exists"); empty otherwise.
    public var code: String

    /// `code` when the problem already has an open fix task; `task` is that fix task.
    public static let fixExists = "fix_exists"

    /// Nil when `data` is not a refusal body (no `error`).
    public static func decode(_ data: Data) -> TransitionRefusal? {
        guard let refusal = try? JSON.decoder.decode(TransitionRefusal.self, from: data) else { return nil }
        return refusal.error.isEmpty ? nil : refusal
    }

    private enum CodingKeys: String, CodingKey { case error, permitted, task, code }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        error = try c.decode(String.self, forKey: .error)
        permitted = try c.decodeIfPresent([String].self, forKey: .permitted) ?? []
        task = try c.decodeIfPresent(ClaudioTask.self, forKey: .task)
        code = try c.decodeIfPresent(String.self, forKey: .code) ?? ""
    }
}
