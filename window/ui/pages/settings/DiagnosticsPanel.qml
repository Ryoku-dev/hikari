import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The daemon log tail and the credential-free report, ported from
// frontend/web/src/components/DiagnosticsPanel.tsx.
Panel {
    id: panel

    property var lines: []
    property string path: ""
    property string error: ""

    function load() {
        error = ""
        Hikari.call("logs.tail", {lines: 200}, result => {
            lines = result.lines || []
            path = result.path || ""
        }, err => error = err)
    }
    Component.onCompleted: if (Hikari.daemonState === "live") load()
    Connections {
        target: Hikari
        function onDaemonStateChanged() { if (Hikari.daemonState === "live") panel.load() }
    }
    function copyReport() {
        Hikari.call("logs.report", {}, result => {
            Hikari.copy(result.text)
            hikari.notify("Report copied to clipboard")
        }, err => hikari.notify("No report available: " + err))
    }

    spacingInside: 0
    SettingRow {
        Layout.fillWidth: true
        first: true
        title: "Daemon log"
        detail: "Recent daemon log lines. Reports include versions and engine paths without credentials"
        Action {
            text: "Refresh"
            kind: "quiet"
            glyph: "refresh"
            onClicked: panel.load()
        }
        Action {
            text: "Copy report"
            kind: "line"
            glyph: "content_copy"
            onClicked: panel.copyReport()
        }
    }
    Label {
        Layout.fillWidth: true
        visible: !!panel.path
        text: panel.path
        typeRole: "mono"
        inkRole: "fg3"
        wrapMode: Text.WrapAnywhere
    }
    Label {
        Layout.fillWidth: true
        visible: !!panel.error
        text: panel.error
        typeRole: "detail"
        ink: Lithic.jasper
        wrapMode: Text.Wrap
    }
    Slab {
        Layout.fillWidth: true
        fill: Lithic.stone1
        inset: LithicTokens.space.s3
        Flickable {
            width: parent.width
            implicitHeight: Math.min(260, logText.implicitHeight)
            height: implicitHeight
            contentHeight: logText.implicitHeight
            contentWidth: width
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            Label {
                id: logText
                width: parent.width
                text: panel.lines.join("\n") || "No log lines yet."
                typeRole: "mono"
                inkRole: "fg2"
                wrapMode: Text.WrapAnywhere
            }
        }
    }
}
