import ClaudioCore
import SwiftUI
#if os(macOS)
import AppKit
private typealias PlatformFont = NSFont
private typealias PlatformColor = NSColor
private typealias PlatformImage = NSImage
#else
import UIKit
private typealias PlatformFont = UIFont
private typealias PlatformColor = UIColor
private typealias PlatformImage = UIImage
#endif

/// Read-only Markdown whose text can be selected and copied by range, also across blocks.
///
/// SwiftUI's `.textSelection(.enabled)` only copies a whole `Text` on iOS, and MarkdownTextView
/// has one `Text` per block. This is a single UITextView / NSTextView with every block of
/// MarkdownText.blocks in one attributed string. Don't add `.copyOnTap`: it fights selecting.
/// Each code block has a copy button over its top right corner (CodeCopyButton), and each
/// inline code span, link and plain command line has an inline copy button right beside it
/// (InlineCopyButton).
@MainActor struct SelectableMarkdownView {
    var source: String
    /// Paragraphs, lists and quotes in the headline font instead of the body one.
    var prominent = false

    @MainActor final class Coordinator: NSObject {
        var openURL: OpenURLAction?
        private var rendered: (source: String, prominent: Bool, size: DynamicTypeSize)?

        /// Replaces the text only when it changed: setting it again would drop the selection.
        fileprivate func render(_ source: String, prominent: Bool, size: DynamicTypeSize, into view: MarkdownPlatformTextView) {
            if let rendered, rendered == (source, prominent, size) { return }
            rendered = (source, prominent, size)
            let blocks = MarkdownText.blocks(source)
            view.markdownStorage.setAttributedString(MarkdownAttributedText.make(blocks, prominent: prominent))
            view.resetCopyButtons()
            // Room for a code block's background at either end; between blocks the gap has it.
            let edges = [blocks.first, blocks.last].compactMap { $0 }
            let hasCodeEdge = edges.contains { if case .code = $0 { true } else { false } }
            view.setVerticalInset(hasCodeEdge ? MarkdownText.codePadding : 0)
        }

        /// Links were sanitized when parsed; this is the last check before opening.
        fileprivate func open(_ url: URL?) {
            guard let safe = MarkdownText.sanitize(url) else { return }
            openURL?(safe)
        }
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    private func makeView(_ context: Context) -> MarkdownPlatformTextView {
        let view = MarkdownPlatformTextView.make()
        view.delegate = context.coordinator
        return view
    }

    private func update(_ view: MarkdownPlatformTextView, _ context: Context) {
        context.coordinator.openURL = context.environment.openURL
        context.coordinator.render(source, prominent: prominent, size: context.environment.dynamicTypeSize, into: view)
    }

    private func size(_ proposal: ProposedViewSize, _ view: MarkdownPlatformTextView) -> CGSize? {
        guard let width = proposal.width, width.isFinite, width > 0 else { return nil }
        return CGSize(width: width, height: view.height(forWidth: width))
    }
}

/// The TextKit 1 stack both text views use, for MarkdownLayoutManager's drawing.
@MainActor private func makeTextContainer() -> (NSTextStorage, NSTextContainer) {
    let storage = NSTextStorage()
    let layout = MarkdownLayoutManager()
    let container = NSTextContainer(size: CGSize(width: 0, height: CGFloat.greatestFiniteMagnitude))
    container.lineFragmentPadding = 0
    container.widthTracksTextView = true
    layout.addTextContainer(container)
    storage.addLayoutManager(layout)
    return (storage, container)
}

#if os(macOS)
extension SelectableMarkdownView: NSViewRepresentable {
    func makeNSView(context: Context) -> MarkdownPlatformTextView { makeView(context) }
    func updateNSView(_ view: MarkdownPlatformTextView, context: Context) { update(view, context) }
    func sizeThatFits(_ proposal: ProposedViewSize, nsView: MarkdownPlatformTextView, context: Context) -> CGSize? {
        size(proposal, nsView)
    }
}

extension SelectableMarkdownView.Coordinator: NSTextViewDelegate {
    func textView(_ textView: NSTextView, clickedOnLink link: Any, at charIndex: Int) -> Bool {
        open(link as? URL)
        return true
    }
}

final class MarkdownPlatformTextView: NSTextView {
    /// NSTextView does not own the storage of a stack built by hand.
    private(set) var markdownStorage = NSTextStorage()
    fileprivate var copyButtons: [CodeCopyButton] = []
    fileprivate var inlineCopyButtons: [InlineCopyButton] = []

