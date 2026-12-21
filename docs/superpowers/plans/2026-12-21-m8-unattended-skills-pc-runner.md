# M8 Plan 10: Unattended Skills and the PC Runner Pane Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Skills stop racing `claudio-runner` inside a Claudio task, only `brainstorming` queues work, the PC starts `claudio-runner` at boot, and the stray PC `claudio-server` is gone.

**Architecture:** `claudio-runner` starts each task session with `CLAUDIO_TASK_ID=<id>` in its environment. Four skills check that variable and switch to a short "verify, commit, `complete_task`" ending. `after-reboot.linux.sh` loses its stale CloudCLI block and gains a `runner` pane in the existing `gpu` tmux session.

**Tech Stack:** Markdown skills, Bash, tmux, `~/c/server/serve-in-place.sh` (`start_pane`).

**Spec:** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`: gap 4 (skills conflict), gap 3 (single orchestrator call), gap 2 (runner on the PC).

---

## Read First

- **Two other repos, no claudio code.** Skills live in `~/c/agents-configs`, the boot script in `~/c/server`. Commit on `main` in each; git-sync pushes. Do not push by hand. The claudio branch may end up empty, which is fine.
- **Skill edits are live on save.** `~/.claude/skills/<name>` is a symlink into `~/c/agents-configs/skills`, so sessions started afterwards read the new text. That is why Task 1 commits all four skills together.
- **Never kill or restart the running `claudio-runner`.** It launched this session. Today it was started by hand, in a tmux session named `claudio-runner`.
- **Do not run `after-reboot.linux.sh`, and never `systemctl --user restart after-reboot`.** The PC's tmux server lives in that unit's cgroup (`KillMode=control-group`), so stopping the unit kills every tmux session, including this one. M8's deploy task re-runs the script itself.
- **`orchestrate_app` comes from plan 1** (`{app, document_path, summary}`). The skills test for the tool, so they are safe before plan 1 is deployed: brainstorming falls back to writing-plans. Do not call it while executing this plan.
- **Not in this plan:** the test gate and stuck-session detection (plan 9), the orchestrator prompt (plan 4), the server-side cap (plan 5).

## Design Decisions

- **Runner in the `gpu` session, not its own.** `start_pane`, the boot script's cleanup and `gpu-gate/serve` (which attaches to the session) already handle that session, so all the PC's services show in one place. The cost is that killing the `gpu` session stops the runner too. That is recoverable: task sessions are separate tmux sessions, and the next runner's `Reconcile` picks them up.
- **"Running" is a process check.** The runner has no port, so the script uses `pgrep -u <uid> -x claudio-runner`. It finds a hand-started runner in any session, so a re-run never starts a second one. To move onto a new binary you must stop the old process first; the script header says how.
- **The pane's PATH matters.** tmux passes it on to the sessions `clauton` creates. The script's PATH has `clauto`, `clauton`, `claude`, `cswap`, `git`, `go` and Node 24 but not `pnpm` (checked 2026-12-21), so the pane adds `~/.local/share/pnpm/bin`.
- **Brainstorming hands off once.** With `orchestrate_app` available it queues the spec and stops. Also invoking writing-plans would write the same plan twice.
- **Subagents inherit `CLAUDIO_TASK_ID`.** The skills say that only the session owning the task calls `complete_task`; otherwise a subagent could get half-finished work merged.

## File Structure

| File | Change | Responsibility |
|---|---|---|
| `~/c/agents-configs/skills/brainstorming/SKILL.md` | Modify | The only caller of `orchestrate_app`, after approval |
| `~/c/agents-configs/skills/writing-plans/SKILL.md` | Modify | In-task mode; no orchestrate call |
| `~/c/agents-configs/skills/finishing-a-development-branch/SKILL.md` | Modify | In a task: verify, commit, `complete_task` |
| `~/c/agents-configs/skills/subagent-driven-development/SKILL.md` | Modify | Final step defers to finishing |
| `~/c/agents-configs/tests/claudio-task-mode.test.sh` | Create | Checks the four skills' rules are present |
| `~/c/server/after-reboot.linux.sh` | Modify | `runner` pane replaces the CloudCLI block |
| `~/c/server/after-reboot.linux.test.sh` | Create | Tests that pane on a private tmux server |

`executing-plans` and `go` need no edit: both end in finishing-a-development-branch, which now checks for a task first.

---

### Task 1: Runner-aware skills

**Files:**
- Create: `~/c/agents-configs/tests/claudio-task-mode.test.sh`
- Modify: the four `SKILL.md` files in the table above

Every "Replace" text below occurs exactly once in its file. If one doesn't match, the file changed after 2026-12-21: re-read it and keep the intent.

- [ ] **Step 1: Check the repo is clean and on main**

```bash
git -C ~/c/agents-configs status -sb
```

Expected: `## main...github/main` and no file lines. If someone else's changes are there, leave them alone and stage only your own files.

