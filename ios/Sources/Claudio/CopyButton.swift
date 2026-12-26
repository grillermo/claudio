import ClaudioCore
import SwiftUI

/// A visible copy button: an icon, or a chip with a title. Copies `text` exactly and shows the
/// shared "Copied" badge. Borderless, so in a list row it never triggers the row or its other
/// buttons.
struct CopyButton: View {
    var text: String
    /// Shown next to the icon, as a chip; nil for the icon alone.
    var title: String?
    var monospaced = false
    /// Smaller icon footprint for section headers and inline metadata/error rows.
    var compact = false
    /// What VoiceOver says it copies: "Copy \(name)".
    var name: String

    @Environment(\.innerTapHandled) private var innerTapHandled
    @State private var copies = 0

    var body: some View {
        Button {
            innerTapHandled()
            Pasteboard.copy(text)
            copies += 1
        } label: {
            if let title {
                HStack(spacing: 5) {
                    Image(systemName: "doc.on.doc")
                    Text(title)
                        .font(monospaced ? .caption.monospaced() : .caption)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                .font(.caption)
                .padding(.horizontal, 10)
                .frame(minHeight: 32)
                .background(.tint.opacity(0.12), in: Capsule())
                .contentShape(Capsule())
            } else {
                Image(systemName: "doc.on.doc")
                    .font(compact ? .caption : .callout)
                    .frame(minWidth: compact ? 28 : 40, minHeight: compact ? 24 : 36)
                    .contentShape(Rectangle())
            }
        }
        .buttonStyle(.borderless)
        .copiedBadge(copies: copies)
        .accessibilityLabel("Copy \(name)")
    }
}

/// A Form section header with an inline copy button at its trailing edge.
struct CopyableSectionHeader: View {
    var title: String
    var copyText: String
    var name: String?

    init(_ title: String, copyText: String, name: String? = nil) {
        self.title = title
        self.copyText = copyText
        self.name = name
    }

    var body: some View {
        HStack {
            Text(title)
            Spacer()
            if !CopyableText.isBlank(copyText) {
                CopyButton(text: copyText, compact: true, name: name ?? title.lowercased())
                    .textCase(nil)
            }
        }
    }
}
