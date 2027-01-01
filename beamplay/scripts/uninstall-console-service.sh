#!/bin/sh
set -eu
export PATH=/usr/bin:/bin
exec python3 -I "$(dirname "$0")/../system/console_service.py" uninstall "$@"
