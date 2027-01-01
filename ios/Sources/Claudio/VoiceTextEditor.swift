#if os(iOS)
import ClaudioCore
import SwiftUI
import UIKit

/// Imperative bridge between `VoiceTaskSheet` and its single native `UITextView` on iOS.
///
/// Speech updates write only the tracked dictation range at the bottom of `NSTextStorage`
/// through `DictationDocument`, without pushing `text` back from SwiftUI or juggling focus.
@MainActor
final class VoiceTextEditorController: NSObject, UITextViewDelegate {
    enum SkillKey {
        case up, down, tab, `return`, escape
    }

    weak var textView: VoiceKeyTextView?
    private(set) var document = DictationDocument()

    var onTextChanged: ((String) -> Void)?
    var onCaretChanged: ((Int?) -> Void)?
    var onEditingChanged: ((Bool) -> Void)?
    var onReturnPressed: (() -> Bool)?
    var onCommandReturn: (() -> Void)?
    var onSkillKey: ((SkillKey) -> Bool)?
    /// Whether a pasted image can be attached now, and the paste itself: false leaves it to the
    /// text view.
    var canPasteImages: (() -> Bool)?
    var onPasteImages: (() -> Bool)?
    var onLog: ((String, [String: String]) -> Void)?

    private var isApplyingProgrammaticEdit = false
    private var isProgrammaticFocus = false
    private var allowNextNewline = false
    private var flushTask: Task<Void, Never>?

    var text: String { document.text }
    var isFocused: Bool { textView?.isFirstResponder == true }

    var currentSelectionUTF16: Range<Int>? {
        guard let tv = textView else { return nil }
        let r = tv.selectedRange
        guard r.location != NSNotFound else { return nil }
        return r.location..<(r.location + r.length)
    }

    func attach(_ tv: VoiceKeyTextView) {
        textView = tv
        tv.delegate = self
        tv.onHardwareKey = { [weak self] key in
            self?.handleHardwareKey(key) ?? false
        }
        tv.canPasteImages = { [weak self] in self?.canPasteImages?() ?? false }
        tv.onPasteImages = { [weak self] in self?.onPasteImages?() ?? false }
        if tv.text != document.text {
            setFullTextOnView(document.text)
        }
        tv.updatePlaceholderVisibility()
    }

    func startRecording() {
        flushTask?.cancel()
        flushTask = nil
        document.startRecording()
    }

    func stopRecording() {
        flushTask?.cancel()
        flushTask = nil
        document.stopRecording()
    }

    func reset(to newText: String) {
        flushTask?.cancel()
        flushTask = nil
        document.reset(to: newText)
        setFullTextOnView(newText)
        onTextChanged?(newText)
    }

    func applySpeech(_ transcript: MemaLiveTranscript) {
        syncMarkedText()
        let t = now()
        let outcome = document.apply(transcript, selectionUTF16: currentSelectionUTF16, now: t)
        switch outcome {
        case .written(let patch):
            applyPatchToTextView(patch, scrollToEndIfUnfocused: true)
            onTextChanged?(document.text)
            log("speech.written", ["words": String(transcript.wordCount)])
        case .held(let reason):
            scheduleFlushIfNeeded(now: t)
            log("speech.held", ["words": String(transcript.wordCount), "reason": reason.rawValue])
        case .unchanged:
            break
        }
    }

    func finishDictation(merging whole: String) {
        flushTask?.cancel()
        flushTask = nil
        if let patch = document.finish(merging: whole, selectionUTF16: currentSelectionUTF16) {
            applyPatchToTextView(patch, scrollToEndIfUnfocused: true)
            onTextChanged?(document.text)
        }
    }

    func replaceRange(_ rangeUTF16: Range<Int>, with replacement: String, caretUTF16: Int? = nil) {
        var patch = document.replaceUserRange(rangeUTF16, with: replacement)
        if let caretUTF16 {
            patch.adjustedSelectionUTF16 = caretUTF16..<caretUTF16
        }
        applyPatchToTextView(patch, scrollToEndIfUnfocused: false, forceSelection: true)
        onTextChanged?(document.text)
        if let sel = patch.adjustedSelectionUTF16, sel.isEmpty {
            onCaretChanged?(sel.lowerBound)
            log("field.caret", ["offset": String(sel.lowerBound), "set": "true"])
        }
    }

