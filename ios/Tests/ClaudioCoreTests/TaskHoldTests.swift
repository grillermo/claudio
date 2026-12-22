import Foundation
import Testing
import ClaudioCore

private func task(id: Int64 = 1, status: String, prev: String? = nil) -> ClaudioTask {
    ClaudioTask(id: id, app: "claudio", prompt: "p", status: status, createdAt: Date(timeIntervalSince1970: TimeInterval(id)), prevStatus: prev)
}

@Test func onlyNotStartedTasksCanBeHeld() {
    #expect(TaskHold.canHold(status: "draft"))
    #expect(TaskHold.canHold(status: "queued"))
    #expect(TaskHold.canHold(status: "on_hold"))
    for status in ["running", "completing", "needs_review", "done", "cancelled", ""] {
        #expect(!TaskHold.canHold(status: status), "\(status)")
    }
}

@Test func heartbeatRefreshesWellInsideTheServerLease() {
    #expect(TaskHold.heartbeatInterval == 180)
    #expect(TaskHold.heartbeatInterval * 3 < 10 * 60)
}

@Test func onHoldLabels() {
    #expect(TaskStatusText.label("on_hold") == "on hold")
    #expect(TaskStatusText.label("needs_review") == "needs review")
    #expect(TaskStatusText.label("draft") == "draft")
    #expect(TaskStatusText.detailsPill("on_hold") == "On hold while you edit")
    #expect(TaskStatusText.detailsPill("queued") == "queued")
}

@Test func effectiveStatusOfAHeldTaskIsWhatReleaseRestores() {
    #expect(TaskHold.effectiveStatus(of: task(status: "on_hold", prev: "queued")) == "queued")
    #expect(TaskHold.effectiveStatus(of: task(status: "on_hold", prev: "draft")) == "draft")
    #expect(TaskHold.effectiveStatus(of: task(status: "on_hold")) == "draft")
    #expect(TaskHold.effectiveStatus(of: task(status: "running", prev: "draft")) == "running")
}

@Test func onlyA409MeansTheTaskAlreadyStarted() {
    #expect(TaskHold.isAlreadyStarted(httpStatus: 409))
    #expect(!TaskHold.isAlreadyStarted(httpStatus: 404))
    #expect(!TaskHold.isAlreadyStarted(httpStatus: nil))
}

@Test func heldTaskIsEditableAndKeepsItsActions() {
    #expect(TaskDetails.isEditable(task(status: "on_hold", prev: "draft")))
    #expect(TaskDetails.actions(for: task(status: "on_hold", prev: "draft")) == [.approve, .cancel])
    #expect(TaskDetails.actions(for: task(status: "on_hold", prev: "queued")) == [.moveToDraft, .cancel])
}

@Test func heldTaskIsUnfinishedNotCompleted() {
    let held = task(status: "on_hold", prev: "draft")
    #expect(held.isUnfinished)
    #expect(RecentlyCompletedTasks.select(from: [held]).isEmpty)
}

@Test func heldDraftStaysInTheNextSegment() {
    let sections = InboxSections.group(open: [], tasks: [
        task(id: 1, status: "draft"),
        task(id: 2, status: "on_hold", prev: "draft"),
        task(id: 3, status: "on_hold", prev: "queued"),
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

@Test func holdAndReleaseRoutes() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.holdTask(base, id: 189).absoluteString == "http://192.168.1.1:4610/api/tasks/189/hold")
    #expect(APIRoutes.releaseTask(base, id: 189).absoluteString == "http://192.168.1.1:4610/api/tasks/189/release")
}
