# Project Cards View — Design

Date: 2026-12-30 · Status: proposed · Task: #1345

## 1. Summary

Today, following one project from idea to deploy means jumping across **Tasks › Inbox** (drafts,
questions, reviews, running, needs review), **Tasks › Queued** (placement queue and running order),
**Tasks › Completed** (finished work) and **Apps › Graph** (project clusters).

This spec adds a new main view called **Cards** — a tab in the bottom tab bar on iPhone (next to
New Task, Tasks and Apps) and a wide-column row in the Mac sidebar — that shows every project
cluster as a single card in one grid: what needs the user first, then active work, then the rest. Each card evolves visually as its project moves
through Claudio's real lifecycle stages, puts its call-to-action buttons directly on the card, and
acts as a horizontal carousel when a project has multiple active or actionable states at once.

**How this spec decides the card layout:** Section 2 offers three distinct arrangements (**A**,
**B** and **C**) rendered at identical iPhone width with identical example data. **The arrangement
you pick in this review (or in your approval note) is the one to build; if you pick none, Proposal
A (recommended) is built.**

![Cards tab on iPhone showing the 2-column grid and bottom tab bar; the filter chips at the top were later removed](images/project-cards/grid-overview.png)

## 2. Three Card Proposals (Choose One)

All three proposals keep the exact information hierarchy you asked for, top to bottom:

1. **App name**
2. **Project name** (or a muted *Standalone task* label for a task with no project)
3. **Task title** (or open review / question title)
4. **Action button** directly on the card

All three are shown at real iPhone 2-column grid width (`178 pt` per card inside a `390 pt` screen)
across the same 10 projects covering every stage, including multi-state carousel cards (`1/3`,
`1/2`, `2/2`, `2/3`).

```radio
Which card arrangement should we build for the Cards view?
- **A. Stage Header Band** (recommended)
  Full-bleed stage-colored header band across the top with icon, stage label and a `1/3` page pill on multi-state cards. Swipe anywhere on the card body to flip states (tracked by centered page dots), with a full-width action button pinned to the bottom. Easiest to scan in a 2-column grid and gives task titles and buttons the full inner width.
  ![Proposal A: Stage Header Band across all 10 stages](images/project-cards/proposal-a.png)
- **B. Left Stage Rail + Deck Peek**
  Mirrors Claudio's Inbox outline with a 5 pt colored vertical rail on the left edge and a compact stage pill beside the app name. Multi-state cards show a stacked-deck edge underneath and an inline `‹ 1/3 ›` stepper next to the action button (tappable as well as swipeable — especially handy on Mac without horizontal touch gestures).
  ![Proposal B: Left Stage Rail + Deck Peek across all 10 stages](images/project-cards/proposal-b.png)
- **C. Lifecycle Track + Inner Slide**
  A 5-segment progress track (`Draft → Plan → Run → Deploy → Done`) across the top fills green as the project advances and colors the active segment by stage. App name and Project name stay anchored at the top while only the white inner Task + Action slide swipes horizontally, with the adjacent slide peeking in from the edge.
  ![Proposal C: Lifecycle Track + Inner Slide across all 10 stages](images/project-cards/proposal-c.png)
```

## 3. Stages and Visual Encoding

No new server or database statuses are invented. Every stage is derived strictly from Claudio's
existing task `display_status`, `kind`, flags (`orchestrator_needed`, `being_placed`,
`waiting_for_answer`, `forced`), open `Question`, open `Review`, and `project.status`
(`internal/model/model.go`, `internal/lifecycle/lifecycle.go`, `ios/Sources/ClaudioCore/TaskDisplay.swift`,
`ios/Sources/ClaudioCore/GraphModels.swift`).

Colors match existing Inbox and Graph colors (`InboxOutlineViews.swift`, `GraphNodeViews.swift`).

