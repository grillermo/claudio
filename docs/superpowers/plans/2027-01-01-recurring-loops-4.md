# Recurring Loops (iOS & macOS App) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the recurring loops UI and live sync in Claudio's shared iOS & macOS Swift app — the iPhone fifth tab, the Mac sidebar row with `⌘6` (list + detail columns), loop list/detail/edit (with dictation microphone), Run now (with placeholder input and open-run conflict handling), **Create anyway** for skipped `already_tried` tasks, the **Loop** tag in Tasks, leaving quiet finished loop-run projects out of Cards, and live updates from `loop.updated` / `loop.deleted` — with no usage numbers.

**Architecture:** All domain models, JSON decoding, relative run/schedule label formatting, edit & Run-now form validation, placeholder extraction, Task **Loop** tag rules, quiet-run Cards filtering, and iPhone/Mac navigation state live in plain-Foundation `ClaudioCore` so `CLAUDIO_CORE_ONLY=1 swift test` exercises them on Linux and macOS. `APIClient` and `InboxStore` add `/api/loops*` networking and `loop.updated`/`loop.deleted` WebSocket synchronization, and five focused SwiftUI views under `ios/Sources/Claudio/Loops/` share one cross-platform implementation across iPhone and Mac.

**Tech Stack:** Swift 6 (`ios/Package.swift`), SwiftUI (iOS 18 / macOS 15), Observation (`@Observable`), Swift Testing (`import Testing`), `CLAUDIO_CORE_ONLY=1 swift test`, `scripts/check-dictation`, `scripts/check-macos-build`.

---

## Scope & Neighbouring Plans

**In scope (this plan):**
- Spec section 6 (**The Loops section**) and mockups `docs/superpowers/specs/images/2027-01-01-recurring-loops/{list,detail,edit}.png`.
- Decision **D11** (iPhone fifth tab; Mac sidebar row after Orchestrator Queue with `⌘6` using the list and detail columns).
- Section 5.4 **Create anyway** action on `already_tried` (`skipped_tasks`) rows, calling `POST /api/loops/{slug}/tasks/{id}/create-anyway` (already provided by Plan 1 — no new Go server route is needed).
- Section 2 event rule 2's row action to start a `skipped: paused` event run via `POST /api/loops/{slug}/run` with the run's saved `vars` and `subject`.
- Section 9 **Apps** bullet except the Statistics part: decoding, run labels, edit form validation (plus Run-now validation, Loop tag, quiet-run Cards exclusion, navigation, and live list updates).
- Live updates over `/ws` from `loop.updated` and `loop.deleted` (including reloading an open `LoopDetailView` and closing/deselecting it on delete).
- Older-server resilience: `GET /api/loops` answering 404 shows an unavailable state without breaking the rest of the app.
- **No usage numbers** anywhere in the Loops section (tokens, weekly percentages, and costs live only in Statistics).

**Out of scope (owned by neighbouring plans):**
- **Plan 1 (`docs/superpowers/plans/2027-01-01-recurring-loops-1.md`):** Go server schema, scheduler, event rules, `/api/loops*` routes (including `POST /api/loops/{slug}/tasks/{id}/create-anyway`), `loop.updated`/`loop.deleted` WebSocket events, empty-run `task_views` seen marking, `Task.LoopID`/`Task.LoopSlug`/`Project.LoopID`, `add_loop_task` MCP tool, and runner per-task `model`/`effort`.
- **Usage & Statistics plans (Spec section 7 & Statistics part of section 9):** Loops section in Statistics, Loop filter chip, weekly limit percentage replacing API cost, `source_task_id`, `GET /api/stats/loops*`.
- **Other repos (Spec sections 3 & 4):** `auto-email-classifier` event sending and `server/routes.yml` `app:` key.

---

## API Contracts Used (from Plan 1)

This plan consumes Plan 1's exact routes, status codes, and snake_case JSON shapes (no server changes required):

| Method & Route | Request | Response |
|---|---|---|
| `GET /api/loops` | — | `200` `[ClaudioLoop]` (oldest first; `404` on older server) |
| `POST /api/loops` | `CreateLoopRequest` | `200` `ClaudioLoop` (`409` duplicate slug, `422` invalid) |
| `GET /api/loops/{slug}?limit=N` | — | `200` `LoopDetail` (flattened `ClaudioLoop` fields + `runs: [LoopRun]` newest first; `404` unknown/deleted) |
| `PATCH /api/loops/{slug}` | `UpdateLoopRequest` | `200` `ClaudioLoop` (`404`, `422`) |
| `DELETE /api/loops/{slug}` | — | `204` (`404`) |
| `POST /api/loops/{slug}/run` | `RunLoopRequest` | `200` `RunLoopResponse` (`run` + `task`), `409` `LoopOpenConflict` (`error`, `open_run_id`, `open_task_id`), `422` missing/invalid vars |
| `POST /api/loops/{slug}/tasks/{id}/create-anyway` | — | `200` `AddLoopTaskResponse` (`result`, `task_id`, `deploy_task_id`, `project_id`, `message`), `404`, `409` |

WebSocket (`ServerEvent`):
- `{"type": "loop.updated", "loop": { ...ClaudioLoop... }}`
- `{"type": "loop.deleted", "loop": { ...ClaudioLoop with deleted_at... }}`

Task & Project additions from Plan 1:
- `ClaudioTask`: optional `model`, `effort`, `loop_id`, `loop_slug`.
- `Project`: optional `loop_id` (set only on a loop run's own project).

---

## File Structure

| File | Responsibility |
|---|---|
| `ios/Sources/ClaudioCore/GraphModels.swift` | Add optional `model`, `effort`, `loopId`, `loopSlug`, `isLoopRun` to `ClaudioTask`; optional `loopId` to `Project` |
| `ios/Sources/ClaudioCore/Models.swift` | Add `loop: ClaudioLoop?` to `ServerEvent` |
| `ios/Sources/ClaudioCore/Loops.swift` | `ClaudioLoop`, `LoopTrigger`, `LoopScheduleKind`, `LoopSchedule`, `LoopRunBrief`, `LoopRunTask`, `LoopSkippedTask`, `LoopRun`, `LoopDetail`, `CreateLoopRequest`, `UpdateLoopRequest`, `RunLoopRequest`, `RunLoopResponse`, `LoopOpenConflict`, `AddLoopTaskResponse`, `LoopsRoute` |
| `ios/Sources/ClaudioCore/APIRoutes.swift` | `loops`, `loop(slug:limit:)`, `runLoop(slug:)`, `createLoopTaskAnyway(slug:id:)` |
| `ios/Tests/ClaudioCoreTests/LoopsModelsTests.swift` | Decoding, flattened `LoopDetail`, `ServerEvent` loop events, `ClaudioTask`/`Project` loop fields, and route URL tests |
| `ios/Sources/ClaudioCore/LoopDisplay.swift` | Trigger summaries, relative date/time labels, model labels, list & run row labels/pills, `LoopsListState` live update merger |
| `ios/Tests/ClaudioCoreTests/LoopDisplayTests.swift` | Tests for schedule/event/run/task/skipped labels and `loop.updated`/`loop.deleted` merging |
| `ios/Sources/ClaudioCore/LoopForm.swift` | `LoopPlaceholders`, `LoopFormState`, `LoopFormValidation`, `RunNowForm` |
| `ios/Tests/ClaudioCoreTests/LoopFormTests.swift` | Tests for placeholder extraction, slug preview, variable validation, edit/create validation, and request builders |
| `ios/Sources/ClaudioCore/TaskDisplay.swift` | `TaskDisplay.loopTagText = "Loop"` |
| `ios/Sources/ClaudioCore/InboxTags.swift` | Add `InboxTag.Kind.loop` in `InboxTags.forTask` |
| `ios/Sources/ClaudioCore/ProjectCards.swift` | Propagate `loopId` in `synthesizeProject`; exclude finished quiet loop-run projects from Cards |
| `ios/Tests/ClaudioCoreTests/InboxTagsTests.swift` | Test Loop tag presence/order on loop run tasks and absence on normal tasks |
| `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift` | Test quiet finished loop-run projects excluded while active, needs-review, question, review, and created-task projects stay in Cards |
| `ios/Sources/ClaudioCore/InboxGrouping.swift` | Add `AppTab.loops` as the fifth tab |
| `ios/Sources/ClaudioCore/MacNavigation.swift` | Add `SidebarItem.loops` (`⌘6`, `hasListColumn == true`), `MacWindowState.loopSelection`, `openLoop(_:)`, `loopDeleted(_:)` |
| `ios/Sources/ClaudioCore/Palette.swift` | Add `PaletteCommand.loops` (`⌘6`) |
| `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift` | Update `AppTab` tests for 5th tab `.loops` |
| `ios/Tests/ClaudioCoreTests/MacNavigationTests.swift` | Update `SidebarItem` / `MacWindowState` tests for `.loops` and `⌘6` |
| `ios/Tests/ClaudioCoreTests/PaletteTests.swift` | Verify `PaletteCommand.loops.shortcut == "⌘6"` |
| `ios/Sources/Claudio/APIClient.swift` | `RunLoopResult` and `/api/loops*` HTTP methods |
| `ios/Sources/Claudio/InboxStore.swift` | `loops`, `loopsUnsupported`, `loopUpdates`, race-free refresh, `loop.updated`/`loop.deleted` handling, CRUD/toggle/run-now/create-anyway actions |
| `ios/Sources/Claudio/AppDropdown.swift` | Show `"Choose app"` when `offersAutomatic == false` and `selected == nil` |
| `ios/Sources/Claudio/Loops/LoopTagView.swift` | `LoopTag` pill for Queued/Completed/TaskDetails and `LoopPillView` bordered tag matching mockups |
| `ios/Sources/Claudio/Loops/LoopsListView.swift` | Loops list screen (iOS & Mac), pause toggle, badges, `+` button, empty/unsupported states |
| `ios/Sources/Claudio/Loops/LoopDetailView.swift` | Loop detail screen: settings, `On` toggle, `Run now` + open-run link, runs list, tappable run/task tags, **Create anyway**, paused event **Start run**, live updates |
| `ios/Sources/Claudio/Loops/LoopEditView.swift` | Create/Edit loop sheet: Name & Action prompt with `.dictation(...)` mic, Schedule/Event trigger controls, slug/placeholders, App dropdown, Claude model pickers, Delete with confirmation |
| `ios/Sources/Claudio/Loops/RunLoopNowSheet.swift` | Sheet asking for `{{placeholder}}` values with `.dictation(...)` and validation |
| `ios/dictation-allowlist.txt` | Allowlist the fallback Claude model-name `TextField` in `LoopEditView.swift` (only shown when available models list is empty) |
| `ios/Sources/Claudio/InboxView.swift` | Add fifth `Tab("Loops", ...)` with `NavigationStack(path: $loopsPath)` and add `LoopTag` to `DraftTaskRow` & `CompletedTaskRow` |
| `ios/Sources/Claudio/TaskDetailsView.swift` | Show `LoopTag` in task header |
| `ios/Sources/Claudio/Mac/MacSidebar.swift` | Add Loops row after Orchestrator Queue |
| `ios/Sources/Claudio/Mac/MacCommands.swift` | Add Loops menu item with `⌘6` |
| `ios/Sources/Claudio/Mac/MacRootView.swift` | Wire `.loops` in `listColumn` and `runCommand(.loops)` |
| `ios/Sources/Claudio/Mac/MacDetailView.swift` | Wire `.loops` detail column with `NavigationStack(path:)` for pushing `TaskDetailsView` |

---

### Task 1: Core Loop Models, `ClaudioTask`/`Project`/`ServerEvent` Extensions, and `APIRoutes`

**Files:**
- Create: `ios/Sources/ClaudioCore/Loops.swift`
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift:30-225`, `ios/Sources/ClaudioCore/GraphModels.swift:330-375`
- Modify: `ios/Sources/ClaudioCore/Models.swift:58-115`
- Modify: `ios/Sources/ClaudioCore/APIRoutes.swift:180-210`
- Create: `ios/Tests/ClaudioCoreTests/LoopsModelsTests.swift`

- [ ] **Step 1: Write failing decoding and route tests in `ios/Tests/ClaudioCoreTests/LoopsModelsTests.swift`**

Create `ios/Tests/ClaudioCoreTests/LoopsModelsTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct LoopsModelsTests {
    @Test func decodesScheduledLoopAndDetailWithTasksAndSkippedTasks() throws {
        let json = """
        {
          "id": 1,
          "slug": "app-updates",
          "name": "App updates",
          "enabled": true,
          "trigger": "schedule",
          "schedule": {"kind": "daily", "hour": 9, "minute": 0},
          "app": "server",
          "prompt": "Find apps that need updating",
          "placeholders": [],
          "model": "sonnet",
          "task_model": "sonnet",
          "next_run_at": "2027-01-02T09:00:00-06:00",
          "last_run": {
            "id": 12,
            "status": "started",
            "task_id": 450,
            "task_status": "done",
            "created_at": "2027-01-01T09:00:00-06:00"
          },
          "created_at": "2027-01-01T08:00:00-06:00",
          "updated_at": "2027-01-01T08:00:00-06:00",
          "runs": [
            {
              "id": 12,
              "loop_id": 1,
              "cause": "schedule",
              "scheduled_at": "2027-01-01T09:00:00-06:00",
              "status": "started",
              "task_id": 450,
              "task_status": "done",
              "task_summary": "31 apps checked, 2 tasks created\\nDetails below",
              "tasks": [
                {
                  "id": 3,
                  "task_id": 451,
                  "deploy_task_id": 452,
                  "app": "readitsoon",
                  "title": "Update readitsoon",
                  "subject": "readitsoon",
                  "fingerprint": "rails@8.1.2",
                  "task_status": "queued",
                  "deploy_status": "queued",
                  "created_at": "2027-01-01T09:03:00-06:00"
                }
              ],
              "skipped_tasks": [
                {
                  "id": 4,
                  "app": "mema",
                  "title": "Update mema",
                  "subject": "mema",
                  "fingerprint": "nokogiri@1.18.4",
                  "prior_task_id": 410,
                  "needs_approval": true,
                  "approval_reason": "Major version update",
                  "created_at": "2027-01-01T09:04:00-06:00"
                }
              ],
              "created_at": "2027-01-01T09:00:00-06:00",
              "started_at": "2027-01-01T09:00:00-06:00"
            }
          ]
        }
        """

        let detail = try JSON.decoder.decode(LoopDetail.self, from: Data(json.utf8))
        #expect(detail.loop.id == 1)
        #expect(detail.loop.slug == "app-updates")
        #expect(detail.loop.trigger == .schedule)
        #expect(detail.loop.schedule == LoopSchedule(kind: .daily, hour: 9, minute: 0))
        #expect(detail.loop.model == "sonnet")
        #expect(detail.loop.taskModel == "sonnet")
        #expect(detail.loop.lastRun?.taskId == 450)
        #expect(detail.loop.openRun == nil)
        #expect(detail.runs.count == 1)

        let run = detail.runs[0]
        #expect(run.id == 12)
        #expect(run.cause == "schedule")
        #expect(run.tasks.count == 1)
        #expect(run.tasks[0].taskId == 451)
        #expect(run.tasks[0].deployTaskId == 452)
        #expect(run.skippedTasks.count == 1)
        #expect(run.skippedTasks[0].id == 4)
        #expect(run.skippedTasks[0].priorTaskId == 410)
        #expect(run.skippedTasks[0].needsApproval)
        #expect(run.skippedTasks[0].approvalReason == "Major version update")
    }

    @Test func decodesEventLoopServerEventsConflictAndCreateAnywayResponse() throws {
        let updatedJSON = """
        {
          "type": "loop.updated",
          "loop": {
            "id": 2,
            "slug": "sentry-investigations",
            "name": "Sentry investigations",
            "enabled": true,
            "trigger": "event",
            "app": "daisolar-chat",
            "prompt": "Investigate {{issue_id}}",
            "placeholders": ["issue_id"],
            "created_at": "2027-01-01T08:00:00Z",
            "updated_at": "2027-01-01T08:00:00Z"
          }
        }
        """
        let updated = try JSON.decoder.decode(ServerEvent.self, from: Data(updatedJSON.utf8))
        #expect(updated.type == "loop.updated")
        #expect(updated.loop?.slug == "sentry-investigations")
        #expect(updated.loop?.placeholders == ["issue_id"])
        #expect(updated.loop?.model == "")
        #expect(updated.loop?.isDeleted == false)

        let deletedJSON = """
        {
          "type": "loop.deleted",
          "loop": {
            "id": 2,
            "slug": "sentry-investigations",
            "name": "Sentry investigations",
            "enabled": true,
            "trigger": "event",
            "app": "daisolar-chat",
            "prompt": "Investigate {{issue_id}}",
            "placeholders": ["issue_id"],
            "created_at": "2027-01-01T08:00:00Z",
            "updated_at": "2027-01-01T08:00:00Z",
            "deleted_at": "2027-01-01T10:00:00Z"
          }
        }
        """
        let deleted = try JSON.decoder.decode(ServerEvent.self, from: Data(deletedJSON.utf8))
        #expect(deleted.type == "loop.deleted")
        #expect(deleted.loop?.isDeleted == true)

        let conflictJSON = #"{"error":"a run is already open","open_run_id":14,"open_task_id":460}"#
        let conflict = try JSON.decoder.decode(LoopOpenConflict.self, from: Data(conflictJSON.utf8))
        #expect(conflict.openRunId == 14)
        #expect(conflict.openTaskId == 460)

        let anywayJSON = #"{"result":"created","task_id":500,"deploy_task_id":501,"project_id":99,"message":"Created task #500."}"#
        let anyway = try JSON.decoder.decode(AddLoopTaskResponse.self, from: Data(anywayJSON.utf8))
        #expect(anyway.result == "created")
        #expect(anyway.taskId == 500)
        #expect(anyway.deployTaskId == 501)
    }

    @Test func decodesLoopFieldsOnTaskAndProjectAndLeavesOlderPayloadsWorking() throws {
        let taskJSON = """
        {
          "id": 450,
          "app": "server",
          "project_id": 80,
          "title": "App updates",
          "prompt": "Check apps",
          "status": "done",
          "model": "sonnet",
          "effort": "medium",
          "loop_id": 1,
          "loop_slug": "app-updates",
          "created_at": "2027-01-01T09:00:00Z"
        }
        """
        let task = try JSON.decoder.decode(ClaudioTask.self, from: Data(taskJSON.utf8))
        #expect(task.model == "sonnet")
        #expect(task.effort == "medium")
        #expect(task.loopId == 1)
        #expect(task.loopSlug == "app-updates")
        #expect(task.isLoopRun)

        let plainTaskJSON = """
        {
          "id": 451,
          "app": "readitsoon",
          "title": "Regular task",
          "prompt": "Do work",
          "status": "queued",
          "created_at": "2027-01-01T09:00:00Z"
        }
        """
        let plainTask = try JSON.decoder.decode(ClaudioTask.self, from: Data(plainTaskJSON.utf8))
        #expect(plainTask.loopId == nil)
        #expect(plainTask.loopSlug == nil)
        #expect(!plainTask.isLoopRun)

        let projectJSON = """
        {
          "id": 80,
          "app": "server",
          "title": "App updates",
          "status": "done",
          "approved": true,
          "loop_id": 1,
          "created_at": "2027-01-01T09:00:00Z"
        }
        """
        let project = try JSON.decoder.decode(Project.self, from: Data(projectJSON.utf8))
        #expect(project.loopId == 1)
    }

    @Test func loopRoutesBuildExpectedURLs() {
        let base = URL(string: "http://claudio.local:8844")!
        #expect(APIRoutes.loops(base).absoluteString == "http://claudio.local:8844/api/loops")
        #expect(APIRoutes.loop(base, slug: "app-updates").absoluteString == "http://claudio.local:8844/api/loops/app-updates")
        #expect(APIRoutes.loop(base, slug: "app-updates", limit: 25).absoluteString == "http://claudio.local:8844/api/loops/app-updates?limit=25")
        #expect(APIRoutes.runLoop(base, slug: "sentry-investigations").absoluteString == "http://claudio.local:8844/api/loops/sentry-investigations/run")
        #expect(APIRoutes.createLoopTaskAnyway(base, slug: "app-updates", id: 4).absoluteString == "http://claudio.local:8844/api/loops/app-updates/tasks/4/create-anyway")
    }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter LoopsModelsTests
```
Expected: FAIL to compile (`cannot find type 'LoopDetail' in scope`, `value of type 'ServerEvent' has no member 'loop'`, etc.).

- [ ] **Step 3: Create `ios/Sources/ClaudioCore/Loops.swift` and extend `GraphModels.swift`, `Models.swift`, and `APIRoutes.swift`**

Create `ios/Sources/ClaudioCore/Loops.swift`:

```swift
import Foundation

/// How a recurring loop fires (`internal/model/loops.go`).
public enum LoopTrigger: String, Codable, CaseIterable, Hashable, Sendable {
    case schedule
    case event

    public var title: String {
        switch self {
        case .schedule: "Schedule"
        case .event: "Event"
        }
    }
}

/// Schedule cadence for a schedule-triggered loop.
public enum LoopScheduleKind: String, Codable, CaseIterable, Hashable, Sendable {
    case daily
    case weekly
    case monthly

    public var title: String {
        switch self {
        case .daily: "Every day"
        case .weekly: "Weekly"
        case .monthly: "Monthly"
        }
    }
}

/// When a schedule-triggered loop fires, in the server's local time zone.
public struct LoopSchedule: Codable, Hashable, Sendable {
    public var kind: LoopScheduleKind
    public var hour: Int
    public var minute: Int
    /// 0 = Sunday ... 6 = Saturday (weekly only).
    public var weekdays: [Int]?
    /// 1 ... 31 (monthly only; clamped to month's last day).
    public var day: Int?

    public init(
        kind: LoopScheduleKind,
        hour: Int,
        minute: Int,
        weekdays: [Int]? = nil,
        day: Int? = nil
    ) {
        self.kind = kind
        self.hour = hour
        self.minute = minute
        self.weekdays = weekdays
        self.day = day
    }
}

/// Compact summary of a loop's latest or currently open run (`model.LoopRunBrief`).
public struct LoopRunBrief: Codable, Hashable, Sendable, Identifiable {
    public var id: Int64
    public var status: String
    public var reason: String
    public var taskId: Int64?
    public var taskStatus: String?
    public var createdAt: Date

    public init(
        id: Int64,
        status: String,
        reason: String = "",
        taskId: Int64? = nil,
        taskStatus: String? = nil,
        createdAt: Date = .now
    ) {
        self.id = id
        self.status = status
        self.reason = reason
        self.taskId = taskId
        self.taskStatus = taskStatus
        self.createdAt = createdAt
    }

    private enum CodingKeys: String, CodingKey {
        case id, status, reason, taskId, taskStatus, createdAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        status = try c.decode(String.self, forKey: .status)
        reason = try c.decodeIfPresent(String.self, forKey: .reason) ?? ""
        taskId = try c.decodeIfPresent(Int64.self, forKey: .taskId)
        taskStatus = try c.decodeIfPresent(String.self, forKey: .taskStatus)
        createdAt = try c.decode(Date.self, forKey: .createdAt)
    }
}

/// A saved trigger plus action prompt (`model.Loop` in `internal/model/loops.go`).
public struct ClaudioLoop: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var slug: String
    public var name: String
    public var enabled: Bool
    public var trigger: LoopTrigger
    public var schedule: LoopSchedule?
    public var app: String
    public var prompt: String
    public var placeholders: [String]
    public var model: String
    public var taskModel: String
    public var nextRunAt: Date?
    public var lastRun: LoopRunBrief?
    public var openRun: LoopRunBrief?
    public var createdAt: Date
    public var updatedAt: Date
    public var deletedAt: Date?

    public var isDeleted: Bool { deletedAt != nil }

    public init(
        id: Int64,
        slug: String,
        name: String,
        enabled: Bool = true,
        trigger: LoopTrigger,
        schedule: LoopSchedule? = nil,
        app: String,
        prompt: String,
        placeholders: [String] = [],
        model: String = "",
        taskModel: String = "",
        nextRunAt: Date? = nil,
        lastRun: LoopRunBrief? = nil,
        openRun: LoopRunBrief? = nil,
        createdAt: Date = .now,
        updatedAt: Date = .now,
        deletedAt: Date? = nil
    ) {
        self.id = id
        self.slug = slug
        self.name = name
        self.enabled = enabled
        self.trigger = trigger
        self.schedule = schedule
        self.app = app
        self.prompt = prompt
        self.placeholders = placeholders
        self.model = model
        self.taskModel = taskModel
        self.nextRunAt = nextRunAt
        self.lastRun = lastRun
        self.openRun = openRun
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.deletedAt = deletedAt
    }

    private enum CodingKeys: String, CodingKey {
        case id, slug, name, enabled, trigger, schedule, app, prompt, placeholders
        case model, taskModel, nextRunAt, lastRun, openRun, createdAt, updatedAt, deletedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        slug = try c.decode(String.self, forKey: .slug)
        name = try c.decode(String.self, forKey: .name)
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        trigger = try c.decode(LoopTrigger.self, forKey: .trigger)
        schedule = try c.decodeIfPresent(LoopSchedule.self, forKey: .schedule)
        app = try c.decode(String.self, forKey: .app)
        prompt = try c.decode(String.self, forKey: .prompt)
        placeholders = try c.decodeIfPresent([String].self, forKey: .placeholders) ?? []
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        taskModel = try c.decodeIfPresent(String.self, forKey: .taskModel) ?? ""
        nextRunAt = try c.decodeIfPresent(Date.self, forKey: .nextRunAt)
        lastRun = try c.decodeIfPresent(LoopRunBrief.self, forKey: .lastRun)
        openRun = try c.decodeIfPresent(LoopRunBrief.self, forKey: .openRun)
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        updatedAt = try c.decode(Date.self, forKey: .updatedAt)
        deletedAt = try c.decodeIfPresent(Date.self, forKey: .deletedAt)
    }
}

/// A task created by a loop run via `add_loop_task`, with live task statuses (`model.LoopRunTask`).
public struct LoopRunTask: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var taskId: Int64
    public var deployTaskId: Int64?
    public var app: String
    public var title: String
    public var subject: String
    public var fingerprint: String
    public var taskStatus: String
    public var deployStatus: String?
    public var createdAt: Date

    public init(
        id: Int64,
        taskId: Int64,
        deployTaskId: Int64? = nil,
        app: String,
        title: String,
        subject: String,
        fingerprint: String,
        taskStatus: String,
        deployStatus: String? = nil,
        createdAt: Date = .now
    ) {
        self.id = id
        self.taskId = taskId
        self.deployTaskId = deployTaskId
        self.app = app
        self.title = title
        self.subject = subject
        self.fingerprint = fingerprint
        self.taskStatus = taskStatus
        self.deployStatus = deployStatus
        self.createdAt = createdAt
    }
}

