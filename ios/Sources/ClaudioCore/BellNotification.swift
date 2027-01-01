import Foundation

/// One entry in the persistent notification log shown under the app's bell icon
/// (`internal/model/bell.go`). Its payload fields (`url`, `taskId`, `projectId`, `questionId`,
/// `reviewId`, `event`) match the APNs push payload so `PushPayload.tap(for:)` reuses
/// `PushPayload.tap(from:action:)` directly.
public struct BellNotification: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var title: String
    public var subtitle: String?
    public var app: String?
    public var body: String
    public var url: String?
    public var taskId: Int64?
    public var projectId: Int64?
    public var questionId: Int64?
    public var reviewId: Int64?
    public var event: String?
    public var createdAt: Date
    public var readAt: Date?

    public init(
        id: Int64,
        title: String,
        subtitle: String? = nil,
        app: String? = nil,
        body: String = "",
        url: String? = nil,
        taskId: Int64? = nil,
        projectId: Int64? = nil,
        questionId: Int64? = nil,
        reviewId: Int64? = nil,
        event: String? = nil,
        createdAt: Date,
        readAt: Date? = nil
    ) {
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.app = app
        self.body = body
        self.url = url
        self.taskId = taskId
        self.projectId = projectId
        self.questionId = questionId
        self.reviewId = reviewId
        self.event = event
        self.createdAt = createdAt
        self.readAt = readAt
    }

    public var isRead: Bool { readAt != nil }

    /// The dictionary shape APNs delivers to `UNUserNotificationCenterDelegate`, so
    /// `PushPayload.tap(from:action:)` resolves the exact same destination.
    public var userInfo: [AnyHashable: Any] {
        var info: [AnyHashable: Any] = ["notification_id": id]
        if let url, !url.isEmpty { info["url"] = url }
        if let taskId { info["task_id"] = taskId }
        if let projectId { info["project_id"] = projectId }
        if let questionId { info["question_id"] = questionId }
        if let reviewId { info["review_id"] = reviewId }
        if let event, !event.isEmpty { info["event"] = event }
        return info
    }

    /// Where tapping this entry navigates: identical to tapping the system push notification.
    public var tap: PushTap? { PushPayload.tap(for: self) }

    /// When a notification carries both an openable link and a task, the secondary "Open task"
    /// action (matching `AGENT_LINK_TASK` long-press). Nil otherwise.
    public var openTaskTap: PushTap? {
        guard case .link = tap, taskId != nil else { return nil }
        return PushPayload.tap(for: self, action: PushAction.openTask.rawValue)
    }

    /// Non-empty display title, falling back to `app` or `"Notification"`.
    public var displayTitle: String {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        if let app {
            let trimmedApp = app.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmedApp.isEmpty { return trimmedApp }
        }
        return "Notification"
    }

    /// Secondary header text (subtitle and/or app), omitting anything already shown in the title.
    public var displaySubtitle: String? {
        let sub = subtitle?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let appName = app?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        var parts: [String] = []
        if !appName.isEmpty, !displayTitle.localizedCaseInsensitiveContains(appName) {
            parts.append(appName)
        }
        if !sub.isEmpty, sub != appName, !displayTitle.localizedCaseInsensitiveContains(sub) {
            parts.append(sub)
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
}

/// One page of `GET /api/notifications?limit=N[&before=cursor]`, newest first, together with the
/// current unread count across the whole log.
public struct BellNotificationPage: Codable, Hashable, Sendable {
    public var notifications: [BellNotification]
    public var unreadCount: Int
    public var nextCursor: String?
    public var hasMore: Bool

    public init(
        notifications: [BellNotification],
        unreadCount: Int,
        nextCursor: String? = nil,
        hasMore: Bool = false
    ) {
        self.notifications = notifications
        self.unreadCount = unreadCount
        self.nextCursor = nextCursor
        self.hasMore = hasMore
    }
}

/// Response to `POST /api/notifications/{id}/read`.
public struct BellNotificationReadResponse: Codable, Hashable, Sendable {
    public var notification: BellNotification
    public var unreadCount: Int

    public init(notification: BellNotification, unreadCount: Int) {
        self.notification = notification
        self.unreadCount = unreadCount
    }
}

/// Response to `POST /api/notifications/read-all`.
public struct BellNotificationsReadAllResponse: Codable, Hashable, Sendable {
    public var updated: Int
    public var unreadCount: Int

    public init(updated: Int, unreadCount: Int) {
        self.updated = updated
        self.unreadCount = unreadCount
    }
}

/// State of the bell notification list and its live unread count.
public struct BellFeed: Hashable, Sendable {
    /// Loaded notifications, newest first, no id twice.
    public var notifications: [BellNotification] = []
    /// Current unread count across the whole server log.
    public var unreadCount: Int = 0
    /// The `before` cursor for the next page.
    public var cursor: String?
    /// False once the server said there is nothing older.
    public var hasMore = true
    public var isLoading = false
    /// The last failed load; the list shows a retry row instead of blocking.
    public var error: String?
    /// True once a full first page has loaded for the list.
    public var loaded = false
    /// Whether the server supports `/api/notifications`: nil until probed, false on 404.
    public var supported: Bool? = nil

    /// Hide the bell until the server confirms support (so older servers never flash it).
    public var isVisible: Bool { supported == true }

    public init() {}
}

/// Pure paging, live-event and unread-count logic for the notification bell.
public enum BellPaging {
    /// About two screens of notification rows on iPhone and Mac.
    public static let pageSize = 25
    /// Trigger loading the next page when one of the last `prefetchOffset` rows appears.
    public static let prefetchOffset = 3

    /// The server's order: newest `created_at` (in Unix ms) first, `id` descending breaking ties.
    public static func isBefore(_ lhs: BellNotification, _ rhs: BellNotification) -> Bool {
        let l = millis(lhs.createdAt), r = millis(rhs.createdAt)
        if l != r { return l > r }
        return lhs.id > rhs.id
    }

    /// Merges a page into `list`: newer copies win for matching ids, sorted in the server's order.
    public static func merge(_ list: [BellNotification], with page: [BellNotification]) -> [BellNotification] {
        var byId: [Int64: BellNotification] = [:]
        for n in list { byId[n.id] = n }
        for n in page { byId[n.id] = n }
        return byId.values.sorted(by: isBefore)
    }

    /// The cursor that continues the list after `notification`: `"<created_at ms>:<id>"`.
    public static func cursor(after notification: BellNotification) -> String {
        "\(millis(notification.createdAt)):\(notification.id)"
    }

    /// The next page's cursor: the server's when non-empty, else derived from the list's oldest item.
    public static func nextCursor(page: BellNotificationPage, list: [BellNotification]) -> String? {
        guard page.hasMore else { return nil }
        if let next = page.nextCursor, !next.isEmpty { return next }
        return list.last.map(cursor(after:))
    }

    /// Whether the row that just appeared should load the next page.
    public static func shouldLoadMore(appeared id: Int64, feed: BellFeed) -> Bool {
        guard feed.loaded, feed.hasMore, !feed.isLoading, feed.error == nil,
              !feed.notifications.isEmpty else { return false }
        return feed.notifications.suffix(prefetchOffset).contains { $0.id == id }
    }

    /// Applies a fetched page (`replacing` for page 1, false for subsequent pages).
    public static func apply(page: BellNotificationPage, to feed: BellFeed, replacing: Bool) -> BellFeed {
        var f = feed
        f.supported = true
        f.isLoading = false
        f.error = nil
        f.loaded = true
        f.unreadCount = max(0, page.unreadCount)
        f.notifications = merge(replacing ? [] : feed.notifications, with: page.notifications)
        f.hasMore = page.hasMore
        f.cursor = nextCursor(page: page, list: f.notifications)
        if f.cursor == nil { f.hasMore = false }
        return f
    }

    /// Applies a lightweight probe (`limit=1`) used on connect/refresh before the user opens
    /// the bell list: records server support and the live unread count without claiming the
    /// full first page is loaded.
    public static func applyProbe(page: BellNotificationPage, to feed: BellFeed) -> BellFeed {
        var f = feed
        f.supported = true
        f.unreadCount = max(0, page.unreadCount)
        return f
    }

    /// Marks the server as too old for `/api/notifications` (404), hiding the bell.
    public static func applyUnsupported(to feed: BellFeed) -> BellFeed {
        var f = feed
        f.supported = false
        f.isLoading = false
        f.error = nil
        f.unreadCount = 0
        f.notifications = []
        f.hasMore = false
        f.cursor = nil
        f.loaded = false
        return f
    }

    /// Applies `POST /api/notifications/{id}/read`.
    public static func apply(readResponse: BellNotificationReadResponse, to feed: BellFeed) -> BellFeed {
        var f = feed
        f.supported = true
        f.unreadCount = max(0, readResponse.unreadCount)
        if let idx = f.notifications.firstIndex(where: { $0.id == readResponse.notification.id }) {
            f.notifications[idx] = readResponse.notification
        }
        return f
    }

    /// Applies `POST /api/notifications/read-all`.
    public static func apply(
        readAllResponse: BellNotificationsReadAllResponse,
        now: Date = .now,
        to feed: BellFeed
    ) -> BellFeed {
        var f = feed
        f.supported = true
        f.unreadCount = max(0, readAllResponse.unreadCount)
        f.notifications = f.notifications.map { n in
            guard n.readAt == nil else { return n }
            var copy = n
            copy.readAt = now
            return copy
        }
        return f
    }

    /// Applies `notification.created`, `notification.updated`, and `notifications.read_all`
    /// WebSocket events to the feed. Other events return `feed` unchanged.
    public static func apply(event: ServerEvent, now: Date = .now, to feed: BellFeed) -> BellFeed {
        switch event.type {
        case "notification.created":
            guard let n = event.notification else { return feed }
            var f = feed
            f.supported = true
            if let count = event.unreadCount {
                f.unreadCount = max(0, count)
            } else if !n.isRead {
                f.unreadCount += 1
            }
            if f.loaded {
                f.notifications = merge(f.notifications, with: [n])
            }
            return f

        case "notification.updated":
            guard let n = event.notification else { return feed }
            var f = feed
            f.supported = true
            if let count = event.unreadCount {
                f.unreadCount = max(0, count)
            }
            if let idx = f.notifications.firstIndex(where: { $0.id == n.id }) {
                f.notifications[idx] = n
            }
            return f

        case "notifications.read_all":
            var f = feed
            f.supported = true
            f.unreadCount = max(0, event.unreadCount ?? 0)
            f.notifications = f.notifications.map { n in
                guard n.readAt == nil else { return n }
                var copy = n
                copy.readAt = now
                return copy
            }
            return f

        default:
            return feed
        }
    }

    /// Badge text for the bell icon: nil at 0, "99+" above 99, otherwise the count.
    public static func badgeText(unreadCount: Int) -> String? {
        InboxTabBadge.text(count: unreadCount)
    }

    static func millis(_ date: Date) -> Int64 {
        Int64((date.timeIntervalSince1970 * 1000).rounded())
    }
}
