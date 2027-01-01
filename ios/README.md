# Claudio iOS and macOS app

The code is a Swift package (`Package.swift`):

- `Sources/ClaudioCore`: models, answer rules, and quick-action URL mapping, plain Foundation.
  - `Review.swift`: async document review wire models and the Inbox rules; the review screen itself is the server's `/r/{id}` page in `ReviewWebView`.
- `Sources/Claudio`: the SwiftUI app, `@main` included.

## Build and test

- **Core tests, any machine** (on Linux, the env var leaves the SwiftUI target out):

  ```bash
  CLAUDIO_CORE_ONLY=1 swift test
  ```

- **iOS build check on the PC:** `./build.sh` runs `xtool dev build` and writes `xtool/Claudio.app`.
- **Release install on the phone** (Mac only): `./deploy` from the repo root.
- **macOS compile check on the PC:** `scripts/check-macos-build`; the Mac app itself is below.

## Cards screen

`CardsWindow` decides how many cards `ProjectCardsView` renders: 1.5 viewports of whole rows, plus
a batch near the end of the scroll. Search and the app filter run over all cards first. Read the
cards through `InboxStore.projectCards` and `filteredProjectCards`, which `ProjectCardsCache` keeps
until an input changes.

## Self-update on iOS

`InboxView` learns of a new version from the server's `app.version` event or, without one, from
the manifest check at launch and on returning to the foreground. `UpdateAutoPrompt` decides when
to open the install link, `UpdateInstallFlow` when to quit; `AppActivity` reports what the user is
in the middle of. A screen that keeps unsent input in its state must say so with
`.unsentInput(_:)`, or an update can quit the app under it. Sheets, focused fields, dictation and
`APIClient` writes are noticed without it.

## Text fields get a mic

Every free-text `TextField` / `TextEditor` ends its modifier chain with `.dictation($binding)`
(the `MicButton` in `Sources/Claudio/MicButton.swift`). A field where a mic makes no sense (URL,
token, number, model name, filter box, the New Task voice field) goes in
`dictation-allowlist.txt` with the reason instead. `scripts/check-dictation`, run by
`.claudio/check`, fails on any field that is in neither. See `docs/dictation-audit.md`.

The review page's fields are web text boxes, so their mic is `ReviewMicButton` in the navigation
bar (the window's toolbar on the Mac), where the comment box and the keyboard never cover it. The
page (`internal/api/reviewui/web/mic.js`) decides the target field and what a press means, and tells
the app what to show (`mic.state`). The app announces the button with `window.claudioNativeMic`;
an app that doesn't, one from before it, gets a mic in the page's footer instead.

Text written by an agent must be copyable: show it with `SelectableMarkdownView` (selectable, so
any part can be copied by hand) paired with a single `CopyableSectionHeader` or trailing
`CopyButton` that copies the whole text. Never put more than one copy button on the same text, and
never put a copy button inside another button. See `docs/copy-audit.md`.

## Images on a new task

Cmd+V in New Task or Follow-up attaches the clipboard's image, with or without a caret in the text;
on iOS so does Paste in the edit menu. Project feedback takes none.

- **What counts as an image paste** is `TaskImagePaste`: text on the clipboard wins, unless it is
  only the image's address. The Mac catches the key in `PasteKeyMonitor`, which also works in the
  floating panel. iOS uses `VoiceKeyTextView.paste`, and a hidden shortcut when no field has focus.
- **Conversion** is `TaskImageEncoding` (limits and attempts, tested) run by `TaskImageCodec`
  (ImageIO): PNG or JPEG, at most 5 MiB and 25 megapixels.
- **Files** are in Application Support, `Claudio/TaskImages` (`TaskImageFiles`): `draft/` for the
  unsent New Task and `sends/<id>/` for each queued send. UserDefaults holds only their names. A
  follow-up has no draft, so closing its sheet drops its images along with its text.
- **Sending** (`TaskImageSend`) uploads every image, then creates the task. Retry does both again
  with the same `client_key`. A server that can't store or attach images fails the send.

## Markdown text

- `SelectableMarkdownView`: agent Markdown across questions, task summary/prompt, notifications
  and dependency reasons. One text view (`UITextView` / `NSTextView`), so a selection can span
  blocks. It has no copy button of its own; pair it with one.
- `MarkdownTextView`: static Markdown inside interactive buttons (option descriptions), where
  every tap belongs to the button.

Both render `MarkdownText.blocks` from ClaudioCore and open only http, https and mailto links.

## Notifications from agents

`claudio notify` sends a push with `event: "agent"`. `PushPayload.tap` decides what answering any
push does:

| The push has | Tap | Long press |
|---|---|---|
| A link and a task (`AGENT_LINK_TASK`) | Opens the link | **Open task** opens the task's details |
| A link, no task (`AGENT_LINK`) | Opens the link | **Open link** |
| A task, no link | Opens the task's details | |
| Neither | Opens the app | |

A link is opened whatever the push's event (a deploy's `project_done` can carry one), and only
`http`, `https` and `itms-services` links are. Task details list the task's notifications with
their links (`GET /api/tasks/{id}/notifications`), refetched on `task.updated`. The Mac handles
the same categories, but gets no APNs push, so it shows these in task details only.

