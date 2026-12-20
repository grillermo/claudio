import SwiftUI
import ClaudioCore

public struct ClaudioRootView: View {
    @AppStorage("serverURL") private var serverURL = "http://192.168.1.1:4610"
    @State private var store: InboxStore?

    public init() {}

    public var body: some View {
        Group {
            if let store {
                InboxView().environment(store)
                    .task(id: serverURL) { await store.run() }
            } else {
                ProgressView()
            }
        }
        .onAppear { makeStore() }
        .onChange(of: serverURL) { makeStore() }
    }

    private func makeStore() {
        guard let url = URL(string: serverURL) else { return }
        if let store {
            store.serverURL = url
        } else {
            store = InboxStore(serverURL: url)
        }
    }
}
