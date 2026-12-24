# Connect Claudio to the Claude app

`claudio-mcp` is a remote MCP server. Add it as a custom connector in Claude (claude.ai or
the Claude iOS app) and you can ask a chat about your Claudio tasks, find them, add new ones
and approve drafts. The same content, styled for a phone, is in
[claude-connector.html](claude-connector.html).

> **Connector URL:** `https://claudio-mcp.chiq.me/mcp`. Sign in with the API key: the `CLAUDIO_MCP_TOKEN`
> value from the server's `.env` (it was also sent to your phone by ntfy when the connector
> was deployed).

## What you need

- `claudio-mcp` running next to `claudio-server`, on the PC. `./serve` starts it in the `claudio` tmux
  session (pane `mcp`, `127.0.0.1:4620`), but only when `CLAUDIO_MCP_TOKEN` is set in the
  server checkout's `.env`.
- A tunnel route from an HTTPS hostname (port 443) to `localhost:4620`. Never route it to
  4610: the server's API has no authentication.
- The token: the value of `CLAUDIO_MCP_TOKEN` in the server checkout's `.env` (32 or more
  characters). If there is none yet, make one with `openssl rand -hex 32`.

## Add the connector

1. Open **Settings > Connectors** on claude.ai, or in the Claude iOS app.
2. Tap **Add custom connector**.
3. Name it, for example `Claudio`, and enter the URL `https://claudio-mcp.chiq.me/mcp`.
4. For sign-in, pick **API key**, send it as **Authorization: Bearer**, and paste the token.
   The server takes no OAuth sign-in and no other header.
5. Save. Connectors added on claude.ai also show up in the iOS app.
6. In a chat, turn the Claudio connector on in the chat's tools menu if it is not on already.

Every request must carry `Authorization: Bearer <token>`. Without it, or with a wrong token,
the server answers `401`. It serves only `/mcp`; any other path gets `404`.

## Tools

| Tool | Arguments | What it does |
|---|---|---|
| `list_apps` | none | The apps that have tasks, with how many are draft, queued, running, waiting for an answer and needing review. |
| `list_projects` | `app` (required) | An app's projects, with their status and whether you approved them. |
| `list_tasks` | `app`, `project`, `status`, `limit` (all optional) | Tasks newest first, each with only a short preview of its summary (280 characters); `get_task` gives the whole summary. `status`: `active` (default, every unfinished task), `all`, `draft`, `queued`, `running`, `completing`, `needs_review`, `on_hold`, `done` or `cancelled`. `project` is an id or part of the title. `limit` defaults to 20, max 100. |
| `get_task` | `id` (required), `include_prompt` | One task in full, and the way to read its results: the whole Markdown summary it wrote when it finished, plus status, project, error, runner, branch, timestamps. A summary over 60,000 characters is cut with a `[truncated, N more characters]` note. A task with no summary yet (draft, queued, running) says so in `message` with its status; an unknown id gives `no task with id N`. The prompt only with `include_prompt: true`. |
| `search_tasks` | `query` (required), `scope`, `app`, `project`, `limit` | The Completed tab's fuzzy search (typos, partial words, accents) over title, project, app, branch, session, summary and prompt, best match first. `203` or `#203` finds that task id. `scope`: `all` (default), `done` or `active`. `limit` defaults to 10, max 100. |
| `add_task` | `app`, `prompt` (required), `title`, `project` | Adds a draft task. The orchestrator places it and queues it or leaves it for approval. An unknown app is refused. `project` is an id or title of one of the app's projects. The prompt must stand alone, because an unattended session runs it. |
| `add_follow_up_task` | `task_id`, `prompt` (required), `title` | Same as the app's **Add follow-up task** button. Adds a draft task to the original task's app. Its prompt is your text first, then a context block with the original's id, title, app, branch, status (when not done), summary (trimmed to about 3,000 characters, or "summary not available yet") and prompt (about 1,500 characters). The follow-up is always linked to the original by a dependency edge "Follow-up to task #N", so the graph connects them, whatever the original's status; it waits on an original that is not done yet, while an edge from a done task is already satisfied. If that edge cannot be added, the task is kept and `message` says so. Returns the new task's id, title, app, status, `linked_to_original` (the edge was added) and `waits_on_original` (linked, and the original is not done). Refuses unknown and cancelled tasks. |
| `approve_task` | `id` (required) | Approves a draft (draft to queued), as the app's graph does. Refuses tasks that are not drafts, are `on_hold` (you are editing them), or that the orchestrator has not placed yet. |
| `approve_project` | `id` (required) | Approves a project: its drafts are queued, and tasks placed in it later are queued at once. Same as the app's **Approve project** button. |

