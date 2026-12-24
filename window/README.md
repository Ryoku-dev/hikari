# The native QML window

`hikari-ui` here is the native Qt Quick window, built the way RyoManager was
rewritten: a small Go + cgo Qt bridge, one generic RPC door, and the Lithic
library vendored from the Ryoku desktop. It is the shipping window; this
module is its own Go module so the root `go build ./...` never needs Qt, and
CI runs its tests offscreen (`make -C window test`).

The daemon stays the only writer. This process calls RPCs and reads files the
desktop owns (the Ryoku palette); it never edits `state.json`, `settings.toml`
or a game prefix.

## Build, test, capture

```sh
scripts/build-window-qml.sh            # -> window/build/hikari-ui (needs Qt6 dev files)
make -C window test                    # Go tests + qmltestrunner, lithic and material
scripts/capture-window.sh /dev/shm/hikari-shots/<name> about now
```

The capture script starts the DEMO daemon in a temp home (nothing touches the
real library or config), runs the window offscreen once per page per mode
(dark, light) per style (lithic, material, adwaita, fluent), and writes
`<page>-<mode>-<style>.png`. `LITHIC_CAPTURE_PATH` is the hook: when set, the
window grabs itself 900 ms after the page loads and exits.

Run the window against the demo daemon by hand:

```sh
go build -o /tmp/hikarid ./cmd/hikarid
XDG_RUNTIME_DIR=/tmp/hikari-dev-runtime /tmp/hikarid --demo &   # mind the socket claim
XDG_RUNTIME_DIR=/tmp/hikari-dev-runtime window/build/hikari-ui --page library
```

## File layout

| Path | What lives there |
| --- | --- |
| `main.go`, `qt.go`, `qt.cpp`, `daemon.go` | the bridge: single instance lock, the Qt side, the unix-socket link to hikarid |
| `ui/Main.qml` | the frame: routes, sidebar, masthead, stage, notices, confirm dialog |
| `ui/Hikari.qml` | the page-facing bridge singleton (`Hikari.call`, events, native extras) |
| `ui/Pages.js` | the route table: keys, names, indexes, kanji, glyphs, search terms |
| `ui/*.qml` | frame components (Sidebar, NavRow, Masthead, PageView, PageHeader, Tone, ...) |
| `ui/pages/<Name>Page.qml` | one file per page. Page-local components go in `ui/pages/<name>/` |
| `ui/vendor/qml/Lithic`, `ui/vendor/go/fonts` | the vendored library, see `ui/vendor/README.md` |
| `tests/tst_*.qml` | qmltestrunner tests, on a fake bridge |

A new page: add `ui/pages/<Name>Page.qml`, register it in `ui/Pages.js` (a tree
entry under a folder, or a detail route in `details`), and add a test. Do not
add Go code for a page: every daemon RPC already goes through `Hikari.call`.

## Calling the daemon

`Hikari` is a singleton; every page and component sees it. One generic call:

```qml
Hikari.call("library.list", {store: "epic"}, result => {
    games = result.games            // the daemon's JSON result, parsed
}, error => {
    hikari.notify(error)            // a readable message, never a code
})
```

- The method name is the daemon's RPC name (`cmd/hikarid/*.go`, the same ones
  the CLI uses). Params are a plain object, `{}` when
  omitted. Both callbacks are optional; without `failed`, an error becomes a
  notice on its own.
- Calls run concurrently on the Go side; a slow call (a browser login takes
  minutes) never blocks the next one. Replies to a page that has closed are
  dropped, so a callback may simply never fire after navigation.
- `Hikari.refreshStatus()` re-reads `daemon.status`. The shared copy lives on
  `Hikari.status`, `Hikari.version`, `Hikari.daemonState` (`"live"` or
  `"offline"`) and `Hikari.daemonError`. About is the reference page.
- Long work: show `Waiting { active: busy; text: "Installing" }`, not a spinner
  of your own.

### Events

```qml
Connections {
    target: Hikari
    function onEvent(name, data) {
        if (name === "library.changed") reload()
        if (name === "install.progress") progress = data   // parsed JSON
    }
}
```

Every daemon event arrives here with its name and parsed params, plus
`daemon.state` (`{state: "live" | "offline", error?}`) from the link itself.
The nxm:// link the desktop handed the window is on `hikari.pendingLink`.

### Native extras

The same surface the web window's host bridge gave:

```qml
Hikari.copy(text)                  // clipboard
Hikari.openUrl("https://...")      // the desktop browser
Hikari.localPath(dialog.selectedFile)   // file:// URL -> path

import QtQuick.Dialogs
FileDialog { id: pick; onAccepted: path = Hikari.localPath(pick.selectedFile) }
FolderDialog { id: dir; onAccepted: path = Hikari.localPath(dir.selectedFolder) }
```

### The frame

`hikari` (the Main.qml root) owns the window, not the daemon:

