# Editable Text in Document Reviews: Design

Date: 2026-12-31 · Status: proposed · Task: #1432

## 1. Summary

In a document review, tap a piece of text and it becomes editable where it is, with the caret where
you tapped. You type or delete, then tap anywhere else, and the paragraph shows your new text with a
colored bar beside it.

![Reading, editing and saved states of one paragraph](images/editable-review-text/editing.png)

- **What you type into** is the paragraph's markdown. Plain text looks the same as before; bold
  shows as `**bold**` while you edit it.
- **Edits are kept on the review** like comments, on the server, until you decide.
- **Approve** writes your exact text into the file before any planning or work starts.
- **Send feedback** puts your exact text into the file first, then the agent handles your comments.

The iOS and Mac apps need no new build: the review page is a web page the server sends. The server,
the runner and the `claudio` command do change.

## 2. Decisions

You decided these on 2026-12-31:

| Question | Your choice | Why |
|---|---|---|
| What becomes editable? | "Its markdown, in place" | Nothing is lost or guessed, and bold, bullets and new lines can be added |
| What starts an edit? | "A single tap on text" | It is what you asked for, and a tap on plain text does nothing today |
| Approving with edits? | "Save my exact text, then start" | Your words are final; no second review |
| When is an edit saved? | "Tap outside or Done" | Like a notes app; Cancel drops it, and a saved edit can be reverted |
| How much opens in a list or table? | "The tapped item; whole tables" | One bullet of a long list opens, not all of it |
| How does an edited paragraph look? | "New text with a colored bar" | It reads like the finished document; the Comments panel has before and after |

**Not included:** editing the formatted text without seeing markdown, a whole-document editor, a
formatting toolbar, Claudio's own mic writing into the editor (the iOS keyboard's dictation key
works), editing pictures, and two people editing at once.

## 3. Approaches considered

1. **The block's markdown in place (chosen).** A text box with the paragraph's own font replaces it.
   The server says which character of the markdown each piece of formatted text came from, so the
   caret lands right.
2. **The formatted text itself.** Turning edited HTML back into markdown loses detail, and Enter,
   lists, links and deletions across bold text each need special handling. iOS autocorrect makes
   intercepting keystrokes unreliable.
3. **The whole document's markdown.** Simplest, but it hides the formatting and the comments.

## 4. Editing

### What a tap does

A tap opens the editor only when all of these hold:

- The review is open, the diff is not showing, no decision is being sent and no comment box is open.
- The tap is on text in the document, not on a link, picture, button or question option.
- No text was selected when the finger went down. That tap only clears the selection, as today.
- The Comments sheet is closed. On a phone, a tap with it open only closes it, as today.

Long press on the phone and drag on the Mac still select text for Comment and Delete. Tapping
highlighted text opens the editor too. On the Mac the editor waits 250 ms after a click, so a double
click still selects a word. On the phone it opens at once, because iOS shows the keyboard only when
the field is focused during the tap itself; long press is the way to select a word there.

### What opens

| Tapped | Opens |
|---|---|
| Paragraph, heading, quote | The whole block |
| List | The innermost item tapped, with its marker and its sub-bullets |
| Table | The whole table |
| Code block | The whole block, with its fences, in the code font |
| Question (`radio`, `checkbox`) | Nothing. You answer it or comment on it |
| Horizontal line, picture alone in a paragraph | Nothing |

- Line breaks inside a paragraph that only wrap the source file show as spaces. Saving keeps the
  file's own wrapping everywhere outside the part you changed.
- The list marker is part of the text, so Enter followed by `- ` adds a bullet.
- Deleting all the text deletes the block or item.
- The review of a project revision is not editable: its text is generated from the proposal.
  Comments work there as before.
- A block over 64 KiB is not editable. A toast says so.

### Keyboard and caret

- The editor is a `textarea` that grows with its text. It uses the block's font and at least 16 px,
  because iOS zooms the page for anything smaller. Autocorrect is off in code blocks.
