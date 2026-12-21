# Dark Factory Task Queue — M7 (Native SwiftUI Dependency Graph UI) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the native SwiftUI dependency graph UI (iOS + macOS) inside the Claudio app using `lukilabs/dagre-swift` (`SwiftDagre`) in `ClaudioCore` and a custom pan/zoom SwiftUI `Canvas` + interactive task/question cards in `Claudio`.

**Architecture:**
- **`ClaudioCore` (`ios/Sources/ClaudioCore/`)**: Pure Foundation + `SwiftDagre` (zero UIKit/SwiftUI imports so `CLAUDIO_CORE_ONLY=1 swift test` passes on Linux). Adds Codable models (`ClaudioTask` — avoiding `Swift.Task` shadowing, `TaskDependency`, `GraphNode`, `GraphEdge`, `ProjectSummary`, `ProjectGraph`, request DTOs), upgrades `ServerEvent` so `question` is optional alongside `task`/`dependency`, and adds `GraphLayout` wrapping `SwiftDagreLayout.layout` with `.topBottom` / `.leftRight` directions, deterministic node frames, routed edge polylines, edge-satisfaction state, and point-to-edge hit testing.
- **`Claudio` (`ios/Sources/Claudio/`)**: Extends `APIClient` and `InboxStore` for project/graph/task/dependency/orchestrate endpoints and WebSocket `task.*` / `dependency.*` events. Adds a **Projects** tab in `InboxView` opening `ProjectsView` → `GraphView` (pannable & pinch-to-zoom `Canvas` with solid/dashed + blocking/satisfied bezier arrowheads, real SwiftUI task/question cards with quick Approve, edge tap popover with rationale & Remove, task inspector sheet with edit/Approve/Mark Done/Cancel and phone-friendly "Depends on…" tap-to-connect mode, and inline `QuestionDetailView` for answering open questions).

**Tech Stack:** Swift 6.0, Swift Testing, `lukilabs/dagre-swift` (`SwiftDagre` `>= 0.1.0`), SwiftUI (`@Observable`, `Canvas`, `MagnifyGesture`, `DragGesture`), `xtool` (`ios/build.sh`), XcodeGen (`ios/project.yml`).

**Spec:** `docs/superpowers/specs/2026-12-20-task-queue-dependency-graph-design.md` (approved 2026-12-20).
**Scope:** Milestone M7 only, decomposed into 8 tasks (≤35% context window each) across 5 waves.

---

## Execution DAG (Waves & Dependencies)

| Wave | Task ID | Seam | Est. Ctx | Depends On |
|---|---|---|---|---|
| 1 | Task 1 (`core-graph-models`) | `ClaudioCore` task/graph models & `ServerEvent` upgrade | ~25% | — |
| 1 | Task 2 (`package-dagre`) | Add `lukilabs/dagre-swift` (`SwiftDagre`) to `ios/Package.swift` | ~15% | — |
| 2 | Task 3 (`core-graph-layout`) | `GraphLayout` (`SwiftDagre` wrapper, edge satisfaction, hit-test) + Linux tests | ~30% | `core-graph-models`, `package-dagre` |
| 2 | Task 4 (`api-client-graph`) | Extend `APIClient` with projects/graph/tasks/deps/orchestrate endpoints | ~20% | `core-graph-models` |
| 3 | Task 5 (`project-store`) | Extend `InboxStore` with project/graph state & WebSocket `task.*`/`dependency.*` sync | ~25% | `api-client-graph` |
| 3 | Task 6 (`graph-cards-and-sheets`) | `GraphNodeViews`, `TaskInspectorSheet`, `AddTaskSheet`, `EdgePopover` | ~35% | `core-graph-layout`, `project-store` |
| 4 | Task 7 (`projects-and-graph-view`) | `ProjectsView`, `GraphView` (pan/zoom `Canvas` + tap-to-connect), wire **Projects** tab in `InboxView` | ~35% | `graph-cards-and-sheets` |
| 5 | Task 8 (`final-verify`) | Linux `swift test`, `ios/build.sh` (`xtool`), optional `immunemac` Xcode build, update `docs/ROADMAP.md` | ~15% | `projects-and-graph-view` |

---

## File Map

| Path | Responsibility |
|---|---|
| `ios/Package.swift` | Add `.package(url: "https://github.com/lukilabs/dagre-swift", from: "0.1.0")` and link `SwiftDagre` into `ClaudioCore` |
| `ios/Sources/ClaudioCore/Models.swift` | Add `taskId: Int64?` on `Question`; make `ServerEvent.question` optional and add `task: ClaudioTask?`, `dependency: TaskDependency?` |
| `ios/Sources/ClaudioCore/GraphModels.swift` | `ClaudioTask`, `TaskDependency`, `GraphNode`, `GraphEdge`, `ProjectSummary`, `ProjectGraph`, and request/response DTOs |
| `ios/Sources/ClaudioCore/GraphLayout.swift` | Pure-Foundation `GraphPoint`/`GraphSize`/`GraphRect`, `GraphDirection`, `GraphLayout.compute(...)` via `SwiftDagre`, edge satisfaction & hit-test helpers |
| `ios/Tests/ClaudioCoreTests/GraphModelsTests.swift` | JSON decode/encode tests for `ProjectGraph`, `ClaudioTask`, `ProjectSummary`, and `ServerEvent` variants |
| `ios/Tests/ClaudioCoreTests/GraphLayoutTests.swift` | Deterministic `SwiftDagre` layout tests (`.topBottom` vs `.leftRight`, multi-question + task edges, edge satisfaction, hit-test) |
| `ios/Sources/Claudio/APIClient.swift` | HTTP methods for projects, graph, create/update/complete task, add/delete dependency, orchestrate |
| `ios/Sources/Claudio/InboxStore.swift` | Hold `projects: [ProjectSummary]` and `graphs: [String: ProjectGraph]`, handle optional `event.question` + `task.*`/`dependency.*` events, expose mutation helpers |
| `ios/Sources/Claudio/GraphNodeViews.swift` | `TaskNodeCard` (status pill, waiting badge, quick Approve button on `draft`), `QuestionNodeCard` (`open`/`answered` pill, tap to answer) |
| `ios/Sources/Claudio/GraphSheets.swift` | `TaskInspectorSheet` (edit title/prompt, status actions: Approve / Mark Done / Cancel / Mark Resolved, incoming deps list, "Depends on…" trigger), `AddTaskSheet`, `EdgeDetailSheet` |
| `ios/Sources/Claudio/ProjectsView.swift` | Projects list with status pills (`draft`, `queued`, `running`, `waiting`, `review`, `open Qs`) and `+` quick-add |
| `ios/Sources/Claudio/GraphView.swift` | Pannable & pinch-to-zoom graph canvas (`Canvas` bezier edges + arrowheads, solid vs dashed, blocking vs satisfied), tap-to-connect banner/mode, inline `QuestionDetailView`, toolbar (`+`, sparkle orchestrate, TB/LR toggle, fit) |
| `ios/Sources/Claudio/InboxView.swift` | Add **Projects** tab to `TabView` |

