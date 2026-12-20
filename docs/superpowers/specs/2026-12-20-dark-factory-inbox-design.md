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
