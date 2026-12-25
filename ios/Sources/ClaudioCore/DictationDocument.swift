import Foundation

/// Decides when programmatic speech writes into the single focused `UITextView` must wait so
/// they do not collide with UIKit's keyboard / autocorrection / IME / Writing Tools state.
///
/// On iOS, `markedTextRange != nil` covers IME composition and some provisional suggestions,
/// but iOS 17/18 autocorrection and predictive text also run asynchronous tasks on
/// `UIKeyboardTaskQueue` while `markedTextRange == nil` (especially right after a tap begins
/// editing, right after a keystroke, or after moving the caret onto a word). Holding speech
/// writes across both active composition flags and short settle cooldowns avoids mutating
/// `NSTextStorage` mid-autocorrection.
public struct DictationWriteGuard: Equatable, Sendable {
    public static let beginEditingCooldown: TimeInterval = 0.45
    public static let typingCooldown: TimeInterval = 0.35
    public static let selectionCooldown: TimeInterval = 0.30

    public enum Reason: String, Equatable, Sendable {
        case markedText
        case writingTools
        case userInteracting
        case keyboardSettle
    }

    public private(set) var hasMarkedText = false
    public private(set) var isWritingToolsActive = false
    public private(set) var isUserInteracting = false
    public private(set) var holdUntil: TimeInterval = 0

    public init() {}

    /// Why speech writes must wait at monotonic time `now`, or `nil` when safe to write.
    public func holdReason(at now: TimeInterval) -> Reason? {
        if hasMarkedText { return .markedText }
        if isWritingToolsActive { return .writingTools }
        if isUserInteracting { return .userInteracting }
        if now < holdUntil { return .keyboardSettle }
        return nil
    }

    public func shouldHold(at now: TimeInterval) -> Bool {
        holdReason(at: now) != nil
    }

    /// Seconds until the timed settle window expires, or `nil` when no timed wait is needed
    /// (either already clear, or blocked on an indefinite state like `hasMarkedText`).
    public func nextCheckDelay(at now: TimeInterval) -> TimeInterval? {
        guard !hasMarkedText, !isWritingToolsActive, !isUserInteracting else { return nil }
        let remaining = holdUntil - now
        return remaining > 0 ? remaining : nil
    }

    public mutating func noteEditingBegan(now: TimeInterval) {
        holdUntil = max(holdUntil, now + Self.beginEditingCooldown)
    }

    public mutating func noteUserEdited(now: TimeInterval) {
        holdUntil = max(holdUntil, now + Self.typingCooldown)
    }

    public mutating func noteSelectionChanged(now: TimeInterval) {
        holdUntil = max(holdUntil, now + Self.selectionCooldown)
    }

    public mutating func noteEditingEnded() {
        hasMarkedText = false
        isWritingToolsActive = false
        holdUntil = 0
    }

    public mutating func setMarkedText(_ active: Bool) {
        hasMarkedText = active
    }

    public mutating func setWritingToolsActive(_ active: Bool) {
        isWritingToolsActive = active
    }

    public mutating func setUserInteracting(_ active: Bool) {
        isUserInteracting = active
    }
}

/// Pure text, dictation-range, caret-adjustment, and hold state for a single native text view
/// (`UITextView`) on iOS.
///
/// While recording, speech writes only `dictationRangeUTF16` at the end of `text`
/// (`dictationRangeUTF16.upperBound == text.utf16.count`). When the user taps to edit, moves
/// the caret into the dictation range, or edits inside it, the words dictated so far are
/// frozen in place (`consumedWords` advances, `dictationRangeUTF16` becomes empty at the end)
/// and subsequent speech continues on a new line below without moving the user's caret.
public struct DictationDocument: Equatable, Sendable {
    /// A targeted UTF-16 replacement to apply to `NSTextStorage`, plus the selection to keep.
    public struct TextPatch: Equatable, Sendable {
        public var rangeUTF16: Range<Int>
        public var replacement: String
        public var adjustedSelectionUTF16: Range<Int>?

        public init(rangeUTF16: Range<Int>, replacement: String, adjustedSelectionUTF16: Range<Int>?) {
            self.rangeUTF16 = rangeUTF16
            self.replacement = replacement
            self.adjustedSelectionUTF16 = adjustedSelectionUTF16
        }
    }

    public enum SpeechOutcome: Equatable, Sendable {
        case written(TextPatch)
        case held(DictationWriteGuard.Reason)
        case unchanged
    }

