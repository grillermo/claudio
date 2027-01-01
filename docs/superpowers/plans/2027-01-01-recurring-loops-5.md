# Recurring Loops: Statistics in the App Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Show what loops use in Statistics, on iPhone and Mac: a Loops section with pages for one loop and one run, a Loop chip, and the share of the weekly limit in place of API cost.

**Architecture:** `ClaudioCore` decodes plan 3's answers and holds every rule and text as pure functions, tested on Linux. `StatsUnit`, read from the server's `weekly_limit`, decides in one place whether the screen shows percentages, "Measuring your weekly limit" or, with an older server, API cost. The SwiftUI views in `ios/Sources/Claudio/Statistics/` only draw, and iPhone and Mac share them.

**Tech Stack:** Swift 6, SwiftUI and Swift Charts (iOS 18 / macOS 15), Observation, Swift Testing.

---

## Scope & Neighbouring Plans

**In scope:** the app side of spec sections 7.1, 7.4 and 7.5, decisions D14 and D15, the Statistics cases of section 9, and the mockups `docs/superpowers/specs/images/2027-01-01-recurring-loops/{stats,stats-loop}.png`.

**Needs first:**

- **Plan 4** (`2027-01-01-recurring-loops-4.md`), Tasks 1 and 2: this plan calls `LoopDisplay.dateTimeLabel(_:now:calendar:lowercaseRelativeDay:)` from `ios/Sources/ClaudioCore/LoopDisplay.swift`. Check that the file exists before Task 4.
- **Plan 3** (`2027-01-01-recurring-loops-3.md`) only to see real data. The app builds, passes its tests and keeps showing API cost without it.

**Owned by others:** the server and runner (plans 1 to 3), the Loops tab (plan 4, which shows no usage numbers) and the other repos (plan 6).

## Contracts Used (from Plan 3)

| Route | Used for |
|---|---|
| `GET /api/stats` with `loop=any\|none\|<id>` and `group_by=loop_part` | Whole screen; bars per loop; "Where it went" |
| `GET /api/stats/top` with `metric=weekly_pct` | Ranking |
| `GET /api/stats/tasks` with `loop` | Task lists |
| `GET /api/stats/loops` | Total and one row per loop, sorted by the server |
| `GET /api/stats/loops/{id}/runs` with `limit`, `offset` | Runs of one loop, with tasks and planning |
| `GET /api/tasks/{id}/runs` | Run page, now with `weekly_pct` |

- `weekly_pct` is in percentage points (`0.5` is 0.5%). The key is missing when unknown.
- `weekly_limit` in `GET /api/stats` is missing on an older server. `measured: false` means no size yet.
- `loops` is empty when there are no loops and no loop usage, and with `loop=none`.

## What the Screen Shows

| | Measured | Measuring | Older server |
|---|---|---|---|
| Tile | Of your weekly limit, and Average per week for 30 d and All | None; a "Measuring your weekly limit" row | API-equivalent cost |
| Chart switch | Tokens / Weekly limit | No switch, tokens | Tokens / Cost |
| Ranking, first option | Weekly limit | Tokens | Cost |
| Rows | Percentage | Tokens | Cost |
| Usage with no percentage | Its tokens or "no percentage", and "2 tasks have no percentage" | Its tokens | – |
| Loops section and chip | Shown when there are loops | Shown, in tokens | Hidden |

**Choices this plan makes**

- The chart still opens on Tokens, as today. The ranking opens on the weekly limit.
- The average per week divides by 30/7 for 30 d, and for All by the weeks since the oldest bar on screen (at least one).
- A loop with no runs in the range keeps its row, with "No runs in this range" and no number.
- "Where it went" leaves out parts with no usage.
- Percentages have two decimals below 1% and one above: `0.45%`, `3.7%`. Tokens keep the app's format, so the mockup's `2.9M` reads `2.90M`.
- If the app reconnects to an older server while the Loop chip is set, the filter is dropped. That server would ignore it, and the chip to clear it is hidden.

## File Structure

| File | Responsibility |
|---|---|
| `ios/Sources/ClaudioCore/RunStatsModels.swift` | `StatsUsage` protocol; `weeklyPct`, `tasksWithoutPct`, `weeklyLimit` on the existing types |
| `ios/Sources/ClaudioCore/StatsLoops.swift` (new) | `WeeklyLimitStatus` and the types of the two loop routes |
| `ios/Sources/ClaudioCore/StatsUnit.swift` (new) | Percentage, measuring or cost: texts, metrics on offer, weeks in a range |
| `ios/Sources/ClaudioCore/StatsFormat.swift` | `percent` |
| `ios/Sources/ClaudioCore/StatsFilters.swift` | `StatsLoopFilter`, the new metrics, chart titles |
| `ios/Sources/ClaudioCore/StatsRoutes.swift` | `statsLoops`, `statsLoopRuns` |
| `ios/Sources/ClaudioCore/StatsAggregation.swift` | Bars and tiles for the weekly limit |
| `ios/Sources/ClaudioCore/StatsLoopDisplay.swift` (new) | Texts and rules of the Loops section, its chip and its pages |
| `ios/Sources/Claudio/APIClient.swift`, `InboxStore.swift` | The two loop requests |
| `ios/Sources/Claudio/Statistics/WeeklyLimitNotes.swift` (new) | "Measuring your weekly limit" and the closing note with the accounts |
| `ios/Sources/Claudio/Statistics/StatsUsageRow.swift` (new) | The row shared by loops, runs and tasks |
| `ios/Sources/Claudio/Statistics/LoopStatsModel.swift`, `LoopStatsView.swift`, `LoopRunStatsView.swift` (new) | One loop, one run |
| `ios/Sources/Claudio/Statistics/LoopsStatsSection.swift` (new) | The Loops section |
| Other files in `ios/Sources/Claudio/Statistics/` | Use `StatsUnit` instead of cost; the Loop chip |

## Working With This Plan

- Run every command from the repo root.
- New files are given whole. Edits are given as diffs against the code before that task. Make them by hand, or save a block to a file and run `git apply <file>`. Plan 4 also edits `APIClient.swift` and `InboxStore.swift`, so line numbers there may differ; the surrounding lines do not.
- No task adds a text field, so `ios/dictation-allowlist.txt` does not change.

---

### Task 1: Percentages and Loop Statistics in the Models

Decoding only. Every new key is optional where an older server leaves it out, so old answers keep decoding. The loop types start with `StatsLoop` because plan 4 already owns `LoopRun`, `LoopRunTask` and `LoopTrigger`. Fields the screen does not draw (token buckets, `task_id`, `agent`, `model`, the `loop` object of the runs page) are left out on purpose; the decoder ignores them.

**Files:**
- Modify: `ios/Sources/ClaudioCore/RunStatsModels.swift`
- Create: `ios/Sources/ClaudioCore/StatsLoops.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsLoopsTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/StatsLoopsTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

private let limitJSON = #"""
{"measured":true,"total_week_size":4000.0,"accounts":[
  {"account":"one@example.com","last_read_at":"2027-01-01T19:39:56Z","week_size":2000.0,"estimated":false},
  {"account":"two@example.com","last_read_at":"2027-01-01T19:39:56Z","week_size":2000.0,"estimated":true}]}
"""#

private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
    try JSON.decoder.decode(type, from: Data(json.utf8))
}

@Test func statsResponseDecodesPercentagesAndAccounts() throws {
    let r = try decode(StatsResponse.self, #"""
    {"totals":{"tasks":179,"tasks_without_pct":31,"input_tokens":1,"output_tokens":2,"cache_read_tokens":3,
               "cache_write_tokens":4,"cost_usd":142.5,"weekly_pct":7.125,"median_peak_context":1,"max_peak_context":2},
     "groups":[{"key":"agy","tasks":31,"tasks_without_pct":31,"input_tokens":1,"output_tokens":0,
                "cache_read_tokens":0,"cache_write_tokens":0,"cost_usd":null,"median_peak_context":0,"max_peak_context":0}],
     "weekly_limit":\#(limitJSON)}
    """#)
    #expect(r.totals.weeklyPct == 7.125)
    #expect(r.totals.tasksWithoutPct == 31)
    #expect(r.groups[0].weeklyPct == nil)
    #expect(r.weeklyLimit?.measured == true)
    #expect(r.weeklyLimit?.accounts.map(\.account) == ["one@example.com", "two@example.com"])
    #expect(r.weeklyLimit?.accounts.map(\.estimated) == [false, true])
}

@Test func statsResponseOfAnOlderServerHasNoWeeklyLimit() throws {
    let r = try decode(StatsResponse.self, #"""
    {"totals":{"tasks":1,"input_tokens":1,"output_tokens":2,"cache_read_tokens":3,"cache_write_tokens":4,
               "cost_usd":2.5,"median_peak_context":1,"max_peak_context":2},"groups":[]}
    """#)
    #expect(r.weeklyLimit == nil)
    #expect(r.totals.weeklyPct == nil)
    #expect(r.totals.tasksWithoutPct == nil)
    #expect(r.totals.costUsd == 2.5)
}

@Test func statsUnmeasuredLimitDecodesWithoutSizes() throws {
    let limit = try decode(WeeklyLimitStatus.self, #"""
    {"measured":false,"accounts":[{"account":"one@example.com","last_read_at":"2027-01-01T19:39:56Z","estimated":false}]}
    """#)
    #expect(!limit.measured)
    #expect(limit.totalWeekSize == nil)
    #expect(limit.accounts[0].weekSize == nil)
}

@Test func statsRunsAndTaskRowsDecodeTheirPercentage() throws {
    let stats = try decode(RunStats.self, #"""
    {"agent":"claude","model":"claude-opus-5-6","effort":"","total_tokens":100,"output_tokens":10,
     "peak_context_tokens":0,"context_window":0,"cost_usd":4.3,"weekly_pct":0.21,"duration_ms":1,"runs":1}
    """#)
    #expect(stats.weeklyPct == 0.21)
    let run = try decode(TaskRun.self, #"""
    {"id":7,"task_id":521,"attempt":1,"agent":"claude","source":"","source_ref":"","model_requested":"",
     "effort_requested":"","model":"claude-opus-5-6","effort":"","input_tokens":1,"output_tokens":1,"thinking_tokens":0,
     "cache_read_tokens":0,"cache_write_tokens":0,"api_calls":1,"subagents":0,"peak_context_tokens":0,"context_window":0,
     "cost_usd":1.5,"weekly_pct":0.05,"cost_source":"","api_duration_ms":null,"started_at":"2027-01-01T10:00:00Z",
     "ended_at":"2027-01-01T10:01:00Z","complete":true,"collected_at":"2027-01-01T10:02:00Z",
     "usage":[{"model":"claude-opus-5-6","input_tokens":1,"output_tokens":1,"cache_read_tokens":0,"cache_write_tokens":0,
               "api_calls":1,"peak_context_tokens":0,"cost_usd":1.5,"weekly_pct":0.05},
              {"model":"mystery","input_tokens":1,"output_tokens":1,"cache_read_tokens":0,"cache_write_tokens":0,
               "api_calls":1,"peak_context_tokens":0,"cost_usd":null}]}
    """#)
    #expect(run.weeklyPct == 0.05)
    #expect(run.usage.map(\.weeklyPct) == [0.05, nil])
}

@Test func statsLoopsDecodeTotalsAndRows() throws {
    let r = try decode(StatsLoopsResponse.self, #"""
    {"totals":{"runs":9,"tasks":24,"tasks_without_pct":1,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,
               "cache_write_tokens":1,"total_tokens":21600000,"cost_usd":74.0,"weekly_pct":3.7},
     "loops":[{"id":1,"slug":"app-updates","name":"App updates","enabled":true,"deleted":false,"runs":7,"tasks":22,
               "tasks_without_pct":0,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
               "total_tokens":18700000,"cost_usd":64.0,"weekly_pct":3.2},
              {"id":2,"slug":"old","name":"Old","enabled":false,"deleted":true,"runs":2,"tasks":2,"tasks_without_pct":2,
               "input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,"total_tokens":2900000}],
     "weekly_limit":\#(limitJSON)}
    """#)
    #expect(r.totals.runs == 9)
    #expect(r.totals.weeklyPct == 3.7)
    #expect(r.loops.map(\.id) == [1, 2])
    #expect(r.loops[0].totals.totalTokens == 18_700_000)
    #expect(r.loops[1].deleted)
    #expect(r.loops[1].weeklyPct == nil)
}

@Test func statsLoopsDecodeWithNoLoops() throws {
    let r = try decode(StatsLoopsResponse.self, #"""
    {"totals":{"runs":0,"tasks":0,"tasks_without_pct":0,"input_tokens":0,"output_tokens":0,"cache_read_tokens":0,
               "cache_write_tokens":0,"total_tokens":0},
     "loops":[],"weekly_limit":{"measured":false,"accounts":[]}}
    """#)
    #expect(r.loops.isEmpty)
    #expect(r.totals == .empty)
}

@Test func statsLoopRunsPageDecodesTasksAndPlanning() throws {
    let p = try decode(StatsLoopRunsPage.self, #"""
    {"loop":{"id":1,"slug":"app-updates","name":"App updates","enabled":true,"deleted":false},"total":7,
     "runs":[{"id":42,"cause":"schedule","started_at":"2027-01-15T15:00:00Z","task_id":450,"tasks_count":3,
              "tasks_without_pct":0,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
              "total_tokens":3400000,"cost_usd":11.6,"weekly_pct":0.58,
              "planning":{"passes":1,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
                          "total_tokens":117000,"cost_usd":0.4,"weekly_pct":0.02},
              "tasks":[{"task":{"id":450,"title":"App updates","app":"server","status":"done"},"loop_part":"run",
                        "input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
                        "total_tokens":1650000,"cost_usd":5.6,"weekly_pct":0.28,"agent":"claude",
                        "model":"claude-sonnet-5-6","runs":1}]},
             {"id":41,"cause":"event","subject":"7922990008","started_at":"2027-01-14T15:00:00Z","tasks_count":1,
              "tasks_without_pct":1,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,
              "total_tokens":900,"tasks":[]}],
     "weekly_limit":\#(limitJSON)}
    """#)
    #expect(p.total == 7)
    #expect(p.runs[0].subject == nil)
    #expect(p.runs[0].planning?.passes == 1)
    #expect(p.runs[0].tasks[0].loopPart == StatsLoopPart.run.rawValue)
    #expect(p.runs[0].tasks[0].weeklyPct == 0.28)
    #expect(p.runs[1].subject == "7922990008")
    #expect(p.runs[1].planning == nil)
    #expect(p.runs[1].weeklyPct == nil)
}
```

- [ ] **Step 2: Run them to see them fail**

```bash
. "$HOME/.local/share/swiftly/env.sh" && (cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
```

Expected: FAIL with compile errors such as `cannot find type 'WeeklyLimitStatus' in scope`.

- [ ] **Step 3: Write the core code**

Edit `ios/Sources/ClaudioCore/RunStatsModels.swift`:

```diff
--- a/ios/Sources/ClaudioCore/RunStatsModels.swift
+++ b/ios/Sources/ClaudioCore/RunStatsModels.swift
@@ -4,8 +4,17 @@ import Foundation
 /// on the wire; `JSON.decoder` converts them. Only the Statistics screen reads these; the
 /// Task JSON carries none of it (spec decision D9).
 
+/// What every row of Statistics can say about itself, so one formatter serves them all.
+public protocol StatsUsage {
+    var totalTokens: Int64 { get }
+    /// API-equivalent dollars; nil = unknown. Shown only with a server that has no percentages.
+    var costUsd: Double? { get }
+    /// Percentage points of one week of all Claude accounts (0.5 = 0.5 %); nil = no percentage.
+    var weeklyPct: Double? { get }
+}
+
 /// The tokens of one model inside one run (a session mixes the main model, subagents, side calls).
-public struct RunUsage: Codable, Hashable, Sendable, Identifiable {
+public struct RunUsage: Codable, Hashable, Sendable, Identifiable, StatsUsage {
     public var model: String
     public var inputTokens: Int64
     public var outputTokens: Int64
@@ -15,12 +24,14 @@ public struct RunUsage: Codable, Hashable, Sendable, Identifiable {
     public var peakContextTokens: Int64
     /// nil = unknown.
     public var costUsd: Double?
+    /// nil = no percentage: agy, a model with no price, no measured week yet, or an older server.
+    public var weeklyPct: Double?
 
     public var id: String { model }
     public var totalTokens: Int64 { inputTokens + outputTokens + cacheReadTokens + cacheWriteTokens }
 
     public init(model: String, inputTokens: Int64 = 0, outputTokens: Int64 = 0, cacheReadTokens: Int64 = 0,
-                cacheWriteTokens: Int64 = 0, apiCalls: Int = 0, peakContextTokens: Int64 = 0, costUsd: Double? = nil) {
+                cacheWriteTokens: Int64 = 0, apiCalls: Int = 0, peakContextTokens: Int64 = 0, costUsd: Double? = nil, weeklyPct: Double? = nil) {
         self.model = model
         self.inputTokens = inputTokens
         self.outputTokens = outputTokens
@@ -29,11 +40,12 @@ public struct RunUsage: Codable, Hashable, Sendable, Identifiable {
         self.apiCalls = apiCalls
         self.peakContextTokens = peakContextTokens
         self.costUsd = costUsd
+        self.weeklyPct = weeklyPct
     }
 }
 
 /// One agent session of a task (`GET /api/tasks/{id}/runs`).
-public struct TaskRun: Codable, Hashable, Sendable, Identifiable {
+public struct TaskRun: Codable, Hashable, Sendable, Identifiable, StatsUsage {
     public var id: Int64
     public var taskId: Int64
     public var attempt: Int
@@ -57,6 +69,8 @@ public struct TaskRun: Codable, Hashable, Sendable, Identifiable {
     public var contextWindow: Int64
     /// nil = unknown (agy writes none).
     public var costUsd: Double?
+    /// nil = no percentage: agy, a model with no price, no measured week yet, or an older server.
+    public var weeklyPct: Double?
     public var costSource: String
     public var apiDurationMs: Int64?
     public var startedAt: Date
@@ -76,7 +90,7 @@ public struct TaskRun: Codable, Hashable, Sendable, Identifiable {
     private enum CodingKeys: String, CodingKey {
         case id, taskId, attempt, agent, source, sourceRef, modelRequested, effortRequested, model, effort
         case inputTokens, outputTokens, thinkingTokens, cacheReadTokens, cacheWriteTokens
-        case apiCalls, subagents, peakContextTokens, contextWindow, costUsd, costSource, apiDurationMs
+        case apiCalls, subagents, peakContextTokens, contextWindow, costUsd, weeklyPct, costSource, apiDurationMs
         case startedAt, endedAt, complete, collectedAt
         case usageOrNil = "usage"
     }
@@ -86,7 +100,7 @@ public struct TaskRun: Codable, Hashable, Sendable, Identifiable {
                 model: String = "", effort: String = "", inputTokens: Int64 = 0, outputTokens: Int64 = 0,
                 thinkingTokens: Int64 = 0, cacheReadTokens: Int64 = 0, cacheWriteTokens: Int64 = 0,
                 apiCalls: Int = 0, subagents: Int = 0, peakContextTokens: Int64 = 0, contextWindow: Int64 = 0,
-                costUsd: Double? = nil, costSource: String = "", apiDurationMs: Int64? = nil,
+                costUsd: Double? = nil, weeklyPct: Double? = nil, costSource: String = "", apiDurationMs: Int64? = nil,
                 startedAt: Date = Date(timeIntervalSince1970: 0), endedAt: Date = Date(timeIntervalSince1970: 0),
                 complete: Bool = true, collectedAt: Date = Date(timeIntervalSince1970: 0), usage: [RunUsage] = []) {
         self.id = id
@@ -109,6 +123,7 @@ public struct TaskRun: Codable, Hashable, Sendable, Identifiable {
         self.peakContextTokens = peakContextTokens
         self.contextWindow = contextWindow
         self.costUsd = costUsd
+        self.weeklyPct = weeklyPct
         self.costSource = costSource
         self.apiDurationMs = apiDurationMs
         self.startedAt = startedAt
@@ -120,7 +135,7 @@ public struct TaskRun: Codable, Hashable, Sendable, Identifiable {
 }
 
 /// The compact summary of a task's runs, returned by the stats routes only.
-public struct RunStats: Codable, Hashable, Sendable {
+public struct RunStats: Codable, Hashable, Sendable, StatsUsage {
     public var agent: String
     public var model: String
     public var effort: String
@@ -130,12 +145,14 @@ public struct RunStats: Codable, Hashable, Sendable {
     /// 0 = unknown.
     public var contextWindow: Int64
     public var costUsd: Double?
+    /// nil = no percentage: agy, a model with no price, no measured week yet, or an older server.
+    public var weeklyPct: Double?
     public var durationMs: Int64
     public var runs: Int
 
     public init(agent: String = "", model: String = "", effort: String = "", totalTokens: Int64 = 0,
                 outputTokens: Int64 = 0, peakContextTokens: Int64 = 0, contextWindow: Int64 = 0,
-                costUsd: Double? = nil, durationMs: Int64 = 0, runs: Int = 1) {
+                costUsd: Double? = nil, weeklyPct: Double? = nil, durationMs: Int64 = 0, runs: Int = 1) {
         self.agent = agent
         self.model = model
         self.effort = effort
@@ -144,13 +161,14 @@ public struct RunStats: Codable, Hashable, Sendable {
         self.peakContextTokens = peakContextTokens
         self.contextWindow = contextWindow
         self.costUsd = costUsd
+        self.weeklyPct = weeklyPct
         self.durationMs = durationMs
         self.runs = runs
     }
 }
 
 /// One row of `GET /api/stats` (key set), or its totals (key nil).
-public struct StatsGroup: Codable, Hashable, Sendable, Identifiable {
+public struct StatsGroup: Codable, Hashable, Sendable, Identifiable, StatsUsage {
     public var key: String?
     public var tasks: Int
     public var inputTokens: Int64
@@ -158,6 +176,10 @@ public struct StatsGroup: Codable, Hashable, Sendable, Identifiable {
     public var cacheReadTokens: Int64
     public var cacheWriteTokens: Int64
     public var costUsd: Double?
+    /// nil = no percentage: agy, a model with no price, no measured week yet, or an older server.
+    public var weeklyPct: Double?
+    /// Tasks whose usage has no percentage; nil on an older server.
+    public var tasksWithoutPct: Int?
     public var medianPeakContext: Int64
     public var maxPeakContext: Int64
 
@@ -167,7 +189,7 @@ public struct StatsGroup: Codable, Hashable, Sendable, Identifiable {
     public static let empty = StatsGroup()
 
     public init(key: String? = nil, tasks: Int = 0, inputTokens: Int64 = 0, outputTokens: Int64 = 0,
-                cacheReadTokens: Int64 = 0, cacheWriteTokens: Int64 = 0, costUsd: Double? = nil,
+                cacheReadTokens: Int64 = 0, cacheWriteTokens: Int64 = 0, costUsd: Double? = nil, weeklyPct: Double? = nil, tasksWithoutPct: Int? = nil,
                 medianPeakContext: Int64 = 0, maxPeakContext: Int64 = 0) {
         self.key = key
         self.tasks = tasks
@@ -176,6 +198,8 @@ public struct StatsGroup: Codable, Hashable, Sendable, Identifiable {
         self.cacheReadTokens = cacheReadTokens
         self.cacheWriteTokens = cacheWriteTokens
         self.costUsd = costUsd
+        self.weeklyPct = weeklyPct
+        self.tasksWithoutPct = tasksWithoutPct
         self.medianPeakContext = medianPeakContext
         self.maxPeakContext = maxPeakContext
     }
@@ -185,10 +209,13 @@ public struct StatsGroup: Codable, Hashable, Sendable, Identifiable {
 public struct StatsResponse: Codable, Hashable, Sendable {
     public var totals: StatsGroup
     public var groups: [StatsGroup]
+    /// The accounts behind the percentages; nil on a server that only knows API cost.
+    public var weeklyLimit: WeeklyLimitStatus?
 
-    public init(totals: StatsGroup = .empty, groups: [StatsGroup] = []) {
+    public init(totals: StatsGroup = .empty, groups: [StatsGroup] = [], weeklyLimit: WeeklyLimitStatus? = nil) {
         self.totals = totals
         self.groups = groups
+        self.weeklyLimit = weeklyLimit
     }
 }
 
```

Create `ios/Sources/ClaudioCore/StatsLoops.swift`:

```swift
import Foundation

/// The weekly limit and the loop statistics as claudio-server returns them
/// (internal/model/weekly_limits.go and runs.go). Keys are snake_case on the wire.

/// One Claude account that counts toward 100 %.
public struct WeeklyLimitAccount: Codable, Hashable, Sendable, Identifiable {
    public var account: String
    public var lastReadAt: Date
    /// nil until some account has been measured.
    public var weekSize: Double?
    /// True when the size is the average of the other accounts.
    public var estimated: Bool

    public var id: String { account }

    public init(account: String, lastReadAt: Date, weekSize: Double? = nil, estimated: Bool = false) {
        self.account = account
        self.lastReadAt = lastReadAt
        self.weekSize = weekSize
        self.estimated = estimated
    }
}

/// `weekly_limit` of the stats routes: which accounts make up 100 % and whether it is measured yet.
public struct WeeklyLimitStatus: Codable, Hashable, Sendable {
    /// False until the size of a week is known: there are no percentages yet.
    public var measured: Bool
    public var totalWeekSize: Double?
    public var accounts: [WeeklyLimitAccount]

    public init(measured: Bool, totalWeekSize: Double? = nil, accounts: [WeeklyLimitAccount] = []) {
        self.measured = measured
        self.totalWeekSize = totalWeekSize
        self.accounts = accounts
    }
}

/// The totals of all loops in `GET /api/stats/loops`.
public struct StatsLoopTotals: Codable, Hashable, Sendable, StatsUsage {
    public var runs: Int
    public var tasks: Int
    public var tasksWithoutPct: Int
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?

    public static let empty = StatsLoopTotals()

    public init(runs: Int = 0, tasks: Int = 0, tasksWithoutPct: Int = 0, totalTokens: Int64 = 0,
                costUsd: Double? = nil, weeklyPct: Double? = nil) {
        self.runs = runs
        self.tasks = tasks
        self.tasksWithoutPct = tasksWithoutPct
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
    }
}

/// One loop of `GET /api/stats/loops`.
public struct StatsLoop: Codable, Hashable, Sendable, Identifiable, StatsUsage {
    public var id: Int64
    public var slug: String
    public var name: String
    public var enabled: Bool
    public var deleted: Bool
    public var runs: Int
    public var tasks: Int
    public var tasksWithoutPct: Int
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?

    public var totals: StatsLoopTotals {
        StatsLoopTotals(runs: runs, tasks: tasks, tasksWithoutPct: tasksWithoutPct, totalTokens: totalTokens,
                        costUsd: costUsd, weeklyPct: weeklyPct)
    }

    public init(id: Int64, slug: String, name: String, enabled: Bool = true, deleted: Bool = false, runs: Int = 0,
                tasks: Int = 0, tasksWithoutPct: Int = 0, totalTokens: Int64 = 0, costUsd: Double? = nil,
                weeklyPct: Double? = nil) {
        self.id = id
        self.slug = slug
        self.name = name
        self.enabled = enabled
        self.deleted = deleted
        self.runs = runs
        self.tasks = tasks
        self.tasksWithoutPct = tasksWithoutPct
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
    }
}

/// The body of `GET /api/stats/loops`. The server sorts `loops`, largest first.
public struct StatsLoopsResponse: Codable, Hashable, Sendable {
    public var totals: StatsLoopTotals
    public var loops: [StatsLoop]
    public var weeklyLimit: WeeklyLimitStatus

    public init(totals: StatsLoopTotals = .empty, loops: [StatsLoop] = [], weeklyLimit: WeeklyLimitStatus) {
        self.totals = totals
        self.loops = loops
        self.weeklyLimit = weeklyLimit
    }
}

/// What a task belongs to inside a loop run, and the keys of `group_by=loop_part`.
public enum StatsLoopPart: String, CaseIterable, Hashable, Sendable {
    case run, created
    case followUp = "follow_up"
    case planning
}

/// The orchestrator passes of one loop run. They are not tasks.
public struct StatsLoopPlanning: Codable, Hashable, Sendable, StatsUsage {
    public var passes: Int
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?

    public init(passes: Int, totalTokens: Int64, costUsd: Double? = nil, weeklyPct: Double? = nil) {
        self.passes = passes
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
    }
}

/// One task of a loop run, with only the usage that passes the filters.
public struct StatsLoopTask: Codable, Hashable, Sendable, Identifiable, StatsUsage {
    public var task: StatsTaskRef
    /// A `StatsLoopPart` raw value, kept as text so a new part does not break decoding.
    public var loopPart: String
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?

    public var id: Int64 { task.id }

    public init(task: StatsTaskRef, loopPart: String, totalTokens: Int64 = 0, costUsd: Double? = nil,
                weeklyPct: Double? = nil) {
        self.task = task
        self.loopPart = loopPart
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
    }
}

/// One run of a loop in `GET /api/stats/loops/{id}/runs`.
public struct StatsLoopRun: Codable, Hashable, Sendable, Identifiable, StatsUsage {
    public var id: Int64
    /// "schedule", "event" or "manual".
    public var cause: String
    /// What an event was about, such as a Sentry issue id.
    public var subject: String?
    public var startedAt: Date
    public var tasksCount: Int
    public var tasksWithoutPct: Int
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?
    public var planning: StatsLoopPlanning?
    public var tasks: [StatsLoopTask]

    public init(id: Int64, cause: String, subject: String? = nil, startedAt: Date, tasksCount: Int = 0,
                tasksWithoutPct: Int = 0, totalTokens: Int64 = 0, costUsd: Double? = nil, weeklyPct: Double? = nil,
                planning: StatsLoopPlanning? = nil, tasks: [StatsLoopTask] = []) {
        self.id = id
        self.cause = cause
        self.subject = subject
        self.startedAt = startedAt
        self.tasksCount = tasksCount
        self.tasksWithoutPct = tasksWithoutPct
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
        self.planning = planning
        self.tasks = tasks
    }
}

/// The body of `GET /api/stats/loops/{id}/runs`, newest run first; `total` counts every run.
public struct StatsLoopRunsPage: Codable, Hashable, Sendable {
    public var total: Int
    public var runs: [StatsLoopRun]
    public var weeklyLimit: WeeklyLimitStatus

    public init(total: Int = 0, runs: [StatsLoopRun] = [], weeklyLimit: WeeklyLimitStatus) {
        self.total = total
        self.runs = runs
        self.weeklyLimit = weeklyLimit
    }
}
```

- [ ] **Step 4: Run the checks**

```bash
. "$HOME/.local/share/swiftly/env.sh"
(cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
```

Expected: every `stats…` test passes.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/RunStatsModels.swift \
  ios/Sources/ClaudioCore/StatsLoops.swift \
  ios/Tests/ClaudioCoreTests/StatsLoopsTests.swift
git commit -m "feat(ios): decode weekly limit percentages and loop statistics"
```

---

### Task 2: `StatsUnit`: One Place That Decides Percentage, Measuring or Cost

The server decides what the screen shows: a measured `weekly_limit` means percentages, an unmeasured one means "Measuring your weekly limit", and a missing one means an older server and API cost. Usage with no percentage shows its tokens or "no percentage", never `0%`.

**Files:**
- Modify: `ios/Sources/ClaudioCore/StatsFormat.swift`
- Create: `ios/Sources/ClaudioCore/StatsUnit.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsUnitTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/StatsUnitTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

private let priced = RunStats(totalTokens: 18_700_000, costUsd: 64, weeklyPct: 3.2)
private let agy = RunStats(agent: "agy", totalTokens: 2_900_000)

@Test func statsFormatPercent() {
    #expect(StatsFormat.percent(0) == "0%")
    #expect(StatsFormat.percent(0.004) == "<0.01%")
    #expect(StatsFormat.percent(0.01) == "0.01%")
    #expect(StatsFormat.percent(0.45) == "0.45%")
    #expect(StatsFormat.percent(0.996) == "1.0%")
    #expect(StatsFormat.percent(3.71) == "3.7%")
    #expect(StatsFormat.percent(99.96) == "100%")
    #expect(StatsFormat.percent(142.4) == "142%")
}

@Test func statsUnitFollowsTheServer() {
    #expect(StatsUnit(nil) == .apiCost)
    #expect(StatsUnit(WeeklyLimitStatus(measured: false)) == .measuring)
    #expect(StatsUnit(WeeklyLimitStatus(measured: true)) == .weeklyLimit)
}

@Test func statsUnitHeadlineAndCaption() {
    #expect(StatsUnit.weeklyLimit.headline(priced) == "3.2%")
    #expect(StatsUnit.measuring.headline(priced) == "18.7M tokens")
    #expect(StatsUnit.apiCost.headline(priced) == "$64.00")
    #expect(StatsUnit.weeklyLimit.caption(priced) == "3.2%")
    #expect(StatsUnit.measuring.caption(priced) == nil)
    #expect(StatsUnit.apiCost.caption(priced) == "$64.00")
}

@Test func statsUnitNeverShowsMissingPercentagesAsZero() {
    #expect(StatsUnit.weeklyLimit.headline(agy) == "2.90M tokens")
    #expect(StatsUnit.weeklyLimit.caption(agy) == "no percentage")
    #expect(StatsUnit.apiCost.headline(agy) == "–")
}

@Test func statsUnitCountsTasksWithNoPercentage() {
    #expect(StatsUnit.weeklyLimit.missingNote(2) == "2 tasks have no percentage")
    #expect(StatsUnit.weeklyLimit.missingNote(1) == "1 task has no percentage")
    #expect(StatsUnit.weeklyLimit.missingNote(0) == nil)
    #expect(StatsUnit.weeklyLimit.missingNote(nil) == nil)
    #expect(StatsUnit.measuring.missingNote(2) == nil)
    #expect(StatsUnit.apiCost.missingNote(2) == nil)
}

@Test func statsMeasuringDetailSaysWhenNoAccountIsReadable() {
    let account = WeeklyLimitAccount(account: "one@example.com", lastReadAt: Date(timeIntervalSince1970: 0))
    #expect(WeeklyLimitStatus(measured: false, accounts: [account]).measuringDetail.hasPrefix("Percentages appear once"))
    #expect(WeeklyLimitStatus(measured: false).measuringDetail.hasPrefix("No Claude account could be read"))
}