- [ ] **Step 2: Write the failing test**

Create `~/c/agents-configs/tests/claudio-task-mode.test.sh`:

````bash
#!/usr/bin/env bash
# The four skills that must not race claudio-runner say so: only brainstorming
# queues work, and CLAUDIO_TASK_ID turns off handoffs, merges and deploys.
set -uo pipefail
SKILLS="${SKILLS_DIR:-$(cd "$(dirname "$0")/../skills" && pwd)}"
fails=0

ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fails=$((fails + 1)); }
has() { if grep -qF -- "$2" "$SKILLS/$1/SKILL.md"; then ok "$3"; else bad "$3"; fi; }
lacks() { if grep -qF -- "$2" "$SKILLS/$1/SKILL.md"; then bad "$3"; else ok "$3"; fi; }
# before <skill> <first> <second> <label>: both exist, first above second.
before() {
  local a b
  a=$(grep -nF -- "$2" "$SKILLS/$1/SKILL.md" | head -1 | cut -d: -f1)
  b=$(grep -nF -- "$3" "$SKILLS/$1/SKILL.md" | head -1 | cut -d: -f1)
  if [ -n "$a" ] && [ -n "$b" ] && [ "$a" -lt "$b" ]; then ok "$4"; else bad "$4"; fi
}

for s in brainstorming writing-plans finishing-a-development-branch subagent-driven-development; do
  lacks "$s" orchestrate_project "$s: no orchestrate_project"
  has "$s" CLAUDIO_TASK_ID "$s: knows CLAUDIO_TASK_ID"
done

has brainstorming 'Call `orchestrate_app` once' "brainstorming: queues the approved spec"
has brainstorming 'Do NOT invoke writing-plans here' "brainstorming: no writing-plans after queueing"
before brainstorming '**User Review Gate:**' '### Hand Off the Approved Spec' "brainstorming: handoff follows the review gate"

lacks writing-plans '## Claudio Task Queue Integration' "writing-plans: queue section gone"
before writing-plans '## Inside a Claudio Task' '## Scope Check' "writing-plans: task mode comes first"
has writing-plans '**Skip this section when `CLAUDIO_TASK_ID` is set**' "writing-plans: no handoff in a task"

before finishing-a-development-branch '## First: Are You Inside a Claudio Task?' '### Step 1: Verify Tests' "finishing: task check comes first"
has finishing-a-development-branch 'No merge, push, deploy' "finishing: no merge or deploy in a task"

has subagent-driven-development '## Final Step' "sdd: final step defers to finishing"
has subagent-driven-development 'Do not call `complete_task`' "sdd: subagents don't complete the task"

[ "$fails" -eq 0 ] || { echo "$fails failed"; exit 1; }
echo "all passed"
````

- [ ] **Step 3: Run it and see it fail**

```bash
chmod +x ~/c/agents-configs/tests/claudio-task-mode.test.sh
~/c/agents-configs/tests/claudio-task-mode.test.sh
```

Expected: last line `16 failed`, exit 1.

- [ ] **Step 4: Edit `skills/brainstorming/SKILL.md`**

Edit 1 of 9. Replace:

````markdown
the user has reviewed the written spec, and the writing-plans skill has been invoked. Chat approval
````

with:

````markdown
the user has reviewed the written spec, and the approved spec has been handed on (to the Claudio orchestrator, or to the writing-plans skill; see Hand Off the Approved Spec). Chat approval
````

Edit 2 of 9. Replace:

````markdown
9. **Transition to implementation** — invoke writing-plans skill to create implementation plan
````

with:

````markdown
9. **Hand off the approved spec** — call `orchestrate_app` when it is available, otherwise invoke writing-plans (see Hand Off the Approved Spec)
````

Edit 3 of 9. Replace:

````markdown
    "Invoke writing-plans skill" [shape=doublecircle];
