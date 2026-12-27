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

    spacing: Lithic.style.size.slabTitleGap

    SourceOptionsPanel {
        visible: tab.game?.store === "sources" && !tab.game?.installed
        game: tab.game
        options: (tab.installInfo || {}).download_options || []
    }

    InstallPanel {
        visible: tab.game?.store !== "sources" && !tab.game?.installed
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
