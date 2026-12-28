# Inbox outline

The Inbox on iPhone and Mac becomes an outline: status, then app, then task. This is proposal C of the approved [Inbox redesign](../../proposals/2026-12-28-task-list-redesign.md) (review #49), with the answers given there. **Queued and Completed do not change.**

![Top of the Inbox](images/2026-12-28-inbox-outline/inbox.png)

![The Inbox scrolled down](images/2026-12-28-inbox-outline/inbox-scrolled.png)

These mockups replace the proposal's. They use the colon, and leave out the "Approve both" row and the session tag.

## Decisions

| Topic | Decision |
| --- | --- |
| Layout | Outline: apps open and close beside a line in the status color |
| Project and title | Colon: `Tele playback: Execute plan 6: downloads` |
| Approve project | Only in the swipe on iPhone, and in the right-click menu on the Mac |
| "On hold while you edit" | An ordinary tag, only on a held task |
| Questions and documents | In their own status groups, split by app |
| Terminal session name | **Not shown on Inbox rows** (asked for after the approval; the proposal had it as a tag) |

## Status groups

From top to bottom. Empty groups are not shown.

| Group | Holds | Color | Apps start |
| --- | --- | --- | --- |
| Needs review | Tasks that need review | red | open |
| Documents to review | Open and revising reviews | purple | open |
| Waiting for your answer | Tasks with an open question, whatever their status | orange | open |
| Other questions | Open questions with no task | orange | open |
| Running | Running tasks | indigo | closed |
| Completing | Completing tasks, today mixed into Running | teal | first open, rest closed |
| Drafts | Drafts, including those not placed yet and held ones | gray | first open, rest closed |

- A task appears in one group only. An open question wins over every other group, as today.
- "Other questions" is titled "Questions" when "Waiting for your answer" is not shown, as today.
- The heading has a colored square, the name, and the number of rows in the group, counting those in closed apps. In "Waiting for your answer" that is tasks, not questions.
- Status groups do not close, and headings scroll away with the list.
- Completing is separated by the server's `display_status`, per `ios/AGENTS.md`.

## App groups

- An app row has a chevron, the app name and its number of rows. Tapping anywhere on it opens or closes the app.
- **Order of apps:** the app with the oldest item comes first. "Oldest" uses the date or number each group already sorts by: start time for Running and Completing, oldest open question for the two question groups, and creation date for the rest.
- **Order inside an app:** as today. That is oldest first, except documents, which are newest first.
- **Drafts of one project stay together** inside their app, at the place of the project's oldest draft. They get no header.
- Items with no app name go in a group called "No app".

### What stays open

- Each app opens and closes separately in each status group. Closing `claudio` in Drafts does not close it in Needs review.
- An app you never touched follows the table above. If the first app in Drafts empties, the next one becomes first and opens.
- Once you open or close an app, your choice wins. It lasts until the app quits or the server changes, as with today's project groups, even if the group empties and comes back.

## Rows

### Tasks

One first line, then tags. No subtitle, status tag, app name or session name.

- **First line:** the project and its colon in regular gray, then the title in heavier black. It wraps to as many lines as it needs.
- **No project:** only the title.
- **Deploy tasks:** `Tele playback: Deploy`. The project name comes from the task or, failing that, from its prompt, as today. If neither has it, the row shows the task's own title.
- **No title:** `Task #1244`, as today.

Tags appear in this order, each only when it applies:

| Tag | When | Color |
| --- | --- | --- |
| `2 questions` | The task has open questions | orange |
| `Needs approval` | The server says it needs approval | orange |
| `Not placed yet` or `Being placed` | The draft waits for the orchestrator, or is being placed | gray, or purple |
| `On hold while you edit` | The task is on hold | gray |
| `Forced` | You forced it past the agent limit | orange |

A task in "Waiting for your answer" that is not running shows its real status only on its details screen.

### Documents

- **First line:** the document's title, in the same heavier black.
- **Tags:** `Version 2`, `3 comments` (when there are any), and the machine name (when known). While an agent revises it, there is also a tag with a small spinner: `Revising · task #1250`.

### Other questions

- **First line:** the whole question.
- **Tags:** the question's short header, the machine name, and an orange `session gone` when the agent's session has ended.

The machine tag keeps information these rows show today beside the app name.

### How tags look

- A small box with a thin gray outline and no fill, holding an icon and text.
- A tag that does not fit moves to the next line. A tag wider than the row wraps inside itself. Tags are never cut.
- Orange and purple text need a readable contrast (at least 4.5:1) in light and dark mode. In light mode the mockups use `#B25E00` for orange.

## Actions

- **Tap a row:** opens the same screen as today.
- **Swipe right on a draft (iPhone):** halfway approves the task, all the way approves its project. The thresholds and haptics are unchanged. The status line stays still while the row slides.
- **Swipe right on a draft (Mac):** approves the one task, as today.
- **Right-click a draft (Mac):** "Approve", and "Approve project *name*" when it has one, as today.
- **VoiceOver on iPhone:** offers both approvals as actions, as today.
- **Copy Session Name** stays in the long-press or right-click menu of tasks in Needs review, Waiting for your answer, Running and Completing. Only the visible name goes away.

The approvals are offered only when the server allows them, as today. The "Approve project" button and its project header are removed. A second project approval is still ignored while the first one runs.

## On the Mac

- The list column can be as narrow as 300 points. Text and tags wrap; nothing is cut or scrolls sideways.
- Only item rows can be selected. Arrow keys skip headings and app rows.
- **Opening an item from elsewhere** (a notification, the menu bar, the command palette) opens its app group and highlights its row. This covers tasks, questions and documents.
- **Closing a group** does not close the item you are reading.
- **If that item moves** to another group, for example from Running to Completing, it stays on screen and its new app group opens. If you then close that group, it stays closed.
- If the item leaves the Inbox altogether, the detail column behaves as today.

## Look and accessibility

- The iPhone list gets a plain white background (black in dark mode) instead of white cards on gray.
- The status line is continuous from the first app row to the last row of the group. Thin separators sit only between items of the same app, starting where their text starts.
- Item rows have no arrow at the right edge, which leaves more width for text.
- All text follows the system text size setting.
- VoiceOver reads status headings as headings. App rows read as buttons with the name, the count, and "Expanded" or "Collapsed". Task rows read the project, the title and the tags.

"Nothing next" still shows when the Inbox is empty. The number on the Tasks tab and in the Mac sidebar counts the same things as today.

## Code

### `ClaudioCore`

This holds all the rules, so the Linux tests can check them.

- **`InboxSections`** (`InboxGrouping.swift`): gains a `completing` list, split from `running`. `isEmpty` includes it. `attentionCount` keeps its result.
- **A new outline type** takes `InboxSections`, the pending reviews and a project-name lookup. It returns status groups, their app groups and their items, already ordered. It also finds the item a route points to. It matches by task, question or review id, because a task's row uses `.task` in one group and `.taskDetail` in others.
- **A new expansion type** replaces `DraftExpansion`. It stores your choices by status and app, applies the starting rules, and keeps the current reveal and selection behavior, now for every item.
- **`TaskDisplay`**: gains a function that returns the project and title separately for an Inbox row. `title(for:projectTitle:)` stays as it is, because Queued, Completed and other screens use it.
- **Tags** are chosen by a function that returns them in order, so the rules above can be tested without a screen.
- **Removed:** `DraftGrouping` and `DraftExpansion`. Their rule for keeping a project's drafts together moves to the outline type.

### `Claudio`

- **`OpenInboxList`** (`InboxView.swift`) draws the outline and stays shared by both platforms: `TasksRootView` on iPhone and `MacRootView` on the Mac.
- **It stays a `List`**, so swiping, selection and keyboard movement keep working. Headings and app rows are ordinary rows, not section headers, because a plain list pins those at the top.
- **`InboxStore`** holds the new expansion state in place of `draftExpansion`, and resets it when the server changes.
- **New Inbox rows** for tasks, documents and questions, plus an outlined tag. Tags wrap with the existing `PillFlowLayout`.
- **Removed:** `TaskGroupRow`, `RunningTaskRow`, `DraftProjectHeader`, and `DraftTaskRow`'s `showApp` option, which only the Inbox used.
- **Kept as they are:** `DraftTaskRow` (Queued), `ReviewRow` and `QuestionRow` (Completed, and questions in task details), `StatusPill`, and `TaskSessionLabel` (still used by the app graph).

Nothing changes on the server.

### Try early on both platforms

- **The continuous line.** Lists add their own row spacing and margins, most of all on the Mac. A line drawn as the row's background would also hide the Mac's selection highlight, so it belongs in the row's content.
- **Hiding the arrow** at the right edge on iPhone while rows still open their screen.

## Testing

Unit tests in `ClaudioCoreTests`:

- Group order, app order and item order, including drafts of one project staying together.
- Completing split from Running, with `attentionCount` unchanged.
- Starting state per group, your choice winning over it, and the first app changing.
- Reveal and selection for a task, a question and a document, and for a task that changes group.
- First line: with and without a project, deploy tasks, a missing title.
- Tags: each condition, their order, and that no tag holds the session name.

By hand, on an iPhone and on the Mac:

- Both swipe distances, the right-click menu and "Copy Session Name".
- Long titles and tags in a 300-point Mac column, and at the largest text sizes.
- Light and dark mode, and VoiceOver.
- Opening items from a notification and from the command palette on the Mac.
- Queued and Completed look the same as before.

The Inbox description in `README.md`, its screenshot and the smoke list in `ios/README.md` are updated with the change.

## Not included

- Any change to Queued, Completed, task details, the app graph or statistics.
- Closing whole status groups, or remembering open apps after the app quits.
- A visible hint for approving a project.
