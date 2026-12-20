# Claudio iOS app

The code is a Swift package (`Package.swift`):

- `Sources/ClaudioCore`: models, answer rules, and quick-action URL mapping, plain Foundation.
- `Sources/Claudio`: the SwiftUI app, `@main` included.

## Build and test

- **Core tests, any machine** (on Linux, the env var leaves the SwiftUI target out):

  ```bash
  CLAUDIO_CORE_ONLY=1 swift test
  ```

- **iOS build check on the PC:** `./build.sh` runs `xtool dev build` and writes `xtool/Claudio.app`.
- **Release install on the phone** (Mac only): `./deploy` from the repo root.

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
