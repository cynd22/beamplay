#!/bin/sh
# Opt-in only. Git shares hooks between linked worktrees.
set -eu
cd "$(dirname "$0")/../.."
source_hook=beamplay/scripts/hooks/pre-push
hook=$(git rev-parse --git-path hooks/pre-push)
if [ -e "$hook" ] || [ -L "$hook" ]; then
 if cmp -s "$source_hook" "$hook"; then
  echo "beamplay pre-push hook already installed: $hook"
  exit 0
 fi
 echo "refusing to replace existing pre-push hook: $hook" >&2
 exit 1
fi
mkdir -p "$(dirname "$hook")"
cp "$source_hook" "$hook"
chmod +x "$hook"
echo "installed beamplay pre-push hook: $hook"
