import Foundation
import Testing
import ClaudioCore

// Ported from VVTerm with the live dictation code.

struct MemaStreamEventTests {
    @Test
    func decodesReady() throws {
        let json = #"{"type":"ready","session":"s1","model_id":"qwen","engine":"qwen3_asr_cuda","model":"m","sample_rate":16000,"max_seconds":300}"#
        #expect(try MemaStreamEvent.decode(json) == .ready(maxSeconds: 300))
    }

    @Test
    func decodesPartialAndIgnoresDiagnosticFields() throws {
        let json = #"{"type":"partial","segment":2,"text":"ship the feature","audio_seconds":4.2,"decode_ms":180}"#
        #expect(try MemaStreamEvent.decode(json) == .partial(segment: 2, text: "ship the feature"))
    }

    @Test
    func decodesFinalAsCommitted() throws {
        let json = #"{"type":"final","segment":0,"text":"Ship the feature."}"#
        #expect(try MemaStreamEvent.decode(json) == .committed(segment: 0, text: "Ship the feature."))
    }

    @Test
    func decodesDone() throws {
        let json = #"{"type":"done","text":"a b","segments":2,"duration_seconds":3.1,"processing_seconds":0.4,"reason":"max_duration"}"#
        #expect(try MemaStreamEvent.decode(json) == .done(text: "a b", reason: "max_duration"))
    }

    @Test
    func decodesEveryErrorCode() throws {
        let codes: [(String, MemaStreamErrorCode)] = [
            ("bad_request", .badRequest),
            ("unknown_model", .unknownModel),
            ("not_streamable", .notStreamable),
            ("busy", .busy),
            ("idle_timeout", .idleTimeout),
            ("engine_unavailable", .engineUnavailable),
            ("brand_new", .other("brand_new")),
        ]
        for (wire, expected) in codes {
            let json = #"{"type":"error","code":"\#(wire)","message":"why"}"#
            #expect(try MemaStreamEvent.decode(json) == .error(code: expected, message: "why"))
        }
    }

    @Test
    func skipsAMessageTypeItDoesNotKnow() throws {
        #expect(try MemaStreamEvent.decode(#"{"type":"metrics","x":1}"#) == nil)
    }

    @Test
    func rejectsMalformedAndIncompleteMessages() {
        for json in ["not json", #"{"type":"partial","segment":0}"#, #"{"type":"done"}"#, #"{"text":"x"}"#] {
            #expect(throws: MemaStreamDecodingError.malformed) {
                _ = try MemaStreamEvent.decode(json)
            }
        }
    }
}

struct MemaLiveTranscriptTests {
    private func transcript(_ events: MemaStreamEvent...) -> MemaLiveTranscript {
        var transcript = MemaLiveTranscript()
        events.forEach { transcript.apply($0) }
        return transcript
    }

    @Test
    func aRevisedPartialReplacesTheLastPartial() {
        let result = transcript(
            .partial(segment: 0, text: "ship the"),
            .partial(segment: 0, text: "ship the fixture")
        )
        #expect(result.displayText == "ship the fixture")
        #expect(result.committed.isEmpty)
    }

    @Test
    func aSegmentRolloverKeepsTheFinalAndStartsANewPartial() {
        let result = transcript(
            .partial(segment: 0, text: "ship the feature"),
            .committed(segment: 0, text: "Ship the feature."),
            .partial(segment: 1, text: "then run")
        )
        #expect(result.displayText == "Ship the feature. then run")
        #expect(result.committed.map(\.text) == ["Ship the feature."])
        #expect(result.partial == MemaLiveTranscript.Segment(index: 1, text: "then run"))
    }

    @Test
    func aFinalReplacesTheOpenPartialOfItsSegmentEvenWhenItDiffers() {
        let result = transcript(
            .partial(segment: 0, text: "ship the fixture"),
            .committed(segment: 0, text: "Ship the feature.")
        )
        #expect(result.displayText == "Ship the feature.")
        #expect(result.partial == nil)
    }

    @Test
    func aPartialForAnAlreadyCommittedSegmentIsIgnored() {
        let result = transcript(
            .committed(segment: 0, text: "Hello."),
            .partial(segment: 0, text: "stale")
        )
        #expect(result.displayText == "Hello.")
        #expect(result.partial == nil)
    }

