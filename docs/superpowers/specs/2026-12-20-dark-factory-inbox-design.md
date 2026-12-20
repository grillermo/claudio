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
