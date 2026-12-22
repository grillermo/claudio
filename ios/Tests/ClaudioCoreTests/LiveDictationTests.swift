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

struct LiveDictationBufferTests {
    private func transcript(_ events: MemaStreamEvent...) -> MemaLiveTranscript {
        var transcript = MemaLiveTranscript()
        events.forEach { transcript.apply($0) }
        return transcript
    }

    @Test
    func partialFillsAndReplacesTheTail() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "ship the")))
        #expect(buffer.text == "ship the")
        #expect(buffer.tailStart == 0)

        buffer.apply(transcript(.partial(segment: 0, text: "ship the feature")))
        #expect(buffer.text == "ship the feature")
        #expect(buffer.tailStart == 0)
    }

    @Test
    func finalCommitsAndSeparatesNextPartialWithSpace() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "ship it")))
        buffer.apply(transcript(
            .committed(segment: 0, text: "Ship it."),
            .partial(segment: 1, text: "then test")
        ))
        #expect(buffer.text == "Ship it. then test")
        #expect(buffer.tailStart == ("Ship it." as NSString).length)
        #expect(buffer.dictatedWordCount == 2)
    }

    @Test
    func caretAtEndFollowsIncomingText() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "hello")))
        #expect(buffer.selection == NSRange(location: 5, length: 0))

        buffer.apply(transcript(.partial(segment: 0, text: "hello world")))
        #expect(buffer.selection == NSRange(location: 11, length: 0))
    }

    @Test
    func caretInCommittedTextStaysPut() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(
            .committed(segment: 0, text: "Hello."),
            .partial(segment: 1, text: "wor")
        ))
        buffer.selectionMoved(NSRange(location: 2, length: 0))

        buffer.apply(transcript(
            .committed(segment: 0, text: "Hello."),
            .partial(segment: 1, text: "world again")
        ))
        #expect(buffer.text == "Hello. world again")
        #expect(buffer.selection == NSRange(location: 2, length: 0))
    }

    @Test
    func selectionBeforeTailStaysIntact() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(
            .committed(segment: 0, text: "Hello world."),
            .partial(segment: 1, text: "more")
        ))
        buffer.selectionMoved(NSRange(location: 0, length: 5))

        buffer.apply(transcript(
            .committed(segment: 0, text: "Hello world."),
            .partial(segment: 1, text: "more words here")
        ))
        #expect(buffer.selection == NSRange(location: 0, length: 5))
    }

    @Test
    func editBeforeTailSurvivesSubsequentPartials() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(
            .committed(segment: 0, text: "Hello."),
            .partial(segment: 1, text: "run")
        ))
        buffer.userReplaced(range: NSRange(location: 0, length: 5), with: "Hi")
        #expect(buffer.text == "Hi. run")

        buffer.apply(transcript(
            .committed(segment: 0, text: "Hello."),
            .partial(segment: 1, text: "run tests")
        ))
        #expect(buffer.text == "Hi. run tests")
    }

    @Test
    func editInsideTailTakesOverWithoutRepeatingWords() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "ship the fixture")))
        buffer.userReplaced(range: NSRange(location: 9, length: 7), with: "feature")
        #expect(buffer.text == "ship the feature")
        #expect(buffer.adoption == LiveDictationBuffer.Adoption(segment: 0, wordCount: 3))

        buffer.apply(transcript(.partial(segment: 0, text: "ship the fixture now")))
        #expect(buffer.text == "ship the feature now")
    }

    @Test
    func typingAtEndOfTailAdoptsIt() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "hello")))
        buffer.userReplaced(range: NSRange(location: 5, length: 0), with: " world")
        #expect(buffer.text == "hello world")
        #expect(buffer.adoption == LiveDictationBuffer.Adoption(segment: 0, wordCount: 1))

        buffer.apply(transcript(.partial(segment: 0, text: "hello there")))
        #expect(buffer.text == "hello world there")
    }

    @Test
    func finalForAdoptedSegmentOnlyAddsNewWords() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "ship the fixture")))
        buffer.userReplaced(range: NSRange(location: 9, length: 7), with: "feature")

        buffer.apply(transcript(.committed(segment: 0, text: "Ship the fixture now.")))
        #expect(buffer.text == "ship the feature now.")
        #expect(buffer.adoption == nil)
        #expect(buffer.dictatedWordCount == 4)
    }

    @Test
    func insertionAtStartOfTailLandsInCommittedTextAndKeepsTailSeparator() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(
            .committed(segment: 0, text: "Hello"),
            .partial(segment: 1, text: "world")
        ))
        #expect(buffer.text == "Hello world")
        #expect(buffer.tailStart == 5)

        buffer.userReplaced(range: NSRange(location: 5, length: 0), with: ",")
        #expect(buffer.text == "Hello, world")
        #expect(buffer.tailStart == 6)

        buffer.apply(transcript(
            .committed(segment: 0, text: "Hello"),
            .partial(segment: 1, text: "world!")
        ))
        #expect(buffer.text == "Hello, world!")
    }

    @Test
    func typingIntoEmptyTailExtendsCommittedText() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.committed(segment: 0, text: "Hello.")))
        buffer.userReplaced(range: NSRange(location: 6, length: 0), with: " Note:")
        #expect(buffer.text == "Hello. Note:")
        #expect(buffer.tailStart == 12)
        #expect(buffer.adoption == nil)
    }

    @Test
    func userCaretIsPlacedAfterInsertion() {
        var buffer = LiveDictationBuffer()
        buffer.userReplaced(range: NSRange(location: 0, length: 0), with: "abc")
        #expect(buffer.selection == NSRange(location: 3, length: 0))

        buffer.userReplaced(range: NSRange(location: 1, length: 1), with: "XYZ")
        #expect(buffer.text == "aXYZc")
        #expect(buffer.selection == NSRange(location: 4, length: 0))
    }

    @Test
    func emptyTranscriptCommitsTailWithoutDeleting() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "keep me")))
        buffer.apply(MemaLiveTranscript())

        #expect(buffer.text == "keep me")
        #expect(buffer.tailStart == 7)
        #expect(buffer.tailSegment == nil)
        #expect(buffer.dictatedWordCount == 2)
    }

    @Test
    func finishAppendsOnlyLackingWords() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.committed(segment: 0, text: "hello world")))

        let result = buffer.finish(merging: "hello world please")
        #expect(result == "hello world please")
        #expect(buffer.dictatedWordCount == 3)
    }

    @Test
    func finishKeepsUserEdits() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "ship the fixture")))
        buffer.userReplaced(range: NSRange(location: 9, length: 7), with: "feature")

        let result = buffer.finish(merging: "Ship the fixture.")
        #expect(result == "ship the feature")
    }

    @Test
    func finishReturnsFinalTextWhenBlankAndNothingDictated() {
        var buffer = LiveDictationBuffer()
        buffer.userReplaced(range: NSRange(location: 0, length: 0), with: "   ")

        let result = buffer.finish(merging: "  Hello world.  ")
        #expect(result == "Hello world.")
    }

    @Test
    func finishMergesTypedTextWithUploadedTranscript() {
        var buffer = LiveDictationBuffer()
        buffer.userReplaced(range: NSRange(location: 0, length: 0), with: "Note:")

        let result = buffer.finish(merging: "ship it")
        #expect(result == "Note: ship it")
    }

    @Test
    func finishCommitsOpenTailItself() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "open tail")))

        let result = buffer.finish(merging: "open tail")
        #expect(result == "open tail")
        #expect(buffer.tailStart == 9)
        #expect(buffer.tailSegment == nil)
        #expect(buffer.dictatedWordCount == 2)
    }

    @Test
    func reconcileTurnsViewSideChangeIntoUserEdit() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(.partial(segment: 0, text: "ship the fixture")))

        buffer.reconcile(
            withViewText: "ship the feature",
            selection: NSRange(location: 16, length: 0)
        )
        #expect(buffer.text == "ship the feature")
        #expect(buffer.adoption == LiveDictationBuffer.Adoption(segment: 0, wordCount: 3))
        #expect(buffer.selection == NSRange(location: 16, length: 0))
    }

    @Test
    func resetEmptiesEverything() {
        var buffer = LiveDictationBuffer()
        buffer.apply(transcript(
            .committed(segment: 0, text: "Hello."),
            .partial(segment: 1, text: "world")
        ))
        buffer.reset()

        #expect(buffer == LiveDictationBuffer())
        #expect(buffer.text == "")
        #expect(buffer.selection == NSRange(location: 0, length: 0))
        #expect(buffer.dictatedWordCount == 0)
        #expect(buffer.tailStart == 0)
        #expect(buffer.tailSegment == nil)
        #expect(buffer.adoption == nil)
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
    var buffer = LiveDictationBuffer()
    buffer.reconcile(withViewText: "In claudio:", selection: NSRange(location: 11, length: 0))
    var t = MemaLiveTranscript()
    t.apply(.partial(segment: 0, text: "add live"))
    buffer.apply(t)
    #expect(buffer.text == "In claudio: add live")
    t.apply(.committed(segment: 0, text: "Add live writing."))
    buffer.apply(t)
    #expect(buffer.text == "In claudio: Add live writing.")
    #expect(buffer.finish(merging: "Add live writing.") == "In claudio: Add live writing.")
}