All Swift test commands on Linux run from `/home/grillermo/c/claudio/ios` after `source ~/.local/share/swiftly/env.sh`.

---

### Task 1 (`core-graph-models`, Wave 1): Add `ClaudioCore` task/graph models & upgrade `ServerEvent` (TDD)

**Depends on:** none · **Est. context:** ~25%
**Files:**
- Modify: `ios/Sources/ClaudioCore/Models.swift`
- Create: `ios/Sources/ClaudioCore/GraphModels.swift`
- Create: `ios/Tests/ClaudioCoreTests/GraphModelsTests.swift`

- [ ] **Step 1: Write failing model tests in `ios/Tests/ClaudioCoreTests/GraphModelsTests.swift`**

```swift
import Foundation
import Testing
import ClaudioCore

@Test func decodesProjectGraphWithTasksQuestionsAndEdges() throws {
    let json = """
    {
      "project": "claudio",
      "nodes": [
        {
          "kind": "task",
          "id": 10,
          "task": {
            "id": 10, "project": "claudio", "title": "Build API", "prompt": "Add routes",
            "status": "running", "waiting_for_answer": true, "orchestrator_needed": false,
            "runner_machine": "pc", "branch": "claudio/task-10", "tmux_session": "claude-10",
            "created_at": "2026-12-20T12:00:00Z"
          }
        },
        {
          "kind": "question",
          "id": 4,
          "question": {
            "id": 4, "session_id": "s1", "task_id": 10, "machine": "pc", "cwd": "/home/u/c/claudio",
            "project": "claudio", "question": "Light or dark?", "header": "Theme",
            "options": [{"label": "Dark"}], "multi_select": false, "summary": "",
            "attention": "silent", "status": "open", "stale": false,
            "created_at": "2026-12-20T12:01:00Z"
          }
        }
      ],
      "edges": [
        {"id": 0, "from_kind": "task", "from_id": 10, "to_kind": "question", "to_id": 4, "source": "asked_by"},
        {"id": 7, "from_kind": "question", "from_id": 4, "to_kind": "task", "to_id": 11, "source": "orchestrator", "reason": "Needs theme choice"}
      ]
    }
    """
    let g = try JSON.decoder.decode(ProjectGraph.self, from: Data(json.utf8))
    #expect(g.project == "claudio")
    #expect(g.nodes.count == 2)
    #expect(g.nodes[0].nodeKey == "task:10")
    #expect(g.nodes[0].task?.waitingForAnswer == true)
    #expect(g.nodes[1].nodeKey == "question:4")
    #expect(g.nodes[1].question?.taskId == 10)
    #expect(g.edges.count == 2)
    #expect(g.edges[1].reason == "Needs theme choice")
}

@Test func decodesServerEventForTaskAndDependencyWithoutQuestion() throws {
    let taskEventJSON = """
    {"type":"task.updated","task":{"id":2,"project":"claudio","title":"T2","prompt":"go","status":"queued","waiting_for_answer":false,"orchestrator_needed":false,"created_at":"2026-12-20T12:00:00Z"}}
    """
    let e1 = try JSON.decoder.decode(ServerEvent.self, from: Data(taskEventJSON.utf8))
    #expect(e1.type == "task.updated")
    #expect(e1.question == nil)
    #expect(e1.task?.id == 2)

    let depEventJSON = """
    {"type":"dependency.deleted","dependency":{"id":9,"task_id":2,"dep_kind":"task","dep_id":1,"source":"user","reason":"order","created_at":"2026-12-20T12:00:00Z"}}
    """
    let e2 = try JSON.decoder.decode(ServerEvent.self, from: Data(depEventJSON.utf8))
    #expect(e2.type == "dependency.deleted")
    #expect(e2.dependency?.id == 9)
}

@Test func decodesProjectSummary() throws {
    let json = """
    {"project":"claudio","draft":2,"queued":1,"running":1,"waiting_for_answer":1,"needs_review":0,"open_questions":3}
    """
    let p = try JSON.decoder.decode(ProjectSummary.self, from: Data(json.utf8))
    #expect(p.id == "claudio")
    #expect(p.draft == 2 && p.openQuestions == 3 && p.waitingForAnswer == 1)
}
```

- [ ] **Step 2: Run test to verify failure**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter GraphModelsTests
```

Expected: compile errors (`ProjectGraph`, `ProjectSummary` not found).

- [ ] **Step 3: Update `ios/Sources/ClaudioCore/Models.swift`**

Add `public var taskId: Int64?` to `Question` (with default `nil` in `init` so existing call sites don't break), and update `ServerEvent`:

```swift
public struct Question: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var sessionId: String
    public var taskId: Int64?
    // ... existing fields unchanged ...

    public init(id: Int64, sessionId: String, taskId: Int64? = nil, machine: String, cwd: String, project: String,
                question: String, header: String, options: [Option], multiSelect: Bool, summary: String,
                attention: String, status: String, stale: Bool, answer: Answer?, createdAt: Date, answeredAt: Date?) {
        self.id = id; self.sessionId = sessionId; self.taskId = taskId; self.machine = machine; self.cwd = cwd
        self.project = project; self.question = question; self.header = header; self.options = options
        self.multiSelect = multiSelect; self.summary = summary; self.attention = attention; self.status = status
        self.stale = stale; self.answer = answer; self.createdAt = createdAt; self.answeredAt = answeredAt
    }
