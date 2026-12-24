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
                    .font(.callout)
                    .frame(minWidth: 40, minHeight: 36)
                    .contentShape(Rectangle())
            }
        }
        .buttonStyle(.borderless)
        .copiedBadge(copies: copies)
        .accessibilityLabel("Copy \(name)")
    }
}

/// Copy chips for the strings in an agent's Markdown (CopyableText): inline code, URLs and
/// commands, plus an optional "Copy all" of the whole source. Goes under the text, outside any
/// `.copyOnTap` or Button. Renders nothing when there is nothing to copy.
struct CopyChips: View {
    var source: String
    /// Also list fenced blocks, where the text above draws them without a button.
    var includesCode = false
    /// What the "Copy all" chip copies; nil for no such chip.
    var all: String?

    /// Chips shown before "N more".
    private static let limit = 6
    @State private var expanded = false

    var body: some View {
        let chips = CopyableText.chips(in: source, includingCode: includesCode)
        // "1 more" would take the room of the chip it hides.
        let shown = expanded || chips.count <= Self.limit + 1 ? chips : Array(chips.prefix(Self.limit))
        let all = CopyOnTap.text(for: all)
        if !chips.isEmpty || all != nil {
            PillFlowLayout(spacing: 6) {
                ForEach(shown) { chip in
                    CopyButton(text: chip.text, title: chip.title, monospaced: true, name: chip.title)
                }
                if shown.count < chips.count {
                    Button("\(chips.count - shown.count) more") { expanded = true }
                        .font(.caption)
                        .frame(minHeight: 32)
                        .buttonStyle(.borderless)
                }
                if let all {
                    CopyButton(text: all, title: "Copy all", name: "all")
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// An agent's Markdown with everything to copy in it: selectable text whose code blocks have
/// copy buttons, and the chips below.
struct CopyableMarkdownView: View {
    var source: String
    /// The question itself, in the headline font.
    var prominent = false

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SelectableMarkdownView(source: source, prominent: prominent)
            CopyChips(source: source, all: source)
        }
    }
}
