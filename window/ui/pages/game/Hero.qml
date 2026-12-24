import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "../library"
import "Format.js" as Format

// The title's hero: cover, name, store line, install progress, the crash
// note and the actions. The page owns the daemon calls; this draws state.
Slab {
    id: hero

    property var game: null
    property var progress: null
    property bool running: false
    property bool crashed: false
    property string crashError: ""
    property string stateWord: ""
    property var busy: ({})

    signal play()
    signal stop()
    signal cancelInstall()
    signal update()
    signal repair()
    signal uninstall()
    signal removeLocal()
    signal toggleFavorite()
    signal viewLogs()
    signal prepareInstall()

    Layout.fillWidth: true
    Layout.minimumWidth: 0

    ColumnLayout {
        width: parent.width
        spacing: LithicTokens.space.s3

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s4
            visible: hikari.wide

            GameArt { game: hero.game }
            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: LithicTokens.space.s2
                HeroInfo { }
            }
        }
        ColumnLayout {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: LithicTokens.space.s2
            visible: !hikari.wide
            GameArt {
                game: hero.game
                Layout.alignment: Qt.AlignHCenter
            }
            HeroInfo { }
        }
    }

    // The name, meta line, progress, crash note and action row, shared by
    // the wide and narrow arrangements.
    component HeroInfo: ColumnLayout {
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        spacing: LithicTokens.space.s2

        Label {
            Layout.fillWidth: true
            text: hero.game?.title || ""
            typeRole: "sentence"
            wrapMode: Text.Wrap
        }
        RowLayout {
            spacing: LithicTokens.space.s2
            Glyph { name: Format.storeGlyph(hero.game?.store || ""); size: 15; ink: Lithic.fg2 }
            Label { text: LibraryData.storeLabel(hero.game?.store); typeRole: "monoSm"; inkRole: "fg2"; stamp: true }
            Label {
                text: [hero.game?.developer, hero.game?.version, hero.game?.install_size]
                    .filter(Boolean).join(" · ")
                typeRole: "detail"
                inkRole: "fg2"
                visible: text !== ""
            }
        }

        ColumnLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s1
            visible: !!hero.progress && hero.progress.state !== "failed"
            BladeProgress {
                Layout.fillWidth: true
                value: (hero.progress?.percent ?? 0) / 100
                indeterminate: hero.progress?.percent === null || hero.progress?.percent === undefined
                active: true
            }
            Label {
                typeRole: "mono"
                inkRole: "fg2"
                text: [
                    Hikari.say(hero.progress?.state),
                    typeof hero.progress?.percent === "number" ? Math.round(hero.progress.percent) + "%" : "",
                    hero.progress?.bytes,
                    hero.progress?.eta ? Lithic.tr("ETA %1").arg(hero.progress.eta) : ""
                ].filter(Boolean).join(" · ")
            }
        }

        Slab {
            Layout.fillWidth: true
            visible: hero.crashed
            tone: "failed"
            RowLayout {
                width: parent.width
                spacing: LithicTokens.space.s3
                Label {
                    Layout.fillWidth: true
                    text: Hikari.say(hero.crashError) || Lithic.tr("Check Command & Logs for process output.")
                    wrapMode: Text.Wrap
                }
                Plaque {
                    kind: "line"
                    small: true
                    text: Lithic.tr("View logs")
                    onClicked: hero.viewLogs()
                }
            }
        }

        Flow {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2

            Plaque {
                kind: "gold"
                glyph: hero.running ? "stop" : (hero.progress && hero.progress.state !== "failed" ? "close" : (hero.game?.installed ? "play_arrow" : "download"))
                text: hero.running ? Lithic.tr("Stop") : (hero.progress && hero.progress.state !== "failed" ? Lithic.tr("Cancel install") : (hero.game?.installed ? Lithic.tr("Play") : (hero.game?.store === "sources" ? Lithic.tr("Download") : Lithic.tr("Prepare install"))))
                busy: hero.running ? !!hero.busy.stop : !!hero.busy.play
                objectName: "heroPrimary"
                onClicked: {
                    if (hero.running) hero.stop()
                    else if (hero.progress && hero.progress.state !== "failed") hero.cancelInstall()
                    else if (hero.game?.installed) hero.play()
                    else hero.prepareInstall()
                }
            }
            Plaque {
                visible: !!hero.game?.update_available
                kind: "tonal"
                glyph: "update"
                text: Lithic.tr("Update")
                busy: !!hero.busy.update
                objectName: "heroUpdate"
                onClicked: hero.update()
            }
            Plaque {
                visible: !!hero.game?.installed && hero.game?.store !== "local" && hero.game?.store !== "hubcap"
                kind: "line"
                glyph: "build"
                text: Lithic.tr("Verify & repair")
                busy: !!hero.busy.repair
                objectName: "heroRepair"
                onClicked: hero.repair()
            }
            Plaque {
                visible: !!hero.game?.installed && hero.game?.store !== "local"
                kind: "dangerLine"
                glyph: "delete"
                text: Lithic.tr("Uninstall")
                objectName: "heroUninstall"
                onClicked: hero.uninstall()
            }
            Plaque {
                visible: hero.game?.store === "local"
                kind: "dangerLine"
                glyph: "delete"
                text: Lithic.tr("Remove")
                objectName: "heroRemoveLocal"
                onClicked: hero.removeLocal()
            }
            Plaque {
                kind: hero.game?.favorite ? "tonal" : "quiet"
                small: true
                glyph: "star"
                text: hero.game?.favorite ? Lithic.tr("Favorited") : Lithic.tr("Favorite")
                objectName: "heroFavorite"
                onClicked: hero.toggleFavorite()
            }
        }
    }
}