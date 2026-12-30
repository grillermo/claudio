# Project Cards View (Plan 1: Server API, Core Data & Carousel Logic) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement the server `GET /api/projects` endpoint, Swift decoding/client/store wiring with 404 fallback, and all `ClaudioCore` Project Cards grouping, Proposal C 5-segment lifecycle track, stage/CTA derivation, carousel ordering/stability, sorting, and filtering logic with full Go and Swift core unit tests.

**Architecture:** The Go server adds `Store.ListAllProjects()` and `GET /api/projects` reusing `queryProjects` so every project across all apps carries its derived status (`draft`, `active`, `done`) and `approved` flag. On the Swift side, `ClaudioCore` decodes `ClaudioTask.revisionReviewId`, adds `APIRoutes.allProjects`, and owns all pure card-building, Proposal C 5-segment track mapping, carousel ordering/selection, sorting, and filter logic in `ProjectCards.swift` so Linux `swift test` covers it exhaustively. `APIClient.allProjects()` and `InboxStore` load projects on `refresh()`, `syncApps()`, and `refreshApps(_:)` with a 404 fallback derived from loaded tasks for older servers.

**Tech Stack:** Go 1.22+ (`net/http`, SQLite `database/sql`), Swift 6 (`ClaudioCore` Foundation + Swift Testing, `Claudio` `@Observable` store).

---

## Scope & Handoff to Plan 2

**This plan (Plan 1 of 2)** covers data, API, store loading, and pure `ClaudioCore` logic only:
- **Spec §7:** `GET /api/projects` (`internal/store/projects.go`, `internal/api/projects.go`, `internal/api/api.go`), `ClaudioTask.revisionReviewId` (`ios/Sources/ClaudioCore/GraphModels.swift`), `APIRoutes.allProjects` (`ios/Sources/ClaudioCore/APIRoutes.swift`), `APIClient.allProjects()` (`ios/Sources/Claudio/APIClient.swift`), and `InboxStore` project loading + 404 fallback (`ios/Sources/Claudio/InboxStore.swift`).
- **Spec §§3, 4, 5 + Proposal C (`proposal-c.png`):** All grouping, stage derivation, Proposal C 5-segment lifecycle track (`Draft → Plan → Run → Deploy → Done`), color tokens, server-driven CTAs and context-menu secondary actions, carousel pages with stable IDs and deterministic 1–10 priority ordering, selected-page fallback, `lastActivityAt` sorting, and filter chips/counts in `ios/Sources/ClaudioCore/ProjectCards.swift`.
- **Spec §8 (Go & Swift Core):** Unit tests run via `go test -race ./...` and `cd ios && CLAUDIO_CORE_ONLY=1 swift test`.

**Plan 2 (written later)** owns all UI and navigation changes (do **not** touch these in Plan 1):
- `AppTab.cards` in `ios/Sources/ClaudioCore/InboxGrouping.swift` and iOS tab bar wiring in `ios/Sources/Claudio/InboxView.swift`.
- `SidebarItem.cards` in `ios/Sources/ClaudioCore/MacNavigation.swift` and Mac sidebar/split-view wiring in `ios/Sources/Claudio/Mac/MacSidebar.swift` and `MacRootView.swift`.
- All Proposal C SwiftUI card views, horizontal inner-slide carousel, filter chip strip, grid layouts, context menus, and CTA action dispatchers.

### Public Interface Contract for Plan 2

Plan 2 depends on the following public `ClaudioCore` symbols and `InboxStore` properties defined in this plan:

| Location | Symbol | Purpose in Plan 2 |
|---|---|---|
| `ClaudioCore/GraphModels.swift` | `ClaudioTask.revisionReviewId: Int64?` | Decoded `revision_review_id` used to link revision reviews and suppress Approve. |
| `ClaudioCore/APIRoutes.swift` | `APIRoutes.allProjects(_:)` | `GET /api/projects` URL builder. |
| `ClaudioCore/ProjectCards.swift` | `ProjectCardColor` | Semantic color tokens (`.red`, `.orange`, `.purple`, `.gray`, `.blue`, `.indigo`, `.teal`, `.green`) mapped to SwiftUI `Color`. |
| `ClaudioCore/ProjectCards.swift` | `ProjectTrackStep` | 5 ordered Proposal C track milestones: `.draft`, `.plan`, `.run`, `.deploy`, `.done` with `.title`. |
| `ClaudioCore/ProjectCards.swift` | `ProjectTrackSegment` & `ProjectTrackSegment.State` | Per-segment state (`.completed`, `.active(ProjectCardColor)`, `.pending`) for rendering the 5-bar progress track. |
| `ClaudioCore/ProjectCards.swift` | `ProjectCardStage` | All 11 stages (`.needsReview`, `.question`, `.review`, `.draft`, `.placing`, `.deploying`, `.planning`, `.running`, `.merging`, `.queued`, `.done`) with `.label`, `.color`, `.symbol`, `.priority`, `.isActive`, `.trackStep`, `.trackSegments`. |
| `ClaudioCore/ProjectCards.swift` | `ProjectCardCTA` & `ProjectCardCTA.Emphasis` | Exhaustive CTA enum (`.transition`, `.approveProject`, `.answerTask`, `.answerQuestion`, `.openReview`, `.openTask`, `.followUp`) with `.title`, `.emphasis` (`.prominent(ProjectCardColor)` / `.secondary`), `.isApprove`, `.transitionTrigger`. |
| `ClaudioCore/ProjectCards.swift` | `ProjectCardPage` | One inner slide with stable `.id`, `.stage`, `.stageLabel`, `.title`, `.cta`, `.route`, `.task`, `.review`, `.questions`, `.draftCount`, `.isBeingPlaced`, `.orchestratorError`, `.isForced`, `.secondaryActions`, `.tmuxSession`, `.isDashedBorder`, `.usesProgressSpinner`, `.trackSegments`, `.needsUserAttention`. |
| `ClaudioCore/ProjectCards.swift` | `ProjectCard` | One card with stable `.id`, `.appName`, `.app`, `.projectId`, `.projectTitle`, `.pages`, `.lastActivityAt`, `.sortID`, `.isStandalone`, `.isMultiPage`, `.primaryPage`, `ProjectCard.standaloneLabel`, `resolvedPageID(selected:)`, `resolvedPage(selected:)`, `resolvedPageIndex(selected:)`, `ProjectCard.reconcileSelections(_:for:)`. |
| `ClaudioCore/ProjectCards.swift` | `ProjectCardFilter` | Filter chips (`.all`, `.needsMe`, `.active`, `.done`) with `.title`, `matches(_:)`, `filter(_:)`, `ProjectCardFilter.counts(for:)`. |
| `ClaudioCore/ProjectCards.swift` | `ProjectCardBuilder` | `build(projects:tasks:openQuestions:reviews:projectTitles:)`, `fallbackProjects(from:titles:)`, `stage(for:)`, `cta(for:stage:)`, `secondaryActions(for:primaryCTA:)`. |
| `Claudio/APIClient.swift` | `APIClient.allProjects() async throws -> [Project]?` | Fetches `GET /api/projects`; returns `nil` on HTTP 404. |
| `Claudio/InboxStore.swift` | `InboxStore.projects: [Project]` | All projects across apps (or 404 fallback projects derived from `tasks`), updated on `refresh()`, `syncApps()`, `refreshApps(_:)`. |
| `Claudio/InboxStore.swift` | `InboxStore.projectCards: [ProjectCard]` | Live newest-first `[ProjectCard]` array ready for the Cards grid and filter chips. |

---

## File Map

| File | Responsibility |
|---|---|
| `internal/store/projects.go` | Add `ListAllProjects()` via shared `queryProjectsOrdered(where, order, args...)`. |
| `internal/store/projects_test.go` | Unit tests for `ListAllProjects` (empty, multi-app, derived statuses, `approved`, cancelled tasks ignored). |
| `internal/api/projects.go` | Add `listAllProjects` HTTP handler. |
| `internal/api/api.go` | Register `GET /api/projects`. |
| `internal/api/projects_test.go` | HTTP test for `GET /api/projects` (200 JSON array, fields, ordering, non-interference with existing project routes). |
| `ios/Sources/ClaudioCore/GraphModels.swift` | Add `revisionReviewId: Int64?` to `ClaudioTask`. |
| `ios/Sources/ClaudioCore/APIRoutes.swift` | Add `APIRoutes.allProjects(_:)`. |
| `ios/Sources/ClaudioCore/ProjectCards.swift` | All card types, Proposal C 5-segment track mapping, stage/CTA derivation, grouping, carousel ordering/stability, sorting, filtering, and 404 fallback builder. |
| `ios/Tests/ClaudioCoreTests/TaskActionsDecodingTests.swift` | Tests decoding `ClaudioTask` with and without `revision_review_id`. |
| `ios/Tests/ClaudioCoreTests/APIRoutesTests.swift` | Test `APIRoutes.allProjects(_:)`. |
| `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift` | Full unit test suite for Sections 3, 4, 5, Proposal C track, and 404 fallback. |
| `ios/Sources/Claudio/APIClient.swift` | Add `allProjects() async throws -> [Project]?` with 404 handling. |
| `ios/Sources/Claudio/InboxStore.swift` | Store `projects`, expose `projectCards`, fetch in `refresh()`, `syncApps()`, `refreshApps(_:)`, with 404 fallback from `tasks`. |

---

### Task 1: Add `Store.ListAllProjects` across all apps

**Files:**
- Modify: `internal/store/projects.go:70-75` and `internal/store/projects.go:246-277`
- Test: `internal/store/projects_test.go`

- [ ] **Step 1: Write the failing store test in `internal/store/projects_test.go`**

Append `TestListAllProjects` to the end of `internal/store/projects_test.go`:

```go
func TestListAllProjects(t *testing.T) {
	s, _ := newStore(t)

	// Empty database returns an empty, non-nil slice so JSON encodes as [].
	empty, err := s.ListAllProjects()
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty db: want non-nil empty slice, got %#v, %v", empty, err)
	}

	pDraft := newProject(t, s, "claudio", "Draft Feature")
	pActive := newProject(t, s, "mema", "Active Feature")
	pDone := newProject(t, s, "claudio", "Done Feature")

	addTask := func(app string, projectID int64, kind, status string) {
		t.Helper()
		tk, err := s.CreateTask(model.CreateTaskRequest{
			App: app, Prompt: "go", Kind: kind, ProjectID: &projectID,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, status, tk.ID); err != nil {
			t.Fatal(err)
		}
	}

	// pDraft: draft task + cancelled task (cancelled must be ignored).
	addTask("claudio", pDraft.ID, model.TaskKindTask, model.TaskStatusDraft)
	addTask("claudio", pDraft.ID, model.TaskKindTask, model.TaskStatusCancelled)

	// pActive: approved project with running work + queued deploy.
	addTask("mema", pActive.ID, model.TaskKindTask, model.TaskStatusDraft)
	if _, err := s.ApproveProject(pActive.ID); err != nil {
		t.Fatal(err)
	}
	addTask("mema", pActive.ID, model.TaskKindTask, model.TaskStatusRunning)
	addTask("mema", pActive.ID, model.TaskKindDeploy, model.TaskStatusQueued)

	// pDone: all work done + deploy done + cancelled task ignored.
	addTask("claudio", pDone.ID, model.TaskKindTask, model.TaskStatusDone)
	addTask("claudio", pDone.ID, model.TaskKindDeploy, model.TaskStatusDone)
	addTask("claudio", pDone.ID, model.TaskKindTask, model.TaskStatusCancelled)

	got, err := s.ListAllProjects()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 projects, got %d: %+v", len(got), got)
	}
	// Ordered newest first (id DESC).
	if got[0].ID != pDone.ID || got[1].ID != pActive.ID || got[2].ID != pDraft.ID {
		t.Fatalf("order: got ids [%d, %d, %d], want [%d, %d, %d]",
			got[0].ID, got[1].ID, got[2].ID, pDone.ID, pActive.ID, pDraft.ID)
	}
	if got[0].App != "claudio" || got[0].Status != model.ProjectStatusDone || got[0].Approved {
		t.Errorf("pDone: %+v", got[0])
	}
	if got[1].App != "mema" || got[1].Status != model.ProjectStatusActive || !got[1].Approved {
		t.Errorf("pActive: %+v", got[1])
	}
	if got[2].App != "claudio" || got[2].Status != model.ProjectStatusDraft || got[2].Approved {
		t.Errorf("pDraft: %+v", got[2])
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -race ./internal/store -run TestListAllProjects`
Expected: FAIL to compile with `s.ListAllProjects undefined (type *Store has no field or method ListAllProjects)`.

- [ ] **Step 3: Implement `ListAllProjects` and `queryProjectsOrdered` in `internal/store/projects.go`**

In `internal/store/projects.go`, right after `ListProjects` (lines 70–72), add `ListAllProjects`:

```go
// ListProjects returns an app's projects, oldest first.
func (s *Store) ListProjects(app string) ([]model.Project, error) {
	return s.queryProjects(`WHERE p.app=?`, app)
}

// ListAllProjects returns every project across all apps, newest first (id DESC), with each
// project's derived status and approved flag.
func (s *Store) ListAllProjects() ([]model.Project, error) {
	return s.queryProjectsOrdered("", "p.id DESC")
}
```

In `internal/store/projects.go`, refactor `queryProjects` (lines 246–277) so existing callers keep `ORDER BY p.id ASC` while `ListAllProjects` shares the exact same SQL aggregation with `ORDER BY p.id DESC`:

