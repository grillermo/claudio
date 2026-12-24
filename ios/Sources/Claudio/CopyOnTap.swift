import SwiftUI
import ClaudioCore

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

    /// The feedback of every copy: a haptic and a short "Copied" badge each time `copies` grows.
    func copiedBadge(copies: Int) -> some View {
        modifier(CopiedBadgeModifier(copies: copies))
    }
}

/// How long "Copied" stays after a copy.
let copiedBadgeDuration: Duration = .seconds(1.5)

private struct InnerTapHandledKey: EnvironmentKey {
    static let defaultValue: @MainActor @Sendable () -> Void = {}
}

extension EnvironmentValues {
    /// A control inside link-aware `.copyOnTap` text calls this when tapped, so that the same
    /// tap does not also copy the whole text over what the control copied.
    var innerTapHandled: @MainActor @Sendable () -> Void {
        get { self[InnerTapHandledKey.self] }
        set { self[InnerTapHandledKey.self] = newValue }
    }
}

private struct CopiedBadgeModifier: ViewModifier {
    var copies: Int
    @State private var showsBadge = false

    func body(content: Content) -> some View {
        content
            .overlay(alignment: .topTrailing) {
                if showsBadge {
                    Label("Copied", systemImage: "checkmark")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(Color.primary)
                        .fixedSize()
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
                withAnimation(.easeOut(duration: 0.15)) { showsBadge = true }
                try? await Task.sleep(for: copiedBadgeDuration)
                guard !Task.isCancelled else { return }
                withAnimation(.easeIn(duration: 0.25)) { showsBadge = false }
            }
    }
}

private struct CopyOnTapModifier: ViewModifier {
    var text: String?
    var linkAware = false

    @Environment(\.openURL) private var openURL
    /// When a link or a button inside this view last took a tap (linkAware only).
    @State private var lastLinkOpenedAt: Date?

    /// Counts copies, for the badge.
    @State private var copies = 0

    func body(content: Content) -> some View {
        if let text {
            tappable(content, copying: text)
                .copiedBadge(copies: copies)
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
                .environment(\.innerTapHandled, { lastLinkOpenedAt = .now })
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
        Pasteboard.copy(text)
        copies += 1
    }
}
