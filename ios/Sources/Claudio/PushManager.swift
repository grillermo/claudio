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
    var pendingQuestionID: Int64?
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
        let questionID = PushPayload.questionID(from: response.notification.request.content.userInfo)
        if let questionID {
            Task { @MainActor in
                self.pendingQuestionID = questionID
            }
        }
        completionHandler()
    }
}
#endif