Task details also have a **Verification** section (`GET /api/tasks/{id}/checks`, refetched on
`task.updated` too): the tests, type checks, linters and builds the agent ran and how each last
ended. It is hidden when there are none, as before the merge, for agy tasks and on an older server.

On iOS, a link that installs Claudio itself goes through the self-update flow above: the app quits
so iOS can replace it, and nothing else is prompted automatically until a relaunch. Tapped in a
task-details sheet, it says to close that screen, which the update waits for.

## OTA deploy (`./deploy`)

`./deploy` bumps the `ClaudioiOS` target's `MARKETING_VERSION` and `CURRENT_PROJECT_VERSION` in `ios/project.yml`, regenerates `ios/Claudio.xcodeproj` with `xcodegen`, builds an ad-hoc-signed `.ipa` and its OTA `manifest.plist`, publishes them to `files.chiq.me`, and commits, tags (`claudio-ota-vX.Y.Z`), and pushes.

Usage:

```bash
./deploy                       # bump patch (0.1.0 -> 0.1.1)
./deploy patch|minor|major
./deploy 1.1.0                 # explicit version
./deploy --yes                 # skip confirmation prompt
./deploy minor --summary "Headline" --note "Detail bullet"
```

Required gitignored config on the Mac running `./deploy`:

- `.env` (repo root):
  ```dotenv
  CLAUDIO_UPLOAD_BASE=https://files.chiq.me
  ```
- `ios/Config/Local.xcconfig` (overrides `ios/Config/Claudio.xcconfig`):
  ```text
  DEVELOPMENT_TEAM = Q3WS4MWCW3
  ```

Set `CLAUDIO_UNSIGNED=1` to build an unsigned `Payload/` zip without signing.

The server URL is set on the app's Settings tab (default `http://192.168.1.3:4610`, the PC).
The first launch of a build with that default replaces a saved Mac Mini address once and leaves
any other address alone (`ServerAddress` in ClaudioCore).

## macOS app (`ClaudioMac`)

`ios/project.yml` has a second app target, `ClaudioMac`, that links the same `Claudio` library
as the iOS app. Mac-only code lives in `Sources/Claudio/Mac/` behind `#if os(macOS)`, and
`AppEntry.swift`'s one `@main` sets up the Mac scenes: the main window (sidebar, list and
detail in a `NavigationSplitView`), the Settings window (⌘,), a menu bar item and a floating
New Task panel. The app is not sandboxed, has the hardened runtime on, and asks only for the
microphone. Its version line is its own: `MARKETING_VERSION` of `ClaudioMac`, tags
`claudio-mac-vX.Y.Z`, bundle ID `CLAUDIO_BUNDLE_ID` + `.mac`.

### Compile check on the PC

`scripts/check-macos-build` (part of `.claudio/check`) type-checks ClaudioCore and the whole
SwiftUI module for macOS against xtool's Darwin SDK, so iOS-only APIs leaking into shared code
fail on the PC. It does not link, sign or bundle the app; where swiftly or the SDK is missing
it prints "skipped" and exits 0.

```bash
scripts/check-macos-build
```

### Build on a Mac (immunemac)

```bash
cd ios && xcodegen && xcodebuild -project Claudio.xcodeproj -scheme ClaudioMac -configuration Debug build
```

