import ClaudioCore
import Foundation

/// Why a live stream gave no transcript. Every case means "upload the recording instead".
enum MemaStreamError: Error {
    /// The default model does not stream, or /v1/health could not say.
    case notStreamable
    case busy
    case refused(Int)
    case server(MemaStreamErrorCode, String)
    case closedEarly
    case timeout
    /// Audio queued faster than the socket drained it.
    case backlog
}

/// One recording's trip through mema's `/v1/stream` WebSocket (the protocol VVTerm uses):
/// check that the default model streams, open the socket with the vocabulary prompt, send
/// 100 ms PCM16 frames as they are captured, and report every partial and final so the text
/// field fills in while the user speaks. Audio captured before the socket opens is queued.
@MainActor
final class MemaLiveStream {
    private static let maxPendingFrames = 300 // 30 s of audio
    private static let maxBusyRetries = 2

    private let client: MemaClient
    private let prompt: @MainActor () async -> String?
    private let onTranscript: @MainActor (MemaLiveTranscript) -> Void

    private let frames: AsyncStream<Data>
    private let frameContinuation: AsyncStream<Data>.Continuation
    private var batcher = MemaPCMFrameBatcher()
    private var pendingFrames = 0
    private var socket: URLSessionWebSocketTask?
    private var pipeline: Task<String, Error>?
    private var transcript = MemaLiveTranscript()
    private var failure: MemaStreamError?
    private var closed = false

    init(
        client: MemaClient,
        prompt: @escaping @MainActor () async -> String?,
        onTranscript: @escaping @MainActor (MemaLiveTranscript) -> Void
    ) {
        self.client = client
        self.prompt = prompt
        self.onTranscript = onTranscript
        (frames, frameContinuation) = AsyncStream.makeStream(of: Data.self)
    }

    func start() {
        guard pipeline == nil else { return }
        pipeline = Task { try await self.run() }
    }

    func append(_ samples: [Float]) {
        guard !closed else { return }
        for frame in batcher.append(samples) {
            enqueue(frame)
        }
    }

    /// No more audio: waits for the server's whole text, or throws so the caller uploads.
    func finish(timeout: Duration = .seconds(8)) async throws -> String {
        if let failure { throw failure }
        guard let pipeline else { throw MemaStreamError.closedEarly }
        if !closed, let tail = batcher.flush() { enqueue(tail) }
        closed = true
        frameContinuation.finish()
        return try await withThrowingTaskGroup(of: String.self) { group in
            group.addTask { try await pipeline.value }
            group.addTask {
                try await Task.sleep(for: timeout)
                throw MemaStreamError.timeout
            }
            defer {
                group.cancelAll()
                pipeline.cancel()
            }
            guard let text = try await group.next() else { throw MemaStreamError.closedEarly }
            return text
        }
    }

    /// Drops the stream; the server throws away what it heard.
    func cancel() {
        closed = true
        frameContinuation.finish()
        pipeline?.cancel()
        closeSocket(sendingCancel: true)
    }

    private func enqueue(_ frame: Data) {
        guard pendingFrames < Self.maxPendingFrames else {
            fail(.backlog)
            return
        }
        pendingFrames += 1
        frameContinuation.yield(frame)
    }

    private func fail(_ error: MemaStreamError) {
        guard failure == nil else { return }
        failure = error
        closed = true
        frameContinuation.finish()
        pipeline?.cancel()
        closeSocket(sendingCancel: true)
    }

    private func run() async throws -> String {
        do {
            guard (try? await client.health())?.defaultModelStreams == true else {
                throw MemaStreamError.notStreamable
            }
            let socket = try await open(start: Mema.streamStartMessage(prompt: await prompt()))
            return try await withTaskCancellationHandler {
                try await exchange(socket)
            } onCancel: {
                socket.cancel(with: .goingAway, reason: nil)
            }
        } catch {
            let mapped = (error as? MemaStreamError) ?? .closedEarly
            if !(error is CancellationError) { fail(mapped) }
            throw mapped
        }
    }

    /// Connects and sends `start`. The upgrade happens with that first frame, so a refused
    /// handshake (403 bad token, 503 GPU busy) fails the send and leaves its status behind.
    private func open(start: String) async throws -> URLSessionWebSocketTask {
        guard let url = Mema.streamURL(client.baseURL) else { throw MemaStreamError.notStreamable }
        var request = URLRequest(url: url)
        request.setValue("Bearer \(client.token)", forHTTPHeaderField: "Authorization")
        var retries = 0
        while true {
            try Task.checkCancellation()
            let task = URLSession.shared.webSocketTask(with: request)
            task.resume()
            socket = task
            do {
                try await task.send(.string(start))
                return task
            } catch {
                let status = (task.response as? HTTPURLResponse)?.statusCode ?? 0
                task.cancel(with: .goingAway, reason: nil)
                socket = nil
                try Task.checkCancellation()
                guard status == 503 else { throw MemaStreamError.refused(status) }
                guard retries < Self.maxBusyRetries else { throw MemaStreamError.busy }
                retries += 1
                try await Task.sleep(for: .seconds(1))
            }
        }
    }

    private func exchange(_ socket: URLSessionWebSocketTask) async throws -> String {
        try await withThrowingTaskGroup(of: String?.self) { group in
            group.addTask { [frames] in
                for await frame in frames {
                    try Task.checkCancellation()
                    try await socket.send(.data(frame))
                    await self.sent()
                }
                try Task.checkCancellation()
                try await socket.send(.string(Mema.streamStopMessage))
                return nil
            }
            group.addTask {
                while true {
                    guard case .string(let json) = try await socket.receive(),
                          let event = try? MemaStreamEvent.decode(json) else { continue }
                    if let text = try await self.handle(event) { return text }
                }
            }
            for try await result in group {
                if let text = result {
                    group.cancelAll()
                    return text
                }
            }
            throw MemaStreamError.closedEarly
        }
    }

    private func sent() {
        pendingFrames = max(0, pendingFrames - 1)
    }

    /// Applies one server event; the whole text once the server is done.
    private func handle(_ event: MemaStreamEvent) throws -> String? {
        transcript.apply(event)
        onTranscript(transcript)
        switch event {
        case .error(let code, let message):
            throw MemaStreamError.server(code, message)
        case .done(let text, _):
            closeSocket(sendingCancel: false)
            return text
        case .ready, .partial, .committed:
            return nil
        }
    }

    private func closeSocket(sendingCancel: Bool) {
        guard let socket else { return }
        self.socket = nil
        guard sendingCancel else {
            socket.cancel(with: .normalClosure, reason: nil)
            return
        }
        Task {
            try? await socket.send(.string(Mema.streamCancelMessage))
            socket.cancel(with: .goingAway, reason: nil)
        }
    }
}
