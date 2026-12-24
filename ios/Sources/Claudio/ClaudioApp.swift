import SwiftUI
import ClaudioCore

public struct ClaudioRootView: View {
    private static let defaultServerURLString = "http://192.168.1.1:4610"
    private static let defaultServerURL = URL(string: defaultServerURLString)!

    @AppStorage("serverURL") private var serverURL = defaultServerURLString
    @State private var store: InboxStore

    public init() {
        _store = State(initialValue: Self.makeStore())
    }

    /// For an app that shares the store with other scenes (the Mac Settings window).
    init(store: InboxStore) {
        _store = State(initialValue: store)
    }

    /// A store for the saved server URL, or the default one.
    static func makeStore() -> InboxStore {
        let saved = UserDefaults.standard.string(forKey: "serverURL") ?? Self.defaultServerURLString
        return InboxStore(serverURL: Self.validatedURL(saved) ?? Self.defaultServerURL)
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
            .task(id: store.serverURL) { await store.run() }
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
