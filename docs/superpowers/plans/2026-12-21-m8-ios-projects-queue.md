# M8 Plan 8: Projects and the Orchestrator Queue in the App Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Claudio's graph draws each project as its own cluster with a title and status, task cards show their kind, and a new Orchestrator Queue screen (reached from the Apps tab) lists waiting, running, failed and recently done orchestrator passes, with Retry on failed ones.

**Architecture:** All decoding, grouping and geometry live in `ClaudioCore`, so the Linux test run (`CLAUDIO_CORE_ONLY=1 swift test`) covers them. The vendored SwiftDagre has no compound graphs, so `GraphLayout` lays the graph out as today and then wraps each project's task nodes in a padded bounding box with a title band on top. The SwiftUI target only draws: `GraphView` paints the clusters under the edges, `GraphNodeViews` adds a kind badge, and `OrchestratorQueueView` reads a queue that `InboxStore` fetches and refetches on WebSocket events while the screen is open.

**Tech Stack:** Swift 6 package (`ios/Package.swift`), SwiftUI (iOS 18), Swift Testing, vendored SwiftDagre, built on the PC with xtool.

**Spec:** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`: gap 1, "App UI" (each project drawn as its own cluster, with its title and status), and gap 6, "The queue is visible in Claudio: what's waiting, what's running, and what failed, with a retry".

---

## What this plan reads from the server

It is written against three earlier M8 plans. Check `internal/model/model.go` before you start; if a name there differs from this list, the server wins: change the Swift to match and note it in your handoff.

- **Plan 2** (`docs/superpowers/plans/2026-12-21-m8-apps-rename-ios.md`, merged): the Swift side already says app: `AppGraph`, `AppSummary`, `AppsView`, `APIRoutes`, `InboxStore.activeApp`.
- **Plan 3** (`docs/superpowers/plans/2026-12-21-m8-projects-schema.md`, merged): a task carries `project_id` (omitted when null), `kind` (`task`, `plan`, `execute`, `deploy`; always sent) and `plan_path` (omitted when empty). The app graph carries `projects`, each `{id, app, title, spec_path?, status, linked_project_id?, created_at}` with status `draft`, `active` or `done`, derived by the server.
- **Plan 5** (`docs/superpowers/plans/2026-12-21-m8-server-cap-orchestrate-queue.md`): `GET /api/orchestrate/jobs` returns `{"jobs": [...], "load": {"running", "orchestrating", "max"}}`, holding jobs not done plus those done in the last 24 h. A job is `{id, app, document_path?, summary?, status, claimed_by?, claimed_at?, lease_until?, error?, finished_at?, created_at}` with status `queued`, `running`, `done` or `failed`. `POST /api/orchestrate/jobs/{id}/retry` answers 200 with the job, 409 with the job when it has not failed, 404 and 400. WebSocket events `orchestrate.queued` and `orchestrate.updated` carry `orchestrate_job`; per plan 5, a queue view refetches the list on `task.*` and `orchestrate.*` events.

## Decisions

- **Old servers still decode.** `ClaudioTask.kind` is optional and read through `taskKind` (missing or unknown means `.task`), and a graph without `projects` decodes with none. The app keeps working against a server that has not been redeployed yet.
- **A queue that fails to load does not break the app.** The queue is fetched only by the queue screen, and its errors go to `InboxStore.queueError`, shown on that screen, never to `lastError` or `refresh()`. Until plan 5's server is deployed the screen reads "Queue unavailable" with the server's 404.
- **Clusters are bounding boxes.** One cluster per project that has task nodes on the graph, ordered by project id. A project with no tasks on the graph gets no cluster; a task naming a project the graph does not list belongs to none. Question nodes are never members. Projects whose tasks interleave on the graph get overlapping clusters; the dashed border and faint fill keep that readable, and nothing tries to separate them.
- **The margin grows only when needed.** When at least one task has a project, the layout margin becomes at least `clusterPadding + clusterTitleHeight + 8` (48), so the top cluster's title band stays on the canvas. Graphs without projects lay out exactly as before.
- **The kind badge is an icon.** A 210-point task card already holds the id, the status pill, an error icon and the Approve button, so plan, execute and deploy get an icon in a capsule (`doc.text`, `hammer`, `shippingbox`); plain tasks get nothing.
- **Retry treats 409 as success.** A 409 means someone else already retried the job; the store refetches the queue either way.

## Not in this plan

- Acting on push deep links (`PushPayload.target(from:)` from plan 7): opening a task or a project from a notification.
- Tapping a cluster, filtering the graph by project, showing `plan_path` or `spec_path` in the inspector sheets, and project routes (`GET /api/apps/{app}/projects`); the graph already carries the projects.
- Running `./deploy` or `deploy-ios`: the M8 deploy task ships the app.

## Files

| File | Change |
|---|---|
| `ios/Sources/ClaudioCore/GraphModels.swift` | `TaskKind`, task `projectId`/`kind`/`planPath`, `Project`, `AppGraph.projects` |
| `ios/Sources/ClaudioCore/OrchestrateModels.swift` (new) | `OrchestrateJobStatus`, `OrchestrateJob`, `AgentLoad`, `OrchestrateQueue` |
| `ios/Sources/ClaudioCore/Models.swift` | `ServerEvent.orchestrateJob` |
| `ios/Sources/ClaudioCore/APIRoutes.swift` | `orchestrateJobs`, `retryOrchestrateJob` |
| `ios/Sources/ClaudioCore/GraphLayout.swift` | `ProjectCluster`, `GraphLayout.clusters` |
| `ios/Tests/ClaudioCoreTests/GraphModelsTests.swift`, `GraphLayoutTests.swift`, `APIRoutesTests.swift` | New tests |
| `ios/Tests/ClaudioCoreTests/OrchestrateQueueTests.swift` (new) | Queue decoding and grouping |
| `ios/Sources/Claudio/APIClient.swift` | Queue and retry calls |
| `ios/Sources/Claudio/InboxStore.swift` | Queue state, loading, retry, event refetch |
| `ios/Sources/Claudio/GraphNodeViews.swift` | `projectStatusColor`, `TaskKindBadge`, `ProjectClusterHeader` |
| `ios/Sources/Claudio/GraphView.swift` | Draws clusters and their headers |
| `ios/Sources/Claudio/OrchestratorQueueView.swift` (new) | The queue screen |
| `ios/Sources/Claudio/AppsView.swift` | Toolbar link to the queue screen |
| `docs/ROADMAP.md` | Plan 8 checked off |

No `project.yml` or xcodeproj change: xtool builds every file under `ios/Sources/Claudio`.

## How to run things

Run from the repo root. Tests (Linux, no SwiftUI):

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test 2>&1 | tail -3
```

