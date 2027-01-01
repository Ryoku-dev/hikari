import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Activity on a local fake bridge: the empty state, progress rows updated in
// place at high event rates, cancel and dismiss, running sessions and stop.
TestCase {
    id: testCase
    name: "DownloadsPage"
    when: windowShown
    property string initialPage: "downloads"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property string copied: ""
        property bool failStop: false
        property var runningSeed: []
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "library.list") {
                response(id, JSON.stringify({games: [
                    {store: "epic", id: "g1", title: "Sushi Racer Ultra"},
                    {store: "gog", id: "g2", title: "Wasabi Wars II"}]}), "")
                return
            }
            if (method === "game.running") { response(id, JSON.stringify({games: runningSeed}), ""); return }
            if (method === "game.stop") {
                if (failStop) response(id, "", "no such session")
                else response(id, JSON.stringify({state: "stopped"}), "")
                return
            }
            response(id, "{}", "")
        }
        function copy(text) { copied = text }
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
        nativeBridge.calls = []
        nativeBridge.copied = ""
        nativeBridge.failStop = false
        nativeBridge.runningSeed = []
    }
    function each(item, visit) {
        visit(item)
        for (const child of item.children || []) each(child, visit)
    }
    function findText(root, text) {
        let found = null
        each(root, item => { if (!found && item.text === text) found = item })
        return found
    }
    function findTextWith(root, part) {
        let found = null
        each(root, item => { if (!found && typeof item.text === "string" && item.text.indexOf(part) >= 0) found = item })
        return found
    }
    function shown(item) {
        for (let it = item; it; it = it.parent) if (it.visible === false) return false
        return true
    }
    function findButton(root, text) {
        let found = null
        each(root, item => {
            if (!found && item.text === text && typeof item.clicked === "function" && shown(item)) found = item
        })
        return found
    }
    function called(method) {
        return nativeBridge.calls.filter(c => c[0] === method)
    }
    function progress(store, id, state, percent) {
        nativeBridge.daemonEvent("install.progress", JSON.stringify({
            store, id, state, percent, bytes: "128MB", eta: "00:01:00", down_speed: 4.2}))
    }

    function test_emptyStateOpensLibrary() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "Nothing running or downloading"))
        verify(findText(win.contentItem, "0 transfers · 0 running"))
        findButton(win.contentItem, "Open Library").clicked()
        compare(win.routeKey, "library")
        win.close()
    }

    function test_progressRowUpdatesInPlace() {
        const win = createTemporaryObject(app, testCase)
        progress("epic", "g1", "downloading", 10)
        const row = findChild(win.contentItem, "install-epic/g1")
        verify(row)
        tryVerify(() => findText(row, "Sushi Racer Ultra"))
        verify(findTextWith(row, "10.0%"))
        verify(findTextWith(row, "4.2 MiB/s"))
        verify(findTextWith(row, "ETA 00:01:00"))
        progress("epic", "g1", "downloading", 55)
        // The same delegate must survive the update: no list rebuild.
        compare(findChild(win.contentItem, "install-epic/g1"), row)
        tryVerify(() => findTextWith(row, "55.0%"))
        win.close()
    }

    function test_highRateKeepsDelegates() {
        const win = createTemporaryObject(app, testCase)
        progress("epic", "g1", "downloading", 1)
        progress("gog", "g2", "downloading", 2)
        const row1 = findChild(win.contentItem, "install-epic/g1")
        const row2 = findChild(win.contentItem, "install-gog/g2")
        verify(row1)
        verify(row2)
        for (let i = 0; i < 200; ++i) progress("epic", "g1", "downloading", i % 100)
        compare(findChild(win.contentItem, "install-epic/g1"), row1)
        compare(findChild(win.contentItem, "install-gog/g2"), row2)
        tryVerify(() => findTextWith(row1, "99.0%"))
        verify(findTextWith(row2, "2.0%"))
        win.close()
    }

    function test_doneRemovesRow() {
        const win = createTemporaryObject(app, testCase)
        progress("epic", "g1", "downloading", 90)
        verify(findChild(win.contentItem, "install-epic/g1"))
        nativeBridge.daemonEvent("install.progress", JSON.stringify({store: "epic", id: "g1", state: "done", percent: 100}))
        tryVerify(() => !findChild(win.contentItem, "install-epic/g1"))
        tryVerify(() => findText(win.contentItem, "Nothing running or downloading"))
        win.close()
    }

    function test_cancelCallsRpc() {
        const win = createTemporaryObject(app, testCase)
        progress("epic", "g1", "downloading", 40)
        const row = findChild(win.contentItem, "install-epic/g1")
        findButton(row, "Cancel").clicked()
        tryVerify(() => called("game.install.cancel").length === 1)
        const p = JSON.parse(called("game.install.cancel")[0][1])
        compare(p.store, "epic")
        compare(p.id, "g1")
        win.close()
    }

    function test_failedRowDismisses() {
        const win = createTemporaryObject(app, testCase)
        progress("epic", "g1", "failed", 40)
        const row = findChild(win.contentItem, "install-epic/g1")
        verify(row)
        compare(row.tone, "failed")
        findButton(row, "Dismiss").clicked()
        tryVerify(() => !findChild(win.contentItem, "install-epic/g1"))
        compare(called("game.install.cancel").length, 0)
        win.close()
    }

    function test_runningSessionStopAndOpen() {
        nativeBridge.runningSeed = [{store: "epic", id: "g1", state: "playing", pid: 4242}]
        const win = createTemporaryObject(app, testCase)
        const row = findChild(win.contentItem, "run-epic/g1")
        verify(row)
        tryVerify(() => findText(row, "Sushi Racer Ultra"))
        verify(findTextWith(row, "PID 4242"))
        verify(findTextWith(row, "Running"))
        row.clicked()
        compare(win.routeKey, "game")
        compare(win.subpage, "epic/g1")
        win.navigate("downloads")
        const again = findChild(win.contentItem, "run-epic/g1")
        findButton(again, "Stop").clicked()
        tryVerify(() => called("game.stop").length === 1)
        nativeBridge.daemonEvent("game.state", JSON.stringify({store: "epic", id: "g1", state: "stopped"}))
        tryVerify(() => !findChild(win.contentItem, "run-epic/g1"))
        win.close()
    }

    function test_launchingStateAndStopFailure() {
        const win = createTemporaryObject(app, testCase)
        nativeBridge.daemonEvent("game.state", JSON.stringify({store: "epic", id: "g1", state: "launching"}))
        const row = findChild(win.contentItem, "run-epic/g1")
        verify(row)
        tryVerify(() => findTextWith(row, "Starting"))
        nativeBridge.failStop = true
        findButton(row, "Stop").clicked()
        tryVerify(() => findText(win.contentItem, "Action failed"))
        verify(findText(win.contentItem, "no such session"))
        win.close()
    }

    function test_seedsJobsThatRanWhileClosed() {
        nativeBridge.runningSeed = [{store: "epic", id: "g1", state: "playing", pid: 7}]
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        progress("epic", "g1", "downloading", 30)
        progress("gog", "g2", "failed", 80)
        nativeBridge.daemonEvent("game.state", JSON.stringify({store: "epic", id: "g1", state: "playing", pid: 7}))
        win.navigate("downloads")
        const row = findChild(win.contentItem, "install-epic/g1")
        verify(row, "the in-flight install is missing after reopening Activity")
        tryVerify(() => findText(row, "Sushi Racer Ultra"))
        const failed = findChild(win.contentItem, "install-gog/g2")
        verify(failed, "the job that failed while the page was closed left no trace")
        compare(failed.tone, "failed")
        verify(findChild(win.contentItem, "run-epic/g1"), "the open session is missing")
        // Dismiss clears the shared copy, so every page agrees
        findButton(failed, "Dismiss").clicked()
        tryVerify(() => !findChild(win.contentItem, "install-gog/g2"))
        verify(!Lib.LibraryData.installs["gog/g2"], "Dismiss left the failed job in the shared store")
        win.close()
    }

    function test_sourceProgressShowsAndCancels() {
        const win = createTemporaryObject(app, testCase)
        const srcUrl = "https://example.test/cat.json"
        const rawId = "night-watermill"
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: rawId, game_id: rawId, title: "A Night at the Watermill",
            source: "GOG", source_url: srcUrl, state: "running", phase: "download",
            percent: 12.0, bytes_done: 114 * 1024 * 1024, bytes_total: 952 * 1024 * 1024,
            speed: 4 * 1024 * 1024, eta: 205
        }))
        const jobKey = "install-sources/" + srcUrl + "/" + rawId
        const row = findChild(win.contentItem, jobKey)
        verify(row, "external source download did not appear on Activity")
        tryVerify(() => findText(row, "A Night at the Watermill"))
        verify(findTextWith(row, "12.0%"))
        verify(findTextWith(row, "4.0 MiB/s"))
        verify(findTextWith(row, "ETA 3m 25s"))
        findButton(row, "Cancel").clicked()
        tryVerify(() => called("game.install.cancel").length === 1)
        const cancel = JSON.parse(called("game.install.cancel")[0][1])
        compare(cancel.store, "sources")
        compare(cancel.id, srcUrl + "/" + rawId)
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: rawId, game_id: rawId, source_url: srcUrl, state: "canceled"
        }))
        tryVerify(() => !findChild(win.contentItem, jobKey))
        win.close()
    }

    function test_storeErrorAndCanceledNormalize() {
        const win = createTemporaryObject(app, testCase)
        const payload = {store: "epic", id: "g1", state: "error", percent: 25, bytes: "50MB"}
        Lib.LibraryData.applyProgress(payload)
        compare(payload.state, "error", "applyProgress must not mutate caller object")
        verify(Lib.LibraryData.installs["epic/g1"])
        compare(Lib.LibraryData.installs["epic/g1"].state, "failed")
        const row = findChild(win.contentItem, "install-epic/g1")
        verify(row)
        compare(row.tone, "failed")
        verify(findButton(row, "Dismiss"))

        nativeBridge.daemonEvent("install.progress", JSON.stringify({store: "epic", id: "g1", state: "canceled"}))
        tryVerify(() => !Lib.LibraryData.installs["epic/g1"])
        tryVerify(() => !findChild(win.contentItem, "install-epic/g1"))
        win.close()
    }

    function test_sourceInstallLookupMatchesRawAndCatalogId() {
        Lib.LibraryData.games = [
            {store: "sources", id: "cat-99", title: "Catalog Title"},
            {store: "sources", id: "raw-id", title: "Raw Title"}
        ]
        const srcUrl = "https://example.test/cat.json"
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "raw-id", game_id: "raw-id", catalog_id: "cat-99",
            source_url: srcUrl, state: "running", phase: "download", percent: 45
        }))
        const byRaw = Lib.LibraryData.installFor({store: "sources", id: "raw-id"})
        const byCatalog = Lib.LibraryData.installFor({store: "sources", id: "cat-99"})
        verify(byRaw)
        verify(byCatalog)
        compare(byRaw.id, srcUrl + "/raw-id")
        compare(byCatalog.id, srcUrl + "/raw-id")
        compare(byRaw.raw_id, "raw-id")
        compare(byRaw.catalog_id, "cat-99")

        const win = createTemporaryObject(app, testCase)
        tryCompare(Lib.LibraryData, "loaded", true)
        Lib.LibraryData.games = [
            {store: "sources", id: "cat-99", title: "Catalog Title"},
            {store: "sources", id: "raw-id", title: "Raw Title"}
        ]
        tryVerify(() => {
            const row = findChild(win.contentItem, "install-sources/" + srcUrl + "/raw-id")
            return row && !!findText(row, "Catalog Title")
        })
        win.close()
    }

    function test_sourceExtractPreservesBytesAndSurfacesWarningAndBrowserUrl() {
        const win = createTemporaryObject(app, testCase)
        const srcUrl = "https://example.test/cat.json"
        const rawId = "extract-game"
        const jobKey = "install-sources/" + srcUrl + "/" + rawId
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: rawId, game_id: rawId, title: "Extract Game",
            source_url: srcUrl, state: "running", phase: "download",
            percent: 100.0, bytes_done: 512 * 1024 * 1024, bytes_total: 512 * 1024 * 1024
        }))
        const row = findChild(win.contentItem, jobKey)
        verify(row)
        tryVerify(() => findTextWith(row, "512.0 MiB / 512.0 MiB"))
        // Extract phase with percent=0, bytes_done=0 must preserve previous bytes and show Extracting
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: rawId, game_id: rawId, title: "Extract Game",
            source_url: srcUrl, state: "running", phase: "extract",
            percent: 0, bytes_done: 0, bytes_total: 0, message: "archive.7z"
        }))
        tryVerify(() => findTextWith(row, "Extracting"))
        verify(findTextWith(row, "512.0 MiB / 512.0 MiB"), "extract phase must preserve downloaded bytes")
        // Done with warning stays visible with warning tone and text
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: rawId, game_id: rawId, title: "Extract Game",
            source_url: srcUrl, state: "done", warning: "could not detect executable"
        }))
        tryVerify(() => findTextWith(row, "could not detect executable"))
        compare(row.tone, "attention")

        // Failed download surfaces message and Open in browser action
        const failId = "fail-browser"
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: failId, game_id: failId, title: "Blocked Download",
            source_url: srcUrl, state: "error",
            message: "HTTP 403 forbidden", browser_url: "https://host.test/manual"
        }))
        const failKey = "sources/" + srcUrl + "/" + failId
        const failRow = findChild(win.contentItem, "install-" + failKey)
        verify(failRow)
        tryVerify(() => findTextWith(failRow, "HTTP 403 forbidden"))
        const openBtn = findChild(win.contentItem, "installOpenBrowser-" + failKey)
        verify(openBtn && shown(openBtn), "Open in browser action must be shown when browser_url is set")
        win.close()
    }
}
