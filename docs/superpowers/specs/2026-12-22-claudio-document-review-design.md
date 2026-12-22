# Claudio document review (an in-house Plannotator) — design

Date: 2026-12-22 · Status: proposed · Task: #95

## 1. Summary

Agents today send specs and plans to the user through Plannotator
(`~/c/agents-configs/bin/plannotator-review.sh`): every review starts its own `plannotator
annotate` process on the macmini, on one of 20 ports behind `plannotator-router`, and in task
mode the agent also sends the link through `ask_question` because that is the only way it
reaches the phone.

This spec moves the part of Plannotator the user actually uses into the process that already
runs all the time: **claudio-server**. A review becomes rows in its SQLite database, a page it
serves itself, a card in the Claudio inbox, and a blocking MCP tool, `review_document`, in
claudio-proxy, the MCP server every session already has. No new binary and no process per
review.

The user-facing features are the ones requested:

- open a markdown document for review;
- comment on selected text or on a whole block;
- mark text, or a whole section, for deletion;
- four decisions: **Approve**, **Approve with note**, **Send note** (feedback without
  approval) and **Reject**.

## 2. What exists today

### 2.1 The Plannotator flow (reference doc)

From `~/c/agents-configs/reference/plannotator-spec-review.md`:

- `plannotator-review.sh <file> --gate --json` runs Plannotator on the macmini (copying the file
  there over ssh when called elsewhere) and blocks until the user decides; the agent runs it in
  the background and reads the URL `https://review.chiq.me/<id>/` (LAN twin
  `http://192.168.1.1:19432/<id>/`) from stderr.
- The result is JSON on stdout: `"decision": "approved"` (optionally with `"feedback"`, which is
  guidance), or annotations / changes requested, or closed without a decision.
- Inside a Claudio task the agent must also call `ask_question` (header `Spec review`, options
  `Approved` / `Changes requested`, `attention: "badge"`) to get the link to the phone and to put
  the task in `waiting_for_answer` so the runner's idle reaper leaves it alone. Two channels for
  one decision, whichever answers first wins.
- Exit codes 75 (all 20 ports taken) and 69 (macmini or router unreachable) are failure modes the
  agent has to handle by asking in chat.

### 2.2 Upstream Plannotator (studied at commit `38076c1`)

Cloned read-only from `github.com/backnotprop/plannotator` (the repo the installed
`~/.local/bin/plannotator` comes from) into a temp dir; nothing from it was run. Relevant facts:

- **Shape.** A Bun/TypeScript monorepo (≈11 k files: `packages/server`, `packages/ui`,
  `packages/editor`, `packages/inbox`, `apps/hook`, plugins for a dozen agents). It ships as one
  179 MB single-file binary. Each `annotate` call starts `Bun.serve` on its own port and serves
  a packed single-page app (`openPackedApp(htmlContent)`).
- **Annotation model** (`packages/ui/types.ts`): `AnnotationType` is `DELETION`, `COMMENT` or
  `GLOBAL_COMMENT`. An annotation carries `originalText` (the quote), `blockId`,
  `startOffset`/`endOffset`, web-highlighter DOM metadata, optional `text`, images, `inReplyTo`
  (threaded replies), `isQuickLabel` + `quickLabelTip` (one-tap labels), and many anchors for
  HTML, diagrams, image regions and `:::question` blocks. There is no "replacement" type for
  documents; code review has `comment | suggestion | concern`.
- **Decisions** (`packages/server/annotate.ts`): `POST /api/approve` and `POST /api/feedback`,
  both with `{feedback, annotations}`. The archive records `approved`, `approved-with-notes`
  (approve with any content) or `feedback`. Closing the tab without deciding returns
  `closedBy: "tab"` and keeps a draft. In plan mode (`apps/hook`) a feedback answer becomes a
  `permissionDecision: "deny"` with the feedback as reason, which is why "deny" and "send
  feedback" are the same thing there.
- **Feedback for the agent** (`packages/ui/utils/parser.ts`, `exportAnnotations`): a markdown
  document `# Plan Feedback` with numbered entries in document order: `Remove this` + the quoted
  text in a fence, `Feedback on: "<quote>"` + the comment as a quote, `General feedback`, with
  line numbers of the source.
- **Other features worth noting:** plan version history and diff between versions
  (`/api/plan/versions`), server-side drafts (`/api/draft`), an archive of past decisions,
  quick labels, keyboard shortcuts, image attachments, sharing links through
  `share.plannotator.ai` (the reference forbids it), AI "ask about this", code/PR review, HTML
  and live-site annotation, an inbox product, and a path allowlist for linked documents
  (`resolveAllowedDocPath`).

### 2.3 Claudio today

- **claudio-server** (`cmd/claudio-server`, `internal/api`): one Go process on the macmini,
  `127.0.0.1:4610`, reached through Caddy at `http://192.168.1.1:4610` (LAN and WARP) and
  `http://100.113.180.3:4610` (Tailscale); no public route and no authentication.
  `net/http` mux, JSON helpers capped at 1 MiB per body, a hub (`internal/hub`) that publishes
  `model.Event` to `/ws` subscribers and wakes long-polls through `Hub.Changed()`.