```

```swift
public struct ServerEvent: Codable, Sendable {
    public var type: String
    public var question: Question?
    public var task: ClaudioTask?
    public var dependency: TaskDependency?

    public init(type: String, question: Question? = nil, task: ClaudioTask? = nil, dependency: TaskDependency? = nil) {
        self.type = type
        self.question = question
        self.task = task
        self.dependency = dependency
    }
}
```

- [ ] **Step 4: Create `ios/Sources/ClaudioCore/GraphModels.swift`**

```swift
import Foundation

/// Mirrors claudio-server's Task JSON (named ClaudioTask to avoid shadowing Swift.Task).
public struct ClaudioTask: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var project: String
    public var title: String
    public var prompt: String
    public var status: String
    public var waitingForAnswer: Bool
    public var orchestratorNeeded: Bool
    public var orchestratorError: String?
    public var runnerMachine: String?
    public var worktreePath: String?
    public var branch: String?
    public var tmuxSession: String?
    public var summary: String?
    public var error: String?
    public var createdAt: Date
    public var startedAt: Date?
    public var completedAt: Date?

    public init(
        id: Int64, project: String, title: String, prompt: String, status: String,
        waitingForAnswer: Bool = false, orchestratorNeeded: Bool = false,
        orchestratorError: String? = nil, runnerMachine: String? = nil,
        worktreePath: String? = nil, branch: String? = nil, tmuxSession: String? = nil,
        summary: String? = nil, error: String? = nil,
        createdAt: Date = .now, startedAt: Date? = nil, completedAt: Date? = nil
    ) {
        self.id = id; self.project = project; self.title = title; self.prompt = prompt
        self.status = status; self.waitingForAnswer = waitingForAnswer
        self.orchestratorNeeded = orchestratorNeeded; self.orchestratorError = orchestratorError
        self.runnerMachine = runnerMachine; self.worktreePath = worktreePath
        self.branch = branch; self.tmuxSession = tmuxSession
        self.summary = summary; self.error = error
        self.createdAt = createdAt; self.startedAt = startedAt; self.completedAt = completedAt
    }

    public var displayStatus: String {
        if status == "running" && waitingForAnswer { return "waiting" }
        return status
    }
}

public struct TaskDependency: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var taskId: Int64
    public var depKind: String // "task" or "question"
    public var depId: Int64
    public var source: String  // "orchestrator" or "user"
    public var reason: String?
    public var createdAt: Date

    public init(id: Int64, taskId: Int64, depKind: String, depId: Int64, source: String, reason: String? = nil, createdAt: Date = .now) {
        self.id = id; self.taskId = taskId; self.depKind = depKind; self.depId = depId
        self.source = source; self.reason = reason; self.createdAt = createdAt
    }
}

public struct GraphNode: Codable, Identifiable, Hashable, Sendable {
    public var kind: String // "task" or "question"
    public var id: Int64
    public var task: ClaudioTask?
    public var question: Question?

    public var nodeKey: String { "\(kind):\(id)" }

    public init(kind: String, id: Int64, task: ClaudioTask? = nil, question: Question? = nil) {
        self.kind = kind; self.id = id; self.task = task; self.question = question
    }
}

public struct GraphEdge: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64?
    public var fromKind: String
    public var fromId: Int64
    public var toKind: String
    public var toId: Int64
    public var source: String // "orchestrator", "user", or "asked_by"
    public var reason: String?

    public var fromKey: String { "\(fromKind):\(fromId)" }
    public var toKey: String { "\(toKind):\(toId)" }
    public var edgeKey: String { "\(fromKey)->\(toKey)#\(id ?? 0)" }
    public var isOrchestrator: Bool { source == "orchestrator" }
    public var isAskedBy: Bool { source == "asked_by" }

    public init(id: Int64? = nil, fromKind: String, fromId: Int64, toKind: String, toId: Int64, source: String, reason: String? = nil) {
        self.id = id; self.fromKind = fromKind; self.fromId = fromId
        self.toKind = toKind; self.toId = toId; self.source = source; self.reason = reason
    }
}

public struct ProjectSummary: Codable, Identifiable, Hashable, Sendable {
    public var project: String
    public var draft: Int
    public var queued: Int
    public var running: Int
    public var waitingForAnswer: Int
    public var needsReview: Int
    public var openQuestions: Int

    public var id: String { project }

    public init(project: String, draft: Int = 0, queued: Int = 0, running: Int = 0,
                waitingForAnswer: Int = 0, needsReview: Int = 0, openQuestions: Int = 0) {
        self.project = project; self.draft = draft; self.queued = queued
        self.running = running; self.waitingForAnswer = waitingForAnswer
        self.needsReview = needsReview; self.openQuestions = openQuestions
    }
}

public struct ProjectGraph: Codable, Hashable, Sendable {
    public var project: String
    public var nodes: [GraphNode]
    public var edges: [GraphEdge]

    public init(project: String, nodes: [GraphNode] = [], edges: [GraphEdge] = []) {
        self.project = project; self.nodes = nodes; self.edges = edges
    }
}

public struct CreateTaskRequest: Codable, Sendable {
    public var project: String
    public var title: String?
    public var prompt: String

    public init(project: String, title: String? = nil, prompt: String) {
        self.project = project; self.title = title; self.prompt = prompt
    }
}

public struct UpdateTaskRequest: Codable, Sendable {
    public var title: String?
    public var prompt: String?
    public var status: String?

    public init(title: String? = nil, prompt: String? = nil, status: String? = nil) {
        self.title = title; self.prompt = prompt; self.status = status
    }
}

public struct AddDependencyRequest: Codable, Sendable {
    public var depKind: String
    public var depId: Int64
    public var source: String?
    public var reason: String?

