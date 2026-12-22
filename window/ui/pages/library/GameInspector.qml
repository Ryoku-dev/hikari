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

    tone: running ? "alive" : install ? "becoming" : (game || {}).update_available ? "attention" : ""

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
                tone: (inspector.game || {}).installed ? "alive" : "idle"
                text: (inspector.game || {}).installed ? "Installed" : "Not installed"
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
                        text: (inspector.game || {}).store || ""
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
                { label: "Platform", value: (inspector.game || {}).platform },
                { label: "Runner", value: (inspector.game || {}).runner },
                { label: "Version", value: (inspector.game || {}).version, literal: true },
                { label: "Size on disk", value: (inspector.game || {}).install_size, literal: true },
                { label: "Last played", value: inspector.day((inspector.game || {}).last_played) },
                { label: "Folder", value: (inspector.game || {}).install_path, literal: true }
            ]
        }
        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2
            Plaque {
                visible: !!(inspector.game || {}).installed
                kind: "gold"
                glyph: inspector.running ? "stop" : "play_arrow"
                text: inspector.running ? "Stop" : "Play"
                onClicked: {
                    const g = inspector.game
                    const method = inspector.running ? "game.stop" : "game.launch"
                    Hikari.call(method, { store: g.store, id: g.id }, null, message =>
                        hikari.notify("Could not " + (inspector.running ? "stop" : "launch") + " " + g.title + ". " + message))
                }
            }
            Plaque {
                kind: (inspector.game || {}).installed ? "line" : "gold"
                text: "Open game page"
                onClicked: hikari.navigate("game/" + (inspector.game || {}).store + "/" + encodeURIComponent((inspector.game || {}).id))
            }
        }
    }
}