App build (xtool, writes `ios/xtool/Claudio.app`):

```bash
./ios/build.sh 2>&1 | tail -3
```

Test counts below assume `main` at `3a3100c`, where the run reports 33 tests. If `main` has gained tests since, each count is higher by the same amount; what matters is that the run passes. Each task leaves both commands green. If `main` has moved and an anchor below no longer matches exactly, make the same change by hand.

---

### Task 1: Projects, task kinds and plan paths in the graph models

**Files:**
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift`
- Test: `ios/Tests/ClaudioCoreTests/GraphModelsTests.swift`

- [ ] **Step 1: Write the failing tests**

Append to `ios/Tests/ClaudioCoreTests/GraphModelsTests.swift`:

```swift

@Test func decodesProjectsTaskKindsAndPlanPaths() throws {
    let json = """
    {
      "app": "claudio",
      "projects": [
        {"id": 3, "app": "claudio", "title": "M8", "spec_path": "docs/specs/m8.md", "status": "active", "created_at": "2026-12-21T12:00:00Z"},
        {"id": 4, "app": "claudio", "title": "M8 fixes", "status": "draft", "linked_project_id": 3, "created_at": "2026-12-21T13:00:00Z"}
      ],
      "nodes": [
        {"kind": "task", "id": 10, "task": {
          "id": 10, "app": "claudio", "project_id": 3, "kind": "plan", "plan_path": "docs/plans/m8-1.md",
          "title": "Write plan 1", "prompt": "write it", "status": "done",
          "waiting_for_answer": false, "orchestrator_needed": false, "created_at": "2026-12-21T12:00:00Z"}},
        {"kind": "task", "id": 11, "task": {
          "id": 11, "app": "claudio", "kind": "task", "title": "Loose", "prompt": "do it", "status": "draft",
          "waiting_for_answer": false, "orchestrator_needed": false, "created_at": "2026-12-21T12:00:00Z"}}
      ],
      "edges": []
    }
    """
    let g = try JSON.decoder.decode(AppGraph.self, from: Data(json.utf8))
    #expect(g.projects.map(\.id) == [3, 4])
    #expect(g.projects[0].title == "M8" && g.projects[0].status == "active")
    #expect(g.projects[0].specPath == "docs/specs/m8.md" && g.projects[0].linkedProjectId == nil)
    #expect(g.projects[1].specPath == nil && g.projects[1].linkedProjectId == 3)

    let plan = try #require(g.nodes[0].task)
    #expect(plan.projectId == 3)
    #expect(plan.taskKind == .plan)
    #expect(plan.planPath == "docs/plans/m8-1.md")

    let loose = try #require(g.nodes[1].task)
    #expect(loose.projectId == nil && loose.taskKind == .task && loose.planPath == nil)
}

@Test func graphWithoutProjectsKeyDecodesWithNone() throws {
    let json = """
    {"app":"claudio","nodes":[],"edges":[]}
    """
    let g = try JSON.decoder.decode(AppGraph.self, from: Data(json.utf8))
    #expect(g.projects.isEmpty)
}

@Test func taskKindReadsMissingOrUnknownAsTask() {
    #expect(ClaudioTask(id: 1, app: "a", prompt: "p").taskKind == .task)
    #expect(ClaudioTask(id: 1, app: "a", kind: "deploy", prompt: "p").taskKind == .deploy)
    #expect(ClaudioTask(id: 1, app: "a", kind: "review", prompt: "p").taskKind == .task)
}
```

- [ ] **Step 2: Run the tests to see them fail**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test 2>&1 | tail -3
```

Expected: compile failure, `value of type 'AppGraph' has no member 'projects'`.

- [ ] **Step 3: Add `TaskKind` at the top of `GraphModels.swift`**

In `ios/Sources/ClaudioCore/GraphModels.swift`, replace:

```swift
import Foundation
```

with:

```swift
import Foundation

/// What a task does (model.TaskKind* in internal/model/model.go). "task" is a plain prompt.
public enum TaskKind: String, Codable, CaseIterable, Hashable, Sendable {
    case task
    case plan    // writes the plan at planPath
    case execute // carries out the plan at planPath
    case deploy  // the project's final task: integrate, deploy, notify
}
```

- [ ] **Step 4: Add the three task fields**

In `ios/Sources/ClaudioCore/GraphModels.swift`, replace:

```swift
    public var app: String
    public var title: String
    public var prompt: String
    public var status: String
    public var waitingForAnswer: Bool
```

with:

```swift
    public var app: String
    /// The project (group of tasks inside the app) this task belongs to, if any.
    public var projectId: Int64?
    /// "task", "plan", "execute" or "deploy". Optional so a server from before M8 still decodes;
    /// read it through taskKind.
    public var kind: String?
    /// The plan a plan task writes or an execute task reads.
    public var planPath: String?
    public var title: String
    public var prompt: String
    public var status: String
    public var waitingForAnswer: Bool
```

Then the init parameters (they go after `app` and have defaults, so every existing call still compiles):

In `ios/Sources/ClaudioCore/GraphModels.swift`, replace:

```swift
        app: String,
        title: String = "",
```

with:

```swift
        app: String,
        projectId: Int64? = nil,
        kind: String? = nil,
        planPath: String? = nil,
        title: String = "",
```

Then the init body (this anchor is the one in `ClaudioTask`; `CreateTaskRequest` also sets `self.app` and `self.title`, so keep `self.id` and `self.status` in the match):

In `ios/Sources/ClaudioCore/GraphModels.swift`, replace:

```swift
        self.id = id
        self.app = app
        self.title = title
        self.prompt = prompt
        self.status = status
```

with:

```swift
        self.id = id
        self.app = app
        self.projectId = projectId
        self.kind = kind
        self.planPath = planPath
        self.title = title
        self.prompt = prompt
        self.status = status
```

