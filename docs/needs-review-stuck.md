# Why task #89 (daisolar) is stuck in needs_review

Investigated 2026-12-22 by task #92.

## The task

- App `daisolar`, task #89 "Write spec: native Capsule inbox iOS app via API", project #21.
- Runner machine: PC. Worktree `~/c/daisolar/.worktrees/task-89`, branch `claudio/task-89`,
  tmux session `claude-task-89-claudio-task-89` (still alive).
- The agent finished: the spec is committed (`04401b1`,
  `docs/superpowers/specs/2026-12-22-capsule-ios-native-design.md`) and it called
  `complete_task` with a summary and ten open questions.
- Task error: `main repo has uncommitted changes: M bot`.

## Cause

Not the reaper, not the `.claudio/check` gate, not a conflict or a launch failure. The merge
step refused to start:

1. `complete_task` moved the task to `completing`; the runner ran `MergeAndCleanup`
   (`internal/runner/git.go`).
2. `checkoutCleanMain` ran `git status --porcelain` in `~/c/daisolar` and got ` M bot`.
3. `bot/` in daisolar is a nested repo tracked as a gitlink (no `.gitmodules` entry). Its own
   `main` is at `41f5ddb` ("Script to export every Kapso conversation…", committed 2026-12-21),
   while daisolar's `main` still records `953c8dc`. git reports that as "modified: bot (new
   commits)", even though nothing is uncommitted inside either repo.
4. The runner treated it as uncommitted work in main, so the task went `completing → needs_review`
   (the "merge failed" push). The branch was never merged.

So the spec has been written and is sitting on `claudio/task-89`, but it never reached main, and
the next task (#90 "Integrate, deploy and notify") stays queued behind it.

## Fix in this repo (task #92)

A moved-on nested repo is the user's work in a different repo, not dirty state in main. It
should not block every merge into that app. `checkoutCleanMain` now runs
`git status --porcelain --ignore-submodules=all`, and the merge runs with
`-c submodule.recurse=false` so it can only update the recorded pointer, never the nested
checkout. Real uncommitted files in main still block the merge. Tests:
`TestMergeIgnoresSubmoduleWithNewCommits`, `TestMergeRejectsDirtyMainEvenWithSubmodule`
(`internal/runner/git_test.go`).

## What the user needs to do

Task #89 was left untouched. Both fixes need the new build of claudio-server and claudio-runner
(this task does not deploy). Then retry the merge:

```bash
claudio done 89
```

Before that deploy, a bare `claudio done 89` would also erase #89's summary (the old server stores
the empty string), and #90 reads that summary. If you can't wait for the deploy, first record the
bot bump so the old runner's check passes, and retry from the task's tmux session
(`claude-task-89-claudio-task-89`, still open) by asking the agent there to call `complete_task`
again with its summary:

```bash
git -C ~/c/daisolar add bot && git -C ~/c/daisolar commit -m "Bump bot to 41f5ddb"
```

Second fix found on the way: `CompleteTask` now keeps the stored summary when given an empty one
(`internal/store/tasks.go`, test `TestRecompleteWithoutSummaryKeepsTheSummary`).

Also review the spec and answer its open questions (in the task summary) before approving.

## Why no Plannotator link

Verified from task #89's transcript: the agent invoked no skill, read
`~/c/agents-configs/reference/plannotator-spec-review.md`, wrote and committed the spec, then called
`complete_task` straight away. Its task prompt said "commit the spec … then call complete_task",
the `brainstorming` skill's Claudio-task line deferred to the task prompt ("the task's own prompt
says what to do with the spec"), and the Plannotator reference only described an interactive flow
(link printed in the terminal, nobody watching in a task). So the review step was skipped.

Fixed in `~/c/agents-configs` commit `22f85b1`: the rule, the reference (new "Inside a Claudio
task" section), `brainstorming` and `writing-plans` now require the Plannotator review before
`complete_task` whenever a spec is written, with the link sent through `ask_question` (ntfy as
fallback). An open question keeps the task `waiting_for_answer`, so the idle reaper skips it.
`orchestrate_app` is still never called from a task.

For task #89 the review was never opened; to review that spec now, open it from any session:

```bash
~/c/agents-configs/bin/plannotator-review.sh ~/c/daisolar/.worktrees/task-89/docs/superpowers/specs/2026-12-22-capsule-ios-native-design.md --gate --json
```
