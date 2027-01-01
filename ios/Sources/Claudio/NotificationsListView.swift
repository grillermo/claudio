import ClaudioCore
import SwiftUI

/// Infinite-loading list of persistent notifications under the bell icon, shared by iPhone
/// (presented in a sheet) and Mac (presented in a popover).
struct NotificationsListView: View {
    @Environment(InboxStore.self) private var store
    /// Called when the user taps an entry (or chooses "Open task" from its context menu).
    var onSelect: (BellNotification, PushTap?) -> Void
    /// True in the Mac popover, which draws its own header instead of using a NavigationStack bar.
    var inPopover = false
    @State private var markingAllRead = false

    var body: some View {
        Group {
            if inPopover {
                VStack(spacing: 0) {
                    HStack {
                        Text("Notifications")
                            .font(.headline)
                        Spacer()
                        markAllReadButton
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    Divider()
                    content
                }
            } else {
                content
                    .navigationTitle("Notifications")
                    #if os(iOS)
                    .navigationBarTitleDisplayMode(.inline)
                    #endif
                    .toolbar {
                        #if os(iOS)
                        ToolbarItem(placement: .topBarLeading) {
                            markAllReadButton
                        }
                        #else
                        ToolbarItem(placement: .automatic) {
                            markAllReadButton
                        }
                        #endif
                    }
            }
        }
        .task {
            await store.loadBellNotificationsIfNeeded()
        }
    }

    private var markAllReadButton: some View {
        Button("Mark all read") {
            guard !markingAllRead else { return }
            markingAllRead = true
            Task {
                await store.markAllBellNotificationsRead()
                markingAllRead = false
            }
        }
        .disabled(store.bell.unreadCount == 0 || markingAllRead)
    }

    @ViewBuilder private var content: some View {
        if !store.bell.loaded && store.bell.isLoading {
            ProgressView()
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else if !store.bell.loaded, let error = store.bell.error {
            ContentUnavailableView {
                Label("Couldn't Load Notifications", systemImage: "bell.slash")
            } description: {
                Text(error)
            } actions: {
                Button("Retry") {
                    Task { await store.retryBellNotifications() }
                }
                .buttonStyle(.borderedProminent)
            }
        } else if store.bell.loaded && store.bell.notifications.isEmpty {
            ContentUnavailableView(
                "No Notifications",
                systemImage: "bell.slash",
                description: Text("Notifications sent by Claudio will appear here.")
            )
        } else {
            List {
                ForEach(store.bell.notifications) { notification in
                    BellNotificationRow(notification: notification) {
                        onSelect(notification, notification.tap)
                    }
                    .contextMenu {
                        if let openTaskTap = notification.openTaskTap {
                            Button("Open task", systemImage: "doc.text") {
                                onSelect(notification, openTaskTap)
                            }
                        }
                        if !notification.isRead {
                            Button("Mark as read", systemImage: "checkmark.circle") {
                                Task { await store.markBellNotificationRead(notification.id) }
                            }
                        }
                    }
                    .onAppear {
                        store.bellNotificationAppeared(notification.id)
                    }
                    .listRowBackground(
                        notification.isRead ? Color.clear : Color.accentColor.opacity(0.08)
                    )
                }

                if store.bell.isLoading {
                    HStack {
                        Spacer()
                        ProgressView()
                        Spacer()
                    }
                    .listRowSeparator(.hidden)
                } else if let error = store.bell.error {
                    VStack(spacing: 6) {
                        Text(error)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                        Button("Retry") {
                            Task { await store.retryBellNotifications() }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 6)
                    .listRowSeparator(.hidden)
                }
            }
            .listStyle(.plain)
            .refreshable {
                await store.reloadBellNotifications()
            }
        }
    }
}

private struct BellNotificationRow: View {
    var notification: BellNotification
    var action: () -> Void

    private var trimmedBody: String {
        notification.body.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        Button(action: action) {
            HStack(alignment: .top, spacing: 10) {
                Circle()
                    .fill(notification.isRead ? Color.clear : Color.accentColor)
                    .frame(width: 8, height: 8)
                    .padding(.top, 6)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 3) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(verbatim: notification.displayTitle)
                            .font(.subheadline.weight(notification.isRead ? .regular : .semibold))
                            .foregroundStyle(notification.isRead ? .secondary : .primary)
                            .lineLimit(2)
                        Spacer(minLength: 4)
                        Text(notification.createdAt, format: .relative(presentation: .named))
                            .font(.caption2)
                            .foregroundStyle(.tertiary)
                    }

                    if let subtitle = notification.displaySubtitle {
                        Text(verbatim: subtitle)
                            .font(.caption)
                            .foregroundStyle(notification.isRead ? .tertiary : .secondary)
                            .lineLimit(1)
                    }

                    if !trimmedBody.isEmpty {
                        Text(verbatim: trimmedBody)
                            .font(.caption)
                            .foregroundStyle(notification.isRead ? .tertiary : .secondary)
                            .lineLimit(3)
                    }
                }

                switch notification.tap {
                case .link:
                    Image(systemName: "arrow.up.right.square")
                        .font(.caption)
                        .foregroundStyle(.tertiary)
                        .padding(.top, 3)
                case .screen:
                    Image(systemName: "chevron.right")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.quaternary)
                        .padding(.top, 4)
                case nil:
                    EmptyView()
                }
            }
            .padding(.vertical, 4)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilityText)
    }

    private var accessibilityText: String {
        var parts = [notification.isRead ? "Read" : "Unread", notification.displayTitle]
        if let subtitle = notification.displaySubtitle { parts.append(subtitle) }
        if !trimmedBody.isEmpty { parts.append(trimmedBody) }
        return parts.joined(separator: ", ")
    }
}