    func focus(atEnd: Bool = false) {
        guard let tv = textView else { return }
        isProgrammaticFocus = true
        defer { isProgrammaticFocus = false }
        if !tv.isFirstResponder {
            log("field.programmaticFocus", ["atEnd": String(atEnd)])
            tv.becomeFirstResponder()
        }
        if atEnd {
            let end = tv.textStorage.length
            tv.selectedRange = NSRange(location: end, length: 0)
        }
    }

    func resignFocus() {
        textView?.resignFirstResponder()
    }

    func logFields() -> [String: String] {
        document.logFields(selectionUTF16: currentSelectionUTF16, isFocused: isFocused, now: now())
    }

    // MARK: - UITextViewDelegate

    func textViewDidBeginEditing(_ textView: UITextView) {
        syncMarkedText()
        let t = now()
        if isProgrammaticFocus {
            document.writeGuard.noteEditingBegan(now: t)
        } else {
            let froze = document.beginUserEditing(now: t)
            if froze { log("speech.frozen", ["reason": "editingBegan"]) }
        }
        log("field.editingBegan")
        onEditingChanged?(true)
        reportCaret(of: textView)
        scheduleFlushIfNeeded(now: t)
    }

    func textViewDidEndEditing(_ textView: UITextView) {
        document.endUserEditing()
        log("field.editingEnded")
        onEditingChanged?(false)
        onCaretChanged?(nil)
        flushPendingNow()
    }

