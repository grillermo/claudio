import Foundation
import Testing
import ClaudioCore

private func task(_ status: String, prev: String? = nil, orchestratorNeeded: Bool = false, needsApproval: Bool = false) -> ClaudioTask {
    ClaudioTask(id: 1, app: "claudio", projectId: 7, prompt: "p", status: status,
                orchestratorNeeded: orchestratorNeeded, prevStatus: prev, needsApproval: needsApproval)
}

@Test func serverSaysTheTaskNeedsApproval() {
    // A draft in an unapproved project that an orchestrator pass still has to wire: only the
    // server knows the project is unapproved.
    #expect(TaskApproval.isNeeded(task("draft", orchestratorNeeded: true, needsApproval: true)))
}

@Test func needsApprovalIsTheServersFlagAlone() {
    #expect(TaskApproval.isNeeded(ClaudioTask(id: 1, app: "a", prompt: "p", needsApproval: true)))
    #expect(!TaskApproval.isNeeded(ClaudioTask(id: 2, app: "a", prompt: "p", status: "draft")))
}

@Test func tasksThatRunOrWaitOnTheOrchestratorNeedNoApproval() {
    #expect(!TaskApproval.isNeeded(task("draft", orchestratorNeeded: true)))
    #expect(!TaskApproval.isNeeded(task("on_hold", prev: "queued")))
    for status in ["queued", "running", "completing", "needs_review", "done", "cancelled"] {
        #expect(!TaskApproval.isNeeded(task(status)), "\(status)")
    }
}

@Test func decodesNeedsApprovalAndItsAbsence() throws {
    let with = """
    {"id": 3, "app": "claudio", "title": "T", "prompt": "p", "status": "draft",
     "waiting_for_answer": false, "orchestrator_needed": true, "needs_approval": true,
     "created_at": "2026-12-20T12:00:00Z"}
    """
    let without = """
    {"id": 4, "app": "claudio", "title": "T", "prompt": "p", "status": "queued",
     "waiting_for_answer": false, "orchestrator_needed": false,
     "created_at": "2026-12-20T12:00:00Z"}
    """
    let a = try JSON.decoder.decode(ClaudioTask.self, from: Data(with.utf8))
    let b = try JSON.decoder.decode(ClaudioTask.self, from: Data(without.utf8))
    #expect(a.needsApproval)
    #expect(TaskApproval.isNeeded(a))
    #expect(!b.needsApproval)
    #expect(!TaskApproval.isNeeded(b))
}