```go
func (s *Store) queryProjects(where string, args ...any) ([]model.Project, error) {
	return s.queryProjectsOrdered(where, "p.id ASC", args...)
}

func (s *Store) queryProjectsOrdered(where, order string, args ...any) ([]model.Project, error) {
	rows, err := s.db.Query(`SELECT p.id, p.app, p.title, p.spec_path, p.status, p.linked_project_id, p.approved, p.created_at,
		COUNT(t.id),
		COUNT(CASE WHEN t.status='draft' OR (t.status='on_hold' AND t.prev_status='draft') THEN 1 END),
		COUNT(CASE WHEN t.kind!='deploy' THEN 1 END),
		COUNT(CASE WHEN t.kind!='deploy' AND t.status='done' THEN 1 END),
		COUNT(CASE WHEN t.kind='deploy' AND t.status='done' THEN 1 END)
		FROM projects p LEFT JOIN tasks t ON t.project_id=p.id AND t.status!='cancelled'
		`+where+` GROUP BY p.id ORDER BY `+order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Project{}
	for rows.Next() {
		var p model.Project
		var linked sql.NullInt64
		var created int64
		var n projectTaskCounts
		if err := rows.Scan(&p.ID, &p.App, &p.Title, &p.SpecPath, &p.Status, &linked, &p.Approved, &created,
			&n.live, &n.draft, &n.work, &n.workDone, &n.deployDone); err != nil {
			return nil, err
		}
		if linked.Valid {
			p.LinkedProjectID = &linked.Int64
		}
		p.CreatedAt = time.UnixMilli(created)
		if status, ok := projectStatus(n); ok {
			p.Status = status
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
```

- [ ] **Step 4: Run store tests to verify they pass**

Run: `go test -race ./internal/store -run 'Test.*Project'`
Expected: PASS (including `TestListAllProjects` and all existing project tests).

- [ ] **Step 5: Commit**

```bash
git add internal/store/projects.go internal/store/projects_test.go
git commit -m "store: add ListAllProjects across all apps"
```

---

### Task 2: Add `GET /api/projects` HTTP endpoint

**Files:**
- Modify: `internal/api/projects.go:14-21`
- Modify: `internal/api/api.go:93-98`
- Test: `internal/api/projects_test.go`

- [ ] **Step 1: Write the failing HTTP test in `internal/api/projects_test.go`**

Append `TestListAllProjectsRoute` to the end of `internal/api/projects_test.go`:

```go
func TestListAllProjectsRoute(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	// Empty DB returns 200 [].
	var empty []model.Project
	getJSON(t, srv.URL+"/api/projects", &empty)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("want [], got %#v", empty)
	}

	p1, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Cards", SpecPath: "docs/cards.md"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p1.ID}); err != nil {
		t.Fatal(err)
	}

	p2, err := st.CreateProject(model.CreateProjectRequest{App: "mema", Title: "Dictation"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(model.CreateTaskRequest{App: "mema", Prompt: "go", ProjectID: &p2.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveProject(p2.ID); err != nil {
		t.Fatal(err)
	}

	var list []model.Project
	getJSON(t, srv.URL+"/api/projects", &list)
	if len(list) != 2 {
		t.Fatalf("want 2 projects, got %+v", list)
	}
	// Ordered id DESC.
	if list[0].ID != p2.ID || list[0].App != "mema" || list[0].Title != "Dictation" ||
		list[0].Status != model.ProjectStatusActive || !list[0].Approved {
		t.Fatalf("first project: %+v", list[0])
	}
	if list[1].ID != p1.ID || list[1].App != "claudio" || list[1].Title != "Cards" ||
		list[1].SpecPath != "docs/cards.md" || list[1].Status != model.ProjectStatusDraft || list[1].Approved {
		t.Fatalf("second project: %+v", list[1])
	}

	// Single-project route still resolves by id.
	var one model.Project
	getJSON(t, fmt.Sprintf("%s/api/projects/%d", srv.URL, p1.ID), &one)
	if one.ID != p1.ID {
		t.Fatalf("single project: %+v", one)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -race ./internal/api -run TestListAllProjectsRoute`
Expected: FAIL (`GET .../api/projects` returns 404).

- [ ] **Step 3: Add `listAllProjects` handler and register `GET /api/projects`**

In `internal/api/projects.go`, add `listAllProjects` right below `listProjects`:

```go
func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListProjects(r.PathValue("app"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ps)
}

func (s *Server) listAllProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListAllProjects()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ps)
}
```

In `internal/api/api.go`, right after `mux.HandleFunc("GET /api/apps/{app}/projects", s.listProjects)` (line 93), register `GET /api/projects`:

```go
	mux.HandleFunc("GET /api/apps/{app}/projects", s.listProjects)
	mux.HandleFunc("GET /api/projects", s.listAllProjects)
	// A project's id, not an app name. It does not clash with the old routes above, which
	// all have one more path segment (graph, orchestrate, suggestions).
	mux.HandleFunc("GET /api/projects/{id}", s.getProject)
```

- [ ] **Step 4: Run the full Go test suite**

Run: `go test -race ./...`
Expected: PASS across all Go packages with zero race warnings.

- [ ] **Step 5: Commit**

```bash
git add internal/api/projects.go internal/api/api.go internal/api/projects_test.go
git commit -m "api: add GET /api/projects endpoint across all apps"
```

---

### Task 3: Decode `revision_review_id` on `ClaudioTask` and add `APIRoutes.allProjects`

**Files:**
- Modify: `ios/Sources/ClaudioCore/GraphModels.swift:90-222`
- Modify: `ios/Sources/ClaudioCore/APIRoutes.swift:59-64`
- Test: `ios/Tests/ClaudioCoreTests/TaskActionsDecodingTests.swift`
- Test: `ios/Tests/ClaudioCoreTests/APIRoutesTests.swift`

- [ ] **Step 1: Write the failing Swift tests**

Append to `ios/Tests/ClaudioCoreTests/TaskActionsDecodingTests.swift`:

```swift
@Test func taskDecodesRevisionReviewIdWhenPresentAndNilWhenAbsent() throws {
    let withReview = """
    {\(base),"status":"draft","display_status":"draft","revision_review_id":42}
    """
    let decoded = try JSON.decoder.decode(ClaudioTask.self, from: Data(withReview.utf8))
    #expect(decoded.revisionReviewId == 42)

    let withoutReview = "{\(base),\"status\":\"draft\"}"
    let plain = try JSON.decoder.decode(ClaudioTask.self, from: Data(withoutReview.utf8))
    #expect(plain.revisionReviewId == nil)
}
```

Append to `ios/Tests/ClaudioCoreTests/APIRoutesTests.swift`:

```swift
@Test func allProjectsRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.allProjects(base).absoluteString == "http://192.168.1.1:4610/api/projects")
    let trailing = try #require(URL(string: "http://192.168.1.1:4610/"))
    #expect(APIRoutes.allProjects(trailing).absoluteString == "http://192.168.1.1:4610/api/projects")
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter 'taskDecodesRevisionReviewId|allProjectsRoute'`
Expected: FAIL to compile (`value of type 'ClaudioTask' has no member 'revisionReviewId'` and `type 'APIRoutes' has no member 'allProjects'`).

- [ ] **Step 3: Implement `ClaudioTask.revisionReviewId` and `APIRoutes.allProjects`**

In `ios/Sources/ClaudioCore/GraphModels.swift`, update `ClaudioTask`:

1. Right after `public var revision: Int64?` (line 93), add:

```swift
    /// The review of a proposed project revision that this draft waits on; while set, the draft
    /// cannot be approved and links directly to that review on its project card.
    public var revisionReviewId: Int64?
```

2. In `ClaudioTask.init(...)` (lines 125–169), add the defaulted `revisionReviewId` parameter and assignment right after `revision`:

```swift
        placementOrder: Int64? = nil,
        beingPlaced: Bool = false,
        revision: Int64? = nil,
        revisionReviewId: Int64? = nil
    ) {
```

and at the bottom of `init(...)`:

```swift
        self.placementOrder = placementOrder
        self.beingPlaced = beingPlaced
        self.revision = revision
        self.revisionReviewId = revisionReviewId
    }
```

3. In `ClaudioTask.CodingKeys` (line 180), add `revisionReviewId`:

```swift
        case agent, modelRequested, modelObserved, priority, forced, placementOrder, beingPlaced, revision
        case revisionReviewId
```

4. In `ClaudioTask.init(from decoder: Decoder)` (after line 219), decode it:

```swift
        revision = try c.decodeIfPresent(Int64.self, forKey: .revision)
        revisionReviewId = try c.decodeIfPresent(Int64.self, forKey: .revisionReviewId)
```

In `ios/Sources/ClaudioCore/APIRoutes.swift`, right after `projects(_ base: URL, app: String)` (line 62), add:

```swift
    /// GET: every project across all apps ([Project]), newest first, for the Cards view.
    public static func allProjects(_ base: URL) -> URL {
        base.appending(path: "api/projects")
    }
```

- [ ] **Step 4: Run Swift core tests to verify they pass**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/GraphModels.swift ios/Sources/ClaudioCore/APIRoutes.swift \
        ios/Tests/ClaudioCoreTests/TaskActionsDecodingTests.swift ios/Tests/ClaudioCoreTests/APIRoutesTests.swift