    override func layout() {
        super.layout()
        placeCopyButtons()
    }

    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        needsLayout = true
    }

    override func copy(_ sender: Any?) {
        super.copy(sender)
        let pb = NSPasteboard.general
        if let text = pb.string(forType: .string) {
            let cleaned = CopyableText.strippingInlineArtifacts(text)
            if cleaned != text {
                pb.clearContents()
                pb.setString(cleaned, forType: .string)
            }
        }
    }

    static func make() -> MarkdownPlatformTextView {
        let (storage, container) = makeTextContainer()
        let view = MarkdownPlatformTextView(frame: .zero, textContainer: container)
        view.markdownStorage = storage
        view.isEditable = false
        view.isSelectable = true
        view.drawsBackground = false
        view.isVerticallyResizable = false
        view.isHorizontallyResizable = false
        return view
    }

    func setVerticalInset(_ inset: CGFloat) {
        textContainerInset = NSSize(width: 0, height: inset)
    }

    func height(forWidth width: CGFloat) -> CGFloat {
        guard let textContainer, let layoutManager else { return 0 }
        // SwiftUI also asks about widths it won't use; the text on screen must keep its own.
        let shown = textContainer.size
        defer { textContainer.size = shown }
        textContainer.size = NSSize(width: width, height: .greatestFiniteMagnitude)
        layoutManager.ensureLayout(for: textContainer)
        return ceil(layoutManager.usedRect(for: textContainer).height + 2 * textContainerInset.height)
    }
}
#else
extension SelectableMarkdownView: UIViewRepresentable {
    func makeUIView(context: Context) -> MarkdownPlatformTextView { makeView(context) }
    func updateUIView(_ view: MarkdownPlatformTextView, context: Context) { update(view, context) }
    func sizeThatFits(_ proposal: ProposedViewSize, uiView: MarkdownPlatformTextView, context: Context) -> CGSize? {
        size(proposal, uiView)
    }
}

extension SelectableMarkdownView.Coordinator: UITextViewDelegate {
    func textView(_ textView: UITextView, primaryActionFor textItem: UITextItem, defaultAction: UIAction) -> UIAction? {
        guard case .link(let url) = textItem.content else { return defaultAction }
        return UIAction { [weak self] _ in self?.open(url) }
    }
}

final class MarkdownPlatformTextView: UITextView {
    private(set) var markdownStorage = NSTextStorage()
    fileprivate var copyButtons: [CodeCopyButton] = []
    fileprivate var inlineCopyButtons: [InlineCopyButton] = []

    override func layoutSubviews() {
        super.layoutSubviews()
        placeCopyButtons()
    }

    override func copy(_ sender: Any?) {
        super.copy(sender)
        if let text = UIPasteboard.general.string {
            let cleaned = CopyableText.strippingInlineArtifacts(text)
            if cleaned != text {
                UIPasteboard.general.string = cleaned
            }
        }
    }

    static func make() -> MarkdownPlatformTextView {
        let (storage, container) = makeTextContainer()
        let view = MarkdownPlatformTextView(frame: .zero, textContainer: container)
        view.markdownStorage = storage
        view.isEditable = false
        view.isSelectable = true
        view.isScrollEnabled = false
        view.backgroundColor = .clear
        view.textContainerInset = .zero
        view.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        return view
    }

    func setVerticalInset(_ inset: CGFloat) {
        textContainerInset = UIEdgeInsets(top: inset, left: 0, bottom: inset, right: 0)
    }

