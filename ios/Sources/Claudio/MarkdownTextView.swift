import SwiftUI
import ClaudioCore

/// Read-only Markdown: headings, paragraphs (line breaks kept), lists, code blocks, quotes,
/// tables and rules from MarkdownText.blocks, with bold, italic, inline code and links inside
/// each block. Bare URLs are links too; only http, https and mailto links are kept and opened.
/// Pair it with `.copyOnTap(raw, linkAware: true)` so a tap off a link copies the source, and
/// with CopyChips below for its inline code and URLs. Every code block has a copy button.
struct MarkdownTextView: View {
    var source: String
    var font: Font = .body
    /// For a Button's label: nothing inside scrolls, opens or copies, so every tap is the button's.
    var isStatic = false

    @Environment(\.openURL) private var openURL

    var body: some View {
        let blocks = MarkdownText.blocks(source)
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in
                blockView(block)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .environment(\.openURL, OpenURLAction { url in
            // Links were sanitized when parsed; this is the last check before opening.
            guard let safe = MarkdownText.sanitize(url) else { return .discarded }
            openURL(safe)
            return .handled
        })
        .allowsHitTesting(!isStatic)
    }

    @ViewBuilder
    private func blockView(_ block: MarkdownText.Block) -> some View {
        switch block {
        case let .heading(level, text):
            Text(Self.inline(text))
                .font(Self.headingFont(level))
        case let .paragraph(text):
            Text(Self.inline(text))
                .font(font)
        case let .listItem(marker, indent, text):
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(marker)
                    .monospacedDigit()
                Text(Self.inline(text))
            }
            .font(font)
            .padding(.leading, CGFloat(indent) * 16)
        case let .code(_, code):
            Group {
                if isStatic {
                    Text(code)
                        .font(.caption.monospaced())
                        .padding(8)
                } else {
                    HStack(alignment: .top, spacing: 0) {
                        ScrollView(.horizontal, showsIndicators: false) {
                            Text(code)
                                .font(.callout.monospaced())
                                .fixedSize()
                                .padding(8)
                        }
                        if !CopyableText.isBlank(code) {
                            CopyButton(text: code, name: "code")
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(.secondary.opacity(0.12), in: RoundedRectangle(cornerRadius: 6))
        case let .quote(text):
            Text(Self.inline(text))
                .font(font)
                .foregroundStyle(.secondary)
                .padding(.leading, 10)
                .overlay(alignment: .leading) {
                    Capsule()
                        .fill(.secondary.opacity(0.5))
                        .frame(width: 3)
                }
        case let .table(rows):
            if isStatic {
                table(rows).font(font)
            } else {
                ScrollView(.horizontal, showsIndicators: false) {
                    table(rows).font(.callout)
                }
            }
        case .rule:
            Divider()
        }
    }

    private func table(_ rows: [[String]]) -> some View {
        Grid(alignment: .leading, horizontalSpacing: 12, verticalSpacing: 4) {
            ForEach(Array(rows.enumerated()), id: \.offset) { index, row in
                GridRow {
                    ForEach(Array(row.enumerated()), id: \.offset) { _, cell in
                        Text(Self.inline(cell))
                            .fontWeight(index == 0 ? .semibold : nil)
                    }
                }
                if index == 0 { Divider() }
            }
        }
    }

    private static func headingFont(_ level: Int) -> Font {
        switch level {
        case 1: .title3.bold()
        case 2: .headline
        default: .subheadline.bold()
        }
    }

    /// One block's inline Markdown as styled text: bare URLs linked, disallowed links
    /// dropped, and the plain text when parsing fails.
    static func inline(_ text: String) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(
            interpretedSyntax: .inlineOnlyPreservingWhitespace,
            failurePolicy: .returnPartiallyParsedIfPossible
        )
        guard var attributed = try? AttributedString(markdown: MarkdownText.linkified(text), options: options) else {
            return AttributedString(text)
        }
        let unsafe = attributed.runs.compactMap { run in
            run.link.flatMap { MarkdownText.sanitize($0) == nil ? run.range : nil }
        }
        for range in unsafe {
            attributed[range].link = nil
        }
        return attributed
    }
}
