import QtQuick
import QtQuick.Templates as T
import "../.."
import Lithic
import "../library"
import "now.js" as Now

// One quick-launch title on the house row plane. The library Tablet hides
// its action until hover; Play and Stop must always show, so the row is
// composed here from the same parts. The row opens the sheet, the plaque
// plays or stops, and a running game inks its plaque in jade.
T.AbstractButton {
    id: row

    property var game: null
    property bool running: false
    property bool busy: false
    property bool first: true
    property bool last: true

    signal playStop()

    readonly property real artSize: height - LithicTokens.space.s2 * 2

    implicitHeight: Lithic.style.size.tabletHeight
    hoverEnabled: true
    focusPolicy: Qt.StrongFocus
    Accessible.name: game?.title || ""
    Accessible.description: game ? Now.facts(game, Hikari.storeName(game.store)) : ""
    onClicked: if (game) hikari.navigate("game/" + game.store + "/" + encodeURIComponent(game.id))

    background: RowPlane {
        first: row.first
        last: row.last
        hovered: row.hovered
        held: row.down
        focused: row.visualFocus
        pressSource: row
    }

    contentItem: Item {
        GameArt {
            id: mark
            variant: "thumb"
            game: row.game
            x: Lithic.style.size.tabletInsetLeft
            anchors.verticalCenter: parent.verticalCenter
            width: row.artSize
        }
        Column {
            anchors.left: mark.right
            anchors.leftMargin: Lithic.style.size.tabletMarkGap
            anchors.right: action.left
            anchors.rightMargin: LithicTokens.space.s3
            anchors.verticalCenter: parent.verticalCenter
            Label {
                width: parent.width
                text: row.game?.title || ""
                typeRole: "row"
                maximumLineCount: 1
            }
            Label {
                width: parent.width
                text: row.game ? Now.facts(row.game, Hikari.storeName(row.game.store)) : ""
                typeRole: "caption"
                inkRole: "fg2"
                maximumLineCount: 1
            }
        }
        Plaque {
            id: action
            objectName: "shelfAction"
            anchors.right: parent.right
            anchors.rightMargin: Lithic.style.size.tabletInsetRight
            anchors.verticalCenter: parent.verticalCenter
            small: true
            kind: "tonal"
            tint: row.running ? Lithic.jade : "transparent"
            glyph: row.running ? "stop" : "play_arrow"
            text: row.running ? Lithic.tr("Stop") : Lithic.tr("Play")
            busy: row.busy
            onClicked: row.playStop()
        }
    }
}
