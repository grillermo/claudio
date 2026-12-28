import Foundation
import Testing
import ClaudioCore

/// GET /api/orchestrate/jobs as plan 5's server writes it: status always present, the rest
/// omitted when empty.
private let queueJSON = """
{
  "jobs": [
    {"id": 7, "app": "claudio", "summary": "Place new tasks", "status": "queued", "created_at": "2026-12-21T12:00:00Z"},
    {"id": 5, "app": "claudio", "document_path": "docs/specs/m8.md", "status": "running",
     "claimed_by": "pc", "claimed_at": "2026-12-21T11:59:00Z", "lease_until": "2026-12-21T12:19:00Z",
     "created_at": "2026-12-21T11:58:00Z"},
    {"id": 3, "app": "narratey", "status": "failed", "error": "claude exited 1",
     "finished_at": "2026-12-21T11:00:00Z", "created_at": "2026-12-21T10:58:00Z"},
    {"id": 4, "app": "claudio", "status": "failed", "error": "bad JSON",
     "finished_at": "2026-12-21T11:30:00Z", "created_at": "2026-12-21T11:20:00Z"},
    {"id": 2, "app": "claudio", "status": "done", "finished_at": "2026-12-21T09:00:00Z", "created_at": "2026-12-21T08:00:00Z"},
    {"id": 6, "app": "claudio", "status": "queued", "created_at": "2026-12-21T11:59:30Z"}
  ],
  "load": {"running": 2, "orchestrating": true, "max": 4}
}
"""

@Test func decodesTheOrchestrateQueue() throws {
    let q = try JSON.decoder.decode(OrchestrateQueue.self, from: Data(queueJSON.utf8))
    #expect(q.jobs.count == 6)
    #expect(q.load == AgentLoad(running: 2, orchestrating: true, max: 4))
    #expect(q.load.used == 3)
    #expect(AgentLoad(running: 2, max: 4).used == 2)

    let running = try #require(q.jobs.first { $0.id == 5 })
    #expect(running.jobStatus == .running)
    #expect(running.claimedBy == "pc")
    #expect(running.claimedAt != nil && running.leaseUntil != nil && running.finishedAt == nil)
    #expect(running.documentPath == "docs/specs/m8.md" && running.summary == nil)

    let failed = try #require(q.jobs.first { $0.id == 3 })
    #expect(failed.error == "claude exited 1")
    #expect(failed.canRetry)
    #expect(!running.canRetry)
}

@Test func groupsJobsByStatusInRunOrder() throws {
    let q = try JSON.decoder.decode(OrchestrateQueue.self, from: Data(queueJSON.utf8))
    #expect(q.jobs(.queued).map(\.id) == [7, 6])  // as the server lists them: the order they run in
    #expect(q.jobs(.running).map(\.id) == [5])
    #expect(q.jobs(.failed).map(\.id) == [4, 3])  // newest finish first
    #expect(q.jobs(.done).map(\.id) == [2])
}

@Test func jobTitleFallsBackFromSummaryToDocument() {
    #expect(OrchestrateJob(id: 1, app: "a", documentPath: "d.md", summary: "Place new tasks").displayTitle == "Place new tasks")
    #expect(OrchestrateJob(id: 1, app: "a", documentPath: "d.md", summary: "").displayTitle == "d.md")
    #expect(OrchestrateJob(id: 1, app: "a").displayTitle == "Orchestrator pass")
}

@Test func unknownJobStatusReadsAsQueued() {
    #expect(OrchestrateJob(id: 1, app: "a", status: "paused").jobStatus == .queued)
}

@Test func decodesOrchestrateEvents() throws {
    let json = """
    {"type":"orchestrate.updated","orchestrate_job":{"id":4,"app":"claudio","status":"queued","created_at":"2026-12-21T11:20:00.123456789Z"}}
    """
    let event = try JSON.decoder.decode(ServerEvent.self, from: Data(json.utf8))
    #expect(event.type == "orchestrate.updated")
    #expect(event.orchestrateJob?.id == 4)
    #expect(event.orchestrateJob?.jobStatus == .queued)
    #expect(event.task == nil && event.question == nil)
}
