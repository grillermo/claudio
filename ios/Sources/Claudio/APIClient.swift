import Foundation
import ClaudioCore

enum AnswerResult: Sendable {
    case saved(Question)
    /// Someone answered first (usually the terminal); this is the stored answer.
    case alreadyAnswered(Question)
}

struct APIError: LocalizedError {
    var message: String
    var errorDescription: String? { message }
}

/// HTTP and WebSocket access to claudio-server.
struct APIClient: Sendable {
    var baseURL: URL

    func questions(status: String) async throws -> [Question] {
        guard var comps = URLComponents(url: baseURL.appending(path: "api/questions"), resolvingAgainstBaseURL: false) else {
            throw APIError(message: "invalid server URL")
        }
        comps.queryItems = [URLQueryItem(name: "status", value: status)]
        guard let url = comps.url else {
            throw APIError(message: "invalid server URL")
        }
        let (data, response) = try await URLSession.shared.data(from: url)
        try check(response, data)
        return try JSON.decoder.decode([Question].self, from: data)
    }

    func answer(_ id: Int64, _ answer: Answer) async throws -> AnswerResult {
        var req = URLRequest(url: baseURL.appending(path: "api/questions/\(id)/answer"))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(answer)
        let (data, response) = try await URLSession.shared.data(for: req)
        if (response as? HTTPURLResponse)?.statusCode == 409 {
            return .alreadyAnswered(try JSON.decoder.decode(Question.self, from: data))
        }
        try check(response, data)
        return .saved(try JSON.decoder.decode(Question.self, from: data))
    }

    func registerDevice(_ registration: DeviceRegistration) async throws {
        var req = URLRequest(url: baseURL.appending(path: "api/devices"))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(registration)
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    /// Streams server events until the socket closes or fails.
    func events() -> AsyncThrowingStream<ServerEvent, Error> {
        guard var comps = URLComponents(url: baseURL.appending(path: "ws"), resolvingAgainstBaseURL: false) else {
            return AsyncThrowingStream { $0.finish(throwing: APIError(message: "invalid server URL")) }
        }
        comps.scheme = comps.scheme == "https" ? "wss" : "ws"
        guard let url = comps.url else {
            return AsyncThrowingStream { $0.finish(throwing: APIError(message: "invalid server URL")) }
        }
        let task = URLSession.shared.webSocketTask(with: url)
        return AsyncThrowingStream { continuation in
            task.resume()
            let reader = Task {
                do {
                    while true {
                        let message = try await task.receive()
                        let data: Data
                        switch message {
                        case .string(let s): data = Data(s.utf8)
                        case .data(let d): data = d
                        @unknown default: continue
                        }
                        continuation.yield(try JSON.decoder.decode(ServerEvent.self, from: data))
                    }
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in
                reader.cancel()
                task.cancel(with: .goingAway, reason: nil)
            }
        }
    }

    private func check(_ response: URLResponse, _ data: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw APIError(message: "no HTTP response") }
        guard (200..<300).contains(http.statusCode) else {
            let body = String(data: data, encoding: .utf8) ?? ""
            throw APIError(message: "server \(http.statusCode): \(body)")
        }
    }
}
