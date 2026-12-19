import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "Format.js" as Format

// The web DiagnosticsPanel: recent daemon log lines and a report copied to
// the clipboard. Reports carry versions and engine paths, never credentials.
Panel {
    id: diag

    property var lines: []
    property string path: ""
    property string error: ""

    title: "Daemon log"

    function load() {
        error = ""
        Hikari.call("logs.tail", {lines: 200}, result => {
            lines = result.lines ?? []
            path = result.path ?? ""
        }, message => { error = message })
    }
    Component.onCompleted: if (Hikari.daemonState === "live") load()

    Connections {
        target: Hikari
        function onDaemonStateChanged() {
            if (Hikari.daemonState === "live") diag.load()
        }
    }

    BodyText {
        text: "Recent daemon log lines. Reports include versions and engine paths without credentials."
        muted: true
    }
    Flow {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        Plaque {
            kind: "quiet"
            small: true
            glyph: "refresh"
            text: "Refresh"
            objectName: "refreshDaemonLog"
            onClicked: diag.load()
        }
        Plaque {
            kind: "line"
            small: true
            glyph: "content_copy"
            text: "Copy report"
            objectName: "copyReport"
            onClicked: {
                Hikari.call("logs.report", {}, result => {
                    Hikari.copy(result.text)
                    hikari.notify("Report copied to clipboard")
                }, error => {
                    hikari.notify("No report available: " + error)
                })
            }
        }
    }
    Label {
        Layout.fillWidth: true
        visible: diag.path !== ""
        text: Format.middle(diag.path, 72)
        typeRole: "monoSm"
        inkRole: "fg3"
        wrapMode: Text.WrapAnywhere
    }
    Label {
        Layout.fillWidth: true
        visible: diag.error !== ""
        text: diag.error
        typeRole: "caption"
        ink: Lithic.jasper
        wrapMode: Text.Wrap
    }
    LogBlock {
        text: diag.lines.length ? diag.lines.join("\n") : "No log lines yet."
    }
}