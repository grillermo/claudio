import Testing
import ClaudioCore

struct DictationDocumentTests {
    private func transcript(_ committed: [String], partial: String? = nil) -> MemaLiveTranscript {
        var t = MemaLiveTranscript()
        for (i, text) in committed.enumerated() { t.apply(.committed(segment: i, text: text)) }
        if let partial { t.apply(.partial(segment: committed.count, text: partial)) }
        return t
    }

    // MARK: - Basic dictation lifecycle

    @Test func startsEmptyAndNotRecording() {
        let doc = DictationDocument()
        #expect(doc.text == "")
        #expect(!doc.isRecording)
        #expect(doc.dictationRangeUTF16 == nil)
        #expect(doc.dictationText == "")
    }

    @Test func partialsAndFinalsUpdateOnlyTheDictationRange() {
        var doc = DictationDocument(text: "typed first")
        doc.startRecording()
        #expect(doc.isRecording)
        #expect(doc.dictationRangeUTF16 == 11..<11)

        let first = doc.apply(transcript([], partial: "fix the"), selectionUTF16: 5..<5, now: 10)
        #expect(first == .written(.init(rangeUTF16: 11..<11, replacement: "\nfix the", adjustedSelectionUTF16: 5..<5)))
        #expect(doc.text == "typed first\nfix the")
        #expect(doc.dictationRangeUTF16 == 12..<19)
        #expect(doc.dictationText == "fix the")

        let second = doc.apply(transcript(["fix the login."], partial: "and"), selectionUTF16: 5..<5, now: 11)
        #expect(second == .written(.init(rangeUTF16: 12..<19, replacement: "fix the login. and", adjustedSelectionUTF16: 5..<5)))
        #expect(doc.text == "typed first\nfix the login. and")
        #expect(doc.dictationRangeUTF16 == 12..<30)
    }

    @Test func recordingIntoEmptyDocumentHasNoLeadingNewline() {
        var doc = DictationDocument()
        doc.startRecording()
        let out = doc.apply(transcript([], partial: "hello"), now: 1)
        #expect(out == .written(.init(rangeUTF16: 0..<0, replacement: "hello", adjustedSelectionUTF16: nil)))
        #expect(doc.text == "hello")
        #expect(doc.dictationRangeUTF16 == 0..<5)
    }

    @Test func recordingAfterTrailingNewlineDoesNotDoubleNewline() {
        var doc = DictationDocument(text: "typed\n")
        doc.startRecording()
        let out = doc.apply(transcript([], partial: "spoken"), now: 1)
        #expect(out == .written(.init(rangeUTF16: 6..<6, replacement: "spoken", adjustedSelectionUTF16: nil)))
        #expect(doc.text == "typed\nspoken")
        #expect(doc.dictationRangeUTF16 == 6..<12)
    }