### Release (`./deploy-mac`, on immunemac)

`./deploy-mac` bumps only the `ClaudioMac` versions in `ios/project.yml`, archives the app
signed with the team's Apple Development certificate (not notarized), zips it with `ditto`,
publishes `Claudio-mac-X.Y.Z.zip` and then `claudio-mac-manifest.json` to files.chiq.me,
commits the bump, tags `claudio-mac-vX.Y.Z`, pushes, and installs the build into
`/Applications` on the Mac it runs on. It must run from a clean `main`.

```bash
./deploy-mac                   # bump patch (0.1.0 -> 0.1.1)
./deploy-mac patch|minor|major
./deploy-mac 0.2.0             # explicit version
./deploy-mac --yes             # skip the confirmation prompt
./deploy-mac --no-install      # publish without replacing /Applications/Claudio.app here
./deploy-mac minor --summary "Headline" --note "Detail bullet"
```

It needs the same gitignored config as `./deploy`: `CLAUDIO_UPLOAD_BASE` in `.env`, and
`DEVELOPMENT_TEAM` (plus `CLAUDIO_BUNDLE_ID`) in `ios/Config/Local.xcconfig`. The manifest
looks like this, and the app's update banner reads it (`MacUpdateManifest`):

```json
{"version":"0.2.0","build":"7","url":"https://files.chiq.me/files/Claudio-mac-0.2.0.zip","sha256":"…","notes":["…"]}
```

The zip name carries the version because Cloudflare caches zips at the edge for hours; a
pinned name would serve the previous release and fail the checksum.

`./deploy` (iOS) bumps only `ClaudioiOS`, so the two releases never move each other's version.
Their shared plumbing is `scripts/deploy/release.rb`; its tests and the manifest's are
`ruby scripts/deploy/mac_builder_test.rb`, run by `.claudio/check` where Ruby is installed.

### Install on a Mac (`scripts/install-mac`)

`scripts/install-mac` puts a fresh Claudio in `/Applications` on the Mac it runs on, in this
order:

1. **Build** `ClaudioMac` from this checkout: `xcodegen`, then a Release `xcodebuild archive`
   signed with the team's Apple Development certificate. This is the same code `./deploy-mac`
   uses (`MacBuilder.build_local` in `scripts/deploy/mac_builder.rb`), minus the version bump,
   the zip and the publishing. It needs Xcode and `DEVELOPMENT_TEAM` in
   `ios/Config/Local.xcconfig`. The manifest URL baked into the app comes from
   `CLAUDIO_UPLOAD_BASE`, so the update banner still offers newer releases.
2. **Delete the old app:** quit the running Claudio, check that `/Applications/Claudio.app` is
   a real Claudio bundle (it refuses a symlink or another app), and move it aside.
3. **Move** the new `Claudio.app` into `/Applications`. Only after that is the old bundle
   deleted. If the swap fails, the old one is put back.
4. **Open** it.

The old app keeps running while the new one builds, so a failed build changes nothing.

```bash
scripts/install-mac              # build this checkout and install it (the default)
scripts/install-mac --download   # install the published release instead (no Xcode needed)
scripts/install-mac --app PATH   # install an already built Claudio.app
scripts/install-mac --no-open    # with any of the above: don't launch it
```

Building is the default because it needs nothing published and installs exactly the code you
have checked out. `--download` suits a Mac without Xcode: it reads
`claudio-mac-manifest.json`, downloads the zip and checks its SHA-256. A curl download has no
quarantine flag, so Gatekeeper opens the un-notarized app without asking. The same zip
downloaded in a browser would be refused. `./deploy-mac` installs on its own Mac through
`scripts/install-mac --app`.

After the first install, the update banner's **Install** button downloads newer releases,
checks them, swaps the bundle and relaunches.

### Hotkey, menu bar and notifications

- **New Task hotkey:** ⌃⌥Space by default, from any app (Carbon `RegisterEventHotKey`, no
  Accessibility permission). Change it in **Settings › General**: type a combination such as
  `ctrl+opt+space` and press Return. A combination another app owns is refused.
- **Menu bar item:** New Task, up to five open questions, the running task count and Open
  Claudio. Closing the last window keeps the app running there.
