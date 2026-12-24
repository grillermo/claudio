import Foundation

/// GET /api/app-folders: the app folders (~/c/<app>) on the server's machine.
public struct AppFolders: Codable, Hashable, Sendable {
    public var apps: [String]

    public init(apps: [String]) {
        self.apps = apps
    }
}

/// POST /api/pick-app's answer. `app` is nil when nothing was picked; `reason` says why.
public struct PickAppResult: Codable, Hashable, Sendable {
    public var app: String?
    public var confidence: Double?
    public var reason: String?

    public init(app: String? = nil, confidence: Double? = nil, reason: String? = nil) {
        self.app = app
        self.confidence = confidence
        self.reason = reason
    }
}

public struct PickAppRequest: Codable, Hashable, Sendable {
    public var text: String

    public init(text: String) {
        self.text = text
    }
}

/// The text a voice screen sends: what the user typed while recording, then what was said.
public enum VoicePrompt {
    public static let maxCharacters = 4000

    public enum Problem: Error, Equatable, LocalizedError {
        case empty
        case tooLong(Int)

        public var errorDescription: String? {
            switch self {
            case .empty: "Prompt text is empty."
            case .tooLong(let n): "Prompt text is too long (\(n) characters; maximum is \(VoicePrompt.maxCharacters))."
            }
        }
    }

    /// Appends the transcript to the draft the user edited, never replacing it: one space
    /// between them, or a line break when the draft already ends a line. Both are trimmed.
    public static func merge(draft: String, transcript: String) -> String {
        let draft = trimTrailing(draft)
        let transcript = transcript.trimmingCharacters(in: .whitespacesAndNewlines)
        if transcript.isEmpty { return draft.trimmingCharacters(in: .whitespacesAndNewlines) }
        let lead = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        if lead.isEmpty { return transcript }
        return draft + " " + transcript
    }

    /// The prompt with the clipboard pasted at its end, for Paste and Send: a blank line
    /// between them so a pasted log or snippet stays its own block. Nil when the clipboard
    /// holds no text, so the button does nothing instead of sending the prompt without it.
    public static func appendingClipboard(_ clipboard: String?, to prompt: String) -> String? {
        guard let paste = clipboard?.trimmingCharacters(in: .whitespacesAndNewlines),
              !paste.isEmpty else { return nil }
        let prompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        return prompt.isEmpty ? paste : prompt + "\n\n" + paste
    }

    /// The prompt to send, trimmed, or the problem that stops it.
    public static func validate(_ text: String) -> Result<String, Problem> {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty { return .failure(.empty) }
        if text.count > maxCharacters { return .failure(.tooLong(text.count)) }
        return .success(text)
    }

    private static func trimTrailing(_ s: String) -> String {
        var s = Substring(s)
        while let last = s.last, last.isWhitespace { s = s.dropLast() }
        while let first = s.first, first.isWhitespace { s = s.dropFirst() }
        return String(s)
    }
}

/// What Return does in the voice New Task sheet's text field: it sends, like the Send button,
/// and Shift+Return adds a line break.
public enum VoiceReturnKey {
    /// Where the sheet is, as far as Return cares.
    public enum State: Equatable, Sendable {
        /// Dictating: Send stops the recording and sends the final text.
        case recording
        /// Recording stopped with the text still editable (Send Text).
        case stopped
        /// Nothing to send from here (starting, choosing an app, a send in progress…).
        case unavailable
    }

    public enum Action: Equatable, Sendable {
        /// Stop the recording, then send: Send's path while dictating.
        case finishAndSend
        /// Send the text as it is.
        case send
        /// Swallow the key: the prompt is empty or too long.
        case ignore
        /// Let the field have its line break.
        case insertNewline
    }

    /// The action for Return pressed over `text` (the field without the key's line break).
    /// Cmd+Return (`command`) only ever sends: it never types a line break, Shift or not, and
    /// does nothing where there is nothing to send.
    public static func action(state: State, text: String, shift: Bool = false, command: Bool = false) -> Action {
        if command {
            if state == .unavailable { return .ignore }
        } else if shift || state == .unavailable {
            return .insertNewline
        }
        guard case .success = VoicePrompt.validate(text) else { return .ignore }
        return state == .recording ? .finishAndSend : .send
    }