    func height(forWidth width: CGFloat) -> CGFloat {
        ceil(sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude)).height)
    }
}
#endif

// MARK: Copy buttons

extension NSAttributedString.Key {
    /// On a code block's text: what its copy button copies.
    fileprivate static let codeToCopy = NSAttributedString.Key("claudio.codeToCopy")
    /// On an inline spacer attachment: what its inline copy button copies.
    fileprivate static let inlineCopyTarget = NSAttributedString.Key("claudio.inlineCopyTarget")
}

/// What an inline copy button copies and how VoiceOver names it. Reference type so two adjacent
/// buttons never merge their attributed-string ranges.
private final class InlineCopyTarget: NSObject {
    let text: String
    let name: String

    init(text: String, name: String) {
        self.text = text
        self.name = name
    }
}

/// Reserves inline horizontal space in the attributed text for an InlineCopyButton subview.
private final class InlineCopySpacerAttachment: NSTextAttachment {
    private let buttonSize: CGSize
    private let baselineOffset: CGFloat

    @MainActor
    private static let transparentPixel: PlatformImage = {
        #if os(macOS)
        NSImage(size: NSSize(width: 1, height: 1))
        #else
        UIGraphicsImageRenderer(size: CGSize(width: 1, height: 1)).image { _ in }
        #endif
    }()

    @MainActor
    init(font: PlatformFont) {
        let height = max(InlineCopyButton.height, ceil(font.capHeight + 6))
        self.buttonSize = CGSize(width: InlineCopyButton.width, height: height)
        self.baselineOffset = (font.capHeight - height) / 2
        super.init(data: nil, ofType: nil)
        self.image = Self.transparentPixel
    }

    required init?(coder: NSCoder) {
        self.buttonSize = CGSize(width: InlineCopyButton.width, height: InlineCopyButton.height)
        self.baselineOffset = 0
        super.init(coder: coder)
    }

    override func attachmentBounds(
        for textContainer: NSTextContainer?,
        proposedLineFragment lineFrag: CGRect,
        glyphPosition position: CGPoint,
        characterIndex charIndex: Int
    ) -> CGRect {
        CGRect(x: 0, y: baselineOffset, width: buttonSize.width, height: buttonSize.height)
    }
}

extension MarkdownPlatformTextView {
    /// One button per code block and one inline button per inline code span, link or command.
    fileprivate func resetCopyButtons() {
        copyButtons.forEach { $0.removeFromSuperview() }
        copyButtons = []
        inlineCopyButtons.forEach { $0.removeFromSuperview() }
        inlineCopyButtons = []
        let all = NSRange(location: 0, length: markdownStorage.length)
        markdownStorage.enumerateAttribute(.codeToCopy, in: all) { value, range, _ in
            guard let code = value as? String else { return }
            let button = CodeCopyButton.make(code: code, range: range)
            copyButtons.append(button)
            addSubview(button)
        }
        markdownStorage.enumerateAttribute(.inlineCopyTarget, in: all) { value, range, _ in
            guard let target = value as? InlineCopyTarget else { return }
            let button = InlineCopyButton.make(text: target.text, name: target.name, range: range)
            inlineCopyButtons.append(button)
            addSubview(button)
        }
        #if os(macOS)
        needsLayout = true
        #else
        setNeedsLayout()
        #endif
    }

