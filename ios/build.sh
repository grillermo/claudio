#!/usr/bin/env bash
# Build Claudio for iOS with xtool (works on Linux). Writes xtool/Claudio.app.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=/dev/null
[ -f "$HOME/.local/share/swiftly/env.sh" ] && . "$HOME/.local/share/swiftly/env.sh"
export PATH="$HOME/.local/bin:$PATH"
cd "$here"
xtool dev build "$@"
