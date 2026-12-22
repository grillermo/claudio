import SwiftUI
import ClaudioCore
#if os(iOS)
import UIKit
#endif

extension View {
    /// Tapping this view copies `text` to the clipboard, with a haptic and a short "Copied"
    /// badge. Does nothing when `text` is nil (see CopyOnTap.text(for:)), so editable fields
    /// and empty values keep their own taps.
    func copyOnTap(_ text: String?) -> some View {
        modifier(CopyOnTapModifier(text: text))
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

    /// Counts copies, to fire the haptic and restart the badge timer on each tap.
    @State private var copies = 0
    @State private var showsBadge = false

    func body(content: Content) -> some View {
        if let text {
            content
                .contentShape(Rectangle())
                .onTapGesture {
                    copyToClipboard(text)
                    copies += 1
                    withAnimation(.easeOut(duration: 0.15)) { showsBadge = true }
                }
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
}