    /// Puts each code-block button in the top right corner of its block's background and each
    /// inline copy button directly over its spacer attachment.
    fileprivate func placeCopyButtons() {
        guard (!copyButtons.isEmpty || !inlineCopyButtons.isEmpty),
              let layout = markdownStorage.layoutManagers.first,
              let container = layout.textContainers.first else { return }
        layout.ensureLayout(for: container)
        #if os(macOS)
        let origin = textContainerOrigin
        #else
        let origin = CGPoint(x: textContainerInset.left, y: textContainerInset.top)
        #endif
        for button in copyButtons {
            let glyphs = layout.glyphRange(forCharacterRange: button.range, actualCharacterRange: nil)
            guard glyphs.length > 0 else { continue }
            // Its first line; the used rect leaves out the gap above the block.
            let line = layout.lineFragmentUsedRect(forGlyphAt: glyphs.location, effectiveRange: nil)
            let size = CGSize(width: button.shownWidth, height: line.height + 2 * MarkdownText.codePadding)
            let frame = CGRect(
                x: origin.x + container.size.width - size.width,
                y: origin.y + line.minY - MarkdownText.codePadding,
                width: size.width, height: size.height
            )
            if button.frame != frame { button.frame = frame }
        }
        for button in inlineCopyButtons {
            let glyphs = layout.glyphRange(forCharacterRange: button.range, actualCharacterRange: nil)
            guard glyphs.length > 0 else { continue }
            let rect = layout.boundingRect(forGlyphRange: glyphs, in: container)
            let frame = rect.offsetBy(dx: origin.x, dy: origin.y)
            if button.frame != frame { button.frame = frame }
        }
    }
}

#if os(macOS)
private typealias PlatformButton = NSButton
#else
private typealias PlatformButton = UIButton
#endif

/// A code block's copy button: an icon that reads "Copied" for a moment after a copy, like
/// CopyButton's badge. Native, because it lives inside the text view.
private final class CodeCopyButton: PlatformButton {
    /// The room the code leaves for the button.
    static let width: CGFloat = 40
    private static let copiedWidth: CGFloat = 92

    private(set) var range = NSRange()
    private var code = ""
    private var showsCopied = false
    private var reset: Task<Void, Never>?

    var shownWidth: CGFloat { showsCopied ? Self.copiedWidth : Self.width }

    static func make(code: String, range: NSRange) -> CodeCopyButton {
        let button = CodeCopyButton(frame: .zero)
        button.code = code
        button.range = range
        #if os(macOS)
        button.isBordered = false
        button.target = button
        button.action = #selector(copyCode)
        button.toolTip = "Copy code"
        button.setAccessibilityLabel("Copy code")
        #else
        button.addTarget(button, action: #selector(copyCode), for: .touchUpInside)
        button.accessibilityLabel = "Copy code"
        #endif
        button.show()
        return button
    }

    #if os(iOS)
    /// A finger needs more height than one line of code has.
    override func point(inside point: CGPoint, with event: UIEvent?) -> Bool {
        bounds.insetBy(dx: 0, dy: min(0, (bounds.height - 44) / 2)).contains(point)
    }
    #endif

    @objc private func copyCode() {
        Pasteboard.copy(code)
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        #endif
        setCopied(true)
        reset?.cancel()
        reset = Task { [weak self] in
            try? await Task.sleep(for: copiedBadgeDuration)
            guard !Task.isCancelled else { return }
            self?.setCopied(false)
        }
    }

    private func setCopied(_ copied: Bool) {
        showsCopied = copied
        show()
        #if os(macOS)
        superview?.needsLayout = true
        #else
        superview?.setNeedsLayout()
        #endif
    }

    private func show() {
        let symbol = showsCopied ? "checkmark" : "doc.on.doc"
        #if os(macOS)
        image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)
        title = showsCopied ? "Copied" : ""
        imagePosition = showsCopied ? .imageLeading : .imageOnly
        font = .preferredFont(forTextStyle: .caption1)
        contentTintColor = .controlAccentColor
        wantsLayer = true
        layer?.cornerRadius = 6
        layer?.backgroundColor = showsCopied ? NSColor.windowBackgroundColor.cgColor : nil
        #else
        var look = UIButton.Configuration.plain()
        look.image = UIImage(systemName: symbol)
        look.preferredSymbolConfigurationForImage = UIImage.SymbolConfiguration(textStyle: .footnote)
        look.imagePadding = 4
        look.contentInsets = .zero
        if showsCopied {
            // Over the code it covers while it is wider.
            look.background.backgroundColor = .secondarySystemBackground
            look.background.cornerRadius = 6
            look.attributedTitle = AttributedString(
                "Copied", attributes: AttributeContainer([.font: UIFont.preferredFont(forTextStyle: .caption1)])
            )
        }
        configuration = look
        #endif
    }
}

