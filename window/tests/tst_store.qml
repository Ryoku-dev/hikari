import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Store specifics: it opens on All, the per-store scope chips carry counts,
// the updates scope, the empty catalogue state, and the external-source tabs
// that load one page at a time, search on the daemon, and resolve covers
// lazily for visible tiles.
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
    readonly property var alphaGames: [
        { store: "sources", id: "shared-quest", title: "Shared Quest", platform: "Windows", runner: "none", source: "sources" },
        { store: "sources", id: "alpha-only", title: "Alpha Only", platform: "Windows", runner: "none", source: "sources" }
    ]
    readonly property var betaGames: [
        { store: "sources", id: "shared-quest", title: "Shared Quest", platform: "Windows", runner: "none", source: "sources" },
        { store: "sources", id: "beta-only", title: "Beta Only", platform: "Windows", runner: "none", source: "sources" }
    ]

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var games: []
        property var calls: []
        property var sources: []
        property var sourceCatalog: ({})
        property var catalogCalls: []
        property var coverMap: ({})
        property var coverCalls: []
        property bool failCatalog: false
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "daemon.status") { response(id, JSON.stringify({ version: "0.9.4", stores: [], engines: {} }), ""); return }
            if (method === "library.list") { response(id, JSON.stringify({ games: games }), ""); return }
            if (method === "game.running") { response(id, JSON.stringify({ games: [] }), ""); return }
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
                response(id, JSON.stringify({ games: page, total: pool.length, offset: offset, limit: limit }), "")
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
        nativeBridge.games = sampleGames
        nativeBridge.calls = []
        nativeBridge.sources = [
            { name: "AlphaRip", url: "https://alpha.test/cat.json", game_count: 2 },
            { name: "BetaRip", url: "https://beta.test/cat.json", game_count: 2 }
        ]
        nativeBridge.sourceCatalog = ({
            "https://alpha.test/cat.json": alphaGames,
            "https://beta.test/cat.json": betaGames,
            "": [
                alphaGames[0],
                alphaGames[1],
                betaGames[1]
            ]
        })
        nativeBridge.catalogCalls = []
        nativeBridge.coverMap = ({})
        nativeBridge.coverCalls = []
        nativeBridge.failCatalog = false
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
    function view(root) { return findChild(root.contentItem, "libraryView") }
    function catalogCalls() { return nativeBridge.catalogCalls }

    function test_opensOnAll() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        compare(v.effectiveFilter, "all")
        compare(v.filtered.length, 4)
        // Source tabs are listed, but no source catalogue is fetched yet.
        tryCompare(v.sourceList, "length", 2)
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

    function test_sourceTabsLoadLazilyAndSearchOnDaemon() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        tryVerify(() => v.sourceTabItems.length === 4)
        const tabs = findChild(win.contentItem, "sourceTabs")
        verify(tabs, "no source tab bar")
        compare(v.sourceTabItems.map(t => t.label).join(","), "Store,All sources,AlphaRip,BetaRip")
        compare(catalogCalls().length, 0, "opening Store must not load source catalogues")

        // Choosing a source tab fetches only that source's first page.
        tabs.activated(2)
        compare(v.sourceTab, "https://alpha.test/cat.json")
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 2)
        compare(catalogCalls().length, 1)
        compare(catalogCalls()[0].url, "https://alpha.test/cat.json")
        compare(catalogCalls()[0].offset, 0)
        compare(catalogCalls()[0].limit, 60)
        compare(catalogCalls()[0].query, "")
        compare(v.sourceTotal, 2)
        const filters = findChild(win.contentItem, "libraryFilters")
        verify(filters)
        verify(!filters.visible, "store scope chips should hide on a source tab")
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 2)
        verify(findText(win.contentItem, "2 / 2"))
        verify(findText(win.contentItem, "AlphaRip releases, newest first."))

        // All sources sends no url restriction.
        tabs.activated(1)
        compare(v.sourceTab, v.sourceAll)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 3)
        compare(catalogCalls().length, 2)
        verify(!Object.prototype.hasOwnProperty.call(catalogCalls()[1], "url") || !catalogCalls()[1].url)
        tryCompare(grid, "count", 3)

        // Searching a source is a daemon-side query that resets to page one.
        tabs.activated(2)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 2)
        const search = findChild(win.contentItem, "librarySearch")
        verify(search)
        search.text = "shared"
        tryVerify(() => catalogCalls().length >= 4 && catalogCalls()[catalogCalls().length - 1].query === "shared")
        const last = catalogCalls()[catalogCalls().length - 1]
        compare(last.url, "https://alpha.test/cat.json")
        compare(last.offset, 0)
        tryVerify(() => v.sourceGames.length === 1)
        compare(v.sourceGames[0].title, "Shared Quest")
        tryCompare(grid, "count", 1)

        // Back to the regular Store tab: scope chips return, no fetch needed.
        const callsBefore = catalogCalls().length
        tabs.activated(0)
        compare(v.sourceTab, "")
        tryVerify(() => filters.visible)
        search.text = ""
        tryCompare(grid, "count", 4)
        compare(catalogCalls().length, callsBefore)
        win.close()
    }

    function test_sourcePaginationLoadsMoreNearBottom() {
        const many = []
        for (let i = 0; i < 75; i++) {
            many.push({ store: "sources", id: "g" + i, title: "Game " + String(i).padStart(3, "0"),
                        platform: "Windows", runner: "none", source: "sources" })
        }
        nativeBridge.sourceCatalog = ({ "https://alpha.test/cat.json": many })
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        tryVerify(() => v.sourceTabItems.length === 4)
        const tabs = findChild(win.contentItem, "sourceTabs")
        tabs.activated(2)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 60)
        compare(catalogCalls().length, 1)
        compare(catalogCalls()[0].offset, 0)
        compare(v.sourceTotal, 75)
        compare(v.sourceDone, false)
        const grid = findChild(win.contentItem, "gameGrid")
        tryCompare(grid, "count", 60)
        tryVerify(() => grid.contentHeight > grid.height)

        // Scrolling near the bottom asks for the next page at offset 60.
        grid.contentY = grid.contentHeight - grid.height
        tryVerify(() => catalogCalls().length === 2)
        compare(catalogCalls()[1].offset, 60)
        compare(catalogCalls()[1].limit, 60)
        tryVerify(() => v.sourceGames.length === 75)
        compare(v.sourceDone, true)
        compare(v.sourceTotal, 75)
        tryCompare(grid, "count", 75)
        verify(findText(win.contentItem, "75 / 75"))

        // Once the last page arrived, further bottom hits do not re-request.
        grid.contentY = grid.contentHeight - grid.height
        wait(60)
        compare(catalogCalls().length, 2)
        win.close()
    }

    function test_sourceCoversLazyAndPatchTiles() {
        nativeBridge.coverMap = ({ "beta-only": "/tmp/beta.jpg" })
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        tryVerify(() => v.sourceTabItems.length === 4)
        const tabs = findChild(win.contentItem, "sourceTabs")
        compare(nativeBridge.coverCalls.length, 0, "no cover lookups before source tiles appear")

        tabs.activated(2)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 2)
        // Realized tiles batch their visible ids into one sources.covers call.
        tryVerify(() => nativeBridge.coverCalls.length === 1)
        const asked = nativeBridge.coverCalls[0]
        verify(asked.indexOf("shared-quest") >= 0)
        verify(asked.indexOf("alpha-only") >= 0)
        // Both were still pending in the response; an event patches the tile.
        tryVerify(() => Lib.LibraryData.coverFor({ store: "sources", id: "shared-quest" }) === "")
        nativeBridge.daemonEvent("sources.cover", JSON.stringify({ id: "shared-quest", path: "/tmp/shared.jpg" }))
        tryVerify(() => Lib.LibraryData.coverFor({ store: "sources", id: "shared-quest" }) === "/tmp/shared.jpg")
        // A no-cover event is remembered as a negative result, not re-queued.
        nativeBridge.daemonEvent("sources.cover", JSON.stringify({ id: "alpha-only", path: "" }))
        tryVerify(() => Lib.LibraryData.covers["sources/alpha-only"] === "")
        const before = nativeBridge.coverCalls.length
        Lib.LibraryData.ensureCover({ store: "sources", id: "alpha-only" })
        Lib.LibraryData.flushCovers()
        compare(nativeBridge.coverCalls.length, before)

        // Switching to Beta uses its cached path from the RPC response directly.
        tabs.activated(3)
        tryVerify(() => v.sourceLoaded && v.sourceGames.length === 2)
        tryVerify(() => Lib.LibraryData.coverFor({ store: "sources", id: "beta-only" }) === "/tmp/beta.jpg")
        win.close()
    }

    function test_sourceErrorOffersRetry() {
        nativeBridge.failCatalog = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        tryVerify(() => v.sourceTabItems.length === 4)
        const tabs = findChild(win.contentItem, "sourceTabs")
        tabs.activated(2)
        tryVerify(() => v.sourceError !== "" && v.sourceLoaded)
        verify(findText(win.contentItem, "The source could not be read"))
        const retry = findButton(win.contentItem, "Retry")
        verify(retry)
        nativeBridge.failCatalog = false
        retry.clicked()
        tryVerify(() => v.sourceError === "" && v.sourceGames.length === 2)
        win.close()
    }

    function test_emptyCatalogue() {
        nativeBridge.games = []
        nativeBridge.sources = []
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        verify(findText(win.contentItem, "Catalogue empty"))
        verify(findButton(win.contentItem, "Open Accounts"))
        win.close()
    }
}
