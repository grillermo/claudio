import Foundation

// Live dictation: mema's /v1/stream events, the transcript they build, and the editable
// buffer that merges that transcript with what the user types while speaking. Ported from
// VVTerm (Features/VoiceInput and ClaudeSessionLaunch/Domain).

/// The `error` codes of mema's `/v1/stream` protocol (server/README.md, "Server to client").
public enum MemaStreamErrorCode: Equatable, Sendable {
    case badRequest
    case unknownModel
    case notStreamable
    case busy
    case idleTimeout
    case engineUnavailable
    /// A code a newer server sends.
    case other(String)

    public init(wire: String) {
        switch wire {
        case "bad_request": self = .badRequest
        case "unknown_model": self = .unknownModel
        case "not_streamable": self = .notStreamable
        case "busy": self = .busy
        case "idle_timeout": self = .idleTimeout
        case "engine_unavailable": self = .engineUnavailable
        default: self = .other(wire)
        }
    }
}

public enum MemaStreamDecodingError: Error, Equatable, Sendable {
    case malformed
}

/// One JSON text frame from the server. The wire name `final` is `committed`
/// here because `final` is a Swift keyword.
public enum MemaStreamEvent: Equatable, Sendable {
    case ready(maxSeconds: Int)
    case partial(segment: Int, text: String)
    case committed(segment: Int, text: String)
    case done(text: String, reason: String)
    case error(code: MemaStreamErrorCode, message: String)

    /// Nil for a message type this client does not know, so a newer server can
    /// add events without breaking dictation. Throws for JSON that is not a
    /// message of a known type.
    public static func decode(_ json: String) throws -> MemaStreamEvent? {
        guard let wire = try? JSONDecoder().decode(Wire.self, from: Data(json.utf8)) else {
            throw MemaStreamDecodingError.malformed
        }
        switch wire.type {
        case "ready":
            return .ready(maxSeconds: wire.maxSeconds ?? 300)
        case "partial":
            guard let segment = wire.segment, let text = wire.text else { throw MemaStreamDecodingError.malformed }
            return .partial(segment: segment, text: text)
        case "final":
            guard let segment = wire.segment, let text = wire.text else { throw MemaStreamDecodingError.malformed }
            return .committed(segment: segment, text: text)
        case "done":
            guard let text = wire.text else { throw MemaStreamDecodingError.malformed }
            return .done(text: text, reason: wire.reason ?? "stop")
        case "error":
            guard let code = wire.code else { throw MemaStreamDecodingError.malformed }
            return .error(code: MemaStreamErrorCode(wire: code), message: wire.message ?? "")
        default:
            return nil
        }
    }

    private struct Wire: Decodable {
        let type: String
        let segment: Int?
        let text: String?
        let code: String?
        let message: String?
        let reason: String?
        let maxSeconds: Int?

        private enum CodingKeys: String, CodingKey {
            case type, segment, text, code, message, reason
            case maxSeconds = "max_seconds"
        }
    }
}

/// What a live stream has said so far: the committed segments and the one open
/// segment. Pure: the coordinator feeds it events, the UI reads `displayText`.
public struct MemaLiveTranscript: Equatable, Sendable {
    public struct Segment: Equatable, Sendable {
        public let index: Int
        public let text: String

        public init(index: Int, text: String) {
            self.index = index
            self.text = text
        }
    }

    public private(set) var committed: [Segment] = []
    /// The open segment's whole text; each `partial` replaces it.
    public private(set) var partial: Segment?
    /// The server's `done` text: every non-empty final joined with spaces.
    public private(set) var doneText: String?

    public init() {}

    public var isEmpty: Bool {
        committed.isEmpty && partial == nil && doneText == nil
    }

    /// Finals and the open partial joined with single spaces.
    public var displayText: String {
        var parts = committed.map(\.text).filter { !$0.isEmpty }
        if let partial, !partial.text.isEmpty {
            parts.append(partial.text)
        }
        return parts.joined(separator: " ")
    }

    public var wordCount: Int {
        committed.reduce(0) { $0 + Self.words($1.text).count } + (partial.map { Self.words($0.text).count } ?? 0)
    }