    public init(depKind: String, depId: Int64, source: String? = "user", reason: String? = nil) {
        self.depKind = depKind; self.depId = depId; self.source = source; self.reason = reason
    }
}

public struct CompleteTaskRequest: Codable, Sendable {
    public var summary: String?
    public init(summary: String? = nil) { self.summary = summary }
}
```

- [ ] **Step 5: Run tests and commit**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
git add ios/Sources/ClaudioCore/Models.swift ios/Sources/ClaudioCore/GraphModels.swift ios/Tests/ClaudioCoreTests/GraphModelsTests.swift
git commit -m "Add ClaudioCore task/graph models and upgrade ServerEvent"
```

---

### Task 2 (`package-dagre`, Wave 1): Add `lukilabs/dagre-swift` (`SwiftDagre`) to `ios/Package.swift`

**Depends on:** none · **Est. context:** ~15%
**Files:**
- Modify: `ios/Package.swift`

- [ ] **Step 1: Add `dagre-swift` dependency in `ios/Package.swift`**

```swift
// swift-tools-version: 6.0
// Claudio's iOS app as a Swift package, built on the PC with xtool (see ios/README.md).
// ClaudioCore is plain Foundation + SwiftDagre (models, answer rules, DAG layout). Its tests run anywhere:
// on Linux, `CLAUDIO_CORE_ONLY=1 swift test` leaves out the SwiftUI target.
import PackageDescription

let coreOnly = Context.environment["CLAUDIO_CORE_ONLY"] != nil

var products: [Product] = []
var targets: [Target] = [
    .target(
        name: "ClaudioCore",
        dependencies: [
            .product(name: "SwiftDagre", package: "dagre-swift")
        ]
    ),
    .testTarget(name: "ClaudioCoreTests", dependencies: ["ClaudioCore"]),
]
if !coreOnly {
    products.append(.library(name: "Claudio", targets: ["Claudio"]))
    targets.append(.target(name: "Claudio", dependencies: ["ClaudioCore"]))
}

let package = Package(
    name: "Claudio",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: products,
    dependencies: [
        .package(url: "https://github.com/lukilabs/dagre-swift", from: "0.1.0"),
    ],
    targets: targets
)
```

- [ ] **Step 2: Resolve dependencies and verify `CLAUDIO_CORE_ONLY=1 swift test` on Linux**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: SwiftPM fetches `dagre-swift` `0.1.0`, compiles `SwiftDagre` + `ClaudioCore`, and all existing tests pass.

- [ ] **Step 3: Commit**

```bash
git add ios/Package.swift ios/Package.resolved
git commit -m "Add SwiftDagre (lukilabs/dagre-swift) dependency to ClaudioCore"
```

---

### Task 3 (`core-graph-layout`, Wave 2): `GraphLayout` wrapper around `SwiftDagre` (TDD)

**Depends on:** Task 1 (`core-graph-models`), Task 2 (`package-dagre`) · **Est. context:** ~30%
**Files:**
- Create: `ios/Sources/ClaudioCore/GraphLayout.swift`
- Create: `ios/Tests/ClaudioCoreTests/GraphLayoutTests.swift`

- [ ] **Step 1: Write failing layout tests in `ios/Tests/ClaudioCoreTests/GraphLayoutTests.swift`**

```swift
import Foundation
import Testing
import ClaudioCore

private func sampleGraph() -> ProjectGraph {
    let t1 = ClaudioTask(id: 1, project: "claudio", title: "Backend", prompt: "API", status: "done")
    let t2 = ClaudioTask(id: 2, project: "claudio", title: "Frontend", prompt: "UI", status: "queued")
    let q1 = Question(id: 5, sessionId: "s1", machine: "pc", cwd: "/c/claudio", project: "claudio",
                      question: "Dark mode?", header: "Theme", options: [], multiSelect: false,
                      summary: "", attention: "silent", status: "open", stale: false,
                      answer: nil, createdAt: .now, answeredAt: nil)
    return ProjectGraph(
        project: "claudio",
        nodes: [
            GraphNode(kind: "task", id: 1, task: t1),
            GraphNode(kind: "task", id: 2, task: t2),
            GraphNode(kind: "question", id: 5, question: q1),
        ],
        edges: [
            GraphEdge(id: 10, fromKind: "task", fromId: 1, toKind: "task", toId: 2, source: "user", reason: "UI uses API"),
            GraphEdge(id: 11, fromKind: "question", fromId: 5, toKind: "task", toId: 2, source: "orchestrator", reason: "Needs theme"),
        ]
    )
}

@Test func topBottomLayoutPlacesUpstreamAboveDownstream() throws {
    let layout = try GraphLayout.compute(for: sampleGraph(), direction: .topBottom)
    let n1 = try #require(layout.node(forKey: "task:1"))
    let n2 = try #require(layout.node(forKey: "task:2"))
    let q5 = try #require(layout.node(forKey: "question:5"))
    #expect(n1.center.y < n2.center.y)
    #expect(q5.center.y < n2.center.y)
    #expect(layout.size.width > 0 && layout.size.height > 0)
    #expect(layout.edges.count == 2)
    #expect(layout.edges.allSatisfy { $0.points.count >= 2 })
}

@Test func leftRightLayoutPlacesUpstreamLeftOfDownstream() throws {
    let layout = try GraphLayout.compute(for: sampleGraph(), direction: .leftRight)
    let n1 = try #require(layout.node(forKey: "task:1"))
    let n2 = try #require(layout.node(forKey: "task:2"))
    #expect(n1.center.x < n2.center.x)
}

@Test func computesEdgeSatisfactionAndHitTestsEdge() throws {
    let layout = try GraphLayout.compute(for: sampleGraph(), direction: .topBottom)
    let eTask = try #require(layout.edges.first { $0.edge.id == 10 })
    let eQuestion = try #require(layout.edges.first { $0.edge.id == 11 })
    #expect(eTask.satisfied == true)      // task 1 is "done"
    #expect(eQuestion.satisfied == false) // question 5 is "open"

    // Midpoint of first segment of eTask must hit eTask within tolerance.
    let mid = GraphPoint(
        x: (eTask.points[0].x + eTask.points[1].x) / 2,
        y: (eTask.points[0].y + eTask.points[1].y) / 2
    )
    let hit = layout.edge(near: mid, maxDistance: 12)
    #expect(hit?.edge.id == 10)
}

@Test func emptyGraphProducesEmptyLayout() throws {
    let layout = try GraphLayout.compute(for: ProjectGraph(project: "empty"))
    #expect(layout.nodes.isEmpty && layout.edges.isEmpty)
}
```

