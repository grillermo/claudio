import Foundation

/// Where a job is in the orchestrator queue (model.Orchestrate* on the server).
public enum OrchestrateJobStatus: String, Codable, CaseIterable, Hashable, Sendable {
    case queued
    case running // claimed by a runner, under a lease
    case done
    case failed
}

/// One request for an orchestrator pass (model.OrchestrateJob). The server runs one job at a
/// time, oldest first, across every app.
public struct OrchestrateJob: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var app: String
    public var documentPath: String?
    public var summary: String?
    public var status: String
    public var claimedBy: String?
    public var claimedAt: Date?
    public var leaseUntil: Date?
    public var error: String?
    public var finishedAt: Date?
    public var createdAt: Date

    public init(
        id: Int64,
        app: String,
        documentPath: String? = nil,
        summary: String? = nil,
        status: String = "queued",
        claimedBy: String? = nil,
        claimedAt: Date? = nil,
        leaseUntil: Date? = nil,
        error: String? = nil,
        finishedAt: Date? = nil,
        createdAt: Date = .now
    ) {
        self.id = id
        self.app = app
        self.documentPath = documentPath
        self.summary = summary
        self.status = status
        self.claimedBy = claimedBy
        self.claimedAt = claimedAt
        self.leaseUntil = leaseUntil
        self.error = error
        self.finishedAt = finishedAt
        self.createdAt = createdAt
    }

    /// The status, with an unknown value read as queued.
    public var jobStatus: OrchestrateJobStatus {
        OrchestrateJobStatus(rawValue: status) ?? .queued
    }

    /// Only a failed job can be retried; the server answers 409 for any other.
    public var canRetry: Bool { jobStatus == .failed }

    /// What the pass is for: its summary, else its document, else a generic label.
    public var displayTitle: String {
        if let summary, !summary.isEmpty { return summary }
        if let documentPath, !documentPath.isEmpty { return documentPath }
        return "Orchestrator pass"
    }
}

/// What counts against the server's cap on running agents (model.AgentLoad).
public struct AgentLoad: Codable, Hashable, Sendable {
    public var running: Int
    public var orchestrating: Bool
    public var max: Int

    public init(running: Int = 0, orchestrating: Bool = false, max: Int = 0) {
        self.running = running
        self.orchestrating = orchestrating
        self.max = max
    }

    /// Running task sessions, plus one while an orchestrator pass runs.
    public var used: Int { running + (orchestrating ? 1 : 0) }
}

/// The body of GET /api/orchestrate/jobs: jobs not done, plus those done in the last 24 h.
public struct OrchestrateQueue: Codable, Hashable, Sendable {
    public var jobs: [OrchestrateJob]
    public var load: AgentLoad

    public init(jobs: [OrchestrateJob] = [], load: AgentLoad = AgentLoad()) {
        self.jobs = jobs
        self.load = load
    }

    /// The jobs with one status. Queued and running jobs come oldest first, the order the
    /// server runs them in; failed and done jobs newest first.
    public func jobs(_ status: OrchestrateJobStatus) -> [OrchestrateJob] {
        let matching = jobs.filter { $0.jobStatus == status }
        switch status {
        case .queued, .running:
            return matching.sorted { $0.id < $1.id }
        case .failed, .done:
            return matching.sorted {
                ($0.finishedAt ?? $0.createdAt, $0.id) > ($1.finishedAt ?? $1.createdAt, $1.id)
            }
        }
    }
}
