#!/bin/sh
# Install beamplay-ui.desktop for this user so Dolphin offers "Open with
# beamplay" on video files. Copies to ~/.local/share/applications (nothing
# system-wide) and refreshes that folder's MIME cache. Undo:
#   rm ~/.local/share/applications/beamplay-ui.desktop
#   update-desktop-database ~/.local/share/applications
set -eu
UI_DIR=$(cd "$(dirname "$0")" && pwd)
DEST="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
mkdir -p "$DEST"
python3 - "$UI_DIR" > "$DEST/beamplay-ui.desktop.tmp" <<'PY'
from pathlib import Path
import sys

ui = Path(sys.argv[1])
# Exec is a quoted argument, parsed after desktop-entry string escapes.
# Backslashes therefore need four copies; quote, dollar and backtick need
# two before them. Percent signs must not become desktop field codes.
escapes = {"\\": "\\" * 4, '"': "\\" * 2 + '"', "$": "\\" * 2 + "$",
           "`": "\\" * 2 + "`", "%": "%%", "\n": r"\n", "\t": r"\t", "\r": r"\r"}
escaped = "".join(escapes.get(c, c) for c in str(ui))
sys.stdout.write((ui / "beamplay-ui.desktop").read_text().replace("@UI_DIR@", escaped))
PY
mv "$DEST/beamplay-ui.desktop.tmp" "$DEST/beamplay-ui.desktop"
if command -v update-desktop-database >/dev/null 2>&1; then
    update-desktop-database "$DEST"
fi
echo "installed $DEST/beamplay-ui.desktop"
