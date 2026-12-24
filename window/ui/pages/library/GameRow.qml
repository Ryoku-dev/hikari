import QtQuick
import "../.."
import Lithic

// One game in the list view: a tablet with a thumb, its store and state, and
// an Open action. Used both by the RowList (wide) and the stacked list
// (narrow), so selection and opening read the same in either.
Tablet {
    id: row
    objectName: "gameRow"

    property var game: null
    readonly property var install: LibraryData.installFor(game || {})
    readonly property var run: LibraryData.runningFor(game || {})
    readonly property bool hubcapCatalogue: !!game && game.store === "hubcap" && !game.installed
    readonly property bool installActive: !!install && install.state !== "failed"

    signal selectRequested()

    function requestCover() {
        if (row.game && row.game.store === "sources") LibraryData.ensureCover(row.game)
    }
    Component.onCompleted: requestCover()
    onGameChanged: requestCover()

    title: (game || {}).title || ""
    claim: LibraryData.stateText(game || {}, install, run)
    facts: [LibraryData.storeLabel((game || {}).store), (game || {}).install_size,
            (game || {}).installed ? Lithic.tr("Installed") : Lithic.tr("Available")].filter(Boolean).join(" · ")
    tone: LibraryData.toneFor(game || {}, install, run)
    progress: install && install.state !== "failed" && typeof install.percent === "number"
        ? install.percent / 100 : 0
    actionText: hubcapCatalogue ? (installActive ? Lithic.tr("Cancel") : Lithic.tr("Install")) : Lithic.tr("Open")
    actionKind: selected ? "on" : "quiet"
    actionGlyph: hubcapCatalogue ? (installActive ? "close" : "download") : ""

    mark: Component {
        GameArt { game: row.game; variant: "thumb" }
    }

    function activate() {
        const g = row.game || {}
        if (row.hubcapCatalogue) {
            if (row.installActive) LibraryData.cancelHubcap(g)
            else LibraryData.installHubcap(g)
            return
        }
        hikari.navigate("game/" + g.store + "/" + encodeURIComponent(g.id))
    }

    onClicked: selectRequested()
    onActionTriggered: activate()
    onPrimaryAction: activate()
}