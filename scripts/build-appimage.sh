#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
version="${1:?usage: scripts/build-appimage.sh <version> [arch]}"
version="${version#v}"
commit="$(git -C "$here" rev-parse HEAD 2>/dev/null || echo "")"
arch="${2:-x86_64}"
tool="${APPIMAGETOOL:-$(command -v appimagetool || true)}"
if [ -z "$tool" ]; then
	echo "build-appimage.sh: appimagetool not found; install it or set APPIMAGETOOL" >&2
	exit 1
fi
dist="$here/dist"
work="$(mktemp -d)"
tmp_out=""
trap 'rm -rf "$work" "${tmp_out:-}"' EXIT
appdir="$work/Hikari.AppDir"
mkdir -p "$appdir/usr/bin" "$appdir/usr/share/hikari" "$appdir/usr/share/applications" \
	"$appdir/usr/share/icons/hicolor/scalable/apps" "$appdir/usr/share/icons/hicolor/256x256/apps" \
	"$appdir/usr/share/licenses/hikari"

(cd "$here" && go build -trimpath -ldflags "-s -w -X main.version=$version -X main.commit=$commit" -o "$appdir/usr/bin/hikarid" ./cmd/hikarid)
(cd "$here" && go build -trimpath -ldflags "-s -w -X main.version=$version -X main.commit=$commit" -o "$appdir/usr/bin/hikari" ./cmd/hikari)
"$here/scripts/build-window-qml.sh" "$appdir/usr/bin/hikari-ui"

# Bundle the Qt runtime so the window starts on a machine with no Qt installed.
# linuxdeploy and its Qt plugin resolve the window's libraries, QML imports and
# platform plugins into the AppDir; appimagetool below only packs the result.
# Both are fetched the way CI fetches appimagetool and run extracted so no FUSE
# is needed. NO_STRIP keeps linuxdeploy's bundled strip, too old for some hosts,
# from failing on newer relocations.
ld="${LINUXDEPLOY:-$(command -v linuxdeploy || true)}"
ldqt="${LINUXDEPLOY_PLUGIN_QT:-$(command -v linuxdeploy-plugin-qt || true)}"
if [ -z "$ld" ]; then
	ld="$work/linuxdeploy-x86_64.AppImage"
	curl -fsSL --retry 3 -o "$ld" \
		https://github.com/linuxdeploy/linuxdeploy/releases/download/continuous/linuxdeploy-x86_64.AppImage
	chmod +x "$ld"
fi
if [ -z "$ldqt" ]; then
	ldqt="$work/linuxdeploy-plugin-qt-x86_64.AppImage"
	curl -fsSL --retry 3 -o "$ldqt" \
		https://github.com/linuxdeploy/linuxdeploy-plugin-qt/releases/download/continuous/linuxdeploy-plugin-qt-x86_64.AppImage
	chmod +x "$ldqt"
fi
# The window's QML is baked into the binary, so point the import scanner at the
# sources; Lithic is vendored beside them. Deploy the wayland platform plugin
# too (xcb is the default). The plugin leaves out the Qt wayland graphics
# integration and the icon engines, so copy those in by hand.
qmake="$(command -v qmake6 || command -v qmake || true)"
if [ -z "$qmake" ]; then
	echo "build-appimage.sh: qmake6 is needed to locate the Qt plugins" >&2
	exit 1
fi
qtplugins="$("$qmake" -query QT_INSTALL_PLUGINS)"
# some Qt6 packages ship kimg_jxr.so with missing libjpegxr/libjxrglue deps.
# linuxdeploy-plugin-qt scans every plugin and dies on it, so hand its scan
# stub libs and remove the plugin afterwards.
jxr_stub=""
jxr_missing=()
if [ -f "$qtplugins/imageformats/kimg_jxr.so" ]; then
	while read -r missing _; do
		if [ "${missing:-}" != "" ]; then
			jxr_missing+=("$missing")
		fi
	done < <(ldd "$qtplugins/imageformats/kimg_jxr.so" 2>/dev/null | awk '/not found/ {print $1, $2}')
