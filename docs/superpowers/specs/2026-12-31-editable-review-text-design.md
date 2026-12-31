# Editable Text in Document Reviews: Design

Date: 2026-12-31 · Status: proposed · Task: #1432

## 1. Summary

In a document review, tap a paragraph, a title, a list or a table cell and a caret appears where you
tapped. You type in the formatted text itself, then tap anywhere outside that element and the change
is saved. It works like editing a post in blogllermo.

![Tap, type, tap outside: only a caret appears](images/editable-review-text/in-place.png)

- **Nothing else appears or moves**: no box, outline, background, buttons, markdown symbols or
  "Saved" message, and no mark on the text afterwards.
- **Edits are kept on the review** like comments, on the server, until you decide. The Comments
  panel lists them, each with a Revert button.
- **Approve** writes your exact text into the file before any planning or work starts.
- **Send feedback** puts your exact text into the file first, then the agent handles your comments.

The iOS and Mac apps need no new build: the review page is a web page the server sends. The server,
the runner and the `claudio` command do change.

## 2. Decisions

Your review of version 1 changed the editing experience:

| Question | Your decision |
|---|---|
| What do you edit? | The formatted text, in place, as in blogllermo |
| What shows while editing? | Only the caret, where you tapped |
| When is an edit saved? | When you tap outside the element (paragraph, title, cell) |

This replaces version 1's markdown editor, its Cancel and Done buttons and its colored bar. Two
earlier choices stay: a single tap starts an edit, and approving saves your exact text and then
starts the work.

**Not included:** adding links, pictures, headings or tables, a whole-document editor, a formatting
toolbar, Claudio's own mic writing into the text (the iOS keyboard's dictation key works), and two
people editing at once.

## 3. Approaches considered

1. **The formatted text itself (chosen).** The page makes the tapped element editable, as
   blogllermo's `assets/blogllermo.js` does. blogllermo stores HTML, but a review's file is
   markdown, so the server turns the edited text back into markdown and checks the result.
2. **The block's markdown in place (version 1).** Simpler to save, but it shows markdown symbols and
   needs a box. You rejected it.
3. **The formatted text, with the agent writing the change into the file.** No conversion code, but
   your exact words would depend on an agent.

## 4. Editing

### What a tap does

A tap starts an edit when the review is open, the diff is not showing, no decision is being sent and
no comment box is open. As in blogllermo:

- Taps on links, buttons and pictures keep doing what they do today.
- A tap that ends or clears a text selection does not start an edit.
- With the Comments sheet open on a phone, a tap only closes the sheet, as today.

Long press on the phone and drag on the Mac still select text for Comment and Delete. Once an
element is being edited, selecting inside it is ordinary text selection and shows no Comment bar.

Tapping inline code copies it today. In an open review it places the caret instead; in a closed
review it still copies.

### What you edit

| Tapped | Editable until you tap outside it | Enter |
|---|---|---|
| Paragraph | The paragraph | Starts a new paragraph |
| Title | The title | Saves |
| Table cell | That cell | Saves |
| List | The whole list, so the caret can move between bullets | Starts a new bullet |
| Quote | The whole quote | Starts a new paragraph in it |
| Code block | The code | Starts a new line |

- Text typed inside bold, italic, a link or inline code takes that formatting. Cmd+B and Cmd+I work
  on the Mac, as they do in blogllermo.
- Markdown symbols you type are kept as plain characters: typing `**` shows two asterisks.
- Paste inserts plain text.
- Pictures, and code blocks or tables inside a list or quote, cannot be edited there. They can be
  deleted along with the text around them.
- Deleting all the text deletes the paragraph, title, list, quote or code block. An emptied table
  cell stays, empty.
- Questions (`radio`, `checkbox`), horizontal lines and pictures alone in a paragraph do not open.
- The review of a project revision is not editable: its text is generated from the proposal.
  Comments work there as before.

### Caret and keyboard

- The page reads the caret position under the finger, makes the element editable, focuses it and
  places the caret, all during the tap. iOS shows the keyboard only under that condition.
- The element keeps its own font, size and spacing, so no line moves. The browser's focus outline
  is turned off.
- The page scrolls only if the keyboard would cover the caret.
- The strip iOS puts above its keyboard belongs to the system and stays as it is.
- On the Mac, Escape cancels the edit and Cmd+Enter saves it, as in blogllermo. The page's
  single-letter shortcuts are off while editing.
- On the phone, undo works as in any text field, and a saved edit can be reverted from the Comments
  panel.

### Saving

- A tap anywhere outside the element saves. If the tap is on another element, the first saves and
  the caret moves to the second without the keyboard closing. If it is on a button, the edit is saved
  and the button does its job.
- Closing the keyboard with its own Done button also saves. Scrolling does not save, nor does
  switching to another app.
- Unchanged text sends nothing. A successful save shows nothing.
- If a save fails, a short error message appears, the only case where one does. Your text stays on
  the page and is sent again on the next tap outside, and before a decision.
- Text being typed is also kept in the browser's storage, so it comes back if iOS reloads the page.
  If that element changed or the review closed meanwhile, the existing "not saved" box at the top
  offers the text to copy.

### Finding and undoing edits

The document shows your new text with no mark. A deleted element is simply gone. Outside the
document:

- The Comments panel lists one entry per edited block, with the changed text before and after and a
  **Revert** button. Two edited cells of one table share an entry and are reverted together.
- The footer counts edits apart from comments: "2 comments · 1 edit".

## 5. How it works

### In the page

A new `edit.js` follows blogllermo's `edit()` function: `contenteditable` on the element, the caret
from `caretPositionFromPoint` or `caretRangeFromPoint`, plain-text paste, and saving on `blur`. It
differs in these ways:

- It has no outline, dimming or "Saved" message.
- A tap outside ends the edit explicitly, because iOS does not always do so for a tap on empty space.
- Table cells are edited one at a time. In blogllermo the whole table is one element.
- Copy buttons, pictures and nested code blocks are marked not editable.

The page sends the edited element's HTML. The server never stores or shows that HTML; it only reads
text and formatting from it.

### From the edited text back to markdown

A new `internal/review/edit.go` does this in Go:

1. **Read** the edited HTML into plain pieces: paragraphs or bullets, each a run of text with its
   formatting (bold, italic, strikethrough, code, link, picture). Everything else a browser adds,
   such as styles, comment highlights and buttons, is ignored.
2. **Compare** them with the same pieces of the current markdown, where each character's source
   position is known from goldmark, the markdown library.
3. **Change only what differs.** Untouched text keeps its exact source: line wrapping, `*` or `_`,
   link style, list markers and indentation. New text is escaped where markdown would misread it. A
   new bullet copies its neighbor's marker and indentation. A `|` in a cell becomes `\|`. A code
   block gets a longer fence if its new text contains one.
4. **Check.** The new markdown is rendered and must give the same text and formatting as the page
   sent. If it does not, the block is written again from the pieces and checked once more. If that
   fails too, the save is refused with an error. So the file can never silently get something other
   than what you saw.

### Storing an edit

The reviewed text of a version never changes. An edit is an annotation of a new kind, `edit`, with at
most one per top-level block:

| Field | Value |
|---|---|
| `start_block`, `end_block` | The block |
| `line_start`, `line_end` | Its lines in the reviewed document |
| `quote` | Its original markdown |
| `body` | Its new markdown, up to 64 KiB; empty means deleted |

Using annotations gives edits what comments already have: live updates, the limit per review, and
the check that a decision has seen the latest state. It needs no new table. A unique index enforces
one edit per block.

The page saves with `PUT /api/reviews/{id}/edits/{block}`:

```json
{"cell": null, "html": "<p>The upload retries <strong>three</strong> times…</p>",
 "expected_updated_at": null, "source": "ios"}
```

`cell` is the cell's number in a table, and null for any other block. The server:

1. Checks that the block's edit is the version the page knew. If not, it answers 409 `stale`; the
   page shows the newer text and offers yours in the "not saved" box.
2. Converts the HTML as described above.
3. Stores the edit, or removes it when the result equals the original.
4. Answers with the annotation and the redrawn block. The page replaces only the edited element, so
   it keeps its place.

Saves of one review go out one at a time, so two cells edited in a row do not conflict. Sending the
same save twice gives the same result.

Reverting uses the existing `DELETE /api/reviews/{id}/annotations/{aid}`. The existing `POST` and
`PATCH` annotation calls refuse the kind `edit`.

An edited block is rendered alone, with the document's link definitions available, and keeps its id
even when it now holds two paragraphs or none. So edits never shift the ids that comments and
answers use.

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
- **Deciding while editing or saving:** tapping the decision saves the edit first, and the decision
  waits for it. If the save fails, the decision is not sent.

## 7. Parts and tests

| Part | Change | Tests |
|---|---|---|
| `internal/review` | `edit.go` (HTML to markdown), `ApplyEdits`, edits in `Feedback` | Go tests with HTML captured from Safari and Chrome: typing, Enter, joining and deleting in wrapped paragraphs, nested lists, quotes, cells, links, code, escapes, emoji, CRLF. A fuzz test: an unedited block always gives back its exact source |
| `internal/store`, `internal/model` | The `edit` kind, its limit and index, stale check, queueing | Go tests for repeats, stale saves, revert, and every decision with only an edit |
| `internal/api` | `PUT` edits, `edited_content`, revision prompt, diff base | Handler tests for 409, 422, two cells in a row and project revisions |
| `internal/reviewfile`, `cmd/claudio`, `internal/runner` | `review-apply`, and writing the file before a pass | Tests in temporary git repos: clean, changed file, conflict, applied twice, other dirty files |
| `internal/proxy` | `get_review` returns the edited text | Go test |
| `internal/api/reviewui/web` | New `edit.js`; changes in `doc.js`, `select.js`, `copybtn.js`, `drafts.js`, `unsent.js`, `panel.js`, `comments.js`, `main.js`, `review.css` | `node --test` for the save queue, kept text and the decision wait |

While an edit is open or saving, the page's 15-second refresh pauses, as it does for a comment.

Automated tests cannot prove the keyboard behavior. Check on the iPhone and the Mac: caret position,
keyboard on the first tap, no movement or zoom when the caret appears (code is smaller than 16 px,
where iOS may zoom), tapping empty space, moving between two paragraphs and two cells, a paragraph
near the bottom, Enter in each element, autocorrect, and long press.

**Suggested order:** (1) conversion, storage and API; (2) `review-apply`, the runner and the
prompts; (3) the page. The page comes last, so no edit can be made before it can reach the file.

## 8. Points to check

- **Edited text looks like the original.** With no mark in the document, the Comments panel and the
  footer count are the only places that show what you changed.
- **Lists are edited as a whole**, as in blogllermo. Tapping another bullet of the same list moves
  the caret; tapping outside the list saves.
- **Double click on the Mac** now selects a word inside the edit. To comment on a word, drag over it.
- **Inline code no longer copies on tap** while the review is open. Select it to copy.
- **Revert is per block.** Reverting one of two edited cells in a table means editing it back by hand.
- **The inbox's comment count includes edits.** The apps read one number from the server. Showing
  edits separately there needs an app release, so it is left out.
