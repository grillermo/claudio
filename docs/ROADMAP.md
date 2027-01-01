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
| `~/c/claudio` | Monorepo: `claudio-server` (Go, PC `:4610`, SQLite `data/claudio.db`, WebSocket `/ws`), `claudio-proxy` (stdio MCP), `claudio` CLI, `claudio-runner` (M6), and `ios/` Swift package + XcodeGen app |
| `~/c/claude-menu` | `clauto` / `clauton` wrapper (`claude-menu.zsh` + Go account picker `claude-menu` + `cswap`) |
| `~/c/agents-configs` | Global MCP registration, `AskUserQuestion` deny, and superpowers skills (`skills/writing-plans/SKILL.md`, `skills/brainstorming/SKILL.md`) |
| `~/c/server` | PC boot script `after-reboot.linux.sh` (starts the server and the runner), `backup-databases.linux.sh`, Cloudflare routes |
| **Mac Mini** (`192.168.1.1`) | Ran `claudio-server` until the move to the PC ([`server-move.md`](server-move.md)) |
| **PC** (`192.168.1.3`, Linux, Swift 6.4.2 + `xtool`) | Primary dev machine, Go tests, `CLAUDIO_CORE_ONLY=1 swift test`, `ios/build.sh` iOS build check, default `claudio-runner` host, and home of `claudio-server` (`http://192.168.1.3:4610`, tmux session `claudio` via `./serve`; run `./activate` after merging server changes here) |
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
    - **Stuck sessions (M8 plan 9, `reaper.go`):** every `-reap-interval` (5m), a running task whose tmux session is gone goes to `needs_review` and frees its slot. One idle for `-idle-timeout` (45m) and not waiting for an answer is judged (`idlejudge.go`, `-idle-judge-model`) from its last messages, pane and processes: a long job keeps running and is judged again after every further idle timeout, a plain-text question gets one nudge to use `ask_question` (`nudge.go`), and anything else goes to `needs_review`. The session is not killed.
    - **Orchestrator execution:** fetches project graph (`GET /api/projects/{project}/graph`) + optional `document_path`, invokes `clauto --unattended -p --model sonnet --output-format json --json-schema <schema> --tools ""` with the embedded orchestrator prompt (Section 4 below), strips `cswap`'s leading stdout banner (parse from first `{`), and posts results to `POST /api/projects/{project}/suggestions` (or posts `error` on failure).
    - **Task launch:** maps `project` → `~/c/<project>`, updates `main` if clean, creates worktree `git worktree add .worktrees/task-<id> -b claudio/task-<id> main` (applying WAL-checkpointed SQLite copy if it's a Rails+SQLite repo), composes prompt + **Upstream Context** (all upstream task summaries + upstream question answers), runs `clauton --unattended --detached -e CLAUDIO_TASK_ID=<id> -- "<prompt>"`, and claims/records `tmux_session`.
    - **Auto-merge on `completing`:** checks `git status --porcelain` (dirty → `needs_review`), merges `claudio/task-<id>` into `main` (clean → removes worktree & branch, closes tmux session, posts `merged ok=true`; conflict → `git merge --abort`, preserves branch/worktree/tmux, posts `merged ok=false` with conflict details).
    - **Test gate (M8 plan 9, `check.go`):** if the app has an executable `.claudio/check`, the runner merges `main` into the task branch and runs it in the worktree before merging (limit `-check-timeout`, 10m). A failure is `needs_review` with the output's tail; without the file, tasks merge untested.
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
    - Vendored MIT-licensed `lukilabs/dagre-swift` `0.1.0` under `ios/Packages/dagre-swift` with a Linux `NSLock` fallback and linked `SwiftDagre` into `ClaudioCore` in `ios/Package.swift`. (Since removed: the graph has only the column layout, `GraphLayout.column`.)
    - Added Codable models (`ClaudioTask`, `TaskDependency`, `GraphNode`, `GraphEdge`, `ProjectSummary`, `ProjectGraph`, request DTOs), upgraded `ServerEvent`/`Question`, and added `GraphLayout` wrapper (`rankdir: .topBottom` default on iPhone, `.leftRight` option on Mac/landscape).
    - Unit tests in `ClaudioCoreTests` (`GraphModelsTests`, `GraphLayoutTests`) passing on Linux via `CLAUDIO_CORE_ONLY=1 swift test` (26 tests, 0 failures).
  - [x] **SwiftUI Graph UI (`ios/Sources/Claudio/`)**:
    - Extended `APIClient` and `InboxStore` to fetch projects/graphs, mutate tasks/edges, and apply WebSocket `task.*` / `dependency.*` events with coalesced sync and generation guards.
    - Added **Projects** tab to `InboxView` showing status pills per project (`ProjectsView`) and opening `GraphView` (`+` add prompt button, sparkle re-run orchestrator button, TB/LR toggle, reset zoom).
    - **`GraphView`**: pannable & pinch-to-zoom canvas (`MagnifyGesture` + `DragGesture`) with cached layout, viewport-centered zoom, and scale-normalized edge hit-testing.
      - `Canvas` draws bezier edges with arrowheads: solid (user) vs dashed (orchestrator) vs dotted (`asked_by`), amber/gray (blocking) vs green (satisfied); tapping an edge opens `EdgeDetailSheet` with rationale + **Remove**.
      - Task nodes = `TaskNodeCard` (title, status pill, quick **Approve** button on `draft` cards).
      - Question nodes = `QuestionNodeCard` (`open`/`answered` pill); tapping opens `QuestionDetailView` directly.
      - Phone-friendly **tap-to-connect** mode inside the graph's task details sheet (`TaskDetailsSheet`) ("Depends on…" → tap any upstream task or question node on the graph).
  - [x] Verified `CLAUDIO_CORE_ONLY=1 swift test` (26 passing) and `./ios/build.sh` (`xtool` builds `Claudio.app` cleanly). Optional Xcode / OTA `./deploy` on `immunemac` ready when desired.

---

### Phase M8 — Apps, Projects & Hands-Free Orchestrator Pipeline `[DONE]`
- **Gap analysis (approved):** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`
- [x] **Plan 1, project → app in Go:** `docs/superpowers/plans/2026-12-21-m8-apps-rename-go.md`. The old names (`/api/projects/{app}/…`, JSON `project`, `orchestrate_project`, `-projects-dir`) stay as aliases until the M8 deploy.
- [x] **Plan 3, projects, task kinds and plan paths:** `docs/superpowers/plans/2026-12-21-m8-projects-schema.md`. The contract section lists the JSON names plans 4–8 use. Suggested placement is accepted but not applied until plan 6.
- [x] **Plan 7, task notifications:** `docs/superpowers/plans/2026-12-21-m8-task-notifications.md`. APNs pushes for `needs_review` (could not start, or stopped without completing), `merge_failed` and `project_done` (a merged deploy task, with its summary), carrying `task_id`, `event` and `project_id`. `ClaudioCore` reads them with `PushPayload.target(from:)`; the app acts on it in plan 8. The deploy task also sends its own message with `claudio notify`.
- [x] **Plan 5, server cap and orchestrator queue:** `docs/superpowers/plans/2026-12-21-m8-server-cap-orchestrate-queue.md`. `CLAUDIO_MAX_AGENTS` (default 4) caps running tasks plus one leased orchestrator; jobs are `queued`/`running`/`done`/`failed` (`GET /api/orchestrate/jobs`, `POST /api/orchestrate/jobs/{id}/retry`). The runner's half takes effect at the M8 deploy.
- [x] **Plan 6, task placement:** `docs/superpowers/plans/2026-12-21-m8-task-placement.md`. `ApplySuggestions` runs in one transaction and places each new task in a project; edges into started work are skipped and kept on the job (`skipped_edges`); every project has one `deploy` task that waits for all its other tasks.
- [x] **Plan 2, project → app in iOS:** the Projects tab is now Apps; `ClaudioCore` builds the `/api/apps` routes (`APIRoutes`) so tests cover them.
- [x] **Plan 4, orchestrator v2:** one pass turns a spec into plan/execute pairs plus a deploy task, each with a placement; `CheckSuggestions` rejects output that breaks the prompt's rules. The orchestrator runs with `--strict-mcp-config --tools Read,Grep,Glob`.
- [x] **Plan 8, iOS project clusters and queue view:** each project is drawn as a cluster on the graph (at first with SwiftDagre's compound layout, since removed), task cards carry plan/execute/deploy badges, and the Orchestrator Queue screen (Apps tab toolbar) shows agent load, jobs and Retry.
- [x] **Fewer pushes (task #241):** the phone only gets deploys and errors (`project_done`, `needs_review`, `merge_failed`) plus open-question and review pushes; `task_done` for ordinary tasks is no longer sent.
- [x] **Plan 9, test gate and stuck sessions:** `.claudio/check` gates merges; the reaper flags gone or idle sessions (see section 2).
- [x] **Plan 10, runner-aware skills and PC runner pane:** `brainstorming` is the only caller of `orchestrate_app`; skills inside a Claudio task only commit and call `complete_task`. `~/c/server/after-reboot.linux.sh` starts `claudio-runner` on the PC at boot.
- [x] **Deploy (2026-12-21):** server, runner, proxy and CLI on `860dd4b` (macmini server, PC runner); iOS `claudio-ota-v0.2.0`. `CLAUDIO_MAX_AGENTS` left at its default of 4.
- [x] **agy agents (task #66, not deployed yet):** `claudio-runner -agent-cmd agent|agy|clauto` (env `CLAUDIO_AGENT_CMD`, default `agent`: each task goes to Claude or agy by claude-menu headroom, and the orchestrator stays on clauto). agy is driven directly, following `docs/agy-orchestrator-compat.md`: the runner owns its tmux session, and the orchestrator runs as the `claudio-orchestrator` agent that the runner installs, with stream-json on stdin. `clauto` is the Claude-only fallback.
- [x] **Per-kind task models (task #69):** `claudio-runner` passes `--model` to `clauton` by task kind (`-plan-model` / `CLAUDIO_PLAN_MODEL` default `opus`, `-execute-model` / `CLAUDIO_EXECUTE_MODEL` default `sonnet`, empty disables; `task` and `deploy` keep the default; agy tasks stay on `-agy-task-model`).
- [x] **Per-kind agy models & effort (task #75):** `claudio-runner` passes `--model` and `--effort` to `agy` by task kind (`-agy-plan-model`/`CLAUDIO_AGY_PLAN_MODEL`, `-agy-plan-effort`/`CLAUDIO_AGY_PLAN_EFFORT`, `-agy-execute-model`/`CLAUDIO_AGY_EXECUTE_MODEL`, `-agy-execute-effort`/`CLAUDIO_AGY_EXECUTE_EFFORT`; empty falls back to `-agy-task-model` / omits `--effort`; `task` and `deploy` keep `-agy-task-model`).
- [x] **Server-side model & effort settings (task #130):** `settings` SQLite table + `GET/PUT /api/settings/models` (`settings.updated` WS event); `claudio-runner` fetches overrides before each launch (non-empty DB values override flags/env; Claude also accepts `--effort` via `clauton`).
- [x] **Agent model lists & discontinued models (task #138):** the runner discovers models (`agy models`; Claude's `--help` aliases plus documented fallback aliases, since Claude Code has no list command) and efforts, caches them (`-models-ttl`, 5m) and posts them to `GET/POST /api/settings/models/available`; `PUT /api/settings/models` returns 422 for a model missing from a non-empty list; a rejected configured model falls back to the flag/default for that launch and shows as `model_warning` (see `docs/agent-model-lists.md`). iOS pickers are a later task.
- [x] **Orchestrator `ask_question` (task #72):** the orchestrator pass loads `claudio-proxy` via `--strict-mcp-config --mcp-config` with `--disallowedTools` blocking every other `claudio` tool (and `inheritMcp: true` + `call_mcp_tool` in agy), and prompts it to call `ask_question` only on true blockers; note that `orchestrateTimeout` (15m) is shorter than `api.DefaultOrchestrateLease` (20m), so an unanswered question times out the pass after 15m and can be retried from the Orchestrator Queue.
- [x] **Curious orchestrator prompt & longer pass window (task #78):** rule 8 and the agy `claudio-orchestrator` agent now ask via `ask_question` whenever there are 2+ reasonable competing options (with 2-4 options, recommended first, batched, 2-4 sentence phone summary); `orchestrateTimeout` raised to 60m and `api.DefaultOrchestrateLease` to 65m so passes waiting on human answers are not cut off early.
- [x] **Completed tab infinite scroll (task #160):** `GET /api/tasks?status=done&limit=N&before=<ms>:<id>` returns `{tasks, next_cursor, has_more}` (newest done first, index `tasks_done_completed`); the Completed tab pages 20 at a time with `CompletedPaging` in ClaudioCore, and falls back to the old 10-in-7-days list on an older server.
- [x] **Completed tab fuzzy search, server half (task #206):** `GET /api/tasks?status=done&q=<query>[&limit=N][&before=s<score>:<ms>:<id>]` ranks done tasks by fuzzy match on title, project title, session, app, branch, summary, prompt and id (`internal/store/search.go`, newest 5000 done tasks scored in Go); the iOS pull-down search box is a later task.
- [x] **Completed tab fuzzy search, iOS half (task #207):** `.searchable` in the navigation bar drawer (`.automatic`) so a short pull-down reveals "Search completed tasks" and a longer one still refreshes; typing is debounced 300 ms and sends `q` with search-cursor paging (`CompletedSearch` in ClaudioCore), results kept apart from the normal feed so clearing restores it and its scroll position; a server without `q` falls back to filtering the loaded rows locally.
- [x] **Max agents setting (task #173):** `max_agents` (1..32) in the `settings` table via `GET/PUT /api/settings/agents` (`{"max_agents","effective","source"}`, PUT 0 clears; `settings.updated` WS event); the cap is resolved on every `/api/runner/next` and `GET /api/orchestrate/jobs` as setting, else `CLAUDIO_MAX_AGENTS`, else 4, with no restart. The iOS control is a later task.
- [x] **Small projects auto-approve (task #176):** a new project with one or two live non-deploy tasks and no edge crossing its border (edges between its own tasks are fine) is approved and queued at once (`isSmallProject`, `maxSmallProjectTasks = 2`); a spec's project and a follow-up linked to a finished project still wait for approval.
- [x] **Small follow-ups auto-approve (task #820):** edges from `done` tasks and answered questions, and a link to a finished project, no longer keep a small new project in draft.
- [x] **Hold a task while editing it (task #188, Go half):** status `on_hold` with `prev_status` and `hold_until`; `POST /api/tasks/{id}/hold` (optional `{"lease_seconds"}`, default 10m, max 1h, each call refreshes; 409 for a started task) and `POST /api/tasks/{id}/release` restore the previous `draft`/`queued`; lapsed holds are released on reads and on `/api/runner/next`; a held task is never run, approved, placed, retitled or replaced by a pass. The iOS heartbeat is a later task.
- [x] **Markdown task summaries (task #356):** rule 5 of `orchestratorSystemPrompt` and the agy `claudio-orchestrator` agent make every task prompt ask for a nicely formatted Markdown `complete_task` summary (headings or bold labels, bullets, code spans, fenced commands, Markdown links, a Tests line), and the deploy task's summary bullets the versions deployed, check results and notification sent; the task details screen renders it.
- [x] **Claude connector (task #413):** `claudio-mcp` (`cmd/claudio-mcp`, `internal/mcpremote`), a remote streamable-HTTP MCP server on `127.0.0.1:4620` behind a bearer token (`CLAUDIO_MCP_TOKEN`) for claude.ai / Claude iOS custom connectors: `list_apps`, `list_projects`, `list_tasks`, `get_task`, `search_tasks` (`store.SearchTasks`; `GET /api/tasks?status=done|active|all&q=`), `add_task`, `approve_task`, `approve_project`; new `GET /api/tasks/{id}`.
- [x] **Connector task results (task #427):** `get_task` is the documented way to read a task's results ("what are the results of task 39?"): full Markdown summary, capped at 60,000 characters with a `[truncated, N more characters]` note; a task without a summary says so in `message` with its status; `list_tasks` says its summary is only a preview.
- [x] **Connector follow-ups (task #430):** `add_follow_up_task(task_id, prompt, title?)` does what the app's Add follow-up task button does: a draft in the original's app whose prompt is the user's text plus a context block ported from `FollowUpContext.compose` (`internal/mcpremote/followup.go`), and, unless the original is done, a `task` edge "Follow-up to task #N" (a failed edge keeps the task and says so); cancelled and unknown tasks are refused.
- [x] **Follow-ups always link to their originator (task #448):** the app's Add follow-up task button and `add_follow_up_task` add the "Follow-up to task #N" edge for a done original too (already satisfied, so nothing waits; `linked_to_original` in the tool result), and the graph keeps a done originator visible while it has a follow-up still shown, even with Show done tasks off.
- [x] **Approved specs orchestrate themselves (task #501):** approving (or approving with a note) a review whose path is `docs/superpowers/specs/*-design.md` queues one orchestrator job for the review's app with that `document_path` in the same transaction (`orchestrate_jobs.review_id`, unique; the note rides in the job summary), `QueueOrchestrate` returns that job instead of a second one when `orchestrate_app` is called for the same spec, and the prompt says an approved spec is the go-ahead (ask only on real competing options) while a spec-writing task plans nothing.
- [x] **Merge-conflict solver (task #535, not deployed yet):** a `merge_failed` whose error is a merge conflict (`mergeConflictError`; never a failed check, `session_lost` or `launch_failed`) queues "Fix merge conflict blocking task #N" in the same transaction, with a `FixProblemContext`-style prompt that ends in `claudio done N`; `task_fixes` links fix to original (one open fix at a time, at most 3 per task, fixes of fixes at most 2 deep), the fix gets an `auto_fix` history row and a `task.created` event, and `claudio-server` backfills stuck tasks at start (`BackfillConflictFixes`).
- [ ] **Follow-up: remove the legacy aliases** now that the new runner and proxy are deployed: `/api/projects/{app}/graph|orchestrate|suggestions`, JSON `project` on tasks/questions/jobs/graphs (`internal/model/compat.go`), the `orchestrate_project` MCP tool, `-projects-dir` / `CLAUDIO_PROJECTS_DIR`.

---

### Independent / Optional Inbox Milestones (from `2026-12-20-dark-factory-inbox-design.md`)

- [ ] **Phase M3 — Inbox Helpers & Thread Replies:** `messages` & `helper_runs` tables, read-only `claude -p` helper runner in `claudio-proxy`, thread UI in `QuestionDetailView`.
- [ ] **Phase M4 — Native macOS App:** `ClaudioMac` target in `ios/project.yml`, built and signed with Xcode on `immunemac` (includes the Inbox and M7's `GraphView`). Plan: [`superpowers/plans/2026-12-23-macos-app.md`](superpowers/plans/2026-12-23-macos-app.md). Code is complete; the phase closes after the first `./deploy-mac` release and a pass of the smoke list in `ios/README.md`.
  - [x] T1 macOS compile check on the PC (`scripts/check-macos-build`)
  - [x] T2 pasteboard and VVTerm adapters
  - [x] T3 review web view
  - [x] T4 microphone
  - [x] T5 `ClaudioMac` Xcode target
  - [x] T6 sidebar model
  - [x] T7 window routing
  - [x] T8 list selection
  - [x] T9 `NavigationSplitView` window
  - [x] T10 menus, shortcuts, context menus
  - [x] T11 graph on the Mac
  - [x] T12 Settings window
  - [x] T13 Dock badge and local notifications
  - [x] T14 updates (manifest, banner, installer)
  - [x] T15 fuzzy matching
  - [x] T16 palette model
  - [x] T17 ⌘K palette view
  - [x] T18 global hotkey
  - [x] T19 menu bar item and floating New Task
  - [x] T20 `./deploy-mac` and `scripts/install-mac`
  - [x] T21 docs and smoke list
  - [x] `scripts/install-mac` builds the checkout by default (quit, set the old app aside, move the new one into `/Applications`, open); `--download` installs the published zip and `--app PATH` installs an already built app (`./deploy-mac` uses that)
  - [ ] First release (`./deploy-mac 0.1.0`), `scripts/install-mac` on another Mac, and the smoke list
- [x] **New App entry (task #570):** a hard-coded `New App` app (`apppicker.NewAppName`) in `GET /api/app-folders` and the jev choices; the runner creates `~/c/<name>` with a private GitHub repo (`gh repo create --private`) before the task's first launch, then moves the task to it (`POST /api/tasks/{id}/app`).
- [x] **iOS version on the WebSocket, server half (task #613):** with `CLAUDIO_IOS_MANIFEST_URL` set, `claudio-server` polls the OTA manifest (`internal/iosversion`) and sends `app.version` events on connect, each heartbeat and each change; the iOS app does not react to them yet.
- [x] **Sonnet 5.6 (task #664):** the orchestrator and execute tasks get it through the `sonnet` alias since the PC moved to Claude Code 2.1.357; `internal/usage` knows its context window and prices (see [`agent-model-lists.md`](agent-model-lists.md#which-model-an-alias-means)).
- [x] **Approved plans start their implementation (task #646):** approving a review of a plan (`docs/superpowers/plans/*.md`) or of a document that links to such plans queues one orchestrator job per review (`PlanDocuments` in `internal/store/review_plan.go`), unless every plan already has a live `execute` or `task` task with its `plan_path`; the pass creates one `task` per unimplemented plan plus the deploy task, and a project with more than two plans still waits for the usual project approval.
- [x] **Every approved document is followed up (task #720, not deployed yet):** approving a review that is neither a spec nor a plan queues one orchestrator job with `document_kind: "document"`, handed only to runners that poll with `documents=1`; the pass reads the text from the review and creates one spec-writing task, nothing, or a question.
- [x] **Running task's model (task #673, not deployed yet):** every 30 s the runner reads the model each live session's latest main-thread call used (`internal/runner/livemodel.go`, `internal/usage/live.go`) and reports a change with `PUT /api/tasks/{id}/model`; the task JSON gains `agent`, `model_requested` and `model_observed`, and the details of a running task show a Model row (`TaskDetails.runningModel`).
- [x] **Task's Claude account (task #1421, not deployed yet):** the same 30 s check reads the email of the account whose config dir holds the session's newest transcript (`usage.ClaudeAccount`: `oauthAccount.emailAddress` in its `.claude.json`, else the claude-swap folder name) and sends it as `account` with `PUT /api/tasks/{id}/model`, so an account switch is followed. The task JSON gains `account`, kept when the task finishes and cleared by a new claim, and the task details show an Account row whenever it is known (never for agy).
- [x] **Plan work runs on the execute model (task #688):** a kind `task` task with a `plan_path`, or whose prompt opens by saying to implement or execute a file in `docs/superpowers/plans/`, launches with the execute model and effort on Claude and agy (`modelKind` in `internal/runner/modelkind.go`); the stored kind stays `task`.
- [x] **Misfiled drafts move to their app (task #718, not deployed yet):** an orchestrator pass that finds an unplaced draft of another app asks the user and returns `move_tasks` or `keep_app_task_ids`; see [`task-lifecycle.md`](task-lifecycle.md#moves-by-the-orchestrator).
- [x] **Server on the PC (2026-12-24, tasks #676 and #677):** `claudio-server` and `claudio-mcp` moved from the Mac Mini to the PC, `http://192.168.1.3:4610`; steps and rollback in [`server-move.md`](server-move.md).
- [x] **Ten seconds before a new task is picked up (task #765, not deployed yet):** `POST /api/tasks` creates a task on hold for 10 s (`model.NewTaskHold`) and `Server.ReleaseHolds` releases every hold on a timer; see [`task-lifecycle.md`](task-lifecycle.md#the-first-ten-seconds-of-a-new-task).
- [x] **New Task `/skills` autocomplete (task #779, not deployed yet):** `GET /api/skills` reads `agents-configs/skills/*/SKILL.md` under `CLAUDIO_APPS_DIR`, New Task suggests matching `/skill-name` completions (`SkillAutocomplete` in `ClaudioCore`, keyboard arrows/Return/Tab/Esc, safe while dictating), and the orchestrator keeps `/skill-name` in the prompts it writes.
- [x] **Statistics model drill-down (task #788, not deployed yet):** tapping a model row in Statistics pushes the paged list of tasks that used that model in the active range and filters (`GET /api/stats/tasks?all_statuses=1` with `task.status`, showing status pills for unfinished tasks), on both iOS and macOS.
- [x] **Loops and weekly limit in Statistics (not deployed yet):** Statistics shows the estimated share of the weekly limit of all Claude accounts instead of API cost (`StatsUnit` in `ClaudioCore`), with a Loops section, pages for one loop and one run, and a Loop chip. Until a week is measured it shows tokens and "Measuring your weekly limit"; with a server that sends no `weekly_limit` it keeps showing API cost and hides the section and the chip.
- [x] **Deleting a task hides its questions (task #849, not deployed yet):** `DELETE /api/tasks/{id}` soft-deletes the task's open and answered questions in the same transaction, drops their dependency edges, publishes `question.deleted` and refreshes the badge, wakes `/api/wait` callers with `done: true, deleted: true`, and `claudio-server` prunes older `.worktrees/task-N` orphans at start (`PruneOrphanedTaskQuestions`).
- [x] **iOS single `UITextView` New Task editor (task #852, not deployed yet):** replaced the stacked SwiftUI `TextField`s in the iOS New Task sheet with one native `UITextView` (`VoiceTextEditor` + `DictationDocument` / `DictationWriteGuard` in `ClaudioCore`) that updates a tracked bottom dictation range via `NSTextStorage` without focus juggling; macOS keeps stacked fields.
- [x] **DevLog over Tailscale (task #856, not deployed yet):** `internal/devlog` and `internal/api` share `devlog.IsPrivateRequest` so the DevLog receiver admits Tailscale (`100.64.0.0/10`) peers and refuses Cloudflare tunnel headers, matching `claudio-server`.
- [x] **Cmd+Return stops dictation and sends (task #858, not deployed yet):** `.dictationSubmit` coordinates Cmd+Return across `.dictation()` fields (using pure `DictationSubmit` rules in `ClaudioCore`), finishing every recording mic before sending once on question answers, fix-problem sheets, and task details.
- [x] **One Summary section in task details (task #881, not deployed yet):** the `Status` and `Runtime` (`Review Details`) sections are one `Summary` section at the top; the agent's written summary is now titled `Result`.
- [x] **Claude `/model` picker options in Settings (task #924, not deployed yet):** `ModelCatalog` reads the freshest `cache/model-catalog/*-cc.json` across `-claude-config-dirs` (`ParseClaudeModelCatalog`) to publish Claude Code's `/model` picker options and optional `claude_labels` (falling back to `--help` + alias fallback when unavailable), keeping saved aliases like `opusplan` working at launch and visible in the app.
- [x] **Deploy row tint in Completed list (not deployed yet):** completed deploy rows (`task.taskKind == .deploy`) get an adaptive soft mint-green full-row background wash (`CompletedRowWash` in `ClaudioCore` + `CompletedRowWash.backgroundColor` in `Claudio`, softer when `.opened`, yielding to `nil` when selected on macOS), with no icon or pill.
- [x] **Images on a task, Go half (task #1458, not deployed yet):** `POST /api/tasks` takes `images` (SHA-256 hashes uploaded with `PUT /api/review-images/{sha256}`, at most 10), stored in `task_images`; the task JSON returns them, replacements and revisions inherit them, and the runner hands them to the agent and the orchestrator as local files. Pasting in the app is task #1459 (next line). See [`task-lifecycle.md`](task-lifecycle.md#images-of-a-task).
- [x] **Images on a task, app half (task #1459, not deployed yet):** Cmd+V in New Task and Follow-up (iPhone, iPad, Mac sheet and floating panel) attaches images, kept as files with the draft and the send queue and uploaded before the task is created. See [`ios/README.md`](../ios/README.md#images-on-a-new-task).
- [x] **Real images in document reviews (task #906):** a reviewed document's PNG and JPEG files are uploaded by `create_review` / `claudio review`, stored and served by `claudio-server` (`data/review-images`, not backed up), shown as image cards with a full-screen viewer and comments on images, and taught to writers by the tool description and `agents-configs` (`bin/html-to-png`). See [the spec](superpowers/specs/2026-12-25-review-images-design.md) and [the guide](document-review-guide.md#images).

---

## 4. Orchestrator Prompt & Schema (M8)

The prompt and schema live in `internal/runner/orchestrator.go` (`orchestratorSystemPrompt`, `orchestratorJSONSchema`); `TestOrchestratorSystemPromptStatesTheRules` pins the rules below, so change both together. The M6 prompt it replaced was validated in a live Sonnet PoC (2026-12-20: 36.1 s, $0.32, M5 split into 9 tasks and 12 edges).

### How it runs
- One pass per orchestrate job, one app at a time: `clauto --unattended -p --model sonnet --output-format json --json-schema <schema> --strict-mcp-config --mcp-config '{"mcpServers":{"claudio":{"command":"claudio-proxy"}}}' --disallowedTools <other claudio tools> --tools Read,Grep,Glob`, with the prompt on stdin and `cmd.Dir` set to the app's repo (`~/c/<app>`). The job fails before `clauto` starts if that repo is missing. Read, Grep and Glob let it look at the code; it changes nothing. `--strict-mcp-config` with `--mcp-config` loads only `claudio-proxy`, and `--disallowedTools` leaves only `mcp__claudio__ask_question` callable (for competing options; `orchestrateTimeout` is 60m vs `api.DefaultOrchestrateLease` 65m, keeping timeout shorter than the lease while giving a human up to an hour to answer from their phone before the pass times out and can be retried).
- The prompt is the rules, a Job section (app, today's date, trigger summary, whether a spec is attached), the app graph as JSON (projects, tasks with `project_id`, `kind` and `status`, questions, edges) and the attached spec.
- The runner strips `cswap`'s banner, parses the output (`ParseOrchestratorOutput`), checks it (`CheckSuggestions`), and posts it to `POST /api/apps/{app}/suggestions`, or posts the problems as the job's `error`.

### Prompt rules
- **Approved spec to plans:** a job with a `document_path` attaches a spec the user approved. Decide how many plans it needs, 1 to N. One plan is fine when writing it and executing it each use at most 50% of a session's context window; split only when one would not, along natural seams so plans run in parallel.
- **Other approved documents:** `document_kind: "document"`. One task that writes a spec for an evaluation or proposal, following the approval note; nothing for a guide, report or sample, or when the work already has a task; `ask_question` when unclear.
- **Plan/execute pairs:** for each plan K, `plan-K` (kind `plan`, `plan_path` `docs/superpowers/plans/<date>-<feature>-<K>.md`) and `exec-K` (kind `execute`, same `plan_path`, `plan_client_id` `plan-K`), with an edge `plan-K -> exec-K`. Edges between execute tasks only where one plan's code needs another's. The top-level `project` is `{title, spec_path}`, and is left out when no spec is attached. `execute` is used only with its plan task in the same output; work carrying out an already written plan is kind `task`.
- **Placement:** every new task is `independent` (starts a project: `new_project_title`), `dependency` (joins `project_id`, a draft or active project; some of its unstarted tasks wait on it) or `follow_up` (waits on some of a project's tasks: joins it with `project_id`, or, when that project is done, starts a new one with `new_project_title` and `linked_project_id`), each with a one-line reason. `project_id` never names a done project. A draft with no project was added by the user: the oldest one per pass is placed through `replace_task_id`. That id names a draft only, since the server cancels it with no status check, and no edge names the replaced draft.
- **One deploy task per project:** each new project gets exactly one `deploy` task, "Integrate, deploy and notify", that waits on every task nothing else in the project waits on. A deploy task is added to an existing draft or active project only when it has none. Exception: a very simple project, one task of kind task that ships no code (a research question, a docs-only change), gets no deploy task; `CheckSuggestions` allows it (never for a spec's project), and the server adds the deploy task once a second task joins (`needsFinalTask`). When in doubt the orchestrator keeps the deploy task. A task joining a project gets an edge into its deploy task while that is draft or queued. It runs the tests, deploys the way the app ships, starts or restarts servers, sends one `claudio notify` notification saying what is new and how to try it, and calls `complete_task`.
- **Every task:** has a unique `client_id`; at most 50% of a context window (`estimated_context_pct`); leaves `main` green when merged alone (small wins over complete); minimal acyclic edges, each with a one-line reason, naming new tasks by `from_client_id`/`to_client_id` and existing tasks or questions by `from_id`/`to_id`; never an edge into a task that has started (`to_id` names a draft or queued task only); a self-contained prompt naming the spec or plan path and part, files, tests and handoff summary, and saying: commit and leave a clean tree, do not merge or run `finishing-a-development-branch`, do not call `orchestrate_app` / `orchestrate_project`; only the deploy task deploys. Plan tasks run `writing-plans`, save to their `plan_path`, commit and skip the Execution Handoff; execute tasks run `subagent-driven-development` on their `plan_path`.
- **Titles:** short titles for untitled drafts.
- **Project names:** every new project (`new_project_title`, and the top-level `project` title) is a two-or-three-word name, shown on each task as `project_title` (filled by a join in every task read); `CheckSuggestions` rejects a new name over 4 words or 40 characters, and a task with no project that is wired to tasks of exactly one open project joins it (in a pass, and when the user draws an edge).
- **Ask on competing options:** after reading the code and graph, call `ask_question` whenever there are two or more reasonable, competing options for the user to choose between (which project/app a task belongs to, how to split work, scope/approach alternatives, dependency/ordering choices, joining an existing project vs starting a new one). State 2-4 options with the recommended one first, batch related questions in one call, pass a 2-4 sentence phone-friendly summary, and wait for the answer. Proceed without asking when one option is clearly best or the choice is trivial/easily reversed; never ask the same thing twice; never call any other `claudio` MCP tool.

### Structured output schema (names from the plan 3 contract)
- `summary`: a short overview of the pass.
- `project` *(optional)*: `{ title, spec_path }`, the project an approved spec turns into.
- `replace_task_id` *(optional int64)*: an existing draft the new tasks replace (it is cancelled; it must be a draft task in the graph).
- `new_tasks[]`: `{ client_id, title, prompt, kind ("task"|"plan"|"execute"|"deploy"), plan_path?, plan_client_id?, placement, repo?, seam?, estimated_context_pct?, standalone_value? }`; `kind` and `placement` are required.
- `placement`: `{ mode ("independent"|"dependency"|"follow_up"), project_id?, new_project_title?, linked_project_id?, reason }`.
- `edges[]`: `{ from_kind ("task"|"question"), from_id?, from_client_id?, to_id?, to_client_id?, reason }`.
- `titles` *(optional map `task_id -> title`)*.

### What `CheckSuggestions` rejects
Unknown kinds or modes; a missing placement or reason; placement fields that do not fit the mode; joining a done project, or linking one that is not done; a project id not in the app; a plan task with no `plan_path`; an execute task whose `plan_client_id` is not a new plan task with the same `plan_path`; an execute task with no edge from its plan task; duplicate `client_id`s; a new project without exactly one deploy task (unless it is a single task of kind task outside a spec); a second live deploy task in an existing project (the count ignores cancelled tasks and the replaced one); a top-level `project` that no task starts; an edge into a started task; an edge whose client id is not a new task; an edge whose `from_kind` is not task or question; an edge with no reason; an edge end that names both an id and a client id, or neither; a `from_id`/`to_id` that is not in the graph (a task, or for `from_kind` question a question; `to_id` is always a task); a question edge with a `from_client_id`; an empty `client_id`; a `replace_task_id` that is not a draft task in the graph, or an edge naming the replaced task. `Run` also fails a job that attached a spec when the output has no top-level `project`. It does not check that the deploy task waits on the project's other tasks: plan 6 wires that in the server. Cycles are left to `AddDependency`; plan 6 repeats the graph checks in the server. A rule added to `CheckSuggestions` must also be stated in the prompt.

---

## 5. Non-Negotiable Architecture Decisions (Do Not Drift)

1. **No React / web graph UI:** Native SwiftUI (custom SwiftUI `Canvas` + `ClaudioCore`'s own column layout) inside the Claudio iOS/macOS app.
2. **Questions are first-class graph nodes:** A task can be blocked by **multiple** questions (and/or tasks) and only unblocks when **all** of them are `answered`/`done`, receiving all answers/summaries in its upstream context.
3. **Human approval gate:** Orchestrator always creates/wires `draft` tasks; nothing executes until approved (`queued`) on the graph.
4. **Orchestrator owns decomposition, once per spec:** `brainstorming` calls `orchestrate_app` (old name: `orchestrate_project`) once the spec is approved in Plannotator, and that single pass creates every plan/execute pair and the deploy task (section 4). `writing-plans` runs inside a "write plan K" task, writes only its part to the given path and does not call the orchestrator (skill edit: M8 plan 10). No skill slices tasks by hand.
5. **Runner uses `clauto -p` & `clauton --detached`:** The orchestrator runs `clauto -p --strict-mcp-config --mcp-config <claudio-proxy> --disallowedTools <other claudio tools> --tools Read,Grep,Glob` in the app's repo (read-only tools plus `ask_question` only, never `--tools ""` again; `orchestrateTimeout` 60m < `api.DefaultOrchestrateLease` 65m so passes waiting on phone answers are not killed unfairly); tasks run in `clauton --detached` worktrees. Strip `cswap`'s leading stdout banner (parse JSON from first `{`); signal completion manually via `complete_task` MCP tool, `claudio done`, or app button; auto-merge cleanly into `main` or flag `needs_review` on conflict.
6. **Free-form app mapping:** App name `<name>` maps directly to `~/c/<name>` on the runner machine; global concurrency cap (`-slots N`).
7. **Apps hold projects, and every task is placed:** an app is one repo; a project is a group of interdependent tasks inside it. The orchestrator places every new task as `independent`, `dependency` or `follow_up`, with a reason. A follow-up to a finished project starts a new project linked to it.
8. **Every project ends with exactly one deploy task** (except a very simple one-task project that ships no code, task #299) (`kind: deploy`, "Integrate, deploy and notify"), which waits on all the project's other tasks and is re-wired when a task joins. It is the only task that deploys; "the project is done" means it can run.
9. **Edges only into tasks that have not started:** never add a dependency to a `running`, `completing`, `done`, `needs_review` or `cancelled` task.
10. **Merging:** each task merges straight into `main` when it finishes; deploys go out through git-sync and `./activate`. No feature branches.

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

# Live server health & apps check (PC)
curl -s http://192.168.1.3:4610/health && curl -s http://192.168.1.3:4610/api/apps
```
