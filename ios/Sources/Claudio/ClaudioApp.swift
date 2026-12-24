import SwiftUI
import ClaudioCore

public struct ClaudioRootView: View {
    private static let defaultServerURL = URL(string: ServerAddress.defaultURLString)!

    @AppStorage(ServerAddress.settingKey) private var serverURL = ServerAddress.defaultURLString
    @State private var store: InboxStore

    public init() {
        _store = State(initialValue: Self.makeStore())
    }

    #if os(macOS)
    /// The Mac's windows share the app's store (ClaudioMacAppDelegate), which also feeds the
    /// menu bar item and runs while every window is closed.
    init(store: InboxStore) {
        _store = State(initialValue: store)
    }
    #endif

    /// A store for the saved server URL, or the default one. Every launch comes through here
    /// before anything reads the URL, so this is where a saved Mac Mini address is replaced.
    static func makeStore() -> InboxStore {
        ServerAddress.migrate(.standard)
        let saved = UserDefaults.standard.string(forKey: ServerAddress.settingKey) ?? ServerAddress.defaultURLString
        return InboxStore(serverURL: validatedURL(saved) ?? defaultServerURL)
    }

    #if canImport(UIKit)
    private struct DeviceSyncKey: Hashable {
        var serverURL: URL
        var token: String?
        var connected: Bool
    }
    #endif

    public var body: some View {
        Group {
            #if os(macOS)
            MacRootView()
            #else
            InboxView()
            #endif
        }
            .environment(store)
            #if !os(macOS)
            // On the Mac the app delegate runs the store, so it outlives the window.
            .task(id: store.serverURL) { await store.run() }
            #endif
            .onChange(of: serverURL) { updateStoreURL() }
            #if canImport(UIKit)
            .task(id: DeviceSyncKey(serverURL: store.serverURL, token: PushManager.shared.deviceToken, connected: store.connected)) {
                guard store.connected, let token = PushManager.shared.deviceToken else { return }
                await store.syncDeviceToken(token, environment: PushManager.shared.environment)
            }
            #endif
    }

    private func updateStoreURL() {
        guard let url = Self.validatedURL(serverURL) else { return }
        store.serverURL = url
    }

    private static func validatedURL(_ raw: String) -> URL? {
        guard let url = URL(string: raw),
              let scheme = url.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let host = url.host, !host.isEmpty else {
            return nil
        }
        return url
    }
}
