import Testing
import ClaudioCore

@Suite struct DictationSubmitTests {
    @Test func idleSendsNowOnlyWhenCanSend() {
        #expect(DictationSubmit.action(micPhases: [], canSend: true, isSending: false, isFinishingToSend: false) == .sendNow)
        #expect(DictationSubmit.action(micPhases: [.idle], canSend: true, isSending: false, isFinishingToSend: false) == .sendNow)
        #expect(DictationSubmit.action(micPhases: [.idle, .idle], canSend: true, isSending: false, isFinishingToSend: false) == .sendNow)
        #expect(DictationSubmit.action(micPhases: [.idle], canSend: false, isSending: false, isFinishingToSend: false) == .ignore)
        #expect(DictationSubmit.action(micPhases: [], canSend: false, isSending: false, isFinishingToSend: false) == .ignore)
    }

    @Test func recordingAlwaysFinishesBeforeSendingEvenWhenAlreadySendable() {
        #expect(DictationSubmit.action(micPhases: [.recording], canSend: true, isSending: false, isFinishingToSend: false) == .finishThenSend)
        #expect(DictationSubmit.action(micPhases: [.recording], canSend: false, isSending: false, isFinishingToSend: false) == .finishThenSend)
        #expect(DictationSubmit.action(micPhases: [.idle, .recording], canSend: false, isSending: false, isFinishingToSend: false) == .finishThenSend)
        #expect(DictationSubmit.action(micPhases: [.recording, .recording], canSend: true, isSending: false, isFinishingToSend: false) == .finishThenSend)
    }

    @Test func finishingMicWaitsInsteadOfSendingPrematurely() {
        #expect(DictationSubmit.action(micPhases: [.finishing], canSend: true, isSending: false, isFinishingToSend: false) == .finishThenSend)
        #expect(DictationSubmit.action(micPhases: [.finishing], canSend: false, isSending: false, isFinishingToSend: false) == .finishThenSend)
        #expect(DictationSubmit.action(micPhases: [.recording, .finishing], canSend: true, isSending: false, isFinishingToSend: false) == .finishThenSend)
    }

    @Test func startingMicIgnoresUntilRecordingBegins() {
        #expect(DictationSubmit.action(micPhases: [.starting], canSend: true, isSending: false, isFinishingToSend: false) == .ignore)
        #expect(DictationSubmit.action(micPhases: [.idle, .starting], canSend: true, isSending: false, isFinishingToSend: false) == .ignore)
        #expect(DictationSubmit.action(micPhases: [.recording, .starting], canSend: true, isSending: false, isFinishingToSend: false) == .ignore)
    }

    @Test func alreadySendingOrPendingSubmitIgnores() {
        #expect(DictationSubmit.action(micPhases: [.idle], canSend: true, isSending: true, isFinishingToSend: false) == .ignore)
        #expect(DictationSubmit.action(micPhases: [.recording], canSend: true, isSending: true, isFinishingToSend: false) == .ignore)
        #expect(DictationSubmit.action(micPhases: [.recording], canSend: true, isSending: false, isFinishingToSend: true) == .ignore)
        #expect(DictationSubmit.action(micPhases: [.finishing], canSend: true, isSending: false, isFinishingToSend: true) == .ignore)
        #expect(DictationSubmit.action(micPhases: [.idle], canSend: true, isSending: false, isFinishingToSend: true) == .ignore)
    }

    @Test func shouldSendAfterFinishRequiresAllMicsSucceededAndSendable() {
        #expect(DictationSubmit.shouldSendAfterFinish(results: [true], canSend: true, isSending: false))
        #expect(DictationSubmit.shouldSendAfterFinish(results: [true, true], canSend: true, isSending: false))
        #expect(!DictationSubmit.shouldSendAfterFinish(results: [false], canSend: true, isSending: false))
        #expect(!DictationSubmit.shouldSendAfterFinish(results: [true, false], canSend: true, isSending: false))
        #expect(!DictationSubmit.shouldSendAfterFinish(results: [true], canSend: false, isSending: false))
        #expect(!DictationSubmit.shouldSendAfterFinish(results: [true], canSend: true, isSending: true))
    }

    @Test func micPhaseNeedsFinishMatchesRecordingAndFinishing() {
        #expect(!DictationMicPhase.idle.needsFinish)
        #expect(!DictationMicPhase.starting.needsFinish)
        #expect(DictationMicPhase.recording.needsFinish)
        #expect(DictationMicPhase.finishing.needsFinish)
    }
}
