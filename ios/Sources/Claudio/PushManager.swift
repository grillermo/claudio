#if canImport(UIKit)
import ClaudioCore
import Foundation
import Observation
import UIKit
import UserNotifications

@MainActor @Observable
final class PushManager: NSObject, UNUserNotificationCenterDelegate {
    static let shared = PushManager()

    var deviceToken: String?
    var authorizationStatus: UNAuthorizationStatus = .notDetermined
    var lastRegistrationError: String?
    var pendingRoute: PushRoute?
    /// A tapped notification's link, until InboxView opens it (the app must be active).
    var pendingLink: URL?
    /// Bell notification IDs from tapped system pushes, until marked read on the server.
    var pendingReadNotificationIDs: [Int64] = []
    @ObservationIgnored private var badgeTask: Task<Void, Never>?

    var environment: String {
        #if DEBUG
        return "sandbox"
        #else
        return "production"
        #endif
    }

    private override init() {
        super.init()
    }

    func requestPermissionAndRegister() {
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        center.setNotificationCategories(NotificationCategories.all)
        Task {
            do {
                _ = try await center.requestAuthorization(options: [.alert, .badge, .sound])
            } catch {
                lastRegistrationError = error.localizedDescription
            }
            await refreshAuthorizationStatus()
            UIApplication.shared.registerForRemoteNotifications()
        }
    }

    func refreshAuthorizationStatus() async {
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        authorizationStatus = settings.authorizationStatus
    }

    func didRegister(deviceToken data: Data) {
        deviceToken = PushPayload.hexToken(from: data)
        lastRegistrationError = nil
    }

    func didFailToRegister(error: Error) {
        lastRegistrationError = error.localizedDescription
    }

    func syncBadge(_ count: Int) {
        badgeTask?.cancel()
        badgeTask = Task {
            guard !Task.isCancelled else { return }
            try? await UNUserNotificationCenter.current().setBadgeCount(count)
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        completionHandler([.banner, .sound, .badge])
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let userInfo = response.notification.request.content.userInfo
        let tap = PushPayload.tap(from: userInfo, action: response.actionIdentifier)
        let notificationID = PushPayload.notificationID(from: userInfo)
        if tap != nil || notificationID != nil {
            Task { @MainActor in
                if let notificationID, !self.pendingReadNotificationIDs.contains(notificationID) {
                    self.pendingReadNotificationIDs.append(notificationID)
                }
                if let tap {
                    switch tap {
                    case .link(let url): self.pendingLink = url
                    case .screen(let route): self.pendingRoute = route
                    }
                }
            }
        }
        completionHandler()
    }
}
#endif
