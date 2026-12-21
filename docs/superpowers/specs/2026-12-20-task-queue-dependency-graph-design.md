# Dark Factory Task Queue & Dependency Graph: Design

Date: 2026-12-20. Builds on: [2026-12-20-dark-factory-inbox-design.md](2026-12-20-dark-factory-inbox-design.md) (M1–M4).

## Goal
Queue new prompts/tasks per project, automatically suggest dependencies between tasks and inbox questions via an orchestrator, let the user view and manipulate the dependency graph natively on iOS and macOS inside the Claudio app, and automatically run ready tasks in isolated git worktrees up to a hardcoded concurrency limit.

## Scope
- **In:**
  - Prerequisite patch in `~/c/claude-menu` so `clauto` and `clauton` cleanly support `-p` (headless, no tmux), `--detached` (detached tmux + print session name), `-e KEY=VAL` (forwarded to tmux), and `--unattended` in any argument position.
  - Project task queue & dependency graph tables and HTTP/WebSocket API in `claudio-server` (Mac Mini, same SQLite DB & WebSocket as M1).
  - Inbox questions as first-class graph nodes alongside tasks (a task can be blocked by multiple questions and/or tasks, unblocking once all are answered/done).
  - `claudio-runner` daemon on a designated execution machine with a global `-slots N` cap, `clauto -p` dependency orchestrator, git worktree creation, `clauton --detached` launch, upstream context injection, and auto-merge into `main` (flagging `needs_review` on conflict).
  - Completion signaling via `complete_task` MCP tool (`claudio-proxy`), `claudio done` CLI, and an in-app "Mark Done" button.
  - Orchestrator MCP tool (`orchestrate_project`) in `claudio-proxy`, plus updates to `~/c/agents-configs/skills/writing-plans/SKILL.md` and `~/c/agents-configs/skills/brainstorming/SKILL.md` so that once a spec or implementation plan is done, they call the orchestrator — which is solely responsible for breaking the plan into multiple `draft` tasks and wiring dependencies.
  - Native SwiftUI dependency graph UI (iOS + macOS) in the Claudio app using `lukilabs/dagre-swift` (`SwiftDagre`) + a custom SwiftUI `Canvas` with interactive SwiftUI task/question cards.
- **Out:**
  - React / browser-based graph UI.
  - Distributed multi-machine task execution (one runner machine for now).
  - Automatic branch chaining off unmerged task branches (clean completion merges into `main` instead).
  - Automated completion detection without manual signaling.

## Milestones
- **M5 — `claude-menu` CLI support, Server Graph API, Proxy `complete_task` & `claudio` CLI:**
  - Patch `~/c/claude-menu` (`clauto -p`, `clauton --detached`, `-e KEY=VAL`, `--unattended` order-independence, executable shim or clean invocation).
  - SQLite `tasks` + `task_dependencies` tables + `questions.task_id`, cycle-checked graph/task HTTP API, and WebSocket events in `claudio-server`.
  - `complete_task` and `orchestrate_project` MCP tools in `claudio-proxy` and `claudio done` / `claudio add` CLI binary.
- **M6 — `claudio-runner`, Orchestrator & Superpowers Skill Integration:**
  - Slot-limited runner daemon (`-slots N`), `clauto -p` dependency orchestrator (with `cswap` banner stripping before JSON parsing — handles both wiring new single prompts and breaking finished specs/plans into multiple `draft` tasks + edges), git worktree creation in `~/c/<project>/.worktrees/task-<id>`, upstream summary/answer injection, `clauton --detached` launch, and auto-merge into `main` with `needs_review` fallback.
  - Update `~/c/agents-configs/skills/writing-plans/SKILL.md` and `~/c/agents-configs/skills/brainstorming/SKILL.md` so that after a spec or implementation plan is done, they invoke `orchestrate_project` to have the orchestrator break it into tasks and dependencies.
- **M7 — Native SwiftUI Graph UI (iOS + macOS):**
  - `SwiftDagre` integrated into `ClaudioCore` (Linux-testable layout).
  - Projects tab, interactive pan/zoom `GraphView` (custom SwiftUI `Canvas` + SwiftUI task/question cards), phone-friendly tap-to-connect, approve/mark-done, and inline question answering via `QuestionDetailView`.

## Decisions

