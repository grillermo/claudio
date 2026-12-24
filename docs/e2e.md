# M1 End-to-End Results with Real Claude Code Sessions

- **Date:** 2026-12-20
- **Claude Code version:** `2.1.346 (Claude Code)` (`/home/grillermo/.local/share/mise/installs/claude/latest/claude`)
- **Invocation wrapper:** `clauto --no-tmux` (zsh function wrapping `claude --auto` -> `cswap run hola@grillermo.com -- --dangerously-skip-permissions`; `--no-tmux` used so headless runs keep stdout attached and Step 4 runs inside the explicit `claudio-e2e` tmux session)
- **Model:** `--model haiku` (Haiku 5.5)
- **Proxy:** `/tmp/claudio-e2e/claudio-proxy` -> `CLAUDIO_URL=http://192.168.1.1:4610`, `CLAUDIO_MACHINE=pc-e2e`

## Environment / CLI Notes

1. In Claude Code `2.1.346`, `--disallowedTools` is variadic and consumes trailing positional arguments unless `--` is placed before the prompt string.
2. Because `clauto` routes through `cswap`, session JSONL transcripts are stored under `~/.local/share/claude-swap/sessions/1-hola_grillermo.com/projects/...` rather than `~/.claude/projects/...`.
3. A preliminary run in `/tmp/claudio-e2e` (without `--no-tmux`) opened card `id=1` (`Which color do you prefer?`) which was answered during cleanup; a subsequent headless run in the same `cwd` with the same question immediately received that cached answer (`Red`), confirming `(machine, cwd, question)` deduplication. Steps 2 and 4 therefore used fresh working directories (`/tmp/claudio-e2e/step2` and `/tmp/claudio-e2e/step4`) so each created a fresh open card.

---

## Step 2: Headless Round Trip (>2-minute wait)

**Result: PASS**

- **Working directory:** `/tmp/claudio-e2e/step2`
- **Command:**
  ```bash
  clauto --no-tmux -p --model haiku \
    --mcp-config /tmp/claudio-e2e/mcp.json --strict-mcp-config \
    --allowedTools mcp__claudio__ask_question \
    --disallowedTools AskUserQuestion \
    -- "Ask me, with the claudio ask_question tool, which color I prefer (options Red, Blue), with a one-sentence summary. Then print exactly the answer you got."
  ```
- **Card created:** `id=2`, `session_id=9911ff06b1358df8`, `status=open`, `created_at=2026-12-20T16:46:58.911-06:00`
- **Wait duration:** Waited >150s past detection (`~176.6s` from card creation) without timing out; Claude remained blocked in `ask_question` past the 2-minute mark.
- **Answer posted:** `POST /api/questions/2/answer` at `2026-12-20T16:49:55.549-06:00` with `{"selected":["Blue"],"note":"navy","source":"app"}`
- **Process exit:** Exited `0` in `3m2s` (~1s after answer was posted).
- **Output (`run1.txt`):**
  ```text
  ```
  Blue
  ```

  Note from the answer: navy
  ```

---

## Step 3: Kill and Resume (Deduplication + Instant Stored Answer)

**Result: PASS**

- **Working directory:** `/tmp/claudio-e2e`
- **Initial run:** Started headless `clauto --no-tmux -p` asking `"which size I prefer (options S, L)"`.
- **Card created:** `id=3`, `session_id=a5db110736c44d71`, `question="Which size do you prefer: S or L?"`, `created_at=2026-12-20T16:50:15.677-06:00`.
- **Kill:** Killed the headless Claude process (verified no `claudio-proxy` running) while card `id=3` was open.
- **Answer posted while dead:** `POST /api/questions/3/answer` at `2026-12-20T16:50:40.533-06:00` with `{"selected":["L"],"source":"app"}`.
- **Resumed session ID:** `a5ee80dc-00c0-47fc-8c6d-ab61c0fb81c8` (from `~/.local/share/claude-swap/sessions/1-hola_grillermo.com/projects/-tmp-claudio-e2e/a5ee80dc-00c0-47fc-8c6d-ab61c0fb81c8.jsonl`).
- **Resume command:**
  ```bash
  clauto --no-tmux -p --resume a5ee80dc-00c0-47fc-8c6d-ab61c0fb81c8 \
    --model haiku --mcp-config mcp.json --strict-mcp-config \
    --allowedTools mcp__claudio__ask_question -- "Continue."
  ```
- **Observed behavior:**
  - Claude called `ask_question` again, received the stored answer `L` immediately, and exited `0` in <10s.
  - Output (`run3b.txt`): `L`
  - `GET /api/questions?status=open` returned `[]` (no duplicate card created).
  - `GET /api/questions?status=answered` showed card `id=3` updated to `session_id=b32c0ed5346989c2` with the existing answer `{"selected":["L"],"source":"app"}`.

---

## Step 4: Interactive Session and Terminal Answer (>3-minute wait)

**Result: PASS**

