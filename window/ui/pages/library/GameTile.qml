import QtQuick
import QtQuick.Templates as T
import "../.."
import Lithic

// One game in the grid: cover, title, store and state, the whole tile a button.
// Uninstalled hubcapDB titles install instead of opening a page.
// Modeled on the library's DesignTile: one cut plane,
// a stencil-clipped cover, a corner notch for the mineral state. It holds no
// timer and draws no frame at rest; only a state change moves it.
T.AbstractButton {
    id: tile
    objectName: "tile"

    property var game: null
    property var install: null
    property var running: null

    readonly property string tone: LibraryData.toneFor(game || {}, install, running)
    readonly property string stateText: LibraryData.stateText(game || {}, install, running)
    readonly property real artInset: 6
    readonly property real artHeight: Math.round((width - artInset * 2) * 4 / 3)
    // a fixed slot for the install blade keeps every tile one height in the grid
    readonly property real progressSlot: 12
    readonly property real metaHeight: LithicTokens.space.s3 * 2
        + Lithic.typeStyle("row").lineHeight * 2 + LithicTokens.space.s2
        + Lithic.typeStyle("monoSm").lineHeight

    readonly property bool _hoverActive: enabled && (hovered || down)
    readonly property color _baseFill: Lithic.paint("card")

    hoverEnabled: true
    focusPolicy: Qt.StrongFocus
    implicitWidth: 200
    implicitHeight: artInset + artHeight + progressSlot + metaHeight

    Accessible.role: Accessible.Button
    Accessible.name: (game || {}).title || ""
    Accessible.description: stateText

    function requestCover() {
        if (tile.game && tile.game.store === "sources") LibraryData.ensureCover(tile.game)
    }
    Component.onCompleted: requestCover()
    onGameChanged: requestCover()

    onClicked: {
        const g = tile.game || {}
        if (g.store === "hubcap" && !g.installed) {
            if (!tile.install || tile.install.state === "failed") LibraryData.installHubcap(g)
            return
        }
        hikari.navigate("game/" + g.store + "/" + encodeURIComponent(g.id))
    }

    background: Item {
        FocusRing {
            x: -outset
            y: -outset
            width: tile.width + outset * 2
            height: tile.height + outset * 2
            keyboardFocusVisible: tile.visualFocus
            part: "tile"
        }
        CutRect {
            id: plane
            anchors.fill: parent
            part: "tile"
            pressSource: tile
            pressInk: Lithic.fg
            fill: tile.down ? Lithic.pressRow(tile._baseFill)
                : tile.hovered ? Lithic.mix(tile._baseFill, Lithic.fg, Lithic.style.alpha.hoverPlane)
                : tile._baseFill
            strokeColor: Lithic.paint("cardStroke")
            strokeWidth: Lithic.style.size.hairline
            ChiselColorBehavior on fill {
                duration: tile.hovered ? Lithic.style.motion.hoverIn : Lithic.style.motion.hoverOut
            }
        }
        Notch {
            anchors.right: parent.right
            anchors.top: parent.top
            visible: tile.tone !== "idle"
            corner: "topRight"
            fill: Lithic.stone(tile.tone)
        }

        GameArt {
            x: tile.artInset
            y: tile.artInset
            width: tile.width - tile.artInset * 2
            game: tile.game
            variant: "cover"
        }
        BladeProgress {
            x: tile.artInset
            y: tile.artInset + tile.artHeight + 6
            width: tile.width - tile.artInset * 2
            visible: !!tile.install && tile.install.state !== "failed"
            value: tile.install && typeof tile.install.percent === "number" ? tile.install.percent / 100 : 0
            indeterminate: !(tile.install && typeof tile.install.percent === "number")
            active: true
        }
    }

    contentItem: Item {
        Column {
            x: LithicTokens.space.s3
            y: tile.artInset + tile.artHeight + tile.progressSlot + LithicTokens.space.s3
            width: tile.width - LithicTokens.space.s3 * 2
            spacing: LithicTokens.space.s2

            Item {
                width: parent.width
                height: Lithic.typeStyle("row").lineHeight * 2
                Label {
                    width: parent.width - (fav.visible ? fav.width + 6 : 0)
                    text: (tile.game || {}).title || ""
                    typeRole: "title"
                    maximumLineCount: 2
                    elide: Text.ElideRight
                    wrapMode: Text.Wrap
                }
                Glyph {
                    id: fav
                    anchors.right: parent.right
                    visible: !!(tile.game || {}).favorite
                    name: "star"
                    filled: true
                    size: 16
                    ink: Lithic.gold
                }
            }
            Item {
                width: parent.width
                height: Lithic.typeStyle("monoSm").lineHeight
                Row {
                    anchors.left: parent.left
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: 5
                    StoreMark { store: (tile.game || {}).store || ""; size: 13; ink: Lithic.fg3 }
                    Label {
                        text: LibraryData.storeLabel((tile.game || {}).store || "")
                        typeRole: "monoSm"
                        inkRole: "fg3"
                        stamp: true
                        anchors.verticalCenter: parent.verticalCenter
                    }
                }
                Label {
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    text: tile.stateText
                    typeRole: "monoSm"
                    numeric: true
                    ink: tile.tone === "idle" ? Lithic.fg2 : Lithic.stone(tile.tone)
                }
            }
        }
    }
}