    public mutating func apply(_ event: MemaStreamEvent) {
        switch event {
        case .partial(let segment, let text):
            guard doneText == nil, !hasCommitted(segment) else { return }
            partial = Segment(index: segment, text: text.trimmingCharacters(in: .whitespacesAndNewlines))
        case .committed(let segment, let text):
            guard !hasCommitted(segment) else { return }
            committed.append(Segment(index: segment, text: text.trimmingCharacters(in: .whitespacesAndNewlines)))
            if let open = partial, open.index <= segment {
                partial = nil
            }
        case .done(let text, _):
            doneText = text
            partial = nil
        case .ready, .error:
            break
        }
    }

    /// Whitespace-separated words; the unit the editable buffer counts in.
    public static func words(_ text: String) -> [String] {
        text.split(whereSeparator: \.isWhitespace).map(String.init)
    }

    private func hasCommitted(_ segment: Int) -> Bool {
        committed.contains { $0.index == segment }
    }
}

/// Merges live streaming dictation with concurrent user edits in a single text buffer.
///
/// Committed text (`0..<tailStart`) belongs to the user and is never rewritten by
/// subsequent partial updates. Only the uncommitted tail (`tailStart...`) is replaced
/// as the open segment revises. Editing inside the tail hands ownership of the tail
/// over to the user and records how many words of that segment were adopted so the
/// stream does not repeat them.
public struct LiveDictationBuffer: Equatable, Sendable {
    public struct Adoption: Equatable, Sendable {
        public let segment: Int
        public var wordCount: Int

        public init(segment: Int, wordCount: Int) {
            self.segment = segment
            self.wordCount = wordCount
        }
    }

    public private(set) var text = ""
    public private(set) var selection = NSRange(location: 0, length: 0)
    public private(set) var dictatedWordCount = 0
    public private(set) var tailStart = 0
    public private(set) var tailSegment: Int?
    public private(set) var adoption: Adoption?

    private var tailSeparator = ""
    private var appliedFinals = 0

    public init() {}

    public mutating func apply(_ transcript: MemaLiveTranscript) {
        if transcript.isEmpty {
            commitTail()
            appliedFinals = 0
            adoption = nil
            return
        }

        let nsText = text as NSString
        let oldLength = nsText.length
        let oldTailStart = tailStart
        let oldSelection = selection
        let wasAtEnd = oldSelection.location == oldLength && oldSelection.length == 0

        var committedPrefix = nsText.substring(to: oldTailStart)

        for segment in transcript.committed.dropFirst(appliedFinals) {
            let words = MemaLiveTranscript.words(segment.text)
            let dropCount = adoptedWords(for: segment.index)
            let remaining = words.dropFirst(min(dropCount, words.count))
            if !remaining.isEmpty {
                committedPrefix += separator(after: committedPrefix) + remaining.joined(separator: " ")
                dictatedWordCount += remaining.count
            }
            if adoption?.segment == segment.index {
                adoption = nil
            }
            if tailSegment == segment.index {
                tailSegment = nil
                tailSeparator = ""
            }
        }
        appliedFinals = transcript.committed.count

        let newTailStart = (committedPrefix as NSString).length
        let newText: String

        if let partial = transcript.partial {
            let words = MemaLiveTranscript.words(partial.text)
            let dropCount = adoptedWords(for: partial.index)
            let remaining = words.dropFirst(min(dropCount, words.count))
            if !remaining.isEmpty {
                let sep: String
                if tailSegment == partial.index {
                    sep = tailSeparator
                } else {
                    sep = separator(after: committedPrefix)
                    tailSeparator = sep
                    tailSegment = partial.index
                }
                newText = committedPrefix + sep + remaining.joined(separator: " ")
            } else {
                tailSegment = nil
                tailSeparator = ""
                newText = committedPrefix
            }
        } else {
            tailSegment = nil
            tailSeparator = ""
            newText = committedPrefix
        }

        text = newText
        tailStart = newTailStart
        selection = selectionAfterApply(
            oldSelection: oldSelection,
            oldTailStart: oldTailStart,
            wasAtEnd: wasAtEnd,
            newLength: (newText as NSString).length
        )
    }

    public mutating func userReplaced(range: NSRange, with replacement: String) {
        let nsText = text as NSString
        guard range.location != NSNotFound,
              range.location >= 0,
              range.length >= 0,
              NSMaxRange(range) <= nsText.length else {
            return
        }

        let oldTail = nsText.substring(from: tailStart)
        text = nsText.replacingCharacters(in: range, with: replacement)
        let replacementLength = (replacement as NSString).length
        let delta = replacementLength - range.length

        if (range.length == 0 && range.location <= tailStart) || NSMaxRange(range) <= tailStart {
            tailStart += delta
        } else {
            takeOver(oldTail)
            tailStart = (text as NSString).length
        }

        selection = NSRange(location: range.location + replacementLength, length: 0)
    }

