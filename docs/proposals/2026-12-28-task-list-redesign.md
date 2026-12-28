# Task list redesign: three proposals

This covers the Inbox, Queued and Completed lists, on the iPhone and the Mac. Nothing is built yet. Pick a proposal, then answer the questions further down. Each question says which answer I recommend.

**My recommendation is A, App cards.** It shows both levels of grouping at a glance and stays closest to how the app looks today. It also keeps dragging and swiping the way they work now.

## What all three proposals share

- **Grouping:** status is the outer group, app is the group inside it, and tasks sit inside the app.
- **First line:** `Project; Title`, with the project in regular gray and the title in heavier black. The line wraps instead of being cut at two lines.
- **No project:** just the title, with no semicolon and no "No project" text. See "Fix the crash when a task has no title" in the mockups.
- **No subtitle** on any task row.
- **Tags** go below the first line and are never cut. A tag that does not fit moves to the next line. A tag wider than the whole row wraps inside itself.
- **No status tag** on the row.
- **No app name on the row,** because the group header already says it. The one exception is a list without app headers, such as Completed search results. There the app name becomes the first tag.

Two details follow from putting the project first:

- **Deploy tasks** are titled "Deploy: Tele playback" today, which would read `Tele playback; Deploy: Tele playback`. They become `Tele playback; Deploy`.
- **Things now at the right edge or on their own line** become tags: the number of questions, the completion time and the terminal session name. The session name is cut in the middle today and would show in full.

## The proposals

The sample tasks are the same in all three. Each has four screens: the Inbox, the Inbox scrolled down, Queued and Completed.

### A. App cards (recommended)

- **Status:** a large heading on the gray background, with a count.
- **App:** one white card per app. Its top strip has the app name and is tinted in the status color. Tapping the strip closes or opens the card.
- **Tags:** filled capsules, like today's, slightly larger.
- **Good:** you can see where each app starts and ends without reading. Each card is a normal list section, so drag and swipe keep working.
- **Cost:** it takes the most vertical space, and headings scroll away in a long card.

![A: Inbox](images/2026-12-28-task-list-redesign/a-cards-inbox.png)

![A: Inbox, scrolled down](images/2026-12-28-task-list-redesign/a-cards-inbox-scrolled.png)

![A: Queued](images/2026-12-28-task-list-redesign/a-cards-queued.png)

![A: Completed](images/2026-12-28-task-list-redesign/a-cards-completed.png)

### B. Pinned bands

- **Status:** a solid color band across the full width.
- **App:** a large app name that stays pinned at the top while you scroll its tasks. While pinned, it also shows the status, as in the second screen. Groups do not close.
- **Tags:** colored icon and text with no background, so more fit on each line.
- **Good:** it shows the most tasks per screen, and you always know which app and status you are in.
- **Cost:** the bands are loud, and with few tasks there is more band than content. With no closing, a long app pushes everything else down. The pinned status text needs a trial on both iPhone and Mac.

![B: Inbox](images/2026-12-28-task-list-redesign/b-bands-inbox.png)

![B: Inbox, scrolled down with a pinned app header](images/2026-12-28-task-list-redesign/b-bands-inbox-scrolled.png)

![B: Queued](images/2026-12-28-task-list-redesign/b-bands-queued.png)

![B: Completed](images/2026-12-28-task-list-redesign/b-bands-completed.png)

### C. Outline

- **Status:** a heading with a colored square, and a line in that color running down beside everything in the group.
- **App:** an indented row that opens and closes. Apps with something for you to review or answer start open. Running starts closed. Everywhere else, only the first app of a group starts open.
- **Tags:** small outlined boxes.
- **Good:** it is the best overview. A long queue fits on one screen as a list of apps and counts.
- **Cost:** running tasks are hidden until you tap. The indent leaves the least width for text, so lines wrap more.

![C: Inbox](images/2026-12-28-task-list-redesign/c-outline-inbox.png)

![C: Inbox, scrolled down](images/2026-12-28-task-list-redesign/c-outline-inbox-scrolled.png)

![C: Queued](images/2026-12-28-task-list-redesign/c-outline-queued.png)

![C: Completed](images/2026-12-28-task-list-redesign/c-outline-completed.png)

### Your pick

```radio
Which proposal should we build?
- **A. App cards** (recommended)
  One card per app under a large status heading.
  ![A: Inbox with app cards](images/2026-12-28-task-list-redesign/a-cards-inbox.png)
- **B. Pinned bands**
  Color bands per status, app names that stay pinned.
  ![B: Inbox with color bands](images/2026-12-28-task-list-redesign/b-bands-inbox.png)
- **C. Outline**
  Apps that open and close beside a colored line.
  ![C: Inbox as an outline](images/2026-12-28-task-list-redesign/c-outline-inbox.png)
```

## Status groups in each tab

Empty groups are not shown.

