import SwiftUI
#if canImport(UIKit)
import ClaudioCore
import UIKit

final class ClaudioAppDelegate: NSObject, UIApplicationDelegate {
    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        application.shortcutItems = AppQuickAction.available(infoDictionary: Bundle.main.infoDictionary).map {
            UIApplicationShortcutItem(
                type: $0.rawValue,
                localizedTitle: "Install Latest",
                localizedSubtitle: nil,
                icon: UIApplicationShortcutIcon(systemImageName: "arrow.down.app")
            )
        }
        PushManager.shared.requestPermissionAndRegister()
        // The Inbox tab's count (`.badge` in InboxView) in blue, not the default red. SwiftUI's
        // `.badge` has no colour of its own and a Tab's label can't carry a custom overlay, but
        // the TabView is a UITabBarController whose items take this appearance proxy.
        UITabBarItem.appearance().badgeColor = .systemBlue
        return true
    }

    func application(
        _ application: UIApplication,
        didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data
    ) {
        PushManager.shared.didRegister(deviceToken: deviceToken)
    }

    func application(
        _ application: UIApplication,
        didFailToRegisterForRemoteNotificationsWithError error: Error
    ) {
        PushManager.shared.didFailToRegister(error: error)
    }

    func application(
        _ application: UIApplication,
        configurationForConnecting connectingSceneSession: UISceneSession,
        options: UIScene.ConnectionOptions
    ) -> UISceneConfiguration {
        let config = UISceneConfiguration(name: nil, sessionRole: connectingSceneSession.role)
        if connectingSceneSession.role == .windowApplication {
            config.delegateClass = AppQuickActionSceneDelegate.self
        }
        return config
    }
}
#endif

// xtool builds the iOS app from the library product; this is its entry point, and the
// ClaudioMac Xcode target's too (one @main, different scenes on each platform).
@main
struct ClaudioApp: App {
    #if canImport(UIKit)
    @UIApplicationDelegateAdaptor(ClaudioAppDelegate.self) private var appDelegate
    #endif
    #if os(macOS)
    /// One store for every scene: the window and the Settings window show the same server.
    @State private var store = ClaudioRootView.makeStore()
    /// Shared by the window's update banner and Claudio › Check for Updates….
    @State private var updateChecker = UpdateChecker()
    #endif

    var body: some Scene {
        #if os(macOS)
        // ClaudioRootView draws MacRootView (the split view) here. Settings, the menu bar item
        // and the hotkey panel are added as their own scenes.
        WindowGroup("Claudio", id: "main") { ClaudioRootView(store: store).environment(updateChecker) }
            .defaultSize(width: 1180, height: 760)
            .commands { MacUpdateCommands(updateChecker: updateChecker, store: store) }
        Settings { MacSettingsView().environment(store) }
        #else
        WindowGroup { ClaudioRootView() }
        #endif
    }
}
