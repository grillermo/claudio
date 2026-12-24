import Foundation

/// A local notification the Mac app posts for a live event when it is not frontmost. The Mac
/// gets no APNs pushes; the WebSocket is its push channel.
public struct LocalNotice: Hashable, Sendable {
    /// Also the notification request's identifier, so a repeated event replaces its banner.
    public var id: String
    public var title: String
    public var body: String
    /// What clicking the notification opens.
    public var route: PushRoute

    public init(id: String, title: String, body: String, route: PushRoute) {
        self.id = id
        self.title = title
        self.body = body
        self.route = route
    }

    /// New open questions and new reviews notify; nothing does while the app is frontmost,
    /// where the Inbox already shows them.
    public static func notice(for event: ServerEvent, appIsActive: Bool) -> LocalNotice? {
        guard !appIsActive else { return nil }
        switch event.type {
        case "question.created":
            guard let q = event.question, q.isOpen else { return nil }
            return LocalNotice(id: "question-\(q.id)", title: title(app: q.app, q.header),
                               body: q.question, route: .question(q.id))
        case "review.created":
            guard let r = event.review else { return nil }
            return LocalNotice(id: "review-\(r.id)", title: title(app: r.app, "Review ready"),
                               body: r.title, route: .review(r.id))
        default:
            return nil
        }
    }

    /// The notices for what arrived while the connection was down: every open question and review
    /// in the lists just fetched whose card is not one the app already had.
    public static func missed(questions: [Question], reviews: [Review], known: Set<PushRoute>, appIsActive: Bool) -> [LocalNotice] {
        let events = questions.map { ServerEvent(type: "question.created", question: $0) }
            + reviews.filter { $0.status == .open }.map { ServerEvent(type: "review.created", review: $0) }
        return events.compactMap { notice(for: $0, appIsActive: appIsActive) }.filter { !known.contains($0.route) }
    }

    private static func title(app: String, _ detail: String) -> String {
        let detail = detail.trimmingCharacters(in: .whitespacesAndNewlines)
        return detail.isEmpty ? app : "\(app) · \(detail)"
    }
}
