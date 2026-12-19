#!/usr/bin/env bash
# Capture PNGs of the native window against the DEMO daemon, offscreen.
# One PNG per page per mode (dark, light) per style (lithic, material,
# adwaita, fluent), named <page>-<mode>-<style>.png in the given directory.
#
#   scripts/capture-window.sh /dev/shm/hikari-shots/foundation about now
#
# A page may carry a state suffix, "now:running": the demo game is launched
# while the window listens, so the shot shows a live session. Without a
# suffix the page is captured as it opens.
#
# Everything runs in a temp home under TMPDIR; nothing touches the real
# library, config or desktop. The daemon is killed by its exact PID.
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
out="${1:?usage: capture-window.sh <outdir> [page ...]}"
shift || true
pages=("$@")
if [ ${#pages[@]} -eq 0 ]; then pages=(now about); fi

bin="$here/window/build/hikari-ui"
[ -x "$bin" ] || bash "$here/scripts/build-window-qml.sh"

work="$(mktemp -d "${TMPDIR:-/dev/shm}/hikari-capture.XXXXXX")"
mkdir -p "$work/home" "$work/runtime" "$work/config" "$work/data" "$work/cache"
# A bus address nothing answers on: the daemon's keyring lookup fails fast
# to its 0600 file instead of waiting on a secret service unlock prompt.
# Nothing here touches the real session bus.
dbus_address="unix:path=$work/no-bus"
daemon_pid=""
cleanup() {
	if [ -n "$daemon_pid" ]; then kill "$daemon_pid" 2>/dev/null || true; fi
	rm -rf "$work"
}
trap cleanup EXIT

(cd "$here" && go build -mod=vendor -o "$work/hikarid" ./cmd/hikarid)
env -i PATH="$PATH" HOME="$work/home" DBUS_SESSION_BUS_ADDRESS="$dbus_address" \
	XDG_RUNTIME_DIR="$work/runtime" XDG_CONFIG_HOME="$work/config" \
	XDG_DATA_HOME="$work/data" XDG_CACHE_HOME="$work/cache" \
	"$work/hikarid" --demo >"$work/daemon.log" 2>&1 &
daemon_pid=$!
for _ in $(seq 1 100); do
	[ -S "$work/runtime/hikari.sock" ] && break
	kill -0 "$daemon_pid"
	sleep 0.1
done
if ! [ -S "$work/runtime/hikari.sock" ]; then cat "$work/daemon.log"; exit 1; fi

mkdir -p "$out"
want_cli=""
for entry in "${pages[@]}"; do
	case "$entry" in *:running) want_cli=1 ;; esac
done
if [ -n "$want_cli" ]; then
	(cd "$here" && go build -mod=vendor -o "$work/hikari" ./cmd/hikari)
fi
for entry in "${pages[@]}"; do
	page="${entry%%:*}"
	state=""
	case "$entry" in *:*) state="${entry#*:}" ;; esac
	for mode in dark light; do
		for design in lithic material adwaita fluent; do
			png="$out/$page-$mode-$design.png"
			log="$work/window.log"
			# The page learns what is running from game.state events only, so
			# the launch must land after the window has subscribed.
			setup_pid=""
			if [ "$page" = now ] && [ "$state" = running ]; then
				(
					sleep 0.7
					env -i PATH="$PATH" HOME="$work/home" XDG_RUNTIME_DIR="$work/runtime" \
						XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data" \
						"$work/hikari" launch epic demo-epic-1 --json
				) >"$work/setup.log" 2>&1 &
				setup_pid=$!
			fi
			timeout 30s env -i PATH="$PATH" HOME="$work/home" \
				XDG_RUNTIME_DIR="$work/runtime" XDG_CONFIG_HOME="$work/config" \
				XDG_DATA_HOME="$work/data" XDG_CACHE_HOME="$work/cache" \
				QT_QPA_PLATFORM=offscreen QT_FORCE_STDERR_LOGGING=1 QML_XHR_ALLOW_FILE_READ=1 \
				LITHIC_MODE="$mode" LITHIC_DESIGN="$design" LITHIC_CAPTURE_PATH="$png" \
				"$bin" --page "$page" >"$log" 2>&1 || { cat "$log"; exit 1; }
			if [ -n "$setup_pid" ]; then
				wait "$setup_pid" 2>/dev/null || true
				env -i PATH="$PATH" HOME="$work/home" XDG_RUNTIME_DIR="$work/runtime" \
					XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data" \
					"$work/hikari" stop epic demo-epic-1 --json >/dev/null 2>&1 || true
			fi
			if grep -Eq "qrc:/|QQmlApplicationEngine failed|ReferenceError|TypeError" "$log"; then
				cat "$log"
				exit 1
			fi
			if ! [ -s "$png" ]; then echo "no picture for $page $mode $design"; cat "$log"; exit 1; fi
			echo "captured $png"
		done
	done
done