#!/usr/bin/env bash
# Renders the Loops mockups to PNG. Needs python3 and html-to-png from agents-configs.
set -euo pipefail
cd "$(dirname "$0")"
python3 gen.py
for s in list detail edit stats stats-loop; do
  "$HOME/c/agents-configs/bin/html-to-png" "$s.html" "$s.png" 390x844
done
