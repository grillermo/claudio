import Foundation
import Testing
import ClaudioCore

private final class FakeStore: KeyValueStore {
    var values: [String: Any] = [:]
    func object(forKey key: String) -> Any? { values[key] }
    func set(_ value: Any?, forKey key: String) { values[key] = value }
    func removeObject(forKey key: String) { values[key] = nil }
}

@Test func savesAndRestoresTheDraft() {
    let store = FakeStore()
    #expect(NewTaskDraft.restore(from: store) == "")
    NewTaskDraft.write("Buy milk", to: store)
    #expect(NewTaskDraft.restore(from: store) == "Buy milk")
    #expect(store.values[NewTaskDraft.storageKey] as? String == "Buy milk")
}

@Test func writingEmptyTextClearsIt() {
    let store = FakeStore()
    NewTaskDraft.write("Buy milk", to: store)
    NewTaskDraft.write("", to: store)
    #expect(NewTaskDraft.restore(from: store) == "")
    #expect(store.values[NewTaskDraft.storageKey] == nil)
}

@Test func clearForgetsTheDraft() {
    let store = FakeStore()
    NewTaskDraft.write("Buy milk", to: store)
    NewTaskDraft.clear(in: store)
    #expect(NewTaskDraft.restore(from: store) == "")
}

@Test func onlyAPlainNewTaskUsesTheDraft() {
    #expect(NewTaskDraft.appliesTo(origin: nil))
    let task = ClaudioTask(id: 1, app: "claudio", prompt: "x")
    #expect(!NewTaskDraft.appliesTo(origin: .followUp(task)))
}

@Test func throttleKeepsOnlyTheLatestNotedText() {
    var throttle = NewTaskDraft.Throttle()
    let first = throttle.note("Buy")
    let second = throttle.note("Buy milk")
    let third = throttle.note("Buy milk and eggs")
    #expect(first)
    #expect(!second)
    #expect(!third)
    #expect(throttle.takePending() == "Buy milk and eggs")
}

@Test func flushTakesThePendingTextOnceAndThenHasNoneLeft() {
    var throttle = NewTaskDraft.Throttle()
    throttle.note("Buy milk")
    #expect(throttle.takePending() == "Buy milk")
    #expect(throttle.takePending() == nil)
}

@Test func cancelPendingMeansALateFlushWritesNothing() {
    var throttle = NewTaskDraft.Throttle()
    throttle.note("Buy milk")
    throttle.cancelPending()
    #expect(throttle.takePending() == nil)
    // Noting again after a cancel starts a fresh burst.
    let scheduleAgain = throttle.note("Eggs")
    #expect(scheduleAgain)
}
