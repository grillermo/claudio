# Claudio — Master Build Roadmap & Session Resume Guide

> **For any new Claude / Antigravity session:** Read this file first. It is the single source of truth for building out Claudio phase by phase (M1 through M7). Find the first unchecked phase or wave below, follow its linked spec/plan, and check off completed items as you land them.

---

## 1. Startup Protocol for a New Session

1. **Check live state:** Run `git status -sb && git log -n 10 --oneline` in `~/c/claudio` (and check `~/c/claude-menu` if working on M5 Wave 1).
2. **Locate the next incomplete step** in the [Phase Tracker](#3-phase-tracker) below (or whatever phase the user asked for, e.g. "build M5 Wave 5" or "start M6").
3. **Follow the phase's instructions:**
   - If an implementation plan already exists (e.g. **M5**), execute it task-by-task using `subagent-driven-development` (recommended, respecting the wave DAG so independent tasks run in parallel) or `executing-plans`.
   - If only a design spec exists (e.g. **M3, M4, M6, M7**), invoke `writing-plans` to write `docs/superpowers/plans/YYYY-MM-DD-<milestone>.md` first, run the orchestrator breakdown if the plan is large, get user approval, and then execute.
4. **Update this file:** Check off completed tasks/phases and commit the updated `docs/ROADMAP.md` when a milestone finishes.

---

## 2. System & Repo Map

| Repo / Host | Role |
|---|---|
| `~/c/claudio` | Monorepo: `claudio-server` (Go, Mac Mini `:4610`, SQLite `data/claudio.db`, WebSocket `/ws`), `claudio-proxy` (stdio MCP), `claudio` CLI, `claudio-runner` (M6), and `ios/` Swift package + XcodeGen app |
| `~/c/claude-menu` | `clauto` / `clauton` wrapper (`claude-menu.zsh` + Go account picker `claude-menu` + `cswap`) |
| `~/c/agents-configs` | Global MCP registration, `AskUserQuestion` deny, and superpowers skills (`skills/writing-plans/SKILL.md`, `skills/brainstorming/SKILL.md`) |
| `~/c/server` | Mac Mini Caddy LAN door (`http://192.168.1.1:4610`), `after-reboot.sh`, `backup-sqlite.list` |
| **Mac Mini** (`192.168.1.1`) | Runs `claudio-server` in tmux session `claudio` via `./serve` (deployed automatically by `git-sync` → `./activate`) |
| **PC** (Linux, Swift 6.4.2 + `xtool`) | Primary dev machine, Go tests, `CLAUDIO_CORE_ONLY=1 swift test`, `ios/build.sh` iOS build check, and default `claudio-runner` host |
| **immunemac** (macOS, Xcode 27) | Builds & signs ad-hoc iOS OTA releases (`./deploy`) and the native macOS app (M4) |

---

## 3. Phase Tracker

### Phase M1 — Dark Factory Inbox Round Trip `[DONE]`
- **Spec:** `docs/superpowers/specs/2026-12-20-dark-factory-inbox-design.md`
- **Plan:** `docs/superpowers/plans/2026-12-20-dark-factory-inbox-m1.md`
- [x] `claudio-server` (SQLite, HTTP API, long-poll `/api/wait`, WebSocket `/ws`) running on Mac Mini `:4610`
- [x] `claudio-proxy` (`ask_question`, `record_answer`, `open_questions`) registered globally across machines
- [x] SwiftUI iOS app (`ClaudioCore` + `Claudio`) deployed OTA via `./deploy`

### Phase M2 — APNs Push Notifications & Badges `[DONE]`
- **Spec:** `docs/superpowers/specs/2026-12-20-dark-factory-inbox-design.md`
- **Plan:** `docs/superpowers/plans/2026-12-20-dark-factory-inbox-m2.md`
- [x] `devices` table, sandbox/production APNs routing, token pruning, badge sync, and notification deep-linking (`claudio-ota-v0.1.3`)

---

### Phase M5 — Task Queue & Graph Foundation (`claude-menu` CLI, Server Graph API, Proxy Tools, `claudio` CLI) `[DONE]`
- **Spec:** `docs/superpowers/specs/2026-12-20-task-queue-dependency-graph-design.md`
- **Plan:** `docs/superpowers/plans/2026-12-20-task-queue-m5.md` (orchestrator-verified 9-task, 6-wave DAG; every task ≤40% context window)

Execute wave by wave (tasks in the same wave can run in parallel in isolated worktrees):

- **Wave 1 (parallel):**
  - [x] **Task 1 (`claude-menu-flags`)** — `~/c/claude-menu`: patch `claude-menu.zsh` (`-p` implies `--no-tmux`, `--detached` skips attach & prints session name, `-e KEY=VAL` forwarded via `env`, `--unattended` parsed anywhere), add `bin/clauto` & `bin/clauton` shims symlinked into `~/.local/bin`, verify `zsh ~/c/claude-menu/tests/flags_test.zsh`.
  - [x] **Task 2 (`model-contract`)** — `internal/model/model.go`: add `TaskID` to `Question`/`AskRequest`, expand `Event`, add `Task`, `Dependency`, `GraphNode`, `GraphEdge`, `ProjectSummary`, `ProjectGraph`, `RunnerWork`, and request/response structs.
- **Wave 2 (after `model-contract`):**
  - [x] **Task 3 (`store-core`)** — `internal/store/store.go`, `internal/store/tasks.go`, `internal/store/tasks_test.go`: `tasks`/`task_dependencies`/`orchestrate_jobs` schema, `questions.task_id` migration, task CRUD, `AddDependency` with DFS `wouldCycle`, `DeleteDependency`.
- **Wave 3 (after `store-core`):**
  - [x] **Task 4 (`store-flow`)** — `internal/store/tasks.go`, `internal/store/tasks_test.go`: `NextReadyTask` (all upstream tasks `done` AND all upstream questions `answered`), `NextCompletingTask`, `UpstreamForTask`, atomic `ClaimTask`, `CompleteTask`, `MarkMerged`, `QueueOrchestrate`, `NextOrchestrateJob`, `ApplySuggestions`, `ListProjects`, `ProjectGraph`.
- **Wave 4 (after `store-core`, `store-flow`):**
  - [x] **Task 5 (`api-tasks`)** — `internal/api/api.go`, `internal/api/tasks.go`, `internal/api/tasks_test.go`: HTTP endpoints for projects, graph, tasks, dependencies (`422` on cycle), orchestrate, suggestions, claim/complete/merged + WebSocket events.
- **Wave 5 (3-way parallel, after `api-tasks` + `model-contract`):**
  - [x] **Task 6 (`api-runner`)** — `internal/api/runner.go`, `internal/api/runner_test.go`: long-polled `GET /api/runner/next` (priority: `merge > orchestrate > run`, honors `can_run=0`).
  - [x] **Task 7 (`proxy-tools`)** — `internal/proxy/{client,tools,proxy_test}.go`, `cmd/claudio-proxy/main.go`: `CLAUDIO_TASK_ID` env tagging + `complete_task` and `orchestrate_project` MCP tools.
  - [x] **Task 8 (`claudio-cli`)** — `cmd/claudio/{main,main_test}.go`, `activate`: `claudio done [--summary "..."] [task-id]` and `claudio add [--title "..."] <project> "<prompt>"`, built atomically by `./activate`.
- **Wave 6 (after Wave 5 + Task 1):**
  - [x] **Task 9 (`final-verify`)** — `go vet ./... && go test -race ./...`, `zsh ~/c/claude-menu/tests/flags_test.zsh`, and post-deploy `curl http://192.168.1.1:4610/api/projects`.

---

### Phase M6 — `claudio-runner`, Dependency Orchestrator & Superpowers Skill Integration `[DONE]`
- **Spec:** `docs/superpowers/specs/2026-12-20-task-queue-dependency-graph-design.md`
- **Plan:** `docs/superpowers/plans/2026-12-20-task-queue-m6.md` (8-task, 5-wave DAG; every task ≤40% context window)
- **Prerequisite:** M5 complete.
- **Completed:**
  - [x] `GET /api/tasks` filtering by `status` and `runner_machine` (`internal/store/tasks.go`, `internal/api/tasks.go`)
  - [x] **`cmd/claudio-runner` + `internal/runner/`** (`client.go`, `git.go`, `orchestrator.go`, `runner.go`, built atomically by `./activate`):
    - Global slot cap via `-slots 3` (configurable via flag / `CLAUDIO_SLOTS`). Tracks active running tasks; sends `?can_run=0` to `/api/runner/next` when full (`waiting_for_answer` holds a slot; `needs_review` frees the slot).
    - Startup reconciliation: checks `tmux has-session` for its `running` tasks so crashed/closed sessions are flagged `needs_review` instead of leaking slots.
    - **Orchestrator execution:** fetches project graph (`GET /api/projects/{project}/graph`) + optional `document_path`, invokes `clauto --unattended -p --model sonnet --output-format json --json-schema <schema> --tools ""` with the embedded orchestrator prompt (Section 4 below), strips `cswap`'s leading stdout banner (parse from first `{`), and posts results to `POST /api/projects/{project}/suggestions` (or posts `error` on failure).
    - **Task launch:** maps `project` → `~/c/<project>`, updates `main` if clean, creates worktree `git worktree add .worktrees/task-<id> -b claudio/task-<id> main` (applying WAL-checkpointed SQLite copy if it's a Rails+SQLite repo), composes prompt + **Upstream Context** (all upstream task summaries + upstream question answers), runs `clauton --unattended --detached -e CLAUDIO_TASK_ID=<id> -- "<prompt>"`, and claims/records `tmux_session`.
    - **Auto-merge on `completing`:** checks `git status --porcelain` (dirty → `needs_review`), merges `claudio/task-<id>` into `main` (clean → removes worktree & branch, closes tmux session, posts `merged ok=true`; conflict → `git merge --abort`, preserves branch/worktree/tmux, posts `merged ok=false` with conflict details).
    - Fake git repo + fake `clauto`/`clauton` unit tests.
  - [x] **Superpowers skill updates in `~/c/agents-configs`:**
    - `skills/writing-plans/SKILL.md`: after an implementation plan is written and saved, call `orchestrate_project({ project, document_path })` so the orchestrator breaks it into `draft` tasks and dependency edges.
    - `skills/brainstorming/SKILL.md`: after a spec is finalized and approved, call `orchestrate_project({ project, document_path })` so the orchestrator breaks it into `draft` tasks and dependency edges.
    - **Rule:** Only the orchestrator decomposes plans/specs into tasks; skills only hand the finished document to `orchestrate_project`.

---

### Phase M7 — Native SwiftUI Dependency Graph UI (iOS + macOS) `[DONE]`
- **Spec:** `docs/superpowers/specs/2026-12-20-task-queue-dependency-graph-design.md`
- **Plan:** `docs/superpowers/plans/2026-12-20-task-queue-m7.md` (8-task, 5-wave DAG; every task ≤35% context window)
- **Prerequisite:** M5 API deployed (can be built in parallel with or right after M6).
- **Completed:**
  - [x] **`ClaudioCore` + `lukilabs/dagre-swift` (`SwiftDagre`)**:
    - Vendored MIT-licensed `lukilabs/dagre-swift` `0.1.0` under `ios/Packages/dagre-swift` with a Linux `NSLock` fallback and linked `SwiftDagre` into `ClaudioCore` in `ios/Package.swift`.
    - Added Codable models (`ClaudioTask`, `TaskDependency`, `GraphNode`, `GraphEdge`, `ProjectSummary`, `ProjectGraph`, request DTOs), upgraded `ServerEvent`/`Question`, and added `GraphLayout` wrapper (`rankdir: .topBottom` default on iPhone, `.leftRight` option on Mac/landscape).
    - Unit tests in `ClaudioCoreTests` (`GraphModelsTests`, `GraphLayoutTests`) passing on Linux via `CLAUDIO_CORE_ONLY=1 swift test` (26 tests, 0 failures).
  - [x] **SwiftUI Graph UI (`ios/Sources/Claudio/`)**:
    - Extended `APIClient` and `InboxStore` to fetch projects/graphs, mutate tasks/edges, and apply WebSocket `task.*` / `dependency.*` events with coalesced sync and generation guards.
    - Added **Projects** tab to `InboxView` showing status pills per project (`ProjectsView`) and opening `GraphView` (`+` add prompt button, sparkle re-run orchestrator button, TB/LR toggle, reset zoom).
    - **`GraphView`**: pannable & pinch-to-zoom canvas (`MagnifyGesture` + `DragGesture`) with cached layout, viewport-centered zoom, and scale-normalized edge hit-testing.
      - `Canvas` draws bezier edges with arrowheads: solid (user) vs dashed (orchestrator) vs dotted (`asked_by`), amber/gray (blocking) vs green (satisfied); tapping an edge opens `EdgeDetailSheet` with rationale + **Remove**.
      - Task nodes = `TaskNodeCard` (title, status pill, quick **Approve** button on `draft` cards).
      - Question nodes = `QuestionNodeCard` (`open`/`answered` pill); tapping opens `QuestionDetailView` directly.
      - Phone-friendly **tap-to-connect** mode inside `TaskInspectorSheet` ("Depends on…" → tap any upstream task or question node on the graph).
  - [x] Verified `CLAUDIO_CORE_ONLY=1 swift test` (26 passing) and `./ios/build.sh` (`xtool` builds `Claudio.app` cleanly). Optional Xcode / OTA `./deploy` on `immunemac` ready when desired.

---

### Phase M8 — Apps, Projects & Hands-Free Orchestrator Pipeline `[TODO]`
- **Gap analysis (approved):** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`
- [x] **Plan 1, project → app in Go:** `docs/superpowers/plans/2026-12-21-m8-apps-rename-go.md`. The old names (`/api/projects/{app}/…`, JSON `project`, `orchestrate_project`, `-projects-dir`) stay as aliases until the M8 deploy.
- [x] **Plan 3, projects, task kinds and plan paths:** `docs/superpowers/plans/2026-12-21-m8-projects-schema.md`. The contract section lists the JSON names plans 4–8 use. Suggested placement is accepted but not applied until plan 6.
- [x] **Plan 7, task notifications:** `docs/superpowers/plans/2026-12-21-m8-task-notifications.md`. APNs pushes for `needs_review` (could not start, or stopped without completing), `merge_failed` and `project_done` (a merged deploy task, with its summary), carrying `task_id`, `event` and `project_id`. `ClaudioCore` reads them with `PushPayload.target(from:)`; the app acts on it in plan 8. ntfy stays with the deploy task.
- Next: write the implementation plan(s) from its build order: apps vs projects, runner on the PC, single orchestrator call, server-enforced cap with one queued orchestrator, runner-aware skills, final integrate/deploy/notify task.

---

### Independent / Optional Inbox Milestones (from `2026-12-20-dark-factory-inbox-design.md`)

- [ ] **Phase M3 — Inbox Helpers & Thread Replies:** `messages` & `helper_runs` tables, read-only `claude -p` helper runner in `claudio-proxy`, thread UI in `QuestionDetailView`.
- [ ] **Phase M4 — Native macOS App:** Add macOS target to `ios/project.yml` and build/sign with Xcode on `immunemac` (automatically includes both Inbox and M7's `GraphView`).

---

## 4. Validated Orchestrator Prompt & Schema (for M6)

Validated in a live Sonnet PoC (2026-12-20: 36.1 s, $0.32, decomposed M5 cleanly into 9 tasks ≤40% context and 12 edges). Embed this prompt verbatim in `claudio-runner`:

### System / Task Prompt
- **Primary responsibility — protect the context window (prevails when in doubt):** Target **≤50% of an implementing agent's context window** per task. Split any oversized prompt, spec, or plan into smaller dependent `draft` tasks.
- **Secondary responsibility — deliver standalone, mergeable value:** Each task should leave `main` green (compiles, tests pass) when auto-merged. When ≤50% context conflicts with full end-to-end value, keeping the task small prevails; aim for the middle ground.
- **Natural seams:** Split along subsystem/repo/layer boundaries (e.g. external repo, shared model contract, store core vs. flow, API CRUD vs. runner feed, proxy, CLI, SwiftUI UI) and project steps/milestones to maximize safe parallelism.
- **Minimal acyclic edges:** Only add `A → B` when `B` genuinely needs `A`'s merged code, schema, contract, or question answer. Every edge includes a 1-line `reason`.
- **Self-contained prompts:** Name exact files/components owned, tests to pass, and handoff summary to write.

### Structured Output Schema Fields
- `summary`: 2–3 sentence decomposition overview.
- `replace_task_id` *(optional int64)*: set when subdividing an existing oversized `draft` task.
- `new_tasks[]`: `{ client_id, title, repo, seam, estimated_context_pct, standalone_value, prompt }`.
- `edges[]`: `{ from_kind ("task"|"question"), from_id?, from_client_id?, to_id?, to_client_id?, reason }`.
- `titles` *(optional map `task_id -> title`)*: short titles for existing untitled `draft` tasks.

---

## 5. Non-Negotiable Architecture Decisions (Do Not Drift)

1. **No React / web graph UI:** Native SwiftUI (`Custom SwiftUI Canvas` + `lukilabs/dagre-swift`) inside the Claudio iOS/macOS app.
2. **Questions are first-class graph nodes:** A task can be blocked by **multiple** questions (and/or tasks) and only unblocks when **all** of them are `answered`/`done`, receiving all answers/summaries in its upstream context.
3. **Human approval gate:** Orchestrator always creates/wires `draft` tasks; nothing executes until approved (`queued`) on the graph.
4. **Orchestrator owns decomposition:** `writing-plans` and `brainstorming` call `orchestrate_app` (old name: `orchestrate_project`); they do not manually slice tasks.
5. **Runner uses `clauto -p` & `clauton --detached`:** Strip `cswap`'s leading stdout banner (parse JSON from first `{`); signal completion manually via `complete_task` MCP tool, `claudio done`, or app button; auto-merge cleanly into `main` or flag `needs_review` on conflict.
6. **Free-form app mapping:** App name `<name>` maps directly to `~/c/<name>` on the runner machine; global concurrency cap (`-slots N`).

---

## 6. Verification Commands Cheat Sheet

```bash
# Go vet + race tests (PC or Mac Mini)
cd ~/c/claudio && go vet ./... && go test -race ./...

# claude-menu CLI flag tests (M5 Task 1+)
zsh ~/c/claude-menu/tests/flags_test.zsh

# Swift core unit tests on Linux (PC)
cd ~/c/claudio/ios && source ~/.local/share/swiftly/env.sh && CLAUDIO_CORE_ONLY=1 swift test

# iOS build check on Linux (PC)
~/c/claudio/ios/build.sh

# Live Mac Mini health & apps check
curl -s http://192.168.1.1:4610/health && curl -s http://192.168.1.1:4610/api/apps
```
