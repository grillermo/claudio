import SwiftUI
import ClaudioCore

struct SettingsView: View {
    @AppStorage("serverURL") private var serverURL = "http://192.168.1.1:4610"
    @Environment(InboxStore.self) private var store

    var body: some View {
        Form {
            Section("Server") {
                TextField("Server URL", text: $serverURL)
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    .keyboardType(.URL)
                    #endif
                LabeledContent("Status", value: store.connected ? "Connected" : "Disconnected")
                if let e = store.lastError {
                    Text(e).font(.caption).foregroundStyle(.red)
                }
            }
        }
        .navigationTitle("Settings")
    }
}