    func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
        if isApplyingProgrammaticEdit { return true }
        if text == "\n" {
            if allowNextNewline {
                allowNextNewline = false
                return true
            }
            if onSkillKey?(.return) == true { return false }
            if onReturnPressed?() == true { return false }
            return true
        }
        return true
    }

    func textViewDidChange(_ textView: UITextView) {
        if isApplyingProgrammaticEdit { return }
        (textView as? VoiceKeyTextView)?.updatePlaceholderVisibility()
        syncMarkedText()
        let t = now()
        let froze = document.syncUserText(textView.text ?? "", now: t)
        if froze { log("speech.frozen", ["reason": "userEdit"]) }
        log("field.textChanged")
        onTextChanged?(document.text)
        reportCaret(of: textView)
        scheduleFlushIfNeeded(now: t)
    }

    func textViewDidChangeSelection(_ textView: UITextView) {
        if isApplyingProgrammaticEdit { return }
        syncMarkedText()
        let t = now()
        let r = textView.selectedRange
        if r.location != NSNotFound {
            let sel = r.location..<(r.location + r.length)
            let froze = document.userSelectionChanged(to: sel, isFocused: textView.isFirstResponder, now: t)
            if froze { log("speech.frozen", ["reason": "selection"]) }
        }
        log("field.selectionChanged")
        reportCaret(of: textView)
        scheduleFlushIfNeeded(now: t)
    }

    func scrollViewWillBeginDragging(_ scrollView: UIScrollView) {
        document.writeGuard.setUserInteracting(true)
    }

    func scrollViewDidEndDragging(_ scrollView: UIScrollView, willDecelerate decelerate: Bool) {
        if !decelerate {
            document.writeGuard.setUserInteracting(false)
            flushPendingNow()
        }
    }

    func scrollViewDidEndDecelerating(_ scrollView: UIScrollView) {
        document.writeGuard.setUserInteracting(false)
        flushPendingNow()
    }

    func textViewWritingToolsWillBegin(_ textView: UITextView) {
        document.writeGuard.setWritingToolsActive(true)
        log("field.writingTools", ["active": "true"])
    }

    func textViewWritingToolsDidEnd(_ textView: UITextView) {
        document.writeGuard.setWritingToolsActive(false)
        log("field.writingTools", ["active": "false"])
        flushPendingNow()
    }

    // MARK: - Private helpers

    private func handleHardwareKey(_ key: VoiceKeyTextView.HardwareKey) -> Bool {
        switch key {
        case .returnKey(let shift, let command):
            if command {
                onCommandReturn?()
                return true
            }
            if shift {
                allowNextNewline = true
                return false
            }
            if onSkillKey?(.return) == true { return true }
            return onReturnPressed?() ?? false
        case .upArrow:
            return onSkillKey?(.up) ?? false
        case .downArrow:
            return onSkillKey?(.down) ?? false
        case .tab:
            return onSkillKey?(.tab) ?? false
        case .escape:
            return onSkillKey?(.escape) ?? false
        }
    }

    private func syncMarkedText() {
        document.writeGuard.setMarkedText(textView?.markedTextRange != nil)
    }

    private func reportCaret(of tv: UITextView) {
        guard tv.isFirstResponder else {
            onCaretChanged?(nil)
            return
        }
        let r = tv.selectedRange
        if r.location != NSNotFound, r.length == 0 {
            onCaretChanged?(r.location)
        } else {
            onCaretChanged?(nil)
        }
    }

    private func scheduleFlushIfNeeded(now t: TimeInterval) {
        flushTask?.cancel()
        flushTask = nil
        guard document.hasPendingTranscript,
              let delay = document.writeGuard.nextCheckDelay(at: t) else { return }
        let ms = max(10, Int((delay * 1000).rounded(.up)))
        flushTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(ms))
            guard !Task.isCancelled else { return }
            self?.flushPendingNow()
        }
    }

    private func flushPendingNow() {
        flushTask?.cancel()
        flushTask = nil
        guard document.hasPendingTranscript else { return }
        syncMarkedText()
        let t = now()
        switch document.flushPending(selectionUTF16: currentSelectionUTF16, now: t) {
        case .written(let patch):
            applyPatchToTextView(patch, scrollToEndIfUnfocused: true)
            onTextChanged?(document.text)
            log("speech.flushed")
        case .held:
            scheduleFlushIfNeeded(now: t)
        case .unchanged:
            break
        }
    }

    private func setFullTextOnView(_ newText: String) {
        guard let tv = textView else { return }
        isApplyingProgrammaticEdit = true
        defer { isApplyingProgrammaticEdit = false }
        tv.text = newText
        tv.updatePlaceholderVisibility()
    }

    private func applyPatchToTextView(
        _ patch: DictationDocument.TextPatch,
        scrollToEndIfUnfocused: Bool,
        forceSelection: Bool = false
    ) {
        guard let tv = textView else { return }
        let wasFocused = tv.isFirstResponder
        let savedOffset = tv.contentOffset
        let storage = tv.textStorage
        let loc = max(0, min(patch.rangeUTF16.lowerBound, storage.length))
        let len = max(0, min(patch.rangeUTF16.upperBound, storage.length) - loc)

        isApplyingProgrammaticEdit = true
        defer { isApplyingProgrammaticEdit = false }

        let attrs: [NSAttributedString.Key: Any] = [
            .font: UIFont.preferredFont(forTextStyle: .title3),
            .foregroundColor: UIColor.label,
        ]
        storage.beginEditing()
        storage.replaceCharacters(
            in: NSRange(location: loc, length: len),
            with: NSAttributedString(string: patch.replacement, attributes: attrs)
        )
        storage.endEditing()
        tv.updatePlaceholderVisibility()

        if forceSelection || wasFocused {
            if let adj = patch.adjustedSelectionUTF16 {
                let cLoc = max(0, min(adj.lowerBound, storage.length))
                let cLen = max(0, min(adj.upperBound, storage.length) - cLoc)
                let desired = NSRange(location: cLoc, length: cLen)
                if tv.selectedRange != desired {
                    tv.selectedRange = desired
                }
            }
            if wasFocused && !forceSelection && tv.contentOffset != savedOffset {
                tv.setContentOffset(savedOffset, animated: false)
            }
        } else if scrollToEndIfUnfocused {
            tv.layoutIfNeeded()
            let bottomY = max(0, tv.contentSize.height - tv.bounds.height + tv.contentInset.bottom)
            if bottomY > tv.contentOffset.y + 1 {
                tv.setContentOffset(CGPoint(x: tv.contentOffset.x, y: bottomY), animated: false)
                log("tick.scrollToTail")
            }
        }
    }

    private func log(_ kind: String, _ extra: [String: String] = [:]) {
        onLog?(kind, extra)
    }

    private func now() -> TimeInterval {
        ProcessInfo.processInfo.systemUptime
    }
}

