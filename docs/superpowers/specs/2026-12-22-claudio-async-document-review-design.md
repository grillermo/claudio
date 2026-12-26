# Claudio Async Document Review — Design

Date: 2026-12-22 · Status: proposed · Task: #135

## 1. Summary

This spec redesigns Claudio's in-house Plannotator clone around an **asynchronous, non-blocking**
workflow. An earlier spec
([2026-12-22-claudio-document-review-design.md](2026-12-22-claudio-document-review-design.md),
task #95) moved Plannotator's UI and storage into `claudio-server`, but kept Plannotator's
blocking model: an agent session stayed alive on a long-poll (`GET /api/reviews/{id}/wait`)
waiting for the user to decide.

In this async design, **no agent or binary waits for the user**:

1. An agent creates or updates a document, calls a non-blocking MCP tool (`create_review`),
   and finishes its turn/task immediately.
2. `claudio-server` stores the document and sends an APNs push notification to the user's phone.
3. Tapping the notification opens the document **inside the Claudio iOS app** in a `WKWebView`
   serving `/r/{id}?client=ios`.
4. The user selects a single word or any arbitrary span of text to attach a **comment** or mark
   it for **deletion** (or deletes a whole section), and chooses one of four decisions:
   **Approve as is**, **Approve with a note**, **Send feedback**, or **Reject**.
5. The decision is stored in `claudio-server` and wired directly into Claudio's task/orchestrator
   system:
   - **Approve / Approve with note** marks the originating task approved (recording the note if
     present).
   - **Send feedback** queues a **revision task** whose prompt carries the annotations, note, and
     original document. When the runner finishes that revision task, the updated document is
     published as the next version of the same review and sends a new push notification
     describing what changed.
   - **Reject** closes the review and records the reason on the originating task.

### What is reused vs. what changes from the earlier blocking spec

| Area | Reused from task #95 spec | Changed in this async spec |
|---|---|---|
| Storage & rendering | `reviews` and `review_annotations` SQLite tables; server-side `goldmark` rendering (GFM, raw HTML off) into blocks with source line ranges | Adds `review_versions` (or version chain), `revision_task_id`, `change_summary`, `diff_summary`, and task approval columns (`approval_status`, `approval_note`, `approved_at`). Review states expand to `draft \| open \| decided \| revising \| superseded`. |
| Web UI | Plain HTML + vanilla JS + CSS embedded with `go:embed` at `/r/{id}`; CSP headers; four decisions; server-side annotation drafts | Touch-first arbitrary text-range selection (word or span) inside iOS `WKWebView`, version switcher & diff banner for round 2+, `revising` banner linking to the active revision task. |
| MCP tool | Proxy reads the file (server never touches the filesystem); same path allowlist & 1 MiB limit | Replaces blocking `review_document` + `/api/reviews/{id}/wait` with non-blocking `create_review` (returns immediately). Removes `record_review_decision` (terminal wait is gone) and removes `waiting_for_answer` tie-in. |
| Decision handling | First-decision-wins (409 on repeat); Plannotator-style markdown feedback export | Server-side decision handler drives Claudio's task system directly: marks linked task approved, spawns an auto-queued revision task on feedback, or records rejection. |
| Push & iOS | Existing APNs `push.Service`; `WKWebView` in iOS app | Adds `PushRoute.review(Int64)` and `review_id` payload key; re-notifies with change summary when a revision task publishes a new version. |

---

## 2. Goals and Non-Goals

### Goals

1. **Zero waiting processes.** Neither an agent session nor a Plannotator binary blocks while the
   user reads and annotates a document.
2. **Arbitrary text selection on iPhone and desktop.** Select a single word, a phrase, a
   multi-block span, or a whole section and attach a **comment** or **deletion** mark.
3. **Four explicit decisions** wired to Claudio's task system: Approve as is, Approve with note,
   Send feedback (spawns a revision task), and Reject.
4. **Closed-loop revisions.** Feedback triggers an unattended revision task; when it finishes,
   the revised document becomes version N+1 of the same review and pushes a notification with a
   change summary/diff.
5. **In-app iOS experience.** Tapping the push notification opens the review directly inside the
   Claudio iOS app (`WKWebView`), with no Safari handoff or `ask_question` workaround.
6. **Minimal RAM footprint.** Everything lives in `claudio-server` (SQLite rows + `go:embed`
   assets), adding no background processes.

### Non-Goals

- Code/PR diff review, HTML/live-site annotation, `:::question` blocks, AI chat inside the
  review, image/diagram annotation (Plannotator stays available for those).
- In-place editing of the document by the reviewer (the reviewer annotates; a revision task
  edits the file).
- Multi-user collaboration, accounts, or public internet hosting (stays on LAN/WARP/Tailscale
  port 4610 behind Caddy).
- Native SwiftUI text-annotation editor in phase 1 (`WKWebView` ships first).

---

## 3. Design Decisions (Simplest Option Recorded)

No true blocker required `ask_question`. These defaults are chosen for simplicity and can be
adjusted during spec review:

| # | Decision | Rationale |
|---|---|---|
| D1 | **One `reviews` row per version, linked by `root_review_id` and `previous_review_id`** (rather than a separate `review_versions` table). | Keeps `/r/{id}`, `review_annotations.review_id`, and `PushRoute.review(id)` simple and immutable per version: annotations always belong to the exact document snapshot they were made on, while `root_review_id` groups the full version history. |
| D2 | **Revision tasks are created directly as `queued` (bypassing `draft` / orchestrator placement)** in the originating task's `app` and `project_id`. | The user just tapped "Send feedback" — making them approve the revision task a second time adds friction. Setting `project_id` (if any) and `status = 'queued'` lets `claudio-runner` pick it up immediately. |
| D3 | **Server computes a lightweight line-diff summary** between `previous_review_id.content` and the new version's `content` (e.g., `+14 / -6 lines across 3 sections`) and combines it with the revision agent's `change_summary` for the push notification. | Works even if the revision agent writes a terse summary, and requires no external diff binary (pure Go line diff). |
| D4 | **Proxy reads the file; server only stores content.** | Agents run on the PC, macmini, or worktrees; the server cannot read arbitrary client paths and needs no filesystem access control. |
| D5 | **Annotations store `(start_block, end_block, start_offset, end_offset)` AND `(quote, prefix, suffix)`** (32 chars of surrounding context). | Offsets give O(1) exact rendering on the immutable version; `quote + prefix/suffix` allow carrying unresolved annotations forward or highlighting them on revised versions even if offsets shift. |
| D6 | **Default `attention` for reviews is `buzz`.** | Reviews are async and meant to be noticed on the phone; agents may pass `badge` or `silent` when appropriate. |
| D7 | **Approve with any annotations or non-empty note is stored as `approved_with_note`.** | Prevents silently dropping reviewer notes/annotations on approval. |
| D8 | **Task approval is recorded via new columns on `tasks` (`approval_status`, `approval_note`, `approved_at`)** rather than overloading `tasks.status`. | A spec-writing task is already `done` when the user approves its spec; a separate `approval_status` (`pending \| approved \| rejected`) works cleanly for both `done` tasks and `draft` tasks (if the linked task is still `draft`, approving the review also transitions it to `queued`). |

---

## 4. Async Lifecycle & State Machine

```
Agent (in task #T)                  claudio-server                    User (Claudio iOS / Web)
──────────────────                  ──────────────                    ────────────────────────
1. Write/commit doc
2. create_review(path,
   task_id=#T, summary) ──POST──►  Insert review (v1, status=open)
   ◄── {review_id, url} ────────   Hub: review.created
3. complete_task(#T)               APNs push ("Review: <title>") ──► Tap notification
   (agent exits!)                                                    Opens WKWebView /r/{id}?client=ios
                                                                     Selects text → Comment / Delete
                                   POST /annotations ◄─────────────  (saved live as draft)
                                                                     Taps one of 4 decisions:
                                   POST /decision ◄────────────────  • Approve → task #T approved
                                                                     • Approve w/ note → approved + note
                                                                     • Reject → review decided(rejected),
                                                                       task #T approval_status=rejected
                                                                     • Send feedback:
                                                                       review.status = revising
                                                                       creates queued revision task #R
                                                                       (linked to review_id & task #T)

Runner picks up task #R
───────────────────────
4. Reads prompt (doc + annotations)
5. Edits & commits doc
6. create_review(path,
   review_id=<prev>,
   change_summary="...") ──POST──► Mark v1 status=superseded
   ◄── {review_id: v2} ─────────   Insert v2 (version=2, status=open,
7. complete_task(#R)               root_review_id=v1, previous=v1)
   (runner merges branch)          Compute diff summary vs v1
                                   APNs push ("Revised (v2): <diff>") ► Tap notification → /r/{v2}
```

### Review States

| State | Meaning | Allowed transitions |
|---|---|---|
| `draft` | Created with `publish: false` (reserved for multi-step preparation or manual staging; normal `create_review` starts in `open`). | `draft` → `open`, `draft` → `superseded` |
| `open` | Ready for the user to read, annotate, and decide. Annotations can be added, edited, and deleted. | `open` → `decided` (Approve, Approve with note, Reject), `open` → `revising` (Send feedback), `open` → `superseded` (new version uploaded before decision) |
| `revising` | User sent feedback (`decision = changes_requested`); annotations are frozen; a revision task (`revision_task_id`) is queued or running. | `revising` → `superseded` (when revision task publishes version N+1), `revising` → `open` (if revision task is cancelled/fails and user clicks "Reopen") |
| `decided` | Terminal decision (`approved`, `approved_with_note`, or `rejected`). Read-only. | Terminal (no further transitions; a new review for the same path starts a new version chain or links via `previous_review_id`) |
| `superseded` | Replaced by a newer version (`next_review_id` points to vN+1). Read-only; UI displays a banner linking to the latest version. | Terminal |

---

## 5. Text-Range Annotations (Comments & Deletions)

### Anchor Representation

Every rendered markdown document is split by `goldmark` into deterministic top-level blocks
(`b0`, `b1`, …), each carrying `data-block="bN"` and source `line_start`..`line_end`.

An annotation stores **dual anchors**:

1. **Exact block/offset anchor** (for fast, exact highlighting on the immutable snapshot):
   - `start_block`, `end_block` (e.g. `"b4"` to `"b4"`, or `"b4"` to `"b7"` for multi-block / section)
   - `start_offset`, `end_offset`: UTF-16 code-unit offsets into `block.textContent` (matches JS
     `Range` / `String.prototype.length` natively). `-1` means whole block.
   - `line_start`, `line_end`: 1-based source markdown line numbers from the blocks.
2. **Text-quote anchor** (robust across document revisions, modeled on W3C Web Annotation
   `TextQuoteSelector`):
   - `quote`: exact selected text as seen by the reviewer.
   - `prefix`: up to 32 characters immediately preceding `quote` in the block.
   - `suffix`: up to 32 characters immediately following `quote` in the block.

When viewing a newer version (v2), if the user toggles "Show previous round's annotations", the
UI can re-anchor v1 annotations onto v2 by searching for `quote` disambiguated by `prefix`/`suffix`,
marking each as *still present* or *addressed/changed*.

### Annotation Kinds

| Kind | How user creates it | Visual treatment | Exported to revision task |
|---|---|---|---|
| `comment` | Select a single word, arbitrary span, or tap block margin → **Comment** | Yellow highlight + margin indicator + entry in annotation drawer | `Feedback on: "<quote>" (lines X-Y)\n> <body text>` |
| `deletion` | Select a single word or arbitrary span → **Delete** (optional reason); or heading menu → **Delete section** (`start_block`..`end_block` covering heading to next heading of same/higher level) | Red background + strikethrough | `Remove this (lines X-Y)\n```\n<quote>\n```\nReason: <body>` |

Annotations are persisted to the server immediately on creation/edit/delete (`POST`/`PATCH`/`DELETE`),
so closing the app or switching between iPhone and desktop never loses work.

---

## 6. The Four Decisions & Task System Wiring

`POST /api/reviews/{id}/decision` is first-decision-wins (returns `409 Conflict` with the stored
review if already `decided` or `revising`).

| Button | `decision` stored | Review `status` | Required input | Effect on Claudio task system |
|---|---|---|---|---|
| **Approve as is** | `approved` (or `approved_with_note` if note/annotations exist, D7) | `decided` | None | If `task_id` is set: sets `tasks.approval_status = 'approved'`, `approved_at = now`. If the task is `draft`, transitions it to `queued`. Publishes `task.updated`. |
| **Approve with note** | `approved_with_note` | `decided` | Non-empty `note` (or ≥1 annotation) | Same as Approve, plus stores `tasks.approval_note = feedback` (the note + any annotations). Publishes `task.updated`. |
| **Send feedback** | `changes_requested` | `revising` | Non-empty `note` or ≥1 annotation | Creates a **revision task** (see below), stores `reviews.revision_task_id`, publishes `task.created` and `review.updated`. |
| **Reject** | `rejected` | `decided` | Confirmation; optional `note` | If `task_id` is set: sets `tasks.approval_status = 'rejected'`, `tasks.approval_note = note`. Does **not** spawn a revision task. Publishes `task.updated`. |

### Revision Task Creation (on "Send feedback")

When the user taps **Send feedback**, `claudio-server` atomically:

1. Freezes the review (`status = 'revising'`, `decision = 'changes_requested'`, `decided_at = now`).
2. Builds a self-contained prompt for the revision task:
   - App & path: `path` (e.g. `docs/superpowers/specs/2026-12-22-foo-design.md`)
   - Instructions: revise the document to address every annotation and the general note; commit
     the updated file on the worktree branch (do not merge, do not push); then call
     `create_review` with `review_id: <id>`, `path: <path>`, and a concise `change_summary`
     describing what changed; finally call `complete_task`.
   - The formatted markdown feedback block (all deletions and comments in document order, with
     line numbers and quotes) plus the general note.
   - If the review was content-only (no `path`), embeds the original markdown in the prompt and
     asks the agent to call `create_review(review_id=<id>, content=<revised>, change_summary=...)`.
3. Inserts a new `Task`:
   - `app`: from `review.app`
   - `project_id`: inherited from the originating `task_id`'s project; once that project is
     `done`, a project that follows up on it instead (one already open for that, else a new
     "Follow-up to \<title\>" project linked to it), so the revision is never left projectless
   - `kind`: `TaskKindTask` (`"task"`)
   - `title`: `fmt.Sprintf("Revise %s (v%d)", review.Title, review.Version+1)`
   - `status`: `TaskStatusQueued` (`"queued"`), `orchestrator_needed = false` (runs immediately on
     the next runner poll, D2)
4. Saves `reviews.revision_task_id = newTask.ID`.

### Publishing Version N+1 & Re-Notifying

When the revision task runs and calls `create_review(review_id: <prev_id>, path: ..., change_summary: ...)`:

1. `claudio-server` looks up `<prev_id>` (or matches the latest `open`/`revising` review for the
   same `(app, path)` when `review_id` is omitted).
2. Marks `<prev_id>` as `status = 'superseded'`.
3. Computes `diff_summary` by comparing `<prev_id>.content` and the new `content` (added/removed
   line counts + list of modified headings).
4. Inserts the new `reviews` row:
   - `version = prev.version + 1`
   - `root_review_id = prev.root_review_id` (or `prev.id` if v1)
   - `previous_review_id = prev.id`
   - `task_id = prev.task_id` (preserves link to the originating task so eventual approval marks
     the original task approved)
   - `change_summary = req.ChangeSummary`
   - `diff_summary = computedDiffSummary`
   - `status = 'open'`
5. Publishes `review.updated` (for `prev`, now `superseded`) and `review.created` (for the new
   version).
6. Sends an APNs push notification:
   - Title: `Revised (v2): <title>`
   - Subtitle: `<app> · <diff_summary>` (e.g. `claudio · +18 / -7 lines`)
   - Body: `<change_summary>` (truncated to APNs budget)
   - Payload: `{"review_id": <new_id>, "version": 2, "event": "review_revised"}`

---

## 7. Data Model

### 7.1 SQLite Schema (`internal/store`)

```sql
CREATE TABLE IF NOT EXISTS reviews (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  root_review_id     INTEGER REFERENCES reviews(id), -- NULL on v1 (or self), v1's id on v2+
  previous_review_id INTEGER REFERENCES reviews(id),
  version            INTEGER NOT NULL DEFAULT 1,
  session_id         TEXT    NOT NULL DEFAULT '',
  task_id            INTEGER REFERENCES tasks(id),   -- originating task to approve/reject
  revision_task_id   INTEGER REFERENCES tasks(id),   -- task spawned when feedback is sent
  machine            TEXT    NOT NULL DEFAULT '',
  cwd                TEXT    NOT NULL DEFAULT '',
  app                TEXT    NOT NULL,
  path               TEXT    NOT NULL DEFAULT '',
  title              TEXT    NOT NULL,
  summary            TEXT    NOT NULL DEFAULT '',
  change_summary     TEXT    NOT NULL DEFAULT '',    -- agent's summary of what changed in v2+
  diff_summary       TEXT    NOT NULL DEFAULT '',    -- server-computed "+N / -M lines"
  attention          TEXT    NOT NULL DEFAULT 'buzz',
  content            TEXT    NOT NULL,
  content_sha256     TEXT    NOT NULL,
  status             TEXT    NOT NULL,               -- draft | open | decided | revising | superseded
  decision           TEXT,                           -- approved | approved_with_note | changes_requested | rejected
  note               TEXT    NOT NULL DEFAULT '',
  decided_source     TEXT,                           -- web | ios
  created_at         INTEGER NOT NULL,               -- unix ms
  decided_at         INTEGER
);
CREATE INDEX IF NOT EXISTS reviews_status ON reviews(status);
CREATE INDEX IF NOT EXISTS reviews_root   ON reviews(root_review_id);
CREATE INDEX IF NOT EXISTS reviews_path   ON reviews(app, path);

CREATE TABLE IF NOT EXISTS review_annotations (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  review_id    INTEGER NOT NULL REFERENCES reviews(id) ON DELETE CASCADE,
  kind         TEXT    NOT NULL,                     -- comment | deletion
  start_block  TEXT    NOT NULL,                     -- e.g. "b12"
  end_block    TEXT    NOT NULL,
  start_offset INTEGER NOT NULL,                     -- UTF-16 offset (-1 = whole block)
  end_offset   INTEGER NOT NULL,
  quote        TEXT    NOT NULL,
  prefix       TEXT    NOT NULL DEFAULT '',          -- up to 32 chars before quote
  suffix       TEXT    NOT NULL DEFAULT '',          -- up to 32 chars after quote
  line_start   INTEGER NOT NULL,
  line_end     INTEGER NOT NULL,
  body         TEXT    NOT NULL DEFAULT '',
  source       TEXT    NOT NULL,                     -- web | ios
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS review_annotations_review ON review_annotations(review_id);
```

**Task table additions** (via `migrateTasks` column checks):

```sql
ALTER TABLE tasks ADD COLUMN approval_status TEXT NOT NULL DEFAULT '';   -- '' | pending | approved | rejected
ALTER TABLE tasks ADD COLUMN approval_note   TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN approved_at     INTEGER;
```

- `Store.OpenCount()` includes `SELECT COUNT(*) FROM reviews WHERE status='open'` so the iOS
  app badge reflects pending reviews alongside open questions.
- Limits: `content` ≤ 1 MiB (HTTP body cap 2 MiB on create), ≤ 500 annotations per review,
  `body` ≤ 16 KiB, `note` ≤ 32 KiB, `title` ≤ 200 chars.
- Retention: daily sweep prunes `decided` and `superseded` reviews older than 90 days (cascade
  deletes annotations).

### 7.2 Go / JSON Shapes (`internal/model`)

```go
const (
    ReviewStatusDraft      = "draft"
    ReviewStatusOpen       = "open"
    ReviewStatusDecided    = "decided"
    ReviewStatusRevising   = "revising"
    ReviewStatusSuperseded = "superseded"

    ReviewDecisionApproved         = "approved"
    ReviewDecisionApprovedWithNote = "approved_with_note"
    ReviewDecisionChangesRequested = "changes_requested"
    ReviewDecisionRejected         = "rejected"

    ReviewEventCreated = "review_created"
    ReviewEventRevised = "review_revised"
)

type Review struct {
    ID               int64              `json:"id"`
    RootReviewID     *int64             `json:"root_review_id,omitempty"`
    PreviousReviewID *int64             `json:"previous_review_id,omitempty"`
    NextReviewID     *int64             `json:"next_review_id,omitempty"` // populated when superseded
    Version          int                `json:"version"`
    SessionID        string             `json:"session_id,omitempty"`
    TaskID           *int64             `json:"task_id,omitempty"`
    RevisionTaskID   *int64             `json:"revision_task_id,omitempty"`
    Machine          string             `json:"machine,omitempty"`
    Cwd              string             `json:"cwd,omitempty"`
    App              string             `json:"app"`
    Path             string             `json:"path,omitempty"`
    Title            string             `json:"title"`
    Summary          string             `json:"summary"`
    ChangeSummary    string             `json:"change_summary,omitempty"`
    DiffSummary      string             `json:"diff_summary,omitempty"`
    Attention        string             `json:"attention"`
    Status           string             `json:"status"`
    Decision         string             `json:"decision,omitempty"`
    Note             string             `json:"note,omitempty"`
    DecidedSource    string             `json:"decided_source,omitempty"`
    AnnotationCount  int                `json:"annotation_count"`
    URL              string             `json:"url"`
    CreatedAt        time.Time          `json:"created_at"`
    DecidedAt        *time.Time         `json:"decided_at,omitempty"`
    // Populated on GET /api/reviews/{id}:
    Content          string             `json:"content,omitempty"`
    Blocks           []ReviewBlock      `json:"blocks,omitempty"`
    Annotations      []ReviewAnnotation `json:"annotations,omitempty"`
}

type ReviewBlock struct {
    ID        string `json:"id"`
    Kind      string `json:"kind"` // heading | paragraph | list | code | table | quote | rule
    Level     int    `json:"level,omitempty"`
    LineStart int    `json:"line_start"`
    LineEnd   int    `json:"line_end"`
    HTML      string `json:"html"`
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
    Prefix      string    `json:"prefix,omitempty"`
    Suffix      string    `json:"suffix,omitempty"`
    LineStart   int       `json:"line_start"`
    LineEnd     int       `json:"line_end"`
    Body        string    `json:"body,omitempty"`
    Source      string    `json:"source"`
    CreatedAt   time.Time `json:"created_at"`
    UpdatedAt   time.Time `json:"updated_at"`
}
```

---

## 8. HTTP Routes & WebSocket Events

Added to `Server.Handler()` in `internal/api/reviews.go`:

| Method & Path | Caller | Behavior |
|---|---|---|
| `POST /api/reviews` | proxy, CLI | Create a new review (v1) or publish vN+1 when `review_id` is provided (or same `(app, path)` is `open`/`revising`). Idempotent on identical `(app, path, content_sha256)` while `open`. Publishes `review.created` (and `review.updated` if superseding) and sends APNs push. |
| `GET /api/reviews?status=open\|revising\|decided&app=&limit=` | iOS, `/r/` | List reviews (newest first, without `content`/`blocks`). |
| `GET /api/reviews/{id}` | web page, iOS | Full review including `content`, `blocks`, `annotations`, and `next_review_id` if superseded. |
| `GET /api/reviews/{id}/diff` | web page | Line diff against `previous_review_id` (JSON hunks) for the version diff drawer. |
| `POST /api/reviews/{id}/annotations` | web page | Add annotation (`409` if status ≠ `open`, `422` if invalid). |
| `PATCH /api/reviews/{id}/annotations/{aid}` | web page | Update `body` (`409` if status ≠ `open`). |
| `DELETE /api/reviews/{id}/annotations/{aid}` | web page | Delete annotation (`409` if status ≠ `open`). |
| `POST /api/reviews/{id}/decision` | web page, iOS | Record decision (`approved`, `approved_with_note`, `changes_requested`, `rejected`). Executes task-system side effects (approve task / spawn revision task / reject task). Returns updated `Review` (with `revision_task_id` on feedback). `409` if already decided/revising, `422` if required note/annotations missing. |
| `DELETE /api/reviews/{id}` | iOS | Delete a `decided` or `superseded` review (`409` if `open` or `revising`). |
| `GET /r/` | browser | Embedded HTML index of open, revising, and recent decided reviews. |
| `GET /r/{id}` | browser, `WKWebView` | Embedded HTML review page. |
| `GET /r/assets/{file}` | browser, `WKWebView` | Embedded `review.js` and `review.css` (content-hashed, immutable cache). |

### WebSocket Events (`/ws`)

`model.Event` gains `Review *Review` and `ReviewAnnotation *ReviewAnnotation`:

- `review.created` — new review or new version published
- `review.updated` — status/decision changed (`decided`, `revising`, `superseded`)
- `review.deleted` — removed from history
- `review.annotation.created`, `review.annotation.updated`, `review.annotation.deleted`

---

## 9. MCP Tool Contracts (`claudio-proxy`)

### 9.1 `create_review` (Non-Blocking)

Replaces the blocking `review_document` from the earlier spec. Returns immediately.

```go
type CreateReviewInput struct {
    Path          string `json:"path,omitempty"           jsonschema:"markdown file to review, relative to cwd or absolute"`
    Content       string `json:"content,omitempty"        jsonschema:"markdown content when not backed by a file"`
    Title         string `json:"title,omitempty"          jsonschema:"short title; defaults to first heading or filename"`
    Summary       string `json:"summary"                  jsonschema:"2-4 sentences explaining what the document is and what to review"`
    ReviewID      int64  `json:"review_id,omitempty"      jsonschema:"previous review id when publishing a revised version"`
    ChangeSummary string `json:"change_summary,omitempty" jsonschema:"brief summary of what changed in this revision (for v2+)"`
    TaskID        int64  `json:"task_id,omitempty"        jsonschema:"originating task id; defaults to CLAUDIO_TASK_ID"`
    Attention     string `json:"attention,omitempty"      jsonschema:"buzz (default), badge, or silent"`
}

type CreateReviewOutput struct {
    ReviewID int64  `json:"review_id"`
    Version  int    `json:"version"`
    URL      string `json:"url"`
    Status   string `json:"status"` // "open"
    Message  string `json:"message"`
}
```

The tool description instructs the agent: *Commit the document, call `create_review`, print the
returned URL, and finish your turn (or call `complete_task` if in a Claudio task). Do not wait
for approval.*

### 9.2 `get_review` (Optional Inspection)

Allows a revision agent or interactive session to fetch a review's status, annotations, and
formatted feedback if needed: `{review_id}` → `{review, feedback}`.

### 9.3 CLI (`cmd/claudio`)

`claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C] [--json]`
calls the same `POST /api/reviews` endpoint and returns immediately with the review URL and JSON.

---

## 10. Web Page & iOS `WKWebView` Integration

### 10.1 Web Page (`/r/{id}`, served by `claudio-server`)

Embedded in `internal/api/reviewui/` via `go:embed` (plain HTML + vanilla JS + CSS, no npm/build
step, respects `prefers-color-scheme`).

- **Header**: title, path, `app · machine`, version badge (`v2` with dropdown to view v1 or toggle
  diff), status pill (`Open`, `Revising — Task #142`, `Approved`, `Rejected`, `Superseded → v2`).
- **Change banner (v2+)**: displays `change_summary` and `diff_summary`, with a button to toggle
  inline line diff against the previous version.
- **iPhone touch selection UI**:
  - Uses native browser text selection (`selectionchange` debounced ~120 ms) so the user can
    long-press any single word or drag selection handles across an arbitrary span of text.
  - Because iOS's native Copy/Look Up callout appears *above* the selection, the review action
    bar (**Comment** | **Delete**) is docked cleanly as a **floating bottom bar above the
    keyboard / footer** whenever a non-empty selection exists on touch devices (`pointer: coarse`),
    avoiding overlap with iOS's native menu. On desktop (`pointer: fine`), it floats near the
    selection rect.
  - Fallback controls: tapping a block's left gutter offers **Comment on block**; each heading
    has a `⋯` button with **Delete section**.
- **Annotation drawer**: right sidebar on wide screens (≥ 900 px), collapsible bottom sheet on
  iPhone. Lists all comments and deletions in document order; tapping scrolls to and pulses the
  highlight; supports edit and delete while `status == open`.
- **Sticky decision footer**: general note textarea + four buttons (**Approve**, **Approve with
  note**, **Send feedback**, **Reject**). After deciding, the footer becomes a read-only summary
  banner (and for `revising`, shows a live status chip for `revision_task_id`).
- **iOS integration (`?client=ios`)**: hides redundant top-level back/index chrome when embedded
  in the iOS `NavigationStack`, sets `source: "ios"` on annotations and decisions, and posts a
  `window.webkit?.messageHandlers?.claudio?.postMessage({type: "decided", ...})` message so the
  native container can update immediately or pop if desired.

### 10.2 iOS App (`ios/Sources/Claudio` & `ClaudioCore`)

- **`ClaudioCore/Models.swift`**: adds `Review` and `ReviewAnnotation` structs (`Codable`,
  `Identifiable`, `Hashable`, `Sendable`), plus `ReviewStatus` and `ReviewDecision` enums.
- **`ClaudioCore/APIRoutes.swift`**: adds routes for `/api/reviews`, `/api/reviews/{id}`, and
  `/r/{id}?client=ios`.
- **`ClaudioCore/PushPayload.swift`**:
  - Adds `public static func reviewID(from userInfo: [AnyHashable: Any]) -> Int64?`
  - Adds `case review(Int64)` to `PushTarget` and `PushRoute`
  - `PushPayload.route(from:)` checks `reviewID` first (or alongside `questionID`), returning
    `.review(id)`.
- **`Claudio/ReviewWebView.swift`**: a `UIViewRepresentable` wrapping `WKWebView` that loads
  `<serverURL>/r/\(reviewID)?client=ios`, configures `WKScriptMessageHandler` for `claudio`
  events, and handles external links by opening them in Safari (`SFSafariViewController` /
  `UIApplication.shared.open`).
- **`Claudio/InboxView.swift` & `InboxStore.swift`**:
  - Subscribes to `review.created`, `review.updated`, `review.deleted` over the existing `/ws`
    connection and fetches `GET /api/reviews`.
  - Pending tab shows open reviews (with document icon, title, app, version, annotation count)
    and revising reviews (with a spinner/task badge). Answered tab shows decided reviews.
  - Consumes `PushManager.shared.pendingRoute` for `.review(id)` by pushing `ReviewWebView(reviewID: id)`.

---

## 11. Push Payload & Deep Linking

`internal/push/apns.go` gains `NotifyReview(ctx, review, event, openCount)` and
`BuildReviewNotification`:

```json
{
  "aps": {
    "alert": {
      "title": "Review: Async Document Review",
      "subtitle": "claudio · v1",
      "body": "Design spec for non-blocking document review..."
    },
    "badge": 3,
    "sound": "default",
    "thread-id": "claudio"
  },
  "review_id": 42,
  "version": 1,
  "event": "review_created"
}
```

For revisions (`event: "review_revised"`), `title` is `"Revised (v2): <title>"`, `subtitle` is
`"<app> · <diff_summary>"`, and `body` is `<change_summary>`.

Tapping the notification triggers `PushManager.userNotificationCenter(_:didReceive:)` →
`PushPayload.route(from:)` → `PushRoute.review(42)` → `InboxView` navigates directly to
`ReviewWebView(reviewID: 42)`.

---

## 12. Security, Path Rules & RAM Footprint

- **Network & auth**: unchanged from `claudio-server` today — listens on `127.0.0.1:4610`,
  exposed only via Caddy on LAN/WARP (`192.168.1.1:4610`) and Tailscale (`100.113.180.3:4610`).
  No public Cloudflare tunnel.
- **Path rules (enforced in `claudio-proxy`, D4)**: `path` is resolved against `cwd` and
  `filepath.EvalSymlinks`; must reside under `cwd` or `~/c`; regular file; extension in
  `.md`, `.markdown`, `.mdx`, `.txt`; ≤ 1 MiB; valid UTF-8. Server never reads the filesystem.
- **XSS / CSP**: `goldmark` renders with raw HTML disabled; every `/r/` response sends:
  `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'`,
  `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`.
- **CSRF**: all mutating `/api/reviews/*` routes require `Content-Type: application/json`.
- **RAM footprint**: 0 extra processes, 0 waiting goroutines (no long-poll), < 2 MB RSS growth
  in `claudio-server` (goldmark + ~50 KB embedded assets). Compared to Plannotator's 15–26 MB per
  open review + 179 MB binary + 5 MB router.

---

## 13. Coexistence & Migration with Plannotator

1. Until Phase 7, `~/c/agents-configs/reference/plannotator-spec-review.md` remains unchanged.
2. In Phase 7 (cutover task in `agents-configs`), update the reference so agents with the
   `claudio` MCP server commit the spec, call `create_review`, print the review URL, and finish
   (no `plannotator-review.sh`, no `ask_question`, no waiting).
3. `plannotator-review.sh` stays installed as a fallback when `claudio-server` is unreachable and
   for non-markdown use cases (HTML, URLs, folders, code review).

---

## 14. Testing Strategy

- **Store (`internal/store/reviews_test.go`)**: create v1; idempotent re-post of same content;
  publish v2 supersedes v1 and links `root_review_id`/`previous_review_id`; annotations CRUD &
  `409` when not `open`; decision first-wins; task approval columns updated on approve/reject;
  `OpenCount` includes open reviews; 90-day pruning sweep.
- **Render & diff (`internal/review/render_test.go`)**: goldmark block splitting, line ranges,
  raw HTML escaping, section range calculation, `Feedback()` markdown golden tests, line-diff
  summary calculation.
- **API & decision wiring (`internal/api/reviews_test.go`)**: all routes, status codes
  (`409`/`422`/`404`), body limits, WebSocket events, APNs push payloads for `review_created` and
  `review_revised`, end-to-end "Send feedback" → queued revision task creation with prompt
  containing annotations → v2 publish supersedes v1 and re-notifies.
- **Proxy (`internal/proxy/review_test.go`)**: `create_review` non-blocking return, path rules
  (symlink escape, outside roots, wrong ext, >1 MiB), content mode, `review_id` passthrough.
- **iOS (`ClaudioCoreTests`)**: `Review` / `ReviewAnnotation` JSON decoding, `APIRoutes`,
  `PushPayload.route(from:)` returning `.review(id)`.
- **Manual e2e**: open a review from an agent, tap APNs push on iPhone, select a single word and
  a multi-line span in `WKWebView`, add comment + deletion, tap Send feedback, verify revision
  task runs and sends v2 push, tap Approve and verify originating task is marked approved.

---

## 15. Suggested Extra Features

✅ = in scope for Phase 1 (Phases P1–P7); numbered items are later enhancements in priority order.

| Scope | Feature | Notes |
|---|---|---|
| ✅ | **Server-side annotation drafts** | Saved on every add/edit/delete; survives app restarts and device switches. |
| ✅ | **Version history & diff summary** | `v1 → v2` switcher, server-computed diff summary in push, inline diff toggle. |
| ✅ | **Delete whole section** | Heading menu marks heading through next same/higher-level heading. |
| ✅ | **Keyboard shortcuts (desktop)** | `c` comment, `d` delete, `j`/`k` navigate annotations, `⌘↵` send feedback, `⌘⇧↵` approve. |
| 1 | **Carry-forward unresolved annotations** | Re-anchor v1 annotations onto v2 using `quote + prefix/suffix` to show what was addressed. |
| 2 | **Voice comments via mema** | Native `MicButton` in `ReviewWebView` toolbar piping transcription to the web view via `WKScriptMessageHandler`. |
| 3 | **Suggested replacements** | Third annotation kind (`replacement`) with proposed text. |
| 4 | **Quick-label chips** | One-tap preset comments ("Clarify", "Too complex", "Out of scope", "Needs test"). |
| 5 | **Due reminders** | Re-push once if a review stays `open` for > N hours. |
| 6 | **Native SwiftUI annotator** | Offline reading and native iOS text selection on top of the same `blocks` JSON. |

---

## 16. Implementation Phases (One Task per Phase)

| Phase | Title | Scope | Done when |
|---|---|---|---|
| **P1** | Store & model | `model.Review*`, `reviews` + `review_annotations` tables, `tasks` approval columns, store CRUD, version chaining, `OpenCount`, pruning sweep | `go test ./internal/store/... ./internal/model/...` passes |
| **P2** | Render, diff & selection page | `internal/review` (goldmark blocks, line/section ranges, `Feedback()` export, line diff) + embedded `/r/` & `/r/{id}` HTML/JS/CSS with iPhone touch selection bar and CSP | `go test ./internal/review/...` passes + manual desktop/mobile check |
| **P3** | HTTP API, events & push | `internal/api/reviews.go` routes, WS events (`review.*`), APNs `NotifyReview` (`review_created` / `review_revised`) | `go test ./internal/api/... ./internal/push/...` passes |
| **P4** | MCP tool & CLI | `create_review` (non-blocking) + `get_review` in `internal/proxy`, path rules, `claudio review` CLI | `go test ./internal/proxy/...` passes |
| **P5** | Decision-to-task wiring & revisions | Server-side decision handler: approve/reject updates `tasks.approval_*`, feedback spawns queued revision task with formatted prompt, v2 publish supersedes v1 and re-notifies | Integration tests for full feedback → revision → v2 → approve loop pass |
| **P6** | iOS `WKWebView` & deep link | `ClaudioCore` models/routes/`PushRoute.review`, `ReviewWebView`, Inbox integration, push deep link | `swift test` in `ios/` passes |
| **P7** | `agents-configs` cutover | Update `~/c/agents-configs/reference/plannotator-spec-review.md` to use non-blocking `create_review` | Next spec task uses `create_review` end-to-end |

---

## 17. Open Points

1. **Auto-queueing revision tasks (D2):** Should "Send feedback" always auto-queue the revision
   task immediately, or should it create a `draft` task if the originating project is not yet
   approved? (Spec defaults to auto-queued because the user explicitly requested the revision.)
2. **Task approval semantics (D8):** When a spec-writing task is already `done` and its review is
   approved, should approval also optionally trigger `orchestrate_app` with `document_path`, or
   stay purely declarative (`approval_status = 'approved'`)? (Spec keeps it declarative for P5.)
3. **Retention:** 90 days for `decided`/`superseded` reviews, or keep forever?
