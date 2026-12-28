#!/usr/bin/env bash
# Renders each proposal page (four 390x844 phones side by side) and cuts it into one PNG per screen.
# Run on a Mac, so -apple-system is the real San Francisco font. Needs html-to-png; ImageMagick cuts.
set -euo pipefail
cd "$(dirname "$0")"
render=${HTML_TO_PNG:-$HOME/c/agents-configs/bin/html-to-png}
case "${1:-all}" in
  sheets | all) for p in a-cards b-bands c-outline; do "$render" "$p.html" "$p-sheet.png" 1560x844; done ;;&
  cut | all)
    for p in a-cards b-bands c-outline; do
      x=0
      for s in inbox inbox-scrolled queued completed; do
        magick "$p-sheet.png" -crop "780x1688+$x+0" +repage -strip -define png:compression-level=9 "$p-$s.png"
        x=$((x + 780))
      done
      rm "$p-sheet.png"
    done ;;
esac
