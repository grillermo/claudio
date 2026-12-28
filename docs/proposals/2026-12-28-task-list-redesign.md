# Inbox redesign: three proposals

This covers only the Inbox, on the iPhone and the Mac. **Queued and Completed stay exactly as they are today.** Nothing is built yet. Pick a proposal, then answer the questions further down. Each question says which answer I recommend.

**My recommendation is A, App cards.** It shows both levels of grouping at a glance and stays closest to how the app looks today. It also keeps swiping the way it works now.

## What all three proposals share

- **Grouping:** status is the outer group, app is the group inside it, and tasks sit inside the app.
- **First line:** `Project; Title`, with the project in regular gray and the title in heavier black. The line wraps instead of being cut at two lines.
- **No project:** just the title, with no semicolon and no "No project" text. See "Fix the crash when a task has no title" in the mockups.
- **No subtitle** on any task row.
- **Tags** go below the first line and are never cut. A tag that does not fit moves to the next line. A tag wider than the whole row wraps inside itself.
- **No status tag** on the row.
- **No app name on the row,** because the group header already says it.

Two details follow from putting the project first:

- **Deploy tasks** are titled "Deploy: Tele playback" today, which would read `Tele playback; Deploy: Tele playback`. They become `Tele playback; Deploy`.
- **Things now at the right edge or on their own line** become tags: the number of questions and the terminal session name. The session name is cut in the middle today and would show in full.

## The proposals

The sample tasks are the same in all three. Each has two screens: the top of the Inbox, and the Inbox scrolled down.

### A. App cards (recommended)

- **Status:** a large heading on the gray background, with a count.
- **App:** one white card per app. Its top strip has the app name and is tinted in the status color. Tapping the strip closes or opens the card.
- **Tags:** filled capsules, like today's, slightly larger.
- **Good:** you can see where each app starts and ends without reading. Each card is a normal list section, so swiping keeps working.
- **Cost:** it takes the most vertical space, and headings scroll away in a long card.

![A: Inbox](images/2026-12-28-task-list-redesign/a-cards-inbox.png)

![A: Inbox, scrolled down](images/2026-12-28-task-list-redesign/a-cards-inbox-scrolled.png)

### B. Pinned bands

- **Status:** a solid color band across the full width.
- **App:** a large app name that stays pinned at the top while you scroll its tasks. While pinned, it also shows the status, as in the second screen. Groups do not close.
- **Tags:** colored icon and text with no background, so more fit on each line.
- **Good:** it shows the most tasks per screen, and you always know which app and status you are in.
- **Cost:** the bands are loud, and with few tasks there is more band than content. With no closing, a long app pushes everything else down. The pinned status text needs a trial on both iPhone and Mac.

![B: Inbox](images/2026-12-28-task-list-redesign/b-bands-inbox.png)

![B: Inbox, scrolled down with a pinned app header](images/2026-12-28-task-list-redesign/b-bands-inbox-scrolled.png)

### C. Outline

- **Status:** a heading with a colored square, and a line in that color running down beside everything in the group.
- **App:** an indented row that opens and closes. Apps with something for you to review or answer start open. Running starts closed. Everywhere else, only the first app of a group starts open.
- **Tags:** small outlined boxes.
- **Good:** it is the best overview. A long group shrinks to a list of apps and counts.
- **Cost:** running tasks are hidden until you tap. The indent leaves the least width for text, so lines wrap more.

![C: Inbox](images/2026-12-28-task-list-redesign/c-outline-inbox.png)

![C: Inbox, scrolled down](images/2026-12-28-task-list-redesign/c-outline-inbox-scrolled.png)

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

## Status groups

From top to bottom:

1. Needs review
2. Documents to review
3. Waiting for your answer
4. Other questions
5. Running
6. Completing
7. Drafts

Empty groups are not shown. Inside a group, the app with the oldest task comes first.

- This is today's order. "Reviews" becomes "Documents to review", and "Tasks" becomes "Waiting for your answer".
- **Completing** is new. Those tasks sit under Running today and only the status tag tells them apart. Without the tag they need their own group.
- **Waiting for your answer** holds every task with an open question, as today. In the rare case that such a task is not running, its real status shows only on its details screen.
- A draft that is waiting to be placed appears in both the Inbox and Queued, as today. In the Inbox it gets the new look, and in Queued it keeps the current one.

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

This text is shown in the status tag today. No group says it, so dropping the tag would lose it from the Inbox.

```radio
What happens to "On hold while you edit"?
- **Keep it as an ordinary tag** (recommended)
  It appears only on a held task.
- **Drop it from the Inbox**
  It stays on the task details screen.
```

### Questions and documents beside tasks

They have an app too, so they can follow the same grouping. They keep their own content.

```radio
Where do questions and documents go?
- **Inside the app groups** (recommended)
  They keep their own status groups, split by app, as in the mockups.
- **In their own status groups, without app groups**
  Closer to today. The app name becomes the first tag on each row.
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

- **Queued:** its rows, its order and dragging to reorder.
- **Completed:** its rows, project groups, search and the "new since last visit" line.
- **In the Inbox:** swiping right to approve a draft, and the menu for copying the session name.
- **The number on the Tasks tab,** which counts the same things as today.

## On the Mac

The Mac window uses the same Inbox list, so its Inbox changes too. Its list column can be as narrow as 300 points, so tags will wrap more there. Opening a task from a notification must also open its app group, and closing a group must not close the task you are reading. Drafts already behave this way today.

The status tag itself stays in the app, because Queued, the task details, app graph and statistics screens use it too.
