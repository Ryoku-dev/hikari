import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The running mods job: its phase and count, the last log line, and the way
// out (Cancel, or the Nexus page a sign-in is waiting on).
Slab {
    id: panel

    property var job: null
    property string lastLog: ""
    property string authUrl: ""

    visible: !!job
    tone: "becoming"
    Layout.fillWidth: true
    Layout.minimumWidth: 0

    ColumnLayout {
        width: parent.width
        spacing: LithicTokens.space.s2

        RowLayout {
            Layout.fillWidth: true
            Label {
                typeRole: "title"
                text: panel.job ? Hikari.say(panel.job.phase) + " " + panel.job.current + "/" + panel.job.total : Lithic.tr("Working")
                Layout.fillWidth: true
            }
            Claim { tone: "becoming"; text: Lithic.tr("Active job") }
        }
        BodyText {
            visible: !!panel.job && !!panel.job.message
            text: panel.job ? Hikari.say(panel.job.message) : ""
            muted: true
        }
        BladeProgress {
            Layout.fillWidth: true
            active: !!panel.job
            value: panel.job && panel.job.total > 0 ? Math.min(1, panel.job.current / panel.job.total) : 0
            indeterminate: !panel.job || panel.job.total <= 0
        }
        RowLayout {
            Layout.fillWidth: true
            Label {
                typeRole: "mono"
                inkRole: "fg2"
                text: panel.lastLog
                elide: Text.ElideRight
                maximumLineCount: 1
                Layout.fillWidth: true
            }
            Action {
                visible: !!panel.authUrl
                text: Lithic.tr("Open Nexus page")
                glyph: "open_in_new"
                onClicked: Hikari.openUrl(panel.authUrl)
            }
            Action {
                text: Lithic.tr("Cancel")
                kind: "line"
                onClicked: Hikari.call("mods.cancel", {})
            }
        }
    }
}