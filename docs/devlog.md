# DevLog: debug records from the iOS app

The iOS app can stream diagnostic events (`DevLog.event("kind", [...])` in
`ios/Sources/Claudio/DevLog.swift`) to `claudio-runner`, which appends them to a file. It is
the same HTTP contract as the ios-ota-deploy skill's `scripts/devlog/server.py`, built into the
runner, so no separate server has to run.

> **Unauthenticated debugging only.** Anyone who can reach the port can write to the log and
> read it back. The receiver refuses peers that are not loopback, private (10/8, 172.16/12,
> 192.168/16, fc00::/7), link-local or on Tailscale (100.64.0.0/10), as well as requests
> carried by a Cloudflare tunnel, but never forward the port or publish it through a
> tunnel or proxy. Set `-devlog-addr ""` on a runner that should not listen at all.

## The receiver (claudio-runner)

| Flag | Env | Default | |
|---|---|---|---|
| `-devlog-addr` | `CLAUDIO_DEVLOG_ADDR` | `:19480` | Listen address; empty turns it off |
| `-devlog-file` | `CLAUDIO_DEVLOG_FILE` | `~/.cache/claudio/devlog.log` | JSON lines, one record each |

The log is kept across runner restarts and rotates to `devlog.log.1` at 32 MiB, so at most two
generations exist. Screenshots (`DevLog.upload`) go to `~/.cache/claudio/devlog-screens/`,
capped at 512 MiB in total. A busy port is logged and leaves the runner running.

Routes:

- `POST /api/devlog` with `{"records": [{...}, ...]}` (at most 1 MiB, 2000 records): 204.
- `POST /api/devlog/screen?name=<file>`: raw bytes, up to 8 MiB.
- `GET /api/devlog/health`: `ok`.
- `GET /api/devlog/tail?n=200`: the last `n` records (up to 5000), oldest first.

Check it from another machine on the LAN:

```bash
curl http://<runner-host>:19480/api/devlog/health
```

## Turning the app's sink on

