import Testing
import ClaudioCore

@Test func markingAppendsANewID() {
    #expect(SeenTasks.marking(3, in: [1, 2]) == [1, 2, 3])
    #expect(SeenTasks.marking(7, in: []) == [7])
}

@Test func markingASeenIDMovesItToTheEndWithoutDuplicates() {
    #expect(SeenTasks.marking(1, in: [1, 2, 3]) == [2, 3, 1])
    #expect(SeenTasks.marking(3, in: [1, 2, 3]) == [1, 2, 3])
}

@Test func markingTrimsTheOldestPastTheCap() {
    #expect(SeenTasks.marking(4, in: [1, 2, 3], cap: 3) == [2, 3, 4])
    #expect(SeenTasks.marking(9, in: [1, 2, 3, 4, 5], cap: 2) == [5, 9])
    #expect(SeenTasks.marking(2, in: [1, 2, 3], cap: 3) == [1, 3, 2])
    #expect(SeenTasks.marking(1, in: [1], cap: 0) == [])
}

@Test func defaultCapKeepsTwoThousand() {
    var ids: [Int64] = []
    for id in Int64(1)...2100 { ids = SeenTasks.marking(id, in: ids) }
    #expect(ids.count == 2000)
    #expect(ids.first == 101)
    #expect(ids.last == 2100)
}

@Test func isSeenChecksMembership() {
    #expect(SeenTasks.isSeen(2, in: [1, 2]))
    #expect(!SeenTasks.isSeen(3, in: [1, 2]))
    #expect(!SeenTasks.isSeen(1, in: []))
}

@Test func onlyDoneTasksAreMarked() {
    #expect(SeenTasks.shouldMark(status: "done"))
    for status in ["draft", "queued", "running", "needs_review", "cancelled", "on_hold", ""] {
        #expect(!SeenTasks.shouldMark(status: status), "\(status)")
    }
}

@Test func encodeDecodeRoundTrips() {
    let ids: [Int64] = [5, 1, 42, 9_000_000_000]
    #expect(SeenTasks.encode(ids) == "5,1,42,9000000000")
    #expect(SeenTasks.decode(SeenTasks.encode(ids)) == ids)
    #expect(SeenTasks.encode([]) == "")
    #expect(SeenTasks.decode("") == [])
    #expect(SeenTasks.decode(nil) == [])
}

@Test func decodeSkipsJunkDedupesAndCaps() {
    #expect(SeenTasks.decode("1,x,,2, 3 ,abc") == [1, 2, 3])
    #expect(SeenTasks.decode("1,2,1,3") == [2, 1, 3])
    #expect(SeenTasks.decode("1,2,3,4", cap: 2) == [3, 4])
}

@Test func batchMarkingAppendsDedupesMovesToEndAndCaps() {
    #expect(SeenTasks.marking([3, 4], in: [1, 2]) == [1, 2, 3, 4])
    #expect(SeenTasks.marking([], in: [1, 2, 3]) == [1, 2, 3])
    #expect(SeenTasks.marking([], in: [1, 2, 3], cap: 2) == [2, 3])
    #expect(SeenTasks.marking([2, 4, 2, 5], in: [1, 2, 3], cap: 4) == [3, 4, 2, 5])
    #expect(SeenTasks.marking([1, 2], in: [3, 4], cap: 0) == [])
    #expect(SeenTasks.marking([1, 2], in: [3, 4], cap: -1) == [])
    let batch = SeenTasks.marking(Array(Int64(1)...2500), in: [])
    #expect(batch.count == SeenTasks.defaultCap)
    #expect(batch.first == 501)
    #expect(batch.last == 2500)
}