- **Store** (`internal/store`): SQLite through `modernc.org/sqlite`, one connection, schema
  created with `CREATE TABLE IF NOT EXISTS` plus column migrations in `migrateTasks`.
- **Questions**: `POST /api/questions` creates or reattaches cards (same machine, cwd and
  question text), `GET /api/wait?ids=` long-polls up to 60 s, `POST /api/questions/{id}/answer`
  is first-answer-wins (409 afterwards). A task with an open question is `waiting_for_answer`
  (an `EXISTS` in `store/tasks.go`).
- **Push** (`internal/push`): APNs; `attention` `silent` / `badge` / `buzz` decides whether a
  card sends nothing, a badge update or an alert with `question_id` in the payload.
- **claudio-proxy** (`internal/proxy`): the stdio MCP server in every session, on whatever
  machine the session runs. `ask_question` loops on `/api/wait` with progress pings, returns
  `pending: true` after 20 h, and the agent calls it again with the same input to reattach.
- **iOS** (`ios/Sources/Claudio`, `ClaudioCore`): Inbox with Pending/Answered tabs,
  `QuestionDetailView`, push handling (`PushPayload`), Apps/graph views, mema dictation
  (`MicButton`, `LiveDictation`, `MemaClient`) and the VVTerm Shortcut link.

### 2.4 Footprint measured on the macmini (2026-12-22, `ps -o rss`)

| Process | RSS |
|---|---|
| `claudio-server` (everything Claudio does today) | 26 MB |
| `plannotator annotate …` × 5 open right now | 15–26 MB each, ≈105 MB total |
| `plannotator-router.py` | 5 MB |

Four of those five Plannotator processes are the same spec
(`2026-12-20-task-queue-dependency-graph-design.md`) from earlier rounds that nobody closed.
Each one also holds a port out of 20, a temp copy of the file, and (from another machine) an
ssh session. macOS RSS undercounts compressed memory, so the real cost is higher; the point is
the shape: cost grows with every review ever left open, and the binary is 179 MB on disk.

## 3. Goals and non-goals

### Goals

1. Review a markdown document from any machine's agent session, with no process started per
   review: rows in claudio-server's database and a page it serves.
2. The four requested features: open, comment, delete, decide (four decisions).
3. One channel: the review is the inbox card, the push notification and the blocking tool call.
   No `ask_question` alongside it, no stderr URL scraping, no 20-port limit, no ssh copy.
4. Works on the phone (inbox, push, a page sized for touch) and on a desktop browser.
5. Result for the agent is structured JSON plus a ready-to-act markdown feedback block in
   Plannotator's export style, so the agent prompts written for Plannotator still read right.
6. Leaked reviews cannot cost RAM: an open review is a row, not a process.

### Non-goals

- Code / diff / PR review, HTML or live-site annotation, `:::question` blocks, AI chat, image
  or diagram annotation. Plannotator stays for those (section 13).
- Sharing links to outside services, collaborative multi-user review, accounts.
- Editing the document in place. The reviewer annotates; the agent edits the file.
- A public (internet) route. The page lives behind the same doors as the inbox.
- A native SwiftUI annotator in the first release (the iOS app embeds the web page; a native
  screen is an extra, section 15).
- Replacing Plannotator's plan-mode hook (`ExitPlanMode`) integration.

## 4. Decisions taken (simplest option, recorded)

No question in this task was a true blocker; these are the choices made, each open to change in
the review of this spec.

| # | Decision | Why |
|---|---|---|
| D1 | The **proxy reads the file**, the server only ever receives content. | The agent may run on the PC while the server runs on the macmini; the server cannot read that path. It also means the server has no filesystem access to guard. |
| D2 | Markdown is **rendered on the server with goldmark** (`github.com/yuin/goldmark`, GFM tables/strikethrough/task lists, raw HTML **off**) into top-level blocks with source line ranges. | Pure Go, tiny, escapes untrusted HTML; one renderer for the web page and a future native screen; line numbers for the agent come from the same parse. |
| D3 | The page is **plain HTML + vanilla JS + CSS embedded with `go:embed`** (no build step, no npm). | Fits a Go repo with no JS toolchain; ≈50 KB; nothing to install on the macmini. |
| D4 | URL is `/r/{id}` with the integer id; **no extra token or auth**. | Same trust model as the inbox today: anyone who can reach port 4610 can already answer every question. Section 11 lists what to add if a public route is ever wanted. |
| D5 | **Send note** closes the round and returns control to the agent (decision `changes_requested`). The agent edits and calls `review_document` again on the same path, which opens **round 2** linked to round 1. | Keeps the tool contract "one call, one decision". A review that stays open while the agent works would need a second wait/resume protocol. |
| D6 | **Reject** is terminal and distinct from Send note: the agent must not continue with this document and must report back (or ask what to do). | Plannotator merges the two ("deny = feedback"); the user asked for both, so they mean different things. |
| D7 | **Approve** with annotations or a note present is stored as `approved_with_note`. | Same rule as Plannotator's `approved-with-notes`: content the reviewer left is never silently dropped. |
| D8 | Annotations are **saved to the server as they are made** (not only on decision). | Reload-safe, phone and desktop see the same draft, and the decision call is small. |
| D9 | Reviews are a **separate table and event type**, shown in the inbox next to question cards, not encoded as question cards. | A review has content, annotations and rounds; squeezing it into `questions` would bend that model. The inbox list just merges two kinds of row. |
| D10 | Push uses the **existing APNs notifier**; ntfy is an optional extra channel set by env. | APNs already reaches the phone with deep links; ntfy helps on the desktop and when APNs is not configured. |
| D11 | Default `attention` for reviews is `buzz`. | A review always blocks an agent (that is the point of the tool); a silent review would be forgotten. The agent may pass `badge` or `silent`. |

