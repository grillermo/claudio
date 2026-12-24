import Foundation
import Testing
import ClaudioCore

@Suite struct MicGestureTests {
    private let hold = MicGesture.holdThreshold

    @Test func tapStartsWhenIdleAndStopsWhenRecording() {
        #expect(MicGesture.decide(phase: .idle, heldFor: 0.1, releasedInside: true) == .start)
        #expect(MicGesture.decide(phase: .recording, heldFor: 0.1, releasedInside: true) == .stop)
    }

    @Test func holdWhileRecordingCancels() {
        #expect(MicGesture.decide(phase: .recording, heldFor: hold, releasedInside: true) == .cancel)
        #expect(MicGesture.decide(phase: .recording, heldFor: hold + 2, releasedInside: true) == .cancel)
        #expect(MicGesture.decide(phase: .recording, heldFor: hold - 0.01, releasedInside: true) == .stop)
    }

    @Test func releasingOutsideDoesNothing() {
        // A hold dragged off the button: the cancel is cancelled, recording goes on.
        #expect(MicGesture.decide(phase: .recording, heldFor: hold + 1, releasedInside: false) == MicGesture.Action.none)
        #expect(MicGesture.decide(phase: .recording, heldFor: 0.1, releasedInside: false) == MicGesture.Action.none)
        #expect(MicGesture.decide(phase: .idle, heldFor: 0.1, releasedInside: false) == MicGesture.Action.none)
    }

    @Test func aSlowTapWhenIdleStillStarts() {
        #expect(MicGesture.decide(phase: .idle, heldFor: hold + 1, releasedInside: true) == .start)
    }

    @Test(arguments: [MicGesture.Phase.starting, .finishing])
    func pressesWhileBusyDoNothing(phase: MicGesture.Phase) {
        #expect(MicGesture.decide(phase: phase, heldFor: 0.1, releasedInside: true) == MicGesture.Action.none)
        #expect(MicGesture.decide(phase: phase, heldFor: hold + 1, releasedInside: true) == MicGesture.Action.none)
    }

    @Test func cancelIsArmedOnlyForAHoldInsideWhileRecording() {
        #expect(MicGesture.cancelArmed(phase: .recording, heldFor: hold, inside: true))
        #expect(!MicGesture.cancelArmed(phase: .recording, heldFor: hold, inside: false))
        #expect(!MicGesture.cancelArmed(phase: .recording, heldFor: 0.1, inside: true))
        #expect(!MicGesture.cancelArmed(phase: .idle, heldFor: hold, inside: true))
    }
}

@Suite struct ReviewMicBridgeTests {
    @Test func micMessagesParse() {
        #expect(ReviewBridgeMessage(body: ["type": "mic.start", "session": 3, "text": "draft"] as [String: Any]) == .mic(.start(session: 3, text: "draft")))
        #expect(ReviewBridgeMessage(body: ["type": "mic.start", "session": 3] as [String: Any]) == .mic(.start(session: 3, text: "")))
        #expect(ReviewBridgeMessage(body: ["type": "mic.text", "session": 3, "text": "typed"] as [String: Any]) == .mic(.text(session: 3, text: "typed")))
        #expect(ReviewBridgeMessage(body: ["type": "mic.stop", "session": 3.0] as [String: Any]) == .mic(.stop(session: 3)))
        #expect(ReviewBridgeMessage(body: ["type": "mic.cancel", "session": 4] as [String: Any]) == .mic(.cancel(session: 4)))
    }

    @Test func malformedMicMessagesAreIgnored() {
        #expect(ReviewBridgeMessage(body: ["type": "mic.start"] as [String: Any]) == nil)
        #expect(ReviewBridgeMessage(body: ["type": "mic.stop", "session": "3"] as [String: Any]) == nil)
        #expect(ReviewBridgeMessage(body: ["type": "mic.stop", "session": 1.5] as [String: Any]) == nil)
        #expect(ReviewBridgeMessage(body: ["type": "mic.stop", "session": true] as [String: Any]) == nil)
        #expect(ReviewBridgeMessage(body: ["type": "mic.text", "session": 1] as [String: Any]) == nil)
        #expect(ReviewBridgeMessage(body: ["type": "mic.record", "session": 1] as [String: Any]) == nil)
    }

    @Test func micMessagesNeverCloseTheReview() {
        var gate = ReviewCloseGate()
        let mic = gate.shouldClose(for: .mic(.stop(session: 1)))
        let decided = gate.shouldClose(for: .decided)
        #expect(!mic)
        #expect(decided)
    }

    @Test func literalEscapesEverythingAScriptCouldTripOn() {
        #expect(ReviewMicScript.literal("plain") == #""plain""#)
        #expect(ReviewMicScript.literal(#"a "quote" \ back"#) == #""a \"quote\" \\ back""#)
        #expect(ReviewMicScript.literal("two\nlines\ttab") == #""two\nlines\ttab""#)
        #expect(ReviewMicScript.literal("ok\u{2028}and\u{2029}") == #""ok\u2028and\u2029""#)
        #expect(ReviewMicScript.literal("emoji 😀 ñ") == "\"emoji 😀 ñ\"")
        let closing = ReviewMicScript.literal("'); alert(1); ('")
        #expect(closing == #""'); alert(1); ('""#)
    }

    @Test func scriptsCallThePageMic() {
        #expect(ReviewMicScript.apply(session: 2, base: "a", next: "a b") == #"window.RVMic && window.RVMic.apply(2, "a", "a b")"#)
        #expect(ReviewMicScript.started(session: 2) == "window.RVMic && window.RVMic.started(2)")
        #expect(ReviewMicScript.finished(session: 2) == "window.RVMic && window.RVMic.finished(2)")
        #expect(ReviewMicScript.failed(session: 2, message: "No \"mic\"") == #"window.RVMic && window.RVMic.failed(2, "No \"mic\"")"#)
    }

    /// The review page's field is written through (base, next) pairs: every one keeps the text
    /// that was there before dictation as its prefix, so speech only ever goes at the end.
    @Test func dictationIntoThePageOnlyAppendsAfterTheDraft() {
        var appender = LiveDictationAppender()
        var transcript = MemaLiveTranscript()
        let draft = "Looks good, but"
        var field = draft
        let events: [MemaStreamEvent] = [
            .partial(segment: 0, text: "rename"),
            .partial(segment: 0, text: "rename the flag"),
            .committed(segment: 0, text: "Rename the flag."),
            .partial(segment: 1, text: "and add a test"),
        ]
        for event in events {
            transcript.apply(event)
            let next = appender.merge(transcript, into: field)
            #expect(next.hasPrefix(draft))
            field = next
        }
        #expect(field == "Looks good, but Rename the flag. and add a test")
        field = appender.finish(merging: "Rename the flag. and add a test", into: field)
        #expect(field == "Looks good, but Rename the flag. and add a test")
    }
}
