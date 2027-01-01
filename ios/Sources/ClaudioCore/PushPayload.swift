import Foundation

/// Body of POST /api/devices on claudio-server.
public struct DeviceRegistration: Codable, Hashable, Sendable {
    public var token: String
    public var environment: String // "sandbox" or "production"
    public var platform: String    // "ios" or "macos"

    public init(token: String, environment: String, platform: String) {
        self.token = token
        self.environment = environment
        self.platform = platform
    }
}

/// What a push reports: its "event" key, set by claudio-server.
public enum TaskPushEvent: String, Sendable {
    case needsReview = "needs_review" // a task could not start, or stopped without completing
    case mergeFailed = "merge_failed" // a completed task could not be merged
    case taskDone = "task_done"       // a task completed
    case projectDone = "project_done" // a deploy task was merged: the project is live
    case agent                        // an agent ran `claudio notify`
}

/// Where tapping a push should take the app.
public enum PushTarget: Hashable, Sendable {
    case question(Int64)
    case task(Int64)
    case project(Int64)
    case review(Int64)
}

/// The concrete in-app route a push tap opens.
public enum PushRoute: Hashable, Sendable {
    case question(Int64)
    case taskDetail(Int64)
    case review(Int64)
}

/// Pure-Foundation helpers for APNs tokens and notification payloads.
public enum PushPayload {
    public static func hexToken(from data: Data) -> String {
        data.map { String(format: "%02x", $0) }.joined()
    }

    public static func questionID(from userInfo: [AnyHashable: Any]) -> Int64? {
        int64(userInfo["question_id"])
    }

    public static func reviewID(from userInfo: [AnyHashable: Any]) -> Int64? {
        int64(userInfo["review_id"])
    }

    public static func taskID(from userInfo: [AnyHashable: Any]) -> Int64? {
        int64(userInfo["task_id"])
    }

    public static func projectID(from userInfo: [AnyHashable: Any]) -> Int64? {
        int64(userInfo["project_id"])
    }

    public static func notificationID(from userInfo: [AnyHashable: Any]) -> Int64? {
        int64(userInfo["notification_id"])
    }

    public static func taskEvent(from userInfo: [AnyHashable: Any]) -> TaskPushEvent? {
        (userInfo["event"] as? String).flatMap(TaskPushEvent.init(rawValue:))
    }

    /// A question push opens its card; project_done opens the project when the task has one;
    /// any other task push opens the task.
    public static func target(from userInfo: [AnyHashable: Any]) -> PushTarget? {
        if let id = reviewID(from: userInfo) {
            return .review(id)
        }
        if let id = questionID(from: userInfo) {
            return .question(id)
        }
        if taskEvent(from: userInfo) == .projectDone, let id = projectID(from: userInfo) {
            return .project(id)
        }
        return taskID(from: userInfo).map(PushTarget.task)
    }

    /// Maps a push payload to the screen to open: reviews open their review page, questions open their question view, and any
    /// task push (task_done, project_done, needs_review, merge_failed, etc.) opens that task's details
    /// in the Completed subtab (see PushDestination.resolve).
    public static func route(from userInfo: [AnyHashable: Any]) -> PushRoute? {
        if let id = reviewID(from: userInfo) {
            return .review(id)
        }
        if let id = questionID(from: userInfo) {
            return .question(id)
        }
        if let id = taskID(from: userInfo) {
            return .taskDetail(id)
        }
        return nil
    }

    private static func int64(_ value: Any?) -> Int64? {
        switch value {
        case let id as Int64: return id
        case let id as Int: return Int64(id)
        case let num as NSNumber: return num.int64Value
        case let str as String: return Int64(str)
        default: return nil
        }
    }
}
