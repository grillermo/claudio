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
            ModelsSection()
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

/// The model and effort the runner launches tasks with, stored on the server.
private struct ModelsSection: View {
    @Environment(InboxStore.self) private var store

    private enum Load { case loading, loaded, unsupported, failed(String) }

    @State private var load = Load.loading
    @State private var original = ModelSettings()
    @State private var edited = ModelSettings()
    @State private var saving = false
    @State private var message: String?
    @State private var saveError: String?

    var body: some View {
        Section {
            switch load {
            case .loading:
                ProgressView()
            case .unsupported:
                Text("This server doesn't support model settings yet. Update claudio-server to set them here.")
                    .font(.caption).foregroundStyle(.secondary)
            case .failed(let error):
                Text(error).font(.caption).foregroundStyle(.red)
                Button("Retry") { Task { await reload() } }
            case .loaded:
                fields
            }
        } header: {
            Text("Models")
        } footer: {
            Text("Leave a field empty to use the runner's default. Changes apply to the next launched task.")
        }
        .task(id: store.serverURL) { await reload() }
    }

    @ViewBuilder private var fields: some View {
        Group {
            Text("Plan").font(.subheadline.weight(.semibold))
            modelField("Claude model", text: $edited.planModel)
            effortPicker("Claude effort", selection: $edited.planEffort)
            modelField("agy model", text: $edited.agyPlanModel)
            effortPicker("agy effort", selection: $edited.agyPlanEffort)
        }
        Group {
            Text("Execute").font(.subheadline.weight(.semibold))
            modelField("Claude model", text: $edited.executeModel)
            effortPicker("Claude effort", selection: $edited.executeEffort)
            modelField("agy model", text: $edited.agyExecuteModel)
            effortPicker("agy effort", selection: $edited.agyExecuteEffort)
        }
        Group {
            Text("Other tasks").font(.subheadline.weight(.semibold))
            modelField("agy default model", text: $edited.agyTaskModel)
        }
        Button(saving ? "Saving…" : "Save") { Task { await save() } }
            .disabled(saving || edited == original)
        if let saveError {
            Text(saveError).font(.caption).foregroundStyle(.red)
        }
        if let message {
            Text(message).font(.caption).foregroundStyle(.secondary)
        }
    }

    private func modelField(_ label: String, text: Binding<String>) -> some View {
        LabeledContent(label) {
            TextField("Default", text: text)
                .multilineTextAlignment(.trailing)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
        }
    }

    private func effortPicker(_ label: String, selection: Binding<String>) -> some View {
        Picker(label, selection: selection) {
            ForEach(ModelEffort.all, id: \.self) { Text(ModelEffort.label($0)).tag($0) }
            // A value the server stored that this build doesn't know, so the picker can show it.
            if !ModelEffort.isValid(selection.wrappedValue) {
                Text(selection.wrappedValue).tag(selection.wrappedValue)
            }
        }
    }

    private func reload() async {
        load = .loading
        message = nil
        saveError = nil
        do {
            guard let settings = try await store.modelSettings() else {
                load = .unsupported
                return
            }
            original = settings
            edited = settings
            load = .loaded
        } catch {
            load = .failed("Couldn't load model settings: \(error.localizedDescription)")
        }
    }

    private func save() async {
        message = nil
        saveError = nil
        let update: ModelSettingsUpdate
        switch ModelSettingsEdit.update(from: original, to: edited) {
        case .failure(let failure):
            saveError = failure.localizedDescription
            return
        case .success(let u):
            update = u
        }
        guard !update.isEmpty else {
            edited = original
            return
        }
        saving = true
        defer { saving = false }
        do {
            let saved = try await store.updateModelSettings(update)
            original = saved
            edited = saved
            message = "Saved. The next launched task uses these."
        } catch {
            saveError = "Couldn't save: \(error.localizedDescription)"
        }
    }
}
