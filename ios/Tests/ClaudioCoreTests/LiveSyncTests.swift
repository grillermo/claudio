import Foundation
import Testing
import ClaudioCore

@Test func retriesSlowDownToFifteenSeconds() {
    #expect((0...7).map { RetryDelay.after(failures: $0) } == [1, 1, 2, 4, 8, 15, 15, 15].map { .seconds($0) })
}

@Test func aPongEndsThePing() async throws {
    try await Ping.once(deadline: .seconds(5)) { answer in
        answer(nil)
        answer(nil) // URLSession may call back twice
    }
}

/// S4: the socket is gone, but nothing says so.
@Test func aSilentSocketFailsAtTheDeadline() async {
    await #expect(throws: Ping.NoPong.self) {
        try await Ping.once(deadline: .milliseconds(20)) { _ in }
    }
}

@Test func aFailedPingThrowsItsError() async {
    await #expect(throws: URLError.self) {
        try await Ping.once(deadline: .seconds(5)) { $0(URLError(.networkConnectionLost)) }
    }
}

/// S5: the question is answered while the list that still shows it as open is on its way.
@Test func changesDuringAFetchAreReturnedWhenItEnds() {
    var log = ChangesDuringFetch<String>()
    log.record("before any fetch")
    let first = log.begin()
    log.record("a")
    let second = log.begin()
    log.record("b")
    #expect(log.end(first) == ["a", "b"])
    #expect(log.end(second) == ["b"])
    let third = log.begin()
    #expect(log.end(third) == [])
    #expect(log.end(third) == [])
}

@Test func anOlderFetchIsAppliedWhenTheNewerOneFailed() {
    var order = FetchOrder()
    let older = order.begin()
    _ = order.begin() // fails, so it is never offered
    #expect(order.accept(older) == true)
}

@Test func anOlderFetchIsDroppedAfterANewerOneWasApplied() {
    var order = FetchOrder()
    let older = order.begin()
    let newer = order.begin()
    #expect(order.accept(newer) == true)
    #expect(order.accept(older) == false)
}

@Test func fetchesThatEndInOrderAreBothApplied() {
    var order = FetchOrder()
    let older = order.begin()
    let newer = order.begin()
    #expect(order.accept(older) == true)
    #expect(order.accept(newer) == true)
}

/// S3 and N1: one copy of a graph goes away while another shows the same app.
@Test func aThingIsWatchedUntilItsLastScreenCloses() {
    var watched = WatchCounter<String>()
    watched.add("beta")
    watched.add("alpha")
    watched.add("alpha")
    #expect(watched.keys == ["alpha", "beta"])
    watched.remove("alpha")
    #expect(watched.contains("alpha"))
    watched.remove("alpha")
    #expect(!watched.contains("alpha"))
    watched.remove("alpha")
    #expect(watched.keys == ["beta"])
}

/// An older result that lands after a newer fetch failed is shown, but is not the last word.
@Test func aFailureNewerThanWhatIsShownNeedsARetry() {
    var order = FetchOrder()
    #expect(!order.needsRetry)
    let older = order.begin()
    let newer = order.begin()
    order.fail(newer)
    #expect(order.needsRetry)
    #expect(order.accept(older) == true)
    #expect(order.needsRetry)
    #expect(order.accept(order.begin()) == true)
    #expect(!order.needsRetry)
}

@Test func aFailureOlderThanWhatIsShownNeedsNoRetry() {
    var order = FetchOrder()
    let older = order.begin()
    #expect(order.accept(order.begin()) == true)
    order.fail(older)
    #expect(!order.needsRetry)
}