- The page gets the caret from `document.caretRangeFromPoint` before it replaces the block, then
  focuses the field in the same tap. If the spot has no mapping, the caret goes to the nearest
  mapped text before it.
- The page does not jump when the field opens. Once the keyboard is up (`visualViewport` resize), it
  scrolls only if the caret's line is hidden.
- **Cancel** and **Done** sit right under the field and move with it. The decision footer hides
  while you edit.
- The keyboard's own Done button saves too. On the Mac, Escape cancels and Cmd+Enter saves; neither
  reaches the page's shortcuts for closing panels and sending feedback.

### Saving

- A tap outside saves. If that tap is on another paragraph, the first saves and the second opens
  without the keyboard closing. Scrolling does not save or close.
- Unchanged text closes the editor and sends nothing.
- Only the edited block is redrawn, so the page keeps its place.
- If the save fails, the text stays in the browser's storage and the editor reopens with it. If you
  have already opened another paragraph, the text goes to the "not saved" box at the top instead.
- Text being typed is kept per review as you type, like a comment draft, and comes back after
  switching apps. If its paragraph changed or the review closed meanwhile, the "not saved" box
  offers it to copy.
- An unclosed code fence is refused with "Close the code block first", because it would swallow the
  rest of the document.

### Afterwards

- The block shows the new text, formatted, with a colored bar. A deleted block leaves a thin
  "Deleted" row, so it can still be found and reverted.
- The Comments panel lists one entry per edited block, with the changed lines before and after and a
  **Revert** button. Two edited bullets of one list share an entry and are reverted together.
- The footer counts edits apart from comments: "2 comments · 1 edit".
- Tapping an edited block edits your new text.

## 5. How it works

### Mapping a tap to the markdown

goldmark, the markdown library, records where each text node sits in the source. New renderers for
text, inline code and code blocks wrap that text in `<span data-s="N">`, where `N` is the start
position in the editor's text. Text that differs from its source, such as `\*` or `&amp;`, gets a
span of its own, so inside every other span one displayed character is one source character.

The spans add no text. Comment positions, highlights and find count text only, so they are
unaffected.

Each block from `GET /api/reviews/{id}` gains `units`: the pieces that can be opened, each with its
line range and editor text. The page therefore has everything before the tap, which the phone's
keyboard rule requires. This code goes in a new `internal/review/units.go`.

### Storing an edit

The reviewed text of a version never changes. An edit is an annotation of a new kind, `edit`, with at
most one per top-level block:

| Field | Value |
|---|---|
| `start_block`, `end_block` | The block |
| `line_start`, `line_end` | Its lines in the reviewed document |
| `quote` | Its original markdown |
| `body` | Its new markdown, up to 64 KiB; empty means deleted |

Using annotations gives edits what comments already have: repeat-safe saving, live updates, the limit
per review, and the check that a decision has seen the latest state. It needs no new table. A unique
index enforces one edit per block.

The page saves with `PUT /api/reviews/{id}/edits/{block}`:

```json
{"line_start": 12, "line_end": 14, "before": "…", "after": "…",
 "expected_updated_at": null, "client_key": "…", "source": "ios"}
```

`before` and `after` are the editor's text; the line range is within the block's current text. The
server:

1. Checks that the unit still reads `before` and that the edit is the version the page knew. If not,
   it answers 409 `stale` and the page shows the newer text.
2. Puts only the changed part into the block's markdown, restoring indentation and line endings.
3. Stores the edit, or removes it when the result equals the original.
4. Answers with the annotation and the redrawn block.

Reverting uses the existing `DELETE /api/reviews/{id}/annotations/{aid}`. The existing `POST` and
`PATCH` annotation calls refuse the kind `edit`.

An edited block is rendered alone, with the document's link definitions available, and keeps its id.
So edits never shift the ids that comments and answers use. A question fence typed into an edit shows
as code in this version.

`review.ApplyEdits(content, edits)` returns the edited document. The API returns it as
`edited_content`, beside the unchanged `content`. The `get_review` tool returns the edited text when
asked for content.

### Comments on edited text

