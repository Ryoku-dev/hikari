# Vendored Lithic

Lithic comes from Ryoku-dev/ryoku at d3d94858eb3c8c07c8e1642f7866d4c254a3faf9.
Run `docs/lithic/library/qml/install.sh "$PWD/window/ui/vendor/qml"` from the
Hikari checkout using the script in the desktop source tree to refresh it,
then update the commit above. Never edit files under `qml/Lithic` here: fix
the library in the desktop repo and re-vendor.

The module uses the project's GPLv3 license, which matches Hikari's
GPL-3.0-or-later. The bundled font licenses are next to the fonts in
`go/fonts`. `Lithic.qml` loads those faces from `../../go/fonts` beside the
module, so keep both directories together.