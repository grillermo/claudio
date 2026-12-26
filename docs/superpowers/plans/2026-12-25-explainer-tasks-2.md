# Explainer Tasks, Plan 2: the iOS and macOS App

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The app shows explainer tasks as their own kind, sets the agy model and effort they run with, and edits the profile they are given.

**Architecture:** Wire models and edit rules go in `ClaudioCore` (plain Foundation, tested on Linux); SwiftUI views stay thin. The profile gets its own type, endpoint and Settings section, apart from `ModelSettings`. Support is read from the server: missing model keys hide the explainer controls, and a 404/405 on the profile endpoint shows an "update claudio-server" note.

**Tech Stack:** Swift 6, SwiftUI, Swift Testing (`@Test`, `#expect`), swiftly toolchain and xtool on the PC.

Spec: `docs/superpowers/specs/2026-12-25-explainer-task-design.md`, section 7 (the iOS/macOS app and its tests).

---

## Scope

Plan 1 owns everything in Go: the store, API, runner, orchestrator prompt and profile text. This plan needs none of it merged to build or pass its tests.

**No "Explain" / "Do" toggle.** The spec's sections 3 and 7 propose one, but the review decided that a task becomes an explainer through orchestrator detection only. Do not touch `NewTaskButton.swift` or `NewTaskPanel.swift`.

## Contract with the server

| What | Shape |
|---|---|
| Task kind | `"kind": "explainer"` on the task JSON |
| Model settings | `agy_explainer_model` and `agy_explainer_effort` on `GET`/`PUT /api/settings/models`, sent as `""` when unset, like the other keys |
| Profile | `GET /api/settings/explainer` answers `{"profile": string}`; `PUT` takes the same shape and answers what it saved |

Against an older server:

- **Model settings:** the two keys are absent, so `ModelSettings.supportsExplainer` is false and the controls are hidden. That server would ignore a saved value without saying so.
- **Profile:** the endpoint answers 404 or 405, which `ModelSettingsEdit.isMissingEndpoint` already recognises. The section shows a note.
- **Tasks:** no task has the kind, and nothing else changes.

The contract has no live event for the profile. The section therefore fetches it when it appears and when the connection returns, and keeps an unsaved draft in both cases.

## Files

| File | Change |
|---|---|
| `ios/Sources/ClaudioCore/GraphModels.swift` | `case explainer` |
| `ios/Sources/Claudio/GraphNodeViews.swift` | its badge |
| `ios/Sources/ClaudioCore/ModelSettings.swift` | the two fields, their diffing, `supportsExplainer` |
| `ios/Sources/Claudio/SettingsView.swift` | the "Explain" controls; places the profile section |
| `ios/Sources/ClaudioCore/ExplainerSettings.swift` (new) | the profile's wire type and the editor's rules |
| `ios/Sources/ClaudioCore/APIRoutes.swift` | the profile's URL |
| `ios/Sources/Claudio/APIClient.swift`, `ios/Sources/Claudio/InboxStore.swift` | GET and PUT |
| `ios/Sources/Claudio/ExplainerProfileSection.swift` (new) | the editor, shared by iOS and Mac |
| `ios/Sources/Claudio/Mac/MacSettingsView.swift` | an "Explainer" tab |
| `docs/dictation-audit.md` | a row for the new field |
| `ios/Tests/ClaudioCoreTests/` | tests, `ExplainerSettingsTests.swift` new |

`TaskKindBadge` has the only exhaustive switch over `TaskKind`. The other uses compare with `.deploy` or print `rawValue`, so an explainer already behaves as an ordinary task there.

## Before you start

- Run every command from the repo root.
- `diff` blocks are exact and apply with `git apply`; line numbers may have moved if `main` did, so go by the context lines.
- The core tests do not compile the SwiftUI code. `scripts/check-macos-build` does.
- `scripts/check-dictation` fails on any `TextField` or `TextEditor` without a mic, so keep `.dictation(...)` on the editor.

---

### Task 1: The `explainer` kind and its badge

**Files:**
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift`, `ios/Sources/Claudio/GraphNodeViews.swift`
- Test: `ios/Tests/ClaudioCoreTests/GraphModelsTests.swift`, `ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift`

- [ ] **Step 1: Write the failing tests**

```diff
--- i/ios/Tests/ClaudioCoreTests/GraphModelsTests.swift
+++ w/ios/Tests/ClaudioCoreTests/GraphModelsTests.swift
@@ -167,6 +167,14 @@ import ClaudioCore
     #expect(loose.projectId == nil && loose.taskKind == .task && loose.planPath == nil)
 }
 
