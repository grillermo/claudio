import Foundation
import Testing
@testable import ClaudioCore

private func queued(_ id: Int64, priority: Int = 0, forced: Bool = false, actions: [String] = []) -> ClaudioTask {
    ClaudioTask(id: id, app: "a", prompt: "p", status: "queued",
                actions: actions.map { TaskAction(trigger: $0) }, priority: priority, forced: forced)
}

@Test func forcedDecodesAndDefaultsToFalse() throws {
    let with = #"{"id":1,"app":"a","prompt":"p","status":"queued","created_at":"2026-12-27T10:00:00Z","forced":true}"#
    let without = with.replacingOccurrences(of: #","forced":true"#, with: "")
    #expect(try JSON.decoder.decode(ClaudioTask.self, from: Data(with.utf8)).forced)
    #expect(try !JSON.decoder.decode(ClaudioTask.self, from: Data(without.utf8)).forced)
}

@Test func forceRunIsOfferedOnlyWhenTheServerListsIt() {
    #expect(TaskDisplay.canForceRun(queued(1, actions: ["force_run", "move_to_draft", "cancel"])))
    // An older server, and a task that is forced already.
    #expect(!TaskDisplay.canForceRun(queued(1, actions: ["move_to_draft", "cancel"])))
    #expect(!TaskDisplay.canForceRun(queued(1, forced: true, actions: ["move_to_draft", "cancel"])))
    #expect(TaskStatusText.label(TaskDisplay.forceRunTrigger) == TaskDisplay.forceRunText)
}

@Test func forcedTasksComeFirstInTheQueue() {
    let tasks = [queued(1, priority: 9), queued(2), queued(3, forced: true), queued(4, priority: 1, forced: true)]
    #expect(QueuedTasks.select(from: tasks).map(\.id) == [4, 3, 1, 2])
    // Also while a drag is being saved.
    #expect(QueuedTasks.select(from: tasks, order: [2, 3, 1, 4]).map(\.id) == [3, 4, 2, 1])
}

@Test func agentLoadKeepsForcedTasksApart() throws {
    func load(_ json: String) throws -> AgentLoad { try JSON.decoder.decode(AgentLoad.self, from: Data(json.utf8)) }
    let one = try load(#"{"running":4,"forced":1,"orchestrating":false,"max":4}"#)
    #expect(one.used == 4)
    #expect(one.forcedText == "Plus 1 forced task, which doesn't count against the limit.")
    #expect(AgentLoad(forced: 2).forcedText == "Plus 2 forced tasks, which don't count against the limit.")
    let old = try load(#"{"running":4,"orchestrating":true,"max":4}"#)
    #expect(old == AgentLoad(running: 4, orchestrating: true, max: 4))
    #expect(old.forcedText == nil)
}
