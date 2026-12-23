import Foundation

// Live dictation: mema's /v1/stream events, the transcript they build, and the appender that
// writes that transcript at the end of a field the user edits while speaking. Ported from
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

/// Writes live dictation into a text field the user may edit at any moment, always at the END
/// of the field, wherever the caret is.
///
/// The field is the source of truth: every update is merged into the field's text as it is
/// right now (typed edits included), never into a copy kept here. The only text this ever
/// replaces is the open partial it wrote last (`openTail`), and only while it is still intact
/// at the end of the field. Finalized speech is appended once and then belongs to the user like
/// anything they typed. When the user edits the open partial itself (or types after it), those
/// words become theirs (`adoption`) and later revisions of that segment add only the words after
/// them, so nothing is repeated or overwritten.
public struct LiveDictationAppender: Equatable, Sendable {
    public struct Adoption: Equatable, Sendable {
        public let segment: Int
        public var wordCount: Int

        public init(segment: Int, wordCount: Int) {
            self.segment = segment
            self.wordCount = wordCount
        }
    }

    /// The open partial written at the end of the field, with its leading separator; "" when
    /// nothing is open.
    public private(set) var openTail = ""
    public private(set) var openSegment: Int?
    /// Words of a segment the user took over while it was still open.
    public private(set) var adoption: Adoption?
    /// Spoken words now in the field for good (appended finals, adopted and kept partials), so
    /// `finish` adds only what a whole-recording transcript says beyond them.
    public private(set) var dictatedWordCount = 0

    private var appliedFinals = 0

    public init() {}

    /// The field's new text for `transcript`: `field` (the user's current text) with the
    /// last open partial taken off its end, the new finals appended, then the new open partial.
    public mutating func merge(_ transcript: MemaLiveTranscript, into field: String) -> String {
        if transcript.isEmpty {
            keepTail(in: field)
            appliedFinals = 0
            adoption = nil
            return field
        }
        var base = releaseTail(from: field)

        for segment in transcript.committed.dropFirst(appliedFinals) {
            let remaining = unadoptedWords(of: segment)
            if !remaining.isEmpty {
                base += Self.separator(after: base) + remaining.joined(separator: " ")
                dictatedWordCount += remaining.count
            }
            if adoption?.segment == segment.index { adoption = nil }
        }
        appliedFinals = transcript.committed.count

        if let partial = transcript.partial {
            let remaining = unadoptedWords(of: partial)
            if !remaining.isEmpty {
                openTail = Self.separator(after: base) + remaining.joined(separator: " ")
                openSegment = partial.index
            }
        }
        return base + openTail
    }

    /// The field's text once recording stops: `field` keeps the open partial as said, then gets
    /// the words of `spoken` (the stream's or the upload's whole transcript) not in it yet.
    public mutating func finish(merging spoken: String, into field: String) -> String {
        keepTail(in: field)
        let trimmedSpoken = spoken.trimmingCharacters(in: .whitespacesAndNewlines)

        if dictatedWordCount == 0 && field.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            dictatedWordCount = MemaLiveTranscript.words(trimmedSpoken).count
            return trimmedSpoken
        }

        var text = field
        let words = MemaLiveTranscript.words(trimmedSpoken)
        let remaining = words.dropFirst(min(dictatedWordCount, words.count))
        if !remaining.isEmpty {
            text += Self.separator(after: text) + remaining.joined(separator: " ")
            dictatedWordCount += remaining.count
        }
        return text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// `field` without the open partial when it is still intact at the end. When the user
    /// changed it (or typed after it), it stays as their text and its words count as adopted.
    private mutating func releaseTail(from field: String) -> String {
        defer { clearTail() }
        guard !openTail.isEmpty else { return field }
        if Self.endsIntact(field, with: openTail) {
            let units = field.utf16
            return String(decoding: units.prefix(units.count - openTail.utf16.count), as: UTF16.self)
        }
        let words = MemaLiveTranscript.words(openTail).count
        dictatedWordCount += words
        if let segment = openSegment {
            if var existing = adoption, existing.segment == segment {
                existing.wordCount += words
                adoption = existing
            } else {
                adoption = Adoption(segment: segment, wordCount: words)
            }
        }
        return field
    }

    /// Leaves the open partial in the field as said: its words are dictated for good.
    private mutating func keepTail(in field: String) {
        if !openTail.isEmpty, Self.endsIntact(field, with: openTail) {
            dictatedWordCount += MemaLiveTranscript.words(openTail).count
            clearTail()
        } else {
            _ = releaseTail(from: field)
        }
    }

    private mutating func clearTail() {
        openTail = ""
        openSegment = nil
    }

    private func unadoptedWords(of segment: MemaLiveTranscript.Segment) -> ArraySlice<String> {
        let words = MemaLiveTranscript.words(segment.text)
        let drop = adoption?.segment == segment.index ? (adoption?.wordCount ?? 0) : 0
        return words.dropFirst(min(drop, words.count))
    }

    private static func endsIntact(_ field: String, with tail: String) -> Bool {
        let f = field.utf16, t = tail.utf16
        return f.count >= t.count && f.suffix(t.count).elementsEqual(t)
    }

    private static func separator(after prefix: String) -> String {
        guard let last = prefix.last, !last.isWhitespace else { return "" }
        return " "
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
