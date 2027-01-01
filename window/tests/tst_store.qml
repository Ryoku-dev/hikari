import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Store page: opens on All, scope chips, updates, empty state, and the merged
// External Sources / HubcapDB tabs (paged, daemon search, cover events, direct
// hubcap installs).
TestCase {
    id: testCase
    name: "StorePage"
    when: windowShown
    property string initialPage: "store"
    property string initialLink: ""

    readonly property var sampleGames: [
        { store: "epic", id: "e1", title: "Alpha Game", installed: true },
        { store: "epic", id: "e2", title: "Beta Game", installed: false },
        { store: "gog", id: "g1", title: "Gamma Game", installed: true },
        { store: "steam", id: "s1", title: "Delta Game", installed: false, update_available: true }
    ]
    readonly property var externalGames: [
        { store: "sources", id: "shared-quest", title: "Shared Quest", platform: "Windows", runner: "none", source: "sources" },
        { store: "sources", id: "alpha-only", title: "Alpha Only", platform: "Windows", runner: "none", source: "sources" },
        { store: "sources", id: "beta-only", title: "Beta Only", platform: "Windows", runner: "none", source: "sources" }
    ]
    readonly property var hubcapGames: [
        { game_id: "1091500", game_name: "Cyberpunk 2077", header_image: "https://cdn.test/1091500.jpg",
          cover: "/tmp/1091500.jpg", manifest_available: true, app_type: "game", manifest_size: 1048576 },
        { game_id: "460760", game_name: "Hubcap Quest", header_image: "https://cdn.test/460760.jpg",
          cover: "", manifest_available: true, app_type: "game", manifest_size: 2048 }
    ]

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var games: []
        property var calls: []
        property var sources: []
        property var sourceCatalog: ({})
        property int sourceTotalOverride: -1
        property var catalogCalls: []
        property var coverMap: ({})
        property var coverCalls: []
        property bool failCatalog: false
        property bool hubcapConfigured: false
        property var hubcapCatalog: []
        property int hubcapTotalOverride: -1
        property var hubcapSearchCalls: []
        property var hubcapInstalled: []
        property bool failHubcapSearch: false
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "daemon.status") {
                response(id, JSON.stringify({ version: "0.9.4", stores: [], engines: {}, hubcap_enabled: hubcapConfigured }), "")
                return
            }
            if (method === "library.list") { response(id, JSON.stringify({ games: games.concat(hubcapInstalled) }), ""); return }
            if (method === "game.running") { response(id, JSON.stringify({ games: [] }), ""); return }
            if (method === "hubcap.status") {
                response(id, JSON.stringify({configured: hubcapConfigured, installed: hubcapInstalled.length,
                    steam_root: "/tmp/Steam", sls_dir: "/tmp/SLSsteam",
                    secret: {name: "hubcapdb", set: hubcapConfigured, backend: "keyring"},
                    slsteam: {installed: true, version: "3.45", steam_found: true, update_available: false}}), "")
                return
            }
            if (method === "hubcap.search") {
                const p = JSON.parse(params || "{}")
                hubcapSearchCalls = hubcapSearchCalls.concat([p])
                if (failHubcapSearch) { response(id, "", "hubcap unavailable"); return }
                let pool = hubcapCatalog.slice()
                if (p.query) {
                    const q = String(p.query).toLowerCase()
                    pool = pool.filter(g => String(g.game_name || "").toLowerCase().indexOf(q) >= 0
                        || String(g.game_id) === String(p.query))
                }
                const offset = p.offset || 0
                const limit = p.limit || 30
                const page = pool.slice(offset, offset + limit).map(g => Object.assign({}, g, {
                    installed: !!g.installed || hubcapInstalled.some(x => String(x.id) === String(g.game_id))
                }))
                const total = hubcapTotalOverride >= 0 ? hubcapTotalOverride : pool.length
                response(id, JSON.stringify({games: page, total: total, offset: offset, limit: limit}), "")
                return
            }
            if (method === "hubcap.install") {
                const p = JSON.parse(params || "{}")
                response(id, JSON.stringify({job: "hubcap-1", app_id: p.app_id, state: "running"}), "")
                return
            }
            if (method === "game.install.cancel") {
                response(id, JSON.stringify({state: "canceled"}), "")
                return
            }
            if (method === "sources.list") { response(id, JSON.stringify({ sources: sources }), ""); return }
            if (method === "sources.catalog") {
                const p = JSON.parse(params || "{}")
                catalogCalls = catalogCalls.concat([p])
                if (failCatalog) { response(id, "", "catalog unavailable"); return }
                let pool = sourceCatalog[p.url || ""] || []
                if (p.query) pool = pool.filter(g => g.title.toLowerCase().indexOf(String(p.query).toLowerCase()) >= 0)
                const offset = p.offset || 0
                const limit = p.limit || 60
                const page = pool.slice(offset, offset + limit)
                const total = sourceTotalOverride >= 0 ? sourceTotalOverride : pool.length
                response(id, JSON.stringify({ games: page, total: total, offset: offset, limit: limit }), "")
                return
            }
            if (method === "sources.covers") {
                const p = JSON.parse(params || "{}")
                coverCalls = coverCalls.concat([p.ids || []])
                const covers = {}
                const pending = []
                for (const gid of (p.ids || [])) {
                    if (Object.prototype.hasOwnProperty.call(coverMap, gid)) covers[gid] = coverMap[gid]
                    else pending.push(gid)
                }
                response(id, JSON.stringify({ covers: covers, pending: pending }), "")
                return
            }
            response(id, "{}", "")
        }
        function copy(text) {}
        function localPath(url) { return String(url).replace("file://", "") }
    }
    Component { id: app; Frame.Main { width: 1100; height: 760 } }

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
        Lib.LibraryData.hubcapCovers = ({})
        nativeBridge.games = sampleGames
        nativeBridge.calls = []
        nativeBridge.sources = [
            { name: "AlphaRip", url: "https://alpha.test/cat.json", game_count: 2 },
            { name: "BetaRip", url: "https://beta.test/cat.json", game_count: 2 }
        ]
        nativeBridge.sourceCatalog = ({ "": externalGames })
        nativeBridge.sourceTotalOverride = -1
        nativeBridge.catalogCalls = []
        nativeBridge.coverMap = ({})
        nativeBridge.coverCalls = []
        nativeBridge.failCatalog = false
        nativeBridge.hubcapConfigured = false
        nativeBridge.hubcapCatalog = []
        nativeBridge.hubcapTotalOverride = -1
        nativeBridge.hubcapSearchCalls = []
        nativeBridge.hubcapInstalled = []
        nativeBridge.failHubcapSearch = false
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
    function findAccessible(root, name) {
        let found = null
        each(root, item => {
            if (!found && (item.accessibleName === name || (item.Accessible && item.Accessible.name === name))) found = item
        })
        return found
    }
    function view(root) { return findChild(root.contentItem, "libraryView") }
    function catalogCalls() { return nativeBridge.catalogCalls }
    function openExternal(win) {
        const v = view(win)
        tryVerify(() => v.sourceTabItems.length === 2)
        const tabs = findChild(win.contentItem, "sourceTabs")
        verify(tabs, "no source tab bar")
        tabs.activated(1)
        compare(v.sourceTab, v.sourceExternal)
        return v
    }
    function openHubcap(win) {
        const v = view(win)
        tryVerify(() => v.hubcapConfigured && v.sourceTabItems.length >= 2)
        const tabs = findChild(win.contentItem, "sourceTabs")
        verify(tabs, "no source tab bar")
        const index = v.sourceTabItems.findIndex(t => t.value === v.sourceHubcap)
        verify(index >= 0, "no HubcapDB tab")
        tabs.activated(index)
        compare(v.sourceTab, v.sourceHubcap)
        return v
    }
    function findTile(root, id) {
        let found = null
        each(root, item => {
            if (!found && item.objectName === "tile" && item.game && String(item.game.id) === String(id)) found = item
        })
        return found
    }
    function findRow(root, id) {
        let found = null
        each(root, item => {
            if (!found && item.objectName === "gameRow" && item.game && String(item.game.id) === String(id)) found = item
        })
        return found
    }

    function test_opensOnAll() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        compare(v.effectiveFilter, "all")
        compare(v.filtered.length, 4)
        // Both tabs are listed, but no source catalogue is fetched yet.
        tryVerify(() => v.sourceTabItems.length === 2)
        compare(v.sourceTabItems.map(t => t.label).join(","), "Store,External Sources")
        compare(nativeBridge.catalogCalls.length, 0)
        compare(nativeBridge.coverCalls.length, 0)
        win.close()
    }

    function test_storeChipsCarryCounts() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        const epic = v.filterItems.find(f => f.value === "epic")
        verify(epic)
        compare(epic.count, 2)
        compare(epic.label, "EPIC")
        const gog = v.filterItems.find(f => f.value === "gog")
        compare(gog.count, 1)
        // local has no games, so it is not offered
        verify(!v.filterItems.some(f => f.value === "local"))
        verify(!v.filterItems.some(f => f.value === "sources"))
        win.close()
    }

    function test_storeScopeFilter() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const filters = findChild(win.contentItem, "libraryFilters")
        verify(filters)
        const v = view(win)
        const idx = v.filterItems.findIndex(f => f.value === "gog")
        filters.activated(idx)
        compare(v.filter, "gog")
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 1)
        win.close()
    }

    function test_updatesScope() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        v.explicitFilter = true
        v.filter = "updates"
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 1)
        win.close()
    }

    function test_externalTabLoadsMergedAndSearchesOnDaemon() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openExternal(win)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 3)
        // External Sources sends no url restriction: every source is merged.
        compare(catalogCalls().length, 1)
        verify(!Object.prototype.hasOwnProperty.call(catalogCalls()[0], "url") || !catalogCalls()[0].url)
        compare(catalogCalls()[0].offset, 0)
        compare(catalogCalls()[0].limit, 60)
        compare(catalogCalls()[0].query, "")
        compare(v.sourceTotal, 3)
        const filters = findChild(win.contentItem, "libraryFilters")
        verify(filters)
        verify(!filters.visible, "store scope chips should hide on External Sources")
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 3)
        verify(findText(win.contentItem, "3 / 3"))
        verify(findText(win.contentItem, "External Sources releases, newest first."))

        // search goes through the daemon and resets to page 1
        const search = findChild(win.contentItem, "librarySearch")
        verify(search)
        search.text = "shared"
        tryVerify(() => catalogCalls().length >= 2 && catalogCalls()[catalogCalls().length - 1].query === "shared")
        const last = catalogCalls()[catalogCalls().length - 1]
        verify(!last.url)
        compare(last.offset, 0)
        tryVerify(() => v.sourceGames.length === 1)
        compare(v.sourceGames[0].title, "Shared Quest")
        tryCompare(grid, "count", 1)

        // Back to Store: scope chips return and no source fetch is needed.
        const callsBefore = catalogCalls().length
        const tabs = findChild(win.contentItem, "sourceTabs")
        tabs.activated(0)
        compare(v.sourceTab, "")
        tryVerify(() => filters.visible)
        search.text = ""
        tryCompare(grid, "count", 4)
        compare(catalogCalls().length, callsBefore)
        win.close()
    }

    function test_externalPagerNumbersAndPages() {
        const many = []
        for (let i = 0; i < 150; i++) {
            many.push({ store: "sources", id: "g" + i, title: "Game " + String(i).padStart(3, "0"),
                        platform: "Windows", runner: "none", source: "sources" })
        }
        nativeBridge.sourceCatalog = ({ "": many })
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openExternal(win)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 60)
        compare(catalogCalls().length, 1)
        compare(catalogCalls()[0].offset, 0)
        compare(v.sourceTotal, 150)
        compare(v.sourcePageCount, 3)
        compare(v.sourcePage, 1)
        compare(v.sourcePageItems.map(i => i.label).join(","), "1,2,3")
        const pager = findChild(win.contentItem, "sourcePager")
        verify(pager && pager.visible)
        verify(findAccessible(win.contentItem, "Page 1, current"))
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 60)
        tryVerify(() => grid.contentHeight > grid.height)

        // Infinite scroll is gone: scrolling to the bottom does not fetch.
        grid.contentY = grid.contentHeight - grid.height
        wait(60)
        compare(catalogCalls().length, 1)

        // Clicking page 2 fetches offset 60 and scrolls back to the top.
        grid.contentY = 200
        findAccessible(win.contentItem, "Go to page 2").clicked()
        tryVerify(() => catalogCalls().length === 2)
        compare(catalogCalls()[1].offset, 60)
        compare(catalogCalls()[1].limit, 60)
        tryVerify(() => v.sourcePage === 2 && !v.sourceLoading && v.sourceGames.length === 60)
        compare(v.sourceGames[0].title, "Game 060")
        tryVerify(() => grid.contentY === 0)
        verify(findAccessible(win.contentItem, "Page 2, current"))

        // Next and last controls step through pages 2 -> 3.
        const next = findChild(win.contentItem, "sourceNext")
        verify(next && next.enabled)
        next.clicked()
        tryVerify(() => catalogCalls().length === 3)
        compare(catalogCalls()[2].offset, 120)
        tryVerify(() => v.sourcePage === 3 && !v.sourceLoading && v.sourceGames.length === 30)
        compare(v.sourceTotal, 150)
        verify(!findChild(win.contentItem, "sourceNext").enabled)
        verify(!findChild(win.contentItem, "sourceLast").enabled)

        // Previous walks back; last jumps to the final page.
        findChild(win.contentItem, "sourcePrev").clicked()
        tryVerify(() => catalogCalls().length === 4 && v.sourcePage === 2 && v.sourceLoaded && !v.sourceLoading)
        compare(catalogCalls()[3].offset, 60)
        findChild(win.contentItem, "sourceLast").clicked()
        tryVerify(() => catalogCalls().length === 5 && v.sourcePage === 3 && !v.sourceLoading)
        compare(catalogCalls()[4].offset, 120)
        win.close()
    }

    function test_externalPagerEllipsesAndThousands() {
        const many = []
        for (let i = 0; i < 60; i++) {
            many.push({ store: "sources", id: "h" + i, title: "Huge " + String(i).padStart(3, "0"),
                        platform: "Windows", runner: "none", source: "sources" })
        }
        nativeBridge.sourceCatalog = ({ "": many })
        nativeBridge.sourceTotalOverride = 452340
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openExternal(win)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 60)
        compare(v.sourcePageCount, 7539)
        compare(v.sourcePageItems.map(i => i.label).join(","), "1,2,3,4,5,...,7,539")
        verify(findText(win.contentItem, "7,539"))
        verify(findText(win.contentItem, "…"))
        verify(findChild(win.contentItem, "sourceLast").enabled)
        // Jump to a middle page: numbers around it plus the first and last.
        v.goToSourcePage(6000)
        tryVerify(() => v.sourcePage === 6000 && !v.sourceLoading)
        compare(v.sourcePageItems.map(i => i.label).join(","), "1,...,5,999,6,000,6,001,...,7,539")
        win.close()
    }

    function test_externalCoversPrefetchAndPatchTiles() {
        nativeBridge.coverMap = ({ "beta-only": "/tmp/beta.jpg" })
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openExternal(win)
        compare(nativeBridge.coverCalls.length, 0, "no cover lookups before source pages load")
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 3)
        // The whole loaded page is prefetched in one batch.
        tryVerify(() => nativeBridge.coverCalls.length >= 1)
        const asked = nativeBridge.coverCalls[0]
        verify(asked.indexOf("shared-quest") >= 0)
        verify(asked.indexOf("alpha-only") >= 0)
        verify(asked.indexOf("beta-only") >= 0)
        // The cached path from the response is available without an event.
        tryVerify(() => Lib.LibraryData.coverFor({ store: "sources", id: "beta-only" }) === "/tmp/beta.jpg")
        // A background resolution patches the pending tile.
        nativeBridge.daemonEvent("sources.cover", JSON.stringify({ id: "shared-quest", path: "/tmp/shared.jpg" }))
        tryVerify(() => Lib.LibraryData.coverFor({ store: "sources", id: "shared-quest" }) === "/tmp/shared.jpg")

        // A transient failure event drops the pending marker without storing
        // an empty path, so the game can be looked up again.
        nativeBridge.daemonEvent("sources.cover", JSON.stringify({ id: "alpha-only", path: "", retry: true }))
        tryVerify(() => !Lib.LibraryData.coverPending["sources/alpha-only"])
        compare(Lib.LibraryData.covers["sources/alpha-only"], undefined)
        const before = nativeBridge.coverCalls.length
        Lib.LibraryData.ensureCover({ store: "sources", id: "alpha-only" })
        Lib.LibraryData.flushCovers()
        tryVerify(() => nativeBridge.coverCalls.length === before + 1)
        verify(nativeBridge.coverCalls[nativeBridge.coverCalls.length - 1].indexOf("alpha-only") >= 0)

        // A definitive no-match event is remembered and not re-queued.
        nativeBridge.daemonEvent("sources.cover", JSON.stringify({ id: "alpha-only", path: "" }))
        tryVerify(() => Lib.LibraryData.covers["sources/alpha-only"] === "")
        const settled = nativeBridge.coverCalls.length
        Lib.LibraryData.ensureCover({ store: "sources", id: "alpha-only" })
        Lib.LibraryData.flushCovers()
        compare(nativeBridge.coverCalls.length, settled)
        win.close()
    }

    function test_externalErrorOffersRetry() {
        nativeBridge.failCatalog = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openExternal(win)
        tryVerify(() => v.sourceError !== "" && v.sourceLoaded)
        verify(findText(win.contentItem, "The source could not be read"))
        const retry = findButton(win.contentItem, "Retry")
        verify(retry)
        nativeBridge.failCatalog = false
        retry.clicked()
        tryVerify(() => v.sourceError === "" && v.sourceGames.length === 3)
        win.close()
    }

    function test_emptyCatalogue() {
        nativeBridge.games = []
        nativeBridge.sources = []
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        wait(30)
        compare(v.sourceTabItems.length, 0)
        verify(findText(win.contentItem, "Catalogue empty"))
        verify(findButton(win.contentItem, "Open Accounts"))
        win.close()
    }

    function test_hubcapCatalogueTabAndMapping() {
        nativeBridge.hubcapConfigured = true
        nativeBridge.hubcapCatalog = hubcapGames
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        tryVerify(() => v.sourceTabItems.length === 3)
        compare(v.sourceTabItems.map(t => t.label).join(","), "Store,HubcapDB,External Sources")
        compare(nativeBridge.catalogCalls.length, 0)
        openHubcap(win)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 2)
        compare(nativeBridge.catalogCalls.length, 0, "the hubcap tab must not fetch external sources")
        compare(nativeBridge.hubcapSearchCalls.length, 1)
        compare(nativeBridge.hubcapSearchCalls[0].sort_by, "popular")
        compare(nativeBridge.hubcapSearchCalls[0].offset, 0)
        compare(nativeBridge.hubcapSearchCalls[0].limit, 30)
        compare(nativeBridge.hubcapSearchCalls[0].query, "")
        compare(v.sourceTotal, 2)
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 2)
        const g = v.sourceGames.find(x => x.id === "1091500")
        verify(g, "missing mapped hubcap game")
        compare(g.store, "hubcap")
        compare(g.title, "Cyberpunk 2077")
        compare(g.installed, false)
        compare(g.manifest_size, 1048576)
        compare(Lib.LibraryData.storeLabel(g.store), "Hubcap+ SteaMoon")
        compare(Lib.LibraryData.hubcapCoverFor(g), "/tmp/1091500.jpg")
        compare(Lib.LibraryData.stateText(g, null, null), "Install")
        verify(findText(win.contentItem, "HubcapDB titles, most popular first."))
        verify(findText(win.contentItem, "2 / 2"))
        const filters = findChild(win.contentItem, "libraryFilters")
        verify(filters)
        verify(!filters.visible, "store scope chips should hide on HubcapDB")

        nativeBridge.daemonEvent("hubcap.cover", JSON.stringify({id: "460760", cover: "/tmp/460760.jpg"}))
        tryVerify(() => Lib.LibraryData.hubcapCoverFor({store: "hubcap", id: "460760"}) === "/tmp/460760.jpg")
        win.close()
    }

    function test_hubcapCataloguePaginatesAndSearches() {
        const many = []
        for (let i = 0; i < 65; i++) {
            many.push({
                game_id: String(1000 + i),
                game_name: "Hubcap Game " + String(i).padStart(3, "0"),
                header_image: "https://cdn.test/" + i + ".jpg", cover: "",
                manifest_available: true, app_type: "game", manifest_size: 4096
            })
        }
        nativeBridge.hubcapConfigured = true
        nativeBridge.hubcapCatalog = many
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openHubcap(win)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 30)
        compare(v.sourceTotal, 65)
        compare(v.sourcePageCount, 3)
        compare(v.sourcePage, 1)
        compare(v.sourcePageItems.map(i => i.label).join(","), "1,2,3")
        const pager = findChild(win.contentItem, "sourcePager")
        verify(pager && pager.visible)
        verify(findAccessible(win.contentItem, "Page 1, current"))
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 30)

        findAccessible(win.contentItem, "Go to page 2").clicked()
        tryVerify(() => nativeBridge.hubcapSearchCalls.length === 2)
        compare(nativeBridge.hubcapSearchCalls[1].offset, 30)
        compare(nativeBridge.hubcapSearchCalls[1].limit, 30)
        tryVerify(() => v.sourcePage === 2 && !v.sourceLoading && v.sourceGames.length === 30)
        compare(v.sourceGames[0].title, "Hubcap Game 030")
        verify(findAccessible(win.contentItem, "Page 2, current"))

        findChild(win.contentItem, "sourceNext").clicked()
        tryVerify(() => nativeBridge.hubcapSearchCalls.length === 3 && v.sourcePage === 3 && !v.sourceLoading)
        compare(nativeBridge.hubcapSearchCalls[2].offset, 60)
        tryVerify(() => v.sourceGames.length === 5)
        verify(!findChild(win.contentItem, "sourceNext").enabled)
        verify(!findChild(win.contentItem, "sourceLast").enabled)

        // search goes through the daemon and resets to page 1
        const search = findChild(win.contentItem, "librarySearch")
        search.text = "Hubcap Game 061"
        tryVerify(() => nativeBridge.hubcapSearchCalls.length === 4)
        const last = nativeBridge.hubcapSearchCalls[3]
        compare(last.query, "Hubcap Game 061")
        compare(last.offset, 0)
        compare(last.limit, 30)
        tryVerify(() => v.sourcePage === 1 && !v.sourceLoading && v.sourceGames.length === 1)
        compare(v.sourceGames[0].title, "Hubcap Game 061")
        win.close()
    }

    function test_hubcapCatalogueInstallsFromTileAndInspector() {
        nativeBridge.hubcapConfigured = true
        nativeBridge.hubcapCatalog = hubcapGames
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openHubcap(win)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 2)
        const game = v.sourceGames.find(x => x.id === "1091500")
        const tile = findTile(win.contentItem, "1091500")
        verify(tile, "no hubcap tile")
        compare(tile.stateText, "Install")

        // uninstalled hubcap tile installs on click
        tile.clicked()
        tryVerify(() => nativeBridge.calls.filter(c => c[0] === "hubcap.install").length === 1)
        const first = JSON.parse(nativeBridge.calls.filter(c => c[0] === "hubcap.install")[0][1])
        compare(first.app_id, "1091500")
        compare(first.name, "Cyberpunk 2077")
        compare(first.header_image, "https://cdn.test/1091500.jpg")
        compare(first.manifest_size, 1048576)
        tryVerify(() => !!Lib.LibraryData.installs["hubcap/1091500"])
        tryVerify(() => findTile(win.contentItem, "1091500").stateText === "Installing")

        nativeBridge.daemonEvent("hubcap.progress", JSON.stringify({
            app_id: "1091500", game_id: "1091500", title: "Cyberpunk 2077",
            state: "running", phase: "download", percent: 42.4
        }))
        tryVerify(() => findTile(win.contentItem, "1091500").stateText === "42%")
        compare(findTile(win.contentItem, "1091500").tone, "becoming")

        // list view: row + inspector cancel/retry without opening a game page
        findChild(win.contentItem, "libraryViewMode").activated(1)
        const row = findRow(win.contentItem, "1091500")
        verify(row, "no hubcap row")
        compare(row.actionText, "Cancel")
        const primary = findChild(win.contentItem, "inspectorPrimary")
        verify(primary)
        compare(primary.text, "Cancel")
        const openBtn = findButton(win.contentItem, "Open game page")
        verify(openBtn && !openBtn.visible, "uninstalled hubcap should not offer Open game page")
        primary.clicked()
        tryVerify(() => nativeBridge.calls.filter(c => c[0] === "game.install.cancel").length === 1)
        const cancel = JSON.parse(nativeBridge.calls.filter(c => c[0] === "game.install.cancel")[0][1])
        compare(cancel.store, "hubcap")
        compare(cancel.id, "1091500")
        nativeBridge.daemonEvent("hubcap.progress", JSON.stringify({app_id: "1091500", state: "canceled"}))
        tryVerify(() => !Lib.LibraryData.installs["hubcap/1091500"])
        tryVerify(() => primary.text === "Install")
        compare(row.actionText, "Install")

        // row action restarts; a daemon error flips the primary to Retry
        row.actionTriggered()
        tryVerify(() => nativeBridge.calls.filter(c => c[0] === "hubcap.install").length === 2)
        nativeBridge.daemonEvent("hubcap.progress", JSON.stringify({
            app_id: "1091500", title: "Cyberpunk 2077", state: "error", message: "Steam timed out"
        }))
        tryVerify(() => primary.text === "Retry")
        tryVerify(() => Lib.LibraryData.installs["hubcap/1091500"].state === "failed")
        compare(row.claim, "Failed")
        primary.clicked()
        tryVerify(() => nativeBridge.calls.filter(c => c[0] === "hubcap.install").length === 3)

        // done install reloads the catalogue; row is a normal installed title now
        nativeBridge.daemonEvent("hubcap.progress", JSON.stringify({
            app_id: "1091500", title: "Cyberpunk 2077", state: "done", percent: 100
        }))
        tryVerify(() => !Lib.LibraryData.installs["hubcap/1091500"])
        const before = nativeBridge.hubcapSearchCalls.length
        nativeBridge.hubcapInstalled = [
            {store: "hubcap", id: "1091500", title: "Cyberpunk 2077", installed: true, runner: "steam"}
        ]
        nativeBridge.daemonEvent("library.changed", JSON.stringify({store: "hubcap", updated: ["1091500"]}))
        tryVerify(() => nativeBridge.hubcapSearchCalls.length > before)
        tryVerify(() => v.sourceGames.find(x => x.id === "1091500").installed === true)
        tryVerify(() => {
            const fresh = findRow(win.contentItem, "1091500")
            return !!fresh && fresh.actionText === "Open"
        })
        verify(findButton(win.contentItem, "Play"), "installed hubcap title should offer Play")
        const openAfter = findButton(win.contentItem, "Open game page")
        verify(openAfter && openAfter.visible, "installed hubcap title should open its game page")
        win.close()
    }

    function test_hubcapCatalogueErrorRetries() {
        nativeBridge.hubcapConfigured = true
        nativeBridge.hubcapCatalog = hubcapGames
        nativeBridge.failHubcapSearch = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openHubcap(win)
        tryVerify(() => v.sourceError !== "" && v.sourceLoaded)
        verify(findText(win.contentItem, "The source could not be read"))
        const retry = findButton(win.contentItem, "Retry")
        verify(retry)
        nativeBridge.failHubcapSearch = false
        retry.clicked()
        tryVerify(() => v.sourceError === "" && v.sourceGames.length === 2)
        win.close()
    }

    function test_hubcapTabHiddenWhileStatusIsNull() {
        nativeBridge.hubcapConfigured = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        tryCompare(v, "hubcapConfigured", true)
        // Simulate status not yet arrived (null): HubcapDB tab must stay hidden.
        Frame.Hikari.status = null
        verify(!v.sourceTabItems.some(t => t.value === v.sourceHubcap),
            "HubcapDB tab must not appear while Hikari.status is null")
        // Explicitly enabled in status: tab appears.
        Frame.Hikari.status = {hubcap_enabled: true}
        verify(v.sourceTabItems.some(t => t.value === v.sourceHubcap),
            "HubcapDB tab must appear when Hikari.status.hubcap_enabled is true")
        // Explicitly disabled in status: tab hides again.
        Frame.Hikari.status = {hubcap_enabled: false}
        verify(!v.sourceTabItems.some(t => t.value === v.sourceHubcap),
            "HubcapDB tab must hide when Hikari.status.hubcap_enabled is false")
        win.close()
    }

    function test_hubcapTabResetsWhenDisabled() {
        nativeBridge.hubcapConfigured = true
        nativeBridge.hubcapCatalog = hubcapGames
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openHubcap(win)
        compare(v.sourceTab, v.sourceHubcap)
        Frame.Hikari.status = {hubcap_enabled: false}
        tryCompare(v, "sourceTab", "")
        win.close()
    }

    function test_remoteSearchIsDebounced() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = openExternal(win)
        tryVerify(() => v.sourceLoaded)
        const before = catalogCalls().length
        const search = findChild(win.contentItem, "librarySearch")
        search.text = "s"
        search.text = "sh"
        search.text = "sha"
        search.text = "shar"
        search.text = "shared"
        compare(catalogCalls().length, before, "typing should debounce remote search RPCs")
        tryVerify(() => catalogCalls().length === before + 1, 1500)
        compare(catalogCalls()[catalogCalls().length - 1].query, "shared")
        win.close()
    }
}