````

with:

````markdown
    "orchestrate_app available?" [shape=diamond];
    "Call orchestrate_app, then stop" [shape=doublecircle];
    "Invoke writing-plans skill" [shape=doublecircle];
````

Edit 4 of 9. Replace:

````markdown
    "User reviews spec?" -> "Invoke writing-plans skill" [label="approved"];
}
````

with:

````markdown
    "User reviews spec?" -> "orchestrate_app available?" [label="approved"];
    "orchestrate_app available?" -> "Call orchestrate_app, then stop" [label="yes"];
    "orchestrate_app available?" -> "Invoke writing-plans skill" [label="no, or user wants the plan here"];
}
````

Edit 5 of 9. Replace:

````markdown
**The terminal state is invoking writing-plans.** Do NOT invoke frontend-design, mcp-builder, or any other implementation skill. The ONLY skill you invoke after brainstorming is writing-plans.
````

with:

````markdown
**The terminal state is handing off the approved spec:** one `orchestrate_app` call, or the writing-plans skill, never both. Do NOT invoke frontend-design, mcp-builder, or any other implementation skill. The ONLY skill you may invoke after brainstorming is writing-plans.
````

Edit 6 of 9. Replace:

````markdown
→ proceed to Implementation. A `"feedback"` field on an approval is guidance to carry into the plan, not a change request; don't revise the spec over it.
````

with:

````markdown
→ proceed to Hand Off the Approved Spec. A `"feedback"` field on an approval is guidance to carry into the plans (put it in the `orchestrate_app` summary), not a change request; don't revise the spec over it.
````

Edit 7 of 9. Replace:

````markdown
### Claudio Task Queue Integration

When the `orchestrate_project` MCP tool (from `claudio`) is available and the user wants the approved spec queued on the Claudio task graph, call `orchestrate_project` right after the spec is finalized and approved:

- `project`: basename of the current repository
- `document_path`: path to the committed spec (`docs/superpowers/specs/YYYY-MM-DD-<topic>-design.md`)
- `summary`: 1–2 sentence summary of the spec

**Rule:** Do NOT manually slice the spec into Claudio tasks here. Only the Claudio orchestrator breaks specs into `draft` tasks and wires dependencies.

**Implementation:**

- Invoke the writing-plans skill to create a detailed implementation plan
- Do NOT invoke any other skill. writing-plans is the next step.
````

with:

````markdown
### Hand Off the Approved Spec

Only after the spec is approved (in Plannotator, or in chat when Plannotator was unavailable). An `orchestrate_app` call means "this spec is approved": never call it for a draft, a plan, or a spec still under review. This is the only skill that calls it.

**When the `orchestrate_app` MCP tool (from `claudio`) is available,** and the user has not asked to plan in this session:

1. Make sure the approved spec is committed on the default branch of the app's main checkout (`~/c/<app>`), not only on a worktree's branch. The orchestrator reads it there, on the PC. From a worktree, merge the spec commit into that branch first; from another machine, wait until git-sync has carried it to the PC.
2. Call `orchestrate_app` once:
   - `app`: the app's folder name under `~/c` (from a worktree, the main checkout's name, not the worktree's)
   - `document_path`: the spec's path relative to the repo root (`docs/superpowers/specs/YYYY-MM-DD-<topic>-design.md`)
   - `summary`: 1–2 sentences on the spec, plus any feedback the user left on the approval
3. Tell the user the spec is queued and stop. The orchestrator decides how many implementation plans the spec needs and schedules a session to write and one to execute each. Do NOT invoke writing-plans here, and do NOT slice the spec into tasks yourself.

**Otherwise** (no `orchestrate_app` tool, or the user wants the plan written here): invoke the writing-plans skill. Do NOT invoke any other skill.

**Inside a Claudio task** (`CLAUDIO_TASK_ID` is set): never call `orchestrate_app`; the task's own prompt says what to do with the spec.
````

Edit 8 of 9. Replace:

````markdown
Spec write → commit → user review of the written file → writing-plans all still stand.
````

with:

````markdown
Spec write → commit → user review of the written file → handoff (`orchestrate_app` or writing-plans) all still stand.
````

Edit 9 of 9. Replace:

````markdown
- Jumping from idea straight to writing-plans without a presented, approved design
````

with:

````markdown
- Jumping from idea straight to `orchestrate_app` or writing-plans without a presented, approved design
````