Comments are never dropped by an edit. When the text at a comment's position no longer matches its
quote, the page looks for the quote nearby, using the saved words around it. If found, the highlight
moves there. If not, the comment stays in the panel marked "The text was edited". The same rule
applies after a revert.

New comments can be made on edited text and quote the new words.

## 6. What happens when you decide

### How edits reach the file

A new command, `claudio review-apply <review-id>`, writes the edits into the review's file. It runs
`git merge-file` with the file, the reviewed text and the edited text. So it also works if the file
changed elsewhere meanwhile, and running it twice changes nothing. On a conflict it leaves the file
alone, names the passages and exits with an error. The runner uses the same Go function.

### Approve

1. The decision is stored as "approved with note", as an approval with comments is today.
2. An orchestrator pass is always queued when there are edits, even for a plan that already has its
   tasks. In that one case the pass only writes the file.
3. Before the pass reads the document, the runner writes the edits to the file in the app's main
   checkout and commits only that file. No agent is involved.
4. Planning or the next work starts from the edited file.

Step 3 needs the main checkout on `main`, the document already merged, and no uncommitted changes in
that file. Otherwise, or on a conflict, the pass fails with the reason and can be retried, as when a
spec cannot be read today. It never continues with the old text. Other uncommitted files are left
alone.

The approval note lists your edits with before and after, and says that Claudio writes them to the
file. A review without a file has nothing to write; the next agent gets the edited text.

### Send feedback

An edit alone is enough to send feedback. The revision task's first step is
`claudio review-apply <id>`. Its prompt says to keep your wording exactly, except where another
comment of yours asks for a change, and to resolve any conflict in your favor. Line numbers in the
feedback refer to the edited document. For a review without a file, the prompt contains the edited
document.

The next version's diff compares against your edited text, so it shows only what the agent changed.

### Other endings

- **Reject:** nothing is written. The edits stay visible on the review.
- **Replaced by a new version while open:** the publishing agent receives the edits with the
  comments, as it does for comments today.
- **Deciding while an edit is saving:** the decision waits for the save. If the save fails, the
  decision is not sent.

## 7. Parts and tests

| Part | Change | Tests |
|---|---|---|
| `internal/review` | Units, source spans, `ApplyEdits`, edits in `Feedback` | Go tests with wrapped paragraphs, nested lists, quotes, tables, escapes, emoji, CRLF; block text is unchanged by the spans |
| `internal/store`, `internal/model` | The `edit` kind, its limit and index, stale check, queueing | Go tests for repeats, stale saves, revert, and every decision with only an edit |
| `internal/api` | `PUT` edits, `edited_content`, revision prompt, diff base | Handler tests for 409, 422 and project revisions |
| `internal/reviewfile`, `cmd/claudio`, `internal/runner` | `review-apply`, and writing the file before a pass | Tests in temporary git repos: clean, changed file, conflict, applied twice, other dirty files |
| `internal/proxy` | `get_review` returns the edited text | Go test |
| `internal/api/reviewui/web` | New `edit.js` (the editor) and `editmap.js` (pure caret and quote matching); changes in `doc.js`, `drafts.js`, `unsent.js`, `panel.js`, `comments.js`, `main.js` | `node --test` for the pure parts, the save queue and the decision wait |

While an edit is open or saving, the page's 15-second refresh pauses, as it does for a comment.

Automated tests cannot prove the keyboard behavior. Check on the iPhone and the Mac: caret position,
keyboard on the first tap, moving between two paragraphs, a long paragraph near the bottom,
autocorrect, long press, and double click on the Mac.

**Suggested order:** (1) units, spans, storage and API; (2) `review-apply`, the runner and the
prompts; (3) the page. The page comes last, so no edit can be made before it can reach the file.

## 8. Points to check

- **Stray taps.** Any tap on text opens the keyboard. If that is annoying in practice, a small Edit
  switch can be added without changing anything else.
- **Revert is per block.** Reverting one of two edited bullets in the same list means editing it back
  by hand.
- **The inbox's comment count includes edits.** The apps read one number from the server. Showing
  edits separately there needs an app release, so it is left out.
