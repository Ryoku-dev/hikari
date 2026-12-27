import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The list view's Inspection Dossier: neutral stone specimen card with top
// mineral rule, pinned launch actions right below the title header so they
// never fall below the fold, and a dense 2-column mono spec matrix.
SpecimenCard {
    id: inspector
    objectName: "inspector"

    property var game: null
    readonly property var install: LibraryData.installFor(game || {})
    readonly property var running: LibraryData.runningFor(game || {})
    readonly property bool hubcapCatalogue: !!game && game.store === "hubcap" && !game.installed
    readonly property bool installActive: !!install && install.state !== "failed"
    readonly property bool installFailed: !!install && install.state === "failed"

    readonly property string stateTone: running ? "alive"
        : installFailed ? "failed"
        : install ? "becoming"
        : (game || {}).update_available ? "attention"
        : (game || {}).installed ? "alive" : ""

    accentTone: stateTone
    accentEdge: "top"
    showNotch: true
    inset: LithicTokens.space.s3

    function requestCover() {
        if (inspector.game && inspector.game.store === "sources") LibraryData.ensureCover(inspector.game)
    }
    Component.onCompleted: requestCover()
    onGameChanged: {
        requestCover()
        if (!Lithic.reduceMotion && !hikari.capturing && game) {
            dossierSwap.stop()
            dossierBody.opacity = 0.25
            dossierShift.y = 8
            dossierSwap.start()
        }
    }

    function day(value) {
        if (!value) return ""
        const d = new Date(value)
        if (isNaN(d.getTime())) return ""
        return Qt.locale("en_GB").toString(d, "d MMM yyyy")
    }

    ColumnLayout {
        id: dossierBody
        width: parent.width
        spacing: LithicTokens.space.s3
        transform: Translate { id: dossierShift; y: 0 }

        ParallelAnimation {
            id: dossierSwap
            NumberAnimation {
                target: dossierBody; property: "opacity"; to: 1
                duration: Lithic.duration(180); easing.type: Easing.OutCubic
            }
            NumberAnimation {
                target: dossierShift; property: "y"; to: 0
                duration: Lithic.duration(220)
                easing.type: Easing.BezierSpline; easing.bezierCurve: Lithic.curveMove
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s3
            GameArt {
                id: inspectorArt
                game: inspector.game
                variant: "cover"
                Layout.preferredWidth: 88
                Layout.preferredHeight: 117
            }
            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                Layout.alignment: Qt.AlignTop
                spacing: LithicTokens.space.s1
                Claim {
                    tone: (inspector.game || {}).installed ? "alive"
                        : inspector.installFailed ? "failed"
                        : inspector.installActive ? "becoming" : "idle"
                    text: (inspector.game || {}).installed ? Lithic.tr("Installed")
                        : inspector.installFailed ? Lithic.tr("Install failed")
                        : inspector.installActive ? Lithic.tr("Installing") : Lithic.tr("Not installed")
                }
                Label {
                    Layout.fillWidth: true
                    text: (inspector.game || {}).title || ""
                    typeRole: "section"
                    wrapMode: Text.Wrap
                    maximumLineCount: 2
                    elide: Text.ElideRight
                }
                Row {
                    spacing: 5
                    StoreMark { store: (inspector.game || {}).store || ""; size: 13; ink: Lithic.fg2 }
                    Label {
                        text: LibraryData.storeLabel((inspector.game || {}).store || "")
                        typeRole: "monoSm"
                        inkRole: "fg2"
                        stamp: true
                        anchors.verticalCenter: parent.verticalCenter
                    }
                }
                Label {
                    visible: !!(inspector.game || {}).developer
                    Layout.fillWidth: true
                    text: (inspector.game || {}).developer || ""
                    typeRole: "detail"
                    inkRole: "fg2"
                    wrapMode: Text.Wrap
                    maximumLineCount: 1
                    elide: Text.ElideRight
                }
            }
        }

        // Pinned action row right below the title header so Play & Open never scroll away
        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2
            Plaque {
                objectName: "inspectorPrimary"
                visible: !!(inspector.game || {}).installed || inspector.hubcapCatalogue
                small: true
                kind: inspector.hubcapCatalogue && inspector.installActive ? "line" : "gold"
                glyph: inspector.hubcapCatalogue
                    ? (inspector.installActive ? "close" : "download")
                    : (inspector.running ? "stop" : "play_arrow")
                text: inspector.hubcapCatalogue
                    ? (inspector.installActive ? Lithic.tr("Cancel") : (inspector.installFailed ? Lithic.tr("Retry") : Lithic.tr("Install")))
                    : (inspector.running ? Lithic.tr("Stop") : Lithic.tr("Play"))
                onClicked: {
                    const g = inspector.game
                    if (inspector.hubcapCatalogue) {
                        if (inspector.installActive) LibraryData.cancelHubcap(g)
                        else LibraryData.installHubcap(g)
                        return
                    }
                    const method = inspector.running ? "game.stop" : "game.launch"
                    Hikari.call(method, { store: g.store, id: g.id }, null, message =>
                        hikari.notify((inspector.running ? Lithic.tr("Could not stop %1. %2") : Lithic.tr("Could not launch %1. %2")).arg(g.title).arg(message)))
                }
            }
            Plaque {
                visible: !inspector.hubcapCatalogue
                small: true
                kind: (inspector.game || {}).installed ? "tonal" : "gold"
                text: Lithic.tr("Open game page")
                onClicked: {
                    const g = inspector.game || {}
                    hikari.flyCover(inspectorArt, inspectorArt.resolvedSource, g.store + "/" + g.id)
                    hikari.navigate("game/" + g.store + "/" + encodeURIComponent(g.id))
                }
            }
        }

        Rectangle {
            Layout.fillWidth: true
            height: 1
            color: hikari.tone.guide
        }

        // Dense 2-column specimen specification matrix
        GridLayout {
            Layout.fillWidth: true
            columns: 2
            columnSpacing: LithicTokens.space.s3
            rowSpacing: LithicTokens.space.s3

            SpecCell { Layout.fillWidth: true; label: Lithic.tr("Platform"); value: (inspector.game || {}).platform || "-" }
            SpecCell { Layout.fillWidth: true; label: Lithic.tr("Runner"); value: (inspector.game || {}).runner || "-" }
            SpecCell { Layout.fillWidth: true; label: Lithic.tr("Version"); value: (inspector.game || {}).version || "-"; mono: true }
            SpecCell { Layout.fillWidth: true; label: Lithic.tr("Size on disk"); value: (inspector.game || {}).install_size || "-"; mono: true }
            SpecCell {
                Layout.fillWidth: true
                Layout.columnSpan: 2
                visible: !!inspector.day((inspector.game || {}).last_played)
                label: Lithic.tr("Last played")
                value: inspector.day((inspector.game || {}).last_played)
            }
        }

        ColumnLayout {
            visible: !!(inspector.game || {}).install_path
            Layout.fillWidth: true
            spacing: 2
            Rectangle { Layout.fillWidth: true; height: 1; color: hikari.tone.guide }
            Label {
                Layout.topMargin: LithicTokens.space.s1
                text: Lithic.tr("Folder")
                typeRole: "monoSm"
                inkRole: "fg3"
                stamp: true
            }
            Label {
                Layout.fillWidth: true
                text: (inspector.game || {}).install_path || ""
                typeRole: "monoSm"
                inkRole: "fg2"
                wrapMode: Text.WrapAnywhere
            }
        }
    }
}