## 5. Review lifecycle

```
agent: review_document(path or content)
  └─ proxy: read + check file ─► POST /api/reviews ─► server: insert (or reattach) review
                                                        ├─ hub: review.created  (iOS inbox, WS)
                                                        └─ push: alert "Review: <title>" ─► phone
  └─ proxy: loop GET /api/reviews/{id}/wait (60 s polls, progress pings)

user: opens /r/{id} (push tap, inbox row, VVTerm button, desktop)
  ├─ selects text → Comment | Delete            POST   /api/reviews/{id}/annotations
  ├─ heading menu → Delete section              POST   /api/reviews/{id}/annotations
  ├─ edits / removes an annotation              PATCH / DELETE …/annotations/{aid}
  └─ decides: Approve | Approve with note | Send note | Reject
                                                POST   /api/reviews/{id}/decision
server: status=decided, freezes annotations, hub: review.updated, badge update
proxy: wait returns → tool result {decision, note, annotations, feedback, instruction}
agent: approved → go on · changes_requested → edit, call again (round 2) · rejected → stop
```

States of a review: `open` → `decided` (with one of four decisions), or `open` → `superseded`
(the same session sent a newer version of the same path before a decision; the old round
closes without a decision and its page says so, linking to the new round).

**Reattach and rounds.** `POST /api/reviews` looks for the newest review with the same
`machine`, `cwd` and `path` (or, for content-only reviews, the same `title`):

| Newest match | Same content hash? | Result |
|---|---|---|
| none | – | new review, round 1 |
| `open` | yes | return it (a resumed or retried call reattaches; no second push) |
| `open` | no | mark it `superseded`, new review with `round+1`, `previous_review_id` set |
| `decided` within 24 h (`model.ReattachWindow`) | yes | return it: the wait finishes at once with the stored decision |
| `decided` | no, or older than 24 h | new review with `round+1`, `previous_review_id` set |

## 6. User-facing features

### 6.1 Open a document

- The agent calls `review_document` with `path` (the normal case) or `content` (for text that
  is not a file, e.g. a plan held in memory), plus `title` and `summary`.
- The user opens it from: the push notification, the iOS inbox row, a VVTerm button the agent
  prints, or any browser that reaches the server. A plain `GET /r/` lists open reviews (and
  recent decided ones) for the desktop.
- The page shows: title, path, app · machine, round N (with a link to round N−1), the agent's
  summary, the rendered document, and a table of contents built from headings (collapsible on
  the phone).

### 6.2 Comment

- Select text inside one or more blocks → a popover with **Comment** and **Delete**. Comment
  opens a text field; saving creates a `comment` annotation anchored to the selection.
- Tap (phone) or click the margin of a block → **Comment on block** (the whole block is the
  quote).
