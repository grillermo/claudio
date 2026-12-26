import SwiftUI
import ClaudioCore
#if canImport(UIKit)
import UIKit
import UserNotifications
#endif

struct SettingsView: View {
    @Environment(InboxStore.self) private var store

    var body: some View {
        Form {
            ServerSection()
            AgentsSection()
            ModelsSection()
            ExplainerProfileSection()
            VoiceInputSection()
            #if canImport(UIKit)
            notificationsSection
            #endif
            DevLogSection()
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

/// The claudio-server address and whether the live connection is up. Shared with the Mac
/// Settings window.
struct ServerSection: View {
    @AppStorage(ServerAddress.settingKey) private var serverURL = ServerAddress.defaultURLString
    @Environment(InboxStore.self) private var store

    var body: some View {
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
}

/// mema, the speech-to-text server every mic in the app uploads to.
struct VoiceInputSection: View {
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
struct ModelsSection: View {
    @Environment(InboxStore.self) private var store

    private enum Load { case loading, loaded, unsupported, failed(String) }

    @State private var load = Load.loading
    @State private var original = ModelSettings()
    @State private var edited = ModelSettings()
    @State private var saving = false
    @State private var message: String?
    @State private var saveError: String?

    private var available: AvailableModels? { store.savedAvailableModels.value }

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
        // Saved on another device while this is open, or while the connection was down.
        .onChange(of: store.savedModelSettings.value) { followStore() }
        .task(id: store.connected) { await reconnected() }
    }

    @ViewBuilder private var fields: some View {
        if let warning = available?.warningText {
            Label(warning, systemImage: "exclamationmark.triangle.fill")
                .font(.caption)
                .foregroundStyle(.red)
        }
        Group {
            Text("Plan").font(.subheadline.weight(.semibold))
            modelControl("Claude model", text: $edited.planModel, available: available?.claude ?? [], labels: available?.claudeLabels ?? [:])
            effortPicker("Claude effort", selection: $edited.planEffort, available: available?.efforts.claude ?? [])
            modelControl("agy model", text: $edited.agyPlanModel, available: available?.agy ?? [])
            effortPicker("agy effort", selection: $edited.agyPlanEffort, available: available?.efforts.agy ?? [])
        }
        Group {
            Text("Execute").font(.subheadline.weight(.semibold))
            modelControl("Claude model", text: $edited.executeModel, available: available?.claude ?? [], labels: available?.claudeLabels ?? [:])
            effortPicker("Claude effort", selection: $edited.executeEffort, available: available?.efforts.claude ?? [])
            modelControl("agy model", text: $edited.agyExecuteModel, available: available?.agy ?? [])
            effortPicker("agy effort", selection: $edited.agyExecuteEffort, available: available?.efforts.agy ?? [])
        }
        if edited.supportsExplainer {
            Group {
                Text("Explain").font(.subheadline.weight(.semibold))
                modelControl("agy model", text: $edited.agyExplainerModel, available: available?.agy ?? [])
                effortPicker("agy effort", selection: $edited.agyExplainerEffort, available: available?.efforts.agy ?? [])
            }
        }
        Group {
            Text("Other tasks").font(.subheadline.weight(.semibold))
            modelControl("agy default model", text: $edited.agyTaskModel, available: available?.agy ?? [])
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

    @ViewBuilder
    private func modelControl(_ label: String, text: Binding<String>, available: [String], labels: [String: String] = [:]) -> some View {
        if available.isEmpty {
            LabeledContent(label) {
                TextField(ModelPicker.defaultModelLabel, text: text)
                    .multilineTextAlignment(.trailing)
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    #endif
            }
        } else {
            let options = ModelPicker.modelOptions(available: available, labels: labels, current: text.wrappedValue)
            Picker(label, selection: text) {
                ForEach(options) { option in
                    Text(option.label).tag(option.value)
                }
            }
        }
    }

    private func effortPicker(_ label: String, selection: Binding<String>, available: [String]) -> some View {
        let options = ModelPicker.effortOptions(available: available, current: selection.wrappedValue)
        return Picker(label, selection: selection) {
            ForEach(options) { option in
                Text(option.label).tag(option.value)
            }
        }
    }

    private func reload() async {
        load = .loading
        message = nil
        saveError = nil
        let events = store.savedModelSettings.events
        do {
            guard let settings = try await store.modelSettings() else {
                load = .unsupported
                return
            }
            _ = try? await store.availableModels()
            original = settings
            edited = settings
            load = .loaded
            await followMissedEvents(since: events)
        } catch {
            load = .failed("Couldn't load model settings: \(error.localizedDescription)")
        }
    }

    /// Saved on another device while this is open. The server may have dropped its model warning.
    private func followStore() {
        guard case .loaded = load, !saving, let saved = store.savedModelSettings.value, saved != original
        else { return }
        edited = ModelSettingsEdit.following(edited, from: original, to: saved)
        original = saved
        message = "Changed on another device."
        Task { try? await store.availableModels() }
    }

    /// An event during a load or save was not followed, and it may be older or newer than the
    /// answer: fetch once more.
    private func followMissedEvents(since events: Int) async {
        guard store.savedModelSettings.events != events, store.savedModelSettings.value != original
        else { return }
        _ = try? await store.modelSettings()
        followStore()
    }

    /// Fetches what may have changed while the connection was down, until it works.
    private func reconnected() async {
        guard store.connected else { return }
        switch load {
        case .loading, .unsupported:
            return
        case .failed:
            // Not cancelled with this task, which would leave "cancelled" as the load error.
            Task { await reload() }
        case .loaded:
            var failures = 0
            while !Task.isCancelled {
                do {
                    try await store.availableModels()
                    try await store.modelSettings()
                    followStore()
                    return
                } catch {
                    failures += 1
                    try? await Task.sleep(for: RetryDelay.after(failures: failures))
                }
            }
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
        let events = store.savedModelSettings.events
        do {
            let saved = try await store.updateModelSettings(update)
            original = saved
            edited = saved
            _ = try? await store.availableModels()
            message = "Saved. The next launched task uses these."
        } catch {
            saveError = "Couldn't save: \(error.localizedDescription)"
        }
        saving = false
        await followMissedEvents(since: events)
    }
}

/// How many agents the server runs at once (max_agents), stored on the server.
struct AgentsSection: View {
    @Environment(InboxStore.self) private var store

    private enum Load { case loading, loaded, unsupported, failed(String) }

    @State private var load = Load.loading
    @State private var settings = AgentSettings()
    @State private var value = AgentSettingsEdit.range.lowerBound
    @State private var saving = false
    @State private var message: String?
    @State private var saveError: String?

    var body: some View {
        Section {
            switch load {
            case .loading:
                ProgressView()
            case .unsupported:
                Text("This server doesn't support an agent limit yet. Update claudio-server to set it here.")
                    .font(.caption).foregroundStyle(.secondary)
            case .failed(let error):
                Text(error).font(.caption).foregroundStyle(.red)
                Button("Retry") { Task { await reload() } }
            case .loaded:
                fields
            }
        } header: {
            Text("Agents")
        } footer: {
            Text("The server enforces this limit. Running agents keep running; a change applies to the next launch.")
        }
        .task(id: store.serverURL) { await reload() }
        // Saved on another device while this is open, or while the connection was down.
        .onChange(of: store.savedAgentSettings.value) { followStore() }
        .task(id: store.connected) { await reconnected() }
    }

    @ViewBuilder private var fields: some View {
        Stepper(value: $value, in: AgentSettingsEdit.range) {
            LabeledContent("Max active agents", value: "\(value)")
        }
        LabeledContent("Effective", value: settings.effectiveText)
        Button(saving ? "Saving…" : "Save") {
            Task { await save(AgentSettingsEdit.update(for: value)) }
        }
        .disabled(!AgentSettingsEdit.canSave(settings, value: value, saving: saving))
        Button("Use server default") {
            Task { await save(.success(.useServerDefault)) }
        }
        .disabled(!AgentSettingsEdit.canUseServerDefault(settings, saving: saving))
        if let saveError {
            Text(saveError).font(.caption).foregroundStyle(.red)
        }
        if let message {
            Text(message).font(.caption).foregroundStyle(.secondary)
        }
    }

    private func reload() async {
        load = .loading
        message = nil
        saveError = nil
        let events = store.savedAgentSettings.events
        do {
            guard let loaded = try await store.agentSettings() else {
                load = .unsupported
                return
            }
            apply(loaded)
            load = .loaded
            await followMissedEvents(since: events)
        } catch {
            load = .failed("Couldn't load the agent limit: \(error.localizedDescription)")
        }
    }

    /// Saved on another device while this is open.
    private func followStore() {
        guard case .loaded = load, !saving, let saved = store.savedAgentSettings.value, saved != settings
        else { return }
        value = AgentSettingsEdit.following(value, from: settings, to: saved)
        settings = saved
        message = "Changed on another device."
    }

    /// An event during a load or save was not followed, and it may be older or newer than the
    /// answer: fetch once more.
    private func followMissedEvents(since events: Int) async {
        guard store.savedAgentSettings.events != events, store.savedAgentSettings.value != settings
        else { return }
        _ = try? await store.agentSettings()
        followStore()
    }

    /// Fetches what may have changed while the connection was down, until it works.
    private func reconnected() async {
        guard store.connected else { return }
        switch load {
        case .loading, .unsupported:
            return
        case .failed:
            // Not cancelled with this task, which would leave "cancelled" as the load error.
            Task { await reload() }
        case .loaded:
            var failures = 0
            while !Task.isCancelled {
                do {
                    try await store.agentSettings()
                    followStore()
                    return
                } catch {
                    failures += 1
                    try? await Task.sleep(for: RetryDelay.after(failures: failures))
                }
            }
        }
    }

    private func apply(_ s: AgentSettings) {
        settings = s
        value = AgentSettingsEdit.initialValue(s)
    }

    private func save(_ result: Result<AgentSettingsUpdate, AgentSettingsEdit.Failure>) async {
        message = nil
        saveError = nil
        let update: AgentSettingsUpdate
        switch result {
        case .failure(let failure):
            saveError = failure.localizedDescription
            return
        case .success(let u):
            update = u
        }
        saving = true
        let events = store.savedAgentSettings.events
        do {
            let saved = try await store.updateAgentSettings(update)
            apply(saved)
            message = "Saved. The server now allows \(saved.effective) active agents; the next launch uses it."
        } catch {
            saveError = "Couldn't save: \(error.localizedDescription)"
        }
        saving = false
        await followMissedEvents(since: events)
    }
}

/// Debug logging to claudio-runner's DevLog receiver (docs/devlog.md). Empty means off.
struct DevLogSection: View {
    @AppStorage(DevLogEndpoint.settingKey) private var devLogURL = ""
    @State private var endpoint: URL? = DevLog.endpoint

    var body: some View {
        Section {
            TextField("DevLog URL", text: $devLogURL, prompt: Text("Off"))
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                .keyboardType(.URL)
                #endif
            LabeledContent("Sending to", value: endpoint?.absoluteString ?? "Off")
        } header: {
            Text("Debug Logging")
        } footer: {
            Text("A runner's DevLog receiver on the home network or tailnet, e.g. 192.168.1.3:19480 (or 100.88.253.119:19480 over Tailscale). Unauthenticated debugging only; leave empty to turn it off.")
        }
        .onChange(of: devLogURL) {
            DevLog.reconfigure()
            endpoint = DevLog.endpoint
            DevLog.event("devlog.configured", ["endpoint": DevLog.endpoint?.absoluteString ?? "off"])
        }
    }
}
