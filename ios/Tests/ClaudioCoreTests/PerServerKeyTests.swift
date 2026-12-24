import Foundation
import Testing
import ClaudioCore

private final class FakeDefaults: KeyValueStore {
    var values: [String: Any]
    init(_ values: [String: Any] = [:]) { self.values = values }
    func object(forKey key: String) -> Any? { values[key] }
    func set(_ value: Any?, forKey key: String) { values[key] = value }
    func removeObject(forKey key: String) { values[key] = nil }
}

private let first = URL(string: "http://first:8787")!
private let second = URL(string: "http://second:8787")!

/// Task ids mean other tasks on another server.
@Test func eachServerHasItsOwnKey() {
    #expect(PerServerKey.of("unsentAnswers", server: first) == "unsentAnswers@http://first:8787")
    #expect(PerServerKey.of("x", server: first) != PerServerKey.of("x", server: second))
}

@Test func theFirstServerAdoptsTheMarksFromBeforeAndNoOtherDoes() {
    let store = FakeDefaults([
        SeenTasks.storageKey: "1,2", ViewedTasks.storageKey: "3", ViewedTasks.baselineKey: 100.0,
    ])
    PerServerKey.adoptSeenMarks(server: first, in: store)
    PerServerKey.adoptSeenMarks(server: second, in: store)
    #expect(store.values.count == 3)
    #expect(store.values[PerServerKey.of(SeenTasks.storageKey, server: first)] as? String == "1,2")
    #expect(store.values[PerServerKey.of(ViewedTasks.storageKey, server: first)] as? String == "3")
    #expect(store.values[PerServerKey.of(ViewedTasks.baselineKey, server: first)] as? Double == 100)
}

/// An older version of the app, run again, writes the unkeyed values once more.
@Test func adoptionNeverReplacesAServersOwnMarks() {
    let key = PerServerKey.of(SeenTasks.storageKey, server: first)
    let store = FakeDefaults([SeenTasks.storageKey: "9", key: "1,2"])
    PerServerKey.adoptSeenMarks(server: first, in: store)
    #expect(store.values.count == 1)
    #expect(store.values[key] as? String == "1,2")
}