1. **Orchestrator approval flow:** Auto-suggest, wait for approval — new prompts get suggested dependencies from the orchestrator and wait for the user to approve/edit on the graph before running. — User selected "(Recommended) Auto-suggest, wait for approval".
2. **Execution host & isolation:** Runner on a designated machine (e.g. PC or Mac Mini) with one git worktree per running task. — User selected "(Recommended) Runner on a designated machine with one git worktree per running task".
3. **Graph UI platform:** Native SwiftUI open-source solution inside the Claudio iOS/macOS app (no React web app). — User: "Forget about the React. Let's find a Swift open source solution for that."
4. **Dependency semantics:** Order + context handoff — Task B waits until Task A completes (or upstream questions are answered), and receives A's summary / question answers injected into its prompt. — User selected "(Recommended) Order + context handoff".
5. **Questions as first-class graph nodes:** Inbox questions are first-class nodes on each project's dependency graph alongside tasks. A task can be blocked by multiple questions (and/or tasks), and only unblocks once **all** of its upstream questions are answered and upstream tasks are done. Questions asked mid-run also link from the asking task. — User: "questions should be considered first class citizens new tasks that happen to unblock other tasks" and "a task can be blocked by multiple questions, once all of them are answered they unblock the task".
6. **Orchestrator runtime:** Headless `clauto -p` (e.g. `sonnet`) with structured JSON output — reuses existing Claude Code + `claude-menu`/`cswap` multi-account auth, no separate API key. — User: "make it clauto -p the orchestrator".
7. **Task execution & completion:** Runner launches tasks via `clauton` (tmux-wrapping Claude wrapper). The user manually signals inside each tmux session when a task is completed. — User: "clauton which is an alias That wraps each claude session in a Tmux session, but Accepts the same arguments as a claude Command. I'll manually signal inside each Tmux session that a task is completed."
8. **Branch handling on completion:** Auto-merge into `main` when a task finishes cleanly so downstream tasks see its commits; flag `needs_review` on merge conflict. — User selected "Auto-merge into main when a task finishes cleanly; flag needs_review on conflict".
9. **Task completion signal:** Both an MCP tool (`complete_task`, so Claude writes the handoff summary) and a CLI command (`claudio done`) inside the tmux session, plus a "Mark Done" button in the app. — User selected "(Recommended) Both an MCP tool and a CLI command — plus a Mark Done button in the app".
10. **Concurrency limit:** Global slot limit (e.g. 3 concurrent running tasks total, configured via runner flag/env). — User selected "(Recommended) Global slot limit".
11. **Project mapping:** Free-form project names mapped to `~/c/<name>` on the runner machine. — User selected "Free-form project names mapped to ~/c/<name>".
12. **SwiftUI graph implementation:** Custom lightweight SwiftUI `Canvas` + SwiftUI card views + `lukilabs/dagre-swift` (`SwiftDagre`) for hierarchical DAG auto-layout. — User: "Option 1: Custom SwiftUI Canvas + SwiftDagre".
13. **System architecture:** Approach A — `claudio-server` (Mac Mini) is the SQLite + WebSocket source of truth; `claudio-runner` runs on the designated execution machine with `-slots N`, handling orchestrator suggestions, worktrees, `clauton` launches, and auto-merges. — User selected "(Recommended) Approach A".
14. **`claude-menu` integration:** Patch `~/c/claude-menu` first to support `-p` (headless without tmux), `--detached` (detached tmux + print session name), `-e KEY=VAL` (forwarded to tmux), and order-independent `--unattended`, then call `clauto` / `clauton` from `claudio-runner`. — User selected "Patch claude-menu itself first to support -p / --detached / -e, then call clauto/clauton from claudio-runner".
15. **Superpowers skill integration (orchestrator owns decomposition):** Only the orchestrator is responsible for breaking a plan or spec into multiple tasks and wiring their dependencies. `writing-plans` and `brainstorming` in `~/c/agents-configs` are updated to call the orchestrator (`orchestrate_project` MCP tool) after a spec or implementation plan is done. — User: "To be clear, only the orchestrator is responsible of breaking down a plan into multiple tasks. But after the implementation and the specification plans are done, the orchestrator should be called."
16. **Orchestrator sizing, context-window budget & natural seams:** The orchestrator prompt must instruct it to protect the implementing agent's context window by aiming for ≤50% context-window usage per task and breaking down large tasks into smaller dependent tasks. It should try to make each task deliver value on its own (with keeping tasks small taking precedence when in doubt — middle ground: standalone value without exceeding ~50% context window) and actively look for natural decomposition seams (by subsystem such as frontend vs. backend, by project steps or milestones, or other clean boundaries). — User: "The orchestrator prompt should include the responsibilities of breaking down large tasks that will usually consume the entire context window of the agent implementing them. The orchestrator responsibilities to protect the context window and to aim to use 50 of the window. And if a task is too large to break it down into another task, the orchestrator should try to build tasks that deliver value by themselves. But the first responsibility, keeping tasks small, should prevail. When in doubt, a good middle ground is the ideal, where value is delivered, but without going over 50 percent of an agent's context window." / "The orchestrator should try to find opportunities for breaking down a task by the systems in question, for example, front end and back end, by different steps of a project or milestones, and any other natural seams between tasks."

