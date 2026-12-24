#if os(macOS)
import ClaudioCore
import SwiftUI

/// The window's first column: Inbox, Completed and the Orchestrator Queue, then every app.
struct MacSidebar: View {
    @Environment(InboxStore.self) private var store
    @Binding var selection: SidebarItem

    var body: some View {
        // A sidebar row is always selected: clicking empty space must not clear it.
        List(selection: Binding(get: { selection }, set: { if let s = $0 { selection = s } })) {
            Section {
                Label("Inbox", systemImage: "tray")
                    .badge(store.inboxSections.itemCount)
                    .tag(SidebarItem.inbox)
                Label("Completed", systemImage: "checkmark.circle")
                    .tag(SidebarItem.completed)
                Label("Orchestrator Queue", systemImage: "list.bullet.rectangle")
                    .tag(SidebarItem.queue)
            }
            Section("Apps") {
                ForEach(store.apps) { summary in
                    AppSummaryRow(summary: summary)
                        .tag(SidebarItem.app(summary.app))
                }
            }
        }
        .listStyle(.sidebar)
        .safeAreaInset(edge: .bottom) {
            HStack(spacing: 6) {
                ConnectionBadge(connected: store.connected)
                Text(store.connected ? "Connected" : "Disconnected")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Spacer()
            }
            .padding(8)
        }
    }
}
#endif
