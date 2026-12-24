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
        #expect(appender.merge(transcript(.partial(segment: 0, text: "ship the"))) == "ship the")
        #expect(appender.merge(transcript(.partial(segment: 0, text: "ship the feature"))) == "ship the feature")
        #expect(appender.spoken == "ship the feature")
    }

    @Test
    func speechGoesAfterTheExistingText() {
        var appender = LiveDictationAppender(base: "Fix the login.")
        #expect(appender.merge(transcript(.partial(segment: 0, text: "and test it"))) == "Fix the login. and test it")
    }

    @Test
    func noSeparatorAfterTrailingWhitespace() {
        var appender = LiveDictationAppender(base: "Notes:\n")
        #expect(appender.merge(transcript(.partial(segment: 0, text: "one"))) == "Notes:\none")
    }

    @Test
    func finalReplacesItsPartialAndNextPartialIsSeparated() {
        var appender = LiveDictationAppender(base: "Draft")
        _ = appender.merge(transcript(.partial(segment: 0, text: "ship it")))
        let field = appender.merge(transcript(
            .committed(segment: 0, text: "Ship it."),
            .partial(segment: 1, text: "then test")
        ))
        #expect(field == "Draft Ship it. then test")
    }

    @Test
    func emptyTranscriptLeavesTheFieldAsIs() {
        var appender = LiveDictationAppender(base: "Draft")
        #expect(appender.merge(MemaLiveTranscript()) == "Draft")
        _ = appender.merge(transcript(.partial(segment: 0, text: "keep me")))
        #expect(appender.merge(MemaLiveTranscript()) == "Draft keep me")
    }

    /// The stream's `done` drops the open partial; the field keeps showing it until `finish`.
    @Test
    func doneDoesNotTakeTheLastPartialBack() {
        var appender = LiveDictationAppender()
        var t = transcript(.committed(segment: 0, text: "First."), .partial(segment: 1, text: "second bit"))
        #expect(appender.merge(t) == "First. second bit")
        t.apply(.done(text: "First.", reason: "stop"))
        #expect(appender.merge(t) == "First. second bit")
    }

    @Test
    func finishKeepsTheLastPartialWhenTheWholeTranscriptLacksIt() {
        var appender = LiveDictationAppender(base: "Note:")
        _ = appender.merge(transcript(.committed(segment: 0, text: "First."), .partial(segment: 1, text: "second bit")))
        #expect(appender.finish(merging: "First.") == "Note: First. second bit")
    }

    @Test
    func finishAppendsOnlyLackingWords() {
        var appender = LiveDictationAppender()
        _ = appender.merge(transcript(.committed(segment: 0, text: "hello world")))
        #expect(appender.finish(merging: "hello world please") == "hello world please")
    }

    @Test
    func finishReturnsTheTranscriptWhenTheFieldIsBlank() {
        var appender = LiveDictationAppender(base: "   ")
        #expect(appender.finish(merging: "  Hello world.  ") == "Hello world.")
    }

    @Test
    func finishAppendsTheUploadedTranscriptToTheExistingText() {
        var appender = LiveDictationAppender(base: "Note:")
        #expect(appender.finish(merging: "ship it") == "Note: ship it")
    }

    @Test
    func finishWithNothingSaidLeavesTheFieldAlone() {
        var appender = LiveDictationAppender(base: "Just typed")
        #expect(appender.finish(merging: "") == "Just typed")
    }

    @Test
    func pauseThenTypeThenResumeAppendsAfterTheTypedText() {
        var first = LiveDictationAppender()
        _ = first.merge(transcript(.partial(segment: 0, text: "build the app")))
        var field = first.finish(merging: "Build the app.")
        #expect(field == "build the app")

        field = "Build the iOS app, then" // typed while paused
        var resumed = LiveDictationAppender(base: field)
        #expect(resumed.merge(transcript(.partial(segment: 0, text: "deploy it"))) == "Build the iOS app, then deploy it")
        #expect(resumed.finish(merging: "deploy it") == "Build the iOS app, then deploy it")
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
    var appender = LiveDictationAppender(base: "In claudio:")
    var t = MemaLiveTranscript()
    t.apply(.partial(segment: 0, text: "add live"))
    #expect(appender.merge(t) == "In claudio: add live")
    t.apply(.committed(segment: 0, text: "Add live writing."))
    #expect(appender.merge(t) == "In claudio: Add live writing.")
    #expect(appender.finish(merging: "Add live writing.") == "In claudio: Add live writing.")
}
