#if os(macOS)
import SwiftUI

/// The Settings window (⌘,): one tab per iOS Settings section, plus General for the hotkey.
struct MacSettingsView: View {
    var body: some View {
        TabView {
            tab("Server", "server.rack") { ServerSection() }
            tab("Agents", "person.3") { AgentsSection() }
            tab("Models", "cpu") { ModelsSection() }
            tab("Voice", "mic") { VoiceInputSection() }
            // Plan Task 13 replaces this with MacNotificationsSection.
            tab("Notifications", "bell") { Text("Coming soon").foregroundStyle(.secondary) }
            // Plan Task 18 replaces this with HotKeySection.
            tab("General", "keyboard") { Text("Coming soon").foregroundStyle(.secondary) }
            tab("Debug", "ladybug") { DevLogSection() }
        }
        .frame(width: 560)
        .scenePadding()
    }

    private func tab(_ title: String, _ icon: String, @ViewBuilder _ content: () -> some View) -> some View {
        Form { content() }
            .formStyle(.grouped)
            .tabItem { Label(title, systemImage: icon) }
    }
}
#endif
