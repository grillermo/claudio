import Foundation
import ClaudioCore

/// Ships diagnostic events to claudio-runner's DevLog receiver (`-devlog-addr`, see
/// docs/devlog.md) so a device build can be debugged without Xcode. Ported from the
/// ios-ota-deploy skill's DevLog.swift; the receiver speaks the same contract as its
/// scripts/devlog/server.py.
///
/// Off unless a URL is set: `./deploy --devlog` bakes one into Info.plist, or the DevLog URL
/// field in Settings sets one for any build (DevLogEndpoint). While off, `event` does nothing,
/// not even build its fields.
///
/// Emitting only appends to a bounded buffer under a lock. Sending happens on a utility queue
/// once a second, and failed batches are dropped, so the code being observed never waits on
/// the network.
enum DevLog {
    private static let state = DevLogState()

    static var isEnabled: Bool { state.sink != nil }

    /// The URL records go to, or nil when off.
    static var endpoint: URL? { state.sink?.endpoint }

    static func event(_ kind: String, _ fields: @autoclosure () -> [String: String] = [:]) {
        state.sink?.append(kind: kind, fields: fields())
    }

    /// Sends a file (a screenshot) to the receiver, which stores it next to its log.
    /// Uploads skip the record buffer because one image would crowd out many records, and are
    /// dropped when too many are in flight.
    static func upload(_ name: String, _ data: Data) {
        state.sink?.upload(name: name, data: data)
    }

    /// Re-reads the URL from Info.plist and the Settings field; call after the field changes.
    static func reconfigure() {
        state.reconfigure()
    }
}

private final class DevLogState: @unchecked Sendable {
    private let lock = NSLock()
    private var current: DevLogSink?
    private var configured = false

    var sink: DevLogSink? {
        lock.lock()
        defer { lock.unlock() }
        if !configured {
            configured = true
            current = Self.makeSink()
        }
        return current
    }

    func reconfigure() {
        let url = Self.endpoint()
        lock.lock()
        defer { lock.unlock() }
        configured = true
        if current?.endpoint == url { return }
        current = url.map { DevLogSink(endpoint: $0, infoDictionary: Bundle.main.infoDictionary) }
    }

    private static func endpoint() -> URL? {
        DevLogEndpoint.resolve(
            infoValue: Bundle.main.infoDictionary?[DevLogEndpoint.infoKey],
            setting: UserDefaults.standard.string(forKey: DevLogEndpoint.settingKey)
        )
    }

    private static func makeSink() -> DevLogSink? {
        endpoint().map { DevLogSink(endpoint: $0, infoDictionary: Bundle.main.infoDictionary) }
    }
}

final class DevLogSink: @unchecked Sendable {
    private static let maxBufferedRecords = 2_000
    private static let flushInterval: DispatchTimeInterval = .seconds(1)
    private static let maxUploadsInFlight = 6

    let endpoint: URL
    private let session = UUID().uuidString
    private let build: String
    private let lock = NSLock()
    private var buffer: [[String: Any]] = []
    private let queue = DispatchQueue(label: "claudio.devlog", qos: .utility)
    private var timer: DispatchSourceTimer?
    private var uploadsInFlight = 0
    private var hangWatch: MainThreadHangWatch?

    init(endpoint: URL, infoDictionary: [String: Any]?) {
        self.endpoint = endpoint
        let version = infoDictionary?["CFBundleShortVersionString"] as? String ?? "?"
        let number = infoDictionary?["CFBundleVersion"] as? String ?? "?"
        build = "\(version) (\(number))"
        startTimer()
        hangWatch = MainThreadHangWatch { [weak self] kind, fields in
            self?.append(kind: kind, fields: fields)
        }
    }

    deinit {
        timer?.cancel()
    }

    func append(kind: String, fields: [String: String]) {
        let record: [String: Any] = [
            "t": DevLogClock.string(from: Date()),
            "kind": kind,
            "meta": fields,
            "session": session,
            "build": build
        ]
        lock.lock()
        if buffer.count < Self.maxBufferedRecords {
            buffer.append(record)
        }
        lock.unlock()
    }