/// An `add_loop_task` call that returned `already_tried`, offered with "Create anyway" (`model.LoopSkippedTask`).
public struct LoopSkippedTask: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var app: String
    public var title: String
    public var subject: String
    public var fingerprint: String
    public var priorTaskId: Int64?
    public var needsApproval: Bool
    public var approvalReason: String
    public var createdAt: Date

    public init(
        id: Int64,
        app: String,
        title: String,
        subject: String,
        fingerprint: String,
        priorTaskId: Int64? = nil,
        needsApproval: Bool = false,
        approvalReason: String = "",
        createdAt: Date = .now
    ) {
        self.id = id
        self.app = app
        self.title = title
        self.subject = subject
        self.fingerprint = fingerprint
        self.priorTaskId = priorTaskId
        self.needsApproval = needsApproval
        self.approvalReason = approvalReason
        self.createdAt = createdAt
    }

    private enum CodingKeys: String, CodingKey {
        case id, app, title, subject, fingerprint, priorTaskId, needsApproval, approvalReason, createdAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        app = try c.decode(String.self, forKey: .app)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        subject = try c.decode(String.self, forKey: .subject)
        fingerprint = try c.decode(String.self, forKey: .fingerprint)
        priorTaskId = try c.decodeIfPresent(Int64.self, forKey: .priorTaskId)
        needsApproval = try c.decodeIfPresent(Bool.self, forKey: .needsApproval) ?? false
        approvalReason = try c.decodeIfPresent(String.self, forKey: .approvalReason) ?? ""
        createdAt = try c.decode(Date.self, forKey: .createdAt)
    }
}

/// One firing record of a loop (`model.LoopRun`).
public struct LoopRun: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var loopId: Int64
    public var cause: String
    public var scheduledAt: Date?
    public var eventKey: String
    public var subject: String
    public var vars: [String: String]
    public var occurredAt: Date?
    public var status: String
    public var reason: String
    public var taskId: Int64?
    public var taskStatus: String?
    public var taskSummary: String
    public var taskError: String
    public var tasks: [LoopRunTask]
    public var skippedTasks: [LoopSkippedTask]
    public var createdAt: Date
    public var startedAt: Date?

    public init(
        id: Int64,
        loopId: Int64,
        cause: String = "schedule",
        scheduledAt: Date? = nil,
        eventKey: String = "",
        subject: String = "",
        vars: [String: String] = [:],
        occurredAt: Date? = nil,
        status: String,
        reason: String = "",
        taskId: Int64? = nil,
        taskStatus: String? = nil,
        taskSummary: String = "",
        taskError: String = "",
        tasks: [LoopRunTask] = [],
        skippedTasks: [LoopSkippedTask] = [],
        createdAt: Date = .now,
        startedAt: Date? = nil
    ) {
        self.id = id
        self.loopId = loopId
        self.cause = cause
        self.scheduledAt = scheduledAt
        self.eventKey = eventKey
        self.subject = subject
        self.vars = vars
        self.occurredAt = occurredAt
        self.status = status
        self.reason = reason
        self.taskId = taskId
        self.taskStatus = taskStatus
        self.taskSummary = taskSummary
        self.taskError = taskError
        self.tasks = tasks
        self.skippedTasks = skippedTasks
        self.createdAt = createdAt
        self.startedAt = startedAt
    }

    private enum CodingKeys: String, CodingKey {
        case id, loopId, cause, scheduledAt, eventKey, subject, vars, occurredAt
        case status, reason, taskId, taskStatus, taskSummary, taskError
        case tasks, skippedTasks, createdAt, startedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        loopId = try c.decode(Int64.self, forKey: .loopId)
        cause = try c.decodeIfPresent(String.self, forKey: .cause) ?? ""
        scheduledAt = try c.decodeIfPresent(Date.self, forKey: .scheduledAt)
        eventKey = try c.decodeIfPresent(String.self, forKey: .eventKey) ?? ""
        subject = try c.decodeIfPresent(String.self, forKey: .subject) ?? ""
        vars = try c.decodeIfPresent([String: String].self, forKey: .vars) ?? [:]
        occurredAt = try c.decodeIfPresent(Date.self, forKey: .occurredAt)
        status = try c.decode(String.self, forKey: .status)
        reason = try c.decodeIfPresent(String.self, forKey: .reason) ?? ""
        taskId = try c.decodeIfPresent(Int64.self, forKey: .taskId)
        taskStatus = try c.decodeIfPresent(String.self, forKey: .taskStatus)
        taskSummary = try c.decodeIfPresent(String.self, forKey: .taskSummary) ?? ""
        taskError = try c.decodeIfPresent(String.self, forKey: .taskError) ?? ""
        tasks = try c.decodeIfPresent([LoopRunTask].self, forKey: .tasks) ?? []
        skippedTasks = try c.decodeIfPresent([LoopSkippedTask].self, forKey: .skippedTasks) ?? []
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        startedAt = try c.decodeIfPresent(Date.self, forKey: .startedAt)
    }
}

/// Response of `GET /api/loops/{slug}` (`model.LoopDetail`: embedded `Loop` fields plus `runs`).
public struct LoopDetail: Codable, Hashable, Sendable {
    public var loop: ClaudioLoop
    public var runs: [LoopRun]

    private enum CodingKeys: String, CodingKey {
        case runs
    }

    public init(loop: ClaudioLoop, runs: [LoopRun] = []) {
        self.loop = loop
        self.runs = runs
    }

    public init(from decoder: Decoder) throws {
        loop = try ClaudioLoop(from: decoder)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        runs = try c.decodeIfPresent([LoopRun].self, forKey: .runs) ?? []
    }

    public func encode(to encoder: Encoder) throws {
        try loop.encode(to: encoder)
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(runs, forKey: .runs)
    }
}

/// Body of `POST /api/loops`.
public struct CreateLoopRequest: Codable, Equatable, Sendable {
    public var name: String
    public var slug: String?
    public var enabled: Bool?
    public var trigger: LoopTrigger
    public var schedule: LoopSchedule?
    public var app: String
    public var prompt: String
    public var model: String?
    public var taskModel: String?

    public init(
        name: String,
        slug: String? = nil,
        enabled: Bool? = true,
        trigger: LoopTrigger,
        schedule: LoopSchedule? = nil,
        app: String,
        prompt: String,
        model: String? = nil,
        taskModel: String? = nil
    ) {
        self.name = name
        self.slug = slug
        self.enabled = enabled
        self.trigger = trigger
        self.schedule = schedule
        self.app = app
        self.prompt = prompt
        self.model = model
        self.taskModel = taskModel
    }
}

/// Body of `PATCH /api/loops/{slug}`. Slug is immutable and never sent.
public struct UpdateLoopRequest: Codable, Equatable, Sendable {
    public var name: String?
    public var enabled: Bool?
    public var trigger: LoopTrigger?
    public var schedule: LoopSchedule?
    public var app: String?
    public var prompt: String?
    public var model: String?
    public var taskModel: String?

    public init(
        name: String? = nil,
        enabled: Bool? = nil,
        trigger: LoopTrigger? = nil,
        schedule: LoopSchedule? = nil,
        app: String? = nil,
        prompt: String? = nil,
        model: String? = nil,
        taskModel: String? = nil
    ) {
        self.name = name
        self.enabled = enabled
        self.trigger = trigger
        self.schedule = schedule
        self.app = app
        self.prompt = prompt
        self.model = model
        self.taskModel = taskModel
    }
}

/// Optional body of `POST /api/loops/{slug}/run`.
public struct RunLoopRequest: Codable, Equatable, Sendable {
    public var vars: [String: String]?
    public var subject: String?

    public init(vars: [String: String]? = nil, subject: String? = nil) {
        self.vars = vars
        self.subject = subject
    }
}

/// 200 response of `POST /api/loops/{slug}/run`.
public struct RunLoopResponse: Codable, Hashable, Sendable {
    public var run: LoopRun
    public var task: ClaudioTask

    public init(run: LoopRun, task: ClaudioTask) {
        self.run = run
        self.task = task
    }
}

/// 409 response of `POST /api/loops/{slug}/run` when a run is already open.
public struct LoopOpenConflict: Codable, Equatable, Sendable {
    public var error: String
    public var openRunId: Int64
    public var openTaskId: Int64?

    public init(error: String, openRunId: Int64, openTaskId: Int64? = nil) {
        self.error = error
        self.openRunId = openRunId
        self.openTaskId = openTaskId
    }
}

/// 200 response of `POST /api/loops/{slug}/tasks/{id}/create-anyway`.
public struct AddLoopTaskResponse: Codable, Equatable, Sendable {
    public var result: String
    public var taskId: Int64?
    public var deployTaskId: Int64?
    public var projectId: Int64?
    public var message: String?

    public init(
        result: String,
        taskId: Int64? = nil,
        deployTaskId: Int64? = nil,
        projectId: Int64? = nil,
        message: String? = nil
    ) {
        self.result = result
        self.taskId = taskId
        self.deployTaskId = deployTaskId
        self.projectId = projectId
        self.message = message
    }
}

/// Destinations on the iOS Loops tab's navigation stack.
public enum LoopsRoute: Hashable, Sendable {
    case loop(String)
    case task(Int64)
}
```

In `ios/Sources/ClaudioCore/GraphModels.swift`:
1. On `ClaudioTask`, add stored properties after `revisionReviewId`:
```swift
    /// Optional per-task Claude model override configured when the task was created.
    public var model: String?
    /// Optional per-task effort override configured when the task was created.
    public var effort: String?
    /// Read-only loop id when this task IS a loop run's own task.
    public var loopId: Int64?
    /// Read-only loop slug when this task IS a loop run's own task.
    public var loopSlug: String?

    /// True when this task is a recurring loop run's own task.
    public var isLoopRun: Bool {
        loopId != nil || !(loopSlug?.isEmpty ?? true)
    }
