# Can Claudio launch agy agents? Compatibility of `agent` / agy with the orchestrator and runner

Investigation for task #65, 2026-12-22. Checked on PC-linux against agy **1.6.1** (it updated
itself to **1.6.2** during the session). No Go code changed.

## What Claudio launches today

Two call sites start an agent. Everything else (`git.go`, `client.go`, the reaper) only
touches tmux and git. It never touches the agent CLI.

**Orchestrator** (`internal/runner/orchestrator.go`, `Orchestrator.Run`), run in the app repo:

```
clauto --unattended -p --model sonnet --output-format json \
  --json-schema '<orchestratorJSONSchema>' --strict-mcp-config --tools Read,Grep,Glob
# prompt (system prompt + job + App Graph JSON + spec) on stdin; cmd.Dir = repoDir
```

Stdout is parsed by `ParseOrchestratorOutput`. It reads from the first `{`, unwraps the Claude
envelope and prefers `structured_output` over `result`. A non-zero exit is an error.

**Task runner** (`internal/runner/runner.go`, `launchClauton`), run in the task worktree:

```
clauton --unattended --detached -e CLAUDIO_TASK_ID=<id> -- '<prompt or pointer to prompt file>'
# cmd.Dir = worktree; the last stdout line is the tmux session name
```

`clauton` is `clauto --new-session`, from `~/c/claude-menu`. It picks the cswap account with the
most headroom. It then creates `tmux new-session -d -s claude-<dir>-<branch>[-n]` running
`env CLAUDIO_TASK_ID=<id> cswap run <acct> -- --dangerously-skip-permissions --name <session> <prompt>`,
and prints the session name. The session is named after the worktree folder and the branch,
for example `claude-task-65-claudio-task-65`. It is not `claude-task-<id>`, and nothing in
Claudio parses the name. Prompts over 8 KB go into `<gitdir>/claudio-task-prompt.md`, because
tmux refuses commands over about 16 KB. The runner then tracks the session with
`tmux has-session` and kills it with `tmux kill-session`. The reaper watches pane activity. The
agent signals that it is done through the `claudio` MCP server (`claudio-proxy`,
`complete_task`), or through `claudio done`. Both read `CLAUDIO_TASK_ID` from the environment.

## The `agent` command cannot be the launcher as it is

`~/.local/bin/agent` is `~/c/agent-menu/agent-menu.zsh`. It picks Claude or agy by headroom.
Two of its rules stop Claudio from using it unchanged:

- With `--unattended`, it never picks agy (`(( ! unattended )) && _agent_agy_args`).
- Any argument that starts with `-` keeps the launch on Claude (`_agent_agy_args` returns 1).
  That includes `-p`, `--model`, `--json-schema`, `-e` and `--detached`.

When it does pick agy, it calls the `agy` zsh wrapper (`~/c/zsh/programs/agy.zsh`). That wrapper
names sessions `agy-<dir>-<branch>`. It has no `--detached`, does not print the session name,
has no `-e KEY=VAL`, and it attaches or switches the client. So **every Claudio launch through
`agent` would run Claude today.** To manage agy agents, Claudio has to call the real binary,
`~/.local/bin/agy` (an ELF file), and own the tmux session itself, the same way
`_run_claude_cswap` does.

## Capability table

All "agent" entries below were run against the real `agy` binary on this machine, unless
marked *untested*.