- **Notifications are local**, posted from the live WebSocket when the app is not frontmost,
  with the open question count on the Dock icon. The Mac gets no APNs push.

### Smoke list

Run on immunemac before each Mac release (none of it is covered by automated tests):

1. **Tasks › Inbox:** the outline shows status groups (Running split from Completing) and
   collapsible app groups beside a continuous status line, with no trailing arrows; every app
   group starts open and collapsed groups stay collapsed across relaunches; ⌘1 to ⌘5
   (⌘4 Cards, ⌘5 Orchestrator Queue);
   arrow keys skip headings and app rows; collapsing an app group keeps the open item on screen;
   with the list column at 300 pt, titles and tags wrap with no clipping or horizontal scroll;
   opening an item from a notification, the menu bar or ⌘K expands its app group and highlights it;
   select a question, answer with option digits and ⌘↩; swipe right on a draft approves it and
   right-click offers Approve and Approve project; right-click Copy Session Name works on Needs
   review, Waiting for your answer, Running and Completing tasks; ⌫ deletes the selected task
   after confirming.
2. **Tasks › Queued:** approved tasks waiting to run, in running order; one being edited stays listed;
   open one; drag one to another place and check it stays there after View › Reconnect to Server.
   With the agent cap full, right-click one › Force run: it shows "Forced", starts, and Orchestrator
   lists it apart from the slots in use; a swipe right does the same and dragging still works.
   With two or more new tasks not placed yet: they show above, under Waiting to be placed; drag one
   and check the order stays; open one: its details stay open while its row is gone, and it comes back
   when you leave; the one the orchestrator works on says "Being placed" and leaves once placed.
   **Tasks › Completed:** filter menu; ⌘F search; scrolling to the end loads more; open a done task,
   an answered question and a decided review.
3. **Task details:** server actions, edit on hold, a "Not placed yet" draft held while open and its
   app dropdown, Fix this problem, Follow-up task (⇧⌘N), Show
   in app graph (⌘G), Depends on…, Copy session, Open in VVTerm, Copy attach command, Delete.
4. **Graph:** pan (drag, two-finger scroll), pinch, ⌘-scroll zoom, ⌘0/⌘=/⌘-, layout,
   direction, Show done, Show all after Show in app graph, Approve N, edge Remove, Connect, drag from a card's anchor to another card, drag an arrow's tip to
   another card and to empty space, re-run orchestrator, right-click
   Open Details.
5. **Review:** comments, delete a section, diff, each of the four decisions closes the screen.
6. **New Task:** the ⌘N sheet and the ⌃⌥Space panel from another app (field focused, Cancel
   and Create shown); app dropdown opens with **Filter apps** focused; dictation, pause, resume, paste & send.
7. **Palette:** ⌘K finds commands, apps, tasks and completed items.
8. **Settings:** all seven tabs; change the server URL; change the hotkey.
9. **Background:** a notification for a new question and a new review; clicking it opens the
   item; Dock badge and menu bar count update live; Open Claudio and the Dock icon reopen a
   closed window.
10. **Update:** the banner appears for a newer manifest; Install relaunches into the new
    version.

## DevLog (debug records)

`Sources/Claudio/DevLog.swift` sends `DevLog.event(...)` records to claudio-runner's DevLog
receiver. It is off until **Settings → Debug Logging → DevLog URL** names a runner
(`<runner-host>:19480`) or `./deploy --devlog` bakes one in. See `../docs/devlog.md` for the
receiver, how to tail the log and the events the Show in app graph flow logs.

## Open in VVTerm

Tasks that have a runner machine and a tmux session show an **Open in VVTerm** button
(task inspector sheet on the graph, and a task's screen in the Inbox). VVTerm has no
URL scheme for sessions, so the button runs a Shortcut you create once, named
`Claudio Open in VVTerm`, through
`shortcuts://run-shortcut?name=Claudio%20Open%20in%20VVTerm&input=text&text=<json>`.
The input is `{"command":"tmux attach -t '<session>'","machine":"<runner>","session":"<session>"}`
(built by `VVTermLink` in ClaudioCore). In the Shortcut: Get Dictionary from Shortcut
Input; for each machine, If `machine` is its name, run VVTerm's **Send Text to Session**
with that Machine, Session Name = `session`, Text = `command`, Press Return on.
