# M8 Plan 2: Rename project → app (iOS) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The iOS app calls a repo an **app**, from its models to its tab bar: it decodes the server's `app` field, calls `/api/apps…`, and shows an **Apps** tab where the Projects tab was.

**Architecture:** One mechanical rename (`sd`) across `ClaudioCore`, its tests and the six SwiftUI files that use those names, done in one task because the app target depends on the core types. Then the three routes that name an app move into a small `ClaudioCore/APIRoutes.swift` so the Linux test run checks them. No compatibility code: the app reads `app` only.

**Tech Stack:** Swift 6 (swiftly 6.4 on the PC), Swift Testing, SwiftUI, SwiftPM, xtool.

---

Spec: `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`, gap 1, the "Rename project → app" bullet (Swift side) and "App UI: the Projects tab becomes an Apps tab". Project clusters inside a graph are **not** in scope; they belong to plan 8. The API names come from plan 1, `docs/superpowers/plans/2026-12-21-m8-apps-rename-go.md`.

Tasks 1 and 2 were replayed on a scratch copy of commit `1921091` on the PC: the tests fail and pass where the steps say, `CLAUDIO_CORE_ONLY=1 swift test` ends with 31 passing tests, and `./ios/build.sh` writes `xtool/Claudio.app`. If `main` has moved, keep the intent and adapt.

## Names

| Old | New |
|---|---|
| `ClaudioTask.project`, `Question.project`, `CreateTaskRequest.project` (JSON `project`) | `.app` (JSON `app`) |
| `ProjectSummary` (`.project`) | `AppSummary` (`.app`) |
| `ProjectGraph` (`.project`, `init(project:…)`) | `AppGraph` (`.app`, `init(app:…)`) |
| `GraphLayout.compute(for: ProjectGraph, …)` | `compute(for: AppGraph, …)` |
| `APIClient.projects()`, `projectGraph(project:)`, `orchestrate(project:)` | `apps()`, `appGraph(app:)`, `orchestrate(app:)` |
| `GET /api/projects`, `GET /api/projects/{p}/graph`, `POST /api/projects/{p}/orchestrate` | `GET /api/apps`, `GET /api/apps/{app}/graph`, `POST /api/apps/{app}/orchestrate`, built by the new `APIRoutes` |
| `InboxStore.projects`, `activeProject`, `loadGraph(project:)`, the `project:` label on `createTask`/`updateTask`/`deleteTask`/`completeTask`/`addDependency`/`deleteDependency`/`orchestrate` | `apps`, `activeApp`, `loadGraph(app:)`, `app:` |
| `InboxStore` private: `projectSyncTask`, `projectsGen`, `scheduleProjectSync`, `refreshProject`, `setProjects`, `nextProjectsGen` | `appSyncTask`, `appsGen`, `scheduleAppSync`, `refreshApp`, `setApps`, `nextAppsGen` |
| `ProjectsView.swift`: `ProjectsView`, `ProjectSummaryRow` | `AppsView.swift`: `AppsView`, `AppSummaryRow` |
| `InboxView` tab `"Projects"`, `AppTab.projects` | `"Apps"`, `AppTab.apps` |
| `GraphView.project`, `TaskInspectorSheet.project`, `EdgeDetailSheet.project`, `AddTaskSheet(initialProject:)` | `.app`, `.app`, `.app`, `AddTaskSheet(initialApp:)` |
| UI text "Project", "Project name", "No projects yet" | "App", "App name", "No apps yet" |

## Decisions

- **No fallback.** Plan 1's server writes both `app` and `project` on tasks, questions and graphs, and `app` only on `GET /api/apps` items. Swift's synthesized `Codable` with `.convertFromSnakeCase` reads `app` and ignores `project`, so the rename is the whole decoding change. A test pins that a task without `app` does not decode.
- **The installed app is allowed to break.** Nobody uses it during M8 (commit `384eb82`). After plan 1 its Projects tab fails; after this plan an app built from `main` needs plan 1's server. Neither matters until the M8 deploy.
- **Do not deploy.** `CLAUDE.local.md` normally runs `deploy-ios` after an iOS change; skip it here and say so in one line. This change ships with M8's final deploy task, after the server and runner carry the new names.
- **`APIRoutes` lives in `ClaudioCore`.** `APIClient` is in the SwiftUI target, which the Linux test run leaves out. The three routes that name an app are the only behaviour this plan changes, so they move where a test can see them. The other routes stay in `APIClient` (YAGNI).
- **No Xcode project change.** `ios/project.yml` builds `App/` plus the `Claudio` package, and SwiftPM finds `Sources/Claudio/*.swift` by directory, so renaming `ProjectsView.swift` needs nothing else. `ios/Claudio.xcodeproj` is generated and ignored.

