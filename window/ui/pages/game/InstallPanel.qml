import QtQuick
import QtQuick.Layouts
import QtQuick.Dialogs
import Lithic
import "../.."
import "Format.js" as Format

// The web InstallPanel: destination folder, engine size estimates, optional
// add-ons and the one gold Start install. The daemon owns the install job;
// progress arrives on install.progress and the page passes it in.
Panel {
    id: install

    property var game: null
    property var info: null
    property var progress: null
    property string path: ""
    property var picked: []
    property bool busy: false

    signal started()
    signal failed(string message)

    title: "Install location"

    Component.onCompleted: path = (game?.install_path || "$HOME/Games/Hikari").replace("$HOME", "~")

    FolderDialog {
        id: picker
        title: "Choose install folder"
        onAccepted: install.path = Hikari.localPath(picker.selectedFolder)
    }

    BodyText {
        text: "Engine size estimates load before files are written to disk."
        muted: true
    }

    PathField {
        label: "Destination folder"
        kind: "folder"
        path: install.path
        placeholder: "~/Games/Hikari"
        onEdited: path => install.path = path
        onChooseRequested: picker.open()
    }

    Flow {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        visible: Format.formatBytes(install.info?.download_size) !== "" || Format.formatBytes(install.info?.disk_size) !== ""
        Claim {
            tone: "idle"
            text: "Download: " + Format.formatBytes(install.info?.download_size)
            visible: Format.formatBytes(install.info?.download_size) !== ""
        }
        Claim {
            tone: "idle"
            text: "On disk: " + Format.formatBytes(install.info?.disk_size)
            visible: Format.formatBytes(install.info?.disk_size) !== ""
        }
    }

    ColumnLayout {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        visible: (install.info?.dlcs || []).length > 0
        Label { text: "Optional add-ons"; typeRole: "caption"; inkRole: "fg2" }
        Flow {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2
            Repeater {
                model: install.info?.dlcs || []
                Plaque {
                    required property var modelData
                    kind: install.picked.includes(modelData.id) ? "on" : "line"
                    small: true
                    text: modelData.title
                    onClicked: {
                        install.picked = install.picked.includes(modelData.id)
                            ? install.picked.filter(item => item !== modelData.id)
                            : install.picked.concat([modelData.id])
                    }
                }
            }
        }
    }

    ColumnLayout {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        visible: !!install.progress
        BladeProgress {
            Layout.fillWidth: true
            value: (install.progress?.percent ?? 0) / 100
            indeterminate: install.progress?.percent === null || install.progress?.percent === undefined
            active: true
        }
        Label {
            typeRole: "mono"
            inkRole: "fg2"
            text: [
                install.progress?.state,
                typeof install.progress?.percent === "number" ? install.progress.percent.toFixed(1) + "%" : "",
                install.progress?.bytes
            ].filter(Boolean).join(" · ")
        }
    }

    Plaque {
        kind: "gold"
        glyph: "download"
        text: "Start install"
        busy: install.busy
        enabled: install.path.trim() !== ""
        objectName: "startInstall"
        onClicked: {
            if (install.path.trim() === "" || install.busy) return
            install.busy = true
            Hikari.call("game.install", {
                store: install.game.store, id: install.game.id,
                path: install.path.trim(),
                platform: install.game.platform || "Windows",
                dlcs: install.picked
            }, () => {
                install.busy = false
                hikari.notify("Install started for " + install.game.title)
                install.started()
            }, error => {
                install.busy = false
                install.failed(error)
            })
        }
    }
}