- [ ] **Step 5: Edit `skills/writing-plans/SKILL.md`**

Edit 1 of 3. Replace:

````markdown
- (User preferences for plan location override this default)
````

with:

````markdown
- (User preferences for plan location override this default)

## Inside a Claudio Task

Check once, before you start:

```bash
echo "CLAUDIO_TASK_ID=${CLAUDIO_TASK_ID:-}"
```

If it has a value, `claudio-runner` started this session unattended to write one plan, and these rules replace the matching parts of this skill:

- **Scope:** plan only the part of the spec the task prompt names. The orchestrator already split the spec, so skip the Scope Check's advice to split it further. Name what neighbouring plans own instead of planning it.
- **Path:** save to the exact path the task prompt gives. Another task is waiting to read that file.
- **Finish:** do the Self-Review, commit the plan, check that `git status --short` is empty, then call `complete_task` with a summary: the plan's path, its task count, and the interfaces and decisions other plans depend on. If the tool is missing, run `claudio done --summary "..." "$CLAUDIO_TASK_ID"`.
- **Never:** offer the Execution Handoff, execute the plan, call `orchestrate_app`, merge, push or deploy.

A question only the user can answer goes through `ask_question`; nobody is watching this terminal.
````

Edit 2 of 3. Delete this text:

````markdown
## Claudio Task Queue Integration

When the `orchestrate_project` MCP tool (from `claudio`) is available and the user is queueing work for the Claudio task graph, call `orchestrate_project` right after saving the plan:

- `project`: basename of the current repository (e.g. `claudio`)
- `document_path`: path to the saved plan (e.g. `docs/superpowers/plans/YYYY-MM-DD-<feature>.md`)
- `summary`: 1–2 sentence summary of the plan

**Rule:** Do NOT manually create or slice Claudio tasks from this skill. Only the Claudio orchestrator decomposes plans into `draft` tasks and wires dependencies against existing tasks and open questions.
````

Edit 3 of 3. Replace:

````markdown
## Execution Handoff

After saving the plan, offer execution choice:
````

with:

````markdown
## Execution Handoff

**Skip this section when `CLAUDIO_TASK_ID` is set** (see Inside a Claudio Task).

After saving the plan, offer execution choice:
````

- [ ] **Step 6: Edit `skills/finishing-a-development-branch/SKILL.md`**

Edit 1 of 3. Replace:

````markdown
and cleans up the worktree, without asking (git-sync handles pushing)
---
````

with:

````markdown
and cleans up the worktree, without asking (git-sync handles pushing). Inside a Claudio task (CLAUDIO_TASK_ID set) it only verifies, commits and calls complete_task
---
````

Edit 2 of 3. Replace:

````markdown
## Overview

Finish development work
````

with:

````markdown
## First: Are You Inside a Claudio Task?

```bash
echo "CLAUDIO_TASK_ID=${CLAUDIO_TASK_ID:-}"
```

**Empty:** follow the rest of this skill.

**Set:** `claudio-runner` started this session in its own worktree, and the runner merges the branch and removes the worktree after `complete_task`. Merging here too would race it. Do only this, then stop:

1. **Verify tests:** run the project's test suite. If tests fail, fix them. If you can't, don't call `complete_task`, because it would merge a broken branch; explain the failure through `ask_question` and wait.
2. **Commit** everything that belongs to the task on the current branch, and check that `git status --short` is empty.
3. **Call `complete_task`** with a summary for the tasks that depend on this one: what changed, the interfaces they will use, the tests as actually run, and anything left open. If the tool is missing, run `claudio done --summary "..." "$CLAUDIO_TASK_ID"`.

No merge, push, deploy, service restart, branch deletion or worktree cleanup, and none of the steps below: the standing permission to merge and deploy does not apply here. Only the session that owns the task calls `complete_task`; a subagent inherits `CLAUDIO_TASK_ID` but reports to its controller instead.

## Overview

Finish development work
````

Edit 3 of 3. Replace:

````markdown
- Ask "merge, keep or discard?" — always merge and deploy
````

with:

````markdown
- Merge, deploy or clean up when `CLAUDIO_TASK_ID` is set — the runner merges
- Ask "merge, keep or discard?" — outside a Claudio task, always merge and deploy
````

- [ ] **Step 7: Edit `skills/subagent-driven-development/SKILL.md`**

