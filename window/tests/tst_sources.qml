import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// The Sources page on a local fake bridge: listing catalogs, adding one,
// refresh and remove, searching across sources, starting a download and the
// sources.progress events, and the error slab with its retry.
TestCase {
    id: testCase
    name: "SourcesPage"
    when: windowShown
    property string initialPage: "sources"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property string copied: ""
        property var sourceList: [
            {name: "Demo Catalog", url: "https://demo.test/catalog.json", game_count: 2,
             added: "2026-01-01T00:00:00Z"}
        ]
        property var hitList: [
            {source: "Demo Catalog", source_url: "https://demo.test/catalog.json", game: {
                id: "cracked-quest", title: "Cracked Quest", description: "A cracked RPG",
                download_options: [
                    {name: "Magnet", size: "2.1 GB", uris: ["magnet:?xt=urn:btih:abc"]},
                    {name: "Hoster zip", size: "1 MB", uris: ["https://demo.test/q.zip"]}
                ]
            }}
        ]
        property string failMethod: ""
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()

        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            const p = JSON.parse(params)
            if (failMethod === method) { response(id, "", "the daemon said no"); return }
            switch (method) {
            case "sources.list":
                response(id, JSON.stringify({sources: sourceList}), "")
                return
            case "sources.add": {
                const name = p.name || "catalog"
                sourceList = sourceList.concat([{name: name, url: p.url, game_count: 3}])
                response(id, JSON.stringify({source: {name: name, url: p.url}, fetched: true, games: 3}), "")
                return
            }
            case "sources.remove":
                sourceList = sourceList.filter(s => s.url !== p.url)
                response(id, JSON.stringify({removed: true}), "")
                return
            case "sources.refresh":
                response(id, JSON.stringify({refreshed: [{url: p.url || "https://demo.test/catalog.json",
                                                          ok: true, games: 4}]}), "")
                return
            case "sources.search":
                response(id, JSON.stringify({games: hitList, query: p.query}), "")
                return
            case "sources.download":
                response(id, JSON.stringify({job: "sources-download-1", state: "running",
                                             dir: "/tmp/hikari/downloads/demo"}), "")
                return
            default:
                response(id, "{}", "")
            }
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
        nativeBridge.failMethod = ""
        nativeBridge.sourceList = [
            {name: "Demo Catalog", url: "https://demo.test/catalog.json", game_count: 2,
             added: "2026-01-01T00:00:00Z"}
        ]
        nativeBridge.hitList = [
            {source: "Demo Catalog", source_url: "https://demo.test/catalog.json", game: {
                id: "cracked-quest", title: "Cracked Quest", description: "A cracked RPG",
                download_options: [
                    {name: "Magnet", size: "2.1 GB", uris: ["magnet:?xt=urn:btih:abc"]},
                    {name: "Hoster zip", size: "1 MB", uris: ["https://demo.test/q.zip"]}
                ]
            }}
        ]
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
    function openSources() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        compare(win.routeKey, "sources")
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        return win
    }

    function test_listsSourcesAndAdds() {
        const win = openSources()
        tryVerify(() => findText(win.contentItem, "Demo Catalog"))
        verify(findTextWith(win.contentItem, "https://demo.test/catalog.json · 2 games"))

        const url = findChild(win.contentItem, "sourceUrl")
        const name = findChild(win.contentItem, "sourceName")
        verify(url)
        verify(name)
        url.text = "https://new.test/catalog.json"
        name.text = "New Pack"
        findChild(win.contentItem, "sourceAdd").clicked()
        tryVerify(() => called("sources.add").length === 1)
        compare(JSON.parse(called("sources.add")[0][1]), {url: "https://new.test/catalog.json", name: "New Pack"})
        tryVerify(() => findText(win.contentItem, "Added New Pack: 3 games"))
        tryVerify(() => findText(win.contentItem, "New Pack"))
        verify(called("sources.list").length >= 2)
        win.close()
    }

    function test_emptyStateAndRefusesBlankUrl() {
        nativeBridge.sourceList = []
        const win = openSources()
        tryVerify(() => findText(win.contentItem, "No download sources yet"))
        findChild(win.contentItem, "sourceAdd").clicked()
        tryVerify(() => findText(win.contentItem, "Enter a catalog URL first."))
        compare(called("sources.add").length, 0)
        win.close()
    }

    function test_refreshAndRemove() {
        const win = openSources()
        tryVerify(() => findChild(win.contentItem, "source-0"))
        const row = findChild(win.contentItem, "source-0")
        findButton(row, "Refresh").clicked()
        tryVerify(() => called("sources.refresh").length === 1)
        compare(JSON.parse(called("sources.refresh")[0][1]).url, "https://demo.test/catalog.json")
        tryVerify(() => findText(win.contentItem, "Source refreshed, 4 games"))
        findButton(findChild(win.contentItem, "source-0"), "Remove").clicked()
        tryVerify(() => called("sources.remove").length === 1)
        compare(JSON.parse(called("sources.remove")[0][1]).url, "https://demo.test/catalog.json")
        tryVerify(() => findText(win.contentItem, "No download sources yet"))
        win.close()
    }

    function test_searchAndDownloadProgress() {
        const win = openSources()
        const query = findChild(win.contentItem, "sourcesQuery")
        verify(query)
        query.text = "quest"
        findChild(win.contentItem, "sourcesSearch").clicked()
        tryVerify(() => called("sources.search").length === 1)
        compare(JSON.parse(called("sources.search")[0][1]).query, "quest")
        tryVerify(() => findText(win.contentItem, "Cracked Quest"))
        verify(findText(win.contentItem, "A cracked RPG"))
        verify(findText(win.contentItem, "Demo Catalog"))

        findButton(win.contentItem, "Hoster zip · 1 MB").clicked()
        tryVerify(() => called("sources.download").length === 1)
        const params = JSON.parse(called("sources.download")[0][1])
        compare(params.id, "cracked-quest")
        compare(params.option, 1)
        compare(params.url, "https://demo.test/catalog.json")

        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "cracked-quest", game_id: "cracked-quest", title: "Cracked Quest", source: "Demo Catalog",
            source_url: "https://demo.test/catalog.json", option: 1,
            state: "running", phase: "download", percent: 42.5,
            bytes_done: 1048576, bytes_total: 2097152
        }))
        tryVerify(() => findTextWith(win.contentItem, "42.5%"))
        verify(findTextWith(win.contentItem, "1.0 MiB / 2.0 MiB"))
        verify(findChild(win.contentItem, "download-https://demo.test/catalog.json|cracked-quest"))

        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "cracked-quest", game_id: "cracked-quest", title: "Cracked Quest",
            source_url: "https://demo.test/catalog.json", option: 1,
            state: "running", phase: "extract", message: "q.zip"
        }))
        tryVerify(() => findTextWith(win.contentItem, "extracting q.zip"))

        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "cracked-quest", game_id: "cracked-quest", title: "Cracked Quest",
            source_url: "https://demo.test/catalog.json", option: 1,
            state: "done", percent: 100
        }))
        tryVerify(() => findText(win.contentItem, "Cracked Quest downloaded into your library"))
        tryVerify(() => findTextWith(win.contentItem, "Cracked Quest · installed in your library"))
        win.close()
    }

    function test_emptySearchResult() {
        nativeBridge.hitList = []
        const win = openSources()
        const query = findChild(win.contentItem, "sourcesQuery")
        query.text = "zzz"
        findChild(win.contentItem, "sourcesSearch").clicked()
        tryVerify(() => findText(win.contentItem, "No games matched “zzz”."))
        win.close()
    }

    function test_progressErrorAndDismiss() {
        const win = openSources()
        const query = findChild(win.contentItem, "sourcesQuery")
        query.text = "quest"
        findChild(win.contentItem, "sourcesSearch").clicked()
        tryVerify(() => findText(win.contentItem, "Cracked Quest"))
        findButton(win.contentItem, "Magnet · 2.1 GB").clicked()
        tryVerify(() => findChild(win.contentItem, "download-https://demo.test/catalog.json|cracked-quest"))
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "cracked-quest", game_id: "cracked-quest", title: "Cracked Quest",
            source_url: "https://demo.test/catalog.json", option: 0,
            state: "error", message: "hoster returned 404"
        }))
        tryVerify(() => findTextWith(win.contentItem, "hoster returned 404"))
        const err = findChild(win.contentItem, "sourcesError")
        tryVerify(() => err && err.text.indexOf("hoster returned 404") >= 0)
        findButton(win.contentItem, "Dismiss").clicked()
        tryCompare(err, "text", "")
        win.close()
    }

    function test_loadErrorRetries() {
        nativeBridge.failMethod = "sources.list"
        const win = openSources()
        tryVerify(() => findText(win.contentItem, "the daemon said no"))
        nativeBridge.failMethod = ""
        findButton(win.contentItem, "Retry").clicked()
        tryVerify(() => findText(win.contentItem, "Demo Catalog"))
        win.close()
    }

    // The same game id from two catalogs stays two hits; the option label uses
    // the HydraLinks raw release title and each download sends its own URL.
    function test_optionTitleAndPerSourceDownload() {
        nativeBridge.hitList = [
            {source: "AlphaRip", source_url: "https://alpha.test/catalog.json", game: {
                id: "shared-quest", title: "Shared Quest",
                download_options: [
                    {title: "Shared Quest Free Download (v1.0)", name: "(v1.0)", size: "5 GB",
                     uris: ["https://alpha.test/quest.exe"]}
                ]
            }},
            {source: "BetaRip", source_url: "https://beta.test/catalog.json", game: {
                id: "shared-quest", title: "Shared Quest",
                download_options: [
                    {title: "Shared Quest (v2.0) [BetaRepack]", name: "(v2.0)", size: "6 GB",
                     uris: ["https://beta.test/quest.exe"]}
                ]
            }}
        ]
        const win = openSources()
        const query = findChild(win.contentItem, "sourcesQuery")
        query.text = "shared"
        findChild(win.contentItem, "sourcesSearch").clicked()
        tryVerify(() => findText(win.contentItem, "Shared Quest (v2.0) [BetaRepack] · 6 GB"))
        verify(findText(win.contentItem, "Shared Quest Free Download (v1.0) · 5 GB"))
        findButton(win.contentItem, "Shared Quest (v2.0) [BetaRepack] · 6 GB").clicked()
        tryVerify(() => called("sources.download").length === 1)
        compare(JSON.parse(called("sources.download")[0][1]),
                {id: "shared-quest", option: 0, url: "https://beta.test/catalog.json"})

        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "shared-quest", game_id: "shared-quest", title: "Shared Quest",
            source: "BetaRip", source_url: "https://beta.test/catalog.json", option: 0,
            state: "running", phase: "download", percent: 55.0
        }))
        tryVerify(() => findTextWith(win.contentItem, "55.0%"))
        compare(win.routeKey, "sources")
        // only the Beta hit and the download list show the progress
        const alphaHit = findChild(win.contentItem, "hit-0")
        const betaHit = findChild(win.contentItem, "hit-1")
        verify(alphaHit)
        verify(betaHit)
        compare(betaHit.progress && betaHit.progress.percent, 55.0)
        compare(alphaHit.progress, null)
        win.close()
    }

    function test_headerRefreshCallsSourcesRefresh() {
        const win = openSources()
        tryVerify(() => findText(win.contentItem, "Demo Catalog"))
        const btn = findChild(win.contentItem, "sourcesRefreshAll")
        verify(btn)
        btn.clicked()
        tryVerify(() => called("sources.refresh").length === 1)
        const params = JSON.parse(called("sources.refresh")[0][1] || "{}")
        verify(!params.url, "header refresh should refresh all sources")
        tryVerify(() => called("sources.list").length >= 2)
        win.close()
    }

    function test_cancelAndOpenInBrowserAndVirtualizedSearch() {
        nativeBridge.hitList = [
            {source: "Demo Catalog", source_url: "https://demo.test/catalog.json", game: {
                id: "browser-game", title: "Browser Only Game",
                download_options: [
                    {name: "MegaDB", size: "1 GB", uris: ["https://megadb.net/abc123"],
                     mirrors: [{uri: "https://megadb.net/abc123", host: "megadb", label: "MegaDB", mode: "browser", auto: false}]},
                    {name: "Direct", size: "1 GB", uris: ["https://demo.test/direct.zip"]}
                ]
            }}
        ]
        const win = openSources()
        const searchList = findChild(win.contentItem, "sourcesSearchList")
        verify(searchList && searchList.reuseItems === true, "search results must use virtualized ListView")

        findChild(win.contentItem, "sourcesQuery").text = "browser"
        findChild(win.contentItem, "sourcesSearch").clicked()
        tryVerify(() => findText(win.contentItem, "Browser Only Game"))

        // Browser-only option must NOT call sources.download
        const browserBtn = findButton(win.contentItem, "MegaDB · 1 GB · Browser")
        verify(browserBtn)
        browserBtn.clicked()
        compare(called("sources.download").length, 0, "browser-only option should open in browser instead of calling sources.download")

        // Start direct download, verify Cancel button calls sources.cancel
        findButton(win.contentItem, "Direct · 1 GB").clicked()
        tryVerify(() => called("sources.download").length === 1)
        const dlKey = "https://demo.test/catalog.json|browser-game"
        const cancelBtn = findChild(win.contentItem, "downloadCancel-" + dlKey)
        verify(cancelBtn && shown(cancelBtn))
        cancelBtn.clicked()
        tryVerify(() => called("sources.cancel").length === 1)
        compare(JSON.parse(called("sources.cancel")[0][1]).id, "browser-game")

        // Error with browser_url shows Open in browser in Downloads section
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "browser-game", game_id: "browser-game", title: "Browser Only Game",
            source_url: "https://demo.test/catalog.json", option: 1,
            state: "error", message: "blocked", browser_url: "https://bzzhr.to/manual"
        }))
        const openErr = findChild(win.contentItem, "downloadOpenBrowser-" + dlKey)
        verify(openErr && shown(openErr), "Open in browser button missing in Downloads section")
        win.close()
    }
}