- **Working directory:** `/tmp/claudio-e2e/step4` (inside tmux session `claudio-e2e`)
- **Command in tmux:** `clauto --no-tmux --model haiku --mcp-config /tmp/claudio-e2e/mcp.json --strict-mcp-config`
- **Prompt sent:** `Ask me, using the claudio ask_question tool (not AskUserQuestion), which color I prefer (options Red, Blue), with a one-sentence summary. Then print the answer you got.`
- **Card created:** `id=4`, `session_id=1336c0c67cc38b2d`, `question="Which color do you prefer, Red or Blue?"`, `created_at=2026-12-20T16:51:41.853-06:00`.
- **Wait duration:** Waited 180s after card detection (`~202s` from card creation). At `16:55:04-06:00`, the pane showed `Working · 3m 22s…` (and `1 background task` in the status bar), confirming the pending `ask_question` call outlived both the 2-minute and 3-minute marks.
- **Terminal input sent:** `I answer in the terminal: Red` + Enter at `16:55:04-06:00`.
- **Observed behavior:**
  - Interactive Claude accepted the terminal message while `ask_question` was pending, called `record_answer` on card `id=4` (`Called claudio 3 times`), which resolved card `id=4` on the server at `2026-12-20T16:55:09.272-06:00` with `{"selected":["Red"],"source":"terminal"}`, and unblocked the pending `ask_question` call.
  - `GET /api/questions?status=open` returned `[]`.
  - `GET /api/questions?status=answered` showed card `id=4` with `status="answered"`, `answer={"selected":["Red"],"source":"terminal"}`.
  - Final pane output (`✻ Baked for 3m 33s`):
    ```text
    The answer you gave in the terminal, Red, was recorded on inbox card 4, and
    the pending ask_question call returned:

    {"answers":[{"id":4,"question":"Which color do you prefer, Red or
    Blue?","selected":["Red"],"source":"terminal"}],"pending":false}

    Your preferred color is Red.
    ```

## Task 11 Step 5 — Phone round trip (iOS app 0.1.2 over 4G + Tailscale)

