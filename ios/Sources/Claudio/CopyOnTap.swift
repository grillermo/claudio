import SwiftUI
import ClaudioCore
#if os(iOS)
import UIKit
#endif

extension View {
    /// Tapping this view copies `text` to the clipboard, with a haptic and a short "Copied"
    /// badge. Does nothing when `text` is nil (see CopyOnTap.text(for:)), so editable fields
    /// and empty values keep their own taps.
    ///
    /// `linkAware` is for text with links (MarkdownTextView): the tap is recognized alongside
    /// the link's own, so links still open, and the copy waits CopyOnTap.linkTapSettleDelay
    /// and is skipped when that same tap opened a link.
    func copyOnTap(_ text: String?, linkAware: Bool = false) -> some View {
        modifier(CopyOnTapModifier(text: text, linkAware: linkAware))
    }
}

/// Puts the text on UIPasteboard.general.
func copyToClipboard(_ text: String) {
    #if os(iOS)
    UIPasteboard.general.string = text
    #endif
}

private struct CopyOnTapModifier: ViewModifier {
    var text: String?
    var linkAware = false

    @Environment(\.openURL) private var openURL
    /// When a link inside this view was last opened (linkAware only).
    @State private var lastLinkOpenedAt: Date?

    /// Counts copies, to fire the haptic and restart the badge timer on each tap.
    @State private var copies = 0
    @State private var showsBadge = false

    func body(content: Content) -> some View {
        if let text {
            tappable(content, copying: text)
                .overlay(alignment: .topTrailing) {
                    if showsBadge {
                        Label("Copied", systemImage: "checkmark")
                            .font(.caption2.weight(.semibold))
                            .padding(.horizontal, 8)
                            .padding(.vertical, 3)
                            .background(.thinMaterial, in: Capsule())
                            .transition(.opacity)
                            .allowsHitTesting(false)
                    }
                }
                .sensoryFeedback(.success, trigger: copies)
                .task(id: copies) {
                    guard copies > 0 else { return }
                    try? await Task.sleep(for: .seconds(1.5))
                    guard !Task.isCancelled else { return }
                    withAnimation(.easeIn(duration: 0.25)) { showsBadge = false }
                }
                .accessibilityAddTraits(.isButton)
                .accessibilityHint("Copies to the clipboard")
        } else {
            content
        }
    }

    @ViewBuilder
    private func tappable(_ content: Content, copying text: String) -> some View {
        if linkAware {
            content
                .environment(\.openURL, OpenURLAction { url in
                    lastLinkOpenedAt = .now
                    openURL(url)
                    return .handled
                })
                .contentShape(Rectangle())
                // Simultaneous, so the Text's link tap is not swallowed by this one.
                .simultaneousGesture(TapGesture().onEnded {
                    let tappedAt = Date.now
                    Task { @MainActor in
                        try? await Task.sleep(for: .seconds(CopyOnTap.linkTapSettleDelay))
                        guard CopyOnTap.shouldCopy(tappedAt: tappedAt, lastLinkOpenedAt: lastLinkOpenedAt) else { return }
                        copy(text)
                    }
                })
        } else {
            content
                .contentShape(Rectangle())
                .onTapGesture { copy(text) }
        }
    }

    private func copy(_ text: String) {
        copyToClipboard(text)
        copies += 1
        withAnimation(.easeOut(duration: 0.15)) { showsBadge = true }
    }
}
