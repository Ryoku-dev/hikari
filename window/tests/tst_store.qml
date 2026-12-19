import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Store specifics: it opens on All, the per-store scope chips carry counts,
// the updates scope, and the empty catalogue state.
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

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var games: []
        property var calls: []
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "daemon.status") { response(id, JSON.stringify({ version: "0.9.4", stores: [], engines: {} }), ""); return }
            if (method === "library.list") { response(id, JSON.stringify({ games: games }), ""); return }
            if (method === "game.running") { response(id, JSON.stringify({ games: [] }), ""); return }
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
        nativeBridge.games = sampleGames
        nativeBridge.calls = []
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

    function test_opensOnAll() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        const v = view(win)
        compare(v.effectiveFilter, "all")
        compare(v.filtered.length, 4)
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

    function test_emptyCatalogue() {
        nativeBridge.games = []
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        tryCompare(Lib.LibraryData, "loaded", true)
        verify(findText(win.contentItem, "Catalogue empty"))
        verify(findButton(win.contentItem, "Open Accounts"))
        win.close()
    }
}