    @Test
    func aDuplicateFinalIsIgnored() {
        let result = transcript(
            .committed(segment: 0, text: "Hello."),
            .committed(segment: 0, text: "Hello again.")
        )
        #expect(result.committed.map(\.text) == ["Hello."])
    }

    @Test
    func doneKeepsTheServersTextAndClearsThePartial() {
        let result = transcript(
            .committed(segment: 0, text: "Hello."),
            .partial(segment: 1, text: "wor"),
            .done(text: "Hello. world", reason: "stop")
        )
        #expect(result.doneText == "Hello. world")
        #expect(result.partial == nil)
    }

    @Test
    func emptyFinalsDoNotLeaveDoubleSpaces() {
        let result = transcript(
            .committed(segment: 0, text: "Hello."),
            .committed(segment: 1, text: "  "),
            .partial(segment: 2, text: " there ")
        )
        #expect(result.displayText == "Hello. there")
    }

    @Test
    func countsWordsOfFinalsAndPartial() {
        let result = transcript(
            .committed(segment: 0, text: "one two"),
            .partial(segment: 1, text: "three")
        )
        #expect(result.wordCount == 3)
        #expect(MemaLiveTranscript.words("  a\nb   c ") == ["a", "b", "c"])
    }

    @Test
    func readyAndErrorEventsDoNotChangeTheText() {
        let result = transcript(
            .ready(maxSeconds: 300),
            .error(code: .busy, message: "x")
        )
        #expect(result.isEmpty)
    }
}

struct LiveDictationAppenderTests {
    private func transcript(_ events: MemaStreamEvent...) -> MemaLiveTranscript {
        var transcript = MemaLiveTranscript()
        events.forEach { transcript.apply($0) }
        return transcript
    }

    @Test
    func emptyFieldTakesThePartialAndItsRevisions() {
        var appender = LiveDictationAppender()
        var field = appender.merge(transcript(.partial(segment: 0, text: "ship the")), into: "")
        #expect(field == "ship the")
        field = appender.merge(transcript(.partial(segment: 0, text: "ship the feature")), into: field)
        #expect(field == "ship the feature")
        #expect(appender.openTail == "ship the feature")
    }

    @Test
    func speechGoesAfterTheDraft() {
        var appender = LiveDictationAppender()
        let field = appender.merge(transcript(.partial(segment: 0, text: "and test it")), into: "Fix the login.")
        #expect(field == "Fix the login. and test it")
    }

    @Test
    func finalReplacesItsPartialAndNextPartialIsSeparated() {
        var appender = LiveDictationAppender()
        var field = appender.merge(transcript(.partial(segment: 0, text: "ship it")), into: "")
        field = appender.merge(transcript(
            .committed(segment: 0, text: "Ship it."),
            .partial(segment: 1, text: "then test")
        ), into: field)
        #expect(field == "Ship it. then test")
        #expect(appender.dictatedWordCount == 2)
    }

    /// The reported bug: the caret moved into the middle, a word typed there, then more speech.
    @Test
    func editInTheMiddleThenSpeakAppendsAtTheEnd() {
        var appender = LiveDictationAppender()
        var field = appender.merge(transcript(.committed(segment: 0, text: "Fix the login page.")), into: "")
        field = "Fix the broken login page."
        field = appender.merge(transcript(
            .committed(segment: 0, text: "Fix the login page."),
            .partial(segment: 1, text: "and add a test")
        ), into: field)
        #expect(field == "Fix the broken login page. and add a test")
    }

    @Test
    func editInTheMiddleOfTheDraftKeepsItAcrossPartialsAndFinal() {
        var appender = LiveDictationAppender()
        var field = appender.merge(transcript(.partial(segment: 0, text: "please")), into: "Deploy the app.")
        #expect(field == "Deploy the app. please")
        field = "Deploy the iOS app. please"
        field = appender.merge(transcript(.partial(segment: 0, text: "please hurry")), into: field)
        #expect(field == "Deploy the iOS app. please hurry")
        field = appender.merge(transcript(.committed(segment: 0, text: "Please hurry.")), into: field)
        #expect(field == "Deploy the iOS app. Please hurry.")
        #expect(appender.openTail == "")
    }

