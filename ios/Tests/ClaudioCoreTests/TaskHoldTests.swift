import Foundation
import Testing
import ClaudioCore

private func task(id: Int64 = 1, status: String, prev: String? = nil, display: String? = nil) -> ClaudioTask {
    ClaudioTask(id: id, app: "claudio", prompt: "p", status: status, createdAt: Date(timeIntervalSince1970: TimeInterval(id)), prevStatus: prev, displayStatus: display)
}

@Test func heartbeatRefreshesWellInsideTheServerLease() {
    #expect(TaskHold.heartbeatInterval == 180)
    #expect(TaskHold.heartbeatInterval * 3 < 10 * 60)
}

@Test func onHoldLabels() {
    #expect(TaskStatusText.label("on_hold") == "On hold")
    #expect(TaskStatusText.label("needs_review") == "Needs review")
    #expect(TaskStatusText.label("draft") == "Draft")
    #expect(TaskStatusText.detailsPill("on_hold") == "On hold while you edit")
    #expect(TaskStatusText.detailsPill("queued") == "Queued")
}

@Test func heldTaskIsUnfinishedNotCompleted() {
    let held = task(status: "on_hold", prev: "draft")
    #expect(held.isUnfinished)
    #expect(RecentlyCompletedTasks.select(from: [held]).isEmpty)
}

@Test func heldDraftStaysInTheNextSegment() {
    let sections = InboxSections.group(open: [], tasks: [
        task(id: 1, status: "draft"),
        task(id: 2, status: "on_hold", prev: "draft", display: "draft"),
        task(id: 3, status: "on_hold", prev: "queued", display: "queued"),
        task(id: 4, status: "queued"),
    ])
    #expect(sections.drafts.map(\.id) == [1, 2])
}

@Test func heldTaskDecodesItsHoldFields() throws {
    let json = """
    {"id":5,"app":"claudio","title":"t","prompt":"p","status":"on_hold","prev_status":"draft",
     "hold_until":"2026-12-22T12:10:00Z","waiting_for_answer":false,"orchestrator_needed":false,
     "created_at":"2026-12-22T12:00:00Z"}
    """
    let t = try JSON.decoder.decode(ClaudioTask.self, from: Data(json.utf8))
    #expect(t.status == "on_hold")
    #expect(t.prevStatus == "draft")
    #expect(t.holdUntil == ISO8601DateFormatter().date(from: "2026-12-22T12:10:00Z"))
}

/// T13 (only the mic), N3, T2 and E5 (unsaved text without focus), T12 (a forgotten cursor).
@Test func theHoldFollowsTheUnsavedTextNotTheCursor() {
    func needed(focused: Bool = false, dictating: Bool = false, unsaved: Bool = false, idle: TimeInterval = 0) -> Bool {
        TaskHold.isNeeded(whileOpen: false, inForeground: true, focused: focused, dictating: dictating, unsaved: unsaved, idle: idle)
    }
    #expect(needed(focused: true))
    #expect(needed(dictating: true))
    #expect(needed(unsaved: true, idle: 9 * 60))
    #expect(!needed())
    #expect(!needed(focused: true, idle: 10 * 60))
    #expect(!needed(unsaved: true, idle: 10 * 60))
}

/// A task the orchestrator has not placed is held by having its details open.
@Test func anOpenUnplacedTaskIsHeldWithoutAnEditOrAnIdleLimit() {
    func needed(foreground: Bool, focused: Bool = false, unsaved: Bool = false, idle: TimeInterval = 0) -> Bool {
        TaskHold.isNeeded(whileOpen: true, inForeground: foreground, focused: focused, dictating: false, unsaved: unsaved, idle: idle)
    }
    #expect(needed(foreground: true))
    #expect(needed(foreground: true, idle: 24 * 60 * 60))
    #expect(!needed(foreground: false))
    // In the background it is an editor like any other: unsaved text keeps the hold for a while.
    #expect(needed(foreground: false, unsaved: true, idle: 9 * 60))
    #expect(!needed(foreground: false, unsaved: true, idle: 10 * 60))
}

@Test func onlyDraftsWaitingForTheirPassAreHeldWhileOpen() {
    func task(_ status: String, needed: Bool, project: Int64? = nil, display: String? = nil) -> ClaudioTask {
        ClaudioTask(id: 1, app: "claudio", projectId: project, prompt: "p", status: status, orchestratorNeeded: needed, displayStatus: display)
    }
    #expect(TaskHold.appliesWhileOpen(task("draft", needed: true)))
    // Its own hold, or the server's on a new task, does not end it.
    #expect(TaskHold.appliesWhileOpen(task("on_hold", needed: true, display: "draft")))
    #expect(!TaskHold.appliesWhileOpen(task("draft", needed: false)))
    // A new follow-up is in its original's project before its pass.
    #expect(TaskHold.appliesWhileOpen(task("draft", needed: true, project: 3)))
    #expect(TaskHold.appliesWhileOpen(task("on_hold", needed: true, project: 3, display: "draft")))
    #expect(!TaskHold.appliesWhileOpen(task("queued", needed: true)))
    #expect(!TaskHold.appliesWhileOpen(nil))
}
