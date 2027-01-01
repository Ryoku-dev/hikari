import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "../library"
import "Format.js" as Format

// The Overview tab as a 2-column Editorial Datasheet: Specifications Matrix
// and monospaced path copy strips on the left (58%), OptiScaler right beside
// it (42%) so the entire overview reads cleanly above the fold.
ColumnLayout {
    id: tab

    property var game: null
    property var installInfo: null
    property var progress: null
    property var opti: null

    signal installFailed(string message)
    signal optiNeedsRefresh()
    signal optiFailed(string message)

    readonly property bool split: width >= 760
    readonly property alias sourceOptionsPanel: sourceOptions

    spacing: Lithic.style.size.slabTitleGap

    SourceOptionsPanel {
        id: sourceOptions
        visible: tab.game?.store === "sources" && !tab.game?.installed
        game: tab.game
        options: (tab.installInfo || {}).download_options || []
    }

    Panel {
        objectName: "hubcapInstallPanel"
        visible: tab.game?.store === "hubcap" && !tab.game?.installed
        Layout.fillWidth: true
        title: Lithic.tr("Install")
        readonly property bool installActive: !!tab.progress && tab.progress.state !== "failed"
        readonly property bool installFailed: !!tab.progress && tab.progress.state === "failed"

        ColumnLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s3

            BodyText {
                muted: true
                text: tab.progress?.message
                    ? Hikari.say(tab.progress.message)
                    : Lithic.tr("Install this title's manifest through Hubcap+ SteaMoon.")
            }

            BladeProgress {
                Layout.fillWidth: true
                visible: !!tab.progress && tab.progress.state !== "failed"
                active: visible
                indeterminate: tab.progress?.percent === null || tab.progress?.percent === undefined
                value: Math.max(0, tab.progress?.percent ?? 0) / 100
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2

                Plaque {
                    objectName: "hubcapInstallAction"
                    kind: !!tab.progress && tab.progress.state !== "failed" ? "line" : "gold"
                    glyph: !!tab.progress && tab.progress.state !== "failed" ? "close" : "download"
                    text: !!tab.progress && tab.progress.state !== "failed"
                        ? Lithic.tr("Cancel")
                        : (tab.progress?.state === "failed" ? Lithic.tr("Retry") : Lithic.tr("Install"))
                    onClicked: {
                        if (tab.progress && tab.progress.state !== "failed") LibraryData.cancelHubcap(tab.game)
                        else LibraryData.installHubcap(tab.game)
                    }
                }
            }
        }
    }

    InstallPanel {
        visible: tab.game?.store !== "sources" && tab.game?.store !== "hubcap" && !tab.game?.installed
        game: tab.game
        info: tab.installInfo
        progress: tab.progress
        onFailed: message => tab.installFailed(message)
    }

    GridLayout {
        Layout.fillWidth: true
        columns: tab.split ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        Panel {
            Layout.fillWidth: true
            Layout.preferredWidth: 58
            Layout.alignment: Qt.AlignTop
            title: Lithic.tr("Specifications")

            GridLayout {
                Layout.fillWidth: true
                columns: 2
                columnSpacing: LithicTokens.space.s4
                rowSpacing: LithicTokens.space.s3

                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("Store")
                    value: LibraryData.storeLabel(tab.game?.store)
                    mono: true
                }
                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("Platform")
                    value: tab.game?.platform || "-"
                }
                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("Runner")
                    value: tab.game?.runner || "-"
                }
                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("Version")
                    value: tab.game?.version || tab.installInfo?.version || "-"
                    mono: true
                }
                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("On disk")
                    value: tab.game?.install_size || Format.formatBytes(tab.installInfo?.disk_size) || "-"
                    mono: true
                }
                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("Last played")
                    value: Format.day(tab.game?.last_played) || Lithic.tr("Never")
                }
                SpecCell {
                    visible: (tab.game?.play_count || 0) > 0
                    Layout.fillWidth: true
                    label: Lithic.tr("Sessions")
                    value: String(tab.game?.play_count || 0)
                    mono: true
                }
                SpecCell {
                    visible: !!tab.game?.cloud_saves
                    Layout.fillWidth: true
                    label: Lithic.tr("Cloud saves")
                    value: Lithic.tr("Supported")
                    tone: "alive"
                }
                SpecCell {
                    visible: !!tab.game?.can_run_offline
                    Layout.fillWidth: true
                    label: Lithic.tr("Offline mode")
                    value: Lithic.tr("Supported")
                    tone: "alive"
                }
            }

            Rectangle {
                visible: !!tab.game?.executable || !!tab.game?.install_path
                Layout.fillWidth: true
                Layout.topMargin: LithicTokens.space.s1
                height: 1
                color: hikari.tone.guide
            }

            ColumnLayout {
                visible: !!tab.game?.executable
                Layout.fillWidth: true
                spacing: 2
                RowLayout {
                    Layout.fillWidth: true
                    Label { text: Lithic.tr("Executable"); typeRole: "monoSm"; inkRole: "fg3"; stamp: true; Layout.fillWidth: true }
                    Plaque {
                        kind: "quiet"
                        small: true
                        glyph: "content_copy"
                        text: Lithic.tr("Copy executable")
                        onClicked: {
                            Hikari.copy(tab.game.executable)
                            hikari.notify(Lithic.tr("Executable copied"))
                        }
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: tab.game?.executable || ""
                    typeRole: "monoSm"
                    inkRole: "fg2"
                    wrapMode: Text.WrapAnywhere
                }
            }

            ColumnLayout {
                visible: !!tab.game?.install_path
                Layout.fillWidth: true
                spacing: 2
                RowLayout {
                    Layout.fillWidth: true
                    Label { text: Lithic.tr("Install folder"); typeRole: "monoSm"; inkRole: "fg3"; stamp: true; Layout.fillWidth: true }
                    Plaque {
                        kind: "quiet"
                        small: true
                        glyph: "content_copy"
                        text: Lithic.tr("Copy install folder")
                        onClicked: {
                            Hikari.copy(tab.game.install_path)
                            hikari.notify(Lithic.tr("Install folder copied"))
                        }
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: tab.game?.install_path || ""
                    typeRole: "monoSm"
                    inkRole: "fg2"
                    wrapMode: Text.WrapAnywhere
                }
            }
        }

        OptiPanel {
            Layout.fillWidth: true
            Layout.preferredWidth: 42
            Layout.alignment: Qt.AlignTop
            store: tab.game?.store || ""
            gameId: tab.game?.id || ""
            installed: !!tab.game?.installed
            status: tab.opti
            hasPrimaryGold: true
            onChanged: tab.optiNeedsRefresh()
            onFailed: message => tab.optiFailed(message)
        }
    }
}
