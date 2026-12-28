---
created: 2026-12-28T01:01:13Z
branch: claudio/task-1181
trigger: manual
restored: true
restored_at: 2026-12-28T01:04:34Z
topic: task-checks-backend
---

# Handoff: Verification checks on task details (backend done, UI next)

## Goal
The user wants a "verification" section in the task details: a summary of the test runs, type
checks and other automatic checks run on the code. Task #1181 (project 323, "Task verification")
is the backend half; a later task builds the app UI on its API.

## Current State
- Done and committed as `a1f1972` on `claudio/task-1181`: extraction, runner, store, API and tests.
- `complete_task` was called. At the time of writing the task was `completing` and the branch was
  not in `main` yet; the runner merges it.
- Passing: `go test ./...`, `go vet ./...`, and `go test -race` on the check, merge, sweep and
  Claude tests of `internal/usage` and `internal/runner`.
- `.claudio/check` was not run by hand; the runner runs it at merge.
- Nothing is deployed. The server and the runner both need this version.
- Nothing under `ios/` was changed.

## Key Decisions
- Data comes from the session transcripts, for Claude tasks only — the user's choice; agy tasks return `[]`.
- A hidden exit status gives `unknown` unless the output shows a failure — the task's explicit rule.
- Commands are parsed with `mvdan.cc/sh/v3` — text in echoes, greps, heredocs and commit messages must not count.
- A failure marker counts only when a single check can have printed it — otherwise it blamed the wrong check.
- Labels leave out most options and all env assignments — no secrets stored, and runs that differ only in flags group together.
- Partial test runs get ` (selected tests)` — one passing test must not look like a passing suite.
- Checks are posted in parallel with the statistics, bounded by `UsageWait` — a merge is never delayed further.
- Checks are not on the `Task` struct (decision D9), and the PUT publishes no event — the app fetches when details open.

## Modified Files
- `internal/usage/checks.go`, `checks_shell.go`, `checks_tools.go`, `checks_test.go` (new), `claude.go`
- `internal/model/checks.go` (new), `runs_test.go`
- `internal/store/checks.go`, `checks_test.go` (new), `tasks.go`
- `internal/api/checks.go`, `checks_test.go` (new), `api.go`
- `internal/runner/usage.go`, `client.go`, `stats.go`, `checks_test.go` (new)
- `go.mod`, `go.sum`, `README.md`

## Failed Approaches
- Crediting a marker to one side of `&&` by looking at that side alone: an earlier `go test` build
  failure marked a later `go vet` as failed. `owns` now counts the possible printers in the whole call.
- Running tests with the default `/tmp`: it is at the user's quota on the PC ("disk quota exceeded").
- Moving `GOTMPDIR` to the home disk: the SQLite tests of `api` and `store` took over 2 minutes.
  `TMPDIR` and `GOTMPDIR` set to a folder in `/dev/shm` works (about 30 s).

## Files to Read
- `internal/model/checks.go` (JSON shape and allowed values)
- `internal/api/checks_test.go` (the exact JSON the app decodes)
- `internal/usage/checks_shell.go` and `internal/usage/checks_tools.go` (results, markers and labels)
- `internal/runner/usage.go` (`startChecksForMerge`, `postChecks`)

## Next Steps
1. Confirm that #1181 merged. If it is in `needs_review`, look for "disk quota exceeded" in the check output first.
2. Settle the open question below, ideally before the UI is built.
3. Build the app section on `GET /api/tasks/{id}/checks`: a bare array of `kind`
   (`test`, `typecheck`, `lint`, `build`), `command`, `runs`, `last_result` (`passed`, `failed`,
   `unknown`) and `last_run_at`. Show `unknown` as neutral and hide the section for `[]`.
4. Deploy the server and the runner, then check a newly merged Claude task. Tasks whose statistics
   were already collected are not backfilled.

## Open Questions
- Should clear success lines (such as Swift's `Test run with 519 tests … passed`) count as a pass?
  In a sample of a third of recent transcripts about 75% of test runs were `unknown`, because agents
  pipe the output through `tail`. Recommended: yes, for lines a tool prints only after a full pass.
- `/tmp` on the PC is full of other sessions' files. Nothing was deleted; the user should decide what can go.
