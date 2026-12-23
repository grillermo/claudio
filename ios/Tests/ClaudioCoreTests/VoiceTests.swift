import Foundation
import Testing
import ClaudioCore

@Test func voiceRoutes() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.appFolders(base).absoluteString == "http://192.168.1.1:4610/api/app-folders")
    #expect(APIRoutes.pickApp(base).absoluteString == "http://192.168.1.1:4610/api/pick-app")
}

@Test func pickAppResultDecodesPickAndNoPick() throws {
    let pick = try JSON.decoder.decode(PickAppResult.self, from: Data(#"{"app":"yosubee","confidence":0.9}"#.utf8))
    #expect(pick == PickAppResult(app: "yosubee", confidence: 0.9))
    let none = try JSON.decoder.decode(PickAppResult.self, from: Data(#"{"reason":"no app matched"}"#.utf8))
    #expect(none.app == nil && none.reason == "no app matched")
    let folders = try JSON.decoder.decode(AppFolders.self, from: Data(#"{"apps":["a","b"]}"#.utf8))
    #expect(folders.apps == ["a", "b"])
}

@Test func mergeAppendsTranscriptToTheEditedDraft() {
    #expect(VoicePrompt.merge(draft: "", transcript: " fix the login ") == "fix the login")
    #expect(VoicePrompt.merge(draft: "In yosubee:  ", transcript: "fix the login") == "In yosubee: fix the login")
    #expect(VoicePrompt.merge(draft: " keep this ", transcript: "  ") == "keep this")
}

@Test func appendingClipboardPastesAtTheEndOfThePrompt() {
    #expect(VoicePrompt.appendingClipboard(" the log\n", to: "fix this: ") == "fix this:\n\nthe log")
    #expect(VoicePrompt.appendingClipboard("the log", to: "  ") == "the log")
    #expect(VoicePrompt.appendingClipboard(" \n ", to: "fix this") == nil)
    #expect(VoicePrompt.appendingClipboard(nil, to: "fix this") == nil)
}

@Test func validateRejectsEmptyAndTooLong() {
    #expect(VoicePrompt.validate("  hi \n") == .success("hi"))
    #expect(VoicePrompt.validate(" \n ") == .failure(.empty))
    #expect(VoicePrompt.validate(String(repeating: "a", count: 4001)) == .failure(.tooLong(4001)))
    #expect(VoicePrompt.Problem.tooLong(4001).errorDescription == "Prompt text is too long (4001 characters; maximum is 4000).")
    #expect(VoicePrompt.Problem.empty.errorDescription == "Prompt text is empty.")
}

@Test func returnSendsLikeTheSendButton() {
    #expect(VoiceReturnKey.action(state: .recording, text: "fix the login") == .finishAndSend)
    #expect(VoiceReturnKey.action(state: .stopped, text: " fix the login ") == .send)
    #expect(VoiceReturnKey.action(state: .recording, text: " \n ") == .ignore)
    #expect(VoiceReturnKey.action(state: .stopped, text: "") == .ignore)
    #expect(VoiceReturnKey.action(state: .stopped, text: String(repeating: "a", count: 4001)) == .ignore)
    #expect(VoiceReturnKey.action(state: .unavailable, text: "fix the login") == .insertNewline)
    #expect(VoiceReturnKey.action(state: .recording, text: "fix the login", shift: true) == .insertNewline)
    #expect(VoiceReturnKey.action(state: .stopped, text: "", shift: true) == .insertNewline)
}

@Test func commandReturnOnlyEverSends() {
    #expect(VoiceReturnKey.action(state: .recording, text: "fix the login", command: true) == .finishAndSend)
    #expect(VoiceReturnKey.action(state: .stopped, text: " fix the login ", command: true) == .send)
    #expect(VoiceReturnKey.action(state: .stopped, text: "fix the login", shift: true, command: true) == .send)
    #expect(VoiceReturnKey.action(state: .recording, text: "", command: true) == .ignore)
    #expect(VoiceReturnKey.action(state: .stopped, text: " \n ", command: true) == .ignore)
    #expect(VoiceReturnKey.action(state: .stopped, text: String(repeating: "a", count: 4001), command: true) == .ignore)
    #expect(VoiceReturnKey.action(state: .unavailable, text: "fix the login", command: true) == .ignore)
    #expect(VoiceReturnKey.action(state: .unavailable, text: "", shift: true, command: true) == .ignore)
}

@Test func typedReturnFindsOneInsertedLineBreak() {
    #expect(VoiceReturnKey.typedReturn(old: "fix it", new: "fix it\n") == "fix it")
    #expect(VoiceReturnKey.typedReturn(old: "fix it", new: "fix\n it") == "fix it")
    #expect(VoiceReturnKey.typedReturn(old: "", new: "\n") == "")
    #expect(VoiceReturnKey.typedReturn(old: "a\nb", new: "a\n\nb") == "a\nb")
    #expect(VoiceReturnKey.typedReturn(old: "fix it", new: "fix its") == nil)
    #expect(VoiceReturnKey.typedReturn(old: "fix it", new: "fix it\n\n") == nil)
    #expect(VoiceReturnKey.typedReturn(old: "fix it", new: "fix it now\n") == nil)
    #expect(VoiceReturnKey.typedReturn(old: "fix it", new: "fix") == nil)
}

@Test func memaURLMustBeHTTPSOrLocal() throws {
    #expect(try Mema.baseURL("https://mema.chiq.me").get().absoluteString == "https://mema.chiq.me")
    #expect(try Mema.baseURL(" http://192.168.1.3:8787 ").get().absoluteString == "http://192.168.1.3:8787")
    #expect(try Mema.baseURL("http://pc.local:8787").get().host == "pc.local")
    #expect(try Mema.baseURL("http://100.101.2.3:8787").get().host == "100.101.2.3")
    #expect(Mema.baseURL("http://mema.chiq.me") == .failure(.badURL))
    #expect(Mema.baseURL("http://8.8.8.8") == .failure(.badURL))
    #expect(Mema.baseURL("ftp://192.168.1.3") == .failure(.badURL))
    #expect(Mema.baseURL("  ") == .failure(.notSetUp))
}

@Test func memaRoutes() throws {
    let base = try #require(URL(string: "https://mema.chiq.me/"))
    #expect(Mema.transcribeURL(base).absoluteString == "https://mema.chiq.me/v1/transcribe")
    #expect(Mema.healthURL(base).absoluteString == "https://mema.chiq.me/v1/health")
}

@Test func vocabularyPromptListsAppsWithinTheBudget() {
    #expect(Mema.vocabularyPrompt(apps: []) == nil)
    #expect(Mema.vocabularyPrompt(apps: ["yosubee", "vvterm"]) == "Vocabulary: yosubee, vvterm.")
    let many = (0..<500).map { "app\($0)" }
    let prompt = Mema.vocabularyPrompt(apps: many) ?? ""
    #expect(prompt.count <= Mema.maxVocabularyCharacters)
    #expect(prompt.hasSuffix(".") && !prompt.hasSuffix(", ."))
}

@Test func multipartBodyHasPromptThenFile() {
    let body = Mema.multipartBody(boundary: "B", audio: Data("AUDIO".utf8), filename: "a.m4a", prompt: "Vocabulary: x.")
    let text = String(decoding: body, as: UTF8.self)
    #expect(text == "--B\r\nContent-Disposition: form-data; name=\"prompt\"\r\n\r\nVocabulary: x.\r\n"
        + "--B\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.m4a\"\r\n"
        + "Content-Type: application/octet-stream\r\n\r\nAUDIO\r\n--B--\r\n")
    let noPrompt = String(decoding: Mema.multipartBody(boundary: "B", audio: Data(), filename: "a.m4a", prompt: nil), as: UTF8.self)
    #expect(!noPrompt.contains("prompt"))
}

@Test func transcriptMapsStatuses() {
    #expect(Mema.transcript(status: 200, data: Data(#"{"text":" hello ","engine":"qwen"}"#.utf8)) == .success("hello"))
    #expect(Mema.transcript(status: 200, data: Data(#"{"text":"  "}"#.utf8)) == .failure(.noSpeech))
    #expect(Mema.transcript(status: 200, data: Data("nope".utf8)) == .failure(.badResponse))
    #expect(Mema.transcript(status: 401, data: Data()) == .failure(.unauthorized))
    #expect(Mema.transcript(status: 403, data: Data()) == .failure(.unauthorized))
    #expect(Mema.transcript(status: 422, data: Data()) == .failure(.noSpeech))
    #expect(Mema.transcript(status: 503, data: Data()) == .failure(.unavailable(503)))
}

@Test func listeningPausesAndResumesThroughItsPhases() {
    #expect(VoiceListening.next(.recording, on: .pause) == .pausing)
    #expect(VoiceListening.next(.pausing, on: .pauseFinished) == .paused)
    #expect(VoiceListening.next(.paused, on: .resume) == .starting)
    #expect(VoiceListening.next(.starting, on: .resumeStarted) == .recording)
    // Out of order: nothing happens.
    #expect(VoiceListening.next(.paused, on: .pause) == nil)
    #expect(VoiceListening.next(.recording, on: .resume) == nil)
    #expect(VoiceListening.next(.starting, on: .pause) == nil)
    #expect(VoiceListening.next(.pausing, on: .resume) == nil)
    #expect(VoiceListening.next(.other, on: .pause) == nil)
    #expect(VoiceListening.next(.other, on: .resume) == nil)
}

@Test func listeningToggleShowsPauseWhileRecordingAndResumeWhilePaused() {
    #expect(VoiceListening.toggle(in: .recording) == .pause)
    #expect(VoiceListening.toggle(in: .paused) == .resume)
    #expect(VoiceListening.toggle(in: .starting) == nil)
    #expect(VoiceListening.toggle(in: .pausing) == nil)
    #expect(VoiceListening.toggle(in: .other) == nil)
}

@Test func pausedSendsTheTextWithoutARecording() {
    #expect(VoiceListening.returnState(.recording) == .recording)
    #expect(VoiceListening.returnState(.paused) == .stopped)
    #expect(VoiceListening.returnState(.pausing) == .unavailable)
    #expect(VoiceListening.returnState(.starting) == .unavailable)
    // Return while paused sends the text as it is, not "finish the recording".
    #expect(VoiceReturnKey.action(state: VoiceListening.returnState(.paused), text: "typed it all") == .send)
    #expect(VoiceReturnKey.action(state: VoiceListening.returnState(.paused), text: "  ") == .ignore)

    #expect(VoiceListening.canSend(.recording, text: ""))
    #expect(VoiceListening.canSend(.paused, text: " typed it all "))
    #expect(!VoiceListening.canSend(.paused, text: " \n "))
    #expect(!VoiceListening.canSend(.paused, text: String(repeating: "a", count: VoicePrompt.maxCharacters + 1)))
    #expect(!VoiceListening.canSend(.pausing, text: "x"))
    #expect(!VoiceListening.canSend(.starting, text: "x"))
    #expect(!VoiceListening.canSend(.other, text: "x"))
}

@Test func resumeKeepsTypedEditsAndAppendsNewSpeech() {
    // What Pause leaves in the field, edited by hand, becomes Resume's draft.
    var buffer = LiveDictationBuffer()
    let draft = "fix the login, and also"
    buffer.reconcile(withViewText: draft, selection: NSRange(location: (draft as NSString).length, length: 0))
    var transcript = MemaLiveTranscript()
    transcript.apply(.partial(segment: 0, text: "check the logout"))
    buffer.apply(transcript)
    #expect(buffer.text == "fix the login, and also check the logout")
    #expect(buffer.finish(merging: "check the logout") == "fix the login, and also check the logout")
}
