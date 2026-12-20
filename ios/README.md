# Claudio iOS app

The code is a Swift package (`Package.swift`):

- `Sources/ClaudioCore`: models and answer rules, plain Foundation.
- `Sources/Claudio`: the SwiftUI app, `@main` included.

## Build and test

- **Core tests, any machine** (on Linux, the env var leaves the SwiftUI target out):

  ```bash
  CLAUDIO_CORE_ONLY=1 swift test
  ```

- **iOS build check on the PC:** `./build.sh` runs `xtool dev build` and writes `xtool/Claudio.app`.
- **Release install on the phone** (Mac only): `./deploy` from the repo root.
  - It needs `project.yml`, generated with `xcodegen`.
  - It needs `Config/Local.xcconfig`, which holds `DEVELOPMENT_TEAM` and is gitignored.
  - Set up from the `ios-ota-deploy` skill.

The server URL is set on the app's Settings tab (default `http://192.168.1.1:4610`).
