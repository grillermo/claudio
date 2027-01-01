#if os(macOS)
import AppKit
import ClaudioCore
import Observation
import SwiftUI
import UserNotifications

/// The Mac's notifications: a local notification for each new question or review that arrives
/// over the WebSocket while the app is in the background (LocalNotice decides), and the Dock
/// badge. There is no APNs on the Mac; the app stays running, so the socket is its push channel.
@MainActor @Observable
final class MacNotifier: NSObject, UNUserNotificationCenterDelegate {
    static let shared = MacNotifier()

    var authorization: UNAuthorizationStatus = .notDetermined

    @ObservationIgnored private var started = false

    func start() {
        guard !started else { return }
        started = true
        UNUserNotificationCenter.current().delegate = self
        UNUserNotificationCenter.current().setNotificationCategories(NotificationCategories.all)
        Task {
            _ = try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])
            await refreshAuthorization()
        }
    }

    func refreshAuthorization() async {
        authorization = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
    }

    func handle(_ event: ServerEvent) {
        guard let notice = LocalNotice.notice(for: event, appIsActive: NSApp.isActive) else { return }
        post(notice)
    }

    /// What arrived while the connection was down.
    func postMissed(questions: [Question], reviews: [Review], known: Set<PushRoute>) {
        LocalNotice.missed(questions: questions, reviews: reviews, known: known, appIsActive: NSApp.isActive)
            .forEach(post)
    }

    private func post(_ notice: LocalNotice) {
        let content = UNMutableNotificationContent()
        content.title = notice.title
        content.body = notice.body
        content.sound = .default
        // The same keys an APNs payload carries, so PushPayload.route reads them back.
        switch notice.route {
        case .question(let id): content.userInfo = ["question_id": id]
        case .review(let id): content.userInfo = ["review_id": id]
        case .taskDetail(let id): content.userInfo = ["task_id": id]
        }
        let request = UNNotificationRequest(identifier: notice.id, content: content, trigger: nil)
        Task {
            do {
                try await UNUserNotificationCenter.current().add(request)
            } catch {
                DevLog.event("mac.notification.failed", ["id": notice.id, "error": error.localizedDescription])
            }
        }
    }

    func syncBadge(_ count: Int) {
        NSApp.dockTile.badgeLabel = count > 0 ? String(count) : nil
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse
    ) async {
        let userInfo = response.notification.request.content.userInfo
        let tap = PushPayload.tap(from: userInfo, action: response.actionIdentifier)
        let notificationID = PushPayload.notificationID(from: userInfo)
        // MacRouter opens the main window when every window is closed (the app keeps running).
        await MainActor.run {
            if let notificationID {
                MacRouter.shared.enqueueReadNotification(notificationID)
            }
            switch tap {
            case .screen(let route):
                MacRouter.shared.show(.notification(route))
            case .link(let url):
                // A link the Mac cannot open (an iOS install link) opens the app instead.
                if !NSWorkspace.shared.open(url) { MacRouter.shared.showMainWindow() }
            case nil:
                MacRouter.shared.showMainWindow()
            }
        }
    }
}

/// Settings › Notifications: whether macOS lets Claudio post them, and a way to change it.
struct MacNotificationsSection: View {
    private var notifier: MacNotifier { .shared }

    var body: some View {
        Section {
            LabeledContent("Permission", value: label(notifier.authorization))
            Button("Open Notification Settings") {
                if let url = URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension") {
                    NSWorkspace.shared.open(url)
                }
            }
        } header: {
            Text("Notifications")
        } footer: {
            Text("Claudio notifies you of new questions and reviews while it is in the background. The Dock icon shows the Inbox count.")
        }
        .task { await notifier.refreshAuthorization() }
    }

    private func label(_ status: UNAuthorizationStatus) -> String {
        switch status {
        case .authorized: "Authorized"
        case .denied: "Denied"
        case .notDetermined: "Not Determined"
        case .provisional: "Provisional"
        case .ephemeral: "Ephemeral"
        @unknown default: "Unknown"
        }
    }
}
#endif