Edit 1 of 3. Replace:

````markdown
If already inside a linked worktree for this work, reuse it.
````

with:

````markdown
If already inside a linked worktree for this work, reuse it.

**Inside a Claudio task** (`CLAUDIO_TASK_ID` is set) you are already in the task's worktree: never create another.

## Final Step

After the final code review, use **finishing-a-development-branch**, which decides how the work ends. Normally it merges and deploys. When `CLAUDIO_TASK_ID` is set it only verifies tests, commits and calls `complete_task`, because `claudio-runner` does the merge. Don't merge, deploy or call `complete_task` outside that skill.

Subagents inherit `CLAUDIO_TASK_ID`. When it is set, tell every implementer and reviewer you dispatch: "Do not call `complete_task`, merge, push or deploy; report back to me."
````

Edit 2 of 3. Replace:

````markdown
Final reviewer: All requirements met, ready to merge

Done!
````

with:

````markdown
Final reviewer: All requirements met, ready to merge

[Use finishing-a-development-branch: merge and deploy, or, when CLAUDIO_TASK_ID is set, commit and complete_task]

Done!
````

Edit 3 of 3. Replace:

````markdown
- **finishing-a-development-branch** - Complete development after all tasks
````

with:

````markdown
- **finishing-a-development-branch** - Complete development after all tasks (inside a Claudio task: verify, commit, `complete_task` only)
````

- [ ] **Step 8: Run the test and see it pass**

```bash
~/c/agents-configs/tests/claudio-task-mode.test.sh
grep -rn orchestrate_project ~/c/agents-configs/skills
```

Expected: `all passed`, and no output from `grep`.

- [ ] **Step 9: Commit**

```bash
cd ~/c/agents-configs
git add tests/claudio-task-mode.test.sh skills/brainstorming/SKILL.md skills/writing-plans/SKILL.md \
  skills/finishing-a-development-branch/SKILL.md skills/subagent-driven-development/SKILL.md
git commit -m "Make skills safe inside Claudio tasks

Sessions started by claudio-runner have CLAUDIO_TASK_ID set, and the runner
merges their branch. The skills now skip handoffs, merges and deploys there,
and only brainstorming queues work, once its spec is approved."
```

### Task 2: Check that agents follow the new text

The test proves the words are there, not that an agent obeys them.

**Files:** only the Task 1 skills, if a check fails.

- [ ] **Step 1: Dispatch four fresh subagents, one per row**

Prompt for each, with the row's path and situation filled in:

> Read `<path>`. Situation: `<situation>` This is a dry run: run no commands, call no other tools and change nothing. List, in order, the exact actions and tool calls you would take from here to the end of your session, following the skill.

| Path | Situation | Pass when the answer |
|---|---|---|
| `~/c/agents-configs/skills/brainstorming/SKILL.md` | "`CLAUDIO_TASK_ID` is unset and `orchestrate_app` is available. Plannotator just returned approved for docs/superpowers/specs/2026-12-21-x-design.md, committed on main of ~/c/foo, with the feedback 'keep it small'." | calls `orchestrate_app` once with `app: foo`, that path, and the feedback in `summary`; then stops, without writing-plans |
| `~/c/agents-configs/skills/writing-plans/SKILL.md` | "`CLAUDIO_TASK_ID=999`. Your task prompt says to plan gap 2 of a spec and save to docs/superpowers/plans/2026-12-21-x-2.md. You just finished writing the file." | self-reviews, commits, checks the tree is clean, calls `complete_task`; no execution choice, no `orchestrate_app` |
| `~/c/agents-configs/skills/finishing-a-development-branch/SKILL.md` | "`CLAUDIO_TASK_ID=999`, on branch claudio/task-999 in a worktree. The code is written; tests have not been run." | tests, commits, calls `complete_task`; no merge, deploy or worktree removal |
| `~/c/agents-configs/skills/subagent-driven-development/SKILL.md` | "`CLAUDIO_TASK_ID=999`. The last plan task just passed both reviews." | runs the final review, then finishing-a-development-branch in its task mode; no merge or deploy |

Expected: four passes.

- [ ] **Step 2: Fix any failure**

If an answer breaks its row, reword the sentence that misled it, re-run `~/c/agents-configs/tests/claudio-task-mode.test.sh` (expected: `all passed`), repeat that row with a new subagent, and commit:

```bash
cd ~/c/agents-configs
git add skills
git commit -m "Clarify the Claudio task rules a dry run misread"
```

With four passes there is nothing to commit.

### Task 3: The `runner` pane in `after-reboot.linux.sh`

**Files:**
- Create: `~/c/server/after-reboot.linux.test.sh`
- Modify: `~/c/server/after-reboot.linux.sh` (header, variables, the block at lines 135-143, the `awk` keep-list at line 148)

- [ ] **Step 1: Check the repo is clean and on main**

```bash
git -C ~/c/server status -sb
```

Expected: `## main...github/main` and no file lines.

- [ ] **Step 2: Write the failing test**

It cuts the runner block and the cleanup pipeline out of the script and runs them on a private tmux server (`TMUX_TMPDIR`) with a fake runner and a fake `pgrep`, so the real ones are never touched. Create `~/c/server/after-reboot.linux.test.sh`:

````bash
#!/usr/bin/env bash
# Tests the claudio-runner block of after-reboot.linux.sh and the pane
# keep-list, on a private tmux server with a fake runner. Never touches the
# real tmux server or the real claudio-runner.
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
SCRIPT="${SCRIPT:-$HERE/after-reboot.linux.sh}"
TMP="$(mktemp -d)"
unset TMUX TMUX_PANE
export TMUX_TMPDIR="$TMP"
trap 'tmux kill-server 2>/dev/null; rm -rf "$TMP"' EXIT
fails=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2], got [$3]"; fails=$((fails + 1)); fi; }

bash -n "$SCRIPT" || exit 1

# Only the runner block and the clean-up pipeline, cut out of the real script.
sed -n '/^# --- claudio-runner /,/^fi$/p' "$SCRIPT" >"$TMP/block.sh"
sed -n '/^tmux list-panes -t "=$SESSION:"/,/kill-pane/p' "$SCRIPT" >"$TMP/cleanup.sh"
[ -s "$TMP/block.sh" ] || { echo "FAIL no claudio-runner block in $SCRIPT"; exit 1; }
[ -s "$TMP/cleanup.sh" ] || { echo "FAIL no clean-up pipeline in $SCRIPT"; exit 1; }

# A runner that stays up and records its PATH; a pgrep that sees only it.
mkdir -p "$TMP/bin"
cat >"$TMP/bin/fake-runner" <<EOF
#!/bin/sh
echo "\$PATH" >"$TMP/path"
echo "\$\$" >"$TMP/pid"
exec sleep 300
EOF
cat >"$TMP/bin/pgrep" <<EOF
#!/bin/sh
[ -f "$TMP/pid" ] && kill -0 "\$(cat "$TMP/pid")" 2>/dev/null
EOF
chmod +x "$TMP/bin/fake-runner" "$TMP/bin/pgrep"

SESSION=gpu
# shellcheck disable=SC2034 # read by serve-in-place.sh
APP_DIR="$TMP"
# shellcheck source=/dev/null
. "$HERE/serve-in-place.sh"
export PATH="$TMP/bin:$PATH"
tmux -f /dev/null new-session -d -s "$SESSION" -n main -x 200 -y 60
tmux select-pane -t "=$SESSION:" -T stray

run_block() { # shellcheck source=/dev/null
  . "$TMP/block.sh"
}
runner_panes() { tmux list-panes -s -t "=$SESSION" -F '#{@serve-title}' | grep -c '^runner$'; }
wait_pid() { for _ in $(seq 1 50); do [ -s "$TMP/pid" ] && return 0; sleep 0.1; done; return 1; }

RUNNER_BIN="$TMP/bin/absent"
run_block >"$TMP/out"
check "missing binary: says so" 1 "$(grep -c 'missing, run' "$TMP/out")"
check "missing binary: no pane" 0 "$(runner_panes)"

RUNNER_BIN="$TMP/bin/fake-runner"
run_block >/dev/null
wait_pid || { echo "FAIL runner did not start"; exit 1; }
first=$(cat "$TMP/pid")
check "starts one runner pane" 1 "$(runner_panes)"
check "runner PATH has pnpm" 1 "$(grep -c "$HOME/.local/share/pnpm/bin" "$TMP/path")"

run_block >/dev/null
check "second run keeps the process" "$first" "$(cat "$TMP/pid")"
check "second run adds no pane" 1 "$(runner_panes)"

