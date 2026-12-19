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
            hikari.notify(source.name + (enabled ? " source turned on" : " source turned off"))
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
        title: "Game sources"
        detail: "Games already installed in these launchers show up in the library. Turn a source off to hide its games"
    }
    Repeater {
        model: panel.sources
        delegate: SettingRow {
            required property var modelData
            Layout.fillWidth: true
            title: modelData.name
            detail: modelData.found ? "Found on this machine" : "Not found"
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