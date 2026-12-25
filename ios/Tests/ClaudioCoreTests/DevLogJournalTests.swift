import Foundation
import Testing
import ClaudioCore

struct DevLogJournalTests {
    private let directory = FileManager.default.temporaryDirectory
        .appendingPathComponent("devlog-journal-\(UUID().uuidString)")

    private func line(_ n: Int) -> Data { Data(#"{"n":\#(n)}"#.utf8) }

    private func numbers(_ batch: DevLogJournal.Batch?) throws -> [Int]? {
        guard let batch else { return nil }
        let object = try JSONSerialization.jsonObject(with: batch.body) as? [String: [[String: Int]]]
        return object?["records"]?.compactMap { $0["n"] }
    }

    @Test func recordsSurviveTheProcessThatWroteThem() throws {
        DevLogJournal(directory: directory).append(line(1))
        // A new instance is what the next launch sees: the first one never sent anything.
        let next = DevLogJournal(directory: directory)
        next.append(line(2))
        let old = next.nextBatch()
        #expect(try numbers(old) == [1])
        next.acknowledge(old!)
        #expect(try numbers(next.nextBatch()) == [2])
    }

    @Test func aBatchStaysUntilAcknowledged() throws {
        let journal = DevLogJournal(directory: directory)
        journal.append(line(1))
        #expect(try numbers(journal.nextBatch()) == [1])
        journal.append(line(2))
        let again = journal.nextBatch()
        #expect(try numbers(again) == [1])
        journal.acknowledge(again!)
        let second = journal.nextBatch()
        #expect(try numbers(second) == [2])
        journal.acknowledge(second!)
        #expect(journal.nextBatch() == nil)
    }

    @Test func aHalfWrittenLineIsSkipped() throws {
        let journal = DevLogJournal(directory: directory)
        journal.append(line(1))
        journal.append(Data(#"{"n":"#.utf8))
        #expect(try numbers(journal.nextBatch()) == [1])
    }

    @Test func segmentsAreBoundedAndTheOldestGoFirst() throws {
        let journal = DevLogJournal(directory: directory, segmentRecords: 2, maxSegments: 2)
        for n in 1...7 { journal.append(line(n)) }
        let first = journal.nextBatch()
        #expect(try numbers(first) == [5, 6])
        journal.acknowledge(first!)
        #expect(try numbers(journal.nextBatch()) == [7])
    }
}

struct LogThrottleTests {
    @Test func aFloodOfOneKindIsCountedNotStored() {
        var throttle = LogThrottle(limit: 2, window: 1)
        #expect(throttle.admit("body", now: 10) == .init(store: true, dropped: 0))
        #expect(throttle.admit("body", now: 10.1) == .init(store: true, dropped: 0))
        #expect(throttle.admit("body", now: 10.2) == .init(store: false, dropped: 0))
        #expect(throttle.admit("body", now: 10.3) == .init(store: false, dropped: 0))
        #expect(throttle.admit("focus", now: 10.3) == .init(store: true, dropped: 0))
        #expect(throttle.admit("body", now: 11.2) == .init(store: true, dropped: 2))
    }
}