    public private(set) var text: String
    public private(set) var isRecording = false
    /// UTF-16 range of the live dictation tail at the end of `text`; nil when not recording.
    public private(set) var dictationRangeUTF16: Range<Int>?
    /// Words of the current recording already frozen into user-owned text.
    public private(set) var consumedWords = 0
    public var writeGuard = DictationWriteGuard()
    private var pendingTranscript: MemaLiveTranscript?

    public init(text: String = "") {
        self.text = text
    }

    public var hasPendingTranscript: Bool { pendingTranscript != nil }

    /// The current live-dictated substring, or `""` when not recording or empty.
    public var dictationText: String {
        guard let range = dictationRangeUTF16, !range.isEmpty else { return "" }
        return Self.substring(of: text, utf16: range)
    }

    /// Starts a fresh dictation range at the end of `text`.
    public mutating func startRecording() {
        if isRecording { stopRecording() }
        isRecording = true
        consumedWords = 0
        pendingTranscript = nil
        let end = text.utf16.count
        dictationRangeUTF16 = end..<end
    }

    /// Stops recording without adding words; any text already shown stays in `text`.
    public mutating func stopRecording() {
        isRecording = false
        dictationRangeUTF16 = nil
        consumedWords = 0
        pendingTranscript = nil
    }

    /// Replaces the whole document (e.g. after Paste & Send or validation trim) and stops recording.
    public mutating func reset(to newText: String) {
        stopRecording()
        text = newText
    }

    /// Freezes the current live dictation range into user-owned text so subsequent speech
    /// continues on a new line below. Returns whether any live words were frozen.
    @discardableResult
    public mutating func freezeDictation() -> Bool {
        guard isRecording, let range = dictationRangeUTF16, !range.isEmpty else { return false }
        let spoken = Self.substring(of: text, utf16: range)
        consumedWords += MemaLiveTranscript.words(spoken).count
        let end = text.utf16.count
        dictationRangeUTF16 = end..<end
        return true
    }

    /// The user tapped the text view to begin editing: freezes any live words in place and
    /// starts the keyboard-settle hold window.
    @discardableResult
    public mutating func beginUserEditing(now: TimeInterval) -> Bool {
        writeGuard.noteEditingBegan(now: now)
        return freezeDictation()
    }

    /// The text view resigned first responder.
    public mutating func endUserEditing() {
        writeGuard.noteEditingEnded()
    }

    /// The user moved the caret or selection. If the selection enters or touches a non-empty
    /// dictation range, freezes it immediately so speech will not overwrite what they tapped.
    @discardableResult
    public mutating func userSelectionChanged(to selectionUTF16: Range<Int>, isFocused: Bool, now: TimeInterval) -> Bool {
        if isFocused {
            writeGuard.noteSelectionChanged(now: now)
        }
        guard isRecording, let range = dictationRangeUTF16, !range.isEmpty else { return false }
        if selectionUTF16.upperBound >= range.lowerBound {
            return freezeDictation()
        }
        return false
    }

    /// Synchronizes `text` after a user edit (`textViewDidChange`), shifting `dictationRangeUTF16`
    /// for edits above it and freezing if the edit entered the dictation range or removed the
    /// newline separating it from user text. Returns whether the dictation range was frozen.
    @discardableResult
    public mutating func syncUserText(_ newText: String, now: TimeInterval) -> Bool {
        writeGuard.noteUserEdited(now: now)
        guard newText != text else { return false }
        guard isRecording, let range = dictationRangeUTF16 else {
            text = newText
            return false
        }

        let oldUTF16 = Array(text.utf16)
        let newUTF16 = Array(newText.utf16)
        let delta = newUTF16.count - oldUTF16.count

        if range.isEmpty {
            text = newText
            let end = newUTF16.count
            dictationRangeUTF16 = end..<end
            return false
        }

        let changedOldRange = Self.changedRangeUTF16(old: oldUTF16, new: newUTF16)
        let shiftedStart = range.lowerBound + delta

        let touchedDictation: Bool
        if changedOldRange.upperBound > range.lowerBound {
            touchedDictation = true
        } else if changedOldRange.upperBound == range.lowerBound {
            // If the edit ended right at `range.lowerBound`, only freeze when the separator
            // newline right before the dictation range is no longer there (e.g. deleted `\n`
            // or inserted text immediately before the dictated word).
            touchedDictation = shiftedStart > 0 && newUTF16[shiftedStart - 1] != 0x0A
        } else {
            touchedDictation = false
        }

        if touchedDictation {
            let spoken = Self.substring(of: text, utf16: range)
            consumedWords += MemaLiveTranscript.words(spoken).count
            text = newText
            let end = newUTF16.count
            dictationRangeUTF16 = end..<end
            return true
        } else {
            text = newText
            let clampedStart = max(0, min(shiftedStart, newUTF16.count))
            dictationRangeUTF16 = clampedStart..<newUTF16.count
            return false
        }
    }

