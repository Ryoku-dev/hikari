import QtQuick
import Lithic

// The grid of tiles. A GridView with reused delegates and asynchronous covers
// keeps scrolling smooth with hundreds of games: only the tiles on screen are
// built and only their covers decoded. Nothing ticks at rest.
GridView {
    id: grid
    objectName: "gameGrid"

    property var games: []

    // Emitted when a lazy source page should be fetched: near the bottom, or
    // when the loaded page does not fill the viewport yet.
    signal loadMoreRequested()

    function maybeLoadMore() {
        if (!games || games.length === 0) return
        if (contentHeight <= height || contentY + height >= contentHeight - height * 0.5)
            loadMoreRequested()
    }
    onContentYChanged: maybeLoadMore()
    onCountChanged: Qt.callLater(maybeLoadMore)
    onHeightChanged: Qt.callLater(maybeLoadMore)

    readonly property real gap: LithicTokens.space.s4
    readonly property real minTile: 176
    readonly property int columns: Math.max(1, Math.floor((width + gap) / (minTile + gap)))
    // the same metric GameTile lays out by, so a cell holds one tile and a gap
    readonly property real metaHeight: LithicTokens.space.s3 * 2
        + Lithic.typeStyle("row").lineHeight * 2 + LithicTokens.space.s2
        + Lithic.typeStyle("monoSm").lineHeight
    function tileHeight(w) {
        return 6 + Math.round((w - 12) * 4 / 3) + 12 + metaHeight
    }

    model: games
    cellWidth: width / columns
    cellHeight: Math.ceil(tileHeight(cellWidth - gap) + gap)
    reuseItems: true
    clip: true
    boundsBehavior: Flickable.StopAtBounds
    cacheBuffer: Math.round(height)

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