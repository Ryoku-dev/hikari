#!/usr/bin/env bash
# Capture PNGs of the native window against the DEMO daemon, offscreen.
# One PNG per page per mode (dark, light) per style (lithic, material,
# adwaita, fluent), named <page>-<mode>-<style>.png in the given directory.
#
#   scripts/capture-window.sh /dev/shm/hikari-shots/foundation about now
#
# An entry is a route with an optional :state suffix, naming a state a
# click would reach:
#
#   library:list         the list view instead of the grid
#   library:empty        no games in the catalogue
#   library:error        the load failed, with Retry
#   add-game:covers      the cover choices after a search
#   accounts:signedout   all three stores signed out
#   accounts:login       the manual authorization-code flow open on Epic
#   settings:updates     an available update after the check
#   settings:dialog      the Wine remove confirm open
#   settings:wine        scrolled to the Wine and engine sections
#   settings:logs        scrolled to the artwork key and the log
#   downloads:busy       an install in flight and a game running
#   downloads:canceled   a canceled install waiting to be dismissed
#   now:running          a demo game launched while the window listens
#
# A detail route may also carry a tab query: game/epic/<id>?tab=settings,
# optionally &scroll=end. The route goes to --page, the state to the page
# through HIKARI_CAPTURE_STATE, the tab through LITHIC_GAME_TAB and
# LITHIC_GAME_SCROLL. PNGs are named <route>[-<state>]-<mode>-<style>.png
# with / ? = & flattened to _, so every picture lands in one folder.
# Daemon-side states are set up through the CLI (and one raw RPC the CLI
# has no verb for) before each run. Everything runs in a temp home under
# TMPDIR; nothing touches the real library, config or desktop. The daemon
# is killed by its exact PID.
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
out="${1:?usage: capture-window.sh <outdir> [page[:state] ...]}"
shift || true
specs=("$@")
if [ ${#specs[@]} -eq 0 ]; then specs=(now about); fi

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
(cd "$here" && go build -mod=vendor -o "$work/hikari" ./cmd/hikari)

# The CLI in the same temp runtime the daemon owns.
cli() {
	env -i PATH="$PATH" HOME="$work/home" XDG_RUNTIME_DIR="$work/runtime" \
		XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data" \
		XDG_CACHE_HOME="$work/cache" "$work/hikari" "$@"
}
# One raw RPC for a call the CLI has no verb for (install cancel).
rpc() {
	python3 - "$work/runtime/hikari.sock" "$1" "$2" <<'py'
import json, socket, sys
s = socket.socket(socket.AF_UNIX)
s.connect(sys.argv[1])
s.sendall((json.dumps({"jsonrpc": "2.0", "id": 1, "method": sys.argv[2],
                       "params": json.loads(sys.argv[3])}) + "\n").encode())
print(s.recv(65536).decode().strip())
py
}

# A Hikari-managed Wine build the remove confirm can act on, only when a
# settings:dialog capture asks for one.
seed_wine=0
for spec in "${specs[@]}"; do
	[ "$spec" = "settings:dialog" ] && seed_wine=1
done
if [ "$seed_wine" = 1 ]; then
	mkdir -p "$work/data/hikari/tools/wine/demo-wine/bin"
	printf '#!/bin/sh\nexit 0\n' > "$work/data/hikari/tools/wine/demo-wine/bin/wine"
	chmod +x "$work/data/hikari/tools/wine/demo-wine/bin/wine"
fi

# HIKARI_DEMO_INSTALL_MS slows the simulated download so a capture can catch
# it mid-flight; the page grabs 900 ms after load.
env -i PATH="$PATH" HOME="$work/home" DBUS_SESSION_BUS_ADDRESS="$dbus_address" \
	XDG_RUNTIME_DIR="$work/runtime" XDG_CONFIG_HOME="$work/config" \
	XDG_DATA_HOME="$work/data" XDG_CACHE_HOME="$work/cache" \
	HIKARI_DEMO_INSTALL_MS=600 \
	"$work/hikarid" --demo >"$work/daemon.log" 2>&1 &
daemon_pid=$!
for _ in $(seq 1 100); do
	[ -S "$work/runtime/hikari.sock" ] && break
	kill -0 "$daemon_pid"
	sleep 0.1
done
if ! [ -S "$work/runtime/hikari.sock" ]; then cat "$work/daemon.log"; exit 1; fi

# Bring the daemon to the state a capture needs, before every run: installs
# finish and sessions end, so each picture starts from the same place.
setup_state() {
	case "$1:$2" in
	accounts:signedout)
		for s in epic gog amazon; do cli auth logout "$s" >/dev/null; done ;;
	accounts:login)
		cli auth logout epic >/dev/null ;;
	downloads:busy|downloads:canceled)
		rpc game.install.cancel '{"store":"epic","id":"demo-epic-3"}' >/dev/null 2>&1 || true
		cli stop epic demo-epic-1 >/dev/null 2>&1 || true
		cli install epic demo-epic-3 --path "$work/home/games/mochi" >/dev/null
		if [ "$2" = busy ]; then cli launch epic demo-epic-1 >/dev/null; fi ;;
	esac
}

mkdir -p "$out"
for entry in "${specs[@]}"; do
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
			setup_state "$page" "$state"
			run_window() {
				timeout 30s env -i PATH="$PATH" HOME="$work/home" \
					XDG_RUNTIME_DIR="$work/runtime" XDG_CONFIG_HOME="$work/config" \
					XDG_DATA_HOME="$work/data" XDG_CACHE_HOME="$work/cache" \
					QT_QPA_PLATFORM=offscreen QT_FORCE_STDERR_LOGGING=1 QML_XHR_ALLOW_FILE_READ=1 \
					LITHIC_MODE="$mode" LITHIC_DESIGN="$design" LITHIC_CAPTURE_PATH="$png" \
					HIKARI_CAPTURE_STATE="$state" \
					LITHIC_GAME_TAB="$tab" LITHIC_GAME_SCROLL="$scroll" \
					"$bin" --page "$route"
			}
			if [ "$state" = canceled ]; then
				# The cancel must land while the page is open, so the terminal
				# event reaches the window before it grabs itself.
				run_window >"$log" 2>&1 &
				wpid=$!
				sleep 0.7
				rpc game.install.cancel '{"store":"epic","id":"demo-epic-3"}' >/dev/null 2>&1 || true
				wait "$wpid" || { cat "$log"; exit 1; }
			elif [ "$page:$state" = now:running ]; then
				# The launch lands after the window has subscribed, so the
				# game.state event reaches the page before it grabs itself.
				( sleep 0.7; cli launch epic demo-epic-1 --json ) >"$work/setup.log" 2>&1 &
				setup_pid=$!
				run_window >"$log" 2>&1 || { cat "$log"; exit 1; }
				wait "$setup_pid" 2>/dev/null || true
				cli stop epic demo-epic-1 >/dev/null 2>&1 || true
			else
				run_window >"$log" 2>&1 || { cat "$log"; exit 1; }
			fi
			if grep -Eq "qrc:/|QQmlApplicationEngine failed|ReferenceError|TypeError" "$log"; then
				cat "$log"
				exit 1
			fi
			if ! [ -s "$png" ]; then echo "no picture for $name $mode $design"; cat "$log"; exit 1; fi
			echo "captured $png"
		done
	done
done
