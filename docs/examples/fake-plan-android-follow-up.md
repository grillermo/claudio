# Claudio for Android: Follow-up Task Screen (Fake Plan)

> **This is a fake plan for demo purposes only.** Do not implement it and do not build an Android
> app. It exists so you can try image reviews on your devices: tap any mockup to open the
> full-screen viewer, pinch or tap to zoom, swipe or step through options, comment on an image, or
> pick an option below.

## Goal

When a task finishes in Claudio for Android, the user should be able to queue a follow-up task from
the completed task's detail screen without re-typing context, choosing a repository, or switching
tabs. All examples below use invented data from a fictional `sprout-notes` app (`Task #412`).

## Where it starts

From a completed task, tapping the **Follow up** floating action button opens the follow-up flow
with `#412` pre-attached as the parent task.

![Completed Task #412 detail screen on Android with the Follow up button](images/fake-plan-android-follow-up/task-detail.png)

## Screen layout options

Every mockup below shows the exact same follow-up draft for `sprout-notes` `#412` so only the
Android layout differs.

```radio
Which layout should the Android follow-up screen use?
- **A. Bottom sheet** (recommended)
  Slides up over the completed task so `#412` stays visible above the scrim. Keeps dictation,
  attachments, compact option chips, and **Queue follow-up** within thumb reach for quick edits.
  ![A: Material 3 modal bottom sheet over Task #412](images/fake-plan-android-follow-up/a-bottom-sheet.png)
- **B. Full-screen composer**
  Opens a dedicated Material 3 screen with a collapsible parent card, a taller prompt box, and
  explicit settings rows for branch, model, priority, and plan-first review.
  ![B: Full-screen Android composer with stacked settings rows](images/fake-plan-android-follow-up/b-full-screen.png)
- **C. Chat-style thread reply**
  Turns the task detail screen into a conversation thread with `#412` above, quick-reply chips, and
  a docked composer bar at the bottom.
  ![C: Chat-style thread with docked follow-up composer](images/fake-plan-android-follow-up/c-thread-reply.png)
```

## Composer details

```checkbox
Which quick controls should sit directly in the composer toolbar?
- Voice dictation button (hold or tap to transcribe)
- Image / screenshot attachment picker
- `@file` autocomplete shortcut
- "Ask for plan review first" toggle
```

## Fake implementation outline (for demo only)

If this were a real plan, the work would split into three small pieces:

1. **Follow-up composer state** — `FollowUpViewModel` pre-populated with the parent task ID,
   default model, and draft text persisted across rotation.
2. **UI screen** — Jetpack Compose implementation of the chosen layout (`A`, `B`, or `C`) wired to
   the existing `POST /api/tasks` endpoint with `parent_task_id`.
3. **Queue feedback** — dismiss the composer on submit, show a snackbar with a link to the newly
   queued task, and refresh the parent task's follow-up list.
