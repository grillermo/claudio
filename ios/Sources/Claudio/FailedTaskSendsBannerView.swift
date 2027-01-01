import ClaudioCore
import SwiftUI

/// Non-blocking banner shown at the top of the app (iOS and Mac) when one or more background
/// task sends failed. Names the target app and error, keeps the full prompt text, and offers
/// Retry (reusing the stamped `clientKey`), Copy, and Dismiss without blocking the rest of the app.
struct FailedTaskSendsBannerView: View {
    @Environment(InboxStore.self) private var store

    var body: some View {
        let failed = store.failedTaskSends
        if !failed.isEmpty {
            Group {
                if failed.count > 2 {
                    ScrollView {
                        rows(failed)
                    }
                    .frame(maxHeight: 240)
                } else {
                    rows(failed)
                }
            }
            .background(.bar)
            .overlay(alignment: .bottom) {
                Divider()
            }
        }
    }

    private func rows(_ failed: [PendingTaskSend]) -> some View {
        VStack(spacing: 0) {
            ForEach(failed) { send in
                FailedTaskSendRow(
                    send: send,
                    onRetry: { store.retryPendingTaskSend(send.id) },
                    onDismiss: { store.dismissFailedTaskSend(send.id) }
                )
                if send.id != failed.last?.id {
                    Divider()
                }
            }
        }
    }
}

private struct FailedTaskSendRow: View {
    var send: PendingTaskSend
    var onRetry: () -> Void
    var onDismiss: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .foregroundStyle(.red)
                    .padding(.top, 2)
                VStack(alignment: .leading, spacing: 2) {
                    Text(send.failureHeadline)
                        .font(.subheadline.weight(.semibold))
                    if let error = send.errorMessage, !error.isEmpty {
                        Text(error)
                            .font(.caption)
                            .foregroundStyle(.red)
                            .lineLimit(3)
                    }
                    if !send.userText.isEmpty {
                        Text(send.userText)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                    }
                    if let images = send.imagesLabel {
                        Label(images, systemImage: "photo")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                Spacer(minLength: 4)
                Button(action: onDismiss) {
                    Image(systemName: "xmark")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .padding(4)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(send.dismissAccessibilityLabel)
            }
            HStack(spacing: 8) {
                Button("Retry", action: onRetry)
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
                CopyButton(text: send.userText, title: "Copy", name: send.copyItemName)
                Spacer()
            }
            .padding(.leading, 24)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
    }
}