+@Test func decodesAnExplainerTask() throws {
+    let json = """
+    {"id":12,"app":"claudio","kind":"explainer","title":"Explain the picker","prompt":"explain it","status":"queued","created_at":"2026-12-25T12:00:00Z"}
+    """
+    let task = try JSON.decoder.decode(ClaudioTask.self, from: Data(json.utf8))
+    #expect(task.taskKind == .explainer)
+}
+
 @Test func graphWithoutProjectsKeyDecodesWithNone() throws {
     let json = """
     {"app":"claudio","nodes":[],"edges":[]}
@@ -178,6 +186,7 @@ import ClaudioCore
 @Test func taskKindReadsMissingOrUnknownAsTask() {
     #expect(ClaudioTask(id: 1, app: "a", prompt: "p").taskKind == .task)
     #expect(ClaudioTask(id: 1, app: "a", kind: "deploy", prompt: "p").taskKind == .deploy)
+    #expect(ClaudioTask(id: 1, app: "a", kind: "explainer", prompt: "p").taskKind == .explainer)
     #expect(ClaudioTask(id: 1, app: "a", kind: "review", prompt: "p").taskKind == .task)
 }
 
```

```diff
--- i/ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift
+++ w/ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift
@@ -102,7 +102,7 @@ private let before = base.addingTimeInterval(-60)
     )
 
     @Test func nonDeployTasksNeverGetAWash() {
-        let nonDeployKinds: [TaskKind] = [.task, .plan, .execute]
+        let nonDeployKinds: [TaskKind] = [.task, .plan, .execute, .explainer]
         let states: [CompletedRowState] = [.unseen, .unopened, .opened]
         for kind in nonDeployKinds {
             for state in states {
```

- [ ] **Step 2: Run the tests to verify they fail**

```bash
(cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
```

Expected: a compile error, `type 'TaskKind' has no member 'explainer'` or similar.

- [ ] **Step 3: Add the kind**

```diff
--- i/ios/Sources/ClaudioCore/GraphModels.swift
+++ w/ios/Sources/ClaudioCore/GraphModels.swift
@@ -6,6 +6,7 @@ public enum TaskKind: String, Codable, CaseIterable, Hashable, Sendable {
     case plan    // writes the plan at planPath
     case execute // carries out the plan at planPath
     case deploy  // the project's final task: integrate, deploy, notify
+    case explainer // explains something to the user; always runs on agy
 }
 
 /// One button the server permits on a task (`actions` on every task JSON). The app draws it and
@@ -37,7 +38,7 @@ public struct ClaudioTask: Codable, Identifiable, Hashable, Sendable {
     /// The name of that project (project_title), sent by servers that have it; read it through
     /// TaskDisplay.projectName.
     public var projectTitle: String?
-    /// "task", "plan", "execute" or "deploy". Optional so a server from before M8 still decodes;
+    /// "task", "plan", "execute", "deploy" or "explainer". Optional so a server from before M8 still decodes;
     /// read it through taskKind.
     public var kind: String?
     /// The plan a plan task writes or an execute task reads.
```

- [ ] **Step 4: Give it a badge**

The switch in `TaskKindBadge` no longer compiles without this.

```diff
--- i/ios/Sources/Claudio/GraphNodeViews.swift
+++ w/ios/Sources/Claudio/GraphNodeViews.swift
@@ -60,7 +60,7 @@ struct StatusPill: View {
     }
 }
 
-/// An icon for a plan, execute or deploy task. A plain task gets none, so the card's header
+/// An icon for a plan, execute, deploy or explainer task. A plain task gets none, so the card's header
 /// row keeps its room for the Approve button.
 struct TaskKindBadge: View {
     var kind: TaskKind
@@ -70,6 +70,7 @@ struct TaskKindBadge: View {
         case .plan: return "doc.text"
         case .execute: return "hammer"
         case .deploy: return "shippingbox"
+        case .explainer: return "text.bubble"
         case .task: return nil
         }
     }
```

- [ ] **Step 5: Run the tests and the app compile check**

```bash
(cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
```

```bash
scripts/check-macos-build
```

Expected: all tests pass, and `Build of target: 'Claudio' complete!`.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/ClaudioCore/GraphModels.swift \
  ios/Sources/Claudio/GraphNodeViews.swift \
  ios/Tests/ClaudioCoreTests/GraphModelsTests.swift \
  ios/Tests/ClaudioCoreTests/CompletedRowStateTests.swift
git commit -m "feat(ios): show explainer tasks as their own kind" \
  -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 2: Model and effort for explainer tasks

**Files:**
- Modify: `ios/Sources/ClaudioCore/ModelSettings.swift`, `ios/Sources/Claudio/SettingsView.swift`
- Test: `ios/Tests/ClaudioCoreTests/ModelSettingsTests.swift`, `ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift`

- [ ] **Step 1: Write the failing tests**

```diff
--- i/ios/Tests/ClaudioCoreTests/ModelSettingsTests.swift
+++ w/ios/Tests/ClaudioCoreTests/ModelSettingsTests.swift
@@ -27,6 +27,48 @@ import ClaudioCore
     #expect(s == want)
 }
 
+@Test func explainerModelSettingsRoundTrip() throws {
+    let json = #"{"plan_model":"opus","agy_explainer_model":"gemini-pro","agy_explainer_effort":"high"}"#
+    let s = try JSON.decoder.decode(ModelSettings.self, from: Data(json.utf8))
+    #expect(s.agyExplainerModel == "gemini-pro")
+    #expect(s.agyExplainerEffort == "high")
+
+    let encoded = try JSON.encoder.encode(s)
+    #expect(try JSON.decoder.decode(ModelSettings.self, from: encoded) == s)
+    let body = try #require(JSONSerialization.jsonObject(with: encoded) as? [String: String])
+    #expect(body["agy_explainer_model"] == "gemini-pro")
+    #expect(body["agy_explainer_effort"] == "high")
+    #expect(body["supports_explainer"] == nil)
+}
+
+/// An unset key is still sent ("") by a server that knows it; an older server leaves it out.
+@Test func explainerSupportIsReadFromTheServersKeys() throws {
+    let new = try JSON.decoder.decode(ModelSettings.self, from: Data(#"{"agy_explainer_model":"","agy_explainer_effort":""}"#.utf8))
+    #expect(new.supportsExplainer)
+    let old = try JSON.decoder.decode(ModelSettings.self, from: Data(#"{"plan_model":"opus","agy_task_model":""}"#.utf8))
+    #expect(!old.supportsExplainer)
+    #expect(old.agyExplainerModel == "" && old.agyExplainerEffort == "")
+}
+
+@Test func explainerEditsSendOnlyTheirChangedKeys() throws {
+    var old = ModelSettings()
+    old.agyExplainerModel = "gemini-pro"
+    old.agyExplainerEffort = "high"
+    var new = old
+    new.agyExplainerModel = " gemini-flash "
+    let model = try ModelSettingsEdit.update(from: old, to: new).get()
+    let body = try #require(JSONSerialization.jsonObject(with: JSON.encoder.encode(model)) as? [String: String])
+    #expect(body == ["agy_explainer_model": "gemini-flash"])
+
+    new = old
+    new.agyExplainerEffort = ""
+    let effort = try ModelSettingsEdit.update(from: old, to: new).get()
+    #expect(effort.agyExplainerModel == nil && effort.agyExplainerEffort == "")
+
+    new.agyExplainerEffort = "extreme"
+    #expect(ModelSettingsEdit.update(from: old, to: new) == .failure(.invalidEffort(field: "Explain agy effort", value: "extreme")))
+}
+
 @Test func unchangedSettingsGiveAnEmptyUpdate() throws {
     var s = ModelSettings()
     s.planModel = "opus"
```

```diff
--- i/ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift
+++ w/ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift
@@ -36,6 +36,19 @@ import ClaudioCore
     #expect(form.executeModel == "haiku")
 }
 
+@Test func explainerModelFieldsFollowTheServerUntilEdited() {
+    var original = ModelSettings()
+    original.agyExplainerModel = "gemini-pro"
+    var edited = original
+    edited.agyExplainerEffort = "low"
+    var saved = original
+    saved.agyExplainerModel = "gemini-flash"
+    saved.agyExplainerEffort = "high"
+    let form = ModelSettingsEdit.following(edited, from: original, to: saved)
+    #expect(form.agyExplainerModel == "gemini-flash")
+    #expect(form.agyExplainerEffort == "low")
+}
+
 /// The value went 3, 5 (missed, then fetched), 3: the last event must still be a change.
 @Test func aFetchedSettingIsRememberedSoAReturnToAnOldValueShows() {
     var setting = SavedSetting<Int>()
```

- [ ] **Step 2: Run the tests to verify they fail**

```bash
(cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
```

Expected: a compile error, `value of type 'ModelSettings' has no member 'agyExplainerModel'`.

- [ ] **Step 3: Add the fields**

`JSON.encoder` and `JSON.decoder` convert to and from snake case, so the property names give the server's keys. `supportsExplainer` is not in `CodingKeys`, so it is never sent.

```diff
--- i/ios/Sources/ClaudioCore/ModelSettings.swift
+++ w/ios/Sources/ClaudioCore/ModelSettings.swift
@@ -14,12 +14,19 @@ public struct ModelSettings: Codable, Equatable, Sendable {
     public var agyExecuteEffort = ""
     /// agy's default model, for tasks that are neither plan nor execute.
     public var agyTaskModel = ""
+    /// Explainer tasks always run on agy, so there is no Claude pair.
+    public var agyExplainerModel = ""
+    public var agyExplainerEffort = ""
+    /// Whether the server sent the explainer keys. An older one would ignore a saved value, so
+    /// Settings hides the controls. Never sent back.
+    public private(set) var supportsExplainer = false
 
     public init() {}
 
     private enum CodingKeys: String, CodingKey {
         case planModel, planEffort, executeModel, executeEffort
         case agyPlanModel, agyPlanEffort, agyExecuteModel, agyExecuteEffort, agyTaskModel
+        case agyExplainerModel, agyExplainerEffort
     }
 
     /// Missing keys decode as unset, so an older or newer server still loads.
@@ -35,6 +42,9 @@ public struct ModelSettings: Codable, Equatable, Sendable {
         agyExecuteModel = try s(.agyExecuteModel)
         agyExecuteEffort = try s(.agyExecuteEffort)
         agyTaskModel = try s(.agyTaskModel)
+        agyExplainerModel = try s(.agyExplainerModel)
+        agyExplainerEffort = try s(.agyExplainerEffort)
+        supportsExplainer = c.contains(.agyExplainerModel) && c.contains(.agyExplainerEffort)
     }
 }
 
@@ -50,6 +60,8 @@ public struct ModelSettingsUpdate: Codable, Equatable, Sendable {
     public var agyExecuteModel: String?
     public var agyExecuteEffort: String?
     public var agyTaskModel: String?
+    public var agyExplainerModel: String?
+    public var agyExplainerEffort: String?
 
     public init() {}
 
@@ -101,6 +113,8 @@ public enum ModelSettingsEdit {
             u.agyExecuteModel = model(original.agyExecuteModel, edited.agyExecuteModel)
             u.agyExecuteEffort = try effort("Execute agy effort", original.agyExecuteEffort, edited.agyExecuteEffort)
             u.agyTaskModel = model(original.agyTaskModel, edited.agyTaskModel)
+            u.agyExplainerModel = model(original.agyExplainerModel, edited.agyExplainerModel)
+            u.agyExplainerEffort = try effort("Explain agy effort", original.agyExplainerEffort, edited.agyExplainerEffort)
         } catch {
             return .failure(error)
         }
@@ -113,6 +127,7 @@ public enum ModelSettingsEdit {
         let fields: [WritableKeyPath<ModelSettings, String>] = [
             \.planModel, \.planEffort, \.executeModel, \.executeEffort, \.agyPlanModel,
             \.agyPlanEffort, \.agyExecuteModel, \.agyExecuteEffort, \.agyTaskModel,
+            \.agyExplainerModel, \.agyExplainerEffort,
         ]
         var result = saved
         for field in fields where edited[keyPath: field] != original[keyPath: field] {
```

- [ ] **Step 4: Add the controls to `ModelsSection`**

There is no Claude pair, because explainer tasks always run on agy.

```diff
--- i/ios/Sources/Claudio/SettingsView.swift
+++ w/ios/Sources/Claudio/SettingsView.swift
@@ -198,6 +199,13 @@ struct ModelsSection: View {
             modelControl("agy model", text: $edited.agyExecuteModel, available: available?.agy ?? [])
             effortPicker("agy effort", selection: $edited.agyExecuteEffort, available: available?.efforts.agy ?? [])
         }
+        if edited.supportsExplainer {
+            Group {
+                Text("Explain").font(.subheadline.weight(.semibold))
+                modelControl("agy model", text: $edited.agyExplainerModel, available: available?.agy ?? [])
+                effortPicker("agy effort", selection: $edited.agyExplainerEffort, available: available?.efforts.agy ?? [])
+            }
+        }
         Group {
             Text("Other tasks").font(.subheadline.weight(.semibold))
             modelControl("agy default model", text: $edited.agyTaskModel, available: available?.agy ?? [])
```

- [ ] **Step 5: Run the tests and the app compile check**

```bash
(cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
```

```bash
scripts/check-macos-build
```

Expected: all tests pass, and `Build of target: 'Claudio' complete!`.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/ClaudioCore/ModelSettings.swift \
  ios/Sources/Claudio/SettingsView.swift \
  ios/Tests/ClaudioCoreTests/ModelSettingsTests.swift \
  ios/Tests/ClaudioCoreTests/SettingsSyncTests.swift
git commit -m "feat(ios): set the agy model and effort for explainer tasks" \
  -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 3: The profile's type, rules and route

**Files:**
- Create: `ios/Sources/ClaudioCore/ExplainerSettings.swift`
- Modify: `ios/Sources/ClaudioCore/APIRoutes.swift`
- Test: `ios/Tests/ClaudioCoreTests/ExplainerSettingsTests.swift` (new), `ios/Tests/ClaudioCoreTests/APIRoutesTests.swift`

- [ ] **Step 1: Write the failing tests**

Create `ios/Tests/ClaudioCoreTests/ExplainerSettingsTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Test func explainerSettingsRoundTripKeepsParagraphs() throws {
    let s = try JSON.decoder.decode(ExplainerSettings.self, from: Data(#"{"profile":"Knows Rails.\n\nNew to Swift."}"#.utf8))
    #expect(s.profile == "Knows Rails.\n\nNew to Swift.")
    let body = try #require(JSONSerialization.jsonObject(with: JSON.encoder.encode(s)) as? [String: String])
    #expect(body == ["profile": "Knows Rails.\n\nNew to Swift."])
}

@Test func explainerSettingsTreatAMissingProfileAsEmpty() throws {
    let s = try JSON.decoder.decode(ExplainerSettings.self, from: Data(#"{"extra":1}"#.utf8))
    #expect(s == ExplainerSettings(profile: ""))
}

@Test func profileUpdateTrimsOnlyTheEnds() throws {
    #expect(ExplainerProfileEdit.update(for: "\n One.\n\nTwo. \n").profile == "One.\n\nTwo.")
    // Clearing the profile is a real update: the key must be sent, empty.
    let cleared = try JSON.encoder.encode(ExplainerProfileEdit.update(for: "  \n"))
    #expect(String(data: cleared, encoding: .utf8) == #"{"profile":""}"#)
}

@Test func profileChangesIgnoreBlankSpaceAroundTheText() {
    let saved = ExplainerSettings(profile: "Knows Rails.")
    #expect(!ExplainerProfileEdit.hasChanges("Knows Rails.\n", from: saved))
    #expect(ExplainerProfileEdit.hasChanges("Knows Rails and Go.", from: saved))
    #expect(ExplainerProfileEdit.hasChanges("", from: saved))
}

@Test func anUntouchedProfileFollowsTheServerAndADraftStays() {
    let old = ExplainerSettings(profile: "Old.")
    let new = ExplainerSettings(profile: "New.")
    #expect(ExplainerProfileEdit.following("Old.", from: old, to: new) == "New.")
    #expect(ExplainerProfileEdit.following("My draft.", from: old, to: new) == "My draft.")
}
```

```diff
--- i/ios/Tests/ClaudioCoreTests/APIRoutesTests.swift
+++ w/ios/Tests/ClaudioCoreTests/APIRoutesTests.swift
@@ -42,6 +42,11 @@ import ClaudioCore
     #expect(APIRoutes.agentSettings(base).absoluteString == "http://192.168.1.1:4610/api/settings/agents")
 }
 
+@Test func explainerSettingsRoute() throws {
+    let base = try #require(URL(string: "http://192.168.1.1:4610"))
+    #expect(APIRoutes.explainerSettings(base).absoluteString == "http://192.168.1.1:4610/api/settings/explainer")
+}
+
 @Test func skillsRoute() throws {
     let base = try #require(URL(string: "http://192.168.1.1:4610"))
     #expect(APIRoutes.skills(base).absoluteString == "http://192.168.1.1:4610/api/skills")
```

- [ ] **Step 2: Run the tests to verify they fail**

```bash
(cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
```

Expected: a compile error, `cannot find 'ExplainerSettings' in scope`.

- [ ] **Step 3: Create `ios/Sources/ClaudioCore/ExplainerSettings.swift`**

```swift
import Foundation

/// GET/PUT /api/settings/explainer: a few paragraphs about the user that the runner adds to an
/// explainer task's prompt. Personal, so it stays out of ModelSettings and its events.
public struct ExplainerSettings: Codable, Equatable, Sendable {
    public var profile: String

    public init(profile: String = "") {
        self.profile = profile
    }

    private enum CodingKeys: String, CodingKey {
        case profile
    }

    /// A missing key decodes as an empty profile.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        profile = try c.decodeIfPresent(String.self, forKey: .profile) ?? ""
    }
}

/// The rules of the profile editor in Settings. A draft is the text in the editor.
public enum ExplainerProfileEdit {
    /// What Save sends: the draft without blank space around it. Line breaks inside stay.
    public static func update(for draft: String) -> ExplainerSettings {
        ExplainerSettings(profile: trimmed(draft))
    }

    public static func hasChanges(_ draft: String, from saved: ExplainerSettings) -> Bool {
        trimmed(draft) != trimmed(saved.profile)
    }

    /// The draft after the profile was found changed on the server: an edited draft stays, an
    /// untouched one follows.
    public static func following(_ draft: String, from old: ExplainerSettings, to new: ExplainerSettings) -> String {
        hasChanges(draft, from: old) ? draft : new.profile
    }

    private static func trimmed(_ text: String) -> String {
        text.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
```

- [ ] **Step 4: Add the route**

```diff
--- i/ios/Sources/ClaudioCore/APIRoutes.swift
+++ w/ios/Sources/ClaudioCore/APIRoutes.swift
@@ -142,4 +142,10 @@ public enum APIRoutes {
     public static func agentSettings(_ base: URL) -> URL {
         base.appending(path: "api/settings/agents")
     }
+
+    /// GET: the ExplainerSettings (the user's profile for explainer tasks). PUT the same shape
+    /// to replace it; the server answers what it saved.
+    public static func explainerSettings(_ base: URL) -> URL {
+        base.appending(path: "api/settings/explainer")
+    }
 }
```

- [ ] **Step 5: Run the tests to verify they pass**

```bash
(cd ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test)
```

Expected: all tests pass.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/ClaudioCore/ExplainerSettings.swift \
  ios/Sources/ClaudioCore/APIRoutes.swift \
  ios/Tests/ClaudioCoreTests/ExplainerSettingsTests.swift \
  ios/Tests/ClaudioCoreTests/APIRoutesTests.swift
git commit -m "feat(ios): model the explainer profile and its endpoint" \
  -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 4: The profile editor in Settings

The SwiftUI target has no unit tests in this repo. Its rules were tested in Task 3; here the checks are the compile, the dictation guard and Task 5's look at the running app.

**Files:**
- Create: `ios/Sources/Claudio/ExplainerProfileSection.swift`
- Modify: `ios/Sources/Claudio/APIClient.swift`, `ios/Sources/Claudio/InboxStore.swift`, `ios/Sources/Claudio/SettingsView.swift`, `ios/Sources/Claudio/Mac/MacSettingsView.swift`, `docs/dictation-audit.md`

- [ ] **Step 1: Add the API calls**

```diff
--- i/ios/Sources/Claudio/APIClient.swift
+++ w/ios/Sources/Claudio/APIClient.swift
@@ -288,6 +288,30 @@ struct APIClient: Sendable {
         return try JSON.decoder.decode(AgentSettings.self, from: data)
     }
 
+    /// The profile explainer tasks get, or nil when the server is too old to have it.
+    func explainerSettings() async throws -> ExplainerSettings? {
+        let (data, response) = try await URLSession.shared.data(from: APIRoutes.explainerSettings(baseURL))
+        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
+            return nil
+        }
+        try check(response, data)
+        return try JSON.decoder.decode(ExplainerSettings.self, from: data)
+    }
+
+    /// Replaces the profile (empty clears it); the server answers what it saved.
+    func updateExplainerSettings(_ settings: ExplainerSettings) async throws -> ExplainerSettings {
+        var req = URLRequest(url: APIRoutes.explainerSettings(baseURL))
+        req.httpMethod = "PUT"
+        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
+        req.httpBody = try JSON.encoder.encode(settings)
+        let (data, response) = try await send(req)
+        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
+            throw APIError(message: "This server doesn't support an explainer profile yet. Update claudio-server.")
+        }
+        try check(response, data)
+        return try JSON.decoder.decode(ExplainerSettings.self, from: data)
+    }
+
     /// The task's runs, oldest first. An older server without the route answers 404: no runs.
     func taskRuns(_ id: Int64) async throws -> [TaskRun] {
         try await getOptional([TaskRun].self, APIRoutes.taskRuns(baseURL, id: id)) ?? []
```

```diff
--- i/ios/Sources/Claudio/InboxStore.swift
+++ w/ios/Sources/Claudio/InboxStore.swift
@@ -969,6 +969,16 @@ final class InboxStore {
         try await saveSetting(\.savedAgentSettings) { try await $0.updateAgentSettings(update) }
     }
 
+    /// Settings' Explainer Profile section: nil when the server has no explainer endpoint. Not a
+    /// SavedSetting, because no event carries the profile.
+    func explainerSettings() async throws -> ExplainerSettings? {
+        try await client.explainerSettings()
+    }
+
+    func updateExplainerSettings(_ settings: ExplainerSettings) async throws -> ExplainerSettings {
+        try await client.updateExplainerSettings(settings)
+    }
+
     private func fetchSetting<Value>(
         _ setting: ReferenceWritableKeyPath<InboxStore, SavedSetting<Value>>,
         _ request: (APIClient) async throws -> Value?
```

- [ ] **Step 2: Create `ios/Sources/Claudio/ExplainerProfileSection.swift`**

Three things to keep:

- `.task` runs again whenever the section comes back on screen, so `appeared()` must not reload over an unsaved draft.
- `.unsentInput` stops an app update from quitting over that draft.
- Every answer is dropped if the server URL changed while it was on its way.

```swift
import ClaudioCore
import SwiftUI

/// The paragraphs about the user that explainer tasks get, stored on the server. Its own section,
/// away from Models: it is personal text, not a model knob. Shared with the Mac Settings window.
struct ExplainerProfileSection: View {
    @Environment(InboxStore.self) private var store

    private enum Load { case loading, loaded, unsupported, failed(String) }

    @State private var load = Load.loading
    /// The server `saved` and `draft` belong to.
    @State private var loadedFrom: URL?
    @State private var saved = ExplainerSettings()
    @State private var draft = ""
    @State private var dictating = false
    @State private var saving = false
    @State private var message: String?
    @State private var saveError: String?

    private var hasChanges: Bool { ExplainerProfileEdit.hasChanges(draft, from: saved) }

    var body: some View {
        Section {
            switch load {
            case .loading:
                ProgressView()
            case .unsupported:
                Text("This server doesn't support an explainer profile yet. Update claudio-server to set it here.")
                    .font(.caption).foregroundStyle(.secondary)
            case .failed(let error):
                Text(error).font(.caption).foregroundStyle(.red)
                Button("Retry") { Task { await reload() } }
            case .loaded:
                fields
            }
        } header: {
            Text("Explainer Profile")
        } footer: {
            Text("A few paragraphs about you: what you know well and how you like things explained. Only explainer tasks get it.")
        }
        .unsentInput(saving || hasChanges)
        .task(id: store.serverURL) { await appeared() }
        .task(id: store.connected) { await reconnected() }
    }

    @ViewBuilder private var fields: some View {
        TextEditor(text: $draft)
            .frame(minHeight: 160, maxHeight: 320)
            .accessibilityLabel("Explainer profile")
            .dictation($draft, isRecording: $dictating)
            .disabled(saving)
        Button(saving ? "Saving…" : "Save") { Task { await save() } }
            .disabled(saving || dictating || !hasChanges)
        if let saveError {
            Text(saveError).font(.caption).foregroundStyle(.red)
        }
        if let message {
            Text(message).font(.caption).foregroundStyle(.secondary)
        }
    }

    /// Runs again each time the section comes back on screen, where an unsaved draft must survive.
    private func appeared() async {
        if case .loaded = load, loadedFrom == store.serverURL {
            await refresh()
        } else {
            await reload()
        }
    }

    private func reload() async {
        let server = store.serverURL
        load = .loading
        // Another server's profile, or a draft for it, must not be saved to this one.
        saved = ExplainerSettings()
        draft = ""
        message = nil
        saveError = nil
        do {
            let settings = try await store.explainerSettings()
            guard server == store.serverURL else { return }
            guard let settings else {
                load = .unsupported
                return
            }
            saved = settings
            draft = settings.profile
            loadedFrom = server
            load = .loaded
        } catch {
            guard server == store.serverURL else { return }
            load = .failed("Couldn't load the explainer profile: \(error.localizedDescription)")
        }
    }

    /// The server may have been updated while the connection was down.
    private func reconnected() async {
        guard store.connected else { return }
        switch load {
        case .loading:
            return
        case .failed, .unsupported:
            // Not cancelled with this task, which would leave "cancelled" as the load error.
            Task { await reload() }
        case .loaded:
            await refresh()
        }
    }

    /// Picks up a profile saved on another device. No event reports one, so this runs when the
    /// section appears and when the connection returns; a failure keeps what is shown.
    private func refresh() async {
        let server = store.serverURL
        let before = saved
        // Not while dictating or saving: both write the draft themselves. After a save meanwhile
        // `saved` differs from `before`, and its answer is the newer one.
        guard let fresh = try? await store.explainerSettings(),
              server == store.serverURL, !saving, !dictating, saved == before, fresh != saved
        else { return }
        draft = ExplainerProfileEdit.following(draft, from: saved, to: fresh)
        saved = fresh
        message = "Changed on another device."
    }

    private func save() async {
        let server = store.serverURL
        message = nil
        saveError = nil
        saving = true
        defer { saving = false }
        do {
            let answer = try await store.updateExplainerSettings(ExplainerProfileEdit.update(for: draft))
            guard server == store.serverURL else { return }
            saved = answer
            draft = answer.profile
            message = "Saved. The next explainer task uses it."
        } catch {
            guard server == store.serverURL else { return }
            saveError = "Couldn't save: \(error.localizedDescription)"
        }
    }
}
```

- [ ] **Step 3: Show it on iOS and on the Mac**

```diff
--- i/ios/Sources/Claudio/SettingsView.swift
+++ w/ios/Sources/Claudio/SettingsView.swift
@@ -13,6 +13,7 @@ struct SettingsView: View {
             ServerSection()
             AgentsSection()
             ModelsSection()
+            ExplainerProfileSection()
             VoiceInputSection()
             #if canImport(UIKit)
             notificationsSection
```

```diff
--- i/ios/Sources/Claudio/Mac/MacSettingsView.swift
+++ w/ios/Sources/Claudio/Mac/MacSettingsView.swift
@@ -9,6 +9,7 @@ struct MacSettingsView: View {
             tab("Server", "server.rack") { ServerSection() }
             tab("Agents", "person.3") { AgentsSection() }
             tab("Models", "cpu") { ModelsSection() }
+            tab("Explainer", "text.bubble") { ExplainerProfileSection() }
             NavigationStack { StatisticsView() }
                 .tabItem { Label("Statistics", systemImage: "chart.bar.xaxis") }
             tab("Voice", "mic") { VoiceInputSection() }
```

- [ ] **Step 4: Record the field in the dictation audit**

```diff
--- i/docs/dictation-audit.md
+++ w/docs/dictation-audit.md
@@ -22,6 +22,7 @@ Date: 2026-12-22. Scope: every `TextField`, `TextEditor`, `SecureField` and `.se
 | Settings, mema (`SettingsView.swift:92`) | mema URL | no | no | no: URL |
 | Settings, mema (`SettingsView.swift:98`) | Token (`SecureField`) | no | no | no: secret |
 | Settings, models (`SettingsView.swift:204`) | Default model name (shown when the server lists no models) | no | no | no: identifier |
+| Settings, Explainer Profile (`ExplainerProfileSection.swift`) | Profile | n/a (new) | yes | yes: free text |
 | Settings, agents (`SettingsView.swift:315`) | Max agents (`Stepper`, not a text field) | n/a | n/a | no: number |
 
 The only gap was the Fix this problem instructions field; it now has `.dictation($instructions)`,
```

- [ ] **Step 5: Run the dictation guard and the app compile check**

```bash
scripts/check-dictation
```

```bash
scripts/check-macos-build
```

Expected: the first prints nothing and exits 0; the second ends with `Build of target: 'Claudio' complete!`.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/Claudio/ExplainerProfileSection.swift \
  ios/Sources/Claudio/APIClient.swift \
  ios/Sources/Claudio/InboxStore.swift \
  ios/Sources/Claudio/SettingsView.swift \
  ios/Sources/Claudio/Mac/MacSettingsView.swift \
  docs/dictation-audit.md
git commit -m "feat(ios): edit the explainer profile in Settings" \
  -m "Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>"
```

---

### Task 5: Verify the whole change

- [ ] **Step 1: Run the pre-merge gate**

```bash
.claudio/check
```

Expected: exit 0. It includes the core tests, the dictation guard and the macOS compile check.

- [ ] **Step 2: Build the iOS app**

```bash
ios/build.sh
```

Expected: `Wrote to .../ios/xtool/Claudio.app`.

- [ ] **Step 3: Check that the tree is clean**

```bash
git status --short
```

Expected: no output.

- [ ] **Step 4: Check the running app once plan 1 is on the server**

This needs a device or a Mac with the new build. If you have neither, say in your summary that it was not done.

- Settings > Models has an "Explain" group; saving a model and reopening Settings shows it again.
- Settings > Explainer Profile saves two paragraphs with the blank line between them, and saving it empty clears it.
- An unsaved draft is still there after switching to another tab and back.
- An explainer task has the speech-bubble badge on the graph, and its details say "explainer".
- Against a server without plan 1, there is no "Explain" group, the profile section shows the "update claudio-server" note, and the other settings still save.