git commit -m "core: decode ClaudioTask.revisionReviewId and add APIRoutes.allProjects"
```

---

### Task 4: Define Project Card types, Proposal C 5-segment track, page selection stability, and filter chips

**Files:**
- Create: `ios/Sources/ClaudioCore/ProjectCards.swift`
- Create: `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift`

**Proposal C 5-segment lifecycle track mapping** (verified against `docs/superpowers/specs/images/project-cards/proposal-c.png`):

The 5 segments from left to right are **Draft** (0), **Plan** (1), **Run** (2), **Deploy** (3), **Done** (4). Every segment before the stage's active step is `.completed` (filled green), the active step is `.active(stage.color)` (highlighted in the stage's color), and every segment after it is `.pending` (muted gray):

| Stage | Active step | Filled green (`.completed`) | Highlighted (`.active`) | Unfilled (`.pending`) |
|---|---|---|---|---|
| `.draft` | `.draft` (0) | — | Draft (`.gray`) | Plan, Run, Deploy, Done |
| `.placing` | `.draft` (0) | — | Draft (`.gray`) | Plan, Run, Deploy, Done |
| `.review` | `.plan` (1) | Draft | Plan (`.purple`) | Run, Deploy, Done |
| `.queued` | `.plan` (1) | Draft | Plan (`.blue`) | Run, Deploy, Done |
| `.planning` | `.plan` (1) | Draft | Plan (`.indigo`) | Run, Deploy, Done |
| `.running` | `.run` (2) | Draft, Plan | Run (`.indigo`) | Deploy, Done |
| `.merging` | `.run` (2) | Draft, Plan | Run (`.teal`) | Deploy, Done |
| `.question` | `.run` (2) | Draft, Plan | Run (`.orange`) | Deploy, Done |
| `.needsReview` | `.run` (2) | Draft, Plan | Run (`.red`) | Deploy, Done |
| `.deploying` | `.deploy` (3) | Draft, Plan, Run | Deploy (`.teal`) | Done |
| `.done` | `.done` (4) | Draft, Plan, Run, Deploy | Done (`.green`) | — |

- [ ] **Step 1: Write failing tests for stages, Proposal C 5-segment track, CTAs, page selection stability, and filters**

Create `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift`:

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct ProjectCardsTests {
    // MARK: - Stage Metadata & Proposal C 5-Segment Track

    @Test func everyStageHasExpectedColorSymbolLabelPriorityAndProposalCTrack() {
        typealias Seg = ProjectTrackSegment.State
        let expected: [(
            stage: ProjectCardStage,
            label: String,
            color: ProjectCardColor,
            symbol: String,
            priority: Int,
            isActive: Bool,
            trackStep: ProjectTrackStep,
            segments: [Seg]
        )] = [
            (
                .needsReview, "Needs review", .red, "exclamationmark.triangle.fill", 1, false, .run,
                [.completed, .completed, .active(.red), .pending, .pending]
            ),
            (
                .question, "Question", .orange, "questionmark.circle.fill", 2, false, .run,
                [.completed, .completed, .active(.orange), .pending, .pending]
            ),
            (
                .review, "Review", .purple, "doc.text.fill", 3, false, .plan,
                [.completed, .active(.purple), .pending, .pending, .pending]
            ),
            (
                .draft, "Draft", .gray, "pencil", 4, false, .draft,
                [.active(.gray), .pending, .pending, .pending, .pending]
            ),
            (
                .placing, "Placing…", .gray, "sparkles", 5, true, .draft,
                [.active(.gray), .pending, .pending, .pending, .pending]
            ),
            (
                .deploying, "Deploying", .teal, "shippingbox.fill", 6, true, .deploy,
                [.completed, .completed, .completed, .active(.teal), .pending]
            ),
            (
                .planning, "Planning", .indigo, "doc.text", 7, true, .plan,
                [.completed, .active(.indigo), .pending, .pending, .pending]
            ),
            (
                .running, "Running", .indigo, "play.circle.fill", 7, true, .run,
                [.completed, .completed, .active(.indigo), .pending, .pending]
            ),
            (
                .merging, "Merging…", .teal, "play.circle.fill", 8, true, .run,
                [.completed, .completed, .active(.teal), .pending, .pending]
            ),
            (
                .queued, "Queued", .blue, "clock.fill", 9, true, .plan,
                [.completed, .active(.blue), .pending, .pending, .pending]
            ),
            (
                .done, "Done", .green, "checkmark.circle.fill", 10, false, .done,
                [.completed, .completed, .completed, .completed, .active(.green)]
            ),
        ]

        #expect(expected.count == ProjectCardStage.allCases.count)
        #expect(ProjectTrackStep.allCases.map(\.title) == ["Draft", "Plan", "Run", "Deploy", "Done"])

        for row in expected {
            #expect(row.stage.label == row.label)
            #expect(row.stage.color == row.color)
            #expect(row.stage.symbol == row.symbol)
            #expect(row.stage.priority == row.priority)
            #expect(row.stage.isActive == row.isActive)
            #expect(row.stage.trackStep == row.trackStep)
            #expect(row.stage.trackSegments.map(\.step) == ProjectTrackStep.allCases)
            #expect(row.stage.trackSegments.map(\.state) == row.segments)
        }
    }

    @Test func ctaPropertiesMatchProposalCButtons() {
        let retry = ProjectCardCTA.transition(taskID: 1, trigger: "retry_merge", title: "Retry merge", emphasis: .prominent(.red))
        #expect(retry.title == "Retry merge")
        #expect(retry.emphasis == .prominent(.red))
        #expect(!retry.isApprove)
        #expect(retry.transitionTrigger == "retry_merge")

        let approveStandalone = ProjectCardCTA.transition(taskID: 2, trigger: "approve", title: "Approve", emphasis: .prominent(.blue))
        #expect(approveStandalone.isApprove)
        #expect(approveStandalone.transitionTrigger == "approve")

        let approveProject = ProjectCardCTA.approveProject(projectID: 3, app: "claudio", taskIDs: [10, 11])
        #expect(approveProject.title == "Approve project")
        #expect(approveProject.emphasis == .prominent(.blue))
        #expect(approveProject.isApprove)
        #expect(approveProject.transitionTrigger == nil)

        let answer = ProjectCardCTA.answerTask(taskID: 4, questionIDs: [9])
        #expect(answer.title == "Answer")
        #expect(answer.emphasis == .prominent(.orange))

        let openReview = ProjectCardCTA.openReview(reviewID: 5)
        #expect(openReview.title == "Open review")
        #expect(openReview.emphasis == .prominent(.purple))

        let openTask = ProjectCardCTA.openTask(taskID: 6)
        #expect(openTask.title == "Open task")
        #expect(openTask.emphasis == .secondary)

        let followUp = ProjectCardCTA.followUp(taskID: 7)
        #expect(followUp.title == "Follow up")
        #expect(followUp.emphasis == .secondary)
    }

    @Test func pageSelectionKeepsExistingPageAndFallsBackToFirstWhenRemoved() {
        let p1 = ProjectCardPage(
            id: "question-task:10", stage: .question, title: "Q",
            cta: .answerTask(taskID: 10, questionIDs: [1]), route: .task(10)
        )
        let p2 = ProjectCardPage(
            id: "task:11", stage: .running, title: "Run",
            cta: .openTask(taskID: 11), route: .taskDetail(11)
        )
        let cardBefore = ProjectCard(
            id: "project:1", appName: "claudio", app: "claudio",
            projectId: 1, projectTitle: "Alpha",
            pages: [p1, p2], lastActivityAt: Date(timeIntervalSince1970: 100), sortID: 1
        )

        #expect(cardBefore.resolvedPageID(selected: nil) == "question-task:10")
        #expect(cardBefore.resolvedPageID(selected: "task:11") == "task:11")
        #expect(cardBefore.resolvedPage(selected: "task:11")?.id == "task:11")
        #expect(cardBefore.resolvedPageIndex(selected: "task:11") == 1)

        // When page 1 (question) is answered and removed, page 2 stays pinned if selected;
        // if page 1 was selected and disappears, selection falls back to the new page 1.
        let cardAfter = ProjectCard(
            id: "project:1", appName: "claudio", app: "claudio",
            projectId: 1, projectTitle: "Alpha",
            pages: [p2], lastActivityAt: Date(timeIntervalSince1970: 200), sortID: 1
        )
        #expect(cardAfter.resolvedPageID(selected: "task:11") == "task:11")
        #expect(cardAfter.resolvedPageIndex(selected: "task:11") == 0)
        #expect(cardAfter.resolvedPageID(selected: "question-task:10") == "task:11")
        #expect(cardAfter.resolvedPageIndex(selected: "question-task:10") == 0)

        let reconciled = ProjectCard.reconcileSelections(
            ["project:1": "question-task:10", "project:999": "task:999"],
            for: [cardAfter]
        )
        #expect(reconciled == ["project:1": "task:11"])
    }

    @Test func filterPredicatesAndCountsFollowSpecRules() {
        func makeCard(_ id: String, pages: [ProjectCardPage]) -> ProjectCard {
            ProjectCard(
                id: id, appName: "claudio", app: "claudio",
                projectId: nil, projectTitle: nil,
                pages: pages, lastActivityAt: Date(timeIntervalSince1970: 10), sortID: 1
            )
        }

        // Needs me AND Active (Question page 1 + Running page 2).
        let multi = makeCard("project:1", pages: [
            ProjectCardPage(id: "question-task:1", stage: .question, title: "Q", cta: .answerTask(taskID: 1, questionIDs: [1]), route: .task(1)),
            ProjectCardPage(id: "task:2", stage: .running, title: "R", cta: .openTask(taskID: 2), route: .taskDetail(2)),
        ])
        // Needs me only (approvable Draft).
        let approvableDraft = makeCard("project:2", pages: [
            ProjectCardPage(id: "project-drafts:2", stage: .draft, title: "D", cta: .approveProject(projectID: 2, app: "claudio", taskIDs: [3]), route: .taskDetail(3)),
        ])
        // Draft WITHOUT Approve button (e.g. awaiting revision review): in All only, NOT Needs me.
        let unapprovableDraft = makeCard("project:3", pages: [
            ProjectCardPage(id: "project-drafts:3", stage: .draft, title: "D", cta: .openTask(taskID: 4), route: .taskDetail(4)),
        ])
        // Active only (Placing).
        let placing = makeCard("task:5", pages: [
            ProjectCardPage(id: "task:5", stage: .placing, title: "P", cta: .openTask(taskID: 5), route: .taskDetail(5)),
        ])
        // Done only.
        let done = makeCard("project:4", pages: [
            ProjectCardPage(id: "task:6", stage: .done, title: "Done", cta: .followUp(taskID: 6), route: .taskDetail(6)),
        ])

        let all = [multi, approvableDraft, unapprovableDraft, placing, done]
        #expect(ProjectCardFilter.all.filter(all).map(\.id) == ["project:1", "project:2", "project:3", "task:5", "project:4"])
        #expect(ProjectCardFilter.needsMe.filter(all).map(\.id) == ["project:1", "project:2"])
        #expect(ProjectCardFilter.active.filter(all).map(\.id) == ["project:1", "task:5"])
        #expect(ProjectCardFilter.done.filter(all).map(\.id) == ["project:4"])

        let counts = ProjectCardFilter.counts(for: all)
        #expect(counts == [.all: 5, .needsMe: 2, .active: 2, .done: 1])
    }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ProjectCardsTests`
Expected: FAIL to compile (`cannot find type 'ProjectCardStage' in scope`).

- [ ] **Step 3: Create `ios/Sources/ClaudioCore/ProjectCards.swift` with the core types, Proposal C track, selection helpers, and filters**

```swift
import Foundation

/// Semantic color token for Project Cards stages, track segments, and prominent CTA buttons.
/// SwiftUI views in the app target map each case to the matching Inbox / Graph color.
public enum ProjectCardColor: String, CaseIterable, Hashable, Sendable {
    case red
    case orange
    case purple
    case gray
    case blue
    case indigo
    case teal
    case green
}

/// The five milestones of Proposal C's horizontal lifecycle track, left to right.
public enum ProjectTrackStep: Int, CaseIterable, Hashable, Sendable, Comparable {
    case draft = 0
    case plan = 1
    case run = 2
    case deploy = 3
    case done = 4

    public var title: String {
        switch self {
        case .draft: "Draft"
        case .plan: "Plan"
        case .run: "Run"
        case .deploy: "Deploy"
        case .done: "Done"
        }
    }

    public static func < (lhs: Self, rhs: Self) -> Bool {
        lhs.rawValue < rhs.rawValue
    }
}

/// One segment of Proposal C's 5-segment lifecycle track.
public struct ProjectTrackSegment: Identifiable, Hashable, Sendable {
    public enum State: Hashable, Sendable {
        /// Milestone already passed — rendered filled green.
        case completed
        /// Current milestone — rendered in the active page's stage color.
        case active(ProjectCardColor)
        /// Upcoming milestone — rendered in muted track gray.
        case pending
    }

    public var step: ProjectTrackStep
    public var state: State

    public var id: ProjectTrackStep { step }

    public init(step: ProjectTrackStep, state: State) {
        self.step = step
        self.state = state
    }
}

/// Visual lifecycle stage of one carousel page, derived strictly from Claudio's existing task,
/// question, review, and project fields (no new server statuses).
public enum ProjectCardStage: String, CaseIterable, Hashable, Sendable {
    case needsReview
    case question
    case review
    case draft
    case placing
    case deploying
    case planning
    case running
    case merging
    case queued
    case done

    /// Default label for the stage cue (for `.placing`, check `ProjectCardPage.stageLabel`
    /// which swaps to `"Being placed"` while `isBeingPlaced` is true).
    public var label: String {
        switch self {
        case .needsReview: "Needs review"
        case .question: "Question"
        case .review: "Review"
        case .draft: "Draft"
        case .placing: "Placing…"
        case .deploying: "Deploying"
        case .planning: "Planning"
        case .running: "Running"
        case .merging: "Merging…"
        case .queued: "Queued"
        case .done: "Done"
        }
    }

    /// Stage color token matching existing Inbox and Graph colors.
    public var color: ProjectCardColor {
        switch self {
        case .needsReview: .red
        case .question: .orange
        case .review: .purple
        case .draft, .placing: .gray
        case .queued: .blue
        case .planning, .running: .indigo
        case .merging, .deploying: .teal
        case .done: .green
        }
    }

    /// SF Symbol name for the stage cue.
    public var symbol: String {
        switch self {
        case .needsReview: "exclamationmark.triangle.fill"
        case .question: "questionmark.circle.fill"
        case .review: "doc.text.fill"
        case .draft: "pencil"
        case .placing: "sparkles"
        case .deploying: "shippingbox.fill"
        case .planning: "doc.text"
        case .running, .merging: "play.circle.fill"
        case .queued: "clock.fill"
        case .done: "checkmark.circle.fill"
        }
    }

    /// Deterministic carousel urgency tier (lower appears first; Planning and Running share tier 7).
    public var priority: Int {
        switch self {
        case .needsReview: 1
        case .question: 2
        case .review: 3
        case .draft: 4
        case .placing: 5
        case .deploying: 6
        case .planning, .running: 7
        case .merging: 8
        case .queued: 9
        case .done: 10
        }
    }

    /// Whether a page in this stage qualifies its card for the "Active" filter chip.
    public var isActive: Bool {
        switch self {
        case .placing, .queued, .planning, .running, .merging, .deploying: true
        case .needsReview, .question, .review, .draft, .done: false
        }
    }

    /// Which of the 5 Proposal C lifecycle track segments (`Draft`, `Plan`, `Run`, `Deploy`, `Done`)
    /// this stage highlights. Every earlier segment fills green; every later segment stays pending.
    public var trackStep: ProjectTrackStep {
        switch self {
        case .draft, .placing: .draft
        case .review, .queued, .planning: .plan
        case .running, .merging, .question, .needsReview: .run
        case .deploying: .deploy
        case .done: .done
        }
    }

    /// The five Proposal C track segments from Draft through Done for this stage.
    public var trackSegments: [ProjectTrackSegment] {
        let active = trackStep
        return ProjectTrackStep.allCases.map { step in
            let state: ProjectTrackSegment.State
            if step < active {
                state = .completed
            } else if step == active {
                state = .active(color)
            } else {
                state = .pending
            }
            return ProjectTrackSegment(step: step, state: state)
        }
    }
}

/// Primary button pinned to the bottom of a Proposal C card's inner slide.
/// Transition CTAs are only constructed when the server lists the trigger in `task.actions`.
public enum ProjectCardCTA: Hashable, Sendable {
    public enum Emphasis: Hashable, Sendable {
        /// Solid stage/action-colored button (Needs review, Question, Review, Approve, Force run).
        case prominent(ProjectCardColor)
        /// Neutral bordered button (Open task, Complete, Follow up).
        case secondary
    }

    /// Fires `POST /api/tasks/{taskID}/transitions/{trigger}` with `expected_revision`.
    case transition(taskID: Int64, trigger: String, title: String, emphasis: Emphasis)
    /// Fires `POST /api/projects/{projectID}/approve` with the visible approvable draft `taskIDs`.
    case approveProject(projectID: Int64, app: String, taskIDs: [Int64])
    /// Opens the question flow for a task with one or more open questions.
    case answerTask(taskID: Int64, questionIDs: [Int64])
    /// Opens `QuestionDetailView` for a taskless open question.
    case answerQuestion(Question)
    /// Opens `ReviewScreen` for an open document review.
    case openReview(reviewID: Int64)
    /// Opens `TaskDetailsView` for the task.
    case openTask(taskID: Int64)
    /// Opens the existing Follow-up sheet for a completed project's deploy/latest task or standalone task.
    case followUp(taskID: Int64)

    public var title: String {
        switch self {
        case .transition(_, _, let title, _): title
        case .approveProject: "Approve project"
        case .answerTask, .answerQuestion: "Answer"
        case .openReview: "Open review"
        case .openTask: "Open task"
        case .followUp: "Follow up"
        }
    }

    public var emphasis: Emphasis {
        switch self {
        case .transition(_, _, _, let emphasis): emphasis
        case .approveProject: .prominent(.blue)
        case .answerTask, .answerQuestion: .prominent(.orange)
        case .openReview: .prominent(.purple)
        case .openTask, .followUp: .secondary
        }
    }

    /// True when tapping this CTA approves a project or standalone draft task.
    public var isApprove: Bool {
        switch self {
        case .approveProject: true
        case .transition(_, let trigger, _, _): trigger == TaskDisplay.approveTrigger
        default: false
        }
    }

    /// The server transition trigger fired by this CTA, if it is a single-task transition.
    public var transitionTrigger: String? {
        if case .transition(_, let trigger, _, _) = self { return trigger }
        return nil
    }
}

/// One swipeable inner slide inside a Proposal C project card carousel.
public struct ProjectCardPage: Identifiable, Hashable, Sendable {
    /// Stable ID preserved across live WebSocket refreshes:
    /// `"task:\(id)"`, `"question-task:\(taskID)"`, `"question:\(id)"`,
    /// `"review:\(id)"`, or `"project-drafts:\(projectID)"`.
    public var id: String
    public var stage: ProjectCardStage
    /// Stage label shown beside the app name (`"Being placed"` when `.placing` and `isBeingPlaced`).
    public var stageLabel: String
    /// Task title (via `TaskDisplay.title`), open review title, or open question text.
    public var title: String
    public var cta: ProjectCardCTA
    /// Navigation destination pushed when tapping the card body outside the CTA button.
    public var route: InboxRoute
    public var task: ClaudioTask?
    public var review: Review?
    public var questions: [Question]
    /// Number of approvable drafts collapsed into this page (for `.draft` pages).
    public var draftCount: Int
    public var isBeingPlaced: Bool
    public var orchestratorError: String?
    public var isForced: Bool
    /// Server-permitted context-menu actions (`resolve`, `move_to_draft`, `cancel`), preserving
    /// server order and confirmation prompts.
    public var secondaryActions: [TaskAction]
    /// Non-empty tmux session name for "Copy session" in the context menu when running/needs review.
    public var tmuxSession: String?

    public init(
        id: String,
        stage: ProjectCardStage,
        stageLabel: String? = nil,
        title: String,
        cta: ProjectCardCTA,
        route: InboxRoute,
        task: ClaudioTask? = nil,
        review: Review? = nil,
        questions: [Question] = [],
        draftCount: Int = 0,
        isBeingPlaced: Bool = false,
        orchestratorError: String? = nil,
        isForced: Bool = false,
        secondaryActions: [TaskAction] = [],
        tmuxSession: String? = nil
    ) {
        self.id = id
        self.stage = stage
        self.stageLabel = stageLabel ?? (stage == .placing && isBeingPlaced ? TaskDisplay.beingPlacedText : stage.label)
        self.title = title
        self.cta = cta
        self.route = route
        self.task = task
        self.review = review
        self.questions = questions
        self.draftCount = draftCount
        self.isBeingPlaced = isBeingPlaced
        self.orchestratorError = orchestratorError
        self.isForced = isForced
        self.secondaryActions = secondaryActions
        self.tmuxSession = tmuxSession
    }

    /// True when the card outer border should be dashed (`.placing`).
    public var isDashedBorder: Bool { stage == .placing }

    /// True when the stage indicator should render a `ProgressView` instead of `stage.symbol`.
    public var usesProgressSpinner: Bool { stage == .placing && isBeingPlaced }

    /// The five Proposal C track segments for this page's stage.
    public var trackSegments: [ProjectTrackSegment] { stage.trackSegments }

    /// True when this page, as page 1 of a card, places the card in the "Needs me" filter.
    public var needsUserAttention: Bool {
        switch stage {
        case .needsReview, .question, .review: true
        case .draft: cta.isApprove
        default: false
        }
    }
}

/// One card in the Cards grid: a project cluster, standalone task, taskless question, or taskless review.
public struct ProjectCard: Identifiable, Hashable, Sendable {
    /// Muted label shown under the app name when `projectTitle` is nil.
    public static let standaloneLabel = "Standalone task"

    /// Stable card identifier: `"project:\(id)"`, `"task:\(id)"`, `"question:\(id)"`,
    /// `"question-task:\(taskID)"`, or `"review:\(id)"`.
    public var id: String
    /// Normalized display app name (`InboxOutline.noAppName` when empty).
    public var appName: String
    /// Raw app identifier used for API calls and "Show in app graph".
    public var app: String
    /// Project ID for a project cluster; nil for standalone cards.
    public var projectId: Int64?
    /// Anchored project title; nil for standalone cards (show muted `ProjectCard.standaloneLabel`).
    public var projectTitle: String?
    /// Carousel pages ordered deterministically from highest user urgency (index 0) to lowest.
    public var pages: [ProjectCardPage]
    /// Latest timestamp among project, tasks, open questions, and open reviews for newest-first sorting.
    public var lastActivityAt: Date
    /// Numeric tie-breaker ID (higher first) when `lastActivityAt` matches.
    public var sortID: Int64

    public init(
        id: String,
        appName: String,
        app: String,
        projectId: Int64?,
        projectTitle: String?,
        pages: [ProjectCardPage],
        lastActivityAt: Date,
        sortID: Int64
    ) {
        self.id = id
        self.appName = appName
        self.app = app
        self.projectId = projectId
        self.projectTitle = projectTitle
        self.pages = pages
        self.lastActivityAt = lastActivityAt
        self.sortID = sortID
    }

    public var isStandalone: Bool { projectId == nil }
    public var isMultiPage: Bool { pages.count > 1 }
    public var primaryPage: ProjectCardPage? { pages.first }

    /// Keeps `selectedPageID` if that page still exists on this card after a live update;
    /// otherwise falls back to the first page (highest urgency).
    public func resolvedPageID(selected selectedPageID: String?) -> String? {
        if let selectedPageID, pages.contains(where: { $0.id == selectedPageID }) {
            return selectedPageID
        }
        return pages.first?.id
    }

    /// Resolves the page for `selectedPageID`, falling back to `pages.first`.
    public func resolvedPage(selected selectedPageID: String?) -> ProjectCardPage? {
        guard let targetID = resolvedPageID(selected: selectedPageID) else { return nil }
        return pages.first { $0.id == targetID }
    }

    /// Resolves the 0-based index for `selectedPageID`, falling back to `0` when non-empty.
    public func resolvedPageIndex(selected selectedPageID: String?) -> Int? {
        guard !pages.isEmpty else { return nil }
        if let selectedPageID, let idx = pages.firstIndex(where: { $0.id == selectedPageID }) {
            return idx
        }
        return 0
    }

    /// Updates a view's `[cardID: selectedPageID]` dictionary after `cards` refreshes:
    /// removes gone cards and falls back disappeared page IDs to each card's new first page.
    public static func reconcileSelections(
        _ selections: [String: String],
        for cards: [ProjectCard]
    ) -> [String: String] {
        var next: [String: String] = [:]
        for card in cards {
            guard let previous = selections[card.id],
                  let resolved = card.resolvedPageID(selected: previous) else { continue }
            next[card.id] = resolved
        }
        return next
    }
}

/// Quick filter chips along the top of the Cards grid.
public enum ProjectCardFilter: String, CaseIterable, Identifiable, Hashable, Sendable {
    case all
    case needsMe
    case active
    case done

    public var id: Self { self }

    public var title: String {
        switch self {
        case .all: "All"
        case .needsMe: "Needs me"
        case .active: "Active"
        case .done: "Done"
        }
    }

    public func matches(_ card: ProjectCard) -> Bool {
        switch self {
        case .all:
            return true
        case .needsMe:
            return card.pages.first?.needsUserAttention ?? false
        case .active:
            return card.pages.contains { $0.stage.isActive }
        case .done:
            return card.pages.first?.stage == .done
        }
    }

    /// Returns cards matching this filter, preserving their newest-first order.
    public func filter(_ cards: [ProjectCard]) -> [ProjectCard] {
        self == .all ? cards : cards.filter(matches)
    }

    /// Live chip counts across all four filters from a single pass.
    public static func counts(for cards: [ProjectCard]) -> [ProjectCardFilter: Int] {
        var result: [ProjectCardFilter: Int] = [
            .all: cards.count,
            .needsMe: 0,
            .active: 0,
            .done: 0,
        ]
        for card in cards {
            if ProjectCardFilter.needsMe.matches(card) { result[.needsMe, default: 0] += 1 }
            if ProjectCardFilter.active.matches(card) { result[.active, default: 0] += 1 }
            if ProjectCardFilter.done.matches(card) { result[.done, default: 0] += 1 }
        }
        return result
    }
}
```

