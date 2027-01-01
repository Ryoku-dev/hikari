import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "../library"
import "Format.js" as Format

// The title's Technical Specimen Blueprint Hero: 3-zone horizontal sheet on
// neutral stone with a crisp mineral left rule, cover specimen, center command
// deck, and a hairline-divided right telemetry rail on wide viewports.
SpecimenCard {
    id: hero

    property var game: null
    property var progress: null
    property bool running: false
    property bool crashed: false
    property string crashError: ""
    property string stateWord: ""
    property var busy: ({})
    property string stateTone: ""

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

    property bool _landingChecked: false
    property bool _coverReady: true
    readonly property string _flightKey: game ? game.store + "/" + game.id : ""

    function tryLandCover() {
        if (_landingChecked || !game) return
        const target = hikari.wide ? wideCover : narrowCover
        if (!target || target.width <= 0) return
        _landingChecked = true
        const flying = hikari.landCover(target, _flightKey, () => { hero._coverReady = true })
        hero._coverReady = !flying
    }
    onGameChanged: if (game && !_landingChecked) Qt.callLater(tryLandCover)

    accentTone: stateTone
    accentEdge: "left"
    showNotch: true
    inset: LithicTokens.space.s3

    ColumnLayout {
        width: parent.width
        spacing: LithicTokens.space.s3

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s4
            visible: hikari.wide

            GameArt {
                id: wideCover
                Layout.alignment: Qt.AlignVCenter
                Layout.preferredWidth: 112
                Layout.preferredHeight: Math.round(112 * 4 / 3)
                game: hero.game
                opacity: hero._coverReady ? 1 : 0
                ChiselNumberBehavior on opacity { duration: Lithic.style.motion.hoverIn }
            }

            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                Layout.alignment: Qt.AlignVCenter
                spacing: LithicTokens.space.s2
                HeroInfo { }
            }

            // Engraved blueprint telemetry column on the right of the hero
            CutRect {
                Layout.preferredWidth: 236
                Layout.fillHeight: true
                Layout.alignment: Qt.AlignVCenter
                part: "tile"
                fill: Lithic.style.look.engraved ? Lithic.stone1 : Lithic.paint("field")
                strokeColor: hikari.tone.guide
                strokeWidth: 1
                implicitHeight: telemetryCol.implicitHeight + LithicTokens.space.s3 * 2

                Hatch {
                    anchors.fill: parent
                    visible: Lithic.style.look.engraved
                    opacity: 0.45
                }

                ColumnLayout {
                    id: telemetryCol
                    anchors.fill: parent
                    anchors.margins: LithicTokens.space.s3
                    spacing: LithicTokens.space.s2

                    SpecCell {
                        Layout.fillWidth: true
                        label: Lithic.tr("Status")
                        value: hero.stateWord || "-"
                        tone: hero.stateTone
                    }
                    Rectangle { Layout.fillWidth: true; height: 1; color: hikari.tone.guide }
                    GridLayout {
                        Layout.fillWidth: true
                        columns: 2
                        columnSpacing: LithicTokens.space.s3
                        rowSpacing: LithicTokens.space.s2
                        SpecCell {
                            Layout.fillWidth: true
                            label: Lithic.tr("On disk")
                            value: hero.game?.install_size || "-"
                            mono: true
                        }
                        SpecCell {
                            Layout.fillWidth: true
                            label: Lithic.tr("Version")
                            value: hero.game?.version || "-"
                            mono: true
                        }
                        SpecCell {
                            Layout.fillWidth: true
                            label: Lithic.tr("Runner")
                            value: hero.game?.runner || "-"
                        }
                        SpecCell {
                            Layout.fillWidth: true
                            label: Lithic.tr("Last played")
                            value: Format.day(hero.game?.last_played) || Lithic.tr("Never")
                        }
                    }
                }
            }
        }

        ColumnLayout {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: LithicTokens.space.s2
            visible: !hikari.wide
            GameArt {
                id: narrowCover
                game: hero.game
                width: 132
                Layout.alignment: Qt.AlignHCenter
                opacity: hero._coverReady ? 1 : 0
                ChiselNumberBehavior on opacity { duration: Lithic.style.motion.hoverIn }
            }
            HeroInfo { }
        }
    }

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
            visible: !!hero.progress && hero.progress.state !== "failed" && hero.progress.state !== "warning" && hero.progress.state !== "done"
            BladeProgress {
                Layout.fillWidth: true
                value: (hero.progress?.percent ?? 0) / 100
                indeterminate: (hero.progress?.phase === "extract" && !(hero.progress?.percent > 0))
                    || hero.progress?.percent === null || hero.progress?.percent === undefined
                active: true
            }
            Label {
                typeRole: "mono"
                inkRole: "fg2"
                text: {
                    const p = hero.progress || {}
                    const isExtract = p.phase === "extract"
                    const statusLabel = isExtract ? Lithic.tr("Extracting") : Hikari.say(p.state)
                    const pct = (!isExtract && typeof p.percent === "number")
                        ? Math.round(p.percent) + "%"
                        : (isExtract && typeof p.percent === "number" && p.percent > 0 ? Math.round(p.percent) + "%" : "")
                    const spd = (typeof p.down_speed === "number" && p.down_speed > 0 && !isExtract)
                        ? p.down_speed.toFixed(1) + " MiB/s" : ""
                    return [
                        statusLabel,
                        pct,
                        p.bytes,
                        spd,
                        p.eta ? Lithic.tr("ETA %1").arg(p.eta) : ""
                    ].filter(Boolean).join(" · ")
                }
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
            Layout.topMargin: LithicTokens.space.s1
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
                small: true
                kind: "tonal"
                glyph: "update"
                text: Lithic.tr("Update")
                busy: !!hero.busy.update
                objectName: "heroUpdate"
                onClicked: hero.update()
            }
            Plaque {
                visible: !!hero.game?.installed && hero.game?.store !== "local" && hero.game?.store !== "hubcap"
                small: true
                kind: "tonal"
                glyph: "build"
                text: Lithic.tr("Verify & repair")
                busy: !!hero.busy.repair
                objectName: "heroRepair"
                onClicked: hero.repair()
            }
            Plaque {
                visible: !!hero.game?.installed && hero.game?.store !== "local"
                small: true
                kind: "dangerLine"
                glyph: "delete"
                text: Lithic.tr("Uninstall")
                objectName: "heroUninstall"
                onClicked: hero.uninstall()
            }
            Plaque {
                visible: hero.game?.store === "local"
                small: true
                kind: "dangerLine"
                glyph: "delete"
                text: Lithic.tr("Remove")
                objectName: "heroRemoveLocal"
                onClicked: hero.removeLocal()
            }
            Plaque {
                small: true
                kind: hero.game?.favorite ? "tonal" : "quiet"
                glyph: "star"
                text: hero.game?.favorite ? Lithic.tr("Favorited") : Lithic.tr("Favorite")
                objectName: "heroFavorite"
                onClicked: hero.toggleFavorite()
            }
        }
    }
}
