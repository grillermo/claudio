#if os(macOS)
import SwiftUI

/// The Settings window (⌘,): one tab per iOS Settings section, plus Statistics (a
/// three-dot menu item on iOS) and General for the hotkey.
struct MacSettingsView: View {
    var body: some View {
        TabView {
            tab("Server", "server.rack") { ServerSection() }
            tab("Agents", "person.3") { AgentsSection() }
            tab("Models", "cpu") { ModelsSection() }
            tab("Explainer", "text.bubble") { ExplainerProfileSection() }
            NavigationStack { StatisticsView() }
                .tabItem { Label("Statistics", systemImage: "chart.bar.xaxis") }
            tab("Voice", "mic") { VoiceInputSection() }
            tab("Notifications", "bell") { MacNotificationsSection() }
            tab("General", "keyboard") { HotKeySection() }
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