- [ ] **Step 2: Run test to verify failure**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test --filter GraphLayoutTests
```

Expected: compile error (`GraphLayout` not found).

- [ ] **Step 3: Implement `ios/Sources/ClaudioCore/GraphLayout.swift`**

```swift
import Foundation
import SwiftDagre

public struct GraphPoint: Hashable, Sendable {
    public var x: Double
    public var y: Double
    public init(x: Double, y: Double) { self.x = x; self.y = y }
}

public struct GraphSize: Hashable, Sendable {
    public var width: Double
    public var height: Double
    public init(width: Double, height: Double) { self.width = width; self.height = height }
}

public struct GraphRect: Hashable, Sendable {
    public var x: Double
    public var y: Double
    public var width: Double
    public var height: Double

    public var center: GraphPoint { GraphPoint(x: x + width / 2, y: y + height / 2) }
    public init(x: Double, y: Double, width: Double, height: Double) {
        self.x = x; self.y = y; self.width = width; self.height = height
    }
}

public enum GraphDirection: String, CaseIterable, Sendable {
    case topBottom = "TB"
    case leftRight = "LR"
}

public struct PositionedNode: Identifiable, Hashable, Sendable {
    public var node: GraphNode
    public var frame: GraphRect
    public var id: String { node.nodeKey }
    public var center: GraphPoint { frame.center }

    public init(node: GraphNode, frame: GraphRect) {
        self.node = node
        self.frame = frame
    }
}

public struct PositionedEdge: Identifiable, Hashable, Sendable {
    public var edge: GraphEdge
    public var points: [GraphPoint]
    public var satisfied: Bool
    public var id: String { edge.edgeKey }

    public init(edge: GraphEdge, points: [GraphPoint], satisfied: Bool) {
        self.edge = edge
        self.points = points
        self.satisfied = satisfied
    }
}

public struct GraphLayout: Hashable, Sendable {
    public static let taskNodeSize = GraphSize(width: 210, height: 88)
    public static let questionNodeSize = GraphSize(width: 200, height: 76)

    public var size: GraphSize
    public var nodes: [PositionedNode]
    public var edges: [PositionedEdge]

    public func node(forKey key: String) -> PositionedNode? {
        nodes.first { $0.id == key }
    }

    /// Computes a deterministic hierarchical layout using SwiftDagre.
    public static func compute(
        for graph: ProjectGraph,
        direction: GraphDirection = .topBottom,
        nodeSep: Double = 36,
        rankSep: Double = 64,
        margin: Double = 32
    ) throws -> GraphLayout {
        guard !graph.nodes.isEmpty else {
            return GraphLayout(size: GraphSize(width: 0, height: 0), nodes: [], edges: [])
        }

        let dagre = DagreGraph(options: GraphOptions(directed: true, multigraph: true, compound: false))
        let opts = LayoutOptions()
        opts.rankdir = direction == .topBottom ? .topBottom : .leftRight
        opts.nodesep = nodeSep
        opts.ranksep = rankSep
        opts.edgesep = 20
        opts.marginx = margin
        opts.marginy = margin

        // Sort nodes deterministically by key so dagre produces identical layouts across runs.
        let sortedNodes = graph.nodes.sorted { $0.nodeKey < $1.nodeKey }
        let nodeByKey = Dictionary(uniqueKeysWithValues: sortedNodes.map { ($0.nodeKey, $0) })

        for node in sortedNodes {
            let sz = node.kind == "question" ? questionNodeSize : taskNodeSize
            _ = dagre.setNode(node.nodeKey, label: DagreNodeLabel(width: sz.width, height: sz.height))
        }

        let validEdges = graph.edges
            .filter { nodeByKey[$0.fromKey] != nil && nodeByKey[$0.toKey] != nil }
            .sorted { $0.edgeKey < $1.edgeKey }

        for edge in validEdges {
            _ = try dagre.setEdge(edge.fromKey, edge.toKey, label: DagreEdgeLabel(), name: edge.edgeKey)
        }

        try SwiftDagreLayout.layout(dagre, options: opts)

        var positionedNodes: [PositionedNode] = []
        var maxX: Double = opts.width
        var maxY: Double = opts.height

        for node in sortedNodes {
            guard let lbl = dagre.node(node.nodeKey) else { continue }
            let rect = GraphRect(
                x: lbl.x - lbl.width / 2,
                y: lbl.y - lbl.height / 2,
                width: lbl.width,
                height: lbl.height
            )
            maxX = max(maxX, rect.x + rect.width + margin)
            maxY = max(maxY, rect.y + rect.height + margin)
            positionedNodes.append(PositionedNode(node: node, frame: rect))
        }

        var positionedEdges: [PositionedEdge] = []
        for edge in validEdges {
            let lbl = dagre.edge(edge.fromKey, edge.toKey, name: edge.edgeKey)
            let pts: [GraphPoint]
            if let rawPts = lbl?.points, rawPts.count >= 2 {
                pts = rawPts.map { GraphPoint(x: $0.x, y: $0.y) }
            } else if let from = positionedNodes.first(where: { $0.id == edge.fromKey }),
                      let to = positionedNodes.first(where: { $0.id == edge.toKey }) {
                pts = [from.center, to.center]
            } else {
                continue
            }
            let satisfied = isSatisfied(edge: edge, nodesByKey: nodeByKey)
            positionedEdges.append(PositionedEdge(edge: edge, points: pts, satisfied: satisfied))
        }

        return GraphLayout(
            size: GraphSize(width: maxX, height: maxY),
            nodes: positionedNodes,
            edges: positionedEdges
        )
    }