- [ ] **Step 4: Run Swift core tests to verify they pass**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ProjectCardsTests`
Expected: PASS (all 4 tests in `ProjectCardsTests`).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/ProjectCards.swift ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift
git commit -m "core: add ProjectCards types, Proposal C track, selection and filters"
```

---

### Task 5: Implement `ProjectCardBuilder` stage/CTA derivation, secondary actions, and 404 fallback projects

**Files:**
- Modify: `ios/Sources/ClaudioCore/ProjectCards.swift`
- Test: `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift`

- [ ] **Step 1: Write failing tests for task stage derivation, server-driven CTAs, secondary actions, and `fallbackProjects`**

Add these tests inside `ProjectCardsTests` in `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift`:

```swift
    // MARK: - Helpers

    private func makeTask(
        _ id: Int64,
        app: String = "claudio",
        projectId: Int64? = nil,
        projectTitle: String? = nil,
        kind: TaskKind = .task,
        title: String = "",
        prompt: String = "do work",
        status: String = "draft",
        displayStatus: String? = nil,
        waitingForAnswer: Bool = false,
        orchestratorNeeded: Bool = false,
        orchestratorError: String? = nil,
        tmuxSession: String? = nil,
        created: Double = 100,
        started: Double? = nil,
        completed: Double? = nil,
        needsApproval: Bool = false,
        actions: [TaskAction] = [],
        priority: Int = 0,
        forced: Bool = false,
        beingPlaced: Bool = false,
        revisionReviewId: Int64? = nil
    ) -> ClaudioTask {
        ClaudioTask(
            id: id,
            app: app,
            projectId: projectId,
            projectTitle: projectTitle,
            kind: kind.rawValue,
            title: title.isEmpty ? "Task \(id)" : title,
            prompt: prompt,
            status: status,
            waitingForAnswer: waitingForAnswer,
            orchestratorNeeded: orchestratorNeeded,
            orchestratorError: orchestratorError,
            tmuxSession: tmuxSession,
            createdAt: Date(timeIntervalSince1970: created),
            startedAt: started.map { Date(timeIntervalSince1970: $0) },
            completedAt: completed.map { Date(timeIntervalSince1970: $0) },
            needsApproval: needsApproval,
            displayStatus: displayStatus ?? status,
            actions: actions,
            priority: priority,
            forced: forced,
            beingPlaced: beingPlaced,
            revisionReviewId: revisionReviewId
        )
    }

    // MARK: - Stage Derivation, Server-Driven CTAs & 404 Fallback

    @Test func taskStageDerivationCoversEverySpecRow() {
        // Needs review
        #expect(ProjectCardBuilder.stage(for: makeTask(1, status: "needs_review")) == .needsReview)
        // Draft (placed or non-orchestrator)
        #expect(ProjectCardBuilder.stage(for: makeTask(2, status: "draft")) == .draft)
        // Held draft still displays as draft
        #expect(ProjectCardBuilder.stage(for: makeTask(3, status: "on_hold", displayStatus: "draft")) == .draft)
        // Placing (unplaced draft awaiting orchestrator)
        #expect(ProjectCardBuilder.stage(for: makeTask(4, status: "draft", orchestratorNeeded: true)) == .placing)
        // Queued (including held queued)
        #expect(ProjectCardBuilder.stage(for: makeTask(5, status: "queued")) == .queued)
        #expect(ProjectCardBuilder.stage(for: makeTask(6, status: "on_hold", displayStatus: "queued")) == .queued)
        // Planning (running & completing)
        #expect(ProjectCardBuilder.stage(for: makeTask(7, kind: .plan, status: "running")) == .planning)
        #expect(ProjectCardBuilder.stage(for: makeTask(8, kind: .plan, status: "completing")) == .planning)
        // Running (.task, .execute, .explainer)
        #expect(ProjectCardBuilder.stage(for: makeTask(9, kind: .task, status: "running")) == .running)
        #expect(ProjectCardBuilder.stage(for: makeTask(10, kind: .execute, status: "running")) == .running)
        #expect(ProjectCardBuilder.stage(for: makeTask(11, kind: .explainer, status: "running")) == .running)
        // Merging (.task, .execute, .explainer while completing)
        #expect(ProjectCardBuilder.stage(for: makeTask(12, kind: .task, status: "completing")) == .merging)
        #expect(ProjectCardBuilder.stage(for: makeTask(13, kind: .execute, status: "completing")) == .merging)
        #expect(ProjectCardBuilder.stage(for: makeTask(14, kind: .explainer, status: "completing")) == .merging)
        // Deploying (running & completing)
        #expect(ProjectCardBuilder.stage(for: makeTask(15, kind: .deploy, status: "running")) == .deploying)
        #expect(ProjectCardBuilder.stage(for: makeTask(16, kind: .deploy, status: "completing")) == .deploying)
        // Done
        #expect(ProjectCardBuilder.stage(for: makeTask(17, status: "done")) == .done)
    }

    @Test func ctasStrictlyFollowServerActionsAndGuardrails() {
        // Needs review: Retry merge only when server permits retry_merge; never Resolve/Cancel as primary.
        let mergeFailed = makeTask(1, status: "needs_review", actions: [
            TaskAction(trigger: "retry_merge"),
            TaskAction(trigger: "resolve"),
            TaskAction(trigger: "cancel", style: "destructive"),
        ])
        #expect(ProjectCardBuilder.cta(for: mergeFailed, stage: .needsReview)
            == .transition(taskID: 1, trigger: "retry_merge", title: "Retry merge", emphasis: .prominent(.red)))

        let sessionLost = makeTask(2, status: "needs_review", actions: [
            TaskAction(trigger: "resolve"),
            TaskAction(trigger: "cancel", style: "destructive"),
        ])
        #expect(ProjectCardBuilder.cta(for: sessionLost, stage: .needsReview) == .openTask(taskID: 2))

        // Draft standalone: Approve only when server includes approve AND revisionReviewId == nil.
        let draftOK = makeTask(3, status: "draft", actions: [TaskAction(trigger: "approve")])
        #expect(ProjectCardBuilder.cta(for: draftOK, stage: .draft)
            == .transition(taskID: 3, trigger: "approve", title: "Approve", emphasis: .prominent(.blue)))

        let draftNoAction = makeTask(4, status: "draft", actions: [])
        #expect(ProjectCardBuilder.cta(for: draftNoAction, stage: .draft) == .openTask(taskID: 4))

        let draftRevision = makeTask(5, status: "draft", actions: [TaskAction(trigger: "approve")], revisionReviewId: 99)
        #expect(ProjectCardBuilder.cta(for: draftRevision, stage: .draft) == .openTask(taskID: 5))

        // Placing: NEVER Approve, even if server actions include approve.
        let placing = makeTask(6, status: "draft", orchestratorNeeded: true, actions: [TaskAction(trigger: "approve")])
        #expect(ProjectCardBuilder.cta(for: placing, stage: .placing) == .openTask(taskID: 6))

        // Queued: Force run only when server includes force_run.
        let queuedForceable = makeTask(7, status: "queued", actions: [TaskAction(trigger: "force_run")])
        #expect(ProjectCardBuilder.cta(for: queuedForceable, stage: .queued)
            == .transition(taskID: 7, trigger: "force_run", title: "Force run", emphasis: .prominent(.blue)))

        let queuedAlreadyForced = makeTask(8, status: "queued", actions: [], forced: true)
        #expect(ProjectCardBuilder.cta(for: queuedAlreadyForced, stage: .queued) == .openTask(taskID: 8))

        // Planning / Running / Deploying: Complete only while displayStatus == "running" and server permits complete.
        let running = makeTask(9, status: "running", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: running, stage: .running)
            == .transition(taskID: 9, trigger: "complete", title: "Complete", emphasis: .secondary))

        let runningNoAction = makeTask(10, status: "running", actions: [])
        #expect(ProjectCardBuilder.cta(for: runningNoAction, stage: .running) == .openTask(taskID: 10))

        let planCompleting = makeTask(11, kind: .plan, status: "completing", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: planCompleting, stage: .planning) == .openTask(taskID: 11))

        let deployRunning = makeTask(12, kind: .deploy, status: "running", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: deployRunning, stage: .deploying)
            == .transition(taskID: 12, trigger: "complete", title: "Complete", emphasis: .secondary))

        let deployCompleting = makeTask(13, kind: .deploy, status: "completing", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: deployCompleting, stage: .deploying) == .openTask(taskID: 13))

        let merging = makeTask(14, status: "completing", actions: [TaskAction(trigger: "complete")])
        #expect(ProjectCardBuilder.cta(for: merging, stage: .merging) == .openTask(taskID: 14))

        // Done: Follow up.
        let done = makeTask(15, status: "done")
        #expect(ProjectCardBuilder.cta(for: done, stage: .done) == .followUp(taskID: 15))
    }

    @Test func secondaryActionsFilterToContextMenuTriggersAndKeepConfirmation() {
        let cancelRunning = TaskAction(trigger: "cancel", style: "destructive", confirm: "This stops the running agent.")
        let task = makeTask(1, status: "running", actions: [
            TaskAction(trigger: "complete"),
            TaskAction(trigger: "move_to_draft"),
            TaskAction(trigger: "resolve"),
            cancelRunning,
        ])
        let primary = ProjectCardBuilder.cta(for: task, stage: .running)
        let secondary = ProjectCardBuilder.secondaryActions(for: task, primaryCTA: primary)
        #expect(secondary.map(\.trigger) == ["move_to_draft", "resolve", "cancel"])
        #expect(secondary.last?.confirm == "This stops the running agent.")
        #expect(secondary.last?.isDestructive == true)
    }

    @Test func fallbackProjectsSynthesizeMetadataFromTasksOn404() {
        let tasks = [
            makeTask(1, app: "claudio", projectId: 10, projectTitle: "Cards", status: "draft", created: 200),
            makeTask(2, app: "claudio", projectId: 10, projectTitle: "Cards", status: "draft", created: 100),
            makeTask(3, app: "mema", projectId: 20, projectTitle: nil, status: "running", created: 300),
            makeTask(4, app: "vvterm", projectId: 30, projectTitle: nil, kind: .deploy,
                     prompt: #"Final task of the project "Mosh Keepalive". Ship it."#, status: "done", created: 400),
            makeTask(5, app: "claudio", projectId: 40, projectTitle: "Cancelled", status: "cancelled", created: 500),
            makeTask(6, app: "claudio", projectId: nil, status: "running", created: 600),
        ]

        let projects = ProjectCardBuilder.fallbackProjects(from: tasks, titles: [20: "Audio Cache"])
        #expect(projects.map(\.id) == [30, 20, 10])

        #expect(projects[0].app == "vvterm")
        #expect(projects[0].title == "Mosh Keepalive")
        #expect(projects[0].status == "done")

        #expect(projects[1].app == "mema")
        #expect(projects[1].title == "Audio Cache")
        #expect(projects[1].status == "active")

        #expect(projects[2].app == "claudio")
        #expect(projects[2].title == "Cards")
        #expect(projects[2].status == "draft")
        #expect(projects[2].createdAt == Date(timeIntervalSince1970: 100))
    }
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ProjectCardsTests`
Expected: FAIL to compile (`cannot find 'ProjectCardBuilder' in scope`).

