import Foundation

/// The rules that keep the app's copy of the server's state current: when to retry, how to notice
/// a dead socket, and how a slow list fetch and the events that arrive meanwhile fit together.

/// How long to wait before trying the server again.
public enum RetryDelay {
    /// 1, 2, 4, 8, then 15 s. `failures` counts the attempts that failed in a row.
    public static func after(failures: Int) -> Duration {
        let steps = [1, 2, 4, 8, 15]
        return .seconds(steps[min(max(failures, 1), steps.count) - 1])
    }
}

/// A WebSocket whose network went away can look open for many minutes, so the app asks.
public enum Ping {
    public static let interval = Duration.seconds(20)
    public static let deadline = Duration.seconds(10)

    public struct NoPong: Error, LocalizedError {
        public init() {}
        public var errorDescription: String? { "The server stopped answering." }
    }

    /// Sends one ping and returns when its pong arrives; throws NoPong after `deadline`. `send`
    /// may call back late, twice or never.
    public static func once(
        deadline: Duration = Ping.deadline,
        send: (@escaping @Sendable (Error?) -> Void) -> Void
    ) async throws {
        let (answers, answer) = AsyncThrowingStream<Never, Error>.makeStream()
        let timer = Task {
            try await Task.sleep(for: deadline)
            answer.finish(throwing: NoPong())
        }
        defer { timer.cancel() }
        send { error in answer.finish(throwing: error) }
        for try await _ in answers {}
        try Task.checkCancellation()
    }
}

/// Changes that arrive while a list is being fetched. The fetched list may have been read before
/// them, so they are applied again on top of it.
public struct ChangesDuringFetch<Change> {
    private var changes: [Change] = []
    /// Where each fetch in flight started in `changes`.
    private var starts: [Int: Int] = [:]
    private var lastFetch = 0

    public init() {}

    public mutating func begin() -> Int {
        lastFetch += 1
        starts[lastFetch] = changes.count
        return lastFetch
    }

    public mutating func record(_ change: Change) {
        if !starts.isEmpty { changes.append(change) }
    }

    /// Ends a fetch, successful or not, and returns the changes recorded since it began.
    public mutating func end(_ fetch: Int) -> [Change] {
        guard let start = starts.removeValue(forKey: fetch) else { return [] }
        let missed = Array(changes[start...])
        if starts.isEmpty { changes = [] }
        return missed
    }
}

/// Which result of overlapping fetches to show: any that is newer than the one on screen. A newer
/// fetch that only started, and may still fail, does not make an older result useless.
public struct FetchOrder {
    private var lastFetch = 0
    private var applied = 0
    private var failed = 0

    public init() {}

    public mutating func begin() -> Int {
        lastFetch += 1
        return lastFetch
    }

    /// Whether to apply this fetch's result; false when a newer one has been applied already.
    public mutating func accept(_ fetch: Int) -> Bool {
        guard fetch > applied else { return false }
        applied = fetch
        return true
    }

    public mutating func fail(_ fetch: Int) {
        failed = max(failed, fetch)
    }

    /// Whether a fetch newer than what is on screen failed.
    public var needsRetry: Bool { failed > applied }
}

/// The newest known value of a setting that events, fetches and saves all report.
public struct SavedSetting<Value: Equatable> {
    public private(set) var value: Value?
    /// How many events arrived. A load or save during which this moved cannot tell which is newer.
    public private(set) var events = 0
    private var order = FetchOrder()

    public init() {}

    public mutating func received(_ value: Value) {
        events += 1
        apply(value, order.begin())
    }

    public mutating func beginFetch() -> Int { order.begin() }

    /// Ignored when something newer than the fetch arrived meanwhile.
    public mutating func fetched(_ value: Value, fetch: Int) { apply(value, fetch) }

    /// A save's answer beats every fetch started before it, but not an event that came meanwhile.
    public mutating func saved(_ value: Value, eventsAtStart: Int) {
        if events == eventsAtStart { apply(value, order.begin()) }
    }

    private mutating func apply(_ new: Value, _ ticket: Int) {
        if order.accept(ticket) { value = new }
    }
}

/// Which things are on screen, when the same one can be on several screens or windows at once.
public struct WatchCounter<Key: Hashable & Comparable> {
    private var counts: [Key: Int] = [:]

    public init() {}

    public var keys: [Key] { counts.keys.sorted() }

    public func contains(_ key: Key) -> Bool { counts[key] != nil }

    public mutating func add(_ key: Key) { counts[key, default: 0] += 1 }

    public mutating func remove(_ key: Key) {
        guard let count = counts[key] else { return }
        counts[key] = count > 1 ? count - 1 : nil
    }
}
