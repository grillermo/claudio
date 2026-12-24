# Run Statistics 4: iOS Statistics Screen — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One Statistics screen in the iOS/macOS app (range and filter chips, KPI tiles, Swift Charts, a leaderboard, a task search with context bars, and a per-task run page), reached from one Settings row, reading the stats routes of plan 1.

**Architecture:** Everything testable lives in `ClaudioCore` (Foundation only, runs on Linux): Codable models for the stats JSON, URL builders, filter state, formatting, and aggregation helpers (chart points, histogram bins, KPI tiles). The `Claudio` target gets thin `APIClient`/`InboxStore` calls, one `@Observable StatisticsModel` that fetches and holds the screen's data, and SwiftUI views that only lay it out. Nothing is added to task details, Completed rows, graph nodes or the `ClaudioTask` JSON (decision D9).

**Tech Stack:** Swift 6, SwiftUI, Swift Charts (in the SDK, no dependency), swift-testing (`@Test`, `#expect`), SwiftPM package in `ios/`, xtool build on PC-linux.

---

## Scope

In this plan (spec §8 options A, B, C, D as ONE screen; §7 stats routes and JSON; §12 phase 5):

- `ClaudioCore` models: `TaskRun`, `RunUsage`, `RunStats`, `StatsGroup`, `StatsResponse`, `StatsTaskRef`, `TopTask`, `StatsTask`, `StatsTasksPage`.
- `APIRoutes` for `GET /api/tasks/{id}/runs`, `/api/stats`, `/api/stats/top`, `/api/stats/tasks`.
- Pure helpers with unit tests: `StatsFilters`/`StatsRange`, `StatsFormat`, `StatsAggregation`.
- `StatisticsView` (B) holding range picker + filter chips, KPI tiles, tokens/cost stacked bar chart per day by model, agent split bar, model table, context histogram, leaderboard (C), task search (B), context bars on leaderboard and search rows only (D), and the per-task run page `TaskRunView` (A).
- One navigation entry: a **Statistics row in Settings** (spec Q2 recommendation). On macOS, where `SettingsView` is not shown, one Statistics tab in `MacSettingsView` (that platform's single entry). *Changed since: on iOS the entry is now an item in the three-dot menu, not a Settings row.*
- `APIClient` + `InboxStore` calls; a 404 from an older server shows "no statistics yet".

Not in this plan (owned elsewhere or excluded):

- Plan 1 owns the server routes this plan reads; plans 2 and 3 own the runner and data collection.
- **No** connector tools (`task_stats`, `top_tasks`, `get_task` run stats; spec phase 6), **no** weekly digest (option F).
- **Must not change** (D9): `TaskDetailsView`, Completed rows, graph nodes, `ClaudioTask`, `GET /api/tasks`, server events. Statistics refetch on appear and pull-to-refresh; there are no events.

## Decisions this plan makes where the spec is open

- **Stacked-by-model chart needs one request per model.** `GET /api/stats` takes one `group_by`. The screen first asks `group_by=model` (for the model table and the model list), then asks `group_by=day` (or `week` for the All range) once per model with `model=<id>`, and stacks the results client-side. There are normally 2 to 4 models.
- **KPI totals come from the `group_by=agent` response** (`totals` is the same for every grouping). The agent split bar uses its groups.
- **Context histogram** is built from the peaks of the 200 most recent finished tasks in range (`GET /api/stats/tasks?limit=200`), captioned "latest N of M" when M > N. Its rule line is the most common non-zero `context_window` among those tasks, drawn only when it falls inside the histogram's range; otherwise a caption says "Window: 1M".
- **Context bar colour (spec D):** green below 25 % of the window, amber below 60 %, red above; grey when the window is unknown (0).
- **Requested vs observed note (spec A):** shown when `model_requested` is non-empty and differs from `model` (`asked opus, ran claude-opus-5-5`).
- **agy runs** show "cost unknown" (cost is null) and a "≈ best-effort" mark.
- **Ranges:** 7 d, 30 d, All. `from` is the UTC day of `now − N days` (`YYYY-MM-DD`, accepted by the server); no `to`.
- **Query values are percent-encoded by hand** (everything except `A-Za-z0-9-._~`), so `+`, `&` and spaces in an app name or search text are safe.
- **Leaderboard** shows the top 20 for a metric picker (cost, tokens, output, peak context, duration). **Task search** pages 50 at a time with a "Load more" row.
- **Opening a task** from a run page pushes the normal `TaskDetailsView(context: .list)`. There is no link the other way.

## Interfaces this plan relies on (from plan 1, JSON snake_case)

```
GET /api/tasks/{id}/runs       -> [TaskRun]            (usage may be null)
GET /api/stats?from=&to=&app=&project_id=&agent=&model=&group_by=day|week|model|agent|app
                               -> {"totals":StatsGroup,"groups":[StatsGroup]}
GET /api/stats/top?metric=cost|tokens|output|peak_context|duration&limit=&from=&app=&project_id=...
                               -> [{"task":{id,title,app,project_title?},"run_stats":RunStats}]
GET /api/stats/tasks?q=&app=&project_id=&from=&to=&limit=&offset=
                               -> {"tasks":[{"task":…,"run_stats":…,"completed_at"?}],"total":N}
StatsGroup = {key?,tasks,input_tokens,output_tokens,cache_read_tokens,cache_write_tokens,
              cost_usd|null,median_peak_context,max_peak_context}
RunStats   = {agent,model,effort,total_tokens,output_tokens,peak_context_tokens,context_window,
              cost_usd|null,duration_ms,runs}
```

The stats routes' `agent`/`model`/`group_by`/`metric` strings are the ones in plan 1 (`claude`, `agy`; `peak_context`).

## File structure

Create (core, `ios/Sources/ClaudioCore/`):

- `RunStatsModels.swift`: the Codable models above.
- `StatsFilters.swift`: `StatsRange`, `StatsDay`, `StatsGroupBy`, `StatsTopMetric`, `StatsMetric`, `StatsFilters`.
- `StatsRoutes.swift`: `extension APIRoutes` with the four URL builders (`APIRoutes.swift` stays unchanged).
- `StatsFormat.swift`: tokens, cost, duration, context label/level, agent names.
- `StatsAggregation.swift`: chart points, agent shares, bins, window rule, KPI tiles.

Create (tests, `ios/Tests/ClaudioCoreTests/`): `RunStatsModelsTests.swift`, `StatsFiltersTests.swift`, `StatsRoutesTests.swift`, `StatsFormatTests.swift`, `StatsAggregationTests.swift`.

Create (app, `ios/Sources/Claudio/Statistics/`):

- `StatisticsModel.swift`: fetch/hold state, generation guard, debounce-free reload functions.
- `StatisticsView.swift`: the screen (List of sections).
- `StatisticsFilterBar.swift`: range picker and chips.
- `StatisticsKPIGrid.swift`: KPI tiles.
- `StatisticsCharts.swift`: tokens/cost chart, agent split, model table, context histogram.
- `ContextBar.swift`: the thin peak/window bar.
- `StatisticsTaskRows.swift`: leaderboard section, task search section, shared row.
- `TaskRunView.swift`: per-task run page (A) with a preview.

Modify: `ios/Sources/Claudio/APIClient.swift` (4 calls), `ios/Sources/Claudio/InboxStore.swift` (passthroughs), `ios/Sources/Claudio/SettingsView.swift` (the one row), `ios/Sources/Claudio/Mac/MacSettingsView.swift` (the one Mac tab).

**Commands.** Core tests (Linux or Mac): `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter <prefix>`. App build check (needs the xtool toolchain, run on PC-linux per the build-ios-on-pc rule): `cd ios && ./build.sh`. Names `RunStats`, `TaskRun`, `StatsGroup`, `StatsResponse`, `TopTask`, `StatsTask`, `StatsRange`, `StatsFilters` are unused in `ios/` today (checked with grep).

---

### Task 1: Stats models and their JSON decoding

**Files:**
- Create: `ios/Sources/ClaudioCore/RunStatsModels.swift`
- Test: `ios/Tests/ClaudioCoreTests/RunStatsModelsTests.swift`

- [ ] **Step 1: Write the failing tests**

```swift
import Foundation
import Testing
import ClaudioCore

private let runJSON = #"""
{"id":7,"task_id":521,"attempt":1,"agent":"claude","source":"claude-cost-state","source_ref":"abc",
 "model_requested":"opus","effort_requested":"","model":"claude-opus-5-5","effort":"medium",
 "input_tokens":56,"output_tokens":15598,"thinking_tokens":0,"cache_read_tokens":1686771,
 "cache_write_tokens":72708,"api_calls":27,"subagents":3,"peak_context_tokens":85128,
 "context_window":1000000,"cost_usd":1.2312,"cost_source":"claude-code","api_duration_ms":null,
 "started_at":"2026-12-22T10:00:00Z","ended_at":"2026-12-22T10:07:32Z","complete":true,
 "collected_at":"2026-12-22T10:08:00Z",
 "usage":[{"model":"claude-opus-5-5","input_tokens":56,"output_tokens":15598,"cache_read_tokens":1686771,
           "cache_write_tokens":72708,"api_calls":27,"peak_context_tokens":85128,"cost_usd":1.2312},
          {"model":"claude-haiku-5-5","input_tokens":3,"output_tokens":9,"cache_read_tokens":0,
           "cache_write_tokens":0,"api_calls":0,"peak_context_tokens":0,"cost_usd":null}]}
"""#

@Test func statsRunDecodesTheServerJSON() throws {
    let run = try JSON.decoder.decode(TaskRun.self, from: Data(runJSON.utf8))
    #expect(run.taskId == 521)
    #expect(run.agent == "claude")
    #expect(run.modelRequested == "opus")
    #expect(run.cacheReadTokens == 1_686_771)
    #expect(run.costUsd == 1.2312)
    #expect(run.apiDurationMs == nil)
    #expect(run.totalTokens == 1_775_133)
    #expect(run.duration == 452)
    #expect(run.usage.count == 2)
    #expect(run.usage[1].costUsd == nil)
    #expect(run.usage[0].totalTokens == 1_775_133)
}

@Test func statsRunWithNullUsageDecodesAsEmpty() throws {
    let json = runJSON.replacingOccurrences(of: #""usage":["#, with: #""usage_x":["#)
        .replacingOccurrences(of: #""collected_at":"2026-12-22T10:08:00Z","#, with: #""collected_at":"2026-12-22T10:08:00Z","usage":null,"#)
    let run = try JSON.decoder.decode(TaskRun.self, from: Data(json.utf8))
    #expect(run.usage.isEmpty)
}

@Test func statsResponseDecodesGroupsAndTotals() throws {
    let json = #"""
    {"totals":{"tasks":12,"input_tokens":10,"output_tokens":20,"cache_read_tokens":30,"cache_write_tokens":40,
               "cost_usd":null,"median_peak_context":68046,"max_peak_context":262012},
     "groups":[{"key":"2026-12-22","tasks":5,"input_tokens":1,"output_tokens":2,"cache_read_tokens":3,
                "cache_write_tokens":4,"cost_usd":2.5,"median_peak_context":1,"max_peak_context":2}]}
    """#
    let r = try JSON.decoder.decode(StatsResponse.self, from: Data(json.utf8))
    #expect(r.totals.key == nil)
    #expect(r.totals.costUsd == nil)
    #expect(r.totals.totalTokens == 100)
    #expect(r.groups[0].key == "2026-12-22")
    #expect(r.groups[0].costUsd == 2.5)
}

@Test func statsTopAndTasksDecode() throws {
    let top = #"""
    [{"task":{"id":9,"title":"Fix it","app":"claudio","project_title":"Stats"},
      "run_stats":{"agent":"claude","model":"claude-opus-5-5","effort":"medium","total_tokens":100,
                   "output_tokens":10,"peak_context_tokens":50000,"context_window":1000000,
                   "cost_usd":4.3,"duration_ms":60000,"runs":1}}]
    """#
    let rows = try JSON.decoder.decode([TopTask].self, from: Data(top.utf8))
    #expect(rows[0].task.projectTitle == "Stats")
    #expect(rows[0].runStats.peakContextTokens == 50_000)
    #expect(rows[0].id == 9)

    let page = #"""
    {"tasks":[{"task":{"id":3,"title":"T","app":"a"},
               "run_stats":{"agent":"agy","model":"gemini-4-neon","effort":"","total_tokens":5,"output_tokens":1,
                            "peak_context_tokens":0,"context_window":512000,"cost_usd":null,"duration_ms":0,"runs":1},
               "completed_at":"2026-12-22T10:00:00Z"}],"total":41}
    """#
    let p = try JSON.decoder.decode(StatsTasksPage.self, from: Data(page.utf8))
    #expect(p.total == 41)
    #expect(p.tasks[0].task.projectTitle == nil)
    #expect(p.tasks[0].runStats.costUsd == nil)
    #expect(p.tasks[0].completedAt != nil)
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter statsRun`
Expected: FAIL to compile, "cannot find 'TaskRun' in scope".

- [ ] **Step 3: Write the models**

Create `ios/Sources/ClaudioCore/RunStatsModels.swift`:

```swift
import Foundation

/// Run statistics as claudio-server returns them (internal/model/runs.go). Keys are snake_case
/// on the wire; `JSON.decoder` converts them. Only the Statistics screen reads these; the
/// Task JSON carries none of it (spec decision D9).

/// The tokens of one model inside one run (a session mixes the main model, subagents, side calls).
public struct RunUsage: Codable, Hashable, Sendable, Identifiable {
    public var model: String
    public var inputTokens: Int64
    public var outputTokens: Int64
    public var cacheReadTokens: Int64
    public var cacheWriteTokens: Int64
    public var apiCalls: Int
    public var peakContextTokens: Int64
    /// nil = unknown.
    public var costUsd: Double?

    public var id: String { model }
    public var totalTokens: Int64 { inputTokens + outputTokens + cacheReadTokens + cacheWriteTokens }

    public init(model: String, inputTokens: Int64 = 0, outputTokens: Int64 = 0, cacheReadTokens: Int64 = 0,
                cacheWriteTokens: Int64 = 0, apiCalls: Int = 0, peakContextTokens: Int64 = 0, costUsd: Double? = nil) {
        self.model = model
        self.inputTokens = inputTokens
        self.outputTokens = outputTokens
        self.cacheReadTokens = cacheReadTokens
        self.cacheWriteTokens = cacheWriteTokens
        self.apiCalls = apiCalls
        self.peakContextTokens = peakContextTokens
        self.costUsd = costUsd
    }
}

/// One agent session of a task (`GET /api/tasks/{id}/runs`).
public struct TaskRun: Codable, Hashable, Sendable, Identifiable {
    public var id: Int64
    public var taskId: Int64
    public var attempt: Int
    /// "claude" or "agy".
    public var agent: String
    public var source: String
    public var sourceRef: String
    public var modelRequested: String
    public var effortRequested: String
    public var model: String
    public var effort: String
    public var inputTokens: Int64
    public var outputTokens: Int64
    public var thinkingTokens: Int64
    public var cacheReadTokens: Int64
    public var cacheWriteTokens: Int64
    public var apiCalls: Int
    public var subagents: Int
    public var peakContextTokens: Int64
    /// 0 = unknown.
    public var contextWindow: Int64
    /// nil = unknown (agy writes none).
    public var costUsd: Double?
    public var costSource: String
    public var apiDurationMs: Int64?
    public var startedAt: Date
    public var endedAt: Date
    /// False when the session had not ended when it was read (numbers are partial).
    public var complete: Bool
    public var collectedAt: Date
    private var usageOrNil: [RunUsage]?

    public var usage: [RunUsage] { usageOrNil ?? [] }
    public var totalTokens: Int64 { inputTokens + outputTokens + cacheReadTokens + cacheWriteTokens }
    /// Seconds from the first to the last event.
    public var duration: TimeInterval { endedAt.timeIntervalSince(startedAt) }
    /// agy numbers come from an undocumented format and are labelled best-effort.
    public var isBestEffort: Bool { agent == "agy" }

    private enum CodingKeys: String, CodingKey {
        case id, taskId, attempt, agent, source, sourceRef, modelRequested, effortRequested, model, effort
        case inputTokens, outputTokens, thinkingTokens, cacheReadTokens, cacheWriteTokens
        case apiCalls, subagents, peakContextTokens, contextWindow, costUsd, costSource, apiDurationMs
        case startedAt, endedAt, complete, collectedAt
        case usageOrNil = "usage"
    }

    public init(id: Int64 = 0, taskId: Int64 = 0, attempt: Int = 1, agent: String = "claude", source: String = "",
                sourceRef: String = "", modelRequested: String = "", effortRequested: String = "",
                model: String = "", effort: String = "", inputTokens: Int64 = 0, outputTokens: Int64 = 0,
                thinkingTokens: Int64 = 0, cacheReadTokens: Int64 = 0, cacheWriteTokens: Int64 = 0,
                apiCalls: Int = 0, subagents: Int = 0, peakContextTokens: Int64 = 0, contextWindow: Int64 = 0,
                costUsd: Double? = nil, costSource: String = "", apiDurationMs: Int64? = nil,
                startedAt: Date = Date(timeIntervalSince1970: 0), endedAt: Date = Date(timeIntervalSince1970: 0),
                complete: Bool = true, collectedAt: Date = Date(timeIntervalSince1970: 0), usage: [RunUsage] = []) {
        self.id = id
        self.taskId = taskId
        self.attempt = attempt
        self.agent = agent
        self.source = source
        self.sourceRef = sourceRef
        self.modelRequested = modelRequested
        self.effortRequested = effortRequested
        self.model = model
        self.effort = effort
        self.inputTokens = inputTokens
        self.outputTokens = outputTokens
        self.thinkingTokens = thinkingTokens
        self.cacheReadTokens = cacheReadTokens
        self.cacheWriteTokens = cacheWriteTokens
        self.apiCalls = apiCalls
        self.subagents = subagents
        self.peakContextTokens = peakContextTokens
        self.contextWindow = contextWindow
        self.costUsd = costUsd
        self.costSource = costSource
        self.apiDurationMs = apiDurationMs
        self.startedAt = startedAt
        self.endedAt = endedAt
        self.complete = complete
        self.collectedAt = collectedAt
        self.usageOrNil = usage
    }
}

/// The compact summary of a task's runs, returned by the stats routes only.
public struct RunStats: Codable, Hashable, Sendable {
    public var agent: String
    public var model: String
    public var effort: String
    public var totalTokens: Int64
    public var outputTokens: Int64
    public var peakContextTokens: Int64
    /// 0 = unknown.
    public var contextWindow: Int64
    public var costUsd: Double?
    public var durationMs: Int64
    public var runs: Int

    public init(agent: String = "", model: String = "", effort: String = "", totalTokens: Int64 = 0,
                outputTokens: Int64 = 0, peakContextTokens: Int64 = 0, contextWindow: Int64 = 0,
                costUsd: Double? = nil, durationMs: Int64 = 0, runs: Int = 1) {
        self.agent = agent
        self.model = model
        self.effort = effort
        self.totalTokens = totalTokens
        self.outputTokens = outputTokens
        self.peakContextTokens = peakContextTokens
        self.contextWindow = contextWindow
        self.costUsd = costUsd
        self.durationMs = durationMs
        self.runs = runs
    }
}

/// One row of `GET /api/stats` (key set), or its totals (key nil).
public struct StatsGroup: Codable, Hashable, Sendable, Identifiable {
    public var key: String?
    public var tasks: Int
    public var inputTokens: Int64
    public var outputTokens: Int64
    public var cacheReadTokens: Int64
    public var cacheWriteTokens: Int64
    public var costUsd: Double?
    public var medianPeakContext: Int64
    public var maxPeakContext: Int64

    public var id: String { key ?? "totals" }
    public var totalTokens: Int64 { inputTokens + outputTokens + cacheReadTokens + cacheWriteTokens }

    public static let empty = StatsGroup()

    public init(key: String? = nil, tasks: Int = 0, inputTokens: Int64 = 0, outputTokens: Int64 = 0,
                cacheReadTokens: Int64 = 0, cacheWriteTokens: Int64 = 0, costUsd: Double? = nil,
                medianPeakContext: Int64 = 0, maxPeakContext: Int64 = 0) {
        self.key = key
        self.tasks = tasks
        self.inputTokens = inputTokens
        self.outputTokens = outputTokens
        self.cacheReadTokens = cacheReadTokens
        self.cacheWriteTokens = cacheWriteTokens
        self.costUsd = costUsd
        self.medianPeakContext = medianPeakContext
        self.maxPeakContext = maxPeakContext
    }
}

/// The body of `GET /api/stats`.
public struct StatsResponse: Codable, Hashable, Sendable {
    public var totals: StatsGroup
    public var groups: [StatsGroup]

    public init(totals: StatsGroup = .empty, groups: [StatsGroup] = []) {
        self.totals = totals
        self.groups = groups
    }
}

/// The part of a task the stats lists show.
public struct StatsTaskRef: Codable, Hashable, Sendable, Identifiable {
    public var id: Int64
    public var title: String
    public var app: String
    public var projectTitle: String?

    public init(id: Int64, title: String, app: String, projectTitle: String? = nil) {
        self.id = id
        self.title = title
        self.app = app
        self.projectTitle = projectTitle
    }
}

/// One row of `GET /api/stats/top`.
public struct TopTask: Codable, Hashable, Sendable, Identifiable {
    public var task: StatsTaskRef
    public var runStats: RunStats

    public var id: Int64 { task.id }

    public init(task: StatsTaskRef, runStats: RunStats) {
        self.task = task
        self.runStats = runStats
    }
}

/// One row of `GET /api/stats/tasks`.
public struct StatsTask: Codable, Hashable, Sendable, Identifiable {
    public var task: StatsTaskRef
    public var runStats: RunStats
    public var completedAt: Date?

    public var id: Int64 { task.id }

    public init(task: StatsTaskRef, runStats: RunStats, completedAt: Date? = nil) {
        self.task = task
        self.runStats = runStats
        self.completedAt = completedAt
    }
}

/// The body of `GET /api/stats/tasks`; `total` counts every match, not only this page.
public struct StatsTasksPage: Codable, Hashable, Sendable {
    public var tasks: [StatsTask]
    public var total: Int

    public init(tasks: [StatsTask] = [], total: Int = 0) {
        self.tasks = tasks
        self.total = total
    }
}
```

- [ ] **Step 4: Run to verify it passes**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter statsRun && CLAUDIO_CORE_ONLY=1 swift test --filter statsResponse && CLAUDIO_CORE_ONLY=1 swift test --filter statsTop`
Expected: PASS (4 tests). If `statsRunWithNullUsageDecodesAsEmpty` fails because the string replacement did not match the fixture, edit the fixture, not the model: the goal is a JSON with `"usage":null` and no other `usage` key.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/RunStatsModels.swift ios/Tests/ClaudioCoreTests/RunStatsModelsTests.swift
git commit -m "Add run statistics models for the Statistics screen"
```

---

### Task 2: Filters, ranges and the stats routes

**Files:**
- Create: `ios/Sources/ClaudioCore/StatsFilters.swift`
- Create: `ios/Sources/ClaudioCore/StatsRoutes.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsFiltersTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsRoutesTests.swift`

- [ ] **Step 1: Write the failing tests**

`StatsFiltersTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

private let now = ISO8601DateFormatter().date(from: "2026-12-23T12:00:00Z")!

@Test func statsRangeFromDayIsUTCAndOpenForAll() {
    #expect(StatsRange.week.fromDay(now: now) == "2026-12-16")
    #expect(StatsRange.month.fromDay(now: now) == "2026-11-23")
    #expect(StatsRange.all.fromDay(now: now) == nil)
}

@Test func statsDayRoundTripsAKey() throws {
    let date = try #require(StatsDay.date(from: "2026-12-22"))
    #expect(StatsDay.string(from: date) == "2026-12-22")
    #expect(StatsDay.date(from: "claude") == nil)
    #expect(StatsDay.date(from: "2026-13-40") == nil)
}

@Test func statsRangeChartsByDayUnlessAll() {
    #expect(StatsRange.week.chartGroupBy == .day)
    #expect(StatsRange.month.chartGroupBy == .day)
    #expect(StatsRange.all.chartGroupBy == .week)
}

@Test func statsFiltersQueryItemsSkipUnsetFields() {
    var f = StatsFilters()
    #expect(f.queryItems(now: now).map(\.name) == ["from"])
    f.range = .all
    #expect(f.queryItems(now: now).isEmpty)
    f.app = "claudio"
    f.projectID = 3
    f.agent = "agy"
    f.model = "gemini-4-neon"
    #expect(f.queryItems(now: now).map { "\($0.name)=\($0.value ?? "")" }
            == ["app=claudio", "project_id=3", "agent=agy", "model=gemini-4-neon"])
}

@Test func statsFiltersChangingTheAppDropsTheProject() {
    var f = StatsFilters()
    f.selectApp("claudio")
    f.projectID = 3
    f.selectApp("claudio")
    #expect(f.projectID == 3)
    f.selectApp("daisolar")
    #expect(f.projectID == nil)
    #expect(f.app == "daisolar")
    f.selectApp(nil)
    #expect(f.app == nil)
}

@Test func statsFiltersHasFiltersIgnoresTheRange() {
    var f = StatsFilters(range: .all)
    #expect(!f.hasFilters)
    f.agent = "claude"
    #expect(f.hasFilters)
    #expect(f.cleared().hasFilters == false)
    #expect(f.cleared().range == .all)
}
```

`StatsRoutesTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

private let base = URL(string: "http://192.168.1.1:4610")!
private let now = ISO8601DateFormatter().date(from: "2026-12-23T12:00:00Z")!

@Test func statsRunsRoute() {
    #expect(APIRoutes.taskRuns(base, id: 521).absoluteString == "http://192.168.1.1:4610/api/tasks/521/runs")
}

@Test func statsRouteCarriesFiltersThenGroupBy() {
    let f = StatsFilters(range: .week, app: "claudio", projectID: 3, agent: "claude", model: "claude-opus-5-5")
    let url = APIRoutes.stats(base, filters: f, groupBy: .day, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats?from=2026-12-16&app=claudio&project_id=3&agent=claude&model=claude-opus-5-5&group_by=day")
}

@Test func statsRouteWithoutFiltersHasNoQuery() {
    let url = APIRoutes.stats(base, filters: StatsFilters(range: .all), groupBy: nil, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats")
}

@Test func statsTopRoute() {
    let url = APIRoutes.statsTop(base, filters: StatsFilters(range: .month), metric: .peakContext, limit: 20, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats/top?from=2026-11-23&metric=peak_context&limit=20")
}

@Test func statsTasksRouteEncodesTheSearchText() {
    let url = APIRoutes.statsTasks(base, filters: StatsFilters(range: .all, app: "my app"), search: "a b+c&d", limit: 50, offset: 100, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats/tasks?app=my%20app&q=a%20b%2Bc%26d&limit=50&offset=100")
}

@Test func statsTasksRouteOmitsABlankSearch() {
    let url = APIRoutes.statsTasks(base, filters: StatsFilters(range: .all), search: "  ", limit: 200, offset: 0, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats/tasks?limit=200&offset=0")
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats`
Expected: FAIL to compile, "cannot find 'StatsRange' in scope".

- [ ] **Step 3: Write the filter types and routes**

Create `ios/Sources/ClaudioCore/StatsFilters.swift`:

```swift
import Foundation

/// UTC calendar days, the keys `GET /api/stats` uses for `group_by=day|week` and accepts as
/// `from`/`to` ("2026-12-22").
public enum StatsDay {
    private static var utc: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC") ?? .gmt
        return c
    }

    public static func string(from date: Date) -> String {
        let p = utc.dateComponents([.year, .month, .day], from: date)
        return String(format: "%04d-%02d-%02d", p.year ?? 1970, p.month ?? 1, p.day ?? 1)
    }

    /// The UTC midnight of a "YYYY-MM-DD" key; nil for anything else (a model or agent key).
    public static func date(from key: String) -> Date? {
        let parts = key.split(separator: "-").compactMap { Int($0) }
        guard parts.count == 3, key.count == 10 else { return nil }
        let comps = DateComponents(year: parts[0], month: parts[1], day: parts[2])
        guard let date = utc.date(from: comps), string(from: date) == key else { return nil }
        return date
    }
}

/// The range picker of the Statistics screen.
public enum StatsRange: String, CaseIterable, Hashable, Sendable {
    case week, month, all

    public var title: String {
        switch self {
        case .week: "7 d"
        case .month: "30 d"
        case .all: "All"
        }
    }

    public var days: Int? {
        switch self {
        case .week: 7
        case .month: 30
        case .all: nil
        }
    }

    /// The `from` value: the UTC day `days` before `now`; nil for All.
    public func fromDay(now: Date) -> String? {
        guard let days else { return nil }
        return StatsDay.string(from: now.addingTimeInterval(-Double(days) * 86_400))
    }

    /// The per-model series behind the chart: days, or weeks when the range is All.
    public var chartGroupBy: StatsGroupBy { self == .all ? .week : .day }

    /// The calendar unit one bar spans.
    public var chartUnit: Calendar.Component { self == .all ? .weekOfYear : .day }
}

/// `group_by` of `GET /api/stats`.
public enum StatsGroupBy: String, Hashable, Sendable {
    case day, week, model, agent, app
}

/// `metric` of `GET /api/stats/top`.
public enum StatsTopMetric: String, CaseIterable, Hashable, Sendable {
    case cost, tokens, output
    case peakContext = "peak_context"
    case duration

    public var title: String {
        switch self {
        case .cost: "Cost"
        case .tokens: "Tokens"
        case .output: "Output tokens"
        case .peakContext: "Peak context"
        case .duration: "Duration"
        }
    }

    /// The leaderboard's section title.
    public var leaderboardTitle: String {
        switch self {
        case .cost: "Most expensive tasks"
        case .tokens: "Most tokens"
        case .output: "Most output tokens"
        case .peakContext: "Largest context"
        case .duration: "Longest tasks"
        }
    }
}

/// What the stacked chart plots per bar.
public enum StatsMetric: String, CaseIterable, Hashable, Sendable {
    case tokens, cost

    public var title: String { self == .tokens ? "Tokens" : "Cost" }
}

/// The range and the chips of the Statistics screen: the query every stats request shares.
public struct StatsFilters: Hashable, Sendable {
    public var range: StatsRange
    public var app: String?
    public var projectID: Int64?
    /// "claude" or "agy".
    public var agent: String?
    public var model: String?

    /// The agents a chip can pick.
    public static let agents = ["claude", "agy"]

    public init(range: StatsRange = .week, app: String? = nil, projectID: Int64? = nil,
                agent: String? = nil, model: String? = nil) {
        self.range = range
        self.app = app
        self.projectID = projectID
        self.agent = agent
        self.model = model
    }

    /// Picking another app drops the project (a project belongs to one app).
    public mutating func selectApp(_ newApp: String?) {
        if newApp != app { projectID = nil }
        app = newApp
    }

    /// True when any chip is set (the range does not count).
    public var hasFilters: Bool { app != nil || projectID != nil || agent != nil || model != nil }

    /// The same range with every chip cleared.
    public func cleared() -> StatsFilters { StatsFilters(range: range) }

    /// `from`, `app`, `project_id`, `agent`, `model` for the ones that are set.
    public func queryItems(now: Date) -> [URLQueryItem] {
        var items: [URLQueryItem] = []
        if let from = range.fromDay(now: now) { items.append(URLQueryItem(name: "from", value: from)) }
        if let app { items.append(URLQueryItem(name: "app", value: app)) }
        if let projectID { items.append(URLQueryItem(name: "project_id", value: String(projectID))) }
        if let agent { items.append(URLQueryItem(name: "agent", value: agent)) }
        if let model { items.append(URLQueryItem(name: "model", value: model)) }
        return items
    }
}
```

Create `ios/Sources/ClaudioCore/StatsRoutes.swift`:

```swift
import Foundation

/// The run-statistics routes of claudio-server (internal/api/stats.go, runs.go).
extension APIRoutes {
    /// GET: the task's `[TaskRun]`, oldest first.
    public static func taskRuns(_ base: URL, id: Int64) -> URL {
        tasks(base).appending(component: String(id)).appending(path: "runs")
    }

    /// GET: `StatsResponse`. `groupBy` nil asks for totals only.
    public static func stats(_ base: URL, filters: StatsFilters, groupBy: StatsGroupBy?, now: Date = Date()) -> URL {
        var items = filters.queryItems(now: now)
        if let groupBy { items.append(URLQueryItem(name: "group_by", value: groupBy.rawValue)) }
        return withQuery(base.appending(path: "api/stats"), items)
    }

    /// GET: the `[TopTask]` leaderboard for a metric.
    public static func statsTop(_ base: URL, filters: StatsFilters, metric: StatsTopMetric, limit: Int, now: Date = Date()) -> URL {
        var items = filters.queryItems(now: now)
        items.append(URLQueryItem(name: "metric", value: metric.rawValue))
        items.append(URLQueryItem(name: "limit", value: String(limit)))
        return withQuery(base.appending(path: "api/stats/top"), items)
    }

    /// GET: a `StatsTasksPage` of finished tasks, newest first, narrowed by a non-blank `search`.
    public static func statsTasks(_ base: URL, filters: StatsFilters, search: String?, limit: Int, offset: Int, now: Date = Date()) -> URL {
        var items = filters.queryItems(now: now)
        if let q = search?.trimmingCharacters(in: .whitespacesAndNewlines), !q.isEmpty {
            items.append(URLQueryItem(name: "q", value: q))
        }
        items.append(URLQueryItem(name: "limit", value: String(limit)))
        items.append(URLQueryItem(name: "offset", value: String(offset)))
        return withQuery(base.appending(path: "api/stats/tasks"), items)
    }

    /// Appends `items` with every character but `A-Za-z0-9-._~` percent-encoded, so `+`, `&`
    /// and spaces in an app name or search text reach a Go server intact.
    static func withQuery(_ url: URL, _ items: [URLQueryItem]) -> URL {
        guard !items.isEmpty, var components = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return url }
        let allowed = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~")
        components.percentEncodedQuery = items
            .map { item in
                let value = (item.value ?? "").addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
                return "\(item.name)=\(value)"
            }
            .joined(separator: "&")
        return components.url ?? url
    }
}
```

- [ ] **Step 4: Run to verify it passes**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats`
Expected: PASS (all tests of tasks 1 and 2).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/StatsFilters.swift ios/Sources/ClaudioCore/StatsRoutes.swift ios/Tests/ClaudioCoreTests/StatsFiltersTests.swift ios/Tests/ClaudioCoreTests/StatsRoutesTests.swift
git commit -m "Add stats filters, ranges and route builders"
```

---

### Task 3: Formatting helpers

**Files:**
- Create: `ios/Sources/ClaudioCore/StatsFormat.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsFormatTests.swift`

- [ ] **Step 1: Write the failing tests**

```swift
import Testing
import ClaudioCore

@Test func statsFormatTokens() {
    #expect(StatsFormat.tokens(0) == "0")
    #expect(StatsFormat.tokens(56) == "56")
    #expect(StatsFormat.tokens(15_598) == "15.6k")
    #expect(StatsFormat.tokens(85_128) == "85.1k")
    #expect(StatsFormat.tokens(99_960) == "100k")
    #expect(StatsFormat.tokens(262_012) == "262k")
    #expect(StatsFormat.tokens(1_686_771) == "1.69M")
    #expect(StatsFormat.tokens(12_500_000) == "12.5M")
}

@Test func statsFormatWindow() {
    #expect(StatsFormat.window(1_000_000) == "1M")
    #expect(StatsFormat.window(512_000) == "512k")
    #expect(StatsFormat.window(200_000) == "200k")
    #expect(StatsFormat.window(0) == "unknown")
}

@Test func statsFormatCost() {
    #expect(StatsFormat.cost(nil) == "–")
    #expect(StatsFormat.cost(0) == "$0.00")
    #expect(StatsFormat.cost(0.004) == "<$0.01")
    #expect(StatsFormat.cost(1.2312) == "$1.23")
    #expect(StatsFormat.cost(334.13) == "$334.13")
}

@Test func statsFormatDuration() {
    #expect(StatsFormat.duration(milliseconds: 0) == "0 s")
    #expect(StatsFormat.duration(milliseconds: 500) == "0 s")
    #expect(StatsFormat.duration(milliseconds: 42_000) == "42 s")
    #expect(StatsFormat.duration(milliseconds: 452_000) == "7 m 32 s")
    #expect(StatsFormat.duration(milliseconds: 3_900_000) == "1 h 5 m")
}

@Test func statsFormatContextLabelAndFraction() {
    #expect(StatsFormat.contextLabel(peak: 85_128, window: 1_000_000) == "85.1k / 1M (8.5%)")
    #expect(StatsFormat.contextLabel(peak: 85_128, window: 0) == "85.1k (window unknown)")
    #expect(StatsFormat.contextFraction(peak: 500_000, window: 1_000_000) == 0.5)
    #expect(StatsFormat.contextFraction(peak: 2_000_000, window: 1_000_000) == 1)
    #expect(StatsFormat.contextFraction(peak: 10, window: 0) == nil)
}

@Test func statsFormatContextLevelBoundaries() {
    #expect(StatsFormat.contextLevel(peak: 24_999, window: 100_000) == .low)
    #expect(StatsFormat.contextLevel(peak: 25_000, window: 100_000) == .medium)
    #expect(StatsFormat.contextLevel(peak: 59_999, window: 100_000) == .medium)
    #expect(StatsFormat.contextLevel(peak: 60_000, window: 100_000) == .high)
    #expect(StatsFormat.contextLevel(peak: 5, window: 0) == .unknown)
}

@Test func statsFormatAgentNamesAndHeadline() {
    #expect(StatsFormat.agentName("claude") == "Claude")
    #expect(StatsFormat.agentName("agy") == "agy")
    #expect(StatsFormat.agentName("") == "Unknown")
    #expect(StatsFormat.headline(agent: "claude", model: "claude-opus-5-5", effort: "medium") == "Claude · claude-opus-5-5 · medium")
    #expect(StatsFormat.headline(agent: "agy", model: "", effort: "") == "agy")
}

@Test func statsFormatRequestedVersusObserved() {
    #expect(StatsFormat.requestNote(requested: "opus", observed: "claude-opus-5-5") == "asked opus, ran claude-opus-5-5")
    #expect(StatsFormat.requestNote(requested: "", observed: "claude-opus-5-5") == nil)
    #expect(StatsFormat.requestNote(requested: "x", observed: "x") == nil)
    #expect(StatsFormat.requestNote(requested: "opus", observed: "") == nil)
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter statsFormat`
Expected: FAIL to compile, "cannot find 'StatsFormat' in scope".

- [ ] **Step 3: Write the helpers**

Create `ios/Sources/ClaudioCore/StatsFormat.swift`:

```swift
import Foundation

/// How full a run's context window got (spec option D): the colour of a context bar.
public enum ContextLevel: Hashable, Sendable {
    /// Below 25 % of the window.
    case low
    /// 25 % up to 60 %.
    case medium
    /// 60 % and above.
    case high
    /// The window is not known.
    case unknown
}

/// Pure formatting for the Statistics screen. All numbers use "." decimals whatever the locale,
/// like the rest of the app's technical readouts.
public enum StatsFormat {
    /// 56, 15.6k, 262k, 1.69M, 12.5M.
    public static func tokens(_ n: Int64) -> String {
        if n < 1000 { return String(n) }
        if n < 999_500 {
            let k = Double(n) / 1000
            return k < 99.95 ? String(format: "%.1fk", k) : String(format: "%.0fk", k)
        }
        let m = Double(n) / 1_000_000
        return m < 10 ? String(format: "%.2fM", m) : String(format: "%.1fM", m)
    }

    /// A context window: 1M, 512k, or "unknown" for 0.
    public static func window(_ n: Int64) -> String {
        if n <= 0 { return "unknown" }
        if n % 1_000_000 == 0 { return "\(n / 1_000_000)M" }
        if n % 1000 == 0 { return "\(n / 1000)k" }
        return tokens(n)
    }

    /// An API-equivalent dollar figure; "–" when unknown.
    public static func cost(_ usd: Double?) -> String {
        guard let usd else { return "–" }
        if usd > 0, usd < 0.01 { return "<$0.01" }
        return String(format: "$%.2f", usd)
    }

    /// 42 s, 7 m 32 s, 1 h 5 m.
    public static func duration(milliseconds: Int64) -> String {
        let total = max(0, milliseconds) / 1000
        if total < 60 { return "\(total) s" }
        if total < 3600 { return "\(total / 60) m \(total % 60) s" }
        return "\(total / 3600) h \((total % 3600) / 60) m"
    }

    /// peak / window clamped to 0...1; nil when the window is unknown.
    public static func contextFraction(peak: Int64, window: Int64) -> Double? {
        guard window > 0 else { return nil }
        return min(1, max(0, Double(peak) / Double(window)))
    }

    /// "85.1k / 1M (8.5%)", or "85.1k (window unknown)".
    public static func contextLabel(peak: Int64, window: Int64) -> String {
        guard window > 0 else { return "\(tokens(peak)) (window unknown)" }
        // The percentage is unclamped on purpose: a peak above the table's window shows as >100 %.
        let percent = Double(peak) / Double(window) * 100
        return "\(tokens(peak)) / \(StatsFormat.window(window)) (\(String(format: "%.1f", percent))%)"
    }

    public static func contextLevel(peak: Int64, window: Int64) -> ContextLevel {
        guard window > 0 else { return .unknown }
        if peak * 4 < window { return .low }
        if peak * 100 < window * 60 { return .medium }
        return .high
    }

    /// Claude, agy, or Unknown for an empty value.
    public static func agentName(_ agent: String) -> String {
        switch agent {
        case "claude": "Claude"
        case "": "Unknown"
        default: agent
        }
    }

    /// "Claude · claude-opus-5-5 · medium", leaving out what is empty.
    public static func headline(agent: String, model: String, effort: String) -> String {
        [agent.isEmpty ? "" : agentName(agent), model, effort].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// "asked opus, ran claude-opus-5-5" when the runner asked for something else; nil otherwise.
    public static func requestNote(requested: String, observed: String) -> String? {
        guard !requested.isEmpty, !observed.isEmpty, requested != observed else { return nil }
        return "asked \(requested), ran \(observed)"
    }
}
```

- [ ] **Step 4: Run to verify it passes**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter statsFormat`
Expected: PASS (8 tests).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/StatsFormat.swift ios/Tests/ClaudioCoreTests/StatsFormatTests.swift
git commit -m "Add Statistics formatting helpers and context levels"
```

---

### Task 4: Aggregation helpers

**Files:**
- Create: `ios/Sources/ClaudioCore/StatsAggregation.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift`

- [ ] **Step 1: Write the failing tests**

```swift
import Foundation
import Testing
import ClaudioCore

private func day(_ key: String) -> Date { StatsDay.date(from: key)! }

@Test func statsAggStacksOneSeriesPerModelSortedByDayThenModel() {
    let opus = StatsSeries(model: "claude-opus-5-5", groups: [
        StatsGroup(key: "2026-12-21", inputTokens: 10, outputTokens: 20, cacheReadTokens: 30, cacheWriteTokens: 40, costUsd: 2),
    ])
    let sonnet = StatsSeries(model: "claude-sonnet-5-5", groups: [
        StatsGroup(key: "2026-12-22", inputTokens: 5),
        StatsGroup(key: "2026-12-21", inputTokens: 50, costUsd: 1),
        StatsGroup(key: "not-a-day", inputTokens: 999),
    ])
    let tokens = StatsAggregation.stackedPoints(series: [sonnet, opus], metric: .tokens)
    #expect(tokens.map(\.model) == ["claude-opus-5-5", "claude-sonnet-5-5", "claude-sonnet-5-5"])
    #expect(tokens.map(\.value) == [100, 50, 5])
    #expect(tokens.map(\.day) == [day("2026-12-21"), day("2026-12-21"), day("2026-12-22")])
    let cost = StatsAggregation.stackedPoints(series: [sonnet, opus], metric: .cost)
    #expect(cost.map(\.value) == [2, 1, 0])
}

@Test func statsAggAgentSharesSplitByTokens() {
    let groups = [
        StatsGroup(key: "agy", tasks: 2, inputTokens: 100),
        StatsGroup(key: "claude", tasks: 8, inputTokens: 300),
    ]
    let shares = StatsAggregation.agentShares(groups)
    #expect(shares.map(\.agent) == ["claude", "agy"])
    #expect(shares.map(\.name) == ["Claude", "agy"])
    #expect(shares[0].fraction == 0.75)
    #expect(shares[0].tasks == 8)
    #expect(shares[1].tokens == 100)
    #expect(StatsAggregation.agentShares([StatsGroup(key: "claude")]).first?.fraction == 0)
}

@Test func statsAggModelRowsSortByTokensThenKey() {
    let rows = StatsAggregation.modelRows([
        StatsGroup(key: "b", inputTokens: 5), StatsGroup(key: "a", inputTokens: 5), StatsGroup(key: "c", inputTokens: 9),
    ])
    #expect(rows.map(\.key) == ["c", "a", "b"])
}

@Test func statsAggContextBinsCountPeaksPerBand() {
    let bins = StatsAggregation.contextBins(peaks: [34_083, 68_046, 70_000, 139_619, 0])
    #expect(bins.map(\.count) == [1, 2, 1])
    #expect(bins.map(\.lower) == [0, 50_000, 100_000])
    #expect(bins.map(\.upper) == [50_000, 100_000, 150_000])
    #expect(bins.map(\.label) == ["0–50k", "50–100k", "100–150k"])
    #expect(StatsAggregation.contextBins(peaks: [50_000]).map(\.count) == [0, 1])
    #expect(StatsAggregation.contextBins(peaks: [0, -1]).isEmpty)
}

@Test func statsAggContextBinsKeepEmptyBandsBetween() {
    let bins = StatsAggregation.contextBins(peaks: [10_000, 210_000])
    #expect(bins.map(\.count) == [1, 0, 0, 0, 1])
}

@Test func statsAggWindowRuleOnlyWhenInsideTheBins() {
    let bins = StatsAggregation.contextBins(peaks: [34_083, 262_012])
    #expect(StatsAggregation.windowRule(window: 300_000, bins: bins) == 300_000)
    #expect(StatsAggregation.windowRule(window: 1_000_000, bins: bins) == nil)
    #expect(StatsAggregation.windowRule(window: 0, bins: bins) == nil)
    #expect(StatsAggregation.windowRule(window: 100_000, bins: []) == nil)
}

@Test func statsAggCommonWindowIsTheMostFrequentKnownOne() {
    #expect(StatsAggregation.commonWindow([1_000_000, 0, 512_000, 1_000_000]) == 1_000_000)
    #expect(StatsAggregation.commonWindow([512_000, 1_000_000]) == 1_000_000)
    #expect(StatsAggregation.commonWindow([0, 0]) == 0)
    #expect(StatsAggregation.commonWindow([]) == 0)
}

@Test func statsAggKPITilesFormatTheTotals() {
    let totals = StatsGroup(tasks: 12, inputTokens: 10, outputTokens: 3_475_607, cacheReadTokens: 1_000_000,
                            cacheWriteTokens: 0, costUsd: 334.13, medianPeakContext: 68_046, maxPeakContext: 262_012)
    let tiles = StatsAggregation.kpiTiles(totals: totals)
    #expect(tiles.map(\.id) == ["tasks", "output", "tokens", "cost", "median"])
    #expect(tiles.map(\.value) == ["12", "3.48M", "4.48M", "$334.13", "68.0k"])
    #expect(tiles.map(\.title) == ["Tasks run", "Output tokens", "Total tokens", "API-equivalent cost", "Median peak context"])
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter statsAgg`
Expected: FAIL to compile, "cannot find 'StatsAggregation' in scope".

- [ ] **Step 3: Write the helpers**

Create `ios/Sources/ClaudioCore/StatsAggregation.swift`:

```swift
import Foundation

extension StatsGroup {
    /// What a chart bar plots for this group.
    public func value(for metric: StatsMetric) -> Double {
        switch metric {
        case .tokens: Double(totalTokens)
        case .cost: costUsd ?? 0
        }
    }
}

/// The per-day (or per-week) rows of one model, from `GET /api/stats?group_by=day&model=<id>`.
public struct StatsSeries: Hashable, Sendable {
    public var model: String
    public var groups: [StatsGroup]

    public init(model: String, groups: [StatsGroup]) {
        self.model = model
        self.groups = groups
    }
}

/// One bar segment of the stacked chart.
public struct StatsChartPoint: Hashable, Sendable, Identifiable {
    public var day: Date
    public var model: String
    public var value: Double

    public var id: String { "\(model)|\(day.timeIntervalSince1970)" }

    public init(day: Date, model: String, value: Double) {
        self.day = day
        self.model = model
        self.value = value
    }
}

/// One agent's slice of the split bar.
public struct AgentShare: Hashable, Sendable, Identifiable {
    public var agent: String
    public var tasks: Int
    public var tokens: Int64
    /// Of all tokens; 0 when there are none.
    public var fraction: Double

    public var id: String { agent }
    public var name: String { StatsFormat.agentName(agent) }

    public init(agent: String, tasks: Int, tokens: Int64, fraction: Double) {
        self.agent = agent
        self.tasks = tasks
        self.tokens = tokens
        self.fraction = fraction
    }
}

/// One band of the context histogram: peaks in `lower ..< upper`.
public struct ContextBin: Hashable, Sendable, Identifiable {
    public var lower: Int64
    public var upper: Int64
    public var count: Int

    public var id: Int64 { lower }
    /// "50–100k".
    public var label: String { "\(lower / 1000)–\(upper / 1000)k" }

    public init(lower: Int64, upper: Int64, count: Int) {
        self.lower = lower
        self.upper = upper
        self.count = count
    }
}

/// A KPI tile of the Statistics screen.
public struct KPITile: Hashable, Sendable, Identifiable {
    public var id: String
    public var title: String
    public var value: String

    public init(id: String, title: String, value: String) {
        self.id = id
        self.title = title
        self.value = value
    }
}

/// Pure shaping of stats responses into what the Statistics screen draws.
public enum StatsAggregation {
    /// Every series' rows as bar segments, oldest day first, models in name order within a day.
    /// Rows whose key is not a UTC day are skipped.
    public static func stackedPoints(series: [StatsSeries], metric: StatsMetric) -> [StatsChartPoint] {
        var points: [StatsChartPoint] = []
        for s in series {
            for group in s.groups {
                guard let key = group.key, let day = StatsDay.date(from: key) else { continue }
                points.append(StatsChartPoint(day: day, model: s.model, value: group.value(for: metric)))
            }
        }
        return points.sorted { ($0.day, $0.model) < ($1.day, $1.model) }
    }

    /// The agent groups as shares of all tokens, biggest first.
    public static func agentShares(_ groups: [StatsGroup]) -> [AgentShare] {
        let all = groups.reduce(Int64(0)) { $0 + $1.totalTokens }
        return groups
            .map { g in
                AgentShare(agent: g.key ?? "", tasks: g.tasks, tokens: g.totalTokens,
                           fraction: all > 0 ? Double(g.totalTokens) / Double(all) : 0)
            }
            .sorted { ($1.tokens, $0.agent) < ($0.tokens, $1.agent) }
    }

    /// The model groups for the table: most tokens first, ties by name.
    public static func modelRows(_ groups: [StatsGroup]) -> [StatsGroup] {
        groups.sorted { ($1.totalTokens, $0.key ?? "") < ($0.totalTokens, $1.key ?? "") }
    }

    /// Peaks counted per `band` tokens (50k by default) from 0 up to the largest peak, empty bands
    /// kept. Peaks of 0 or less (unknown) are ignored.
    public static func contextBins(peaks: [Int64], band: Int64 = 50_000) -> [ContextBin] {
        let known = peaks.filter { $0 > 0 }
        guard let top = known.max(), band > 0 else { return [] }
        var counts = [Int](repeating: 0, count: Int(top / band) + 1)
        for peak in known { counts[Int(peak / band)] += 1 }
        return counts.enumerated().map { index, count in
            ContextBin(lower: Int64(index) * band, upper: Int64(index + 1) * band, count: count)
        }
    }

    /// The window as a rule line, only when it falls inside the histogram's range.
    public static func windowRule(window: Int64, bins: [ContextBin]) -> Int64? {
        guard window > 0, let last = bins.last, window <= last.upper else { return nil }
        return window
    }

    /// The most frequent known (non-zero) window; the larger one on a tie; 0 when none is known.
    public static func commonWindow(_ windows: [Int64]) -> Int64 {
        var counts: [Int64: Int] = [:]
        for w in windows where w > 0 { counts[w, default: 0] += 1 }
        return counts.max { ($0.value, $0.key) < ($1.value, $1.key) }?.key ?? 0
    }

    /// Tasks run, output tokens, total tokens, API-equivalent cost, median peak context.
    public static func kpiTiles(totals: StatsGroup) -> [KPITile] {
        [
            KPITile(id: "tasks", title: "Tasks run", value: String(totals.tasks)),
            KPITile(id: "output", title: "Output tokens", value: StatsFormat.tokens(totals.outputTokens)),
            KPITile(id: "tokens", title: "Total tokens", value: StatsFormat.tokens(totals.totalTokens)),
            KPITile(id: "cost", title: "API-equivalent cost", value: StatsFormat.cost(totals.costUsd)),
            KPITile(id: "median", title: "Median peak context", value: StatsFormat.tokens(totals.medianPeakContext)),
        ]
    }
}
```

Check the expected KPI numbers while typing: total tokens = 10 + 3,475,607 + 1,000,000 = 4,475,617 → "4.48M" ✓; output 3,475,607 → "3.48M" ✓; median 68,046 → 68.046 → "68.0k" ✓.

- [ ] **Step 4: Run to verify it passes**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter statsAgg`
Expected: PASS (8 tests). Then run the whole core suite: `cd ios && CLAUDIO_CORE_ONLY=1 swift test` and expect every test to pass.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/StatsAggregation.swift ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift
git commit -m "Add Statistics aggregation helpers: chart points, bins, KPI tiles"
```

---

### Task 5: APIClient and InboxStore calls

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift` (add after `agentSettings`/`updateAgentSettings`, before `sendJSON`, around line 256)
- Modify: `ios/Sources/Claudio/InboxStore.swift` (add after `updateAgentSettings`, around line 636)

No unit test is possible for these (they use `URLSession`); the URL logic they use is tested in Task 2. The build check is the verification.

- [ ] **Step 1: Add the client calls**

In `APIClient.swift`, before `private func sendJSON`:

```swift
    /// The task's runs, oldest first. An older server without the route answers 404: no runs.
    func taskRuns(_ id: Int64) async throws -> [TaskRun] {
        try await getOptional([TaskRun].self, APIRoutes.taskRuns(baseURL, id: id)) ?? []
    }

    /// Aggregate statistics, or nil when the server is too old to have `/api/stats`.
    func stats(_ filters: StatsFilters, groupBy: StatsGroupBy?, now: Date = Date()) async throws -> StatsResponse? {
        try await getOptional(StatsResponse.self, APIRoutes.stats(baseURL, filters: filters, groupBy: groupBy, now: now))
    }

    /// The leaderboard for a metric, or nil on an older server.
    func statsTop(_ filters: StatsFilters, metric: StatsTopMetric, limit: Int, now: Date = Date()) async throws -> [TopTask]? {
        try await getOptional([TopTask].self, APIRoutes.statsTop(baseURL, filters: filters, metric: metric, limit: limit, now: now))
    }

    /// One page of finished tasks with their run stats, or nil on an older server.
    func statsTasks(_ filters: StatsFilters, search: String?, limit: Int, offset: Int, now: Date = Date()) async throws -> StatsTasksPage? {
        try await getOptional(StatsTasksPage.self, APIRoutes.statsTasks(baseURL, filters: filters, search: search, limit: limit, offset: offset, now: now))
    }

    /// GET and decode; nil on a 404 (the server does not have the route yet).
    private func getOptional<T: Decodable>(_ type: T.Type, _ url: URL) async throws -> T? {
        let (data, response) = try await URLSession.shared.data(from: url)
        if let http = response as? HTTPURLResponse, http.statusCode == 404 { return nil }
        try check(response, data)
        return try JSON.decoder.decode(T.self, from: data)
    }
```

- [ ] **Step 2: Add the store passthroughs**

In `InboxStore.swift`, after `updateAgentSettings`:

```swift
    /// The Statistics screen's calls. They return nil when the server has no statistics routes.
    func stats(_ filters: StatsFilters, groupBy: StatsGroupBy?) async throws -> StatsResponse? {
        try await client.stats(filters, groupBy: groupBy)
    }

    func statsTop(_ filters: StatsFilters, metric: StatsTopMetric, limit: Int) async throws -> [TopTask]? {
        try await client.statsTop(filters, metric: metric, limit: limit)
    }

    func statsTasks(_ filters: StatsFilters, search: String?, limit: Int, offset: Int) async throws -> StatsTasksPage? {
        try await client.statsTasks(filters, search: search, limit: limit, offset: offset)
    }

    /// The per-task run page.
    func taskRuns(_ id: Int64) async throws -> [TaskRun] {
        try await client.taskRuns(id)
    }

    /// The projects of an app, for the Statistics project chip.
    func statsProjects(app: String) async throws -> [Project] {
        try await client.projects(app: app)
    }
```

Confirm `Project` has `id: Int64` and `title: String` first: `grep -rn "struct Project" ios/Sources/ClaudioCore`. If the field is named differently, use that name in Task 7 and Task 9.

- [ ] **Step 3: Build check**

Run (on PC-linux): `cd ios && ./build.sh`
Expected: build succeeds (no new warnings about Sendable).

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/InboxStore.swift
git commit -m "Add stats and task runs calls to APIClient and InboxStore"
```

---

### Task 6: StatisticsModel (what the screen holds and fetches)

**Files:**
- Create: `ios/Sources/Claudio/Statistics/StatisticsModel.swift`

- [ ] **Step 1: Write the model**

```swift
import Foundation
import Observation
import ClaudioCore

/// Everything the Statistics screen shows, fetched through the InboxStore. A generation counter
/// drops the answers of a reload that a newer one superseded (filters change faster than the
/// network answers).
@MainActor @Observable
final class StatisticsModel {
    enum Phase: Equatable {
        case loading
        case loaded
        /// The server has no statistics routes (404).
        case unsupported
        case failed(String)
    }

    /// The Statistics screen's page size for the task search.
    static let pageSize = 50
    /// How many recent tasks the context histogram is built from.
    static let histogramSample = 200

    var filters = StatsFilters()
    var metric: StatsMetric = .tokens
    var topMetric: StatsTopMetric = .cost
    var searchText = ""

    private(set) var phase: Phase = .loading
    private(set) var totals = StatsGroup.empty
    private(set) var agentShares: [AgentShare] = []
    private(set) var modelRows: [StatsGroup] = []
    private(set) var series: [StatsSeries] = []
    private(set) var top: [TopTask] = []
    private(set) var tasks: [StatsTask] = []
    private(set) var tasksTotal = 0
    private(set) var peaks: [Int64] = []
    private(set) var peaksTotal = 0
    private(set) var commonWindow: Int64 = 0
    private(set) var projects: [Project] = []
    /// Every model seen so far, so the model chip keeps its options while one model is selected.
    private(set) var knownModels: [String] = []

    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var loadedSearch = ""
    @ObservationIgnored private var projectsApp: String?

    var hasData: Bool { totals.tasks > 0 || !tasks.isEmpty }

    /// Chart segments for the chosen metric.
    var chartPoints: [StatsChartPoint] { StatsAggregation.stackedPoints(series: series, metric: metric) }
    var bins: [ContextBin] { StatsAggregation.contextBins(peaks: peaks) }
    var windowRule: Int64? { StatsAggregation.windowRule(window: commonWindow, bins: bins) }
    var kpis: [KPITile] { StatsAggregation.kpiTiles(totals: totals) }
    var hasMoreTasks: Bool { tasks.count < tasksTotal }

    /// Reloads everything for the current filters and search.
    func reload(_ store: InboxStore) async {
        generation += 1
        let gen = generation
        let filters = filters
        let topMetric = topMetric
        let search = searchText
        do {
            guard let byAgent = try await store.stats(filters, groupBy: .agent),
                  let byModel = try await store.stats(filters, groupBy: .model) else {
                if gen == generation { phase = .unsupported }
                return
            }
            var perModel: [StatsSeries] = []
            for row in byModel.groups {
                guard let key = row.key else { continue }
                var f = filters
                f.model = key
                if let days = try await store.stats(f, groupBy: filters.range.chartGroupBy) {
                    perModel.append(StatsSeries(model: key, groups: days.groups))
                }
            }
            let topRows = try await store.statsTop(filters, metric: topMetric, limit: 20) ?? []
            let sample = try await store.statsTasks(filters, search: nil, limit: Self.histogramSample, offset: 0)
            let page = try await store.statsTasks(filters, search: search, limit: Self.pageSize, offset: 0)
            var appProjects = self.projects
            if let app = filters.app, app != projectsApp {
                appProjects = (try? await store.statsProjects(app: app)) ?? []
            } else if filters.app == nil {
                appProjects = []
            }
            guard gen == generation else { return }
            totals = byAgent.totals
            agentShares = StatsAggregation.agentShares(byAgent.groups)
            modelRows = StatsAggregation.modelRows(byModel.groups)
            knownModels = Array(Set(knownModels).union(byModel.groups.compactMap(\.key))).sorted()
            series = perModel
            top = topRows
            peaks = (sample?.tasks ?? []).map(\.runStats.peakContextTokens)
            peaksTotal = sample?.total ?? 0
            commonWindow = StatsAggregation.commonWindow((sample?.tasks ?? []).map(\.runStats.contextWindow))
            tasks = page?.tasks ?? []
            tasksTotal = page?.total ?? 0
            loadedSearch = search
            projects = appProjects
            projectsApp = filters.app
            phase = .loaded
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }

    /// Reloads only the leaderboard (the metric picker changed).
    func reloadTop(_ store: InboxStore) async {
        let gen = generation
        let rows = (try? await store.statsTop(filters, metric: topMetric, limit: 20)) ?? nil
        guard gen == generation, let rows else { return }
        top = rows
    }

    /// Reloads only the task list for the search text, skipping a search it already shows.
    func reloadTasks(_ store: InboxStore) async {
        let search = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard search != loadedSearch else { return }
        let gen = generation
        do {
            guard let page = try await store.statsTasks(filters, search: search, limit: Self.pageSize, offset: 0),
                  gen == generation, search == searchText.trimmingCharacters(in: .whitespacesAndNewlines) else { return }
            tasks = page.tasks
            tasksTotal = page.total
            loadedSearch = search
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }

    /// Appends the next page of the task list.
    func loadMoreTasks(_ store: InboxStore) async {
        let gen = generation
        let search = loadedSearch
        guard let page = try? await store.statsTasks(filters, search: search, limit: Self.pageSize, offset: tasks.count),
              gen == generation, search == loadedSearch else { return }
        let known = Set(tasks.map(\.id))
        tasks += page.tasks.filter { !known.contains($0.id) }
        tasksTotal = page.total
    }

    /// Clears the project chip (used when the app chip changes).
    func selectApp(_ app: String?) {
        filters.selectApp(app)
    }
}
```

Note for the implementer: `phase = .failed` on a later page error replaces the screen content; keep it, the pull-to-refresh recovers. If `Project`'s identifier field differs from `id`, nothing in this file depends on it.

- [ ] **Step 2: Build check**

Run (PC-linux): `cd ios && ./build.sh`
Expected: succeeds.

- [ ] **Step 3: Commit**

```bash
git add ios/Sources/Claudio/Statistics/StatisticsModel.swift
git commit -m "Add StatisticsModel holding the Statistics screen data"
```

---

### Task 7: ContextBar, filter bar and KPI tiles

**Files:**
- Create: `ios/Sources/Claudio/Statistics/ContextBar.swift`
- Create: `ios/Sources/Claudio/Statistics/StatisticsFilterBar.swift`
- Create: `ios/Sources/Claudio/Statistics/StatisticsKPIGrid.swift`

- [ ] **Step 1: ContextBar (option D)**

```swift
import SwiftUI
import ClaudioCore

extension ContextLevel {
    /// green below 25 %, amber below 60 %, red above, grey when the window is unknown.
    var color: Color {
        switch self {
        case .low: .green
        case .medium: .orange
        case .high: .red
        case .unknown: .gray
        }
    }
}

/// A thin bar of peak context over the model's window. Used only on Statistics rows (spec D9).
struct ContextBar: View {
    var peak: Int64
    var window: Int64

    var body: some View {
        let fraction = StatsFormat.contextFraction(peak: peak, window: window) ?? 0
        let level = StatsFormat.contextLevel(peak: peak, window: window)
        GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule().fill(.quaternary)
                Capsule().fill(level.color).frame(width: max(2, geo.size.width * fraction))
            }
        }
        .frame(height: 4)
        .accessibilityElement()
        .accessibilityLabel("Peak context")
        .accessibilityValue(StatsFormat.contextLabel(peak: peak, window: window))
    }
}

#Preview {
    VStack(alignment: .leading, spacing: 12) {
        ContextBar(peak: 85_128, window: 1_000_000)
        ContextBar(peak: 262_012, window: 512_000)
        ContextBar(peak: 450_000, window: 512_000)
        ContextBar(peak: 85_128, window: 0)
    }
    .padding()
}
```

- [ ] **Step 2: Filter bar (range picker and chips)**

```swift
import SwiftUI
import ClaudioCore

/// The range picker and the app, project, agent and model chips. Each chip is a menu with "All".
struct StatisticsFilterBar: View {
    @Environment(InboxStore.self) private var store
    @Bindable var model: StatisticsModel

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Picker("Range", selection: $model.filters.range) {
                ForEach(StatsRange.allCases, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.segmented)

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    chip("App", value: model.filters.app, options: store.apps.map(\.app).sorted()) { model.selectApp($0) }
                    if model.filters.app != nil, !model.projects.isEmpty {
                        chip("Project", value: model.projects.first { $0.id == model.filters.projectID }?.title,
                             options: model.projects.map(\.title)) { title in
                            model.filters.projectID = model.projects.first { $0.title == title }?.id
                        }
                    }
                    chip("Agent", value: model.filters.agent.map(StatsFormat.agentName), options: StatsFilters.agents.map(StatsFormat.agentName)) { name in
                        model.filters.agent = StatsFilters.agents.first { StatsFormat.agentName($0) == name }
                    }
                    chip("Model", value: model.filters.model, options: model.knownModels) { model.filters.model = $0 }
                    if model.filters.hasFilters {
                        Button("Clear") { model.filters = model.filters.cleared() }
                            .font(.footnote)
                    }
                }
            }
        }
        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
    }

    private func chip(_ title: String, value: String?, options: [String], select: @escaping (String?) -> Void) -> some View {
        Menu {
            Button("All") { select(nil) }
            ForEach(options, id: \.self) { option in
                Button {
                    select(option)
                } label: {
                    if option == value { Label(option, systemImage: "checkmark") } else { Text(option) }
                }
            }
        } label: {
            HStack(spacing: 4) {
                Text(value ?? title)
                Image(systemName: "chevron.down").font(.caption2)
            }
            .font(.footnote)
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(value == nil ? Color.secondary.opacity(0.15) : Color.accentColor.opacity(0.25), in: Capsule())
        }
        .disabled(options.isEmpty)
    }
}
```

If `Project`'s title field has another name (Task 5 check), use it here.

- [ ] **Step 3: KPI tiles**

```swift
import SwiftUI
import ClaudioCore

/// Tasks run, output tokens, total tokens, API-equivalent cost, median peak context.
struct StatisticsKPIGrid: View {
    var tiles: [KPITile]

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 140), spacing: 10)], spacing: 10) {
            ForEach(tiles) { tile in
                VStack(alignment: .leading, spacing: 2) {
                    Text(tile.value)
                        .font(.title3.weight(.semibold))
                        .monospacedDigit()
                        .minimumScaleFactor(0.7)
                        .lineLimit(1)
                    Text(tile.title)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(10)
                .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 10))
            }
        }
        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
    }
}

#Preview {
    StatisticsKPIGrid(tiles: StatsAggregation.kpiTiles(totals: StatsGroup(
        tasks: 243, inputTokens: 40_000, outputTokens: 3_475_607, cacheReadTokens: 90_000_000,
        cacheWriteTokens: 4_000_000, costUsd: 334.13, medianPeakContext: 68_046, maxPeakContext: 262_012)))
        .padding()
}
```

- [ ] **Step 4: Build check**

Run (PC-linux): `cd ios && ./build.sh`
Expected: succeeds.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/Statistics/ContextBar.swift ios/Sources/Claudio/Statistics/StatisticsFilterBar.swift ios/Sources/Claudio/Statistics/StatisticsKPIGrid.swift
git commit -m "Add Statistics context bar, filter chips and KPI tiles"
```

---

### Task 8: Charts (tokens/cost, agent split, model table, context histogram)

**Files:**
- Create: `ios/Sources/Claudio/Statistics/StatisticsCharts.swift`

- [ ] **Step 1: Write the chart views**

```swift
import Charts
import SwiftUI
import ClaudioCore

/// Tokens or cost per day (per week for All), stacked by model, with the tokens ⇄ cost toggle.
struct UsageChartSection: View {
    @Bindable var model: StatisticsModel

    var body: some View {
        Section {
            Picker("Metric", selection: $model.metric) {
                ForEach(StatsMetric.allCases, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.segmented)
            if model.chartPoints.isEmpty {
                Text("No runs in this range.").foregroundStyle(.secondary)
            } else {
                Chart(model.chartPoints) { point in
                    BarMark(
                        x: .value("Day", point.day, unit: model.filters.range.chartUnit),
                        y: .value(model.metric.title, point.value)
                    )
                    .foregroundStyle(by: .value("Model", point.model))
                }
                .chartYAxis {
                    AxisMarks { value in
                        AxisGridLine()
                        AxisValueLabel {
                            if let v = value.as(Double.self) {
                                Text(model.metric == .tokens ? StatsFormat.tokens(Int64(v)) : StatsFormat.cost(v))
                            }
                        }
                    }
                }
                .frame(height: 200)
            }
        } header: {
            Text(model.metric == .tokens ? "Tokens per \(model.filters.range == .all ? "week" : "day")" : "API-equivalent cost per \(model.filters.range == .all ? "week" : "day")")
        }
    }
}

/// Claude vs agy: one split bar, then a line per agent.
struct AgentSplitSection: View {
    var shares: [AgentShare]

    var body: some View {
        Section("Agents") {
            if shares.isEmpty {
                Text("No runs in this range.").foregroundStyle(.secondary)
            } else {
                Chart(shares) { share in
                    BarMark(x: .value("Tokens", share.tokens), stacking: .normalized)
                        .foregroundStyle(by: .value("Agent", share.name))
                }
                .chartXAxis(.hidden)
                .frame(height: 28)
                ForEach(shares) { share in
                    HStack {
                        Text(share.name)
                        Spacer()
                        Text("\(share.tasks) tasks · \(StatsFormat.tokens(share.tokens)) tokens")
                            .foregroundStyle(.secondary)
                            .monospacedDigit()
                    }
                    .font(.footnote)
                }
            }
        }
    }
}

/// One line per model: tasks, tokens, cost.
struct ModelTableSection: View {
    var rows: [StatsGroup]

    var body: some View {
        Section("Models") {
            if rows.isEmpty {
                Text("No runs in this range.").foregroundStyle(.secondary)
            }
            ForEach(rows) { row in
                VStack(alignment: .leading, spacing: 2) {
                    Text(row.key ?? "unknown").font(.subheadline)
                    Text("\(row.tasks) tasks · \(StatsFormat.tokens(row.totalTokens)) tokens · \(StatsFormat.cost(row.costUsd))")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                }
            }
        }
    }
}

/// How many tasks peaked in each 50k band, with the window as a rule line when it is in range.
struct ContextHistogramSection: View {
    var bins: [ContextBin]
    var rule: Int64?
    var window: Int64
    var sampled: Int
    var total: Int

    var body: some View {
        Section {
            if bins.isEmpty {
                Text("No context data in this range.").foregroundStyle(.secondary)
            } else {
                Chart {
                    ForEach(bins) { bin in
                        BarMark(
                            xStart: .value("From", bin.lower),
                            xEnd: .value("To", bin.upper),
                            y: .value("Tasks", bin.count)
                        )
                    }
                    if let rule {
                        RuleMark(x: .value("Window", rule))
                            .foregroundStyle(.red)
                            .annotation(position: .top, alignment: .trailing) {
                                Text("window \(StatsFormat.window(rule))").font(.caption2).foregroundStyle(.red)
                            }
                    }
                }
                .chartXAxis {
                    AxisMarks { value in
                        AxisGridLine()
                        AxisValueLabel {
                            if let v = value.as(Int64.self) { Text(StatsFormat.tokens(v)) }
                        }
                    }
                }
                .frame(height: 160)
                if rule == nil, window > 0 {
                    Text("Window: \(StatsFormat.window(window)), beyond the largest peak.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            }
        } header: {
            Text("Peak context per task")
        } footer: {
            if total > sampled { Text("Latest \(sampled) of \(total) tasks.") }
        }
    }
}
```

- [ ] **Step 2: Build check**

Run (PC-linux): `cd ios && ./build.sh`
Expected: succeeds. If linking fails because `Charts` is unavailable in xtool's SDK, stop and report it: the spec assumes Swift Charts is in the SDK, so a failure here changes the design (fallback: draw bars with `Shape`s), and the plan's later tasks only depend on this file.

- [ ] **Step 3: Commit**

```bash
git add ios/Sources/Claudio/Statistics/StatisticsCharts.swift
git commit -m "Add Statistics charts: usage by model, agent split, model table, context histogram"
```

---

### Task 9: Leaderboard, task search rows and the per-task run page

**Files:**
- Create: `ios/Sources/Claudio/Statistics/StatisticsTaskRows.swift`
- Create: `ios/Sources/Claudio/Statistics/TaskRunView.swift`

- [ ] **Step 1: The shared row, the leaderboard and the task search**

`StatisticsTaskRows.swift`:

```swift
import SwiftUI
import ClaudioCore

/// A task row of the leaderboard or the task search: title, where it lives, one headline number,
/// and the context bar. A tap opens the task's run page.
struct StatsTaskRow: View {
    var task: StatsTaskRef
    var stats: RunStats
    var trailing: String

    var body: some View {
        NavigationLink {
            TaskRunView(task: task)
        } label: {
            VStack(alignment: .leading, spacing: 4) {
                HStack(alignment: .firstTextBaseline) {
                    Text(task.title).font(.subheadline).lineLimit(2)
                    Spacer(minLength: 8)
                    Text(trailing).font(.subheadline.weight(.semibold)).monospacedDigit()
                }
                Text([task.app, task.projectTitle].compactMap { $0 }.joined(separator: " · "))
                    .font(.caption).foregroundStyle(.secondary)
                ContextBar(peak: stats.peakContextTokens, window: stats.contextWindow)
                Text(StatsFormat.contextLabel(peak: stats.peakContextTokens, window: stats.contextWindow))
                    .font(.caption2).foregroundStyle(.secondary).monospacedDigit()
            }
            .padding(.vertical, 2)
        }
    }
}

extension StatsTopMetric {
    /// The number a leaderboard row shows for this metric.
    func value(of stats: RunStats) -> String {
        switch self {
        case .cost: StatsFormat.cost(stats.costUsd)
        case .tokens: StatsFormat.tokens(stats.totalTokens)
        case .output: StatsFormat.tokens(stats.outputTokens)
        case .peakContext: StatsFormat.tokens(stats.peakContextTokens)
        case .duration: StatsFormat.duration(milliseconds: stats.durationMs)
        }
    }
}

/// The leaderboard (option C): the top 20 tasks for a metric.
struct LeaderboardSection: View {
    @Environment(InboxStore.self) private var store
    @Bindable var model: StatisticsModel

    var body: some View {
        Section {
            Picker("Rank by", selection: $model.topMetric) {
                ForEach(StatsTopMetric.allCases, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.menu)
            .onChange(of: model.topMetric) { Task { await model.reloadTop(store) } }
            if model.top.isEmpty {
                Text("No finished tasks with runs in this range.").foregroundStyle(.secondary)
            }
            ForEach(model.top) { row in
                StatsTaskRow(task: row.task, stats: row.runStats, trailing: model.topMetric.value(of: row.runStats))
            }
        } header: {
            Text(model.topMetric.leaderboardTitle)
        }
    }
}

/// The task search (option B): finished tasks with their cost and context, newest first.
struct TaskSearchSection: View {
    @Environment(InboxStore.self) private var store
    var model: StatisticsModel

    var body: some View {
        Section {
            if model.tasks.isEmpty {
                Text(model.searchText.isEmpty ? "No finished tasks with runs." : "No task matches.")
                    .foregroundStyle(.secondary)
            }
            ForEach(model.tasks) { row in
                StatsTaskRow(task: row.task, stats: row.runStats, trailing: StatsFormat.cost(row.runStats.costUsd))
            }
            if model.hasMoreTasks {
                Button("Load more (\(model.tasks.count) of \(model.tasksTotal))") {
                    Task { await model.loadMoreTasks(store) }
                }
            }
        } header: {
            Text("Tasks")
        }
    }
}
```

- [ ] **Step 2: The per-task run page (option A)**

`TaskRunView.swift`:

```swift
import SwiftUI
import ClaudioCore

/// A task's runs: agent, model, effort, tokens, cost, context bar and subagents (spec option A).
/// Loads on appear; "Open task" goes to the normal task details (no link the other way).
struct TaskRunView: View {
    @Environment(InboxStore.self) private var store
    var task: StatsTaskRef

    @State private var runs: [TaskRun]?
    @State private var errorText: String?

    var body: some View {
        List {
            if let errorText {
                Label(errorText, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
            } else if let runs {
                TaskRunsContent(runs: runs)
            } else {
                ProgressView()
            }
            Section {
                NavigationLink("Open task") {
                    TaskDetailsView(taskID: task.id, context: .list, app: task.app)
                }
            }
        }
        .navigationTitle(task.title)
        .navigationBarTitleDisplayModeInlineIfAvailable()
        .task {
            do { runs = try await store.taskRuns(task.id) } catch { errorText = error.localizedDescription }
        }
        .refreshable {
            do { runs = try await store.taskRuns(task.id); errorText = nil } catch { errorText = error.localizedDescription }
        }
    }
}

/// The sections for each run; split out so a preview can feed it fixture data.
struct TaskRunsContent: View {
    var runs: [TaskRun]

    var body: some View {
        if runs.isEmpty {
            Section { Text("No run data was recorded for this task.").foregroundStyle(.secondary) }
        }
        ForEach(runs) { run in
            Section(runs.count > 1 ? "Run \(run.attempt)" : "Run") {
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(StatsFormat.headline(agent: run.agent, model: run.model, effort: run.effort))
                            .font(.subheadline.weight(.semibold))
                        Spacer()
                        Text("\(StatsFormat.duration(milliseconds: Int64(run.duration * 1000))) · \(run.apiCalls) calls")
                            .font(.caption).foregroundStyle(.secondary).monospacedDigit()
                    }
                    if let note = StatsFormat.requestNote(requested: run.modelRequested, observed: run.model) {
                        Text(note).font(.caption).foregroundStyle(.secondary)
                    }
                    if run.isBestEffort {
                        Text("≈ best-effort: agy's numbers come from an undocumented format.")
                            .font(.caption).foregroundStyle(.orange)
                    }
                    if !run.complete {
                        Text("Partial: the session had not ended when it was read.")
                            .font(.caption).foregroundStyle(.orange)
                    }
                }
                labeled("Tokens", "\(StatsFormat.tokens(run.outputTokens)) out · \(StatsFormat.tokens(run.inputTokens)) in · \(StatsFormat.tokens(run.cacheReadTokens)) cache read · \(StatsFormat.tokens(run.cacheWriteTokens)) cache write")
                labeled("Cost", run.costUsd == nil ? "cost unknown" : "\(StatsFormat.cost(run.costUsd)) (API-equivalent)")
                VStack(alignment: .leading, spacing: 4) {
                    Text("Context").font(.caption).foregroundStyle(.secondary)
                    ContextBar(peak: run.peakContextTokens, window: run.contextWindow)
                    Text(StatsFormat.contextLabel(peak: run.peakContextTokens, window: run.contextWindow))
                        .font(.caption).monospacedDigit()
                }
                if run.subagents > 0 || run.usage.count > 1 {
                    DisclosureGroup("\(run.subagents) subagents · \(run.usage.count) models") {
                        ForEach(run.usage) { usage in
                            VStack(alignment: .leading, spacing: 2) {
                                Text(usage.model).font(.caption)
                                Text("\(StatsFormat.tokens(usage.outputTokens)) out · \(StatsFormat.tokens(usage.totalTokens)) total · \(StatsFormat.cost(usage.costUsd))")
                                    .font(.caption2).foregroundStyle(.secondary).monospacedDigit()
                            }
                        }
                    }
                    .font(.footnote)
                }
            }
        }
    }

    private func labeled(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(label).font(.caption).foregroundStyle(.secondary).frame(width: 56, alignment: .leading)
            Text(value).font(.footnote).monospacedDigit()
        }
    }
}

private extension View {
    /// Inline title on iOS; macOS has no such modifier.
    @ViewBuilder func navigationBarTitleDisplayModeInlineIfAvailable() -> some View {
        #if canImport(UIKit)
        self.navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }
}

#Preview {
    let start = Date(timeIntervalSince1970: 1_766_400_000)
    List {
        TaskRunsContent(runs: [
            TaskRun(id: 1, taskId: 521, agent: "claude", modelRequested: "opus", model: "claude-opus-5-5", effort: "medium",
                    inputTokens: 56, outputTokens: 15_598, cacheReadTokens: 1_686_771, cacheWriteTokens: 72_708,
                    apiCalls: 27, subagents: 3, peakContextTokens: 85_128, contextWindow: 1_000_000, costUsd: 1.2312,
                    startedAt: start, endedAt: start.addingTimeInterval(452),
                    usage: [RunUsage(model: "claude-opus-5-5", outputTokens: 15_598, costUsd: 1.2312),
                            RunUsage(model: "claude-sonnet-5-5", outputTokens: 23_878)]),
            TaskRun(id: 2, taskId: 197, attempt: 2, agent: "agy", model: "gemini-4-neon", inputTokens: 91_988,
                    outputTokens: 18_162, cacheReadTokens: 904_206, apiCalls: 18, peakContextTokens: 87_160,
                    contextWindow: 512_000, startedAt: start, endedAt: start.addingTimeInterval(90), complete: false),
        ])
    }
}
```

- [ ] **Step 3: Build check**

Run (PC-linux): `cd ios && ./build.sh`
Expected: succeeds. `TaskDetailsView(taskID:context:app:)` exists (its other parameters have defaults).

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/Statistics/StatisticsTaskRows.swift ios/Sources/Claudio/Statistics/TaskRunView.swift
git commit -m "Add Statistics leaderboard, task search rows and per-task run page"
```

---

### Task 10: StatisticsView and the one navigation entry

**Files:**
- Create: `ios/Sources/Claudio/Statistics/StatisticsView.swift`
- Modify: `ios/Sources/Claudio/SettingsView.swift:11-20` (one `Section`)
- Modify: `ios/Sources/Claudio/Mac/MacSettingsView.swift` (one tab)

- [ ] **Step 1: The screen**

```swift
import SwiftUI
import ClaudioCore

/// The Statistics screen (spec §8): every view of the run data lives here and nowhere else (D9).
/// Refetches on appear, on pull-to-refresh and when a chip, the range or the search text changes.
struct StatisticsView: View {
    @Environment(InboxStore.self) private var store
    @State private var model = StatisticsModel()

    var body: some View {
        List {
            switch model.phase {
            case .unsupported:
                Section {
                    Text("This server has no statistics yet. Update claudio-server.")
                        .foregroundStyle(.secondary)
                }
            case .failed(let message):
                Section {
                    Label(message, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                }
                content
            case .loading:
                if model.hasLoadedOnce { content } else { Section { ProgressView() } }
            case .loaded:
                content
            }
        }
        .navigationTitle("Statistics")
        .searchable(text: $model.searchText, prompt: "Search finished tasks")
        .task { await model.reload(store) }
        .refreshable { await model.reload(store) }
        .onChange(of: model.filters) { Task { await model.reload(store) } }
        .task(id: model.searchText) {
            try? await Task.sleep(for: .milliseconds(300))
            guard !Task.isCancelled else { return }
            await model.reloadTasks(store)
        }
    }

    @ViewBuilder private var content: some View {
        Section { StatisticsFilterBar(model: model) }
        Section { StatisticsKPIGrid(tiles: model.kpis) }
        UsageChartSection(model: model)
        AgentSplitSection(shares: model.agentShares)
        ModelTableSection(rows: model.modelRows)
        ContextHistogramSection(bins: model.bins, rule: model.windowRule, window: model.commonWindow,
                                sampled: model.peaks.count, total: model.peaksTotal)
        LeaderboardSection(model: model)
        TaskSearchSection(model: model)
        Section {
            Text("Costs are API-equivalent estimates, not a bill: the agents run on subscription logins.")
                .font(.caption).foregroundStyle(.secondary)
        }
    }
}
```

The screen keeps showing `content` (so the chips stay tappable) once a first load finished, even for a range with zero tasks. `hasLoadedOnce` is added to `StatisticsModel` in this step: `private(set) var hasLoadedOnce = false` next to `phase`, and `hasLoadedOnce = true` right after `phase = .loaded` in `reload`.

- [ ] **Step 2: The iOS entry (a Settings row)**

In `SettingsView.swift`, between `ModelsSection()` and `VoiceInputSection()`:

```swift
            Section {
                NavigationLink {
                    StatisticsView()
                } label: {
                    Label("Statistics", systemImage: "chart.bar.xaxis")
                }
            } footer: {
                Text("Tokens, cost and context per task run.")
            }
```

Settings is shown in a `NavigationStack` (InboxView line ~85), so the link pushes.

- [ ] **Step 3: The macOS entry (one Settings tab)**

First check whether macOS ever shows `SettingsView`: `grep -rn "SettingsView()" ios/Sources`. It is only referenced by `InboxView` (iOS) and `MacSettingsView` is the Mac Settings window. In `MacSettingsView.swift` add, after the `Models` tab and outside the `tab` helper (that one wraps content in a `Form`):

```swift
            NavigationStack { StatisticsView() }
                .tabItem { Label("Statistics", systemImage: "chart.bar.xaxis") }
```

If a macOS Settings window of width 560 makes the charts too cramped, give this tab `.frame(minHeight: 560)`; do not add a second entry anywhere else.

- [ ] **Step 4: Build check**

Run (PC-linux): `cd ios && ./build.sh`
Expected: succeeds. The macOS target is built with the same command if `build.sh` covers it; otherwise run the macOS build the README names.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/Claudio/Statistics/StatisticsView.swift ios/Sources/Claudio/SettingsView.swift ios/Sources/Claudio/Mac/MacSettingsView.swift
git commit -m "Add the Statistics screen behind one Settings row"
```

---

### Task 11: Whole check, D9 audit and deploy

**Files:** none new.

- [ ] **Step 1: Core tests**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test`
Expected: all tests pass, including the new `stats*` ones.

- [ ] **Step 2: Build**

Run (PC-linux): `cd ios && ./build.sh`
Expected: succeeds.

- [ ] **Step 3: Audit D9 (nothing leaked into other views)**

Run: `git diff main --stat -- ios/Sources/Claudio/TaskDetailsView.swift ios/Sources/Claudio/InboxView.swift ios/Sources/Claudio/GraphNodeViews.swift ios/Sources/ClaudioCore/Models.swift ios/Sources/ClaudioCore/TaskDetails.swift`
Expected: no output (none of these files changed). `grep -rn "RunStats\|TaskRun\|ContextBar" ios/Sources | grep -v "Statistics/\|RunStatsModels\|StatsFormat\|StatsAggregation\|StatsRoutes\|APIClient\|InboxStore"` also prints nothing.

- [ ] **Step 4: Spec coverage check**

Walk spec §8.1 A (run page: agent/model/effort, duration/calls, tokens, cost, context bar, subagents, requested-vs-observed, agy marks, Open task), B (range, chips for app/project/agent/model, task search, KPI tiles, stacked chart with toggle, agent split, model table, context histogram with window rule), C (leaderboard, metrics), D (context bars on leaderboard and search rows only), and §7 (four routes). Fix any gap inline.

- [ ] **Step 5: Deploy to the phone**

Per `CLAUDE.local.md`: when this is the last task of the plan and the work is on the release branch with tests passing, run the `deploy-ios` skill. Skip it, with one line saying so, if: the work is on a worktree or other branch, the tests fail, or the server from plan 1 is not deployed yet (the screen would only show "no statistics yet"). Never deploy partway through the plan.

- [ ] **Step 6: Leave the tree clean**

Run: `git status --short`
Expected: empty.