/// A compact copy icon placed inline right after an inline code span, link or command line.
/// Switches to a green checkmark in-place after copying so it never covers surrounding text.
private final class InlineCopyButton: PlatformButton {
    nonisolated static let width: CGFloat = 24
    nonisolated static let height: CGFloat = 20

    private(set) var range = NSRange()
    private var text = ""
    private var showsCopied = false
    private var reset: Task<Void, Never>?

    static func make(text: String, name: String, range: NSRange) -> InlineCopyButton {
        let button = InlineCopyButton(frame: .zero)
        button.text = text
        button.range = range
        #if os(macOS)
        button.isBordered = false
        button.target = button
        button.action = #selector(copyText)
        button.toolTip = "Copy \(name)"
        button.setAccessibilityLabel("Copy \(name)")
        #else
        button.addTarget(button, action: #selector(copyText), for: .touchUpInside)
        button.accessibilityLabel = "Copy \(name)"
        #endif
        button.show()
        return button
    }

    #if os(iOS)
    override func point(inside point: CGPoint, with event: UIEvent?) -> Bool {
        let dx = min(0, (bounds.width - 36) / 2)
        let dy = min(0, (bounds.height - 36) / 2)
        return bounds.insetBy(dx: dx, dy: dy).contains(point)
    }
    #endif

    @objc private func copyText() {
        Pasteboard.copy(text)
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        #endif
        showsCopied = true
        show()
        reset?.cancel()
        reset = Task { [weak self] in
            try? await Task.sleep(for: copiedBadgeDuration)
            guard !Task.isCancelled else { return }
            self?.showsCopied = false
            self?.show()
        }
    }

    private func show() {
        let symbol = showsCopied ? "checkmark" : "doc.on.doc"
        #if os(macOS)
        let config = NSImage.SymbolConfiguration(textStyle: .caption1)
        image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)?.withSymbolConfiguration(config)
        imagePosition = .imageOnly
        contentTintColor = showsCopied ? .systemGreen : .controlAccentColor
        #else
        var look = UIButton.Configuration.plain()
        look.image = UIImage(systemName: symbol)
        look.preferredSymbolConfigurationForImage = UIImage.SymbolConfiguration(textStyle: .caption1)
        look.contentInsets = .zero
        look.baseForegroundColor = showsCopied ? .systemGreen : nil
        configuration = look
        #endif
    }
}

// MARK: Drawing

/// What MarkdownLayoutManager draws behind a block's text.
private enum MarkdownDecoration: Int {
    case code, quote, rule

    static let key = NSAttributedString.Key("claudio.markdownDecoration")
}

/// Draws the background of code blocks, the bar of quotes and the line of rules.
private final class MarkdownLayoutManager: NSLayoutManager {
    override func drawBackground(forGlyphRange glyphsToShow: NSRange, at origin: CGPoint) {
        super.drawBackground(forGlyphRange: glyphsToShow, at: origin)
        guard let textStorage, let container = textContainers.first else { return }
        let shown = characterRange(forGlyphRange: glyphsToShow, actualGlyphRange: nil)
        let all = NSRange(location: 0, length: textStorage.length)
        textStorage.enumerateAttribute(MarkdownDecoration.key, in: shown) { value, part, _ in
            guard let raw = value as? Int, let decoration = MarkdownDecoration(rawValue: raw) else { return }
            // The whole block, even when only a part of it is redrawn.
            var block = NSRange()
            _ = textStorage.attribute(MarkdownDecoration.key, at: part.location, longestEffectiveRange: &block, in: all)
            let glyphs = glyphRange(forCharacterRange: block, actualCharacterRange: nil)
            var rect = CGRect.null
            enumerateLineFragments(forGlyphRange: glyphs) { _, used, _, _, _ in rect = rect.union(used) }
            guard !rect.isNull else { return }
            rect.origin.x = 0
            rect.size.width = container.size.width
            rect = rect.offsetBy(dx: origin.x, dy: origin.y)
            switch decoration {
            case .code:
                PlatformColor.secondaryText.withAlphaComponent(0.12).setFill()
                Self.fill(rect.insetBy(dx: 0, dy: -MarkdownText.codePadding), radius: 6)
            case .quote:
                PlatformColor.secondaryText.withAlphaComponent(0.5).setFill()
                Self.fill(CGRect(x: rect.minX, y: rect.minY, width: 3, height: rect.height), radius: 1.5)
            case .rule:
                PlatformColor.secondaryText.withAlphaComponent(0.3).setFill()
                Self.fill(CGRect(x: rect.minX, y: rect.midY, width: rect.width, height: 1), radius: 0)
            }
        }
    }

