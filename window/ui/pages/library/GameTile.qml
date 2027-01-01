import QtQuick
import QtQuick.Templates as T
import "../.."
import Lithic

// One game in the contact-sheet grid: tight specimen cover frame, docked
// install blade, hairline footer divider, title, store mark and mineral state.
T.AbstractButton {
    id: tile
    objectName: "tile"

    property var game: null
    property var install: null
    property var running: null

    readonly property string tone: LibraryData.toneFor(game || {}, install, running)
    readonly property string stateText: LibraryData.stateText(game || {}, install, running)
    readonly property real artInset: 4
    readonly property real artHeight: Math.round((width - artInset * 2) * 4 / 3)
    readonly property real metaHeight: LithicTokens.space.s2 * 2 + 4
        + Lithic.typeStyle("row").lineHeight * 2 + LithicTokens.space.s1
        + Lithic.typeStyle("monoSm").lineHeight

    readonly property bool _hoverActive: enabled && (hovered || down)
    readonly property color _baseFill: Lithic.paint("card")

    hoverEnabled: true
    focusPolicy: Qt.StrongFocus
    implicitWidth: 200
    implicitHeight: artInset + artHeight + metaHeight

    Accessible.role: Accessible.Button
    Accessible.name: (game || {}).title || ""
    Accessible.description: stateText

    function requestCover() {
        if (tile.game && tile.game.store === "sources") LibraryData.ensureCover(tile.game)
    }
    Component.onCompleted: requestCover()
    onGameChanged: {
        requestCover()
        _lifted = 0
    }

    onClicked: {
        const g = tile.game || {}
        if (g.store === "hubcap" && !g.installed) {
            if (!tile.install || tile.install.state === "failed") LibraryData.installHubcap(g)
            return
        }
        hikari.flyCover(tileArt, tileArt.resolvedSource, g.store + "/" + g.id)
        hikari.navigate("game/" + g.store + "/" + encodeURIComponent(g.id))
    }

    // Crisp non-overshooting hover lift & press settle (zero jitter on reused delegates)
    readonly property real _liftTarget: enabled && hovered && !down && !Lithic.reduceMotion ? 1 : 0
    property real _lifted: 0
    on_LiftTargetChanged: _lifted = _liftTarget
    Behavior on _lifted {
        NumberAnimation {
            duration: Lithic.duration(140)
            easing.type: Easing.OutCubic
        }
    }

    transform: [
        Translate { y: -3 * tile._lifted },
        Scale {
            origin.x: tile.width / 2
            origin.y: tile.height / 2
            xScale: tile.down && !Lithic.reduceMotion ? 0.98 : 1
            yScale: tile.down && !Lithic.reduceMotion ? 0.98 : 1
            Behavior on xScale { NumberAnimation { duration: Lithic.duration(tile.down ? 70 : 140); easing.type: Easing.OutCubic } }
            Behavior on yScale { NumberAnimation { duration: Lithic.duration(tile.down ? 70 : 140); easing.type: Easing.OutCubic } }
        }
    ]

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
            lit: tile.hovered && Lithic.style.look.engraved
            pressSource: tile
            pressInk: Lithic.fg
            fill: tile.down ? Lithic.pressRow(tile._baseFill)
                : tile.hovered ? Lithic.mix(tile._baseFill, Lithic.fg, Lithic.style.alpha.hoverPlane)
                : tile._baseFill
            strokeColor: tile.hovered && Lithic.style.look.engraved ? hikari.tone.guideLit : Lithic.paint("cardStroke")
            strokeWidth: Lithic.style.size.hairline
            ChiselColorBehavior on fill {
                duration: tile.hovered ? Lithic.style.motion.hoverIn : Lithic.style.motion.hoverOut
            }
            ChiselColorBehavior on strokeColor {
                duration: tile.hovered ? Lithic.style.motion.hoverIn : Lithic.style.motion.hoverOut
            }
        }
        GameArt {
            id: tileArt
            x: tile.artInset
            y: tile.artInset
            width: tile.width - tile.artInset * 2
            game: tile.game
            variant: "cover"
        }
        // Mineral corner pip sits cleanly over the top-right corner of the card
        Notch {
            anchors.right: parent.right
            anchors.top: parent.top
            visible: tile.tone !== "idle"
            corner: "topRight"
            fill: Lithic.stone(tile.tone)
        }
        // Dock install progress along the foot of the cover so idle cards carry zero wasted gap
        Loader {
            x: tile.artInset + 4
            y: tile.artInset + tile.artHeight - (item ? item.height : 0) - 4
            width: tile.width - (tile.artInset + 4) * 2
            active: !!tile.install && tile.install.state !== "failed" && tile.install.state !== "warning"
            visible: active
            sourceComponent: BladeProgress {
                value: tile.install && typeof tile.install.percent === "number" ? tile.install.percent / 100 : 0
                indeterminate: !(tile.install && typeof tile.install.percent === "number")
                active: true
            }
        }
        Rectangle {
            visible: Lithic.style.look.engraved
            x: LithicTokens.space.s2
            y: tile.artInset + tile.artHeight + 4
            width: tile.width - LithicTokens.space.s2 * 2
            height: 1
            color: hikari.tone.guide
        }
    }

    contentItem: Item {
        Column {
            x: LithicTokens.space.s3
            y: tile.artInset + tile.artHeight + LithicTokens.space.s2 + 2
            width: tile.width - LithicTokens.space.s3 * 2
            spacing: LithicTokens.space.s1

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
                    size: 15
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
                    StoreMark { store: (tile.game || {}).store || ""; size: 12; ink: Lithic.fg3 }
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
