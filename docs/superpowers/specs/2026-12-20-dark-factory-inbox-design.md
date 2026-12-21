# Dark Factory Inbox: Design

Date: 2026-12-20. Source: Personal Dark Factory design v2.

## Goal
One inbox for the questions Claude Code sessions ask on the PC, Mac Mini and MacBook Pro. You answer from a SwiftUI app on iPhone (and later Mac), and the asking session unblocks with your answer. Claude never answers for you.

## Scope
- **In:**
  - Go server on the Mac Mini.
  - Per-machine stdio MCP proxy.
  - SwiftUI app.
  - Free-text, option, option-plus-note and multi-select answers (M1).
  - APNs badge and buzz (M2).
  - Helpers and thread replies (M3).
  - macOS app (M4).
- **Out:**
  - Local voice loop.
  - claude.ai custom connector, public MCP endpoint, Cloudflare Tunnel and OAuth.
  - Search over answered cards.
  - The rest of the dark factory.

## Milestones
- **M1:** round trip. Server, proxy, global config, edited skills and the iPhone app: ask, answer in the app or the terminal, unblock.
- **M2:** APNs. Badge and buzz per the question's attention level (silent by default), sandbox and production tokens.
- **M3:** helpers and thread replies. Free-form prompt, read-only `claude -p` on the asking machine, findings posted as a thread reply, and a "researching" state on the card.
- **M4:** macOS app, built with Xcode on immunemac.

## Decisions

1. Scope: the local voice loop is out of this spec; everything else in the inbox stays in. — User: "let's skip the local voice part for now".
2. First client is the native Swift app; no web page. — User: "swift app, forget about the web page".
3. The Go server runs on the Mac Mini. — Always on; matches the v2 design.
4. Question capture: research both the MCP-tool route and the PreToolUse-hook route, then pick. — Hook answering AskUserQuestion is unverified.
5. Sessions on the PC, Mac Mini and MacBook Pro all feed the inbox. — User chose "PC + Macs"; a session agent is needed on each.
6. Push and badges go through APNs directly from the Go server. — User chose "APNs direct".
7. A session waits forever for its answer, surviving restarts and reconnects. — User chose "Forever"; overnight questions must not be lost.
8. Answers can be: free text, an option plus a note, several options (multi-select), and thread replies before a final answer. — User selected all four.
9. Thread replies are between you and helpers; the asking session only sees the final answer. — User chose "A helper only".
10. The Swift app is one SwiftUI multiplatform target (iOS + native macOS). — User chose "SwiftUI multiplatform".
11. Helpers run as headless `claude -p` on the machine that owns the session, in its repo, with read-only tools. — User chose "claude -p on asking machine".
12. The public MCP endpoint lives at claudio.chiq.me. — User-provided hostname.
13. The card summary is written by the asking session and sent with the question. — User chose "The asking session"; no extra model call.
14. The skill sets the attention level per prompt; silent by default. — User chose "The skill, per prompt".
15. The Swift app has no login; the server listens only on Tailscale and the LAN. — User chose "Tailscale is enough".
16. The claude.ai custom connector (public MCP endpoint, Cloudflare Tunnel, OAuth) is out of scope for now. Nothing is publicly exposed, so claudio.chiq.me is parked. — User: "let's drop the claude.ai MCP work for now".
17. Capture route A: an MCP `ask_question` tool served by a stdio proxy on each machine, which long-polls the Mac Mini with progress pings and reconnects. AskUserQuestion is denied in sessions. — User chose "A: MCP + proxy (Rec.)"; it supports free text and notes and survives restarts.
18. A question can be answered from the app or from the terminal where it was asked. The first answer wins and the other side is marked answered. — User chose "Both, first wins".
19. Every session uses the inbox: the proxy is installed globally and AskUserQuestion is denied everywhere. — User chose "All sessions".
20. Run an empirical spike on long-blocking MCP calls before the plan. — User chose "Yes, run it now".
21. Each question in a bundle is its own card and thread. The session unblocks once every question in the bundle is answered. — User chose "One card per question".
22. When a session dies, its open cards are marked "session gone" through proxy heartbeats, but they stay answerable in case the session is resumed. — User chose "Mark stale, keep".
23. The macOS half of the app is built with Xcode on immunemac. The iOS half is built on the PC (xtool). — User chose "immunemac".
24. Helpers start from a free-form prompt. The helper gets the question, the summary and your prompt. — User chose "Free-form prompt".
25. Milestones: M1 is the round trip (server, proxy, iPhone app answer loop); M2 is APNs badge and buzz; M3 is helpers and threads; M4 is the macOS app. — User chose the recommended order.
26. The per-machine stdio proxy is written in Go, in the same repo as the server. — User chose "Go, same repo".
27. Answered cards move to an Answered tab in date order, with no search. — User chose "Archive, no search".
28. Cards are labelled with folder and machine, e.g. "claudio · pc". — User chose "Folder + machine".
29. All design sections (components and tools, data model, flow, errors and testing) are approved as written. — User: "all".
30. Reattach rule: identical question text from the same machine and folder, while open or answered in the last 24 h. The user didn't answer this question, so this default stands unless changed in review. — User approved all sections; the rule was in the design.