```
2. Add `model: String? = nil, effort: String? = nil, loopId: Int64? = nil, loopSlug: String? = nil` at the end of `ClaudioTask.init(...)` and assign them.
3. Add `case model, effort, loopId, loopSlug` to `ClaudioTask.CodingKeys` and decode them with `decodeIfPresent` in `ClaudioTask.init(from:)`:
```swift
        model = try c.decodeIfPresent(String.self, forKey: .model)
        effort = try c.decodeIfPresent(String.self, forKey: .effort)
        loopId = try c.decodeIfPresent(Int64.self, forKey: .loopId)
        loopSlug = try c.decodeIfPresent(String.self, forKey: .loopSlug)
```
4. On `Project`, add:
```swift
    /// Read-only loop id when this project is a loop run's own project.
    public var loopId: Int64?
```
And add `loopId: Int64? = nil` at the end of `Project.init(...)` and assign `self.loopId = loopId`.

In `ios/Sources/ClaudioCore/Models.swift`:
1. On `ServerEvent`, add:
```swift
    /// Set on loop.updated and loop.deleted.
    public var loop: ClaudioLoop?
```
2. Add `loop: ClaudioLoop? = nil` at the end of `ServerEvent.init(...)` and assign `self.loop = loop`.

In `ios/Sources/ClaudioCore/APIRoutes.swift`, add inside `APIRoutes`:
```swift
    /// GET: active loops ([ClaudioLoop]), oldest first. POST: create a loop.
    public static func loops(_ base: URL) -> URL {
        base.appending(path: "api/loops")
    }

    /// GET: LoopDetail (with recent runs). PATCH: update. DELETE: soft delete.
    public static func loop(_ base: URL, slug: String, limit: Int? = nil) -> URL {
        let url = loops(base).appending(component: slug)
        guard let limit, var components = URLComponents(url: url, resolvingAgainstBaseURL: false) else {
            return url
        }
        components.queryItems = [URLQueryItem(name: "limit", value: String(limit))]
        return components.url ?? url
    }

    /// POST: run a loop now (optional RunLoopRequest body); 409 LoopOpenConflict when open.
    public static func runLoop(_ base: URL, slug: String) -> URL {
        loops(base).appending(component: slug).appending(path: "run")
    }

    /// POST: force-create a previously skipped (`already_tried`) loop task by its `loop_tasks.id`.
    public static func createLoopTaskAnyway(_ base: URL, slug: String, id: Int64) -> URL {
        loops(base)
            .appending(component: slug)
            .appending(path: "tasks")
            .appending(component: String(id))
            .appending(path: "create-anyway")
    }
```

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter LoopsModelsTests
```
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/Loops.swift ios/Sources/ClaudioCore/GraphModels.swift ios/Sources/ClaudioCore/Models.swift ios/Sources/ClaudioCore/APIRoutes.swift ios/Tests/ClaudioCoreTests/LoopsModelsTests.swift
git commit -m "feat(ios): add loop models, task/project/event loop fields, and API routes"
```

---

### Task 2: Loop Labels, Relative Date Formatting, and Live List Sync Rules

**Files:**
- Create: `ios/Sources/ClaudioCore/LoopDisplay.swift`
- Create: `ios/Tests/ClaudioCoreTests/LoopDisplayTests.swift`

- [ ] **Step 1: Write failing tests in `ios/Tests/ClaudioCoreTests/LoopDisplayTests.swift`**

Create `ios/Tests/ClaudioCoreTests/LoopDisplayTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct LoopDisplayTests {
    private let calendar: Calendar = {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(secondsFromGMT: -6 * 3600)!
        return c
    }()

    private func date(_ y: Int, _ m: Int, _ d: Int, _ h: Int, _ min: Int) -> Date {
        calendar.date(from: DateComponents(year: y, month: m, day: d, hour: h, minute: min))!
    }

    @Test func triggerSummariesCoverDailyWeeklyWeekdaysMonthlyAndEvent() {
        let daily = ClaudioLoop(
            id: 1, slug: "a", name: "App updates", trigger: .schedule,
            schedule: LoopSchedule(kind: .daily, hour: 9, minute: 0),
            app: "server", prompt: "p"
        )
        #expect(LoopDisplay.triggerSummary(for: daily) == "Every day at 9:00")
        #expect(LoopDisplay.listSubtitle(for: daily) == "Every day at 9:00 · runs in server")

        let weekdays = ClaudioLoop(
            id: 2, slug: "b", name: "B", trigger: .schedule,
            schedule: LoopSchedule(kind: .weekly, hour: 14, minute: 5, weekdays: [1, 2, 3, 4, 5]),
            app: "claudio", prompt: "p"
        )
        #expect(LoopDisplay.triggerSummary(for: weekdays) == "Weekdays at 14:05")

        let customDays = ClaudioLoop(
            id: 3, slug: "c", name: "C", trigger: .schedule,
            schedule: LoopSchedule(kind: .weekly, hour: 10, minute: 30, weekdays: [4, 1]),
            app: "claudio", prompt: "p"
        )
        #expect(LoopDisplay.triggerSummary(for: customDays) == "Mon, Thu at 10:30")

        let monthly = ClaudioLoop(
            id: 4, slug: "d", name: "D", trigger: .schedule,
            schedule: LoopSchedule(kind: .monthly, hour: 8, minute: 0, day: 15),
            app: "server", prompt: "p"
        )
        #expect(LoopDisplay.triggerSummary(for: monthly) == "Monthly on day 15 at 8:00")

        let event = ClaudioLoop(
            id: 5, slug: "sentry", name: "Sentry investigations", trigger: .event,
            app: "daisolar-chat", prompt: "Investigate {{issue_id}}", placeholders: ["issue_id"]
        )
        #expect(LoopDisplay.triggerSummary(for: event) == "Event")
        #expect(LoopDisplay.listSubtitle(for: event) == "Event · daisolar-chat")
    }

    @Test func relativeDateTimeLabelsHandleTodayYesterdayTomorrowAndDates() {
        let now = date(2027, 1, 2, 12, 0)
        #expect(LoopDisplay.dateTimeLabel(date(2027, 1, 2, 9, 0), now: now, calendar: calendar) == "Today 9:00")
        #expect(LoopDisplay.dateTimeLabel(date(2027, 1, 1, 9, 0), now: now, calendar: calendar) == "Yesterday 9:00")
        #expect(LoopDisplay.dateTimeLabel(date(2027, 1, 3, 9, 0), now: now, calendar: calendar) == "Tomorrow 9:00")
        #expect(LoopDisplay.dateTimeLabel(date(2027, 1, 15, 8, 33), now: now, calendar: calendar) == "Jan 15, 8:33")
        #expect(LoopDisplay.dateTimeLabel(date(2026, 12, 30, 8, 33), now: now, calendar: calendar) == "Dec 30, 2026, 8:33")
    }

    @Test func listLastRunLineAndBadgesReflectLoopState() {
        let now = date(2027, 1, 1, 11, 0)
        let running = ClaudioLoop(
            id: 1, slug: "app-updates", name: "App updates", enabled: true, trigger: .schedule,
            schedule: LoopSchedule(kind: .daily, hour: 9, minute: 0),
            app: "server", prompt: "p",
            nextRunAt: date(2027, 1, 2, 9, 0),
            lastRun: LoopRunBrief(id: 10, status: "started", taskId: 450, taskStatus: "done", createdAt: date(2027, 1, 1, 9, 0))
        )
        #expect(LoopDisplay.lastRunLine(for: running, now: now, calendar: calendar) == "Last run today 9:00: Done")
        #expect(LoopDisplay.listBadges(for: running, now: now, calendar: calendar) == [
            LoopBadge(text: "Next: tomorrow 9:00", tone: .gray),
        ])

        var paused = running
        paused.enabled = false
        paused.nextRunAt = nil
        paused.lastRun = nil
        #expect(LoopDisplay.lastRunLine(for: paused, now: now, calendar: calendar) == "No runs yet")
        #expect(LoopDisplay.listBadges(for: paused, now: now, calendar: calendar) == [
            LoopBadge(text: "Paused", tone: .gray),
        ])

        var open = running
        open.openRun = LoopRunBrief(id: 11, status: "started", taskId: 455, taskStatus: "running", createdAt: now)
        #expect(LoopDisplay.listBadges(for: open, now: now, calendar: calendar) == [
            LoopBadge(text: "Running", tone: .indigo),
            LoopBadge(text: "Next: tomorrow 9:00", tone: .gray),
        ])
    }

    @Test func runLabelsAndPillsCoverCreatedTasksNoTasksMissedSkippedWaitingAndNeedsReview() {
        let now = date(2027, 1, 1, 11, 0)

        let withTasks = LoopRun(
            id: 1, loopId: 1, cause: "schedule", scheduledAt: date(2027, 1, 1, 9, 0),
            status: "started", taskId: 450, taskStatus: "done",
            taskSummary: "31 apps checked, 2 tasks created\nSecond line ignored",
            tasks: [
                LoopRunTask(id: 1, taskId: 451, app: "readitsoon", title: "Update readitsoon", subject: "readitsoon", fingerprint: "a@1", taskStatus: "queued"),
                LoopRunTask(id: 2, taskId: 452, app: "devin", title: "Update devin", subject: "devin", fingerprint: "b@2", taskStatus: "draft"),
            ],
            createdAt: date(2027, 1, 1, 9, 0)
        )
        #expect(LoopDisplay.runTitle(withTasks, now: now, calendar: calendar) == "Today 9:00")
        #expect(LoopDisplay.runSubtitle(withTasks) == "31 apps checked, 2 tasks created")
        #expect(LoopDisplay.runStatusPill(withTasks) == nil)
        #expect(LoopDisplay.taskPill(withTasks.tasks[0]) == LoopBadge(text: "readitsoon", tone: .blue))
        #expect(LoopDisplay.taskPill(withTasks.tasks[1]) == LoopBadge(text: "devin: needs approval", tone: .orange))

        let quietDone = LoopRun(
            id: 2, loopId: 1, cause: "schedule", scheduledAt: date(2026, 12, 31, 9, 0),
            status: "started", taskId: 440, taskStatus: "done",
            taskSummary: "31 apps checked, 0 tasks created",
            tasks: [],
            createdAt: date(2026, 12, 31, 9, 0)
        )
        #expect(LoopDisplay.runStatusPill(quietDone) == LoopBadge(text: "Done", tone: .green))

        let missed = LoopRun(
            id: 3, loopId: 1, cause: "schedule", scheduledAt: date(2026, 12, 30, 9, 0),
            status: "missed", createdAt: date(2026, 12, 30, 9, 15)
        )
        #expect(LoopDisplay.runSubtitle(missed) == "The server was off at the scheduled time")
        #expect(LoopDisplay.runStatusPill(missed) == LoopBadge(text: "Missed", tone: .gray))

        let stuck = LoopRun(
            id: 4, loopId: 1, cause: "manual", status: "started", taskId: 430,
            taskStatus: "needs_review", taskError: "Session lost\nMore detail",
            createdAt: date(2027, 1, 1, 10, 0)
        )
        #expect(LoopDisplay.runTitle(stuck, now: now, calendar: calendar) == "Today 10:00 · Manual")
        #expect(LoopDisplay.runSubtitle(stuck) == "Session lost")
        #expect(LoopDisplay.runStatusPill(stuck) == LoopBadge(text: "Needs review", tone: .red))

        let pausedEvent = LoopRun(
            id: 5, loopId: 2, cause: "event", subject: "7922990008",
            vars: ["issue_id": "7922990008"], status: "skipped", reason: "paused",
            createdAt: date(2027, 1, 1, 10, 5)
        )
        #expect(LoopDisplay.runTitle(pausedEvent, now: now, calendar: calendar) == "Today 10:05 · 7922990008")
        #expect(LoopDisplay.runSubtitle(pausedEvent) == "Skipped while paused")
        #expect(LoopDisplay.canStartPausedRun(pausedEvent))

        let waitingEvent = LoopRun(
            id: 6, loopId: 2, cause: "event", subject: "7922990009",
            status: "waiting", createdAt: date(2027, 1, 1, 10, 10)
        )
        #expect(LoopDisplay.runSubtitle(waitingEvent) == "Waiting for the open run to finish")
        #expect(LoopDisplay.runStatusPill(waitingEvent) == LoopBadge(text: "Waiting", tone: .gray))
        #expect(!LoopDisplay.canStartPausedRun(waitingEvent))
    }

    @Test func modelLabelUsesAvailableLabelsOrHumanizesAliases() {
        #expect(LoopDisplay.modelLabel("", availableLabels: [:]) == "Default")
        #expect(LoopDisplay.modelLabel("sonnet", availableLabels: [:]) == "Sonnet")
        #expect(LoopDisplay.modelLabel("claude-sonnet-4-6", availableLabels: ["claude-sonnet-4-6": "Sonnet 4.6"]) == "Sonnet 4.6")
        #expect(LoopDisplay.modelLabel("custom-model", availableLabels: [:]) == "custom-model")
    }

    @Test func liveListStateAppliesUpdatedAndDeletedEventsInStableOrder() {
        let t1 = Date(timeIntervalSince1970: 100)
        let t2 = Date(timeIntervalSince1970: 200)
        let a = ClaudioLoop(id: 1, slug: "a", name: "A", trigger: .event, app: "x", prompt: "p", createdAt: t1, updatedAt: t1)
        let b = ClaudioLoop(id: 2, slug: "b", name: "B", trigger: .event, app: "y", prompt: "p", createdAt: t2, updatedAt: t2)

        var list = LoopsListState.applying(b, deleted: false, to: [])
        list = LoopsListState.applying(a, deleted: false, to: list)
        #expect(list.map(\.slug) == ["a", "b"])

        var aEdited = a
        aEdited.name = "A edited"
        list = LoopsListState.applying(aEdited, deleted: false, to: list)
        #expect(list.map(\.name) == ["A edited", "B"])

        var aDeleted = aEdited
        aDeleted.deletedAt = Date(timeIntervalSince1970: 300)
        list = LoopsListState.applying(aDeleted, deleted: true, to: list)
        #expect(list.map(\.slug) == ["b"])

        #expect(LoopsListState.isDeletion(ServerEvent(type: "loop.deleted", loop: aDeleted)))
        #expect(LoopsListState.isDeletion(ServerEvent(type: "loop.updated", loop: aDeleted)))
        #expect(!LoopsListState.isDeletion(ServerEvent(type: "loop.updated", loop: b)))
    }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter LoopDisplayTests
```
Expected: FAIL to compile (`cannot find 'LoopDisplay' in scope`).

- [ ] **Step 3: Create `ios/Sources/ClaudioCore/LoopDisplay.swift`**

Create `ios/Sources/ClaudioCore/LoopDisplay.swift`:

```swift
import Foundation

/// Semantic badge rendered in Loops list and run rows (no usage numbers).
public struct LoopBadge: Hashable, Sendable, Identifiable {
    public enum Tone: String, Hashable, Sendable {
        case gray
        case blue
        case indigo
        case teal
        case green
        case orange
        case red
    }

    public var text: String
    public var tone: Tone

    public var id: String { "\(tone.rawValue):\(text)" }

    public init(text: String, tone: Tone) {
        self.text = text
        self.tone = tone
    }
}