Off by default. Either of these turns it on (the build's URL wins):

- **Settings → Debug Logging → DevLog URL** on the phone, for any build: type the runner's
  address, e.g. `192.168.1.3:19480` (works at home and away over Tailscale via the PC's
  advertised `192.168.1.3/32` route; use `100.88.253.119:19480` if away and the route is
  unavailable or conflicts with a local `192.168.1.0/24` Wi-Fi). `http://` and `/api/devlog`
  are filled in automatically. It takes effect at once, and *Sending to* shows the URL in
  use. Clear the field to turn it off.
- **`./deploy --devlog`** bakes `ClaudioDevLogURL` into Info.plist, pointing at the runner on
  the Mac that builds (`http://<LocalHostName>.local:19480/api/devlog`), or at
  `CLAUDIO_DEVLOG_URL` when set.

Each record carries `t` (ISO 8601 with milliseconds), `kind`, `meta` (string fields),
`session` (one UUID per app launch) and `build`.

## Reading the log

On the runner machine:

```bash
tail -f ~/.cache/claudio/devlog.log
```

Only one flow, pretty-printed:

```bash
tail -f ~/.cache/claudio/devlog.log | jq -c 'select(.kind | test("^(showInGraph|tab|appsPath|apps|graph|loadGraph|store)")) | [.t, .kind, .meta]'
```

From anywhere on the LAN:

```bash
curl -s "http://<runner-host>:19480/api/devlog/tail?n=100" | jq -c '[.t, .kind, .meta]'
```

## Instrumented: "Show in app graph"

Every step of the Show in app graph flow (and of landing on a just-created task) logs a record,
so after reproducing a blank Apps screen the log shows which step did not happen:

| Kind | When |
|---|---|
| `showInGraph.button` | The button on a task's details is tapped (task, app, context, graph state) |
| `showInGraph.created` | A task was created and its graph is opened |
| `showInGraph.start` / `.end` | `InboxView.showInGraph` before and after setting focus, tab and path |
| `store.graphFocus` | `InboxStore.graphFocus` changes (from, to) |
| `tab.changed` | `selectedTab` changes |
| `tasksSubtab.changed` | The Tasks tab shows another subtab (from, to) |
| `appsPath.changed` | The Apps tab's navigation path changes, with its value |
| `apps.appear` / `.disappear` / `.listChanged` | The Apps list, with the apps it holds |
| `apps.destination` | The Apps stack builds a GraphView for a path entry |
| `graph.appear` / `.disappear` | GraphView, with the graph's node count when it appears |
| `graph.content` | Which branch GraphView shows changes: `spinner`, `empty(unloaded)`, `empty(noTasks)`, `allDone`, `canvas`, `canvas(emptyLayout)` |
| `graph.appTask.start` / `.end` / `.cancelled` / `.error` | GraphView's graph load for its app |
| `loadGraph.start` / `.result` / `.error` | `InboxStore.loadGraph` (generation, node count, whether the result is current) |
| `store.setGraph.stale` | A loaded graph was dropped because a newer one is on screen |
| `graph.layout` / `graph.layout.error` | The layout was computed (nodes, edges, size, empty) |
| `graph.viewport` | The canvas got a size |
| `graph.takeFocus.start` / `.pending` / `.end` | GraphView took the focus, refreshed, set it pending, cleared it |
| `graph.takeFocus.otherApp` / `.cancelled` / `.showDone` | Early returns, and showing done tasks to reach the node |
| `graph.isolation` | The graph was filtered to one task's graph or back to the full one (`isolation`, `isolated`, `visibleNodes`, `totalNodes`) |
| `graph.focus.waitViewport` / `.waitGraph` / `.noNode` / `.applied` | Centering: waiting for a size, for the graph to load, no node in the layout, or panned (offset, scale) |
| `graph.highlight.cleared` | The node's highlight faded |

Most `graph.*` records also carry the view's state: `content`, `graph`, `visibleNodes`,
`layoutNodes`, `layoutSize`, `viewport`, `offset`, `scale`, `loading`, `focus`, `pending` and
`isolation` (the task whose graph alone is shown).

Reading a blank screen: `appsPath.changed` to `[app]` with no `apps.destination` or
`graph.appear` after it means the Apps stack never built the graph screen; `graph.content`
showing `canvas` with a `graph.focus.applied` offset far outside `layoutSize` means the canvas
was panned away from the nodes; `canvas(emptyLayout)` means the layout was computed from an
empty graph and not recomputed.

## Instrumented: the New Task text box and main-thread hangs

For diagnosing focus, caret, and keyboard-deadlock issues while editing during dictation. No
record carries dictated or typed text, only lengths, UTF-16 offsets, counts and flags.

| Kind | When |
|---|---|
| `voice.appear` / `.disappear` | The sheet opens or closes |
| `voice.phase` | The sheet's phase changes (`phase`: `recording`, `pausing`, `paused`, …) |
| `voice.pause` / `.resume` / `.finishing` / `.finished` | Pause, Resume, and merging the last words |
| `field.editingBegan` / `.editingEnded` | iOS: the single `UITextView` gains or loses first responder |
| `field.textChanged` / `.selectionChanged` | iOS: user/keyboard edit or caret/selection move in the `UITextView` |
| `field.writingTools` | iOS: Writing Tools session started or ended (`active`: `true`/`false`) |
| `field.focus` / `.focusDone` | macOS: SwiftUI reports a segment focus change, before and after freezing the tail |
| `field.programmaticFocus` | The sheet moves focus itself (App dropdown close, Pause) |
| `field.typed` | macOS: a keystroke reaches a segment field |
| `field.replace` / `.caret` | A picked `/skill` replaces text and sets the caret |
| `speech.written` / `.held` / `.flushed` / `.frozen` | A transcript update wrote into the dictation range, waited (`reason`: `markedText`, `writingTools`, `userInteracting`, `keyboardSettle`), flushed after a hold, or froze the dictation range (`reason`: `editingBegan`, `userEdit`, `selection`) |
| `tick.body` / `.scrollToTail` | Every render of the sheet, and auto-scrolls to new speech while unfocused (macOS also logs `.fieldsHeight` / `.editorHeight`) |
| `app.launch` | The app starts, DevLog on |
| `log.suppressed` | A kind passed 50 records in a second; `count` more were not stored |
| `hang.start` / `.still` / `.end` | The main thread has not answered for 2 s, every 5 s after, and when it recovers (all screens, not only this sheet). `mainCPU` high means a loop, near zero a deadlock |

On iOS (`DictationDocument`), the box's records carry `length`, `recording`, `dictationStart`,
`dictationLength`, `consumedWords`, `pending`, `held`, `holdReason`, `focused`, `caret`,
`selectionLength` and `marked`. On macOS (`DictationSegments`), they carry `live`, `liveLength`,
`segments`, `held`, `focused`, `focusedIsLive` and `focusedLength`.

**Records are saved on the device first.** Each one is written to a journal in the app's
Application Support folder as it happens, and deleted only when the receiver accepts it. So a
session that was force-closed, or that could not reach the receiver, is sent the next time the
app opens with the DevLog on. The journal keeps the newest 32 segments (at most 8 MB). A record
can arrive twice.

To capture a freeze: set the DevLog URL (above), check *Sending to* shows it, open New Task,
speak, and tap a word. After a lockup, wait ten seconds, force-close the app, open it again,
then:

```bash
curl -s "http://<runner-host>:19480/api/devlog/tail?n=500" \
  | jq -r '.[]? // .records[]? | select(.kind | test("^(voice|field|speech|hang)")) | [.t, .kind, (.meta | tostring)] | @tsv'
```

Reading it: `hang.start` marks the freeze, and the records just before it say what the box did.
On iOS, a `speech.written` or `speech.flushed` immediately before `hang.start` with `focused`
true points at a `UITextView` / `UIKeyboardTaskQueue` interaction during a programmatic
`NSTextStorage` write.
