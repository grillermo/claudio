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
    /// While true, transcript updates wait in `heldTranscript` and the live tail keeps its text.
    public private(set) var isHeld = false
    private var heldTranscript: MemaLiveTranscript?
    /// Which hold is running, so an earlier hold's timeout can't end a newer one.
    private var holdTicket = 0
    /// The newest transcript the live tail shows, and the tail's texts before it, oldest first:
    /// the screen may still be showing one of those (`hold(showing:)`).
    private var appliedTranscript: MemaLiveTranscript?
    private var earlierTailTexts: [String] = []
    private static let maxEarlierTailTexts = 8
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
        dropHold()
        live = nil
        consumedWords = 0
        frozen = [Segment(id: takeID(), text: text)]
    }

    /// Recording starts: a fresh live tail below the user's text. A live tail left from an
    /// earlier recording is frozen first; empty user segments are dropped.
    public mutating func startRecording() {
        if live != nil { stopRecording() }
        dropHold()
        frozen.removeAll { $0.text.isEmpty }
        consumedWords = 0
        startTail()
    }

    /// A transcript update: the live tail shows its words beyond those frozen. An empty
    /// transcript, or the stream's closing `done` (which drops the open partial), leaves the
    /// tail as it is: `finish` settles the final text.
    public mutating func apply(_ transcript: MemaLiveTranscript) {
        guard live != nil, !transcript.isEmpty, transcript.doneText == nil else { return }
        if isHeld {
            heldTranscript = transcript
            return
        }
        let words = Self.words(transcript.displayText, after: consumedWords)
        appliedTranscript = transcript
        if let shown = live?.text, shown != words {
            earlierTailTexts = (earlierTailTexts + [shown]).suffix(Self.maxEarlierTailTexts)
        }
        live?.text = words
    }

    /// Stops transcript updates from reaching the live tail until `release()`. The sheet holds
    /// from the moment a field starts editing until the focus change has frozen the tail: on iOS,
    /// changing the text of the field being edited while the keyboard is computing an
    /// autocorrection deadlocks the main thread.
    ///
    /// `shown` is the text on screen in that field. Speech may have reached the tail without being
    /// drawn yet; drawing it now would be that same write, so the tail goes back to `shown` and
    /// the words it loses come back on `release()`. Any other field's text changes nothing.
    ///
    /// Returns the ticket for `holdExpired`, or nil when not recording. A field that starts
    /// editing while already held gets a new ticket, so it waits its own full time.
    @discardableResult
    public mutating func hold(showing shown: String) -> Int? {
        guard let tail = live else { return nil }
        holdTicket += 1
        guard !isHeld else { return holdTicket }
        isHeld = true
        guard tail.text != shown, !frozen.contains(where: { $0.text == shown }),
              earlierTailTexts.contains(shown) else { return holdTicket }
        live?.text = shown
        heldTranscript = appliedTranscript
        return holdTicket
    }

    public enum HoldExpiry: String, Equatable, Sendable {
        /// An earlier hold's timeout, or the hold already ended.
        case stale
        case released
        /// The field still being edited shows the tail, so the tail was frozen first.
        case froze
    }

    /// The hold's timeout, for when no focus change ever ended it. `editing` is the text of the
    /// field with the caret right now, nil when none has it. Releasing must never write into that
    /// field: when it shows the live tail, the tail becomes the user's before speech continues.
    @discardableResult
    public mutating func holdExpired(_ ticket: Int, editing: String?) -> HoldExpiry {
        guard isHeld, ticket == holdTicket else { return .stale }
        var froze = false
        if let editing, editing == live?.text { froze = freezeLive(force: true) }
        release()
        return froze ? .froze : .released
    }

    /// Ends `hold()` and shows the newest transcript that arrived meanwhile, if any.
    public mutating func release() {
        let transcript = heldTranscript
        dropHold()
        if let transcript { apply(transcript) }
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
        startTail()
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
    /// and becomes a user segment. While held, those words go on a line below instead, since the
    /// tail may be the field being edited. Returns the joined prompt.
    @discardableResult
    public mutating func finish(merging whole: String) -> String {
        guard var tail = live else { return text }
        let shown = consumedWords + MemaLiveTranscript.words(tail.text).count
        let extra = Self.words(whole, after: shown)
        if isHeld, !extra.isEmpty, freezeLive(), let fresh = live { tail = fresh }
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
        dropHold()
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

    /// The box's shape for the DevLog: ids, lengths and flags, never the words.
    public func logFields(focused: Int?) -> [String: String] {
        let focusedSegment = segments.first { $0.id == focused }
        return [
            "live": live.map { String($0.id) } ?? "nil",
            "liveLength": String(live?.text.utf16.count ?? 0),
            "segments": String(segments.count),
            "held": String(isHeld),
            "focused": focused.map(String.init) ?? "nil",
            "focusedIsLive": String(focused != nil && focused == live?.id),
            "focusedLength": String(focusedSegment?.text.utf16.count ?? 0),
        ]
    }

    private mutating func startTail() {
        live = Segment(id: takeID(), text: "")
        appliedTranscript = nil
        earlierTailTexts = []
    }

    private mutating func dropHold() {
        isHeld = false
        heldTranscript = nil
    }

    private mutating func takeID() -> Int {
        defer { nextID += 1 }
        return nextID
    }

    private static func words(_ text: String, after count: Int) -> String {
        MemaLiveTranscript.words(text).dropFirst(count).joined(separator: " ")
    }
}