/// Pure formatting for Loops list rows, detail settings, and run history rows.
public enum LoopDisplay {
    private static let weekdayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
    private static let monthNames = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]

    /// Short time formatted like `9:00` or `14:05`.
    public static func timeLabel(hour: Int, minute: Int) -> String {
        String(format: "%d:%02d", hour, minute)
    }

    /// Human-readable trigger summary for list subtitles and detail rows.
    public static func triggerSummary(for loop: ClaudioLoop) -> String {
        switch loop.trigger {
        case .event:
            return "Event"
        case .schedule:
            guard let schedule = loop.schedule else { return "Schedule" }
            return scheduleSummary(schedule)
        }
    }

    public static func scheduleSummary(_ schedule: LoopSchedule) -> String {
        let time = timeLabel(hour: schedule.hour, minute: schedule.minute)
        switch schedule.kind {
        case .daily:
            return "Every day at \(time)"
        case .weekly:
            let days = Array(Set((schedule.weekdays ?? []).filter { (0...6).contains($0) })).sorted()
            if days.count == 7 {
                return "Every day at \(time)"
            }
            if days == [1, 2, 3, 4, 5] {
                return "Weekdays at \(time)"
            }
            let names = days.map { weekdayNames[$0] }.joined(separator: ", ")
            return names.isEmpty ? "Weekly at \(time)" : "\(names) at \(time)"
        case .monthly:
            let day = schedule.day ?? 1
            return "Monthly on day \(day) at \(time)"
        }
    }

    /// Second line in the Loops list row (e.g. `"Every day at 9:00 · runs in server"`).
    public static func listSubtitle(for loop: ClaudioLoop) -> String {
        let trigger = triggerSummary(for: loop)
        if loop.trigger == .schedule {
            return "\(trigger) · runs in \(loop.app)"
        }
        return "\(trigger) · \(loop.app)"
    }

    /// Relative date + 24-hour time label: `"Today 9:00"`, `"Yesterday 9:00"`, `"Tomorrow 9:00"`,
    /// `"Dec 30, 8:33"`, or `"Dec 30, 2026, 8:33"` across years.
    public static func dateTimeLabel(
        _ date: Date,
        now: Date = .now,
        calendar: Calendar = .current,
        lowercaseRelativeDay: Bool = false
    ) -> String {
        let comps = calendar.dateComponents([.year, .month, .day, .hour, .minute], from: date)
        let time = timeLabel(hour: comps.hour ?? 0, minute: comps.minute ?? 0)
        if calendar.isDate(date, inSameDayAs: now) {
            return "\(lowercaseRelativeDay ? "today" : "Today") \(time)"
        }
        if let yesterday = calendar.date(byAdding: .day, value: -1, to: now),
           calendar.isDate(date, inSameDayAs: yesterday) {
            return "\(lowercaseRelativeDay ? "yesterday" : "Yesterday") \(time)"
        }
        if let tomorrow = calendar.date(byAdding: .day, value: 1, to: now),
           calendar.isDate(date, inSameDayAs: tomorrow) {
            return "\(lowercaseRelativeDay ? "tomorrow" : "Tomorrow") \(time)"
        }
        let monthIndex = max(1, min(12, comps.month ?? 1)) - 1
        let day = comps.day ?? 1
        let year = comps.year ?? 0
        let nowYear = calendar.component(.year, from: now)
        if year == nowYear {
            return "\(monthNames[monthIndex]) \(day), \(time)"
        }
        return "\(monthNames[monthIndex]) \(day), \(year), \(time)"
    }

    /// Third line in the Loops list row summarizing `loop.lastRun`.
    public static func lastRunLine(
        for loop: ClaudioLoop,
        now: Date = .now,
        calendar: Calendar = .current
    ) -> String {
        guard let last = loop.lastRun else { return "No runs yet" }
        let when = dateTimeLabel(last.createdAt, now: now, calendar: calendar, lowercaseRelativeDay: true)
        let outcome = briefStatusLabel(last)
        return "Last run \(when): \(outcome)"
    }

    /// Badges shown under a loop in the Loops list.
    public static func listBadges(
        for loop: ClaudioLoop,
        now: Date = .now,
        calendar: Calendar = .current
    ) -> [LoopBadge] {
        var badges: [LoopBadge] = []
        if !loop.enabled {
            badges.append(LoopBadge(text: "Paused", tone: .gray))
        }
        if let open = loop.openRun {
            badges.append(openRunBadge(open))
        }
        if loop.enabled, let next = loop.nextRunAt {
            let when = dateTimeLabel(next, now: now, calendar: calendar, lowercaseRelativeDay: true)
            badges.append(LoopBadge(text: "Next: \(when)", tone: .gray))
        }
        return badges
    }

    /// Value shown in the detail screen's "Next run" row for scheduled loops.
    public static func nextRunDetailLabel(
        for loop: ClaudioLoop,
        now: Date = .now,
        calendar: Calendar = .current
    ) -> String {
        guard loop.enabled else { return "Paused" }
        guard let next = loop.nextRunAt else { return "—" }
        return dateTimeLabel(next, now: now, calendar: calendar)
    }

    /// Friendly display name for a Claude model identifier or empty default.
    public static func modelLabel(_ raw: String, availableLabels: [String: String]) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "Default" }
        if let label = availableLabels[trimmed]?.trimmingCharacters(in: .whitespacesAndNewlines), !label.isEmpty {
            return label
        }
        switch trimmed.lowercased() {
        case "sonnet": return "Sonnet"
        case "opus": return "Opus"
        case "haiku": return "Haiku"
        default: return trimmed
        }
    }

    /// Title of one run row in `LoopDetailView`.
    public static func runTitle(
        _ run: LoopRun,
        now: Date = .now,
        calendar: Calendar = .current
    ) -> String {
        let when = dateTimeLabel(run.scheduledAt ?? run.startedAt ?? run.createdAt, now: now, calendar: calendar)
        var parts = [when]
        let subject = run.subject.trimmingCharacters(in: .whitespacesAndNewlines)
        if !subject.isEmpty {
            parts.append(subject)
        }
        if run.cause == "manual" {
            parts.append("Manual")
        }
        return parts.joined(separator: " · ")
    }

    /// First-line subtitle of one run row: the task summary's first line, error's first line,
    /// or a plain explanation for non-started runs.
    public static func runSubtitle(_ run: LoopRun) -> String? {
        switch run.status {
        case "started":
            if run.taskStatus == "needs_review", let line = firstNonEmptyLine(run.taskError) {
                return line
            }
            if let line = firstNonEmptyLine(run.taskSummary) {
                return line
            }
            if run.taskStatus == "needs_review" {
                return "Needs review. Tap to open the task"
            }
            return nil
        case "waiting":
            return "Waiting for the open run to finish"
        case "missed":
            return "The server was off at the scheduled time"
        case "skipped":
            switch run.reason {
            case "still_open": return "Skipped: previous run was still open"
            case "paused": return "Skipped while paused"
            case "covered": return "Skipped: already covered by an earlier run"
            default: return "Skipped"
            }
        default:
            return nil
        }
    }

    /// Status pill shown on a run row when no created-task pills already communicate the result,
    /// or when the run itself needs review / is still active / did not start.
    public static func runStatusPill(_ run: LoopRun) -> LoopBadge? {
        switch run.status {
        case "missed":
            return LoopBadge(text: "Missed", tone: .gray)
        case "waiting":
            return LoopBadge(text: "Waiting", tone: .gray)
        case "skipped":
            switch run.reason {
            case "paused": return LoopBadge(text: "Skipped · paused", tone: .gray)
            case "covered": return LoopBadge(text: "Skipped · covered", tone: .gray)
            case "still_open": return LoopBadge(text: "Skipped · still open", tone: .gray)
            default: return LoopBadge(text: "Skipped", tone: .gray)
            }
        case "started":
            switch run.taskStatus {
            case "needs_review": return LoopBadge(text: "Needs review", tone: .red)
            case "running": return LoopBadge(text: "Running", tone: .indigo)
            case "completing": return LoopBadge(text: "Completing", tone: .teal)
            case "queued": return LoopBadge(text: "Queued", tone: .blue)
            case "draft", "on_hold": return LoopBadge(text: "Draft", tone: .gray)
            case "cancelled": return LoopBadge(text: "Cancelled", tone: .gray)
            case "done":
                return (run.tasks.isEmpty && run.skippedTasks.isEmpty)
                    ? LoopBadge(text: "Done", tone: .green)
                    : nil
            default:
                return nil
            }
        default:
            return nil
        }
    }

    /// Pill representing one task created by a run via `add_loop_task`.
    public static func taskPill(_ task: LoopRunTask) -> LoopBadge {
        let name = task.subject.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? task.app : task.subject
        switch task.taskStatus {
        case "draft", "on_hold":
            return LoopBadge(text: "\(name): needs approval", tone: .orange)
        case "needs_review":
            return LoopBadge(text: "\(name): needs review", tone: .red)
        case "cancelled":
            return LoopBadge(text: "\(name): cancelled", tone: .gray)
        case "done":
            if let ds = task.deployStatus, ds == "needs_review" {
                return LoopBadge(text: "\(name): deploy review", tone: .red)
            }
            if task.deployStatus == nil || task.deployStatus == "done" {
                return LoopBadge(text: "\(name): done", tone: .green)
            }
            return LoopBadge(text: name, tone: .teal)
        default:
            return LoopBadge(text: name, tone: .blue)
        }
    }

    /// True when a skipped-while-paused event run can be manually started from its row (spec §2 rule 2).
    public static func canStartPausedRun(_ run: LoopRun) -> Bool {
        run.status == "skipped" && run.reason == "paused" && run.cause == "event"
    }

    private static func briefStatusLabel(_ brief: LoopRunBrief) -> String {
        switch brief.status {
        case "started":
            return humanizedTaskStatus(brief.taskStatus)
        case "waiting":
            return "Waiting for open run"
        case "missed":
            return "Missed"
        case "skipped":
            switch brief.reason {
            case "still_open": return "Skipped (still open)"
            case "paused": return "Skipped (paused)"
            case "covered": return "Skipped (already covered)"
            default: return "Skipped"
            }
        default:
            return brief.status.capitalized
        }
    }

    private static func openRunBadge(_ brief: LoopRunBrief) -> LoopBadge {
        switch brief.taskStatus {
        case "running": return LoopBadge(text: "Running", tone: .indigo)
        case "completing": return LoopBadge(text: "Completing", tone: .teal)
        case "queued": return LoopBadge(text: "Queued", tone: .blue)
        default: return LoopBadge(text: "Run open", tone: .blue)
        }
    }

    private static func humanizedTaskStatus(_ status: String?) -> String {
        switch status {
        case "done": "Done"
        case "running": "Running"
        case "completing": "Completing"
        case "queued": "Queued"
        case "draft", "on_hold": "Draft"
        case "needs_review": "Needs review"
        case "cancelled": "Cancelled"
        default: "Started"
        }
    }

    private static func firstNonEmptyLine(_ text: String) -> String? {
        for line in text.split(whereSeparator: \.isNewline) {
            let trimmed = line.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { return trimmed }
        }
        return nil
    }
}

/// Pure rules for keeping `InboxStore.loops` current from `loop.updated` and `loop.deleted` events.
public enum LoopsListState {
    public static func isDeletion(_ event: ServerEvent) -> Bool {
        event.type == "loop.deleted" || event.loop?.isDeleted == true
    }

    public static func applying(
        _ loop: ClaudioLoop,
        deleted: Bool,
        to loops: [ClaudioLoop]
    ) -> [ClaudioLoop] {
        var next = loops.filter { $0.id != loop.id && $0.slug != loop.slug }
        if !deleted && !loop.isDeleted {
            next.append(loop)
        }
        return next.sorted { lhs, rhs in
            if lhs.createdAt != rhs.createdAt { return lhs.createdAt < rhs.createdAt }
            return lhs.id < rhs.id
        }
    }
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter LoopDisplayTests
```
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/LoopDisplay.swift ios/Tests/ClaudioCoreTests/LoopDisplayTests.swift
git commit -m "feat(ios): add loop display formatting and live list sync rules"
```

---

### Task 3: Loop Edit & Run-Now Form Validation and Placeholder Extraction

**Files:**
- Create: `ios/Sources/ClaudioCore/LoopForm.swift`
- Create: `ios/Tests/ClaudioCoreTests/LoopFormTests.swift`

- [ ] **Step 1: Write failing tests in `ios/Tests/ClaudioCoreTests/LoopFormTests.swift`**

Create `ios/Tests/ClaudioCoreTests/LoopFormTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct LoopFormTests {
    @Test func extractsUniquePlaceholdersInFirstAppearanceOrder() {
        #expect(LoopPlaceholders.extract(from: "Investigate {{issue_id}} in {{repo}} ({{issue_id}})").elementsEqual(["issue_id", "repo"]))
        #expect(LoopPlaceholders.extract(from: "No placeholders here").isEmpty)
        #expect(LoopPlaceholders.extract(from: "Ignore {{123bad}} and {{ spaced }} keep {{ok_1}}") == ["ok_1"])
    }

    @Test func slugPreviewMatchesServerSlugify() {
        #expect(LoopPlaceholders.slugPreview(from: "Sentry investigations") == "sentry-investigations")
        #expect(LoopPlaceholders.slugPreview(from: "  My---Loop!! 2027  ") == "my-loop-2027")
        #expect(LoopPlaceholders.slugPreview(from: "!!!") == "")
    }

    @Test func validatesEditFormFieldsForScheduleAndEventLoops() {
        var empty = LoopFormState()
        let emptyErrors = LoopFormValidation.validate(empty, isNew: true)
        #expect(emptyErrors.contains(.emptyName))
        #expect(emptyErrors.contains(.emptyApp))
        #expect(emptyErrors.contains(.emptyPrompt))

        // Reserved slug "tasks" or punctuation-only name rejected on create.
        empty.name = "Tasks"
        empty.app = "server"
        empty.prompt = "Check apps"
        #expect(LoopFormValidation.validate(empty, isNew: true) == [.invalidSlug])
        // Editing an existing loop does not change slug, so name "Tasks" is allowed if server already gave it a slug.
        #expect(LoopFormValidation.validate(empty, isNew: false).isEmpty)

        // Weekly requires at least one weekday.
        var weekly = LoopFormState(name: "Weekly", trigger: .schedule, scheduleKind: .weekly, hour: 9, minute: 0, weekdays: [], app: "server", prompt: "Run")
        #expect(LoopFormValidation.validate(weekly, isNew: true) == [.emptyWeekdays])
        weekly.weekdays = [1, 4]
        #expect(LoopFormValidation.validate(weekly, isNew: true).isEmpty)

        // Monthly requires day 1...31.
        var monthly = LoopFormState(name: "Monthly", trigger: .schedule, scheduleKind: .monthly, hour: 9, minute: 0, dayOfMonth: 0, app: "server", prompt: "Run")
        #expect(LoopFormValidation.validate(monthly, isNew: true) == [.invalidDayOfMonth])
        monthly.dayOfMonth = 31
        #expect(LoopFormValidation.validate(monthly, isNew: true).isEmpty)

        // Invalid model identifier rejected; valid alias or full id accepted.
        var badModel = LoopFormState(name: "App updates", trigger: .schedule, scheduleKind: .daily, hour: 9, minute: 0, app: "server", prompt: "Run", model: "Claude Sonnet", taskModel: "bad model")
        #expect(LoopFormValidation.validate(badModel, isNew: true) == [.invalidModel, .invalidTaskModel])
        badModel.model = "claude-sonnet-4-6[1m]"
        badModel.taskModel = "sonnet"
        #expect(LoopFormValidation.validate(badModel, isNew: true).isEmpty)

        // Event loop does not fail on empty weekly days.
        let event = LoopFormState(name: "Sentry", trigger: .event, scheduleKind: .weekly, weekdays: [], app: "daisolar-chat", prompt: "Investigate {{issue_id}}")
        #expect(LoopFormValidation.validate(event, isNew: true).isEmpty)
    }

    @Test func formBuildsCreateAndUpdateRequestsCorrectly() {
        let form = LoopFormState(
            name: "  App updates  ",
            trigger: .schedule,
            scheduleKind: .weekly,
            hour: 9,
            minute: 30,
            weekdays: [4, 1],
            app: " server ",
            prompt: " Check apps ",
            model: " sonnet ",
            taskModel: ""
        )
        let create = form.createRequest()
        #expect(create.name == "App updates")
        #expect(create.trigger == .schedule)
        #expect(create.schedule == LoopSchedule(kind: .weekly, hour: 9, minute: 30, weekdays: [1, 4]))
        #expect(create.app == "server")
        #expect(create.prompt == "Check apps")
        #expect(create.model == "sonnet")
        #expect(create.taskModel == nil)

        // Switching to event omits schedule and sends empty string when clearing model.
        var eventForm = form
        eventForm.trigger = .event
        eventForm.model = ""
        let update = eventForm.updateRequest()
        #expect(update.trigger == .event)
        #expect(update.schedule == nil)
        #expect(update.model == "")
        #expect(update.taskModel == "")
    }

    @Test func runNowValidationRejectsMissingMultilineAndOverlongValues() {
        let prompt = "Investigate {{issue_id}} in {{env}}"
        #expect(RunNowForm.validate(prompt: prompt, values: ["issue_id": "7922990008", "env": "prod"]).isEmpty)

        let missing = RunNowForm.validate(prompt: prompt, values: ["issue_id": "  ", "env": "prod"])
        #expect(missing["issue_id"] != nil)
        #expect(missing["env"] == nil)

        let multiline = RunNowForm.validate(prompt: prompt, values: ["issue_id": "123\n456", "env": "prod"])
        #expect(multiline["issue_id"] != nil)

        let tooLong = RunNowForm.validate(prompt: prompt, values: [
            "issue_id": String(repeating: "a", count: LoopPlaceholders.maxVarLength + 1),
            "env": "prod",
        ])
        #expect(tooLong["issue_id"] != nil)

        // Single placeholder automatically populates subject when subject is empty.
        let singleReq = RunNowForm.makeRequest(placeholders: ["issue_id"], values: ["issue_id": " 7922990008 "])
        #expect(singleReq.vars == ["issue_id": "7922990008"])
        #expect(singleReq.subject == "7922990008")

        // Multiple placeholders leave subject nil unless explicitly provided.
        let multiReq = RunNowForm.makeRequest(placeholders: ["issue_id", "env"], values: ["issue_id": "1", "env": "prod"])
        #expect(multiReq.subject == nil)
    }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter LoopFormTests
```
Expected: FAIL to compile (`cannot find 'LoopPlaceholders' in scope`).

- [ ] **Step 3: Create `ios/Sources/ClaudioCore/LoopForm.swift`**

Create `ios/Sources/ClaudioCore/LoopForm.swift`:

```swift
import Foundation

/// Placeholder extraction, slug preview, and variable validation matching `internal/model/loops.go`.
public enum LoopPlaceholders {
    /// Maximum length in Unicode scalar/character count (matches Go `MaxLoopVarLength = 200`).
    public static let maxVarLength = 200

    private static let placeholderRegex = try! NSRegularExpression(pattern: #"\{\{([a-zA-Z_][a-zA-Z0-9_]*)\}\}"#)
    private static let nonSlugRegex = try! NSRegularExpression(pattern: #"[^a-z0-9]+"#)
    private static let slugRegex = try! NSRegularExpression(pattern: #"^[a-z0-9]+(?:-[a-z0-9]+)*$"#)
    private static let modelRegex = try! NSRegularExpression(pattern: #"^[A-Za-z0-9][A-Za-z0-9._\[\]-]*$"#)

    /// Unique `{{name}}` placeholders in `prompt`, in order of first appearance.
    public static func extract(from prompt: String) -> [String] {
        let ns = prompt as NSString
        let matches = placeholderRegex.matches(in: prompt, range: NSRange(location: 0, length: ns.length))
        var seen: Set<String> = []
        var out: [String] = []
        for match in matches where match.numberOfRanges > 1 {
            let name = ns.substring(with: match.range(at: 1))
            if seen.insert(name).inserted {
                out.append(name)
            }
        }
        return out
    }

    /// Preview of the immutable slug the server generates from `name` at creation.
    public static func slugPreview(from name: String) -> String {
        let lower = name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let ns = lower as NSString
        let replaced = nonSlugRegex.stringByReplacingMatches(
            in: lower,
            range: NSRange(location: 0, length: ns.length),
            withTemplate: "-"
        )
        return replaced.trimmingCharacters(in: CharacterSet(charactersIn: "-"))
    }

    public static func isValidSlug(_ slug: String) -> Bool {
        guard slug != "tasks", !slug.isEmpty else { return false }
        let ns = slug as NSString
        return slugRegex.firstMatch(in: slug, range: NSRange(location: 0, length: ns.length)) != nil
    }

    public static func isValidModelName(_ model: String) -> Bool {
        let trimmed = model.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return true }
        let ns = trimmed as NSString
        return modelRegex.firstMatch(in: trimmed, range: NSRange(location: 0, length: ns.length)) != nil
    }
}

/// Editable state for creating or editing a `ClaudioLoop`.
public struct LoopFormState: Equatable, Sendable {
    public var name: String
    public var enabled: Bool
    public var trigger: LoopTrigger
    public var scheduleKind: LoopScheduleKind
    public var hour: Int
    public var minute: Int
    /// Selected weekdays (0 = Sunday ... 6 = Saturday) for `.weekly`.
    public var weekdays: Set<Int>
    /// Day of month (1 ... 31) for `.monthly`.
    public var dayOfMonth: Int
    public var app: String
    public var prompt: String
    public var model: String
    public var taskModel: String

    public init(
        name: String = "",
        enabled: Bool = true,
        trigger: LoopTrigger = .schedule,
        scheduleKind: LoopScheduleKind = .daily,
        hour: Int = 9,
        minute: Int = 0,
        weekdays: Set<Int> = [1],
        dayOfMonth: Int = 1,
        app: String = "",
        prompt: String = "",
        model: String = "",
        taskModel: String = ""
    ) {
        self.name = name
        self.enabled = enabled
        self.trigger = trigger
        self.scheduleKind = scheduleKind
        self.hour = hour
        self.minute = minute
        self.weekdays = weekdays
        self.dayOfMonth = dayOfMonth
        self.app = app
        self.prompt = prompt
        self.model = model
        self.taskModel = taskModel
    }

    public init(loop: ClaudioLoop) {
        self.name = loop.name
        self.enabled = loop.enabled
        self.trigger = loop.trigger
        self.scheduleKind = loop.schedule?.kind ?? .daily
        self.hour = loop.schedule?.hour ?? 9
        self.minute = loop.schedule?.minute ?? 0
        let days = Set(loop.schedule?.weekdays ?? [])
        self.weekdays = days.isEmpty ? [1] : days
        self.dayOfMonth = loop.schedule?.day ?? 1
        self.app = loop.app
        self.prompt = loop.prompt
        self.model = loop.model
        self.taskModel = loop.taskModel
    }

    public var placeholders: [String] {
        LoopPlaceholders.extract(from: prompt)
    }

    public var slugPreview: String {
        LoopPlaceholders.slugPreview(from: name)
    }

    public var builtSchedule: LoopSchedule? {
        guard trigger == .schedule else { return nil }
        switch scheduleKind {
        case .daily:
            return LoopSchedule(kind: .daily, hour: hour, minute: minute)
        case .weekly:
            return LoopSchedule(kind: .weekly, hour: hour, minute: minute, weekdays: weekdays.sorted())
        case .monthly:
            return LoopSchedule(kind: .monthly, hour: hour, minute: minute, day: dayOfMonth)
        }
    }

    public func createRequest() -> CreateLoopRequest {
        let trimmedModel = model.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedTaskModel = taskModel.trimmingCharacters(in: .whitespacesAndNewlines)
        return CreateLoopRequest(
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            enabled: enabled,
            trigger: trigger,
            schedule: builtSchedule,
            app: app.trimmingCharacters(in: .whitespacesAndNewlines),
            prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines),
            model: trimmedModel.isEmpty ? nil : trimmedModel,
            taskModel: trimmedTaskModel.isEmpty ? nil : trimmedTaskModel
        )
    }

    public func updateRequest() -> UpdateLoopRequest {
        UpdateLoopRequest(
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            enabled: enabled,
            trigger: trigger,
            schedule: builtSchedule,
            app: app.trimmingCharacters(in: .whitespacesAndNewlines),
            prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines),
            model: model.trimmingCharacters(in: .whitespacesAndNewlines),
            taskModel: taskModel.trimmingCharacters(in: .whitespacesAndNewlines)
        )
    }
}

public enum LoopFormError: Equatable, Hashable, Sendable, LocalizedError {
    case emptyName
    case invalidSlug
    case emptyApp
    case emptyPrompt
    case invalidTime
    case emptyWeekdays
    case invalidDayOfMonth
    case invalidModel
    case invalidTaskModel

    public var errorDescription: String? {
        switch self {
        case .emptyName: "Enter a name for the loop."
        case .invalidSlug: "Use letters or numbers in the name (\"tasks\" is reserved)."
        case .emptyApp: "Choose an app for the loop to run in."
        case .emptyPrompt: "Enter an action prompt."
        case .invalidTime: "Choose a valid time of day."
        case .emptyWeekdays: "Choose at least one day of the week."
        case .invalidDayOfMonth: "Day of month must be between 1 and 31."
        case .invalidModel: "Model name may only contain letters, numbers, dots, dashes, underscores, or brackets."
        case .invalidTaskModel: "Model of created tasks may only contain letters, numbers, dots, dashes, underscores, or brackets."
        }
    }
}

public enum LoopFormValidation {
    public static func validate(_ form: LoopFormState, isNew: Bool) -> [LoopFormError] {
        var errors: [LoopFormError] = []
        let trimmedName = form.name.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedName.isEmpty {
            errors.append(.emptyName)
        } else if isNew && !LoopPlaceholders.isValidSlug(form.slugPreview) {
            errors.append(.invalidSlug)
        }
        if form.app.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            errors.append(.emptyApp)
        }
        if form.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            errors.append(.emptyPrompt)
        }
        if form.trigger == .schedule {
            if !(0...23).contains(form.hour) || !(0...59).contains(form.minute) {
                errors.append(.invalidTime)
            }
            if form.scheduleKind == .weekly {
                let validDays = form.weekdays.filter { (0...6).contains($0) }
                if validDays.isEmpty || validDays.count != form.weekdays.count {
                    errors.append(.emptyWeekdays)
                }
            }
            if form.scheduleKind == .monthly && !(1...31).contains(form.dayOfMonth) {
                errors.append(.invalidDayOfMonth)
            }
        }
        if !LoopPlaceholders.isValidModelName(form.model) {
            errors.append(.invalidModel)
        }
        if !LoopPlaceholders.isValidModelName(form.taskModel) {
            errors.append(.invalidTaskModel)
        }
        return errors
    }
}

/// Validation and request construction for the **Run now** placeholder sheet.
public enum RunNowForm {
    /// Returns per-placeholder validation error messages (empty when all values are valid).
    public static func validate(prompt: String, values: [String: String]) -> [String: String] {
        let placeholders = LoopPlaceholders.extract(from: prompt)
        var errors: [String: String] = [:]
        for name in placeholders {
            let raw = values[name] ?? ""
            if raw.contains(where: { $0 == "\n" || $0 == "\r" }) {
                errors[name] = "Must be a single line."
            } else if raw.unicodeScalars.count > LoopPlaceholders.maxVarLength {
                errors[name] = "At most \(LoopPlaceholders.maxVarLength) characters."
            } else if raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                errors[name] = "Required."
            }
        }
        return errors
    }

    public static func makeRequest(
        placeholders: [String],
        values: [String: String],
        subject: String? = nil
    ) -> RunLoopRequest {
        var cleaned: [String: String] = [:]
        for name in placeholders {
            cleaned[name] = (values[name] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let explicitSubject = subject?.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedSubject: String?
        if let explicitSubject, !explicitSubject.isEmpty {
            resolvedSubject = explicitSubject
        } else if placeholders.count == 1, let only = placeholders.first, let val = cleaned[only], !val.isEmpty {
            resolvedSubject = val
        } else {
            resolvedSubject = nil
        }
        return RunLoopRequest(vars: cleaned.isEmpty ? nil : cleaned, subject: resolvedSubject)
    }
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter LoopFormTests
```
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/LoopForm.swift ios/Tests/ClaudioCoreTests/LoopFormTests.swift
git commit -m "feat(ios): add loop edit and run-now form validation and placeholder helpers"
```

---

### Task 4: Loop Tag in Tasks and Leaving Quiet-Run Projects Out of Cards

**Files:**
- Modify: `ios/Sources/ClaudioCore/TaskDisplay.swift:100-115`
- Modify: `ios/Sources/ClaudioCore/InboxTags.swift:5-115`
- Modify: `ios/Sources/ClaudioCore/ProjectCards.swift:725-755`, `ios/Sources/ClaudioCore/ProjectCards.swift:850-890`
- Test: `ios/Tests/ClaudioCoreTests/InboxTagsTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift`

- [ ] **Step 1: Write failing tests for the Loop tag in `InboxTagsTests.swift` and quiet-run exclusion in `ProjectCardsTests.swift`**

In `ios/Tests/ClaudioCoreTests/InboxTagsTests.swift`, append inside `InboxTagsTests`:

```swift
    @Test func loopRunTaskGetsLoopTagAndPlainTaskDoesNot() {
        let loopTask = ClaudioTask(
            id: 50, app: "server", title: "App updates", prompt: "Check apps",
            status: "running", loopId: 1, loopSlug: "app-updates"
        )
        #expect(InboxTags.forTask(loopTask) == [
            InboxTag(kind: .loop, text: "Loop", tone: .gray, icon: .symbol("repeat")),
        ])

        let normalTask = ClaudioTask(
            id: 51, app: "readitsoon", title: "Update readitsoon", prompt: "Update rails",
            status: "running"
        )
        #expect(InboxTags.forTask(normalTask).isEmpty)
    }
