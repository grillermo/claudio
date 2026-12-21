# Orchestrator pipeline: apps, projects and a hands-free spec-to-deploy flow (gap analysis)

- **Status:** approved in Plannotator, 2026-12-21
- **Scope:** what is missing for spec → plans → parallel execution → deploy → notify, run from a Claude session on the PC

> **TL;DR** About half of this already works. A normal Claude session on your laptop can brainstorm, ask questions through the Claudio inbox, open the spec in Plannotator, and call `orchestrate_project` (to be renamed, see gap 1). The drafts it creates appear in Claudio's graph, and `claudio-runner` runs approved tasks in parallel up to its slot limit. What's missing is the chain that makes it hands-free: the runner isn't running (it will live on the PC), the orchestrator's single pass can't yet produce "write plan K" and "execute plan K" sessions, and nothing detects that a feature is done, deploys it or notifies you.

> **Words used below.** An **app** is one repo, any `~/c/<app>`. A **project** is a group of interdependent tasks inside an app (one feature, say). Today's code says "project" where it means app; gap 1 renames it.

## Your flow, stage by stage

| # | Stage you want | Today | Missing |
|---|---|---|---|
| 0 | Add a new task to an app; the orchestrator decides whether it stands alone or belongs to an existing project | **Missing.** Tasks have only an app (today's `project` column); the orchestrator can add edges to existing tasks, but nothing groups tasks into projects | Apps vs projects (gap 1). |
| 1 | Write the prompt in a laptop session | Works (normal session + `brainstorming`) | Nothing. |
| 2 | Answer questions in either place | Works: `ask_question` → inbox, `record_answer` for terminal answers | Nothing for a session you're attached to. A detached runner session can only use the inbox (fine). |
| 3 | Spec reviewed and approved in Plannotator | Works: brainstorming's User Review Gate, always on the macmini (reachable from the laptop over WARP) | The approval isn't recorded anywhere Claudio can see. Later stages can't tell the spec was approved. |
| 4 | Right after the spec is approved, the orchestrator decides how many implementation plans the spec needs (1 to N) and schedules a session to write each one | **Missing.** It produces implementation tasks only | No "write plan K" / "execute plan K" task pairs, and no instruction that a single plan is fine when it's enough. |
| 5 | Each phase runs on its own in a new session, in parallel where possible | Built but not running (the PC will run it). Worktree per task, `clauton --unattended --detached`, auto-merge, DAG readiness | No runner process; stuck sessions hold their slot forever; skills conflict with the runner. |
| 6 | Respect a hard cap on running agents | Works per runner: `-slots 3` / `CLAUDIO_SLOTS` | The cap lives in the runner process and ignores the orchestrator. It should move to the server, with one orchestrator at most, counted as +1. |
| 7 | When everything is done: deploy, start the servers, notify you to try it | **Missing** | No final task that marks the feature done, no deploy step, no task notifications (push goes out only for new questions). |

## The gaps in detail

### 1. Apps and projects (do this first)

**Decided:** an **app** is any `~/c/<app>`. A **project** is a group of interdependent tasks inside an app. You add tasks to an app, and the orchestrator works out where each one belongs.

**Today:** `project` is the repo name everywhere: the `tasks.project` column, `/api/projects/{project}/…` routes, `orchestrate_project`, `claudio add <project>`, and the app's Projects tab and `ProjectsView`. That's about 180 mentions across the Go code and about 160 in the Swift app. A task has no group of its own. The orchestrator already receives the app's whole graph and can add edges between new drafts and existing tasks, so it half does this already, but it has nowhere to record "this belongs to project X".

What's needed:

- **Rename project → app** throughout: the DB column, routes, MCP tool (`orchestrate_project` → e.g. `orchestrate_app`, plus the two skills that call it), the CLI, and the Swift models and views. Done as a migration, so existing tasks keep their app.
- **A `projects` table** (id, app, title, spec path, status) and a `project_id` on each task.
- **The orchestrator places every new task.** For each one it answers, with a one-line reason:
  - **independent**: start a new project with just this task (or the tasks it splits into);
  - **dependency**: it joins an existing project, and some of that project's not-yet-started tasks now wait on it (edges into them);
  - **follow-up**: it joins an existing project and waits on some of its tasks (edges out of them). If that project is already finished, it reopens it, or starts a new project linked to it (your call).
- **Guard rails:** never add an edge into a task that's already `running` or `done`; a dependency only makes sense for tasks that haven't started. Each project's final **integrate, deploy, notify** task (gap 5) must be re-wired whenever a task joins.
- **App UI:** the Projects tab becomes an Apps tab; inside an app's graph, each project is drawn as its own cluster, with its title and status.

### 2. The runner isn't running anywhere (blocker)

Without it, orchestrate jobs and approved tasks just sit in the server's queue. It isn't running on the PC or the macmini, and nothing starts it at boot.

**Decided:** the PC is the runner. It gets started from `~/c/server/after-reboot.linux.sh` (run at boot by the `after-reboot` systemd --user service, which is enabled). What's already in place for it: `~/.local/bin/claudio-runner` is built by `./activate`; `clauto`/`clauton` exist as shims in `~/.local/bin` (the script puts that on `PATH`); and the runner talks to the macmini server `http://192.168.1.1:4610` by default.

**Found while checking, and it collides with this:** that script already has a stale "claudio / CloudCLI" block. It checks `127.0.0.1:3040`, gets no answer, and runs `~/c/claudio/serve`, whose header says it's for the macmini only. That's why the PC has its own `claudio-server` on `127.0.0.1:4610` with a separate `data/claudio.db` (pid 770600) that nothing should be using. That block should become the runner's pane, and the stray server should go. Run the runner in a tmux pane (like the GPU services) so its log is easy to read.

### 3. The orchestrator runs once, right after the spec is approved (core gap)

**Decided:** the orchestrator is called only from `brainstorming`, once the spec is approved in Plannotator. `writing-plans` no longer calls it once a plan is saved.

What has to change for that single call to carry the whole feature:

- **Tell the orchestrator about plans.** The job has to say: this is an approved spec; decide how many implementation plans it needs. One plan is fine when the spec is small enough. Split into several (3, 10, …) when one plan or its execution wouldn't fit in a session's context window.
- **Plan-writing and execution tasks, made up front.** For each plan K, emit a "write plan K" task (runs `writing-plans` on that part of the spec and saves to a path the orchestrator picks, e.g. `docs/superpowers/plans/<date>-<feature>-<K>.md`) and an "execute plan K" task that depends on it and reads that same path. Add edges between the execution tasks wherever one plan's code needs another's. All of it goes into the graph at once, so you see the whole feature in Claudio.
- **Today's schema can't say this yet.** Every task looks alike, and the prompt says "implementation tasks ≤50% context". Each task needs a kind (`plan` / `execute`, later `deploy`) and a plan path, and the prompt needs rewriting for spec → plans.
- **`writing-plans` inside a task:** write only its part of the spec, save to the given path, commit, call `complete_task`. No orchestrate call, no Execution Handoff.
- **"Execute plan K" sessions** run `subagent-driven-development` on the plan, so subagents keep the session's own context small.
- **Possibly:** the orchestrator runs with `--tools ""`, so it judges sizes from the spec alone, without looking at the code. Giving it read-only tools (Read/Grep/Glob) would make the "how many plans" call better grounded.

### 4. Unattended sessions: skills conflict and stuck sessions go unnoticed

- `finishing-a-development-branch` merges into the base branch and deploys on its own. The runner *also* merges `claudio/task-<id>` into `main`. A task session that follows the skill would race the runner.
- `writing-plans` ends with an "Execution Handoff" that offers you a choice. In a "write plan K" session that becomes an inbox question, or the session stalls.
- A session that stops without calling `complete_task` keeps its tmux session alive and keeps its slot indefinitely. Dead sessions are detected only when the runner starts up (`Reconcile`). There's no timeout or idle check.
- The runner merges without running tests. "Leave main green" is only an instruction in the prompt.

**Fix direction:** an env flag such as `CLAUDIO_TASK_ID` that the skills check, to skip handoffs, merges and deploys when they run inside a runner task. Plus a test gate before merging, and stuck-session detection.

### 5. No completion, deploy or notification (core gap)

- **Grouping comes from projects (gap 1).** Every project ends with one final **"integrate, deploy, notify"** task that depends on all the project's other tasks, and is re-wired when a task joins. "The project is done" simply means that final task can run.
- **No notifications for tasks.** The server sends push notifications only for new questions (`NotifyCreated`/`NotifyBadge` in `internal/api/api.go`). Nothing in `tasks.go` or `runner.go` notifies.
- **No deploy step.** Deploys differ per app (`./deploy` for iOS, `./activate` + `./serve` for servers, git-sync for the macmini).

**Fix direction:** the final task runs the app's deploy skill, starts or restarts its servers, and sends an ntfy/APNs message saying what's new and how to try it.

### 6. The cap, and a single orchestrator, move to the server

**Decided:**
- The server enforces the cap on running agents.
- At any moment there is **at most one orchestrator** running, across every app, so two passes never re-wire the same graph at once.
- That orchestrator counts **+1 against the cap**. With a cap of 4, that's 3 task sessions plus the orchestrator, or 4 task sessions when no orchestration is going on.

**Today:**
- `Slots` lives in each runner process (`internal/runner/runner.go`). It sends `can_run=0` when full, and the server just trusts that.
- Orchestrate jobs are never claimed. `/api/runner/next` hands out the oldest row of `orchestrate_jobs`, and the row is deleted only once its suggestions are posted (`internal/store/tasks.go`). Two runners asking at the same time would both get the same job.
- With one runner the orchestrator happens to run alone, because the runner handles it inline in its loop. But it doesn't count against `Slots`, and while it runs (about 30–60 s per pass) the runner hands out no merges and starts no tasks.

**What's needed:**
- The server keeps the count: tasks that are `running` (including ones waiting on an answer), plus 1 while an orchestrate job is claimed, against a configured maximum.
- Orchestrate jobs get a claimed state (who claimed them, and when), with a lease that runs out if a runner dies mid-pass.
- `/api/runner/next` hands out an orchestrate job only when none is claimed and a slot is free. It hands out `run` work only while the count is under the cap.
- **Priority when one slot frees up:** orchestrate before run. New tasks get placed (gap 1) before more work starts, and placing a task can change what's ready to run.
- The runner runs the orchestrator in the background, as it does task sessions, so merges keep flowing during a pass.
- **An orchestrator queue.** Every request for an orchestrator pass becomes a job in one queue shared by all apps. That covers new tasks added to an app (to be placed, gap 1), an approved spec (gap 3), and a re-run from the app. The `orchestrate_jobs` table is already that queue; what it lacks is a status.
  - Statuses: `queued` → `running` (claimed, with a lease) → `done` or `failed` (with the error). Today a job is simply deleted once it finishes, and a failure is recorded only on the app's draft tasks.
  - Jobs run one at a time, oldest first, so each pass sees the graph as the last pass left it.
  - New tasks added to the same app while a job waits join that job rather than queueing another, so a burst of additions costs one pass.
  - Today's fallback that invents a job with no id when draft tasks wait (`NextOrchestrateJob`) gives way to a real queued job, created when the task is added.
  - The queue is visible in Claudio: what's waiting, what's running, and what failed, with a retry.

## What already works from a laptop session today

- `claudio-proxy` is registered globally, so `orchestrate_project`, `ask_question`, `record_answer` and `complete_task` are available in any session.
- You work from the laptop by SSHing into the PC, so the session, the runner and the repos are all on one machine and always in sync.
- Readiness waits for upstream tasks *and* upstream questions. Answers and summaries are passed into the next task's prompt as "Upstream Context".

## Suggested build order (no code written yet)

1. Apps and projects: rename project → app everywhere, add the `projects` table and `project_id`, and have the orchestrator place each new task as independent, dependency or follow-up (gap 1).
2. Runner on the PC: swap the stale claudio block in `after-reboot.linux.sh` for a `claudio-runner` pane, and stop the stray PC `claudio-server` (gap 2).
3. Single orchestrator call: task kinds and plan paths in the schema, a new prompt for spec → plans, and `writing-plans` stops calling it (gap 3).
4. Server-enforced cap: running tasks plus at most one claimed orchestrator (+1), with leased orchestrate jobs (gap 6).
5. Runner-aware skills: no handoff, merge or deploy inside a task; a test gate; stuck-session detection (gap 4).
6. A final integrate/deploy/notify task per project, re-wired as tasks join (gap 5).

## Decisions only you can make

- Should tasks merge straight into `main` (deploying via git-sync and `./activate`), or into a feature branch that merges once, at the end?
- A follow-up to a project that's already finished: reopen that project, or start a new one linked to it?
- Should the orchestrator get read-only tools, so it can look at the code when deciding how many plans a spec needs?