## Design

### Components
1. **claudio-server** (Go, Mac Mini, `127.0.0.1`, on a free port picked from the Caddyfile in M1, behind Caddy, LAN and Tailscale only)
   - SQLite store.
   - HTTP API for proxies.
   - WebSocket for the app.
   - APNs sender (M2).
   - Helper dispatcher (M3).
2. **claudio-proxy** (Go stdio MCP server, installed in user scope on the PC, Mac Mini and MacBook Pro)
   - Claude Code starts one per session.
   - Talks HTTP to the server and reconnects on its own.
   - Sends a heartbeat every 30 s while any of its questions is open.
3. **Claudio app** (SwiftUI multiplatform)
   - iOS is built on the PC with xtool and deployed over the air.
   - macOS is built on immunemac (M4).
4. **Global Claude Code config** on each machine
   - `permissions.deny: ["AskUserQuestion"]`.
   - The proxy registered with `timeout` set to 0 or very large.
   - `CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT=0`.
   - Skill text edited to call `ask_question`.
5. **helper runner** (M3): the session's own proxy runs `claude -p --permission-mode dontAsk --allowedTools Read,Grep,Glob,WebSearch,WebFetch --disallowedTools Bash,Edit,Write,NotebookEdit` in the session's cwd. If the session is gone (its card is stale), the helper fails at once with "session gone".

### MCP tools exposed by claudio-proxy
- **`ask_question({questions:[{question, header, options:[{label, description}], multiSelect}], summary, attention})`**
  - Creates one card per question, labelled `<folder> · <machine>`.
  - Blocks until every card is answered, sending a progress ping every 30 s.
  - Returns per question: the chosen labels, an optional note, or free text, plus the source (app or terminal).
  - It is **idempotent**: if an identical question (same machine, cwd and text) is still open, or was answered within the last 24 h, the call reattaches to it instead of creating a new card. A session resumed after a kill just asks again and gets the stored answer at once.
- **`record_answer({question_id, answer})`**: used when you answer in the terminal.
  - First answer wins.
  - If the app answered first, it returns that answer and flags the conflict.
- **`open_questions()`**: lists this machine and cwd's open or recently answered cards, so a resumed session can find them.
- The tool text tells Claude to show each question in the terminal with its card id, say "waiting on inbox", and not to continue until it has the answer.

### Data model (SQLite)
- `sessions(id, machine, cwd, project, last_heartbeat)`
- `questions(id, session_id, bundle_id, question, header, options_json, multi_select, summary, attention, status[open|answered|stale|archived], answer_json, answer_source, created_at, answered_at)`
- `messages(id, question_id, author[user|helper], body, created_at)`, used for thread replies (M3)
- `helper_runs(id, question_id, prompt, status, started_at, finished_at)` (M3)
- `devices(token, environment[sandbox|production], platform, created_at)` (M2)

A card is `stale` when its session has sent no heartbeat for 2 minutes. It stays answerable and goes back to `open` when the heartbeat returns.

### Flow (M1)
1. Claude calls `ask_question`.
2. The proxy POSTs to `/api/questions`, and the server stores the cards.
3. The server broadcasts the new cards over WebSocket.
4. The proxy long-polls `GET /api/bundles/<id>/wait` (about 60 s per poll) and loops until the bundle is answered or the call is cancelled.
5. In the app you pick options, add a note, or write free text, then submit. The app POSTs `/api/questions/<id>/answer`.
6. The server marks the card answered, broadcasts the change, and wakes the waiters.
7. Once every card in the bundle is answered, the proxy returns the result to Claude.
8. The app moves answered cards to the Answered tab (in date order).
9. The app catches up on connect with `GET /api/questions?status=open`.

### Error handling
- **Server down:** the proxy retries with backoff forever while the tool call is alive, and Claude sees only progress.
- **Proxy or session killed:** the cards stay on the server and are marked stale. On resume, an `ask_question` with the same text reattaches.
- **Both answer surfaces race:** the server compares and sets on status, so the first answer wins.
- **App offline:** questions stay on the server, and the app catches up on reconnect.
- **APNs failure (M2):** the server logs it and drops tokens that APNs reports as invalid. The card is still in the inbox.

### Testing
- **Go:** unit tests for the store (idempotency, first-wins, stale) and httptest for the API and WebSocket.
- **Proxy:** tests against a fake server, including restart and reconnect.
- **End to end:** one headless `claude -p --model haiku` session that calls `ask_question`, answered by curl.
- **App:** SwiftUI previews plus one manual round trip on the phone.