Then `taskKind`, next to `displayStatus`:

In `ios/Sources/ClaudioCore/GraphModels.swift`, replace:

```swift
    public var displayStatus: String {
        if status == "running" && waitingForAnswer { return "waiting" }
        return status
    }
}
```

with:

```swift
    public var displayStatus: String {
        if status == "running" && waitingForAnswer { return "waiting" }
        return status
    }

    /// The kind, with a missing or unknown value read as a plain task.
    public var taskKind: TaskKind {
        kind.flatMap(TaskKind.init(rawValue:)) ?? .task
    }
}
```

- [ ] **Step 5: Add `Project` and `AppGraph.projects`**

In `ios/Sources/ClaudioCore/GraphModels.swift`, replace:

```swift
public struct AppGraph: Codable, Hashable, Sendable {
    public var app: String
    public var nodes: [GraphNode]
    public var edges: [GraphEdge]

    public init(app: String, nodes: [GraphNode] = [], edges: [GraphEdge] = []) {
        self.app = app
        self.nodes = nodes
        self.edges = edges
    }
}
```

with:

```swift
/// A group of interdependent tasks inside an app, such as one feature (model.Project).
/// The server derives status from the project's tasks: "draft", "active" or "done".
public struct Project: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var app: String
    public var title: String
    public var specPath: String?
    public var status: String
    /// The finished project this one follows up.
    public var linkedProjectId: Int64?
    public var createdAt: Date

    public init(
        id: Int64,
        app: String,
        title: String,
        specPath: String? = nil,
        status: String = "draft",
        linkedProjectId: Int64? = nil,
        createdAt: Date = .now
    ) {
        self.id = id
        self.app = app
        self.title = title
        self.specPath = specPath
        self.status = status
        self.linkedProjectId = linkedProjectId
        self.createdAt = createdAt
    }
}

public struct AppGraph: Codable, Hashable, Sendable {
    public var app: String
    public var projects: [Project]
    public var nodes: [GraphNode]
    public var edges: [GraphEdge]

    public init(app: String, projects: [Project] = [], nodes: [GraphNode] = [], edges: [GraphEdge] = []) {
        self.app = app
        self.projects = projects
        self.nodes = nodes
        self.edges = edges
    }

    private enum CodingKeys: String, CodingKey {
        case app, projects, nodes, edges
    }

    /// A server from before M8 sends no "projects"; that reads as none.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        app = try c.decode(String.self, forKey: .app)
        projects = try c.decodeIfPresent([Project].self, forKey: .projects) ?? []
        nodes = try c.decode([GraphNode].self, forKey: .nodes)
        edges = try c.decode([GraphEdge].self, forKey: .edges)
    }
}
```

`Encodable` is still synthesized from `CodingKeys`; `JSON.decoder`'s snake_case conversion leaves these one-word keys alone.

- [ ] **Step 6: Run the tests to see them pass**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test 2>&1 | tail -3
```

Expected: `Test run with 36 tests in 2 suites passed`.

- [ ] **Step 7: Commit**

```bash
git add ios/Sources/ClaudioCore/GraphModels.swift ios/Tests/ClaudioCoreTests/GraphModelsTests.swift
git commit -m "iOS: read projects, task kinds and plan paths from the graph

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Orchestrator queue models, routes and events

**Files:**
- Create: `ios/Sources/ClaudioCore/OrchestrateModels.swift`
- Create: `ios/Tests/ClaudioCoreTests/OrchestrateQueueTests.swift`
- Modify: `ios/Sources/ClaudioCore/Models.swift`, `ios/Sources/ClaudioCore/APIRoutes.swift`
- Test: `ios/Tests/ClaudioCoreTests/APIRoutesTests.swift`

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/OrchestrateQueueTests.swift`:

```swift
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
    #expect(q.jobs(.queued).map(\.id) == [6, 7])  // oldest first: the order they run in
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
```

Append to `ios/Tests/ClaudioCoreTests/APIRoutesTests.swift`:

```swift

@Test func orchestrateQueueRoutes() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.orchestrateJobs(base).absoluteString == "http://192.168.1.1:4610/api/orchestrate/jobs")
    #expect(APIRoutes.retryOrchestrateJob(base, id: 42).absoluteString == "http://192.168.1.1:4610/api/orchestrate/jobs/42/retry")
}
```

- [ ] **Step 2: Run the tests to see them fail**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test 2>&1 | tail -3
```

Expected: compile failure, `type 'APIRoutes' has no member 'orchestrateJobs'` (and `cannot find 'OrchestrateQueue' in scope`).

- [ ] **Step 3: Create the models**

Create `ios/Sources/ClaudioCore/OrchestrateModels.swift`:

```swift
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
```

- [ ] **Step 4: Carry the job on server events**

In `ios/Sources/ClaudioCore/Models.swift`, replace:

```swift
    public var dependency: TaskDependency?

    public init(type: String, question: Question? = nil, task: ClaudioTask? = nil, dependency: TaskDependency? = nil) {
        self.type = type
        self.question = question
        self.task = task
        self.dependency = dependency
    }
```

with:

```swift
    public var dependency: TaskDependency?
    /// Set on orchestrate.queued and orchestrate.updated.
    public var orchestrateJob: OrchestrateJob?

    public init(
        type: String,
        question: Question? = nil,
        task: ClaudioTask? = nil,
        dependency: TaskDependency? = nil,
        orchestrateJob: OrchestrateJob? = nil
    ) {
        self.type = type
        self.question = question
        self.task = task
        self.dependency = dependency
        self.orchestrateJob = orchestrateJob
    }
```

- [ ] **Step 5: Add the routes**

In `ios/Sources/ClaudioCore/APIRoutes.swift`, replace:

```swift
    /// POST: queue an orchestrator run for the app.
    public static func orchestrate(_ base: URL, app: String) -> URL {
        apps(base).appending(component: app).appending(path: "orchestrate")
    }
```

with:

```swift
    /// POST: queue an orchestrator run for the app.
    public static func orchestrate(_ base: URL, app: String) -> URL {
        apps(base).appending(component: app).appending(path: "orchestrate")
    }

    /// GET: the orchestrator queue across every app, with the agent load (OrchestrateQueue).
    public static func orchestrateJobs(_ base: URL) -> URL {
        base.appending(path: "api/orchestrate/jobs")
    }

    /// POST: put a failed job back in the queue.
    public static func retryOrchestrateJob(_ base: URL, id: Int64) -> URL {
        orchestrateJobs(base).appending(component: String(id)).appending(path: "retry")
    }
```

- [ ] **Step 6: Run the tests to see them pass**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test 2>&1 | tail -3
```

Expected: `Test run with 42 tests in 2 suites passed`. `decodesOrchestrateEvents` uses a nanosecond timestamp on purpose, as Go writes one; `JSON.parseDate` already reads it.

- [ ] **Step 7: Commit**

```bash
git add ios/Sources/ClaudioCore/OrchestrateModels.swift ios/Sources/ClaudioCore/Models.swift ios/Sources/ClaudioCore/APIRoutes.swift ios/Tests/ClaudioCoreTests/OrchestrateQueueTests.swift ios/Tests/ClaudioCoreTests/APIRoutesTests.swift
git commit -m "iOS: model the orchestrator queue, its routes and events

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: Project clusters in GraphLayout

**Files:**
- Modify: `ios/Sources/ClaudioCore/GraphLayout.swift`
- Test: `ios/Tests/ClaudioCoreTests/GraphLayoutTests.swift`

- [ ] **Step 1: Write the failing tests**

Append to `ios/Tests/ClaudioCoreTests/GraphLayoutTests.swift` (`sampleGraph()` is already at the top of that file):

```swift

/// Project 3 has tasks 1 -> 2, project 4 has task 3, task 4 has no project, task 6 names a
/// project the graph does not list, and project 5 has no tasks.
private func projectGraph() -> AppGraph {
    let task = { (id: Int64, project: Int64?, kind: String, status: String) in
        GraphNode(kind: "task", id: id, task: ClaudioTask(
            id: id, app: "claudio", projectId: project, kind: kind, title: "T\(id)", prompt: "p", status: status))
    }
    return AppGraph(
        app: "claudio",
        projects: [
            Project(id: 4, app: "claudio", title: "Fixes", status: "draft"),
            Project(id: 3, app: "claudio", title: "M8", status: "active"),
            Project(id: 5, app: "claudio", title: "Nothing yet"),
        ],
        nodes: [
            task(1, 3, "plan", "done"),
            task(2, 3, "execute", "queued"),
            task(3, 4, "task", "draft"),
            task(4, nil, "task", "draft"),
            task(6, 99, "task", "draft"),
        ],
        edges: [
            GraphEdge(id: 1, fromKind: "task", fromId: 1, toKind: "task", toId: 2, source: "orchestrator"),
            GraphEdge(id: 2, fromKind: "task", fromId: 2, toKind: "task", toId: 3, source: "user"),
        ]
    )
}

@Test func oneClusterPerProjectWithTasksOnTheGraph() throws {
    let layout = try GraphLayout.compute(for: projectGraph())
    #expect(layout.clusters.map(\.project.id) == [3, 4])
    #expect(layout.clusters[0].memberKeys == ["task:1", "task:2"])
    #expect(layout.clusters[1].memberKeys == ["task:3"])
    #expect(layout.clusters[0].project.title == "M8" && layout.clusters[0].project.status == "active")
    let members = Set(layout.clusters.flatMap(\.memberKeys))
    #expect(!members.contains("task:4") && !members.contains("task:6"))
}

@Test func clusterFrameWrapsItsTasksWithATitleBandOnTop() throws {
    for direction in GraphDirection.allCases {
        let layout = try GraphLayout.compute(for: projectGraph(), direction: direction)
        for cluster in layout.clusters {
            let pad = GraphLayout.clusterPadding
            let frames = try cluster.memberKeys.map { try #require(layout.node(forKey: $0)).frame }
            for f in frames {
                #expect(f.minX - cluster.frame.minX >= pad - 0.001)
                #expect(cluster.frame.maxX - f.maxX >= pad - 0.001)
                #expect(cluster.frame.maxY - f.maxY >= pad - 0.001)
                #expect(f.minY - cluster.titleFrame.maxY >= pad - 0.001)
            }
            #expect(cluster.titleFrame.minY == cluster.frame.minY)
            #expect(cluster.titleFrame.minX == cluster.frame.minX)
            #expect(cluster.titleFrame.width == cluster.frame.width)
            #expect(cluster.titleFrame.height == GraphLayout.clusterTitleHeight)
        }
    }
}

@Test func clustersStayInsideTheLayout() throws {
    for direction in GraphDirection.allCases {
        let layout = try GraphLayout.compute(for: projectGraph(), direction: direction)
        for cluster in layout.clusters {
            #expect(cluster.frame.minX >= 0 && cluster.frame.minY >= 0)
            #expect(cluster.frame.maxX <= layout.size.width && cluster.frame.maxY <= layout.size.height)
        }
    }
}

@Test func graphWithoutProjectTasksHasNoClustersAndKeepsItsMargin() throws {
    var graph = sampleGraph()
    graph.projects = [Project(id: 1, app: "claudio", title: "Unused")]
    let layout = try GraphLayout.compute(for: graph)
    let plain = try GraphLayout.compute(for: sampleGraph())
    #expect(layout.clusters.isEmpty)
    #expect(layout.size == plain.size)
    #expect(layout.nodes.map(\.frame) == plain.nodes.map(\.frame))
}

@Test func clustersAreDeterministicAcrossInputOrderings() throws {
    let original = projectGraph()
    let reversed = AppGraph(
        app: original.app,
        projects: original.projects.reversed(),
        nodes: original.nodes.reversed(),
        edges: original.edges.reversed()
    )
    #expect(try GraphLayout.compute(for: original) == GraphLayout.compute(for: reversed))
}
```

`graphWithoutProjectTasksHasNoClustersAndKeepsItsMargin` compares frames, not whole nodes: each `sampleGraph()` call stamps new `createdAt` dates.

