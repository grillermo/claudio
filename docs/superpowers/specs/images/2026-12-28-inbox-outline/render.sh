#!/usr/bin/env bash
# Renders outline.html (two 390x844 phones side by side) and cuts it into one PNG per screen.
# Run on a Mac, so the font is the real San Francisco. Needs html-to-png and ImageMagick.
set -euo pipefail
cd "$(dirname "$0")"
"${HTML_TO_PNG:-$HOME/c/agents-configs/bin/html-to-png}" outline.html sheet.png 780x844
magick sheet.png -crop 780x1688+0+0 +repage -strip inbox.png
magick sheet.png -crop 780x1688+780+0 +repage -strip inbox-scrolled.png
rm sheet.png