    public mutating func selectionMoved(_ range: NSRange) {
        selection = clamp(range, to: (text as NSString).length)
    }

    public mutating func reconcile(withViewText viewText: String, selection newSelection: NSRange) {
        if viewText != text {
            let oldUnits = Array(text.utf16)
            let newUnits = Array(viewText.utf16)

            var prefix = 0
            while prefix < oldUnits.count && prefix < newUnits.count && oldUnits[prefix] == newUnits[prefix] {
                prefix += 1
            }

            var suffix = 0
            while suffix < (oldUnits.count - prefix)
                    && suffix < (newUnits.count - prefix)
                    && oldUnits[oldUnits.count - 1 - suffix] == newUnits[newUnits.count - 1 - suffix] {
                suffix += 1
            }

            let replaceRange = NSRange(location: prefix, length: oldUnits.count - prefix - suffix)
            let replacementSlice = newUnits[prefix..<(newUnits.count - suffix)]
            let replacement = String(decoding: replacementSlice, as: UTF16.self)

            let candidate = (text as NSString).replacingCharacters(in: replaceRange, with: replacement)
            if candidate == viewText {
                userReplaced(range: replaceRange, with: replacement)
            } else {
                let oldTail = (text as NSString).substring(from: tailStart)
                takeOver(oldTail)
                text = viewText
                tailStart = (text as NSString).length
            }
        }

        selection = clamp(newSelection, to: (text as NSString).length)
    }

    public mutating func finish(merging finalText: String) -> String {
        commitTail()
        let trimmedFinal = finalText.trimmingCharacters(in: .whitespacesAndNewlines)

        if dictatedWordCount == 0 && text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            text = trimmedFinal
            dictatedWordCount = MemaLiveTranscript.words(trimmedFinal).count
            tailStart = (text as NSString).length
            selection = NSRange(location: tailStart, length: 0)
            return trimmedFinal
        }

        let finalWords = MemaLiveTranscript.words(trimmedFinal)
        let remaining = finalWords.dropFirst(min(dictatedWordCount, finalWords.count))
        if !remaining.isEmpty {
            text += separator(after: text) + remaining.joined(separator: " ")
            dictatedWordCount += remaining.count
            tailStart = (text as NSString).length
            selection = NSRange(location: tailStart, length: 0)
        }

        return text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    public mutating func reset() {
        self = LiveDictationBuffer()
    }

    // MARK: - Helpers

    private mutating func commitTail() {
        let nsText = text as NSString
        if tailStart < nsText.length {
            let tail = nsText.substring(from: tailStart)
            dictatedWordCount += MemaLiveTranscript.words(tail).count
        }
        tailStart = nsText.length
        tailSegment = nil
        tailSeparator = ""
    }

    private mutating func takeOver(_ oldTail: String) {
        let wordCount = MemaLiveTranscript.words(oldTail).count
        dictatedWordCount += wordCount
        if let segment = tailSegment {
            if var existing = adoption, existing.segment == segment {
                existing.wordCount += wordCount
                adoption = existing
            } else {
                adoption = Adoption(segment: segment, wordCount: wordCount)
            }
        }
        tailSegment = nil
        tailSeparator = ""
    }

    private func adoptedWords(for segment: Int) -> Int {
        adoption?.segment == segment ? (adoption?.wordCount ?? 0) : 0
    }

    private func separator(after prefix: String) -> String {
        guard let last = prefix.last, !last.isWhitespace else {
            return ""
        }
        return " "
    }

    private func selectionAfterApply(
        oldSelection: NSRange,
        oldTailStart: Int,
        wasAtEnd: Bool,
        newLength: Int
    ) -> NSRange {
        if wasAtEnd {
            return NSRange(location: newLength, length: 0)
        }
        if NSMaxRange(oldSelection) <= oldTailStart {
            return clamp(oldSelection, to: newLength)
        }
        return clamp(oldSelection, to: newLength)
    }

    private func clamp(_ range: NSRange, to length: Int) -> NSRange {
        let loc = max(0, min(range.location, length))
        let len = max(0, min(range.length, length - loc))
        return NSRange(location: loc, length: len)
    }
}