| # | Capability | How clauto does it | How agy does it | Supported | Workaround / note |
|---|---|---|---|---|---|
| 1 | Non-interactive prompt run | `-p`, prompt on stdin | `-p "<prompt>"`: the prompt is the flag's **value**. `-p` with no value fails with exit 2 (`flag needs an argument`). `-p -` sends a literal `-` and does not read stdin. | yes | Pass the prompt as the value of `-p`, or use row 2 for long prompts. |
| 2 | Prompt on stdin (long prompts) | stdin | `--input-format stream-json --output-format stream-json -p ""`, with one NDJSON line on stdin: `{"event":"user","message":{"role":"user","content":"<prompt>"}}`. Tested with a prompt of about 21 KB. (`"type":"user"` is rejected: `missing the "event" field`.) | yes | Use this for the orchestrator. Its prompt embeds the whole graph and spec, and Linux caps one argv string at 128 KB. |
| 3 | System prompt | Not used as a flag. `orchestratorSystemPrompt` is put at the start of the user prompt. | No `--system-prompt` flag. A custom agent's Markdown body *is* its system prompt (verified: the agent followed it). | yes (not needed) | Keep the current scheme: the system prompt stays inside the prompt. |
| 4 | Model selection | `--model sonnet` (`-orchestrator-model`, default `sonnet`) | `--model <id>` from `agy models`, for example `claude-sonnet-5-5-medium` or `gemini-4-neon-low`. `--model sonnet` fails with **exit 1** (`model sonnet is not recognized`). There is also `--effort`. | partial | Add a separate agy model setting, for example `-orchestrator-agy-model`, default `claude-sonnet-5-5-medium`. Do not reuse `sonnet`. |
| 5 | JSON schema / structured output | `--output-format json --json-schema '<schema>'` gives an envelope with `structured_output` | `--json-schema '<schema>'` (inline string or file path), with `--output-format json` or `stream-json`. The envelope has the **same key, `structured_output`**, plus `response`, `status`, `conversation_id`, `num_turns`, `usage` and a copy of `json_schema`. Tested with the real `orchestratorJSONSchema`. | yes | `--output-format json`: `ParseOrchestratorOutput` works unchanged. `stream-json`: take the last line where `event=="result"`, then `.result.structured_output`. **Caveat in row 6.** |
| 6 | Tool restriction (read-only orchestrator) | `--tools Read,Grep,Glob` | No `--tools` flag. Use a **custom agent** (`--agent <name>`) whose frontmatter has `tools: [...]`. `tools: [read_file, finish]` gives the model only `read_file`, `finish`, `list_resources`, `read_resource` and `manage_task`. A request to run `touch` was refused and no file appeared. **`finish` is required:** without it, `--json-schema` quietly returns no `structured_output` while still reporting `status: SUCCESS` and exit 0. `grep_search`, `find_by_name` and `list_dir` are dropped without an error, so no grep or glob tool can be granted. `read_file` also lists directories. | partial | Install the agent file shown below. The orchestrator loses Grep/Glob but can still read any file or directory. In stream-json mode, the `init` event still lists the full tool catalog; ignore it. |
| 7 | MCP isolation (`--strict-mcp-config`) | `--strict-mcp-config` with no `--mcp-config`, so no MCP servers | No flag. The custom agent's `inheritMcp: false` does it: no `call_mcp_tool`, and asking for a `claudio` tool was refused. | yes | Same agent file. |
| 8 | Working directory | `cmd.Dir` | Uses the process cwd. `init.cwd` and shell `pwd` both showed the launch directory, and MCP servers start in it too (the probe server reported the same cwd). Print mode works in an untrusted folder. | yes | none |
| 9 | Unattended / skip permissions | `--unattended` (claude-menu: take an account without a menu) plus `--dangerously-skip-permissions` | `--dangerously-skip-permissions` exists. There is a single Google account, so nothing needs picking (`agy usage` shows quota). | yes | No cswap-style rotation across accounts. |
| 10 | Workspace trust (interactive) | `_claude_pretrust` edits each `.claude.json` | The TUI **stops on "Do you trust the contents of this project?"** in a new worktree. Without trust, the tmux session just waits. `--settings '{"trustedWorkspaces":["<worktree>"]}'` skips the prompt for that session only. Verified, and `settings.json` was not changed. | yes | Always pass `--settings` with the worktree path. Do not edit the global `settings.json`. |
| 11 | tmux session per task | clauton creates `claude-<dir>-<branch>[-n]` detached and prints the name | No tmux support in the binary. The zsh `agy` wrapper does tmux, but it attaches and prints nothing. Running `tmux new-session -d -s <name> -c <worktree> env CLAUDIO_TASK_ID=<id> agy --dangerously-skip-permissions --settings … --model … -i "<prompt>"` worked: the agent ran the command and stayed in the TUI afterwards. | yes, if Claudio owns tmux | The runner creates the session itself and picks the name, for example `agy-<dir>-<branch>`, suffixing `-1`, `-2`… on a clash. `tmux has-session`, `kill-session` and the reaper's activity checks work unchanged. Keep the 8 KB prompt-file rule: the tmux argv limit is the same. |
| 12 | Interactive start with a prompt | `clauto -- '<prompt>'` (positional) | `-i "<prompt>"` (`--prompt-interactive`). A bare positional prompt is not documented. | yes | Use `-i`. |
| 13 | Env vars (`CLAUDIO_TASK_ID`) | `-e KEY=VAL` (claude-menu), passed through `env(1)` inside the tmux command | No `-e` flag. The env is inherited: with `CLAUDIO_TASK_ID=4242`, a shell command **and** a stdio MCP server both saw `4242`. Inside tmux, through `env CLAUDIO_TASK_ID=4243 agy …`, the shell saw `4243`. | yes | Use `env KEY=VAL` in the tmux command, as claude-menu does. Pass `--no-server` too (row 18). |
| 14 | MCP servers (`claudio-proxy`: `complete_task`, `ask_question`, `open_questions`) | `~/.claude.json` user MCP config | Already set up: `agy mcp list` shows `claudio stdio enabled /home/grillermo/.local/bin/claudio-proxy` (in `~/.gemini/config/mcp_config.json`), alongside email, file_server and visual-artifact. A probe server confirmed that stdio MCP children inherit env and cwd. | yes | Each runner machine needs the `claudio` entry in agy's MCP config (`agy mcp add claudio /home/<user>/.local/bin/claudio-proxy`). |
| 15 | Long-blocking `ask_question` | Claude's MCP tool timeout; the proxy returns `pending` after `MaxBlock` (20 h) | agy has per-call MCP timeouts (changelog 1.x: "bounding … per-tool-call attempts with timeouts"), set per server with `timeoutSeconds` in `mcp_config.json`. The default is unknown. *Untested.* | partial | Set `"timeoutSeconds"` on the `claudio` server to at least the proxy's block time, or give agy launches a shorter `MaxBlock` so the proxy returns `pending` before agy gives up. Check this before relying on agy for tasks that ask questions. |
| 16 | Resume a session | Claudio does not resume today (no `--continue`/`--resume` anywhere in `internal/`) | `--conversation <id>` / `--resume` / `-r`, and `--continue` / `-c`. Verified: a resumed `-p` run remembered its earlier answer. An unknown id gives **exit 1** (`conversation "…" not found`). The conversation id is in every JSON result. | yes | Only needed if resume is added later. Interactive runs do not print their id. |
| 17 | Exit codes and output | Non-zero on failure; JSON envelope on stdout; cswap banner before the `{` | Exit 0 on success. **Exit 1** for an unknown model, an unknown `--agent` or an unknown conversation. **Exit 2** for flag misuse. A failed run prints a JSON envelope with `"status":"ERROR"` and `"error"`, and also writes `error: …` to stderr. The stream-json `result` event has the same shape. No banner. | yes | Also treat `status != "SUCCESS"`, or a missing `structured_output` when a schema was given, as a failure. agy can exit 0 without structured output (row 6). |
| 18 | Shared CLI server | n/a | agy can attach to a shared `agy server`. It was `inactive` in every test, so MCP children were started by the CLI process and inherited its env. If a shared server is running, MCP servers may start with the *server's* env, without `CLAUDIO_TASK_ID`. *Untested with a running server.* | partial | Pass `--no-server` on every Claudio launch so each run uses its own embedded server. |
| 19 | Instructions and skills given to task agents | Claude loads `~/.claude/CLAUDE.md` rules (auto-commit, Claudio inbox…) and skills (`finishing-a-development-branch`, which calls `complete_task` inside Claudio) | agy reads `GEMINI.md` / `AGENTS.md` / `.agents/rules/`, `~/.gemini/config` plugins and `~/.agents/skills`. This machine has no `~/.gemini/GEMINI.md` and `~/.agents/skills` is empty, so an agy task agent sees **none** of the user's rules or skills. | partial | Make the task prompt self-contained for agy: commit the work, leave a clean tree, then call `complete_task` (or `claudio done`). Or add a `~/.gemini/GEMINI.md` that imports the shared rules. |
| 20 | `file_server` and shell commands from a plain task launch | `file_server` MCP server, Bash | Verified on 1.6.4 (task #963) with the runner's own launch (tmux, `--no-server --dangerously-skip-permissions --settings … -i`): the task wrote an HTML page, `upload_file` returned its URL, and `~/.local/bin/claudio notify --link` exited 0. Also seen on 1.6.4: signed out, the TUI waits at "Select login method" while `agy usage` exits 1; an unknown `--model` with `-i` is ignored without an error, unlike with `-p`. | yes | Explainer tasks rely on it (`internal/runner/explainer.go`). |
| 21 | Noticing that agy cannot run a task | n/a | `agy usage` before the launch (signed out, or the group of the model agy will get at `0%`; the `0%` form is assumed, not seen). Then the pane is watched for 20 s: sign-in menu, `[agy exited …]` line, quota error, or a session that is gone, which is what an exit with status 0 leaves. The pane is read with `capture-pane -J -t "=<session>:"` (without the colon tmux finds no pane; without `-J` wrapped lines stay split). The pane also shows the task's prompt, so errors the prompt quotes are not counted. How the TUI draws the quota error was not seen. | partial | Explainer tasks then run on Claude, with a model warning. |

## The orchestrator agent file the runner must install

It was verified as a project agent (`.agents/agents/<name>/agent.md`) and was found from the
global location `~/.gemini/config/agents/<name>/agent.md` (also from `~/.gemini/agents/` and
`~/.gemini/antigravity-cli/agents/`, but not from `~/.agents/agents/`). Use the global location,
so it works in every app repo without adding files to the repo:

```markdown
---
name: claudio-orchestrator
description: Claudio orchestrator. Reads the app's code and returns graph suggestions; changes nothing.
mainAgent: true
subagent: false
inheritMcp: false
tools: [read_file, finish]
---
# System Prompt
You are the Claudio orchestrator. Follow the instructions in the user message exactly and return
your answer through the structured output.
```

The runner should write this file when it starts, if it is missing or different, on every
machine. An unknown `--agent` exits 1 and lists the available agents, so a missing file fails
loudly rather than running the default agent.

## Flag mapping the next task must implement

Orchestrator (`Orchestrator.Run`, agy backend). Run in `repoDir`, with the prompt on stdin as
one NDJSON line:

| clauto | agy |
|---|---|
| `clauto` (binary) | `agy` (real binary: resolve with `exec.LookPath("agy")`; never use the `agent` or `agy` zsh functions) |
| `--unattended` | *(drop)* |
| `-p` + stdin text | `--input-format stream-json --output-format stream-json -p ""`, stdin = `{"event":"user","message":{"role":"user","content":<prompt>}}\n` |
| `--model sonnet` | `--model <agy model id>` (new setting, default `claude-sonnet-5-5-medium`) |
| `--output-format json` | `--output-format stream-json` (needed for stdin), then parse the last `event:"result"` line |
| `--json-schema <s>` | `--json-schema <s>` (same) |
| `--strict-mcp-config` | `--agent claudio-orchestrator` (`inheritMcp: false`) |
| `--tools Read,Grep,Glob` | `--agent claudio-orchestrator` (`tools: [read_file, finish]`) |
| *(none)* | `--no-server` |
| exit ≠ 0 means failure | exit ≠ 0, **or** `result.status != "SUCCESS"`, **or** no `result.structured_output`, means failure; the error text is `result.error` or stderr |

`ParseOrchestratorOutput` needs one change. When stdout is NDJSON, it must pick the last
`{"event":"result",…}` line and unwrap `.result` before the existing `structured_output`
handling. With `--output-format json` (a single envelope, prompt passed in argv) it already works
unchanged.

Task launch (`launchClauton`, agy backend). Claudio creates the tmux session itself:

| clauton | agy |
|---|---|
| `clauton` picks the account and creates tmux | runner runs `tmux new-session -d -s <name> -c <worktree> <cmd…>` itself |
| session name printed on stdout (`claude-<dir>-<branch>[-n]`) | runner picks `agy-<dir>-<branch>`, adds `-1`, `-2`… while `tmux has-session -t =<name>` succeeds, and stores that name |
| `--unattended` | *(drop)* |
| `--detached` | implied by `tmux new-session -d` (never attach) |
| `-e CLAUDIO_TASK_ID=<id>` | prefix the command with `env CLAUDIO_TASK_ID=<id>` |
| `--dangerously-skip-permissions` (added by claude-menu) | `--dangerously-skip-permissions` |
| claude-menu pretrust | `--settings '{"trustedWorkspaces":["<abs worktree path>"]}'` (JSON-encode the path) |
| `--name <session>` | *(none; agy has no session-name flag)* |
| *(none)* | `--no-server` |
| *(none)* | `--model <agy task model>` (optional; without it agy uses `settings.json`'s `model`) |
| `-- '<prompt>'` | `-i '<prompt>'` (keep `launchPrompt`'s 8 KB file fallback) |
| keep pane on failure: `zsh -c '"$@"; s=$?; …read -k1…'` | the same wrapper, so a failed start (bad model, auth) stays visible |

The full task command:

```
tmux new-session -d -s agy-task-65-claudio-task-65 -c <worktree> \
  zsh -c '"$@"; s=$?; if (( s )); then print -u2 -- "\n[agy exited with status $s - press any key to close]"; read -k1; fi; exit $s' _agy_launch \
  env CLAUDIO_TASK_ID=65 agy --no-server --dangerously-skip-permissions \
  --settings '{"trustedWorkspaces":["<worktree>"]}' -i '<prompt>'
```

## Recommendation

**Yes, Claudio can run agy agents, but not through `agent` as it is today. Claudio should call
the `agy` binary directly, through a small backend abstraction.**

1. Add an `AgentBackend` (or `Launcher`) interface in `internal/runner` with two methods:
   `RunOrchestrator(ctx, dir, prompt, schema) (stdout, error)` and
   `LaunchTask(ctx, worktree, taskID, prompt) (session, error)`. The existing clauto/clauton
   code becomes the `claude` backend, unchanged. Add an `agy` backend that uses the mapping
   above. Choose it with a runner flag, for example `-agent-backend claude|agy`, or per task
   later.
2. Do not use `~/.local/bin/agent` for automated launches. It drops agy for `--unattended` and
   for any flag. If the user wants a headroom-based choice between Claude and agy, add it to
   the Go backend selection, or add an `--print-choice` mode to claude-menu that Claudio can
   query. Making the zsh picker translate Claude flags would be fragile.
3. Before agy runs real tasks, close the partial rows: install the orchestrator agent file
   (row 6), always pass `--settings` trust and `--no-server` (rows 10 and 18), set
   `timeoutSeconds` for the `claudio` MCP server or shorten `MaxBlock` (row 15), and give agy
   task prompts explicit commit and `complete_task` instructions, because agy does not load
   the user's Claude rules or skills (row 19).
4. Known loss: the agy orchestrator cannot grep or glob. It can still read files and
   directories through `read_file`. That should be enough, because the App Graph and spec are
   already in the prompt, but compare suggestion quality against Claude before making agy the
   default orchestrator.