- [ ] **Step 2: Run the tests to see them fail**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test 2>&1 | tail -3
```

Expected: compile failure, `value of type 'GraphLayout' has no member 'clusters'`.

- [ ] **Step 3: Add `ProjectCluster` and the cluster constants**

In `ios/Sources/ClaudioCore/GraphLayout.swift`, replace:

```swift
public struct GraphLayout: Hashable, Sendable {
    public static let taskNodeSize = GraphSize(width: 210, height: 88)
    public static let questionNodeSize = GraphSize(width: 200, height: 76)

    public let size: GraphSize
    public let nodes: [PositionedNode]
    public let edges: [PositionedEdge]
    private let nodesByKey: [String: PositionedNode]

    public init(size: GraphSize, nodes: [PositionedNode], edges: [PositionedEdge]) {
        self.size = size
        self.nodes = nodes
        self.edges = edges
```

with:

```swift
/// A project drawn around its tasks on the graph.
public struct ProjectCluster: Identifiable, Equatable, Hashable, Sendable {
    public var id: Int64 { project.id }
    public let project: Project
    /// The whole cluster, title band included.
    public let frame: GraphRect
    /// The band along the top of frame that holds the title and status.
    public let titleFrame: GraphRect
    /// Node keys ("task:12") of the project's tasks on the graph, sorted.
    public let memberKeys: [String]

    public init(project: Project, frame: GraphRect, titleFrame: GraphRect, memberKeys: [String]) {
        self.project = project
        self.frame = frame
        self.titleFrame = titleFrame
        self.memberKeys = memberKeys
    }
}

public struct GraphLayout: Hashable, Sendable {
    public static let taskNodeSize = GraphSize(width: 210, height: 88)
    public static let questionNodeSize = GraphSize(width: 200, height: 76)
    /// Space between a cluster's border and its outermost task nodes.
    public static let clusterPadding: Double = 14
    /// Height of the title band along the top of a cluster.
    public static let clusterTitleHeight: Double = 26

    public let size: GraphSize
    public let nodes: [PositionedNode]
    public let edges: [PositionedEdge]
    public let clusters: [ProjectCluster]
    private let nodesByKey: [String: PositionedNode]

    public init(size: GraphSize, nodes: [PositionedNode], edges: [PositionedEdge], clusters: [ProjectCluster] = []) {
        self.size = size
        self.nodes = nodes
        self.edges = edges
        self.clusters = clusters
```

`clusters` defaults to `[]`, so `GraphView`'s existing `GraphLayout(size:nodes:edges:)` calls still compile.

- [ ] **Step 4: Widen the margin when the graph has project tasks**

The parameter keeps its external label `margin` and is renamed inside to `requestedMargin`, so the local `margin` below replaces it in the rest of the function without touching the lines that use it:

In `ios/Sources/ClaudioCore/GraphLayout.swift`, replace:

```swift
        margin: Double = 32
    ) throws -> GraphLayout {
        guard !graph.nodes.isEmpty else {
            return GraphLayout(size: GraphSize(width: 0, height: 0), nodes: [], edges: [])
        }
```

with:

```swift
        margin requestedMargin: Double = 32
    ) throws -> GraphLayout {
        guard !graph.nodes.isEmpty else {
            return GraphLayout(size: GraphSize(width: 0, height: 0), nodes: [], edges: [])
        }

        // Leave room above the top row for a cluster's padding and title band.
        let clustered = graph.nodes.contains { $0.task?.projectId != nil }
        let margin = clustered
            ? max(requestedMargin, clusterPadding + clusterTitleHeight + 8)
            : requestedMargin
```

- [ ] **Step 5: Compute the clusters**

In `ios/Sources/ClaudioCore/GraphLayout.swift`, replace:

```swift
        return GraphLayout(
            size: GraphSize(width: maxX, height: maxY),
            nodes: positionedNodes,
            edges: positionedEdges
        )
    }
```

with:

```swift
        let clusters = projectClusters(projects: graph.projects, nodes: positionedNodes)
        for cluster in clusters {
            maxX = max(maxX, cluster.frame.maxX + clusterPadding)
            maxY = max(maxY, cluster.frame.maxY + clusterPadding)
        }

        return GraphLayout(
            size: GraphSize(width: maxX, height: maxY),
            nodes: positionedNodes,
            edges: positionedEdges,
            clusters: clusters
        )
    }

    /// One cluster per project that has tasks on the graph, ordered by project id. SwiftDagre has
    /// no compound graphs, so a cluster is the bounding box of its task nodes, padded by
    /// clusterPadding, with a title band of clusterTitleHeight on top. Projects whose tasks
    /// interleave on the graph get overlapping clusters.
    static func projectClusters(projects: [Project], nodes: [PositionedNode]) -> [ProjectCluster] {
        var members: [Int64: [PositionedNode]] = [:]
        for positioned in nodes {
            guard let projectID = positioned.node.task?.projectId else { continue }
            members[projectID, default: []].append(positioned)
        }
        let uniqueProjects = Dictionary(
            projects.map { ($0.id, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
        return uniqueProjects.values.sorted { $0.id < $1.id }.compactMap { project in
            guard let mine = members[project.id],
                  let minX = mine.map(\.frame.minX).min(),
                  let minY = mine.map(\.frame.minY).min(),
                  let maxX = mine.map(\.frame.maxX).max(),
                  let maxY = mine.map(\.frame.maxY).max()
            else { return nil }
            let left = minX - clusterPadding
            let top = minY - clusterPadding - clusterTitleHeight
            let width = maxX + clusterPadding - left
            return ProjectCluster(
                project: project,
                frame: GraphRect(x: left, y: top, width: width, height: maxY + clusterPadding - top),
                titleFrame: GraphRect(x: left, y: top, width: width, height: clusterTitleHeight),
                memberKeys: mine.map(\.node.nodeKey).sorted()
            )
        }
    }
```

- [ ] **Step 6: Run the tests to see them pass**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test 2>&1 | tail -3
```

Expected: `Test run with 47 tests in 2 suites passed`. The existing layout tests pass unchanged: their graphs have no project tasks.

- [ ] **Step 7: Commit**

```bash
git add ios/Sources/ClaudioCore/GraphLayout.swift ios/Tests/ClaudioCoreTests/GraphLayoutTests.swift
git commit -m "iOS: lay out a cluster around each project's tasks

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: Queue and retry in APIClient and InboxStore

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift`, `ios/Sources/Claudio/InboxStore.swift`

The SwiftUI target has no test target; the logic it relies on (decoding, routes, grouping) is tested in Tasks 2 and 3. This task is checked by the build.

- [ ] **Step 1: Add the two calls to `APIClient`**

In `ios/Sources/Claudio/APIClient.swift`, replace:

```swift
    func orchestrate(app: String) async throws {
        var req = URLRequest(url: APIRoutes.orchestrate(baseURL, app: app))
        req.httpMethod = "POST"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }
```

with:

```swift
    func orchestrate(app: String) async throws {
        var req = URLRequest(url: APIRoutes.orchestrate(baseURL, app: app))
        req.httpMethod = "POST"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    func orchestrateJobs() async throws -> OrchestrateQueue {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.orchestrateJobs(baseURL))
        try check(response, data)
        return try JSON.decoder.decode(OrchestrateQueue.self, from: data)
    }

    /// Puts a failed job back in the queue. A 409 means the job is no longer failed (someone
    /// retried it first) and carries the job as it is now, so both answers return the job.
    func retryOrchestrateJob(_ id: Int64) async throws -> OrchestrateJob {
        var req = URLRequest(url: APIRoutes.retryOrchestrateJob(baseURL, id: id))
        req.httpMethod = "POST"
        let (data, response) = try await URLSession.shared.data(for: req)
        if (response as? HTTPURLResponse)?.statusCode != 409 {
            try check(response, data)
        }
        return try JSON.decoder.decode(OrchestrateJob.self, from: data)
    }
```

- [ ] **Step 2: Add the queue state to `InboxStore`**

In `ios/Sources/Claudio/InboxStore.swift`, replace:

```swift
    var activeApp: String?
    var connected = false
```

with:

```swift
    var activeApp: String?
    /// The orchestrator queue, loaded by OrchestratorQueueView; nil until its first load.
    var orchestrateQueue: OrchestrateQueue?
    var queueError: String?
    /// True while OrchestratorQueueView is on screen. Events refetch the queue only then.
    var queueVisible = false
    var connected = false
```

In `ios/Sources/Claudio/InboxStore.swift`, replace:

```swift
    @ObservationIgnored private var graphGen: [String: UInt64] = [:]
```

with:

```swift
    @ObservationIgnored private var graphGen: [String: UInt64] = [:]
    @ObservationIgnored private var queueSyncTask: Task<Void, Never>?
    @ObservationIgnored private var queueGen: UInt64 = 0
```

- [ ] **Step 3: Cancel the queue sync when `run()` ends**

In `ios/Sources/Claudio/InboxStore.swift`, replace:

```swift
        defer { appSyncTask?.cancel() }
```

with:

```swift
        defer {
            appSyncTask?.cancel()
            queueSyncTask?.cancel()
        }
```

- [ ] **Step 4: Refetch the queue on reconnect while it is on screen**

`loadOrchestrateQueue()` does not throw, so a server without the queue routes cannot fail `refresh()`:

In `ios/Sources/Claudio/InboxStore.swift`, replace:

```swift
        lastError = nil
        #if canImport(UIKit)
        PushManager.shared.syncBadge(open.count)
        #endif
    }
```

with:

```swift
        if queueVisible {
            await loadOrchestrateQueue()
        }
        lastError = nil
        #if canImport(UIKit)
        PushManager.shared.syncBadge(open.count)
        #endif
    }
```

- [ ] **Step 5: Refetch the queue on `orchestrate.*` and task events**

In `ios/Sources/Claudio/InboxStore.swift`, replace:

```swift
        if event.task != nil || event.dependency != nil || event.question != nil {
            scheduleAppSync()
        }
    }
```

with:

```swift
        if event.task != nil || event.dependency != nil || event.question != nil {
            scheduleAppSync()
        }
        // orchestrate.* events change the queue; a new task can join a queued job.
        if queueVisible, event.orchestrateJob != nil || event.task != nil {
            scheduleQueueSync()
        }
    }
```

- [ ] **Step 6: Add loading, retry and the debounced sync**

In `ios/Sources/Claudio/InboxStore.swift`, replace:

```swift
    func orchestrate(app: String) async throws {
        try await client.orchestrate(app: app)
    }
```

with:

```swift
    func orchestrate(app: String) async throws {
        try await client.orchestrate(app: app)
    }

    /// Fetches the orchestrator queue. Errors go to queueError, not lastError: a server without
    /// the queue routes must not break the rest of the app.
    func loadOrchestrateQueue() async {
        let gen = nextQueueGen()
        do {
            let queue = try await client.orchestrateJobs()
            guard gen == queueGen else { return }
            orchestrateQueue = queue
            queueError = nil
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            guard gen == queueGen else { return }
            queueError = error.localizedDescription
        }
    }

    func retryOrchestrateJob(_ id: Int64) async throws {
        _ = try await client.retryOrchestrateJob(id)
        await loadOrchestrateQueue()
    }

    private func scheduleQueueSync() {
        queueSyncTask?.cancel()
        queueSyncTask = Task { [weak self] in
            // Coalesce bursts (a pass that adds many tasks) into one fetch.
            try? await Task.sleep(for: .milliseconds(100))
            guard let self, !Task.isCancelled else { return }
            await self.loadOrchestrateQueue()
        }
    }

    private func nextQueueGen() -> UInt64 {
        queueGen &+= 1
        return queueGen
    }
```

- [ ] **Step 7: Build**

```bash
./ios/build.sh 2>&1 | tail -3
```

Expected: `Build complete!` and `Wrote to …/ios/xtool/Claudio.app`.

- [ ] **Step 8: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/InboxStore.swift
git commit -m "iOS: fetch the orchestrator queue and retry failed jobs

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 5: Draw project clusters and task kind badges

**Files:**
- Modify: `ios/Sources/Claudio/GraphNodeViews.swift`, `ios/Sources/Claudio/GraphView.swift`

- [ ] **Step 1: Add the project status color**

In `ios/Sources/Claudio/GraphNodeViews.swift`, replace:

```swift
func taskStatusLabel(_ status: String) -> String {
    status.replacingOccurrences(of: "_", with: " ")
}
```

with:

```swift
func taskStatusLabel(_ status: String) -> String {
    status.replacingOccurrences(of: "_", with: " ")
}

func projectStatusColor(_ status: String) -> Color {
    switch status {
    case "draft": return .gray
    case "active": return .indigo
    case "done": return .green
    default: return .secondary
    }
}
```

- [ ] **Step 2: Add `TaskKindBadge` and `ProjectClusterHeader`**

In `ios/Sources/Claudio/GraphNodeViews.swift`, replace:

```swift
struct TaskNodeCard: View {
```

with:

```swift
/// An icon for a plan, execute or deploy task. A plain task gets none, so the card's header
/// row keeps its room for the Approve button.
struct TaskKindBadge: View {
    var kind: TaskKind

    private var symbol: String? {
        switch kind {
        case .plan: return "doc.text"
        case .execute: return "hammer"
        case .deploy: return "shippingbox"
        case .task: return nil
        }
    }

    var body: some View {
        if let symbol {
            Image(systemName: symbol)
                .font(.caption2.weight(.semibold))
                .foregroundStyle(.purple)
                .padding(.horizontal, 5)
                .padding(.vertical, 2)
                .background(Color.purple.opacity(0.16), in: Capsule())
                .accessibilityLabel("\(kind.rawValue) task")
        }
    }
}

/// The title band of a project cluster on the graph: its title and status.
struct ProjectClusterHeader: View {
    var project: Project

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: "square.stack.3d.up")
                .font(.caption)
                .foregroundStyle(.secondary)
            Text(project.title.isEmpty ? "Project #\(project.id)" : project.title)
                .font(.caption.weight(.semibold))
                .lineLimit(1)
                .truncationMode(.tail)
            StatusPill(text: project.status, color: projectStatusColor(project.status))
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 10)
    }
}

struct TaskNodeCard: View {
```

- [ ] **Step 3: Show the badge on task cards**

In `ios/Sources/Claudio/GraphNodeViews.swift`, replace:

```swift
                StatusPill(text: taskStatusLabel(task.displayStatus), color: statusColor)
```

with:

```swift
                StatusPill(text: taskStatusLabel(task.displayStatus), color: statusColor)

                TaskKindBadge(kind: task.taskKind)
```

- [ ] **Step 4: Paint the clusters under the edges**

In `ios/Sources/Claudio/GraphView.swift`, replace:

```swift
                Canvas { context, _ in
                    drawEdges(in: &context, edges: currentLayout.edges)
                }
```

with:

```swift
                Canvas { context, _ in
                    drawClusters(in: &context, clusters: currentLayout.clusters)
                    drawEdges(in: &context, edges: currentLayout.edges)
                }
```

In `ios/Sources/Claudio/GraphView.swift`, replace:

```swift
    private func drawEdges(in context: inout GraphicsContext, edges: [PositionedEdge]) {
```

with:

```swift
    private func drawClusters(in context: inout GraphicsContext, clusters: [ProjectCluster]) {
        for cluster in clusters {
            let f = cluster.frame
            let shape = Path(
                roundedRect: CGRect(x: f.x, y: f.y, width: f.width, height: f.height),
                cornerRadius: 16,
                style: .continuous
            )
            let color = projectStatusColor(cluster.project.status)
            context.fill(shape, with: .color(color.opacity(0.06)))
            context.stroke(shape, with: .color(color.opacity(0.45)), style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
        }
    }

    private func drawEdges(in context: inout GraphicsContext, edges: [PositionedEdge]) {
```

- [ ] **Step 5: Put each cluster's header in its title band**

The headers sit between the canvas and the node cards and ignore touches, so edge taps on the canvas and node taps keep working:

In `ios/Sources/Claudio/GraphView.swift`, replace:

```swift
                ForEach(currentLayout.nodes) { positionedNode in
```

with:

```swift
                ForEach(currentLayout.clusters) { cluster in
                    ProjectClusterHeader(project: cluster.project)
                        .frame(
                            width: CGFloat(cluster.titleFrame.width),
                            height: CGFloat(cluster.titleFrame.height)
                        )
                        .position(
                            x: CGFloat(cluster.titleFrame.midX),
                            y: CGFloat(cluster.titleFrame.midY)
                        )
                        .allowsHitTesting(false)
                }

                ForEach(currentLayout.nodes) { positionedNode in
```

- [ ] **Step 6: Build**

```bash
./ios/build.sh 2>&1 | tail -3
```

Expected: `Build complete!`.

- [ ] **Step 7: Commit**

```bash
git add ios/Sources/Claudio/GraphNodeViews.swift ios/Sources/Claudio/GraphView.swift
git commit -m "iOS: draw each project as a cluster and badge task kinds

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 6: The orchestrator queue screen

**Files:**
- Create: `ios/Sources/Claudio/OrchestratorQueueView.swift`
- Modify: `ios/Sources/Claudio/AppsView.swift`

- [ ] **Step 1: Create the view**

Create `ios/Sources/Claudio/OrchestratorQueueView.swift`:

```swift
import SwiftUI
import ClaudioCore

/// The orchestrator queue across every app: the pass that runs, the ones that wait, the ones
/// that failed (with Retry), and those done in the last day. Opened from the Apps tab.
struct OrchestratorQueueView: View {
    @Environment(InboxStore.self) private var store
    @State private var retrying: Set<Int64> = []
    @State private var errorAlert: String?

    private static let order: [OrchestrateJobStatus] = [.running, .queued, .failed, .done]

    var body: some View {
        List {
            if let queue = store.orchestrateQueue {
                Section {
                    AgentLoadRow(load: queue.load)
                }
                ForEach(Self.order, id: \.self) { status in
                    let jobs = queue.jobs(status)
                    if !jobs.isEmpty {
                        Section(sectionTitle(status)) {
                            ForEach(jobs) { job in
                                OrchestrateJobRow(job: job, retrying: retrying.contains(job.id)) {
                                    Task { await retry(job.id) }
                                }
                            }
                        }
                    }
                }
            }
        }
        .overlay {
            if let queue = store.orchestrateQueue {
                if queue.jobs.isEmpty {
                    ContentUnavailableView(
                        "Queue is empty",
                        systemImage: "sparkles",
                        description: Text("Orchestrator passes for new tasks and approved specs show up here.")
                    )
                }
            } else if let error = store.queueError {
                ContentUnavailableView(
                    "Queue unavailable",
                    systemImage: "exclamationmark.triangle",
                    description: Text(error)
                )
            } else {
                ProgressView()
            }
        }
        .navigationTitle("Orchestrator")
        .refreshable {
            await store.loadOrchestrateQueue()
        }
        .task {
            store.queueVisible = true
            await store.loadOrchestrateQueue()
        }
        .onDisappear {
            store.queueVisible = false
        }
        .alert(
            "Retry failed",
            isPresented: Binding(
                get: { errorAlert != nil },
                set: { if !$0 { errorAlert = nil } }
            )
        ) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(errorAlert ?? "")
        }
    }

    private func sectionTitle(_ status: OrchestrateJobStatus) -> String {
        switch status {
        case .running: return "Running"
        case .queued: return "Waiting"
        case .failed: return "Failed"
        case .done: return "Done in the last day"
        }
    }

    private func retry(_ id: Int64) async {
        retrying.insert(id)
        defer { retrying.remove(id) }
        do {
            try await store.retryOrchestrateJob(id)
        } catch {
            errorAlert = error.localizedDescription
        }
    }
}

func orchestrateStatusColor(_ status: OrchestrateJobStatus) -> Color {
    switch status {
    case .queued: return .blue
    case .running: return .indigo
    case .done: return .green
    case .failed: return .red
    }
}

private struct AgentLoadRow: View {
    var load: AgentLoad

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            LabeledContent("Agents running") {
                Text("\(load.used) of \(load.max)")
                    .monospacedDigit()
            }
            if load.orchestrating {
                Text("One of them is the orchestrator.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }
}

private struct OrchestrateJobRow: View {
    var job: OrchestrateJob
    var retrying: Bool
    var onRetry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text(job.app)
                    .font(.headline)
                StatusPill(text: job.status, color: orchestrateStatusColor(job.jobStatus))
                Spacer(minLength: 4)
                Text("#\(job.id)")
                    .font(.caption2.monospaced())
                    .foregroundStyle(.secondary)
            }
            Text(job.displayTitle)
                .font(.subheadline)
                .lineLimit(2)
            Text(detail)
                .font(.caption)
                .foregroundStyle(.secondary)
            if let error = job.error, !error.isEmpty {
                Text(error)
                    .font(.caption)
                    .foregroundStyle(.red)
                    .lineLimit(3)
                    .textSelection(.enabled)
            }
            if job.canRetry {
                Button(retrying ? "Retrying…" : "Retry", action: onRetry)
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(retrying)
            }
        }
        .padding(.vertical, 2)
    }

    private var detail: String {
        switch job.jobStatus {
        case .queued:
            return "Queued \(relative(job.createdAt))"
        case .running:
            let who = job.claimedBy.map { " by \($0)" } ?? ""
            return "Claimed\(who) \(relative(job.claimedAt ?? job.createdAt))"
        case .done, .failed:
            return "Finished \(relative(job.finishedAt ?? job.createdAt))"
        }
    }

    private func relative(_ date: Date) -> String {
        date.formatted(.relative(presentation: .named))
    }
}
```

Sections come in this order: Running, Waiting, Failed, Done in the last day; empty ones are hidden. `queueVisible` is set in `.task` and cleared in `.onDisappear`, so events refetch the queue only while the screen is open.

- [ ] **Step 2: Link it from the Apps tab**

In `ios/Sources/Claudio/AppsView.swift`, replace:

```swift
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    showingAddTask = true
                } label: {
                    Label("Add Task", systemImage: "plus")
                }
            }
        }
