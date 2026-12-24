import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "../library"
import "Format.js" as Format

// The web Overview tab: the install panel while the title is not installed,
// the specifications, and OptiScaler.
ColumnLayout {
    id: tab

    property var game: null
    property var installInfo: null
    property var progress: null
    property var opti: null

    signal installFailed(string message)
    signal optiNeedsRefresh()
    signal optiFailed(string message)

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

    Panel {
        title: Lithic.tr("Specifications")
        Facts {
            Layout.fillWidth: true
            facts: [
                {label: Lithic.tr("Store"), value: Hikari.storeName(tab.game?.store).toUpperCase(), literal: true},
                {label: Lithic.tr("Platform"), value: tab.game?.platform},
                {label: Lithic.tr("Runner"), value: tab.game?.runner},
                {label: Lithic.tr("Version"), value: tab.game?.version || tab.installInfo?.version, literal: true},
                {label: Lithic.tr("On disk"), value: tab.game?.install_size || Format.formatBytes(tab.installInfo?.disk_size), literal: true},
                {label: Lithic.tr("Executable"), value: tab.game?.executable, literal: true},
                {label: Lithic.tr("Install folder"), value: tab.game?.install_path, literal: true},
                {label: Lithic.tr("Last played"), value: Format.day(tab.game?.last_played)},
                {label: Lithic.tr("Sessions"), value: tab.game?.play_count > 0 ? String(tab.game.play_count) : undefined, literal: true},
                {label: Lithic.tr("Cloud saves"), value: tab.game?.cloud_saves ? Lithic.tr("Supported") : undefined},
                {label: Lithic.tr("Offline mode"), value: tab.game?.can_run_offline ? Lithic.tr("Supported") : undefined}
            ]
        }
        Flow {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2
            Plaque {
                visible: !!tab.game?.executable
                kind: "quiet"
                small: true
                glyph: "content_copy"
                text: Lithic.tr("Copy executable")
                onClicked: {
                    Hikari.copy(tab.game.executable)
                    hikari.notify(Lithic.tr("Executable copied"))
                }
            }
            Plaque {
                visible: !!tab.game?.install_path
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
    }

    OptiPanel {
        store: tab.game?.store || ""
        gameId: tab.game?.id || ""
        installed: !!tab.game?.installed
        status: tab.opti
        hasPrimaryGold: true
        onChanged: tab.optiNeedsRefresh()
        onFailed: message => tab.optiFailed(message)
    }
}