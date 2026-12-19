import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The body shared by Library (installed titles) and Store (the whole
// catalogue): the web Library.tsx in both modes. Search, sort, grid/list,
// scope filters with counts, the empty and error states, and the list
// inspector. The header stays put while the grid or list scrolls, so hundreds
// of titles stay smooth. Reads and events come from LibraryData.
Item {
    id: view
    objectName: "libraryView"

    property string mode: "library"
    // the frame's read-progress ruler follows whichever area scrolls
    property Flickable flickable: contentState === 3 ? gameGrid
        : contentState === 4 ? (hikari.wide ? rowList.listView : narrowFlick) : null

    property string query: ""
    // the frame's Ctrl+K and '/' focus this filter before the sidebar page search
    readonly property alias pageSearch: searchField
    property string filter: mode === "library" ? "installed" : "all"
    property bool explicitFilter: false
    property string sort: "title"
    property string viewMode: "grid"
    property string selectedKey: ""

    function refresh() { LibraryData.sync() }
    Component.onCompleted: {
        LibraryData.load()
        // capture-only: let the screenshot harness reach the list layout
        if (hikari.capturing && Lithic.environment("HIKARI_CAPTURE_STATE") === "list") viewMode = "list"
    }

    readonly property var games: LibraryData.games
    readonly property var counts: {
        const map = { all: games.length, installed: 0, favorites: 0, updates: 0,
                      epic: 0, gog: 0, amazon: 0, steam: 0, local: 0 }
        for (const g of games) {
            if (g.installed) map.installed += 1
            if (g.favorite) map.favorites += 1
            if (g.update_available) map.updates += 1
            const st = (g.store || "").toLowerCase()
            if (map[st] !== undefined) map[st] += 1
        }
        return map
    }
    // Library opens on Installed, but falls back to All until the reader picks
    // a filter when nothing is installed yet.
    readonly property string effectiveFilter:
        mode === "library" && !explicitFilter && filter === "installed" && counts.installed === 0 ? "all" : filter

    readonly property var filtered: {
        const q = query.trim().toLowerCase()
        const list = games.filter(g => {
            if (q && !(g.title || "").toLowerCase().includes(q) && !(g.developer || "").toLowerCase().includes(q)) return false
            switch (effectiveFilter) {
                case "installed": return g.installed
                case "favorites": return !!g.favorite
                case "updates": return !!g.update_available
                case "epic": case "gog": case "amazon": case "steam": case "local":
                    return (g.store || "").toLowerCase() === effectiveFilter
                default: return true
            }
        })
        return list.sort((a, b) => {
            if (sort === "recent") {
                const cmp = (b.last_played || "").localeCompare(a.last_played || "")
                if (cmp !== 0) return cmp
            } else if (sort === "store") {
                const cmp = (a.store || "").localeCompare(b.store || "")
                if (cmp !== 0) return cmp
            }
            return (a.title || "").localeCompare(b.title || "")
        })
    }
    readonly property var filterItems: {
        const base = [ { value: "all", label: "All", count: counts.all },
                       { value: "installed", label: "Installed", count: counts.installed } ]
        if (counts.favorites > 0 || effectiveFilter === "favorites")
            base.push({ value: "favorites", label: "Favorites", count: counts.favorites })
        if (counts.updates > 0 || effectiveFilter === "updates")
            base.push({ value: "updates", label: "Updates", count: counts.updates })
        for (const store of ["epic", "gog", "amazon", "steam", "local"])
            if (counts[store] > 0) base.push({ value: store, label: store.toUpperCase(), count: counts[store] })
        return base
    }
    readonly property int filterIndex: {
        const i = filterItems.findIndex(f => f.value === effectiveFilter)
        return i < 0 ? 0 : i
    }
    readonly property var selectedGame: {
        const found = filtered.find(g => LibraryData.key(g.store, g.id) === selectedKey)
        return found || filtered[0] || null
    }
    readonly property int selectedIndex: selectedGame ? filtered.indexOf(selectedGame) : -1

    // A model swap resets the list's currentIndex to 0; that transient must
    // not seat a new selection, and the index is re-seated once it settles.
    property bool listSettling: false
    Timer {
        id: settleList
        interval: 0
        onTriggered: { view.listSettling = false; rowList.currentIndex = view.selectedIndex }
    }
    onFilteredChanged: {
        listSettling = true
        settleList.restart()
        if (filtered.length === 0) { selectedKey = ""; return }
        if (!filtered.some(g => LibraryData.key(g.store, g.id) === selectedKey))
            selectedKey = LibraryData.key(filtered[0].store, filtered[0].id)
    }

    // 0 error, 1 loading, 2 empty, 3 grid, 4 list
    readonly property int contentState: {
        if (LibraryData.error !== "" && !LibraryData.loaded) return 0
        if (LibraryData.loading && !LibraryData.loaded) return 1
        if (filtered.length === 0) return 2
        return viewMode === "grid" ? 3 : 4
    }
    readonly property string emptyTitle: {
        if (query) return "No matching titles"
        if (effectiveFilter === "favorites") return "No favorite titles yet"
        if (effectiveFilter === "updates") return "No updates available"
        if (effectiveFilter !== "all" && effectiveFilter !== "installed") return "No matching titles"
        return mode === "library" ? "No installed titles yet" : "Catalogue empty"
    }
    readonly property string emptyBody: {
        if (query) return "Try another word or clear the current filter."
        if (effectiveFilter !== "all" && (mode !== "library" || effectiveFilter !== "installed"))
            return "Nothing matches the active filter."
        return mode === "library" ? "Install titles from Store, or add a local executable."
            : "Sign in to a store in Accounts or refresh the catalogue."
    }
    readonly property bool emptyShowsAll: query !== "" || effectiveFilter !== "all"

    ColumnLayout {
        anchors.fill: parent
        anchors.leftMargin: 24
        anchors.rightMargin: 24
        anchors.topMargin: 12
        anchors.bottomMargin: 12
        spacing: Lithic.style.size.slabTitleGap

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s3
            PageHeader {
                Layout.fillWidth: true
                lead: view.mode === "library" ? "Installed titles, sorted and ready."
                    : "Every title your stores report, installed or not."
                facts: [ { label: "Showing", value: filtered.length + " / " + games.length } ]
            }
            Action {
                Layout.alignment: Qt.AlignTop
                kind: "quiet"
                glyph: "refresh"
                text: "Refresh"
                busy: LibraryData.refreshing
                onClicked: view.refresh()
            }
            Action {
                Layout.alignment: Qt.AlignTop
                kind: "line"
                glyph: "add"
                text: "Add game"
                onClicked: hikari.navigate("add-game/" + view.mode)
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s3
            Search {
                id: searchField
                objectName: "librarySearch"
                Layout.fillWidth: true
                Layout.minimumWidth: 120
                accessibleName: "Filter titles or studios"
                placeholderText: "Filter titles or studios..."
                onTextChanged: view.query = text
            }
            Picker {
                objectName: "librarySort"
                options: [ { label: "Sort: Name", value: "title" },
                           { label: "Sort: Recently played", value: "recent" },
                           { label: "Sort: Store", value: "store" } ]
                currentIndex: view.sort === "recent" ? 1 : view.sort === "store" ? 2 : 0
                onActivated: index => view.sort = options[index].value
            }
            Segmented {
                objectName: "libraryViewMode"
                accessibleName: "Layout mode"
                model: [ { label: "Grid" }, { label: "List" } ]
                currentIndex: view.viewMode === "grid" ? 0 : 1
                onActivated: index => view.viewMode = index === 0 ? "grid" : "list"
            }
        }

        Filters {
            id: scopeFilters
            objectName: "libraryFilters"
            Layout.fillWidth: true
            accessibleName: "Library filters"
            model: view.filterItems
            onActivated: index => {
                view.explicitFilter = true
                view.filter = view.filterItems[index].value
            }
        }
        // a chip writes currentIndex itself on click, breaking a plain binding;
        // a Binding re-applies the active filter after that and when chips shift
        Binding { target: scopeFilters; property: "currentIndex"; value: view.filterIndex }

        StackLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            currentIndex: view.contentState

            Item {
                Empty {
                    anchors.centerIn: parent
                    glyph: "cloud_off"
                    title: "The library could not be read"
                    body: LibraryData.error + " Check that the daemon is running, then try again."
                    actions: [ { text: "Retry", kind: "line", glyph: "refresh" } ]
                    onActionTriggered: LibraryData.load()
                }
            }
            Item {
                Waiting { anchors.centerIn: parent; active: LibraryData.loading; text: "Reading the library" }
            }
            Item {
                Empty {
                    anchors.centerIn: parent
                    glyph: view.query ? "search" : "sports_esports"
                    title: view.emptyTitle
                    body: view.emptyBody
                    actions: view.emptyShowsAll
                        ? [ { text: "Show all titles", kind: "line" } ]
                        : [ { text: "Open Accounts", kind: "gold", glyph: "person" } ]
                    onActionTriggered: {
                        if (view.emptyShowsAll) { searchField.text = ""; view.explicitFilter = true; view.filter = "all" }
                        else hikari.navigate("accounts")
                    }
                }
            }
            GameGrid {
                id: gameGrid
                games: view.filtered
            }
            Item {
                RowLayout {
                    anchors.fill: parent
                    visible: hikari.wide
                    spacing: LithicTokens.space.s4
                    RowList {
                        id: rowList
                        objectName: "gameRows"
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        Layout.minimumWidth: 0
                        model: view.filtered
                        onCurrentIndexChanged: {
                            if (view.listSettling) return
                            const g = view.filtered[currentIndex]
                            if (g) view.selectedKey = LibraryData.key(g.store, g.id)
                        }
                        delegate: GameRow {
                            required property var modelData
                            required property int index
                            width: rowList.listView.width
                            game: modelData
                            selected: index === rowList.currentIndex
                            onSelectRequested: view.selectedKey = LibraryData.key(modelData.store, modelData.id)
                        }
                    }
                    // select() writes currentIndex itself on a key move, breaking a
                    // plain binding; a Binding re-seats it when the list reorders
                    Binding { target: rowList; property: "currentIndex"; value: view.selectedIndex }
                    Flickable {
                        Layout.preferredWidth: 360
                        Layout.fillHeight: true
                        Layout.alignment: Qt.AlignTop
                        contentWidth: width
                        contentHeight: wideInspector.implicitHeight
                        clip: true
                        boundsBehavior: Flickable.StopAtBounds
                        visible: !!view.selectedGame
                        GameInspector {
                            id: wideInspector
                            width: parent.width
                            game: view.selectedGame
                        }
                    }
                }
                Flickable {
                    id: narrowFlick
                    anchors.fill: parent
                    visible: !hikari.wide
                    contentWidth: width
                    contentHeight: narrowCol.implicitHeight + 24
                    clip: true
                    boundsBehavior: Flickable.StopAtBounds
                    ColumnLayout {
                        id: narrowCol
                        width: narrowFlick.width
                        spacing: LithicTokens.space.s4
                        Repeater {
                            model: view.filtered
                            GameRow {
                                required property var modelData
                                required property int index
                                Layout.fillWidth: true
                                game: modelData
                                selected: !!view.selectedGame && LibraryData.key(modelData.store, modelData.id) === LibraryData.key(view.selectedGame.store, view.selectedGame.id)
                                onSelectRequested: view.selectedKey = LibraryData.key(modelData.store, modelData.id)
                            }
                        }
                        GameInspector {
                            Layout.fillWidth: true
                            game: view.selectedGame
                            visible: !!view.selectedGame
                        }
                    }
                    ScrollRail {
                        parent: narrowFlick
                        anchors.right: parent.right
                        anchors.top: parent.top
                        anchors.bottom: parent.bottom
                        flickable: narrowFlick
                    }
                }
            }
        }
    }
}