import Foundation
import Testing
import ClaudioCore

private func json(_ body: some Encodable) throws -> String {
    let e = JSONEncoder()
    e.keyEncodingStrategy = .convertToSnakeCase
    e.outputFormatting = .sortedKeys
    return String(decoding: try e.encode(body), as: UTF8.self)
}

/// T5 and T11: the server compares the revision with the task it has now.
@Test func actionsNameTheRevisionOnScreen() throws {
    #expect(try json(TransitionRequest(expectedRevision: 4)) == #"{"actor":"user","expected_revision":4}"#)
    #expect(try json(TransitionRequest(holder: "h")) == #"{"actor":"user","holder":"h"}"#)
    #expect(try json(TransitionRequest()) == #"{"actor":"user"}"#)
    let base = URL(string: "http://server:1/")!
    #expect(APIRoutes.deleteTask(base, id: 9, expectedRevision: 4).absoluteString == "http://server:1/api/tasks/9?expected_revision=4")
    #expect(APIRoutes.deleteTask(base, id: 9, expectedRevision: nil).absoluteString == "http://server:1/api/tasks/9")
}

/// T5: cancelling a running task asks first, with the server's words.
@Test func anActionCanAskForConfirmation() throws {
    let a = try JSON.decoder.decode(TaskAction.self, from: Data(#"{"trigger":"cancel","style":"destructive","confirm":"This stops the running agent."}"#.utf8))
    #expect(a.confirm == "This stops the running agent.")
    let b = try JSON.decoder.decode(TaskAction.self, from: Data(#"{"trigger":"approve","style":"default"}"#.utf8))
    #expect(b.confirm == nil)
}

/// T6: only the drafts on screen are approved.
@Test func approvingAProjectNamesTheDraftsOnScreen() throws {
    let tasks = [
        ClaudioTask(id: 1, app: "a", projectId: 3, prompt: "p"),
        ClaudioTask(id: 2, app: "a", projectId: 3, prompt: "p", status: "queued"),
        ClaudioTask(id: 4, app: "a", projectId: 3, prompt: "p", status: "on_hold", displayStatus: "draft"),
        ClaudioTask(id: 5, app: "a", projectId: 8, prompt: "p"),
    ]
    #expect(tasks.draftTaskIDs(inProject: 3) == [1, 4])
    #expect(try json(ApproveProjectRequest(taskIds: [1, 4])) == #"{"task_ids":[1,4]}"#)
}

/// T7: the dialog says what happens to the tasks that wait on this one.
@Test func deletingSaysWhatHappensToDependents() {
    let x = ClaudioTask(id: 1, app: "a", prompt: "p", status: "queued")
    let edges = [2, 3].map { GraphEdge(fromKind: "task", fromId: 1, toKind: "task", toId: $0, source: "user") }
    func graph(_ n: Int) -> AppGraph { AppGraph(app: "a", nodes: [], edges: Array(edges.prefix(n))) }
    #expect(TaskDetails.deleteMessage(for: x, in: nil) == "This removes the task and its dependency links.")
    #expect(TaskDetails.deleteMessage(for: x, in: graph(1)).hasSuffix("One task depends on it; if it is queued, it goes back to draft."))
    #expect(TaskDetails.deleteMessage(for: x, in: graph(2)).hasSuffix("2 tasks depend on it; the queued ones go back to draft."))
    // A done task's work is already there, so nothing goes back to draft.
    let done = ClaudioTask(id: 1, app: "a", prompt: "p", status: "done")
    #expect(TaskDetails.deleteMessage(for: done, in: graph(2)) == "This removes the task and its dependency links.")
    // A running one says both: the agent stops and the tasks that wait on it.
    let running = ClaudioTask(id: 1, app: "a", prompt: "p", status: "running", tmuxSession: "s")
    #expect(TaskDetails.deleteMessage(for: running, in: graph(2))
        == "This stops the agent and kills its tmux session. Its worktree and branch are kept. 2 tasks depend on it; the queued ones go back to draft.")
}