```

with:

```swift
        .toolbar {
            ToolbarItem(placement: .navigation) {
                NavigationLink {
                    OrchestratorQueueView()
                } label: {
                    Label("Orchestrator Queue", systemImage: "list.bullet.rectangle")
                }
            }
            ToolbarItem(placement: .primaryAction) {
                Button {
                    showingAddTask = true
                } label: {
                    Label("Add Task", systemImage: "plus")
                }
            }
        }
```

`.navigation` puts the button on the leading side of the Apps tab's navigation bar. The link uses a destination closure, so it does not collide with `AppsView`'s `navigationDestination(for: String.self)` for app graphs.

- [ ] **Step 3: Build**

```bash
./ios/build.sh 2>&1 | tail -3
```

Expected: `Build complete!`.

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/OrchestratorQueueView.swift ios/Sources/Claudio/AppsView.swift
git commit -m "iOS: show the orchestrator queue, with Retry on failed passes

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 7: Roadmap and final check

**Files:**
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Check plan 8 off in the M8 section**

In `docs/ROADMAP.md`, insert this line right after the line that starts with `- [x] **Plan 7, task notifications:**` (if plan 5's line has landed since, the order of the checked lines does not matter):

```markdown
- [x] **Plan 8, projects and the orchestrator queue in the app:** `docs/superpowers/plans/2026-12-21-m8-ios-projects-queue.md`. The graph draws each project as a cluster around its tasks (a padded bounding box, since SwiftDagre has no compound graphs) with its title and status, task cards show a plan/execute/deploy badge, and the Apps tab's toolbar opens the orchestrator queue (running, waiting, failed with Retry, done in the last day, and the agent load). Push deep links to tasks and projects are still not acted on.
```

- [ ] **Step 2: Run both checks**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test 2>&1 | tail -3
```

Expected: `Test run with 47 tests in 2 suites passed` (more if `main` gained tests).

```bash
./ios/build.sh 2>&1 | tail -3
```

Expected: `Build complete!` and `Wrote to …/ios/xtool/Claudio.app`.

- [ ] **Step 3: Optional live check against the server**

Only once plan 5 is merged and running on the macmini (`http://192.168.1.1:4610`). This reads, it changes nothing:

```bash
curl -fsS http://192.168.1.1:4610/api/orchestrate/jobs | jq '{jobs: (.jobs | length), load}'
```

Expected: an object with `jobs` and `load` keys. A 404 means plan 5's server is not running yet; the app's queue screen will show "Queue unavailable" until it is, and nothing else in the app is affected.

- [ ] **Step 4: Commit**

```bash
git add docs/ROADMAP.md
git commit -m "Record the app's project clusters and queue view in the roadmap

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

Do not run `./deploy` or `deploy-ios`: the change ships with M8's deploy task.
