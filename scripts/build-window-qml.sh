#!/usr/bin/env bash
# Builds the native Qt Quick window (window/, its own Go module). The web
# window and its packaging are untouched: this produces a separate binary.
# Needs Qt6 dev files (pkg-config Qt6Quick) and the vendored Go tree.
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
out="${1:-$here/window/build/hikari-ui}"

make -C "$here/window" build
if [ "$(realpath "$out")" != "$(realpath "$here/window/build/hikari-ui")" ]; then
	install -Dm755 "$here/window/build/hikari-ui" "$out"
fi
echo "built $out"