    @Test
    func editDuringAnActivePartialBeforeItIsKept() {
        var appender = LiveDictationAppender()
        var field = appender.merge(transcript(
            .committed(segment: 0, text: "Hello."),
            .partial(segment: 1, text: "run")
        ), into: "")
        field = "Hi. run"
        field = appender.merge(transcript(
            .committed(segment: 0, text: "Hello."),
            .partial(segment: 1, text: "run tests")
        ), into: field)
        #expect(field == "Hi. run tests")
    }

    @Test
    func editInsideThePartialAdoptsItWithoutRepeatingWords() {
        var appender = LiveDictationAppender()
        var field = appender.merge(transcript(.partial(segment: 0, text: "ship the fixture")), into: "")
        field = "ship the feature"
        field = appender.merge(transcript(.partial(segment: 0, text: "ship the fixture now")), into: field)
        #expect(field == "ship the feature now")
        #expect(appender.adoption == LiveDictationAppender.Adoption(segment: 0, wordCount: 3))

        field = appender.merge(transcript(.committed(segment: 0, text: "Ship the fixture now.")), into: field)
        #expect(field == "ship the feature now.")
        #expect(appender.adoption == nil)
        #expect(appender.dictatedWordCount == 4)
    }

    @Test
    func typingAfterThePartialAdoptsItAndSpeechContinuesAfterTheTyping() {
        var appender = LiveDictationAppender()
        var field = appender.merge(transcript(.partial(segment: 0, text: "hello")), into: "")
        field = "hello world"
        field = appender.merge(transcript(.partial(segment: 0, text: "hello there")), into: field)
        #expect(field == "hello world there")
    }

    @Test
    func deletingTheWholeFieldDuringSpeechKeepsItDeleted() {
        var appender = LiveDictationAppender()
        var field = appender.merge(transcript(.committed(segment: 0, text: "Wrong start.")), into: "")
        field = ""
        field = appender.merge(transcript(
            .committed(segment: 0, text: "Wrong start."),
            .partial(segment: 1, text: "right one")
        ), into: field)
        #expect(field == "right one")
    }

    @Test
    func finalizedSpeechIsNeverLostWhenTheFieldChanges() {
        var appender = LiveDictationAppender()
        var field = appender.merge(transcript(.partial(segment: 0, text: "first part")), into: "Note:")
        field = "Edited note:" + field.dropFirst("Note:".count)
        field = appender.merge(transcript(
            .committed(segment: 0, text: "First part."),
            .committed(segment: 1, text: "Second part."),
            .partial(segment: 2, text: "third")
        ), into: field)
        #expect(field == "Edited note: First part. Second part. third")
    }

    @Test
    func emptyTranscriptKeepsTheOpenPartialAsText() {
        var appender = LiveDictationAppender()
        let field = appender.merge(transcript(.partial(segment: 0, text: "keep me")), into: "")
        #expect(appender.merge(MemaLiveTranscript(), into: field) == "keep me")
        #expect(appender.openTail == "")
        #expect(appender.dictatedWordCount == 2)
    }

    @Test
    func pauseThenResumeAppendsAfterEditsMadeWhilePaused() {
        var first = LiveDictationAppender()
        var field = first.merge(transcript(.partial(segment: 0, text: "build the app")), into: "")
        field = first.finish(merging: "Build the app.", into: field)
        #expect(field == "build the app")

        field = "Build the iOS app, " + "then"
        var resumed = LiveDictationAppender()
        field = resumed.merge(transcript(.partial(segment: 0, text: "deploy it")), into: field)
        #expect(field == "Build the iOS app, then deploy it")
        field = resumed.finish(merging: "deploy it", into: field)
        #expect(field == "Build the iOS app, then deploy it")
    }

    @Test
    func finishAppendsOnlyLackingWords() {
        var appender = LiveDictationAppender()
        let field = appender.merge(transcript(.committed(segment: 0, text: "hello world")), into: "")
        #expect(appender.finish(merging: "hello world please", into: field) == "hello world please")
        #expect(appender.dictatedWordCount == 3)
    }

    @Test
    func finishKeepsEditsMadeToThePartial() {
        var appender = LiveDictationAppender()
        _ = appender.merge(transcript(.partial(segment: 0, text: "ship the fixture")), into: "")
        #expect(appender.finish(merging: "Ship the fixture.", into: "ship the feature") == "ship the feature")
    }