    public static func isSatisfied(edge: GraphEdge, nodesByKey: [String: GraphNode]) -> Bool {
        if edge.isAskedBy { return true }
        guard let upstream = nodesByKey[edge.fromKey] else { return false }
        if upstream.kind == "task" {
            return upstream.task?.status == "done"
        }
        if upstream.kind == "question" {
            return upstream.question?.status == "answered"
        }
        return false
    }

    /// Returns the closest interactive edge within `maxDistance` of `point` in graph coordinates.
    public func edge(near point: GraphPoint, maxDistance: Double = 18) -> PositionedEdge? {
        var best: (edge: PositionedEdge, dist: Double)?
        for pe in edges where !pe.edge.isAskedBy {
            let d = minDistance(from: point, toPolyline: pe.points)
            if d <= maxDistance && (best == nil || d < best!.dist) {
                best = (pe, d)
            }
        }
        return best?.edge
    }

    private func minDistance(from p: GraphPoint, toPolyline pts: [GraphPoint]) -> Double {
        guard pts.count >= 2 else { return .infinity }
        var best = Double.infinity
        for i in 0..<(pts.count - 1) {
            best = min(best, distanceToSegment(p: p, a: pts[i], b: pts[i + 1]))
        }
        return best
    }

    private func distanceToSegment(p: GraphPoint, a: GraphPoint, b: GraphPoint) -> Double {
        let dx = b.x - a.x
        let dy = b.y - a.y
        let lenSq = dx * dx + dy * dy
        if lenSq == 0 { return hypot(p.x - a.x, p.y - a.y) }
        let t = max(0, min(1, ((p.x - a.x) * dx + (p.y - a.y) * dy) / lenSq))
        return hypot(p.x - (a.x + t * dx), p.y - (a.y + t * dy))
    }
}
```

- [ ] **Step 4: Run tests and commit**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
git add ios/Sources/ClaudioCore/GraphLayout.swift ios/Tests/ClaudioCoreTests/GraphLayoutTests.swift
git commit -m "Add SwiftDagre GraphLayout wrapper with deterministic layout and hit testing"
```

---

### Task 4 (`api-client-graph`, Wave 2): Extend `APIClient` with project, graph, task & dependency endpoints

