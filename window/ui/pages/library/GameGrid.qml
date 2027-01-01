import QtQuick
import Lithic

// The grid of tiles. A GridView with reused delegates and asynchronous covers
// keeps scrolling smooth with hundreds of games: only the tiles on screen are
// built and only their covers decoded. Nothing ticks at rest.
GridView {
    id: grid
    objectName: "gameGrid"

    property var games: []

    readonly property real gap: LithicTokens.space.s4
    readonly property real minTile: 176
    readonly property int columns: Math.max(1, Math.floor((width + gap) / (minTile + gap)))
    // the same metric GameTile lays out by, so a cell holds one tile and a gap
    readonly property real metaHeight: LithicTokens.space.s2 * 2 + 4
        + Lithic.typeStyle("row").lineHeight * 2 + LithicTokens.space.s1
        + Lithic.typeStyle("monoSm").lineHeight
    function tileHeight(w) {
        return 4 + Math.round((w - 8) * 4 / 3) + metaHeight
    }

    model: games
    cellWidth: width / columns
    cellHeight: Math.ceil(tileHeight(cellWidth - gap) + gap)
    reuseItems: true
    clip: true
    boundsBehavior: Flickable.StopAtBounds
    cacheBuffer: Math.round(cellHeight * 1.5)

    delegate: Item {
        required property var modelData
        required property int index
        width: grid.cellWidth
        height: grid.cellHeight
        GameTile {
            x: grid.gap / 2
            y: grid.gap / 2
            width: grid.cellWidth - grid.gap
            height: grid.cellHeight - grid.gap
            game: modelData
            install: LibraryData.installFor(modelData)
            running: LibraryData.runningFor(modelData)
        }
    }

    ScrollRail {
        parent: grid
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        flickable: grid
    }
}