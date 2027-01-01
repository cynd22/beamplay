#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
python3 tools/check_c_strings.py
if ! command -v clang-format >/dev/null 2>&1; then
 echo 'warning: clang-format is missing (expected major 23); skipping C format check' >&2
 exit 0
fi
version=$(clang-format --version)
major=$(printf '%s\n' "$version" | sed -n 's/.*version \([0-9][0-9]*\).*/\1/p')
if [ "$major" != 23 ]; then
 echo "warning: clang-format major ${major:-unknown} differs from 23; skipping C format check" >&2
 exit 0
fi
clang-format --style=file --dry-run --Werror internal/present/native.c \
 internal/present/native_*.[ch] internal/gpu/shim.c