## Files

| File | Change |
|---|---|
| `ios/Sources/ClaudioCore/GraphModels.swift` | `ClaudioTask.app`, `AppSummary`, `AppGraph`, `CreateTaskRequest.app` |
| `ios/Sources/ClaudioCore/Models.swift` | `Question.app` (and its `label`) |
| `ios/Sources/ClaudioCore/GraphLayout.swift` | `compute(for: AppGraph)` |
| `ios/Sources/ClaudioCore/APIRoutes.swift` (new) | `/api/apps`, `/api/apps/{app}/graph`, `/api/apps/{app}/orchestrate` |
| `ios/Sources/Claudio/APIClient.swift` | `apps()`, `appGraph(app:)`, `orchestrate(app:)` through `APIRoutes` |
| `ios/Sources/Claudio/InboxStore.swift` | `apps`, `activeApp`, `app:` labels |
| `ios/Sources/Claudio/InboxView.swift` | The Apps tab |
| `ios/Sources/Claudio/ProjectsView.swift` → `AppsView.swift` | `AppsView`, `AppSummaryRow`, empty-state text |
| `ios/Sources/Claudio/GraphView.swift`, `GraphSheets.swift` | `app` properties, `initialApp`, "App" labels |
| `ios/Tests/ClaudioCoreTests/{GraphModelsTests,GraphLayoutTests,ClaudioCoreTests}.swift` | New names and `"app"` JSON, two new tests |
| `ios/Tests/ClaudioCoreTests/APIRoutesTests.swift` (new) | Route tests |
| `docs/ROADMAP.md` | Plan 2 checked off |

## Order

Run the tasks in order, one subagent each. Task 3 needs plan 1 merged into `main` (it starts the Go server); Tasks 1 and 2 don't.

Every command runs from the repo root unless it starts with `cd ios`. Multi-file `sd` calls are wrapped in `bash <<'EOF'` because the login shell is zsh, which does not split `$files` into words. `sd` is installed; `-F` means literal strings.

---

### Task 1: Rename project → app in the models, the tests and the views

The core types change shape, so the app target must change in the same commit to keep `./ios/build.sh` green.

**Files:**
- Modify: `ios/Sources/ClaudioCore/{GraphModels,Models,GraphLayout}.swift`
- Modify: `ios/Sources/Claudio/{APIClient,InboxStore,InboxView,GraphView,GraphSheets}.swift`
- Rename: `ios/Sources/Claudio/ProjectsView.swift` → `ios/Sources/Claudio/AppsView.swift`
- Test: `ios/Tests/ClaudioCoreTests/{GraphModelsTests,GraphLayoutTests,ClaudioCoreTests}.swift`

- [ ] **Step 1: Rename in the tests**

Every `project`/`Project` in these three files means the app (JSON keys, init labels, `ProjectGraph`, `ProjectSummary`, test names), so a blanket replace is right:

```bash
bash <<'EOF'
set -euo pipefail
cd ios/Tests/ClaudioCoreTests
sd -F 'Project' 'App' GraphModelsTests.swift GraphLayoutTests.swift
sd -F 'project' 'app' GraphModelsTests.swift GraphLayoutTests.swift ClaudioCoreTests.swift
EOF
```

- [ ] **Step 2: Add the two new tests**

Append to `ios/Tests/ClaudioCoreTests/GraphModelsTests.swift`:

```swift

@Test func encodesCreateTaskRequestWithAppKey() throws {
    let data = try JSON.encoder.encode(CreateTaskRequest(app: "claudio", title: "T", prompt: "go"))
    let s = String(decoding: data, as: UTF8.self)
    #expect(s.contains("\"app\":\"claudio\""))
    #expect(!s.contains("project"))
}

/// The server writes both "app" and "project" during M8; the app reads "app" only.
@Test func taskWithoutAppKeyDoesNotDecode() {
    let json = """
    {"id":1,"project":"claudio","title":"T","prompt":"go","status":"queued","waiting_for_answer":false,"orchestrator_needed":false,"created_at":"2026-12-20T12:00:00Z"}
    """
    #expect(throws: DecodingError.self) {
        try JSON.decoder.decode(ClaudioTask.self, from: Data(json.utf8))
    }
}
```

- [ ] **Step 3: Run the tests to see them fail**

Run: `cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test`
Expected: build fails with `error: cannot find type 'AppGraph' in scope` (from `GraphLayoutTests.swift`).

- [ ] **Step 4: Rename in ClaudioCore**

Every `project`/`Project` in these files is the app name (`ClaudioTask.project`, `Question.project`, `ProjectSummary`, `ProjectGraph`, `CreateTaskRequest.project`, `compute(for: ProjectGraph)`):

```bash
bash <<'EOF'
set -euo pipefail
cd ios/Sources/ClaudioCore
sd -F 'Project' 'App' GraphModels.swift GraphLayout.swift Models.swift
sd -F 'project' 'app' GraphModels.swift GraphLayout.swift Models.swift
EOF
```

Check the result reads right: `git diff ios/Sources/ClaudioCore` shows, among others, `public struct AppSummary`, `public var id: String { app }`, `public struct AppGraph`, `public init(app: String, nodes: …)`, `public var label: String { "\(app) · \(machine)" }` and `for graph: AppGraph,`.

- [ ] **Step 5: Run the tests to see them pass**

Run: `cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test`
Expected: `✔ Test run with 28 tests in 2 suites passed` (26 before, plus the 2 from Step 2), including `decodesAppGraphWithTasksQuestionsAndEdges` and `decodesAppSummary`.

- [ ] **Step 6: Rename in the app target**

One sentence would read "create a app" after a blanket replace, so it is rewritten first. Then the file is renamed and the six files get the same blanket replace. Every `project` in them names the app: the `InboxStore` members, the `APIClient` routes (`"api/projects"` becomes `"api/apps"`), the views' `project` properties, `initialProject`, `trimmedProject`, and the "Project"/"Projects" labels. No file has an existing `app`/`apps` identifier to collide with (`AppTab` and `ClaudioApp` stay distinct).

```bash
bash <<'EOF'
set -euo pipefail
cd ios/Sources/Claudio
sd -F 'Add a task to create a project and build its dependency graph.' 'Add a task to an app to build its dependency graph.' ProjectsView.swift
git mv ProjectsView.swift AppsView.swift
files="APIClient.swift InboxStore.swift InboxView.swift GraphView.swift GraphSheets.swift AppsView.swift"
sd -F 'Project' 'App' $files
sd -F 'project' 'app' $files
EOF
```

- [ ] **Step 7: Check nothing is left**

Run: `rg -n -i project ios/Sources ios/Tests`
Expected: exactly the three intended lines in `ios/Tests/ClaudioCoreTests/GraphModelsTests.swift` from Step 2 (`!s.contains("project")`, the `///` comment, and the `"project":"claudio"` JSON). Nothing under `ios/Sources`.

Spot-check the UI text: `rg -n '"Apps"|"No apps yet"|"App name"|Section\("App"\)|LabeledContent\("App"' ios/Sources/Claudio` lists the tab title in `InboxView.swift`, `"Apps"` and `"No apps yet"` in `AppsView.swift`, and the "App" section, label and text field in `GraphSheets.swift`.

- [ ] **Step 8: Build the app**

Run: `./ios/build.sh 2>&1 | tail -3`
Expected: `Build complete!` and `Wrote to …/ios/xtool/Claudio.app`. Any error here is a call site whose label changed (`project:` → `app:`); fix it to the new name, never back.

- [ ] **Step 9: Commit**

```bash
git add ios/Sources ios/Tests
git commit -m "iOS: call a repo an app (models, store, views, Apps tab)

The server now names it app (M8 plan 1). The app decodes \"app\" only; it
is not used during M8 and ships with the final deploy.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
git status --short
```