- `hikari.navigate("library")`, `hikari.navigate("game/epic/" + encodeURIComponent(id))`,
  `hikari.navigate("mods/" + encodeURIComponent(game))`, `hikari.navigate("add-game")`.
  Routes: `now library store mods downloads accounts settings about`, plus the
  detail routes `game/<store>/<id>`, `mods/<game>` and `add-game`. A page reads
  its part after the key from `hikari.subpage`.
- `hikari.notify(text)` for a placard notice, or `hikari.notify(text, label,
  action)` to offer one small action on it (the settings and mod toggles use
  it for Undo); `hikari.confirm(title, description,
  done, requiredText)` for an irreversible action (the confirm dialog types the
  word when `requiredText` is set).
- `hikari.refresh()` calls the page's own `refresh()` when it defines one, else
  re-reads the daemon status. Define `function refresh()` on the page root for
  F5 and the masthead button.
- Sections: a page that exposes `sectionItems` (see PageView) gets the outline
  under its sidebar row and the masthead's read-progress ruler for free.

The frame draws the page title (the masthead and the heading above the stage).
A detail page names itself through `hikari.detailTitle` once its data loads;
the title page shows that in the masthead as `STORE · Title` (never the raw
id) and carries its one heading in the hero slab, so the frame draws no second
title above it.
A page's `PageHeader` carries the lead, state line and facts; a hero page
(About, the title page) sets its own heading in the body. Do not repeat the
page name in the page body.

## Lithic rules

- `import Lithic` and use its parts: `PageView`, `Panel`, `SettingRow`,
  `SectionTitle`, `Action`, `IconButton`, `Empty`, `Waiting`, `Field`, `Slab`,
  `Dialog`, `Segmented`, `Tabs`, `Search`, `Glyph`, `Label`. The frame wrappers
  in `ui/` are the house sizes; prefer them over raw library parts where one
  exists.
- Never write a colour value or a corner radius by hand. Colours come from
  roles (`Lithic.fg`, `Lithic.fg2`, `Lithic.sel`, `Lithic.paint("navOn")`,
  `hikari.tone.*`); corners from `Lithic.partCorner` / the style's tokens;
  spacing from `LithicTokens.space`. One part, one shape: fill, state layer,
  ring and clip share one corner.
- The four styles and light/dark/follow come from the desktop through Lithic
  (`Lithic.style`, `Lithic.reload()` on the watcher). An app sets none of them.
  Check a new page in all four: the capture script does exactly that.
- Motion: state changes at once, motion only follows, on `Lithic.duration()`
  and the style's curve; honour `Lithic.reduceMotion`. Nothing animates at
  rest. The frame already animates page arrival; do not add a second entrance.
- Icons are `Glyph { name: "..." }` (Material Symbols ligatures), never emoji.

## Copy rules

Plain sentences addressed to the reader, sentence case, no em-dash, no
exclamation mark, no emoji. A page lead says what the page governs. Errors say
what happened and what to do next. Plaques say their verb ("Retry", "Copy",
"Open"), one gold action per view. Row details drop the final period; leads,
notices and dialog text keep it. The kanji gloss in Pages.js is the real
Japanese word for the place; it shows only while the desktop's glosses are on.
The full rules are in the desktop's `docs/lithic/copy.md`.

## Translations

The window uses the desktop's shared catalog (`i18n/`); the English string is
the key. Wrap every visible or spoken string in `Lithic.tr("...")`, one key per
sentence, with `%1` and `.arg()`, and two keys for singular and plural. The
daemon and CLI stay English: list a message the window shows in `words.go` and
draw it through `Hikari.say`.

## Adding a test

`tests/tst_<name>.qml`, a `TestCase` with `when: windowShown`. Copy the fake
`nativeBridge` QtObject from `tst_frame.qml` (it answers `daemon.status` and
records calls), reset the `Hikari` singleton in `init()`, and create the window
with `createTemporaryObject`. Never contact the real daemon or desktop. Run:

```sh
make -C window test
```

which runs qmltestrunner offscreen in the default style and in Material. A fix
for a defect gets a test that fails on the old code.

## Screenshots

```sh
scripts/capture-window.sh /dev/shm/hikari-shots/<name> <page> [page ...]
```

One PNG per page per mode per style, offscreen, against the demo daemon. Look
at the pictures beside the style's numbers in the desktop docs; a clean stderr
is part of the check (the script fails on any QML warning).

## The link, in one paragraph

`daemon.go` dials `$XDG_RUNTIME_DIR/hikari.sock` per call (the CLI's pattern),
so concurrent RPCs never share a read loop; one held connection subscribes to
events and pumps them to QML. When the daemon is absent it starts it (AppImage
runtime copy, sibling binary, user service, PATH). `qt.cpp` queues replies and
events onto the Qt thread and watches the Ryoku palette files for
`Lithic.reload()`. The window locks `$XDG_RUNTIME_DIR/hikari-qml.lock` so a
second launch exits instead of opening another window.
