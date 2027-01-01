import Foundation
import Testing
import ClaudioCore

private final class FakeKVStore: KeyValueStore {
    var values: [String: Any] = [:]
    func object(forKey key: String) -> Any? { values[key] }
    func set(_ value: Any?, forKey key: String) { values[key] = value }
    func removeObject(forKey key: String) { values[key] = nil }
}

private let serverA = URL(string: "http://192.168.1.3:4610")!
private let serverB = URL(string: "http://192.168.1.4:4610")!

@Test func enqueueStampsClientKeyAndSupportsMultipleInFlight() {
    var queue = PendingTaskSends()
    let first = queue.enqueue(app: "claudio", prompt: "Fix login", userText: "Fix login")
    let second = queue.enqueue(app: "herdr", prompt: "Add filter", userText: "Add filter")

    #expect(first.request.clientKey?.isEmpty == false)
    #expect(second.request.clientKey?.isEmpty == false)
    #expect(first.request.clientKey != second.request.clientKey)
    #expect(queue.inFlight.count == 2)
    #expect(queue.failed.isEmpty)
}

@Test func retryReusesStampedRequestAndClientKey() throws {
    var queue = PendingTaskSends()
    let edge = FollowUpEdge(depId: 42, reason: "Follow-up to task #42")
    let enqueued = queue.enqueue(
        app: "claudio",
        prompt: "Also add tests\n\nFollow-up to task #42",
        userText: "Also add tests",
        followUpEdge: edge
    )

    // Cannot retry while already sending.
    #expect(queue.beginRetry(id: enqueued.id) == nil)

    queue.markFailed(id: enqueued.id, error: "The Internet connection appears to be offline.")
    #expect(queue.inFlight.isEmpty)
    #expect(queue.failed.count == 1)
    #expect(queue[enqueued.id]?.errorMessage == "The Internet connection appears to be offline.")

    let retriedResult = queue.beginRetry(id: enqueued.id)
    let retried = try #require(retriedResult)
    #expect(retried.request == enqueued.request)
    #expect(retried.request.clientKey == enqueued.request.clientKey)
    #expect(retried.userText == "Also add tests")
    #expect(retried.followUpEdge == edge)
    #expect(queue.inFlight.count == 1)
    #expect(queue.failed.isEmpty)
}

@Test func removeDropsSucceededOrDismissedSendWithoutTouchingOthers() {
    var queue = PendingTaskSends()
    let first = queue.enqueue(app: "alpha", prompt: "One", userText: "One")
    let second = queue.enqueue(app: "beta", prompt: "Two", userText: "Two")
    queue.markFailed(id: second.id, error: "500")

    queue.remove(id: first.id)
    #expect(queue.items.map(\.id) == [second.id])
    #expect(queue.failed.map(\.id) == [second.id])

    queue.remove(id: second.id)
    #expect(queue.items.isEmpty)
}

@Test func interruptedInFlightSendRecoversAsFailedAcrossRelaunchWithSameClientKey() throws {
    let kv = FakeKVStore()
    var queue = PendingTaskSends()
    let sent = queue.enqueue(app: "claudio", prompt: "Ship it", userText: "Ship it")
    queue.save(for: serverA, to: kv)

    // Simulate app killed before the request finished, then relaunched.
    let reloaded = PendingTaskSends.load(for: serverA, from: kv)
    let recovered = try #require(reloaded[sent.id])
    #expect(recovered.isFailed)
    #expect(recovered.errorMessage == PendingTaskSends.interruptedMessage)
    #expect(recovered.request == sent.request)
    #expect(recovered.request.clientKey == sent.request.clientKey)
    #expect(recovered.userText == "Ship it")
}

@Test func loadPreservesActiveInFlightTasksWhenSwitchingServers() throws {
    let kv = FakeKVStore()
    var queue = PendingTaskSends()
    let stillRunning = queue.enqueue(app: "claudio", prompt: "A", userText: "A")
    let interrupted = queue.enqueue(app: "claudio", prompt: "B", userText: "B")
    queue.save(for: serverA, to: kv)

    let reloaded = PendingTaskSends.load(for: serverA, from: kv, activeIDs: [stillRunning.id])
    #expect(try #require(reloaded[stillRunning.id]).isSending)
    #expect(try #require(reloaded[interrupted.id]).isFailed)
    // Different server has its own isolated queue.
    #expect(PendingTaskSends.load(for: serverB, from: kv).items.isEmpty)
}

@Test func savingEmptyQueueRemovesStoredKeyAndNeverTouchesNewTaskDraft() {
    let kv = FakeKVStore()
    NewTaskDraft.write("Newer draft being typed", to: kv)

    var queue = PendingTaskSends()
    let sent = queue.enqueue(app: "claudio", prompt: "Earlier task", userText: "Earlier task")
    queue.markFailed(id: sent.id, error: "timeout")
    queue.save(for: serverA, to: kv)

    // Failing and persisting never overwrites NewTaskDraft.
    #expect(NewTaskDraft.restore(from: kv) == "Newer draft being typed")

    queue.remove(id: sent.id)
    queue.save(for: serverA, to: kv)
    #expect(kv.object(forKey: PerServerKey.of(PendingTaskSends.storageKey, server: serverA)) == nil)
    #expect(NewTaskDraft.restore(from: kv) == "Newer draft being typed")
}

@Test func followUpNamesTheTaskItComesFrom() throws {
    var queue = PendingTaskSends()
    let followUp = queue.enqueue(
        app: "claudio", prompt: "Also add tests", userText: "Also add tests",
        followUpEdge: FollowUpEdge(depId: 42, reason: "Follow-up to task #42"))
    #expect(followUp.request.sourceTaskId == 42)
    let body = String(decoding: try JSON.encoder.encode(followUp.request), as: UTF8.self)
    #expect(body.contains(#""source_task_id":42"#))

    let plain = queue.enqueue(app: "claudio", prompt: "New idea", userText: "New idea")
    #expect(plain.request.sourceTaskId == nil)
    let question = queue.enqueue(
        app: "claudio", prompt: "After the answer", userText: "After the answer",
        followUpEdge: FollowUpEdge(depKind: "question", depId: 7, reason: "Waits for the answer"))
    #expect(question.request.sourceTaskId == nil)
}
