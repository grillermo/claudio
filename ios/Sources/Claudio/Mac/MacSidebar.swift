#if os(macOS)
import ClaudioCore
import SwiftUI

/// The window's first column: the Tasks group (Inbox, Queued, Completed), Cards, the Orchestrator
/// Queue, Loops, then every app.
struct MacSidebar: View {
    @Environment(InboxStore.self) private var store
    @Binding var selection: SidebarItem

    var body: some View {
        // A sidebar row is always selected: clicking empty space must not clear it.
        List(selection: Binding(get: { selection }, set: { if let s = $0 { selection = s } })) {
            Section("Tasks") {
                ForEach(TasksSubtab.allCases) { subtab in
                    Label(subtab.title, systemImage: subtab.systemImage)
                        .badge(badgeText(for: subtab).map { Text($0) })
                        .contextMenu {
                            if subtab == .completed, store.unseenCompletedCount > 0 {
                                Button {
                                    store.markAllCompletedViewed()
                                } label: {
                                    Label("Mark all as read", systemImage: "checkmark.circle")
                                }
                            }
                        }
                        .tag(SidebarItem(subtab))
                }
            }
            Section {
                Label("Cards", systemImage: "square.grid.2x2")
                    .tag(SidebarItem.cards)
                Label("Orchestrator Queue", systemImage: "list.bullet.rectangle")
                    .tag(SidebarItem.queue)
                Label("Loops", systemImage: "repeat")
                    .tag(SidebarItem.loops)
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

    private func badgeText(for subtab: TasksSubtab) -> String? {
        switch subtab {
        case .inbox: InboxTabBadge.text(count: store.attentionCount)
        case .queued: nil
        case .completed: InboxTabBadge.text(count: store.unseenCompletedCount)
        }
    }
}
#endif