@Test func statsRangeWeeksOnlyForRangesLongerThanAWeek() throws {
    let now = ISO8601DateFormatter().date(from: "2027-01-15T12:00:00Z")!
    for range in [StatsRange.sixHours, .eightHours, .week] { #expect(range.weeks(now: now, first: now) == nil) }
    #expect(StatsRange.month.weeks(now: now, first: nil) == 30.0 / 7)
    #expect(StatsRange.all.weeks(now: now, first: nil) == nil)
    #expect(StatsRange.all.weeks(now: now, first: now.addingTimeInterval(-21 * 86_400)) == 3)
    #expect(StatsRange.all.weeks(now: now, first: now.addingTimeInterval(-86_400)) == 1)
}
```

- [ ] **Step 2: Run them to see them fail**

```bash
. "$HOME/.local/share/swiftly/env.sh" && (cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
```

Expected: FAIL with compile errors such as `cannot find 'StatsUnit' in scope`.

- [ ] **Step 3: Write the core code**

Edit `ios/Sources/ClaudioCore/StatsFormat.swift`:

```diff
--- a/ios/Sources/ClaudioCore/StatsFormat.swift
+++ b/ios/Sources/ClaudioCore/StatsFormat.swift
@@ -41,6 +41,14 @@ public enum StatsFormat {
         return String(format: "$%.2f", usd)
     }
 
+    /// Percentage points of the weekly limit: 0%, <0.01%, 0.45%, 3.7%, 142%.
+    public static func percent(_ points: Double) -> String {
+        if points <= 0 { return "0%" }
+        if points < 0.01 { return "<0.01%" }
+        if points < 0.995 { return String(format: "%.2f%%", points) }
+        return points < 99.95 ? String(format: "%.1f%%", points) : String(format: "%.0f%%", points)
+    }
+
     /// 42 s, 7 m 32 s, 1 h 5 m.
     public static func duration(milliseconds: Int64) -> String {
         let total = max(0, milliseconds) / 1000
```

Create `ios/Sources/ClaudioCore/StatsUnit.swift`:

```swift
import Foundation

/// What Statistics shows beside tokens. The server decides: it knows the weekly limit, is still
/// measuring it, or is an older one that only has API cost.
public enum StatsUnit: Hashable, Sendable {
    case weeklyLimit, measuring, apiCost

    /// `status` is the `weekly_limit` of a stats answer; an older server sends none.
    public init(_ status: WeeklyLimitStatus?) {
        guard let status else { self = .apiCost; return }
        self = status.measured ? .weeklyLimit : .measuring
    }

    /// The number a row ends with. Usage with no percentage shows its tokens, never 0 %.
    public func headline(_ usage: some StatsUsage) -> String {
        switch self {
        case .weeklyLimit: usage.weeklyPct.map(StatsFormat.percent) ?? Self.tokens(usage)
        case .measuring: Self.tokens(usage)
        case .apiCost: StatsFormat.cost(usage.costUsd)
        }
    }

    /// What follows the tokens in a caption; nil while there is nothing to add.
    public func caption(_ usage: some StatsUsage) -> String? {
        switch self {
        case .weeklyLimit: usage.weeklyPct.map(StatsFormat.percent) ?? "no percentage"
        case .measuring: nil
        case .apiCost: StatsFormat.cost(usage.costUsd)
        }
    }

    /// "2 tasks have no percentage"; nil when all have one, or when the screen shows none.
    public func missingNote(_ tasks: Int?) -> String? {
        guard self == .weeklyLimit, let tasks, tasks > 0 else { return nil }
        return tasks == 1 ? "1 task has no percentage" : "\(tasks) tasks have no percentage"
    }

    /// "18.7M tokens".
    public static func tokens(_ usage: some StatsUsage) -> String { "\(StatsFormat.tokens(usage.totalTokens)) tokens" }
}

extension WeeklyLimitStatus {
    /// Why there are no percentages yet.
    public var measuringDetail: String {
        accounts.isEmpty
            ? "No Claude account could be read in the last 7 days. Sign in to them again in cswap."
            : "Percentages appear once an account uses 10% more of its week. Until then, Statistics shows tokens."
    }
}

extension StatsRange {
    /// How many weeks the range covers, for the average per week of the ranges where the total can
    /// pass 100 %; nil for 7 days or less. `first` is the oldest usage on screen, which All starts at.
    public func weeks(now: Date, first: Date?) -> Double? {
        switch self {
        case .sixHours, .eightHours, .week: nil
        case .month: 30.0 / 7
        case .all: first.map { max(1, now.timeIntervalSince($0) / (7 * 86_400)) }
        }
    }
}
```

- [ ] **Step 4: Run the checks**

```bash
. "$HOME/.local/share/swiftly/env.sh"
(cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
```

Expected: every `stats…` test passes.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/StatsFormat.swift \
  ios/Sources/ClaudioCore/StatsUnit.swift \
  ios/Tests/ClaudioCoreTests/StatsUnitTests.swift
git commit -m "feat(ios): add StatsUnit to choose between percentage, measuring and API cost"
```

---

### Task 3: Loop Filter, Routes and Networking

The cases are `anyLoop` and `noLoop`, not `any` and `none`: on an optional, `.none` would mean `nil`.

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift`
- Modify: `ios/Sources/Claudio/InboxStore.swift`
- Modify: `ios/Sources/ClaudioCore/StatsFilters.swift`
- Modify: `ios/Sources/ClaudioCore/StatsRoutes.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsFiltersTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsRoutesTests.swift`

- [ ] **Step 1: Write the failing tests**

Edit `ios/Tests/ClaudioCoreTests/StatsFiltersTests.swift`:

```diff
--- a/ios/Tests/ClaudioCoreTests/StatsFiltersTests.swift
+++ b/ios/Tests/ClaudioCoreTests/StatsFiltersTests.swift
@@ -97,3 +97,24 @@ private let now = ISO8601DateFormatter().date(from: "2026-12-23T12:00:00Z")!
     #expect(f.cleared().hasFilters == false)
     #expect(f.cleared().range == .all)
 }
+
+@Test func statsLoopFilterRoundTripsItsQueryValue() {
+    for filter in [StatsLoopFilter.anyLoop, .noLoop, .loop(7)] {
+        #expect(StatsLoopFilter(queryValue: filter.queryValue) == filter)
+    }
+    #expect(StatsLoopFilter(queryValue: "app-updates") == nil)
+}
+
+@Test func statsFiltersSendAndClearTheLoop() {
+    var f = StatsFilters(range: .all, model: "m")
+    f.loop = .noLoop
+    #expect(f.queryItems(now: now).map { "\($0.name)=\($0.value ?? "")" } == ["model=m", "loop=none"])
+    f.model = nil
+    #expect(f.hasFilters)
+    #expect(f.cleared().loop == nil)
+}
+
+@Test func statsFiltersForLoopKeepsTheOtherFilters() {
+    let f = StatsFilters(range: .month, app: "readitsoon", agent: "claude", loop: .anyLoop).forLoop(3)
+    #expect(f == StatsFilters(range: .month, app: "readitsoon", agent: "claude", loop: .loop(3)))
+}
```

Edit `ios/Tests/ClaudioCoreTests/StatsRoutesTests.swift`:

```diff
--- a/ios/Tests/ClaudioCoreTests/StatsRoutesTests.swift
+++ b/ios/Tests/ClaudioCoreTests/StatsRoutesTests.swift
@@ -65,3 +65,23 @@ private let now = ISO8601DateFormatter().date(from: "2026-12-23T12:00:00Z")!
     #expect(narrowed.agent == "agy")
     #expect(narrowed.model == "gemini-4-neon")
 }
+
+@Test func statsRoutesCarryTheLoopFilter() {
+    let f = StatsFilters(range: .all, loop: .loop(3))
+    #expect(APIRoutes.stats(base, filters: f, groupBy: .loopPart, now: now).absoluteString
+            == "http://192.168.1.1:4610/api/stats?loop=3&group_by=loop_part")
+    #expect(APIRoutes.statsTasks(base, filters: f, search: nil, limit: 5, offset: 0, now: now).absoluteString
+            == "http://192.168.1.1:4610/api/stats/tasks?loop=3&limit=5&offset=0")
+}
+
+@Test func statsLoopsRoute() {
+    let f = StatsFilters(range: .week, app: "readitsoon", loop: .anyLoop)
+    #expect(APIRoutes.statsLoops(base, filters: f, now: now).absoluteString
+            == "http://192.168.1.1:4610/api/stats/loops?from=2026-12-16&app=readitsoon&loop=any")
+}
+
+@Test func statsLoopRunsRouteNamesTheLoopOnlyInThePath() {
+    let f = StatsFilters(range: .week, agent: "claude", loop: .loop(3))
+    #expect(APIRoutes.statsLoopRuns(base, loopID: 3, filters: f, limit: 50, offset: 100, now: now).absoluteString
+            == "http://192.168.1.1:4610/api/stats/loops/3/runs?from=2026-12-16&agent=claude&limit=50&offset=100")
+}
```

- [ ] **Step 2: Run them to see them fail**

```bash
. "$HOME/.local/share/swiftly/env.sh" && (cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
```

Expected: FAIL with compile errors such as `cannot find 'StatsLoopFilter' in scope`.

- [ ] **Step 3: Write the core code**

Edit `ios/Sources/ClaudioCore/StatsFilters.swift`:

```diff
--- a/ios/Sources/ClaudioCore/StatsFilters.swift
+++ b/ios/Sources/ClaudioCore/StatsFilters.swift
@@ -109,6 +109,32 @@ public enum StatsRange: String, CaseIterable, Hashable, Sendable {
 /// `group_by` of `GET /api/stats`.
 public enum StatsGroupBy: String, Hashable, Sendable {
     case hour, day, week, model, agent, app
+    case loopPart = "loop_part"
+}
+
+/// The Loop chip: work of any loop, work of none, or one loop.
+public enum StatsLoopFilter: Hashable, Sendable {
+    case anyLoop, noLoop
+    case loop(Int64)
+
+    /// The `loop` query value.
+    public var queryValue: String {
+        switch self {
+        case .anyLoop: "any"
+        case .noLoop: "none"
+        case .loop(let id): String(id)
+        }
+    }
+
+    public init?(queryValue: String) {
+        switch queryValue {
+        case "any": self = .anyLoop
+        case "none": self = .noLoop
+        default:
+            guard let id = Int64(queryValue) else { return nil }
+            self = .loop(id)
+        }
+    }
 }
 
 /// `metric` of `GET /api/stats/top`.
@@ -154,17 +180,19 @@ public struct StatsFilters: Hashable, Sendable {
     /// "claude" or "agy".
     public var agent: String?
     public var model: String?
+    public var loop: StatsLoopFilter?
 
     /// The agents a chip can pick.
     public static let agents = ["claude", "agy"]
 
     public init(range: StatsRange = .week, app: String? = nil, projectID: Int64? = nil,
-                agent: String? = nil, model: String? = nil) {
+                agent: String? = nil, model: String? = nil, loop: StatsLoopFilter? = nil) {
         self.range = range
         self.app = app
         self.projectID = projectID
         self.agent = agent
         self.model = model
+        self.loop = loop
     }
 
     /// Picking another app drops the project (a project belongs to one app).
@@ -174,19 +202,26 @@ public struct StatsFilters: Hashable, Sendable {
     }
 
     /// True when any chip is set (the range does not count).
-    public var hasFilters: Bool { app != nil || projectID != nil || agent != nil || model != nil }
+    public var hasFilters: Bool { app != nil || projectID != nil || agent != nil || model != nil || loop != nil }
 
     /// The same range with every chip cleared.
     public func cleared() -> StatsFilters { StatsFilters(range: range) }
 
-    /// The same range, app, project and agent filters, narrowed to one model.
+    /// The same filters, narrowed to one model.
     public func forModel(_ model: String) -> StatsFilters {
         var copy = self
         copy.model = model
         return copy
     }
 
-    /// `from`, `app`, `project_id`, `agent`, `model` for the ones that are set.
+    /// The same filters, narrowed to one loop.
+    public func forLoop(_ id: Int64) -> StatsFilters {
+        var copy = self
+        copy.loop = .loop(id)
+        return copy
+    }
+
+    /// `from`, `app`, `project_id`, `agent`, `model`, `loop` for the ones that are set.
     public func queryItems(now: Date) -> [URLQueryItem] {
         var items: [URLQueryItem] = []
         if let from = range.from(now: now) { items.append(URLQueryItem(name: "from", value: from)) }
@@ -194,6 +229,7 @@ public struct StatsFilters: Hashable, Sendable {
         if let projectID { items.append(URLQueryItem(name: "project_id", value: String(projectID))) }
         if let agent { items.append(URLQueryItem(name: "agent", value: agent)) }
         if let model { items.append(URLQueryItem(name: "model", value: model)) }
+        if let loop { items.append(URLQueryItem(name: "loop", value: loop.queryValue)) }
         return items
     }
 }
```

Edit `ios/Sources/ClaudioCore/StatsRoutes.swift`:

```diff
--- a/ios/Sources/ClaudioCore/StatsRoutes.swift
+++ b/ios/Sources/ClaudioCore/StatsRoutes.swift
@@ -39,6 +39,23 @@ extension APIRoutes {
         return withQuery(base.appending(path: "api/stats/tasks"), items)
     }
 
+    /// GET: `StatsLoopsResponse`, the totals of every loop that passes the filters.
+    public static func statsLoops(_ base: URL, filters: StatsFilters, now: Date = Date()) -> URL {
+        withQuery(base.appending(path: "api/stats/loops"), filters.queryItems(now: now))
+    }
+
+    /// GET: a `StatsLoopRunsPage` of one loop, newest first. The path already names the loop, so
+    /// the loop filter is left out.
+    public static func statsLoopRuns(_ base: URL, loopID: Int64, filters: StatsFilters, limit: Int, offset: Int,
+                                     now: Date = Date()) -> URL {
+        var filters = filters
+        filters.loop = nil
+        var items = filters.queryItems(now: now)
+        items.append(URLQueryItem(name: "limit", value: String(limit)))
+        items.append(URLQueryItem(name: "offset", value: String(offset)))
+        return withQuery(base.appending(path: "api/stats/loops/\(loopID)/runs"), items)
+    }
+
     /// Appends `items` with every character but `A-Za-z0-9-._~` percent-encoded, so `+`, `&`
     /// and spaces in an app name or search text reach a Go server intact.
     static func withQuery(_ url: URL, _ items: [URLQueryItem]) -> URL {
```

- [ ] **Step 4: Write the app code**

Edit `ios/Sources/Claudio/APIClient.swift`:

```diff
--- a/ios/Sources/Claudio/APIClient.swift
+++ b/ios/Sources/Claudio/APIClient.swift
@@ -417,6 +417,18 @@ struct APIClient: Sendable {
                                                                         allStatuses: allStatuses, now: now))
     }
 
+    /// What each loop used, or nil on an older server.
+    func statsLoops(_ filters: StatsFilters, now: Date = Date()) async throws -> StatsLoopsResponse? {
+        try await getOptional(StatsLoopsResponse.self, APIRoutes.statsLoops(baseURL, filters: filters, now: now))
+    }
+
+    /// One page of a loop's runs with their usage; nil when the loop or the route does not exist.
+    func statsLoopRuns(_ loopID: Int64, filters: StatsFilters, limit: Int, offset: Int,
+                       now: Date = Date()) async throws -> StatsLoopRunsPage? {
+        try await getOptional(StatsLoopRunsPage.self, APIRoutes.statsLoopRuns(baseURL, loopID: loopID, filters: filters,
+                                                                              limit: limit, offset: offset, now: now))
+    }
+
     /// One page of bell notifications, newest first, or nil on an older server (404).
     func bellNotificationsPage(limit: Int, before: String? = nil) async throws -> BellNotificationPage? {
         try await getOptional(BellNotificationPage.self, APIRoutes.bellNotifications(baseURL, limit: limit, before: before))
```

Edit `ios/Sources/Claudio/InboxStore.swift`:

```diff
--- a/ios/Sources/Claudio/InboxStore.swift
+++ b/ios/Sources/Claudio/InboxStore.swift
@@ -1433,6 +1433,15 @@ final class InboxStore {
         try await client.statsTasks(filters, search: search, limit: limit, offset: offset, allStatuses: allStatuses, now: now)
     }
 
+    func statsLoops(_ filters: StatsFilters, now: Date = Date()) async throws -> StatsLoopsResponse? {
+        try await client.statsLoops(filters, now: now)
+    }
+
+    func statsLoopRuns(_ loopID: Int64, filters: StatsFilters, limit: Int, offset: Int,
+                       now: Date = Date()) async throws -> StatsLoopRunsPage? {
+        try await client.statsLoopRuns(loopID, filters: filters, limit: limit, offset: offset, now: now)
+    }
+
     /// What agents notified about one task.
     func taskNotifications(_ id: Int64) async throws -> [TaskNotification] {
         try await client.taskNotifications(id)
```

- [ ] **Step 5: Run the checks**

```bash
. "$HOME/.local/share/swiftly/env.sh"
(cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
scripts/check-macos-build
```

Expected: every `stats…` test passes; the macOS check ends with `Build of target: 'Claudio' complete!`.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift \
  ios/Sources/Claudio/InboxStore.swift \
  ios/Sources/ClaudioCore/StatsFilters.swift \
  ios/Sources/ClaudioCore/StatsRoutes.swift \
  ios/Tests/ClaudioCoreTests/StatsFiltersTests.swift \
  ios/Tests/ClaudioCoreTests/StatsRoutesTests.swift
git commit -m "feat(ios): add the loop filter and the loop statistics routes"
```

---

### Task 4: The Percentage Replaces API Cost Everywhere

The tile, the chart switch, the model rows, the ranking, the task rows, the run page and the closing note. All of it changes in one task because the enums are switched over in the views. With an older server each of these still shows API cost. Ranges longer than a week add an average per week.

This task uses `LoopDisplay.dateTimeLabel` from plan 4.

**Files:**
- Modify: `ios/Sources/Claudio/Statistics/ModelTasksView.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsCharts.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsKPIGrid.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsModel.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsTaskRows.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsView.swift`
- Modify: `ios/Sources/Claudio/Statistics/TaskRunView.swift`
- Create: `ios/Sources/Claudio/Statistics/WeeklyLimitNotes.swift`
- Modify: `ios/Sources/ClaudioCore/StatsAggregation.swift`
- Modify: `ios/Sources/ClaudioCore/StatsFilters.swift`
- Modify: `ios/Sources/ClaudioCore/StatsUnit.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsUnitTests.swift`

- [ ] **Step 1: Write the failing tests**

Edit `ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift`:

```diff
--- a/ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift
+++ b/ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift
@@ -85,8 +85,31 @@ private func day(_ key: String) -> Date { StatsDay.date(from: key)! }
 @Test func statsAggKPITilesFormatTheTotals() {
     let totals = StatsGroup(tasks: 12, inputTokens: 10, outputTokens: 3_475_607, cacheReadTokens: 1_000_000,
                             cacheWriteTokens: 0, costUsd: 334.13, medianPeakContext: 68_046, maxPeakContext: 262_012)
-    let tiles = StatsAggregation.kpiTiles(totals: totals)
+    let tiles = StatsAggregation.kpiTiles(totals: totals, unit: .apiCost)
     #expect(tiles.map(\.id) == ["tasks", "output", "tokens", "cost", "median"])
     #expect(tiles.map(\.value) == ["12", "3.48M", "4.48M", "$334.13", "68.0k"])
     #expect(tiles.map(\.title) == ["Tasks run", "Output tokens", "Total tokens", "API-equivalent cost", "Median peak context"])
 }
+
+@Test func statsAggWeeklyLimitBarsSkipUsageWithNoPercentage() {
+    let opus = StatsSeries(model: "claude-opus-5-6", groups: [StatsGroup(key: "2026-12-21", inputTokens: 10, weeklyPct: 0.5)])
+    let gemini = StatsSeries(model: "gemini-4-neon", groups: [StatsGroup(key: "2026-12-20", inputTokens: 90)])
+    #expect(StatsAggregation.stackedPoints(series: [opus, gemini], metric: .weeklyLimit).map(\.value) == [0.5])
+    #expect(StatsAggregation.stackedPoints(series: [opus, gemini], metric: .tokens).map(\.value) == [90, 10])
+    #expect(StatsAggregation.firstBar([opus, gemini]) == day("2026-12-20"))
+    #expect(StatsAggregation.firstBar([]) == nil)
+}
+
+@Test func statsAggKPITilesShowTheWeeklyLimitInsteadOfCost() {
+    let totals = StatsGroup(tasks: 12, costUsd: 334.13, weeklyPct: 30)
+    #expect(StatsAggregation.kpiTiles(totals: totals, unit: .weeklyLimit).map(\.id) == ["tasks", "output", "tokens", "weekly", "median"])
+    let month = StatsAggregation.kpiTiles(totals: totals, unit: .weeklyLimit, weeks: 30.0 / 7)
+    #expect(month.first { $0.id == "weekly" } == KPITile(id: "weekly", title: "Of your weekly limit", value: "30.0%"))
+    #expect(month.first { $0.id == "weekly_average" } == KPITile(id: "weekly_average", title: "Average per week", value: "7.0%"))
+}
+
+@Test func statsAggKPITilesWithNoPercentage() {
+    let agyOnly = StatsGroup(tasks: 2, inputTokens: 5, tasksWithoutPct: 2)
+    #expect(StatsAggregation.unitTiles(agyOnly, unit: .weeklyLimit, weeks: 2).map(\.value) == ["–"])
+    #expect(StatsAggregation.unitTiles(agyOnly, unit: .measuring, weeks: 2).isEmpty)
+}
```

Edit `ios/Tests/ClaudioCoreTests/StatsUnitTests.swift`:

```diff
--- a/ios/Tests/ClaudioCoreTests/StatsUnitTests.swift
+++ b/ios/Tests/ClaudioCoreTests/StatsUnitTests.swift
@@ -60,3 +60,51 @@ private let agy = RunStats(agent: "agy", totalTokens: 2_900_000)
     #expect(StatsRange.all.weeks(now: now, first: now.addingTimeInterval(-21 * 86_400)) == 3)
     #expect(StatsRange.all.weeks(now: now, first: now.addingTimeInterval(-86_400)) == 1)
 }
+
+@Test func statsUnitOffersOnlyWhatTheServerKnows() {
+    #expect(StatsUnit.weeklyLimit.metrics == [.tokens, .weeklyLimit])
+    #expect(StatsUnit.measuring.metrics == [.tokens])
+    #expect(StatsUnit.apiCost.metrics == [.tokens, .cost])
+    #expect(!StatsUnit.weeklyLimit.topMetrics.contains(.cost))
+    #expect(!StatsUnit.measuring.topMetrics.contains(.weeklyPct))
+    #expect(!StatsUnit.apiCost.topMetrics.contains(.weeklyPct))
+}
+
+@Test func statsUnitResolvesAChoiceTheServerLacks() {
+    #expect(StatsUnit.apiCost.resolve(StatsMetric.weeklyLimit) == .cost)
+    #expect(StatsUnit.measuring.resolve(StatsMetric.weeklyLimit) == .tokens)
+    #expect(StatsUnit.weeklyLimit.resolve(StatsMetric.tokens) == .tokens)
+    #expect(StatsUnit.apiCost.resolve(StatsTopMetric.weeklyPct) == .cost)
+    #expect(StatsUnit.measuring.resolve(StatsTopMetric.weeklyPct) == .tokens)
+    #expect(StatsUnit.weeklyLimit.resolve(StatsTopMetric.duration) == .duration)
+}
+
+@Test func statsUnitRunLine() {
+    #expect(StatsUnit.weeklyLimit.runLabel == "Limit")
+    #expect(StatsUnit.weeklyLimit.runValue(priced) == "3.2% of your weekly limit (estimate)")
+    #expect(StatsUnit.weeklyLimit.runValue(agy) == "no percentage")
+    #expect(StatsUnit.measuring.runValue(priced) == "measuring your weekly limit")
+    #expect(StatsUnit.apiCost.runLabel == "Cost")
+    #expect(StatsUnit.apiCost.runValue(priced) == "$64.00 (API-equivalent)")
+    #expect(StatsUnit.apiCost.runValue(agy) == "cost unknown")
+}
+
+@Test func statsMetricTitlesAndAxis() {
+    #expect(StatsMetric.weeklyLimit.chartTitle(per: "day") == "Weekly limit used per day")
+    #expect(StatsMetric.tokens.chartTitle(per: "hour") == "Tokens per hour")
+    #expect(StatsMetric.weeklyLimit.axisLabel(1.5) == "1.5%")
+    #expect(StatsMetric.tokens.axisLabel(1_500_000) == "1.50M")
+    #expect(StatsTopMetric.weeklyPct.rawValue == "weekly_pct")
+}
+
+@Test func statsAccountLinesSayWhenEachWasRead() {
+    var utc = Calendar(identifier: .gregorian)
+    utc.timeZone = .gmt
+    let now = ISO8601DateFormatter().date(from: "2027-01-15T12:00:00Z")!
+    let limit = WeeklyLimitStatus(measured: true, accounts: [
+        WeeklyLimitAccount(account: "one@example.com", lastReadAt: now.addingTimeInterval(-3 * 3600)),
+        WeeklyLimitAccount(account: "two@example.com", lastReadAt: now.addingTimeInterval(-27 * 3600), estimated: true),
+    ])
+    #expect(limit.accountLines(now: now, calendar: utc)
+            == ["one@example.com · read today 9:00", "two@example.com · read yesterday 9:00 · size estimated"])
+}
```

- [ ] **Step 2: Run them to see them fail**

```bash
. "$HOME/.local/share/swiftly/env.sh" && (cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
```

Expected: FAIL with compile errors such as `type 'StatsMetric' has no member 'weeklyLimit'`.

- [ ] **Step 3: Write the core code**

Edit `ios/Sources/ClaudioCore/StatsAggregation.swift`:

```diff
--- a/ios/Sources/ClaudioCore/StatsAggregation.swift
+++ b/ios/Sources/ClaudioCore/StatsAggregation.swift
@@ -1,13 +1,17 @@
 import Foundation
 
 extension StatsGroup {
-    /// What a chart bar plots for this group.
-    public func value(for metric: StatsMetric) -> Double {
+    /// What a chart bar plots for this group; nil when it has no percentage, which is not 0 %.
+    public func value(for metric: StatsMetric) -> Double? {
         switch metric {
         case .tokens: Double(totalTokens)
+        case .weeklyLimit: weeklyPct
         case .cost: costUsd ?? 0
         }
     }
+
+    /// When this group's bar starts; nil when the key is not a UTC day or hour.
+    var barStart: Date? { key.flatMap { StatsDay.date(from: $0) ?? StatsInstant.date(from: $0) } }
 }
 
 /// The per-day (or per-hour, per-week) rows of one model, from `GET /api/stats?group_by=day&model=<id>`.
@@ -89,18 +93,23 @@ public struct KPITile: Hashable, Sendable, Identifiable {
 /// Pure shaping of stats responses into what the Statistics screen draws.
 public enum StatsAggregation {
     /// Every series' rows as bar segments, oldest first, models in name order within a bar.
-    /// Rows whose key is not a UTC day or hour are skipped.
+    /// Rows whose key is not a UTC day or hour, or that have no value for the metric, are skipped.
     public static func stackedPoints(series: [StatsSeries], metric: StatsMetric) -> [StatsChartPoint] {
         var points: [StatsChartPoint] = []
         for s in series {
             for group in s.groups {
-                guard let key = group.key, let day = StatsDay.date(from: key) ?? StatsInstant.date(from: key) else { continue }
-                points.append(StatsChartPoint(day: day, model: s.model, value: group.value(for: metric)))
+                guard let day = group.barStart, let value = group.value(for: metric) else { continue }
+                points.append(StatsChartPoint(day: day, model: s.model, value: value))
             }
         }
         return points.sorted { ($0.day, $0.model) < ($1.day, $1.model) }
     }
 
+    /// The start of the oldest bar.
+    public static func firstBar(_ series: [StatsSeries]) -> Date? {
+        series.flatMap(\.groups).compactMap(\.barStart).min()
+    }
+
     /// The agent groups as shares of all tokens, biggest first.
     public static func agentShares(_ groups: [StatsGroup]) -> [AgentShare] {
         let all = groups.reduce(Int64(0)) { $0 + $1.totalTokens }
@@ -142,14 +151,31 @@ public enum StatsAggregation {
         return counts.max { ($0.value, $0.key) < ($1.value, $1.key) }?.key ?? 0
     }
 
-    /// Tasks run, output tokens, total tokens, API-equivalent cost, median peak context.
-    public static func kpiTiles(totals: StatsGroup) -> [KPITile] {
+    /// Tasks run, output tokens, total tokens, what the unit shows, median peak context.
+    public static func kpiTiles(totals: StatsGroup, unit: StatsUnit, weeks: Double? = nil) -> [KPITile] {
         [
             KPITile(id: "tasks", title: "Tasks run", value: String(totals.tasks)),
             KPITile(id: "output", title: "Output tokens", value: StatsFormat.tokens(totals.outputTokens)),
             KPITile(id: "tokens", title: "Total tokens", value: StatsFormat.tokens(totals.totalTokens)),
-            KPITile(id: "cost", title: "API-equivalent cost", value: StatsFormat.cost(totals.costUsd)),
+        ] + unitTiles(totals, unit: unit, weeks: weeks) + [
             KPITile(id: "median", title: "Median peak context", value: StatsFormat.tokens(totals.medianPeakContext)),
         ]
     }
+
+    /// The share of the weekly limit, with the average per week when `weeks` is set; nothing while
+    /// it is being measured; the API cost with an older server.
+    public static func unitTiles(_ usage: some StatsUsage, unit: StatsUnit, weeks: Double?) -> [KPITile] {
+        switch unit {
+        case .measuring:
+            return []
+        case .apiCost:
+            return [KPITile(id: "cost", title: "API-equivalent cost", value: StatsFormat.cost(usage.costUsd))]
+        case .weeklyLimit:
+            var tiles = [KPITile(id: "weekly", title: "Of your weekly limit", value: usage.weeklyPct.map(StatsFormat.percent) ?? "–")]
+            if let weeks, let pct = usage.weeklyPct {
+                tiles.append(KPITile(id: "weekly_average", title: "Average per week", value: StatsFormat.percent(pct / weeks)))
+            }
+            return tiles
+        }
+    }
 }
```

Edit `ios/Sources/ClaudioCore/StatsFilters.swift`:

```diff
--- a/ios/Sources/ClaudioCore/StatsFilters.swift
+++ b/ios/Sources/ClaudioCore/StatsFilters.swift
@@ -139,12 +139,14 @@ public enum StatsLoopFilter: Hashable, Sendable {
 
 /// `metric` of `GET /api/stats/top`.
 public enum StatsTopMetric: String, CaseIterable, Hashable, Sendable {
+    case weeklyPct = "weekly_pct"
     case cost, tokens, output
     case peakContext = "peak_context"
     case duration
 
     public var title: String {
         switch self {
+        case .weeklyPct: "Weekly limit"
         case .cost: "Cost"
         case .tokens: "Tokens"
         case .output: "Output tokens"
@@ -156,6 +158,7 @@ public enum StatsTopMetric: String, CaseIterable, Hashable, Sendable {
     /// The leaderboard's section title.
     public var leaderboardTitle: String {
         switch self {
+        case .weeklyPct: "Most of your weekly limit"
         case .cost: "Most expensive tasks"
         case .tokens: "Most tokens"
         case .output: "Most output tokens"
@@ -167,9 +170,33 @@ public enum StatsTopMetric: String, CaseIterable, Hashable, Sendable {
 
 /// What the stacked chart plots per bar.
 public enum StatsMetric: String, CaseIterable, Hashable, Sendable {
-    case tokens, cost
+    case tokens, weeklyLimit, cost
 
-    public var title: String { self == .tokens ? "Tokens" : "Cost" }
+    public var title: String {
+        switch self {
+        case .tokens: "Tokens"
+        case .weeklyLimit: "Weekly limit"
+        case .cost: "Cost"
+        }
+    }
+
+    /// The chart's title: "Weekly limit used per day".
+    public func chartTitle(per unitName: String) -> String {
+        switch self {
+        case .tokens: "Tokens per \(unitName)"
+        case .weeklyLimit: "Weekly limit used per \(unitName)"
+        case .cost: "API-equivalent cost per \(unitName)"
+        }
+    }
+
+    /// A value on the chart's vertical axis.
+    public func axisLabel(_ value: Double) -> String {
+        switch self {
+        case .tokens: StatsFormat.tokens(Int64(value))
+        case .weeklyLimit: StatsFormat.percent(value)
+        case .cost: StatsFormat.cost(value)
+        }
+    }
 }
 
 /// The range and the chips of the Statistics screen: the query every stats request shares.
```

Edit `ios/Sources/ClaudioCore/StatsUnit.swift`:

```diff
--- a/ios/Sources/ClaudioCore/StatsUnit.swift
+++ b/ios/Sources/ClaudioCore/StatsUnit.swift
@@ -35,6 +35,45 @@ public enum StatsUnit: Hashable, Sendable {
         return tasks == 1 ? "1 task has no percentage" : "\(tasks) tasks have no percentage"
     }
 
+    /// What the usage charts can plot. One option needs no switch.
+    public var metrics: [StatsMetric] {
+        switch self {
+        case .weeklyLimit: [.tokens, .weeklyLimit]
+        case .measuring: [.tokens]
+        case .apiCost: [.tokens, .cost]
+        }
+    }
+
+    /// What the ranking can sort by, the default first.
+    public var topMetrics: [StatsTopMetric] {
+        let others: [StatsTopMetric] = [.tokens, .output, .peakContext, .duration]
+        return switch self {
+        case .weeklyLimit: [.weeklyPct] + others
+        case .measuring: others
+        case .apiCost: [.cost] + others
+        }
+    }
+
+    /// The same choice when this unit has it, else what stands in for it.
+    public func resolve(_ metric: StatsMetric) -> StatsMetric {
+        metrics.contains(metric) ? metric : metrics[metrics.count - 1]
+    }
+
+    public func resolve(_ metric: StatsTopMetric) -> StatsTopMetric {
+        topMetrics.contains(metric) ? metric : topMetrics[0]
+    }
+
+    /// The run page's line about one run.
+    public var runLabel: String { self == .apiCost ? "Cost" : "Limit" }
+
+    public func runValue(_ run: some StatsUsage) -> String {
+        switch self {
+        case .weeklyLimit: run.weeklyPct.map { "\(StatsFormat.percent($0)) of your weekly limit (estimate)" } ?? "no percentage"
+        case .measuring: "measuring your weekly limit"
+        case .apiCost: run.costUsd == nil ? "cost unknown" : "\(StatsFormat.cost(run.costUsd)) (API-equivalent)"
+        }
+    }
+
     /// "18.7M tokens".
     public static func tokens(_ usage: some StatsUsage) -> String { "\(StatsFormat.tokens(usage.totalTokens)) tokens" }
 }
@@ -46,6 +85,14 @@ extension WeeklyLimitStatus {
             ? "No Claude account could be read in the last 7 days. Sign in to them again in cswap."
             : "Percentages appear once an account uses 10% more of its week. Until then, Statistics shows tokens."
     }
+
+    /// Who makes up 100 % and when each was read: "one@example.com · read today 9:00".
+    public func accountLines(now: Date = .now, calendar: Calendar = .current) -> [String] {
+        accounts.map { account in
+            let read = LoopDisplay.dateTimeLabel(account.lastReadAt, now: now, calendar: calendar, lowercaseRelativeDay: true)
+            return "\(account.account) · read \(read)" + (account.estimated ? " · size estimated" : "")
+        }
+    }
 }
 
 extension StatsRange {
```

- [ ] **Step 4: Write the app code**

Edit `ios/Sources/Claudio/Statistics/ModelTasksView.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/ModelTasksView.swift
+++ b/ios/Sources/Claudio/Statistics/ModelTasksView.swift
@@ -86,10 +86,12 @@ final class ModelTasksModel {
 struct ModelTasksView: View {
     @Environment(InboxStore.self) private var store
     let modelName: String
+    let unit: StatsUnit
     @State private var model: ModelTasksModel
 
-    init(modelName: String, filters: StatsFilters, now: Date) {
+    init(modelName: String, filters: StatsFilters, now: Date, unit: StatsUnit) {
         self.modelName = modelName
+        self.unit = unit
         _model = State(initialValue: ModelTasksModel(filters: filters, now: now))
     }
 
@@ -127,7 +129,7 @@ struct ModelTasksView: View {
                 Text("No tasks used this model in this range.").foregroundStyle(.secondary)
             }
             ForEach(model.tasks) { row in
-                StatsTaskRow(task: row.task, stats: row.runStats, trailing: StatsFormat.cost(row.runStats.costUsd))
+                StatsTaskRow(task: row.task, stats: row.runStats, trailing: unit.headline(row.runStats), unit: unit)
             }
             if model.hasMore {
                 Button("Load more (\(model.tasks.count) of \(model.total))") {
```

Edit `ios/Sources/Claudio/Statistics/StatisticsCharts.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsCharts.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsCharts.swift
@@ -2,23 +2,26 @@ import Charts
 import SwiftUI
 import ClaudioCore
 
-/// Tokens or cost per day (per hour for the hour ranges, per week for All), stacked by model, with the tokens ⇄ cost toggle.
+/// Tokens or weekly limit used per day (per hour for the hour ranges, per week for All), stacked by
+/// model. The switch is hidden while only tokens are known.
 struct UsageChartSection: View {
     @Bindable var model: StatisticsModel
 
     var body: some View {
         Section {
-            Picker("Metric", selection: $model.metric) {
-                ForEach(StatsMetric.allCases, id: \.self) { Text($0.title).tag($0) }
+            if model.unit.metrics.count > 1 {
+                Picker("Metric", selection: $model.metric) {
+                    ForEach(model.unit.metrics, id: \.self) { Text($0.title).tag($0) }
+                }
+                .pickerStyle(.segmented)
             }
-            .pickerStyle(.segmented)
             if model.chartPoints.isEmpty {
-                Text("No runs in this range.").foregroundStyle(.secondary)
+                Text(model.totals.totalTokens > 0 ? "Nothing in this range has a percentage." : "No runs in this range.").foregroundStyle(.secondary)
             } else {
                 chart
             }
         } header: {
-            Text("\(model.metric == .tokens ? "Tokens" : "API-equivalent cost") per \(model.chartRange.chartUnitName)")
+            Text(model.metric.chartTitle(per: model.chartRange.chartUnitName))
         }
     }
 
@@ -52,9 +55,7 @@ struct UsageChartSection: View {
             AxisMarks { value in
                 AxisGridLine()
                 AxisValueLabel {
-                    if let v = value.as(Double.self) {
-                        Text(model.metric == .tokens ? StatsFormat.tokens(Int64(v)) : StatsFormat.cost(v))
-                    }
+                    if let v = value.as(Double.self) { Text(model.metric.axisLabel(v)) }
                 }
             }
         }
@@ -92,11 +93,12 @@ struct AgentSplitSection: View {
     }
 }
 
-/// One line per model: tasks, tokens, cost. Tapping a model pushes the tasks that used it.
+/// One line per model: tasks, tokens, share of the weekly limit. Tapping a model pushes the tasks that used it.
 struct ModelTableSection: View {
     var rows: [StatsGroup]
     var filters: StatsFilters
     var now: Date
+    var unit: StatsUnit
 
     var body: some View {
         Section("Models") {
@@ -106,7 +108,7 @@ struct ModelTableSection: View {
             ForEach(rows) { row in
                 if let modelName = row.key, !modelName.isEmpty {
                     NavigationLink {
-                        ModelTasksView(modelName: modelName, filters: filters.forModel(modelName), now: now)
+                        ModelTasksView(modelName: modelName, filters: filters.forModel(modelName), now: now, unit: unit)
                     } label: {
                         HStack {
                             rowSummary(name: modelName, row: row)
@@ -129,7 +131,7 @@ struct ModelTableSection: View {
     private func rowSummary(name: String, row: StatsGroup) -> some View {
         VStack(alignment: .leading, spacing: 2) {
             Text(name).font(.subheadline)
-            Text("\(row.tasks) tasks · \(StatsFormat.tokens(row.totalTokens)) tokens · \(StatsFormat.cost(row.costUsd))")
+            Text(["\(row.tasks) tasks", StatsUnit.tokens(row), unit.caption(row)].compactMap { $0 }.joined(separator: " · "))
                 .font(.caption)
                 .foregroundStyle(.secondary)
                 .monospacedDigit()
```

Edit `ios/Sources/Claudio/Statistics/StatisticsKPIGrid.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsKPIGrid.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsKPIGrid.swift
@@ -1,7 +1,7 @@
 import SwiftUI
 import ClaudioCore
 
-/// Tasks run, output tokens, total tokens, API-equivalent cost, median peak context.
+/// The headline numbers as tiles, for the whole screen or for one loop.
 struct StatisticsKPIGrid: View {
     var tiles: [KPITile]
 
@@ -30,6 +30,7 @@ struct StatisticsKPIGrid: View {
 #Preview {
     StatisticsKPIGrid(tiles: StatsAggregation.kpiTiles(totals: StatsGroup(
         tasks: 243, inputTokens: 40_000, outputTokens: 3_475_607, cacheReadTokens: 90_000_000,
-        cacheWriteTokens: 4_000_000, costUsd: 334.13, medianPeakContext: 68_046, maxPeakContext: 262_012)))
+        cacheWriteTokens: 4_000_000, costUsd: 334.13, weeklyPct: 7.1, medianPeakContext: 68_046, maxPeakContext: 262_012),
+        unit: .weeklyLimit))
         .padding()
 }
```

Edit `ios/Sources/Claudio/Statistics/StatisticsModel.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsModel.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsModel.swift
@@ -22,13 +22,15 @@ final class StatisticsModel {
 
     var filters = StatsFilters()
     var metric: StatsMetric = .tokens
-    var topMetric: StatsTopMetric = .cost
+    var topMetric: StatsTopMetric = .weeklyPct
     var searchText = ""
 
     private(set) var phase: Phase = .loading
     /// True once a first load finished, so the chips stay up while a later reload runs.
     private(set) var hasLoadedOnce = false
     private(set) var totals = StatsGroup.empty
+    /// The accounts behind the percentages; nil on an older server, which shows API cost.
+    private(set) var weeklyLimit: WeeklyLimitStatus?
     private(set) var agentShares: [AgentShare] = []
     private(set) var modelRows: [StatsGroup] = []
     private(set) var series: [StatsSeries] = []
@@ -61,7 +63,10 @@ final class StatisticsModel {
     var chartDomain: ClosedRange<Date>? { chartRange.chartDomain(now: loadedNow) }
     var bins: [ContextBin] { StatsAggregation.contextBins(peaks: peaks) }
     var windowRule: Int64? { StatsAggregation.windowRule(window: commonWindow, bins: bins) }
-    var kpis: [KPITile] { StatsAggregation.kpiTiles(totals: totals) }
+    var unit: StatsUnit { StatsUnit(weeklyLimit) }
+    /// Set for the ranges longer than a week, whose total can pass 100 %.
+    var weeks: Double? { chartRange.weeks(now: loadedNow, first: StatsAggregation.firstBar(series)) }
+    var kpis: [KPITile] { StatsAggregation.kpiTiles(totals: totals, unit: unit, weeks: weeks) }
     var hasMoreTasks: Bool { tasks.count < tasksTotal }
 
     /// Reloads everything for the current filters and search.
@@ -69,7 +74,6 @@ final class StatisticsModel {
         generation += 1
         let gen = generation
         let filters = filters
-        let topMetric = topMetric
         let search = trimmedSearch
         // One clock reading for every call, so the windows of the requests agree.
         let now = Date()
@@ -79,6 +83,8 @@ final class StatisticsModel {
                 if gen == generation { phase = .unsupported }
                 return
             }
+            let unit = StatsUnit(byAgent.weeklyLimit)
+            let topMetric = unit.resolve(self.topMetric)
             let chartGroupBy = filters.range.chartGroupBy
             let perModel = try await withThrowingTaskGroup(of: (Int, StatsSeries?).self) { group in
                 for (index, row) in byModel.groups.enumerated() {
@@ -110,6 +116,9 @@ final class StatisticsModel {
             }
             guard gen == generation else { return }
             totals = byAgent.totals
+            weeklyLimit = byAgent.weeklyLimit
+            metric = unit.resolve(metric)
+            self.topMetric = unit.resolve(self.topMetric)
             agentShares = StatsAggregation.agentShares(byAgent.groups)
             modelRows = StatsAggregation.modelRows(byModel.groups)
             knownModels = Array(Set(knownModels).union(byModel.groups.compactMap(\.key))).sorted()
```

Edit `ios/Sources/Claudio/Statistics/StatisticsTaskRows.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsTaskRows.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsTaskRows.swift
@@ -7,10 +7,11 @@ struct StatsTaskRow: View {
     var task: StatsTaskRef
     var stats: RunStats
     var trailing: String
+    var unit: StatsUnit
 
     var body: some View {
         NavigationLink {
-            TaskRunView(task: task)
+            TaskRunView(task: task, unit: unit)
         } label: {
             VStack(alignment: .leading, spacing: 4) {
                 HStack(alignment: .firstTextBaseline) {
@@ -40,7 +41,8 @@ extension StatsTopMetric {
     /// The number a leaderboard row shows for this metric.
     func value(of stats: RunStats) -> String {
         switch self {
-        case .cost: StatsFormat.cost(stats.costUsd)
+        case .weeklyPct: StatsUnit.weeklyLimit.headline(stats)
+        case .cost: StatsUnit.apiCost.headline(stats)
         case .tokens: StatsFormat.tokens(stats.totalTokens)
         case .output: StatsFormat.tokens(stats.outputTokens)
         case .peakContext: StatsFormat.tokens(stats.peakContextTokens)
@@ -57,7 +59,7 @@ struct LeaderboardSection: View {
     var body: some View {
         Section {
             Picker("Rank by", selection: $model.topMetric) {
-                ForEach(StatsTopMetric.allCases, id: \.self) { Text($0.title).tag($0) }
+                ForEach(model.unit.topMetrics, id: \.self) { Text($0.title).tag($0) }
             }
             .pickerStyle(.menu)
             .onChange(of: model.topMetric) { Task { await model.reloadTop(store) } }
@@ -65,7 +67,7 @@ struct LeaderboardSection: View {
                 Text("No finished tasks with runs in this range.").foregroundStyle(.secondary)
             }
             ForEach(model.top) { row in
-                StatsTaskRow(task: row.task, stats: row.runStats, trailing: model.topMetric.value(of: row.runStats))
+                StatsTaskRow(task: row.task, stats: row.runStats, trailing: model.topMetric.value(of: row.runStats), unit: model.unit)
             }
         } header: {
             Text(model.topMetric.leaderboardTitle)
@@ -73,7 +75,7 @@ struct LeaderboardSection: View {
     }
 }
 
-/// The task search (option B): finished tasks with their cost and context, newest first.
+/// The task search (option B): finished tasks with their usage and context, newest first.
 struct TaskSearchSection: View {
     @Environment(InboxStore.self) private var store
     var model: StatisticsModel
@@ -85,7 +87,7 @@ struct TaskSearchSection: View {
                     .foregroundStyle(.secondary)
             }
             ForEach(model.tasks) { row in
-                StatsTaskRow(task: row.task, stats: row.runStats, trailing: StatsFormat.cost(row.runStats.costUsd))
+                StatsTaskRow(task: row.task, stats: row.runStats, trailing: model.unit.headline(row.runStats), unit: model.unit)
             }
             if model.hasMoreTasks {
                 Button("Load more (\(model.tasks.count) of \(model.tasksTotal))") {
```

Edit `ios/Sources/Claudio/Statistics/StatisticsView.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsView.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsView.swift
@@ -40,17 +40,17 @@ struct StatisticsView: View {
 
     @ViewBuilder private var content: some View {
         Section { StatisticsFilterBar(model: model) }
-        Section { StatisticsKPIGrid(tiles: model.kpis) }
+        Section {
+            StatisticsKPIGrid(tiles: model.kpis)
+            if model.unit == .measuring, let limit = model.weeklyLimit { MeasuringLimitRow(limit: limit) }
+        }
         UsageChartSection(model: model)
         AgentSplitSection(shares: model.agentShares)
-        ModelTableSection(rows: model.modelRows, filters: model.loadedFilters, now: model.loadedNow)
+        ModelTableSection(rows: model.modelRows, filters: model.loadedFilters, now: model.loadedNow, unit: model.unit)
         ContextHistogramSection(bins: model.bins, rule: model.windowRule, window: model.commonWindow,
                                 sampled: model.peaks.count, total: model.peaksTotal)
         LeaderboardSection(model: model)
         TaskSearchSection(model: model)
-        Section {
-            Text("Costs are API-equivalent estimates, not a bill: the agents run on subscription logins.")
-                .font(.caption).foregroundStyle(.secondary)
-        }
+        EstimateNoteSection(unit: model.unit, limit: model.weeklyLimit, tasksWithoutPct: model.totals.tasksWithoutPct)
     }
 }
```

Edit `ios/Sources/Claudio/Statistics/TaskRunView.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/TaskRunView.swift
+++ b/ios/Sources/Claudio/Statistics/TaskRunView.swift
@@ -1,11 +1,13 @@
 import SwiftUI
 import ClaudioCore
 
-/// A task's runs: agent, model, effort, tokens, cost, context bar and subagents (spec option A).
+/// A task's runs: agent, model, effort, tokens, share of the weekly limit, context bar and subagents (spec option A).
 /// Loads on appear; "Open task" goes to the normal task details (no link the other way).
 struct TaskRunView: View {
     @Environment(InboxStore.self) private var store
     var task: StatsTaskRef
+    /// What the Statistics screen this was opened from shows; the runs route does not say.
+    var unit: StatsUnit
 
     @State private var runs: [TaskRun]?
     @State private var errorText: String?
@@ -15,7 +17,7 @@ struct TaskRunView: View {
             if let errorText {
                 Label(errorText, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
             } else if let runs {
-                TaskRunsContent(runs: runs)
+                TaskRunsContent(runs: runs, unit: unit)
             } else {
                 ProgressView()
             }
@@ -39,6 +41,7 @@ struct TaskRunView: View {
 /// The sections for each run; split out so a preview can feed it fixture data.
 struct TaskRunsContent: View {
     var runs: [TaskRun]
+    var unit: StatsUnit
 
     var body: some View {
         if runs.isEmpty {
@@ -67,7 +70,7 @@ struct TaskRunsContent: View {
                     }
                 }
                 labeled("Tokens", "\(StatsFormat.tokens(run.outputTokens)) out · \(StatsFormat.tokens(run.inputTokens)) in · \(StatsFormat.tokens(run.cacheReadTokens)) cache read · \(StatsFormat.tokens(run.cacheWriteTokens)) cache write")
-                labeled("Cost", run.costUsd == nil ? "cost unknown" : "\(StatsFormat.cost(run.costUsd)) (API-equivalent)")
+                labeled(unit.runLabel, unit.runValue(run))
                 VStack(alignment: .leading, spacing: 4) {
                     Text("Context").font(.caption).foregroundStyle(.secondary)
                     ContextBar(peak: run.peakContextTokens, window: run.contextWindow)
@@ -79,7 +82,8 @@ struct TaskRunsContent: View {
                         ForEach(run.usage) { usage in
                             VStack(alignment: .leading, spacing: 2) {
                                 Text(usage.model).font(.caption)
-                                Text("\(StatsFormat.tokens(usage.outputTokens)) out · \(StatsFormat.tokens(usage.totalTokens)) total · \(StatsFormat.cost(usage.costUsd))")
+                                Text(["\(StatsFormat.tokens(usage.outputTokens)) out", "\(StatsFormat.tokens(usage.totalTokens)) total", unit.caption(usage)]
+                                    .compactMap { $0 }.joined(separator: " · "))
                                     .font(.caption2).foregroundStyle(.secondary).monospacedDigit()
                             }
                         }
@@ -115,13 +119,13 @@ private extension View {
         TaskRunsContent(runs: [
             TaskRun(id: 1, taskId: 521, agent: "claude", modelRequested: "opus", model: "claude-opus-5-5", effort: "medium",
                     inputTokens: 56, outputTokens: 15_598, cacheReadTokens: 1_686_771, cacheWriteTokens: 72_708,
-                    apiCalls: 27, subagents: 3, peakContextTokens: 85_128, contextWindow: 1_000_000, costUsd: 1.2312,
+                    apiCalls: 27, subagents: 3, peakContextTokens: 85_128, contextWindow: 1_000_000, costUsd: 1.2312, weeklyPct: 0.06,
                     startedAt: start, endedAt: start.addingTimeInterval(452),
-                    usage: [RunUsage(model: "claude-opus-5-5", outputTokens: 15_598, costUsd: 1.2312),
+                    usage: [RunUsage(model: "claude-opus-5-5", outputTokens: 15_598, costUsd: 1.2312, weeklyPct: 0.06),
                             RunUsage(model: "claude-sonnet-5-5", outputTokens: 23_878)]),
             TaskRun(id: 2, taskId: 197, attempt: 2, agent: "agy", model: "gemini-4-neon", inputTokens: 91_988,
                     outputTokens: 18_162, cacheReadTokens: 904_206, apiCalls: 18, peakContextTokens: 87_160,
                     contextWindow: 512_000, startedAt: start, endedAt: start.addingTimeInterval(90), complete: false),
-        ])
+        ], unit: .weeklyLimit)
     }
 }
```

Create `ios/Sources/Claudio/Statistics/WeeklyLimitNotes.swift`:

```swift
import SwiftUI
import ClaudioCore

/// Shown instead of percentages until the size of a week is known.
struct MeasuringLimitRow: View {
    var limit: WeeklyLimitStatus

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Label("Measuring your weekly limit", systemImage: "gauge.with.dots.needle.33percent").font(.subheadline)
            Text(limit.measuringDetail).font(.caption).foregroundStyle(.secondary)
        }
    }
}

/// The note that closes Statistics: what 100 % is, who counts and what has no percentage.
struct EstimateNoteSection: View {
    var unit: StatsUnit
    var limit: WeeklyLimitStatus?
    var tasksWithoutPct: Int?

    var body: some View {
        switch unit {
        case .apiCost:
            note(["Costs are API-equivalent estimates, not a bill: the agents run on subscription logins."])
        case .measuring:
            EmptyView()
        case .weeklyLimit:
            let missing = unit.missingNote(tasksWithoutPct).map { ["\($0). Their tokens still count."] } ?? []
            note(["Percentages are estimates. 100% is one week of all your Claude accounts together."]
                 + missing + (limit?.accountLines() ?? []))
        }
    }

    private func note(_ lines: [String]) -> some View {
        Section {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(lines, id: \.self) { Text($0) }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
    }
}

#Preview {
    let account = WeeklyLimitAccount(account: "one@example.com", lastReadAt: .now, weekSize: 2000)
    List {
        Section { MeasuringLimitRow(limit: WeeklyLimitStatus(measured: false, accounts: [account])) }
        EstimateNoteSection(unit: .weeklyLimit, limit: WeeklyLimitStatus(measured: true, accounts: [account]), tasksWithoutPct: 2)
    }
}
```

- [ ] **Step 5: Run the checks**

```bash
. "$HOME/.local/share/swiftly/env.sh"
(cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
scripts/check-macos-build
```

Expected: every `stats…` test passes; the macOS check ends with `Build of target: 'Claudio' complete!`.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/Claudio/Statistics/ModelTasksView.swift \
  ios/Sources/Claudio/Statistics/StatisticsCharts.swift \
  ios/Sources/Claudio/Statistics/StatisticsKPIGrid.swift \
  ios/Sources/Claudio/Statistics/StatisticsModel.swift \
  ios/Sources/Claudio/Statistics/StatisticsTaskRows.swift \
  ios/Sources/Claudio/Statistics/StatisticsView.swift \
  ios/Sources/Claudio/Statistics/TaskRunView.swift \
  ios/Sources/Claudio/Statistics/WeeklyLimitNotes.swift \
  ios/Sources/ClaudioCore/StatsAggregation.swift \
  ios/Sources/ClaudioCore/StatsFilters.swift \
  ios/Sources/ClaudioCore/StatsUnit.swift \
  ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift \
  ios/Tests/ClaudioCoreTests/StatsUnitTests.swift
git commit -m "feat(ios): show the share of the weekly limit instead of API cost in Statistics"
```

---

### Task 5: Texts and Rules of the Loops Section

Everything the section and its two pages say, as pure functions. `StatsSeries.model` becomes `label`, because a series is now a model or a loop.

**Files:**
- Modify: `ios/Sources/Claudio/Statistics/StatisticsCharts.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsModel.swift`
- Modify: `ios/Sources/ClaudioCore/StatsAggregation.swift`
- Modify: `ios/Sources/ClaudioCore/StatsFilters.swift`
- Create: `ios/Sources/ClaudioCore/StatsLoopDisplay.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/StatsLoopDisplayTests.swift` (new)

- [ ] **Step 1: Write the failing tests**

Edit `ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift`:

```diff
--- a/ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift
+++ b/ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift
@@ -5,16 +5,16 @@ import ClaudioCore
 private func day(_ key: String) -> Date { StatsDay.date(from: key)! }
 
 @Test func statsAggStacksOneSeriesPerModelSortedByDayThenModel() {
-    let opus = StatsSeries(model: "claude-opus-5-5", groups: [
+    let opus = StatsSeries(label: "claude-opus-5-5", groups: [
         StatsGroup(key: "2026-12-21", inputTokens: 10, outputTokens: 20, cacheReadTokens: 30, cacheWriteTokens: 40, costUsd: 2),
     ])
-    let sonnet = StatsSeries(model: "claude-sonnet-5-5", groups: [
+    let sonnet = StatsSeries(label: "claude-sonnet-5-5", groups: [
         StatsGroup(key: "2026-12-22", inputTokens: 5),
         StatsGroup(key: "2026-12-21", inputTokens: 50, costUsd: 1),
         StatsGroup(key: "not-a-day", inputTokens: 999),
     ])
     let tokens = StatsAggregation.stackedPoints(series: [sonnet, opus], metric: .tokens)
-    #expect(tokens.map(\.model) == ["claude-opus-5-5", "claude-sonnet-5-5", "claude-sonnet-5-5"])
+    #expect(tokens.map(\.label) == ["claude-opus-5-5", "claude-sonnet-5-5", "claude-sonnet-5-5"])
     #expect(tokens.map(\.value) == [100, 50, 5])
     #expect(tokens.map(\.day) == [day("2026-12-21"), day("2026-12-21"), day("2026-12-22")])
     let cost = StatsAggregation.stackedPoints(series: [sonnet, opus], metric: .cost)
@@ -22,7 +22,7 @@ private func day(_ key: String) -> Date { StatsDay.date(from: key)! }
 }
 
 @Test func statsAggStacksHourKeys() {
-    let opus = StatsSeries(model: "claude-opus-5-5", groups: [
+    let opus = StatsSeries(label: "claude-opus-5-5", groups: [
         StatsGroup(key: "2026-12-24T07:00:00Z", inputTokens: 7),
         StatsGroup(key: "2026-12-24T06:00:00Z", inputTokens: 6),
     ])
@@ -92,8 +92,8 @@ private func day(_ key: String) -> Date { StatsDay.date(from: key)! }
 }
 
 @Test func statsAggWeeklyLimitBarsSkipUsageWithNoPercentage() {
-    let opus = StatsSeries(model: "claude-opus-5-6", groups: [StatsGroup(key: "2026-12-21", inputTokens: 10, weeklyPct: 0.5)])
-    let gemini = StatsSeries(model: "gemini-4-neon", groups: [StatsGroup(key: "2026-12-20", inputTokens: 90)])
+    let opus = StatsSeries(label: "claude-opus-5-6", groups: [StatsGroup(key: "2026-12-21", inputTokens: 10, weeklyPct: 0.5)])
+    let gemini = StatsSeries(label: "gemini-4-neon", groups: [StatsGroup(key: "2026-12-20", inputTokens: 90)])
     #expect(StatsAggregation.stackedPoints(series: [opus, gemini], metric: .weeklyLimit).map(\.value) == [0.5])
     #expect(StatsAggregation.stackedPoints(series: [opus, gemini], metric: .tokens).map(\.value) == [90, 10])
     #expect(StatsAggregation.firstBar([opus, gemini]) == day("2026-12-20"))
```

Create `ios/Tests/ClaudioCoreTests/StatsLoopDisplayTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

private let updates = StatsLoop(id: 1, slug: "app-updates", name: "App updates", runs: 7, tasks: 22,
                                totalTokens: 18_700_000, costUsd: 64, weeklyPct: 3.2)
private let sentry = StatsLoop(id: 2, slug: "sentry", name: "Sentry investigations", enabled: false, runs: 2, tasks: 2,
                               tasksWithoutPct: 2, totalTokens: 2_900_000)
private let all = StatsLoopTotals(runs: 9, tasks: 24, totalTokens: 21_600_000, costUsd: 74, weeklyPct: 3.7)
private let now = ISO8601DateFormatter().date(from: "2027-01-15T12:00:00Z")!
private var utc: Calendar {
    var c = Calendar(identifier: .gregorian)
    c.timeZone = .gmt
    return c
}

private let measured = WeeklyLimitStatus(measured: true)

@Test func statsLoopsSectionIsHiddenWithNoLoopsOrAnOlderServer() {
    let response = StatsLoopsResponse(totals: all, loops: [updates, sentry], weeklyLimit: measured)
    #expect(StatsLoopDisplay.section(response, unit: .weeklyLimit) == response)
    #expect(StatsLoopDisplay.section(response, unit: .measuring) == response)
    #expect(StatsLoopDisplay.section(StatsLoopsResponse(weeklyLimit: measured), unit: .weeklyLimit) == nil)
    #expect(StatsLoopDisplay.section(nil, unit: .weeklyLimit) == nil)
    #expect(StatsLoopDisplay.section(nil, unit: .apiCost) == nil)
}

@Test func statsLoopsSectionStaysWithLoopsThatUsedNothing() {
    let idle = StatsLoop(id: 3, slug: "x", name: "X")
    #expect(StatsLoopDisplay.section(StatsLoopsResponse(loops: [idle], weeklyLimit: measured), unit: .weeklyLimit)?.loops == [idle])
    #expect(StatsLoopDisplay.charted([idle, sentry, updates]) == [updates, sentry])
}

@Test func statsLoopChipKeepsItsOptionsUntilAnOlderServerAnswers() {
    let onlySentry = StatsLoopsResponse(loops: [sentry], weeklyLimit: measured)
    let known = StatsLoopDisplay.known([updates], adding: onlySentry, unit: .weeklyLimit)
    #expect(known == [updates, sentry])
    #expect(StatsLoopDisplay.known(known, adding: nil, unit: .weeklyLimit) == known)
    #expect(StatsLoopDisplay.known(known, adding: nil, unit: .apiCost).isEmpty)
}

@Test func statsLoopTotalMatchesTheMockup() {
    #expect(StatsLoopDisplay.totalTitle(all, unit: .weeklyLimit) == "3.7% of your weekly limit")
    #expect(StatsLoopDisplay.totalDetail(all, unit: .weeklyLimit, weeks: nil) == "21.6M tokens · 9 runs")
    #expect(StatsLoopDisplay.totalDetail(all, unit: .weeklyLimit, weeks: 30.0 / 7) == "21.6M tokens · 9 runs · 0.86% per week")
}

@Test func statsLoopTotalWhileMeasuringShowsTokensOnce() {
    #expect(StatsLoopDisplay.totalTitle(all, unit: .measuring) == "21.6M tokens")
    #expect(StatsLoopDisplay.totalDetail(all, unit: .measuring, weeks: 4) == "9 runs")
}

@Test func statsLoopRowDetail() {
    #expect(StatsLoopDisplay.loopDetail(updates, unit: .weeklyLimit) == "7 runs · 18.7M tokens · 0.46% per run")
    #expect(StatsLoopDisplay.loopDetail(updates, unit: .measuring) == "7 runs · 2.67M tokens per run")
    #expect(StatsLoopDisplay.loopDetail(StatsLoop(id: 3, slug: "x", name: "X"), unit: .weeklyLimit) == "No runs in this range")
}

@Test func statsLoopWithNoPercentageShowsTokensNotZero() {
    #expect(StatsUnit.weeklyLimit.headline(sentry) == "2.90M tokens")
    #expect(StatsLoopDisplay.loopDetail(sentry, unit: .weeklyLimit) == "2 runs · 1.45M tokens per run")
    #expect(StatsLoopDisplay.totalTitle(sentry.totals, unit: .weeklyLimit) == "2.90M tokens")
}

@Test func statsLoopBadges() {
    #expect(StatsLoopDisplay.badge(updates) == nil)
    #expect(StatsLoopDisplay.badge(sentry) == "Paused")
    #expect(StatsLoopDisplay.badge(StatsLoop(id: 3, slug: "x", name: "X", enabled: false, deleted: true)) == "Deleted")
}

@Test func statsLoopTiles() {
    let week = StatsLoopDisplay.tiles(updates.totals, unit: .weeklyLimit, weeks: nil)
    #expect(week.map(\.title) == ["Of your weekly limit", "Total tokens", "Runs", "Average per run"])
    #expect(week.map(\.value) == ["3.2%", "18.7M", "7", "0.46%"])
    #expect(StatsLoopDisplay.tiles(updates.totals, unit: .weeklyLimit, weeks: 4).map(\.id)
            == ["weekly", "weekly_average", "tokens", "runs", "average"])
    #expect(StatsLoopDisplay.tiles(updates.totals, unit: .measuring, weeks: nil).map(\.id) == ["tokens", "runs", "average"])
    #expect(StatsLoopDisplay.tiles(.empty, unit: .weeklyLimit, weeks: nil).map(\.value) == ["–", "0", "0"])
}

@Test func statsLoopPartRowsFollowTheReadingOrder() {
    let rows = StatsLoopDisplay.partRows([
        StatsGroup(key: "planning", weeklyPct: 0.1), StatsGroup(key: "created", weeklyPct: 1.7),
        StatsGroup(key: "run", weeklyPct: 1.2), StatsGroup(key: "something-new"),
    ])
    #expect(rows.map(\.id) == [.run, .created, .planning])
    #expect(rows.map(\.title) == ["Runs: finding what to do", "Tasks they created", "Planning"])
}

@Test func statsLoopRunTitleAndDetail() {
    let today = ISO8601DateFormatter().date(from: "2027-01-15T09:00:00Z")!
    let run = StatsLoopRun(id: 1, cause: "schedule", startedAt: today, tasksCount: 3, totalTokens: 3_400_000, weeklyPct: 0.58)
    #expect(StatsLoopDisplay.runTitle(run, now: now, calendar: utc) == "Today 9:00")
    #expect(StatsLoopDisplay.runDetail(run, unit: .weeklyLimit) == "3 tasks · 3.40M tokens")
    #expect(StatsLoopDisplay.runDetail(run, unit: .measuring) == "3 tasks")
    let event = StatsLoopRun(id: 2, cause: "event", subject: "7922990008", startedAt: today.addingTimeInterval(-86_400), tasksCount: 1)
    #expect(StatsLoopDisplay.runTitle(event, now: now, calendar: utc) == "Yesterday 9:00 · 7922990008")
    let manual = StatsLoopRun(id: 3, cause: "manual", subject: "", startedAt: today)
    #expect(StatsLoopDisplay.runTitle(manual, now: now, calendar: utc) == "Today 9:00 · Manual")
}

@Test func statsLoopTaskAndPlanningDetail() {
    let task = StatsLoopTask(task: StatsTaskRef(id: 4, title: "Update", app: "readitsoon"), loopPart: "follow_up",
                             totalTokens: 1_200_000, weeklyPct: 0.2)
    #expect(StatsLoopDisplay.taskDetail(task, unit: .weeklyLimit) == "Follow-up · readitsoon · 1.20M tokens")
    var unknown = task
    unknown.loopPart = "something-new"
    #expect(StatsLoopDisplay.taskDetail(unknown, unit: .measuring) == "readitsoon")
    #expect(StatsLoopDisplay.planningDetail(StatsLoopPlanning(passes: 1, totalTokens: 117_000, weeklyPct: 0.02), unit: .weeklyLimit)
            == "1 pass · 117k tokens")
}

@Test func statsLoopLabelsAreUnique() {
    let loops = [updates, StatsLoop(id: 5, slug: "old", name: "App updates", deleted: true),
                 StatsLoop(id: 6, slug: "a", name: "Same"), StatsLoop(id: 7, slug: "b", name: "Same")]
    #expect(StatsLoopDisplay.labels(loops) == [1: "App updates", 5: "App updates (deleted)", 6: "Same #6", 7: "Same #7"])
}

@Test func statsRangeLongTitles() {
    #expect(StatsRange.allCases.map(\.longTitle) == ["Last 6 hours", "Last 8 hours", "Last 7 days", "Last 30 days", "All time"])
}
```

- [ ] **Step 2: Run them to see them fail**

```bash
. "$HOME/.local/share/swiftly/env.sh" && (cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
```

Expected: FAIL with compile errors such as `cannot find 'StatsLoopDisplay' in scope`.

- [ ] **Step 3: Write the core code**

Edit `ios/Sources/ClaudioCore/StatsAggregation.swift`:

```diff
--- a/ios/Sources/ClaudioCore/StatsAggregation.swift
+++ b/ios/Sources/ClaudioCore/StatsAggregation.swift
@@ -14,13 +14,15 @@ extension StatsGroup {
     var barStart: Date? { key.flatMap { StatsDay.date(from: $0) ?? StatsInstant.date(from: $0) } }
 }
 
-/// The per-day (or per-hour, per-week) rows of one model, from `GET /api/stats?group_by=day&model=<id>`.
+/// The per-day (or per-hour, per-week) rows of one model or one loop, from
+/// `GET /api/stats?group_by=day&model=<id>` or `&loop=<id>`.
 public struct StatsSeries: Hashable, Sendable {
-    public var model: String
+    /// The model, or the loop's name: what the chart's legend says.
+    public var label: String
     public var groups: [StatsGroup]
 
-    public init(model: String, groups: [StatsGroup]) {
-        self.model = model
+    public init(label: String, groups: [StatsGroup]) {
+        self.label = label
         self.groups = groups
     }
 }
@@ -29,14 +31,14 @@ public struct StatsSeries: Hashable, Sendable {
 public struct StatsChartPoint: Hashable, Sendable, Identifiable {
     /// When the bar starts: a UTC day, the Monday of a week, or an hour.
     public var day: Date
-    public var model: String
+    public var label: String
     public var value: Double
 
-    public var id: String { "\(model)|\(day.timeIntervalSince1970)" }
+    public var id: String { "\(label)|\(day.timeIntervalSince1970)" }
 
-    public init(day: Date, model: String, value: Double) {
+    public init(day: Date, label: String, value: Double) {
         self.day = day
-        self.model = model
+        self.label = label
         self.value = value
     }
 }
@@ -92,17 +94,17 @@ public struct KPITile: Hashable, Sendable, Identifiable {
 
 /// Pure shaping of stats responses into what the Statistics screen draws.
 public enum StatsAggregation {
-    /// Every series' rows as bar segments, oldest first, models in name order within a bar.
+    /// Every series' rows as bar segments, oldest first, labels in name order within a bar.
     /// Rows whose key is not a UTC day or hour, or that have no value for the metric, are skipped.
     public static func stackedPoints(series: [StatsSeries], metric: StatsMetric) -> [StatsChartPoint] {
         var points: [StatsChartPoint] = []
         for s in series {
             for group in s.groups {
                 guard let day = group.barStart, let value = group.value(for: metric) else { continue }
-                points.append(StatsChartPoint(day: day, model: s.model, value: value))
+                points.append(StatsChartPoint(day: day, label: s.label, value: value))
             }
         }
-        return points.sorted { ($0.day, $0.model) < ($1.day, $1.model) }
+        return points.sorted { ($0.day, $0.label) < ($1.day, $1.label) }
     }
 
     /// The start of the oldest bar.
```

Edit `ios/Sources/ClaudioCore/StatsFilters.swift`:

```diff
--- a/ios/Sources/ClaudioCore/StatsFilters.swift
+++ b/ios/Sources/ClaudioCore/StatsFilters.swift
@@ -42,6 +42,15 @@ public enum StatsInstant {
 public enum StatsRange: String, CaseIterable, Hashable, Sendable {
     case sixHours, eightHours, week, month, all
 
+    /// "Last 7 days", under a loop's title.
+    public var longTitle: String {
+        switch span {
+        case .hours(let n): "Last \(n) hours"
+        case .days(let n): "Last \(n) days"
+        case .open: "All time"
+        }
+    }
+
     /// How far back a range reaches: exact hours, or whole UTC days.
     private enum Span {
         case hours(Int), days(Int), open
```

Create `ios/Sources/ClaudioCore/StatsLoopDisplay.swift`:

```swift
import Foundation

/// One line of "Where it went" on a loop's page.
public struct StatsLoopPartRow: Hashable, Sendable, Identifiable {
    public var id: StatsLoopPart
    public var title: String
    public var usage: StatsGroup
}

/// The texts of the Loops section and of its two pages.
public enum StatsLoopDisplay {
    /// What the Loops section draws; nil hides it: an older server (`response` is nil or the unit is
    /// API cost), or no loops and no loop usage.
    public static func section(_ response: StatsLoopsResponse?, unit: StatsUnit) -> StatsLoopsResponse? {
        guard unit != .apiCost, let response, !response.loops.isEmpty else { return nil }
        return response
    }

    /// The loops with bars in the chart, by id so a loop keeps its colour when the ranking changes.
    public static func charted(_ loops: [StatsLoop]) -> [StatsLoop] {
        loops.filter { $0.runs > 0 }.sorted { $0.id < $1.id }
    }

    /// The options of the Loop chip: every loop seen so far, by name, so they stay while one is
    /// picked. Empty hides the chip, as with an older server.
    public static func known(_ known: [StatsLoop], adding response: StatsLoopsResponse?, unit: StatsUnit) -> [StatsLoop] {
        guard unit != .apiCost else { return [] }
        return Dictionary((known + (response?.loops ?? [])).map { ($0.id, $0) }, uniquingKeysWith: { _, new in new })
            .values.sorted { ($0.name, $0.id) < ($1.name, $1.id) }
    }

    public static func runs(_ n: Int) -> String { n == 1 ? "1 run" : "\(n) runs" }
    public static func tasks(_ n: Int) -> String { n == 1 ? "1 task" : "\(n) tasks" }

    /// "3.7% of your weekly limit", or the tokens when there is no percentage.
    public static func totalTitle(_ totals: StatsLoopTotals, unit: StatsUnit) -> String {
        guard unit == .weeklyLimit, let pct = totals.weeklyPct else { return unit.headline(totals) }
        return "\(StatsFormat.percent(pct)) of your weekly limit"
    }

    /// "21.6M tokens · 9 runs · 0.86% per week". Leaves the tokens out when the title shows them.
    public static func totalDetail(_ totals: StatsLoopTotals, unit: StatsUnit, weeks: Double?) -> String {
        var parts = tokensUnlessHeadline(totals, unit: unit) + [runs(totals.runs)]
        if unit == .weeklyLimit, let weeks, let pct = totals.weeklyPct {
            parts.append("\(StatsFormat.percent(pct / weeks)) per week")
        }
        return parts.joined(separator: " · ")
    }

    /// "7 runs · 18.7M tokens · 0.46% per run".
    public static func loopDetail(_ loop: StatsLoop, unit: StatsUnit) -> String {
        guard let average = averagePerRun(loop.totals, unit: unit) else { return "No runs in this range" }
        return ([runs(loop.runs)] + tokensUnlessHeadline(loop, unit: unit) + ["\(average) per run"]).joined(separator: " · ")
    }

    /// The average of whatever the headline shows; nil without runs.
    public static func averagePerRun(_ totals: StatsLoopTotals, unit: StatsUnit) -> String? {
        guard totals.runs > 0 else { return nil }
        let n = Double(totals.runs)
        return unit.headline(StatsLoopTotals(totalTokens: Int64(Double(totals.totalTokens) / n),
                                             costUsd: totals.costUsd.map { $0 / n },
                                             weeklyPct: totals.weeklyPct.map { $0 / n }))
    }

    /// "Deleted", "Paused" or nothing.
    public static func badge(_ loop: StatsLoop) -> String? {
        loop.deleted ? "Deleted" : loop.enabled ? nil : "Paused"
    }

    /// The tiles of a loop's page.
    public static func tiles(_ totals: StatsLoopTotals, unit: StatsUnit, weeks: Double?) -> [KPITile] {
        var tiles = StatsAggregation.unitTiles(totals, unit: unit, weeks: weeks) + [
            KPITile(id: "tokens", title: "Total tokens", value: StatsFormat.tokens(totals.totalTokens)),
            KPITile(id: "runs", title: "Runs", value: String(totals.runs)),
        ]
        if let average = averagePerRun(totals, unit: unit) {
            tiles.append(KPITile(id: "average", title: "Average per run", value: average))
        }
        return tiles
    }

    /// The `group_by=loop_part` groups in reading order; parts with no usage are left out.
    public static func partRows(_ groups: [StatsGroup]) -> [StatsLoopPartRow] {
        StatsLoopPart.allCases.compactMap { part in
            groups.first { $0.key == part.rawValue }.map { StatsLoopPartRow(id: part, title: partTitle(part), usage: $0) }
        }
    }

    private static func partTitle(_ part: StatsLoopPart) -> String {
        switch part {
        case .run: "Runs: finding what to do"
        case .created: "Tasks they created"
        case .followUp: "Follow-ups"
        case .planning: "Planning"
        }
    }

    /// "Today 9:00", with what an event was about or that it was started by hand.
    public static func runTitle(_ run: StatsLoopRun, now: Date = .now, calendar: Calendar = .current) -> String {
        var parts = [LoopDisplay.dateTimeLabel(run.startedAt, now: now, calendar: calendar)]
        if let subject = run.subject, !subject.isEmpty { parts.append(subject) }
        if run.cause == "manual" { parts.append("Manual") }
        return parts.joined(separator: " · ")
    }

    /// "3 tasks · 3.40M tokens".
    public static func runDetail(_ run: StatsLoopRun, unit: StatsUnit) -> String {
        ([tasks(run.tasksCount)] + tokensUnlessHeadline(run, unit: unit)).joined(separator: " · ")
    }

    /// "Follow-up · readitsoon · 1.20M tokens".
    public static func taskDetail(_ task: StatsLoopTask, unit: StatsUnit) -> String {
        let part: String? = switch StatsLoopPart(rawValue: task.loopPart) {
        case .run: "The run"
        case .created: "Created"
        case .followUp: "Follow-up"
        case .planning, nil: nil
        }
        return ([part, task.task.app].compactMap { $0 }.filter { !$0.isEmpty } + tokensUnlessHeadline(task, unit: unit))
            .joined(separator: " · ")
    }

    /// "2 passes · 117k tokens".
    public static func planningDetail(_ planning: StatsLoopPlanning, unit: StatsUnit) -> String {
        ([planning.passes == 1 ? "1 pass" : "\(planning.passes) passes"] + tokensUnlessHeadline(planning, unit: unit))
            .joined(separator: " · ")
    }

    /// A name per loop for the chart and the chip. A deleted loop says so, and loops that would
    /// still read the same get their id.
    public static func labels(_ loops: [StatsLoop]) -> [Int64: String] {
        func plain(_ loop: StatsLoop) -> String { loop.deleted ? "\(loop.name) (deleted)" : loop.name }
        let counts = Dictionary(loops.map { (plain($0), 1) }, uniquingKeysWith: +)
        return Dictionary(loops.map { ($0.id, counts[plain($0)] == 1 ? plain($0) : "\(plain($0)) #\($0.id)") },
                          uniquingKeysWith: { first, _ in first })
    }

    private static func tokensUnlessHeadline(_ usage: some StatsUsage, unit: StatsUnit) -> [String] {
        let tokens = StatsUnit.tokens(usage)
        return unit.headline(usage) == tokens ? [] : [tokens]
    }
}
```

- [ ] **Step 4: Write the app code**

Edit `ios/Sources/Claudio/Statistics/StatisticsCharts.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsCharts.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsCharts.swift
@@ -49,7 +49,7 @@ struct UsageChartSection: View {
                 x: .value(model.chartRange.chartUnitName.capitalized, point.day, unit: model.chartRange.chartUnit),
                 y: .value(model.metric.title, point.value)
             )
-            .foregroundStyle(by: .value("Model", point.model))
+            .foregroundStyle(by: .value("Model", point.label))
         }
         .chartYAxis {
             AxisMarks { value in
```

Edit `ios/Sources/Claudio/Statistics/StatisticsModel.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsModel.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsModel.swift
@@ -93,7 +93,7 @@ final class StatisticsModel {
                     f.model = key
                     group.addTask {
                         let days = try await store.stats(f, groupBy: chartGroupBy, now: now)
-                        return (index, days.map { StatsSeries(model: key, groups: $0.groups) })
+                        return (index, days.map { StatsSeries(label: key, groups: $0.groups) })
                     }
                 }
                 var found: [(Int, StatsSeries)] = []
```

- [ ] **Step 5: Run the checks**

```bash
. "$HOME/.local/share/swiftly/env.sh"
(cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
scripts/check-macos-build
```

Expected: every `stats…` test passes; the macOS check ends with `Build of target: 'Claudio' complete!`.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/Claudio/Statistics/StatisticsCharts.swift \
  ios/Sources/Claudio/Statistics/StatisticsModel.swift \
  ios/Sources/ClaudioCore/StatsAggregation.swift \
  ios/Sources/ClaudioCore/StatsFilters.swift \
  ios/Sources/ClaudioCore/StatsLoopDisplay.swift \
  ios/Tests/ClaudioCoreTests/StatsAggregationTests.swift \
  ios/Tests/ClaudioCoreTests/StatsLoopDisplayTests.swift
git commit -m "feat(ios): add the texts and rules of the Loops statistics"
```

---

### Task 6: The Pages of One Loop and One Run

These are reached from the section in Task 7, so here they only need to build. `LoopStatsModel` reuses the filters and the clock reading of the Statistics screen, as `ModelTasksModel` does, so its numbers match the row that was tapped. The run page needs no request: its tasks come with the run.

**Files:**
- Create: `ios/Sources/Claudio/Statistics/LoopRunStatsView.swift`
- Create: `ios/Sources/Claudio/Statistics/LoopStatsModel.swift`
- Create: `ios/Sources/Claudio/Statistics/LoopStatsView.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsCharts.swift`
- Create: `ios/Sources/Claudio/Statistics/StatsUsageRow.swift`

- [ ] **Step 1: Write the app code**

Create `ios/Sources/Claudio/Statistics/LoopRunStatsView.swift`:

```swift
import SwiftUI
import ClaudioCore

/// What one run of a loop used: each of its tasks and the planning. A task opens its run page,
/// which has the tokens by model.
struct LoopRunStatsView: View {
    var run: StatsLoopRun
    var unit: StatsUnit

    var body: some View {
        List {
            Section {
                StatsUsageRow(title: "This run", detail: StatsLoopDisplay.runDetail(run, unit: unit), value: unit.headline(run))
            } footer: {
                if let note = unit.missingNote(run.tasksWithoutPct) { Text(note) }
            }
            Section("Tasks") {
                ForEach(run.tasks) { item in
                    NavigationLink {
                        TaskRunView(task: item.task, unit: unit)
                    } label: {
                        HStack {
                            StatsUsageRow(title: item.task.title, detail: StatsLoopDisplay.taskDetail(item, unit: unit),
                                          value: unit.headline(item))
                            MacRowChevron()
                        }
                        .contentShape(Rectangle())
                    }
                }
                if let planning = run.planning {
                    StatsUsageRow(title: "Planning", detail: StatsLoopDisplay.planningDetail(planning, unit: unit),
                                  value: unit.headline(planning))
                }
            }
        }
        .navigationTitle(StatsLoopDisplay.runTitle(run))
        #if canImport(UIKit)
        .navigationBarTitleDisplayMode(.inline)
        #endif
    }
}

#Preview {
    NavigationStack {
        LoopRunStatsView(run: StatsLoopRun(
            id: 42, cause: "schedule", startedAt: .now, tasksCount: 2, tasksWithoutPct: 1, totalTokens: 3_400_000, weeklyPct: 0.58,
            planning: StatsLoopPlanning(passes: 1, totalTokens: 117_000, weeklyPct: 0.02),
            tasks: [StatsLoopTask(task: StatsTaskRef(id: 450, title: "App updates", app: "server"), loopPart: "run",
                                  totalTokens: 1_650_000, weeklyPct: 0.28),
                    StatsLoopTask(task: StatsTaskRef(id: 451, title: "Update Rails", app: "readitsoon"), loopPart: "created",
                                  totalTokens: 1_633_000)]), unit: .weeklyLimit)
    }
}
```

Create `ios/Sources/Claudio/Statistics/LoopStatsModel.swift`:

```swift
import Foundation
import Observation
import ClaudioCore

/// What one loop used, in the range and filters of the Statistics screen it was opened from.
/// Keeps that screen's clock reading, so its numbers add up to the row that was tapped.
@MainActor @Observable
final class LoopStatsModel {
    enum Phase: Equatable {
        case loading, loaded
        case failed(String)
    }

    let filters: StatsFilters
    let now: Date

    private(set) var phase: Phase = .loading
    private(set) var loop: StatsLoop
    private(set) var unit: StatsUnit
    private(set) var parts: [StatsLoopPartRow] = []
    private(set) var runs: [StatsLoopRun] = []
    private(set) var total = 0
    private(set) var loadingMore = false

    @ObservationIgnored private var generation = 0

    var hasMore: Bool { runs.count < total }

    init(loop: StatsLoop, unit: StatsUnit, filters: StatsFilters, now: Date) {
        self.loop = loop
        self.unit = unit
        self.filters = filters.forLoop(loop.id)
        self.now = now
    }

    func reload(_ store: InboxStore) async {
        generation += 1
        let gen = generation
        do {
            async let loopsAnswer = store.statsLoops(filters, now: now)
            async let partsAnswer = store.stats(filters, groupBy: .loopPart, now: now)
            async let runsAnswer = store.statsLoopRuns(loop.id, filters: filters, limit: StatisticsModel.pageSize,
                                                       offset: 0, now: now)
            let (loops, groups, page) = try await (loopsAnswer, partsAnswer, runsAnswer)
            guard gen == generation else { return }
            guard let loops, let groups, let page else {
                phase = .failed("This loop is no longer on the server.")
                return
            }
            // A loop deleted since then, with its usage gone too, leaves the list: keep the last row.
            loop = loops.loops.first { $0.id == loop.id } ?? loop
            unit = StatsUnit(loops.weeklyLimit)
            parts = StatsLoopDisplay.partRows(groups.groups)
            runs = page.runs
            total = page.total
            phase = .loaded
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }

    func loadMore(_ store: InboxStore) async {
        guard !loadingMore else { return }
        loadingMore = true
        defer { loadingMore = false }
        let gen = generation
        do {
            guard let page = try await store.statsLoopRuns(loop.id, filters: filters, limit: StatisticsModel.pageSize,
                                                           offset: runs.count, now: now),
                  gen == generation else { return }
            let known = Set(runs.map(\.id))
            runs += page.runs.filter { !known.contains($0.id) }
            total = page.total
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }
}
```

Create `ios/Sources/Claudio/Statistics/LoopStatsView.swift`:

```swift
import SwiftUI
import ClaudioCore

/// What one loop used: its totals, where they went and every run (spec 7.1, stats-loop.png).
struct LoopStatsView: View {
    @Environment(InboxStore.self) private var store
    /// Set for the ranges longer than a week, as on the Statistics screen.
    let weeks: Double?
    @State private var model: LoopStatsModel

    init(loop: StatsLoop, unit: StatsUnit, filters: StatsFilters, now: Date, weeks: Double?) {
        self.weeks = weeks
        _model = State(initialValue: LoopStatsModel(loop: loop, unit: unit, filters: filters, now: now))
    }

    var body: some View {
        List {
            if case .failed(let message) = model.phase {
                Section {
                    Label(message, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                    Button("Retry") { Task { await model.reload(store) } }
                }
            }
            Section {
                StatisticsKPIGrid(tiles: StatsLoopDisplay.tiles(model.loop.totals, unit: model.unit, weeks: weeks))
            } header: {
                Text([model.filters.range.longTitle, StatsLoopDisplay.badge(model.loop)].compactMap { $0 }.joined(separator: " · "))
            } footer: {
                if let note = model.unit.missingNote(model.loop.tasksWithoutPct) { Text(note) }
            }
            if model.phase == .loading { Section { ProgressView() } }
            if !model.parts.isEmpty {
                Section("Where it went") {
                    ForEach(model.parts) { part in
                        HStack {
                            Text(part.title)
                            Spacer()
                            Text(model.unit.headline(part.usage)).foregroundStyle(.secondary).monospacedDigit()
                        }
                        .font(.subheadline)
                    }
                }
            }
            if model.phase != .loading { runsSection }
        }
        .navigationTitle(model.loop.name)
        .task { await model.reload(store) }
        .refreshable { await model.reload(store) }
    }

    private var runsSection: some View {
        Section("Runs") {
            if model.runs.isEmpty {
                Text("No runs in this range.").foregroundStyle(.secondary)
            }
            ForEach(model.runs) { run in
                NavigationLink {
                    LoopRunStatsView(run: run, unit: model.unit)
                } label: {
                    HStack {
                        StatsUsageRow(title: StatsLoopDisplay.runTitle(run), detail: StatsLoopDisplay.runDetail(run, unit: model.unit),
                                      value: model.unit.headline(run))
                        MacRowChevron()
                    }
                    .contentShape(Rectangle())
                }
            }
            if model.hasMore {
                Button("Load more (\(model.runs.count) of \(model.total))") {
                    Task { await model.loadMore(store) }
                }
                .disabled(model.loadingMore)
            }
        }
    }
}
```

Edit `ios/Sources/Claudio/Statistics/StatisticsCharts.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsCharts.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsCharts.swift
@@ -113,11 +113,7 @@ struct ModelTableSection: View {
                         HStack {
                             rowSummary(name: modelName, row: row)
                             Spacer(minLength: 8)
-                            #if os(macOS)
-                            Image(systemName: "chevron.right")
-                                .font(.caption.weight(.semibold))
-                                .foregroundStyle(.tertiary)
-                            #endif
+                            MacRowChevron()
                         }
                         .contentShape(Rectangle())
                     }
```

Create `ios/Sources/Claudio/Statistics/StatsUsageRow.swift`:

```swift
import SwiftUI
import ClaudioCore

/// A loop, a run or a task with what it used: title and caption on the left, the number on the right.
struct StatsUsageRow: View {
    var title: String
    var detail: String
    var value: String
    var badge: String?

    var body: some View {
        HStack(spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(title).font(.subheadline).lineLimit(2)
                    if let badge { StatusPill(text: badge, color: .gray) }
                }
                Text(detail).font(.caption).foregroundStyle(.secondary).monospacedDigit()
            }
            Spacer(minLength: 8)
            Text(value).font(.subheadline.weight(.semibold)).monospacedDigit()
        }
    }
}

/// The chevron macOS lists do not draw on a navigation row.
struct MacRowChevron: View {
    var body: some View {
        #if os(macOS)
        Image(systemName: "chevron.right")
            .font(.caption.weight(.semibold))
            .foregroundStyle(.tertiary)
        #endif
    }
}

#Preview {
    List {
        StatsUsageRow(title: "App updates", detail: "7 runs · 18.7M tokens · 0.46% per run", value: "3.2%")
        StatsUsageRow(title: "Sentry investigations", detail: "2 runs · 1.45M tokens per run", value: "2.90M tokens", badge: "Paused")
    }
}
```

- [ ] **Step 2: Run the checks**

```bash
. "$HOME/.local/share/swiftly/env.sh"
(cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
scripts/check-macos-build
```

Expected: every `stats…` test passes; the macOS check ends with `Build of target: 'Claudio' complete!`.

- [ ] **Step 3: Commit**

```bash
git add ios/Sources/Claudio/Statistics/LoopRunStatsView.swift \
  ios/Sources/Claudio/Statistics/LoopStatsModel.swift \
  ios/Sources/Claudio/Statistics/LoopStatsView.swift \
  ios/Sources/Claudio/Statistics/StatisticsCharts.swift \
  ios/Sources/Claudio/Statistics/StatsUsageRow.swift
git commit -m "feat(ios): add the statistics pages of one loop and one loop run"
```

---

### Task 7: The Loops Section and the Loop Chip

The section sits after the usage chart. It shares the chart's range and its Tokens / Weekly limit switch, so `UsageBarChart` is split out of `UsageChartSection` and both use it. The chart asks `/api/stats` once per loop, as it does per model.

**Files:**
- Create: `ios/Sources/Claudio/Statistics/LoopsStatsSection.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsCharts.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsFilterBar.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsModel.swift`
- Modify: `ios/Sources/Claudio/Statistics/StatisticsView.swift`

- [ ] **Step 1: Write the app code**

Create `ios/Sources/Claudio/Statistics/LoopsStatsSection.swift`:

```swift
import SwiftUI
import ClaudioCore

/// What the loops used (spec 7.1, stats.png): the total, the bars stacked by loop, and a row per
/// loop. `StatsLoopDisplay.section` decides whether it is shown.
struct LoopsStatsSection: View {
    var model: StatisticsModel
    var stats: StatsLoopsResponse

    var body: some View {
        Section {
            if stats.totals.runs > 0 {
                VStack(alignment: .leading, spacing: 2) {
                    Text(StatsLoopDisplay.totalTitle(stats.totals, unit: model.unit)).font(.headline)
                    Text(StatsLoopDisplay.totalDetail(stats.totals, unit: model.unit, weeks: model.weeks))
                        .font(.subheadline).foregroundStyle(.secondary)
                    if model.unit == .measuring {
                        Text("Measuring your weekly limit").font(.caption).foregroundStyle(.secondary)
                    }
                    if let note = model.unit.missingNote(stats.totals.tasksWithoutPct) {
                        Text(note).font(.caption).foregroundStyle(.secondary)
                    }
                }
                .monospacedDigit()
                if !model.loopChartPoints.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(model.metric.chartTitle(per: model.chartRange.chartUnitName))
                            .font(.subheadline).foregroundStyle(.secondary)
                        UsageBarChart(points: model.loopChartPoints, metric: model.metric, range: model.chartRange,
                                      domain: model.chartDomain, seriesName: "Loop", labels: model.loopSeries.map(\.label))
                    }
                }
            }
            ForEach(stats.loops) { loop in
                NavigationLink {
                    LoopStatsView(loop: loop, unit: model.unit, filters: model.loadedFilters, now: model.loadedNow, weeks: model.weeks)
                } label: {
                    HStack {
                        StatsUsageRow(title: loop.name, detail: StatsLoopDisplay.loopDetail(loop, unit: model.unit),
                                      value: loop.runs > 0 ? model.unit.headline(loop) : "", badge: StatsLoopDisplay.badge(loop))
                        MacRowChevron()
                    }
                    .contentShape(Rectangle())
                }
            }
        } header: {
            Text("Loops")
        } footer: {
            Text((model.unit == .weeklyLimit ? "Estimate. 100% is one week of all your Claude accounts. " : "")
                 + "Includes the tasks each loop created, their follow-ups and planning.")
        }
    }
}
```

Edit `ios/Sources/Claudio/Statistics/StatisticsCharts.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsCharts.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsCharts.swift
@@ -18,17 +18,32 @@ struct UsageChartSection: View {
             if model.chartPoints.isEmpty {
                 Text(model.totals.totalTokens > 0 ? "Nothing in this range has a percentage." : "No runs in this range.").foregroundStyle(.secondary)
             } else {
-                chart
+                UsageBarChart(points: model.chartPoints, metric: model.metric, range: model.chartRange,
+                              domain: model.chartDomain, seriesName: "Model")
             }
         } header: {
             Text(model.metric.chartTitle(per: model.chartRange.chartUnitName))
         }
     }
+}
+
+/// The stacked bars of the usage chart and of the Loops section: one colour per model or loop.
+struct UsageBarChart: View {
+    var points: [StatsChartPoint]
+    var metric: StatsMetric
+    var range: StatsRange
+    var domain: ClosedRange<Date>?
+    /// What the colours stand for, read by VoiceOver.
+    var seriesName: String
+    /// Fixes each label's colour by its place here; empty lets the chart choose.
+    var labels: [String] = []
+
+    private static let palette: [Color] = [.blue, .orange, .purple, .green, .pink, .teal]
 
     /// The hour ranges show their whole window with local hour labels; the others fit the data.
-    @ViewBuilder private var chart: some View {
-        if let domain = model.chartDomain {
-            bars
+    var body: some View {
+        if let domain {
+            colouredBars
                 .chartXScale(domain: domain)
                 .chartXAxis {
                     // Every second hour, so the labels fit a narrow iPhone.
@@ -39,23 +54,31 @@ struct UsageChartSection: View {
                     }
                 }
         } else {
+            colouredBars
+        }
+    }
+
+    @ViewBuilder private var colouredBars: some View {
+        if labels.isEmpty {
             bars
+        } else {
+            bars.chartForegroundStyleScale(domain: labels, range: labels.indices.map { Self.palette[$0 % Self.palette.count] })
         }
     }
 
     private var bars: some View {
-        Chart(model.chartPoints) { point in
+        Chart(points) { point in
             BarMark(
-                x: .value(model.chartRange.chartUnitName.capitalized, point.day, unit: model.chartRange.chartUnit),
-                y: .value(model.metric.title, point.value)
+                x: .value(range.chartUnitName.capitalized, point.day, unit: range.chartUnit),
+                y: .value(metric.title, point.value)
             )
-            .foregroundStyle(by: .value("Model", point.label))
+            .foregroundStyle(by: .value(seriesName, point.label))
         }
         .chartYAxis {
             AxisMarks { value in
                 AxisGridLine()
                 AxisValueLabel {
-                    if let v = value.as(Double.self) { Text(model.metric.axisLabel(v)) }
+                    if let v = value.as(Double.self) { Text(metric.axisLabel(v)) }
                 }
             }
         }
```

Edit `ios/Sources/Claudio/Statistics/StatisticsFilterBar.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsFilterBar.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsFilterBar.swift
@@ -1,7 +1,7 @@
 import SwiftUI
 import ClaudioCore
 
-/// The range picker and the app, project, agent and model chips. Each chip is a menu with "All".
+/// The range picker and the app, project, agent, model and loop chips. Each chip is a menu with "All".
 struct StatisticsFilterBar: View {
     @Environment(InboxStore.self) private var store
     @Bindable var model: StatisticsModel
@@ -26,6 +26,11 @@ struct StatisticsFilterBar: View {
                     chip("Agent", selected: model.filters.agent,
                          options: StatsFilters.agents.map { Option(id: $0, title: StatsFormat.agentName($0)) }) { model.filters.agent = $0 }
                     chip("Model", selected: model.filters.model, options: model.knownModels.map(Option.init)) { model.filters.model = $0 }
+                    if !model.knownLoops.isEmpty {
+                        chip("Loop", selected: model.filters.loop?.queryValue, options: loopOptions) { value in
+                            model.filters.loop = value.flatMap(StatsLoopFilter.init(queryValue:))
+                        }
+                    }
                     if model.filters.hasFilters {
                         Button("Clear") { model.filters = model.filters.cleared() }
                             .font(.footnote)
@@ -36,6 +41,13 @@ struct StatisticsFilterBar: View {
         .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
     }
 
+    private var loopOptions: [Option] {
+        let labels = StatsLoopDisplay.labels(model.knownLoops)
+        return [Option(id: StatsLoopFilter.anyLoop.queryValue, title: "Any loop"),
+                Option(id: StatsLoopFilter.noLoop.queryValue, title: "No loop")]
+            + model.knownLoops.map { Option(id: StatsLoopFilter.loop($0.id).queryValue, title: labels[$0.id] ?? $0.name) }
+    }
+
     private struct Option: Identifiable {
         let id: String
         let title: String
```

Edit `ios/Sources/Claudio/Statistics/StatisticsModel.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsModel.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsModel.swift
@@ -34,6 +34,9 @@ final class StatisticsModel {
     private(set) var agentShares: [AgentShare] = []
     private(set) var modelRows: [StatsGroup] = []
     private(set) var series: [StatsSeries] = []
+    /// What the loops used; nil hides the Loops section.
+    private(set) var loopStats: StatsLoopsResponse?
+    private(set) var loopSeries: [StatsSeries] = []
     /// The range `series` was fetched for; `filters.range` is already the new one during a reload.
     private(set) var chartRange = StatsFilters().range
     /// The filters of the loaded reload, so model drill-down matches the rows on screen.
@@ -50,6 +53,8 @@ final class StatisticsModel {
     private(set) var projects: [Project] = []
     /// Every model seen so far, so the model chip keeps its options while one model is selected.
     private(set) var knownModels: [String] = []
+    /// Every loop seen so far, by name, so the loop chip keeps its options while one is selected.
+    private(set) var knownLoops: [StatsLoop] = []
 
     @ObservationIgnored private var generation = 0
     @ObservationIgnored private var loadedSearch = ""
@@ -60,6 +65,7 @@ final class StatisticsModel {
 
     /// Chart segments for the chosen metric.
     var chartPoints: [StatsChartPoint] { StatsAggregation.stackedPoints(series: series, metric: metric) }
+    var loopChartPoints: [StatsChartPoint] { StatsAggregation.stackedPoints(series: loopSeries, metric: metric) }
     var chartDomain: ClosedRange<Date>? { chartRange.chartDomain(now: loadedNow) }
     var bins: [ContextBin] { StatsAggregation.contextBins(peaks: peaks) }
     var windowRule: Int64? { StatsAggregation.windowRule(window: commonWindow, bins: bins) }
@@ -84,24 +90,23 @@ final class StatisticsModel {
                 return
             }
             let unit = StatsUnit(byAgent.weeklyLimit)
+            if unit == .apiCost, filters.loop != nil {
+                // An older server ignores the loop filter and has no chip to clear it with. Dropping
+                // it changes `filters`, which starts the right reload.
+                if gen == generation { self.filters.loop = nil }
+                return
+            }
             let topMetric = unit.resolve(self.topMetric)
             let chartGroupBy = filters.range.chartGroupBy
-            let perModel = try await withThrowingTaskGroup(of: (Int, StatsSeries?).self) { group in
-                for (index, row) in byModel.groups.enumerated() {
-                    guard let key = row.key else { continue }
-                    var f = filters
-                    f.model = key
-                    group.addTask {
-                        let days = try await store.stats(f, groupBy: chartGroupBy, now: now)
-                        return (index, days.map { StatsSeries(label: key, groups: $0.groups) })
-                    }
-                }
-                var found: [(Int, StatsSeries)] = []
-                for try await (index, item) in group {
-                    if let item { found.append((index, item)) }
-                }
-                return found.sorted { $0.0 < $1.0 }.map(\.1)
-            }
+            let perModel = try await Self.fetchSeries(store, byModel.groups.compactMap(\.key).map {
+                (label: $0, filters: filters.forModel($0))
+            }, groupBy: chartGroupBy, now: now)
+            let loopsAnswer = unit == .apiCost ? nil : try await store.statsLoops(filters, now: now)
+            let loops = loopsAnswer?.loops ?? []
+            let loopLabels = StatsLoopDisplay.labels(loops)
+            let perLoop = try await Self.fetchSeries(store, StatsLoopDisplay.charted(loops).map {
+                (label: loopLabels[$0.id] ?? $0.name, filters: filters.forLoop($0.id))
+            }, groupBy: chartGroupBy, now: now)
             async let topRows = store.statsTop(filters, metric: topMetric, limit: 20, now: now)
             async let sample = store.statsTasks(filters, search: nil, limit: Self.histogramSample, offset: 0, now: now)
             async let page = store.statsTasks(filters, search: search, limit: Self.pageSize, offset: 0, now: now)
@@ -123,6 +128,9 @@ final class StatisticsModel {
             modelRows = StatsAggregation.modelRows(byModel.groups)
             knownModels = Array(Set(knownModels).union(byModel.groups.compactMap(\.key))).sorted()
             series = perModel
+            loopStats = StatsLoopDisplay.section(loopsAnswer, unit: unit)
+            loopSeries = perLoop
+            knownLoops = StatsLoopDisplay.known(knownLoops, adding: loopsAnswer, unit: unit)
             chartRange = filters.range
             loadedFilters = filters
             loadedNow = now
@@ -149,6 +157,24 @@ final class StatisticsModel {
         }
     }
 
+    /// The bars of each model or loop, one request each, in the order given.
+    private static func fetchSeries(_ store: InboxStore, _ requests: [(label: String, filters: StatsFilters)],
+                                    groupBy: StatsGroupBy, now: Date) async throws -> [StatsSeries] {
+        try await withThrowingTaskGroup(of: (Int, StatsSeries?).self) { group in
+            for (index, request) in requests.enumerated() {
+                group.addTask {
+                    let bars = try await store.stats(request.filters, groupBy: groupBy, now: now)
+                    return (index, bars.map { StatsSeries(label: request.label, groups: $0.groups) })
+                }
+            }
+            var found: [(Int, StatsSeries)] = []
+            for try await (index, item) in group {
+                if let item { found.append((index, item)) }
+            }
+            return found.sorted { $0.0 < $1.0 }.map(\.1)
+        }
+    }
+
     /// A cancelled reload is not an error. If it was the newest one and nothing ever loaded, the
     /// screen is still on its spinner: that is the truthful state, and the view's `.task` runs
     /// again when it reappears, so the spinner is not stuck. A newer reload owns the phase otherwise.
```

Edit `ios/Sources/Claudio/Statistics/StatisticsView.swift`:

```diff
--- a/ios/Sources/Claudio/Statistics/StatisticsView.swift
+++ b/ios/Sources/Claudio/Statistics/StatisticsView.swift
@@ -45,6 +45,7 @@ struct StatisticsView: View {
             if model.unit == .measuring, let limit = model.weeklyLimit { MeasuringLimitRow(limit: limit) }
         }
         UsageChartSection(model: model)
+        if let loops = model.loopStats { LoopsStatsSection(model: model, stats: loops) }
         AgentSplitSection(shares: model.agentShares)
         ModelTableSection(rows: model.modelRows, filters: model.loadedFilters, now: model.loadedNow, unit: model.unit)
         ContextHistogramSection(bins: model.bins, rule: model.windowRule, window: model.commonWindow,
```

- [ ] **Step 2: Run the checks**

```bash
. "$HOME/.local/share/swiftly/env.sh"
(cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter stats)
scripts/check-macos-build
```

Expected: every `stats…` test passes; the macOS check ends with `Build of target: 'Claudio' complete!`.

- [ ] **Step 3: Commit**

```bash
git add ios/Sources/Claudio/Statistics/LoopsStatsSection.swift \
  ios/Sources/Claudio/Statistics/StatisticsCharts.swift \
  ios/Sources/Claudio/Statistics/StatisticsFilterBar.swift \
  ios/Sources/Claudio/Statistics/StatisticsModel.swift \
  ios/Sources/Claudio/Statistics/StatisticsView.swift
git commit -m "feat(ios): add the Loops section and the Loop chip to Statistics"
```

---

### Task 8: Full Verification and Roadmap

**Files:**
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Run every check**

```bash
. "$HOME/.local/share/swiftly/env.sh"
(cd ios && CLAUDIO_CORE_ONLY=1 swift test)
scripts/check-dictation
scripts/check-macos-build
ios/build.sh
```

Expected: all tests pass, the dictation check reports nothing, the macOS check ends with `Build of target: 'Claudio' complete!`, and `ios/build.sh` writes `ios/xtool/Claudio.app`.

- [ ] **Step 2: Check that cost is left only for older servers**

```bash
grep -rn "costUsd\|StatsFormat.cost" ios/Sources/Claudio
```

Expected: only sample data, in the `#Preview` blocks of `StatisticsKPIGrid.swift` and `TaskRunView.swift`. Every other use goes through `StatsUnit` in `ClaudioCore`.

- [ ] **Step 3: Record it in the roadmap**

Add this line to `docs/ROADMAP.md`, right after the "Statistics model drill-down (task #788…)" line:

```markdown
- [x] **Loops and weekly limit in Statistics (not deployed yet):** Statistics shows the estimated share of the weekly limit of all Claude accounts instead of API cost (`StatsUnit` in `ClaudioCore`), with a Loops section, pages for one loop and one run, and a Loop chip. Until a week is measured it shows tokens and "Measuring your weekly limit"; with a server that sends no `weekly_limit` it keeps showing API cost and hides the section and the chip.
```

- [ ] **Step 4: Commit**

```bash
git add docs/ROADMAP.md
git commit -m "docs: record loops and weekly limit in Statistics"
git status --short
```

Expected: `git status` prints nothing.

- [ ] **Step 5: Look at it with real data (after plan 3 is deployed; skip and say so otherwise)**

On the iPhone and the Mac, open Statistics and check:

1. The Loops total equals the sum of its rows. The Loop chip set to **Any loop** gives the same tokens in the tiles.
2. A loop's "Where it went" and its runs each add up to its tiles. A run's tasks plus Planning add up to the run.
3. The App chip set to one app narrows the section, and **No loop** hides it.
4. Changing the chart switch changes both charts.
5. A task in a run opens its run page, with a percentage per model.