    private static func fill(_ rect: CGRect, radius: CGFloat) {
        #if os(macOS)
        NSBezierPath(roundedRect: rect, xRadius: radius, yRadius: radius).fill()
        #else
        UIBezierPath(roundedRect: rect, cornerRadius: radius).fill()
        #endif
    }
}

// MARK: Attributed text

/// MarkdownText blocks as one attributed string, in MarkdownTextView's fonts and colours.
@MainActor private enum MarkdownAttributedText {
    #if os(macOS)
    static let maxTableCharacters = 70
    #else
    static let maxTableCharacters = 36
    #endif

    static func make(_ blocks: [MarkdownText.Block], prominent: Bool) -> NSAttributedString {
        let out = NSMutableAttributedString()
        var previous: MarkdownText.Block?
        for block in blocks {
            if previous != nil { out.append(NSAttributedString(string: "\n")) }
            append(block, gap: MarkdownText.gap(above: block, after: previous), prominent: prominent, to: out)
            previous = block
        }
        return out
    }

    private static func append(_ block: MarkdownText.Block, gap: CGFloat, prominent: Bool, to out: NSMutableAttributedString) {
        let body = PlatformFont.preferredFont(forTextStyle: prominent ? .headline : .body)
        switch block {
        case let .heading(level, text):
            add(inline(text, font: headingFont(level)), gap: gap, to: out)
        case let .paragraph(text):
            add(paragraphOrCommands(text, font: body), gap: gap, to: out)
        case let .listItem(marker, indent, text):
            let item = NSMutableAttributedString(string: marker + " ", attributes: [.font: body, .foregroundColor: PlatformColor.primaryText])
            let start = CGFloat(indent) * 16
            let hanging = start + ceil(item.size().width)
            item.append(paragraphOrCommands(text, font: body))
            add(item, gap: gap, to: out) { style, isFirst in
                style.firstLineHeadIndent = isFirst ? start : hanging
                style.headIndent = hanging
            }
        case let .code(_, code):
            let size = PlatformFont.preferredFont(forTextStyle: .callout).pointSize
            // A space keeps the line, and its background, of an empty block.
            let text = NSMutableAttributedString(string: code.isEmpty ? " " : code, attributes: [
                .font: PlatformFont.monospacedSystemFont(ofSize: size, weight: .regular),
                .foregroundColor: PlatformColor.primaryText,
                MarkdownDecoration.key: MarkdownDecoration.code.rawValue,
            ])
            let copyable = !CopyableText.isBlank(code)
            if copyable {
                text.addAttribute(.codeToCopy, value: code, range: NSRange(location: 0, length: text.length))
            }
            add(text, gap: gap, to: out) { style, _ in
                style.firstLineHeadIndent = 8
                style.headIndent = 8
                style.tailIndent = copyable ? -CodeCopyButton.width : -8
            }
        case let .quote(text):
            let quote = NSMutableAttributedString(attributedString: inline(text, font: body, color: .secondaryText))
            quote.addAttribute(MarkdownDecoration.key, value: MarkdownDecoration.quote.rawValue, range: NSRange(location: 0, length: quote.length))
            add(quote, gap: gap, to: out) { style, _ in
                style.firstLineHeadIndent = 10
                style.headIndent = 10
            }
        case let .table(rows):
            switch MarkdownText.tableLayout(rows, maxCharacters: maxTableCharacters) {
            case let .columns(rows): addColumns(rows, gap: gap, to: out)
            case let .records(records): addRecords(records, gap: gap, to: out)
            }
        case .rule:
            let line = NSAttributedString(string: " ", attributes: [.font: body, MarkdownDecoration.key: MarkdownDecoration.rule.rawValue])
            add(line, gap: gap, to: out)
        }
    }

