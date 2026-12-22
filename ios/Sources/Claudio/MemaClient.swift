import ClaudioCore
import Foundation
import Security

/// Where the mema settings live: the URL in UserDefaults, the token in the Keychain.
enum MemaSettings {
    static let urlKey = "memaURL"
    private static let service = "com.grillermo.claudio.mema"
    private static let account = "token"

    static var url: String {
        UserDefaults.standard.string(forKey: urlKey) ?? ""
    }

    static var token: String {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
              let data = item as? Data else { return "" }
        return String(decoding: data, as: UTF8.self)
    }

    static func setToken(_ token: String) {
        let base: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        SecItemDelete(base as CFDictionary)
        let token = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !token.isEmpty else { return }
        var add = base
        add[kSecValueData as String] = Data(token.utf8)
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
        SecItemAdd(add as CFDictionary, nil)
    }
}

/// Uploads a recording to mema's /v1/transcribe.
struct MemaClient: Sendable {
    var baseURL: URL
    var token: String

    /// The client for the saved settings, or why there is none.
    static func configured() throws -> MemaClient {
        let base = try Mema.baseURL(MemaSettings.url).get()
        let token = MemaSettings.token
        guard !token.isEmpty else { throw Mema.Failure.notSetUp }
        return MemaClient(baseURL: base, token: token)
    }

    func transcribe(audio: Data, filename: String, prompt: String?) async throws -> String {
        let boundary = "claudio-\(UUID().uuidString)"
        var req = URLRequest(url: Mema.transcribeURL(baseURL), timeoutInterval: 120)
        req.httpMethod = "POST"
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        let body = Mema.multipartBody(boundary: boundary, audio: audio, filename: filename, prompt: prompt)
        let (data, response) = try await URLSession.shared.upload(for: req, from: body)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        return try Mema.transcript(status: status, data: data).get()
    }

    /// mema's /v1/health: the model it transcribes with and whether it can stream.
    func health() async throws -> Mema.Health {
        var req = URLRequest(url: Mema.healthURL(baseURL), timeoutInterval: 10)
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        let (data, response) = try await URLSession.shared.data(for: req)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        switch status {
        case 200..<300:
            guard let health = try? JSONDecoder().decode(Mema.Health.self, from: data) else {
                throw Mema.Failure.badResponse
            }
            return health
        case 401, 403: throw Mema.Failure.unauthorized
        default: throw Mema.Failure.unavailable(status)
        }
    }

    /// The model mema transcribes with, for Settings' Test Connection.
    func model() async throws -> String {
        let health = try await health()
        let name = health.model ?? "mema"
        return health.defaultModelStreams ? "\(name), live" : name
    }
}

/// Uploads a whole recording to mema, for when the live stream could not give the text.
enum VoiceTranscriber {
    static func transcribe(samples: [Float], prompt: String?) async throws -> String {
        guard !samples.isEmpty else { throw Mema.Failure.noSpeech }
        let client = try MemaClient.configured()
        let wav = PCM16Encoding.wav(samples, sampleRate: VoiceRecorder.sampleRate)
        return try await client.transcribe(audio: wav, filename: "claudio-voice.wav", prompt: prompt)
    }
}
