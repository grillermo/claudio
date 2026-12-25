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

#if os(macOS)
import AppKit
import ClaudioCore

/// The Mac app's shared store and its global hotkey. The store lives here, not in a window,
/// so the menu bar item stays live and the hotkey works while every window is closed.
@MainActor
final class ClaudioMacAppDelegate: NSObject, NSApplicationDelegate {
    let store = ClaudioRootView.makeStore()
    private var storeRun: Task<Void, Never>?

    func applicationDidFinishLaunching(_ notification: Notification) {
        runStore()
        MacNotifier.shared.start()
        GlobalHotKey.shared.onPress = { [weak self] in
            guard let self else { return }
            NewTaskPanel.shared.showFromMenuBar(store: self.store)
        }
        if let spec = GlobalHotKey.storedSpec { GlobalHotKey.shared.register(spec) }
    }

    /// Switching back from another app does not change the scene phase on the Mac, so this
    /// refetches, once however many windows are open.
    func applicationDidBecomeActive(_ notification: Notification) {
        Task { try? await store.refresh() }
    }

    /// Closing the window keeps the app (its menu bar item and hotkey) running.
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    /// Clicking the Dock icon with no window open brings the main window back.
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        if !flag { MacRouter.shared.showMainWindow() }
        return true
    }

    /// Runs the store, restarting when Settings changes the server URL (what iOS gets from
    /// `.task(id: store.serverURL)` in ClaudioRootView) or on View › Reconnect to Server.
    private func runStore() {
        storeRun?.cancel()
        let store = store
        storeRun = Task { await store.run() }
        withObservationTracking {
            _ = store.serverURL
            _ = store.reconnectToken
        } onChange: { [weak self] in
            Task { @MainActor in self?.runStore() }
        }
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
    @NSApplicationDelegateAdaptor(ClaudioMacAppDelegate.self) private var macDelegate
    /// Shared by the window's update banner and Claudio › Check for Updates….
    @State private var updateChecker = UpdateChecker()
    #endif

    init() {
        // Starts the DevLog at launch, which sends what an earlier session left unsent.
        DevLog.event("app.launch")
    }

    var body: some Scene {
        #if os(macOS)
        // ClaudioRootView draws MacRootView (the split view) here. Every window and the Settings
        // window share the delegate's store with the menu bar item; the hotkey panel is an
        // NSPanel (NewTaskPanel).
        WindowGroup("Claudio", id: "main") {
            ClaudioRootView(store: macDelegate.store).environment(updateChecker)
        }
        .defaultSize(width: 1180, height: 760)
        .commands {
            MacUpdateCommands(updateChecker: updateChecker, store: macDelegate.store)
            MacCommands(store: macDelegate.store)
            MacGraphCommands()
        }
        Settings { MacSettingsView().environment(macDelegate.store) }
        MenuBarExtra {
            MenuBarContent().environment(macDelegate.store)
        } label: {
            MenuBarLabel(store: macDelegate.store)
        }
        #else
        WindowGroup { ClaudioRootView() }
        #endif
    }
}
