Status: DRAFT

# Dark Factory Inbox: Design

Source: Personal Dark Factory design v2 (pasted 2026-12-20).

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
