#!/bin/sh
# Source from the module directory, keeping build caches in this project.
export GOCACHE="$PWD/.cache/go-build"
export GOMODCACHE="$PWD/.cache/gomod"

# openSUSE's pkg-config files carry this harmless flag; Go refuses flags it
# does not know.
export CGO_CFLAGS_ALLOW="${CGO_CFLAGS_ALLOW:--fno-strict-overflow}"

export TMPDIR="$PWD/.cache/tmp"
mkdir -p "$TMPDIR"
