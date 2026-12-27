import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "../settings"
import "Format.js" as Format

// The web Command & Logs tab: the dry-run command the daemon builds without
// starting the process, the last run output, and the daemon log.
ColumnLayout {
    id: tab

    property var game: null
    property var log: null
    property var plan: null
    property string planError: ""
    property int dryRunSeq: 0

    signal refreshLog()

    readonly property bool split: width >= 820
    spacing: Lithic.style.size.slabTitleGap

    function reload() {
        if (!game) return
        const seq = ++dryRunSeq
        plan = null
        planError = ""
        tab.refreshLog()
        Hikari.call("game.launch", {store: game.store, id: game.id, dry_run: true}, result => {
            if (seq !== tab.dryRunSeq) return
            plan = result.plan ?? null
            planError = plan?.error ?? ""
        }, error => {
            if (seq !== tab.dryRunSeq) return
            plan = null
            planError = error
        })
    }
    Component.onCompleted: Qt.callLater(reload)

    GridLayout {
        Layout.fillWidth: true
        columns: tab.split ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        Panel {
            Layout.fillWidth: true
            Layout.alignment: Qt.AlignTop
            title: Lithic.tr("Dry-run launch command")
            RowLayout {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                BodyText {
                    Layout.fillWidth: true
                    text: Lithic.tr("Exact argv and environment Hikari builds without starting the process.")
                    muted: true
                }
                Plaque {
                    visible: (tab.plan?.argv || []).length > 0
                    kind: "quiet"
                    small: true
                    glyph: "content_copy"
                    text: Lithic.tr("Copy")
                    objectName: "copyCommand"
                    onClicked: {
                        Hikari.copy((tab.plan?.argv || []).map(Format.shellQuote).join(" "))
                        hikari.notify(Lithic.tr("Command copied"))
                    }
                }
            }
            Label {
                Layout.fillWidth: true
                visible: tab.planError !== ""
                text: tab.planError
                ink: Lithic.jasper
                wrapMode: Text.Wrap
            }
            LogBlock {
                text: (tab.plan?.argv || []).length
                    ? [JSON.stringify(tab.plan.argv), ""]
                        .concat(Object.entries(tab.plan.env ?? {}).map(entry => entry[0] + "=" + entry[1]))
                        .join("\n")
                    : Lithic.tr("No dry-run output available.")
            }
        }

        Panel {
            Layout.fillWidth: true
            Layout.alignment: Qt.AlignTop
            title: Lithic.tr("Last run output")
            RowLayout {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                BodyText {
                    Layout.fillWidth: true
                    text: tab.log
                        ? (tab.log.running ? Lithic.tr("Running") : Lithic.tr("Exit %1").arg(tab.log.exit_code))
                            + (tab.log.mod_stop ? " · " + Hikari.say(tab.log.mod_stop.message) : "")
                        : Lithic.tr("Recent stdout and stderr captured during launch.")
                    muted: true
                }
                Plaque {
                    kind: "quiet"
                    small: true
                    glyph: "refresh"
                    text: Lithic.tr("Refresh")
                    objectName: "refreshLog"
                    onClicked: tab.refreshLog()
                }
            }
            LogBlock {
                text: (tab.log?.lines || []).length ? tab.log.lines.join("\n") : Lithic.tr("No run output recorded yet.")
            }
        }
    }

    DiagnosticsPanel { }
}