- [ ] **Step 3: Implement `ProjectCardBuilder` derivation helpers and `fallbackProjects` in `ios/Sources/ClaudioCore/ProjectCards.swift`**

Append to `ios/Sources/ClaudioCore/ProjectCards.swift`:

```swift
/// Pure builder transforming projects, tasks, open questions, and reviews into sorted `ProjectCard`s.
public enum ProjectCardBuilder {
    static let retryMergeTrigger = "retry_merge"
    static let completeTrigger = "complete"
    static let contextMenuTriggers: Set<String> = ["resolve", "move_to_draft", "cancel"]

    /// Derives the card stage for a single task (ignoring open questions/reviews, which produce
    /// their own `.question` / `.review` pages during card assembly).
    public static func stage(for task: ClaudioTask) -> ProjectCardStage {
        if task.displayStatus == "needs_review" {
            return .needsReview
        }
        if TaskDisplay.isAwaitingOrchestrator(task) {
            return .placing
        }
        switch task.displayStatus {
        case "draft":
            return .draft
        case "queued":
            return .queued
        case "running":
            switch task.taskKind {
            case .deploy: return .deploying
            case .plan: return .planning
            case .task, .execute, .explainer: return .running
            }
        case "completing":
            switch task.taskKind {
            case .deploy: return .deploying
            case .plan: return .planning
            case .task, .execute, .explainer: return .merging
            }
        case "done":
            return .done
        default:
            return .draft
        }
    }

    /// Selects the primary CTA for a single-task page, strictly honoring server-permitted `task.actions`.
    public static func cta(for task: ClaudioTask, stage: ProjectCardStage) -> ProjectCardCTA {
        switch stage {
        case .needsReview:
            if hasAction(task, trigger: retryMergeTrigger) {
                return .transition(taskID: task.id, trigger: retryMergeTrigger, title: "Retry merge", emphasis: .prominent(.red))
            }
            return .openTask(taskID: task.id)
        case .draft:
            if task.revisionReviewId == nil && TaskDisplay.canSwipeApprove(task) {
                return .transition(taskID: task.id, trigger: TaskDisplay.approveTrigger, title: "Approve", emphasis: .prominent(.blue))
            }
            return .openTask(taskID: task.id)
        case .placing:
            // Never expose Approve on an unplaced draft (prevents races with the orchestrator).
            return .openTask(taskID: task.id)
        case .queued:
            if TaskDisplay.canForceRun(task) {
                return .transition(taskID: task.id, trigger: TaskDisplay.forceRunTrigger, title: TaskDisplay.forceRunText, emphasis: .prominent(.blue))
            }
            return .openTask(taskID: task.id)
        case .planning, .running, .deploying:
            if task.displayStatus == "running" && hasAction(task, trigger: completeTrigger) {
                return .transition(taskID: task.id, trigger: completeTrigger, title: "Complete", emphasis: .secondary)
            }
            return .openTask(taskID: task.id)
        case .merging:
            return .openTask(taskID: task.id)
        case .done:
            return .followUp(taskID: task.id)
        case .question, .review:
            return .openTask(taskID: task.id)
        }
    }

    /// Server-permitted context-menu actions (`resolve`, `move_to_draft`, `cancel`) for a task page,
    /// preserving server display order and confirmation prompts and excluding the primary CTA trigger.
    public static func secondaryActions(for task: ClaudioTask, primaryCTA: ProjectCardCTA) -> [TaskAction] {
        let primaryTrigger = primaryCTA.transitionTrigger
        return task.actions.filter { action in
            contextMenuTriggers.contains(action.trigger) && action.trigger != primaryTrigger
        }
    }

    /// Synthesizes `[Project]` metadata from live tasks when an older server answers 404 to
    /// `GET /api/projects`. Mirrors `internal/store/projects.go`'s `projectStatus` derivation.
    public static func fallbackProjects(
        from tasks: [ClaudioTask],
        titles: [Int64: String] = [:]
    ) -> [Project] {
        let live = deduplicatedLiveTasks(tasks)
        var byProject: [Int64: [ClaudioTask]] = [:]
        for task in live {
            guard let pid = task.projectId else { continue }
            byProject[pid, default: []].append(task)
        }
        return byProject.keys.sorted(by: >).compactMap { pid in
            guard let group = byProject[pid], !group.isEmpty else { return nil }
            return synthesizeProject(id: pid, tasks: group, titles: titles)
        }
    }

    static func hasAction(_ task: ClaudioTask, trigger: String) -> Bool {
        task.actions.contains { $0.trigger == trigger }
    }

    static func deduplicatedLiveTasks(_ tasks: [ClaudioTask]) -> [ClaudioTask] {
        var byID: [Int64: ClaudioTask] = [:]
        for task in tasks where task.status != "cancelled" && task.displayStatus != "cancelled" {
            byID[task.id] = task
        }
        return Array(byID.values)
    }

    static func synthesizeProject(
        id: Int64,
        tasks: [ClaudioTask],
        titles: [Int64: String]
    ) -> Project {
        let sorted = tasks.sorted {
            if $0.createdAt != $1.createdAt { return $0.createdAt < $1.createdAt }
            return $0.id < $1.id
        }
        let app = sorted.first?.app ?? ""
        let resolvedTitle = sorted.compactMap { task -> String? in
            if let name = TaskDisplay.projectName(for: task, fallback: titles[id]) {
                return name
            }
            if task.taskKind == .deploy {
                return TaskDisplay.projectTitleInPrompt(task.prompt)
            }
            return nil
        }.first ?? "Project #\(id)"
        let status = derivedProjectStatus(for: sorted)
        let createdAt = sorted.map(\.createdAt).min() ?? .distantPast
        return Project(id: id, app: app, title: resolvedTitle, status: status, createdAt: createdAt)
    }

    private static func derivedProjectStatus(for tasks: [ClaudioTask]) -> String {
        guard !tasks.isEmpty else { return "draft" }
        if tasks.contains(where: { $0.taskKind == .deploy && $0.displayStatus == "done" }) {
            return "done"
        }
        if tasks.allSatisfy({ $0.displayStatus == "draft" }) {
            return "draft"
        }
        let work = tasks.filter { $0.taskKind != .deploy }
        if work.allSatisfy({ $0.displayStatus == "done" }) {
            return "done"
        }
        return "active"
    }
}
```

- [ ] **Step 4: Run Swift core tests to verify they pass**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ProjectCardsTests`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/ProjectCards.swift ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift
git commit -m "core: add ProjectCardBuilder stage, CTA and 404 fallback logic"
```

---

### Task 6: Implement `ProjectCardBuilder.build` (grouping, collapsing, carousel ordering, `lastActivityAt` sorting)

**Files:**
- Modify: `ios/Sources/ClaudioCore/ProjectCards.swift`
- Test: `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift`

- [ ] **Step 1: Write failing tests for grouping, `revisionReviewId` linking, collapsing, 1–10 carousel priority, and newest-first `lastActivityAt` sorting**

Add these helpers and tests inside `ProjectCardsTests` in `ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift`:

