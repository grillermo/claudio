import SwiftUI
import ClaudioCore
#if canImport(UIKit)
import UIKit
import UserNotifications
#endif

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
            VoiceInputSection()
            #if canImport(UIKit)
            notificationsSection
            #endif
        }
        .navigationTitle("Settings")
        #if canImport(UIKit)
        .task { await PushManager.shared.refreshAuthorizationStatus() }
        #endif
    }

    #if canImport(UIKit)
    private var notificationsSection: some View {
        let push = PushManager.shared
        return Section("Notifications") {
            LabeledContent("Permission", value: permissionLabel(push.authorizationStatus))
            LabeledContent("Environment", value: push.environment)
            if let token = push.deviceToken {
                LabeledContent("Device Token", value: "…\(token.suffix(8))")
            } else {
                LabeledContent("Device Token", value: "Not registered")
            }
            if let error = push.lastRegistrationError {
                Text(error).font(.caption).foregroundStyle(.red)
            }
            if push.authorizationStatus == .denied {
                Button("Open iOS Settings") {
                    if let url = URL(string: UIApplication.openSettingsURLString) {
                        UIApplication.shared.open(url)
                    }
                }
            } else {
                Button(push.authorizationStatus == .notDetermined ? "Enable Notifications" : "Re-register for Push") {
                    push.requestPermissionAndRegister()
                    if let token = push.deviceToken {
                        Task { await store.syncDeviceToken(token, environment: push.environment) }
                    }
                }
            }
        }
    }

    private func permissionLabel(_ status: UNAuthorizationStatus) -> String {
        switch status {
        case .authorized: return "Authorized"
        case .denied: return "Denied"
        case .notDetermined: return "Not Determined"
        case .provisional: return "Provisional"
        case .ephemeral: return "Ephemeral"
        @unknown default: return "Unknown"
        }
    }
    #endif
}

/// mema, the speech-to-text server every mic in the app uploads to.
private struct VoiceInputSection: View {
    @AppStorage(MemaSettings.urlKey) private var url = ""
    @State private var token = MemaSettings.token
    @State private var testResult: String?
    @State private var testing = false

    var body: some View {
        Section {
            TextField("mema URL (https://…)", text: $url)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                .keyboardType(.URL)
                #endif
            SecureField("Token", text: $token)
                .onChange(of: token) { MemaSettings.setToken(token) }
            Button(testing ? "Testing…" : "Test Connection") {
                Task { await test() }
            }
            .disabled(testing)
            if let testResult {
                Text(testResult).font(.caption).foregroundStyle(.secondary)
            }
        } header: {
            Text("Voice Input")
        } footer: {
            Text("New Task and the mic on text fields send your recording to mema. https only, except addresses on the local network.")
        }
    }

    private func test() async {
        testing = true
        defer { testing = false }
        do {
            let model = try await MemaClient.configured().model()
            testResult = "Connected to \(model)"
        } catch Mema.Failure.unauthorized {
            testResult = "Token rejected"
        } catch let failure as Mema.Failure where failure == .notSetUp || failure == .badURL {
            testResult = failure.localizedDescription
        } catch {
            testResult = "Server unreachable"
        }
    }
}
