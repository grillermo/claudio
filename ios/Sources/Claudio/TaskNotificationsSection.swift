import ClaudioCore
import SwiftUI

/// Task details' "Notifications": what agents sent about this task, so a link outlives its
/// banner. Draws nothing without any.
struct TaskNotificationsSection: View {
    var notifications: [TaskNotification]
    /// Claudio's own install link was tapped on a sheet, which the update waits for.
    var closeToInstall: Bool
    var open: (URL) -> Void

    var body: some View {
        if !notifications.isEmpty {
            Section("Notifications") {
                ForEach(notifications) { notification in
                    message(notification)
                    // By position: the server may list the same URL twice.
                    ForEach(Array(notification.links.enumerated()), id: \.offset) { _, link in
                        if let url = link.destination {
                            Button {
                                open(url)
                            } label: {
                                Label(link.title, systemImage: "arrow.up.right.square")
                            }
                            .buttonStyle(.borderless)
                        }
                    }
                }
                if closeToInstall {
                    Text("Close this screen to finish installing")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
    }

    private func message(_ notification: TaskNotification) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .top, spacing: 6) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: notification.title)
                        .font(.subheadline.weight(.semibold))
                        .textSelection(.enabled)
                        .copyOnTap(CopyOnTap.text(for: notification.title, field: .summary, editable: false))
                    Text(notification.createdAt, format: .relative(presentation: .named))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer(minLength: 0)
                if !CopyableText.isBlank(notification.body) {
                    CopyButton(text: notification.body, compact: true, name: "notification")
                }
            }
            if let note = notification.note {
                Label(note, systemImage: "exclamationmark.triangle")
                    .font(.caption)
                    .foregroundStyle(.orange)
            }
            if !CopyableText.isBlank(notification.body) {
                SelectableMarkdownView(source: notification.body)
            }
        }
    }
}