    /// If `new` is `old` with one line break typed into it (the software keyboard's Return in a
    /// multi-line field), `old`'s text as the field should keep it; otherwise nil.
    public static func typedReturn(old: String, new: String) -> String? {
        let a = Array(old), b = Array(new)
        guard b.count == a.count + 1 else { return nil }
        var i = 0
        while i < a.count, a[i] == b[i] { i += 1 }
        guard b[i].isNewline, a[i...] == b[(i + 1)...] else { return nil }
        return old
    }
}

/// The mema speech-to-text server (POST /v1/transcribe with a bearer token).
public enum Mema {
    /// mema caps a prompt at 4,000 characters; the app names are a hint, so they get less.
    public static let maxVocabularyCharacters = 1500

    public enum Failure: Error, Equatable, LocalizedError {
        case notSetUp
        case badURL
        case unauthorized
        case noSpeech
        case unavailable(Int)
        case badResponse

        public var errorDescription: String? {
            switch self {
            case .notSetUp: "Set the mema server URL and token in Settings → Voice Input."
            case .badURL: "The mema URL must be https, or http on the local network."
            case .unauthorized: "mema rejected the token. Update it in Settings → Voice Input."
            case .noSpeech: "No speech was heard."
            case .unavailable(let status): "mema is unavailable (HTTP \(status))."
            case .badResponse: "mema sent an answer the app can't read."
            }
        }
    }

    /// The server's base URL, if `raw` is usable: https anywhere, http only for a host on the
    /// local network (a private IPv4 address, localhost or a .local name).
    public static func baseURL(_ raw: String) -> Result<URL, Failure> {
        let raw = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if raw.isEmpty { return .failure(.notSetUp) }
        guard let url = URL(string: raw), let scheme = url.scheme?.lowercased(),
              let host = url.host?.lowercased(), !host.isEmpty else {
            return .failure(.badURL)
        }
        switch scheme {
        case "https": return .success(url)
        case "http" where isLocal(host): return .success(url)
        default: return .failure(.badURL)
        }
    }

    static func isLocal(_ host: String) -> Bool {
        if host == "localhost" || host.hasSuffix(".local") { return true }
        let parts = host.split(separator: ".").compactMap { Int($0) }
        guard parts.count == 4, parts.allSatisfy({ (0...255).contains($0) }) else { return false }
        switch (parts[0], parts[1]) {
        case (10, _), (127, _), (192, 168), (169, 254): return true
        case (172, 16...31): return true
        case (100, 64...127): return true // Tailscale's CGNAT range
        default: return false
        }
    }

    public static func transcribeURL(_ base: URL) -> URL {
        base.appending(path: "v1/transcribe")
    }

    public static func healthURL(_ base: URL) -> URL {
        base.appending(path: "v1/health")
    }

    /// "Vocabulary: a, b." for the app names, cut at the last whole name that fits.
    public static func vocabularyPrompt(apps: [String]) -> String? {
        var names: [String] = []
        var used = "Vocabulary: .".count
        for app in apps where !app.isEmpty {
            let cost = app.count + (names.isEmpty ? 0 : 2)
            if used + cost > maxVocabularyCharacters { break }
            names.append(app)
            used += cost
        }
        return names.isEmpty ? nil : "Vocabulary: \(names.joined(separator: ", "))."
    }

    /// A multipart/form-data body for /v1/transcribe: the optional prompt, then the audio file.
    public static func multipartBody(boundary: String, audio: Data, filename: String, prompt: String?) -> Data {
        var body = Data()
        func add(_ s: String) { body.append(Data(s.utf8)) }
        if let prompt, !prompt.isEmpty {
            add("--\(boundary)\r\nContent-Disposition: form-data; name=\"prompt\"\r\n\r\n\(prompt)\r\n")
        }
        add("--\(boundary)\r\nContent-Disposition: form-data; name=\"file\"; filename=\"\(filename)\"\r\n")
        add("Content-Type: application/octet-stream\r\n\r\n")
        body.append(audio)
        add("\r\n--\(boundary)--\r\n")
        return body
    }