- A **general note** field at the bottom is the `note` that goes with the decision (it is not
  an annotation; Plannotator's `GLOBAL_COMMENT` maps to it).
- Annotations show as highlights in the text (yellow for comments, red strike-through for
  deletions) and in a list (side panel on desktop, bottom sheet on the phone); tapping one
  scrolls to it; each can be edited or removed while the review is open.

### 6.3 Delete sections

- **Delete selection:** the popover's **Delete** marks the selected text for removal
  (`deletion` annotation, optional reason in `body`).
- **Delete section:** each heading has a menu with **Delete section**, which marks the heading
  and every block up to the next heading of the same or higher level (`start_block` …
  `end_block`). The whole range is drawn struck through.
- Deletions are instructions to the agent ("Remove this"), not edits: the document text is
  never changed by the server.

### 6.4 Decide

| Button | Decision stored | Needs | Agent is told |
|---|---|---|---|
| **Approve** | `approved`, or `approved_with_note` when there is a note or any annotation (D7) | nothing | proceed |
| **Approve with note** | `approved_with_note` | a note (the field opens if empty) | proceed; the note and annotations are guidance, not change requests |
| **Send note** | `changes_requested` | a note or at least one annotation | address every annotation and the note, edit the document, call `review_document` again on the same path |
| **Reject** | `rejected` | confirmation; note optional | stop work on this document; report back to the user (or ask what to do) and do not proceed |

The first decision wins (409 to a second one, as with answers). After a decision the page turns
read-only and shows the decision, the note, who decided (`web`, `ios`, `terminal`) and when.

## 7. Data model

### 7.1 SQLite (added to `store`, created with `CREATE TABLE IF NOT EXISTS`)

```sql
CREATE TABLE IF NOT EXISTS reviews (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id         TEXT    NOT NULL,
  task_id            INTEGER,                    -- CLAUDIO_TASK_ID of the asking session
  machine            TEXT    NOT NULL,
  cwd                TEXT    NOT NULL,
  app                TEXT    NOT NULL,           -- derived from cwd like questions.app
  path               TEXT    NOT NULL DEFAULT '',-- as resolved on the agent's machine; display + reattach only
  title              TEXT    NOT NULL,
  summary            TEXT    NOT NULL DEFAULT '',
  attention          TEXT    NOT NULL DEFAULT 'buzz',
  content            TEXT    NOT NULL,           -- the markdown, immutable per row
  content_sha256     TEXT    NOT NULL,
  round              INTEGER NOT NULL DEFAULT 1,
  previous_review_id INTEGER REFERENCES reviews(id),
  status             TEXT    NOT NULL,           -- open | decided | superseded
  decision           TEXT,                       -- approved | approved_with_note | changes_requested | rejected
  note               TEXT    NOT NULL DEFAULT '',
  decided_source     TEXT,                       -- web | ios | terminal
  created_at         INTEGER NOT NULL,           -- unix ms, like the other tables
  decided_at         INTEGER
);
CREATE INDEX IF NOT EXISTS reviews_status   ON reviews(status);
CREATE INDEX IF NOT EXISTS reviews_reattach ON reviews(machine, cwd, path);

CREATE TABLE IF NOT EXISTS review_annotations (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  review_id    INTEGER NOT NULL REFERENCES reviews(id) ON DELETE CASCADE,
  kind         TEXT    NOT NULL,                 -- comment | deletion
  start_block  TEXT    NOT NULL,                 -- block id, e.g. "b12"
  end_block    TEXT    NOT NULL,                 -- same as start_block unless the range spans blocks
  start_offset INTEGER NOT NULL,                 -- UTF-16 offset into start_block's text (-1 = whole block)
  end_offset   INTEGER NOT NULL,                 -- UTF-16 offset into end_block's text  (-1 = whole block)
  quote        TEXT    NOT NULL,                 -- the selected text, as the reviewer saw it
  line_start   INTEGER NOT NULL,                 -- source lines (1-based) covered, from the blocks
  line_end     INTEGER NOT NULL,
  body         TEXT    NOT NULL DEFAULT '',      -- comment text, or optional reason for a deletion
  source       TEXT    NOT NULL,                 -- web | ios
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS review_annotations_review ON review_annotations(review_id);
```

- `tasks.WaitingForAnswer` gains `OR EXISTS(SELECT 1 FROM reviews r WHERE r.task_id=t.id AND
  r.status='open')`, so a task waiting on a review is left alone by the reaper.
- `Store.OpenCount` (the app badge) adds open reviews.
- Annotation writes are refused (409) once the review is not `open`.
- `DELETE /api/reviews/{id}` removes a decided or superseded review (cascade); an open one gets
  409, like questions.
- Limits: content ≤ 1 MiB (the review-create route reads up to 2 MiB of JSON), ≤ 500 annotations
  per review, body ≤ 16 KiB, note ≤ 32 KiB, title ≤ 200 chars.

### 7.2 Go / JSON shapes (`internal/model`)

```go
type Review struct {
    ID               int64              `json:"id"`
    SessionID        string             `json:"session_id"`
    TaskID           *int64             `json:"task_id,omitempty"`
    Machine          string             `json:"machine"`
    Cwd              string             `json:"cwd"`
    App              string             `json:"app"`
    Path             string             `json:"path,omitempty"`
    Title            string             `json:"title"`
    Summary          string             `json:"summary"`
    Attention        string             `json:"attention"`
    Round            int                `json:"round"`
    PreviousReviewID *int64             `json:"previous_review_id,omitempty"`
    Status           string             `json:"status"`             // open | decided | superseded
    Decision         string             `json:"decision,omitempty"` // ReviewDecision*
    Note             string             `json:"note,omitempty"`
    DecidedSource    string             `json:"decided_source,omitempty"`
    Stale            bool               `json:"stale"`              // asking session sent no heartbeat for StaleAfter
    AnnotationCount  int                `json:"annotation_count"`
    URL              string             `json:"url"`                // http://<base>/r/<id>
    CreatedAt        time.Time          `json:"created_at"`
    DecidedAt        *time.Time         `json:"decided_at,omitempty"`
    // Only on GET /api/reviews/{id}:
    Content          string             `json:"content,omitempty"`
    Blocks           []ReviewBlock      `json:"blocks,omitempty"`
    Annotations      []ReviewAnnotation `json:"annotations,omitempty"`
}

type ReviewBlock struct {
    ID        string `json:"id"`         // "b0", "b1", … in document order
    Kind      string `json:"kind"`       // heading | paragraph | list | code | table | quote | rule | html
    Level     int    `json:"level,omitempty"` // heading level
    LineStart int    `json:"line_start"`
    LineEnd   int    `json:"line_end"`
    HTML      string `json:"html"`       // goldmark output, raw HTML escaped
}

type ReviewAnnotation struct {
    ID          int64     `json:"id"`
    ReviewID    int64     `json:"review_id"`
    Kind        string    `json:"kind"` // comment | deletion
    StartBlock  string    `json:"start_block"`
    EndBlock    string    `json:"end_block"`
    StartOffset int       `json:"start_offset"`
    EndOffset   int       `json:"end_offset"`
    Quote       string    `json:"quote"`
    LineStart   int       `json:"line_start"`
    LineEnd     int       `json:"line_end"`
    Body        string    `json:"body,omitempty"`
    Source      string    `json:"source"`
    CreatedAt   time.Time `json:"created_at"`
    UpdatedAt   time.Time `json:"updated_at"`
}

type CreateReviewRequest struct {
    Session   Session `json:"session"`
    TaskID    *int64  `json:"task_id,omitempty"`
    Path      string  `json:"path,omitempty"`
    Title     string  `json:"title"`
    Summary   string  `json:"summary"`
    Attention string  `json:"attention"`
    Content   string  `json:"content"`
}

type ReviewDecisionRequest struct {
    Decision string `json:"decision"` // approved | approved_with_note | changes_requested | rejected
    Note     string `json:"note,omitempty"`
    Source   string `json:"source"`   // web | ios | terminal
}
```

`Blocks` are computed on read from `content` (cheap, deterministic; not stored). Line numbers in
annotations are copied from the blocks when the annotation is created so the agent's feedback
never depends on re-rendering.

## 8. HTTP routes and WebSocket events

All on the existing mux in `internal/api` (new file `reviews.go`), JSON as everywhere else.

| Method & path | Caller | Does |
|---|---|---|
| `POST /api/reviews` | proxy, CLI | create or reattach (section 5); 200 with the `Review` (no content). Publishes `review.created` and pushes only when a row was inserted |
| `GET /api/reviews?status=open\|decided&limit=` | iOS, page `/r/` | list, newest first, without content |
| `GET /api/reviews/{id}` | page, iOS | one review with `content`, `blocks`, `annotations` |
| `GET /api/reviews/{id}/wait?timeout=` | proxy | long-poll like `/api/wait`: returns `{"done":bool,"review":Review,"feedback":string}` as soon as the status is not `open`, or `done:false` at the timeout (≤ `MaxWait`) |
| `POST /api/reviews/{id}/annotations` | page | add; 409 when not open, 422 when invalid |
| `PATCH /api/reviews/{id}/annotations/{aid}` | page | change `body` (anchors are immutable) |
| `DELETE /api/reviews/{id}/annotations/{aid}` | page | remove |
| `POST /api/reviews/{id}/decision` | page, iOS, proxy (terminal) | decide; 409 with the stored review when already decided, 422 for a decision missing what it needs (6.4) |
| `DELETE /api/reviews/{id}` | iOS | remove a decided or superseded review |
| `GET /r/` | browser | HTML list of open and recent reviews |
| `GET /r/{id}` | browser, WKWebView | the review page (one embedded HTML file) |
| `GET /r/assets/{file}` | browser | embedded `review.js`, `review.css`, content-hashed names, long cache |

The `feedback` string is built by one function, `review.Feedback(review, annotations)`, used by
the wait route and by the CLI, so every caller sees the same text (section 9.3).

WebSocket (`/ws`): `model.Event` gains `Review *Review` and `ReviewAnnotation *ReviewAnnotation`
and these types:

- `review.created`, `review.updated` (decision, supersede), `review.deleted`;
- `review.annotation.created`, `.updated`, `.deleted` (lets a second open device, or the iOS
  list's annotation count, follow along).

The web page itself does not need the socket in the first release: it is the only writer while
the user looks at it, and it re-fetches on focus. (Live sync is an extra, section 15.)

## 9. MCP tool contract (claudio-proxy)

### 9.1 `review_document`

Description (abridged): *Open a markdown document for the user's review in Claudio (phone and
browser) and wait for the decision. Use this for every spec or plan review instead of
plannotator-review.sh. Before calling, print the review is being opened; the call blocks until
the user decides. Act on the result's `instruction` exactly. If `pending=true`, call again with
the same arguments to keep waiting. After a restart, calling again with the same path
reattaches.*

```go
type ReviewInput struct {
    Path      string `json:"path,omitempty"      jsonschema:"markdown file to review, absolute or relative to the session's directory"`
    Content   string `json:"content,omitempty"   jsonschema:"markdown to review when it is not a file; path is then only a label"`
    Title     string `json:"title,omitempty"     jsonschema:"short title; defaults to the document's first heading or file name"`
    Summary   string `json:"summary"             jsonschema:"2-4 sentences: what the document is and what to look at"`
    Attention string `json:"attention,omitempty" jsonschema:"buzz (default), badge or silent"`
}

type ReviewOutput struct {
    ReviewID    int64           `json:"review_id"`
    URL         string          `json:"url"`
    Round       int             `json:"round"`
    Decision    string          `json:"decision,omitempty"` // approved | approved_with_note | changes_requested | rejected
    Note        string          `json:"note,omitempty"`
    Annotations []AnnotationOut `json:"annotations,omitempty"`
    Feedback    string          `json:"feedback,omitempty"`    // markdown, section 9.3
    Instruction string          `json:"instruction,omitempty"` // one sentence per decision, table 6.4
    Source      string          `json:"source,omitempty"`      // web | ios | terminal
    Pending     bool            `json:"pending"`
    Message     string          `json:"message,omitempty"`
}

type AnnotationOut struct {
    Kind  string `json:"kind"`  // comment | deletion
    Lines string `json:"lines"` // "40" or "40-44"
    Quote string `json:"quote"`
    Body  string `json:"body,omitempty"`
}
```

Behaviour: exactly the `ask_question` loop (`Wait` every `PollEvery`, a progress notification
per poll, `pending: true` after `MaxBlock` = 20 h). The first progress message, and the
`Message` on a pending result, carry the URL so the agent can print it.

### 9.2 `record_review_decision`

For a decision the user types in the terminal (mirrors `record_answer`):
`{review_id, decision, note}` → `POST /api/reviews/{id}/decision` with `source: "terminal"`;
`conflict: true` with the stored decision when the page decided first.

### 9.3 Feedback text

Modeled on Plannotator's `exportAnnotations`, so the agent instructions written for it keep
working:

````markdown
# Document Feedback — round 2, changes requested

docs/superpowers/specs/2026-12-22-foo-design.md

## Note
<the general note>

## 1. Remove this (lines 40-44)
```
<quoted text>
```
Reason: <body, if any>

## 2. Feedback on: "<quote>" (line 12)
> <comment>
````

Entries are in document order. Approvals with nothing attached give
`Approved — no notes.`

### 9.4 Path rules (enforced in the proxy, D1)

- `path` is resolved against the session's cwd, then `filepath.EvalSymlinks`.
- The real path must be under the session's cwd or under `~/c` (the apps folder). Anything else
  (`~/.ssh`, `/etc`, another user's home) is refused with an error naming the rule.
- Regular file, extension `.md`, `.markdown`, `.mdx` or `.txt`, ≤ 1 MiB, valid UTF-8.
- `content` bypasses the file checks (the agent already holds the text) but has the same size
  limit.
- The server stores the path only as a label and reattach key; it never opens it.

### 9.5 CLI

`claudio review <file> [--title T] [--summary S] [--no-wait] [--json]` in `cmd/claudio`, the same
client code, for scripts and non-MCP agents. It prints the URL on stderr and, with `--json`, the
`ReviewOutput` on stdout; exit 0 for approvals, 2 for `changes_requested`, 3 for `rejected`.
This is the drop-in replacement for `plannotator-review.sh --gate --json`.

## 10. UI surface

### 10.1 Web page (`/r/{id}`, served by claudio-server)

- One HTML file, `review.js` (≈ 600 lines, no framework) and `review.css`, embedded with
  `go:embed` in `internal/api/reviewui/`. Light and dark from `prefers-color-scheme`.
- Layout: header (title, path, app · machine, round, status); document column; annotation list
  (right panel ≥ 900 px, bottom sheet below that); sticky footer with the note field and the four
  buttons (Reject separated and red, Approve primary).
- Selection anchoring: on `selectionchange`, map the DOM range to `(block id, UTF-16 offset)`
  using each block element's `data-block` and its `textContent`; restore highlights by walking
  text nodes. Plannotator's web-highlighter metadata is not needed because blocks are static.
- Touch: selection popover sits above the native iOS selection menu; a block's margin tap is
  the touch fallback for "comment on block" and the heading menu for "delete section".
- Keyboard (desktop, in scope for the first release): `c` comment on selection, `d` delete
  selection, `j`/`k` next/previous annotation, `n` focus the note, `⌘↵` Send note, `⌘⇧↵` Approve,
  `Esc` close popovers.
- Security headers on every `/r/` response:
  `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'`,
  `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`. No inline scripts, so the
  CSP holds; document HTML is goldmark's escaped output, never `innerHTML` of raw markdown.
- Remote images in the document are not loaded (CSP `img-src`); their alt text is shown.

### 10.2 iOS app

- **Inbox**: open reviews appear in Pending with a document icon, title, app · machine, round
  and annotation count; decided ones in Answered. Swipe to delete a decided review.
- **Review screen**: a `WKWebView` on `<server base URL>/r/{id}` (the base URL the app already
  uses), so the app needs no annotator of its own in the first release. The page knows it is
  inside the app from a `?client=ios` query and records `source: "ios"`.
- **Push**: `PushPayload` gains `review_id`; tapping the alert opens the review screen.
- `ClaudioCore`: `Review`, `ReviewAnnotation` models, `APIRoutes` for the new routes, decoding
  tests.

### 10.3 Links the agent prints (vvterm-links convention)

The proxy's progress message and the CLI print the LAN URL and its Tailscale twin, each alone in
its own fenced block with a label:

```
http://192.168.1.1:4610/r/42#vvterm=Spec%20review
```

```
http://100.113.180.3:4610/r/42#vvterm=Spec%20review
```

One-time setup: add `192.168.1.1:4610` and `100.113.180.3:4610` to VVTerm's "Open in VVTerm"
host list so these become buttons. The page does not use `vvterm.send()` (the decision goes
straight to the server, no paste needed).

## 11. Security

- **Reach**: unchanged. claudio-server listens on 127.0.0.1; Caddy exposes it only on the LAN
  address, WARP and Tailscale. No Cloudflare tunnel. Today's `review.chiq.me` is public behind
  whatever protects it; the new page is strictly more private.
- **Auth**: none, same as the inbox (D4). If a public route is ever added, it must sit behind
  Cloudflare Access (as other chiq.me apps) or a per-review random token in the URL; the routes
  are shaped so a token check can be added in one middleware.
- **Who can read documents**: anyone who can reach port 4610, i.e. the user's devices. Content
  is stored in `data/claudio.db`, which is already in the server's SQLite backup list; reviews
  older than 90 days that are decided are pruned with their annotations (a daily sweep in the
  server) to keep the database small and limit what lingers.
- **Path rules**: section 9.4; the server never reads the filesystem for reviews.
- **Untrusted content**: goldmark with raw HTML disabled; CSP without inline script; no remote
  images; links open with `rel="noopener noreferrer"` in a new tab.
- **CSRF**: the decision and annotation routes require `Content-Type: application/json`, which a
  cross-site form cannot send without a CORS preflight the server never approves.
- **WebSocket**: `/ws` keeps `InsecureSkipVerify` because the page does not use it; if live sync
  is added for browsers, set `OriginPatterns` to the two server addresses.

## 12. RAM and process footprint versus Plannotator

| | Plannotator today | Claudio review |
|---|---|---|
| Processes per review | one `plannotator annotate` (Bun), plus ssh when remote | none |
| Memory per open review | 15–26 MB RSS measured | one SQLite row + content (≤ 1 MiB on disk, not held in RAM) and one goroutine per waiting long-poll (KBs) |
| Forgotten reviews | each keeps its process and a port (4 of 5 open today are stale rounds of one spec) | rows; a newer round supersedes the old one automatically |
| Concurrency limit | 20 ports (exit 75) | none in practice |
| Binary on disk | 179 MB | +goldmark and ≈50 KB of assets in the existing `claudio-server` |
| Extra always-on processes | `plannotator-router` (5 MB) | none |
| Remote sessions | scp the file to the macmini, ssh, stream JSON back | the proxy posts the content over HTTP it already uses |

Expected growth of `claudio-server` RSS: under 2 MB (goldmark plus rendering a document on
request; nothing is cached).

## 13. Migration and coexistence with the Plannotator flow

1. Until the cutover milestone, nothing changes: `plannotator-spec-review.md` stays the rule.
2. Cutover (milestone M7, a task in the `agents-configs` app): rewrite the reference so that
   when the claudio MCP server is available the agent commits the spec and calls
   `review_document` **in the foreground** (it blocks like `ask_question`), prints the links,
   and acts on `instruction`. Task mode needs no `ask_question`: the open review already puts
   the task in `waiting_for_answer` and reaches the phone. `plannotator-review.sh` stays the
   fallback when claudio is unreachable and the tool for what Claudio does not do (HTML, URLs,
   folders, code review).
3. Decommissioning Plannotator's router and ports is not part of this spec; it is the user's
   call after some weeks without use.
4. No data migration: past Plannotator decisions stay in Plannotator's archive.

## 14. Testing strategy

- **Store** (`internal/store/reviews_test.go`): create; reattach on same content; supersede on
  new content while open; new round after a decision; decided-within-24 h returns the decision;
  first decision wins; annotation writes refused after a decision; cascade delete; open review
  makes its task `waiting_for_answer`; `OpenCount` includes reviews; migration on an existing
  database.
- **Render** (`internal/review/render_test.go`): block split and line ranges for headings,
  lists, fences, tables; raw `<script>` and `<img onerror>` come out escaped; section range for
  "delete section" (next heading of same or higher level).
- **Feedback export**: golden files for each decision, ordering by document position, multi-line
  quotes inside fences (a quote containing ``` uses a longer fence).
- **API** (`internal/api/reviews_test.go`, `httptest` like the existing tests): each route's
  status codes (409, 422, 404), body size limits, wait wakes on decision through the hub, events
  published, push called once per new review, `/r/{id}` served with the CSP headers and
  `/r/assets` with the right content types.
- **Proxy** (`internal/proxy/review_test.go`, fake server like `proxy_test.go`): path rules
  (outside roots, symlink escape, binary, too big, wrong extension), content mode, pending after
  `MaxBlock`, reattach on a second call, `record_review_decision` conflict.
- **iOS** (`ClaudioCoreTests`): decoding `Review`, push payload with `review_id`, routes.
- **Manual / e2e** (add to `docs/e2e.md`): open a real spec from the PC, annotate on the phone
  and on desktop Chrome (chrome-devtools CLI for a scripted pass: select, comment, delete
  section, each decision), check the agent result and the round-2 link.

## 15. Suggested extra features (prioritized)

✅ = in scope for the first release (milestones M1–M6); the rest are later, in priority order.

| Priority | Feature | Notes |
|---|---|---|
| ✅ | **Server-side drafts** | D8: annotations saved as made, reload- and device-safe (Plannotator has `/api/draft`). |
| ✅ | **Review history** | Comes with the tables: Answered tab in iOS and `/r/` list; each round links to the previous one. |
| ✅ | **Keyboard shortcuts** | Section 10.1; a few lines of JS. |
| ✅ | **Delete whole section** | Part of the requested delete feature (6.3). |
| 1 | **Diff between rounds** | Round N shows what changed since round N−1 (line diff of `content`, added/removed highlighting) and which earlier annotations were addressed. Plannotator has version history and diff; it is the most useful thing after the core, because every Send note produces a round 2. |
| 2 | **Suggested replacements** | A third annotation kind, `replacement`, with the proposed text; feedback prints "Replace … with …". Small change to the model and export. |
| 3 | **Voice comments through mema** | In the iOS review screen, a mic button (existing `MicButton`/`LiveDictation`) fills the comment or note field; the page asks the app through a `WKScriptMessageHandler` ("dictate") so the mema token never reaches the page. |
| 4 | **Reviewer templates / quick labels** | One-tap chips such as "Clarify", "Too complex", "Out of scope", "Needs test" that add a comment with a preset tip (Plannotator's quick labels). Stored as a small JSON setting on the server. |
| 5 | **Due reminders** | A review open for more than N hours (default 4) re-sends a push once, and the inbox shows its age; a task blocked on a review shows it on the graph. |
| 6 | **Threaded replies** | `in_reply_to` on annotations; useful when the agent answers a comment in round 2 instead of changing the doc ("I kept this because…"), which needs the agent to post replies (a `reply_to_review` tool). |
| 7 | **Native iOS annotator** | SwiftUI screen on the same `blocks` JSON, for offline reading and better text selection than WKWebView. |
| 8 | **Offline queue** | Only meaningful with the native screen: annotations and the decision made while away from LAN/WARP are queued and sent when the server is reachable again. |
| 9 | **Live multi-device sync** | The page subscribes to `/ws` (with `OriginPatterns`) and applies `review.annotation.*` events. |
| 10 | **Multi-document reviews** | One review over several files (a spec and its plan, or a folder), a tab per document, one decision. Changes the content column into a `review_documents` table. |
| 11 | **Mermaid / diagrams and images** | Render ```mermaid fences and local images (sent by the proxy as attachments). |
| 12 | **Export approved document** | Send the approved version to narratey or the iPad reader with one button (existing skills). |

Explicitly not suggested: share links to external services (privacy rule), AI chat inside the
review (the agent is already on the other end), code/PR review (Plannotator does it well and it
is a different product).

## 16. Milestones (each one task, in order)

| # | Milestone | Contents | Done when |
|---|---|---|---|
| M1 | Store and model | `model.Review*`, tables, migrations, create/reattach/rounds/supersede, annotations CRUD, decision first-wins, `waiting_for_answer` and `OpenCount` changes, pruning sweep | store tests pass, `go vet ./...` clean |
| M2 | Render and feedback | `internal/review`: goldmark blocks with line ranges and section ranges, `Feedback()` export | render and golden tests pass |
| M3 | HTTP API, events, push | `internal/api/reviews.go` routes, wait long-poll, hub events, APNs alert with `review_id`, optional ntfy (`CLAUDIO_NTFY_URL`, `CLAUDIO_NTFY_TOPIC`) | API tests pass; curl walkthrough in `docs/e2e.md` |
| M4 | Web review page | embedded `/r/` list and `/r/{id}` page: render, select → comment/delete, delete section, annotation list, note, four decisions, read-only after decision, shortcuts, CSP | manual pass on desktop and phone recorded in `docs/e2e.md` |
| M5 | MCP tool and CLI | `review_document`, `record_review_decision`, path rules, `claudio review` CLI with exit codes | proxy tests pass; a real session reviews a file from the PC |
| M6 | iOS | models, routes, inbox rows, WKWebView review screen, push deep link, Answered history | `swift test` (ClaudioCore) passes; deployed to the phone |
| M7 | Cutover (in `agents-configs`) | rewrite `reference/plannotator-spec-review.md` as in section 13; add the VVTerm host entries | next spec review in a task runs through `review_document` |

Later milestones follow the priority list in section 15, one feature per task, starting with
the diff between rounds.

## 17. Open points for the review of this spec

- D5/D6: is "Send note returns control and opens round 2" right, or should Send note keep the
  review open and let the agent continue while the user keeps reviewing?
- D11: `buzz` by default, or `badge` like the current task-mode instructions?
- Retention: 90 days for decided reviews, or keep forever?
