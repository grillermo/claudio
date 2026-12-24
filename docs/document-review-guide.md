# Document review in Claudio: a how-to

Claudio can put a markdown document (a spec, a plan, any `.md` or `.txt` file) in front of you
on your phone. You read it in the Claudio app, comment on or mark text for deletion, and pick one
of four decisions. Nobody waits for you while you do it: the agent that published the document
has already finished, and your decision flows into Claudio's task system on its own.

Design background: [the async review spec](superpowers/specs/2026-12-22-claudio-async-document-review-design.md).
Manual test steps: the review sections of [e2e.md](e2e.md).

## Try it now

A fake spec, [examples/sample-spec-for-review.md](examples/sample-spec-for-review.md), was
published for review on 2026-12-22 so you can try every feature:

- **Review id:** 2 (version 1), linked to task #261
- **URL:** http://192.168.1.3:4610/r/2 (LAN, or over Tailscale)

Open it from the push notification ("Review: Sample spec: try the review features") or from
**Inbox → Next → Reviews**. Then:

1. Select a word, then a longer span across paragraphs; tap **Comment** and save a comment.
2. Select a sentence and tap **Delete**, then **Mark for deletion** (the reason is optional).
3. Tap the **⋯** next to a heading and choose **Delete section**.
4. Open **Notes** to see, edit or remove what you added.
5. Decide. Each decision is final for that version, so to see them all, use **Send feedback**
   first: it queues a revision task, and when that finishes you get a "Revised (v2)" push. On v2,
   try **Show diff vs v1**, then **Approve**, **Approve with note** or **Reject**.

Note that approving or rejecting records the decision on task #261 (the task that published it),
and a revision task really edits `docs/examples/sample-spec-for-review.md` in this repo.

## How a review starts

Something publishes a document. There are two ways.

### From an agent: the `create_review` MCP tool

Any agent session with the `claudio` MCP server (claudio-proxy) has `create_review`. It returns
at once; it never waits for you.

| Argument | Meaning |
|---|---|
| `path` | File to review, relative to the session's directory or absolute |
| `content` | Markdown text, when there is no file. Give exactly one of `path` or `content` |
| `summary` | 2-4 sentences on what the document is and what to look at. Required for a first version |
| `title` | Optional. Defaults to the first `# ` heading, else the file name |
| `attention` | `buzz` (default), `badge` or `silent` |
| `task_id` | Originating task. Defaults to `CLAUDIO_TASK_ID` |
| `review_id` | The previous review's id, when publishing a revised version |
| `change_summary` | What changed, for version 2 and later |

It answers with `review_id`, `version`, `url`, `status` and a message. The agent is told to
commit the document, call the tool, print the URL, and finish (or call `complete_task` inside a
Claudio task). It must not poll or call `ask_question` about the review.

### From a terminal: `claudio review`

Run it from a folder inside `~/c/<app>` (worktrees count):

```bash
claudio review docs/my-spec.md --summary "What this is and what to look at."
```

All flags:

```
claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C]
                      [--attention buzz|badge|silent] [--task-id N] [--json]
```

- `--summary` is required unless `--review-id` is given.
- `--task-id` defaults to `CLAUDIO_TASK_ID` when that is set.
- It prints `review #N vV (status)` and the URL, or the review as one JSON line with `--json`.
- The server is `CLAUDIO_URL`, default `http://192.168.1.3:4610` (the PC). `CLAUDIO_MACHINE` (else the
  host name) is recorded as the machine.

Publishing the same file again unchanged returns the same review, not a new version. Publishing
a changed file while a review of the same app and path is still open or revising makes it the
next version of that review, even without `--review-id`.

## The notification

`claudio-server` sends an APNs push to every registered device:

- New review: **"Review: <title>"**, subtitle `<app> · v1`, body is your summary.
- New version: **"Revised (vN): <title>"**, subtitle `<app> · <diff summary>` (for example
  `+18 / -7 lines`), body is the agent's change summary.

`attention: badge` only updates the icon badge; `silent` sends nothing (the review still shows
in the Inbox). Open reviews count in the app's badge.

Tapping the push opens the review inside the Claudio app: the **Inbox** tab for open or
revising reviews, the **Completed** tab for decided or superseded ones. The page is the
server's `/r/{id}?client=ios` in a web view. You can reach an open review without the push from
**Inbox → Reviews**, and a decided one from **Completed → Reviewed documents** (rows show the app, version and comment count; a revising review
shows "Revising · task #N"). Any browser on the network also works: `/r/{id}` for one review,
`/r/` for the list.

## Reading and annotating

The top of the page shows the title, the app, the version, the status, and a **What to review**
box with the summary.

- **Comment:** select any text (one word, a phrase, or a span across blocks), then tap
  **Comment** in the bar that appears, write, **Save**. The **＋** in a block's margin comments
  on the whole block.
- **Deletion:** select text, tap **Delete**, add an optional reason, **Mark for deletion**. To
  remove a whole section, tap **⋯** beside its heading and choose **Delete section** (the heading
  down to the next heading of the same or higher level).