| Stage | Derived from (real fields) | Color & symbol | Card visual | Primary CTA on card |
|---|---|---|---|---|
| **Needs review** | `task.displayStatus == "needs_review"` (`launch_failed`, `merge_failed`, `session_lost`) | Red · `exclamationmark.triangle.fill` | High-contrast red stage cue | **Retry merge** (`retry_merge` from `task.actions`); **Resolve** (`resolve`) in card context menu / details |
| **Question** | Open `Question` (`question.isOpen`) linked to a task in the cluster (`task.waitingForAnswer`) or taskless | Orange · `questionmark.circle.fill` | Warm orange stage cue | **Answer** (opens `QuestionDetailView`) |
| **Review** | Open `Review` (`review.status == .open`) linked via `review.taskId` or `task.revisionReviewId` (or taskless) | Purple · `doc.text.fill` | Purple stage cue | **Open review** (opens `ReviewScreen`) |
| **Draft** | `task.displayStatus == "draft"`, `!isAwaitingOrchestrator(task)`, `revisionReviewId == nil` (`needs_approval == true`) | Gray · `pencil` | Neutral gray stage cue, blue CTA | **Approve project** (`POST /api/projects/{id}/approve` with visible draft `task_ids`) for a project cluster; **Approve** (`approve`) for a standalone task |
| **Placing…** | `TaskDisplay.isAwaitingOrchestrator(task)` (`displayStatus == "draft"`, `orchestratorNeeded`, `projectId == nil`) | Gray · `sparkles` (or `ProgressView` when `beingPlaced`) | Dashed card border; label is **Being placed** when `beingPlaced`, **Placing…** otherwise; error triangle if `orchestratorError != nil` | **Open task** (no Approve button: matches `TaskDisplay.canSwipeApprove`, preventing races with the orchestrator) |
| **Queued** | `task.displayStatus == "queued"` (includes `on_hold` with `prev_status == "queued"`) | Blue · `clock.fill` | Blue stage cue; shows `Forced` tag if `task.forced` | **Force run** (`force_run`) only when `TaskDisplay.canForceRun(task)` is true; otherwise **Open task** |
| **Planning** | `task.taskKind == .plan` and `task.displayStatus` in `{"running", "completing"}` | Indigo · `doc.text` | Indigo stage cue with plan icon | **Complete** (`complete` from `task.actions`) while `running`; **Open task** while `completing` |
| **Running** | `task.taskKind` in `{.task, .execute, .explainer}` and `task.displayStatus` in `{"running", "completing"}` (and `!waitingForAnswer`) | Indigo · `play.circle.fill` (Teal while `completing`, label **Merging…**) | Indigo (or teal) stage cue | **Complete** (`complete` from `task.actions`) while `running`; **Open task** while `completing` |
| **Deploying** | `task.taskKind == .deploy` and `task.displayStatus` in `{"running", "completing"}` | Teal · `shippingbox.fill` | Teal stage cue | **Complete** (`complete` from `task.actions`) while `running`; **Open task** while `completing` |
| **Done** | `project.status == "done"` (all live work merged and deploy task done) or standalone `task.displayStatus == "done"` | Green · `checkmark.circle.fill` | Green stage cue | **Follow up** (opens the existing Follow-up sheet for the project's deploy/latest task) |

### Server-driven actions rule

The app never hardcodes which task transitions are permitted (per `docs/superpowers/specs/2026-12-23-task-state-machine-design.md` §10):

- Every transition CTA (`Approve`, `Force run`, `Complete`, `Retry merge`, `Resolve`) is shown **only** when the server includes that trigger in `task.actions` (and for `Approve`, when `!isAwaitingOrchestrator(task)`).
- Destructive triggers (`cancel`, which also requires confirmation `"This stops the running agent."` while running) are **not** placed as primary buttons on a grid card to avoid accidental taps while scrolling; they remain in `TaskDetailsView` and in the card's long-press / right-click context menu.
- Tapping a transition CTA fires `POST /api/tasks/{id}/transitions/{trigger}` (with `expected_revision`) or `POST /api/projects/{id}/approve` (with visible draft `task_ids`). A `409` refusal displays the server's message in `store.notice` and re-renders the card from the returned task.
- A `revising` document review (`review.status == .revising`) waits on an agent, not the user, so it does not create a purple **Review** page; the card instead shows its running/queued revision task (`review.revisionTaskId`).

## 4. Multi-State Carousel Behaviour

A project cluster often has more than one active or actionable thing at once — for example, one
task blocked on a question, another task running in parallel, and a deploy task queued behind them.
Each card is a horizontal carousel over its project's current **state pages**.

### What becomes a carousel page

For a **project cluster** (all non-cancelled tasks with `task.projectId == project.id`, plus any
open `Question` whose `taskId` is in the cluster and any open `Review` whose `taskId` is in the
cluster or referenced by a cluster task's `revisionReviewId`):

- If the project is **not done**:
  - Each `needs_review` task gets a page (**Needs review**).
  - Each task with one or more open questions gets a page (**Question**; if a single task has multiple open questions, tapping **Answer** opens that task's question flow, as in Inbox).
  - Each open `Review` linked to the cluster gets a page (**Review**).
  - Drafts awaiting approval in the cluster collapse into **one Draft page** representing the project approval (showing the first draft's title and **Approve project**, so approving a 4-task draft project is one tap rather than four). If individual drafts need inspection, tapping the card opens the first draft or the app graph.
  - Each `running` or `completing` task (without an open question) gets a page (**Planning**, **Running**, **Merging…**, or **Deploying**).
  - If there are `queued` tasks, the next queued task (in `QueuedTasks` running order) gets **one Queued page** (showing **Force run** when eligible) so a 6-task project doesn't inflate the carousel with 5 identical queued pages.
- If the project is **done**:
  - The card has **one Done page** showing the deploy task (or latest completed task), titled via `TaskDisplay.title(for:projectTitle:)`, with **Follow up**.
- For a **standalone task** (`projectId == nil`), **taskless open question**, or **taskless open review**:
  - The card has **one page** (or two if a standalone running task also has an open review).

### Picking the first page (default face-up state)

Carousel pages are ordered deterministically from highest user urgency to lowest, so the first page
is always what needs the user's attention right now:

1. **Needs review** (oldest `createdAt`, then `id` asc)
2. **Question** (oldest open `question.id` asc)
3. **Review** (newest open `review.createdAt`, then `id` desc)
4. **Draft** (project approval)
5. **Placing…** (unplaced draft)
6. **Deploying** (running/completing deploy task)
7. **Planning** / **Running** (oldest `startedAt ?? createdAt`, then `id` asc)
8. **Merging…** (`completing` non-deploy task)
9. **Queued** (first in `QueuedTasks` running order)
10. **Done**

### Moving the carousel and live updates

- **Gesture:** Horizontal swipe on the card moves between pages (using a horizontal paging `TabView` / `ScrollView(.horizontal)` with `.scrollTargetBehavior(.paging)` so vertical grid scrolling and horizontal card swiping don't fight). On Proposal B, the inline `‹ 1/3 ›` stepper buttons also step directly; on Mac, Proposal A and C also show subtle hover `‹`/`›` chevrons so mouse users never need a trackpad swipe.
- **Stable selection across WebSocket updates:** Each card tracks its currently displayed page by a stable page ID (`"task:\(id)"`, `"question-task:\(taskID)"`, `"review:\(id)"`, `"project-drafts:\(projectID)"`). While the user is looking at page 2, background refreshes keep page 2 visible if that page still exists. If the user acts on a page (e.g. approves drafts or answers a question) and that page disappears, the carousel animates smoothly to the new page 1.
- **A stuck task takes the card over:** when a task newly becomes `needs_review`, its card moves to that task's page even if another page was selected. The user can still swipe away, and later refreshes keep their page until another task gets stuck.
- **Tap targets:** Tapping the **CTA button** runs the action (or opens the question/review/follow-up sheet). Tapping anywhere else on the **card body** pushes the current page's detail screen (`TaskDetailsView`, `QuestionDetailView`, or `ReviewScreen`), which already has "Show in app graph". Long-pressing (iOS) or right-clicking (Mac) a card offers quick links: **Show in app graph**, **Copy session** (when running/needs review), and secondary server-permitted actions (`Resolve`, `Move to draft`, `Cancel`).

## 5. Grouping and Ordering

### Grouping

- **Project clusters:** Every `Project` with at least one non-cancelled task becomes one card (matching `ProjectCluster` in `ios/Sources/ClaudioCore/GraphLayout.swift`). Cancelled tasks are excluded, matching `GET /api/tasks`.
- **Standalone tasks:** Any non-cancelled task with `projectId == nil` (including drafts waiting for the orchestrator to place them) becomes its own card. Once the orchestrator places a draft into a project (or replaces it with project tasks), its standalone card disappears and its project cluster card appears or updates seamlessly.
- **Taskless items:** An open `Question` with `taskId == nil` or an open `Review` with `taskId == nil` becomes its own standalone card so nothing waiting on the user is missed.

### Ordering

The grid always shows every card; there is no filtering. Cards come in three groups, one after the
other in the same grid, with no section headers or extra badges:

1. **Needs me** — cards whose first page is Needs review, Question, Review, or Draft awaiting approval
2. **Active** — the remaining cards with any Placing, Queued, Planning, Running, Merging, or Deploying page
3. **Everything else** — finished projects and tasks, and drafts that cannot be approved yet

A card that both needs the user and is active appears once, in the first group. Inside each group
cards are sorted **newest first**:

- Each card computes `lastActivityAt`: the latest timestamp among `project.createdAt`, its tasks' `createdAt`, `startedAt`, `completedAt`, its open questions' `createdAt`, and its open reviews' `createdAt`.
- Tie-breaker: higher `project.id` (or `task.id` / `review.id` / `question.id`) first.
- On a live update a card moves to its new group or position and keeps the page the user was looking at (Section 4). Pull-to-refresh calls `store.refresh()`.

The first release had filter chips (`All`, `Needs me`, `Active`, `Done`) above a single newest-first
grid, as `grid-overview.png` still shows. They were removed in favor of the pinned groups (task #1357).

## 6. Navigation and Grid Layout (iPhone and Mac)

### iPhone (`ios/Sources/Claudio/InboxView.swift`, `ios/Sources/ClaudioCore/InboxGrouping.swift`)

- Add `case cards` to `AppTab`: `[.newTask, .cards, .tasks, .apps]`.
- In `InboxView`'s `TabView`, add:
  `Tab("Cards", systemImage: "square.grid.2x2", value: AppTab.cards)` with its own `NavigationStack(path: $cardsPath)` and `.statusToolbar()`.
- Default launch tab remains `.tasks` initially (or can be switched to `.cards` once validated).
- **Grid:** `LazyVGrid` with 2 flexible columns on compact width (`12 pt` horizontal padding, `10 pt` column and row spacing -> `178 pt` cards on a `390 pt` iPhone), adapting to `GridItem(.adaptive(minimum: 175, maximum: 220), spacing: 12)` on landscape iPhone and iPad.
- `NavigationDestination` inside the Cards tab reuses `InboxRoute` (`TaskDetailsView`, `QuestionDetailView`, `ReviewScreen`) and passes `onShowInGraph` and `onCreated` identically to `TasksRootView`.

### Mac (`ios/Sources/ClaudioCore/MacNavigation.swift`, `ios/Sources/Claudio/Mac/MacSidebar.swift`, `MacRootView.swift`)

- The Mac app uses a `NavigationSplitView` sidebar instead of a bottom tab bar.
- Add `case cards` to `SidebarItem` in the top fixed section (above or alongside `Inbox`, `Queued`, `Completed`, `Orchestrator Queue`), updating `SidebarItem.fixed` and `⌘1–⌘5` shortcuts (`⌘1` Cards or `⌘1–⌘3` Tasks + `⌘4` Cards + `⌘5` Queue — keeping `⌘1–⌘3` for Inbox/Queued/Completed avoids breaking muscle memory, putting **Cards** at `⌘4` and **Orchestrator Queue** at `⌘5`).
- `SidebarItem.cards.hasListColumn` is `false` (same as `.queue` and `.app`), so the card grid takes the full wide column beside the sidebar.
- **Grid:** `LazyVGrid` with `GridItem(.adaptive(minimum: 220, maximum: 260), spacing: 12)` and `16 pt` padding (3 to 5 columns as the window resizes). Clicking a card body pushes onto the wide column's `NavigationStack` so navigating back restores the exact scroll position.

## 7. Server and API Changes

Most of the data is already fetched by `InboxStore`: `GET /api/tasks` (every non-cancelled task across all apps, including `done`), `GET /api/questions?status=open`, `GET /api/reviews`, `POST /api/tasks/{id}/transitions/{trigger}`, and `POST /api/projects/{id}/approve`.

Only two small server/model additions are needed:

1. **New endpoint: `GET /api/projects`** (`internal/store/projects.go`, `internal/api/projects.go`, `internal/api/api.go`)
   - Returns `[]model.Project` across **all** apps, ordered by `id DESC` (or `id ASC`), with the same derived `status` (`draft`, `active`, `done`) and `approved` flag that `ListProjects(app)` already computes via `queryProjects`.
   - Today only `GET /api/apps/{app}/projects` exists per app, which would require one request per app on connect.
   - `APIClient.allProjects()` calls `GET /api/projects` in `InboxStore.refresh()` and `syncApps()`, with a `404` fallback on older servers (deriving project metadata from `task.projectId` and `task.projectTitle`).
   - No new WebSocket event is required: `InboxStore.syncApps()` already refetches on `task.*` and `orchestrate.*` events, and refetching `GET /api/projects` alongside `GET /api/tasks` keeps project statuses and titles in sync automatically.
2. **Decode `revision_review_id` in Swift** (`ios/Sources/ClaudioCore/GraphModels.swift`)
   - `internal/model/model.go` already sends `revision_review_id` on `Task`, but `ClaudioTask` in Swift does not decode it yet.
   - Adding `public var revisionReviewId: Int64?` (decoded via `decodeIfPresent`) lets `ProjectCardBuilder` link a project-revision review (`"Changes to <project>"`) directly to its project card and hide `Approve` on the draft until the review is decided.

## 8. Testing Strategy

### Go (`go test -race ./...`)

- `Store.ListAllProjects`: empty database, projects across multiple apps, derived status (`draft`, `active`, `done`), `approved` flag, cancelled tasks ignored.
- `GET /api/projects`: 200 JSON array with expected fields and ordering.

### Swift (`CLAUDIO_CORE_ONLY=1 swift test`)

All card grouping, stage derivation, carousel ordering, and sorting logic lives in `ClaudioCore` (`ProjectCards.swift`) so it runs under Linux Swift tests:

- **Grouping:** tasks with matching `projectId` merge into one card; tasks with `projectId == nil` stay individual cards; cancelled tasks are excluded; taskless open questions and open reviews get standalone cards; open questions and reviews (including `revisionReviewId`) attach to their task's project cluster.
- **Stage derivation:** every row of the Section 3 table maps to the exact expected stage, color token, and CTA; `isAwaitingOrchestrator` never exposes `Approve`; `revising` reviews do not create a Review page; CTAs strictly follow `task.actions`.
- **Carousel ordering & stability:** multi-state project surfaces Needs review → Question → Review → Draft → Placing → Deploying → Planning/Running → Merging → Queued → Done in exact priority order; multiple drafts collapse into one project-approval page; multiple queued tasks collapse into one next-queued page; active page ID stays pinned across live updates and falls back to page 1 when resolved.
- **Ordering:** needs-me cards, then active cards, then the rest; a card in both groups appears once, in the first; newest-first by `lastActivityAt` with deterministic ID tie-breaker inside each group; the needs-me and active rules; a card changing group keeps its selected page.
- **Navigation & decoding:** `AppTab.selecting` with `.cards`; `SidebarItem.cards` (`hasListColumn == false`, `forShortcut`); `ClaudioTask` decoding with and without `revision_review_id`.

### Manual verification (iPhone and Mac)

- Verify the chosen arrangement (A, B or C) in Light and Dark mode and at larger Dynamic Type sizes with no clipped text or buttons.
- Swipe carousels horizontally while scrolling the grid vertically on iPhone; verify gesture disambiguation feels natural.
- Tap each card CTA (`Approve project`, `Approve`, `Answer`, `Open review`, `Retry merge`, `Force run`, `Complete`, `Follow up`) and confirm live WebSocket updates transition the card in place, including a `409` conflict notice when a task changes remotely.
- Verify Mac sidebar selection, `⌘4` shortcut, window resizing across 2–5 columns, and hover/click carousel controls.