    private struct Response: Decodable {
        var text: String
    }

    /// The transcript in a /v1/transcribe answer, or the failure its status means.
    public static func transcript(status: Int, data: Data) -> Result<String, Failure> {
        switch status {
        case 200..<300:
            guard let r = try? JSONDecoder().decode(Response.self, from: data) else { return .failure(.badResponse) }
            let text = r.text.trimmingCharacters(in: .whitespacesAndNewlines)
            return text.isEmpty ? .failure(.noSpeech) : .success(text)
        case 401, 403: return .failure(.unauthorized)
        case 422: return .failure(.noSpeech)
        default: return .failure(.unavailable(status))
        }
    }
}

/// The voice New Task sheet's app dropdown: once the text says "project" or "app", the server is
/// asked which app it is about and the dropdown follows its answer, until the user picks an
/// app by hand. One request at a time; answers that went stale are dropped.
public enum VoiceAppAutoPick {
    /// The UserDefaults key holding the last app used in the voice New Task sheet.
    public static let lastAppStorageKey = "lastNewTaskApp"
    /// How long the text has to stay unchanged before it is (re)sent to the picker.
    public static let debounce: Duration = .milliseconds(700)
    public static let triggerWords: Set<String> = ["project", "app"]
    /// The server's hard-coded app-list entry that creates a brand new app (folder and private
    /// GitHub repo) instead of using an existing one.
    public static let newAppName = "New App"

    /// Trims an app name, returning nil when it is nil or blank.
    public static func normalizedApp(_ app: String?) -> String? {
        guard let trimmed = app?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }

    /// The app the New Task sheet starts with: a follow-up keeps its completed task's app,
    /// otherwise the remembered app when it still exists in `folders`, otherwise nil (Automatic).
    /// New App is never a default: each new app is asked for on purpose.
    public static func initialApp(remembered: String?, folders: [String], followUpApp: String?) -> String? {
        if let followUp = normalizedApp(followUpApp) {
            return followUp
        }
        guard let remembered = normalizedApp(remembered), remembered != newAppName, folders.contains(remembered) else {
            return nil
        }
        return remembered
    }

    /// True when `text` holds "project" or "app" as a whole word, in any case.
    public static func containsTrigger(_ text: String) -> Bool {
        text.split { !($0.isLetter || $0.isNumber) }
            .contains { triggerWords.contains($0.lowercased()) }
    }

