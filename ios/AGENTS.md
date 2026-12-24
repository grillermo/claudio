# iOS app rules

The app is a renderer for task state. The server's state machine decides what a user may do.

- Anything that decides what the user may do (which buttons exist, whether text is editable,
  whether a task needs approval, which section a task is grouped in) comes from the server's
  `actions`, `holdable`, `needs_approval` and `display_status`.
- One rule is mirrored in the app: `TaskDisplay.isAwaitingOrchestrator` is the server's
  `model.Task.Unplaced`. It decides the "Not placed yet" tag, the hold while the details are open
  and the app dropdown there; the server still refuses a move it does not allow.
- The app may compare `status` only to choose an icon, a colour or pill text.
- Every status change is `InboxStore.fire(_:on:holder:)` (hold and release:
  `fireHold(_:_:app:holder:)`). Do not add a PATCH with `status`, and
  do not add a client-side table of statuses and buttons.
- On a 409 the server's `error` is shown and the task from its body is rendered. No retry, no
  optimistic change.