## Research findings (2026-12-20)

### Getting questions out of sessions
- **MCP tool route:** `MCP_TOOL_TIMEOUT` caps a call at about 28 hours by default and can be set higher per server. The idle timeout is 30 minutes for stdio servers and 5 minutes for HTTP; `CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT=0` turns it off. Progress notifications count as activity for the idle timer. In interactive sessions, a call that runs past 2 minutes moves to the background. Whether an in-flight call is replayed after a reconnect isn't documented, so the server has to hold the state.
- **Hook route:** a PreToolUse hook on AskUserQuestion *can* supply the answer: it returns `permissionDecision: "allow"` with `updatedInput.answers` (question text → option label). Free text and notes aren't documented. Hooks time out after 600 s by default, with no documented maximum. `defer` works only in `-p` mode. A blocking hook doesn't survive a restart.
- **Forcing the MCP route:** `--disallowedTools AskUserQuestion` or a deny rule removes the tool. A PreToolUse hook can also deny it with "use ask_question".
- **Hook input** includes session_id, transcript_path, cwd and tool_use_id.

### Server stack
- Go 1.27 with `net/http` ServeMux, `coder/websocket` v1.8.17, `modelcontextprotocol/go-sdk` v1.9.1 (streamable HTTP, StreamKeepAlive) and `modernc.org/sqlite` v1.64 in WAL mode.
- Deploy it the way dev_grillermo_com is deployed: a `./serve` tmux pane, `./activate` via git-sync, an entry in `after-reboot.sh` SERVICES, a Caddy block allowing 192.168.1.0/24 and 100.64.0.0/10, and the database in `backup-sqlite.list`.

### Push and the app
- The paid team (Q3WS4MWCW3) already has push working in VVTerm (`aps-environment` via xtool/zsign). The new bundle ID needs Push enabled on the portal.
- PC/zsign builds use the APNs sandbox, and `./deploy` ad hoc builds use production, so the server stores `{token, environment, platform}`.
- Use `sideshow/apns2` v0.25.0 with one .p8 key; it is quiet but still the standard.
- **The macOS half can't be built on the PC** (xtool has no macOS target yet). It needs Xcode on immunemac or the macmini.
- The app refetches the server when it opens, so it doesn't depend on push alone.

### Spike: long-blocking MCP calls (Claude Code 2.1.346, headless, 2026-12-20)
- A 15-minute blocking call with progress pings every 30 s completed. A 7-minute call with no pings also completed. `progressToken` and `claudecode/toolUseId` arrive in `_meta`.
- A message typed while a headless call is pending is queued until the call returns. Interactive mode probably moves the call to the background (seen in the binary, not observed, because the tmux login had expired).
- If the session is killed mid-call, the resumed session gets "Tool call interrupted… outcome unknown" and does **not** call the tool again. The pending answer is lost unless the server keeps it and the session can ask for it again.
- The hard wall-clock limit is the per-server `timeout` or `MCP_TOOL_TIMEOUT`; progress doesn't extend it. Artifacts are in /tmp/claudio-spike.


## M1 delivered (2026-12-20)

M1 (Round Trip) is live on `macmini` (`claudio-server` behind Caddy at `http://192.168.1.1:4610` and Tailscale `http://100.113.180.3:4610`), installed on iPhone (`Claudio 0.1.2` via `./deploy`), and registered globally in `~/c/agents-configs` (`claudio` MCP server + `AskUserQuestion` deny).

Deviations from the original spec implemented in M1:
1. **LAN + Tailscale Caddy doors.** `claudio-server` listens on `127.0.0.1:4610`, exposed by Caddy on both the home LAN (`http://192.168.1.1:4610`) and Tailscale (`http://100.113.180.3:4610`), with no public Cloudflare tunnel route.
2. **No 7-day timeout.** `ask_question` returns `pending: true` after 20 h (`MaxBlock = 20h`) and instructs Claude to re-call it, reattaching to the same cards under Claude Code's default ~28 h tool timeout.
3. **"Stale" is computed on read.** The `status` column stores only `open` or `answered`; `stale` is computed when a session has no heartbeat for 2 minutes (`StaleAfter`).
4. **Tables deferred.** `bundle_id` was dropped (the proxy waits on the IDs its own call returned); `messages`, `helper_runs`, and `devices` wait for M2 and M3.

## M2 delivered (2026-12-20)

M2 (APNs Notifications) is live on `macmini` (`claudio-server` with `sideshow/apns2`, `.p8` key `ZQN8A3V6RV`, dual sandbox/production routing, dead-token pruning, `.env` loaded via `serve_load_env`) and installed on iPhone (`Claudio 0.1.3`, build 4, `aps-environment = production`). Verified end-to-end on iPhone: `silent` (no push), `badge` (quiet badge update), `buzz` (banner + sound + deep-link straight to the card), and terminal-answer badge clearing to 0 without opening the app.
