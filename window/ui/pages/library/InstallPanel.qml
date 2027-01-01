import QtQuick
import QtQuick.Layouts
import QtQuick.Dialogs
import Lithic
import "../.."

// The install panel the game page shows for a title that is not installed:
// destination folder, size estimates, optional add-ons and the install button.
// A shared part (the web InstallPanel.tsx) so the game page can drop it in.
// It starts the install through game.install and reports the outcome; the
// progress it is given comes from the install.progress events.
ColumnLayout {
    id: panel
    objectName: "installPanel"

    Layout.fillWidth: true
    Layout.minimumWidth: 0

    property var game: null
    property var info: null
    property var progress: null

    signal started(string note)
    signal failed(string message)

    property string path: ((game || {}).install_path || "$HOME/Games/Hikari").replace("$HOME", "~")
    property var picked: []
    property bool busy: false

    function formatBytes(bytes) {
        if (!bytes || bytes <= 0) return ""
        const gib = bytes / 1073741824
        if (gib >= 1) return gib.toFixed(1) + " GiB"
        return Math.round(bytes / 1048576) + " MiB"
    }
    function toggleDlc(id) {
        picked = picked.includes(id) ? picked.filter(x => x !== id) : picked.concat([id])
    }
    function start() {
        if (path.trim() === "" || busy) return
        busy = true
        const g = panel.game
        Hikari.call("game.install", {
            store: g.store, id: g.id, path: path.trim(), platform: g.platform || "Windows", dlcs: picked
        }, () => {
            busy = false
            hikari.notify(Lithic.tr("Install started: %1.").arg(g.title))
            panel.started("Installing")
        }, message => {
            busy = false
            panel.failed(message)
        })
    }

    FolderDialog {
        id: choose
        onAccepted: {
            const picked = Hikari.localPath(choose.selectedFolder)
            if (!picked) { hikari.notify(Lithic.tr("Only local folders can be selected.")); return }
            panel.path = picked
        }
    }

    Label { text: Lithic.tr("Install location"); typeRole: "section" }
    BodyText { text: Lithic.tr("Engine size estimates load before files are written to disk."); muted: true }
    Slab {
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s4

            PathField {
                Layout.fillWidth: true
                label: Lithic.tr("Destination folder")
                kind: "folder"
                placeholder: "~/Games/Hikari"
                path: panel.path
                onEdited: path => panel.path = path
                onChooseRequested: choose.open()
            }
            Flow {
                Layout.fillWidth: true
                visible: panel.formatBytes((panel.info || {}).download_size) !== "" || panel.formatBytes((panel.info || {}).disk_size) !== ""
                spacing: LithicTokens.space.s2
                Claim { tone: "idle"; visible: panel.formatBytes((panel.info || {}).download_size) !== ""; text: Lithic.tr("Download: %1").arg(panel.formatBytes((panel.info || {}).download_size)) }
                Claim { tone: "idle"; visible: panel.formatBytes((panel.info || {}).disk_size) !== ""; text: Lithic.tr("On disk: %1").arg(panel.formatBytes((panel.info || {}).disk_size)) }
            }
            ColumnLayout {
                Layout.fillWidth: true
                visible: ((panel.info || {}).dlcs || []).length > 0
                spacing: LithicTokens.space.s2
                Label { text: Lithic.tr("Optional add-ons"); typeRole: "caption"; inkRole: "fg2" }
                Flow {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Repeater {
                        model: (panel.info || {}).dlcs || []
                        delegate: Plaque {
                            required property var modelData
                            small: true
                            kind: panel.picked.includes(modelData.id) ? "on" : "line"
                            text: modelData.title
                            onClicked: panel.toggleDlc(modelData.id)
                        }
                    }
                }
            }
            ColumnLayout {
                Layout.fillWidth: true
                visible: !!panel.progress
                spacing: LithicTokens.space.s2
                BladeProgress {
                    Layout.fillWidth: true
                    value: panel.progress && typeof panel.progress.percent === "number" ? panel.progress.percent / 100 : 0
                    indeterminate: !(panel.progress && typeof panel.progress.percent === "number")
                    active: true
                }
                Label {
                    Layout.fillWidth: true
                    typeRole: "mono"
                    inkRole: "fg2"
                    text: panel.progress ? [panel.progress.state,
                        typeof panel.progress.percent === "number" ? panel.progress.percent.toFixed(1) + "%" : "",
                        panel.progress.bytes].filter(Boolean).join(" · ") : ""
                }
            }
            RowLayout {
                Layout.fillWidth: true
                Plaque {
                    kind: "gold"
                    glyph: "download"
                    text: Lithic.tr("Start install")
                    objectName: "startInstall"
                    busy: panel.busy
                    enabled: panel.path.trim() !== ""
                    onClicked: panel.start()
                }
                Item { Layout.fillWidth: true }
            }
        }
    }
}