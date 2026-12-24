import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The list view's inspector: the selected game's cover, facts and the one
// action that matters (Play or Stop when installed, otherwise Open game page).
// Mirrors the web Library inspector slab.
Slab {
    id: inspector
    objectName: "inspector"

    property var game: null
    readonly property var install: LibraryData.installFor(game || {})
    readonly property var running: LibraryData.runningFor(game || {})
    readonly property bool hubcapCatalogue: !!game && game.store === "hubcap" && !game.installed
    readonly property bool installActive: !!install && install.state !== "failed"
    readonly property bool installFailed: !!install && install.state === "failed"

    tone: running ? "alive"
        : installFailed ? "failed"
        : install ? "becoming"
        : (game || {}).update_available ? "attention" : ""

    function requestCover() {
        if (inspector.game && inspector.game.store === "sources") LibraryData.ensureCover(inspector.game)
    }
    Component.onCompleted: requestCover()
    onGameChanged: requestCover()

    function day(value) {
        if (!value) return ""
        const d = new Date(value)
        if (isNaN(d.getTime())) return ""
        return Qt.locale("en_GB").toString(d, "d MMM yyyy")
    }

    ColumnLayout {
        width: parent.width
        spacing: LithicTokens.space.s4

        RowLayout {
            Layout.fillWidth: true
            Item { Layout.fillWidth: true }
            Claim {
                tone: (inspector.game || {}).installed ? "alive"
                    : inspector.installFailed ? "failed"
                    : inspector.installActive ? "becoming" : "idle"
                text: (inspector.game || {}).installed ? Lithic.tr("Installed")
                    : inspector.installFailed ? Lithic.tr("Install failed")
                    : inspector.installActive ? Lithic.tr("Installing") : Lithic.tr("Not installed")
            }
        }
        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s4
            GameArt {
                game: inspector.game
                variant: "cover"
                Layout.preferredWidth: 112
                Layout.preferredHeight: 149
            }
            ColumnLayout {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                Label {
                    Layout.fillWidth: true
                    text: (inspector.game || {}).title || ""
                    typeRole: "section"
                    wrapMode: Text.Wrap
                }
                Row {
                    spacing: 6
                    StoreMark { store: (inspector.game || {}).store || ""; size: 14; ink: Lithic.fg2 }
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
                    inkRole: "fg2"
                    wrapMode: Text.Wrap
                }
            }
        }
        Facts {
            Layout.fillWidth: true
            facts: [
                { label: Lithic.tr("Platform"), value: (inspector.game || {}).platform },
                { label: Lithic.tr("Runner"), value: (inspector.game || {}).runner },
                { label: Lithic.tr("Version"), value: (inspector.game || {}).version, literal: true },
                { label: Lithic.tr("Size on disk"), value: (inspector.game || {}).install_size, literal: true },
                { label: Lithic.tr("Last played"), value: inspector.day((inspector.game || {}).last_played) },
                { label: Lithic.tr("Folder"), value: (inspector.game || {}).install_path, literal: true }
            ]
        }
        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2
            Plaque {
                objectName: "inspectorPrimary"
                visible: !!(inspector.game || {}).installed || inspector.hubcapCatalogue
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
                kind: (inspector.game || {}).installed ? "line" : "gold"
                text: Lithic.tr("Open game page")
                onClicked: hikari.navigate("game/" + (inspector.game || {}).store + "/" + encodeURIComponent((inspector.game || {}).id))
            }
        }
    }
}