    private static func addColumns(_ rows: [[String]], gap: CGFloat, to out: NSMutableAttributedString) {
        let font = PlatformFont.preferredFont(forTextStyle: .callout)
        let cells = rows.enumerated().map { index, row in
            row.map { inline($0, font: index == 0 ? font.adding(bold: true) : font) }
        }
        var stops: [NSTextTab] = []
        var x: CGFloat = 0
        for column in (cells.first ?? []).indices.dropLast() {
            x += ceil(cells.map { $0[column].size().width }.max() ?? 0) + 12
            stops.append(NSTextTab(textAlignment: .left, location: x))
        }
        let table = NSMutableAttributedString()
        for (index, row) in cells.enumerated() {
            if index > 0 { table.append(NSAttributedString(string: "\n")) }
            for (column, cell) in row.enumerated() {
                if column > 0 { table.append(NSAttributedString(string: "\t", attributes: [.font: font])) }
                table.append(cell)
            }
        }
        add(table, gap: gap, lineGap: 4, to: out) { style, _ in style.tabStops = stops }
    }

    private static func addRecords(_ records: [[MarkdownText.TableField]], gap: CGFloat, to out: NSMutableAttributedString) {
        let font = PlatformFont.preferredFont(forTextStyle: .callout)
        for (index, record) in records.enumerated() {
            if index > 0 { out.append(NSAttributedString(string: "\n")) }
            let text = NSMutableAttributedString()
            for (index, field) in record.enumerated() {
                if index > 0 { text.append(NSAttributedString(string: "\n")) }
                if !field.label.isEmpty {
                    text.append(inline(field.label + ": ", font: font.adding(bold: true)))
                }
                text.append(inline(field.value, font: font))
            }
            add(text, gap: index == 0 ? gap : 8, to: out)
        }
    }

    /// Appends a block. Only its first line gets the gap, so its own line breaks stay tight.
    private static func add(
        _ text: NSAttributedString, gap: CGFloat, lineGap: CGFloat = 0, to out: NSMutableAttributedString,
        style configure: (NSMutableParagraphStyle, _ isFirst: Bool) -> Void = { _, _ in }
    ) {
        let start = out.length
        out.append(text)
        let string = out.string as NSString
        var location = start
        while location < string.length {
            let line = string.paragraphRange(for: NSRange(location: location, length: 0))
            let style = NSMutableParagraphStyle()
            style.paragraphSpacingBefore = location == start ? gap : lineGap
            configure(style, location == start)
            out.addAttribute(.paragraphStyle, value: style, range: line)
            location = NSMaxRange(line)
        }
    }

    /// Renders a paragraph or list item's text, placing an inline copy button at the end of
    /// each plain shell command line when the whole block is commands (CopyableText.commandLines).
    private static func paragraphOrCommands(_ text: String, font: PlatformFont) -> NSAttributedString {
        guard let lines = CopyableText.commandLines(in: text) else {
            return inline(text, font: font)
        }
        let out = NSMutableAttributedString()
        for (index, item) in lines.enumerated() {
            if index > 0 { out.append(NSAttributedString(string: "\n", attributes: [.font: font])) }
            switch item {
            case let .intro(line):
                out.append(inline(line, font: font))
            case let .command(line, command):
                out.append(inline(line, font: font))
                out.append(inlineCopyAttachment(text: command, name: "command", font: font))
            }
        }
        return out
    }

