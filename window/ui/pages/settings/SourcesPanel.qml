import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The game sources found on this machine, each with an on/off switch. The
// daemon owns the settings write; this panel only calls scan.sources/scan.set.
Panel {
    id: panel

    property var sources: []
    property string error: ""

    function load() {
        Hikari.call("scan.sources", {}, result => {
            sources = result.sources || []
            error = ""
        }, err => error = err)
    }
    Component.onCompleted: load()

    function toggle(source, enabled) {
        Hikari.call("scan.set", {source: source.id, enabled: enabled}, () => {
            hikari.notify((enabled ? Lithic.tr("%1 source turned on") : Lithic.tr("%1 source turned off")).arg(source.name))
            load()
        }, err => {
            error = err
            load()
        })
    }

    spacingInside: 0
    SettingRow {
        Layout.fillWidth: true
        first: true
        stacked: true
        title: Lithic.tr("Game sources")
        detail: Lithic.tr("Games already installed in these launchers show up in the library. Turn a source off to hide its games")
    }
    Repeater {
        model: panel.sources
        delegate: SettingRow {
            required property var modelData
            Layout.fillWidth: true
            title: modelData.name
            detail: modelData.found ? Lithic.tr("Found on this machine") : Lithic.tr("Not found")
            Toggle {
                objectName: "sourceToggle_" + modelData.id
                checked: modelData.enabled
                onToggled: panel.toggle(modelData, checked)
            }
        }
    }
    BodyText {
        visible: panel.error !== ""
        muted: true
        text: panel.error
    }
}