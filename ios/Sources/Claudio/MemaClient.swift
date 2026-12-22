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

    func transcribe(fileURL: URL, prompt: String?) async throws -> String {
        let audio = try Data(contentsOf: fileURL)
        let boundary = "claudio-\(UUID().uuidString)"
        var req = URLRequest(url: Mema.transcribeURL(baseURL), timeoutInterval: 120)
        req.httpMethod = "POST"
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        let body = Mema.multipartBody(boundary: boundary, audio: audio, filename: fileURL.lastPathComponent, prompt: prompt)
        let (data, response) = try await URLSession.shared.upload(for: req, from: body)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        return try Mema.transcript(status: status, data: data).get()
    }

    /// The model mema transcribes with, for Settings' Test Connection.
    func model() async throws -> String {
        var req = URLRequest(url: Mema.healthURL(baseURL), timeoutInterval: 10)
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        let (data, response) = try await URLSession.shared.data(for: req)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        switch status {
        case 200..<300:
            struct Health: Decodable { var model: String? }
            return (try? JSONDecoder().decode(Health.self, from: data))?.model ?? "mema"
        case 401, 403: throw Mema.Failure.unauthorized
        default: throw Mema.Failure.unavailable(status)
        }
    }
}

/// Turns a finished recording into text with mema, then deletes it.
enum VoiceTranscriber {
    static func transcribe(_ fileURL: URL, vocabulary: [String]) async throws -> String {
        defer { try? FileManager.default.removeItem(at: fileURL) }
        let client = try MemaClient.configured()
        return try await client.transcribe(fileURL: fileURL, prompt: Mema.vocabularyPrompt(apps: vocabulary))
    }
}