    func upload(name: String, data: Data) {
        guard var components = URLComponents(url: endpoint.appendingPathComponent("screen"), resolvingAgainstBaseURL: false) else {
            return
        }
        components.queryItems = [URLQueryItem(name: "name", value: name)]
        guard let url = components.url else { return }
        lock.lock()
        guard uploadsInFlight < Self.maxUploadsInFlight else {
            lock.unlock()
            return
        }
        uploadsInFlight += 1
        lock.unlock()
        var request = URLRequest(url: url, timeoutInterval: 15)
        request.httpMethod = "POST"
        request.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        URLSession.shared.uploadTask(with: request, from: data) { [weak self] _, _, _ in
            guard let self else { return }
            self.lock.lock()
            self.uploadsInFlight -= 1
            self.lock.unlock()
        }.resume()
    }

    private func startTimer() {
        let timer = DispatchSource.makeTimerSource(queue: queue)
        timer.schedule(deadline: .now() + Self.flushInterval, repeating: Self.flushInterval)
        timer.setEventHandler { [weak self] in self?.flush() }
        self.timer = timer
        timer.resume()
    }

    private func flush() {
        lock.lock()
        let records = buffer
        buffer.removeAll(keepingCapacity: true)
        lock.unlock()
        guard !records.isEmpty,
              let body = try? JSONSerialization.data(withJSONObject: ["records": records]) else {
            return
        }
        var request = URLRequest(url: endpoint, timeoutInterval: 5)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = body
        URLSession.shared.dataTask(with: request).resume()
    }
}

/// Watches the main thread from a background queue while the DevLog is on, and logs
/// `hang.start`, `hang.still` and `hang.end` (HangMonitor). The records leave from the sink's own
/// queue, so they arrive even when the main thread never comes back.
private final class MainThreadHangWatch: @unchecked Sendable {
    private static let interval: DispatchTimeInterval = .milliseconds(500)

    private let queue = DispatchQueue(label: "claudio.hangwatch", qos: .userInitiated)
    private let timer: DispatchSourceTimer
    private let report: @Sendable (String, [String: String]) -> Void
    /// Only touched on `queue`.
    private var monitor = HangMonitor()
    private let lock = NSLock()
    private var lastPong = ProcessInfo.processInfo.systemUptime

    init(report: @escaping @Sendable (String, [String: String]) -> Void) {
        self.report = report
        timer = DispatchSource.makeTimerSource(queue: queue)
        timer.schedule(deadline: .now() + Self.interval, repeating: Self.interval)
        timer.setEventHandler { [weak self] in self?.tick() }
        timer.resume()
    }

    deinit {
        timer.cancel()
    }

    private func tick() {
        lock.lock()
        let pong = lastPong
        lock.unlock()
        switch monitor.tick(now: ProcessInfo.processInfo.systemUptime, lastPong: pong) {
        case .began(let seconds): report("hang.start", ["seconds": String(seconds)])
        case .still(let seconds): report("hang.still", ["seconds": String(seconds)])
        case .ended(let seconds): report("hang.end", ["seconds": String(seconds)])
        case nil: break
        }
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.lock.lock()
            self.lastPong = ProcessInfo.processInfo.systemUptime
            self.lock.unlock()
        }
    }
}

/// ISO 8601 with milliseconds. ISO8601DateFormatter is thread-safe for formatting.
private enum DevLogClock {
    nonisolated(unsafe) private static let formatter: ISO8601DateFormatter = {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return formatter
    }()

    static func string(from date: Date) -> String {
        formatter.string(from: date)
    }
}

extension DevLog {
    /// "app#taskID", or "nil", for log fields.
    static func describe(_ focus: GraphFocusTarget?) -> String {
        focus.map { "\($0.app)#\($0.taskID)" } ?? "nil"
    }

    static func describe(_ tab: AppTab) -> String {
        String(describing: tab)
    }

    static func describe(_ path: [String]) -> String {
        "[" + path.joined(separator: ",") + "]"
    }

    /// Node count of the store's graph for app, or "unloaded".
    @MainActor
    static func graphState(_ store: InboxStore, app: String) -> String {
        store.graphs[app].map { "\($0.nodes.count) nodes" } ?? "unloaded"
    }
}
