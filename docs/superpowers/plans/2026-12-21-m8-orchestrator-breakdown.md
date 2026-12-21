# M8 orchestrator breakdown (dry run by a subagent acting as the orchestrator)

Spec: `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`. Graph: `2026-12-21-m8-orchestrator-breakdown.json` (10 plans, 21 tasks, 38 edges).

A) Summary

I'd split this spec into 10 plans: 20 plan and execute tasks plus one deploy task. One plan can't hold it. The project to app rename alone touches about 24 Go files (around 5,300 lines) and 13 Swift files (around 3,700 lines). `internal/store/tasks.go` (657 lines) is edited by gaps 1, 3, 5 and 6, so I split by file ownership and run tasks on the same functions one after another, so merges don't conflict.

**Waves**
- **W1:** plan-1, plan-10.
- **W2:** exec-1 (the Go rename, which every later Go plan builds on) and plan-2.
- **W3:** plan-3, plan-9, exec-2 and exec-10.
- **W4:** exec-3, exec-9, plan-4, plan-5 and plan-7.
- **W5:** exec-4, exec-5, exec-7, plan-6 and plan-8.
- **W6:** exec-6 and exec-8.
- **W7:** deploy.

**Critical path:** plan-1, exec-1, plan-3, exec-3, exec-5, exec-6, deploy. exec-8 also waits on exec-5.

**Problems with the spec's build order**
1. Gap 2 (the runner on the PC) is listed second, but nothing runs until a runner is up. The user has to start `claudio-runner` by hand in a tmux pane on the PC and stop the stray PC server (pid 770600) before approving any task. Task 10 only makes this permanent.
2. Gap 4 is listed fifth, but every execute task uses subagent-driven-development. That skill ends in finishing-a-development-branch, which merges into main itself and races the runner. Every prompt below forbids that, and exec-10 lands the skill guards early.
3. Every merge restarts the macmini server (git-sync, then `./activate`), while the old runner binary and the shipped iOS app keep calling it. Every task must keep the old names working until deploy: the `/api/projects/*` routes, the JSON `project` field, `orchestrate_project` and `can_run`.

**Other risks**
- **Plans written ahead of the code:** plans 4 to 8 are written from earlier plans' designs, before that code merges. Each executor has to reconcile with main as merged.
- **Edits outside the worktree:** exec-10 changes `~/c/agents-configs` and `~/c/server`, not the claudio worktree.
- **The live database migration:** exec-1 renames a column in the macmini's live database, so it has to work on a copy of today's database.

B)
(JSON in the sibling .json file)

**Bootstrapping notes**
- **Today's runner and server:** every task is a plain prompt task. Today's runner drops kind and placement, and today's server ignores them too.
- **Start the runner first:** the user has to start `claudio-runner` by hand on the PC before approving anything.
- **This project's merges aren't gated:** the runner changes (plans 5 and 9) only take effect when the deploy task restarts the runner. Their tests are their only check while the project runs.

### Critical Files for Implementation
- /home/grillermo/c/claudio/internal/store/tasks.go
- /home/grillermo/c/claudio/internal/model/model.go
- /home/grillermo/c/claudio/internal/api/runner.go
- /home/grillermo/c/claudio/internal/runner/orchestrator.go
- /home/grillermo/c/claudio/internal/runner/runner.go

## Assumption added by the user (2026-12-21)

Nobody uses the iOS app while M8 is built, so it may break temporarily. Only the old PC claudio-runner (running until the deploy task) and claudio-proxy in open sessions need the legacy `/api/projects/*` routes, the `project` JSON field and `orchestrate_project`. Plans 1, 2 and 3 and the deploy task were updated accordingly: no Swift decoding fallback.