    /// Applies a programmatic user-side range replacement (such as `/skill` autocomplete),
    /// shifting or freezing `dictationRangeUTF16` as needed, and returns the `NSTextStorage` patch.
    public mutating func replaceUserRange(_ rangeUTF16: Range<Int>, with replacement: String) -> TextPatch {
        let total = text.utf16.count
        let start = max(0, min(rangeUTF16.lowerBound, total))
        let end = max(start, min(rangeUTF16.upperBound, total))
        let clamped = start..<end

        if isRecording, let dRange = dictationRangeUTF16, !dRange.isEmpty, clamped.upperBound >= dRange.lowerBound {
            freezeDictation()
        }

        let delta = replacement.utf16.count - clamped.count
        text = Self.replacing(in: text, utf16: clamped, with: replacement)

        if isRecording, let dRange = dictationRangeUTF16 {
            if dRange.isEmpty {
                let newEnd = text.utf16.count
                dictationRangeUTF16 = newEnd..<newEnd
            } else {
                let newStart = max(0, min(dRange.lowerBound + delta, text.utf16.count))
                dictationRangeUTF16 = newStart..<text.utf16.count
            }
        }

        let caret = clamped.lowerBound + replacement.utf16.count
        return TextPatch(rangeUTF16: clamped, replacement: replacement, adjustedSelectionUTF16: caret..<caret)
    }

    /// Applies an incoming live transcript update, or holds it if `writeGuard` says the keyboard
    /// is busy.
    public mutating func apply(
        _ transcript: MemaLiveTranscript,
        selectionUTF16: Range<Int>? = nil,
        now: TimeInterval
    ) -> SpeechOutcome {
        guard isRecording, !transcript.isEmpty, transcript.doneText == nil else { return .unchanged }
        if let reason = writeGuard.holdReason(at: now) {
            pendingTranscript = transcript
            return .held(reason)
        }
        pendingTranscript = nil
        return writeTranscript(transcript, selectionUTF16: selectionUTF16)
    }

    /// Flushes a held transcript once `writeGuard` is clear.
    public mutating func flushPending(selectionUTF16: Range<Int>? = nil, now: TimeInterval) -> SpeechOutcome {
        guard isRecording, let pending = pendingTranscript else { return .unchanged }
        if let reason = writeGuard.holdReason(at: now) {
            return .held(reason)
        }
        pendingTranscript = nil
        return writeTranscript(pending, selectionUTF16: selectionUTF16)
    }

    /// Recording stops: merges any words from `whole` (or a longer held partial) beyond what was
    /// already shown into the dictation tail, ends recording, and returns the patch if text changed.
    @discardableResult
    public mutating func finish(merging whole: String, selectionUTF16: Range<Int>? = nil) -> TextPatch? {
        guard isRecording, let range = dictationRangeUTF16 else { return nil }
        let currentSpoken = Self.substring(of: text, utf16: range)
        let shown = consumedWords + MemaLiveTranscript.words(currentSpoken).count

        let wholeWords = MemaLiveTranscript.words(whole)
        let pendingWords = pendingTranscript.map { MemaLiveTranscript.words($0.displayText) } ?? []
        let sourceWords = wholeWords.count >= pendingWords.count ? wholeWords : pendingWords
        let extra = sourceWords.dropFirst(shown).joined(separator: " ")

        defer { stopRecording() }
        guard !extra.isEmpty else { return nil }

        let end = text.utf16.count
        let patchRange = end..<end
        let insertion: String
        if currentSpoken.isEmpty {
            let needsNewline = end > 0 && !Self.endsWithNewline(text, beforeUTF16: end)
            insertion = needsNewline ? "\n" + extra : extra
        } else {
            insertion = " " + extra
        }

        text = Self.replacing(in: text, utf16: patchRange, with: insertion)
        let adjusted = Self.adjustedSelection(
            selectionUTF16,
            forPatchIn: patchRange,
            replacementLengthUTF16: insertion.utf16.count,
            newTotalLengthUTF16: text.utf16.count
        )
        return TextPatch(rangeUTF16: patchRange, replacement: insertion, adjustedSelectionUTF16: adjusted)
    }