- **Server URL:** `http://100.113.180.3:4610` (Caddy Tailscale listener on `macmini` added in `~/c/server` `ee9572c`; ATS fix `51ca824` dropped `NSAllowsLocalNetworking` so `NSAllowsArbitraryLoads` allows Tailscale HTTP).
- **Multiple-choice card (#5):** PC `clauto` asked `"Which color do you prefer? Red or Blue?"`; answered `Blue` (`source: "app"`) from Claudio 0.1.2 on iPhone → PC session unblocked and printed `Blue`.
- **Free-text card (#6):** PC `clauto` asked favorite snack with empty options array; answered `"pizza"` (`source: "app"`) from Claudio 0.1.2 on iPhone over 4G + Tailscale → PC session unblocked and printed `pizza`.

---

## M2 — APNs Notifications on iPhone (iOS app 0.1.3, 2026-12-20)

**Result: PASS**

- **Server:** `claudio-server` on `macmini` with APNs enabled (`topic=com.grillermo.claudio`, `key=ZQN8A3V6RV`, `.env` loaded via `serve_load_env`).
- **App build:** Claudio `0.1.3` (build 4, tag `claudio-ota-v0.1.3`) deployed via `./deploy --yes` on `immunemac` with `aps-environment = production`.
- **Device registration:** Installed on iPhone, granted Notifications permission, verified SQLite row on `macmini` (`production | ios | 816e9dc3…`).
- **Attention levels verified:**
  - `silent` (`#11`): no banner, no sound, no push sent.
  - `badge` (`#12`): no banner, no sound, Home Screen icon badge updated quietly to **2** (APNs 200 OK).
  - `buzz` (`#13`, `#14`): banner + sound/vibration with title, `claudio · pc` subtitle, body, and incremented badge (**3**, **4**); tapping `#14` deep-linked directly to the `#14` card in Claudio.
- **Terminal badge clear:** Answered `#11`–`#14` via `POST /api/questions/{id}/answer` (`source: "terminal"`); open count dropped to `0` and the iPhone Home Screen badge cleared to **0** without opening the app.

---

## Review page (`/r/`, P2)

Needs only the dev server, until P3 lands the real routes. One command builds the React +
Mantine bundle (`scripts/build-reviewui`: `pnpm install --frozen-lockfile`, `pnpm build` into
`internal/api/reviewui/web/dist`) and starts it; arguments go to the dev server:

    ./dev-review                       # 127.0.0.1:4611
    ./dev-review -addr 0.0.0.0:4611    # to try it on a phone

The pages are embedded at compile time, so re-run it after changing the frontend. Without
Node, `go run ./internal/api/reviewui/devserver -addr 127.0.0.1:4611` still works on the
committed bundle.

React bundle under the CSP (2026-12-22, desktop Chrome, a throwaway page mounting a Mantine
`Menu` through `RVReact.mount`): the menu opened and its item's click handler ran, Mantine's
styles came from `app.css`, the page had no `<style>` tags and the console showed no CSP
errors. Note for the first real component: `review.css`'s unlayered button rules beat
Mantine's `@layer mantine`, so a Mantine `Button` lost its background.

Open `/r/2` (v2, open), `/r/1` (superseded v1) and `/r/` (list). Check, on desktop Chrome and on
an iPhone (add `?client=ios`): select a word, a multi-paragraph span, comment on a block, Delete
section from a heading's menu, the diff toggle, each of the four decisions (the dev server prints
the `review.Feedback` text), the docked action bar above iOS's own callout, no CSP errors in the
console. `go test ./internal/review/... ./internal/api/reviewui/...` covers the Go side and, when
Node is installed, the anchor math.

Question blocks (2026-12-24, headless Chromium at 390×844, `./dev-review -doc
docs/examples/sample-doc-with-questions.md`, `/r/3?client=ios`): picking, switching and clearing a
radio, picking two checkboxes, the "2 of 3 answered" count, the picks still there after a reload,
no sideways scroll, and Send feedback with picks alone, after which the inputs were disabled and
the dev server printed the picks as `[x]`. Not yet tried on a phone.

Comments summary button and panel (2026-12-23, desktop Chrome emulating a 390×844 phone, then
1280×800, `./dev-review -doc docs/examples/sample-doc-for-dropdown-review.md`, `/r/3?client=ios`):
the footer is the summary button (count, latest quote, a dot once a note is typed) plus Decide,
with no sideways scroll and `--footer-h` equal to the footer's height. Tapping it opened the
bottom sheet: "Note for the author" on top, then the annotations in document order with Edit and
Remove. Tapping an item closed the sheet and centered and pulsed its highlight. The note came back
after a reload. Send feedback with no note and no annotations opened the sheet with the note
focused and the toast above the sheet. At 1280px the panel is the right column. The only console
errors are Mantine's blocked inline styles, which main shows too.

**Status:** not yet checked in a browser or on a phone. Only an HTTP smoke test ran (routes, CSP
headers, hashed assets). The interactive checks above are still to do.

## Async review API (P3 + P5)

Needs `claudio-server` running. Replace the URL with the server's.

```bash
S=http://127.0.0.1:4610
# 1. publish v1
curl -s -X POST $S/api/reviews -H 'Content-Type: application/json' \
  -d '{"app":"claudio","path":"docs/x.md","title":"X","summary":"s","content":"# X\n\nHello.\n"}'
# 2. annotate block b1
curl -s -X POST $S/api/reviews/1/annotations -H 'Content-Type: application/json' \
  -d '{"kind":"comment","start_block":"b1","end_block":"b1","start_offset":0,"end_offset":5,"quote":"Hello","line_start":3,"line_end":3,"body":"More.","source":"web"}'
# 3. send feedback: a queued revision task appears in GET /api/tasks
curl -s -X POST $S/api/reviews/1/decision -H 'Content-Type: application/json' \
  -d '{"decision":"changes_requested","note":"Please expand.","source":"web"}'
# 4. publish v2 (what the revision agent does): v1 becomes superseded, the phone gets "Revised (v2)"
curl -s -X POST $S/api/reviews -H 'Content-Type: application/json' \
  -d '{"review_id":1,"content":"# X\n\nHello, world.\n","change_summary":"Expanded."}'
```

Expect: 201 on steps 1 and 4, a `review_revised` push on the phone after step 4 (tap it: the deep link is the iOS plan's job), `GET /api/reviews/1` is `superseded`, and approving review 2 with `{"decision":"approved","source":"web"}` sets `approval_status` to `approved` on the originating task.

## Async document review: create_review, get_review, `claudio review` (P4)

Needs P3 deployed (`POST /api/reviews`, `GET /api/reviews/{id}`). Run from a directory under `~/c/<app>`.

1. CLI, first version:

   ```bash
   claudio review docs/superpowers/specs/<some-spec>.md --summary "Manual check of the review flow."
   ```

   Expect `review #N v1 (open)` and an absolute `.../r/N` URL, immediately (no waiting), and a push on the phone.
2. Re-post the same file unchanged: expect the same review id back (idempotent), not a v2.
3. Edit the file, then publish a revision (needs the review to be `open` or `revising`):

   ```bash
   claudio review docs/superpowers/specs/<some-spec>.md --review-id N --change-summary "Edited the intro."
   ```

   Expect `v2`, and `/r/N` now shows `Superseded`.
4. From an agent session with the `claudio` MCP server: call `create_review` with `path`, `summary`; it must return at once with `review_id`, `url`, `status: "open"`. Then `get_review` with that id: `status`, `decision`, `annotations` and `feedback` after the user has commented and decided.
5. Path rules: `claudio review /etc/hosts --summary x` and a symlink inside the repo that points outside `~/c` must both be refused with a message naming the rule.