    /// The text as the picker gets it.
    public static func normalized(_ text: String) -> String {
        text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    public struct State: Equatable, Sendable {
        /// The user chose an app (or Automatic) by hand: true stops auto-switching.
        public private(set) var manual = false
        /// The text of the last request sent, so the same text isn't asked twice.
        public private(set) var lastAsked: String?
        /// The ticket of the request in flight, if any.
        public private(set) var inFlight: Int?
        /// Bumped on every request and on anything that makes earlier answers stale.
        public private(set) var generation = 0

        public init(preselectedApp: String? = nil) {
            if VoiceAppAutoPick.normalizedApp(preselectedApp) != nil {
                self.manual = true
            }
        }

        /// True while no manual pick, auto-pick request, or send has happened yet, so a remembered
        /// default app can still be applied (or cleared when it is no longer in the folder list).
        public var canApplyDefault: Bool {
            !manual && generation == 0
        }

        /// Whether to ask the picker about `text` now: auto mode, nothing in flight, the text
        /// has a trigger word, is sendable, and changed since the last request.
        public func shouldAsk(_ text: String) -> Bool {
            let text = VoiceAppAutoPick.normalized(text)
            guard !manual, inFlight == nil, text != lastAsked, containsTrigger(text) else { return false }
            if case .success = VoicePrompt.validate(text) { return true }
            return false
        }

        /// Records a request for `text` and returns its ticket.
        public mutating func begin(_ text: String) -> Int {
            generation += 1
            inFlight = generation
            lastAsked = VoiceAppAutoPick.normalized(text)
            return generation
        }

        /// The answer to request `ticket` arrived: true if the dropdown should take it, false
        /// when it is stale (a newer request, a manual pick or a send came after it).
        public mutating func finish(_ ticket: Int) -> Bool {
            if inFlight == ticket { inFlight = nil }
            return ticket == generation && !manual
        }

        /// Drops the answer still in flight (the task is being sent). The request still counts
        /// as in flight until it returns, so no second one starts.
        public mutating func invalidate() {
            generation += 1
        }

        /// The user picked in the dropdown: an app stops auto-switching for good; nil
        /// (Automatic) turns it back on and asks again about the current text.
        public mutating func choose(_ app: String?) {
            generation += 1
            manual = app != nil
            lastAsked = nil
        }
    }

    /// The dropdown's entries: the app folders, plus the selected app if the list lacks it.
    public static func menuApps(folders: [String], selected: String?) -> [String] {
        guard let selected, !selected.isEmpty, !folders.contains(selected) else { return folders }
        return [selected] + folders
    }

    /// The dropdown's entries that match its filter field: a case-insensitive substring match
    /// on the trimmed query, in the original order; an empty query keeps them all.
    public static func filteredApps(_ apps: [String], query: String) -> [String] {
        let query = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else { return apps }
        return apps.filter { $0.range(of: query, options: .caseInsensitive) != nil }
    }

    /// Whether the dropdown's "Automatic" entry still shows under the filter.
    public static func showsAutomatic(query: String) -> Bool {
        !filteredApps(["Automatic"], query: query).isEmpty
    }
}

/// Pause and Resume in the voice New Task sheet. Pause stops the microphone and the live stream
/// but keeps everything said, so the user can type the rest; Resume dictates again on top of
/// the field's text (the merge buffer keeps the typed edits). While paused, Send, Return and
/// Cmd+Return send the field as it is, with no recording.
public enum VoiceListening {
    /// Where the sheet's listening is.
    public enum Phase: Equatable, Sendable {
        /// The microphone is opening (first start or Resume).
        case starting
        /// Dictating.
        case recording
        /// Pause was pressed: the last words are being finished.
        case pausing
        /// Not listening; the field is the user's to type in.
        case paused
        /// Anything else: sending, choosing an app, an error.
        case other
    }

    public enum Event: Equatable, Sendable {
        case pause
        /// The transcript said before Pause is in the field.
        case pauseFinished
        case resume
        /// The microphone is open again.
        case resumeStarted
    }

    /// The phase after `event`, or nil when the event does nothing from `phase`.
    public static func next(_ phase: Phase, on event: Event) -> Phase? {
        switch (phase, event) {
        case (.recording, .pause): .pausing
        case (.pausing, .pauseFinished): .paused
        case (.paused, .resume): .starting
        case (.starting, .resumeStarted): .recording
        default: nil
        }
    }

    /// The Pause/Resume button's action in `phase`, or nil to hide it.
    public static func toggle(in phase: Phase) -> Event? {
        switch phase {
        case .recording: .pause
        case .paused: .resume
        default: nil
        }
    }

    /// What Return (and Send) means in `phase`: paused sends the text as it is.
    public static func returnState(_ phase: Phase) -> VoiceReturnKey.State {
        switch phase {
        case .recording: .recording
        case .paused: .stopped
        default: .unavailable
        }
    }

    /// Whether Send can go while paused or recording: recording always can (it finishes the
    /// transcript first); paused only with a valid prompt, since there is nothing left to hear.
    public static func canSend(_ phase: Phase, text: String) -> Bool {
        switch phase {
        case .recording: return true
        case .paused:
            if case .success = VoicePrompt.validate(text) { return true }
            return false
        default: return false
        }
    }
}