| Tab | Status groups, in order | Order of apps inside a group |
|---|---|---|
| Inbox | Needs review, Documents to review, Waiting for your answer, Other questions, Running, Completing, Drafts | The app with the oldest task first |
| Queued | Waiting to be placed, Queued | The app whose task goes next first |
| Completed | Done | The app with the newest completed task first |

- The Inbox order is today's order. "Reviews" becomes "Documents to review", and "Tasks" becomes "Waiting for your answer".
- **Completing** is new. Those tasks sit under Running today and only the status tag tells them apart. Without the tag they need their own group.
- **Waiting for your answer** holds every task with an open question, as today. In the rare case that such a task is not running, its real status shows only on its details screen.
- A draft that is waiting to be placed appears in both the Inbox and Queued, as today.
- Cancelled tasks are not listed, as today.

## What changes, and what you need to decide

### Project headers in Drafts

Today, two or more drafts of the same project share a header with an "Approve project" button, and the group starts closed. App headers replace those project headers, so the button needs a new place. Drafts of one project stay next to each other either way. Swiping right still approves one task or its whole project.

```radio
Where does "Approve project" go?
- **A row under the project's drafts** (recommended)
  "Approve both in Statistics by month", as in the mockups.
- **Only in the swipe**
  Cleaner, but easier to miss. On the Mac it stays in the right-click menu.
- **Keep a small project header inside the app**
  Closest to today, but it adds a third level of grouping.
```

### "On hold while you edit"

This text is shown in the status tag today. No group says it, so dropping the tag would lose it.

```radio
What happens to "On hold while you edit"?
- **Keep it as an ordinary tag** (recommended)
  It appears only on a held task.
- **Drop it from the lists**
  It stays on the task details screen.
```

### Drag to reorder in Queued

Queued is one line across all apps, so what is above always runs first. Grouping by app breaks that when the apps' tasks are mixed. In the mockups, one-offs has the 1st, 2nd and 5th places. A tag such as "3rd in line" shows each task's real place. Forced tasks still go first, and a task that depends on another still waits for it.

```radio
How should reordering work?
- **Drag inside an app, plus a Reorder button for the whole line** (recommended)
  Dragging swaps places among that app's tasks only. Reorder opens today's flat list, where you can drag across apps. Waiting to be placed gets the same button when it has two or more tasks to order.
- **Only the Reorder button**
  Simpler, but every change takes an extra tap.
- **Split an app when the line does**
  The list stays in exact running order and you drag as today, but an app can appear more than once.
```

### Time order in Completed

Tasks are grouped by project today, with the newest project first. Grouped by app, time order holds only inside each app. About 500 of your 850 completed tasks belong to claudio, so its group could bury the others.

```radio
How do we keep recent work easy to find in Completed?
- **Show the 5 newest per app, plus "Show older"** (recommended)
  New tasks always show, even past 5. The filter menu's "Group by project" becomes "Group by app", and turning it off gives the flat list by time.
- **Show every task in each app**
  Nothing is hidden, but other apps can be far down.
- **No app groups in Completed**
  One flat list by time, with the app name as a tag. This drops your grouping in this tab.
```

### The "new since last visit" line

Today there is a single NEW line, placed between projects. A project with both new and old tasks stays whole above it. With only a few large app groups, that line would say very little.

```radio
How do we mark new completed tasks?
- **A count in the app header and a line inside each app** (recommended)
  "2 new" beside the app name, and a line under its last new task.
- **One line between apps, as today**
  Less to look at, but it does not show which tasks are new.
- **Only the count in the app header**
```

### Questions and documents beside tasks

They have an app too, so they can follow the same grouping. They keep their own content. A question still shows its answer, because that is not a task subtitle.

```radio
Where do questions and documents go?
- **Inside the app groups** (recommended)
  In the Inbox they keep their own status groups, split by app. In Completed they sit among the app's tasks by time, with their "Question" or "Document" tag.
- **In separate lists without app groups**
  Closer to today's Inbox. In Completed they would go above Done, because Done keeps loading older tasks.
```

### Semicolon or colon

You said "semicolon", so the mockups use it. A colon is the more common way to write this, but some titles already contain one, as in `Tele playback: Execute plan 6: downloads`.

```radio
What goes between the project and the title?
- **Semicolon** (recommended)
  `Tele playback; Execute plan 6: downloads`
- **Colon**
  `Tele playback: Execute plan 6: downloads`
```

## What stays the same

- Swipe right to approve a draft or force a queued task, and the menu for copying the session name.
- The mint background on completed deploys, and the dimmed look of tasks you have opened.
- The number on the Tasks tab, which counts the same things as today.
- Completed search, which stays a flat list with the best matches first.

## On the Mac

The Mac window uses the same three lists and rows, so it changes too. Its list column can be as narrow as 300 points, so tags will wrap more there. Opening a task from a notification must also open its app group, and closing a group must not close the task you are reading. Drafts already behave this way today.

The status tag itself stays in the app, because the task details, app graph and statistics screens use it too.