/// Float samples as little-endian signed 16-bit PCM, the format of a WAV body and of mema's
/// `/v1/stream` frames.
public enum PCM16Encoding {
    public static func encode<C: Collection>(_ samples: C) -> Data where C.Element == Float {
        var data = Data(capacity: samples.count * 2)
        for sample in samples {
            let clamped = sample.isNaN ? 0 : max(-1, min(1, sample))
            let value = UInt16(bitPattern: Int16((clamped * Float(Int16.max)).rounded()))
            data.append(UInt8(truncatingIfNeeded: value))
            data.append(UInt8(truncatingIfNeeded: value >> 8))
        }
        return data
    }

    /// A 16-bit mono WAV file of `samples`, for the upload when the live stream failed.
    public static func wav(_ samples: [Float], sampleRate: Int) -> Data {
        let pcm = encode(samples)
        var data = Data(capacity: 44 + pcm.count)
        func u32(_ v: UInt32) { withUnsafeBytes(of: v.littleEndian) { data.append(contentsOf: $0) } }
        func u16(_ v: UInt16) { withUnsafeBytes(of: v.littleEndian) { data.append(contentsOf: $0) } }
        data.append(contentsOf: Array("RIFF".utf8)); u32(UInt32(36 + pcm.count))
        data.append(contentsOf: Array("WAVE".utf8))
        data.append(contentsOf: Array("fmt ".utf8)); u32(16); u16(1); u16(1)
        u32(UInt32(sampleRate)); u32(UInt32(sampleRate * 2)); u16(2); u16(16)
        data.append(contentsOf: Array("data".utf8)); u32(UInt32(pcm.count))
        data.append(pcm)
        return data
    }
}

/// Cuts the 16 kHz capture samples into 100 ms PCM16 frames for `/v1/stream` (3,200 bytes
/// each). The tail shorter than a frame waits for the next append or `flush()`.
public struct MemaPCMFrameBatcher: Sendable {
    public static let samplesPerFrame = 1_600

    private var pending: [Float] = []

    public init() {}

    public mutating func append(_ samples: [Float]) -> [Data] {
        pending.append(contentsOf: samples)
        var frames: [Data] = []
        var start = 0
        while pending.count - start >= Self.samplesPerFrame {
            frames.append(PCM16Encoding.encode(pending[start..<start + Self.samplesPerFrame]))
            start += Self.samplesPerFrame
        }
        if start > 0 { pending.removeFirst(start) }
        return frames
    }

    /// The samples that never filled a frame, or nil when there are none.
    public mutating func flush() -> Data? {
        guard !pending.isEmpty else { return nil }
        let frame = PCM16Encoding.encode(pending)
        pending.removeAll()
        return frame
    }
}

extension Mema {
    /// `/v1/stream` for a base URL that passed `baseURL(_:)`: wss for https, ws for http on the LAN.
    public static func streamURL(_ base: URL) -> URL? {
        guard var components = URLComponents(url: base, resolvingAgainstBaseURL: false) else { return nil }
        switch components.scheme?.lowercased() {
        case "https": components.scheme = "wss"
        case "http": components.scheme = "ws"
        default: return nil
        }
        let path = components.path.hasSuffix("/") ? String(components.path.dropLast()) : components.path
        components.path = path + "/v1/stream"
        return components.url
    }

    /// The `start` message that opens a stream, with the vocabulary prompt when there is one.
    public static func streamStartMessage(prompt: String?) -> String {
        struct Start: Encodable {
            let type = "start"
            let prompt: String?
        }
        let data = (try? JSONEncoder().encode(Start(prompt: prompt))) ?? Data(#"{"type":"start"}"#.utf8)
        return String(decoding: data, as: UTF8.self)
    }

    public static let streamStopMessage = #"{"type":"stop"}"#
    public static let streamCancelMessage = #"{"type":"cancel"}"#

    /// GET /v1/health: the default model and which models can stream.
    public struct Health: Decodable, Equatable, Sendable {
        public struct Model: Decodable, Equatable, Sendable {
            public var id: String
            public var streaming: Bool?
        }

        public var model: String?
        public var defaultModelID: String?
        public var models: [Model]?

        enum CodingKeys: String, CodingKey {
            case model, models
            case defaultModelID = "default_model_id"
        }

        /// Whether the server's default model streams, so dictation can go live.
        public var defaultModelStreams: Bool {
            guard let id = defaultModelID else { return false }
            return models?.first { $0.id == id }?.streaming ?? false
        }
    }
}
