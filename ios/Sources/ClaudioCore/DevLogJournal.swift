import Foundation

/// The DevLog's records on disk until the receiver has them, so what led up to a freeze survives
/// the app being force-closed and leaves on the next launch. Each record is written as it is
/// emitted (the system keeps a finished write when the process dies), into numbered segment
/// files of JSON lines; a batch is one segment, deleted only once acknowledged.
public final class DevLogJournal: @unchecked Sendable {
    public struct Batch: Equatable, Sendable {
        /// The request body, `{"records": [...]}`.
        public let body: Data
        fileprivate let segment: Int
    }

    private let directory: URL
    private let segmentBytes: Int
    private let segmentRecords: Int
    private let maxSegments: Int
    private let lock = NSLock()
    /// Segments on disk, oldest first. The last one is open while `handle` is set.
    private var segments: [Int]
    private var handle: FileHandle?
    private var openBytes = 0
    private var openRecords = 0

    public init(directory: URL, segmentBytes: Int = 256_000, segmentRecords: Int = 1_000, maxSegments: Int = 32) {
        self.directory = directory
        self.segmentBytes = segmentBytes
        self.segmentRecords = segmentRecords
        self.maxSegments = maxSegments
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let names = (try? FileManager.default.contentsOfDirectory(atPath: directory.path)) ?? []
        segments = names.compactMap { Int($0.replacingOccurrences(of: ".jsonl", with: "")) }.sorted()
    }

    /// Writes one record, a JSON object without line breaks.
    public func append(_ line: Data) {
        lock.lock()
        defer { lock.unlock() }
        if handle == nil || openRecords >= segmentRecords || openBytes >= segmentBytes {
            openSegment()
        }
        guard let handle else { return }
        var data = line
        data.append(0x0A)
        try? handle.write(contentsOf: data)
        openBytes += data.count
        openRecords += 1
    }

    /// The oldest records, or nil when there are none. The same ones until `acknowledge`.
    public func nextBatch() -> Batch? {
        lock.lock()
        defer { lock.unlock() }
        while let oldest = segments.first {
            if segments.count == 1 { close() }
            let data = (try? Data(contentsOf: url(oldest))) ?? Data()
            // A line cut short by the process dying would make the whole request unreadable.
            let lines = data.split(separator: 0x0A).filter {
                (try? JSONSerialization.jsonObject(with: Data($0))) != nil
            }
            guard !lines.isEmpty else {
                remove(oldest)
                continue
            }
            var body = Data(#"{"records":["#.utf8)
            body.append(Data(lines.joined(separator: [UInt8(ascii: ",")])))
            body.append(Data("]}".utf8))
            return Batch(body: body, segment: oldest)
        }
        return nil
    }

    public func acknowledge(_ batch: Batch) {
        lock.lock()
        defer { lock.unlock() }
        remove(batch.segment)
    }

    private func openSegment() {
        close()
        let next = (segments.last ?? 0) + 1
        FileManager.default.createFile(atPath: url(next).path, contents: nil)
        handle = try? FileHandle(forWritingTo: url(next))
        segments.append(next)
        while segments.count > maxSegments, let oldest = segments.first { remove(oldest) }
    }

    private func close() {
        try? handle?.close()
        handle = nil
        openBytes = 0
        openRecords = 0
    }

    private func remove(_ segment: Int) {
        guard let i = segments.firstIndex(of: segment) else { return }
        segments.remove(at: i)
        try? FileManager.default.removeItem(at: url(segment))
    }

    private func url(_ segment: Int) -> URL {
        directory.appendingPathComponent("\(segment).jsonl")
    }
}

/// Keeps a loop from filling the journal: each kind stores `limit` records per `window`
/// seconds and counts the rest, so the log still says how often it ran.
public struct LogThrottle: Sendable {
    public struct Verdict: Equatable, Sendable {
        public let store: Bool
        /// Records of this kind not stored in the window that just ended.
        public let dropped: Int

        public init(store: Bool, dropped: Int) {
            self.store = store
            self.dropped = dropped
        }
    }

    private let limit: Int
    private let window: Double
    private var counts: [String: (start: Double, count: Int)] = [:]

    public init(limit: Int = 50, window: Double = 1) {
        self.limit = limit
        self.window = window
    }

    public mutating func admit(_ kind: String, now: Double) -> Verdict {
        var entry = counts[kind] ?? (now, 0)
        var dropped = 0
        if now - entry.start >= window {
            dropped = max(0, entry.count - limit)
            entry = (now, 0)
        }
        entry.count += 1
        counts[kind] = entry
        return Verdict(store: entry.count <= limit, dropped: dropped)
    }
}
