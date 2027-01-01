import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Add a local game on a local fake bridge: validation, cover search and its
// error, adding through game.add_local, the catalogue re-read, and the retry
// refresh path when that re-read fails.
TestCase {
    id: testCase
    name: "AddGamePage"
    when: windowShown
    property string initialPage: "add-game"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var candidates: []
        property var coverResult: ({ url: "", path: "" })
        property bool failSearch: false
        property string manualCoverPath: "/tmp/covers/picked.jpg"
        property bool failAdd: false
        property bool failRefresh: false
        property bool failLibrary: false
        property var calls: []
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "daemon.status") { response(id, JSON.stringify({ version: "0.9.4", stores: [], engines: {} }), ""); return }
            if (method === "library.list") {
                if (failLibrary) response(id, "", "the socket is closed")
                else response(id, JSON.stringify({ games: [] }), "")
                return
            }
            if (method === "game.running") { response(id, JSON.stringify({ games: [] }), ""); return }
            if (method === "artwork.search") {
                if (failSearch) response(id, "", "the cover service is down")
                else response(id, JSON.stringify({ candidates: candidates }), "")
                return
            }
            if (method === "artwork.cover") {
                const p = JSON.parse(params || "{}")
                if (p.url) response(id, JSON.stringify({ url: p.url, path: manualCoverPath }), "")
                else response(id, JSON.stringify(coverResult), "")
                return
            }
            if (method === "game.add_local") {
                if (failAdd) response(id, "", "the executable path is not absolute")
                else response(id, JSON.stringify({ store: "local", id: "new" }), "")
                return
            }
            if (method === "library.refresh") {
                if (failRefresh) response(id, "", "refresh failed")
                else response(id, JSON.stringify({ ok: true }), "")
                return
            }
            response(id, "{}", "")
        }
        function copy(text) {}
        function localPath(url) { return String(url).replace("file://", "") }
        function countOf(method) { return calls.filter(c => c[0] === method).length }
        function paramsOf(method) { return JSON.parse(calls.filter(c => c[0] === method)[0][1]) }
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
        nativeBridge.candidates = []
        nativeBridge.coverResult = ({ url: "", path: "" })
        nativeBridge.failSearch = false
        nativeBridge.manualCoverPath = "/tmp/covers/picked.jpg"
        nativeBridge.failAdd = false
        nativeBridge.failRefresh = false
        nativeBridge.failLibrary = false
        nativeBridge.calls = []
    }
    function each(item, visit) {
        visit(item)
        for (const child of item.children) each(child, visit)
    }
    function findNamed(root, name) {
        let found = null
        each(root, item => {
            if (!found && (item.accessibleName === name || (item.Accessible && item.Accessible.name === name))) found = item
        })
        return found
    }
    function page(root) { return findChild(root.contentItem, "addGame") }
    function findButton(root, text) {
        let found = null
        each(root, item => { if (!found && item.text === text && typeof item.clicked === "function") found = item })
        return found
    }

    function test_typingTitleAutoResolvesCachedCover() {
        nativeBridge.coverResult = ({ url: "https://cdn.invalid/alpha.jpg", path: "/tmp/cache/alpha.jpg" })
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        const title = findChild(win.contentItem, "addTitle")
        title.text = "Alpha Game"
        // The lookup is debounced: typing alone does not call at once.
        compare(nativeBridge.countOf("artwork.cover"), 0)
        tryVerify(() => nativeBridge.countOf("artwork.cover") === 1, 2000)
        compare(nativeBridge.paramsOf("artwork.cover").title, "Alpha Game")
        tryCompare(p, "coverPath", "/tmp/cache/alpha.jpg")
        compare(p.cover, "https://cdn.invalid/alpha.jpg")
        compare(p.coverAuto, true)
        compare(p.covers.length, 1)
        compare(p.covers[0].url, "https://cdn.invalid/alpha.jpg")
        // The preview displays the daemon's cached local file, not the URL.
        const preview = findChild(win.contentItem, "addCoverPreview")
        verify(preview)
        compare(preview.source.toString(), "file:///tmp/cache/alpha.jpg")
        win.close()
    }

    function test_manualCoverSurvivesTitleAndSearch() {
        nativeBridge.candidates = [
            { name: "Alpha Game", covers: [ { url: "https://art.invalid/a.jpg", width: 600, height: 900 } ] }
        ]
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        const field = findChild(win.contentItem, "addCover")
        field.text = "https://typed.invalid/mine.jpg"
        compare(p.coverManual, true)
        const title = findChild(win.contentItem, "addTitle")
        title.text = "Alpha"
        // A manually entered URL suppresses the automatic title lookup.
        wait(600)
        compare(nativeBridge.countOf("artwork.cover"), 0)
        compare(p.cover, "https://typed.invalid/mine.jpg")
        compare(field.text, "https://typed.invalid/mine.jpg")
        findChild(win.contentItem, "addSearch").clicked()
        tryCompare(p, "searching", false)
        compare(p.covers.length, 1)
        // Results do not overwrite a cover the reader chose by hand.
        compare(p.cover, "https://typed.invalid/mine.jpg")
        const choice = findNamed(win.contentItem, "Select cover: Alpha Game · 600×900")
        verify(choice)
        choice.clicked()
        compare(p.cover, "https://art.invalid/a.jpg")
        tryVerify(() => nativeBridge.countOf("artwork.cover") === 1)
        compare(nativeBridge.paramsOf("artwork.cover").url, "https://art.invalid/a.jpg")
        tryCompare(p, "coverPath", "/tmp/covers/picked.jpg")
        compare(p.coverManual, true)
        win.close()
    }

    function test_validationRequiresTitleAndPath() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        verify(p)
        findChild(win.contentItem, "addSubmit").clicked()
        compare(p.note, "A title and an absolute executable path are required.")
        verify(p.failed)
        compare(nativeBridge.countOf("game.add_local"), 0)
        win.close()
    }

    function test_coverSearchNeedsATitle() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        findChild(win.contentItem, "addSearch").clicked()
        compare(p.note, "Enter a title first to search covers.")
        compare(nativeBridge.countOf("artwork.search"), 0)
        win.close()
    }

    function test_coverSearchOffersChoices() {
        nativeBridge.candidates = [
            { name: "Alpha Game", covers: [
                { url: "https://art.invalid/a.jpg", thumb: "https://art.invalid/a-t.jpg", width: 600, height: 900 },
                { url: "https://art.invalid/b.jpg", width: 600, height: 900 },
                { url: "" }
            ] },
            { name: "Alpha Game", covers: [ { url: "https://art.invalid/a.jpg" } ] }
        ]
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        findChild(win.contentItem, "addTitle").text = "Alpha"
        findChild(win.contentItem, "addSearch").clicked()
        tryCompare(p, "searching", false)
        // two usable covers, the empty URL dropped and the duplicate deduped
        compare(p.covers.length, 2)
        compare(p.covers[0].label, "Alpha Game · 600×900")
        const choice = findNamed(win.contentItem, "Select cover: Alpha Game · 600×900")
        verify(choice, "no cover choice button")
        choice.clicked()
        compare(p.cover, "https://art.invalid/a.jpg")
        win.close()
    }

    function test_coverFieldFollowsThePickedCover() {
        nativeBridge.candidates = [
            { name: "Alpha Game", covers: [ { url: "https://art.invalid/a.jpg", width: 600, height: 900 } ] }
        ]
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        const field = findChild(win.contentItem, "addCover")
        verify(field)
        field.text = "https://typed.invalid/cover.jpg"
        compare(p.cover, "https://typed.invalid/cover.jpg")
        findChild(win.contentItem, "addTitle").text = "Alpha"
        findChild(win.contentItem, "addSearch").clicked()
        tryCompare(p.covers, "length", 1)
        const choice = findNamed(win.contentItem, "Select cover: Alpha Game · 600×900")
        verify(choice, "no cover choice button")
        choice.clicked()
        compare(p.cover, "https://art.invalid/a.jpg")
        tryCompare(field, "text", "https://art.invalid/a.jpg")
        win.close()
    }

    function test_changingTitleClearsCovers() {
        nativeBridge.candidates = [ { name: "Alpha", covers: [ { url: "https://art.invalid/a.jpg" } ] } ]
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        const title = findChild(win.contentItem, "addTitle")
        title.text = "Alpha"
        findChild(win.contentItem, "addSearch").clicked()
        tryCompare(p.covers, "length", 1)
        title.text = "Beta"
        compare(p.covers.length, 0)
        win.close()
    }

    function test_coverSearchError() {
        nativeBridge.failSearch = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        findChild(win.contentItem, "addTitle").text = "Alpha"
        findChild(win.contentItem, "addSearch").clicked()
        tryCompare(p, "searching", false)
        verify(p.failed)
        compare(p.note, "the cover service is down")
        win.close()
    }

    function test_addWritesAndReturns() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        const spy = createTemporaryObject(noticeSpy, testCase)
        findChild(win.contentItem, "addTitle").text = "My Game"
        findChild(win.contentItem, "addExe").edited("/home/me/games/mygame")
        findChild(win.contentItem, "addSubmit").clicked()
        tryVerify(() => nativeBridge.countOf("game.add_local") > 0)
        const params = nativeBridge.paramsOf("game.add_local")
        compare(params.title, "My Game")
        compare(params.executable, "/home/me/games/mygame")
        compare(params.platform, "linux")
        tryVerify(() => nativeBridge.countOf("library.list") > 0)
        compare(nativeBridge.countOf("library.refresh"), 0)
        tryCompare(win, "routeKey", "library")
        tryVerify(() => spy.count > 0)
        verify(spy.signalArguments[0][0].indexOf("My Game") >= 0)
        win.close()
    }

    function test_addFailureStays() {
        nativeBridge.failAdd = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        findChild(win.contentItem, "addTitle").text = "My Game"
        findChild(win.contentItem, "addExe").edited("/home/me/games/mygame")
        findChild(win.contentItem, "addSubmit").clicked()
        tryCompare(p, "adding", false)
        verify(p.failed)
        compare(p.note, "the executable path is not absolute")
        compare(win.routeKey, "add-game")
        win.close()
    }

    function test_retryRefreshAfterAdd() {
        nativeBridge.failLibrary = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        findChild(win.contentItem, "addTitle").text = "My Game"
        findChild(win.contentItem, "addExe").edited("/home/me/games/mygame")
        findChild(win.contentItem, "addSubmit").clicked()
        tryCompare(p, "addedNeedsRefresh", true)
        compare(win.routeKey, "add-game")
        verify(p.note.indexOf("Game was added, but the catalogue could not refresh.") === 0)
        const submit = findChild(win.contentItem, "addSubmit")
        compare(submit.text, "Retry refresh")
        // a second submit retries the re-read only, it does not add again
        nativeBridge.failLibrary = false
        submit.clicked()
        tryCompare(win, "routeKey", "library")
        compare(nativeBridge.countOf("game.add_local"), 1)
        win.close()
    }

    function test_addSucceedsWhenStoresAreOffline() {
        nativeBridge.failRefresh = true
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        findChild(win.contentItem, "addTitle").text = "My Game"
        findChild(win.contentItem, "addExe").edited("/home/me/games/mygame")
        findChild(win.contentItem, "addSubmit").clicked()
        // the list read answers offline; a stalled store re-sync must not
        // turn a successful add into a false failure
        tryCompare(win, "routeKey", "library")
        compare(nativeBridge.countOf("library.refresh"), 0)
        win.close()
    }

    function test_cancelReturns() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        findChild(win.contentItem, "addCancel").clicked()
        compare(win.routeKey, "library")
        win.close()
    }

    function test_storeOriginReturnsToStore() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("store")
        findButton(win.contentItem, "Add game").clicked()
        const dlg = findChild(win, "addGameDialog")
        verify(!!dlg)
        tryCompare(dlg, "visible", true)
        compare(dlg.origin, "store")
        dlg.close()
        tryCompare(dlg, "visible", false)
        compare(win.routeKey, "store")
        win.close()
    }

    function test_addFromStoreReturnsToStore() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game/store")
        findChild(win.contentItem, "addTitle").text = "My Game"
        findChild(win.contentItem, "addExe").edited("/home/me/games/mygame")
        findChild(win.contentItem, "addSubmit").clicked()
        tryCompare(win, "routeKey", "store")
        win.close()
    }

    function test_fileUrlEncodesSpecialCharsAndDoesNotDoublePrefix() {
        compare(Frame.Hikari.fileUrl("/tmp/my game/cover #1?v=2%3.png"),
                "file:///tmp/my%20game/cover%20%231%3Fv%3D2%253.png")
        compare(Frame.Hikari.fileUrl("file:///tmp/already%20ok.png"),
                "file:///tmp/already%20ok.png")
        compare(Frame.Hikari.fileUrl("https://cdn.invalid/a.jpg"),
                "https://cdn.invalid/a.jpg")
        compare(Frame.Hikari.fileUrl(""), "")
        // AddGamePage uses Hikari.fileUrl for local cover previews
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        const p = page(win)
        compare(p.artSource("/tmp/a #b?c%d.png"), "file:///tmp/a%20%23b%3Fc%25d.png")
        compare(p.artSource("file:///tmp/a.png"), "file:///tmp/a.png")
        win.close()
    }
}