import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Library and Store on a local fake bridge: the merged list, scope filters,
// search, sort, grid and list views, the inspector, the empty and error
// states, refresh, and the install/running events. No test contacts a daemon.
TestCase {
    id: testCase
    name: "LibraryPage"
    when: windowShown
    property string initialPage: "library"
    property string initialLink: ""

    readonly property var sampleGames: [
        { store: "epic", id: "e1", title: "Alpha Game", installed: true, install_size: "10 GiB",
          developer: "Studio A", platform: "Windows", runner: "legendary", version: "1.0", install_path: "/games/e1" },
        { store: "epic", id: "e2", title: "Beta Game", installed: false, developer: "Studio B" },
        { store: "gog", id: "g1", title: "Gamma Game", installed: true, favorite: true, install_size: "5 GiB" },
        { store: "steam", id: "s1", title: "Delta Game", installed: false, update_available: true }
    ]

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var games: []
        property var runningGames: []
        property bool failLibrary: false
        property bool failRefresh: false
        property var calls: []
        property string copied: ""
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "daemon.status") {
                response(id, JSON.stringify({ version: "0.9.4", stores: [], engines: {} }), "")
                return
            }
            if (method === "library.list") {
                if (failLibrary) response(id, "", "the socket is closed")
                else response(id, JSON.stringify({ games: games }), "")
                return
            }
            if (method === "game.running") { response(id, JSON.stringify({ games: runningGames }), ""); return }
            if (method === "library.refresh") {
                if (failRefresh) response(id, "", "refresh failed")
                else response(id, JSON.stringify({ ok: true }), "")
                return
            }
            response(id, "{}", "")
        }
        function copy(text) { copied = text }
        function localPath(url) { return String(url).replace("file://", "") }
        function countOf(method) { return calls.filter(c => c[0] === method).length }
    }
    Component { id: app; Frame.Main { width: 1100; height: 760 } }
    Component { id: noticeSpy; SignalSpy { target: Frame.Hikari; signalName: "notice" } }

    function init() {
        Frame.Hikari.bridge = nativeBridge
        Frame.Hikari.pending.clear()
        Frame.Hikari.serial = 0
        Frame.Hikari.generation = 0
        Frame.Hikari.daemonState = "offline"
        Frame.Hikari.daemonError = ""
        Frame.Hikari.status = null
        Frame.Hikari.version = ""
        Frame.Hikari.updateInfo = null
        Frame.Hikari.modsJob = null
        Lib.LibraryData.games = []
        Lib.LibraryData.installs = {}
        Lib.LibraryData.running = {}
        Lib.LibraryData.loaded = false
        Lib.LibraryData.loading = false
        Lib.LibraryData.refreshing = false
        Lib.LibraryData.error = ""
        Lib.LibraryData.covers = ({})
        Lib.LibraryData.coverPending = ({})
        Lib.LibraryData.coverQueue = []
        Lib.LibraryData.coverQueued = ({})
        Lib.LibraryData.coverFlushScheduled = false
        Lib.LibraryData.coverFlushTimer.stop()
        Lib.LibraryData.resolvedCovers = ({})
        Lib.LibraryData.coverBatchPending = ({})
        Lib.LibraryData.coverBatchQueue = []
        Lib.LibraryData.coverBatchQueued = ({})
        Lib.LibraryData.coverFallback = ({})
        Lib.LibraryData.coverBatchFlushScheduled = false
        Lib.LibraryData.artworkCoversUnsupported = false
        Lib.LibraryData.coverBatchTimer.stop()
        Lib.LibraryData.reloadQueued = false
        Lib.LibraryData._reloadCooldown = false
        Lib.LibraryData._loadCallbacks = []
        Lib.LibraryData._reloadCallbacks = []
        Lib.LibraryData.libraryReloadTimer.stop()
        Lib.LibraryData.hubcapCovers = ({})
        nativeBridge.games = sampleGames
        nativeBridge.runningGames = []
        nativeBridge.failLibrary = false
        nativeBridge.failRefresh = false
        nativeBridge.calls = []
        nativeBridge.copied = ""
    }
    function each(item, visit) {
        visit(item)
        for (const child of item.children) each(child, visit)
    }
    function findText(root, text) {
        let found = null
        each(root, item => { if (!found && item.text === text) found = item })
        return found
    }
    function findButton(root, text) {
        let found = null
        each(root, item => { if (!found && item.text === text && typeof item.clicked === "function") found = item })
        return found
    }
    function findNamed(root, name) {
        let found = null
        each(root, item => {
            if (!found && (item.accessibleName === name || (item.Accessible && item.Accessible.name === name))) found = item
        })
        return found
    }
    function tileTitles(root) {
        const out = []
        each(root, item => { if (item.objectName === "tile" && item.game) out.push(item.game.title) })
        return out
    }
    function tile(root, title) {
        let found = null
        each(root, item => { if (!found && item.objectName === "tile" && item.game && item.game.title === title) found = item })
        return found
    }
    function view(root) { return findChild(root.contentItem, "libraryView") }

    function test_libraryShowsInstalledOnly() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        const grid = findChild(win.contentItem, "gameGrid")
        verify(grid, "no grid on Library")
        compare(grid.count, 2)
        compare(view(win).filtered.map(g => g.title).join(","), "Alpha Game,Gamma Game")
        verify(findText(win.contentItem, "2 / 4"), "missing showing count")
        win.close()
    }

    function test_storeShowsWholeCatalogue() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const grid = findChild(win.contentItem, "gameGrid")
        compare(grid.count, 4)
        verify(findText(win.contentItem, "4 / 4"))
        win.close()
    }

    function test_searchNarrowsTitles() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const search = findChild(win.contentItem, "librarySearch")
        verify(search)
        search.text = "alpha"
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 1)
        compare(view(win).filtered[0].title, "Alpha Game")
        search.text = "Studio B"
        tryCompare(grid, "count", 1)
        compare(view(win).filtered[0].title, "Beta Game")
        win.close()
    }

    function test_scopeFilterFavorites() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        v.explicitFilter = true
        v.filter = "favorites"
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 1)
        compare(view(win).filtered[0].title, "Gamma Game")
        win.close()
    }

    function test_sortByStore() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        v.sort = "store"
        const titles = v.filtered.map(g => g.store)
        compare(titles[0], "epic")
        compare(titles[titles.length - 1], "steam")
        win.close()
    }

    function test_emptyLibraryOffersAccounts() {
        nativeBridge.games = []
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        verify(findText(win.contentItem, "No installed titles yet"))
        const open = findButton(win.contentItem, "Open Accounts")
        verify(open, "no Open Accounts action on the empty library")
        open.clicked()
        compare(win.routeKey, "accounts")
        win.close()
    }

    function test_emptySearchOffersShowAll() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const search = findChild(win.contentItem, "librarySearch")
        search.text = "nothingmatches"
        verify(findText(win.contentItem, "No matching titles"))
        const showAll = findButton(win.contentItem, "Show all titles")
        verify(showAll)
        showAll.clicked()
        compare(search.text, "")
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 4)
        win.close()
    }

    function test_errorStateRetries() {
        nativeBridge.failLibrary = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryVerify(() => Lib.LibraryData.error !== "")
        verify(findText(win.contentItem, "The library could not be read"))
        const retry = findButton(win.contentItem, "Retry")
        verify(retry)
        nativeBridge.failLibrary = false
        retry.clicked()
        tryCompare(Lib.LibraryData, "loaded", true)
        const grid = findChild(win.contentItem, "gameGrid")
        verify(grid)
        win.close()
    }

    function test_refreshSyncs() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        const before = nativeBridge.countOf("library.refresh")
        const refresh = findButton(win.contentItem, "Refresh")
        verify(refresh)
        refresh.clicked()
        tryVerify(() => nativeBridge.countOf("library.refresh") > before)
        win.close()
    }

    function test_refreshFailureNotifies() {
        nativeBridge.failRefresh = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        const spy = createTemporaryObject(noticeSpy, testCase)
        const refresh = findButton(win.contentItem, "Refresh")
        refresh.clicked()
        tryVerify(() => spy.count > 0)
        verify(spy.signalArguments[0][0].indexOf("Refresh failed") >= 0)
        win.close()
    }

    function test_listViewInspectorPlays() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        const seg = findChild(win.contentItem, "libraryViewMode")
        verify(seg)
        seg.activated(1)
        const rows = findChild(win.contentItem, "gameRows")
        verify(rows, "no list rows after switching to List")
        const inspector = findChild(win.contentItem, "inspector")
        verify(inspector)
        verify(findText(win.contentItem, "Alpha Game"))
        const play = findButton(win.contentItem, "Play")
        verify(play, "no Play action in the inspector")
        play.clicked()
        tryVerify(() => nativeBridge.countOf("game.launch") > 0)
        const params = JSON.parse(nativeBridge.calls.filter(c => c[0] === "game.launch")[0][1])
        compare(params.store, "epic")
        compare(params.id, "e1")
        win.close()
    }

    function test_installProgressEvent() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        nativeBridge.daemonEvent("install.progress", JSON.stringify({ store: "epic", id: "e2", state: "downloading", percent: 42 }))
        tryVerify(() => !!Lib.LibraryData.installs["epic/e2"])
        tryVerify(() => { const t = tile(win.contentItem, "Beta Game"); return t && t.stateText === "42%" })
        compare(tile(win.contentItem, "Beta Game").tone, "becoming")
        nativeBridge.daemonEvent("install.progress", JSON.stringify({ store: "epic", id: "e2", state: "done", percent: 100 }))
        tryVerify(() => !Lib.LibraryData.installs["epic/e2"])
        win.close()
    }

    function test_runningEvent() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        nativeBridge.daemonEvent("game.state", JSON.stringify({ store: "epic", id: "e1", state: "running", pid: 99 }))
        tryVerify(() => !!Lib.LibraryData.running["epic/e1"])
        tryVerify(() => { const t = tile(win.contentItem, "Alpha Game"); return t && t.stateText === "Running" })
        compare(tile(win.contentItem, "Alpha Game").tone, "alive")
        nativeBridge.daemonEvent("game.state", JSON.stringify({ store: "epic", id: "e1", state: "stopped" }))
        tryVerify(() => !Lib.LibraryData.running["epic/e1"])
        win.close()
    }

    function test_addGameOpensRoute() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        const add = findButton(win.contentItem, "Add game")
        verify(add)
        add.clicked()
        tryVerify(() => {
            const dlg = findChild(win, "addGameDialog")
            return !!dlg && dlg.visible
        })
        win.close()
    }

    function test_listSelectionSurvivesSort() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        findChild(win.contentItem, "libraryViewMode").activated(1)
        const rows = findChild(win.contentItem, "gameRows")
        verify(rows)
        const v = view(win)
        compare(v.filtered.map(g => g.title).join(","), "Alpha Game,Beta Game,Delta Game,Gamma Game")
        tryCompare(v, "listSettling", false)
        // a key move writes currentIndex inside RowList, as Down does
        rows.select(2)
        tryCompare(rows, "currentIndex", 2)
        compare(Lib.LibraryData.key(v.selectedGame.store, v.selectedGame.id), "steam/s1")
        v.sort = "store"
        tryCompare(v, "selectedIndex", 3)
        // the highlighted row must stay the one the inspector shows
        tryCompare(rows, "currentIndex", 3)
        compare(Lib.LibraryData.key(v.selectedGame.store, v.selectedGame.id), "steam/s1")
        win.close()
    }

    function test_filterChipHighlightFollowsTheFilter() {
        // no Favorites or Updates chip yet, so one appearing shifts the indexes
        nativeBridge.games = sampleGames.map(g => Object.assign({}, g, {favorite: false, update_available: false}))
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        const chips = findChild(win.contentItem, "libraryFilters")
        verify(chips)
        const gogChip = findNamed(chips, "GOG")
        verify(gogChip, "no GOG chip")
        gogChip.clicked()
        compare(v.filter, "gog")
        // the empty state resets the filter from outside the chips
        findChild(win.contentItem, "librarySearch").text = "nothingmatches"
        findButton(win.contentItem, "Show all titles").clicked()
        compare(v.filter, "all")
        tryCompare(chips, "currentIndex", 0)
        // a Favorites chip appearing shifts the indexes under an active store filter
        const again = findNamed(chips, "GOG")
        again.clicked()
        const gogAt = v.filterIndex
        nativeBridge.games = nativeBridge.games.concat([
            { store: "local", id: "l1", title: "Zeta Game", installed: true, favorite: true }])
        nativeBridge.daemonEvent("library.changed", JSON.stringify({store: "local", added: ["l1"]}))
        tryCompare(Lib.LibraryData.games, "length", 5)
        verify(v.filterIndex > gogAt, "the Favorites chip did not shift the indexes")
        tryCompare(chips, "currentIndex", v.filterIndex)
        win.close()
    }

    function test_hubcapStoreLabelAndFilter() {
        nativeBridge.games = sampleGames.concat([
            { store: "hubcap", id: "460760", title: "Hubcap Game", installed: true }])
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        compare(Lib.LibraryData.storeLabel("hubcap"), "Hubcap+ SteaMoon")
        const chips = findChild(win.contentItem, "libraryFilters")
        const chip = findNamed(chips, "Hubcap+ SteaMoon")
        verify(chip, "no Hubcap+ SteaMoon chip")
        chip.clicked()
        compare(v.filter, "hubcap")
        compare(v.filtered.map(g => g.title).join(","), "Hubcap Game")
        win.close()
    }

    function test_percentlessInstallTileSweeps() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        nativeBridge.daemonEvent("install.progress", JSON.stringify({ store: "epic", id: "e2", state: "downloading", percent: null }))
        tryVerify(() => { const t = tile(win.contentItem, "Beta Game"); return t && t.stateText === "Installing" })
        let bar = null
        each(tile(win.contentItem, "Beta Game"), item => { if (!bar && item.indeterminate !== undefined) bar = item })
        verify(bar, "no progress blade on the tile")
        verify(bar.indeterminate)
        verify(bar.active, "the tile sweep never runs without active")
        win.close()
    }

    function test_tileBladeProgressLazyLoader() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const idleTile = tile(win.contentItem, "Alpha Game")
        verify(idleTile)
        let idleBar = null
        each(idleTile, item => { if (!idleBar && item.indeterminate !== undefined) idleBar = item })
        verify(!idleBar, "idle tile should not allocate BladeProgress")
        nativeBridge.daemonEvent("install.progress", JSON.stringify({ store: "epic", id: "e1", state: "downloading", percent: 25 }))
        tryVerify(() => {
            let activeBar = null
            each(idleTile, item => { if (!activeBar && item.indeterminate !== undefined) activeBar = item })
            return !!activeBar && Math.abs(activeBar.value - 0.25) < 0.01
        })
        win.close()
    }

    function test_artworkCoversBatchingAndUpdatedEvent() {
        Frame.Hikari.daemonState = "live"
        nativeBridge.games = [
            { store: "epic", id: "ep1", title: "Epic Portrait", installed: true,
              artwork: { cover: "https://cdn.epic.test/wide.jpg", square: "https://cdn.epic.test/tall.jpg" } },
            { store: "epic", id: "ep2", title: "Epic Pending", installed: true,
              artwork: { cover: "https://cdn.epic.test/wide2.jpg", square: "https://cdn.epic.test/tall2.jpg" } }
        ]
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        tryVerify(() => nativeBridge.countOf("artwork.covers") >= 1)
        const req = JSON.parse(nativeBridge.calls.filter(c => c[0] === "artwork.covers")[0][1])
        verify(req.games && req.games.length === 2, "both visible epic tiles should be batched")
        // Portrait cover variant prefers remote.square over remote.cover.
        const ep1Req = req.games.find(g => g.id === "ep1")
        verify(ep1Req)
        compare(ep1Req.url, "https://cdn.epic.test/tall.jpg")

        // artwork.updated merges into resolvedCovers without reloading library.list
        const listBefore = nativeBridge.countOf("library.list")
        nativeBridge.daemonEvent("artwork.updated", JSON.stringify({
            covers: { "epic/ep1": "/tmp/epic-ep1-thumb.jpg" }
        }))
        tryVerify(() => Lib.LibraryData.resolvedCovers["epic/ep1"] === "/tmp/epic-ep1-thumb.jpg")
        compare(nativeBridge.countOf("library.list"), listBefore, "artwork.updated must not reload library.list")

        // Verify fixed bucketed decode sizes on GameArt (cover=360x480, banner=640x360, thumb=128x128)
        const t = tile(win.contentItem, "Epic Portrait")
        verify(t)
        let img = null
        each(t, item => { if (!img && item.sourceSize !== undefined && item.fillMode !== undefined) img = item })
        verify(img, "GameArt Image not found")
        compare(img.sourceSize.width, 360)
        compare(img.sourceSize.height, 480)
        win.close()
    }

    function test_libraryLoadCoalescingAndDebouncedChanged() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        const before = nativeBridge.countOf("library.list")
        // Burst of 5 library.changed events coalesces into leading + at most 1 trailing reload
        for (let i = 0; i < 5; i++) {
            nativeBridge.daemonEvent("library.changed", JSON.stringify({ store: "epic" }))
        }
        compare(nativeBridge.countOf("library.list"), before + 1, "leading event fires immediately")
        tryVerify(() => nativeBridge.countOf("library.list") === before + 2, 1000)
        wait(200)
        compare(nativeBridge.countOf("library.list"), before + 2, "burst should coalesce into 1 trailing reload")
        win.close()
    }

    function test_narrowListVirtualized() {
        const many = []
        for (let i = 0; i < 120; i++) {
            many.push({ store: "epic", id: "m" + i, title: "Game " + String(i).padStart(3, "0"), installed: true })
        }
        nativeBridge.games = many
        const win = createTemporaryObject(app, testCase)
        win.width = 700
        win.navigate("library")
        tryCompare(Lib.LibraryData, "loaded", true)
        findChild(win.contentItem, "libraryViewMode").activated(1)
        const v = view(win)
        tryVerify(() => v.flickable && v.flickable.reuseItems === true)
        compare(v.flickable.cacheBuffer, 240)
        let rowCount = 0
        each(v.flickable, item => { if (item.objectName === "gameRow") rowCount++ })
        verify(rowCount > 0 && rowCount < 40, "narrow list must virtualize instead of creating all 120 rows, got " + rowCount)
        win.close()
    }
}