```

In `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift`, append inside `ProjectCardsTests`:

```swift
    @Test func quietFinishedLoopRunProjectIsLeftOutOfCards() {
        let t = Date(timeIntervalSince1970: 1_700_000_000)
        let quietProject = Project(
            id: 80, app: "server", title: "App updates", status: "done", approved: true, createdAt: t, loopId: 1
        )
        let quietRunTask = ClaudioTask(
            id: 450, app: "server", projectId: 80, projectTitle: "App updates",
            title: "App updates", prompt: "Check apps", status: "done",
            createdAt: t, completedAt: t.addingTimeInterval(60), loopId: 1, loopSlug: "app-updates"
        )
        // A normal project created by add_loop_task has no loopId and stays in Cards.
        let createdProject = Project(
            id: 81, app: "readitsoon", title: "Update readitsoon", status: "draft", approved: false, createdAt: t
        )
        let createdTask = ClaudioTask(
            id: 451, app: "readitsoon", projectId: 81, projectTitle: "Update readitsoon",
            title: "Update readitsoon", prompt: "Update rails", status: "draft",
            actions: [TaskAction(trigger: "approve")], createdAt: t
        )

        let cards = ProjectCardBuilder.build(
            projects: [quietProject, createdProject],
            tasks: [quietRunTask, createdTask],
            openQuestions: [],
            reviews: []
        )
        #expect(cards.map(\.id) == ["project:81"])
    }

    @Test func activeNeedsReviewOrAttentionLoopRunProjectStaysInCards() {
        let t = Date(timeIntervalSince1970: 1_700_000_000)
        let runningProject = Project(
            id: 90, app: "server", title: "App updates", status: "active", approved: true, createdAt: t, loopId: 1
        )
        let runningTask = ClaudioTask(
            id: 460, app: "server", projectId: 90, title: "App updates", prompt: "Check",
            status: "running", createdAt: t, loopId: 1, loopSlug: "app-updates"
        )
        let reviewProject = Project(
            id: 91, app: "daisolar-chat", title: "Sentry", status: "done", approved: true, createdAt: t, loopId: 2
        )
        let doneWithReviewTask = ClaudioTask(
            id: 461, app: "daisolar-chat", projectId: 91, title: "Sentry", prompt: "Investigate",
            status: "done", createdAt: t, completedAt: t.addingTimeInterval(60), loopId: 2, loopSlug: "sentry"
        )
        let openReview = Review(
            id: 7, version: 1, app: "daisolar-chat", taskId: 461, title: "Investigation",
            summary: "", attention: "notify", status: .open, annotationCount: 0,
            url: "http://h/r/7", createdAt: t
        )

        let cards = ProjectCardBuilder.build(
            projects: [runningProject, reviewProject],
            tasks: [runningTask, doneWithReviewTask],
            openQuestions: [],
            reviews: [openReview]
        )
        #expect(Set(cards.map(\.id)) == Set(["project:90", "project:91"]))
    }

    @Test func synthesizedFallbackProjectPropagatesLoopIdAndHidesWhenQuietDone() {
        let t = Date(timeIntervalSince1970: 1_700_000_000)
        let quietRunTask = ClaudioTask(
            id: 470, app: "server", projectId: 95, projectTitle: "App updates",
            title: "App updates", prompt: "Check apps", status: "done",
            createdAt: t, completedAt: t.addingTimeInterval(30), loopId: 1, loopSlug: "app-updates"
        )
        // Older/fallback path where GET /api/projects is empty and projects are synthesized from tasks.
        let cards = ProjectCardBuilder.build(
            projects: [],
            tasks: [quietRunTask],
            openQuestions: [],
            reviews: []
        )
        #expect(cards.isEmpty)
    }
```

- [ ] **Step 2: Run tests to verify they fail**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'InboxTagsTests|ProjectCardsTests'
```
Expected: FAIL (`type 'InboxTag.Kind' has no member 'loop'`, and `quietFinishedLoopRunProjectIsLeftOutOfCards` returns both cards).

- [ ] **Step 3: Implement `TaskDisplay.loopTagText`, `InboxTag.Kind.loop`, and quiet-run Cards exclusion**

1. In `ios/Sources/ClaudioCore/TaskDisplay.swift`, right after `forcedText`:
```swift
    /// The tag on a recurring loop run's own task in Tasks.
    public static let loopTagText = "Loop"
```

2. In `ios/Sources/ClaudioCore/InboxTags.swift`:
   - Add `case loop` to `InboxTag.Kind`.
   - In `InboxTags.forTask(_ task: ClaudioTask?, questionCount: Int = 0)`, right after `if task.forced { ... }`:
```swift
        if task.isLoopRun {
            tags.append(InboxTag(
                kind: .loop,
                text: TaskDisplay.loopTagText,
                tone: .gray,
                icon: .symbol("repeat")
            ))
        }
```

3. In `ios/Sources/ClaudioCore/ProjectCards.swift`:
   - In `ProjectCardBuilder.synthesizeProject`, pass `loopId: sorted.compactMap(\.loopId).first` into `Project(...)`:
```swift
        return Project(
            id: id,
            app: app,
            title: resolvedTitle,
            status: status,
            createdAt: createdAt,
            loopId: sorted.compactMap(\.loopId).first
        )
```
   - In `ProjectCardBuilder.build`, inside loop `// 1. Project cluster cards`, skip a loop run's own project once it has finished quietly (all tasks done, no open questions, no open reviews):
```swift
            let clusterReviews = reviewsByProject[pid] ?? []
            let isLoopRunProject = project.loopId != nil || clusterTasks.contains(where: \.isLoopRun)
            let isQuietFinishedLoopProject = isLoopRunProject
                && !clusterTasks.isEmpty
                && clusterTasks.allSatisfy { $0.displayStatus == "done" }
                && clusterQuestions.isEmpty
                && clusterProjectQuestions.isEmpty
                && clusterReviews.isEmpty
            if isQuietFinishedLoopProject { continue }
```

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'InboxTagsTests|ProjectCardsTests'
```
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/TaskDisplay.swift ios/Sources/ClaudioCore/InboxTags.swift ios/Sources/ClaudioCore/ProjectCards.swift ios/Tests/ClaudioCoreTests/InboxTagsTests.swift ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift
git commit -m "feat(ios): add Loop tag in Tasks and omit quiet finished loop-run projects from Cards"
```

---

### Task 5: iPhone Fifth Tab (`AppTab.loops`) & Mac Sidebar Row with `⌘6` (`SidebarItem.loops`)

**Files:**
- Modify: `ios/Sources/ClaudioCore/InboxGrouping.swift:500-520`
- Modify: `ios/Sources/ClaudioCore/MacNavigation.swift:1-135`
- Modify: `ios/Sources/ClaudioCore/Palette.swift:1-46`
- Modify: `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift:62-105`
- Modify: `ios/Tests/ClaudioCoreTests/MacNavigationTests.swift:5-50`, `ios/Tests/ClaudioCoreTests/MacNavigationTests.swift:120-145`
- Modify: `ios/Tests/ClaudioCoreTests/PaletteTests.swift:65-73`

- [ ] **Step 1: Update and add failing navigation & palette tests**

1. In `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift`:
   - Update `settingsIsNotABottomTab`:
```swift
    @Test func settingsIsNotABottomTab() {
        // Settings opens from the three-dot menu next to the connection icon; New Task is first, Loops is fifth (D11).
        #expect(AppTab.allCases == [.newTask, .cards, .tasks, .apps, .loops])
    }
```
   - Update `tappingNewTaskPresentsTheSheetAndKeepsTheSelectedTab` and `tappingARealTabSelectsItWithoutTheSheet` to include `.loops`:
```swift
    @Test func tappingNewTaskPresentsTheSheetAndKeepsTheSelectedTab() {
        for current in [AppTab.cards, .tasks, .apps, .loops] {
            let result = AppTab.selecting(.newTask, from: current)
            #expect(result.selection == current)
            #expect(result.presentsNewTask)
        }
    }

    @Test func tappingARealTabSelectsItWithoutTheSheet() {
        for tapped in [AppTab.cards, .tasks, .apps, .loops] {
            let result = AppTab.selecting(tapped, from: .tasks)
            #expect(result.selection == tapped)
            #expect(!result.presentsNewTask)
        }
    }
```

2. In `ios/Tests/ClaudioCoreTests/MacNavigationTests.swift`:
   - Update `sidebarFixedRowsComeFirstThenAppsInServerOrder`, `commandDigitsPickTheFixedRows`, `tasksListsHaveAListColumnWhileCardsQueueAndAppsUseWideColumn`, and add a loop selection test:
```swift
@Test func sidebarFixedRowsComeFirstThenAppsInServerOrder() {
    let apps = ["claudio", "lumen-notes"]
    #expect(SidebarItem.rows(apps: apps) == [.inbox, .queued, .completed, .cards, .queue, .loops, .app("claudio"), .app("lumen-notes")])
}

@Test func commandDigitsPickTheFixedRows() {
    #expect(SidebarItem.forShortcut(1) == .inbox)
    #expect(SidebarItem.forShortcut(2) == .queued)
    #expect(SidebarItem.forShortcut(3) == .completed)
    #expect(SidebarItem.forShortcut(4) == .cards)
    #expect(SidebarItem.forShortcut(5) == .queue)
    #expect(SidebarItem.forShortcut(6) == .loops)
    #expect(SidebarItem.forShortcut(7) == nil)
    #expect(SidebarItem.forShortcut(0) == nil)
}

@Test func tasksListsAndLoopsHaveAListColumnWhileCardsQueueAndAppsUseWideColumn() {
    #expect(SidebarItem.inbox.hasListColumn)
    #expect(SidebarItem.queued.hasListColumn)
    #expect(SidebarItem.completed.hasListColumn)
    #expect(SidebarItem.loops.hasListColumn)
    #expect(SidebarItem.cards.hasListColumn == false)
    #expect(SidebarItem.queue.hasListColumn == false)
    #expect(SidebarItem.app("claudio").hasListColumn == false)
}

@Test func openingAndDeletingALoopUpdatesLoopSelection() {
    var w = MacWindowState()
    w.openLoop("app-updates")
    #expect(w.sidebar == .loops)
    #expect(w.loopSelection == "app-updates")
    w.loopDeleted("other")
    #expect(w.loopSelection == "app-updates")
    w.loopDeleted("app-updates")
    #expect(w.loopSelection == nil)
}
```

