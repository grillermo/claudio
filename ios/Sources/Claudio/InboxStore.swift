import Foundation
import ClaudioCore
import Observation

/// The app's state: open and answered cards, kept in sync over the WebSocket.
/// Everything is refetched on every (re)connect, so a missed event heals itself.
@MainActor @Observable
final class InboxStore {
    var open: [Question] = []
    var answered: [Question] = []
    var connected = false
    var lastError: String?
    var serverURL: URL

    init(serverURL: URL) {
        self.serverURL = serverURL
    }

    private var client: APIClient { APIClient(baseURL: serverURL) }

    /// Runs until the task is cancelled: fetch everything, follow events, reconnect after 2 s.
    func run() async {
        while !Task.isCancelled {
            do {
                try await refresh()
                connected = true
                for try await event in client.events() {
                    apply(event.question)
                }
            } catch {
                lastError = error.localizedDescription
            }
            connected = false
            try? await Task.sleep(for: .seconds(2))
        }
    }

    func refresh() async throws {
        async let o = client.questions(status: "open")
        async let a = client.questions(status: "answered")
        (open, answered) = try await (o, a)
        lastError = nil
        #if canImport(UIKit)
        PushManager.shared.syncBadge(open.count)
        #endif
    }

    func syncDeviceToken(_ token: String, environment: String) async {
        #if canImport(UIKit)
        let platform = "ios"
        #else
        let platform = "macos"
        #endif
        do {
            try await client.registerDevice(
                DeviceRegistration(token: token, environment: environment, platform: platform)
            )
            #if canImport(UIKit)
            PushManager.shared.lastRegistrationError = nil
            #endif
        } catch {
            #if canImport(UIKit)
            PushManager.shared.lastRegistrationError = error.localizedDescription
            #endif
        }
    }

    func send(_ draft: AnswerDraft, for question: Question) async throws -> AnswerResult {
        let result = try await client.answer(question.id, draft.answer(for: question))
        switch result {
        case .saved(let q), .alreadyAnswered(let q): apply(q)
        }
        return result
    }

    /// Puts a card in the right list.
    func apply(_ q: Question) {
        open.removeAll { $0.id == q.id }
        answered.removeAll { $0.id == q.id }
        if q.isOpen {
            open.append(q)
            open.sort { $0.id < $1.id }
        } else {
            answered.insert(q, at: 0)
            answered.sort { ($0.answeredAt ?? .distantPast) > ($1.answeredAt ?? .distantPast) }
        }
        #if canImport(UIKit)
        PushManager.shared.syncBadge(open.count)
        #endif
    }
}