## Example prompts

- "What is the status of my tasks in claudio?" (`list_tasks` with `app: claudio`)
- "Add a task to daisolar: make the invoice list sortable by date." (`add_task`)
- "Add a follow-up to task 39: document the new tool in the README." (`add_follow_up_task`
  with `task_id: 39`)
- "Approve the draft tasks of project X." (`list_projects` to find its id, then
  `approve_project`)
- "Find the task about the review footer." (`search_tasks`)
- "What are the results of task 39?" (`get_task` with `id: 39`; "#39" or "task thirty nine" work too)
- "What did task 203 do, and did it fail?" (`get_task`)
- "Which drafts are waiting for my approval?" (`list_tasks` with `status: draft`)

## Troubleshooting

- **Claude says the connector failed to connect, or every call gets `401`.** The token is
  missing or wrong. Remove the connector and add it again (or edit it, if your Claude version allows), choose **API key** sent as **Authorization: Bearer**,
  and paste the current `CLAUDIO_MCP_TOKEN`. After a rotation, the old token no longer works.
- **`404`.** The URL does not end in `/mcp`. The server serves nothing else.
- **The tunnel is down.** The URL gives an error page from the tunnel instead of `401`. Check
  that the tunnel runs and routes the hostname to `localhost:4620`, and that the `mcp` pane in
  the `claudio` tmux session is alive. Restart both with `./serve` in the server checkout.
- **`claudio-mcp` exits at start** with `CLAUDIO_MCP_TOKEN: bearer token must be at least 32
  characters`: set a longer token in `.env`. If the token is not set at all, `./serve` prints
  `CLAUDIO_MCP_TOKEN unset: not starting claudio-mcp`.
- **Tools answer `claudio-server unreachable`.** `claudio-mcp` runs but cannot reach the API at
  `CLAUDIO_URL`. Check `claudio-server`: `GET http://192.168.1.3:4610/health` answers
  `{"ok":true}`.
- **Health check.** `claudio-mcp` has no health route. Without the token, a `401` means the
  tunnel and the server are up:

  ```bash
  curl -s -o /dev/null -w '%{http_code}\n' -X POST 'https://claudio-mcp.chiq.me/mcp'
  ```

  With the token, an `initialize` call returns `serverInfo`:

  ```bash
  curl -s -X POST 'https://claudio-mcp.chiq.me/mcp' \
    -H "Authorization: Bearer $CLAUDIO_MCP_TOKEN" \
    -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' \
    -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"1"}}}'
  ```

## Security

- **Single user.** There is one token and no accounts. Whoever holds it can read every task
  and add and approve work that runs unattended agents on your machines. Treat it like a
  password: keep it only in the server's `.env` (never commit it) and in the connector.
- **Only `claudio-mcp` is public.** It listens on loopback, serves only `/mcp`, checks the
  token in constant time, and calls the API on the LAN. Never point a tunnel at
  `claudio-server` (4610).
- **Rotate the token** if it may have leaked, or from time to time:
  1. `openssl rand -hex 32`, and put the new value in `CLAUDIO_MCP_TOKEN` in the server
     checkout's `.env`.
  2. Run `./serve` to restart `claudio-mcp`. The old token stops working.
  3. In Claude, edit the connector (or remove it and add it again) and paste the new token.
