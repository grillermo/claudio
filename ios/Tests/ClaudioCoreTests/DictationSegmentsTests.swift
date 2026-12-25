import Testing
import ClaudioCore

struct DictationSegmentsTests {
    private func transcript(_ committed: [String], partial: String? = nil) -> MemaLiveTranscript {
        var t = MemaLiveTranscript()
        for (i, text) in committed.enumerated() { t.apply(.committed(segment: i, text: text)) }
        if let partial { t.apply(.partial(segment: committed.count, text: partial)) }
        return t
    }

    @Test func startsWithOneEmptyUserSegment() {
        let s = DictationSegments()
        #expect(s.segments.count == 1)
        #expect(s.text == "")
        #expect(!s.isRecording)
    }

    @Test func partialsAndFinalsGoToTheLiveTailOnly() {
        var s = DictationSegments(text: "typed first")
        s.startRecording()
        s.apply(transcript([], partial: "fix the"))
        #expect(s.frozen.map(\.text) == ["typed first"])
        #expect(s.live?.text == "fix the")
        s.apply(transcript(["fix the login."], partial: "and"))
        #expect(s.frozen.map(\.text) == ["typed first"])
        #expect(s.live?.text == "fix the login. and")
        #expect(s.text == "typed first\nfix the login. and")
    }

    @Test func recordingDropsAnEmptyStartingSegment() {
        var s = DictationSegments()
        s.startRecording()
        #expect(s.frozen.isEmpty)
        #expect(s.segments.count == 1)
        s.apply(transcript([], partial: "hello"))
        #expect(s.text == "hello")
    }