Expected: `git status` prints nothing (`ios/.build`, `ios/.bsp` and `ios/xtool` are ignored).

---

### Task 2: Build the app routes in ClaudioCore and test them

**Files:**
- Create: `ios/Sources/ClaudioCore/APIRoutes.swift`
- Modify: `ios/Sources/Claudio/APIClient.swift` (`apps()`, `appGraph(app:)`, `orchestrate(app:)`)
- Test: `ios/Tests/ClaudioCoreTests/APIRoutesTests.swift`

- [ ] **Step 1: Write the failing test**

Create `ios/Tests/ClaudioCoreTests/APIRoutesTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Test func appRoutesLiveUnderApiApps() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.apps(base).absoluteString == "http://192.168.1.1:4610/api/apps")
    #expect(APIRoutes.appGraph(base, app: "claudio").absoluteString == "http://192.168.1.1:4610/api/apps/claudio/graph")
    #expect(APIRoutes.orchestrate(base, app: "claudio").absoluteString == "http://192.168.1.1:4610/api/apps/claudio/orchestrate")
}

@Test func appRoutesIgnoreATrailingSlashOnTheServerURL() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610/"))
    #expect(APIRoutes.appGraph(base, app: "claudio").absoluteString == "http://192.168.1.1:4610/api/apps/claudio/graph")
}

@Test func appRoutesEscapeTheAppName() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.appGraph(base, app: "my app").absoluteString == "http://192.168.1.1:4610/api/apps/my%20app/graph")
    #expect(APIRoutes.orchestrate(base, app: "a/b").absoluteString == "http://192.168.1.1:4610/api/apps/a%2Fb/orchestrate")
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test`
Expected: build fails with `error: cannot find 'APIRoutes' in scope`.

- [ ] **Step 3: Write the routes**

Create `ios/Sources/ClaudioCore/APIRoutes.swift`:

```swift
import Foundation

/// claudio-server routes that name an app (internal/api/api.go). They live here, not in
/// APIClient, so the Linux test run (CLAUDIO_CORE_ONLY=1) checks them.
public enum APIRoutes {
    /// GET: one AppSummary per app.
    public static func apps(_ base: URL) -> URL {
        base.appending(path: "api/apps")
    }

    /// GET: the app's AppGraph.
    public static func appGraph(_ base: URL, app: String) -> URL {
        apps(base).appending(component: app).appending(path: "graph")
    }

    /// POST: queue an orchestrator run for the app.
    public static func orchestrate(_ base: URL, app: String) -> URL {
        apps(base).appending(component: app).appending(path: "orchestrate")
    }
}
```

- [ ] **Step 4: Run the tests to see them pass**

Run: `cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test`
Expected: `✔ Test run with 31 tests in 2 suites passed`.

- [ ] **Step 5: Use the routes in APIClient**

In `ios/Sources/Claudio/APIClient.swift`, replace

```swift
    func apps() async throws -> [AppSummary] {
        let (data, response) = try await URLSession.shared.data(from: baseURL.appending(path: "api/apps"))
        try check(response, data)
        return try JSON.decoder.decode([AppSummary].self, from: data)
    }

    func appGraph(app: String) async throws -> AppGraph {
        let (data, response) = try await URLSession.shared.data(
            from: baseURL.appending(path: "api/apps").appending(component: app).appending(path: "graph")
        )
        try check(response, data)
        return try JSON.decoder.decode(AppGraph.self, from: data)
    }
```

with

```swift
    func apps() async throws -> [AppSummary] {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.apps(baseURL))
        try check(response, data)
        return try JSON.decoder.decode([AppSummary].self, from: data)
    }

    func appGraph(app: String) async throws -> AppGraph {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.appGraph(baseURL, app: app))
        try check(response, data)
        return try JSON.decoder.decode(AppGraph.self, from: data)
    }
```

and, in `orchestrate(app:)`, replace

```swift
        var req = URLRequest(url: baseURL.appending(path: "api/apps").appending(component: app).appending(path: "orchestrate"))
```

with

```swift
        var req = URLRequest(url: APIRoutes.orchestrate(baseURL, app: app))
```

