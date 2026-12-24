import Foundation

/// The voice New Task sheet's prompt as an ordered list of segments, so the user can edit while
/// dictating: user-owned segments (typed, or dictated and then frozen) and, while recording,
/// exactly one live segment at the tail that shows what is being said.
///
/// Dictation only ever writes the live tail. When the user taps to edit (any segment, the live
/// one included), the live tail is frozen into a user segment as it stands and a fresh, empty
/// live tail starts below it; speech said from then on goes there. Each segment boundary is a
/// line break in the joined `text`, which is what the sheet validates and sends.
///
/// The stream's transcript covers the whole recording, so the live tail shows the transcript's
/// words beyond those already frozen (`consumedWords`).
public struct DictationSegments: Equatable, Sendable {
    public struct Segment: Equatable, Identifiable, Sendable {
        /// Stable across freezing: the live tail keeps its id when it becomes a user segment, so
        /// the field the user tapped stays the same field (and keeps the caret).
        public let id: Int
        public var text: String

        public init(id: Int, text: String) {
            self.id = id
            self.text = text
        }
    }

    /// The user's segments, in order.
    public private(set) var frozen: [Segment]
    /// The segment dictation writes, at the tail; nil when not recording.
    public private(set) var live: Segment?
    /// Words of this recording's transcript already handed to frozen segments.
    public private(set) var consumedWords = 0
    private var nextID: Int

    /// One user segment holding `text` (it may be empty: there is always a field to type in).
    public init(text: String = "") {
        frozen = [Segment(id: 0, text: text)]
        nextID = 1
    }

    /// Every segment in display order: the user's, then the live tail.
    public var segments: [Segment] {
        live.map { frozen + [$0] } ?? frozen
    }

    public var isRecording: Bool { live != nil }

    /// The prompt: the non-empty segments joined with line breaks.
    public var text: String {
        segments.map(\.text).filter { !$0.isEmpty }.joined(separator: "\n")
    }

    /// Replaces everything with one user segment holding `text` (a send settled the prompt).
    /// Any live tail is dropped.
    public mutating func reset(to text: String) {
        live = nil
        consumedWords = 0
        frozen = [Segment(id: takeID(), text: text)]
    }

    /// Recording starts: a fresh live tail below the user's text. A live tail left from an
    /// earlier recording is frozen first; empty user segments are dropped.
    public mutating func startRecording() {
        if live != nil { stopRecording() }
        frozen.removeAll { $0.text.isEmpty }
        consumedWords = 0
        live = Segment(id: takeID(), text: "")
    }

    /// A transcript update: the live tail shows its words beyond those frozen. An empty
    /// transcript, or the stream's closing `done` (which drops the open partial), leaves the
    /// tail as it is: `finish` settles the final text.
    public mutating func apply(_ transcript: MemaLiveTranscript) {
        guard live != nil, !transcript.isEmpty, transcript.doneText == nil else { return }
        live?.text = Self.words(transcript.displayText, after: consumedWords)
    }

    /// The user tapped to edit while recording: the live tail becomes a user segment as it
    /// stands (keeping its id) and a fresh live tail starts below. An empty tail is frozen only
    /// when `force` is set (the user tapped the live field itself, to type there); otherwise
    /// there is nothing to separate and the tail stays. Returns whether it froze.
    @discardableResult
    public mutating func freezeLive(force: Bool = false) -> Bool {
        guard let tail = live, force || !tail.text.isEmpty else { return false }
        consumedWords += MemaLiveTranscript.words(tail.text).count
        frozen.append(tail)
        live = Segment(id: takeID(), text: "")
        return true
    }

    /// The user's edit to segment `id`. An edit to the live tail freezes it first, so speech
    /// never overwrites typing; the live tail of user segments' edits is never touched.
    public mutating func edit(_ id: Int, to text: String) {
        if live?.id == id { freezeLive(force: true) }
        guard let i = frozen.firstIndex(where: { $0.id == id }) else { return }
        frozen[i].text = text
    }

    /// Recording stops: the live tail keeps its last partial, gets the words of `whole` (the
    /// stream's or the upload's transcript of the whole recording) beyond those already shown,
    /// and becomes a user segment. Returns the joined prompt.
    @discardableResult
    public mutating func finish(merging whole: String) -> String {
        guard var tail = live else { return text }
        let shown = consumedWords + MemaLiveTranscript.words(tail.text).count
        let extra = Self.words(whole, after: shown)
        if !extra.isEmpty {
            tail.text = tail.text.isEmpty ? extra : tail.text + " " + extra
        }
        live = tail
        stopRecording()
        return text
    }

    /// Ends the live tail without new words: kept as a user segment when it holds text.
    public mutating func stopRecording() {
        guard let tail = live else { return }
        live = nil
        consumedWords = 0
        if !tail.text.isEmpty || frozen.isEmpty { frozen.append(tail) }
    }

    /// Drops empty user segments other than `keeping` (the focused one), leaving at least one
    /// segment on screen.
    public mutating func pruneEmpty(keeping: Int?) {
        frozen.removeAll { $0.text.isEmpty && $0.id != keeping }
        if frozen.isEmpty && live == nil {
            frozen = [Segment(id: takeID(), text: "")]
        }
    }

    private mutating func takeID() -> Int {
        defer { nextID += 1 }
        return nextID
    }

    private static func words(_ text: String, after count: Int) -> String {
        MemaLiveTranscript.words(text).dropFirst(count).joined(separator: " ")
    }
}