    @Test func emptyAndDoneTranscriptsLeaveDocumentUnchanged() {
        var doc = DictationDocument()
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "fix it"), now: 1)
        let emptyOutcome = doc.apply(MemaLiveTranscript(), now: 2)
        #expect(emptyOutcome == .unchanged)
        var done = transcript([], partial: "fix it")
        done.apply(.done(text: "", reason: "stop"))
        let doneOutcome = doc.apply(done, now: 3)
        #expect(doneOutcome == .unchanged)
        #expect(doc.text == "fix it")
    }

    @Test func identicalTranscriptReturnsUnchanged() {
        var doc = DictationDocument()
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "fix it"), now: 1)
        let same = doc.apply(transcript([], partial: "fix it"), now: 2)
        #expect(same == .unchanged)
    }

    // MARK: - Tap-to-edit, freeze, and caret preservation

    @Test func beginUserEditingFreezesDictationAndNewSpeechContinuesBelow() {
        var doc = DictationDocument()
        doc.startRecording()
        _ = doc.apply(transcript(["fix the login."], partial: "and"), now: 1)
        #expect(doc.text == "fix the login. and")

        // User taps "login" at UTF-16 offset 8.
        let froze = doc.beginUserEditing(now: 2)
        #expect(froze)
        #expect(doc.consumedWords == 4)
        #expect(doc.dictationRangeUTF16 == 18..<18)

        // During keyboard settle cooldown, speech is held.
        let held = doc.apply(transcript(["fix the login.", "and the logout."], partial: "Thanks"), selectionUTF16: 8..<8, now: 2.1)
        #expect(held == .held(.keyboardSettle))
        #expect(doc.text == "fix the login. and")
        #expect(doc.hasPendingTranscript)

        // Once cooldown elapses, held speech flushes on a new line below without moving the caret.
        let flushed = doc.flushPending(selectionUTF16: 8..<8, now: 2.5)
        #expect(flushed == .written(.init(rangeUTF16: 18..<18, replacement: "\nthe logout. Thanks", adjustedSelectionUTF16: 8..<8)))
        #expect(doc.text == "fix the login. and\nthe logout. Thanks")
        #expect(doc.dictationRangeUTF16 == 19..<37)
    }

    @Test func caretAtEndOfUserTextStaysBeforeInsertedDictation() {
        var doc = DictationDocument(text: "hello")
        doc.startRecording()
        // Caret is at 5..<5 (end of "hello"), right where "\nworld" will be inserted.
        let out = doc.apply(transcript([], partial: "world"), selectionUTF16: 5..<5, now: 1)
        #expect(out == .written(.init(rangeUTF16: 5..<5, replacement: "\nworld", adjustedSelectionUTF16: 5..<5)))
        #expect(doc.text == "hello\nworld")
    }

    @Test func editsAboveDictationRangeShiftItCorrectly() {
        var doc = DictationDocument(text: "hello")
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "world today"), now: 1)
        #expect(doc.text == "hello\nworld today")
        #expect(doc.dictationRangeUTF16 == 6..<17)

        // Insert above
        let froze1 = doc.syncUserText("hello there\nworld today", now: 2)
        #expect(!froze1)
        #expect(doc.dictationRangeUTF16 == 12..<23)
        #expect(doc.dictationText == "world today")

        // Delete above
        let froze2 = doc.syncUserText("hi\nworld today", now: 3)
        #expect(!froze2)
        #expect(doc.dictationRangeUTF16 == 3..<14)
        #expect(doc.dictationText == "world today")

        // Subsequent speech updates only the shifted range.
        let out = doc.apply(transcript([], partial: "world today!"), selectionUTF16: 2..<2, now: 4)
        #expect(out == .written(.init(rangeUTF16: 3..<14, replacement: "world today!", adjustedSelectionUTF16: 2..<2)))
        #expect(doc.text == "hi\nworld today!")
    }

    @Test func insertingNewlineAboveDictationRangeDoesNotFreezeIt() {
        var doc = DictationDocument(text: "a\n")
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "b"), now: 1)
        #expect(doc.text == "a\n\nb" || doc.text == "a\nb")
        // Specifically test duplicate-newline ambiguity: "a\n\nb" with dictationRange 3..<4
        var doc2 = DictationDocument(text: "a\n\n")
        doc2.startRecording()
        _ = doc2.apply(transcript([], partial: "b"), now: 1)
        #expect(doc2.text == "a\n\nb")
        #expect(doc2.dictationRangeUTF16 == 3..<4)

        let froze = doc2.syncUserText("a\n\n\nb", now: 2)
        #expect(!froze)
        #expect(doc2.dictationRangeUTF16 == 4..<5)
        #expect(doc2.dictationText == "b")
    }

    @Test func editingInsideDictationRangeFreezesSoSpeechNeverOverwritesIt() {
        var doc = DictationDocument(text: "hello")
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "world today"), now: 1)
        #expect(doc.text == "hello\nworld today")

        // User edits "world" -> "earth" inside the dictation range.
        let froze = doc.syncUserText("hello\nearth today", now: 2)
        #expect(froze)
        #expect(doc.consumedWords == 2)
        #expect(doc.dictationRangeUTF16 == 17..<17)

        // New speech continues below without overwriting "earth today".
        let out = doc.apply(transcript([], partial: "world today and tomorrow"), selectionUTF16: 11..<11, now: 3)
        #expect(out == .written(.init(rangeUTF16: 17..<17, replacement: "\nand tomorrow", adjustedSelectionUTF16: 11..<11)))
        #expect(doc.text == "hello\nearth today\nand tomorrow")
    }

    @Test func deletingSeparatorNewlineBeforeDictationRangeFreezesIt() {
        var doc = DictationDocument(text: "hello")
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "world"), now: 1)
        #expect(doc.text == "hello\nworld")

        let froze = doc.syncUserText("helloworld", now: 2)
        #expect(froze)
        #expect(doc.consumedWords == 1)
        #expect(doc.dictationRangeUTF16 == 10..<10)
    }

    @Test func movingCaretIntoDictationRangeFreezesIt() {
        var doc = DictationDocument(text: "hello")
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "world today"), now: 1)

        // Caret above dictation range: does not freeze.
        let r1 = doc.userSelectionChanged(to: 2..<2, isFocused: true, now: 2)
        #expect(!r1)
        #expect(doc.dictationRangeUTF16 == 6..<17)

        // Caret moved into dictation range: freezes immediately.
        let r2 = doc.userSelectionChanged(to: 9..<9, isFocused: true, now: 3)
        #expect(r2)
        #expect(doc.consumedWords == 2)
        #expect(doc.dictationRangeUTF16 == 17..<17)
    }

    // MARK: - UTF-16 safety (emoji, accents, surrogate pairs)

    @Test func utf16OffsetsStayAccurateWithEmojiAndAccents() {
        // "😀" is 2 UTF-16 code units, "café" (composed) is 4, "e\u{0301}" (decomposed) is 2.
        var doc = DictationDocument(text: "😀 café")
        #expect(doc.text.utf16.count == 7) // 2 + 1 + 4
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "résumé 🚀"), now: 1)
        #expect(doc.text == "😀 café\nrésumé 🚀")
        // "\n" at 7, "résumé 🚀" is 6 + 1 + 2 = 9 UTF-16 units -> 8..<17
        #expect(doc.dictationRangeUTF16 == 8..<17)
        #expect(doc.dictationText == "résumé 🚀")

        // Replace "😀" (2 UTF-16) with "🎉🚀" (4 UTF-16) -> delta +2
        let froze = doc.syncUserText("🎉🚀 café\nrésumé 🚀", now: 2)
        #expect(!froze)
        #expect(doc.dictationRangeUTF16 == 10..<19)
        #expect(doc.dictationText == "résumé 🚀")

        // Dictation updates with emoji while caret is at UTF-16 offset 4 (after "🎉🚀")
        let out = doc.apply(transcript([], partial: "résumé 🚀 done"), selectionUTF16: 4..<4, now: 3)
        #expect(out == .written(.init(rangeUTF16: 10..<19, replacement: "résumé 🚀 done", adjustedSelectionUTF16: 4..<4)))
        #expect(doc.text == "🎉🚀 café\nrésumé 🚀 done")
    }

    // MARK: - Keyboard deadlock write guard

    @Test func writeGuardHoldsDuringMarkedTextWritingToolsInteractionAndCooldowns() {
        var doc = DictationDocument(text: "draft")
        doc.startRecording()

        // 1. Marked text (IME / autocorrect composition)
        doc.writeGuard.setMarkedText(true)
        let h1 = doc.apply(transcript([], partial: "one"), now: 10)
        #expect(h1 == .held(.markedText))
        #expect(doc.writeGuard.nextCheckDelay(at: 10) == nil)
        doc.writeGuard.setMarkedText(false)
        let f1 = doc.flushPending(now: 10)
        #expect(f1 == .written(.init(rangeUTF16: 5..<5, replacement: "\none", adjustedSelectionUTF16: nil)))

        // 2. Writing Tools active
        doc.writeGuard.setWritingToolsActive(true)
        let h2 = doc.apply(transcript([], partial: "one two"), now: 11)
        #expect(h2 == .held(.writingTools))
        doc.writeGuard.setWritingToolsActive(false)
        let f2 = doc.flushPending(now: 11)
        #expect(f2 == .written(.init(rangeUTF16: 6..<9, replacement: "one two", adjustedSelectionUTF16: nil)))

        // 3. User interacting (dragging/scrolling)
        doc.writeGuard.setUserInteracting(true)
        let h3 = doc.apply(transcript([], partial: "one two three"), now: 12)
        #expect(h3 == .held(.userInteracting))
        doc.writeGuard.setUserInteracting(false)
        let f3 = doc.flushPending(now: 12)
        #expect(f3 == .written(.init(rangeUTF16: 6..<13, replacement: "one two three", adjustedSelectionUTF16: nil)))

        // 4. Typing cooldown extends and expires deterministically
        _ = doc.syncUserText("draft!\none two three", now: 20)
        let h4 = doc.apply(transcript([], partial: "one two three four"), now: 20.1)
        #expect(h4 == .held(.keyboardSettle))
        let delay = doc.writeGuard.nextCheckDelay(at: 20.1)
        #expect(delay != nil && abs(delay! - (DictationWriteGuard.typingCooldown - 0.1)) < 0.001)
        let f4a = doc.flushPending(now: 20.2)
        #expect(f4a == .held(.keyboardSettle))
        let f4b = doc.flushPending(now: 20.4)
        #expect(f4b == .written(.init(rangeUTF16: 7..<20, replacement: "one two three four", adjustedSelectionUTF16: nil)))
    }

    @Test func endingEditingClearsCooldownAndFlushesImmediately() {
        var doc = DictationDocument()
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "one"), now: 1)
        _ = doc.beginUserEditing(now: 2)
        let held = doc.apply(transcript([], partial: "one two"), now: 2.05)
        #expect(held == .held(.keyboardSettle))

        doc.endUserEditing()
        let out = doc.flushPending(now: 2.06)
        #expect(out == .written(.init(rangeUTF16: 3..<3, replacement: "\ntwo", adjustedSelectionUTF16: nil)))
        #expect(doc.text == "one\ntwo")
    }

    // MARK: - Finish, pause, resume, upload fallback, reset, skill replace

    @Test func finishKeepsLastPartialAndAddsUnseenWords() {
        var doc = DictationDocument(text: "draft")
        doc.startRecording()
        _ = doc.apply(transcript(["one two"], partial: "three"), now: 1)
        let patch = doc.finish(merging: "one two three four", selectionUTF16: 2..<2)
        #expect(patch == .init(rangeUTF16: 19..<19, replacement: " four", adjustedSelectionUTF16: 2..<2))
        #expect(doc.text == "draft\none two three four")
        #expect(!doc.isRecording)

        // Shorter whole transcript keeps what was shown.
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "five six"), now: 2)
        let patch2 = doc.finish(merging: "five")
        #expect(patch2 == nil)
        #expect(doc.text == "draft\none two three four\nfive six")
    }

    @Test func finishWhileHeldNeverDropsPendingOrFinalWords() {
        var doc = DictationDocument()
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "one"), now: 1)
        _ = doc.beginUserEditing(now: 2)
        _ = doc.apply(transcript([], partial: "one two"), now: 2.1) // held
        let patch = doc.finish(merging: "one two three", selectionUTF16: 1..<1)
        #expect(patch == .init(rangeUTF16: 3..<3, replacement: "\ntwo three", adjustedSelectionUTF16: 1..<1))
        #expect(doc.text == "one\ntwo three")
        #expect(!doc.isRecording)
    }

    @Test func finishPreservesHeldPartialWhenDoneTextIsShorter() {
        var doc = DictationDocument()
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "one"), now: 1)
        _ = doc.beginUserEditing(now: 2)
        _ = doc.apply(transcript([], partial: "one two three"), now: 2.1) // held
        let patch = doc.finish(merging: "one two")
        #expect(patch == .init(rangeUTF16: 3..<3, replacement: "\ntwo three", adjustedSelectionUTF16: nil))
        #expect(doc.text == "one\ntwo three")
    }

    @Test func finishWithNothingShownTakesWholeUploadFallback() {
        var doc = DictationDocument(text: "draft")
        doc.startRecording()
        let patch = doc.finish(merging: "  said it all ")
        #expect(patch == .init(rangeUTF16: 5..<5, replacement: "\nsaid it all", adjustedSelectionUTF16: nil))
        #expect(doc.text == "draft\nsaid it all")
    }

    @Test func pauseThenResumeKeepsEditsAndDictatesBelow() {
        var doc = DictationDocument()
        doc.startRecording()
        _ = doc.apply(transcript(["fix the login"]), now: 1)
        _ = doc.finish(merging: "fix the login")
        #expect(doc.text == "fix the login")

        _ = doc.syncUserText("fix the login, and also", now: 2)
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "check the logout"), now: 3)
        #expect(doc.text == "fix the login, and also\ncheck the logout")
        _ = doc.finish(merging: "check the logout")
        #expect(doc.text == "fix the login, and also\ncheck the logout")
    }

    @Test func replaceUserRangeShiftsDictationRangeForSkillAutocomplete() {
        var doc = DictationDocument(text: "run /bra")
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "then ship"), now: 1)
        #expect(doc.text == "run /bra\nthen ship")
        #expect(doc.dictationRangeUTF16 == 9..<18)

        let patch = doc.replaceUserRange(4..<8, with: "/brainstorming ")
        #expect(patch == .init(rangeUTF16: 4..<8, replacement: "/brainstorming ", adjustedSelectionUTF16: 19..<19))
        #expect(doc.text == "run /brainstorming \nthen ship")
        #expect(doc.dictationRangeUTF16 == 20..<29)
        #expect(doc.dictationText == "then ship")
    }

    @Test func logFieldsCarryShapeAndNeverContainText() {
        var doc = DictationDocument(text: "secret typed")
        doc.startRecording()
        _ = doc.apply(transcript([], partial: "secret spoken"), now: 1)
        doc.writeGuard.setMarkedText(true)

        let fields = doc.logFields(selectionUTF16: 3..<3, isFocused: true, now: 2)
        #expect(fields["length"] == "26")
        #expect(fields["recording"] == "true")
        #expect(fields["dictationStart"] == "13")
        #expect(fields["dictationLength"] == "13")
        #expect(fields["held"] == "true")
        #expect(fields["holdReason"] == "markedText")
        #expect(fields["focused"] == "true")
        #expect(fields["caret"] == "3")
        #expect(fields["selectionLength"] == "0")
        #expect(fields["marked"] == "true")
        #expect(!fields.values.joined().contains("secret"))
    }
}