Then `rg -n 'api/apps' ios/Sources/Claudio` prints nothing: the app routes are built only in `APIRoutes`.

- [ ] **Step 6: Build the app**

Run: `./ios/build.sh 2>&1 | tail -3`
Expected: `Build complete!` and `Wrote to …/ios/xtool/Claudio.app`.

- [ ] **Step 7: Commit**

```bash
git add ios/Sources/ClaudioCore/APIRoutes.swift ios/Tests/ClaudioCoreTests/APIRoutesTests.swift ios/Sources/Claudio/APIClient.swift
git commit -m "iOS: build the /api/apps routes in ClaudioCore so tests cover them

APIClient lives in the SwiftUI target, which the Linux test run leaves out.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
git status --short
```

Expected: `git status` prints nothing.

---

### Task 3: Check the app against plan 1's server, update the roadmap

**Files:**
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Make sure plan 1 is in**

Run: `rg -n '"GET /api/apps"' internal/api/api.go`
Expected: one line. If there is none, plan 1 is not merged yet: stop and report that Task 3 is waiting on it (Tasks 1 and 2 stay committed).

- [ ] **Step 2: Check the server sends what the models read**

This starts the Go server on a throwaway database and port 4699, makes one task through the new route names, and checks each response carries the `app` keys the Swift models now require (`ClaudioTask.app`, `AppSummary.app`, `AppGraph.app`). The `trap` stops the server and deletes the database whatever happens.

```bash
bash <<'EOF'
set -euo pipefail
tmp=$(mktemp -d)
go build -o "$tmp/claudio-server" ./cmd/claudio-server
"$tmp/claudio-server" -addr 127.0.0.1:4699 -db "$tmp/c.db" >"$tmp/server.log" 2>&1 &
pid=$!
trap 'kill $pid; rm -rf "$tmp"' EXIT
for _ in $(seq 50); do curl -sf http://127.0.0.1:4699/health >/dev/null && break; sleep 0.1; done
curl -sf -X POST -H 'Content-Type: application/json' -d '{"app":"demo","prompt":"check"}' http://127.0.0.1:4699/api/tasks | jq -e '.app == "demo"'
curl -sf http://127.0.0.1:4699/api/apps | jq -e '.[0].app == "demo" and (.[0] | has("draft"))'
curl -sf http://127.0.0.1:4699/api/apps/demo/graph | jq -e '.app == "demo" and .nodes[0].task.app == "demo"'
curl -s -o /dev/null -w '%{http_code}\n' -X POST http://127.0.0.1:4699/api/apps/demo/orchestrate
EOF
```

Expected: `true`, `true`, `true`, then `200`. (The same script with the old names passes against the pre-plan-1 server, so a `false` or a curl error here is a real mismatch: compare the JSON with `ios/Sources/ClaudioCore/GraphModels.swift` and fix the Swift side.)

- [ ] **Step 3: Run everything once more**

```bash
bash <<'EOF'
set -euo pipefail
(cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test 2>&1 | tail -1)
./ios/build.sh 2>&1 | tail -1
EOF
```

Expected: `✔ Test run with 31 tests in 2 suites passed …` and `Wrote to …/ios/xtool/Claudio.app`.

- [ ] **Step 4: Update the roadmap**

Leave the M5–M7 history as it is; it describes what was built then. Add plan 2 to the M8 section, just above its "Next:" line:

```bash
sd -F -- '- Next: write the implementation plan(s)' '- [x] **Plan 2, project → app in iOS:** `docs/superpowers/plans/2026-12-21-m8-apps-rename-ios.md`. Models, `/api/apps` routes (`APIRoutes`), and the Apps tab (`AppsView`). Reads `app` only; ships with the M8 deploy.
- Next: write the implementation plan(s)' docs/ROADMAP.md
rg -n 'Plan 2, project' docs/ROADMAP.md
```

Expected: one line, in the "Phase M8" section.

- [ ] **Step 5: Commit**

```bash
git add docs/ROADMAP.md
git commit -m "Record the iOS project to app rename in the roadmap

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
git status --short
```

Expected: `git status` prints nothing. Do not run `deploy-ios` (see Decisions).
