# Claudio

**A dark factory for software.** You say what you want, from your phone, by voice or text.
Claudio places the work in the right app, breaks it into plans and builds, runs coding agents
on your own machines in isolated git worktrees, tests every change before it merges, and ships
the result. The lights stay off: your part is to answer the questions the agents ask and to
review the documents they write, from an inbox in your pocket.

**Status:** a personal project, built by one developer and used every day to build his own
apps. It runs on his machines, and a few parts assume his setup: the `clauto` and `clauton`
wrapper commands that start Claude Code, a [mema](#prerequisites) speech-to-text server, and a
file host for the iOS builds. Everything else is configurable, and the sections below say
what to swap. It is shared as a working example under the [AGPL-3.0](#license); expect to adapt it.

<p align="center">
  <img src="docs/screenshots/inbox.png" width="220" alt="Inbox outline grouped by status and app">
  <img src="docs/screenshots/graph.png" width="220" alt="App graph with project clusters">
  <img src="docs/screenshots/task-details.png" width="220" alt="Task details">
  <img src="docs/screenshots/review.png" width="220" alt="Document review on the phone">
</p>

<sub>Mockups with invented apps and tasks.</sub>

## The flow

1. **Dictate a New Task.** Tap **+** in the iOS app and talk. Your words stream into the field
   as you speak. Pick the app, or let the server guess it from what you said.
   A new task is on hold for ten seconds: if you forgot something, open its details, which keep
   it on hold until you leave them.
2. **The orchestrator places it.** A planning agent reads the app's code and its task graph,
   then puts the task in a project: a new one, a dependency of unfinished work, or a follow-up
   to work that is done. An approved spec becomes **plan/execute task pairs**, plus one
   **deploy** task per project. An approved plan is implemented, and for any other document
   you approve (an evaluation, a proposal) it decides whether a task should follow, usually one
   that writes a spec. When two or more reasonable options compete (which project,
   how to split the work, what order), it asks you first. A follow-up to a task that has not
   started can bring news for its whole project ("task 1040 proved this already"): the
   orchestrator then proposes rewriting, cancelling, adding or reordering the project's
   unstarted tasks, as a document you approve.
3. **You approve the draft** on the app graph. Small new projects (one or two tasks that wait on no
   unfinished work, follow-ups of finished work included) are approved and queued on their own.
4. **The runner launches agents.** `claudio-runner` takes each ready task, creates a git
   worktree on a `claudio/task-<id>` branch, and starts an agent (Claude Code or agy) in its
   own detached tmux session. Plan tasks run on **Opus**, execute tasks and other tasks that
   carry out a written plan on **Sonnet** by default. A server-side cap
   limits how many agents run at once.
5. **Agents ask, you answer.** When an agent needs a decision, it calls `ask_question`. The
   card lands in your Inbox, your phone buzzes, and the agent waits, for hours if it has to,
   until you answer in the app or in its terminal.
6. **Tasks complete and merge behind a test gate.** An agent that finishes calls
   `complete_task`. The runner merges `main` into the task branch and runs the app's
   `.claudio/check`. If it passes, the branch merges into `main`. If it fails, the task goes to
   *needs review* with the end of the output, and you get a push.
7. **A deploy task ships it.** Once every task in a project is merged, its "Integrate, deploy
   and notify" task runs the tests, deploys the app the way it ships, and tells you what is
   new.
8. **Review documents from your phone.** Specs and plans an agent publishes with
   `create_review` show up in the Inbox. Select text to comment, delete whole sections, then
   **Approve**, **Approve with note**, **Send feedback** or **Reject**. Feedback queues a
   revision task, and the revised version (v2, v3, …) comes back to the same card. You can also
   edit the text in place. When you approve a review with edits, the runner writes them into the
   file and commits it on `main` before any further planning.

```mermaid
flowchart LR
    you([You, on the iOS app]) -- "voice / text task" --> server[(claudio-server<br/>SQLite)]
    server -- orchestrate job --> orch[Orchestrator pass<br/>Claude or agy]
    orch -- "drafts: plan / execute / deploy" --> server
    orch -. ask_question .-> server
    you -- approve draft --> server
    server -- ready task --> runner[claudio-runner]
    runner -- "worktree + tmux" --> agent[Agent<br/>plan: Opus, execute: Sonnet]
    agent -. "ask_question / create_review" .-> server
    server -. push .-> you
    agent -- complete_task --> runner
    runner -- ".claudio/check passes" --> main[(main)]
    main --> deploy[Deploy task: ship and notify]
    deploy -. push .-> you
```

## Features

### iOS app

- **Tasks** tab with three subtabs, **Inbox**, **Queued** and **Completed**.
- **Inbox** with a count of what needs your attention (subscript on iOS, sidebar badge on macOS),
  an outline of what needs you next: status groups (*Needs review*, *Documents to
  review*, *Waiting for your answer*, *Other questions*, *Running*, *Completing* and *Drafts*),
  each split into collapsible app groups beside a colored status line. Task rows show
  `Project: Title`, documents their title and other questions the question, followed by outlined
  tags (*Needs approval*, *Not placed yet*, *Being placed*, *On hold while you edit*, *Forced*,
  question and comment counts, a spinner while a document is revised). On the iPhone, **swipe
  right** on a draft halfway to approve the task, or all the way to approve its project. On the
  Mac, swipe right approves the task and right-click also offers the project.
- **Queued**, first the drafts **waiting to be placed**, in the order the orchestrator takes them
  across every app (the one it works on now says **Being placed**), then the approved tasks waiting
  to run, in the order the runner takes them. Drag a
  row (long press first on the iPhone) to change its place in its own list. **Swipe right** on one (or
  right-click it on the Mac) to **force** it past the agent limit; it then shows a **Forced** tag.
- **Completed** with an unseen finished-tasks count (subscript on iOS, sidebar badge on macOS),
  **fuzzy search** (title, project, session, app, branch) and **infinite scroll** over every
  finished task.
- **Apps** tab with each app's **graph**: every project drawn as a cluster, task cards with
  plan, execute and deploy badges and status, question nodes, and edges you can inspect or
  remove. Pan, pinch to zoom, connect tasks
  by dragging from a card's anchor to another card or with tap-to-connect, drag an arrow's tip to
  another card to move the dependency or to empty space to remove it, approve drafts, and re-run
  the orchestrator.
- **Orchestrator queue** screen showing pending, leased and failed orchestrator jobs, with
  retry.
- **Task details** shared by the graph and the Tasks lists: state, app, kind,
  timestamps, summary, runner machine and tmux session, plus editing, dependencies, Mark Done,
  Delete and floating *Show in Graph* (only that task's project or linked tasks) and
  *Follow-up task* buttons. A task you are editing is put **on hold**, so the runner
  doesn't start it under you. A draft that waits for the orchestrator is on hold for its first ten
  seconds and for as long as its details are open. Until it is placed, its app can be changed there.
- **Follow-up task** on any task but a cancelled one (the new task waits for the original
  to complete), and **Fix this problem** on a task that needs review or failed, each opening a New Task with the context filled in.
- **Open in VVTerm** jumps into the agent's tmux session from the phone (through a Shortcut).
- **Voice dictation** everywhere: New Task records as soon as it opens and transcribes live,
  and every free-text field has a mic. Typing `/` in New Task autocompletes your skills from
  `agents-configs/skills` plus the selected app's own `.claude/skills` and `.claude/commands`
  (`GET /api/skills?app=<folder>`), and the orchestrator keeps `/skill-name` in the
  task prompts it writes. Speech-to-text runs on a mema server you point it at.
- **Document review** screen with inline comments, section deletion, questions answered with
  radio buttons or checkboxes, a diff between versions,
  and the four decisions.
- **Push notifications** with deep links, and a Home Screen badge with the open question
  count.
- **Updates itself** as far as iOS allows: when a newer over-the-air build is published, the
  app opens iOS's install alert once you are idle (once per version), then closes after a 3 s
  countdown so iOS can replace it. A banner with an **Install** button stays for later.
- **Settings**: server URL, the **max agents** cap, **models and effort** for plan, execute
  and other tasks (per agent, picked from the models the runner discovered), voice input, and
  notifications.

### macOS app

The same SwiftUI code also builds a native Mac app (the `ClaudioMac` target): a sidebar, list
and detail window with menus and keyboard shortcuts, a ⌘K command palette that also searches
completed work, a menu bar item, a global New Task hotkey (⌃⌥Space) with a floating composer,
local notifications with a Dock badge, and an in-app updater. `./deploy-mac` builds, publishes
and installs it on the Mac you run it on. `scripts/install-mac` builds the checkout and installs it on
any Mac (`--download` installs the published release instead). See the
[macOS app section of `ios/README.md`](ios/README.md#macos-app-claudiomac).

### Server (`claudio-server`)

- One Go binary with a **SQLite** store: questions, tasks, dependencies, apps, projects,
  orchestrator jobs, reviews, devices and settings.
- HTTP API plus a **WebSocket** feed, so the app updates live, and a long-poll endpoint that
  agents block on while they wait for an answer.
- **Apps and projects**: an app is one repo folder under the apps directory. A project is a
  group of related tasks inside it. Every task is placed as *independent*, *dependency* or
  *follow-up*, with a reason.
- **App picker** that names the app a spoken request is about (optional; needs a jev API key).
- **New App**: a hard-coded entry that is always in the app list. Pick it, or say "a new app",
  "a new project from scratch" or "create an app called X" (the picker selects it without
  asking jev), and the runner creates the app before the task runs (see below).
- **Orchestrator queue with leases**: one pass at a time across every app. New tasks are placed in
  the order you give them in the Queued list, the oldest first until you change it; passes for
  approved documents keep their turn. A lease that runs out makes
  the job available again, a runner that restarts during a pass gets its job queued again at
  once, and you can retry failed jobs from the phone.
- **Agent cap**: running tasks plus the orchestrator are capped by the `max_agents` setting,
  then `CLAUDIO_MAX_AGENTS`, then a default of 4. A queued task you **force** (swipe right on it
  in the Queued list) skips the cap: it starts even when every slot is taken, before the other
  queued tasks, and takes no slot while it runs, neither here nor in a runner's own `-slots`. It
  still waits for the tasks and questions it depends on. The force lasts until the task stops
  running, or goes back to draft or is cancelled; a task that comes back to the queue later counts
  again.
- **APNs push notifications** for open questions (silent, badge or buzz), document reviews,
  finished deploys (`project_done`), errors (`needs_review`, `merge_failed`) and what agents
  send with [`claudio notify`](#agent-notifications-claudio-notify). Ordinary task
  completions stay quiet.
- **Images on a task**: upload each PNG or JPEG with `PUT /api/review-images/{sha256}`, then list
  the hashes in `images` of `POST /api/tasks`. Every task that replaces the draft keeps them. See
  [Images of a task](docs/task-lifecycle.md#images-of-a-task).
- **Async document review**: versioned reviews with annotations, decisions and diffs, served
  as a web page at `/r/{id}`. Old reviews are pruned daily.

### Runner (`claudio-runner`)

- Polls the server and **launches tasks in git worktrees and tmux sessions**, with the
  upstream tasks' summaries and answers added to the prompt. A task's images are downloaded into
  the worktree's git dir and the prompt tells the agent to read them first; the orchestrator gets
  those of the draft it places.
- **Claude Code or agy** for each task: `-agent-cmd agent` picks the one with the most
  headroom, or you pin everything to one of them. **Explainer tasks** (kind `explainer`) always
  try agy first and run on Claude, with a warning in Settings, when agy cannot run them (not
  installed or set up, signed out, out of quota for the model it would use, or failing or ending
  its session in the first 20 seconds). They
  publish the explanation as a web page, tailored to the profile in
  `PUT /api/settings/explainer`, and send its link to the phone.
- **Per-kind models and effort**: plan tasks on Opus and execute tasks on Sonnet by default
  (Claude Code aliases; `sonnet` is Sonnet 5.6 from Claude Code 2.1.357). A plain task also
  uses the execute model and effort when it has a `plan_path` or its prompt opens by saying to
  implement or execute a file in `docs/superpowers/plans/`.
  Flags, environment variables, and the phone's Settings all override them. Model lists are
  discovered from the installed CLIs, and a model Claude refuses falls back with a warning.
- **Test gate**: an executable `.claudio/check` in the app must pass before a branch merges.
  Without one, tasks merge untested.
- **New App tasks**: before the first launch of a task in *New App*, the runner names the app
  from the task (an `App name: <name>` line in the prompt, else "called X" / "named X", else
  the title), as a kebab-case folder name. It creates `~/c/<name>` (`git init -b main`, a
  README in a first commit), then a **private** GitHub repo with
  `gh repo create <name> --private --source <dir> --remote origin --push`, and moves the task
  (and its project) to the new app with `POST /api/tasks/{id}/app`. The task then runs in a
  worktree like any other. Each step is skipped when already done, so a retry reuses the
  folder and the repo. Without `gh`, or with `gh` logged out, the launch fails to *needs
  review* with the reason.
- **Auto-merge** into `main`, and cleanup of the worktree, branch and tmux session. A merge
  conflict keeps everything in place for you to look at.
- **Reaper** for stuck sessions: a task whose tmux session is gone goes to *needs review* and
  frees its slot. One idle for 45 minutes without waiting on a question is looked at by a small
  Claude model (`-idle-judge-model`, Haiku), which reads the agent's last messages, the end of
  its terminal and the processes running under it:
  - a **long job** (a test suite, a build, a deploy) keeps running and keeps its slot. It gets
    the same check after every further 45 idle minutes, with no time limit;
  - a **question typed in the terminal** gets the agent told, once, to ask it again with
    `ask_question` or `create_review`, so that it reaches your inbox. If it still asks there at
    the next check, or cannot be told, the task goes to *needs review* with the question;
  - anything else, or a check that fails, goes to *needs review* with the reason.

  No session is killed.
- **Weekly limits**: every 30 minutes it reads each Claude account's weekly percentage from
  `cswap list --json`, adds up the usage of that account's transcripts on this machine since the
  last reading, and sends both to the server (`PUT /api/runner/weekly-limits`). **Only one runner
  must do this**, on the machine where Claude runs: two would erase each other's usage. So it is
  on by default on Linux only; set `CLAUDIO_CSWAP` (or `-cswap`) to turn it on elsewhere, or to
  an empty value to turn it off.
- **DevLog receiver** for debugging the iOS app: records the app sends (off until you set a
  DevLog URL in its Settings) land in `~/.cache/claudio/devlog.log`. It listens on
  `-devlog-addr` (`:19480`; empty disables), LAN and tailnet peers only (refusing Cloudflare
  tunnel requests) and unauthenticated. See [docs/devlog.md](docs/devlog.md).

### Agent tools (`claudio-proxy`, MCP)

`ask_question`, `record_answer`, `open_questions`, `complete_task`, `add_to_queue`,
`orchestrate_app`, `create_review`, `get_review` and `add_loop_task` (loop run sessions only). There is also a small `claudio` CLI: `claudio done`,
`claudio add <app> "<prompt>"`, `claudio review <file>`, `claudio review-apply <review-id>` (writes the
edits you made in a review into its file; safe to repeat) and `claudio notify`.

### Agent notifications (`claudio notify`)

Agents, scripts and terminals on any machine notify the phone and the Mac through the server:

```bash
~/.local/bin/claudio notify --title "Daisolar Chat" \
  --link "https://files.example.com/install.html" --label "Install" \
  "0.9.2 is ready: open it and tap the gear."
```

`--title` and the message are required. `--link` (up to 3) takes an optional `--label`, given
after it. A link is `http`, `https` (both with a host) or `itms-services`, has no spaces,
double quotes, backslashes or control characters, and is at most 1024 bytes, and 2048 once
JSON-encoded (`&` takes 6). Long titles, messages and labels are cut. `--failed` marks a
failure. `--task` defaults to `CLAUDIO_TASK_ID`; `0` sends without a task, and a task that
does not exist is dropped with a warning. The app is the folder under `~/c` (outside it, the
task's app), the machine `CLAUDIO_MACHINE` or else the short hostname.

**On the phone:** tapping a notification with a link **opens the link**; long press offers
**Open task** when it has a task. Without a link, tapping opens its task. Each notification
and its links stay listed on the task. (The apps' side of this lands separately.)

**One notification per event:**

- A success notification from an unfinished deploy task is not pushed on its own: the
  `project_done` push takes the newest one's text and the newest link. `--failed` pushes at
  once.
- The same first link (or, without one, the same task, title and message) within 10 minutes
  is not sent again; any new links are added to the earlier notification. A failure and a
  success are never repeats of each other, and one that reached nobody can be sent again. A
  deploy task's success only counts as a repeat of one already attached to that task.
- A notification whose first link is a Claudio review page is never pushed: publishing the
  review already did.

The command exits 0 when the server took it (sent, attached, repeat or review link) and 1 with
the reason otherwise: bad arguments or link, no answer (it waits 30 s), APNs off, no
registered device or every push rejected. There is no retry and no other channel.

The API is `POST /api/notifications` (`Content-Type: application/json`):

```json
{"title": "…", "body": "…", "links": [{"url": "https://…", "label": "Install"}],
 "failed": false, "task_id": 867, "app": "daisolar-chat", "machine": "pc"}
```

which answers `{"result": "sent", "devices": 2, "notification": {…}, "warning": "…"}`
(`result` is `sent`, `attached`, `repeat` or `review_link`; `warning` only when there is one),
or `{"error": "…"}` with 415 (content type), 400 (bad JSON), 422 (bad field), 503 (APNs off or
no device) or 502 (every push rejected). `GET /api/tasks/{id}/notifications` answers an array
of `{id, task_id, app, machine, title, body, links, failed, status, created_at}`, oldest
first, where `status` is `sent`, `attached`, `review_link` or `undelivered`. The push payload
has `event: "agent"`; `task_id` and, for a task in a project, `project_id`; and, with a link,
`url` (the first one) and the category `AGENT_LINK_TASK` (link and task) or `AGENT_LINK` (link
only). A `project_done` push that took a link has `url` and `AGENT_LINK_TASK` too.

### Claude connector (`claudio-mcp`, remote MCP)

A remote MCP server for the Claude apps (claude.ai and the Claude iOS app, as a custom
connector), so a chat can check on tasks, find them, add them and approve them:
`list_apps`, `list_projects`, `list_tasks`, `get_task`, `search_tasks` (the Completed list's
fuzzy search, over done and unfinished tasks), `add_task`, `add_follow_up_task` (the app's
Follow-up task button), `approve_task` and `approve_project`. It speaks streamable HTTP at `/mcp` behind a bearer token, and calls the
server's API like any other client. See [Connect the Claude apps](#7-optional-connect-the-claude-apps).

## Installation

### Prerequisites

- **Go 1.27.5** or newer (see `go.mod`).
- **git** and **tmux** on the runner machine, and the GitHub CLI (**gh**, logged in) for
  New App tasks.
- **Claude Code** (`claude`) and/or **agy** on the runner machine. The runner starts Claude
  through two wrapper commands it expects on `PATH`, `clauto` and `clauton` (point at others
  with `-clauto` and `-clauton`):
  - `clauto --unattended -p --model <m> … ` runs one headless orchestrator pass.
  - `clauton --unattended --detached -e CLAUDIO_TASK_ID=<id> --disallowedTools AskUserQuestion [--model <m>] [--effort <e>] -- "<prompt>"`
    starts Claude in a new detached tmux session in the current directory and prints the
    session's name as its last line of output. `--disallowedTools AskUserQuestion` backs up the
    task prompt's own rule that a task must never wait on a typed reply.
- **For the iOS app**: a Mac with Xcode and `xcodegen` to sign and publish the over-the-air
  build, an Apple developer team with your iPhone registered for ad hoc builds, and a file
  host to publish it to. On Linux you can build-check the app with
  [xtool](https://github.com/xtool-org/xtool) and a Swift toolchain from swiftly, but not
  install it.
- **Optional**: an APNs key for push notifications, a jev API key for the app picker, and a
  mema speech-to-text server for voice input.

### 1. Build the binaries

`./activate` builds `claudio-proxy`, `claudio` and `claudio-runner` into `~/.local/bin`.
It restarts the server only if a tmux session named `claudio` is already running.

```bash
./activate
```

Build the server:

```bash
mkdir -p bin data && go build -o bin/claudio-server ./cmd/claudio-server
```

The review page's React + Mantine bundle (`internal/api/reviewui/frontend`, built with Vite
and pnpm into `internal/api/reviewui/web/dist`) is committed, so `go build` and `go test`
need no Node. After changing the frontend, rebuild it with Node 24 (nvm) and pnpm, and commit
`web/dist` with the change (`.claudio/check` fails when it is stale):

```bash
scripts/build-reviewui
```

To try the review page against a fake API, build the bundle and start the dev server in one
go (re-run it after a change; arguments go to the dev server):

```bash
./dev-review
```

### 2. Run the server

```bash
CLAUDIO_PUBLIC_URL=http://<server-host>:4610 ./bin/claudio-server -addr 0.0.0.0:4610 -db data/claudio.db
```

It listens on `127.0.0.1:4610` unless you pass `-addr`. The API has no authentication: keep
it on a private network or VPN. It answers `403` to peers outside the local network and
Tailscale's range, and to requests that came through a Cloudflare tunnel. Check it with:

```bash
curl -s http://<server-host>:4610/health
```

`./serve` is the author's wrapper for this. It builds the review UI bundle
(`pnpm install --frozen-lockfile` and `pnpm build`, stopping on failure), builds the server,
loads `.env` and runs the server in the tmux session `claudio`, but it needs
`serve-in-place.sh` from a separate, private repository, so outside that setup run the binary
as above. `./serve --no-build` restarts the last build.

If you sync your checkouts with [git-sync](https://github.com/grillermo/git-sync), it runs
`./activate`, which restarts the server, only on machines that receive a commit. After merging
server changes on the server's own machine, run `./activate` there yourself.

### 3. Register the MCP proxy with your agents

Every agent session talks to the server through `claudio-proxy`. For Claude Code:

```bash
claude mcp add --scope user --env CLAUDIO_URL=http://<server-host>:4610 --transport stdio claudio -- "$HOME/.local/bin/claudio-proxy"
```

For agy (the runner refuses to use agy without this entry):

```bash
agy mcp add claudio "$HOME/.local/bin/claudio-proxy"
```

### 4. Start the runner

On the machine that holds your repos, one folder per app under the apps directory
(`~/c` by default):

```bash
CLAUDIO_URL=http://<server-host>:4610 CLAUDIO_APPS_DIR="$HOME/c" claudio-runner -agent-cmd clauto
```

Use `-agent-cmd agent` (the default) to split tasks between Claude and agy by headroom, or
`-agent-cmd agy` for agy only. Run it inside tmux or a service manager so it keeps running.
`claudio-runner -h` lists every flag.

### 5. Install the iOS app

On a Mac, from a clean `main`, create two gitignored files:

- `.env` at the repo root, with `CLAUDIO_UPLOAD_BASE=https://<files-host>`. The publish
  routes are in `scripts/deploy/uploader.rb`.
- `ios/Config/Local.xcconfig`, with `DEVELOPMENT_TEAM = <team-id>` and
  `CLAUDIO_BUNDLE_ID = <bundle-id>`.

Then publish a build:

```bash
./deploy
```

It bumps the version, builds an ad hoc signed `.ipa`, publishes it with an install page, and
commits, tags and pushes the release. Open the printed install page in Safari on the iPhone
and add it to the Home Screen: it always installs the newest build.

For the Mac app, run `./deploy-mac` on a Mac with the same two files (it installs into
`/Applications` there). On each other Mac, run `scripts/install-mac` (builds the checkout) or
`scripts/install-mac --download` (installs the published zip).

### 6. First run

1. In the app, open **Settings** and set the **Server URL** to `http://<server-host>:4610`.
   The status should read *Connected*. Allow notifications.
2. Optionally set the mema URL and token under **Voice Input**, and pick models and the max
   agents there too.
3. Tap **New Task**, say *"In <app>, add a health check endpoint"*, and send it. The same
   works from a terminal:

   ```bash
   claudio add <app> "Add a health check endpoint"
   ```

4. Watch the task appear on the app's graph under **Apps**. Approve the draft if it waits for
   you, and answer any question that reaches the Inbox.
5. Add an executable `.claudio/check` to the app's repo so nothing merges untested.

### 7. (Optional) Connect the Claude apps

`claudio-mcp` lets Claude (claude.ai and the Claude iOS app) list, search, add and approve
tasks. It is the only Claudio process to put on the internet: the server's API has no
authentication and must stay on the LAN. `claudio-mcp` listens on its own port, takes every
request through a bearer token, serves nothing but `/mcp`, and reaches the API at
`CLAUDIO_URL`.

1. Make a token and keep it in the server checkout's `.env` (never commit it):

   ```bash
   openssl rand -hex 32
   ```

   ```bash
   CLAUDIO_MCP_TOKEN=<the token>
   ```

2. Run it. `./serve` builds `bin/claudio-mcp` and starts it in the `claudio` tmux session
   (pane `mcp`) when `CLAUDIO_MCP_TOKEN` is set. By hand:

   ```bash
   go build -o bin/claudio-mcp ./cmd/claudio-mcp
   CLAUDIO_MCP_TOKEN=<the token> CLAUDIO_URL=http://<server-host>:4610 ./bin/claudio-mcp -addr 127.0.0.1:4620
   ```

3. Publish `http://127.0.0.1:4620` on an HTTPS hostname (port 443) with a tunnel, for
   example a Cloudflare tunnel route to `localhost:4620`. Point the tunnel at this port only,
   never at 4610.
4. In Claude, open **Settings > Connectors > Add custom connector**, give the URL
   `https://<hostname>/mcp`, choose the **API key** sign-in, send it as
   **Authorization: Bearer**, and paste the token. Connectors added on claude.ai show up in
   the iOS app.

Without the token every request gets `401`; any other path gets `404`. Step-by-step setup,
the tools with their arguments, example prompts and troubleshooting are in
[docs/claude-connector.md](docs/claude-connector.md).

## Configuration

| Variable | Read by | Meaning |
|---|---|---|
| `CLAUDIO_URL` | runner, proxy, `claudio` CLI, `claudio-mcp` | Server base URL. Unset, it falls back to the author's own LAN addresses (`internal/serverurl`), so set it on every other setup |
| `CLAUDIO_PUBLIC_URL` | server | Base URL used in document review links (`/r/{id}`) |
| `CLAUDIO_IOS_MANIFEST_URL` | server | OTA manifest `./deploy` publishes, e.g. `https://<files-host>/files/claudio-manifest.plist`. The server polls it every 15 s and sends its version to the apps over the WebSocket as `{"type":"app.version","ios_version":"0.47.0"}`: on connect, with each 30 s heartbeat, and as soon as it changes (off when unset) |
| `CLAUDIO_MAX_AGENTS` | server | Agent cap when the `max_agents` setting is unset (default 4) |
| `CLAUDIO_APPS_DIR` | server, runner | Folder holding one repo per app (default `~/c`); New App tasks create their folder here |
| `JEV_API_KEY`, `JEV_URL`, `PICK_MIN_CONFIDENCE` | server | App picker for spoken requests (off without a key) |
| `APNS_KEY_PATH`, `APNS_KEY_ID`, `APNS_TEAM_ID`, `APNS_TOPIC` | server | Push notifications (off without the first three; set the topic to your bundle id) |
| `CLAUDIO_SLOTS` | runner | Per-runner cap on running tasks, not counting forced ones (0 leaves it to the server) |
| `CLAUDIO_AGENT_CMD` | runner | `agent`, `agy` or `clauto`; explainer tasks try agy with any of them |
| `CLAUDIO_PLAN_MODEL`, `CLAUDIO_EXECUTE_MODEL` | runner | Claude model per task kind (defaults `opus`, `sonnet`); the execute one also covers plain tasks that carry out a plan |
| `CLAUDIO_PLAN_EFFORT`, `CLAUDIO_EXECUTE_EFFORT` | runner | Claude effort per task kind |
| `CLAUDIO_AGY_TASK_MODEL`, `CLAUDIO_AGY_PLAN_MODEL`, `CLAUDIO_AGY_EXECUTE_MODEL`, `CLAUDIO_AGY_EXPLAINER_MODEL` | runner | agy models (`-agy-task-model`, `-agy-plan-model`, `-agy-execute-model`, `-agy-explainer-model`); an empty one falls back to the task model |
| `CLAUDIO_AGY_PLAN_EFFORT`, `CLAUDIO_AGY_EXECUTE_EFFORT`, `CLAUDIO_AGY_EXPLAINER_EFFORT` | runner | agy effort per task kind (`-agy-plan-effort`, `-agy-execute-effort`, `-agy-explainer-effort`) |
| `CLAUDIO_CSWAP` | runner | `cswap` executable for weekly limit readings (`-cswap`). Default `cswap` on Linux, empty (off) elsewhere; off too when not installed. Only one runner must poll |
| `CLAUDIO_MACHINE` | proxy, `claudio` CLI | Machine name shown on Inbox cards and notifications (default: hostname) |
| `CLAUDIO_TASK_ID` | proxy, `claudio` CLI | Set by the runner in each task session |
| `CLAUDIO_UPLOAD_BASE` | `./deploy` | Where the iOS build is published |
| `CLAUDIO_MCP_TOKEN` | `claudio-mcp` | Bearer token the Claude connector sends (32+ characters; required). `./serve` starts `claudio-mcp` only when it is set |

Runner flags worth knowing: `-check-timeout` (10m), `-reap-interval` (5m), `-idle-timeout`
(45m), `-idle-judge-model` (`haiku`, env `CLAUDIO_IDLE_JUDGE_MODEL`; empty flags every idle session), `-orchestrator-model` (`sonnet`, the Claude Code alias), `-machine`, `-apps-dir`, `-claude-config-dirs` and
`-agy-dir` (`CLAUDIO_AGY_DIR`, default `~/.gemini/antigravity-cli`, opened read-only: where the runner reads
token usage for run statistics; a sweep every 10 minutes collects it for finished tasks that have none, the tests, type checks, linters and builds a Claude task ran are read from its transcript too and served by `GET /api/tasks/{id}/checks`, and a check every 30 seconds reports the model each running task is using; an explainer's quota check also reads agy's default model from `settings.json` there), and `-devlog-addr` /
`-devlog-file` (`CLAUDIO_DEVLOG_ADDR`, `CLAUDIO_DEVLOG_FILE`; see [docs/devlog.md](docs/devlog.md)). Models, effort and the
agent cap set from the phone's Settings override the flags and environment for the next launch.
`-cswap` (`CLAUDIO_CSWAP`, see above) and `-weekly-limit-interval` (30m) control the weekly limit
readings; give `-cswap` to one runner only.

## Architecture

| Part | Where | Role |
|---|---|---|
| `claudio-server` | `cmd/claudio-server`, `internal/api`, `internal/store`, `internal/push`, `internal/review`, `internal/apppicker`, `internal/iosversion` | HTTP and WebSocket API, SQLite store, APNs, review pages (`internal/api/reviewui`, React + Mantine bundle in its `frontend/`) |
| `claudio-runner` | `cmd/claudio-runner`, `internal/runner` | Orchestrator passes, task launches, test gate, merges, reaper |
| `claudio-proxy` | `cmd/claudio-proxy`, `internal/proxy` | stdio MCP server each agent session starts |
| `claudio-mcp` | `cmd/claudio-mcp`, `internal/mcpremote` | Remote MCP server (streamable HTTP, bearer token) for the Claude apps' custom connector; the only part meant for a public tunnel |
| `claudio` CLI | `cmd/claudio` | `done`, `add`, `review`, `notify` from any terminal |
| iOS app | `ios/` (`ClaudioCore` + `Claudio`) | SwiftUI client; see [ios/README.md](ios/README.md) |

Design notes live in [docs/ROADMAP.md](docs/ROADMAP.md) and `docs/superpowers/specs/`.

## Testing

```bash
go vet ./... && go test -race ./... && ./.claudio/check
```

`.claudio/check` is also the merge gate. It checks that every iOS text field has a mic,
that the committed review UI bundle matches its sources (where Node 24 and pnpm exist),
runs the Go tests, and runs the Swift core tests where swiftly is installed. To run the Swift
core tests alone, on any machine:

```bash
cd ios && CLAUDIO_CORE_ONLY=1 swift test
```

## License

Claudio is free software, licensed under the GNU Affero General Public License v3.0. See
[LICENSE](LICENSE). If you run a modified version as a network service, the license asks you to
offer its users the source of your version.