    /// Inline Markdown (MarkdownTextView.inline, so links are sanitized) in platform attributes,
    /// with an inline copy button right after each link and inline code span.
    private static func inline(_ text: String, font: PlatformFont, color: PlatformColor = .primaryText) -> NSAttributedString {
        let parsed = MarkdownTextView.inline(text)
        let runs = Array(parsed.runs)
        let out = NSMutableAttributedString()
        var pendingCode = ""
        for (index, run) in runs.enumerated() {
            let intent = run.inlinePresentationIntent ?? []
            var runFont = font
            if intent.contains(.code) {
                runFont = .monospacedSystemFont(ofSize: font.pointSize * 0.94, weight: .regular)
            }
            runFont = runFont.adding(bold: intent.contains(.stronglyEmphasized), italic: intent.contains(.emphasized))
            var attributes: [NSAttributedString.Key: Any] = [.font: runFont, .foregroundColor: color]
            if intent.contains(.code) { attributes[.backgroundColor] = PlatformColor.secondaryText.withAlphaComponent(0.12) }
            if intent.contains(.strikethrough) { attributes[.strikethroughStyle] = NSUnderlineStyle.single.rawValue }
            if let link = run.link { attributes[.link] = link }
            let slice = String(parsed[run.range].characters)
            out.append(NSAttributedString(string: slice, attributes: attributes))

            let next = index + 1 < runs.count ? runs[index + 1] : nil
            if let link = run.link {
                pendingCode = ""
                if next?.link != link {
                    out.append(inlineCopyAttachment(text: link.absoluteString, name: "link", font: font))
                }
            } else if intent.contains(.code) {
                pendingCode += slice
                let nextIsPlainCode = next != nil && next?.link == nil && (next?.inlinePresentationIntent ?? []).contains(.code)
                if !nextIsPlainCode {
                    if !CopyableText.isBlank(pendingCode) {
                        out.append(inlineCopyAttachment(text: pendingCode, name: "code", font: font))
                    }
                    pendingCode = ""
                }
            } else {
                pendingCode = ""
            }
        }
        return out
    }

    private static func inlineCopyAttachment(text: String, name: String, font: PlatformFont) -> NSAttributedString {
        let out = NSMutableAttributedString(string: "\u{2060}", attributes: [.font: font])
        let attachment = InlineCopySpacerAttachment(font: font)
        let placeholder = NSMutableAttributedString(attachment: attachment)
        placeholder.addAttributes([
            .inlineCopyTarget: InlineCopyTarget(text: text, name: name),
            .font: font,
        ], range: NSRange(location: 0, length: placeholder.length))
        out.append(placeholder)
        return out
    }

    private static func headingFont(_ level: Int) -> PlatformFont {
        switch level {
        case 1: .preferredFont(forTextStyle: .title3).adding(bold: true)
        case 2: .preferredFont(forTextStyle: .headline)
        default: .preferredFont(forTextStyle: .subheadline).adding(bold: true)
        }
    }
}

private extension PlatformColor {
    #if os(macOS)
    static var primaryText: NSColor { .labelColor }
    static var secondaryText: NSColor { .secondaryLabelColor }
    #else
    static var primaryText: UIColor { .label }
    static var secondaryText: UIColor { .secondaryLabel }
    #endif
}

private extension PlatformFont {
    func adding(bold: Bool = false, italic: Bool = false) -> PlatformFont {
        guard bold || italic else { return self }
        var traits = fontDescriptor.symbolicTraits
        #if os(macOS)
        if bold { traits.insert(.bold) }
        if italic { traits.insert(.italic) }
        return NSFont(descriptor: fontDescriptor.withSymbolicTraits(traits), size: pointSize) ?? self
        #else
        if bold { traits.insert(.traitBold) }
        if italic { traits.insert(.traitItalic) }
        return fontDescriptor.withSymbolicTraits(traits).map { UIFont(descriptor: $0, size: pointSize) } ?? self
        #endif
    }
}
