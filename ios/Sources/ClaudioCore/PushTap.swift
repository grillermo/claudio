import Foundation

/// The notification categories claudio-server sets when a push carries a link. Each has one
/// action, shown on long press.
public enum PushCategory: String, CaseIterable, Sendable {
    case link = "AGENT_LINK"          // a link, no task
    case linkTask = "AGENT_LINK_TASK" // a link and a task

    public var action: PushAction {
        switch self {
        case .link: .openLink
        case .linkTask: .openTask
        }
    }

    public var actionTitle: String {
        switch self {
        case .link: "Open link"
        case .linkTask: "Open task"
        }
    }
}

public enum PushAction: String, Sendable {
    case openLink = "OPEN_LINK"
    case openTask = "OPEN_TASK"
}

/// What answering a notification does.
public enum PushTap: Hashable, Sendable {
    case link(URL)
    case screen(PushRoute)
}

extension PushPayload {
    /// The only schemes a notification may open, the ones claudio-server accepts.
    public static func openableURL(_ string: String) -> URL? {
        guard let url = URL(string: string), let scheme = url.scheme?.lowercased() else { return nil }
        switch scheme {
        case "itms-services": return url
        case "http", "https": return (url.host ?? "").isEmpty ? nil : url
        default: return nil
        }
    }

    /// Tapping a notification opens its link, whatever its event. The "Open task" action, or a
    /// notification without a link, opens the screen `route(from:)` names. Nil just opens the
    /// app. `action` is the response's actionIdentifier.
    public static func tap(from userInfo: [AnyHashable: Any], action: String) -> PushTap? {
        if action != PushAction.openTask.rawValue,
           let url = (userInfo["url"] as? String).flatMap(openableURL) {
            return .link(url)
        }
        return route(from: userInfo).map(PushTap.screen)
    }

    /// Tapping an entry in the notification bell goes to the same place as tapping the iOS push.
    public static func tap(for notification: BellNotification, action: String = "") -> PushTap? {
        tap(from: notification.userInfo, action: action)
    }
}