3. In `ios/Tests/ClaudioCoreTests/PaletteTests.swift`, update `cardsAndQueueCommandsCarryUpdatedShortcuts`:
```swift
@Test func cardsQueueAndLoopsCommandsCarryUpdatedShortcuts() {
    #expect(PaletteCommand.cards.shortcut == "⌘4")
    #expect(PaletteCommand.queue.shortcut == "⌘5")
    #expect(PaletteCommand.loops.shortcut == "⌘6")
    let groups = Palette.groups(query: "loops", input: PaletteInput())
    #expect(groups.first?.items.first?.target == .command(.loops))
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'PushPayloadTests|MacNavigationTests|PaletteTests'
```
Expected: FAIL to compile (`type 'AppTab' has no member 'loops'`, `type 'SidebarItem' has no member 'loops'`, `type 'PaletteCommand' has no member 'loops'`).

- [ ] **Step 3: Implement `AppTab.loops`, `SidebarItem.loops`, `MacWindowState.loopSelection`, and `PaletteCommand.loops`**

1. In `ios/Sources/ClaudioCore/InboxGrouping.swift`:
```swift
public enum AppTab: Hashable, Sendable, CaseIterable {
    case newTask, cards, tasks, apps, loops
```

2. In `ios/Sources/ClaudioCore/MacNavigation.swift`:
   - Add `case loops` right after `case queue` in `SidebarItem`:
     - `id`: `case .loops: "loops"`
     - `fixed`: `TasksSubtab.allCases.map { SidebarItem($0) } + [.cards, .queue, .loops]`
     - `hasListColumn`: `case .inbox, .queued, .completed, .loops: true`
   - On `MacWindowState`:
     - Add `public var loopSelection: String?`
     - Add:
```swift
    public mutating func openLoop(_ slug: String) {
        sidebar = .loops
        loopSelection = slug
    }

    public mutating func loopDeleted(_ slug: String) {
        if loopSelection == slug { loopSelection = nil }
    }
```

3. In `ios/Sources/ClaudioCore/Palette.swift`:
   - Add `case loops` right after `case queue` in `PaletteCommand`:
     - `title`: `case .loops: "Open Loops"`
     - `keywords`: `case .loops: "recurring schedule event"`
     - `shortcut`: `case .loops: "⌘6"`

- [ ] **Step 4: Run tests to verify they pass**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'PushPayloadTests|MacNavigationTests|PaletteTests'
```
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/InboxGrouping.swift ios/Sources/ClaudioCore/MacNavigation.swift ios/Sources/ClaudioCore/Palette.swift ios/Tests/ClaudioCoreTests/PushPayloadTests.swift ios/Tests/ClaudioCoreTests/MacNavigationTests.swift ios/Tests/ClaudioCoreTests/PaletteTests.swift
git commit -m "feat(ios): add AppTab.loops, SidebarItem.loops (Cmd+6), and PaletteCommand.loops"
```

---

### Task 6: `APIClient` & `InboxStore` Loops Networking and Live WebSocket Sync

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift:1-20`, `ios/Sources/Claudio/APIClient.swift:410-440`
- Modify: `ios/Sources/Claudio/InboxStore.swift:70-185`, `ios/Sources/Claudio/InboxStore.swift:690-795`, `ios/Sources/Claudio/InboxStore.swift:840-925`, `ios/Sources/Claudio/InboxStore.swift:1450-1540`

- [ ] **Step 1: Add `RunLoopResult` and `/api/loops*` methods to `ios/Sources/Claudio/APIClient.swift`**

In `ios/Sources/Claudio/APIClient.swift`:
1. Near `AnswerResult` at the top of the file, add:
```swift
enum RunLoopResult: Sendable {
    case started(RunLoopResponse)
    /// Another run of this loop is already open (HTTP 409).
    case alreadyOpen(LoopOpenConflict)
}
```
2. Add the loop methods inside `APIClient` (before `getOptional`):
```swift
    /// Active recurring loops, oldest first; nil when an older server answers 404.
    func loops() async throws -> [ClaudioLoop]? {
        try await getOptional([ClaudioLoop].self, APIRoutes.loops(baseURL))
    }

    /// One loop with its recent runs (newest first).
    func loop(slug: String, limit: Int? = nil) async throws -> LoopDetail {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.loop(baseURL, slug: slug, limit: limit))
        try check(response, data)
        return try JSON.decoder.decode(LoopDetail.self, from: data)
    }

    func createLoop(_ body: CreateLoopRequest) async throws -> ClaudioLoop {
        var req = URLRequest(url: APIRoutes.loops(baseURL))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        try check(response, data)
        return try JSON.decoder.decode(ClaudioLoop.self, from: data)
    }

    func updateLoop(slug: String, _ body: UpdateLoopRequest) async throws -> ClaudioLoop {
        var req = URLRequest(url: APIRoutes.loop(baseURL, slug: slug))
        req.httpMethod = "PATCH"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        try check(response, data)
        return try JSON.decoder.decode(ClaudioLoop.self, from: data)
    }

    func deleteLoop(slug: String) async throws {
        var req = URLRequest(url: APIRoutes.loop(baseURL, slug: slug))
        req.httpMethod = "DELETE"
        let (data, response) = try await send(req)
        try check(response, data)
    }

    func runLoop(slug: String, _ body: RunLoopRequest = RunLoopRequest()) async throws -> RunLoopResult {
        var req = URLRequest(url: APIRoutes.runLoop(baseURL, slug: slug))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        if (response as? HTTPURLResponse)?.statusCode == 409,
           let conflict = try? JSON.decoder.decode(LoopOpenConflict.self, from: data) {
            return .alreadyOpen(conflict)
        }
        try check(response, data)
        return .started(try JSON.decoder.decode(RunLoopResponse.self, from: data))
    }

    func createLoopTaskAnyway(slug: String, id: Int64) async throws -> AddLoopTaskResponse {
        var req = URLRequest(url: APIRoutes.createLoopTaskAnyway(baseURL, slug: slug, id: id))
        req.httpMethod = "POST"
        let (data, response) = try await send(req)
        try check(response, data)
        return try JSON.decoder.decode(AddLoopTaskResponse.self, from: data)
    }
```

- [ ] **Step 2: Add live loops state, WebSocket handling, refresh, and mutations to `ios/Sources/Claudio/InboxStore.swift`**

In `ios/Sources/Claudio/InboxStore.swift`:
1. Add observed & internal properties alongside `projects`:
```swift
    /// Active recurring loops, oldest first, kept current by `loop.updated` / `loop.deleted`.
    var loops: [ClaudioLoop] = []
    /// True once `GET /api/loops` answered 404 on the current server; cleared on reconnect/switch.
    private(set) var loopsUnsupported = false
    /// Counts `loop.updated` events per slug so an open `LoopDetailView` reloads its runs live.
    private(set) var loopUpdates: [String: Int] = [:]
```
And alongside the `@ObservationIgnored` orders:
```swift
    @ObservationIgnored private var loopsOrder = FetchOrder()
    @ObservationIgnored private var loopsChangesDuringFetch = ChangesDuringFetch<(loop: ClaudioLoop, deleted: Bool)>()
```
2. In `forgetTasks()` (when switching servers), clear loop state:
```swift
        loops = []
        loopsUnsupported = false
        loopUpdates = [:]
        loopsOrder = FetchOrder()
        loopsChangesDuringFetch = ChangesDuringFetch()
```
3. Add a private `LoopsFetch` helper (mirroring `ProjectsFetch`):
```swift
    private enum LoopsFetch: Sendable {
        case loaded([ClaudioLoop])
        case unsupported
        case failed
    }

    nonisolated private static func fetchLoops(using c: APIClient) async -> LoopsFetch {
        do {
            if let list = try await c.loops() {
                return .loaded(list)
            }
            return .unsupported
        } catch {
            return .failed
        }
    }

    private func applyLoopsFetch(
        _ result: LoopsFetch,
        orderToken: Int,
        missed: [(loop: ClaudioLoop, deleted: Bool)]
    ) -> Bool {
        switch result {
        case .loaded(let list):
            guard loopsOrder.accept(orderToken) else { return true }
            loopsUnsupported = false
            var merged = list
            for change in missed {
                merged = LoopsListState.applying(change.loop, deleted: change.deleted, to: merged)
            }
            if loops != merged { loops = merged }
            return true
        case .unsupported:
            guard loopsOrder.accept(orderToken) else { return true }
            loopsUnsupported = true
            loops = []
            return true
        case .failed:
            loopsOrder.fail(orderToken)
            return false
        }
    }
```
4. In `refresh()`, fetch loops in parallel alongside `fetchedProjects` / `fetchedReviews` / `fetchedBell`:
   - Before the `async let` lines:
```swift
        let loopsFetch = loopsOrder.begin()
        let loopsChangeToken = loopsChangesDuringFetch.begin()
        var loopsEnded = false
```
   - In the `defer` block of `refresh()`, also end `loopsChangesDuringFetch` on early throw/cancel:
```swift
            if !loopsEnded {
                _ = loopsChangesDuringFetch.end(loopsChangeToken)
            }
```
   - Add `async let fetchedLoops = Self.fetchLoops(using: client)` and await it alongside the other optional fetches:
```swift
        let (taskList, projectsResult, reviewList, bellResult, loopsResult) =
            await (fetchedTasks, fetchedProjects, fetchedReviews, fetchedBell, fetchedLoops)
```
   - Right after `guard server == serverURL`:
```swift
        loopsEnded = true
        let missedLoops = loopsChangesDuringFetch.end(loopsChangeToken)
        if !applyLoopsFetch(loopsResult, orderToken: loopsFetch, missed: missedLoops) {
            scheduleAppSync()
        }
```
   - In `syncApps()`, retry loops whenever `loopsOrder.needsRetry`:
```swift
        let retryLoops = loopsOrder.needsRetry
            ? (order: loopsOrder.begin(), changes: loopsChangesDuringFetch.begin()) : nil
        async let refreshedLoops: LoopsFetch? = retryLoops == nil ? nil : Self.fetchLoops(using: c)
```
     Await `let loopsRetryResult = await refreshedLoops` and `let missedRetryLoops = retryLoops.map { loopsChangesDuringFetch.end($0.changes) } ?? []`, then after `guard !Task.isCancelled, server == serverURL`:
```swift
        let gotLoops: Bool
        if let retryLoops, let loopsRetryResult {
            gotLoops = applyLoopsFetch(loopsRetryResult, orderToken: retryLoops.order, missed: missedRetryLoops)
        } else {
            gotLoops = !loopsOrder.needsRetry
        }
```
     Include `&& gotLoops` in `syncApps()`'s return expression.
5. In `apply(_ event: ServerEvent)`:
```swift
        if let loop = event.loop {
            let deleted = LoopsListState.isDeletion(event)
            loopsChangesDuringFetch.record((loop: loop, deleted: deleted))
            loops = LoopsListState.applying(loop, deleted: deleted, to: loops)
            if !deleted {
                loopUpdates[loop.slug, default: 0] += 1
            }
        }
```
   And if `let t = event.task, let slug = t.loopSlug, !slug.isEmpty`, bump `loopUpdates[slug, default: 0] += 1` so an open `LoopDetailView` refreshes immediately when its run task transitions!
6. Add public loop store methods on `InboxStore`:
```swift
    func loop(slug: String) -> ClaudioLoop? {
        loops.first { $0.slug == slug }
    }

    /// Pull-to-refresh or explicit reload of `GET /api/loops`.
    func reloadLoops() async {
        let server = serverURL
        let orderToken = loopsOrder.begin()
        let changeToken = loopsChangesDuringFetch.begin()
        let result = await Self.fetchLoops(using: client)
        let missed = loopsChangesDuringFetch.end(changeToken)
        guard server == serverURL else { return }
        _ = applyLoopsFetch(result, orderToken: orderToken, missed: missed)
    }

    func loadLoopDetail(slug: String, limit: Int? = nil) async throws -> LoopDetail {
        let detail = try await client.loop(slug: slug, limit: limit)
        if !detail.loop.isDeleted {
            loops = LoopsListState.applying(detail.loop, deleted: false, to: loops)
        }
        return detail
    }

    @discardableResult
    func createLoop(_ request: CreateLoopRequest) async throws -> ClaudioLoop {
        let created = try await client.createLoop(request)
        loops = LoopsListState.applying(created, deleted: false, to: loops)
        return created
    }

    @discardableResult
    func updateLoop(slug: String, _ request: UpdateLoopRequest) async throws -> ClaudioLoop {
        let updated = try await client.updateLoop(slug: slug, request)
        loops = LoopsListState.applying(updated, deleted: false, to: loops)
        loopUpdates[slug, default: 0] += 1
        return updated
    }

    func toggleLoopEnabled(_ loop: ClaudioLoop, enabled: Bool) async throws {
        _ = try await updateLoop(slug: loop.slug, UpdateLoopRequest(enabled: enabled))
    }

    func deleteLoop(slug: String) async throws {
        let existing = loop(slug: slug)
        try await client.deleteLoop(slug: slug)
        if let existing {
            loops = LoopsListState.applying(existing, deleted: true, to: loops)
        } else {
            loops.removeAll { $0.slug == slug }
        }
    }

    func runLoopNow(slug: String, request: RunLoopRequest = RunLoopRequest()) async throws -> RunLoopResult {
        let result = try await client.runLoop(slug: slug, request)
        loopUpdates[slug, default: 0] += 1
        scheduleAppSync()
        return result
    }

    func createLoopTaskAnyway(slug: String, skippedID: Int64) async throws -> AddLoopTaskResponse {
        let response = try await client.createLoopTaskAnyway(slug: slug, id: skippedID)
        loopUpdates[slug, default: 0] += 1
        scheduleAppSync()
        return response
    }
```

- [ ] **Step 3: Check macOS Swift compilation and core tests**

Run:
```bash
scripts/check-macos-build
```
Expected: exit 0 (clean compile of `Claudio` target against macOS SDK).

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/InboxStore.swift
git commit -m "feat(ios): wire /api/loops client methods and live loop.updated/loop.deleted store sync"
```

---

### Task 7: Loops List, Detail, Run Now, and Edit Views (with Microphone)

**Files:**
- Modify: `ios/Sources/Claudio/AppDropdown.swift:20-30`
- Create: `ios/Sources/Claudio/Loops/LoopTagView.swift`
- Create: `ios/Sources/Claudio/Loops/LoopsListView.swift`
- Create: `ios/Sources/Claudio/Loops/LoopDetailView.swift`
- Create: `ios/Sources/Claudio/Loops/LoopEditView.swift`
- Create: `ios/Sources/Claudio/Loops/RunLoopNowSheet.swift`
- Modify: `ios/dictation-allowlist.txt`

- [ ] **Step 1: Update `AppDropdown.swift` placeholder when `offersAutomatic == false`**

In `ios/Sources/Claudio/AppDropdown.swift`, line 23, change:
```swift
                Text(selected ?? "Automatic").lineLimit(1)
```
to:
```swift
                Text(selected ?? (offersAutomatic ? "Automatic" : "Choose app")).lineLimit(1)
```

- [ ] **Step 2: Create `ios/Sources/Claudio/Loops/LoopTagView.swift`**

Create `ios/Sources/Claudio/Loops/LoopTagView.swift`:

```swift
import ClaudioCore
import SwiftUI

/// "Loop" pill shown on a loop run's own task in Queued, Completed, and Task Details.
/// Nothing for tasks that are not loop runs.
struct LoopTag: View {
    var task: ClaudioTask

    var body: some View {
        if task.isLoopRun {
            Label(TaskDisplay.loopTagText, systemImage: "repeat")
                .labelStyle(.rowTag)
                .font(.caption2.weight(.semibold))
                .foregroundStyle(.secondary)
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(.secondary.opacity(0.14), in: Capsule())
                .lineLimit(1)
                .fixedSize()
                .accessibilityLabel("Recurring loop run")
        }
    }
}

/// Outlined pill matching the Loops list and run detail mockups.
struct LoopBadgeView: View {
    var badge: LoopBadge

    var body: some View {
        Text(badge.text)
            .font(.caption)
            .foregroundStyle(foregroundColor)
            .lineLimit(1)
            .padding(.horizontal, 7)
            .padding(.vertical, 3)
            .overlay {
                RoundedRectangle(cornerRadius: 5, style: .continuous)
                    .strokeBorder(Color.secondary.opacity(0.35), lineWidth: 1)
            }
    }

    private var foregroundColor: Color {
        switch badge.tone {
        case .gray: .secondary
        case .blue: .blue
        case .indigo: .indigo
        case .teal: .teal
        case .green: .green
        case .orange: .orange
        case .red: .red
        }
    }
}
```

- [ ] **Step 3: Create `ios/Sources/Claudio/Loops/LoopsListView.swift`**

Create `ios/Sources/Claudio/Loops/LoopsListView.swift`:

```swift
import ClaudioCore
import SwiftUI

/// The Loops list screen: shared between the iPhone fifth tab and the Mac sidebar's list column.
struct LoopsListView: View {
    /// Set on Mac (drives the detail column); nil on iPhone (rows push onto the Loops stack).
    var selection: Binding<String?>? = nil
    @Environment(InboxStore.self) private var store
    @State private var showingNewLoop = false
    @State private var togglingSlugs: Set<String> = []

    var body: some View {
        SelectableList(selection: selection) {
            ForEach(store.loops) { loop in
                rowLink(for: loop)
            }
        }
        .overlay { emptyOrUnsupportedState }
        .navigationTitle("Loops")
        .refreshable { await store.reloadLoops() }
        #if os(iOS)
        .statusToolbar {
            Button("New Loop", systemImage: "plus") { showingNewLoop = true }
                .disabled(store.loopsUnsupported)
        }
        #else
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button("New Loop", systemImage: "plus") { showingNewLoop = true }
                    .disabled(store.loopsUnsupported)
            }
        }
        #endif
        .sheet(isPresented: $showingNewLoop) {
            LoopEditView(mode: .create) { created in
                if let selection {
                    selection.wrappedValue = created.slug
                }
            }
            .environment(store)
        }
    }

    @ViewBuilder
    private func rowLink(for loop: ClaudioLoop) -> some View {
        if selection != nil {
            NavigationLink(value: loop.slug) {
                rowContent(for: loop)
            }
        } else {
            NavigationLink(value: LoopsRoute.loop(loop.slug)) {
                rowContent(for: loop)
            }
        }
    }

    private func rowContent(for loop: ClaudioLoop) -> some View {
        let badges = LoopDisplay.listBadges(for: loop)
        return VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .center, spacing: 12) {
                Text(loop.name)
                    .font(.headline)
                    .lineLimit(2)
                Spacer(minLength: 4)
                Toggle(isOn: enabledBinding(for: loop)) {
                    Text("Enable \(loop.name)")
                }
                .labelsHidden()
                .toggleStyle(.switch)
                .disabled(togglingSlugs.contains(loop.slug))
                .accessibilityLabel("Enable \(loop.name)")
            }
            Text(LoopDisplay.listSubtitle(for: loop))
                .font(.subheadline)
                .foregroundStyle(.secondary)
            Text(LoopDisplay.lastRunLine(for: loop))
                .font(.subheadline)
                .foregroundStyle(.secondary)
            if !badges.isEmpty {
                PillFlowLayout(spacing: 6) {
                    ForEach(badges) { badge in
                        LoopBadgeView(badge: badge)
                    }
                }
                .padding(.top, 2)
            }
        }
        .padding(.vertical, 3)
    }

    @ViewBuilder
    private var emptyOrUnsupportedState: some View {
        if store.loopsUnsupported {
            ContentUnavailableView(
                "Loops unavailable",
                systemImage: "repeat",
                description: Text("Update claudio-server to use recurring loops.")
            )
        } else if store.loops.isEmpty {
            ContentUnavailableView(
                "No loops yet",
                systemImage: "repeat",
                description: Text("Create a scheduled or event-driven loop with +.")
            )
        }
    }

    private func enabledBinding(for loop: ClaudioLoop) -> Binding<Bool> {
        Binding(
            get: { loop.enabled },
            set: { newValue in
                guard newValue != loop.enabled, togglingSlugs.insert(loop.slug).inserted else { return }
                Task {
                    defer { togglingSlugs.remove(loop.slug) }
                    do {
                        try await store.toggleLoopEnabled(loop, enabled: newValue)
                    } catch {
                        store.notice = "Couldn't update \(loop.name): \(error.localizedDescription)"
                    }
                }
            }
        )
    }
}
```

- [ ] **Step 4: Create `ios/Sources/Claudio/Loops/RunLoopNowSheet.swift`**

Create `ios/Sources/Claudio/Loops/RunLoopNowSheet.swift`:

```swift
import ClaudioCore
import SwiftUI

/// Asks for each `{{placeholder}}` in a loop's prompt before calling `POST /api/loops/{slug}/run`.
struct RunLoopNowSheet: View {
    var loop: ClaudioLoop
    var onRun: (RunLoopRequest) async throws -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var values: [String: String] = [:]
    @State private var submitting = false
    @State private var errorMessage: String?

    private var placeholders: [String] { loop.placeholders }

    private var validationErrors: [String: String] {
        RunNowForm.validate(prompt: loop.prompt, values: values)
    }

    private var canRun: Bool {
        !submitting && validationErrors.isEmpty
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    ForEach(placeholders, id: \.self) { name in
                        VStack(alignment: .leading, spacing: 4) {
                            Text(name)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            TextField("Enter \(name)", text: binding(for: name))
                                .autocorrectionDisabled()
                                #if os(iOS)
                                .textInputAutocapitalization(.never)
                                #endif
                                .dictation(binding(for: name))
                            if let fieldError = validationErrors[name], !(values[name] ?? "").isEmpty {
                                Text(fieldError)
                                    .font(.caption)
                                    .foregroundStyle(.red)
                            }
                        }
                    }
                } header: {
                    Text("Variables")
                } footer: {
                    Text("Single-line values, up to \(LoopPlaceholders.maxVarLength) characters each.")
                }

                if let errorMessage {
                    Section {
                        Text(errorMessage)
                            .font(.callout)
                            .foregroundStyle(.red)
                    }
                }
            }
            #if os(macOS)
            .formStyle(.grouped)
            .frame(minWidth: 380, minHeight: 240)
            #endif
            .navigationTitle("Run \(loop.name)")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                        .disabled(submitting)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(submitting ? "Running…" : "Run now") {
                        Task { await submit() }
                    }
                    .disabled(!canRun)
                }
            }
            .dictationSubmit(
                label: "Run now",
                canSend: { canRun },
                isSending: { submitting },
                send: { Task { await submit() } }
            )
        }
    }

    private func binding(for name: String) -> Binding<String> {
        Binding(
            get: { values[name] ?? "" },
            set: { values[name] = $0 }
        )
    }

    private func submit() async {
        guard canRun else { return }
        submitting = true
        errorMessage = nil
        defer { submitting = false }
        let request = RunNowForm.makeRequest(placeholders: placeholders, values: values)
        do {
            try await onRun(request)
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
```

- [ ] **Step 5: Create `ios/Sources/Claudio/Loops/LoopEditView.swift` and update `ios/dictation-allowlist.txt`**

Create `ios/Sources/Claudio/Loops/LoopEditView.swift`:

```swift
import ClaudioCore
import SwiftUI

/// Create or edit a recurring loop. Action prompt and Name both carry the dictation microphone.
struct LoopEditView: View {
    enum Mode {
        case create
        case edit(ClaudioLoop)

        var existingLoop: ClaudioLoop? {
            if case .edit(let loop) = self { return loop }
            return nil
        }

        var isNew: Bool { existingLoop == nil }
    }

    var mode: Mode
    var onSaved: (ClaudioLoop) -> Void = { _ in }
    var onDeleted: () -> Void = {}

    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var form: LoopFormState
    @State private var appFolders: [String] = []
    @State private var appDropdownOpen = false
    @State private var dictatingName = false
    @State private var dictatingPrompt = false
    @State private var saving = false
    @State private var deleting = false
    @State private var confirmingDelete = false
    @State private var saveError: String?

    init(
        mode: Mode,
        onSaved: @escaping (ClaudioLoop) -> Void = { _ in },
        onDeleted: @escaping () -> Void = {}
    ) {
        self.mode = mode
        self.onSaved = onSaved
        self.onDeleted = onDeleted
        if let existing = mode.existingLoop {
            _form = State(initialValue: LoopFormState(loop: existing))
        } else {
            _form = State(initialValue: LoopFormState())
        }
    }

    private var validationErrors: [LoopFormError] {
        LoopFormValidation.validate(form, isNew: mode.isNew)
    }

    private var canSave: Bool {
        !saving && !deleting && !dictatingName && !dictatingPrompt && validationErrors.isEmpty
    }

    private var available: AvailableModels? {
        store.savedAvailableModels.value
    }

    var body: some View {
        NavigationStack {
            Form {
                nameSection
                triggerSection
                promptSection
                runSection
                if let saveError {
                    Section {
                        Text(saveError)
                            .font(.callout)
                            .foregroundStyle(.red)
                    }
                }
                if let existing = mode.existingLoop {
                    Section {
                        Button("Delete Loop", role: .destructive) {
                            confirmingDelete = true
                        }
                        .disabled(saving || deleting)
                    }
                    .confirmationDialog(
                        "Delete “\(existing.name)”?",
                        isPresented: $confirmingDelete,
                        titleVisibility: .visible
                    ) {
                        Button("Delete", role: .destructive) {
                            Task { await performDelete(existing) }
                        }
                    } message: {
                        Text("Removes the loop and its history from Loops. Tasks it already created stay in Tasks.")
                    }
                }
            }
            #if os(macOS)
            .formStyle(.grouped)
            .frame(minWidth: 460, minHeight: 540)
            #endif
            .navigationTitle(mode.isNew ? "New loop" : "Edit loop")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                        .disabled(saving || deleting)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(saving ? "Saving…" : "Save") {
                        Task { await save() }
                    }
                    .disabled(!canSave)
                }
            }
            .dictationSubmit(
                label: "Save",
                canSend: { canSave },
                isSending: { saving },
                send: { Task { await save() } }
            )
            .task(id: store.serverURL) {
                if appFolders.isEmpty { appFolders = store.cachedAppFolders }
                async let folders = store.appFolders()
                async let models: AvailableModels? = try? store.availableModels()
                let (loadedFolders, _) = await (folders, models)
                if !Task.isCancelled {
                    appFolders = loadedFolders
                    if mode.isNew, form.app.isEmpty, let first = loadedFolders.first ?? store.apps.first?.app {
                        form.app = first
                    }
                }
            }
        }
    }

    private var nameSection: some View {
        Section("Name") {
            TextField("Loop name", text: $form.name)
                .dictation($form.name, isRecording: $dictatingName)
            if mode.isNew, !form.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                if validationErrors.contains(.invalidSlug) {
                    Text(LoopFormError.invalidSlug.errorDescription ?? "")
                        .font(.caption)
                        .foregroundStyle(.red)
                }
            }
        }
    }

    private var triggerSection: some View {
        Section {
            Picker("Type", selection: $form.trigger) {
                ForEach(LoopTrigger.allCases, id: \.self) { kind in
                    Text(kind.title).tag(kind)
                }
            }
            switch form.trigger {
            case .schedule:
                Picker("Repeat", selection: $form.scheduleKind) {
                    ForEach(LoopScheduleKind.allCases, id: \.self) { kind in
                        Text(kind.title).tag(kind)
                    }
                }
                if form.scheduleKind == .weekly {
                    weekdayPicker
                    if validationErrors.contains(.emptyWeekdays) {
                        Text(LoopFormError.emptyWeekdays.errorDescription ?? "")
                            .font(.caption)
                            .foregroundStyle(.red)
                    }
                } else if form.scheduleKind == .monthly {
                    Picker("Day of month", selection: $form.dayOfMonth) {
                        ForEach(1...31, id: \.self) { day in
                            Text("Day \(day)").tag(day)
                        }
                    }
                }
                DatePicker("Time", selection: timeBinding, displayedComponents: .hourAndMinute)
            case .event:
                let displaySlug = mode.existingLoop?.slug ?? form.slugPreview
                LabeledContent("Slug") {
                    HStack(spacing: 6) {
                        Text(displaySlug.isEmpty ? "—" : displaySlug)
                            .font(.body.monospaced())
                            .foregroundStyle(.secondary)
                        if !displaySlug.isEmpty {
                            CopyButton(text: displaySlug, compact: true, name: "slug")
                        }
                    }
                }
                LabeledContent("Placeholders") {
                    if form.placeholders.isEmpty {
                        Text("None")
                            .foregroundStyle(.secondary)
                    } else {
                        Text(form.placeholders.map { "{{\($0)}}" }.joined(separator: ", "))
                            .font(.callout.monospaced())
                            .foregroundStyle(.secondary)
                    }
                }
            }
        } header: {
            Text("Trigger")
        } footer: {
            switch form.trigger {
            case .schedule:
                if form.scheduleKind == .monthly {
                    Text("Months with fewer days use their last day. Times use the server's time zone.")
                } else {
                    Text("Times use the server's time zone.")
                }
            case .event:
                Text("Event senders post to /api/loops/\(mode.existingLoop?.slug ?? (form.slugPreview.isEmpty ? "<slug>" : form.slugPreview))/events. Use {{name}} in the prompt for event variables.")
            }
        }
    }

    private var weekdayPicker: some View {
        let labels = [(0, "Sun"), (1, "Mon"), (2, "Tue"), (3, "Wed"), (4, "Thu"), (5, "Fri"), (6, "Sat")]
        return HStack(spacing: 6) {
            ForEach(labels, id: \.0) { day, title in
                let selected = form.weekdays.contains(day)
                Button {
                    if selected {
                        form.weekdays.remove(day)
                    } else {
                        form.weekdays.insert(day)
                    }
                } label: {
                    Text(title)
                        .font(.caption.weight(.medium))
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 6)
                        .background(selected ? Color.accentColor : Color.secondary.opacity(0.14), in: RoundedRectangle(cornerRadius: 6))
                        .foregroundStyle(selected ? .white : .primary)
                }
                .buttonStyle(.plain)
            }
        }
        .padding(.vertical, 2)
    }

    private var promptSection: some View {
        Section("Action prompt") {
            TextEditor(text: $form.prompt)
                .frame(minHeight: 160, maxHeight: 320)
                .accessibilityLabel("Action prompt")
                .dictation($form.prompt, isRecording: $dictatingPrompt)
        }
    }

    private var runSection: some View {
        Section {
            LabeledContent("App") {
                AppDropdown(
                    apps: appFolders,
                    selected: form.app.isEmpty ? nil : form.app,
                    offersAutomatic: false,
                    isOpen: $appDropdownOpen
                ) { picked in
                    if let picked { form.app = picked }
                }
                .buttonStyle(.borderless)
            }
            modelField("Model", text: $form.model)
            modelField("Model of created tasks", text: $form.taskModel)
        } header: {
            Text("Run")
        } footer: {
            Text("Leave a model on Default to keep today's agent and model settings. Setting a model always runs on Claude.")
        }
    }

    @ViewBuilder
    private func modelField(_ label: String, text: Binding<String>) -> some View {
        let claudeModels = available?.claude ?? []
        let claudeLabels = available?.claudeLabels ?? [:]
        if claudeModels.isEmpty {
            LabeledContent(label) {
                TextField("Default", text: text)
                    .multilineTextAlignment(.trailing)
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    #endif
            }
        } else {
            let options = ModelPicker.modelOptions(available: claudeModels, labels: claudeLabels, current: text.wrappedValue)
            Picker(label, selection: text) {
                ForEach(options) { option in
                    Text(option.value.isEmpty ? "Default" : option.label).tag(option.value)
                }
            }
        }
    }

    private var timeBinding: Binding<Date> {
        Binding(
            get: {
                var comps = Calendar.current.dateComponents([.year, .month, .day], from: .now)
                comps.hour = form.hour
                comps.minute = form.minute
                return Calendar.current.date(from: comps) ?? .now
            },
            set: { newDate in
                let comps = Calendar.current.dateComponents([.hour, .minute], from: newDate)
                form.hour = comps.hour ?? 9
                form.minute = comps.minute ?? 0
            }
        )
    }

    private func save() async {
        guard canSave else { return }
        saving = true
        saveError = nil
        defer { saving = false }
        do {
            let saved: ClaudioLoop
            if let existing = mode.existingLoop {
                saved = try await store.updateLoop(slug: existing.slug, form.updateRequest())
            } else {
                saved = try await store.createLoop(form.createRequest())
            }
            onSaved(saved)
            dismiss()
        } catch {
            saveError = error.localizedDescription
        }
    }

    private func performDelete(_ existing: ClaudioLoop) async {
        deleting = true
        saveError = nil
        defer { deleting = false }
        do {
            try await store.deleteLoop(slug: existing.slug)
            onDeleted()
            dismiss()
        } catch {
            saveError = error.localizedDescription
        }
    }
}
```

In `ios/dictation-allowlist.txt`, append:
```text
Claudio/Loops/LoopEditView.swift: TextField("Default", text: text)   # model name
```

- [ ] **Step 6: Create `ios/Sources/Claudio/Loops/LoopDetailView.swift`**

Create `ios/Sources/Claudio/Loops/LoopDetailView.swift`:

```swift
import ClaudioCore
import SwiftUI

/// One loop's settings, Run now control, and run history (newest first). No usage numbers here.
struct LoopDetailView: View {
    var slug: String
    var onOpenTask: (Int64) -> Void
    var onDeleted: () -> Void

    @Environment(InboxStore.self) private var store
    @State private var detail: LoopDetail?
    @State private var loadError: String?
    @State private var loading = false
    @State private var showingEdit = false
    @State private var showingRunSheet = false
    @State private var runningNow = false
    @State private var togglingEnabled = false
    @State private var startingRunIDs: Set<Int64> = []
    @State private var creatingAnywayIDs: Set<Int64> = []

    private struct ReloadKey: Equatable {
        var slug: String
        var updates: Int
        var connected: Bool
        var server: URL
    }

    private var loop: ClaudioLoop? {
        store.loop(slug: slug) ?? detail?.loop
    }

    private var claudeLabels: [String: String] {
        store.savedAvailableModels.value?.claudeLabels ?? [:]
    }

    var body: some View {
        Group {
            if let loop {
                list(for: loop)
            } else if let loadError {
                ContentUnavailableView {
                    Label("Couldn't load loop", systemImage: "exclamationmark.triangle")
                } description: {
                    Text(loadError)
                } actions: {
                    Button("Retry") { Task { await reload() } }
                }
            } else {
                ProgressView()
            }
        }
        .navigationTitle(loop?.name ?? slug)
        #if os(iOS)
        .statusToolbar {
            if loop != nil {
                Button("Edit") { showingEdit = true }
            }
        }
        #else
        .toolbar {
            if loop != nil {
                ToolbarItem(placement: .primaryAction) {
                    Button("Edit") { showingEdit = true }
                }
            }
        }
        #endif
        .task(id: ReloadKey(
            slug: slug,
            updates: store.loopUpdates[slug, default: 0],
            connected: store.connected,
            server: store.serverURL
        )) {
            await reload()
        }
        .onChange(of: store.loops) { _, current in
            if detail != nil, !current.contains(where: { $0.slug == slug }) {
                onDeleted()
            }
        }
        .sheet(isPresented: $showingEdit) {
            if let loop {
                LoopEditView(
                    mode: .edit(loop),
                    onSaved: { _ in Task { await reload() } },
                    onDeleted: { onDeleted() }
                )
                .environment(store)
            }
        }
        .sheet(isPresented: $showingRunSheet) {
            if let loop {
                RunLoopNowSheet(loop: loop) { req in
                    try await performRunNow(loop: loop, request: req)
                }
                .environment(store)
            }
        }
    }

    private func list(for loop: ClaudioLoop) -> some View {
        List {
            settingsSection(for: loop)
            runNowSection(for: loop)
            runsSection(for: loop)
        }
        .refreshable { await reload() }
    }

    private func settingsSection(for loop: ClaudioLoop) -> some View {
        Section {
            Toggle("On", isOn: enabledBinding(for: loop))
                .disabled(togglingEnabled)
            LabeledContent("Trigger", value: LoopDisplay.triggerSummary(for: loop))
            if loop.trigger == .event {
                LabeledContent("Slug") {
                    HStack(spacing: 6) {
                        Text(loop.slug)
                            .font(.body.monospaced())
                            .foregroundStyle(.secondary)
                        CopyButton(text: loop.slug, compact: true, name: "slug")
                    }
                }
                if !loop.placeholders.isEmpty {
                    LabeledContent("Placeholders", value: loop.placeholders.map { "{{\($0)}}" }.joined(separator: ", "))
                }
            }
            LabeledContent("Runs in", value: loop.app)
            LabeledContent("Model", value: LoopDisplay.modelLabel(loop.model, availableLabels: claudeLabels))
            if !loop.taskModel.isEmpty {
                LabeledContent("Model of created tasks", value: LoopDisplay.modelLabel(loop.taskModel, availableLabels: claudeLabels))
            }
            if loop.trigger == .schedule {
                LabeledContent("Next run", value: LoopDisplay.nextRunDetailLabel(for: loop))
            }
        }
    }

    private func runNowSection(for loop: ClaudioLoop) -> some View {
        Section {
            let openRun = loop.openRun
            Button {
                if loop.placeholders.isEmpty {
                    Task {
                        do {
                            try await performRunNow(loop: loop, request: RunLoopRequest())
                        } catch {
                            store.notice = error.localizedDescription
                        }
                    }
                } else {
                    showingRunSheet = true
                }
            } label: {
                HStack {
                    Spacer()
                    if runningNow {
                        ProgressView().controlSize(.small)
                    } else {
                        Text("Run now").fontWeight(.semibold)
                    }
                    Spacer()
                }
                .padding(.vertical, 4)
            }
            .buttonStyle(.borderedProminent)
            .disabled(openRun != nil || runningNow)
            .listRowInsets(EdgeInsets(top: 6, leading: 16, bottom: 6, trailing: 16))
            .listRowBackground(Color.clear)

            if let openRun, let openTaskID = openRun.taskId {
                Button {
                    onOpenTask(openTaskID)
                } label: {
                    HStack {
                        Label("A run is open now — open task #\(openTaskID)", systemImage: "arrow.up.right.square")
                            .font(.subheadline)
                        Spacer()
                        Image(systemName: "chevron.right")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    private func runsSection(for loop: ClaudioLoop) -> some View {
        let runs = detail?.runs ?? []
        return Section("Runs") {
            if runs.isEmpty {
                Text(loading ? "Loading runs…" : "No runs yet")
                    .foregroundStyle(.secondary)
            } else {
                ForEach(runs) { run in
                    runRow(run, loop: loop)
                }
            }
        }
    }

    private func runRow(_ run: LoopRun, loop: ClaudioLoop) -> some View {
        let statusPill = LoopDisplay.runStatusPill(run)
        return VStack(alignment: .leading, spacing: 6) {
            // Tapping the run header/summary opens the run's own task when one exists.
            Group {
                if let taskID = run.taskId {
                    Button {
                        onOpenTask(taskID)
                    } label: {
                        runHeaderContent(run, showsChevron: true)
                    }
                    .buttonStyle(.plain)
                } else {
                    runHeaderContent(run, showsChevron: false)
                }
            }

            if !run.tasks.isEmpty || statusPill != nil {
                PillFlowLayout(spacing: 6) {
                    ForEach(run.tasks) { runTask in
                        Button {
                            onOpenTask(runTask.taskId)
                        } label: {
                            LoopBadgeView(badge: LoopDisplay.taskPill(runTask))
                        }
                        .buttonStyle(.plain)
                    }
                    if let statusPill {
                        LoopBadgeView(badge: statusPill)
                    }
                }
            }

            if !run.skippedTasks.isEmpty {
                ForEach(run.skippedTasks) { skipped in
                    skippedTaskRow(skipped)
                }
            }

            if LoopDisplay.canStartPausedRun(run), loop.openRun == nil {
                Button {
                    Task { await startPausedRun(run, loop: loop) }
                } label: {
                    if startingRunIDs.contains(run.id) {
                        ProgressView().controlSize(.small)
                    } else {
                        Label("Start run", systemImage: "play.fill")
                            .font(.caption.weight(.medium))
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
                .disabled(startingRunIDs.contains(run.id))
            }
        }
        .padding(.vertical, 3)
    }

    private func runHeaderContent(_ run: LoopRun, showsChevron: Bool) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack {
                Text(LoopDisplay.runTitle(run))
                    .font(.body.weight(.medium))
                    .foregroundStyle(.primary)
                Spacer(minLength: 8)
                if showsChevron {
                    Image(systemName: "chevron.right")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.tertiary)
                }
            }
            if let subtitle = LoopDisplay.runSubtitle(run) {
                Text(subtitle)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
        }
        .contentShape(Rectangle())
    }

    private func skippedTaskRow(_ skipped: LoopSkippedTask) -> some View {
        let busy = creatingAnywayIDs.contains(skipped.id)
        return HStack(alignment: .center, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(skipped.title.isEmpty ? skipped.subject : skipped.title)
                    .font(.caption.weight(.medium))
                HStack(spacing: 4) {
                    Text("Already tried")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                    if let prior = skipped.priorTaskId {
                        Button("#\(prior)") { onOpenTask(prior) }
                            .font(.caption2)
                            .buttonStyle(.plain)
                            .foregroundStyle(.blue)
                    }
                }
            }
            Spacer(minLength: 8)
            Button {
                Task { await createAnyway(skipped) }
            } label: {
                if busy {
                    ProgressView().controlSize(.small)
                } else {
                    Text("Create anyway")
                        .font(.caption.weight(.medium))
                }
            }
            .buttonStyle(.bordered)
            .controlSize(.small)
            .disabled(busy)
        }
        .padding(8)
        .background(.secondary.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
    }

    private func enabledBinding(for loop: ClaudioLoop) -> Binding<Bool> {
        Binding(
            get: { loop.enabled },
            set: { newValue in
                guard newValue != loop.enabled, !togglingEnabled else { return }
                togglingEnabled = true
                Task {
                    defer { togglingEnabled = false }
                    do {
                        try await store.toggleLoopEnabled(loop, enabled: newValue)
                        await reload()
                    } catch {
                        store.notice = "Couldn't update \(loop.name): \(error.localizedDescription)"
                    }
                }
            }
        )
    }

    private func reload() async {
        loading = true
        defer { loading = false }
        if store.savedAvailableModels.value == nil {
            _ = try? await store.availableModels()
        }
        do {
            detail = try await store.loadLoopDetail(slug: slug)
            loadError = nil
        } catch let error as APIError where error.statusCode == 404 {
            onDeleted()
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            loadError = error.localizedDescription
        }
    }

    private func performRunNow(loop: ClaudioLoop, request: RunLoopRequest) async throws {
        runningNow = true
        defer { runningNow = false }
        switch try await store.runLoopNow(slug: loop.slug, request: request) {
        case .started:
            await reload()
        case .alreadyOpen(let conflict):
            await reload()
            if let taskID = conflict.openTaskId {
                store.notice = "A run is already open (task #\(taskID))."
            } else {
                store.notice = conflict.error
            }
        }
    }

    private func startPausedRun(_ run: LoopRun, loop: ClaudioLoop) async {
        guard startingRunIDs.insert(run.id).inserted else { return }
        defer { startingRunIDs.remove(run.id) }
        let request = RunLoopRequest(
            vars: run.vars.isEmpty ? nil : run.vars,
            subject: run.subject.isEmpty ? nil : run.subject
        )
        do {
            try await performRunNow(loop: loop, request: request)
        } catch {
            store.notice = error.localizedDescription
        }
    }

    private func createAnyway(_ skipped: LoopSkippedTask) async {
        guard creatingAnywayIDs.insert(skipped.id).inserted else { return }
        defer { creatingAnywayIDs.remove(skipped.id) }
        do {
            let response = try await store.createLoopTaskAnyway(slug: slug, skippedID: skipped.id)
            await reload()
            if let taskID = response.taskId {
                onOpenTask(taskID)
            }
        } catch {
            store.notice = error.localizedDescription
        }
    }
}
```

- [ ] **Step 7: Verify dictation audit and macOS compilation**

Run:
```bash
scripts/check-dictation-test && scripts/check-dictation && scripts/check-macos-build
```
Expected: all three exit 0 (every `TextField`/`TextEditor` in `Loops/` has `.dictation(...)` or is allowlisted, and macOS SwiftUI compiles cleanly).

- [ ] **Step 8: Commit**

```bash
git add ios/Sources/Claudio/AppDropdown.swift ios/Sources/Claudio/Loops/LoopTagView.swift ios/Sources/Claudio/Loops/LoopsListView.swift ios/Sources/Claudio/Loops/LoopDetailView.swift ios/Sources/Claudio/Loops/LoopEditView.swift ios/Sources/Claudio/Loops/RunLoopNowSheet.swift ios/dictation-allowlist.txt
git commit -m "feat(ios): add Loops list, detail, edit (with mic), run-now, and Create anyway views"
```

---

### Task 8: Wire iPhone Fifth Tab, Task Loop Tags, and Mac Sidebar/Detail/Commands (`⌘6`)

**Files:**
- Modify: `ios/Sources/Claudio/InboxView.swift:15-35`, `ios/Sources/Claudio/InboxView.swift:105-125`, `ios/Sources/Claudio/InboxView.swift:1365-1465`
- Modify: `ios/Sources/Claudio/TaskDetailsView.swift:405-425`
- Modify: `ios/Sources/Claudio/Mac/MacSidebar.swift:25-45`
- Modify: `ios/Sources/Claudio/Mac/MacCommands.swift:25-42`
- Modify: `ios/Sources/Claudio/Mac/MacRootView.swift:145-190`, `ios/Sources/Claudio/Mac/MacRootView.swift:255-270`
- Modify: `ios/Sources/Claudio/Mac/MacDetailView.swift:1-69`

- [ ] **Step 1: Add the fifth tab and `LoopTag` in `ios/Sources/Claudio/InboxView.swift` and `ios/Sources/Claudio/TaskDetailsView.swift`**

1. In `ios/Sources/Claudio/InboxView.swift`:
   - Add state right after `@State private var appsPath: [String] = []`:
```swift
    /// The Loops tab's stack: loop details and tasks opened from runs or task pills.
    @State private var loopsPath: [LoopsRoute] = []
```
   - Inside `TabView(selection: tabSelection)`, right after `Tab("Apps", ...)`:
```swift
                Tab("Loops", systemImage: "repeat", value: AppTab.loops) {
                    NavigationStack(path: $loopsPath) {
                        LoopsListView()
                            .navigationDestination(for: LoopsRoute.self) { route in
                                switch route {
                                case .loop(let slug):
                                    LoopDetailView(
                                        slug: slug,
                                        onOpenTask: { loopsPath.append(.task($0)) },
                                        onDeleted: {
                                            loopsPath.removeAll { $0 == .loop(slug) }
                                        }
                                    )
                                case .task(let id):
                                    TaskDetailsView(
                                        taskID: id,
                                        context: .list,
                                        onShowInGraph: showInGraph,
                                        onFollowUpCreated: showCreatedTask,
                                        onDelete: { deletedID in
                                            loopsPath.removeAll { $0 == .task(deletedID) }
                                        }
                                    )
                                }
                            }
                    }
                }
```
   - In `CompletedTaskRow` (inside the bottom `HStack(spacing: 6)`), add `LoopTag(task: task)` right after `if let kindTag { CompletedKindTag(kind: kindTag) }`:
```swift
                if let kindTag { CompletedKindTag(kind: kindTag) }
                LoopTag(task: task)
```
   - In `DraftTaskRow` (inside the bottom `HStack(spacing: 6)`), add `LoopTag(task: task)` right after `NeedsApprovalTag(task: task)`:
```swift
                ForcedTag(task: task)
                NeedsApprovalTag(task: task)
                LoopTag(task: task)
```

2. In `ios/Sources/Claudio/TaskDetailsView.swift`, inside `headerRow(for: task)`'s `PillFlowLayout(spacing: 8)`, add `LoopTag(task: task)` right after `ForcedTag(task: task)`:
```swift
                ForcedTag(task: task)
                LoopTag(task: task)
```

- [ ] **Step 2: Wire Mac sidebar, `⌘6`, list column, detail column, and palette in `ios/Sources/Claudio/Mac/`**

1. In `ios/Sources/Claudio/Mac/MacSidebar.swift`, right after `Label("Orchestrator Queue", ...).tag(SidebarItem.queue)`:
```swift
                Label("Loops", systemImage: "repeat")
                    .tag(SidebarItem.loops)
```

2. In `ios/Sources/Claudio/Mac/MacCommands.swift`, right after `Button("Orchestrator Queue")`:
```swift
            Button("Loops") { window?.state.sidebar = .loops }
                .keyboardShortcut("6")
                .disabled(window == nil)
```

3. In `ios/Sources/Claudio/Mac/MacRootView.swift`:
   - In `listColumn`, add `.loops`:
```swift
        case .loops:
            LoopsListView(selection: $window.state.loopSelection)
                .navigationTitle("Loops")
```
   - In `wideColumn`, update the `EmptyView()` case to include `.loops`:
```swift
        case .inbox, .queued, .completed, .loops:
            EmptyView()
```
   - In `runCommand(_ command: PaletteCommand)`, add:
```swift
        case .loops: window.state.sidebar = .loops
```

4. In `ios/Sources/Claudio/Mac/MacDetailView.swift`, replace the file body with:
```swift
#if os(macOS)
import ClaudioCore
import SwiftUI

/// The detail column for the Tasks lists (Inbox, Queued, Completed) and Loops: the screen for
/// the selected row, in a NavigationStack so a task's question or a loop run's task can push.
/// A new selection starts a fresh stack.
struct MacDetailView: View {
    @Environment(InboxStore.self) private var store
    @Bindable var window: MacWindowModel
    @State private var path: [InboxRoute] = []

    private struct StackKey: Hashable {
        var sidebar: SidebarItem
        var inbox: InboxRoute?
        var queued: InboxRoute?
        var completed: InboxRoute?
        var loop: String?
    }

    private var stackKey: StackKey {
        StackKey(
            sidebar: window.state.sidebar,
            inbox: window.state.inboxSelection,
            queued: window.state.queuedSelection,
            completed: window.state.completedSelection,
            loop: window.state.loopSelection
        )
    }

    var body: some View {
        NavigationStack(path: $path) {
            content
                .navigationDestination(for: InboxRoute.self) { route in screen(route) }
        }
        .onChange(of: stackKey) { path = [] }
    }

    @ViewBuilder private var content: some View {
        switch window.state.sidebar {
        case .inbox:
            if let route = window.state.inboxSelection { screen(route) } else { placeholder }
        case .queued:
            if let route = window.state.queuedSelection { screen(route) } else { placeholder }
        case .completed:
            if let route = window.state.completedSelection { screen(route) } else { placeholder }
        case .loops:
            if let slug = window.state.loopSelection {
                LoopDetailView(
                    slug: slug,
                    onOpenTask: { path.append(.taskDetail($0)) },
                    onDeleted: { window.state.loopDeleted(slug) }
                )
                .id(slug)
            } else {
                ContentUnavailableView("Select a loop", systemImage: "repeat")
            }
        case .cards, .queue, .app:
            // MacRootView shows these in a two-column split view, never here.
            EmptyView()
        }
    }

    @ViewBuilder private func screen(_ route: InboxRoute) -> some View {
        switch route {
        case .task(let id), .taskDetail(let id): taskScreen(id)
        case .question(let q): QuestionDetailView(question: q)
        case .questionGroup(let group): QuestionGroupView(route: group)
        case .review(let id): ReviewScreen(reviewID: id) { window.state.reviewClosed(id) }
        }
    }

    private func taskScreen(_ id: Int64) -> some View {
        TaskDetailsView(
            taskID: id,
            context: .list,
            onShowInGraph: { window.showInGraph($0, store: store) },
            onFollowUpCreated: { window.showCreated($0, store: store) },
            onDelete: { deletedID in
                path.removeAll { $0 == .task(deletedID) || $0 == .taskDetail(deletedID) }
                window.state.taskDeleted(deletedID)
            }
        )
        .id(id)
    }

    private var placeholder: some View {
        ContentUnavailableView("Select an item", systemImage: "tray")
    }
}
#endif
```

- [ ] **Step 3: Verify macOS build and dictation checks**

Run:
```bash
scripts/check-dictation-test && scripts/check-dictation && scripts/check-macos-build
```
Expected: exit 0 across all three checks.

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/InboxView.swift ios/Sources/Claudio/TaskDetailsView.swift ios/Sources/Claudio/Mac/MacSidebar.swift ios/Sources/Claudio/Mac/MacCommands.swift ios/Sources/Claudio/Mac/MacRootView.swift ios/Sources/Claudio/Mac/MacDetailView.swift
git commit -m "feat(ios): wire Loops fifth tab on iPhone, Cmd+6 sidebar/detail on Mac, and Loop tags in Tasks"
```

---

### Task 9: Full Verification Gate

**Files:**
- Verify all `ClaudioCore` tests, dictation checks, macOS build, and absence of usage numbers in Loops views

- [ ] **Step 1: Run full `ClaudioCore` test suite**

Run:
```bash
. "$HOME/.local/share/swiftly/env.sh" && cd ios && CLAUDIO_CORE_ONLY=1 swift test
```
Expected: PASS across all test suites with zero failures.

- [ ] **Step 2: Run dictation audit, macOS build check, and confirm no usage numbers in Loops views**

Run:
```bash
scripts/check-dictation-test && scripts/check-dictation && scripts/check-macos-build && ! rg -i 'token|cost_usd|weekly_pct|weekly limit' ios/Sources/Claudio/Loops/ ios/Sources/ClaudioCore/LoopDisplay.swift
```
Expected: all checks pass (exit 0) and zero matches for usage-number terms in Loops UI/display code.

- [ ] **Step 3: Check git status**

Run:
```bash
git status --short
```
Expected: clean working tree (empty output).
