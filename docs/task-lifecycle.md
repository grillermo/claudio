# Task lifecycle

The only transition table is `internal/lifecycle/machine.go`. This page shows it; a test
(`internal/lifecycle/diagram_test.go`) fails when the two differ. Design:
`docs/superpowers/specs/2026-12-23-task-state-machine-design.md`.

Every edge label is a trigger. `hold` on `on_hold` only moves the lease (no history row).
`approve` and `move_to_draft` from `on_hold` are guarded on `prev_status`. Nothing leaves `done`
or `cancelled`.

```mermaid
stateDiagram-v2
    [*] --> draft
    [*] --> queued
    draft --> queued: approve
    on_hold --> queued: approve
    queued --> draft: move_to_draft
    on_hold --> draft: move_to_draft
    draft --> cancelled: cancel
    queued --> cancelled: cancel
    on_hold --> cancelled: cancel
    running --> cancelled: cancel
    draft --> on_hold: hold
    queued --> on_hold: hold
    on_hold --> on_hold: hold
    on_hold --> draft: release
    on_hold --> queued: release
    queued --> running: claim
    queued --> needs_review: launch_failed
    running --> completing: complete
    needs_review --> completing: retry_merge
    completing --> done: merged
    completing --> needs_review: merge_failed
    running --> needs_review: session_lost
    needs_review --> done: resolve
    done --> [*]
    cancelled --> [*]
```

## Buttons by status (user-facing triggers, in this order)

`approve`, `move_to_draft`, `complete`, `retry_merge`, `resolve`, `cancel`.

| Status | Buttons |
|---|---|
| `draft`, `on_hold` (prev `draft`) | Approve · Cancel |
| `queued`, `on_hold` (prev `queued`) | Move to draft · Cancel |
| `running` | Complete · Cancel |
| `needs_review` | Retry merge · Resolve |
| `completing`, `done`, `cancelled` | none |