/// `UITextView` with hardware keyboard interception and an inset-aligned Dynamic Type placeholder.
final class VoiceKeyTextView: UITextView {
    enum HardwareKey {
        case returnKey(shift: Bool, command: Bool)
        case upArrow
        case downArrow
        case tab
        case escape
    }

    var onHardwareKey: ((HardwareKey) -> Bool)?
    var canPasteImages: (() -> Bool)?
    var onPasteImages: (() -> Bool)?

    private let placeholderLabel: UILabel = {
        let label = UILabel()
        label.font = UIFont.preferredFont(forTextStyle: .title3)
        label.adjustsFontForContentSizeCategory = true
        label.textColor = .placeholderText
        label.numberOfLines = 0
        label.isAccessibilityElement = false
        return label
    }()

    var placeholderText: String = "" {
        didSet {
            guard placeholderText != oldValue else { return }
            placeholderLabel.text = placeholderText
            accessibilityHint = placeholderText
            setNeedsLayout()
        }
    }

    override init(frame: CGRect, textContainer: NSTextContainer?) {
        super.init(frame: frame, textContainer: textContainer)
        backgroundColor = .clear
        font = UIFont.preferredFont(forTextStyle: .title3)
        adjustsFontForContentSizeCategory = true
        textColor = .label
        returnKeyType = .send
        isScrollEnabled = true
        alwaysBounceVertical = true
        textContainerInset = UIEdgeInsets(top: 12, left: 7, bottom: 12, right: 7)
        accessibilityLabel = "Task prompt"
        addSubview(placeholderLabel)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        let pad = textContainer.lineFragmentPadding
        let x = textContainerInset.left + pad
        let y = textContainerInset.top
        let width = max(0, bounds.width - x - textContainerInset.right - pad)
        let size = placeholderLabel.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude))
        placeholderLabel.frame = CGRect(x: x, y: y, width: width, height: size.height)
    }

    func updatePlaceholderVisibility() {
        placeholderLabel.isHidden = !(text ?? "").isEmpty
    }

    /// A plain text view offers no Paste for an image, in the edit menu or for Cmd+V.
    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        if action == #selector(paste(_:)), canPasteImages?() == true { return true }
        return super.canPerformAction(action, withSender: sender)
    }

    override func paste(_ sender: Any?) {
        if onPasteImages?() == true { return }
        super.paste(sender)
    }

    override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        var unhandled = Set<UIPress>()
        for press in presses {
            guard let key = press.key else {
                unhandled.insert(press)
                continue
            }
            let handled: Bool
            switch key.keyCode {
            case .keyboardReturnOrEnter:
                let shift = key.modifierFlags.contains(.shift)
                let command = key.modifierFlags.contains(.command)
                handled = onHardwareKey?(.returnKey(shift: shift, command: command)) ?? false
            case .keyboardUpArrow:
                handled = onHardwareKey?(.upArrow) ?? false
            case .keyboardDownArrow:
                handled = onHardwareKey?(.downArrow) ?? false
            case .keyboardTab:
                handled = onHardwareKey?(.tab) ?? false
            case .keyboardEscape:
                handled = onHardwareKey?(.escape) ?? false
            default:
                handled = false
            }
            if !handled {
                unhandled.insert(press)
            }
        }
        if !unhandled.isEmpty {
            super.pressesBegan(unhandled, with: event)
        }
    }
}

/// SwiftUI wrapper for the single native `UITextView` in the iOS New Task sheet.
struct VoiceTextEditor: UIViewRepresentable {
    var controller: VoiceTextEditorController
    var placeholder: String
    var isEditable: Bool

    func makeUIView(context: Context) -> VoiceKeyTextView {
        let tv = VoiceKeyTextView()
        tv.placeholderText = placeholder
        tv.isEditable = isEditable
        tv.isUserInteractionEnabled = isEditable
        controller.attach(tv)
        return tv
    }

    func updateUIView(_ uiView: VoiceKeyTextView, context: Context) {
        if uiView.placeholderText != placeholder {
            uiView.placeholderText = placeholder
        }
        if uiView.isEditable != isEditable {
            uiView.isEditable = isEditable
            uiView.isUserInteractionEnabled = isEditable
        }
    }
}
#endif
