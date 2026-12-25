import ClaudioCore
import UserNotifications

/// ClaudioCore's PushCategory as the system wants it, for the iPhone and the Mac.
enum NotificationCategories {
    static var all: Set<UNNotificationCategory> {
        Set(PushCategory.allCases.map { category in
            UNNotificationCategory(
                identifier: category.rawValue,
                actions: [UNNotificationAction(
                    identifier: category.action.rawValue, title: category.actionTitle, options: [.foreground])],
                intentIdentifiers: [])
        })
    }
}
