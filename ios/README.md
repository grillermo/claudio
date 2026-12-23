# Claudio iOS app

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

## Text fields get a mic

Every free-text `TextField` / `TextEditor` ends its modifier chain with `.dictation($binding)`
(the `MicButton` in `Sources/Claudio/MicButton.swift`). A field where a mic makes no sense (URL,
token, number, model name, filter box, the New Task voice field) goes in
`dictation-allowlist.txt` with the reason instead. `scripts/check-dictation`, run by
`.claudio/check`, fails on any field that is in neither. See `docs/dictation-audit.md`.

## OTA deploy (`./deploy`)

`./deploy` bumps `MARKETING_VERSION` and `CURRENT_PROJECT_VERSION` in `ios/project.yml`, regenerates `ios/Claudio.xcodeproj` with `xcodegen`, builds an ad-hoc-signed `.ipa` and its OTA `manifest.plist`, publishes them to `files.chiq.me`, and commits, tags (`claudio-ota-vX.Y.Z`), and pushes.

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

The server URL is set on the app's Settings tab (default `http://192.168.1.1:4610`).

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
