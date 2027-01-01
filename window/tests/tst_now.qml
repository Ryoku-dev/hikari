import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// The Now page on a local fake bridge: the featured title, the quick shelf,
// the breakdown, loading, empty and error states, play and stop, refresh,
// and the live daemon events. No test contacts the real daemon.
TestCase {
    id: testCase
    name: "NowPage"
    when: windowShown
    property string initialPage: "now"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property var games: [
            {store: "epic", id: "g1", title: "Sushi Racer Ultra", installed: true,
             install_size: "24 GiB", developer: "Demo Studio", last_played: "2026-01-12T10:00:00Z"},
            {store: "gog", id: "g2", title: "Wasabi Wars II", installed: true, favorite: true,
             install_size: "31 GiB", last_played: "2026-01-10T10:00:00Z"},
            {store: "epic", id: "g3", title: "Mochi Mansion", installed: false, install_size: "48 GiB"}
        ]
        property var authStores: ({epic: {logged_in: true, user: "tester"}, gog: {logged_in: false}})
        property string libraryError: ""
        property string refreshError: ""
        property string launchError: ""
        property bool slowLibrary: false
        property int slowLibraryId: -1
        property var runningFixture: []
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "daemon.status") {
                response(id, JSON.stringify({version: "0.9.4", commit: "", uptime_seconds: 12, socket: "/run/hikari.sock",
                                             stores: [],
                                             engines: {legendary: {available: true}, gogdl: {available: true}, nile: {available: false}}}), "")
                return
            }
            if (method === "library.list") {
                if (libraryError) { response(id, "", libraryError); return }
                if (slowLibrary) { slowLibraryId = id; return }
                response(id, JSON.stringify({games: games}), "")
                return
            }
            if (method === "auth.status") { response(id, JSON.stringify({stores: authStores}), ""); return }
            if (method === "game.running") {
                response(id, JSON.stringify({games: runningFixture}), "")
                return
            }
            if (method === "library.refresh") {
                response(id, refreshError ? "" : JSON.stringify({ok: true}), refreshError)
                return
            }
            if (method === "game.launch") {
                response(id, launchError ? "" : JSON.stringify({state: "playing"}), launchError)
                return
            }
            response(id, "{}", "")
        }
        function finishLibrary() {
            response(slowLibraryId, JSON.stringify({games: games}), "")
            slowLibraryId = -1
        }
        function count(method) { return calls.filter(c => c[0] === method).length }
        function paramsOf(method) {
            const hit = calls.filter(c => c[0] === method).pop()
            return hit ? JSON.parse(hit[1]) : null
        }
        function copy(text) {}
        function localPath(url) { return String(url).replace("file://", "") }
    }
    Component { id: app; Frame.Main { width: 1100; height: 760 } }
    Component { id: shortApp; Frame.Main { width: 1100; height: 420 } }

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
        nativeBridge.calls = []
        nativeBridge.games = [
            {store: "epic", id: "g1", title: "Sushi Racer Ultra", installed: true,
             install_size: "24 GiB", developer: "Demo Studio", last_played: "2026-01-12T10:00:00Z"},
            {store: "gog", id: "g2", title: "Wasabi Wars II", installed: true, favorite: true,
             install_size: "31 GiB", last_played: "2026-01-10T10:00:00Z"},
            {store: "epic", id: "g3", title: "Mochi Mansion", installed: false, install_size: "48 GiB"}
        ]
        nativeBridge.authStores = ({epic: {logged_in: true, user: "tester"}, gog: {logged_in: false}})
        nativeBridge.libraryError = ""
        nativeBridge.refreshError = ""
        nativeBridge.launchError = ""
        nativeBridge.slowLibrary = false
        nativeBridge.slowLibraryId = -1
        nativeBridge.runningFixture = []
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
        each(root, item => {
            if (!found && item.text === text && typeof item.clicked === "function") found = item
        })
        return found
    }
    function page(win) {
        const stage = findChild(win.contentItem, "stage")
        return stage ? stage.item : null
    }

    function test_featuredShelfAndBreakdown() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        verify(findText(win.contentItem, "Up next"))
        verify(findText(win.contentItem, "Ready to launch"))
        verify(findText(win.contentItem, "2 / 3"))
        verify(findText(win.contentItem, "System quiet"))
        verify(findText(win.contentItem, "Clear"))
        verify(findText(win.contentItem, "No active transfers"))
        verify(findText(win.contentItem, "0 running · 0 installing"))
        // the favourite leads the shelf even though it was played earlier
        const shelf0 = findChild(win.contentItem, "shelfRow0")
        verify(shelf0)
        compare(shelf0.game.id, "g2")
        const shelf1 = findChild(win.contentItem, "shelfRow1")
        compare(shelf1.game.id, "g1")
        verify(findText(win.contentItem, "2/3 engines"))
        verify(findText(win.contentItem, "Installed 2"))
        verify(findText(win.contentItem, "Not installed 1"))
        verify(findText(win.contentItem, "12 Jan 2026"))
        win.close()
    }

    function test_storeMeterHiddenBelowFold() {
        // The meter sits below the fold in a short window. Qt's software
        // renderer paints a Shape wholly outside the page clip unclipped, so
        // the meter must hide until it scrolls in (ryomanager issue #8).
        const win = createTemporaryObject(shortApp, testCase)
        tryVerify(() => findText(win.contentItem, "Titles by store"))
        const sheet = page(win)
        const meter = findChild(win.contentItem, "storeMeter")
        verify(meter)
        sheet.contentY = 0
        tryVerify(() => meter.opacity === 0)
        // once it scrolls into view it shows again
        sheet.contentY = sheet.contentHeight - sheet.height
        tryVerify(() => meter.opacity === 1)
        win.close()
    }

    function test_loadingThenReady() {
        nativeBridge.slowLibrary = true
        const win = createTemporaryObject(app, testCase)
        const waiting = findChild(win.contentItem, "libraryWaiting")
        verify(waiting)
        tryCompare(waiting, "showing", true)
        nativeBridge.finishLibrary()
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        tryCompare(waiting, "showing", false)
        win.close()
    }

    function test_emptyLibrary() {
        nativeBridge.games = []
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Nothing on the desk yet"))
        const open = findButton(win.contentItem, "Open Accounts")
        verify(open)
        open.clicked()
        compare(win.routeKey, "accounts")
        win.close()
    }

    function test_libraryErrorAndRetry() {
        nativeBridge.libraryError = "the socket is gone"
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Could not read the library. the socket is gone"))
        nativeBridge.libraryError = ""
        const retry = findButton(win.contentItem, "Retry")
        verify(retry)
        retry.clicked()
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        win.close()
    }

    function test_runningSeededOnLoad() {
        // a session that started before the window opened must show as running
        nativeBridge.runningFixture = [nativeBridge.games[0]]
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        tryCompare(page(win), "runningCount", 1)
        verify(findText(win.contentItem, "On screen"))
        verify(findText(win.contentItem, "1 running · 0 installing"))
        win.close()
    }

    function test_playStopFollowsGameEvents() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        const action = findChild(win.contentItem, "featuredAction")
        verify(action)
        compare(action.text, "Play")
        action.clicked()
        tryVerify(() => nativeBridge.count("game.launch") === 1)
        const params = nativeBridge.paramsOf("game.launch")
        compare(params.store, "epic")
        compare(params.id, "g1")
        verify(findText(win.contentItem, "Launching Sushi Racer Ultra."))
        nativeBridge.daemonEvent("game.state", JSON.stringify({store: "epic", id: "g1", state: "playing", pid: 42}))
        tryCompare(action, "text", "Stop")
        verify(findText(win.contentItem, "Running"))
        verify(findText(win.contentItem, "On screen"))
        verify(findText(win.contentItem, "1 running · 0 installing"))
        // the shelf row for the running game offers Stop too
        const shelf1 = findChild(win.contentItem, "shelfRow1")
        tryCompare(findChild(shelf1, "shelfAction"), "text", "Stop")
        action.clicked()
        tryVerify(() => nativeBridge.count("game.stop") === 1)
        verify(findText(win.contentItem, "Stop requested for Sushi Racer Ultra."))
        nativeBridge.daemonEvent("game.state", JSON.stringify({store: "epic", id: "g1", state: "stopped"}))
        tryCompare(action, "text", "Play")
        win.close()
    }

    function test_launchErrorNotifies() {
        nativeBridge.launchError = "wine is missing"
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        const action = findChild(win.contentItem, "featuredAction")
        action.clicked()
        tryVerify(() => findText(win.contentItem, "Could not launch Sushi Racer Ultra. wine is missing"))
        tryCompare(action, "busy", false)
        win.close()
    }

    function test_installProgressAndLibraryChanged() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        nativeBridge.daemonEvent("install.progress",
            JSON.stringify({store: "epic", id: "g3", state: "downloading", percent: 40}))
        tryVerify(() => findText(win.contentItem, "Mochi Mansion"))
        verify(findText(win.contentItem, "Installing"))
        const install = findButton(win.contentItem, "Install")
        verify(install)
        install.clicked()
        compare(win.routeKey, "game")
        compare(win.subpage, "epic/g3")
        win.close()
    }

    function test_installDoneAndLibraryReload() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        nativeBridge.daemonEvent("install.progress",
            JSON.stringify({store: "epic", id: "g3", state: "downloading", percent: 90}))
        tryVerify(() => findText(win.contentItem, "Installing"))
        nativeBridge.daemonEvent("install.progress",
            JSON.stringify({store: "epic", id: "g3", state: "done", percent: 100}))
        tryVerify(() => findText(win.contentItem, "Ready to launch"))
        const before = nativeBridge.count("library.list")
        nativeBridge.daemonEvent("library.changed", JSON.stringify({store: "epic", updated: ["g3"]}))
        tryVerify(() => nativeBridge.count("library.list") > before)
        win.close()
    }

    function test_refreshReadsEverything() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        const before = nativeBridge.count("library.list")
        const refresh = findButton(win.contentItem, "Refresh")
        verify(refresh)
        refresh.clicked()
        tryVerify(() => nativeBridge.count("library.refresh") === 1)
        tryVerify(() => nativeBridge.count("library.list") > before)
        tryVerify(() => nativeBridge.count("auth.status") >= 2)
        verify(findText(win.contentItem, "Library refreshed."))
        nativeBridge.refreshError = "engine timed out"
        refresh.clicked()
        tryVerify(() => findText(win.contentItem, "Refresh failed. engine timed out"))
        win.close()
    }

    function test_needsYouAndAccounts() {
        nativeBridge.games = nativeBridge.games.concat([
            {store: "steam", id: "g4", title: "Ramen Rally", installed: true, update_available: true}
        ])
        nativeBridge.authStores = ({epic: {logged_in: false}})
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Needs you"))
        verify(findText(win.contentItem, "Attention"))
        verify(findText(win.contentItem, "Updates waiting"))
        verify(findText(win.contentItem, "1 game"))
        verify(findText(win.contentItem, "No store accounts linked"))
        const updates = findButton(win.contentItem, "Updates waiting")
        updates.clicked()
        compare(win.routeKey, "library")
        win.close()
    }

    function test_highlightTitleNotClipped() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        nativeBridge.daemonEvent("game.state", JSON.stringify({store: "epic", id: "g1", state: "playing", pid: 42}))
        tryVerify(() => findText(win.contentItem, "Live sessions and transfers"))
        const row = findChild(win.contentItem, "liveRow")
        verify(row)
        let title = null
        each(row, item => { if (!title && item !== row && item.text === "Live sessions and transfers") title = item })
        verify(title)
        // the fix: the title wraps at full width instead of eliding in a
        // trailing claim's reserved room
        compare(title.elide, Text.ElideNone)
        compare(title.wrapMode, Text.Wrap)
        verify(title.width >= row.width - Lithic.style.size.tabletInsetLeft - Lithic.style.size.tabletInsetRight - 1,
               "the highlight title does not get the row's full width")
        win.close()
    }

    function test_authChangedReloads() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        const before = nativeBridge.count("auth.status")
        nativeBridge.daemonEvent("auth.changed", JSON.stringify({store: "epic", logged_in: false}))
        tryVerify(() => nativeBridge.count("auth.status") > before)
        win.close()
    }

    function test_narrowLayoutStacks() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        win.width = 700
        const now = page(win)
        tryCompare(now, "twoCol", false)
        verify(findText(win.contentItem, "Sushi Racer Ultra"))
        verify(findChild(win.contentItem, "shelfRow0"))
        verify(findText(win.contentItem, "Library breakdown"))
        win.close()
    }

    function test_addLocalGameAndOpenSheet() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        const sheet = findButton(win.contentItem, "Open sheet")
        sheet.clicked()
        compare(win.routeKey, "game")
        compare(win.subpage, "epic/g1")
        win.navigate("now")
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        const add = findButton(win.contentItem, "Add local game")
        add.clicked()
        tryVerify(() => {
            const dlg = findChild(win, "addGameDialog")
            return !!dlg && dlg.visible
        })
        win.close()
    }

    function test_refreshWaitsForTheReload() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        nativeBridge.slowLibrary = true
        findButton(win.contentItem, "Refresh").clicked()
        tryVerify(() => nativeBridge.count("library.refresh") === 1)
        // the re-sync answered but the list read has not: still busy, no notice
        verify(page(win).refreshing, "the spinner stopped before the reload finished")
        verify(!findText(win.contentItem, "Library refreshed."))
        nativeBridge.finishLibrary()
        tryVerify(() => findText(win.contentItem, "Library refreshed."))
        tryCompare(page(win), "refreshing", false)
        win.close()
    }

    function test_refreshReportsFailedReload() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        nativeBridge.libraryError = "the daemon died"
        findButton(win.contentItem, "Refresh").clicked()
        tryVerify(() => findText(win.contentItem, "Refresh failed. the daemon died"))
        tryCompare(page(win), "refreshing", false)
        win.close()
    }

    function test_installSeededWhenOpenedMidJob() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        nativeBridge.daemonEvent("install.progress",
            JSON.stringify({store: "epic", id: "g3", state: "downloading", percent: 40}))
        win.navigate("now")
        tryVerify(() => findText(win.contentItem, "Mochi Mansion"))
        verify(findText(win.contentItem, "Installing"))
        verify(findText(win.contentItem, "0 running · 1 installing"))
        win.close()
    }

    function test_percentlessInstallSweeps() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Sushi Racer Ultra"))
        // the opening downloading phase reports no percent; the blade must sweep
        nativeBridge.daemonEvent("install.progress",
            JSON.stringify({store: "epic", id: "g3", state: "downloading", percent: null}))
        tryVerify(() => findText(win.contentItem, "Installing"))
        let bar = null
        each(win.contentItem, item => { if (!bar && item.indeterminate !== undefined) bar = item })
        verify(bar, "no progress blade in the Now hero")
        verify(bar.indeterminate, "a percent-less install draws a frozen bar")
        verify(bar.active, "the sweep never runs without active")
        win.close()
    }

    function test_sourceInstallMatchesFeaturedGame() {
        const srcGame = {store: "sources", id: "cat-src", title: "Source Odyssey", installed: false}
        nativeBridge.games = nativeBridge.games.concat([srcGame])
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => page(win).games.length === 4)
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "raw-src", game_id: "raw-src", catalog_id: "cat-src",
            source_url: "https://example.test/cat.json", state: "running",
            phase: "download", percent: 55
        }))
        tryVerify(() => page(win).featured && page(win).featured.id === "cat-src")
        tryVerify(() => page(win).featuredInstall && page(win).featuredInstall.percent === 55)
        compare(page(win).featuredClaim, "Installing")
        win.close()
    }
}