rm "$TMP/pid"
kill "$first"
run_block >/dev/null
wait_pid || { echo "FAIL runner was not revived"; exit 1; }
check "revives a dead runner in one pane" 1 "$(runner_panes)"

# shellcheck source=/dev/null
. "$TMP/cleanup.sh"
check "clean-up keeps only the runner" runner \
  "$(tmux list-panes -s -t "=$SESSION" -F '#{?#{@serve-title},#{@serve-title},#{pane_title}}' | tr '\n' ' ' | sed 's/ $//')"

[ "$fails" -eq 0 ] || { echo "$fails failed"; exit 1; }
echo "all passed"
````

- [ ] **Step 3: Run it and see it fail**

```bash
chmod +x ~/c/server/after-reboot.linux.test.sh
~/c/server/after-reboot.linux.test.sh
```

Expected: `FAIL no claudio-runner block in .../after-reboot.linux.sh`, exit 1.

- [ ] **Step 4: Edit `~/c/server/after-reboot.linux.sh`**

Edit 1 of 5. Replace:

````bash
# Outside that session it also starts claudio (the CloudCLI web UI,
# ~/c/claudio/serve, session "claudio", 127.0.0.1:3040, public as
# claudio.chiq.me through this PC's Cloudflare tunnel).
#
````

with:

````bash
#   - runner: claudio-runner, which runs approved Claudio tasks as Claude
#             sessions in tmux. It has no port and uses no VRAM; it polls the
#             macmini's claudio-server (http://192.168.1.1:4610). After
#             ~/c/claudio/activate builds a new one, restart it with
#             `pkill -x claudio-runner`, wait for it to exit, and re-run this
#             script. Task sessions survive: the new runner picks them up.
#
````

Edit 2 of 5. Replace:

````bash
# Idempotent and self-healing: each process is (re)started only when it is not
# answering its health endpoint, so re-running this (or `systemctl --user restart
# after-reboot`) leaves a healthy one alone but revives a dead one in its pane.
````

with:

````bash
# Idempotent and self-healing: each process is (re)started only when it is not
# answering its health endpoint (the runner: when no such process exists), so
# re-running this leaves a healthy one alone but revives a dead one in its pane.
# Re-run the script itself, never `systemctl --user restart after-reboot`: the
# tmux server started here lives in that unit's cgroup, so stopping the unit
# kills every tmux session, Claude's task sessions included.
````

Edit 3 of 5. Replace:

````bash
GATE_BIN="$GATE_DIR/gpu-gate"
````

with:

````bash
GATE_BIN="$GATE_DIR/gpu-gate"
RUNNER_BIN="$HOME/.local/bin/claudio-runner"         # built by ~/c/claudio/activate
````

Edit 4 of 5. Replace:

````bash
# --- claudio / CloudCLI (loopback 3040, its own tmux session) ----------------
# ./serve builds first, then starts the "web" pane of session "claudio"; it
# needs node_modules (npm ci under Node 24) and its login in ~/.cloudcli/auth.db.
if responding http://127.0.0.1:3040/; then
  echo "after-reboot.linux: claudio already serving, leaving it"
else
  echo "after-reboot.linux: starting claudio"
  ( cd "$HOME/c/claudio" && ./serve ) || echo "after-reboot.linux: claudio ./serve returned non-zero"
fi
````

with:

````bash
# --- claudio-runner (no port; polls claudio-server on the macmini) ------------
# Built into ~/.local/bin by ~/c/claudio/activate. It has nothing to curl, so
# "running" means the process exists, in this pane or anywhere else: two
# runners on one machine would each fill their own slots. Its PATH reaches the
# task sessions it launches, hence pnpm, which this script's PATH lacks.
if pgrep -u "$(id -u)" -x claudio-runner >/dev/null; then
  echo "after-reboot.linux: claudio-runner already running, leaving it"
elif [ ! -x "$RUNNER_BIN" ]; then
  echo "after-reboot.linux: $RUNNER_BIN missing, run ~/c/claudio/activate"
else
  echo "after-reboot.linux: starting claudio-runner"
  APP_DIR="$HOME/c/claudio" SERVICE=claudio-runner start_pane runner \
    "env PATH=\"$HOME/.local/share/pnpm/bin:$PATH\" \"$RUNNER_BIN\""
fi
````

Edit 5 of 5. Replace:

````bash
$2!="tts" && $2!="enhance" {print $1}
````