fi
if [ "${#jxr_missing[@]}" -gt 0 ]; then
	libm="$(ldconfig -p | awk '/libm\.so\.6/ && !found {print $NF; found=1}')"
	if [ -n "$libm" ]; then
		jxr_stub="$work/qt-stub"
		mkdir -p "$jxr_stub"
		for missing in "${jxr_missing[@]}"; do
			ln -sf "$libm" "$jxr_stub/$missing"
		done
	fi
fi
LD_LIBRARY_PATH="${jxr_stub:+$jxr_stub${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}}" \
APPIMAGE_EXTRACT_AND_RUN=1 NO_STRIP=1 \
	QMAKE="$qmake" \
	QML_SOURCES_PATHS="$here/window/ui" \
	QML_MODULES_PATHS="$here/window/ui/vendor/qml" \
	EXTRA_PLATFORM_PLUGINS="libqwayland.so" \
	PATH="$(dirname "$ldqt"):$PATH" \
	"$ld" --appdir "$appdir" --plugin qt
if [ -n "$jxr_stub" ]; then
	rm -f "$appdir/usr/plugins/imageformats/kimg_jxr.so"
	for missing in "${jxr_missing[@]}"; do
		rm -f "$appdir/usr/lib/$missing" "$appdir/usr/lib64/$missing"
	done
fi
cp -a "$qtplugins/wayland-graphics-integration-client" "$appdir/usr/plugins/"
cp -a "$qtplugins/iconengines" "$appdir/usr/plugins/"

# The store engines ship inside the image so Epic/GOG/Amazon sign in works on
# a fresh install with nothing on PATH (issue #10). Pinned releases, sha256
# verified, cached between builds. Fetched after the Qt bundling so linuxdeploy
# resolves only the window's dependencies, not the engines'.
"$here/scripts/fetch-engines.sh" "$appdir/usr/bin" "$arch"
"$here/scripts/build-backend.sh" "$appdir/usr/share/hikari/amethyst_filegraph.abi3.so"
if [ "$("$appdir/usr/bin/hikarid" --version | awk '{print $2}')" != "$version" ]; then
	echo "build-appimage.sh: the daemon reports the wrong version" >&2
	exit 1
fi
install -m755 "$here/packaging/appimage/AppRun" "$appdir/AppRun"
install -m644 "$here/packaging/hikari-appimage.desktop" "$appdir/hikari.desktop"
install -m644 "$here/packaging/hikari-appimage.desktop" "$appdir/usr/share/applications/hikari.desktop"
install -m644 "$here/packaging/hikari.svg" "$appdir/hikari.svg"
install -m644 "$here/packaging/hikari.svg" "$appdir/usr/share/icons/hicolor/scalable/apps/hikari.svg"
# appimagetool rejects an SVG .DirIcon (it must be a PNG) and otherwise warns
# that it will refuse to build in a future release. The PNG beside the desktop
# entry is what it turns into .DirIcon; keep the two in step with
# rsvg-convert -w 256 -h 256 packaging/hikari.svg -o packaging/hikari.png.
install -m644 "$here/packaging/hikari.png" "$appdir/hikari.png"
install -m644 "$here/packaging/hikari.png" "$appdir/usr/share/icons/hicolor/256x256/apps/hikari.png"
install -m644 "$here/LICENSE" "$here/NOTICE" "$appdir/usr/share/licenses/hikari/"

mkdir -p "$dist"
out="$dist/hikari-v$version-$arch.AppImage"
tmp_out="$dist/.hikari-v$version-$arch.AppImage.new.$$"
runner=()
case "$tool" in
	*.AppImage) runner=(--appimage-extract-and-run) ;;
esac
ARCH="$arch" "$tool" "${runner[@]}" --no-appstream "$appdir" "$tmp_out"
chmod 755 "$tmp_out"
mv -f "$tmp_out" "$out"
(cd "$dist" && sha256sum "$(basename "$out")" > "$(basename "$out").sha256")
echo "appimage $version:"
echo "  $out"
echo "  $out.sha256"
