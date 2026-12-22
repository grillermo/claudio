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
    public static func action(state: State, text: String, shift: Bool = false) -> Action {
        if shift || state == .unavailable { return .insertNewline }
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