    /// Preserves the user's selection when a dictation patch is applied at the bottom of the text.
    /// A caret at or before `rangeUTF16.lowerBound` never moves—even when text is inserted right
    /// at `rangeUTF16.lowerBound` (so typing at the end of user text stays before new speech).
    public static func adjustedSelection(
        _ selectionUTF16: Range<Int>?,
        forPatchIn rangeUTF16: Range<Int>,
        replacementLengthUTF16: Int,
        newTotalLengthUTF16: Int
    ) -> Range<Int>? {
        guard let selection = selectionUTF16 else { return nil }
        if selection.upperBound <= rangeUTF16.lowerBound {
            return selection
        }
        let loc = max(0, min(selection.lowerBound, newTotalLengthUTF16))
        let upper = max(loc, min(selection.upperBound, newTotalLengthUTF16))
        return loc..<upper
    }

    /// Shape and state fields for DevLog; never includes dictated or typed text.
    public func logFields(selectionUTF16: Range<Int>?, isFocused: Bool, now: TimeInterval) -> [String: String] {
        let reason = writeGuard.holdReason(at: now)
        return [
            "length": String(text.utf16.count),
            "recording": String(isRecording),
            "dictationStart": dictationRangeUTF16.map { String($0.lowerBound) } ?? "nil",
            "dictationLength": dictationRangeUTF16.map { String($0.count) } ?? "0",
            "consumedWords": String(consumedWords),
            "pending": String(hasPendingTranscript),
            "held": String(reason != nil),
            "holdReason": reason?.rawValue ?? "none",
            "focused": String(isFocused),
            "caret": selectionUTF16.map { String($0.lowerBound) } ?? "nil",
            "selectionLength": selectionUTF16.map { String($0.count) } ?? "0",
            "marked": String(writeGuard.hasMarkedText),
        ]
    }

    // MARK: - Private helpers

    private mutating func writeTranscript(_ transcript: MemaLiveTranscript, selectionUTF16: Range<Int>?) -> SpeechOutcome {
        guard let range = dictationRangeUTF16 else { return .unchanged }
        let newWords = Self.words(transcript.displayText, after: consumedWords)
        let currentSpoken = Self.substring(of: text, utf16: range)
        guard newWords != currentSpoken else { return .unchanged }

        let needsNewline = range.isEmpty
            && !newWords.isEmpty
            && range.lowerBound > 0
            && !Self.endsWithNewline(text, beforeUTF16: range.lowerBound)

        let replacement = needsNewline ? "\n" + newWords : newWords
        text = Self.replacing(in: text, utf16: range, with: replacement)

        let newDictationStart = needsNewline ? range.lowerBound + 1 : range.lowerBound
        dictationRangeUTF16 = newDictationStart..<text.utf16.count

        let adjusted = Self.adjustedSelection(
            selectionUTF16,
            forPatchIn: range,
            replacementLengthUTF16: replacement.utf16.count,
            newTotalLengthUTF16: text.utf16.count
        )
        return .written(TextPatch(rangeUTF16: range, replacement: replacement, adjustedSelectionUTF16: adjusted))
    }

    private static func words(_ text: String, after count: Int) -> String {
        MemaLiveTranscript.words(text).dropFirst(count).joined(separator: " ")
    }

    private static func substring(of string: String, utf16 range: Range<Int>) -> String {
        let u = string.utf16
        let start = max(0, min(range.lowerBound, u.count))
        let end = max(start, min(range.upperBound, u.count))
        let lo = u.index(u.startIndex, offsetBy: start)
        let hi = u.index(u.startIndex, offsetBy: end)
        return String(decoding: Array(u[lo..<hi]), as: UTF16.self)
    }

    private static func replacing(in string: String, utf16 range: Range<Int>, with replacement: String) -> String {
        var units = Array(string.utf16)
        let start = max(0, min(range.lowerBound, units.count))
        let end = max(start, min(range.upperBound, units.count))
        units.replaceSubrange(start..<end, with: replacement.utf16)
        return String(decoding: units, as: UTF16.self)
    }

    private static func endsWithNewline(_ string: String, beforeUTF16 offset: Int) -> Bool {
        guard offset > 0, offset <= string.utf16.count else { return false }
        let idx = string.utf16.index(string.utf16.startIndex, offsetBy: offset - 1)
        return string.utf16[idx] == 0x0A // '\n'
    }

    private static func changedRangeUTF16(old: [UInt16], new: [UInt16]) -> Range<Int> {
        let minLen = min(old.count, new.count)
        var prefix = 0
        while prefix < minLen, old[prefix] == new[prefix] {
            prefix += 1
        }
        var suffix = 0
        while suffix < minLen - prefix, old[old.count - 1 - suffix] == new[new.count - 1 - suffix] {
            suffix += 1
        }
        return prefix..<(old.count - suffix)
    }
}