## Design

### 1. Prerequisite: `claude-menu` Patch (`~/c/claude-menu`)
Currently `clauto` and `clauton` are zsh-only functions (`claude-menu.zsh:288-291`) that always launch tmux and run `tmux attach`, ignore `-p`, drop caller environment variables across `tmux new-session`, never print the created tmux session name, and break `--unattended` when `--new-session` is `$1`.

Patch `~/c/claude-menu` so both interactive users and daemons can invoke them cleanly:
- Expose thin executable shims on `$PATH` (or in `~/.local/bin/clauto` and `~/.local/bin/clauton`) that source `claude-menu.zsh` and invoke the corresponding function, so Go daemons can run `clauto` / `clauton` directly.
- Auto-enable `--no-tmux` whenever `-p` or `--print` is present in `$@`.
- Support `--detached` (create the tmux session detached, skip `tmux attach`/`switch-client`, and print the chosen `session_name` on stdout).
- Support repeatable `-e KEY=VAL` flags forwarded as `tmux new-session -e KEY=VAL` (and exported when `--no-tmux`).
- Parse `--unattended` from any position in `$@` (not only `$2`) so `clauton --unattended --detached ...` never falls back to the interactive TUI picker.

*(Note: `cswap run` still prints a one-line account banner to stdout before exec'ing `claude`; `claudio-runner` parses orchestrator JSON starting from the first `{`.)*

### 2. Data Model & State Machine (`claudio-server`, SQLite)

Two new tables in `data/claudio.db`, plus one nullable column on `questions`:

- **`tasks`**
  - `id` (INTEGER PK AUTOINCREMENT)
  - `project` (TEXT NOT NULL) — free-form name mapping to `~/c/<project>` on the runner
  - `title` (TEXT NOT NULL) — short label for the graph node (auto-filled by orchestrator if blank)
  - `prompt` (TEXT NOT NULL) — full task instructions
  - `status` (TEXT NOT NULL):
    - `draft` — created, awaiting orchestrator suggestions and user approval
    - `queued` — approved by user; waiting for all incoming dependencies to clear and a free runner slot
    - `running` — claimed by `claudio-runner`, worktree created, `clauton` tmux session active
    - `completing` — user signaled done; runner is merging the branch into `main`
    - `done` — cleanly merged into `main`; `summary` saved for downstream tasks
    - `needs_review` — merge conflict, dirty worktree, or orphaned tmux session; branch & worktree preserved for manual resolution
    - `cancelled` — excluded from execution without deleting history
  - Derived display state: when `status == "running"` and any linked `questions` row (`task_id = tasks.id`) is `open`, the API returns `waiting_for_answer: true` (displayed as `waiting` on the graph).
  - Runner & orchestrator fields: `orchestrator_needed` (INTEGER), `orchestrator_error` (TEXT), `runner_machine` (TEXT), `worktree_path` (TEXT), `branch` (TEXT), `tmux_session` (TEXT), `summary` (TEXT), `error` (TEXT), `created_at`, `started_at`, `completed_at`.

- **`task_dependencies`**
  - `id` (INTEGER PK AUTOINCREMENT)
  - `task_id` (INTEGER NOT NULL) — the downstream task
  - `dep_kind` (TEXT NOT NULL) — `"task"` or `"question"`
  - `dep_id` (INTEGER NOT NULL) — upstream `tasks.id` or `questions.id`
  - `source` (TEXT NOT NULL) — `"orchestrator"` or `"user"`
  - `reason` (TEXT NOT NULL DEFAULT '') — 1-line rationale shown on the edge
  - `created_at` (INTEGER NOT NULL)
  - `UNIQUE(task_id, dep_kind, dep_id)`
  - Cycle prevention: on every insert of a `task → task` edge, the server runs DFS and rejects cycles with HTTP `422`.

- **`questions.task_id`** (INTEGER NULL): populated when `claudio-proxy` runs with `CLAUDIO_TASK_ID` in its environment, creating the visual `asking_task → question` link on the project graph.

**Readiness rule:** A `queued` task is **ready** if and only if **every** row in `task_dependencies` for `task_id` is satisfied:
- `dep_kind == "task"` → upstream task has `status == "done"`
- `dep_kind == "question"` → upstream question has `status == "answered"`

### 3. Orchestrator, Runner & Completion Flow

1. **New prompt or finished plan/spec → orchestrator:**
   - **Single prompt:** `POST /api/tasks` inserts a `draft` task with `orchestrator_needed = 1` and wakes the hub.
   - **Finished spec or implementation plan:** `POST /api/projects/{project}/orchestrate` (with optional `document_path` / `plan_text`) enqueues an orchestrator job for that project.
   - `claudio-runner` claims the orchestrator job and runs `clauto --unattended -p --model sonnet --output-format json --json-schema <schema>` with a compact high-level overview of the project: all non-cancelled tasks (`id`, `title`, `prompt`, `status`, `summary`), all open and recent (24 h) questions (`id`, `header`, `question`, `status`, `answer`), existing edges, and (when triggered from a spec/plan) the plan document.
   - **Orchestrator prompt rules (sizing & decomposition):**
     - **Primary responsibility — protect the context window:** Target **≤50% of an implementing agent's context window** per task. Whenever a single prompt, spec, or plan would push an agent past ~50% of its context window, split it into smaller dependent `draft` tasks (replacing or subdividing oversized `draft` prompts as needed).
     - **Secondary responsibility — deliver standalone value:** Shape each task so it produces a meaningful, self-contained, mergeable increment whenever possible.
     - **Natural seams:** Actively look for opportunities to split work along natural boundaries — by subsystem/layer (e.g., backend vs. frontend, server vs. CLI/app), by project steps or milestones, or any other clean seam — so independent seams can run in parallel and dependent seams chain cleanly.
     - **Precedence:** Keeping tasks small (≤50% context window) prevails over standalone value when the two conflict; when in doubt, pick the middle ground that delivers value without exceeding ~50% of the context window.
   - `claudio-runner` parses JSON from the first `{` (skipping `cswap`'s stdout banner) and posts the orchestrator output to `POST /api/projects/{project}/suggestions`: any newly decomposed `draft` tasks (with temporary `client_id`s), optional `replace_task_id` when splitting an oversized `draft` prompt, suggested edges (`from`, `to`, `reason` referencing either new `client_id`s or existing task/question IDs), and optional generated titles.
   - `claudio-server` atomically inserts the new `draft` tasks and non-cyclic edges with `source = "orchestrator"`, clears `orchestrator_needed`, and broadcasts updates over WebSocket. Every new task remains `draft` until the user approves it on the graph.

2. **Slot-limited execution (`claudio-runner -slots 3`):**
   - `claudio-runner` long-polls `GET /api/runner/next`. While `active_slots < max_slots`, it claims the oldest ready `queued` task via `POST /api/tasks/{id}/claim` (`queued → running`).
   - In `~/c/<project>`:
     1. Updates `main` (if clean) and creates a worktree: `git worktree add .worktrees/task-<id> -b claudio/task-<id> main` (copying SQLite dev databases with WAL checkpoint if it is a Rails+SQLite repo).
     2. Builds the initial prompt: task `prompt` + an **Upstream Context** section containing each upstream task's `title` + `summary` and each upstream question's `question` + `answer`.
     3. Launches `clauton --unattended --detached -e CLAUDIO_TASK_ID=<id> -- "<initial prompt>"` in the worktree directory and records the printed `tmux_session` name on the server.
   - Any `ask_question` call made inside that tmux session automatically attaches `task_id = <id>` via `claudio-proxy`, showing `waiting` on the task node and linking the new question node(s) on the graph.

3. **Manual completion & auto-merge:**
   - The user signals completion via Claude calling `complete_task(summary)`, running `claudio done [--summary "..."]` in the tmux pane, or tapping **Mark Done** in the app.
   - `POST /api/tasks/{id}/complete` moves the task to `completing`, saves `summary`, and wakes `claudio-runner`.
   - `claudio-runner` checks `git status --porcelain` in the worktree (if dirty, marks `needs_review` without losing work), then merges `claudio/task-<id>` into `main` in `~/c/<project>`:
     - **Clean merge:** removes the worktree and branch, closes the tmux session, reports `done` via `POST /api/tasks/{id}/merged`, and frees the slot so newly unblocked tasks start immediately.
     - **Merge conflict:** runs `git merge --abort`, preserves branch, worktree, and tmux session, reports `needs_review` with the conflict details, and frees the slot while paused for human review.

### 4. API, WebSocket, MCP & CLI Surface

- **HTTP routes on `claudio-server`:**
  - `GET /api/projects` — known projects (from `tasks` ∪ `questions`) with status counts.
  - `GET /api/projects/{project}/graph` — unified `{ nodes: [...], edges: [...] }` where nodes are `task` or `question` and edges cover both `task_dependencies` and `asking_task → question` links.
  - `POST /api/tasks` — create a single `draft` task + queue orchestrator pass.
  - `PATCH /api/tasks/{id}` — edit `title`/`prompt`, approve (`draft → queued`), resolve (`needs_review → done`), or cancel (`→ cancelled`).
  - `POST /api/tasks/{id}/dependencies` / `DELETE /api/dependencies/{id}` — add (cycle-checked, `422` on cycle) or delete an edge.
  - `POST /api/projects/{project}/orchestrate` — trigger the orchestrator for `project` (optionally passing `document_path` / `plan_text` from a finished spec or implementation plan so the orchestrator decomposes it into `draft` tasks and dependencies).
  - `GET /api/runner/next` — long-polled work feed for `claudio-runner` (orchestrate jobs, `completing` merges, ready `queued` tasks).
  - `POST /api/tasks/{id}/claim` — atomic `queued → running` (`409` on race).
  - `POST /api/tasks/{id}/complete` — mark `completing` with optional `summary`.
  - `POST /api/tasks/{id}/merged` — record `done` or `needs_review` + `error`.
  - `POST /api/projects/{project}/suggestions` — atomically store orchestrator-decomposed `draft` tasks (resolving temporary `client_id`s), suggested edges (cycle-checked), and generated titles.
- **WebSocket (`/ws`):** reuses M1's socket, adding `task.created`, `task.updated`, `dependency.created`, `dependency.deleted`. Reconnect refetches full state.
- **MCP (`claudio-proxy`):** reads `CLAUDIO_TASK_ID`, attaches it to `ask_question`, and adds two tools:
  - `complete_task({ summary })` — signals task completion from inside a running tmux session.
  - `orchestrate_project({ project, document_path?, summary? })` — triggers the dependency orchestrator for `project` (`POST /api/projects/{project}/orchestrate`), handing it a finished spec or implementation plan so the orchestrator breaks it down into `draft` tasks and wires dependencies against existing project tasks and open questions.
- **Superpowers skills (`~/c/agents-configs`):**
  - `skills/writing-plans/SKILL.md`: after an implementation plan is written and saved, call `orchestrate_project` with the plan path so the orchestrator breaks it into Claudio `draft` tasks and dependency edges for review on the graph.
  - `skills/brainstorming/SKILL.md`: after a specification is finalized and approved, call `orchestrate_project` with the spec path so the orchestrator breaks it into Claudio `draft` tasks and dependency edges for review on the graph.
- **CLI (`claudio`, built by `./activate`):** `claudio done [--summary "..."] [task-id]` and `claudio add <project> "<prompt>"`.

### 5. SwiftUI Graph UI (`ios/Sources/ClaudioCore` + `ios/Sources/Claudio`)

- **Core (`ClaudioCore` + `lukilabs/dagre-swift`):**
  - Codable models for `ProjectSummary`, `GraphNode` (`task` | `question`), `GraphEdge`, and `ProjectGraph`.
  - `GraphLayout` wrapper around `SwiftDagre` (`rankdir: .TB` default on iPhone, `.LR` option on Mac/landscape) computing deterministic node frames and bezier paths. Runs in `CLAUDIO_CORE_ONLY=1 swift test` on Linux.
- **UI (`Claudio`):**
  - **Projects tab** in `InboxView` showing each project and status counts; opens `GraphView` with `+` (add prompt) and sparkle (re-run orchestrator) toolbar buttons.
  - **`GraphView`:** pannable, pinch-to-zoom canvas (`MagnifyGesture` + `DragGesture`).
    - Edges drawn in SwiftUI `Canvas` with arrowheads: solid (user) vs dashed (orchestrator suggestion), tinted amber/gray (blocking) vs green (satisfied). Tapping an edge opens a popover showing its rationale and a **Remove** button.
    - Task nodes rendered as real SwiftUI cards (title, status pill, quick **Approve** button on `draft` cards).
    - Question nodes rendered as distinct rounded cards (header, snippet, `open`/`answered` pill); tapping an open question opens `QuestionDetailView` directly to answer it inline.
    - **Tap-to-connect editing:** tapping a task opens its inspector sheet (prompt, dependencies, summary/error, Approve / Mark Done / Cancel, and a **"Depends on…"** button that enters connect mode so you tap any upstream task or question node on the graph to wire it).

## Error Handling
- **Cycle prevention:** Server DFS rejects cyclic `task → task` edges (`422`); cyclic orchestrator suggestions are skipped and logged.
- **Dirty worktree / merge conflict:** Runner checks `git status --porcelain` before merging and aborts conflicted merges cleanly; branch, worktree, and tmux session stay intact under `needs_review`.
- **Runner crash / restart:** On startup, `claudio-runner` checks `tmux has-session` for its `running` tasks so slot counts reconcile accurately and dead sessions are flagged `needs_review`.
- **Orchestrator failure:** Failed `clauto -p` or invalid JSON leaves the task in `draft` with `orchestrator_error` shown on the graph and a Retry button.
- **Slot accounting:** `waiting_for_answer` keeps its slot (tmux session is live); `needs_review` frees the slot while paused for human intervention.

## Testing
- **Go:** Unit tests for store (`tasks`, `task_dependencies`, DFS cycle check, multi-question + multi-task readiness, atomic claim), `httptest` API + WebSocket event tests, and runner tests with a temporary git repo + fake `clauto`/`clauton` scripts.
- **`claude-menu`:** Shell tests verifying `clauto --unattended -p` (no tmux), `clauton --unattended --detached -e CLAUDIO_TASK_ID=42` (prints session name, env reaches pane).
- **Swift:** `ClaudioCoreTests` on Linux (graph JSON decoding, `SwiftDagre` layout determinism, readiness helpers), `ios/build.sh` (`xtool`) on PC, and Xcode build on immunemac.
- **End-to-end:** Add two dependent prompts + an inbox question for a test repo, verify orchestrator suggests edges, approve on the phone, watch `claudio-runner` launch `clauton` in a worktree, answer the question, signal `claudio done`, and confirm clean merge into `main` unblocks task 2.

## Research Findings (2026-12-20)
- **SwiftUI graph libraries:**
  - `1amageek/swift-flow` (~31 stars) requires Swift 6.2+ and iOS 26+ / macOS 26+.
  - `AudioKit/Flow` (~399 stars) draws everything on one `Canvas` and does not support embedding interactive SwiftUI views inside nodes.
  - `lukilabs/dagre-swift` (`SwiftDagre`) is a pure Swift port of `dagre` (Network Simplex, barycenter, Brandes-Köpf) with zero UIKit/AppKit dependencies, making it testable on Linux in `ClaudioCore`.
  - PC has Swift 6.4.2 installed (`swift --version`).
- **`claude-menu` inspection (`/home/grillermo/c/claude-menu`):**
  - `clauto` and `clauton` are zsh functions in `claude-menu.zsh:288-291`, not binaries on `$PATH`.
  - `_run_claude_cswap` (`claude-menu.zsh:87-168`) does not detect `-p`, always runs `tmux attach` unless `--no-tmux` is passed, does not forward custom `-e` env vars into `tmux new-session`, and does not print `session_name`.
  - `cswap run` (`claude_swap/session.py:560-584`) prints a one-line account banner to stdout with no `--quiet` flag, so JSON callers must parse from the first `{`.
- **Orchestrator PoC (`claude-menu --auto --unattended` + `cswap run`, Sonnet, 2026-12-20):**
  - Ran the orchestrator prompt + JSON schema (`new_tasks` with `client_id`, `title`, `repo`, `seam`, `estimated_context_pct`, `standalone_value`, `prompt`; `edges` with `from_kind`, `from_client_id`, `to_client_id`, `reason`) against the initial 7-task M5 plan.
  - Completed in 36.1 s ($0.32), decomposing M5 into **9 tasks and 12 edges across 6 waves** (up to 3x parallel, max ~40% context window per task) by splitting `store` into `store-core` + `store-flow`, isolating `/api/runner/next` into `internal/api/runner.go`, and running `claude-menu-flags` in parallel from Wave 1. M5 plan was updated to this 9-task DAG.