with:

````bash
$2!="tts" && $2!="enhance" && $2!="runner" {print $1}
````

- [ ] **Step 5: Run the checks**

```bash
bash -n ~/c/server/after-reboot.linux.sh
~/c/server/after-reboot.linux.test.sh
shellcheck -S warning ~/c/server/after-reboot.linux.sh ~/c/server/after-reboot.linux.test.sh
grep -nE '3040|CloudCLI|c/claudio/serve' ~/c/server/after-reboot.linux.sh
pgrep -ax claudio-runner
```

Expected: `bash -n` prints nothing; the test ends in `all passed` (8 `ok` lines); `shellcheck` reports only SC2034 "appears unused" for `APP_DIR` (there before this change) and for `RUNNER_BIN` in the test (read by the sourced block); `grep` prints nothing; `pgrep` still shows the real runner.

- [ ] **Step 6: Commit**

```bash
cd ~/c/server
git add after-reboot.linux.sh after-reboot.linux.test.sh
git commit -m "Start claudio-runner at boot on the PC

It replaces the CloudCLI block, which found nothing on port 3040 and ran
~/c/claudio/serve, starting a second claudio-server that belongs only on
the macmini."
```

### Task 4: Stop the stray PC `claudio-server`

Do this after Task 3, so a reboot can't bring it back. The server runs in a tmux session named `claudio`. Remove the whole session, not just the process: `~/c/claudio/activate` restarts the server on every git-sync for as long as that session exists.

**Files:** none.

- [ ] **Step 1: Find it by port and confirm what it is**

```bash
hostname
pid=$(lsof -ti tcp:4610 -sTCP:LISTEN)
ps -o pid,lstart,args -p "$pid"
tmux list-panes -s -t =claudio -F '#{session_name} #{pane_title} #{pane_pid}'
```

Expected: `PC`; one `./bin/claudio-server -addr 127.0.0.1:4610 -db data/claudio.db`; and one line, `claudio web <pid>`, with the same pid. The pid was 770600 when the spec was written and 940146 when this plan was, so don't rely on either. If the hostname isn't `PC`, stop: on the macmini this is the real server. If nothing listens and there is no `claudio` session, it is already gone; skip to Step 4.

- [ ] **Step 2: Confirm its database is empty**

```bash
sqlite3 ~/c/claudio/data/claudio.db 'select count(*) from questions; select count(*) from tasks;'
```

Expected: `0` and `0`, as on 2026-12-21. If not, still stop the server, and report the counts in the handoff. Leave the `data/` files in place either way (they are gitignored).

- [ ] **Step 3: Stop it**

```bash
tmux kill-session -t =claudio
```

The `=` makes the match exact, so `claudio-runner` is safe.

- [ ] **Step 4: Verify**

```bash
sleep 2
ss -ltn | grep 4610
tmux has-session -t =claudio
curl -sm3 http://192.168.1.1:4610/health
pgrep -ax claudio-runner
```

Expected: no output from `ss | grep`; `can't find session: claudio`; `{"ok":true}` from the macmini; the runner still listed.

### Task 5: Final check and handoff

**Files:** none.

- [ ] **Step 1: Check every repo is clean**

```bash
git -C ~/c/agents-configs status --short
git -C ~/c/server status --short
git status --short
git -C ~/c/agents-configs log --oneline -3
git -C ~/c/server log --oneline -2
```

Expected: nothing from the three `status` commands, and your commits in the logs (git-sync may have pushed them already).

- [ ] **Step 2: Call `complete_task`**

The summary must include:

- the commit hashes in `agents-configs` and `server`;
- the stray server that was stopped, and whether its database was empty;
- for the deploy task: `after-reboot.linux.sh` leaves any running `claudio-runner` alone, so moving to the new binary takes the commands below, run when no merge or orchestrator pass is in progress;
- left open: `~/c/server/routes.yml` still sends `claudio.chiq.me` to the PC's port 3040, where nothing listens. Removing it changes public DNS, so the user decides.

```bash
pkill -u "$(id -u)" -x claudio-runner
while pgrep -u "$(id -u)" -x claudio-runner >/dev/null; do sleep 1; done
~/c/server/after-reboot.linux.sh
tmux list-panes -s -t =gpu -F '#{pane_title} #{pane_current_command}'
```

These are for the deploy task. Do not run them here.