    @Test
    func finishKeepsEditsInTheMiddle() {
        var appender = LiveDictationAppender()
        _ = appender.merge(transcript(.partial(segment: 0, text: "open tail")), into: "Draft.")
        #expect(appender.finish(merging: "open tail now", into: "My draft. open tail") == "My draft. open tail now")
    }

    @Test
    func finishReturnsTheTranscriptWhenTheFieldIsBlank() {
        var appender = LiveDictationAppender()
        #expect(appender.finish(merging: "  Hello world.  ", into: "   ") == "Hello world.")
    }

    @Test
    func finishAppendsTheUploadedTranscriptToTypedText() {
        var appender = LiveDictationAppender()
        #expect(appender.finish(merging: "ship it", into: "Note:") == "Note: ship it")
    }

    @Test
    func finishWithNothingSaidLeavesTheFieldAlone() {
        var appender = LiveDictationAppender()
        #expect(appender.finish(merging: "", into: "Just typed") == "Just typed")
    }
}

@Test func pcmFramesAreHundredMillisecondsAndFlushKeepsTheRest() {
    var batcher = MemaPCMFrameBatcher()
    #expect(batcher.append(Array(repeating: 0.5, count: 1_000)).isEmpty)
    let frames = batcher.append(Array(repeating: 0.5, count: 2_500))
    #expect(frames.count == 2)
    #expect(frames.allSatisfy { $0.count == 3_200 })
    #expect(batcher.flush()?.count == 300 * 2)
    #expect(batcher.flush() == nil)
}

@Test func pcm16ClampsAndIsLittleEndian() {
    #expect(PCM16Encoding.encode([Float]([1, -2, .nan])) == Data([0xFF, 0x7F, 0x01, 0x80, 0x00, 0x00]))
}

@Test func wavHasAHeaderAndTheSamples() {
    let wav = PCM16Encoding.wav([0, 0, 0], sampleRate: 16_000)
    #expect(wav.count == 44 + 6)
    #expect(String(decoding: wav.prefix(4), as: UTF8.self) == "RIFF")
    #expect(String(decoding: wav[8..<12], as: UTF8.self) == "WAVE")
    #expect(wav[24..<28] == Data([0x80, 0x3E, 0x00, 0x00]))
}

@Test func streamURLSwapsTheScheme() throws {
    let https = try #require(URL(string: "https://mema.chiq.me"))
    #expect(Mema.streamURL(https)?.absoluteString == "wss://mema.chiq.me/v1/stream")
    let lan = try #require(URL(string: "http://192.168.1.3:8787/"))
    #expect(Mema.streamURL(lan)?.absoluteString == "ws://192.168.1.3:8787/v1/stream")
}

@Test func streamStartCarriesThePrompt() throws {
    let start = Mema.streamStartMessage(prompt: "Vocabulary: claudio.")
    let json = try #require(try JSONSerialization.jsonObject(with: Data(start.utf8)) as? [String: String])
    #expect(json == ["type": "start", "prompt": "Vocabulary: claudio."])
}

@Test func healthSaysWhetherTheDefaultModelStreams() throws {
    let live = #"{"ok":true,"model":"Qwen3-ASR","default_model_id":"qwen","models":[{"id":"qwen","label":"Q","description":"d","streaming":true},{"id":"w","label":"W","description":"d"}]}"#
    #expect(try JSONDecoder().decode(Mema.Health.self, from: Data(live.utf8)).defaultModelStreams)
    let upload = #"{"ok":true,"model":"Whisper","default_model_id":"w","models":[{"id":"w","label":"W","description":"d"}]}"#
    #expect(try !JSONDecoder().decode(Mema.Health.self, from: Data(upload.utf8)).defaultModelStreams)
    let old = #"{"ok":true,"model":"Whisper"}"#
    #expect(try !JSONDecoder().decode(Mema.Health.self, from: Data(old.utf8)).defaultModelStreams)
}

@Test func typedDraftStaysAndDictationFollowsIt() {
    var appender = LiveDictationAppender()
    var t = MemaLiveTranscript()
    t.apply(.partial(segment: 0, text: "add live"))
    var field = appender.merge(t, into: "In claudio:")
    #expect(field == "In claudio: add live")
    t.apply(.committed(segment: 0, text: "Add live writing."))
    field = appender.merge(t, into: field)
    #expect(field == "In claudio: Add live writing.")
    #expect(appender.finish(merging: "Add live writing.", into: field) == "In claudio: Add live writing.")
}