```swift
    private static let reviewTemplateJSON = """
    {"id":1,"version":1,"app":"claudio","title":"Spec","summary":"","attention":"silent",
     "status":"open","annotation_count":0,"url":"http://h/r/1","created_at":"2026-12-30T10:00:00Z"}
    """

    private func makeQuestion(
        _ id: Int64,
        taskId: Int64? = nil,
        app: String = "claudio",
        text: String = "",
        status: String = "open",
        created: Double = 100
    ) -> Question {
        Question(
            id: id,
            sessionId: "s\(id)",
            taskId: taskId,
            machine: "pc",
            cwd: "/c/\(app)",
            app: app,
            question: text.isEmpty ? "Question \(id)?" : text,
            header: "Header",
            options: [],
            multiSelect: false,
            summary: "",
            attention: "silent",
            status: status,
            stale: false,
            answer: nil,
            createdAt: Date(timeIntervalSince1970: created),
            answeredAt: nil
        )
    }

    private func makeReview(
        _ id: Int64,
        app: String = "claudio",
        taskId: Int64? = nil,
        revisionTaskId: Int64? = nil,
        title: String = "",
        status: ReviewStatus = .open,
        created: Double = 100
    ) -> Review {
        var review = try! JSON.decoder.decode(Review.self, from: Data(Self.reviewTemplateJSON.utf8))
        review.id = id
        review.app = app
        review.taskId = taskId
        review.revisionTaskId = revisionTaskId
        review.title = title.isEmpty ? "Review \(id)" : title
        review.status = status
        review.createdAt = Date(timeIntervalSince1970: created)
        return review
    }

    // MARK: - Grouping, Carousel Ordering & Sorting

    @Test func groupingMergesProjectTasksExcludesCancelledAndKeepsStandaloneItems() throws {
        let project = Project(id: 10, app: "claudio", title: "Cards View", status: "active", createdAt: Date(timeIntervalSince1970: 50))
        let emptyProject = Project(id: 11, app: "claudio", title: "Empty", status: "draft", createdAt: Date(timeIntervalSince1970: 60))
        let cancelledOnlyProject = Project(id: 12, app: "claudio", title: "All Cancelled", status: "draft", createdAt: Date(timeIntervalSince1970: 70))

        let tasks = [
            makeTask(1, projectId: 10, title: "API", status: "running", created: 100, started: 110),
            makeTask(2, projectId: 10, title: "Views", status: "queued", created: 105),
            makeTask(3, projectId: 10, title: "Dropped", status: "cancelled", created: 999),
            makeTask(4, projectId: 12, title: "Gone", status: "cancelled", created: 80),
            makeTask(5, projectId: nil, title: "Standalone fix", status: "draft", orchestratorNeeded: true, created: 200, beingPlaced: true, orchestratorError: "  boom  "),
        ]
        let questions = [
            makeQuestion(20, taskId: 1, created: 150),
            makeQuestion(21, taskId: nil, app: "mema", text: "Which model?", created: 300),
            makeQuestion(22, taskId: nil, app: "mema", text: "Already answered", status: "answered", created: 400),
        ]
        let reviews = [
            makeReview(30, app: "claudio", taskId: 1, title: "Design Spec", status: .open, created: 160),
            makeReview(31, app: "claudio", taskId: 1, title: "Revising Spec", status: .revising, created: 170),
            makeReview(32, app: "vvterm", taskId: nil, title: "Standalone RFC", status: .open, created: 250),
            makeReview(33, app: "vvterm", taskId: nil, title: "Decided RFC", status: .decided, created: 500),
        ]

        let cards = ProjectCardBuilder.build(
            projects: [project, emptyProject, cancelledOnlyProject],
            tasks: tasks,
            openQuestions: questions,
            reviews: reviews
        )

        #expect(cards.map(\.id) == ["question:21", "review:32", "task:5", "project:10"])

        // Standalone placing card checks.
        let placingCard = try #require(cards.first { $0.id == "task:5" })
        #expect(placingCard.isStandalone)
        #expect(placingCard.projectTitle == nil)
        #expect(placingCard.pages.count == 1)
        let placingPage = placingCard.pages[0]
        #expect(placingPage.stage == .placing)
        #expect(placingPage.stageLabel == "Being placed")
        #expect(placingPage.usesProgressSpinner)
        #expect(placingPage.isDashedBorder)
        #expect(placingPage.orchestratorError == "boom")
        #expect(placingPage.cta == .openTask(taskID: 5))

        // Project 10: task 1 has open question 20 (replaces its Running page), open review 30 attaches
        // (revising review 31 is ignored), queued task 2 gets a Queued page.
        let cluster = try #require(cards.first { $0.id == "project:10" })
        #expect(cluster.projectTitle == "Cards View")
        #expect(cluster.pages.map(\.id) == ["question-task:1", "review:30", "task:2"])
        #expect(cluster.pages.map(\.stage) == [.question, .review, .queued])
    }

    @Test func revisionReviewLinksToProjectCardAndHidesDraftApprove() {
        let project = Project(id: 50, app: "claudio", title: "Voice v2", status: "draft", createdAt: Date(timeIntervalSince1970: 10))
        let tasks = [
            makeTask(1, projectId: 50, title: "New scope", status: "draft", actions: [TaskAction(trigger: "approve")], revisionReviewId: 77),
            makeTask(2, projectId: 50, title: "Existing work", status: "running", created: 20, started: 25),
        ]
        let review = makeReview(77, app: "claudio", taskId: nil, title: "Changes to Voice v2", status: .open, created: 30)

        let cards = ProjectCardBuilder.build(projects: [project], tasks: tasks, openQuestions: [], reviews: [review])
        #expect(cards.count == 1)
        let card = cards[0]
        // Review 77 attaches via task 1's revisionReviewId; task 1 does NOT create an Approve Draft page.
        #expect(card.pages.map(\.id) == ["review:77", "task:2"])
        #expect(card.pages.map(\.stage) == [.review, .running])
        #expect(card.pages[0].cta == .openReview(reviewID: 77))

        // When a revision-blocked draft is the ONLY task and its review is revising (no open review),
        // the card falls back to a non-approvable Draft page so the card is never empty.
        let revising = makeReview(77, app: "claudio", taskId: nil, title: "Changes to Voice v2", status: .revising, created: 30)
        let soloCards = ProjectCardBuilder.build(projects: [project], tasks: [tasks[0]], openQuestions: [], reviews: [revising])
        #expect(soloCards.count == 1)
        #expect(soloCards[0].pages.map(\.stage) == [.draft])
        #expect(soloCards[0].pages[0].cta == .openTask(taskID: 1))
        #expect(!soloCards[0].pages[0].needsUserAttention)
    }

    @Test func carouselOrdersAllTiersDeterministicallyAndCollapsesDraftsAndQueued() throws {
        let project = Project(id: 1, app: "claudio", title: "Mega", status: "active", createdAt: Date(timeIntervalSince1970: 1))
        let tasks = [
            // Needs review: oldest createdAt first (200 before 201)
            makeTask(201, projectId: 1, title: "NR late", status: "needs_review", created: 20, actions: [TaskAction(trigger: "retry_merge")]),
            makeTask(200, projectId: 1, title: "NR early", status: "needs_review", created: 10, tmuxSession: "claudio-200", actions: [TaskAction(trigger: "retry_merge")]),
            // Question tasks: oldest open question id first (task 211 has q 5, task 210 has q 8)
            makeTask(210, projectId: 1, title: "Q later", status: "running", waitingForAnswer: true, created: 30),
            makeTask(211, projectId: 1, title: "Q earlier", status: "running", waitingForAnswer: true, created: 40),
            // Drafts: collapse into one project-drafts:1 page with first draft title and all approvable IDs
            makeTask(221, projectId: 1, title: "Draft 2", status: "draft", created: 60, actions: [TaskAction(trigger: "approve")]),
            makeTask(220, projectId: 1, title: "Draft 1", status: "draft", created: 50, actions: [TaskAction(trigger: "approve")]),
            // Deploying (tier 6)
            makeTask(230, projectId: 1, kind: .deploy, title: "Integrate", status: "running", created: 70, started: 70, actions: [TaskAction(trigger: "complete")]),
            // Planning & Running (shared tier 7, oldest startedAt ?? createdAt first)
            makeTask(240, projectId: 1, kind: .task, title: "Run late", status: "running", created: 80, started: 95, tmuxSession: "claudio-240", actions: [TaskAction(trigger: "complete")]),
            makeTask(241, projectId: 1, kind: .plan, title: "Plan early", status: "running", created: 85, started: 88, actions: [TaskAction(trigger: "complete")]),
            // Merging (tier 8)
            makeTask(250, projectId: 1, kind: .execute, title: "Merge me", status: "completing", created: 90, started: 90),
            // Queued: collapse into ONE page for the first task in QueuedTasks order (forced wins over higher priority)
            makeTask(260, projectId: 1, title: "Q low", status: "queued", created: 100, priority: 10, actions: [TaskAction(trigger: "force_run")]),
            makeTask(261, projectId: 1, title: "Q forced", status: "queued", created: 101, priority: 0, forced: true),
        ]
        let questions = [
            makeQuestion(8, taskId: 210, created: 35),
            makeQuestion(5, taskId: 211, created: 45),
            makeQuestion(9, taskId: 211, created: 46),
        ]
        let reviews = [
            // Reviews: newest createdAt desc, then id desc (301 before 300)
            makeReview(300, taskId: 240, title: "Older spec", status: .open, created: 10),
            makeReview(301, taskId: 240, title: "Newer spec", status: .open, created: 20),
        ]

        let cards = ProjectCardBuilder.build(projects: [project], tasks: tasks, openQuestions: questions, reviews: reviews)
        #expect(cards.count == 1)
        let pages = cards[0].pages

        #expect(pages.map(\.id) == [
            "task:200",
            "task:201",
            "question-task:211",
            "question-task:210",
            "review:301",
            "review:300",
            "project-drafts:1",
            "task:230",
            "task:241",
            "task:240",
            "task:250",
            "task:261",
        ])
        #expect(pages.map(\.stage) == [
            .needsReview, .needsReview,
            .question, .question,
            .review, .review,
            .draft,
            .deploying,
            .planning, .running,
            .merging,
            .queued,
        ])

        // Collapsed Draft page checks.
        let draftPage = try #require(pages.first { $0.id == "project-drafts:1" })
        #expect(draftPage.title == "Draft 1")
        #expect(draftPage.draftCount == 2)
        #expect(draftPage.cta == .approveProject(projectID: 1, app: "claudio", taskIDs: [220, 221]))

        // Collapsed Queued page checks (forced task 261 picked over priority-10 task 260).
        let queuedPage = try #require(pages.first { $0.id == "task:261" })
        #expect(queuedPage.isForced)
        #expect(queuedPage.cta == .openTask(taskID: 261))

        // Session exposed on running & needs_review pages.
        #expect(pages[0].tmuxSession == "claudio-200")
        #expect(pages.first { $0.id == "task:240" }?.tmuxSession == "claudio-240")
    }

    @Test func doneProjectShowsDeployTaskOrLatestCompletedAndNeverHidesActiveDeploy() {
        // Server sets project.status = "done" as soon as work tasks finish, even while deploy is still running!
        let deployingProject = Project(id: 1, app: "claudio", title: "Review Images", status: "done", createdAt: Date(timeIntervalSince1970: 10))
        let deployingTasks = [
            makeTask(1, projectId: 1, title: "Impl", status: "done", created: 10, completed: 20),
            makeTask(2, projectId: 1, kind: .deploy, title: "Integrate, deploy and notify", status: "running", created: 10, started: 25, actions: [TaskAction(trigger: "complete")]),
        ]
        let deployingCards = ProjectCardBuilder.build(projects: [deployingProject], tasks: deployingTasks, openQuestions: [], reviews: [])
        #expect(deployingCards.count == 1)
        #expect(deployingCards[0].pages.map(\.stage) == [.deploying])
        #expect(deployingCards[0].pages[0].title == "Deploy: Review Images")
        #expect(ProjectCardFilter.done.matches(deployingCards[0]) == false)
        #expect(ProjectCardFilter.active.matches(deployingCards[0]) == true)

        // Once deploy is done, card becomes a single Done page showing the deploy task with Follow up.
        let doneProject = Project(id: 2, app: "vvterm", title: "Mosh Keepalive", status: "done", createdAt: Date(timeIntervalSince1970: 10))
        let doneTasks = [
            makeTask(3, app: "vvterm", projectId: 2, title: "Impl", status: "done", created: 10, completed: 30),
            makeTask(4, app: "vvterm", projectId: 2, kind: .deploy, title: "Integrate, deploy and notify", status: "done", created: 10, completed: 40),
        ]
        let doneCards = ProjectCardBuilder.build(projects: [doneProject], tasks: doneTasks, openQuestions: [], reviews: [])
        #expect(doneCards.count == 1)
        #expect(doneCards[0].pages.count == 1)
        #expect(doneCards[0].pages[0].stage == .done)
        #expect(doneCards[0].pages[0].title == "Deploy: Mosh Keepalive")
        #expect(doneCards[0].pages[0].cta == .followUp(taskID: 4))
        #expect(ProjectCardFilter.done.matches(doneCards[0]) == true)

        // Done project with no deploy task picks the latest completed task.
        let noDeployProject = Project(id: 3, app: "claudio", title: "Small Fix", status: "done", createdAt: Date(timeIntervalSince1970: 10))
        let noDeployTasks = [
            makeTask(5, projectId: 3, title: "Earlier", status: "done", created: 10, completed: 20),
            makeTask(6, projectId: 3, title: "Latest", status: "done", created: 10, completed: 50),
        ]
        let noDeployCards = ProjectCardBuilder.build(projects: [noDeployProject], tasks: noDeployTasks, openQuestions: [], reviews: [])
        #expect(noDeployCards[0].pages[0].id == "task:6")
        #expect(noDeployCards[0].pages[0].title == "Latest")
        #expect(noDeployCards[0].pages[0].cta == .followUp(taskID: 6))
    }

    @Test func cardsSortNewestFirstByLastActivityAtWithHigherIDTieBreaker() {
        let pOld = Project(id: 1, app: "claudio", title: "Old", status: "active", createdAt: Date(timeIntervalSince1970: 100))
        let pTieLow = Project(id: 2, app: "claudio", title: "Tie Low", status: "active", createdAt: Date(timeIntervalSince1970: 200))
        let pTieHigh = Project(id: 5, app: "claudio", title: "Tie High", status: "active", createdAt: Date(timeIntervalSince1970: 200))
        let pBumpedByReview = Project(id: 3, app: "claudio", title: "Bumped", status: "active", createdAt: Date(timeIntervalSince1970: 50))

        let tasks = [
            makeTask(10, projectId: 1, status: "done", created: 100, completed: 150),
            makeTask(11, projectId: 2, status: "running", created: 100, started: 200),
            makeTask(12, projectId: 5, status: "running", created: 100, started: 200),
            makeTask(13, projectId: 3, status: "running", created: 50, started: 60),
        ]
        let reviews = [
            makeReview(90, taskId: 13, status: .open, created: 500),
        ]

        let cards = ProjectCardBuilder.build(
            projects: [pOld, pTieLow, pTieHigh, pBumpedByReview],
            tasks: tasks,
            openQuestions: [],
            reviews: reviews
        )

        #expect(cards.map(\.id) == ["project:3", "project:5", "project:2", "project:1"])
        #expect(cards[0].lastActivityAt == Date(timeIntervalSince1970: 500))
        #expect(cards[1].lastActivityAt == Date(timeIntervalSince1970: 200))
        #expect(cards[2].lastActivityAt == Date(timeIntervalSince1970: 200))
        #expect(cards[3].lastActivityAt == Date(timeIntervalSince1970: 150))
    }

    @Test func standaloneRunningTaskWithOpenReviewHasTwoPagesInPriorityOrder() {
        let task = makeTask(42, projectId: nil, title: "Write spec", status: "running", created: 100, started: 120, actions: [TaskAction(trigger: "complete")])
        let review = makeReview(88, taskId: 42, title: "Spec v1", status: .open, created: 130)

        let cards = ProjectCardBuilder.build(projects: [], tasks: [task], openQuestions: [], reviews: [review])
        #expect(cards.count == 1)
        #expect(cards[0].id == "task:42")
        #expect(cards[0].pages.map(\.id) == ["review:88", "task:42"])
        #expect(cards[0].pages.map(\.stage) == [.review, .running])
    }
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ProjectCardsTests`
Expected: FAIL to compile (`type 'ProjectCardBuilder' has no member 'build'`).

- [ ] **Step 3: Implement `ProjectCardBuilder.build` in `ios/Sources/ClaudioCore/ProjectCards.swift`**

Add `build(...)` and its private helpers inside `extension ProjectCardBuilder` (or directly in `enum ProjectCardBuilder`) in `ios/Sources/ClaudioCore/ProjectCards.swift`:

