#!/usr/bin/env bash
# Capture PNGs of the native window against the DEMO daemon, offscreen.
# One PNG per page per mode (dark, light) per style (lithic, material,
# adwaita, fluent), named <page>-<mode>-<style>.png in the given directory.
#
#   scripts/capture-window.sh /dev/shm/hikari-shots/foundation about now
#
# An entry may be page:state (library:list, library:empty, library:error,
# add-game:covers) to reach a capture-gated state of that page, or a detail
# route with a tab query (game/epic/<id>?tab=settings&scroll=end).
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
for entry in "${pages[@]}"; do
	# An entry is a route with an optional :state suffix (library:list,
	# game/epic/<id>?tab=settings). The route goes to --page, the state to
	# the page through HIKARI_CAPTURE_STATE, a ?tab= query through
	# LITHIC_GAME_TAB and LITHIC_GAME_SCROLL. File names flatten the route
	# and append the state, so every picture lands in one folder.
	page="${entry%%:*}"
	state=""
	[ "$entry" != "$page" ] && state="${entry#*:}"
	route="${page%%\?*}"
	tab=""
	scroll=""
	case "$page" in *"?tab="*) tab="${page##*"?tab="}" ;; esac
	case "$page" in *"&scroll=end"*) scroll="end"; tab="${tab%%&*}" ;; esac
	name="$(printf '%s' "$page" | tr '/?=&' '____')${state:+-$state}"
	for mode in dark light; do
		for design in lithic material adwaita fluent; do
			png="$out/$name-$mode-$design.png"
			log="$work/window.log"
			timeout 30s env -i PATH="$PATH" HOME="$work/home" \
				XDG_RUNTIME_DIR="$work/runtime" XDG_CONFIG_HOME="$work/config" \
				XDG_DATA_HOME="$work/data" XDG_CACHE_HOME="$work/cache" \
				QT_QPA_PLATFORM=offscreen QT_FORCE_STDERR_LOGGING=1 QML_XHR_ALLOW_FILE_READ=1 \
				LITHIC_MODE="$mode" LITHIC_DESIGN="$design" LITHIC_CAPTURE_PATH="$png" \
				HIKARI_CAPTURE_STATE="$state" \
				LITHIC_GAME_TAB="$tab" LITHIC_GAME_SCROLL="$scroll" \
				"$bin" --page "$route" >"$log" 2>&1 || { cat "$log"; exit 1; }
			if grep -Eq "qrc:/|QQmlApplicationEngine failed|ReferenceError|TypeError" "$log"; then
				cat "$log"
				exit 1
			fi
			if ! [ -s "$png" ]; then echo "no picture for $name $mode $design"; cat "$log"; exit 1; fi
			echo "captured $png"
		done
	done
done