    @Test func emptyAndDoneTranscriptsLeaveTheTail() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript([], partial: "fix it"))
        s.apply(MemaLiveTranscript())
        #expect(s.live?.text == "fix it")
        var done = transcript([], partial: "fix it")
        done.apply(.done(text: "", reason: "stop"))
        s.apply(done)
        #expect(s.live?.text == "fix it")
    }

    @Test func tapFreezesTheTailAndNewSpeechGoesBelow() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript(["fix the login."], partial: "and"))
        let tailID = s.live!.id
        do { let r = s.freezeLive(); #expect(r) }
        #expect(s.frozen.map(\.text) == ["fix the login. and"])
        #expect(s.frozen.last?.id == tailID)
        #expect(s.live?.text == "")
        #expect(s.live?.id != tailID)
        // The same transcript keeps growing; only the new words show in the new tail.
        s.apply(transcript(["fix the login.", "and the logout."], partial: "Thanks"))
        #expect(s.live?.text == "the logout. Thanks")
        #expect(s.text == "fix the login. and\nthe logout. Thanks")
    }

    @Test func heldSpeechNeverChangesTheTappedFieldAndLandsBelow() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript([], partial: "fix the"))
        let tapped = s.live!.id
        s.hold(showing: "fix the")
        s.apply(transcript([], partial: "fix the login"))
        s.apply(transcript([], partial: "fix the login page"))
        #expect(s.live?.id == tapped)
        #expect(s.live?.text == "fix the")
        s.freezeLive(force: true)
        s.release()
        #expect(s.frozen.map(\.text) == ["fix the"])
        #expect(s.live?.text == "login page")
    }

    @Test func speechNotYetDrawnMovesBelowTheTappedField() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript([], partial: "fix the"))
        s.apply(transcript([], partial: "fix the login"))
        s.apply(transcript([], partial: "fix the login page"))
        s.hold(showing: "fix the")
        #expect(s.live?.text == "fix the")
        s.freezeLive(force: true)
        s.release()
        #expect(s.text == "fix the\nlogin page")
    }

    @Test func undrawnSpeechSurvivesAFinishWhileHeld() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript([], partial: "one two"))
        s.apply(transcript([], partial: "one two three"))
        s.hold(showing: "one two")
        let tapped = s.live!.id
        do { let r = s.finish(merging: "one two three"); #expect(r == "one two\nthree") }
        #expect(s.frozen.first { $0.id == tapped }?.text == "one two")
    }

    @Test func holdingForAnotherFieldLeavesTheTailAsItIs() {
        var s = DictationSegments(text: "typed")
        s.startRecording()
        s.apply(transcript([], partial: "fix"))
        s.apply(transcript([], partial: "fix it"))
        s.hold(showing: "typed")
        #expect(s.live?.text == "fix it")
        s.release()
        s.hold(showing: "a field elsewhere")
        #expect(s.live?.text == "fix it")
    }

    @Test func releaseWithoutAFreezeCatchesTheTailUp() {
        var s = DictationSegments()
        s.startRecording()
        s.hold(showing: "")
        s.apply(transcript([], partial: "fix it"))
        #expect(s.live?.text == "")
        s.release()
        #expect(s.live?.text == "fix it")
        #expect(!s.isHeld)
    }

    @Test func finishingWhileHeldKeepsEveryWordAndEndsTheHold() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript([], partial: "one"))
        s.hold(showing: "one")
        s.apply(transcript([], partial: "one two"))
        do { let r = s.finish(merging: "one two three"); #expect(r == "one\ntwo three") }
        s.startRecording()
        #expect(!s.isHeld)
        s.apply(transcript([], partial: "four"))
        #expect(s.live?.text == "four")
        // Nothing to hold when not recording.
        s.stopRecording()
        s.hold(showing: "four")
        #expect(!s.isHeld)
    }

    @Test func freezingAnEmptyTailNeedsForce() {
        var s = DictationSegments(text: "draft")
        s.startRecording()
        let tailID = s.live!.id
        do { let r = s.freezeLive(); #expect(!r) }
        #expect(s.live?.id == tailID)
        do { let r = s.freezeLive(force: true); #expect(r) }
        #expect(s.frozen.map(\.id).last == tailID)
        #expect(s.text == "draft")
    }

    @Test func editsToFrozenSegmentsNeverTouchTheTail() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript(["fix the login."]))
        s.freezeLive()
        let first = s.frozen[0].id
        s.apply(transcript(["fix the login.", "Then deploy"]))
        s.edit(first, to: "fix the signup.")
        #expect(s.live?.text == "Then deploy")
        s.apply(transcript(["fix the login.", "Then deploy it"]))
        #expect(s.frozen[0].text == "fix the signup.")
        #expect(s.text == "fix the signup.\nThen deploy it")
    }

    @Test func typingIntoTheTailFreezesItFirst() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript([], partial: "fix the"))
        let tailID = s.live!.id
        s.edit(tailID, to: "fix the bug")
        #expect(s.frozen.map(\.text) == ["fix the bug"])
        #expect(s.live?.id != tailID)
        // The partial the tail had showed counts as consumed.
        s.apply(transcript([], partial: "fix the login"))
        #expect(s.live?.text == "login")
    }

    @Test func finishKeepsTheLastPartialAndAddsUnseenWords() {
        var s = DictationSegments(text: "draft")
        s.startRecording()
        s.apply(transcript(["one two"], partial: "three"))
        do { let r = s.finish(merging: "one two three four"); #expect(r == "draft\none two three four") }
        #expect(!s.isRecording)
        // A whole transcript shorter than what was shown keeps what was shown.
        s.startRecording()
        s.apply(transcript([], partial: "five six"))
        do { let r = s.finish(merging: "five"); #expect(r == "draft\none two three four\nfive six") }
    }

    @Test func finishAfterAFreezeCountsTheFrozenWords() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript(["one two"]))
        s.freezeLive()
        do { let r = s.finish(merging: "one two three"); #expect(r == "one two\nthree") }
    }

    @Test func finishWithNothingShownTakesTheWholeUpload() {
        var s = DictationSegments(text: "draft")
        s.startRecording()
        do { let r = s.finish(merging: "  said it all "); #expect(r == "draft\nsaid it all") }
    }

    @Test func finishWithNothingSaidLeavesOneField() {
        var s = DictationSegments()
        s.startRecording()
        do { let r = s.finish(merging: ""); #expect(r == "") }
        #expect(s.segments.count == 1)
    }

    @Test func pauseThenResumeKeepsEditsAndDictatesBelow() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript(["fix the login"]))
        s.finish(merging: "fix the login")
        let id = s.frozen[0].id
        s.edit(id, to: "fix the login, and also")
        s.startRecording()
        s.apply(transcript([], partial: "check the logout"))
        #expect(s.text == "fix the login, and also\ncheck the logout")
        do { let r = s.finish(merging: "check the logout"); #expect(r == "fix the login, and also\ncheck the logout") }
    }

    @Test func startRecordingFreezesALeftoverTail() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript([], partial: "half said"))
        s.startRecording()
        #expect(s.frozen.map(\.text) == ["half said"])
        #expect(s.live?.text == "")
        s.apply(transcript([], partial: "again"))
        #expect(s.live?.text == "again")
    }

    @Test func pruneDropsEmptySegmentsButTheFocusedOne() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript(["a"]))
        s.freezeLive()
        s.freezeLive(force: true)
        let empty = s.frozen[1].id
        s.pruneEmpty(keeping: empty)
        #expect(s.frozen.map(\.text) == ["a", ""])
        s.pruneEmpty(keeping: nil)
        #expect(s.frozen.map(\.text) == ["a"])
        #expect(s.text == "a")
    }

    @Test func pruneLeavesAFieldWhenNotRecording() {
        var s = DictationSegments()
        s.pruneEmpty(keeping: nil)
        #expect(s.segments.count == 1)
    }

    @Test func resetReplacesEverything() {
        var s = DictationSegments(text: "a")
        s.startRecording()
        s.apply(transcript(["b"]))
        s.reset(to: "a\nb")
        #expect(!s.isRecording)
        #expect(s.segments.map(\.text) == ["a\nb"])
    }

    @Test func joinedTextIsWhatVoicePromptValidates() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript(["  fix it  "]))
        s.freezeLive(force: true)
        #expect(VoicePrompt.validate(s.text) == .success("fix it"))
    }

    @Test func finishWhileHeldWithNothingNewAddsNoLine() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript([], partial: "one"))
        s.hold(showing: "one")
        do { let r = s.finish(merging: "one"); #expect(r == "one") }
        #expect(s.segments.count == 1)
    }

    @Test func anEarlierHoldsTimeoutDoesNotEndANewerOne() {
        var s = DictationSegments(text: "typed")
        s.startRecording()
        let first = s.hold(showing: "typed")!
        s.release()
        let second = s.hold(showing: "")!
        do { let r = s.holdExpired(first, editing: nil); #expect(r == .stale) }
        #expect(s.isHeld)
        do { let r = s.holdExpired(second, editing: nil); #expect(r == .released) }
        #expect(!s.isHeld)
    }

    @Test func editingAgainWhileHeldRestartsTheTimeout() {
        var s = DictationSegments()
        s.startRecording()
        let first = s.hold(showing: "a")!
        let second = s.hold(showing: "b")!
        do { let r = s.holdExpired(first, editing: nil); #expect(r == .stale) }
        #expect(s.isHeld)
        do { let r = s.holdExpired(second, editing: nil); #expect(r == .released) }
    }

    @Test func timeoutNeverWritesIntoATailStillBeingEdited() {
        var s = DictationSegments()
        s.startRecording()
        s.apply(transcript([], partial: "fix the"))
        let tapped = s.live!.id
        let ticket = s.hold(showing: "fix the")!
        s.apply(transcript([], partial: "fix the login"))
        // No focus change was ever reported.
        do { let r = s.holdExpired(ticket, editing: "fix the"); #expect(r == .froze) }
        #expect(s.frozen.first { $0.id == tapped }?.text == "fix the")
        #expect(s.live?.text == "login")
    }

    @Test func timeoutWhileEditingAnotherFieldCatchesTheTailUp() {
        var s = DictationSegments(text: "typed")
        s.startRecording()
        s.apply(transcript([], partial: "one"))
        let tail = s.live!.id
        let ticket = s.hold(showing: "typed")!
        s.apply(transcript([], partial: "one two"))
        do { let r = s.holdExpired(ticket, editing: "typed"); #expect(r == .released) }
        #expect(s.live?.id == tail)
        #expect(s.live?.text == "one two")
    }

    @Test func nothingIsHeldWhenNotRecording() {
        var s = DictationSegments()
        #expect(s.hold(showing: "") == nil)
    }

    @Test func logFieldsCarryShapeAndNoText() {
        var s = DictationSegments(text: "secret typed")
        s.startRecording()
        s.apply(transcript([], partial: "secret spoken"))
        let fields = s.logFields(focused: s.live?.id)
        #expect(fields == [
            "live": "1", "liveLength": "13", "segments": "2", "held": "false",
            "focused": "1", "focusedIsLive": "true", "focusedLength": "13",
        ])
        #expect(s.logFields(focused: nil)["focused"] == "nil")
        #expect(!s.logFields(focused: 0).values.joined().contains("secret"))
    }
}