**Depends on:** Task 1 (`core-graph-models`) · **Est. context:** ~20%
**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift`

- [ ] **Step 1: Add project/graph/task/dependency/orchestrate methods to `ios/Sources/Claudio/APIClient.swift`**

Add the following methods to `APIClient`:

```swift
    func projects() async throws -> [ProjectSummary] {
        let (data, response) = try await URLSession.shared.data(from: baseURL.appending(path: "api/projects"))
        try check(response, data)
        return try JSON.decoder.decode([ProjectSummary].self, from: data)
    }

    func projectGraph(project: String) async throws -> ProjectGraph {
        let (data, response) = try await URLSession.shared.data(
            from: baseURL.appending(path: "api/projects").appending(component: project).appending(path: "graph")
        )
        try check(response, data)
        return try JSON.decoder.decode(ProjectGraph.self, from: data)
    }

    func createTask(_ body: CreateTaskRequest) async throws -> ClaudioTask {
        try await sendJSON(method: "POST", path: "api/tasks", body: body)
    }

    func updateTask(_ id: Int64, _ body: UpdateTaskRequest) async throws -> ClaudioTask {
        try await sendJSON(method: "PATCH", path: "api/tasks/\(id)", body: body)
    }

    func completeTask(_ id: Int64, summary: String? = nil) async throws -> ClaudioTask {
        try await sendJSON(method: "POST", path: "api/tasks/\(id)/complete", body: CompleteTaskRequest(summary: summary))
    }

    func addDependency(taskId: Int64, _ body: AddDependencyRequest) async throws -> TaskDependency {
        try await sendJSON(method: "POST", path: "api/tasks/\(taskId)/dependencies", body: body)
    }

    func deleteDependency(_ id: Int64) async throws {
        var req = URLRequest(url: baseURL.appending(path: "api/dependencies/\(id)"))
        req.httpMethod = "DELETE"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    func orchestrate(project: String) async throws {
        var req = URLRequest(url: baseURL.appending(path: "api/projects").appending(component: project).appending(path: "orchestrate"))
        req.httpMethod = "POST"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    private func sendJSON<Body: Encodable, Resp: Decodable>(method: String, path: String, body: Body) async throws -> Resp {
        var req = URLRequest(url: baseURL.appending(path: path))
        req.httpMethod = method
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
        return try JSON.decoder.decode(Resp.self, from: data)
    }
```

- [ ] **Step 2: Verify `ios/build.sh` compiles cleanly and commit**

*(Note: `InboxStore.swift` still references `event.question` as non-optional until Task 5; update `if let q = event.question { apply(q) }` in Task 5 or together if running sequentially.)*

```bash
git add ios/Sources/Claudio/APIClient.swift
git commit -m "Add project, graph, task and dependency endpoints to APIClient"
```

---

### Task 5 (`project-store`, Wave 3): Extend `InboxStore` with project/graph state & WebSocket sync

**Depends on:** Task 4 (`api-client-graph`) · **Est. context:** ~25%
**Files:**
- Modify: `ios/Sources/Claudio/InboxStore.swift`

- [ ] **Step 1: Add project/graph state, WebSocket handling, and mutations to `ios/Sources/Claudio/InboxStore.swift`**

Add observable state properties to `InboxStore`:
```swift
    var projects: [ProjectSummary] = []
    var graphs: [String: ProjectGraph] = [:]
    var activeProject: String?
```

In `run()`:
- Replace `apply(event.question)` with `await apply(event)`.

In `refresh()`:
- Also fetch `async let p = client.projects()` in parallel with `open`/`answered`, sort `projects` alphabetically by `project`, and if `activeProject` is set, also refresh `graphs[activeProject]`.

Implement `apply(_ event: ServerEvent)`:
```swift
    func apply(_ event: ServerEvent) async {
        if let q = event.question {
            apply(q)
        }
        // Any task, dependency, or question event may affect project counts and the open graph.
        if event.task != nil || event.dependency != nil || event.question != nil {
            if let refreshed = try? await client.projects() {
                projects = refreshed.sorted { $0.project.localizedCaseInsensitiveCompare($1.project) == .orderedAscending }
            }
            if let proj = activeProject {
                if let g = try? await client.projectGraph(project: proj) {
                    graphs[proj] = g
                }
            }
        }
    }
```

Add graph/task mutation helpers on `InboxStore`:
```swift
    func loadGraph(project: String) async throws {
        activeProject = project
        graphs[project] = try await client.projectGraph(project: project)
    }

    func createTask(project: String, title: String?, prompt: String) async throws -> ClaudioTask {
        let t = try await client.createTask(CreateTaskRequest(project: project, title: title, prompt: prompt))
        try? await refreshProject(project)
        return t
    }

    func updateTask(_ id: Int64, project: String, title: String? = nil, prompt: String? = nil, status: String? = nil) async throws {
        _ = try await client.updateTask(id, UpdateTaskRequest(title: title, prompt: prompt, status: status))
        try? await refreshProject(project)
    }

    func completeTask(_ id: Int64, project: String, summary: String? = nil) async throws {
        _ = try await client.completeTask(id, summary: summary)
        try? await refreshProject(project)
    }

    func addDependency(taskId: Int64, project: String, depKind: String, depId: Int64, reason: String? = nil) async throws {
        _ = try await client.addDependency(taskId: taskId, AddDependencyRequest(depKind: depKind, depId: depId, source: "user", reason: reason))
        try? await refreshProject(project)
    }

    func deleteDependency(_ id: Int64, project: String) async throws {
        try await client.deleteDependency(id)
        try? await refreshProject(project)
    }

    func orchestrate(project: String) async throws {
        try await client.orchestrate(project: project)
    }

    private func refreshProject(_ project: String) async throws {
        async let ps = client.projects()
        async let g = client.projectGraph(project: project)
        let (list, graph) = try await (ps, g)
        projects = list.sorted { $0.project.localizedCaseInsensitiveCompare($1.project) == .orderedAscending }
        graphs[project] = graph
    }
```

- [ ] **Step 2: Build with `ios/build.sh` and commit**

```bash
./ios/build.sh
git add ios/Sources/Claudio/InboxStore.swift
git commit -m "Sync projects, graphs and task/dependency WebSocket events in InboxStore"
```

---

### Task 6 (`graph-cards-and-sheets`, Wave 3): SwiftUI node cards, task inspector, add-task & edge detail sheets

**Depends on:** Task 3 (`core-graph-layout`), Task 5 (`project-store`) · **Est. context:** ~35%
**Files:**
- Create: `ios/Sources/Claudio/GraphNodeViews.swift`
- Create: `ios/Sources/Claudio/GraphSheets.swift`

- [ ] **Step 1: Create `ios/Sources/Claudio/GraphNodeViews.swift`**

Build two compact, touch-friendly SwiftUI cards sized to match `GraphLayout.taskNodeSize` (210×88) and `GraphLayout.questionNodeSize` (200×76):
- **`TaskNodeCard`**:
  - Displays `#id`, title (`lineLimit(2)`), status pill (`draft` gray, `queued` blue, `running` indigo, `waiting` orange, `completing` teal, `done` green, `needs_review` red), and an error icon if `orchestratorError` or `error` is non-empty.
  - Shows a compact **Approve** button directly on `draft` cards (calls `onApprove()`).
  - Highlights border in accent color when `isConnectTarget` or `isSelected`.
- **`QuestionNodeCard`**:
  - Distinct rounded-capsule / pill-accented card (`RoundedRectangle(cornerRadius: 18)` with subtle amber tint when `open`, green when `answered`).
  - Displays `question.header`, `open`/`answered` pill, and 2-line question snippet (or answer summary if answered).
  - Highlights border when `isConnectTarget` (so questions can be tapped as upstream dependencies in connect mode!).

- [ ] **Step 2: Create `ios/Sources/Claudio/GraphSheets.swift`**

Build three focused sheets:
1. **`TaskInspectorSheet`**:
   - Editable `title` & `prompt` (for `draft`/`queued`) with **Save**.
   - Status-appropriate action buttons:
     - `draft`: **Approve (Queue)** (`status: "queued"`), **Cancel** (`status: "cancelled"`).
     - `queued`: **Move to Draft**, **Cancel**.
     - `running`: **Mark Done** (calls `store.completeTask` with optional summary field).
     - `needs_review`: displays `task.error`, `branch`, `worktreePath`, `tmuxSession`; offers **Retry Merge (Mark Done)** (`completeTask`) and **Mark Resolved** (`status: "done"`).
     - `done`: displays `task.summary`.
   - **Dependencies** section listing incoming `GraphEdge`s (both tasks and questions) with swipe/button **Remove**, plus a prominent **"Depends on…"** button that dismisses the sheet and triggers `onStartConnect(task.id)` on `GraphView`.
2. **`AddTaskSheet`**:
   - Form with optional `Title` field, multi-line `Prompt` field, and `Project` field (pre-filled when opened from `GraphView`, editable when opened from `ProjectsView`).
   - Calls `store.createTask(...)` and dismisses.
3. **`EdgeDetailSheet`**:
   - Shows `from` → `to` node titles, source badge (`orchestrator` vs `user`), `reason`, satisfaction state (`Satisfied` / `Blocking`), and a destructive **Remove Dependency** button (when `edge.id != nil`).

- [ ] **Step 3: Build with `ios/build.sh` and commit**

```bash
./ios/build.sh
git add ios/Sources/Claudio/GraphNodeViews.swift ios/Sources/Claudio/GraphSheets.swift
git commit -m "Add SwiftUI graph node cards, task inspector, add-task and edge detail sheets"
```

---

### Task 7 (`projects-and-graph-view`, Wave 4): `ProjectsView`, interactive pan/zoom `GraphView`, and `InboxView` tab

**Depends on:** Task 6 (`graph-cards-and-sheets`) · **Est. context:** ~35%
**Files:**
- Create: `ios/Sources/Claudio/ProjectsView.swift`
- Create: `ios/Sources/Claudio/GraphView.swift`
- Modify: `ios/Sources/Claudio/InboxView.swift`

- [ ] **Step 1: Create `ios/Sources/Claudio/ProjectsView.swift`**

- Lists `store.projects` with `NavigationLink(value: summary.project)` opening `GraphView(project: summary.project)`.
- Each row shows `summary.project` and compact colored status pills (`draft`, `queued`, `running`, `waiting`, `review`, `open Qs`) only for non-zero counts.
- Empty state with `ContentUnavailableView("No projects yet", systemImage: "point.3.connected.trianglepath.dotted")` and a `+` toolbar button opening `AddTaskSheet`.
- Pull-to-refresh calls `try? await store.refresh()`.

- [ ] **Step 2: Create `ios/Sources/Claudio/GraphView.swift`**

Interactive native SwiftUI DAG canvas:
- **State:**
  - `direction: GraphDirection` (default `.topBottom`, toggleable to `.leftRight` via toolbar button).
  - `scale: CGFloat = 1.0`, `lastScale: CGFloat = 1.0`, `offset: CGSize = .zero`, `lastOffset: CGSize = .zero`.
  - `selectedTaskID: Int64?` (opens `TaskInspectorSheet`), `selectedQuestion: Question?` (opens `NavigationStack { QuestionDetailView(question: q) }` in a sheet), `selectedEdge: PositionedEdge?` (opens `EdgeDetailSheet`).
  - `connectingForTaskID: Int64?` (when non-nil, shows a top banner `"Tap an upstream task or question for #\(id)"` with **Cancel**; tapping any other task or question node calls `store.addDependency(taskId: id, project: project, depKind: node.kind, depId: node.id)` and shows an alert on `422` cycle error).
  - `showingAddTask = false`, `errorAlert: String?`.
- **Canvas + Node Layer:**
  - Computes `GraphLayout.compute(for: graph, direction: direction)` from `store.graphs[project] ?? ProjectGraph(project: project)`.
  - Inside a `GeometryReader`, applies pan (`DragGesture`) and pinch-to-zoom (`MagnifyGesture`, clamped `0.4...2.0`) to a `ZStack(alignment: .topLeading)` sized to `layout.size`:
    1. **SwiftUI `Canvas`** draws each `PositionedEdge` as a smooth cubic/quadratic bezier curve through `edge.points` with a filled triangular arrowhead at the end:
       - `asked_by`: thin dotted secondary gray.
       - `orchestrator`: dashed stroke (`dash: [6, 4]`).
       - `user`: solid stroke.
       - Color: `.green` when `satisfied`, `.orange` (question blocking) or `.secondary` (task blocking) when unsatisfied.
    2. **Edge tap gesture** on the `Canvas` converts tap location into graph coordinates and calls `layout.edge(near:)` to open `EdgeDetailSheet`.
    3. **SwiftUI Node Cards** positioned via `.position(x: pn.center.x, y: pn.center.y)`:
       - `TaskNodeCard` for `"task"` nodes (tapping either connects when in connect mode, or opens `TaskInspectorSheet`; quick **Approve** updates status to `"queued"`).
       - `QuestionNodeCard` for `"question"` nodes (tapping either connects when in connect mode, or opens `QuestionDetailView` sheet to answer inline).
- **Toolbar:**
  - `+` button → `AddTaskSheet(project: project)`
  - Sparkle (`sparkles`) button → `store.orchestrate(project: project)`
  - Direction toggle (`arrow.down.square` / `arrow.right.square`) → toggles `.topBottom` ↔ `.leftRight`
  - Reset zoom button (`viewfinder`) → resets `scale = 1`, `offset = .zero`
- **Lifecycle:** `.task(id: project) { try? await store.loadGraph(project: project) }` and `.onDisappear { if store.activeProject == project { store.activeProject = nil } }`.

- [ ] **Step 3: Wire **Projects** tab in `ios/Sources/Claudio/InboxView.swift`**

Add `case projects` to `AppTab` and add the tab between `Open` and `Answered`:

```swift
            Tab("Projects", systemImage: "point.3.connected.trianglepath.dotted", value: AppTab.projects) {
                NavigationStack {
                    ProjectsView()
                }
            }
```

- [ ] **Step 4: Build with `ios/build.sh` and commit**

```bash
./ios/build.sh
git add ios/Sources/Claudio/ProjectsView.swift ios/Sources/Claudio/GraphView.swift ios/Sources/Claudio/InboxView.swift
git commit -m "Add ProjectsView, interactive SwiftUI GraphView and Projects tab"
```

---

### Task 8 (`final-verify`, Wave 5): Verify Swift tests, iOS build, and update `docs/ROADMAP.md`

**Depends on:** Tasks 1–7 · **Est. context:** ~15%

- [ ] **Step 1: Run Linux `ClaudioCoreTests`**

```bash
cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test
```

Expected: all `ClaudioCoreTests` (including `GraphModelsTests` and `GraphLayoutTests`) pass.

- [ ] **Step 2: Run iOS build check on PC (`xtool`)**

```bash
./ios/build.sh
```

Expected: builds `ios/xtool/Claudio.app` with zero errors.

- [ ] **Step 3: Optional Xcode / OTA check on `immunemac`**

If `immunemac` is reachable and the user wants an OTA build installed on their phone, run `./deploy` (which regenerates `Claudio.xcodeproj` via `xcodegen`, builds/signs with Xcode, and publishes the OTA link).

- [ ] **Step 4: Mark Phase M7 `[DONE]` in `docs/ROADMAP.md` and commit**

```bash
git add docs/ROADMAP.md
git commit -m "Mark Phase M7 complete in ROADMAP.md"
```