- **Notes** lists every annotation in document order; tap one to jump to it, or use **Edit** and
  **Remove**.

Comments show highlighted, deletions struck through in red. Each annotation is saved to the
server the moment you create it, so you can close the app or switch to a desktop browser and pick
up where you left off. Annotations can only be added while the review is open.

## Questions with options

A document can ask you to choose. Put each question in a fenced block: `radio` takes one option,
`checkbox` takes any number.

````markdown
```radio
Where do we keep the finished exports?
- Local disk (recommended)
  No new service to run.
- An S3 bucket
```

```checkbox
Which formats ship first?
- CSV
- PDF
- JSON
```
````

Rules for whoever writes the document (agents get them in the `create_review` tool description):

- The lines before the list are the question. Each list item is an option; an indented line
  continues the option above it. Both take inline markdown (bold, code, links).
- A block needs a question and at least two options, or it shows as plain code.
- One question per block, at the top level of the document, not inside a list or a quote.
- Nothing is preselected. Say which option is recommended in its text.
- A plain `- [ ]` list is still just a list, so plans can keep using it for steps.

On the page, tap an option to pick it; tap a chosen radio option again to clear it. Picks are saved
as you make them, like comments, and the footer counts them ("2 of 3 answered"). They are sent
with your decision, and picks alone are enough for **Send feedback**: the revision task gets every
question with all its options, the chosen ones as `[x]`, and "Not answered" under the ones you
skipped. An approval stores the same text in the task's `approval_note` (and so counts as
**Approve with note**). **Reject** sends only the note. A new version starts with no picks.

Try it: [examples/sample-doc-with-questions.md](examples/sample-doc-with-questions.md).

## The four decisions

The bar at the bottom has **Note** (opens a general note sent with your decision), then
**Approve**, **Approve with note**, **Send feedback** and **Reject**. The first decision wins; a
second one gets "This review was already decided."

| Decision | Needs | Review becomes | What happens |
|---|---|---|---|
| **Approve** | nothing | decided | The originating task gets `approval_status = approved`; a `draft` task moves to `queued`. If you left a note, an annotation or an answer, it is stored as **Approve with note** instead, so nothing is lost. |
| **Approve with note** | a note, an annotation or an answer | decided | Same as Approve, and the note plus your answers and annotations are saved as the task's `approval_note`. |
| **Send feedback** | a note, an annotation or an answer | revising | A revision task "Revise <title> (vN+1)" is created already **queued** (no orchestrator step) in the same app and, if the originating task's project is not done, the same project. Its prompt holds your answers, comments, deletions and note. |
| **Reject** | two taps ("Tap again to reject") | decided | The task gets `approval_status = rejected` with your note. No revision task. |

Without a linked task, the decision is still stored on the review; there is just no task to
update.

Approving, with a note or without, also hands the document to the orchestrator, once per review:

- a **spec** (`docs/superpowers/specs/*-design.md`) becomes plan and execute tasks;
- a **plan** (`docs/superpowers/plans/*.md`), or a document that links to plans, is implemented,
  unless its plans already have their tasks;
- for **any other document** the orchestrator decides what comes next. An evaluation or a proposal
  gets one task that writes a spec from it and follows your note. A guide, a report or a sample,
  or a document whose work already has a task, gets nothing. When the next step is unclear it asks
  you.

## Versions, diffs and `get_review`

The revision task edits the document, commits it, calls `create_review` with `review_id` set to
the old review and a `change_summary`, then calls `complete_task`. The server:

1. marks the old version **superseded** (its page links to the new one),
2. stores the new version with the next number and the same originating task, so approving v2
   approves the original task,
3. computes a line diff summary, and
4. pushes "Revised (vN)".

On version 2 and later, the page shows a **Changes in vN** banner with the change summary and a
**Show diff vs vN-1** button. The JSON diff is at `GET /api/reviews/{id}/diff`.

Agents read a review's state with the `get_review` MCP tool (`review_id`). It returns the review
(status, decision, note, annotations, answers) and `feedback`, the same markdown a revision task gets.
With `include_content` it also returns the text of the document as you reviewed it.
It returns at once; use it after a resume or while revising, never in a polling loop.

## Tips and limits

- **Paths:** the file must resolve, after symlinks, inside the session's directory or inside
  `~/c`. Extensions: `.md`, `.markdown`, `.mdx`, `.txt`. It must be a regular, non-empty, UTF-8
  file of at most **1 MiB**.
- **App:** a first version must come from inside `~/c/<app>`; the app is that folder's name.
- **Other limits:** title 200 characters, 500 annotations per review, 16 KiB per annotation,
  32 KiB per note.
- Raw HTML in the markdown is not rendered.
- If the revision task fails, the review stays in **revising**; there is no Reopen button in the
  app yet.
- Code or PR diffs, images and live web pages are not supported; use Plannotator for those.
