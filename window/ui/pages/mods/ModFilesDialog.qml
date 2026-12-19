import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import Lithic
import "../.."

// The file list of one Nexus mod. Installing goes back to the page, which
// knows the account: premium downloads direct, free accounts wait for the
// browser download.
Dialog {
    id: dialog

    property string game: ""
    property int modId: 0
    property string modName: ""
    property bool busy: false
    property var files: []
    property string summary: ""
    property string error: ""
    property bool loading: false
    property bool archived: false

    signal installRequested(var file)

    readonly property var hidden: files.filter(f => f.category === "ARCHIVED" || f.category === "REMOVED")
    readonly property var shown: archived ? files
        : files.filter(f => f.category !== "ARCHIVED" && f.category !== "REMOVED")

    parent: Overlay.overlay
    dialogWidth: 720
    title: modName || "Mod files"
    actions: dialog.hidden.length > 0
        ? [{text: dialog.archived ? "Hide archived" : "Show archived", kind: "quiet", closeOnTrigger: false},
           {text: "Close", kind: "line"}]
        : [{text: "Close", kind: "line"}]
    onActionTriggered: index => {
        if (index === 0 && dialog.hidden.length > 0) dialog.archived = !dialog.archived
    }

    function openFor(id, name) {
        modId = id
        modName = name
        open()
    }

    onOpened: {
        archived = false
        files = []
        summary = ""
        error = ""
        loading = true
        Hikari.call("mods.files", {game: dialog.game, mod_id: dialog.modId}, result => {
            files = result.files ?? []
            summary = result.mod && result.mod.summary ? result.mod.summary : ""
            if (result.error) error = result.error
            loading = false
        }, failure => { error = failure; loading = false })
    }

    ColumnLayout {
        width: parent.width
        spacing: LithicTokens.space.s3

        BodyText { text: "Pick a file to download and install into this profile."; muted: true }
        BodyText { visible: !!dialog.summary; text: dialog.summary; muted: true }
        Waiting { active: dialog.loading; text: "Fetching file list from Nexus..."; Layout.fillWidth: true }
        Label {
            visible: !!dialog.error
            text: dialog.error
            ink: Lithic.jasper
            wrapMode: Text.Wrap
            Layout.fillWidth: true
        }
        BodyText {
            visible: !dialog.loading && !dialog.error && dialog.files.length === 0
            text: "Nexus lists no files for this mod."
            muted: true
        }
        Flickable {
            Layout.fillWidth: true
            Layout.preferredHeight: Math.min(rows.implicitHeight, 360)
            contentHeight: rows.implicitHeight
            contentWidth: width
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            ColumnLayout {
                id: rows
                width: parent.width
                spacing: 0
                Repeater {
                    model: dialog.shown
                    delegate: SettingRow {
                        required property var modelData
                        required property int index
                        Layout.fillWidth: true
                        first: index === 0
                        title: modelData.name
                        detail: [modelData.category, modelData.version, modelData.size, modelData.uploaded]
                            .filter(Boolean).join(" · ")
                        Action {
                            text: "Install"
                            kind: modelData.primary ? "gold" : "line"
                            enabled: !dialog.busy
                            onClicked: dialog.installRequested(modelData)
                        }
                    }
                }
            }
        }
        Label {
            visible: dialog.hidden.length > 0 && !dialog.archived
            typeRole: "caption"
            inkRole: "fg3"
            text: dialog.hidden.length + " archived builds hidden"
        }
    }
}