```swift
extension ProjectCardBuilder {
    /// Builds all project and standalone cards across all apps, sorted newest-first by `lastActivityAt`
    /// with higher numeric ID as tie-breaker.
    public static func build(
        projects: [Project],
        tasks: [ClaudioTask],
        openQuestions: [Question],
        reviews: [Review],
        projectTitles: [Int64: String] = [:]
    ) -> [ProjectCard] {
        let liveTasks = deduplicatedLiveTasks(tasks)
        let tasksByID = Dictionary(uniqueKeysWithValues: liveTasks.map { ($0.id, $0) })

        var tasksByProject: [Int64: [ClaudioTask]] = [:]
        var standaloneTasks: [ClaudioTask] = []
        for task in liveTasks {
            if let pid = task.projectId {
                tasksByProject[pid, default: []].append(task)
            } else {
                standaloneTasks.append(task)
            }
        }

        // Index known projects; synthesize fallback metadata for any projectId only seen on tasks.
        var projectsByID = Dictionary(projects.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
        for (pid, group) in tasksByProject where projectsByID[pid] == nil {
            projectsByID[pid] = synthesizeProject(id: pid, tasks: group, titles: projectTitles)
        }

        // Group open questions by taskId (or taskless).
        var questionsByTaskID: [Int64: [Question]] = [:]
        var tasklessQuestions: [Question] = []
        for q in openQuestions where q.isOpen {
            if let tid = q.taskId {
                questionsByTaskID[tid, default: []].append(q)
            } else {
                tasklessQuestions.append(q)
            }
        }
        for tid in questionsByTaskID.keys {
            questionsByTaskID[tid]?.sort { $0.id < $1.id }
        }

        // Map open reviews to project clusters, standalone tasks, or taskless cards.
        // Revising reviews wait on an agent, not the user, so they never create Review pages.
        var revisionReviewToProject: [Int64: Int64] = [:]
        var revisionReviewToStandaloneTask: [Int64: Int64] = [:]
        for task in liveTasks {
            guard let rid = task.revisionReviewId else { continue }
            if let pid = task.projectId {
                revisionReviewToProject[rid] = pid
            } else {
                revisionReviewToStandaloneTask[rid] = task.id
            }
        }

        var reviewsByProject: [Int64: [Review]] = [:]
        var reviewsByStandaloneTask: [Int64: [Review]] = [:]
        var tasklessReviews: [Review] = []
        var seenReviewIDs = Set<Int64>()
        for review in reviews where review.status == .open && seenReviewIDs.insert(review.id).inserted {
            if let pid = revisionReviewToProject[review.id] {
                reviewsByProject[pid, default: []].append(review)
            } else if let tid = review.taskId, let task = tasksByID[tid] {
                if let pid = task.projectId {
                    reviewsByProject[pid, default: []].append(review)
                } else {
                    reviewsByStandaloneTask[task.id, default: []].append(review)
                }
            } else if let tid = revisionReviewToStandaloneTask[review.id] {
                reviewsByStandaloneTask[tid, default: []].append(review)
            } else {
                tasklessReviews.append(review)
            }
        }

        var cards: [ProjectCard] = []

        // 1. Project cluster cards (only projects with >= 1 non-cancelled task).
        for (pid, clusterTasks) in tasksByProject {
            guard !clusterTasks.isEmpty, let project = projectsByID[pid] else { continue }
            var clusterQuestions: [Int64: [Question]] = [:]
            for task in clusterTasks {
                if let qs = questionsByTaskID.removeValue(forKey: task.id) {
                    clusterQuestions[task.id] = qs
                }
            }
            let clusterReviews = reviewsByProject[pid] ?? []
            if let card = buildProjectCard(
                project: project,
                tasks: clusterTasks,
                questionsByTask: clusterQuestions,
                reviews: clusterReviews,
                projectTitles: projectTitles
            ) {
                cards.append(card)
            }
        }

        // 2. Standalone task cards.
        for task in standaloneTasks {
            let qs = questionsByTaskID.removeValue(forKey: task.id) ?? []
            let rs = reviewsByStandaloneTask[task.id] ?? []
            if let card = buildStandaloneTaskCard(task: task, questions: qs, reviews: rs) {
                cards.append(card)
            }
        }

        // 3. Orphaned open questions whose taskId is not in liveTasks.
        for (tid, qs) in questionsByTaskID where !qs.isEmpty {
            let app = qs[0].app
            let lastActivity = qs.map(\.createdAt).max() ?? .distantPast
            let page = ProjectCardPage(
                id: "question-task:\(tid)",
                stage: .question,
                title: "Task #\(tid)",
                cta: .answerTask(taskID: tid, questionIDs: qs.map(\.id)),
                route: .task(tid),
                questions: qs
            )
            cards.append(ProjectCard(
                id: "question-task:\(tid)",
                appName: displayAppName(app),
                app: app,
                projectId: nil,
                projectTitle: nil,
                pages: [page],
                lastActivityAt: lastActivity,
                sortID: tid
            ))
        }

        // 4. Taskless open question cards.
        for q in tasklessQuestions {
            let title = nonEmptyTrimmed(q.question) ?? nonEmptyTrimmed(q.header) ?? "Question #\(q.id)"
            let page = ProjectCardPage(
                id: "question:\(q.id)",
                stage: .question,
                title: title,
                cta: .answerQuestion(q),
                route: .question(q),
                questions: [q]
            )
            cards.append(ProjectCard(
                id: "question:\(q.id)",
                appName: displayAppName(q.app),
                app: q.app,
                projectId: nil,
                projectTitle: nil,
                pages: [page],
                lastActivityAt: q.createdAt,
                sortID: q.id
            ))
        }

        // 5. Taskless open review cards.
        for review in tasklessReviews {
            let title = nonEmptyTrimmed(review.title) ?? "Review #\(review.id)"
            let page = ProjectCardPage(
                id: "review:\(review.id)",
                stage: .review,
                title: title,
                cta: .openReview(reviewID: review.id),
                route: .review(review.id),
                review: review
            )
            cards.append(ProjectCard(
                id: "review:\(review.id)",
                appName: displayAppName(review.app),
                app: review.app,
                projectId: nil,
                projectTitle: nil,
                pages: [page],
                lastActivityAt: review.createdAt,
                sortID: review.id
            ))
        }

        return cards.sorted { lhs, rhs in
            if lhs.lastActivityAt != rhs.lastActivityAt {
                return lhs.lastActivityAt > rhs.lastActivityAt
            }
            if lhs.sortID != rhs.sortID {
                return lhs.sortID > rhs.sortID
            }
            return lhs.id < rhs.id
        }
    }

    // MARK: - Project Cluster Card

    private static func buildProjectCard(
        project: Project,
        tasks: [ClaudioTask],
        questionsByTask: [Int64: [Question]],
        reviews: [Review],
        projectTitles: [Int64: String]
    ) -> ProjectCard? {
        let resolvedTitle = nonEmptyTrimmed(project.title)
            ?? nonEmptyTrimmed(projectTitles[project.id])
            ?? "Project #\(project.id)"
        let tasksByID = Dictionary(uniqueKeysWithValues: tasks.map { ($0.id, $0) })
        let questionTaskIDs = Set(questionsByTask.keys)
        let allTasksDone = tasks.allSatisfy { $0.displayStatus == "done" }

        var pages: [ProjectCardPage] = []

        // 1. Needs review (oldest createdAt, then id asc).
        let needsReview = tasks
            .filter { $0.displayStatus == "needs_review" }
            .sorted(by: oldestCreated)
        for task in needsReview {
            pages.append(makeTaskPage(task, stage: .needsReview, projectTitle: resolvedTitle))
        }

        // 2. Question (oldest open question.id asc).
        let sortedQuestionGroups = questionsByTask
            .filter { !$0.value.isEmpty }
            .sorted { lhs, rhs in
                let lid = lhs.value[0].id
                let rid = rhs.value[0].id
                if lid != rid { return lid < rid }
                return lhs.key < rhs.key
            }
        for (tid, qs) in sortedQuestionGroups {
            let task = tasksByID[tid]
            let title = task.map { TaskDisplay.title(for: $0, projectTitle: resolvedTitle) } ?? "Task #\(tid)"
            pages.append(ProjectCardPage(
                id: "question-task:\(tid)",
                stage: .question,
                title: title,
                cta: .answerTask(taskID: tid, questionIDs: qs.map(\.id)),
                route: .task(tid),
                task: task,
                questions: qs,
                secondaryActions: task.map { secondaryActions(for: $0, primaryCTA: .answerTask(taskID: tid, questionIDs: qs.map(\.id))) } ?? [],
                tmuxSession: task.flatMap { sessionIfActive($0, stage: .question) }
            ))
        }

        // 3. Review (newest review.createdAt desc, then id desc).
        let sortedReviews = reviews.sorted { lhs, rhs in
            if lhs.createdAt != rhs.createdAt { return lhs.createdAt > rhs.createdAt }
            return lhs.id > rhs.id
        }
        for review in sortedReviews {
            let title = nonEmptyTrimmed(review.title) ?? "Review #\(review.id)"
            pages.append(ProjectCardPage(
                id: "review:\(review.id)",
                stage: .review,
                title: title,
                cta: .openReview(reviewID: review.id),
                route: .review(review.id),
                review: review
            ))
        }

        // 4. Draft (collapse non-revision drafts into one project approval page).
        let eligibleDrafts = tasks
            .filter { $0.displayStatus == "draft" && !TaskDisplay.isAwaitingOrchestrator($0) && $0.revisionReviewId == nil }
            .sorted(by: oldestCreated)
        if let firstDraft = eligibleDrafts.first {
            let approvableIDs = eligibleDrafts
                .filter { hasAction($0, trigger: TaskDisplay.approveTrigger) }
                .map(\.id)
            let draftCTA: ProjectCardCTA = approvableIDs.isEmpty
                ? .openTask(taskID: firstDraft.id)
                : .approveProject(projectID: project.id, app: project.app, taskIDs: approvableIDs)
            pages.append(ProjectCardPage(
                id: "project-drafts:\(project.id)",
                stage: .draft,
                title: TaskDisplay.title(for: firstDraft, projectTitle: resolvedTitle),
                cta: draftCTA,
                route: .taskDetail(firstDraft.id),
                task: firstDraft,
                draftCount: eligibleDrafts.count,
                secondaryActions: secondaryActions(for: firstDraft, primaryCTA: draftCTA)
            ))
        }

        // 6. Deploying (running or completing deploy tasks without an open question).
        let runningOrCompleting = tasks.filter {
            ($0.displayStatus == "running" || $0.displayStatus == "completing") && !questionTaskIDs.contains($0.id)
        }
        let deploying = runningOrCompleting
            .filter { $0.taskKind == .deploy }
            .sorted(by: oldestStarted)
        for task in deploying {
            pages.append(makeTaskPage(task, stage: .deploying, projectTitle: resolvedTitle))
        }

        // 7. Planning / Running (shared tier, oldest startedAt ?? createdAt asc, then id asc).
        let planningAndRunning = runningOrCompleting
            .filter { task in
                let s = stage(for: task)
                return s == .planning || s == .running
            }
            .sorted(by: oldestStarted)
        for task in planningAndRunning {
            pages.append(makeTaskPage(task, stage: stage(for: task), projectTitle: resolvedTitle))
        }

        // 8. Merging (completing non-deploy, non-plan tasks).
        let merging = runningOrCompleting
            .filter { stage(for: $0) == .merging }
            .sorted(by: oldestStarted)
        for task in merging {
            pages.append(makeTaskPage(task, stage: .merging, projectTitle: resolvedTitle))
        }

        // 9. Queued (collapse to the next task in QueuedTasks running order).
        if let nextQueued = QueuedTasks.select(from: tasks).first {
            pages.append(makeTaskPage(nextQueued, stage: .queued, projectTitle: resolvedTitle))
        }

        // 10. Done (all non-cancelled tasks are done; prefer deploy task else latest completed).
        if allTasksDone, let representative = doneRepresentative(from: tasks) {
            pages.append(makeTaskPage(representative, stage: .done, projectTitle: resolvedTitle))
        }

        // Safety fallback: if a project only has revision-blocked drafts whose review is revising,
        // emit a non-approvable Draft page so a non-empty project card never has zero pages.
        if pages.isEmpty, let first = tasks.sorted(by: oldestCreated).first {
            let fallbackCTA = ProjectCardCTA.openTask(taskID: first.id)
            pages.append(ProjectCardPage(
                id: "project-drafts:\(project.id)",
                stage: .draft,
                title: TaskDisplay.title(for: first, projectTitle: resolvedTitle),
                cta: fallbackCTA,
                route: .taskDetail(first.id),
                task: first,
                draftCount: tasks.count,
                secondaryActions: secondaryActions(for: first, primaryCTA: fallbackCTA)
            ))
        }

        let lastActivity = latestActivity(
            projectCreatedAt: project.createdAt,
            tasks: tasks,
            questions: questionsByTask.values.flatMap { $0 },
            reviews: reviews
        )

        return ProjectCard(
            id: "project:\(project.id)",
            appName: displayAppName(project.app),
            app: project.app,
            projectId: project.id,
            projectTitle: resolvedTitle,
            pages: pages,
            lastActivityAt: lastActivity,
            sortID: project.id
        )
    }

    // MARK: - Standalone Task Card

    private static func buildStandaloneTaskCard(
        task: ClaudioTask,
        questions: [Question],
        reviews: [Review]
    ) -> ProjectCard? {
        var pages: [ProjectCardPage] = []
        let taskStage = stage(for: task)

        if taskStage == .needsReview {
            pages.append(makeTaskPage(task, stage: .needsReview, projectTitle: nil))
        }

        if !questions.isEmpty {
            let cta = ProjectCardCTA.answerTask(taskID: task.id, questionIDs: questions.map(\.id))
            pages.append(ProjectCardPage(
                id: "question-task:\(task.id)",
                stage: .question,
                title: TaskDisplay.title(for: task, projectTitle: nil),
                cta: cta,
                route: .task(task.id),
                task: task,
                questions: questions,
                secondaryActions: secondaryActions(for: task, primaryCTA: cta),
                tmuxSession: sessionIfActive(task, stage: .question)
            ))
        }

        let sortedReviews = reviews.sorted { lhs, rhs in
            if lhs.createdAt != rhs.createdAt { return lhs.createdAt > rhs.createdAt }
            return lhs.id > rhs.id
        }
        for review in sortedReviews {
            let title = nonEmptyTrimmed(review.title) ?? "Review #\(review.id)"
            pages.append(ProjectCardPage(
                id: "review:\(review.id)",
                stage: .review,
                title: title,
                cta: .openReview(reviewID: review.id),
                route: .review(review.id),
                review: review
            ))
        }

        let suppressRunningForQuestion = !questions.isEmpty
            && (task.displayStatus == "running" || task.displayStatus == "completing")
        let suppressDraftForRevisionReview = taskStage == .draft
            && task.revisionReviewId != nil
            && !sortedReviews.isEmpty

        if taskStage != .needsReview && !suppressRunningForQuestion && !suppressDraftForRevisionReview {
            pages.append(makeTaskPage(task, stage: taskStage, projectTitle: nil))
        }

        guard !pages.isEmpty else { return nil }

        let lastActivity = latestActivity(
            projectCreatedAt: nil,
            tasks: [task],
            questions: questions,
            reviews: reviews
        )

        return ProjectCard(
            id: "task:\(task.id)",
            appName: displayAppName(task.app),
            app: task.app,
            projectId: nil,
            projectTitle: nil,
            pages: pages,
            lastActivityAt: lastActivity,
            sortID: task.id
        )
    }

    // MARK: - Page & Activity Helpers

    private static func makeTaskPage(
        _ task: ClaudioTask,
        stage: ProjectCardStage,
        projectTitle: String?
    ) -> ProjectCardPage {
        let primaryCTA = cta(for: task, stage: stage)
        return ProjectCardPage(
            id: "task:\(task.id)",
            stage: stage,
            title: TaskDisplay.title(for: task, projectTitle: projectTitle),
            cta: primaryCTA,
            route: .taskDetail(task.id),
            task: task,
            draftCount: stage == .draft ? 1 : 0,
            isBeingPlaced: stage == .placing && task.beingPlaced,
            orchestratorError: stage == .placing ? nonEmptyTrimmed(task.orchestratorError) : nil,
            isForced: stage == .queued && task.forced,
            secondaryActions: secondaryActions(for: task, primaryCTA: primaryCTA),
            tmuxSession: sessionIfActive(task, stage: stage)
        )
    }

    private static func sessionIfActive(_ task: ClaudioTask, stage: ProjectCardStage) -> String? {
        switch stage {
        case .needsReview, .question, .planning, .running, .merging, .deploying:
            return nonEmptyTrimmed(task.tmuxSession)
        default:
            return nil
        }
    }

    private static func doneRepresentative(from tasks: [ClaudioTask]) -> ClaudioTask? {
        let deploys = tasks.filter { $0.taskKind == .deploy }
        let pool = deploys.isEmpty ? tasks : deploys
        return pool.max { lhs, rhs in
            let lDate = lhs.completedAt ?? lhs.createdAt
            let rDate = rhs.completedAt ?? rhs.createdAt
            if lDate != rDate { return lDate < rDate }
            return lhs.id < rhs.id
        }
    }

    private static func latestActivity(
        projectCreatedAt: Date?,
        tasks: [ClaudioTask],
        questions: [Question],
        reviews: [Review]
    ) -> Date {
        var latest = projectCreatedAt ?? .distantPast
        for task in tasks {
            latest = max(latest, task.createdAt)
            if let started = task.startedAt { latest = max(latest, started) }
            if let completed = task.completedAt { latest = max(latest, completed) }
        }
        for q in questions {
            latest = max(latest, q.createdAt)
        }
        for r in reviews {
            latest = max(latest, r.createdAt)
        }
        return latest
    }

    private static func oldestCreated(_ lhs: ClaudioTask, _ rhs: ClaudioTask) -> Bool {
        if lhs.createdAt != rhs.createdAt { return lhs.createdAt < rhs.createdAt }
        return lhs.id < rhs.id
    }

    private static func oldestStarted(_ lhs: ClaudioTask, _ rhs: ClaudioTask) -> Bool {
        let lDate = lhs.startedAt ?? lhs.createdAt
        let rDate = rhs.startedAt ?? rhs.createdAt
        if lDate != rDate { return lDate < rDate }
        return lhs.id < rhs.id
    }

    private static func displayAppName(_ raw: String) -> String {
        nonEmptyTrimmed(raw) ?? InboxOutline.noAppName
    }

    private static func nonEmptyTrimmed(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines),
              !trimmed.isEmpty else { return nil }
        return trimmed
    }
}
```

