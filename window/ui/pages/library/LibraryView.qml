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

    // store tabs: local catalogue, hubcapDB (key required), merged sources;
    // remote tabs fetch one numbered page at a time.
    readonly property string sourceExternal: "__external__"
    readonly property string sourceHubcap: "__hubcap__"
    readonly property int sourcePageSize: 60
    readonly property int hubcapPageSize: 30
    property var sourceList: []
    property string sourceTab: "" // "" store, sourceHubcap hubcapdb, sourceExternal merged sources
    property string sourceModeFilter: "" // "", auto, torrent, direct, browser
    property var sourceModeCounts: ({})
    property bool hubcapConfigured: false
    property var sourceGames: []
    property int sourceTotal: 0
    property int sourcePage: 1
    property bool sourceLoading: false
    property bool sourceLoaded: false
    property string sourceError: ""
    property int sourceRequest: 0

    readonly property bool sourceMode: mode === "store" && sourceTab === sourceExternal
    readonly property bool hubcapMode: mode === "store" && sourceTab === sourceHubcap
    readonly property bool catalogueMode: sourceMode || hubcapMode
    readonly property int activePageSize: hubcapMode ? hubcapPageSize : sourcePageSize
    // check in handlers/callbacks: bindings may not have re-evaluated yet when
    // onSourceTabChanged runs.
    function sourceActive() { return mode === "store" && sourceTab === sourceExternal }
    function hubcapActive() { return mode === "store" && sourceTab === sourceHubcap }
    function catalogueActive() { return sourceActive() || hubcapActive() }
    readonly property var sourceTabItems: {
        if (mode !== "store") return []
        const items = [{ value: "", label: Lithic.tr("Store") }]
        if (hubcapConfigured && Hikari.hubcapEnabled) items.push({ value: sourceHubcap, label: "HubcapDB" })
        if (sourceList.length > 0) items.push({ value: sourceExternal, label: Lithic.tr("External Sources") })
        return items.length > 1 ? items : []
    }
    readonly property int sourceTabIndex: {
        const i = sourceTabItems.findIndex(t => t.value === sourceTab)
        return i < 0 ? 0 : i
    }
    readonly property string sourceTitle: {
        const found = sourceTabItems.find(t => t.value === sourceTab)
        return found ? found.label : (hubcapMode ? "HubcapDB" : Lithic.tr("External Sources"))
    }
    readonly property int sourcePageCount: Math.max(1, Math.ceil(sourceTotal / activePageSize))
    readonly property var sourcePageItems: {
        if (!catalogueMode || sourceTotal <= 0) return []
        const count = sourcePageCount
        const cur = Math.min(Math.max(1, sourcePage), count)
        const items = []
        const push = page => items.push({ label: view.formatPageNumber(page), page: page, current: page === cur, gap: false })
        const gap = () => {
            if (items.length === 0 || !items[items.length - 1].gap)
                items.push({ label: "...", page: 0, current: false, gap: true })
        }
        if (count <= 7) {
            for (let p = 1; p <= count; p++) push(p)
            return items
        }
        if (cur <= 3) {
            for (let p = 1; p <= 5; p++) push(p)
            gap()
            push(count)
        } else if (cur >= count - 2) {
            push(1)
            gap()
            for (let p = count - 4; p <= count; p++) push(p)
        } else {
            push(1)
            gap()
            for (let p = cur - 1; p <= cur + 1; p++) push(p)
            gap()
            push(count)
        }
        return items
    }

    function formatPageNumber(n) {
        return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ",")
    }

    function loadSources() {
        if (mode !== "store") return
        Hikari.call("sources.list", {}, result => {
            view.sourceList = (result && result.sources) || []
        }, () => {})
    }

    function loadHubcapStatus() {
        if (mode !== "store") return
        Hikari.call("hubcap.status", {}, result => {
            view.hubcapConfigured = !!(result && result.configured)
        }, () => { view.hubcapConfigured = false })
    }

    function hubcapGame(g) {
        const id = String(g.game_id || g.id || "")
        const title = g.game_name || g.name || ("App " + id)
        const header = g.header_image || ""
        const art = header || g.cover || ""
        const installed = !!g.installed || LibraryData.games.some(x =>
            x.store === "hubcap" && String(x.id) === id && !!x.installed)
        return {
            store: "hubcap", id: id, title: title, installed: installed,
            header_image: header, manifest_size: g.manifest_size || 0,
            app_type: g.app_type || "", manifest_available: !!g.manifest_available,
            manifest_updated: g.manifest_updated || "",
            artwork: art ? { cover: art, square: art } : {},
            runner: "steam"
        }
    }

    function loadSourcePage() {
        searchDebounce.stop()
        if (!catalogueActive()) return
        sourceGames = []
        sourceTotal = 0
        sourcePage = 1
        sourceLoaded = false
        sourceError = ""
        view.fetchSourcePage(0)
    }

    function fetchSourcePage(fallbackPage) {
        if (!catalogueActive()) return
        const req = ++sourceRequest
        const page = view.sourcePage
        const isHubcap = view.hubcapActive()
        const size = isHubcap ? view.hubcapPageSize : view.sourcePageSize
        const offset = (page - 1) * size
        sourceLoading = true
        if (isHubcap) {
            const params = { offset: offset, limit: size, query: query.trim(), sort_by: "popular" }
            Hikari.call("hubcap.search", params, result => {
                if (req !== view.sourceRequest || !view.hubcapActive()) return
                if (view.sourcePage !== page) return
                const raw = (result && result.games) || []
                LibraryData.seedHubcapCovers(raw)
                const got = raw.map(g => view.hubcapGame(g))
                view.sourceGames = got
                view.sourceTotal = (result && result.total) || got.length
                view.sourceLoading = false
                view.sourceLoaded = true
                view.sourceError = ""
                Qt.callLater(view.resetSourceScroll)
            }, message => {
                if (req !== view.sourceRequest || !view.hubcapActive()) return
                if (view.sourcePage !== page) return
                if (fallbackPage && view.sourceGames.length > 0) view.sourcePage = fallbackPage
                view.sourceLoading = false
                view.sourceLoaded = true
                view.sourceError = message
            })
            return
        }
        const params = { offset: offset, limit: size, query: query.trim() }
        if (view.sourceModeFilter) params.mode = view.sourceModeFilter
        Hikari.call("sources.catalog", params, result => {
            if (req !== view.sourceRequest || !view.sourceActive()) return
            if (view.sourcePage !== page) return
            const got = (result && result.games) || []
            view.sourceGames = got
            view.sourceTotal = result.total || got.length
            view.sourceModeCounts = (result && result.mode_counts) || ({})
            view.sourceLoading = false
            view.sourceLoaded = true
            view.sourceError = ""
            // Prefetch the whole page's covers in one bounded daemon batch;
            // tiles still ask for theirs if a page arrives another way.
            for (const g of got) LibraryData.ensureCover(g)
            Qt.callLater(view.resetSourceScroll)
        }, message => {
            if (req !== view.sourceRequest || !view.sourceActive()) return
            if (view.sourcePage !== page) return
            if (fallbackPage && view.sourceGames.length > 0) view.sourcePage = fallbackPage
            view.sourceLoading = false
            view.sourceLoaded = true
            view.sourceError = message
        })
    }

    function reloadCataloguePage() {
        if (!catalogueActive() || sourcePage < 1) return
        view.fetchSourcePage(view.sourcePage)
    }

    function goToSourcePage(page) {
        searchDebounce.stop()
        if (!catalogueActive()) return
        const next = Math.max(1, Math.min(page, view.sourcePageCount))
        if (next === view.sourcePage) return
        const previous = view.sourcePage
        view.sourcePage = next
        view.fetchSourcePage(previous)
    }

    function resetSourceScroll() {
        gameGrid.contentY = 0
        if (rowList && rowList.listView) rowList.listView.contentY = 0
        if (narrowFlick) narrowFlick.contentY = 0
    }

    function refresh() {
        if (sourceActive()) {
            sourceLoading = true
            Hikari.call("sources.refresh", {}, () => view.loadSourcePage(), message => {
                hikari.notify(Lithic.tr("Refresh failed: %1").arg(message))
                view.loadSourcePage()
            })
        } else if (hubcapActive()) {
            loadSourcePage()
        } else {
            LibraryData.sync()
        }
    }
    Component.onCompleted: {
        if (!LibraryData.loaded && !LibraryData.loading) LibraryData.load()
        if (rowList && rowList.listView) {
            rowList.listView.reuseItems = true
            rowList.listView.cacheBuffer = 240
        }
        if (mode === "store") {
            loadSources()
            loadHubcapStatus()
        }
        syncVisible()
        // capture-only: let the screenshot harness reach the list layout
        if (hikari.capturing && Lithic.environment("HIKARI_CAPTURE_STATE") === "list") viewMode = "list"
    }
    property string _pendingLocalQuery: ""
    Timer {
        id: searchDebounce
        interval: 250
        onTriggered: if (view.catalogueActive()) view.loadSourcePage()
    }
    Timer {
        id: localSearchDebounce
        interval: 120
        onTriggered: view.query = view._pendingLocalQuery
    }

    onSourceTabChanged: {
        searchDebounce.stop()
        if (view.catalogueActive()) view.loadSourcePage()
        else {
            sourceRequest += 1
            sourceLoading = false
            sourceError = ""
            sourceGames = []
            sourceTotal = 0
            sourceModeCounts = ({})
            sourceLoaded = false
            sourcePage = 1
            view.syncVisible()
        }
    }
    onSourceModeFilterChanged: if (view.sourceActive()) view.loadSourcePage()
    onHubcapConfiguredChanged: {
        if (!view.hubcapConfigured && view.sourceTab === view.sourceHubcap) view.sourceTab = ""
    }
    onQueryChanged: if (view.catalogueActive()) searchDebounce.restart()

    Connections {
        target: Hikari
        function onHubcapEnabledChanged() {
            if (!Hikari.hubcapEnabled && view.sourceTab === view.sourceHubcap) view.sourceTab = ""
        }
        function onEvent(name, value) {
            if (mode !== "store") return
            if (name === "sources.changed") {
                view.loadSources()
                if (view.sourceActive()) view.loadSourcePage()
            } else if (name === "library.changed") {
                if (view.hubcapActive() && (!value || !value.store || value.store === "hubcap"))
                    view.reloadCataloguePage()
            } else if (name === "daemon.state" && value.state === "live") {
                view.loadSources()
                view.loadHubcapStatus()
                if (view.catalogueActive()) view.loadSourcePage()
            }
        }
    }

    readonly property var games: LibraryData.games
    readonly property var counts: {
        const map = { all: games.length, installed: 0, favorites: 0, updates: 0,
                      epic: 0, gog: 0, amazon: 0, steam: 0, hubcap: 0, local: 0 }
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
            if (q) {
                const hay = g._searchKey !== undefined
                    ? g._searchKey
                    : ((g.title || "").toLowerCase() + "\n" + (g.developer || "").toLowerCase())
                if (hay.indexOf(q) < 0) return false
            }
            const st = g._storeLower !== undefined ? g._storeLower : (g.store || "").toLowerCase()
            switch (effectiveFilter) {
                case "installed": return g.installed
                case "favorites": return !!g.favorite
                case "updates": return !!g.update_available
                case "epic": case "gog": case "amazon": case "steam": case "hubcap": case "local":
                    return st === effectiveFilter
                default: return true
            }
        })
        return list.sort((a, b) => {
            if (sort === "recent") {
                const al = a._lastPlayed !== undefined ? a._lastPlayed : (a.last_played || "")
                const bl = b._lastPlayed !== undefined ? b._lastPlayed : (b.last_played || "")
                if (bl !== al) return bl < al ? -1 : 1
            } else if (sort === "store") {
                const as = a._storeLower !== undefined ? a._storeLower : (a.store || "").toLowerCase()
                const bs = b._storeLower !== undefined ? b._storeLower : (b.store || "").toLowerCase()
                if (as !== bs) return as < bs ? -1 : 1
            }
            const at = a._titleLower !== undefined ? a._titleLower : (a.title || "").toLowerCase()
            const bt = b._titleLower !== undefined ? b._titleLower : (b.title || "").toLowerCase()
            return at < bt ? -1 : at > bt ? 1 : 0
        })
    }
    property var visibleGames: []

    function syncVisible() {
        const next = catalogueActive() ? sourceGames : filtered
        if (visibleGames !== next) visibleGames = next
    }
    onSourceModeChanged: syncVisible()
    onHubcapModeChanged: syncVisible()
    onSourceGamesChanged: syncVisible()
    readonly property var sourceModeItems: {
        const c = sourceModeCounts || ({})
        const items = [{ value: "", label: Lithic.tr("All"), count: c.all || 0 }]
        if ((c.auto || 0) > 0 || sourceModeFilter === "auto")
            items.push({ value: "auto", label: Lithic.tr("Instant"), count: c.auto || 0 })
        if ((c.torrent || 0) > 0 || sourceModeFilter === "torrent")
            items.push({ value: "torrent", label: Lithic.tr("Torrent"), count: c.torrent || 0 })
        if ((c.direct || 0) > 0 || sourceModeFilter === "direct")
            items.push({ value: "direct", label: Lithic.tr("Direct"), count: c.direct || 0 })
        if ((c.browser || 0) > 0 || sourceModeFilter === "browser")
            items.push({ value: "browser", label: Lithic.tr("Browser only"), count: c.browser || 0 })
        return items
    }
    readonly property int sourceModeIndex: {
        const i = sourceModeItems.findIndex(f => f.value === sourceModeFilter)
        return i < 0 ? 0 : i
    }

    readonly property var filterItems: {
        const base = [ { value: "all", label: Lithic.tr("All"), count: counts.all },
                       { value: "installed", label: Lithic.tr("Installed"), count: counts.installed } ]
        if (counts.favorites > 0 || effectiveFilter === "favorites")
            base.push({ value: "favorites", label: Lithic.tr("Favorites"), count: counts.favorites })
        if (counts.updates > 0 || effectiveFilter === "updates")
            base.push({ value: "updates", label: Lithic.tr("Updates"), count: counts.updates })
        for (const store of ["epic", "gog", "amazon", "steam", "hubcap", "local"])
            if (counts[store] > 0)
                base.push({ value: store, label: LibraryData.storeLabel(store), count: counts[store] })
        return base
    }
    readonly property int filterIndex: {
        const i = filterItems.findIndex(f => f.value === effectiveFilter)
        return i < 0 ? 0 : i
    }
    readonly property var selectedGame: {
        const found = visibleGames.find(g => LibraryData.key(g.store, g.id) === selectedKey)
        return found || visibleGames[0] || null
    }
    readonly property int selectedIndex: selectedGame ? visibleGames.indexOf(selectedGame) : -1

    // A model swap resets the list's currentIndex to 0; that transient must
    // not seat a new selection, and the index is re-seated once it settles.
    property bool listSettling: false
    Timer {
        id: settleList
        interval: 0
        onTriggered: { view.listSettling = false; rowList.currentIndex = view.selectedIndex }
    }
    onFilteredChanged: {
        if (!catalogueActive()) syncVisible()
    }
    onVisibleGamesChanged: {
        listSettling = true
        settleList.restart()
        if (visibleGames.length === 0) { selectedKey = ""; return }
        if (!visibleGames.some(g => LibraryData.key(g.store, g.id) === selectedKey))
            selectedKey = LibraryData.key(visibleGames[0].store, visibleGames[0].id)
    }

    // 0 error, 1 loading, 2 empty, 3 grid, 4 list
    readonly property int contentState: {
        if (catalogueMode) {
            if (sourceError !== "" && sourceGames.length === 0) return 0
            if (sourceLoading && sourceGames.length === 0) return 1
            if (sourceGames.length === 0) return 2
            return viewMode === "grid" ? 3 : 4
        }
        if (LibraryData.error !== "" && !LibraryData.loaded) return 0
        if (LibraryData.loading && !LibraryData.loaded) return 1
        if (visibleGames.length === 0) return 2
        return viewMode === "grid" ? 3 : 4
    }
    readonly property string emptyTitle: {
        if (query) return Lithic.tr("No matching titles")
        if (hubcapMode) return Lithic.tr("No titles in HubcapDB")
        if (sourceMode) return Lithic.tr("No titles in external sources")
        if (effectiveFilter === "favorites") return Lithic.tr("No favorite titles yet")
        if (effectiveFilter === "updates") return Lithic.tr("No updates available")
        if (effectiveFilter !== "all" && effectiveFilter !== "installed") return Lithic.tr("No matching titles")
        return mode === "library" ? Lithic.tr("No installed titles yet") : Lithic.tr("Catalogue empty")
    }
    readonly property string emptyBody: {
        if (query) return (sourceMode || hubcapMode) ? Lithic.tr("Try another word or clear the search.") : Lithic.tr("Try another word or clear the current filter.")
        if (hubcapMode) return Lithic.tr("Refresh the HubcapDB catalogue or try another search.")
        if (sourceMode) return Lithic.tr("Refresh the sources or try another search.")
        if (effectiveFilter !== "all" && (mode !== "library" || effectiveFilter !== "installed"))
            return Lithic.tr("Nothing matches the active filter.")
        return mode === "library" ? Lithic.tr("Install titles from Store, or add a local executable.")
            : Lithic.tr("Sign in to a store in Accounts or refresh the catalogue.")
    }
    readonly property bool emptyShowsAll: query !== "" || (!catalogueMode && effectiveFilter !== "all")

    ColumnLayout {
        anchors.fill: parent
        anchors.leftMargin: 24
        anchors.rightMargin: 24
        anchors.topMargin: 12
        anchors.bottomMargin: 12
        spacing: Lithic.style.size.slabTitleGap

        PageHeader {
            Layout.fillWidth: true
            lead: view.hubcapMode ? Lithic.tr("HubcapDB titles, most popular first.")
                : view.sourceMode ? Lithic.tr("%1 releases, newest first.").arg(view.sourceTitle)
                : view.mode === "library" ? Lithic.tr("Installed titles, sorted and ready.")
                : Lithic.tr("Every title your stores report, installed or not.")
            facts: [ { label: Lithic.tr("Showing"), value: view.catalogueMode
                ? visibleGames.length + " / " + view.sourceTotal
                : visibleGames.length + " / " + games.length } ]

            Action {
                kind: "quiet"
                glyph: "refresh"
                text: Lithic.tr("Refresh")
                busy: view.catalogueMode ? view.sourceLoading : LibraryData.refreshing
                onClicked: view.refresh()
            }
            Action {
                id: addGameBtn
                kind: "tonal"
                glyph: "add"
                text: Lithic.tr("Add game")
                onClicked: hikari.openAddGame(addGameBtn, view.mode)
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2
            Search {
                id: searchField
                objectName: "librarySearch"
                Layout.fillWidth: true
                Layout.minimumWidth: 120
                accessibleName: view.hubcapMode ? Lithic.tr("Search HubcapDB titles")
                    : view.sourceMode ? Lithic.tr("Search source titles") : Lithic.tr("Filter titles or studios")
                placeholderText: view.hubcapMode ? Lithic.tr("Search HubcapDB by title or App ID...")
                    : view.sourceMode ? Lithic.tr("Search %1...").arg(view.sourceTitle)
                    : Lithic.tr("Filter titles or studios...")
                onTextEdited: {
                    if (view.catalogueActive()) {
                        view.query = text
                        return
                    }
                    view._pendingLocalQuery = text
                    if (text.trim() === "") {
                        localSearchDebounce.stop()
                        view.query = ""
                    } else {
                        localSearchDebounce.restart()
                    }
                }
                onTextChanged: {
                    if (view.catalogueActive()) {
                        view.query = text
                        return
                    }
                    if (!activeFocus || text === "") {
                        localSearchDebounce.stop()
                        view._pendingLocalQuery = text
                        view.query = text
                    }
                }
            }
            Picker {
                objectName: "librarySort"
                // the picker does not measure its value: give a translation more room
                Layout.preferredWidth: Lithic.translator ? implicitWidth * 1.4 : implicitWidth
                options: [ { label: Lithic.tr("Sort: Name"), value: "title" },
                           { label: Lithic.tr("Sort: Recently played"), value: "recent" },
                           { label: Lithic.tr("Sort: Store"), value: "store" } ]
                currentIndex: view.sort === "recent" ? 1 : view.sort === "store" ? 2 : 0
                onActivated: index => view.sort = options[index].value
            }
            Segmented {
                objectName: "libraryViewMode"
                accessibleName: Lithic.tr("Layout mode")
                model: [ { label: Lithic.tr("Grid") }, { label: Lithic.tr("List") } ]
                currentIndex: view.viewMode === "grid" ? 0 : 1
                onActivated: index => view.viewMode = index === 0 ? "grid" : "list"
            }
        }

        // store tabs: Store, HubcapDB (if configured), External Sources
        Flickable {
            id: sourceTabFlick
            objectName: "sourceTabBar"
            Layout.fillWidth: true
            Layout.preferredHeight: sourceTabs.implicitHeight
            visible: view.sourceTabItems.length > 0
            contentWidth: sourceTabs.implicitWidth
            contentHeight: sourceTabs.implicitHeight
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            flickableDirection: Flickable.HorizontalFlick

            FilterStrip {
                id: sourceTabs
                objectName: "sourceTabs"
                width: implicitWidth
                height: implicitHeight
                accessibleName: Lithic.tr("Catalogue sources")
                model: view.sourceTabItems
                onActivated: index => {
                    const item = view.sourceTabItems[index]
                    if (item) view.sourceTab = item.value
                }
            }
            // a chip writes currentIndex itself on click, breaking a plain binding
            Binding { target: sourceTabs; property: "currentIndex"; value: view.sourceTabIndex }
        }

        FilterStrip {
            id: sourceModeFilters
            objectName: "sourceModeFilters"
            Layout.fillWidth: true
            visible: view.sourceMode && (view.sourceModeCounts.all || 0) > 0
            accessibleName: Lithic.tr("Download method filters")
            model: view.sourceModeItems
            onActivated: index => {
                const item = view.sourceModeItems[index]
                view.sourceModeFilter = item ? item.value : ""
            }
        }
        Binding { target: sourceModeFilters; property: "currentIndex"; value: view.sourceModeIndex }

        FilterStrip {
            id: scopeFilters
            objectName: "libraryFilters"
            Layout.fillWidth: true
            visible: !view.catalogueMode
            accessibleName: Lithic.tr("Library filters")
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
                    title: view.catalogueMode ? Lithic.tr("The source could not be read") : Lithic.tr("The library could not be read")
                    body: Lithic.tr("%1 Check that the daemon is running, then try again.")
                        .arg(view.catalogueMode ? view.sourceError : LibraryData.error)
                    actions: [ { text: Lithic.tr("Retry"), kind: "line", glyph: "refresh" } ]
                    onActionTriggered: view.catalogueMode ? view.loadSourcePage() : LibraryData.load()
                }
            }
            Item {
                Waiting {
                    anchors.centerIn: parent
                    active: view.catalogueMode ? view.sourceLoading : LibraryData.loading
                    text: view.catalogueMode ? Lithic.tr("Reading %1").arg(view.sourceTitle) : Lithic.tr("Reading the library")
                }
            }
            Item {
                Empty {
                    anchors.centerIn: parent
                    glyph: view.query ? "search" : "sports_esports"
                    title: view.emptyTitle
                    body: view.emptyBody
                    actions: view.catalogueMode
                        ? (view.query !== "" ? [ { text: Lithic.tr("Clear search"), kind: "line" } ]
                                             : [ { text: Lithic.tr("Refresh"), kind: "line", glyph: "refresh" } ])
                        : view.emptyShowsAll
                            ? [ { text: Lithic.tr("Show all titles"), kind: "line" } ]
                            : [ { text: Lithic.tr("Open Accounts"), kind: "gold", glyph: "person" } ]
                    onActionTriggered: {
                        if (view.catalogueMode) {
                            if (view.query !== "") searchField.text = ""
                            else view.loadSourcePage()
                        } else if (view.emptyShowsAll) {
                            searchField.text = ""; view.explicitFilter = true; view.filter = "all"
                        } else hikari.navigate("accounts")
                    }
                }
            }
            GameGrid {
                id: gameGrid
                games: view.visibleGames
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
                        model: view.visibleGames
                        onCurrentIndexChanged: {
                            if (view.listSettling) return
                            const g = view.visibleGames[currentIndex]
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
                ListView {
                    id: narrowFlick
                    anchors.fill: parent
                    visible: !hikari.wide
                    model: view.visibleGames
                    reuseItems: true
                    cacheBuffer: 240
                    spacing: LithicTokens.space.s4
                    clip: true
                    boundsBehavior: Flickable.StopAtBounds
                    delegate: GameRow {
                        required property var modelData
                        required property int index
                        width: narrowFlick.width
                        game: modelData
                        selected: !!view.selectedGame && LibraryData.key(modelData.store, modelData.id) === LibraryData.key(view.selectedGame.store, view.selectedGame.id)
                        onSelectRequested: view.selectedKey = LibraryData.key(modelData.store, modelData.id)
                    }
                    footer: Item {
                        width: narrowFlick.width
                        height: view.selectedGame ? narrowInspector.implicitHeight + LithicTokens.space.s4 + 24 : 0
                        GameInspector {
                            id: narrowInspector
                            y: LithicTokens.space.s4
                            width: parent.width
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

        RowLayout {
            id: sourcePager
            objectName: "sourcePager"
            Layout.fillWidth: true
            Layout.alignment: Qt.AlignHCenter
            visible: view.catalogueMode && view.sourceLoaded && view.sourceTotal > 0
            spacing: LithicTokens.space.s2

            Plaque {
                objectName: "sourcePrev"
                small: true
                kind: "quiet"
                text: "<"
                accessibleName: Lithic.tr("Previous page")
                enabled: view.sourcePage > 1
                onClicked: view.goToSourcePage(view.sourcePage - 1)
            }
            Row {
                spacing: LithicTokens.space.s2
                Repeater {
                    model: view.sourcePageItems
                    delegate: Item {
                        id: pageItem
                        required property var modelData
                        width: modelData.gap ? 24 : Math.max(34, modelData.label.length * 9 + 20)
                        height: pageButton.implicitHeight
                        Plaque {
                            id: pageButton
                            objectName: modelData.current ? "sourcePageCurrent" : (modelData.gap ? "sourcePageGap" : "sourcePageButton")
                            anchors.fill: parent
                            visible: !modelData.gap
                            small: true
                            kind: modelData.current ? "gold" : "quiet"
                            text: modelData.label
                            accessibleName: modelData.current
                                ? Lithic.tr("Page %1, current").arg(modelData.label)
                                : Lithic.tr("Go to page %1").arg(modelData.label)
                            onClicked: if (!modelData.current) view.goToSourcePage(modelData.page)
                        }
                        Label {
                            visible: modelData.gap
                            anchors.centerIn: parent
                            text: "…"
                            typeRole: "body"
                            inkRole: "fg2"
                        }
                    }
                }
            }
            Plaque {
                objectName: "sourceNext"
                small: true
                kind: "quiet"
                text: ">"
                accessibleName: Lithic.tr("Next page")
                enabled: view.sourcePage < view.sourcePageCount
                onClicked: view.goToSourcePage(view.sourcePage + 1)
            }
            Plaque {
                objectName: "sourceLast"
                small: true
                kind: "quiet"
                text: ">>"
                accessibleName: Lithic.tr("Last page")
                enabled: view.sourcePage < view.sourcePageCount
                onClicked: view.goToSourcePage(view.sourcePageCount)
            }
        }
    }
}
