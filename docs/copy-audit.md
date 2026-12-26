# Copy audit: text the user may need to paste elsewhere

Date: 2026-12-24. Scope: every place the app (iOS and macOS, `ios/Sources/Claudio`) and the review
page (`internal/api/reviewui/web`) show text written by an agent or the server.

The report was a question with two shell commands in it and no way to get them out. They were
plain numbered lines, without backticks, so marked code alone would not have covered it.

## The pieces

| Piece | What it does |
|---|---|
| `CopyableText` (ClaudioCore) | Finds fenced blocks, inline code, URLs and plain command lines in Markdown, and strips inline attachment placeholders on manual selection copy. Pure, unit tested. |
| `CopyButton`, `CopyableSectionHeader` (`CopyButton.swift`) | A copy icon, and a section header with a compact copy icon at its trailing edge. |
| `SelectableMarkdownView` | Selectable Markdown with a copy button on each code block and inline copy icons right beside each inline code span, link and plain command line. Use it for agent text. |
| `.copiedBadge(copies:)` (`CopyOnTap.swift`) | The "Copied" badge and haptic, shared with tap-to-copy. |
| `web/copy.js`, `web/copybtn.js` | The same for the review page. |

A line counts as a command only when it has a `$ ` prompt, starts with `sudo`, or starts with a
lowercase program name and has an option (`--long`, `-x`). The rest of its paragraph or list item
must be commands too: a command wrapped over two lines gets no chip rather than half of one. A command
without options (`git push origin main`) gets no chip outside backticks; select it instead.

## App

| Where | Text | Before: select / copy | Now |
|---|---|---|---|
| Question (`QuestionDetailView`) | Question | no / no | Selectable, rendered as Markdown, inline copy buttons on code blocks, inline code, links and commands; section header copy icon |
| Question | Context | yes / by selection only | Inline copy buttons on code blocks, inline code, links and commands; section header copy icon |
| Question | Option label and description | no / no | Inline copy button beside the option, outside the option's button so copying never selects or sends |
| Question | Answer | no / no | Selectable, rendered as Markdown with inline copy buttons; section header copy icon (the answer without "note:" and "via") |
| Question | Asker ("task-677 · pc") | no / no | Tap to copy |
| Question | Header (screen title) | no / no | Unchanged: a short title in the navigation bar |
| Task details | Prompt, read-only | yes / tap copies all | Selectable Markdown with inline copy buttons on code blocks, inline code, links and commands; section header copy icon |
| Task details | Title and prompt, editable | yes / by selection | Unchanged: text fields |
| Task details | Summary | yes / tap copies all | Selectable Markdown with inline copy buttons on code blocks, inline code, links and commands; section header copy icon |
| Task details | Error, orchestrator error | error only / tap copies all | Inline trailing copy button beside the error |
| Task details | Status, app, kind, times, branch, worktree, plan, tmux | tmux only / tap | Unchanged |
| Task details | Dependency reason in a row | no / no | Unchanged: the row opens the task. The dependency sheet has it |
| Task details | Notifications: title and body | new section | Selectable Markdown body with inline copy buttons; compact copy icon on the notification header row |
| Dependency sheet (`GraphSheets`) | Reason | no / no | Selectable Markdown with inline copy buttons; section header copy icon |
| Forms (`ErrorSection`) | Server's error message | no / no | Selectable, tap to copy |
| Fix problem sheet | Task error (cut short) | yes / by selection | Compact copy icon inline with the "Error" label (copies the whole error) |
| Orchestrator queue | Job error (cut to 3 lines) | yes / by selection | Compact trailing copy icon beside the error (copies the whole error) |
| Orchestrator queue | "Couldn't refresh" error | no / no | Tap to copy |
| Inbox, Completed, Apps, graph nodes, palette, menu bar | Titles, first lines | no / no | Unchanged: they open the full text, which can be copied |
| Statistics, Settings, New Task | Load, save and send errors | no / no | Unchanged: short messages about the connection |
| Alerts and the notice banner | Server's error message | no / no | Unchanged: system alerts have no selection, the banner goes away by itself |

Fenced code inside list items and quotes used to be drawn as plain text or with extra
indentation. It is now a code block like any other, so it has a button and copies clean.

## Review page

| Where | Before: select / copy | Now |
|---|---|---|
| Code blocks, also in lists and quotes | yes / by selection | Copy button on each |
| Inline code | yes / by selection | A tap copies it. The end of a selection does not |
| Web and mail links | yes / browser's link menu | Copy button after each |
| Rest of the document | yes / by selection | Unchanged: selecting is how comments are made |
| Document path | yes / by selection | Copy button |
| What to review, changes in this version, decision note | yes / by selection | Copy button |
| Comments | yes / by selection | Copy button: the comment, or the whole quoted text when it has none (the card cuts it to 140 characters) |
| Diff | yes, with the +/− signs / by selection | The signs are no longer selected |
| Note, comment box | yes / by selection | Unchanged: text fields |
| Review list (`/r/`) | links | Unchanged: titles that open the review |

Buttons inside a document block hold no text, because comments are anchored by offsets in the
block's text. The app opens the page over plain `http` on the LAN, where browsers have no
clipboard API, so `copybtn.js` falls back to `execCommand('copy')` inside the tap.

## Not verified on a device

The Swift side is unit tested (ClaudioCore) and compiles for iOS and macOS, but nobody has looked at
it on screen yet. The review page was tried in Chromium at phone size, not in the app's `WKWebView`.
To check on the phone:

1. A single-choice question: the copy icon and the chips copy, and the question stays unanswered.
2. Copy buttons on code blocks in the context: position, and that selecting text still works around them.
3. A code block in a task's prompt: its button copies the block, not the whole prompt.
4. The review page's buttons put the text on the clipboard.