- [ ] **Step 4: Run Swift core tests to verify they pass**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ProjectCardsTests`
Expected: PASS (all tests in `ProjectCardsTests`).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/ProjectCards.swift ios/Tests/ClaudioCoreTests/ProjectCardsTests.swift
git commit -m "core: implement ProjectCardBuilder grouping, carousel ordering and sorting"
```

---

### Task 7: Wire `APIClient.allProjects()` (with 404 fallback) and `InboxStore` project loading

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift:72-80`
- Modify: `ios/Sources/Claudio/InboxStore.swift:54-60, 107-127, 173-180, 417-430, 656-733, 1374-1413, 1448-1505`

> **Note on Linux testing:** `ios/Sources/Claudio/` is the Apple SwiftUI target excluded when `CLAUDIO_CORE_ONLY=1` is set on Linux. All pure fallback logic (`ProjectCardBuilder.fallbackProjects`) and route building (`APIRoutes.allProjects`) are already unit-tested in `ClaudioCoreTests` (Tasks 3 and 5). Plan 2 builds the full app target on macOS/iOS.

- [ ] **Step 1: Add `APIClient.allProjects()` in `ios/Sources/Claudio/APIClient.swift`**

In `ios/Sources/Claudio/APIClient.swift`, right after `projects(app:)` (line 77), add:

```swift
    /// Every project across all apps, newest first; nil when an older server answers 404.
    func allProjects() async throws -> [Project]? {
        try await getOptional([Project].self, APIRoutes.allProjects(baseURL))
    }
```

- [ ] **Step 2: Add `projects`, `projectCards`, and 404-aware fetch state to `ios/Sources/Claudio/InboxStore.swift`**

1. Right above `var projectTitles: [Int64: String] = [:]` (line 56), add `projects`:

```swift
    /// Every project across all apps (from GET /api/projects, or synthesized from tasks when an
    /// older server answers 404).
    var projects: [Project] = []
    /// Project titles by id, from loaded graphs, GET /api/projects and GET /api/apps/{app}/projects.
    /// Task rows use them to name a project's deploy task.
    var projectTitles: [Int64: String] = [:]
```

2. In `forgetTasks()` (lines 107–127), clear `projects`, reset `projectsUnsupported`, and bump `projectsGen`:

```swift
        tasks = []
        projects = []
        projectsUnsupported = false
        projectsGen &+= 1
        queuedOrder = nil
```

3. Right after `@ObservationIgnored private var tasksGen: UInt64 = 0` (around line 149), add:

```swift
    @ObservationIgnored private var projectsGen: UInt64 = 0
    /// True once GET /api/projects answered 404 on the current server; cleared on reconnect/switch.
    @ObservationIgnored private var projectsUnsupported = false
```

4. Right after `var inboxOutline: InboxOutline` (around line 424), add `projectCards`:

```swift
    /// Project and standalone cards across all apps, newest first, for the Cards view.
    var projectCards: [ProjectCard] {
        ProjectCardBuilder.build(
            projects: projects,
            tasks: tasks,
            openQuestions: open,
            reviews: reviews,
            projectTitles: projectTitles
        )
    }
```

5. Add the private `ProjectsFetch` helper right above `nextTasksGen()` (around line 1495):

```swift
    private enum ProjectsFetch: Sendable {
        case loaded([Project])
        case unsupported
        case failed
    }

    nonisolated private static func fetchAllProjects(using c: APIClient) async -> ProjectsFetch {
        do {
            if let list = try await c.allProjects() {
                return .loaded(list)
            }
            return .unsupported
        } catch {
            return .failed
        }
    }

    @discardableResult
    private func applyProjectsFetch(_ result: ProjectsFetch, generation: UInt64) -> Bool {
        guard generation == projectsGen else { return true }
        switch result {
        case .loaded(let list):
            projectsUnsupported = false
            projects = list
            setProjectTitles(list)
            return true
        case .unsupported:
            projectsUnsupported = true
            projects = ProjectCardBuilder.fallbackProjects(from: tasks, titles: projectTitles)
            return true
        case .failed:
            return false
        }
    }

    private func nextProjectsGen() -> UInt64 {
        projectsGen &+= 1
        return projectsGen
    }
```

6. In `setTasks(_:generation:)` (lines 1489–1494), keep fallback projects fresh on older servers whenever tasks change:

```swift
    private func setTasks(_ list: [ClaudioTask], generation: UInt64) {
        guard generation == tasksGen else { return }
        tasks = list
        if projectsUnsupported {
            projects = ProjectCardBuilder.fallbackProjects(from: list, titles: projectTitles)
        }
        completed = CompletedPaging.apply(allTasks: list, to: completed)
        loadMissingProjectTitles()
    }
```

7. In `refresh()` (lines 656–733), fetch `allProjects` in parallel with `questions`, `apps`, `tasks`, and `reviews` and apply it right after `setTasks`:

```swift
        let listGen = nextAppsGen()
        async let o = client.questions(status: "open")
        async let a = client.questions(status: "answered")
        async let fetchedApps = client.apps()
        let tGen = nextTasksGen()
        // Optional: a failed tasks fetch only costs the task titles, never the questions.
        async let fetchedTasks: [ClaudioTask]? = try? client.tasks()
        let pGen = nextProjectsGen()
        // Optional too: a 404 falls back to task metadata, and a transient error retries in syncApps.
        async let fetchedProjects = Self.fetchAllProjects(using: client)
        // Optional too: an old server or a failed fetch never costs the questions.
        let reviewsFetch = reviewsOrder.begin()
        async let fetchedReviews: [Review]? = try? client.reviews()
        let (openList, answeredList, appList) = try await (o, a, fetchedApps)
        let (taskList, projectsResult, reviewList) = await (fetchedTasks, fetchedProjects, fetchedReviews)
        try Task.checkCancellation()
        // The old server's lists: its cards are not this one's, and its backlog is not news.
        guard server == serverURL else { throw CancellationError() }
        setApps(appList, generation: listGen)
        if let taskList {
            setTasks(taskList, generation: tGen)
        } else {
            scheduleAppSync()
        }
        if !applyProjectsFetch(projectsResult, generation: pGen) {
            scheduleAppSync()
        }
```

8. In `syncApps()` (lines 1374–1413), fetch `allProjects` alongside `apps`, `tasks`, and `graphs` (skipping redundant 404 calls once `projectsUnsupported` is true; `refresh()` re-probes on reconnect):

```swift
    private func syncApps() async -> Bool {
        let c = client
        let server = serverURL
        let shown = watchedApps.keys
        let listGen = nextAppsGen()
        let tGen = nextTasksGen()
        let pGen = nextProjectsGen()
        let probeProjects = !projectsUnsupported
        let retry = reviewsOrder.needsRetry
            ? (reviews: reviewsOrder.begin(), changes: changesDuringFetch.begin()) : nil
        async let refreshedReviews: [Review]? = retry == nil ? nil : try? c.reviews()
        async let refreshedApps: [AppSummary]? = try? c.apps()
        async let refreshedTasks: [ClaudioTask]? = try? c.tasks()
        async let refreshedProjects: ProjectsFetch = probeProjects ? Self.fetchAllProjects(using: c) : .unsupported
        async let graphsFetched = fetchGraphs(shown)
        let (list, taskList, projectsResult, gotGraphs) = await (refreshedApps, refreshedTasks, refreshedProjects, graphsFetched)
        let reviewList = await refreshedReviews
        let missed = retry.map { changesDuringFetch.end($0.changes) } ?? []
        guard !Task.isCancelled, server == serverURL else { return true }
        if let retry {
            if let reviewList {
                if reviewsOrder.accept(retry.reviews) {
                    let known = knownCards, newReviews = reviewsLoaded
                    reviewsLoaded = true
                    reviews = reviewList
                    for change in missed where change.isReview { apply(change) }
                    notifyMissed(reviews: newReviews ? reviews : [], known: known)
                    syncBadge()
                }
            } else {
                reviewsOrder.fail(retry.reviews)
            }
        }
        if let list {
            setApps(list, generation: listGen)
        }
        if let taskList {
            setTasks(taskList, generation: tGen)
        }
        let gotProjects = applyProjectsFetch(projectsResult, generation: pGen)
        return list != nil && taskList != nil && gotProjects && gotGraphs && !reviewsOrder.needsRetry
    }
```

9. In `refreshApps(_ changed: [String])` (lines 1448–1462), also refresh projects right after local mutations (such as `approveProject`, `fire`, or task create/delete):

```swift
    private func refreshApps(_ changed: [String]) async {
        appSyncTask?.cancel()
        let c = client
        let server = serverURL
        let listGen = nextAppsGen()
        let tGen = nextTasksGen()
        let pGen = nextProjectsGen()
        let probeProjects = !projectsUnsupported
        // The cancelled sync may have been about another graph on screen, so fetch them all.
        let shown = Set(watchedApps.keys).union(changed).sorted()
        async let fetchedApps: [AppSummary]? = try? c.apps()
        async let graphsFetched = fetchGraphs(shown)
        async let fetchedTasks: [ClaudioTask]? = try? c.tasks()
        async let fetchedProjects: ProjectsFetch = probeProjects ? Self.fetchAllProjects(using: c) : .unsupported
        let (list, gotGraphs, taskList, projectsResult) = await (fetchedApps, graphsFetched, fetchedTasks, fetchedProjects)
        guard server == serverURL else { return }
        if let list { setApps(list, generation: listGen) }
        if let taskList { setTasks(taskList, generation: tGen) }
        let gotProjects = applyProjectsFetch(projectsResult, generation: pGen)
        if list == nil || !gotGraphs || taskList == nil || !gotProjects || reviewsOrder.needsRetry { scheduleAppSync() }
    }
```

- [ ] **Step 3: Run full verification test suites**

Run:
```bash
go test -race ./... && (cd ios && CLAUDIO_CORE_ONLY=1 swift test)
```
Expected: Both Go and Swift core test suites pass completely.

- [ ] **Step 4: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift ios/Sources/Claudio/InboxStore.swift
git commit -m "ios: load all projects in APIClient and InboxStore with 404 fallback"
```
