Status: DRAFT

# Dark Factory Inbox: Design

Source: Personal Dark Factory design v2 (pasted 2026-12-20).

## Decisions

1. Scope: the local voice loop is out of this spec; everything else in the inbox stays in. — User: "let's skip the local voice part for now".
2. First client is the native Swift app; no web page. — User: "swift app, forget about the web page".
3. The Go server runs on the Mac Mini. — Always on; matches the v2 design.
4. Question capture: research both the MCP-tool route and the PreToolUse-hook route, then pick. — Hook answering AskUserQuestion is unverified.
