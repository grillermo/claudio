import Foundation
import Testing
import ClaudioCore

private let base = """
"id":5,"app":"claudio","title":"t","prompt":"p","waiting_for_answer":false,
"orchestrator_needed":false,"created_at":"2026-12-22T12:00:00Z"
"""

@Test func taskDecodesTheServersDisplayFields() throws {
    let json = """
    {\(base),"status":"on_hold","prev_status":"draft","display_status":"draft",
     "needs_approval":true,"holdable":true,
     "actions":[{"trigger":"approve","style":"default"},{"trigger":"cancel","style":"destructive"}]}
    """
    let t = try JSON.decoder.decode(ClaudioTask.self, from: Data(json.utf8))
    #expect(t.status == "on_hold")
    #expect(t.displayStatus == "draft")
    #expect(t.needsApproval)
    #expect(t.holdable)
    #expect(t.actions.map(\.trigger) == ["approve", "cancel"])
    #expect(t.actions.map(\.isDestructive) == [false, true])
}

@Test func taskWithoutTheDisplayFieldsShowsNoActions() throws {
    let json = "{\(base),\"status\":\"draft\"}"
    let t = try JSON.decoder.decode(ClaudioTask.self, from: Data(json.utf8))
    #expect(t.actions.isEmpty)
    #expect(!t.holdable)
    #expect(!t.needsApproval)
    #expect(t.displayStatus == "draft")
}

@Test func badgeStatusOnlyAddsTheWaitingOverlay() {
    var t = ClaudioTask(id: 1, app: "a", prompt: "p", status: "running", waitingForAnswer: true)
    #expect(t.badgeStatus == "waiting")
    t.waitingForAnswer = false
    #expect(t.badgeStatus == "running")
    let held = ClaudioTask(id: 2, app: "a", prompt: "p", status: "on_hold", prevStatus: "queued", displayStatus: "queued")
    #expect(held.badgeStatus == "queued")
}

@Test func taskDecodesRevisionReviewIdWhenPresentAndNilWhenAbsent() throws {
    let withReview = """
    {\(base),"status":"draft","display_status":"draft","revision_review_id":42}
    """
    let decoded = try JSON.decoder.decode(ClaudioTask.self, from: Data(withReview.utf8))
    #expect(decoded.revisionReviewId == 42)

    let withoutReview = "{\(base),\"status\":\"draft\"}"
    let plain = try JSON.decoder.decode(ClaudioTask.self, from: Data(withoutReview.utf8))
    #expect(plain.revisionReviewId == nil)
}
