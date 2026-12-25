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
/// Emitting writes the record to a journal on disk (DevLogJournal). Sending happens on a utility
/// queue once a second and a batch is deleted only when the receiver took it, so the code being
/// observed never waits on the network, and records from a session the user had to force-close
/// leave on the next launch.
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
    /// One for the process: a reconfigured sink takes over the same files.
    private static let journal = DevLogJournal(
        directory: URL.applicationSupportDirectory.appendingPathComponent("devlog", isDirectory: true)
    )
    private static let flushInterval: DispatchTimeInterval = .seconds(1)
    private static let maxUploadsInFlight = 6

    let endpoint: URL
    private let session = UUID().uuidString
    private let build: String
    private let lock = NSLock()
    private var throttle = LogThrottle()
    /// Only touched on `queue`.
    private var sending = false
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
        lock.lock()
        let verdict = throttle.admit(kind, now: ProcessInfo.processInfo.systemUptime)
        lock.unlock()
        if verdict.dropped > 0 {
            write("log.suppressed", ["kind": kind, "count": String(verdict.dropped)])
        }
        if verdict.store { write(kind, fields) }
    }

    private func write(_ kind: String, _ fields: [String: String]) {
        let record: [String: Any] = [
            "t": DevLogClock.string(from: Date()),
            "kind": kind,
            "meta": fields,
            "session": session,
            "build": build
        ]
        guard let line = try? JSONSerialization.data(withJSONObject: record) else { return }
        Self.journal.append(line)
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

    /// Sends the oldest batch, then the next while the receiver keeps taking them; a failed one
    /// stays for the next tick.
    private func flush() {
        guard !sending, let batch = Self.journal.nextBatch() else { return }
        sending = true
        var request = URLRequest(url: endpoint, timeoutInterval: 5)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = batch.body
        URLSession.shared.dataTask(with: request) { [weak self] _, response, _ in
            guard let self else { return }
            let status = (response as? HTTPURLResponse)?.statusCode ?? 0
            self.queue.async {
                self.sending = false
                guard (200..<300).contains(status) else { return }
                Self.journal.acknowledge(batch)
                self.flush()
            }
        }.resume()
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
    private var mainThread: thread_act_t?

    init(report: @escaping @Sendable (String, [String: String]) -> Void) {
        self.report = report
        timer = DispatchSource.makeTimerSource(queue: queue)
        timer.schedule(deadline: .now() + Self.interval, repeating: Self.interval)
        timer.setEventHandler { [weak self] in self?.tick() }
        timer.resume()
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            let thread = pthread_mach_thread_np(pthread_self())
            self.lock.lock()
            self.mainThread = thread
            self.lock.unlock()
        }
    }

    deinit {
        timer.cancel()
    }

    private func tick() {
        lock.lock()
        let pong = lastPong
        let thread = mainThread
        lock.unlock()
        switch monitor.tick(now: ProcessInfo.processInfo.systemUptime, lastPong: pong) {
        case .began(let seconds): report("hang.start", Self.hangFields(seconds, thread))
        case .still(let seconds): report("hang.still", Self.hangFields(seconds, thread))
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

    /// `mainCPU` is the main thread's processor use in percent: high means it is looping, near
    /// zero that it is waiting (a deadlock).
    private static func hangFields(_ seconds: Int, _ thread: thread_act_t?) -> [String: String] {
        var fields = ["seconds": String(seconds)]
        guard let thread else { return fields }
        var info = thread_basic_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout<thread_basic_info_data_t>.size / MemoryLayout<integer_t>.size)
        let status = withUnsafeMutablePointer(to: &info) {
            $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                thread_info(thread, thread_flavor_t(THREAD_BASIC_INFO), $0, &count)
            }
        }
        if status == KERN_SUCCESS {
            // cpu_usage is scaled by TH_USAGE_SCALE, 1000.
            fields["mainCPU"] = String(info.cpu_usage / 10)
        }
        return fields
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
