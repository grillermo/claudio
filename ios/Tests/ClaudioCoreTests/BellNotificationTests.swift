import Foundation
import Testing
import ClaudioCore

@Suite struct BellNotificationTests {
    private let base = URL(string: "http://192.168.1.3:4610")!

    private func makeNotification(
        id: Int64,
        title: String = "Task finished",
        subtitle: String? = nil,
        app: String? = "claudio",
        body: String = "All tests pass.",
        url: String? = nil,
        taskId: Int64? = nil,
        projectId: Int64? = nil,
        questionId: Int64? = nil,
        reviewId: Int64? = nil,
        event: String? = "agent",
        at seconds: TimeInterval = 1_700_000_000,
        readAt: Date? = nil
    ) -> BellNotification {
        BellNotification(
            id: id,
            title: title,
            subtitle: subtitle,
            app: app,
            body: body,
            url: url,
            taskId: taskId,
            projectId: projectId,
            questionId: questionId,
            reviewId: reviewId,
            event: event,
            createdAt: Date(timeIntervalSince1970: seconds),
            readAt: readAt
        )
    }

    @Test func routesMatchServerEndpoints() {
        #expect(
            APIRoutes.bellNotifications(base, limit: 25).absoluteString
                == "http://192.168.1.3:4610/api/notifications?limit=25"
        )
        #expect(
            APIRoutes.bellNotifications(base, limit: 25, before: "1700000000000:42").absoluteString
                == "http://192.168.1.3:4610/api/notifications?limit=25&before=1700000000000:42"
        )
        #expect(
            APIRoutes.readBellNotification(base, id: 42).absoluteString
                == "http://192.168.1.3:4610/api/notifications/42/read"
        )
        #expect(
            APIRoutes.readAllBellNotifications(base).absoluteString
                == "http://192.168.1.3:4610/api/notifications/read-all"
        )
    }

    @Test func decodesPageAndServerEventsFromWireJSON() throws {
        let pageJSON = """
        {
          "notifications": [
            {
              "id": 11,
              "title": "Build deployed",
              "subtitle": "claudio",
              "app": "claudio",
              "body": "Tap to install",
              "url": "https://files.chiq.me/a.html",
              "task_id": 88,
              "project_id": 5,
              "event": "project_done",
              "created_at": "2026-12-20T12:00:00.123456Z"
            },
            {
              "id": 10,
              "title": "Question",
              "body": "Which option?",
              "question_id": 7,
              "created_at": "2026-12-20T11:59:00Z",
              "read_at": "2026-12-20T12:01:00Z"
            }
          ],
          "unread_count": 3,
          "next_cursor": "1797767940000:10",
          "has_more": true
        }
        """
        let page = try JSON.decoder.decode(BellNotificationPage.self, from: Data(pageJSON.utf8))
        #expect(page.notifications.count == 2)
        #expect(page.unreadCount == 3)
        #expect(page.nextCursor == "1797767940000:10")
        #expect(page.hasMore == true)
        #expect(page.notifications[0].isRead == false)
        #expect(page.notifications[0].taskId == 88)
        #expect(page.notifications[0].projectId == 5)
        #expect(page.notifications[1].isRead == true)
        #expect(page.notifications[1].questionId == 7)

        let createdEventJSON = """
        {
          "type": "notification.created",
          "notification": {
            "id": 12,
            "title": "Review ready",
            "app": "claudio",
            "body": "Design doc",
            "review_id": 9,
            "created_at": "2026-12-20T12:05:00Z"
          },
          "unread_count": 4
        }
        """
        let createdEvent = try JSON.decoder.decode(ServerEvent.self, from: Data(createdEventJSON.utf8))
        #expect(createdEvent.type == "notification.created")
        #expect(createdEvent.notification?.id == 12)
        #expect(createdEvent.notification?.reviewId == 9)
        #expect(createdEvent.unreadCount == 4)

        let readAllEventJSON = """
        {
          "type": "notifications.read_all",
          "unread_count": 0
        }
        """
        let readAllEvent = try JSON.decoder.decode(ServerEvent.self, from: Data(readAllEventJSON.utf8))
        #expect(readAllEvent.type == "notifications.read_all")
        #expect(readAllEvent.unreadCount == 0)
    }

    @Test func bellNotificationReusesPushPayloadTap() {
        let linkAndTask = makeNotification(
            id: 1, url: "https://files.chiq.me/report.html", taskId: 42, event: "agent"
        )
        #expect(linkAndTask.tap == .link(URL(string: "https://files.chiq.me/report.html")!))
        #expect(linkAndTask.openTaskTap == .screen(.taskDetail(42)))

        let question = makeNotification(id: 2, questionId: 7)
        #expect(question.tap == .screen(.question(7)))
        #expect(question.openTaskTap == nil)

        let review = makeNotification(id: 3, reviewId: 9)
        #expect(review.tap == .screen(.review(9)))

        let taskOnly = makeNotification(id: 4, taskId: 55, event: "needs_review")
        #expect(taskOnly.tap == .screen(.taskDetail(55)))

        let neither = makeNotification(id: 5, event: "agent")
        #expect(neither.tap == nil)

        #expect(PushPayload.notificationID(from: linkAndTask.userInfo) == 1)
        #expect(PushPayload.notificationID(from: ["notification_id": "99"]) == 99)
        #expect(PushPayload.notificationID(from: ["task_id": 1]) == nil)
    }

    @Test func pagingMergesDeduplicatesAndTriggersNearEnd() {
        var feed = BellFeed()
        #expect(feed.isVisible == false)

        // Probe updates unread count and visibility without marking full list loaded.
        feed = BellPaging.applyProbe(
            page: BellNotificationPage(notifications: [makeNotification(id: 5, at: 500)], unreadCount: 2, hasMore: true),
            to: feed
        )
        #expect(feed.isVisible == true)
        #expect(feed.unreadCount == 2)
        #expect(feed.loaded == false)
        #expect(feed.notifications.isEmpty)

        // First full page.
        let p1 = BellNotificationPage(
            notifications: [
                makeNotification(id: 5, at: 500),
                makeNotification(id: 4, at: 400),
                makeNotification(id: 3, at: 400),
                makeNotification(id: 2, at: 300),
            ],
            unreadCount: 2,
            nextCursor: "300000:2",
            hasMore: true
        )
        feed = BellPaging.apply(page: p1, to: feed, replacing: true)
        #expect(feed.loaded == true)
        #expect(feed.notifications.map(\.id) == [5, 4, 3, 2])
        #expect(feed.cursor == "300000:2")
        #expect(feed.hasMore == true)

        // First item does not trigger prefetch; last items do.
        #expect(BellPaging.shouldLoadMore(appeared: 5, feed: feed) == false)
        #expect(BellPaging.shouldLoadMore(appeared: 2, feed: feed) == true)

        // Second page appends and finishes.
        let p2 = BellNotificationPage(
            notifications: [makeNotification(id: 2, at: 300, readAt: Date(timeIntervalSince1970: 350)), makeNotification(id: 1, at: 200)],
            unreadCount: 1,
            nextCursor: nil,
            hasMore: false
        )
        feed = BellPaging.apply(page: p2, to: feed, replacing: false)
        #expect(feed.notifications.map(\.id) == [5, 4, 3, 2, 1])
        #expect(feed.notifications.first { $0.id == 2 }?.isRead == true)
        #expect(feed.hasMore == false)
        #expect(feed.cursor == nil)
        #expect(BellPaging.shouldLoadMore(appeared: 1, feed: feed) == false)
    }

    @Test func liveEventsAndReadResponsesUpdateFeedAndUnreadCount() {
        var feed = BellFeed()
        let n1 = makeNotification(id: 1, at: 100)
        let n2 = makeNotification(id: 2, at: 200)
        feed = BellPaging.apply(
            page: BellNotificationPage(notifications: [n2, n1], unreadCount: 2, hasMore: false),
            to: feed,
            replacing: true
        )

        // New notification arrives over WebSocket -> prepended and unread count updated.
        let n3 = makeNotification(id: 3, at: 300)
        feed = BellPaging.apply(
            event: ServerEvent(type: "notification.created", notification: n3, unreadCount: 3),
            to: feed
        )
        #expect(feed.notifications.map(\.id) == [3, 2, 1])
        #expect(feed.unreadCount == 3)

        // Marking one read updates row in place and unread count.
        var n2Read = n2
        n2Read.readAt = Date(timeIntervalSince1970: 350)
        feed = BellPaging.apply(
            readResponse: BellNotificationReadResponse(notification: n2Read, unreadCount: 2),
            to: feed
        )
        #expect(feed.unreadCount == 2)
        #expect(feed.notifications.first { $0.id == 2 }?.isRead == true)
        #expect(feed.notifications.first { $0.id == 3 }?.isRead == false)

        // WebSocket notification.updated updates another row.
        var n3Read = n3
        n3Read.readAt = Date(timeIntervalSince1970: 360)
        feed = BellPaging.apply(
            event: ServerEvent(type: "notification.updated", notification: n3Read, unreadCount: 1),
            to: feed
        )
        #expect(feed.unreadCount == 1)
        #expect(feed.notifications.first { $0.id == 3 }?.isRead == true)

        // Mark all read marks remaining unread rows read and zeroes unread count.
        let now = Date(timeIntervalSince1970: 400)
        feed = BellPaging.apply(
            event: ServerEvent(type: "notifications.read_all", unreadCount: 0),
            now: now,
            to: feed
        )
        #expect(feed.unreadCount == 0)
        #expect(feed.notifications.allSatisfy { $0.isRead })
        #expect(feed.notifications.first { $0.id == 2 }?.readAt == Date(timeIntervalSince1970: 350))
        #expect(feed.notifications.first { $0.id == 1 }?.readAt == now)
    }

    @Test func unsupportedServerHidesBellAndBadgeFormatsCounts() {
        var feed = BellFeed()
        feed = BellPaging.applyUnsupported(to: feed)
        #expect(feed.supported == false)
        #expect(feed.isVisible == false)
        #expect(feed.unreadCount == 0)
        #expect(feed.hasMore == false)

        #expect(BellPaging.badgeText(unreadCount: 0) == nil)
        #expect(BellPaging.badgeText(unreadCount: 1) == "1")
        #expect(BellPaging.badgeText(unreadCount: 99) == "99")
        #expect(BellPaging.badgeText(unreadCount: 100) == "99+")
    }
}
