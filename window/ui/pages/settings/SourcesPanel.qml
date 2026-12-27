import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The game sources found on this machine, each with an on/off switch, plus
// the collapsed Advanced disclosure for opt-in sources (off by default). The
// daemon owns the settings write; this panel only calls scan.sources/scan.set.
ColumnLayout {
    id: root

    property var sources: []
    property bool hubcapEnabled: Hikari.hubcapEnabled
    property string error: ""

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    spacing: LithicTokens.space.s3

    function load() {
        Hikari.call("scan.sources", {}, result => {
            sources = result.sources || []
            if (result.hubcap !== undefined) hubcapEnabled = !!result.hubcap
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
            hikari.notify(err)
            load()
        })
    }

    function toggleHubcap(enabled) {
        Hikari.call("scan.set", {source: "hubcap", enabled: enabled}, () => {
            hubcapEnabled = enabled
            Hikari.refreshStatus()
            hikari.notify(enabled ? Lithic.tr("The big ones enabled") : Lithic.tr("The big ones hidden"))
            load()
        }, err => {
            error = err
            hikari.notify(err)
            load()
        })
    }

    Panel {
        Layout.fillWidth: true
        spacingInside: 0
        Repeater {
            model: root.sources
            delegate: SettingRow {
                required property var modelData
                required property int index
                Layout.fillWidth: true
                first: index === 0
                title: modelData.name
                detail: modelData.found ? Lithic.tr("Found on this machine") : Lithic.tr("Not found")
                Toggle {
                    objectName: "sourceToggle_" + modelData.id
                    checked: modelData.enabled
                    onToggled: root.toggle(modelData, checked)
                }
            }
        }
        BodyText {
            visible: root.error !== ""
            muted: true
            text: root.error
        }
    }

    Disclosure {
        objectName: "sourcesAdvanced"
        Layout.fillWidth: true
        text: Lithic.tr("Advanced")
        // Disclosure's contentHost is a Column, so give Panel explicit width
        Panel {
            width: parent ? parent.width : 0
            spacingInside: 0
            SettingRow {
                Layout.fillWidth: true
                first: true
                title: Lithic.tr("Enable the big ones")
                detail: Lithic.tr("Enables EXTRA 3rd party sources")
                Toggle {
                    id: hubcapToggle
                    objectName: "sourceToggle_hubcap"
                    onToggled: root.toggleHubcap(checked)
                }
                Binding {
                    target: hubcapToggle
                    property: "checked"
                    value: root.hubcapEnabled
                }
            }
        }
    }
}
